// Surface: L3 actual beeplayer-cli proxy and offline stdio peers.
package agent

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
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
)

type proxyServer struct {
	Command string
	Args    []string
	Env     []struct{ Name, Value string }
}

func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "codex-lifecycle-fixture" {
		serveLifecycleACP()
		return
	}
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "codex-limit-fixture" {
		serveLengthLimitedACP()
		return
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--experimental-acp":
			runPeer(true)
			return
		case "--stdio-notes":
			runPeer(false)
			return
		}
	}
	os.Exit(m.Run())
}
func runPeer(isACP bool) {
	var dualLayout bool
	var proxy proxyServer
	var searched bool
	var linkPrompts int
	enc := json.NewEncoder(os.Stdout)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var q struct {
			ID     int
			Method string
			Params struct {
				MCPServers      []proxyServer
				Prompt          []struct{ Text string }
				Name, SessionID string
				Cwd             string
				Arguments       struct{ Title string }
			}
		}
		if json.Unmarshal(scanner.Bytes(), &q) != nil {
			os.Exit(2)
		}
		var result any
		switch q.Method {
		case "initialize":
			if isACP {
				result = object{"protocolVersion": 1, "agentCapabilities": object{}}
			} else {
				result = object{"protocolVersion": "2025-11-25", "capabilities": object{"tools": object{}}}
				if os.WriteFile(os.Args[2]+".pid", []byte(strconv.Itoa(os.Getpid())), 0600) != nil {
					os.Exit(2)
				}
			}
		case "notifications/initialized":
			continue
		case "session/new":
			switch {
			case len(q.Params.MCPServers) == 1:
				proxy = q.Params.MCPServers[0]
			case len(q.Params.MCPServers) == 0 && strings.HasPrefix(filepath.Base(q.Params.Cwd), "aux-"):
				proxy = proxyServer{}
			default:
				os.Exit(3)
			}
			result = object{"sessionId": "lesson-session"}
		case "session/prompt":
			post := func(kind, text string) {
				enc.Encode(object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": q.Params.SessionID, "update": object{"sessionUpdate": kind, "content": object{"type": "text", "text": text}}}})
			}
			postTool := func(id, name string, input object, output string) {
				for _, update := range []object{
					{"sessionUpdate": "tool_call", "toolCallId": id, "title": name, "status": "in_progress", "rawInput": input},
					{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": "completed", "rawOutput": output},
				} {
					enc.Encode(object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": q.Params.SessionID, "update": update}})
				}
			}
			if text, handled := rankACPToolFixture(stringify(q.Params.Prompt), proxy); handled {
				post("agent_message_chunk", text)
				result = object{"stopReason": "end_turn"}
				break
			}
			if strings.Contains(stringify(q.Params.Prompt), replayQuestionHead) {
				var replay strings.Builder
				for _, block := range q.Params.Prompt {
					replay.WriteString(block.Text)
				}
				prompt := replay.String()
				post("agent_message_chunk", stringify(replayObservation{
					PromptBytes:  len(prompt),
					CurrentWhole: strings.Contains(prompt, replayQuestion()),
					OldKept:      strings.Contains(prompt, "Replay question 0."),
					RecentKept:   strings.Contains(prompt, "Newest historical result"),
					SystemKept:   strings.Contains(prompt, "You are BeePlayer"),
					Omission:     strings.Contains(prompt, "left out to fit the context window"),
					Clipping:     strings.Contains(prompt, "characters left out"),
				}))
				result = object{"stopReason": "end_turn"}
				break
			}
			// A new prompt triggers another lookup even after a successful end_turn.
			if linkPrompts > 0 || strings.Contains(stringify(q.Params.Prompt), "Generate BeePlayer links") {
				linkPrompts++
				post("agent_message_chunk", "Checking links. ")
				lookup := func(id, title string) {
					args := object{"queries": []string{title}}
					req := object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": linkTool, "arguments": args}}
					port, _ := strconv.Atoi(proxy.Args[1])
					var reply strings.Builder
					err := acp.RunToolProxyRuntime(context.Background(), port, proxy.Env[0].Value, "test", strings.NewReader(stringify(req)), &reply)
					if err != nil || !strings.Contains(reply.String(), "beeplayer://search") {
						os.Exit(13)
					}
					if strings.Count(reply.String(), "beeplayer://search") != 1 {
						post("agent_message_chunk", "Duplicate link in tool result. ")
					}
					// CLI notifications mirror the call already recorded by the proxy.
					postTool(id, "mcp__beeplayer__"+linkTool, args, reply.String())
				}
				if linkPrompts == 1 {
					lookup("translated", "未来学大会")
				}
				lookup(fmt.Sprintf("original%d", linkPrompts), "The Congress")
				post("agent_message_chunk", "[The Congress](beeplayer://search?q=The+Congress)")
				result = object{"stopReason": "end_turn"}
				break
			}
			if strings.Contains(stringify(q.Params.Prompt), "Fail without details") {
				enc.Encode(object{"jsonrpc": "2.0", "id": q.ID, "error": object{"code": -32603, "message": "Internal error"}})
				continue
			}
			if strings.Contains(stringify(q.Params.Prompt), "Fail the ACP turn") {
				enc.Encode(object{"jsonrpc": "2.0", "id": q.ID, "error": object{
					"code": -32603, "message": "Internal error", "data": object{
						"details": "Rate limit exceeded for " + proxy.Env[0].Value + " (usage limit)",
					},
				}})
				continue
			}
			if searched {
				post("agent_message_chunk", "Another version of the same list.")
				result = object{"stopReason": "end_turn"}
				break
			}
			if strings.Contains(stringify(q.Params.Prompt), "Find a science fiction film") {
				searched = true
				post("agent_message_chunk", "Looking up ratings. ")
				postTool("search1", "Web search", object{"query": "science fiction"}, "Arrival")
				post("agent_message_chunk", "Arrival (2016).")
				result = object{"stopReason": "end_turn"}
				break
			}
			if strings.Contains(stringify(q.Params.Prompt), "Where am I?") {
				if !strings.Contains(stringify(q.Params.Prompt), "mcp__beeplayer_builtin__plugin_sources") {
					post("agent_message_chunk", "missing local tool guidance")
					result = object{"stopReason": "end_turn"}
					break
				}
				var pages []string
				for _, block := range q.Params.Prompt {
					if _, after, ok := strings.Cut(block.Text, "<page_context>"); ok {
						payload, _, _ := strings.Cut(after, "</page_context>")
						var page struct{ Page string }
						if json.Unmarshal([]byte(payload), &page) == nil {
							pages = append(pages, page.Page)
						}
					}
				}
				post("agent_message_chunk", fmt.Sprintf("%d|%s", os.Getpid(), strings.Join(pages, ",")))
				result = object{"stopReason": "end_turn"}
				break
			}
			if strings.Contains(stringify(q.Params.Prompt), "What subtitle layout do I prefer?") {
				layout := "unknown"
				if strings.Contains(stringify(q.Params.Prompt), "dual-language subtitles") {
					layout = "dual"
					dualLayout = true
				} else if dualLayout {
					layout = "stale"
				}
				post("agent_message_chunk", layout)
				result = object{"stopReason": "end_turn"}
				break
			}
			post("agent_thought_chunk", "Checking chapters")
			pid := callProxy(proxy)
			post("agent_message_chunk", fmt.Sprintf("Hello viewer in Introduction |%d|%d", os.Getpid(), pid))
			result = object{"stopReason": "end_turn", "usage": object{"inputTokens": 21, "outputTokens": 8, "thoughtTokens": 2}}
		case "tools/list":
			result = object{"tools": []any{object{"name": "save", "description": "Save a note", "inputSchema": object{"type": "object", "properties": object{"title": str}}}}}
		case "tools/call":
			if q.Params.Name != "save" || q.Params.Arguments.Title != "Lesson" {
				os.Exit(4)
			}
			if os.WriteFile(os.Args[2], []byte("Lesson"), 0600) != nil {
				os.Exit(5)
			}
			result = object{
				"content":           []any{object{"type": "text", "text": "written"}},
				"structuredContent": object{"savedTitle": q.Params.Arguments.Title},
			}
		default:
			os.Exit(6)
		}
		enc.Encode(object{"jsonrpc": "2.0", "id": q.ID, "result": result})
	}
}
func callProxy(p proxyServer) int {
	if len(p.Args) != 2 || p.Args[0] != "--mcp-proxy" || len(p.Env) != 1 || p.Env[0].Name != acp.ToolProxyTokenEnv || p.Env[0].Value == "" {
		os.Exit(7)
	}
	cmd := exec.Command(p.Command, p.Args...)
	cmd.Env = append(os.Environ(), p.Env[0].Name+"="+p.Env[0].Value)
	in, err := cmd.StdinPipe()
	if err != nil {
		os.Exit(8)
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		os.Exit(9)
	}
	send, read := json.NewEncoder(in), json.NewDecoder(out)
	chapterCall := object{"name": "CallMCPTool", "arguments": object{"name": "get_chapters", "arguments": object{}}}
	for i, step := range []struct {
		method string
		params object
		want   string
	}{
		{"initialize", object{}, "protocolVersion"},
		{"tools/list", object{}, "read_transcript"},
		{"tools/call", object{"name": "read_transcript", "arguments": object{}}, "Hello viewer"},
		{"tools/call", chapterCall, `"isError":true`},
		{"tools/call", object{"name": "ToolSearch", "arguments": object{"query": "get_chapters"}}, "schema"},
		{"tools/call", chapterCall, "Introduction"},
	} {
		send.Encode(object{"jsonrpc": "2.0", "id": i + 1, "method": step.method, "params": step.params})
		var reply struct{ Result json.RawMessage }
		if read.Decode(&reply) != nil || len(reply.Result) == 0 {
			os.Exit(10)
		}
		if step.method == "tools/list" {
			for _, name := range []string{"plugin_list", "plugin_sources", "source_list", "plugin_store_list"} {
				if !strings.Contains(string(reply.Result), "mcp__beeplayer_builtin__"+name) {
					os.Exit(12)
				}
			}
			if strings.Contains(string(reply.Result), `"name":"get_chapters"`) {
				os.Exit(12)
			}
		}
		if !strings.Contains(string(reply.Result), step.want) {
			os.Exit(11)
		}
	}
	// Keep the grandchild running until the service closes the process group.
	return cmd.Process.Pid
}

func requireStopped(t *testing.T, id string) {
	t.Helper()
	pid, err := strconv.Atoi(id)
	noError(t, err)
	if pid <= 0 {
		t.Fatal("invalid pid")
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	defer process.Release()
	if runtime.GOOS == "windows" {
		stopped := make(chan struct{})
		go func() { process.Wait(); close(stopped) }()
		select {
		case <-stopped:
			return
		case <-time.After(5 * time.Second):
			t.Fatal("child still running", pid)
		}
	}
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		err := process.Signal(syscall.Signal(0))
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("child still running", pid)
}

// Discovery uses the real desktop catalog, isolated from any running player.
func connectDesktopCatalog(t *testing.T, s *Service) {
	t.Helper()
	connectCatalogAt(t, s, filepath.Join(t.TempDir(), "unused.sock"))
}

func connectCatalogAt(t *testing.T, s *Service, endpoint string) {
	t.Helper()
	server, err := plugincmd.ListenMCPHTTP(0, "fixture-token", t.TempDir(), "test", ipc.Client{Endpoint: endpoint})
	noError(t, err)
	t.Cleanup(func() { noError(t, server.Close()) })
	noError(t, s.MCP.ConnectLoopback(t.Context(), harness.BeePlayerMCPServerID, server.URL(), "Bearer fixture-token"))
}

const linkTool = "mcp__beeplayer_builtin__media_links"

func TestAgentACPDetailedError(t *testing.T) {
	for _, tc := range []struct{ name, prompt, code, text string }{
		{"user sees the ACP cause without the proxy credential", "Fail the ACP turn", "rate_limit", "Internal error: Rate limit exceeded for [REDACTED] (usage limit)"},
		{"user sees an unclassified CLI failure without an invented network diagnosis", "Fail without details", "acp_error", "Internal error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a CLI that reports the real cause only in JSON-RPC error data.
			dir := t.TempDir()
			exe, err := os.Executable()
			noError(t, err)
			s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
			ctx := t.Context()
			noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
			th, err := s.CreateThread(ctx, "beeplayer:home", "Limit")
			noError(t, err)
			done := make(chan harness.Run, 1)
			cancel := s.Subscribe(func(ev harness.Event) {
				if ev.Patch != nil && ev.Patch.Run != nil && ev.Patch.Run.Status != harness.RunRunning {
					done <- *ev.Patch.Run
				}
			})
			defer cancel()
			// When a turn fails before returning any text.
			run, err := s.Send(ctx, SendRequest{ThreadID: th.ID, Text: tc.prompt})
			noError(t, err)
			select {
			case result := <-done:
				saved, err := s.Store.GetRun(ctx, run.ID)
				noError(t, err)
				// Then both the delivered and reopened error identify the cause safely.
				for _, r := range []harness.Run{result, saved} {
					if r.Status != harness.RunError || r.ErrorCode != tc.code || r.Error != tc.text {
						t.Fatalf("lost or unsafe CLI diagnostic, status=%s code=%s", r.Status, r.ErrorCode)
					}
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no terminal result")
			}
		})
	}
}

func TestAgentACPFinalAnswer(t *testing.T) {
	t.Run("user receives each lookup once in a single CLI turn", func(t *testing.T) {
		// Given a desktop catalog with a local fixture for the library search.
		dir := t.TempDir()
		exe, err := os.Executable()
		noError(t, err)
		s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}, MaxSteps: 10})
		socketDir := dir
		if runtime.GOOS != "windows" {
			// Unix socket paths are limited to 103 bytes on macOS.
			socketDir, err = os.MkdirTemp("/tmp", "bee-links-")
			noError(t, err)
			t.Cleanup(func() { os.RemoveAll(socketDir) })
		}
		endpoint := filepath.Join(socketDir, "ipc")
		server, err := ipc.Listen(endpoint, func(context.Context, ipc.OpenRequest, io.Reader) (ipc.Session, error) {
			return ipc.Session{}, errors.New("unexpected playback")
		})
		noError(t, err)
		t.Cleanup(func() { noError(t, server.Close()) })
		server.SetDevAuthPolicy(ipc.DevAuthPolicy{MCPServerEnabled: func() bool { return true }})
		noError(t, server.SetDevHandler(func(_ context.Context, req ipc.DevRequest) (ipc.DevResponse, ipc.DevStreamHandler) {
			if req.Method != "media_links" {
				t.Errorf("unexpected desktop method %s", req.Method)
			}
			return ipc.DevResponse{OK: true, Data: json.RawMessage(`{"results":[{"searchUrl":"beeplayer://search?q=The+Congress"}]}`)}, nil
		}))
		connectCatalogAt(t, s, endpoint)
		ctx := t.Context()
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
		th, err := s.CreateThread(ctx, "beeplayer:home", "")
		noError(t, err)
		noError(t, s.SetThreadPermissionMode(ctx, th.ID, harness.PermissionModeAuto))
		// When the CLI looks up both titles and finishes with a link.
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Generate BeePlayer links"}, nil)
		msg, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		// Then the two lookups survive, but the SDK never asks for another answer.
		var steps, results int
		for _, part := range msg.Parts {
			switch part.Type {
			case harness.PartStepStart:
				steps++
			case harness.PartToolResult:
				results++
				if part.IsError || part.ToolName != linkTool {
					t.Errorf("unexpected lookup %s %s", part.ToolName, part.ErrorText)
				}
				output := stringify(part.Output)
				if strings.Count(output, "beeplayer://search") != 1 || !strings.Contains(output, "structuredContent") {
					t.Errorf("expected one structured link per saved lookup, got %s", output)
				}
			}
		}
		if steps != 1 || results != 2 || len(run.Tools) != 2 || msg.Text != "Checking links. \n\n[The Congress](beeplayer://search?q=The+Congress)" {
			t.Errorf("got %d steps, %d results, %d links", steps, results, strings.Count(msg.Text, "beeplayer://"))
		}
	})
	t.Run("user gets one recommendation after a CLI search with the desktop tool catalog enabled", func(t *testing.T) {
		// Given a CLI that searches on its own while BeePlayer exposes on-demand tools.
		dir := t.TempDir()
		exe, err := os.Executable()
		noError(t, err)
		s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
		ctx := t.Context()
		connectDesktopCatalog(t, s)
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
		th, err := s.CreateThread(ctx, "beeplayer:home", "")
		noError(t, err)
		// When the CLI reports the tool result and ends its turn with a final answer.
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Find a science fiction film"}, nil)
		msg, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		// Then the progress and answer survive without a second list or a spurious tool failure.
		if msg.Text != "Looking up ratings. \n\nArrival (2016)." {
			t.Errorf("unexpected saved reply %q", msg.Text)
		}
		var results int
		for _, p := range msg.Parts {
			if p.Type == harness.PartToolResult {
				results++
				if p.IsError || p.ToolName != "Web search" {
					t.Errorf("unexpected search result %q %s", p.ToolName, p.ErrorText)
				}
			}
		}
		if results != 1 {
			t.Errorf("got %d search results, want one", results)
		}
	})
}

func TestAgentACPPageContext(t *testing.T) {
	t.Run("user changes page during a persistent CLI conversation", func(t *testing.T) {
		// Given a local ACP session without a video.
		dir := t.TempDir()
		exe, err := os.Executable()
		noError(t, err)
		s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
		ctx := t.Context()
		connectDesktopCatalog(t, s)
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
		th, err := s.CreateThread(ctx, "beeplayer:home", "")
		noError(t, err)
		// When a second turn is sent to the same process after navigating.
		var pid string
		for _, page := range []string{"home", "library"} {
			run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Where am I?", PageContext: stringify(object{"page": page})}, nil)
			msg, err := s.Store.GetMessage(ctx, run.MessageID)
			noError(t, err)
			// Then the peer receives only the current snapshot on both turns.
			process, got, _ := strings.Cut(msg.Text, "|")
			if process == "" || pid != "" && pid != process || got != page {
				t.Fatalf("process %s, page %s, reply %s", pid, page, msg.Text)
			}
			pid = process
		}
	})
}

func TestAgentACPProxy(t *testing.T) {
	for _, target := range []struct{ name, path string }{
		{"beeplayer-cli", "../../cmd/beeplayer-cli"},
		{"BeePlayer Dev", "../../cmd/beeplayer"},
	} {
		t.Run("user runs native tools through "+target.name+" and closes the player", func(t *testing.T) {
			// Given either packaged entry point and a local protocol peer discovered as Gemini
			dir := t.TempDir()
			exe, err := os.Executable()
			noError(t, err)
			bin := filepath.Join(dir, target.name)
			if runtime.GOOS == "windows" {
				bin += ".exe"
			}
			build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, target.path)
			build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOSUMDB=off")
			if b, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build CLI: %v: %s", err, b)
			}
			s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: bin, CallPlaybackMCP: plugincmd.CallScopedPlaybackMCP, Host: acpcli.Host{Home: dir, LookPath: func(name, path string) (string, error) {
				if name == "gemini" {
					return exe, nil
				}
				return "", exec.ErrNotFound
			}}})
			ctx := t.Context()
			connectDesktopCatalog(t, s)
			noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, Enabled: true}, ""))
			th, err := s.EnsureSkillThread(ctx, "video", "overview")
			noError(t, err)
			// When the adapter reads the transcript and discovers chapters through the authenticated proxy
			run := complete(t, s, SendRequest{ThreadID: th.ID, MediaContext: &videoFixture{}, Text: "Look at the video"}, nil)
			noError(t, s.Close())
			// Then the database retains the session, reasoning, transcript and chapter results
			store, err := harness.OpenStore(ctx, filepath.Join(dir, "agent", "agent.sqlite"))
			noError(t, err)
			defer store.Close()
			saved, err := store.GetRun(ctx, run.ID)
			noError(t, err)
			msg, err := store.GetMessage(ctx, saved.MessageID)
			noError(t, err)
			if saved.ACPSessionID != "lesson-session" || saved.Usage.ReasoningTokens != 2 ||
				len(saved.Tools) != 3 || saved.Tools[0].Name != "read_transcript" || saved.Tools[1].Name != "ToolSearch" ||
				saved.Tools[2].Name != "get_chapters" || msg.Thinking != "Checking chapters" ||
				!strings.Contains(stringify(msg.Parts), "[00:00] Hello viewer") {
				t.Fatal(saved, msg)
			}
			text := strings.Split(msg.Text, "|")
			if len(text) != 3 || text[0] != "Hello viewer in Introduction " {
				t.Fatal(msg.Text)
			}
			requireStopped(t, text[1])
			requireStopped(t, text[2])
		})
	}
}

func TestAgentMCP(t *testing.T) {
	for _, mode := range []string{"auto", "ask", "deny"} {
		t.Run("user controls an external note writer with "+mode, func(t *testing.T) {
			// Given an active stdio tool that persists a note to a private directory
			s := agentFor(t, Config{})
			ctx := t.Context()
			exe, err := os.Executable()
			noError(t, err)
			file := filepath.Join(t.TempDir(), "note")
			config := object{"mcpServers": object{"notes": object{"command": exe, "args": []string{"--stdio-notes", file}, "approvalMode": mode}}}
			noError(t, s.ImportMCPJSON(ctx, []byte(stringify(config))))
			exported, err := s.ExportMCPJSON(ctx)
			noError(t, err)
			if !strings.Contains(string(exported), mode) {
				t.Fatal("missing policy")
			}
			noError(t, s.ConnectMCP(ctx, "notes"))
			script(t, s, []action{{"mcp__notes__save", `{"title":"Lesson"}`}}, nil)
			th, err := s.CreateThread(ctx, "video", "")
			noError(t, err)
			// When a turn tries to write, only the ask policy may prompt
			prompted := false
			run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "Write a note"}, func(e harness.Event) {
				if e.Approval != nil {
					prompted = true
					noError(t, s.ResolveApproval(e.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow}))
				}
			})
			msg, err := s.Store.GetMessage(ctx, run.MessageID)
			noError(t, err)
			if prompted != (mode == "ask") || len(run.Tools) != 1 || msg.Parts[1].MCPServer != "notes" || msg.Parts[1].MCPTool != "save" {
				t.Fatal(mode, run, msg)
			}
			// Then a denied call cannot create the file and shutdown reaps the server
			data, err := os.ReadFile(file)
			if mode == "deny" {
				if !os.IsNotExist(err) || run.Tools[0].Status != harness.ToolDenied {
					t.Fatal("denied tool executed", err, run)
				}
			} else if err != nil || string(data) != "Lesson" || !strings.Contains(stringify(msg.Parts), "written") ||
				!strings.Contains(stringify(msg.Parts), `"savedTitle":"Lesson"`) {
				t.Fatal(err, msg)
			}
			noError(t, s.Close())
			id, err := os.ReadFile(file + ".pid")
			noError(t, err)
			requireStopped(t, string(id))
		})
	}
}
