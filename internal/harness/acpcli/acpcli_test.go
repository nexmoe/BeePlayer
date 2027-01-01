// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Surface: L2 offline ACP and authenticated tool proxy.
package acpcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

func fixture(t *testing.T, path, text string) string {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(text), 0700); e != nil {
		t.Fatal(e)
	}
	return path
}

func host(t *testing.T) Host {
	d := t.TempDir()
	env := map[string]string{"HOME": d, "PATH": filepath.Join(d, "usr"), "CODEX_HOME": filepath.Join(d, "codex"), "HTTPS_PROXY": "http://localhost:1234"}
	return Host{Home: d, DataDir: d, Getenv: func(k string) string { return env[k] }, Environ: func() []string {
		return append(os.Environ(), "BEEPLAYER_VFS_PASSWORD=private", "BYOK_API_KEY=private", "OPENAI_API_KEY=secret", "HTTPS_PROXY=http://localhost:1234", "CODEX_HOME="+env["CODEX_HOME"])
	},
		LookPath: func(name, path string) (string, error) {
			for _, dir := range filepath.SplitList(path) {
				if rel, err := filepath.Rel(d, dir); err != nil || !filepath.IsLocal(rel) {
					continue
				}
				p := filepath.Join(dir, name)
				if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() {
					return p, nil
				}
			}
			return "", exec.ErrNotFound
		},
		ExecProbe: func(ctx context.Context, bin string, args, env []string) ([]byte, error) {
			if slices.Equal(args, []string{"--version"}) {
				return os.ReadFile(bin)
			}
			if slices.Equal(args, []string{"login", "status"}) {
				return []byte("Logged in using ChatGPT"), nil
			}
			return nil, exec.ErrNotFound
		}}
}

func TestDiscovery(t *testing.T) {
	// user opens AI settings from Finder and sees the CLI installed outside PATH
	// Given two Codex installations and an otherwise empty path
	h := host(t)
	first := fixture(t, filepath.Join(h.Home, ".local", "bin", "codex"), "1.2.3")
	fixture(t, filepath.Join(h.Home, "bin", "codex"), "0.0.1")
	// When discovering CLIs
	found := h.DiscoverCLIs(t.Context())
	// Then PATH precedence, login and provider IDs survive
	if len(found) != 5 || found[0].ID != "cli-codex" || found[0].Path != first || found[0].Version != "1.2.3" || found[0].Login != "authenticated" {
		t.Fatal(found)
	}
	for _, dir := range []string{".claude/local", ".bun/bin", ".cargo/bin", ".npm-global/bin"} {
		if !strings.Contains(h.AugmentedPath(), filepath.FromSlash(dir)) {
			t.Fatal(dir)
		}
	}
	h.GOOS = "windows"
	h.Getenv = func(k string) string {
		return map[string]string{"APPDATA": `C:\Roaming`, "LOCALAPPDATA": `C:\Local`}[k]
	}
	if p := h.AugmentedPath(); !strings.Contains(p, `C:\Roaming\npm`) || !strings.Contains(p, `C:\Local`) {
		t.Fatal(p)
	}
}

func TestCatalog(t *testing.T) {
	// user sees reasoning and speed choices from the selected Codex profile
	// Given unrelated profile entries, a root override, and an active profile
	h := host(t)
	dir := h.Getenv("CODEX_HOME")
	fixture(t, filepath.Join(dir, "config.toml"), `profile = "team" # active
model_catalog_json = "root.json"
[profiles.personal]
model_catalog_json="other.json"
[profiles.'team']
model_catalog_json = 'team/catalog.json'
[profiles.last]
model_catalog_json="last.json"`)
	file := fixture(t, filepath.Join(dir, "team", "catalog.json"), `{"models":[{"slug":"primary","supported_reasoning_levels":[{"effort":"low"},"high","max"],"additional_speed_tiers":["fast","ultrafast"]},{"slug":"basic","service_tiers":[{"id":"priority"}]}]}`)
	fixture(t, filepath.Join(dir, "models_cache.json"), `{"models":[{"slug":"cached","service_tiers":[{"id":"priority"},{"id":"ultrafast"}]}]}`)
	// When the selected catalog is present
	models, e := h.ProbeModels(t.Context(), "cli-codex")
	if e != nil || len(models) != 2 || !slices.Equal(models[0].ThinkingEffort, []string{"low", "high", "max"}) || !models[0].Fast || !models[0].Ultrafast || !models[1].Fast || models[1].Ultrafast {
		t.Fatal(models, e)
	}
	// Then a missing override falls back to models_cache.json
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	models, e = h.ProbeModels(t.Context(), "cli-codex")
	if e != nil || len(models) != 1 || models[0].ID != "cached" || !models[0].Ultrafast {
		t.Fatal(models, e)
	}
}

func TestDeprecatedAdapter(t *testing.T) {
	// user with a deprecated adapter falls back to the maintained npm package
	// Given an old shim, a symlink and a Windows executable
	h := host(t)
	old := fixture(t, filepath.Join(h.Home, "@zed-industries", "codex-acp", "bin", "codex-acp.exe"), "MZ")
	shim := fixture(t, filepath.Join(h.Home, "bin", "codex-acp"), `node "%dp0%\node_modules\@zed-industries\codex-acp\app.js"`)
	link := filepath.Join(h.Home, "link")
	if e := os.Symlink(old, link); e == nil && !IsLegacyCodexAcp(link) {
		t.Fatal("missed legacy link")
	}
	if !IsLegacyCodexAcp(old) || !IsLegacyCodexAcp(shim) {
		t.Fatal("missed deprecated adapter")
	}
	// When no other executable is available
	if _, e := h.ResolveLaunch(t.Context(), "cli-codex"); e == nil || !strings.Contains(e.Error(), "npm install -g @agentclientprotocol/codex-acp") {
		t.Fatal(e)
	}
	fixture(t, filepath.Join(h.Home, "bin", "npx"), "npx")
	// Then npx uses a private cache and the replacement package
	l, e := h.ResolveLaunch(t.Context(), "cli-codex")
	if e != nil || !slices.Equal(l.Args, []string{"-y", "@agentclientprotocol/codex-acp@latest"}) || !slices.Contains(l.Env, "npm_config_cache="+filepath.Join(h.Home, "agent", "npm-cache")) {
		t.Fatal(l.Args, e)
	}
}

func TestClaudeAndAgy(t *testing.T) {
	// user runs a compatible Claude and skips the desktop IDE launcher
	// Given an installed adapter and several versions of the user binary
	h := host(t)
	fixture(t, filepath.Join(h.Home, "bin", "acp-extension-claude"), "adapter")
	for _, v := range []string{"2.1.9", "unknown", "2.1.197-beta.1", "2.1.200 (Claude Code)", "3.0.0"} {
		bin := fixture(t, filepath.Join(h.Home, ".claude", "local", "claude"), v)
		l, err := h.ResolveLaunch(t.Context(), "cli-claude")
		want := v == "2.1.200 (Claude Code)" || v == "3.0.0"
		if err != nil || slices.Contains(l.Env, "CLAUDE_CODE_EXECUTABLE="+bin) != want {
			t.Fatal(v, err)
		}
	}
	// When the IDE is ahead of the native agy executable
	fixture(t, filepath.Join(h.Home, ".local", "bin", "agy"), "#!/bin/bash\nELECTRON_RUN_AS_NODE=1 exec cli.js")
	if path := h.ResolveAgyCliPath(); path != "" {
		t.Fatal(path)
	}
	bin := fixture(t, filepath.Join(h.Home, "bin", "agy"), "\x7fELF")
	// Then the adapter is pinned to the native executable
	if got := h.AgyLaunchOverrides()["AGY_BIN"]; got != bin {
		t.Fatal(got)
	}
}

type proxyConfig struct {
	Command string
	Args    []string
	Env     []struct{ Name, Value string }
}

func invokeProxy(p proxyConfig) (string, int) {
	if len(p.Args) != 2 || p.Args[0] != "--mcp-proxy" || len(p.Env) != 1 || p.Env[0].Name != acp.ToolProxyTokenEnv {
		panic("proxy configuration")
	}
	cmd := exec.Command(p.Command, p.Args...)
	cmd.Env = append(os.Environ(), p.Env[0].Name+"="+p.Env[0].Value)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		panic(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		panic(err)
	}
	if err = cmd.Start(); err != nil {
		panic(err)
	}
	dec := json.NewDecoder(stdout)
	for i, q := range []string{
		`{"id":1,"jsonrpc":"2.0","method":"initialize","params":{}}`,
		`{"id":2,"jsonrpc":"2.0","method":"tools/list"}`,
		`{"id":3,"jsonrpc":"2.0","method":"tools/call","params":{"name":"read_transcript","arguments":{"start":42}}}`,
	} {
		fmt.Fprintln(stdin, q)
		var reply struct{ Result json.RawMessage }
		if dec.Decode(&reply) != nil || reply.Result == nil {
			panic("proxy did not reply")
		}
		if i == 1 && !strings.Contains(string(reply.Result), "read_transcript") {
			panic("missing tool")
		}
		if i == 2 {
			var res struct{ Content []struct{ Text string } }
			if json.Unmarshal(reply.Result, &res) != nil || len(res.Content) != 1 {
				panic("bad response")
			}
			// Keep the proxy alive. Its parent and the manager must clean it up.
			return res.Content[0].Text, cmd.Process.Pid
		}
	}
	panic("missing proxy result")
}

func fakeAgent() {
	if os.Getenv("BEEPLAYER_VFS_PASSWORD") != "" || os.Getenv("BYOK_API_KEY") != "" || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("CODEX_HOME") == "" || os.Getenv("HTTPS_PROXY") != "http://localhost:1234" {
		panic("unsafe environment")
	}
	var proxy proxyConfig
	enc := json.NewEncoder(os.Stdout)
	for s := bufio.NewScanner(os.Stdin); s.Scan(); {
		var q struct {
			ID     int
			Method string
			Params struct {
				Cwd, SessionID, ConfigID, Value string
				MCPServers                      []proxyConfig
				ClientCapabilities              map[string]any
			}
		}
		if json.Unmarshal(s.Bytes(), &q) != nil {
			panic("invalid ACP")
		}
		var result any
		switch q.Method {
		case "initialize":
			caps := q.Params.ClientCapabilities
			if caps["fs"] != false || caps["terminal"] != false {
				panic("capabilities")
			}
			result = json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`)
		case "session/new", "session/resume":
			files, err := os.ReadDir(".")
			if err != nil || len(files) != 0 || !filepath.IsAbs(q.Params.Cwd) {
				panic("sandbox")
			}
			if q.Method == "session/resume" && q.Params.SessionID != "transcript-session" {
				panic("wrong resume")
			}
			if len(q.Params.MCPServers) > 0 {
				proxy = q.Params.MCPServers[0]
				if filepath.Base(q.Params.Cwd) == "echo-config" {
					enc.Encode(jsjson.Obj("jsonrpc", "2.0", "id", q.ID, "error", jsjson.Obj("code", -32602, "message", "invalid token "+proxy.Env[0].Value)))
					continue
				}
			}
			result = json.RawMessage(`{"sessionId":"transcript-session","configOptions":[{"category":"model","id":"model-select","currentValue":"m1","options":[{"options":[{"value":"m1","name":"Demo"},{"value":"m2","name":"Other"}]}]},{"category":"thought_level","options":[{"value":"high"}]}]}`)
		case "session/set_config_option":
			if q.Params.ConfigID != "model-select" || q.Params.Value != "m2" {
				panic("unexpected model switch")
			}
			result = json.RawMessage(`{"configOptions":[]}`)
		case "session/prompt":
			text, pid := invokeProxy(proxy)
			update := jsjson.Obj("sessionUpdate", "agent_message_chunk", "content", jsjson.Obj("type", "text", "text", fmt.Sprintf("%s|%d|%s", text, pid, proxy.Args[1])))
			enc.Encode(jsjson.Obj("jsonrpc", "2.0", "method", "session/update", "params", jsjson.Obj("sessionId", q.Params.SessionID, "update", update)))
			result = map[string]string{"stopReason": "end_turn"}
		default:
			panic("unexpected ACP request")
		}
		enc.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": result})
	}
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version":
			if os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("CODEX_HOME") == "" {
				os.Exit(2)
			}
			fmt.Fprintln(os.Stderr, "CLI v1.12.7")
			os.Exit(0)
		case "--experimental-acp":
			fakeAgent()
			os.Exit(0)
		case "-y":
			if _, e := os.Stat(filepath.Join(os.Getenv("npm_config_cache"), "corrupt")); e == nil {
				os.Exit(3)
			}
			fakeAgent()
			os.Exit(0)
		case "--mcp-proxy":
			port, _ := strconv.Atoi(os.Args[2])
			if acp.RunToolProxyRuntime(context.Background(), port, os.Getenv(acp.ToolProxyTokenEnv), "test", os.Stdin, os.Stdout) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

func fakeHost(t *testing.T, command string) (Host, string) {
	h := host(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.LookPath = func(name, path string) (string, error) {
		if name == command {
			return exe, nil
		}
		return "", exec.ErrNotFound
	}
	return h, exe
}

func exited(t *testing.T, pid int) {
	t.Helper()
	if pid <= 0 {
		t.Fatal("missing pid")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	defer p.Release()
	if runtime.GOOS == "windows" {
		done := make(chan struct{})
		go func() { p.Wait(); close(done) }()
		select {
		case <-done:
			return
		case <-time.After(5 * time.Second):
			t.Fatal("child still running", pid)
		}
	}
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		if err = p.Signal(syscall.Signal(0)); errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("child still running", pid)
}

func TestProxyHandshakeRedaction(t *testing.T) {
	// A failing adapter echoes the session credential before Acquire returns.
	h, exe := fakeHost(t, "gemini")
	m := NewManager(Options{Host: h, CLIBin: exe, Tools: func(string) []acp.Tool {
		return []acp.Tool{{Name: "read_transcript"}}
	}})
	defer m.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := m.Acquire(ctx, "echo-config", "cli-gemini", ""); err == nil || !strings.Contains(err.Error(), "invalid token [REDACTED]") {
		t.Fatal("expected a sanitized session error")
	}
}

func TestProxyLifecycle(t *testing.T) {
	// user reads transcript data from a CLI and resumes after five minutes idle
	// Given a real agent process and the BeePlayer proxy runtime as its child
	h, exe := fakeHost(t, "gemini")
	now := time.Unix(1000, 0)
	ticks := make(chan time.Time)
	tool := acp.Tool{Name: "read_transcript", Execute: func(v any, _ ai.ToolExecutionOptions) (any, error) {
		if jsjson.MarshalString(v) != `{"start":42}` {
			return nil, errors.New("bad arguments")
		}
		return "Chapter four", nil
	}}
	m := NewManager(Options{Host: h, CLIBin: exe, Tools: func(thread string) []acp.Tool { return []acp.Tool{tool} }, Now: func() time.Time { return now }, Ticks: ticks})
	defer m.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	session, err := m.Acquire(ctx, "thread", "cli-gemini", "")
	if err != nil {
		t.Fatal(err)
	}
	pid := session.Model.AgentPID()
	// When prompting the agent, a tool result must traverse both subprocesses
	result, err := session.Model.DoGenerate(ctx, provider.CallOptions{Prompt: provider.Prompt{{Role: "user", Content: []provider.Part{{Type: "text", Text: "read"}}}}})
	if err != nil || len(result.Content) != 1 {
		t.Fatal(result, err)
	}
	parts := strings.Split(result.Content[0].Text, "|")
	if len(parts) != 3 || parts[0] != "Chapter four" {
		t.Fatal(parts)
	}
	child, _ := strconv.Atoi(parts[1])
	port, _ := strconv.Atoi(parts[2])
	err = acp.RunToolProxyRuntime(ctx, port, "wrong", "test", strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatal(err)
	}
	session.Release()
	again, err := m.Acquire(ctx, "thread", "cli-gemini", "")
	if err != nil || again.Model.AgentPID() != pid {
		t.Fatal("lost reuse", err)
	}
	again.Release()
	// Then the injected tick ends both children and the next turn resumes the saved ID
	ticks <- now.Add(5 * time.Minute)
	exited(t, pid)
	exited(t, child)
	next, err := m.Acquire(ctx, "thread", "cli-gemini", "")
	if err != nil || !next.Model.Resumed() || next.Model.SessionID() != "transcript-session" {
		t.Fatal("did not resume", err)
	}
	newPID := next.Model.AgentPID()
	m.Close()
	exited(t, newPID)
	if _, err = m.Acquire(ctx, "thread", "cli-gemini", ""); err == nil {
		t.Fatal("reopened closed pool")
	}
}

func TestNpxRecovery(t *testing.T) {
	// user can discover models after a corrupted isolated cache is purged
	// Given a corrupt npx cache and unrelated user files
	h, _ := fakeHost(t, "npx")
	fixture(t, filepath.Join(h.Home, "agent", "npm-cache", "corrupt"), "bad")
	other := fixture(t, filepath.Join(h.Home, ".npm", "keep"), "ok")
	// When probing the adapter
	models, err := h.ProbeModels(t.Context(), "cli-dsh")
	// Then exactly the isolated cache was purged and a fresh process answered
	if err != nil || len(models) != 2 || models[0].ID != "m1" || !slices.Equal(models[0].ThinkingEffort, []string{"high"}) || len(models[1].ThinkingEffort) != 0 {
		t.Fatal(models, err)
	}
	if _, err = os.Stat(other); err != nil {
		t.Fatal(err)
	}
}

func TestCancelActiveTurn(t *testing.T) {
	// user cancels a CLI turn while its transcript request is waiting for input
	// Given a live proxy tool with an in-flight request
	h, exe := fakeHost(t, "gemini")
	started, finished := make(chan struct{}), make(chan struct{})
	m := NewManager(Options{Host: h, CLIBin: exe, CancelGrace: 100 * time.Millisecond, Tools: func(string) []acp.Tool {
		return []acp.Tool{{Name: "read_transcript", Execute: func(_ any, o ai.ToolExecutionOptions) (any, error) {
			close(started)
			<-o.Ctx.Done()
			close(finished)
			return nil, o.Ctx.Err()
		}}}
	}})
	defer m.Close()
	ctx, timeout := context.WithTimeout(t.Context(), 10*time.Second)
	defer timeout()
	s, err := m.Acquire(ctx, "busy", "cli-gemini", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	pid := s.Model.AgentPID()
	if _, err = m.Acquire(ctx, "busy", "cli-gemini", ""); err == nil {
		t.Fatal("accepted interleaved turn")
	}
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.Model.DoGenerate(request, provider.CallOptions{}); result <- err }()
	// When cancelling an outstanding prompt
	select {
	case <-started:
	case e := <-result:
		t.Fatal("early exit", e)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	// Then the agent and proxy request settle, even if the agent ignores session/cancel
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("prompt hung")
	}
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("orphaned tool")
	}
	exited(t, pid)
}

func TestLaunchBoundaries(t *testing.T) {
	// user launches an installed agent from Finder with an isolated working directory
	// Given a stale sandbox and an adapter that reports two models
	h, _ := fakeHost(t, "gemini")
	m := NewManager(Options{Host: h})
	defer m.Close()
	fixture(t, filepath.Join(h.Home, "agent", "sandbox", "current", "stale"), "old")
	// When a thread is opened
	session, e := m.Acquire(t.Context(), "current", "cli-gemini", "m1")
	if e != nil {
		t.Fatal(e)
	}
	pid := session.Model.AgentPID()
	// Then no permission is granted by default and sibling paths are reserved
	permission, e := session.Model.Client().RequestPermission(t.Context(), jsjson.Obj("options", []any{jsjson.Obj("optionId", "allow")}))
	if e != nil || !strings.Contains(jsjson.MarshalString(permission), "cancelled") {
		t.Fatal(permission, e)
	}
	session.Release()
	next, e := m.Acquire(t.Context(), "current", "cli-gemini", "m2")
	if e != nil || next.Model.AgentPID() != pid || next.Model.CurrentModelID() != "m2" {
		t.Fatal("switching a model discarded the active conversation", e)
	}
	defer next.Release()
	for _, id := range []string{"", "../npm-cache", "a/b", "..", "/tmp"} {
		if _, e := m.Acquire(t.Context(), id, "cli-gemini", ""); e == nil {
			t.Fatal("accepted unsafe thread", id)
		}
	}
	if _, e := h.ResolveLaunch(t.Context(), "cli-invalid"); e == nil {
		t.Fatal("unknown agent accepted")
	}
}

func TestCatalogBackfill(t *testing.T) {
	// user keeps live model choices when a stale catalog also has reasoning settings
	// Given a catalog selected by a tilde-prefixed root setting
	h := host(t)
	fixture(t, filepath.Join(h.Home, ".codex", "config.toml"), "model_catalog_json = \"~/settings/catalog.json\"\n[other]\nmodel_catalog_json='wrong.json'")
	want := fixture(t, filepath.Join(h.Home, "settings", "catalog.json"), "{}")
	if got := CodexCatalogPath("", h.Home); got != want {
		t.Fatal(got)
	}
	live := []ModelInfo{{ID: "one", ThinkingEffort: []string{"high"}}, {ID: "two"}}
	// When backfilling current and unvisited models
	out := BackfillCodexCatalog(live, []ModelInfo{{ID: "two", ThinkingEffort: []string{"max"}}, {ID: "one", ThinkingEffort: []string{"low"}, Fast: true}})
	// Then ordering and live levels survive and only missing capabilities are added
	if len(out) != 2 || !out[0].Fast || out[0].ID != "one" || !slices.Equal(out[0].ThinkingEffort, []string{"high"}) || !slices.Equal(out[1].ThinkingEffort, []string{"max"}) || live[0].Fast {
		t.Fatal(out)
	}
}

func TestVersionProbe(t *testing.T) {
	// user sees the version even when the installed CLI prints it to stderr
	// Given a CLI with the default subprocess probe
	h, _ := fakeHost(t, "gemini")
	h.ExecProbe = nil
	// When opening the provider list
	results := h.DiscoverCLIs(t.Context())
	// Then the version is extracted from the filtered child process
	if len(results) != 5 || results[2].Version != "1.12.7" {
		t.Fatal(results)
	}
}

func TestAdapterFloor(t *testing.T) {
	// user keeps the bundled SDK executable when it is newer than the installed CLI
	// Given a local adapter with a higher floor than the fallback
	h := host(t)
	h.LookPath = nil
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	bin := filepath.Join(h.Home, "bin")
	fixture(t, filepath.Join(bin, "acp-extension-claude"+ext), "adapter")
	fixture(t, filepath.Join(bin, "node_modules", "@anthropic-ai", "claude-agent-sdk", "package.json"), `{"claudeCodeVersion":"2.2.0-rc.10"}`)
	path := fixture(t, filepath.Join(bin, "claude"+ext), "2.2.0-rc.9")
	// When checking a pre-release and then a final release
	l, err := h.ResolveLaunch(t.Context(), "cli-claude")
	if err != nil || slices.Contains(l.Env, "CLAUDE_CODE_EXECUTABLE="+path) {
		t.Fatal("older prerelease selected", err)
	}
	fixture(t, path, "2.2.0")
	l, err = h.ResolveLaunch(t.Context(), "cli-claude")
	// Then only the final release overrides the bundled version
	if err != nil || !slices.Contains(l.Env, "CLAUDE_CODE_EXECUTABLE="+path) {
		t.Fatal("newer release unavailable", err)
	}
}

func TestUnavailableAgent(t *testing.T) {
	// user gets an error for unavailable providers and can cancel discovery
	// Given a machine without adapters or model cache
	h := host(t)
	if _, err := h.ProbeModels(t.Context(), "cli-codex"); err == nil {
		t.Fatal("missing Codex")
	}
	if _, err := h.ResolveLaunch(t.Context(), "cli-agy"); err == nil || !strings.Contains(err.Error(), "native") {
		t.Fatal("missing native CLI", err)
	}
	m := NewManager(Options{Host: h, IdleTimeout: time.Hour})
	defer m.Close()
	if _, err := m.Acquire(t.Context(), "id", "cli-dsh", ""); err == nil {
		t.Fatal("missing DSH")
	}
	// When an installation exists but cannot start
	fixture(t, filepath.Join(h.Home, "bin", "dsh"), "invalid executable")
	if _, err := m.Acquire(t.Context(), "id", "cli-dsh", ""); err == nil {
		t.Fatal("broken DSH accepted")
	}
	// Then an interrupted probe can never launch another process
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Acquire(ctx, "id", "cli-dsh", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := h.ResolveLaunch(ctx, "cli-dsh"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := ProbeModels(ctx, "cli-codex"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := DiscoverCLIs(ctx); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestNativeAdapterPriority(t *testing.T) {
	// user runs the maintained adapter and a trusted wrapper despite stale launchers earlier on PATH
	// Given two adapter installations and a Homebrew agy wrapper
	h := host(t)
	fixture(t, filepath.Join(h.Home, ".local", "bin", "codex-acp"), "@zed-industries/codex-acp")
	good := fixture(t, filepath.Join(h.Home, "bin", "codex-acp"), "@agentclientprotocol/codex-acp")
	bin := fixture(t, filepath.Join(h.Home, "opt", "native"), "\x7fELF")
	wrapper := fixture(t, filepath.Join(h.Home, "bin", "agy"), "#!/bin/sh\nexec \""+bin+"\" \"$@\"")
	fixture(t, filepath.Join(h.Home, "bin", "agy-acp"), "adapter")
	// When resolving both installed agents
	l, e := h.ResolveLaunch(t.Context(), "cli-codex")
	if e != nil || l.Command != good || l.Npx {
		t.Fatal(l.Command, e)
	}
	// Then a native wrapper is accepted without launching the IDE
	l, e = h.ResolveLaunch(t.Context(), "cli-agy")
	if e != nil || !slices.Contains(l.Env, "AGY_BIN="+wrapper) {
		t.Fatal(l.Command, e)
	}
}

func TestInvalidCatalogEntries(t *testing.T) {
	// user still sees usable models when individual cache entries are malformed
	// Given a model cache with mixed entries and a failed local adapter
	h := host(t)
	fixture(t, filepath.Join(h.Home, "bin", "codex-acp"), "broken adapter")
	fixture(t, filepath.Join(h.Getenv("CODEX_HOME"), "models_cache.json"), `{"models":[null,"bad",{"slug":"usable","display_name":"Friendly","supported_reasoning_levels":[null,{"effort":"high"}]}]}`)
	// When probing the CLI
	models, e := h.ProbeModels(t.Context(), "cli-codex")
	// Then the cache restores only models with real IDs
	if e != nil || len(models) != 1 || models[0].Name != "Friendly" || !slices.Equal(models[0].ThinkingEffort, []string{"high"}) {
		t.Fatal(models, e)
	}
}

func TestLaunchPreservesExplicitProxy(t *testing.T) {
	h := host(t)
	h.Environ = func() []string { return []string{"NO_PROXY=internal.example"} }
	h.Getenv = func(key string) string {
		if key == "https_proxy" {
			return "http://explicit.example:8888"
		}
		return ""
	}
	h.SystemProxy = func([]string) map[string]string {
		t.Fatal("queried system settings with an explicit HTTPS proxy")
		return nil
	}
	fixture(t, filepath.Join(h.Home, "bin", "codex-acp"), "local adapter")
	l, err := h.ResolveLaunch(t.Context(), "cli-codex")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"HTTPS_PROXY=http://explicit.example:8888",
		"https_proxy=http://explicit.example:8888",
		"NO_PROXY=127.0.0.1,localhost,::1,internal.example",
		"no_proxy=127.0.0.1,localhost,::1,internal.example",
	}
	if h.GOOS == "windows" || runtime.GOOS == "windows" {
		// Windows names are case-insensitive, and MergeEnv may retain only
		// the spelling inherited from the parent.
		for i := range l.Env {
			l.Env[i] = strings.ToUpper(strings.SplitN(l.Env[i], "=", 2)[0]) + "=" + strings.SplitN(l.Env[i], "=", 2)[1]
		}
		want = []string{want[0], want[2]}
	}
	for _, entry := range want {
		if !slices.Contains(l.Env, entry) {
			t.Errorf("launch did not include %q", entry)
		}
	}
}

func TestResolveEffortUsesAlmaFallback(t *testing.T) {
	for _, tc := range []struct {
		level  string
		values []string
		want   string
	}{
		{"off", []string{"low", "default"}, "default"},
		{"off", []string{"default", "none"}, "none"},
		{"max", []string{"xhigh", "high"}, "xhigh"},
		{"medium", []string{"low", "high", "xhigh"}, "high"},
		{"", []string{"low", "xhigh"}, ""},
	} {
		if got := resolveEffort(tc.level, tc.values); got != tc.want {
			t.Errorf("effort %q for %q = %q, want %q", tc.level, tc.values, got, tc.want)
		}
	}
}
