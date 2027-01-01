// Surface: SQLite, local Codex ACP process, session loading and summarization.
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
	"unicode/utf8"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

const lengthRefusal = "Input exceeds the maximum length of 1048576 characters."

// This peer rejects a saturated remote session even if its latest
// session/prompt only contains a short question.
func serveLengthLimitedACP() {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var q struct {
			ID     int
			Method string
			Params struct {
				SessionID  string
				MCPServers []proxyServer
				Prompt     []struct{ Text string }
			}
		}
		if in.Decode(&q) != nil {
			return
		}
		var result any = object{}
		switch q.Method {
		case "initialize":
			result = object{"protocolVersion": 1, "agentCapabilities": object{"loadSession": true}}
		case "session/new":
			id := "fresh"
			if len(q.Params.MCPServers) == 0 {
				id = "summary"
			}
			result = object{"sessionId": id}
		case "session/load":
			result = object{"sessionId": q.Params.SessionID}
		case "session/prompt":
			var b strings.Builder
			for _, block := range q.Params.Prompt {
				b.WriteString(block.Text)
			}
			text, id := b.String(), q.Params.SessionID
			if strings.Contains(text, "ACPNotice") {
				emit := func(u object) {
					out.Encode(object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": id, "update": u}})
				}
				chunk := func(x string) {
					emit(object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": x}})
				}
				switch {
				case strings.Contains(text, "Usage"):
					emit(object{"sessionUpdate": "usage_update", "used": 95000, "size": 100000, "cost": object{"amount": 0.01}})
					chunk("actual")
					result = object{"stopReason": "end_turn", "usage": object{"inputTokens": 320000, "outputTokens": 300, "totalTokens": 320300}}
					break
				case strings.Contains(text, "Ask"):
					method := "elicitation/create"
					params := object{"sessionId": id, "mode": "form", "message": "Pick one", "toolCallId": "tc-9", "requestedSchema": object{"properties": object{"q": object{"title": "H", "description": "D", "enum": []string{"a", "b"}}}}}
					if strings.Contains(text, "AskLegacy") {
						method = "session/request_permission"
						params = object{"sessionId": id, "toolCall": object{"toolCallId": "tc-9", "title": "AskUserQuestion"},
							"options": []object{{"optionId": "unsafe", "kind": "allow_always", "name": "Always"}, {"optionId": "once", "kind": "allow_once", "name": "Once"}},
							"_meta":   object{"claudeCode": object{"askUserQuestion": object{"questions": []object{{"question": "Q", "header": "H", "options": []object{{"label": "a"}, {"label": "b"}}}}}}}}
					}
					out.Encode(object{"jsonrpc": "2.0", "method": method, "params": params, "id": 998})
					var reply struct {
						Error struct {
							Code    int
							Message string
						}
						Result any
					}
					if err := in.Decode(&reply); err != nil {
						return
					}
					chunk(fmt.Sprintf("Answer returned to CLI: %d %s %v", reply.Error.Code, reply.Error.Message, reply.Result))
				case strings.Contains(text, "TickOnly"):
					emit(object{"sessionUpdate": "tool_call_update", "toolCallId": "unseen_77", "status": "in_progress", "_meta": object{"claudeCode": object{"toolResponse": object{"elapsedTimeSeconds": 8}}}})
				case strings.Contains(text, "CompactFailure"):
					chunk("Looking up films")
					chunk("Compacting...")
					chunk("Compacting failed: too_few_groupsPrompt is too long")
				case strings.Contains(text, "Compact"):
					chunk("Compacting...")
					chunk("Compacting completed.")
				case strings.Contains(text, "Fail"):
					emit(object{"sessionUpdate": "tool_call", "toolCallId": "call_1", "title": "Search", "rawInput": object{"query": "abc"}, "status": "in_progress"})
					var failure any = object{"stderr": "boom", "stdout": "partial", "exit_code": 2}
					if strings.Contains(text, "Plain") {
						failure = "plain failure"
					}
					emit(object{"sessionUpdate": "tool_call_update", "toolCallId": "call_1", "rawOutput": failure, "status": "failed"})
				case strings.Contains(text, "TaskOnly"):
					emit(object{"sessionUpdate": "tool_call", "toolCallId": "job", "title": "Task", "rawInput": object{"description": "Find movie"}, "status": "in_progress"})
					emit(object{"sessionUpdate": "tool_call_update", "toolCallId": "job", "rawOutput": "launched", "status": "completed", "_meta": object{"claudeCode": object{"toolResponse": object{"isAsync": true, "taskId": "background-one"}}}})
				}
				if strings.Contains(text, "Usage") {
					break
				}
				if !strings.Contains(text, "CompactAlone") && !strings.Contains(text, "CompactFailure") {
					chunk("Actual answer")
				}
				if strings.Contains(text, "TaskOnly") {
					out.Encode(object{"jsonrpc": "2.0", "id": q.ID, "result": object{"stopReason": "end_turn"}})
					time.Sleep(125 * time.Millisecond)
					emit(object{"sessionUpdate": "tool_call_update", "toolCallId": "job", "status": "completed", "rawOutput": "Final child result"})
					continue
				}
				result = object{"stopReason": "end_turn"}
				break
			}
			answer := "The film is Arrival."
			if id == "summary" {
				answer = "## Active work\n- Original request: find a film\n- Hard facts (verbatim): film-7342\n\n## Context\nPrior film found."
			} else {
				f, err := os.OpenFile(filepath.Join(filepath.Dir(os.Args[0]), "attempts"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					os.Exit(4)
				}
				fmt.Fprintln(f, id)
				f.Close()
				if id == "full" || utf8.RuneCountInString(text) > 1_048_576 || strings.Contains(text, "reject again") {
					out.Encode(object{"jsonrpc": "2.0", "id": q.ID, "error": object{"code": -32603, "message": "Internal error", "data": object{"details": lengthRefusal}}})
					continue
				}
				if !strings.Contains(text, "Which film?") || !strings.Contains(text, "film-7342") {
					answer = "Missing question or prior work."
				}
			}
			out.Encode(object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": id, "update": object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": answer}}}})
			result = object{"stopReason": "end_turn"}
		}
		out.Encode(object{"jsonrpc": "2.0", "id": q.ID, "result": result})
	}
}

func TestAgentACPLengthLimit(t *testing.T) {
	for _, tc := range []struct{ name, session, prompt, attempts string }{
		{"user sends a short follow-up after very large tool results", "", "Which film?", "fresh"},
		{"user keeps a short input under the CLI character cap with a larger window", "", "Which film? large window", "fresh"},
		{"user continues a saturated CLI session using a checkpoint", "full", "Which film?", "full fresh"},
		{"user never resends an identical request when no reduction is possible", "", "Which film? reject again tiny", "fresh"},
		{"user sees a second refusal without an endless retry", "full", "Which film? reject again", "full fresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an existing history below the normal 80% token threshold.
			ctx, dir := t.Context(), t.TempDir()
			exe, err := os.Executable()
			noError(t, err)
			peer := filepath.Join(dir, "codex-limit-fixture")
			if runtime.GOOS == "windows" {
				peer += ".exe"
			}
			noError(t, os.Link(exe, peer))
			s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
			window := 1_050_000
			if strings.Contains(tc.prompt, "large window") {
				window = 2_000_000
			}
			noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-codex", Kind: harness.ProviderACPCLI, CLICommand: peer, Enabled: true, Caps: harness.CapabilityOverrides{ContextWindow: &window}}, ""))
			th, err := s.CreateThread(ctx, "beeplayer:home", "Movies")
			noError(t, err)
			noError(t, s.Store.PutMessage(ctx, harness.Message{ID: "question", ThreadID: th.ID, Role: "user", Text: "Find film-7342."}))
			old := harness.Message{ID: "answer", ThreadID: th.ID, ParentID: "question", Role: "assistant", RunID: "prior", Text: "I found film-7342. " + strings.Repeat("history ", 1000)}
			tiny := strings.HasSuffix(tc.prompt, "tiny")
			if tiny {
				old.Text = "OK"
			} else if tc.session == "" {
				old.Parts = []harness.Part{
					{Type: harness.PartToolCall, ToolName: "lookup", ToolCallID: "lookup1", Input: map[string]any{}},
					{Type: harness.PartToolResult, ToolName: "lookup", ToolCallID: "lookup1", Output: strings.Repeat("x", 1_391_183)},
					{Type: harness.PartText, Text: old.Text},
				}
			}
			noError(t, s.Store.PutMessage(ctx, old))
			noError(t, s.Store.PutRun(ctx, harness.Run{ID: old.RunID, ThreadID: th.ID, MessageID: old.ID, Status: harness.RunCompleted, ModelRef: "cli-codex", ProviderKind: harness.ProviderACPCLI, ACPSessionID: tc.session}))
			noError(t, s.Store.SetLeafID(ctx, th.ID, old.ID))
			// When the current request is sent through the adapter.
			terminal := make(chan harness.Run, 1)
			unsub := s.Subscribe(func(e harness.Event) {
				if e.Patch != nil && e.Patch.Run != nil && e.Patch.Run.Status != harness.RunRunning {
					terminal <- *e.Patch.Run
				}
			})
			defer unsub()
			_, err = s.Send(ctx, SendRequest{ThreadID: th.ID, Text: tc.prompt})
			noError(t, err)
			var run harness.Run
			select {
			case run = <-terminal:
			case <-time.After(15 * time.Second):
				t.Fatal("length recovery did not stop")
			}
			// Then the original request is intact and the new session has a bounded history.
			log, err := os.ReadFile(filepath.Join(dir, "attempts"))
			noError(t, err)
			if got := strings.Join(strings.Fields(string(log)), " "); got != tc.attempts {
				t.Fatalf("attempts %q expected %q, status=%s code=%s", got, tc.attempts, run.Status, run.ErrorCode)
			}
			if run.ContextStatus == nil || run.ContextStatus.Compacted == tiny {
				t.Fatal("incorrect compaction status")
			}
			if tc.session != "" && (run.Checkpoint == nil || !strings.Contains(run.Checkpoint.Summary, "film-7342")) {
				t.Fatal("prior work missing from checkpoint")
			}
			saved, err := s.GetThread(ctx, th.ID)
			noError(t, err)
			path := harness.SelectedBranchMessages(&saved)
			if len(path) != 4 || path[2].Text != tc.prompt || path[1].Text != old.Text {
				t.Fatal("lost or duplicated original history")
			}
			if len(old.Parts) > 0 && (len(path[1].Parts) != len(old.Parts) || path[1].Parts[1].Output != old.Parts[1].Output) {
				t.Fatal("the complete original tool output must remain available")
			}
			if strings.Contains(tc.prompt, "reject again") {
				if run.Status != harness.RunError || run.ErrorCode != "context_length" || !strings.Contains(run.Error, lengthRefusal) {
					t.Fatalf("lost final refusal: %s %s", run.Status, run.ErrorCode)
				}
			} else if run.Status != harness.RunCompleted || path[3].Text != "The film is Arrival." {
				t.Fatalf("result=%s code=%s answer=%.80s", run.Status, run.ErrorCode, path[3].Text)
			}
		})
	}
}

func TestACPNotificationLifecycle(t *testing.T) {
	for _, tc := range []string{"Usage", "CompactPlusAnswer", "CompactAlone", "CompactFailure", "TickOnly", "FailPlain", "FailObject", "Ask", "AskCancel", "AskDecline", "AskLegacy", "TaskOnly"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			exe, err := os.Executable()
			noError(t, err)
			peer := filepath.Join(dir, "codex-limit-fixture")
			if runtime.GOOS == "windows" {
				peer += ".exe"
			}
			noError(t, os.Link(exe, peer))
			ctx := t.Context()
			s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
			noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-codex", Kind: harness.ProviderACPCLI, CLICommand: peer, Enabled: true}, ""))
			th, err := s.CreateThread(ctx, "beeplayer:home", "Notifications")
			noError(t, err)
			events := make(chan harness.Event, 128)
			defer s.Subscribe(func(e harness.Event) { events <- e })()
			run, err := s.Send(ctx, SendRequest{ThreadID: th.ID, Text: "ACPNotice " + tc})
			noError(t, err)
			deadline := time.After(12 * time.Second)
			launched, compacting := false, false
			for {
				select {
				case <-deadline:
					t.Fatal("missing notification or terminal state")
				case e := <-events:
					if e.RunID != run.ID {
						continue
					}
					if e.Type == "ui.requested" {
						pending := s.Questions.Pending(th.ID)
						if len(pending) != 1 || len(pending[0].Spec.Questions) != 1 {
							t.Fatalf("missing question %v", pending)
						}
						reply := harness.UIResponse{Action: "accept", Answers: []harness.UIAnswer{{Selected: []string{"b"}}}}
						switch tc {
						case "AskCancel":
							s.Questions.CancelThread(th.ID)
							continue
						case "AskDecline":
							reply.Action = "decline"
						}
						noError(t, s.RespondUI(pending[0].ID, reply))
					}
					if e.Patch != nil && e.Patch.Run != nil && e.Patch.Run.Compacting {
						compacting = true
					}
					if e.Patch == nil || e.Patch.Run == nil || e.Patch.Run.Status == harness.RunRunning {
						continue
					}
					r := e.Patch.Run
					if strings.HasPrefix(tc, "Compact") && (!compacting || r.Compacting) {
						t.Fatal("compacting indicator did not appear and clear")
					}
					if tc == "CompactAlone" {
						if r.Status != harness.RunError || r.ErrorCode != "empty_stream" {
							t.Fatalf("status text became an answer %v", r)
						}
						return
					}
					if r.Status != harness.RunCompleted {
						t.Fatal(r.Error)
					}
					m, err := s.Store.GetMessage(ctx, r.MessageID)
					noError(t, err)
					switch tc {
					case "Usage":
						if r.Usage.InputTokens != 320000 || r.ContextStatus == nil || r.ContextStatus.EstimatedTokens != 95000 {
							t.Fatalf("usage %+v window %+v", r.Usage, r.ContextStatus)
						}
					case "CompactFailure":
						if m.Text != "Looking up films\n\nCompacting failed: Prompt is too long (too_few_groups)" {
							t.Fatalf("lost reason: %q", m.Text)
						}
					case "CompactPlusAnswer", "TickOnly":
						if m.Text != "Actual answer" || len(r.Tools) > 0 {
							t.Fatalf("unexpected reply %q %v", m.Text, r.Tools)
						}
					case "FailPlain", "FailObject":
						want := "plain failure"
						if tc == "FailObject" {
							want = "boom\npartial\n(exit code 2)"
						}
						if len(r.Tools) != 1 || r.Tools[0].ErrorText != want {
							t.Fatalf("lost tool error %+v", r.Tools)
						}
					case "AskCancel", "AskDecline":
						if !strings.Contains(m.Text, "action:"+strings.ToLower(strings.TrimPrefix(tc, "Ask"))) || len(s.Questions.Pending(th.ID)) != 0 {
							t.Fatalf("question not dismissed %q", m.Text)
						}
					case "AskLegacy":
						if !strings.Contains(m.Text, "optionId:once") || !strings.Contains(m.Text, "Q:b") {
							t.Fatalf("missing permission answer %q", m.Text)
						}
					case "Ask":
						if !strings.Contains(m.Text, "accept") || !strings.Contains(m.Text, "q:b") {
							t.Fatalf("answer missing %q", m.Text)
						}
					case "TaskOnly":
						if len(r.Tools) != 1 {
							t.Fatalf("missing task %+v", r)
						}
						if !e.Patch.Background {
							if r.Tools[0].Status != harness.ToolBackground {
								t.Fatalf("launch ended task %+v", r.Tools)
							}
							launched = true
							continue
						}
						if !launched || r.Tools[0].Status != harness.ToolCompleted {
							t.Fatalf("task did not settle %+v", r.Tools)
						}
						for _, p := range m.Parts {
							if p.Type == harness.PartToolResult && p.BackgroundTaskID == "background-one" && p.Output == "Final child result" {
								return
							}
						}
						t.Fatal("missing late output")
					}
					return
				}
			}
		})
	}
}
