// Surface: Agent service, SQLite, ACP JSON-RPC over real stdio.
// Adapted from Alma acpsession/{g_compactguard,fullstream,turnguard}_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

// This peer keeps the active window separate from BeePlayer's local history.
// A saturated peer accepts only its advertised command until it is compacted.
func serveLifecycleACP() {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	sid := fmt.Sprint(os.Getpid())
	used, waiting := 0, 0
	command := ""
	refuse := false
	emit := func(u object) {
		out.Encode(object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": sid, "update": u}})
	}
	say := func(text string) {
		emit(object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": text}})
	}
	for {
		var q struct {
			ID     int
			Method string
			Params struct {
				SessionID string
				Prompt    []struct{ Text string }
			}
		}
		if in.Decode(&q) != nil {
			return
		}
		result := object{}
		switch q.Method {
		case "initialize":
			result = object{"protocolVersion": 1, "agentCapabilities": object{"loadSession": true}}
		case "session/new":
			result = object{"sessionId": sid}
		case "session/load":
			sid = q.Params.SessionID
			used = 95000
			command = "compact"
			result = object{"sessionId": sid}
		case "session/cancel":
			if waiting == 0 || sid != q.Params.SessionID {
				continue
			}
			q.ID, waiting = waiting, 0
			used = 500
			result = object{"stopReason": "cancelled"}
			os.WriteFile(filepath.Join(filepath.Dir(os.Args[0]), "cancelled"), []byte(sid), 0600)
		case "session/prompt":
			var b strings.Builder
			for _, p := range q.Params.Prompt {
				b.WriteString(p.Text)
			}
			text := b.String()
			result = object{"stopReason": "end_turn"}
			switch {
			case command != "" && text == "/"+command:
				if refuse {
					result = object{"stopReason": "refusal"}
					break
				}
				used = 400
				say("internal maintenance")
			case used >= 90000:
				say("saturated")
			case strings.Contains(text, "WindowNext"):
				if used == 400 {
					say("compacted")
				} else if strings.Contains(text, "WindowStart") {
					say("bounded replay")
				} else {
					say("reused")
				}
			case strings.Contains(text, "WindowStart"):
				used = 95000
				refuse = strings.Contains(text, "refuse")
				if strings.Contains(text, "below") {
					used = 89999
				}
				if strings.Contains(text, "boundary") {
					used = 90000
				}
				for _, cmd := range []string{"compact", "compress"} {
					if strings.Contains(text, "command="+cmd) {
						command = cmd
						emit(object{"sessionUpdate": "available_commands_update", "availableCommands": []object{{"name": cmd, "description": "compact current chat"}}})
					}
				}
				say("first answer")
			case strings.Contains(text, "PeerStop="):
				reason := strings.Fields(strings.SplitN(text, "PeerStop=", 2)[1])[0]
				result = object{"stopReason": reason}
				say("partial answer")
			case strings.Contains(text, "ToolUpdates"):
				emit(object{"sessionUpdate": "tool_call", "toolCallId": "one", "title": "Web search", "status": "in_progress", "rawInput": object{"query": "films"}})
				for i := 1; i <= 5; i++ {
					emit(object{"sessionUpdate": "tool_call_update", "toolCallId": "one", "title": "Web search", "status": "completed", "rawOutput": fmt.Sprintf("version-%d", i)})
				}
				if strings.Contains(text, "ToolUpdatesOpen") {
					emit(object{"sessionUpdate": "tool_call", "toolCallId": "one", "title": "Web search", "status": "in_progress", "rawInput": object{"query": "unanswered"}})
				}
				if strings.Contains(text, "ToolUpdatesReuse") {
					emit(object{"sessionUpdate": "tool_call", "toolCallId": "one", "title": "Web search", "status": "in_progress", "rawInput": object{"query": "more films"}})
					emit(object{"sessionUpdate": "tool_call_update", "toolCallId": "one", "status": "completed", "rawOutput": "next result"})
				}
				say("finished")
			case strings.Contains(text, "WaitUntilStopped"):
				waiting = q.ID
				say("working")
				continue
			default:
				say("ready")
			}
			emit(object{"sessionUpdate": "usage_update", "used": used, "size": 100000})
		}
		out.Encode(object{"jsonrpc": "2.0", "id": q.ID, "result": result})
	}
}

func lifecycleChat(t *testing.T) (*Service, string, string) {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	exe, err := os.Executable()
	noError(t, err)
	peer := filepath.Join(dir, "codex-lifecycle-fixture")
	if runtime.GOOS == "windows" {
		peer += ".exe"
	}
	noError(t, os.Link(exe, peer))
	s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
	window := 100000
	noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-codex", Kind: harness.ProviderACPCLI, CLICommand: peer, Enabled: true, Caps: harness.CapabilityOverrides{ContextWindow: &window}}, ""))
	th, err := s.CreateThread(ctx, "beeplayer:home", "Lifecycle")
	noError(t, err)
	return s, th.ID, dir
}

func TestAgentACPLifecycle(t *testing.T) {
	for _, tc := range []struct{ scenario, request, answer string }{
		{"compacts a full session before sending the next question", "command=compact", "compacted"},
		{"compresses at the exact threshold", "boundary command=compress", "compacted"},
		{"keeps the session when below the threshold", "below command=compact", "reused"},
		{"resumes with the stored window after a restart", "restart command=compact", "compacted"},
		{"gets a fresh replay after the command fails", "refuse command=compact", "bounded replay"},
		{"gets a fresh replay when no command is available", "none", "bounded replay"},
	} {
		t.Run("user "+tc.scenario, func(t *testing.T) {
			// Given a short local exchange and the peer's measured usage.
			s, id, _ := lifecycleChat(t)
			first := complete(t, s, SendRequest{ThreadID: id, Text: "WindowStart " + tc.request}, nil)
			if strings.Contains(tc.request, "restart") {
				s.ACP.Forget(id)
			}
			// When asking another question.
			second := complete(t, s, SendRequest{ThreadID: id, Text: "WindowNext"}, nil)
			msg, err := s.Store.GetMessage(t.Context(), second.MessageID)
			noError(t, err)
			// Then only the user's answer is stored and an unsupported peer was not resumed.
			if msg.Text != tc.answer || (second.ACPSessionID != first.ACPSessionID) != (tc.answer == "bounded replay") {
				t.Fatalf("answer %q, same session %v", msg.Text, second.ACPSessionID == first.ACPSessionID)
			}
			if first.ContextStatus == nil || first.ContextStatus.EstimatedTokens != first.Usage.InputTokens {
				t.Fatalf("peer usage %d, status %+v", first.Usage.InputTokens, first.ContextStatus)
			}
		})
	}
	t.Run("user sees only the final tool result after repeated terminal notifications", func(t *testing.T) {
		// Given an agent that reports successive versions for one call.
		s, id, _ := lifecycleChat(t)
		// When the result is read back from storage.
		run := complete(t, s, SendRequest{ThreadID: id, Text: "ToolUpdates"}, nil)
		msg, err := s.Store.GetMessage(t.Context(), run.MessageID)
		noError(t, err)
		// Then exactly one final result remains.
		var outputs []any
		for _, p := range msg.Parts {
			if p.Type == harness.PartToolResult {
				outputs = append(outputs, p.Output)
			}
		}
		if len(run.Tools) != 1 || len(outputs) != 1 || outputs[0] != "version-5" {
			t.Fatalf("tools %d results %v", len(run.Tools), outputs)
		}
	})
	t.Run("user can inspect separate calls even if the agent reuses a tool ID", func(t *testing.T) {
		// Given an adapter that reuses an ID for the next invocation and across turns.
		s, id, _ := lifecycleChat(t)
		for range 2 {
			// When both calls report their final results.
			r := complete(t, s, SendRequest{ThreadID: id, Text: "ToolUpdatesReuse"}, nil)
			msg, err := s.Store.GetMessage(t.Context(), r.MessageID)
			noError(t, err)
			// Then each call keeps only its own last update and numbering resets per turn.
			outputs := map[string]any{}
			for _, p := range msg.Parts {
				if p.Type == harness.PartToolResult {
					outputs[p.ToolCallID] = p.Output
				}
			}
			if len(r.Tools) != 2 || len(outputs) != 2 || outputs["one"] != "version-5" || outputs["one_dup_1"] != "next result" {
				t.Fatalf("got %d tools and %v", len(r.Tools), outputs)
			}
		}
	})
	t.Run("user sees an unfinished tool instead of an earlier result with the same ID", func(t *testing.T) {
		// Given a CLI that starts another tool and omits its terminal update.
		s, id, _ := lifecycleChat(t)
		// When the CLI ends its reply.
		run := complete(t, s, SendRequest{ThreadID: id, Text: "ToolUpdatesOpen"}, nil)
		msg, err := s.Store.GetMessage(t.Context(), run.MessageID)
		noError(t, err)
		// Then the new call gets its own explicit error and retains no stale output.
		for _, part := range msg.Parts {
			if part.Type == harness.PartToolResult && part.ToolCallID == "one_dup_1" {
				if !part.IsError || !strings.Contains(part.ErrorText, "No result was recorded") {
					t.Fatalf("stale output %v", part.Output)
				}
				return
			}
		}
		t.Fatal("missing terminal tool error")
	})
	for reason, code := range map[string]string{"max_tokens": "output_length", "max_turn_requests": "incomplete_reply", "refusal": "content_filter", "cancelled": "aborted"} {
		t.Run("user can recover a partial ACP reply ending in "+reason, func(t *testing.T) {
			// Given a peer that returned text before it stopped.
			s, id, _ := lifecycleChat(t)
			done := make(chan harness.Run, 1)
			defer s.Subscribe(func(e harness.Event) {
				if e.Patch != nil && e.Patch.Run != nil && e.Patch.Run.Status != harness.RunRunning {
					done <- *e.Patch.Run
				}
			})()
			// When the user asks for a full reply.
			_, err := s.Send(t.Context(), SendRequest{ThreadID: id, Text: "PeerStop=" + reason})
			noError(t, err)
			// Then the original partial text and the precise failure status survive.
			select {
			case r := <-done:
				msg, err := s.Store.GetMessage(t.Context(), r.MessageID)
				noError(t, err)
				want := harness.RunError
				if reason == "cancelled" {
					want = harness.RunAborted
				}
				if r.Status != want || r.ErrorCode != code || msg.Text != "partial answer" {
					t.Fatalf("status=%v code=%s reply=%q", r.Status, r.ErrorCode, msg.Text)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no terminal state")
			}
		})
	}
	t.Run("user stops a running prompt cooperatively", func(t *testing.T) {
		// Given an ACP worker holding a prompt open.
		s, id, dir := lifecycleChat(t)
		events := make(chan harness.Event, 64)
		defer s.Subscribe(func(e harness.Event) { events <- e })()
		r, err := s.Send(t.Context(), SendRequest{ThreadID: id, Text: "WaitUntilStopped"})
		noError(t, err)
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case <-deadline.C:
				t.Fatal("cancel did not settle")
			case ev := <-events:
				if ev.RunID != r.ID || ev.Patch == nil || ev.Patch.Run == nil {
					continue
				}
				// When stopping after seeing partial output.
				if ev.Patch.Run.Status == harness.RunRunning {
					for _, m := range ev.Patch.Messages {
						if m.Text == "working" {
							s.Abort(id)
						}
					}
					continue
				}
				// Then the peer received cancellation for this session and the user sees an aborted run.
				data, err := os.ReadFile(filepath.Join(dir, "cancelled"))
				noError(t, err)
				if string(data) != ev.Patch.Run.ACPSessionID || ev.Patch.Run.Status != harness.RunAborted {
					t.Fatalf("status %s", ev.Patch.Run.Status)
				}
				return
			}
		}
	})
}
