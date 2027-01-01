// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Package acpcli discovers installed coding agents and manages per-thread
// ACP sessions. Discovery is explicit and does no work at application startup.
package acpcli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
	"github.com/nexmoe/BeePlayer/internal/harness/sysproxy"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type Host struct {
	GOOS, Home, DataDir string
	Getenv              func(string) string
	Environ             func() []string
	// LookPath searches the supplied PATH, never the parent's working directory.
	LookPath  func(name, path string) (string, error)
	ExecProbe func(ctx context.Context, command string, args, env []string) ([]byte, error)
	// SystemProxy supplies child environment additions. A nil result disables
	// OS proxy detection while still applying the loopback bypass.
	SystemProxy func(base []string) map[string]string
}

type definition struct {
	id, name, cli, adapter, pkg string
	args                        []string
}

var builtins = []definition{
	{"cli-codex", "Codex CLI", "codex", "codex-acp", CodexAcpPackage, nil},
	{"cli-claude", "Claude Code", "claude", "acp-extension-claude", "acp-extension-claude", nil},
	{"cli-gemini", "Gemini CLI", "gemini", "gemini", "@google/gemini-cli", []string{"--experimental-acp"}},
	{"cli-agy", "Antigravity CLI", "agy", "agy-acp", "agy-acp", nil},
	{"cli-dsh", "DeepSeek CLI", "dsh", "dsh", "@deepseek-ai/dsh", []string{"--profile", "acp"}},
}

// SupportsLocalCLIs reports whether the current host and target can run local adapters.
func (h Host) SupportsLocalCLIs() bool {
	return !platform.IsMobile() && h.GOOS != "ios" && h.GOOS != "android"
}

func (h Host) defaults() Host {
	if h.GOOS == "" {
		h.GOOS = runtime.GOOS
	}
	if h.Home == "" {
		h.Home, _ = os.UserHomeDir()
	}
	if h.DataDir == "" {
		if dir, e := os.UserConfigDir(); e == nil {
			h.DataDir = filepath.Join(dir, "BeePlayer")
		}
	}
	if h.Getenv == nil {
		h.Getenv = os.Getenv
	}
	if h.Environ == nil {
		h.Environ = os.Environ
	}
	if h.LookPath == nil {
		h.LookPath = h.lookup
	}
	if h.ExecProbe == nil {
		h.ExecProbe = mcp.ExecProbe
	}
	if h.SystemProxy == nil {
		h.SystemProxy = sysproxy.ProxyEnv
	}
	return h
}

func (h Host) join(dir string, parts ...string) string {
	if h.GOOS == "windows" {
		return strings.TrimRight(dir, `\/`) + `\` + strings.Join(parts, `\`)
	}
	return filepath.Join(append([]string{dir}, parts...)...)
}
func (h Host) delim() string {
	if h.GOOS == "windows" {
		return ";"
	}
	return ":"
}

func (h Host) AugmentedPath() string {
	h = h.defaults()
	dirs := strings.Split(h.Getenv("PATH"), h.delim())
	for _, rel := range []string{".local/bin", "bin", ".claude/local", ".npm-global/bin", ".bun/bin", ".cargo/bin"} {
		dirs = append(dirs, h.join(h.Home, strings.Split(rel, "/")...))
	}
	if h.GOOS == "windows" {
		if app := h.Getenv("APPDATA"); app != "" {
			dirs = append(dirs, h.join(app, "npm"))
		}
		if local := h.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, local, h.join(local, "Programs", "nodejs"), h.join(local, "agy", "bin"), h.join(local, "Microsoft", "WindowsApps"))
		}
	} else {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if dir != "" && dir != "." && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return strings.Join(out, h.delim())
}

func (h Host) lookup(name, path string) (string, error) {
	ext := []string{""}
	if h.GOOS == "windows" {
		ext = []string{".exe", ".com", ".cmd", ".bat"}
	}
	for _, dir := range strings.Split(path, h.delim()) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		for _, suffix := range ext {
			file := filepath.Join(dir, name+suffix)
			if st, e := os.Stat(file); e == nil && st.Mode().IsRegular() && (h.GOOS == "windows" || st.Mode()&0111 != 0) {
				return file, nil
			}
		}
	}
	return "", exec.ErrNotFound
}

func (h Host) find(name string) string {
	p, e := h.LookPath(name, h.AugmentedPath())
	if e != nil {
		return ""
	}
	return p
}
func (h Host) adapter(d definition) string {
	bin := h.find(d.adapter)
	if d.id == "cli-claude" && bin == "" {
		bin = h.find("claude-code-acp")
	}
	if d.id == "cli-codex" && bin != "" && IsLegacyCodexAcp(bin) {
		for _, dir := range strings.Split(h.AugmentedPath(), h.delim()) {
			if candidate, e := h.LookPath(d.adapter, dir); e == nil && candidate != "" && !IsLegacyCodexAcp(candidate) {
				return candidate
			}
		}
		return ""
	}
	return bin
}

type CLI struct {
	ID, Name, Path, AdapterPath, Package, Version string
	// Login is authenticated, unauthenticated or unknown. No raw probe output
	// (account details, API credentials) is retained.
	Login string
}

func (h Host) probe(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, e := h.ExecProbe(ctx, bin, args, h.environment(nil))
	return strings.TrimSpace(string(b)), e
}

func DiscoverCLIs(ctx context.Context) []CLI { return Host{}.DiscoverCLIs(ctx) }
func (h Host) DiscoverCLIs(ctx context.Context) []CLI {
	if !h.SupportsLocalCLIs() {
		return nil
	}
	h = h.defaults()
	var found []CLI
	for _, d := range builtins {
		if ctx.Err() != nil {
			break
		}
		c := CLI{ID: d.id, Name: d.name, Package: d.pkg, AdapterPath: h.adapter(d), Login: "unknown"}
		if d.id == "cli-agy" {
			c.Path = h.ResolveAgyCliPath()
		} else {
			c.Path = h.find(d.cli)
		}
		bin := c.Path
		if bin == "" {
			bin = c.AdapterPath
		}
		if bin != "" {
			if v, e := h.probe(ctx, bin, "--version"); e == nil {
				c.Version = versionRE.FindString(v)
			}
		}
		if c.Path != "" {
			switch d.id {
			case "cli-codex":
				v, e := h.probe(ctx, c.Path, "login", "status")
				if strings.Contains(strings.ToLower(v), "not logged in") {
					c.Login = "unauthenticated"
				} else if e == nil && strings.Contains(strings.ToLower(v), "logged in") {
					c.Login = "authenticated"
				}
			case "cli-claude":
				v, _ := h.probe(ctx, c.Path, "auth", "status", "--json")
				var a struct{ LoggedIn *bool }
				if json.Unmarshal([]byte(v), &a) == nil && a.LoggedIn != nil {
					c.Login = "unauthenticated"
					if *a.LoggedIn {
						c.Login = "authenticated"
					}
				}
			}
		}
		found = append(found, c)
	}
	return found
}

type ModelInfo struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	ThinkingEffort         []string `json:"thinking_effort,omitempty"`
	DefaultReasoningEffort string   `json:"default_reasoning_effort,omitempty"`
	Fast                   bool     `json:"fast,omitempty"`
	Ultrafast              bool     `json:"ultrafast,omitempty"`
}

type choice struct {
	Name, Value string
	Options     []choice
}

func flatten(options []choice) []choice {
	var out []choice
	for _, o := range options {
		if o.Value != "" {
			out = append(out, o)
		}
		if len(o.Options) > 0 {
			out = append(out, flatten(o.Options)...)
		}
	}
	return out
}

type sessionOption struct {
	ID, Category, Type string
	CurrentValue       any
	Options            []choice
}

func findOption(options []sessionOption, category string, ids ...string) *sessionOption {
	for i := range options {
		o := &options[i]
		if o.ID != "" && (o.Type == "" || o.Type == "select") && o.Category == category {
			return o
		}
	}
	for i := range options {
		o := &options[i]
		if (o.Type == "" || o.Type == "select") && slices.Contains(ids, o.ID) {
			return o
		}
	}
	return nil
}

func optionValues(o *sessionOption) []string {
	var values []string
	for _, choice := range flatten(o.Options) {
		values = append(values, choice.Value)
	}
	return values
}

type sessionInfo struct {
	Models struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name string }
	}
	ConfigOptions []sessionOption
}

func decodeSession(resp *jsjson.Object) sessionInfo {
	var r sessionInfo
	_ = json.Unmarshal([]byte(jsjson.MarshalString(resp)), &r)
	return r
}

func sessionModels(resp *jsjson.Object) []ModelInfo {
	r := decodeSession(resp)
	var models []ModelInfo
	current := r.Models.CurrentModelID
	var levels []string
	var fast, ultra bool
	for _, o := range r.ConfigOptions {
		options := flatten(o.Options)
		switch {
		case o.Category == "model" || o.ID == "model":
			if v, ok := o.CurrentValue.(string); ok {
				current = v
			}
			for _, v := range options {
				models = append(models, ModelInfo{ID: v.Value, Name: v.Name})
			}
		case o.Category == "thought_level" || slices.Contains([]string{"reasoning_effort", "effort", "thought_level", "thinking_effort"}, o.ID):
			for _, v := range options {
				levels = append(levels, v.Value)
			}
		case o.Category == "speed" || o.ID == "fast-mode":
			for _, v := range options {
				fast = fast || v.Value == "fast" || v.Value == "on"
				ultra = ultra || v.Value == "ultrafast"
			}
		}
	}
	if len(models) == 0 {
		for _, a := range r.Models.AvailableModels {
			models = append(models, ModelInfo{ID: a.ModelID, Name: a.Name})
		}
	}
	if len(models) == 0 && current != "" {
		models = append(models, ModelInfo{ID: current})
	}
	for i, m := range models {
		if m.Name == "" {
			models[i].Name = m.ID
		}
		if m.ID == current {
			models[i].ThinkingEffort = levels
			models[i].Fast = fast
			models[i].Ultrafast = ultra
		}
	}
	return models
}

func ProbeModels(ctx context.Context, cliID string) ([]ModelInfo, error) {
	return Host{}.ProbeModels(ctx, cliID)
}

// ProbeModels uses a disposable ACP session. A local Codex catalog is
// sufficient without downloading an adapter or starting a logged-in agent.
func (h Host) ProbeModels(ctx context.Context, cliID string) ([]ModelInfo, error) {
	if !h.SupportsLocalCLIs() {
		return nil, errors.ErrUnsupported
	}
	h = h.defaults()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var catalog []ModelInfo
	if cliID == "cli-codex" {
		catalog = readCatalog(h.codexCatalogPath())
		if len(catalog) > 0 && h.adapter(builtins[0]) == "" {
			return catalog, nil
		}
	}
	thread := "probe-" + rand.Text()
	defer os.RemoveAll(filepath.Join(h.DataDir, "agent", "sandbox", thread))
	manager := NewManager(Options{Host: h})
	defer manager.Close()
	s, err := manager.Acquire(ctx, thread, cliID, "")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if len(catalog) > 0 {
			return catalog, nil
		}
		return nil, err
	}
	models := sessionModels(s.Model.SessionResponse())
	if len(models) == 0 {
		if len(catalog) > 0 {
			return catalog, nil
		}
		return nil, errors.New("agent returned no models")
	}
	return BackfillCodexCatalog(models, catalog), nil
}

// WithAdapter pins an explicit executable without invoking a shell. Reuse
// the usual CLI-specific arguments, sandbox, environment and legacy checks.
func (h Host) WithAdapter(cliID, command string) (Host, error) {
	if !h.SupportsLocalCLIs() {
		return h, errors.ErrUnsupported
	}
	if command == "" {
		return h, nil
	}
	h = h.defaults()
	index := slices.IndexFunc(builtins, func(d definition) bool { return d.id == cliID })
	if index < 0 {
		return h, errors.New("unknown ACP provider")
	}
	path := command
	if !filepath.IsAbs(path) {
		if filepath.Base(path) != path {
			return h, exec.ErrNotFound
		}
		path = h.find(command)
	}
	if path == "" || !filepath.IsAbs(path) {
		return h, exec.ErrNotFound
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || cliID == "cli-codex" && IsLegacyCodexAcp(path) {
		return h, exec.ErrNotFound
	}
	lookup := h.LookPath
	h.LookPath = func(name, dirs string) (string, error) {
		if name == builtins[index].adapter {
			return path, nil
		}
		return lookup(name, dirs)
	}
	return h, nil
}
