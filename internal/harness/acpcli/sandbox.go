// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package acpcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/harness/sysproxy"
)

func readHead(file string) []byte {
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	return b
}

var agyExec = regexp.MustCompile(`(?m)^\s*exec\s+(?:"([^"]+)"|'([^']+)'|([^\s"';&|]+))`)

func native(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	switch string(b[:4]) {
	case "\x7fELF", "\xfe\xed\xfa\xce", "\xce\xfa\xed\xfe", "\xfe\xed\xfa\xcf", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf":
		return true
	}
	return bytes.HasPrefix(b, []byte("MZ"))
}

// ResolveAgyCliPath accepts native executables and Homebrew wrappers that
// exec a native binary. An Electron launcher named agy is never probed.
func (h Host) ResolveAgyCliPath() string {
	h = h.defaults()
	candidates := []string{h.Getenv("AGY_BIN")}
	if h.GOOS == "windows" {
		if local := h.Getenv("LOCALAPPDATA"); local != "" {
			candidates = append(candidates, h.join(local, "agy", "bin", "agy.exe"))
		}
	} else {
		candidates = append(candidates, h.join(h.Home, ".local", "bin", "agy"))
	}
	for _, dir := range strings.Split(h.AugmentedPath(), h.delim()) {
		if p, err := h.LookPath("agy", dir); err == nil {
			candidates = append(candidates, p)
		}
	}
	for _, file := range candidates {
		if file == "" {
			continue
		}
		head := readHead(file)
		if native(head) {
			return file
		}
		if !bytes.HasPrefix(head, []byte("#!")) || bytes.Contains(head, []byte("ELECTRON_RUN_AS_NODE")) || bytes.Contains(head, []byte("cli.js")) {
			continue
		}
		if m := agyExec.FindSubmatch(head); m != nil {
			for _, p := range m[1:] {
				if filepath.IsAbs(string(p)) && native(readHead(string(p))) {
					return file
				}
			}
		}
	}
	return ""
}

func (h Host) AgyLaunchOverrides() map[string]string {
	if bin := h.ResolveAgyCliPath(); bin != "" {
		return map[string]string{"AGY_BIN": bin}
	}
	return nil
}

// Explicit allowlist: no BeePlayer/VFS credentials, inherited API keys,
// proxy bearer tokens, or injected shell/Node startup scripts.
func (h Host) environment(extra map[string]string) []string {
	var base []string
	proxyEnv := make(map[string]bool)
	explicitProxy := false
	for _, kv := range h.Environ() {
		key, v, ok := strings.Cut(kv, "=")
		if !ok || strings.HasPrefix(v, "()") {
			continue
		}
		switch strings.ToUpper(key) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
			explicitProxy = true
			proxyEnv[key] = true
			base = append(base, kv)
		case "NO_PROXY":
			proxyEnv[key] = true
			base = append(base, kv)
		case "USER", "LOGNAME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE", "HOMEPATH", "SYSTEMDRIVE", "SYSTEMROOT", "PATHEXT", "PROGRAMFILES", "COMSPEC", "USERNAME", "TMPDIR", "TEMP", "TMP", "SHELL", "TERM", "LANG", "LC_ALL", "LC_CTYPE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME":
			base = append(base, kv)
		}
	}
	env := map[string]string{"HOME": h.Home, "PATH": h.AugmentedPath()}
	if dir := h.Getenv("CODEX_HOME"); dir != "" {
		env["CODEX_HOME"] = dir
	}
	for k, v := range extra {
		env[k] = v
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "NO_PROXY", "no_proxy"} {
		if v := h.Getenv(key); v != "" && !strings.HasPrefix(v, "()") && !proxyEnv[key] {
			base = append(base, key+"="+v)
			explicitProxy = explicitProxy || !strings.EqualFold(key, "NO_PROXY")
		}
	}
	base = acp.MergeEnv(base, env)
	if !explicitProxy {
		base = acp.MergeEnv(base, h.SystemProxy(base))
	}
	return acp.MergeEnv(base, (sysproxy.Config{}).WithEnv(base))
}

type Launch struct {
	Command     string
	Args, Env   []string
	Npx         bool
	InstallHint string
}

func (h Host) ResolveLaunch(ctx context.Context, cliID string) (Launch, error) {
	if !h.SupportsLocalCLIs() {
		return Launch{}, errors.ErrUnsupported
	}
	h = h.defaults()
	if e := ctx.Err(); e != nil {
		return Launch{}, e
	}
	i := slices.IndexFunc(builtins, func(d definition) bool { return d.id == cliID })
	if i < 0 {
		return Launch{}, errors.New("unknown ACP provider")
	}
	d := builtins[i]
	l := Launch{Command: h.adapter(d), Args: slices.Clone(d.args), InstallHint: "npm install -g " + d.pkg}
	extra := map[string]string{}
	if cliID == "cli-agy" {
		extra = h.AgyLaunchOverrides()
		if extra == nil {
			return Launch{}, errors.New("install the native Antigravity CLI (agy)")
		}
	}
	if l.Command == "" {
		l.Command = h.find("npx")
		if l.Command == "" {
			return Launch{}, fmt.Errorf("adapter unavailable, run %s", l.InstallHint)
		}
		if h.DataDir == "" {
			return Launch{}, errors.New("missing ACP data directory")
		}
		l.Npx = true
		l.Args = append([]string{"-y", d.pkg + "@latest"}, l.Args...)
		extra["npm_config_cache"] = filepath.Join(h.DataDir, "agent", "npm-cache")
	}
	if cliID == "cli-claude" {
		if claude := h.claudeExecutable(ctx, l.Command, extra["npm_config_cache"]); claude != "" {
			extra["CLAUDE_CODE_EXECUTABLE"] = claude
		}
	}
	l.Env = h.environment(extra)
	return l, ctx.Err()
}

func validThread(id string) bool {
	return id != "" && !strings.HasPrefix(id, ".") && !strings.ContainsAny(id, "/\\:\x00") && filepath.IsLocal(id) && strings.TrimSpace(id) == id
}

// SessionDir resolves a conversation's relative file links without starting
// an agent or creating or clearing its working directory.
func (m *Manager) SessionDir(thread string) string {
	path, _ := m.opt.Host.sessionDir(thread)
	return path
}

func (h Host) sessionDir(thread string) (string, error) {
	if !validThread(thread) || h.DataDir == "" {
		return "", errors.New("invalid ACP sandbox")
	}
	return filepath.Abs(filepath.Join(h.DataDir, "agent", "sandbox", thread))
}

// Empty working directories and disabled ACP client capabilities minimize
// incidental access. They do not constitute an OS security boundary.
func (h Host) sandbox(thread string) (string, error) {
	path, err := h.sessionDir(thread)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err = root.RemoveAll(thread); err != nil {
		return "", err
	}
	if err = root.Mkdir(thread, 0700); err != nil {
		return "", err
	}
	return path, nil
}
