// Surface: L3 actual beeplayer-cli proxy and offline stdio peers.
package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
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
)

type proxyServer struct {
	Command string
	Args    []string
	Env     []struct{ Name, Value string }
}

func TestMain(m *testing.M) {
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
	var proxy proxyServer
	enc := json.NewEncoder(os.Stdout)
	for scanner := bufio.NewScanner(os.Stdin); scanner.Scan(); {
		var q struct {
			ID     int
			Method string
			Params struct {
				MCPServers      []proxyServer
				Name, SessionID string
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
			if len(q.Params.MCPServers) != 1 {
				os.Exit(3)
			}
			proxy = q.Params.MCPServers[0]
			result = object{"sessionId": "lesson-session"}
		case "session/prompt":
			post := func(kind, text string) {
				enc.Encode(object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": q.Params.SessionID, "update": object{"sessionUpdate": kind, "content": object{"type": "text", "text": text}}}})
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
			result = object{"content": []any{object{"type": "text", "text": "written"}}}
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
	for i, method := range []string{"initialize", "tools/list", "tools/call", "tools/call"} {
		args := object{}
		if i >= 2 {
			args = object{"name": []string{"read_transcript", "get_chapters"}[i-2], "arguments": object{}}
		}
		send.Encode(object{"jsonrpc": "2.0", "id": i + 1, "method": method, "params": args})
		var reply struct{ Result json.RawMessage }
		if read.Decode(&reply) != nil || len(reply.Result) == 0 {
			os.Exit(10)
		}
		if !strings.Contains(string(reply.Result), []string{"protocolVersion", "read_transcript", "Hello viewer", "Introduction"}[i]) {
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

func TestAgentACPProxy(t *testing.T) {
	t.Run("user runs native tools from a CLI and closes the player", func(t *testing.T) {
		// Given the actual CLI and a local protocol peer discovered as Gemini
		dir := t.TempDir()
		exe, err := os.Executable()
		noError(t, err)
		bin := filepath.Join(dir, "beeplayer-cli")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../cmd/beeplayer-cli")
		build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOSUMDB=off")
		if b, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build CLI: %v: %s", err, b)
		}
		s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: bin, Host: acpcli.Host{Home: dir, LookPath: func(name, path string) (string, error) {
			if name == "gemini" {
				return exe, nil
			}
			return "", exec.ErrNotFound
		}}})
		ctx := t.Context()
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, Enabled: true}, ""))
		th, err := s.EnsureSkillThread(ctx, "video", "overview")
		noError(t, err)
		// When the adapter invokes both tools through the authenticated proxy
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
		if saved.ACPSessionID != "lesson-session" || saved.Usage.ReasoningTokens != 2 || len(saved.Tools) != 2 || saved.Tools[0].Name != "read_transcript" || saved.Tools[1].Name != "get_chapters" || msg.Thinking != "Checking chapters" || !strings.Contains(stringify(msg.Parts), "[00:00] Hello viewer") {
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
			} else if err != nil || string(data) != "Lesson" || !strings.Contains(stringify(msg.Parts), "written") {
				t.Fatal(err, msg)
			}
			noError(t, s.Close())
			id, err := os.ReadFile(file + ".pid")
			noError(t, err)
			requireStopped(t, string(id))
		})
	}
}
