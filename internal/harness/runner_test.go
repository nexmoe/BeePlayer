package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/approval"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
	"github.com/nexmoe/BeePlayer/internal/harness/sysproxy"
)

const fixtureSecret = "secret-never-save-97"

func openRunner(t *testing.T, c Config) *Service {
	t.Helper()
	if c.DataDir == "" {
		c.DataDir = t.TempDir()
	}
	if c.Secrets == nil {
		c.Secrets = &MemorySecrets{}
	}
	if c.Host.LookPath == nil {
		c.Host.LookPath = func(string, string) (string, error) { return "", exec.ErrNotFound }
	}
	if c.Host.SystemProxy == nil {
		c.Host.SystemProxy = (sysproxy.Config{}).WithEnv
	}
	s, err := NewService(c)
	check(t, err)
	t.Cleanup(func() { check(t, s.Close()) })
	return s
}
func serverFor(t *testing.T, f http.HandlerFunc) string {
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return server.URL
}
func fixtureProvider(t *testing.T, s *Service, url, preset, model string) {
	t.Helper()
	check(t, s.SaveProvider(t.Context(), ProviderConfig{ID: "test", PresetID: preset, ModelID: model, BaseURL: url, Enabled: true}, fixtureSecret))
}
func watchEvents(t *testing.T, s *Service) <-chan Event {
	events := make(chan Event, 256)
	t.Cleanup(s.Subscribe(func(e Event) { events <- e }))
	return events
}
func terminal(t *testing.T, ch <-chan Event, run Run, observe func(Event)) Run {
	t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	var last int64
	for {
		select {
		case e := <-ch:
			if e.RunID != run.ID {
				continue
			}
			if observe != nil {
				observe(e)
			}
			if p := e.Patch; p != nil {
				if p.Seq <= last {
					t.Fatalf("sequence %d after %d", p.Seq, last)
				}
				last = p.Seq
				if p.Run.Status != RunRunning {
					return *p.Run
				}
			}
		case <-timer.C:
			t.Fatal("terminal event missing")
		}
	}
}
func sendTurn(t *testing.T, s *Service, req SendRequest, observe func(Event)) Run {
	t.Helper()
	ch := watchEvents(t, s)
	run, err := s.Send(t.Context(), req)
	check(t, err)
	return terminal(t, ch, run, observe)
}

func newChunkTestTurn(t *testing.T, s *Service, kind ProviderKind) *turn {
	t.Helper()
	thread := freeChat(t, s.Store, "")
	ctx, cancel := context.WithCancelCause(t.Context())
	now := time.Now().UTC()
	turn := &turn{
		tools: s.registry(false), s: s, ctx: ctx, cancel: cancel, thread: thread, cfg: ProviderConfig{Kind: kind},
		run:       Run{ID: "run", ThreadID: thread.ID, MessageID: "reply", Status: RunRunning, ProviderKind: kind, CreatedAt: now},
		msg:       Message{ID: "reply", ThreadID: thread.ID, RunID: "run", Role: "assistant", CreatedAt: now},
		watch:     byok.NewWatch("", time.Hour, false, func() { cancel(errWatchdog) }),
		accepting: true,
	}
	t.Cleanup(func() {
		turn.watch.Stop()
		cancel(context.Canceled)
	})
	return turn
}

func TestRunnerACPSuppressesBeePlayerProxyEcho(t *testing.T) {
	for _, tc := range []struct {
		label, name string
		input       any
		terminal    string
	}{
		{"Codex wrapper", acp.AgentDynamicToolName, jsjson.Obj("toolName", "beeplayer: Skill", "args", jsjson.Obj("server", "beeplayer", "tool", "Skill", "arguments", jsjson.Obj("name", "bullet-points"))), "tool-result"},
		{"MCP prefix", "MCP__BeePlayer__Skill", nil, "tool-error"},
		{"wrapped server field", acp.AgentDynamicToolName, `{"toolName":"Skill","args":{"server":"beeplayer"}}`, "tool-result"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			s := openRunner(t, Config{Tools: []Tool{{
				ToolDef: ToolDef{Name: "Skill"},
				Execute: func(_ context.Context, _ ToolContext, _ json.RawMessage) (ToolOutput, error) {
					return ToolOutput{Text: "Loaded bullet-points"}, nil
				},
			}}})
			turn := newChunkTestTurn(t, s, ProviderACPCLI)
			s.active[turn.thread.ID] = turn
			callID := "exec-a93a6029"
			turn.chunk(ai.StreamPart{Type: "tool-call", ToolCallID: callID, ToolName: tc.name, Input: tc.input})
			_, err := s.proxyTools(turn.thread.ID)[0].Execute(map[string]any{"name": "bullet-points"}, ai.ToolExecutionOptions{Ctx: turn.ctx})
			check(t, err)
			turn.chunk(ai.StreamPart{Type: tc.terminal, ToolCallID: callID, ToolName: tc.name, Output: "ACP echo"})
			turn.finish(nil)

			msg, err := s.Store.GetMessage(t.Context(), turn.msg.ID)
			check(t, err)
			run, err := s.Store.GetRun(t.Context(), turn.run.ID)
			check(t, err)
			parts := msg.Parts
			if len(parts) != 2 || parts[0].Type != PartToolCall || parts[1].Type != PartToolResult ||
				parts[0].ToolName != "Skill" || parts[1].ToolName != "Skill" || parts[0].SkillName != "bullet-points" ||
				parts[1].Output != "Loaded bullet-points" || parts[0].ToolCallID == callID || parts[0].ToolCallID != parts[1].ToolCallID {
				t.Fatalf("saved parts: %+v", parts)
			}
			if len(run.Tools) != 1 || run.Tools[0].ID != parts[0].ToolCallID || run.Tools[0].Name != "Skill" || run.Tools[0].Status != ToolCompleted {
				t.Fatalf("saved tools: %+v", run.Tools)
			}
		})
	}
}

func TestRunnerACPPreservesExternalTool(t *testing.T) {
	s := openRunner(t, Config{})
	turn := newChunkTestTurn(t, s, ProviderACPCLI)
	turn.chunk(ai.StreamPart{Type: "tool-call", ToolCallID: "external", ToolName: acp.AgentDynamicToolName,
		Input: `{"toolName":"mcp__notes__search","args":{"server":"notes","arguments":{"query":"BeePlayer"}}}`})
	turn.chunk(ai.StreamPart{Type: "tool-result", ToolCallID: "external", ToolName: acp.AgentDynamicToolName, Output: "Found a note"})
	turn.finish(nil)

	msg, err := s.Store.GetMessage(t.Context(), turn.msg.ID)
	check(t, err)
	run, err := s.Store.GetRun(t.Context(), turn.run.ID)
	check(t, err)
	if len(msg.Parts) != 2 || msg.Parts[0].MCPServer != "notes" || msg.Parts[1].Output != "Found a note" ||
		len(run.Tools) != 1 || run.Tools[0].Name != "mcp__notes__search" || run.Tools[0].Status != ToolCompleted {
		t.Fatalf("saved parts: %+v, saved tools: %+v", msg.Parts, run.Tools)
	}
}

func TestRunnerACPTransportWarning(t *testing.T) {
	const warning = "Warning: Falling back from WebSockets to HTTPS transport. stream disconnected before completion: Connection reset by peer (os error 54)"
	const reply = "# 学习如何认识世界\n\n## 章节\n- **08:30** 元认知"
	for _, tc := range []struct {
		name   string
		kind   ProviderKind
		chunks []string
		end    bool
		want   string
	}{
		{"split warning and blank line", ProviderACPCLI, []string{warning[:21], warning[21:76], warning[76:] + "\n", "\n" + reply[:1], reply[1:]}, false, reply},
		{"warning and reply in same chunk", ProviderACPCLI, []string{warning + "\n" + reply}, true, reply},
		{"split CRLF separator", ProviderACPCLI, []string{warning + "\r\n\r", "\n\n" + reply}, true, "\n" + reply},
		{"similar opening", ProviderACPCLI, []string{"Warning: Falling ", "temperatures.\n" + reply}, true, "Warning: Falling temperatures.\n" + reply},
		{"warning later in reply", ProviderACPCLI, []string{reply, "\n" + warning}, true, reply + "\n" + warning},
		{"short reply and no end frame", ProviderACPCLI, []string{"Warning"}, false, "Warning"},
		{"other provider", ProviderBYOK, []string{warning, "\n\n" + reply}, true, warning + "\n\n" + reply},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openRunner(t, Config{})
			turn := newChunkTestTurn(t, s, tc.kind)
			turn.chunk(ai.StreamPart{Type: "text-start", ID: "answer"})
			for _, chunk := range tc.chunks {
				turn.chunk(ai.StreamPart{Type: "text-delta", ID: "answer", Text: chunk})
			}
			if tc.end {
				turn.chunk(ai.StreamPart{Type: "text-end", ID: "answer"})
			}
			turn.finish(nil)

			msg, err := s.Store.GetMessage(t.Context(), turn.msg.ID)
			check(t, err)
			if msg.Text != tc.want || len(msg.Parts) != 1 || msg.Parts[0].Type != PartText || msg.Parts[0].Text != tc.want {
				t.Fatalf("saved text %q, parts %+v, want %q", msg.Text, msg.Parts, tc.want)
			}
		})
	}
}

// Replay wire frames already exercised by the SDK's provider golden tests.
func golden(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../ai/testdata/cases", name+".json"))
	check(t, err)
	var v struct{ Response struct{ Chunks []string } }
	check(t, json.Unmarshal(b, &v))
	wire := strings.Join(v.Response.Chunks, "")
	parts := strings.SplitAfter(wire, "\n\n")
	return parts[:len(parts)-1]
}
func frames(t *testing.T, preset string) (string, string) {
	switch preset {
	case "openai":
		first := golden(t, "openai-responses/stream-alma-opencode-reasoning")
		last := golden(t, "openai-responses/stream-reasoning-store-true")
		return strings.Join(first, ""), last[9] + strings.Repeat(last[10], 100) + last[11] + last[len(last)-1]
	case "anthropic":
		thinking := golden(t, "anthropic/stream-thinking-signature")
		tools := golden(t, "anthropic/stream-tool-call")
		first := strings.Join(thinking[:5], "") + strings.Join(tools[4:9], "") + strings.Join(tools[len(tools)-2:], "")
		last := thinking[0] + thinking[7] + strings.Repeat(thinking[8], 100) + strings.Join(thinking[9:], "")
		return first, last
	default:
		chunks := golden(t, "google/stream_reasoning_signatures")
		first := chunks[0] + "data: " + `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"weather","args":{"city":"SF"}},"thoughtSignature":"sig-tool"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3,"thoughtsTokenCount":2,"totalTokenCount":15}}` + "\n\n"
		return first, strings.Repeat(chunks[2], 100) + chunks[5]
	}
}
func TestRunnerProtocols(t *testing.T) {
	for _, tc := range []struct{ preset, model, signature, auth string }{
		{"openai", "gpt-5", "rs_1", "Authorization"},
		{"anthropic", "claude-sonnet-4-5", "sig-abc", "X-Api-Key"},
		{"google", "gemini-2.5-flash", "sig-tool", "X-Goog-Api-Key"},
	} {
		t.Run("user streams a tool turn with "+tc.preset, func(t *testing.T) {
			// Given a reasoning provider that calls a tool and streams 100 text chunks
			first, last := frames(t, tc.preset)
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if !strings.Contains(r.Header.Get(tc.auth), fixtureSecret) || !strings.Contains(string(b), "weather") {
					t.Error("missing authentication or tools")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if strings.Contains(string(b), "sunny") {
					if !strings.Contains(string(b), tc.signature) {
						t.Errorf("missing replay signature %s in %.900s", tc.signature, b)
					}
					io.WriteString(w, last)
				} else {
					io.WriteString(w, first)
				}
			})
			tool := Tool{ToolDef: ToolDef{Name: "weather", Parameters: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`)},
				Execute: func(_ context.Context, _ ToolContext, input json.RawMessage) (ToolOutput, error) {
					if !strings.Contains(string(input), "city") {
						return ToolOutput{}, errors.New("missing city")
					}
					return ToolOutput{Text: "sunny"}, nil
				}}
			dir := t.TempDir()
			s := openRunner(t, Config{DataDir: dir, Tools: []Tool{tool}})
			fixtureProvider(t, s, url, tc.preset, tc.model)
			th := freeChat(t, s.Store, "")
			// When the user sends a question
			patches := 0
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Forecast", ThinkingLevel: ThinkingHigh}, func(e Event) {
				if e.Patch != nil {
					patches++
				}
			})
			// Then the answer, usage, and tool timeline survive reopening without flooding observers
			if run.Status != RunCompleted || len(run.Tools) != 1 || run.Tools[0].Status != ToolCompleted || run.Usage.InputTokens == 0 || run.Usage.OutputTokens == 0 || run.Usage.TTFTMs == 0 || run.Usage.TokensPerSecond <= 0 {
				t.Fatalf("turn: %+v", run)
			}
			if patches < 4 || patches > 25 {
				t.Fatalf("patch count %d", patches)
			}
			check(t, s.Close())
			store := storeForTest(t, filepath.Join(dir, "agent", "agent.sqlite"))
			saved, err := store.GetThread(t.Context(), th.ID)
			check(t, err)
			m := saved.Messages[1]
			if saved.Title != "Forecast" || m.Thinking == "" || m.ThinkingMs < 1 || len(m.Text) < 400 || !strings.Contains(jsonText(m.Parts), "sunny") {
				t.Fatalf("incomplete answer: %+v", m)
			}
			persisted, err := store.GetRun(t.Context(), run.ID)
			check(t, err)
			if persisted.Usage != run.Usage || saved.Seq != int64(patches) {
				t.Fatal(persisted.Usage, saved.Seq, patches)
			}
			if tc.preset == "openai" && (run.Usage.CachedInputTokens != 2 || run.Usage.ReasoningTokens != 23) {
				t.Fatal(run.Usage)
			}
		})
	}
}

func chatFrame(w http.ResponseWriter, delta, finish string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"id\":\"answer\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\ndata: [DONE]\n\n", delta, finish)
}
func chatReply(w http.ResponseWriter) {
	chatFrame(w, `{"role":"assistant","content":"finished"}`, `"stop"`)
}
func TestRunnerDecisions(t *testing.T) {
	t.Run("user denies, remembers and answers interactive requests", func(t *testing.T) {
		// Given a provider requesting a write and two cards on successive steps
		var step atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			n := step.Add(1)
			if n%2 == 0 {
				chatReply(w)
				return
			}
			chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call%d","type":"function","function":{"name":"write","arguments":"{}"}}]}`, n), `"tool_calls"`)
		})
		tool := Tool{ToolDef: ToolDef{Name: "write"}, RequiresApproval: AlwaysAsk("write", "export"),
			Execute: func(ctx context.Context, tc ToolContext, _ json.RawMessage) (ToolOutput, error) {
				tc.WriteNotes("approved")
				return ToolOutput{UISpec: &UISpec{Type: "question", Title: "Continue?"}}, nil
			}}
		cfg := Config{DataDir: t.TempDir(), Tools: []Tool{tool}, Secrets: &MemorySecrets{}}
		s := openRunner(t, cfg)
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "")
		// When the user makes each decision
		for _, mode := range []string{"deny", "allow", "remember", "automatic"} {
			prompted, answered := false, false
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: mode}, func(e Event) {
				switch e.Type {
				case "approval.requested":
					prompted = true
					d := ApprovalDecision{Action: ApprovalAllow, Remember: mode == "remember"}
					if mode == "deny" {
						d.Action = ApprovalDeny
					}
					check(t, s.ResolveApproval(e.Approval.ID, d))
				case "ui.requested":
					answered = true
					q := e.Data.(approval.QuestionRequest)
					check(t, s.RespondUI(q.ID, UIResponse{Action: "accept"}))
				}
			})
			// Then a denied tool cannot write and remembered permission alone survives restart
			if run.Status != RunCompleted || prompted != (mode != "automatic") || answered != (mode != "deny") || len(run.Tools) != 1 {
				t.Fatalf("%s: %+v, %v %v", mode, run, prompted, answered)
			}
			if mode == "deny" && (run.WorkingNotes != "" || run.Tools[0].Status != ToolDenied) {
				t.Fatal(run)
			}
			if mode == "remember" {
				check(t, s.Close())
				s = openRunner(t, cfg)
			}
		}
	})
}

func TestRunnerFailures(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{{401, "auth_error"}, {500, "network_error"}, {429, "rate_limit"}, {400, "context_length"}, {404, "model_not_found"}} {
		t.Run("user receives a redacted "+tc.code, func(t *testing.T) {
			// Given a provider reflecting a credential in an API error
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "0.001")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"message":"%s %s","type":"error","code":"invalid"}}`, tc.code, fixtureSecret)
			})
			s := openRunner(t, Config{})
			s.Runner.waitRetry = immediateRetry
			fixtureProvider(t, s, url, "openai", "gpt-5")
			th := freeChat(t, s.Store, "")
			// When a user attempts a turn
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "hello"}, func(e Event) {
				if strings.Contains(jsonText(e), fixtureSecret) {
					t.Error("secret leaked in event")
				}
			})
			// Then neither the event nor the reopened record contains the credential
			saved, err := s.Store.GetRun(t.Context(), run.ID)
			check(t, err)
			if saved.ErrorCode != tc.code || saved.Status != RunError || strings.Contains(saved.Error, fixtureSecret) || !strings.Contains(saved.Error, "[REDACTED]") {
				t.Fatalf("unexpected status %s code %s, redacted=%v", saved.Status, saved.ErrorCode, strings.Contains(saved.Error, "[REDACTED]"))
			}
		})
	}
}

func TestRunnerCancellation(t *testing.T) {
	t.Run("user can cancel one thread while another completes and a stalled model times out", func(t *testing.T) {
		// Given an endpoint that stops sending after a burst
		started := make(chan struct{}, 2)
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "fast-request") {
				chatReply(w)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for range 150 {
				fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"a"}}]}`+"\n\n")
			}
			w.(http.Flusher).Flush()
			select {
			case started <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		})
		s := openRunner(t, Config{WatchdogTimeout: 600 * time.Millisecond})
		s.Runner.waitRetry = immediateRetry
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		a := freeChat(t, s.Store, "")
		b := freeChat(t, s.Store, "")
		s.Subscribe(func(Event) { panic("faulty listener") })
		events := watchEvents(t, s)
		// When simultaneous sends overlap, then only a second send on the same thread fails
		req := SendRequest{ThreadID: a.ID, Text: "slow"}
		r, err := s.Send(t.Context(), req)
		check(t, err)
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("not started")
		}
		if _, err = s.Send(t.Context(), req); !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
		if active, ok := s.ActiveRun(a.ID); !ok || active.ID != r.ID {
			t.Fatal("wrong active run")
		}
		if run := sendTurn(t, s, SendRequest{ThreadID: b.ID, Text: "fast-request"}, nil); run.Status != RunCompleted {
			t.Fatal(run)
		}
		if !s.Abort(a.ID) {
			t.Fatal("abort failed")
		}
		if aborted := terminal(t, events, r, nil); aborted.Status != RunAborted || aborted.ErrorCode != "aborted" {
			t.Fatal(aborted)
		}
		// Then another request can run on that thread and publishes a coalesced partial answer before timing out
		partial := 0
		timed := sendTurn(t, s, req, func(e Event) {
			if e.Patch != nil && e.Patch.Run.Status == RunRunning && len(e.Patch.Messages) == 1 && e.Patch.Messages[0].Text != "" {
				partial++
			}
		})
		if timed.ErrorCode != "timeout" || timed.Status != RunError || partial == 0 || partial >= 150 {
			t.Fatalf("%+v partial=%d", timed, partial)
		}
	})
}

func TestRunnerBranches(t *testing.T) {
	t.Run("user switches between edited prompts and rerun versions", func(t *testing.T) {
		// Given a conversation with more than one user turn
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) { chatReply(w) })
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "")
		send := func(text, parent string) Run {
			r := sendTurn(t, s, SendRequest{ThreadID: th.ID, ParentID: parent, Text: text}, nil)
			if r.Status != RunCompleted {
				t.Fatal(r)
			}
			return r
		}
		first := send("one", "")
		second := send("two", "")
		// When a user edits a later prompt and reruns the reply
		edited := send("edited", first.MessageID)
		events := watchEvents(t, s)
		r, err := s.Rerun(t.Context(), SendRequest{ThreadID: th.ID}, edited.MessageID)
		check(t, err)
		if done := terminal(t, events, r, nil); done.Status != RunCompleted {
			t.Fatal(done)
		}
		saved, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		siblings, index := SiblingVersions(&saved, r.MessageID)
		if index != 1 || len(siblings) != 2 || siblings[0].ID != edited.MessageID {
			t.Fatal(index, siblings)
		}
		// Then both branches remain available, and selecting a parent picks its latest descendant
		check(t, s.SwitchBranch(t.Context(), th.ID, second.MessageID))
		saved, err = s.GetThread(t.Context(), th.ID)
		check(t, err)
		if path := SelectedBranchMessages(&saved); len(path) != 4 || path[2].Text != "two" {
			t.Fatal(path)
		}
		check(t, s.SwitchBranch(t.Context(), th.ID, first.MessageID))
		saved, err = s.GetThread(t.Context(), th.ID)
		check(t, err)
		if saved.LeafID != r.MessageID || len(saved.Messages) != 7 {
			t.Fatal(saved)
		}
	})
}

func TestRunnerCompaction(t *testing.T) {
	for _, phase := range []string{"prune", "checkpoint"} {
		t.Run("user keeps old tool results after "+phase, func(t *testing.T) {
			// Given long, already consumed tool output on a selected branch
			request := make(chan string, 1)
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if strings.Contains(string(b), "BeePlayer") {
					request <- string(b)
				}
				chatReply(w)
			})
			s := openRunner(t, Config{})
			size := 2000
			check(t, s.SaveProvider(t.Context(), ProviderConfig{ID: "test", PresetID: "openai-chat", ModelID: "gpt-4o", BaseURL: url, Enabled: true, Caps: CapabilityOverrides{ContextWindow: &size}}, fixtureSecret))
			th := freeChat(t, s.Store, "")
			ctx := t.Context()
			question := "Find the speaker"
			if phase == "checkpoint" {
				question += strings.Repeat(" sample", 3000)
			}
			check(t, s.Store.PutMessage(ctx, Message{ThreadID: th.ID, ID: "goal", Role: "user", Text: question}))
			full := strings.Repeat("original result ", 1000)
			check(t, s.Store.PutMessage(ctx, Message{ThreadID: th.ID, ID: "history", Role: "assistant", ParentID: "goal", Parts: []Part{
				{Type: PartToolCall, ToolName: "read_transcript", ToolCallID: "old", Input: map[string]any{}},
				{Type: PartToolResult, ToolName: "read_transcript", ToolCallID: "old", Output: full},
				{Type: PartText, Text: "speaker identified"},
			}}))
			check(t, s.Store.SetLeafID(ctx, th.ID, "history"))
			// When another turn approaches the budget
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "continue"}, nil)
			if run.Status != RunCompleted || !run.ContextStatus.Compacted {
				t.Fatal(run)
			}
			body := <-request
			// Then the wire carries a stub or checkpoint and the original remains accessible
			if strings.Contains(body, full) || !strings.Contains(body, "history") {
				t.Fatalf("unexpected compacted request %.500s", body)
			}
			if phase == "prune" && !strings.Contains(body, "cleared-tool-output") || phase == "checkpoint" && (run.Checkpoint == nil || run.Checkpoint.ThroughMessageID != "history") {
				t.Fatal(run)
			}
			old, err := s.Store.GetMessage(ctx, "history")
			check(t, err)
			if old.Parts[1].Output != full {
				t.Fatal("history destroyed")
			}
		})
	}
}

func TestRunnerClosePending(t *testing.T) {
	for _, mode := range []string{"approval", "card"} {
		t.Run("user closes a conversation paused for "+mode, func(t *testing.T) {
			// Given a turn blocked on an unresolved decision
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				chatFrame(w, `{"role":"assistant","tool_calls":[{"index":0,"id":"question","type":"function","function":{"name":"check","arguments":"{}"}}]}`, `"tool_calls"`)
			})
			tool := Tool{ToolDef: ToolDef{Name: "check"}, RequiresApproval: func(tc ToolContext, raw json.RawMessage) (bool, string, string) {
				return mode == "approval", "check", "confirm"
			},
				Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
					return ToolOutput{UISpec: &UISpec{Type: "form"}}, nil
				}}
			dir := t.TempDir()
			s := openRunner(t, Config{DataDir: dir, Tools: []Tool{tool}})
			fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
			events := watchEvents(t, s)
			th := freeChat(t, s.Store, "")
			run, err := s.Send(t.Context(), SendRequest{ThreadID: th.ID, Text: "Check"})
			check(t, err)
			// When shutdown races a pending approval or UI response
			for {
				select {
				case event := <-events:
					if event.Type != "approval.requested" && event.Type != "ui.requested" {
						continue
					}
					check(t, s.Close())
					// Then the run is durably aborted and no prompt is left waiting
					if len(s.Approvals.Pending(""))+len(s.Questions.Pending("")) != 0 {
						t.Fatal("pending decision survived close")
					}
					db := storeForTest(t, filepath.Join(dir, "agent", "agent.sqlite"))
					saved, err := db.GetRun(t.Context(), run.ID)
					check(t, err)
					if saved.Status != RunAborted || saved.ErrorCode != "aborted" || saved.Tools[0].Status == ToolPendingApproval {
						t.Fatal(saved)
					}
					return
				case <-time.After(5 * time.Second):
					t.Fatal("no interactive request")
				}
			}
		})
	}
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "--experimental-acp":
			err = serveRunnerAgent()
		case "--mcp-proxy":
			var port int
			port, err = strconv.Atoi(os.Args[2])
			if err == nil {
				err = acp.RunToolProxyRuntime(context.Background(), port, os.Getenv(acp.ToolProxyTokenEnv), "test", os.Stdin, os.Stdout)
			}
		default:
			os.Exit(m.Run())
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type runnerProxyConfig struct {
	Command string
	Args    []string
	Env     []struct{ Name, Value string }
}

func (p runnerProxyConfig) call() (string, error) {
	if len(p.Args) != 2 || p.Args[0] != "--mcp-proxy" || len(p.Env) != 1 || p.Env[0].Name != acp.ToolProxyTokenEnv {
		return "", errors.New("unexpected MCP proxy configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Command, p.Args...)
	cmd.Env = append(os.Environ(), p.Env[0].Name+"="+p.Env[0].Value)
	cmd.Stdin = strings.NewReader(`{"id":1,"jsonrpc":"2.0","method":"tools/call","params":{"name":"read_fixture","arguments":{"id":42}}}` + "\n")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var reply struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
	}
	if err = json.Unmarshal(out, &reply); err != nil {
		return "", err
	}
	if reply.Result.IsError || len(reply.Result.Content) != 1 {
		return "", fmt.Errorf("MCP proxy call failed: %s", out)
	}
	return reply.Result.Content[0].Text, nil
}

func serveRunnerAgent() error {
	if mode, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "stream-recovery-mode")); err == nil {
		return serveRecoveryAgent(string(mode))
	}
	const proxyURL = "http://127.0.0.1:1"
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		if os.Getenv(key) != proxyURL {
			return fmt.Errorf("missing injected %s", key)
		}
	}
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		for _, host := range []string{"127.0.0.1", "localhost", "::1", "existing.example", "system.example"} {
			if !slices.Contains(strings.Split(os.Getenv(key), ","), host) {
				return fmt.Errorf("%s missing %s", key, host)
			}
		}
	}
	var proxy runnerProxyConfig
	out := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var q struct {
			ID     int
			Method string
			Params struct {
				SessionID, ConfigID, Value string
				MCPServers                 []runnerProxyConfig
			}
		}
		if err := json.Unmarshal(in.Bytes(), &q); err != nil {
			return err
		}
		var result any
		switch q.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":1,"authMethods":[{"id":"chat-gpt"},{"id":"api-key"}]}`)
		case "session/new":
			if len(q.Params.MCPServers) != 1 {
				return errors.New("expected a loopback MCP server")
			}
			proxy = q.Params.MCPServers[0]
			// Record the process receiving each fresh session for the root edit test.
			if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "fixture-agent-pid"), []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
				return err
			}
			result = json.RawMessage(`{"sessionId":"fixture","configOptions":[{"id":"model","category":"model","currentValue":"old","options":[{"value":"new"}]},{"id":"effort","category":"thought_level","currentValue":"high","options":[{"value":"high"}]}]}`)
		case "session/set_config_option":
			if q.Params.ConfigID != "model" || q.Params.Value != "new" {
				return fmt.Errorf("unexpected config RPC %s=%s", q.Params.ConfigID, q.Params.Value)
			}
			// The pinned model already defaults to low. The selected effort
			// must use these refreshed options and skip a redundant RPC.
			result = json.RawMessage(`{"configOptions":[{"id":"model","category":"model","currentValue":"new","options":[{"value":"new"}]},{"id":"effort","category":"thought_level","currentValue":"low","options":[{"value":"low"},{"value":"xhigh"}]}]}`)
		case "session/prompt":
			var gate []byte
			gate, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "stream-gate"))
			if err != nil {
				return err
			}
			send := func(update *jsjson.Object) error {
				return out.Encode(jsjson.Obj("jsonrpc", "2.0", "method", "session/update", "params", jsjson.Obj("sessionId", q.Params.SessionID, "update", update)))
			}
			for _, thought := range []string{"First", " thought."} {
				if err := send(jsjson.Obj("sessionUpdate", "agent_thought_chunk", "content", jsjson.Obj("type", "text", "text", thought))); err != nil {
					return err
				}
				res, err := http.Get(string(gate))
				if err != nil {
					return err
				}
				res.Body.Close()
			}
			if err := send(jsjson.Obj("sessionUpdate", "tool_call", "toolCallId", "echo", "title", "beeplayer:read_fixture", "rawInput", jsjson.Obj("id", 42), "status", "in_progress")); err != nil {
				return err
			}
			value, err := proxy.call()
			if err != nil {
				return err
			}
			if err := send(jsjson.Obj("sessionUpdate", "tool_call_update", "toolCallId", "echo", "status", "completed", "rawOutput", value)); err != nil {
				return err
			}
			if err := send(jsjson.Obj("sessionUpdate", "agent_message_chunk", "content", jsjson.Obj("type", "text", "text", value))); err != nil {
				return err
			}
			result = json.RawMessage(`{"stopReason":"end_turn","usage":{"inputTokens":10,"outputTokens":3,"thoughtTokens":2}}`)
		default:
			return fmt.Errorf("unexpected ACP method %q", q.Method)
		}
		if err := out.Encode(jsjson.Obj("jsonrpc", "2.0", "id", q.ID, "result", result)); err != nil {
			return err
		}
	}
	return in.Err()
}

func TestRunnerACPReasoningAndLoopback(t *testing.T) {
	home := t.TempDir()
	exe, err := os.Executable()
	check(t, err)
	gate := make(chan struct{}, 2)
	url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-gate:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})
	check(t, os.WriteFile(filepath.Join(home, "stream-gate"), []byte(url), 0600))
	host := acpcli.Host{
		Home: home, Getenv: func(string) string { return "" },
		Environ: func() []string { return []string{"no_proxy=existing.example"} },
		SystemProxy: sysproxy.ParseScutil(`<dictionary> {
  HTTPEnable : 1
  HTTPProxy : 127.0.0.1
  HTTPPort : 1
  HTTPSEnable : 1
  HTTPSProxy : 127.0.0.1
  HTTPSPort : 1
  ExceptionsList : <array> {
    0 : system.example
  }
}`).WithEnv,
		LookPath: func(string, string) (string, error) { return "", exec.ErrNotFound },
	}
	s := openRunner(t, Config{Host: host, CLIBinaryPath: exe, Tools: []Tool{{
		ToolDef: ToolDef{Name: "read_fixture"},
		Execute: func(_ context.Context, _ ToolContext, raw json.RawMessage) (ToolOutput, error) {
			if string(raw) != `{"id":42}` {
				return ToolOutput{}, fmt.Errorf("unexpected tool args: %s", raw)
			}
			return ToolOutput{Text: "loopback tool succeeded"}, nil
		},
	}}})
	check(t, s.SaveProvider(t.Context(), ProviderConfig{
		ID: "cli-gemini", Kind: ProviderACPCLI, Enabled: true, CLICommand: exe, ModelID: "new",
	}, ""))
	thread := freeChat(t, s.Store, "")
	want := []string{"First", "First thought."}
	seen := 0
	done := sendTurn(t, s, SendRequest{ThreadID: thread.ID, Text: "Run the fixture", ThinkingLevel: ThinkingLow}, func(e Event) {
		if e.Patch == nil || e.Patch.Run.Status != RunRunning || seen == len(want) {
			return
		}
		for _, msg := range e.Patch.Messages {
			for _, part := range msg.Parts {
				if part.Type == PartReasoning && part.Text == want[seen] {
					seen++
					gate <- struct{}{}
					return
				}
			}
		}
	})
	if done.Status != RunCompleted || seen != len(want) || len(done.Tools) != 1 || done.Tools[0].Status != ToolCompleted {
		t.Fatalf("turn = %+v, reasoning snapshots = %d", done, seen)
	}
	msg, err := s.Store.GetMessage(t.Context(), done.MessageID)
	check(t, err)
	if msg.Thinking != want[1] || msg.ThinkingMs <= 0 || msg.Text != "loopback tool succeeded" {
		t.Fatalf("persisted message = %+v", msg)
	}
	run, err := s.Store.GetRun(t.Context(), done.ID)
	check(t, err)
	elapsed := run.UpdatedAt.Sub(run.CreatedAt).Milliseconds()
	if run.Usage.TTFTMs <= 0 || elapsed <= run.Usage.TTFTMs || run.Usage.OutputTokens != 3 ||
		run.Usage.ReasoningTokens != 2 || run.Usage.TokensPerSecond <= 0 {
		t.Fatalf("persisted usage = %+v, wall time = %d ms", run.Usage, elapsed)
	}
	// When replacing the very first prompt, ACP must not resume its old context.
	before, err := os.ReadFile(filepath.Join(home, "fixture-agent-pid"))
	check(t, err)
	gate <- struct{}{}
	gate <- struct{}{}
	edited := sendTurn(t, s, SendRequest{ThreadID: thread.ID, ReplaceAt: msg.ParentID, Text: "Edited root", ThinkingLevel: ThinkingLow}, nil)
	after, err := os.ReadFile(filepath.Join(home, "fixture-agent-pid"))
	check(t, err)
	saved, err := s.GetThread(t.Context(), thread.ID)
	check(t, err)
	path := SelectedBranchMessages(&saved)
	if string(before) == string(after) || edited.Status != RunCompleted || len(path) != 2 || path[0].Text != "Edited root" {
		t.Fatalf("old CLI or branch reused: %s %s %v", before, after, edited.Status)
	}
}

func TestSyncLocalCLIs(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	codex := filepath.Join(home, ".codex")
	check(t, os.Mkdir(codex, 0700))
	check(t, os.WriteFile(filepath.Join(codex, "models_cache.json"), []byte(`{"models":[{"slug":"fast-model","default_reasoning_level":"low","supported_reasoning_levels":[{"effort":"low"},"xhigh"],"service_tiers":[{"id":"priority"}]}]}`), 0600))
	ctx := t.Context()
	store, err := OpenStore(ctx, filepath.Join(dir, "agent", "agent.sqlite"))
	check(t, err)
	check(t, store.PutProvider(ctx, ProviderConfig{ID: "cli-claude", Kind: ProviderACPCLI, Name: "Opted out", Enabled: false}))
	check(t, store.Close())

	probing := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	var probeCalls atomic.Int32
	s := openRunner(t, Config{DataDir: dir, Host: acpcli.Host{
		Home: home, Getenv: func(string) string { return "" }, Environ: func() []string { return nil },
		LookPath: func(name, _ string) (string, error) {
			switch name {
			case "codex", "claude", "agy-acp":
				return filepath.Join(home, name), nil
			default:
				return "", exec.ErrNotFound
			}
		},
		ExecProbe: func(ctx context.Context, _ string, _ []string, _ []string) ([]byte, error) {
			probeCalls.Add(1)
			select {
			case probing <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return []byte("1.2.3"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}})
	select {
	case <-probing:
	case <-time.After(5 * time.Second):
		t.Fatal("automatic CLI sync did not start")
	}
	events := watchEvents(t, s)
	models := s.InstantCLIModels("cli-codex")
	if len(models) != 1 || models[0].ID != "fast-model" || models[0].DefaultReasoningEffort != "low" ||
		!models[0].Fast || !slices.Equal(models[0].ThinkingEffort, []string{"low", "xhigh"}) {
		t.Fatalf("instant Codex models = %+v", models)
	}
	if starters := s.InstantCLIModels("cli-gemini"); len(starters) == 0 || starters[0].ID != "default" || probeCalls.Load() != 1 {
		t.Fatalf("starter models = %+v, scan calls = %d", starters, probeCalls.Load())
	}
	close(release)
	select {
	case e := <-events:
		if e.Type != "providers.updated" {
			t.Fatalf("automatic sync event = %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("automatic CLI sync did not register providers")
	}
	done := make(chan error, 3)
	for range 3 {
		go func() {
			_, err := s.SyncLocalCLIs(ctx)
			done <- err
		}()
	}
	for range 3 {
		check(t, <-done)
	}
	all, err := s.ListProviders(ctx)
	check(t, err)
	if len(all) != 3 {
		t.Fatalf("registered providers = %+v", all)
	}
	registered, err := s.Store.GetProvider(ctx, "cli-codex")
	check(t, err)
	if registered.ModelID != "fast-model" || !registered.Enabled || registered.Kind != ProviderACPCLI {
		t.Fatalf("Codex registration = %+v", registered)
	}
	disabled, err := s.Store.GetProvider(ctx, "cli-claude")
	check(t, err)
	if disabled.Enabled || disabled.Name != "Opted out" {
		t.Fatalf("disabled provider changed: %+v", disabled)
	}
	adapter, err := s.Store.GetProvider(ctx, "cli-agy")
	check(t, err)
	if !adapter.Enabled || adapter.ModelID != "default" {
		t.Fatalf("adapter-only registration = %+v", adapter)
	}
}

func TestFetchModelsUpdatesCache(t *testing.T) {
	url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[{"id":"cached","display_name":"Cached"}]}`)
	})
	s := openRunner(t, Config{})
	fixtureProvider(t, s, url, "openai", "cached")
	events := watchEvents(t, s)
	models, err := s.FetchModels(t.Context(), "test")
	check(t, err)
	select {
	case e := <-events:
		if e.Type != "providers.updated" {
			t.Fatalf("model discovery event = %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("model discovery did not publish an update")
	}
	models[0].Name = "changed"
	cached := s.CachedModels("test")
	if len(cached) != 1 || cached[0].ID != "cached" || cached[0].Name != "Cached" {
		t.Fatalf("cached provider models = %+v", cached)
	}
}

func TestRunnerModelChange(t *testing.T) {
	t.Run("user changes the next model while a response is in progress", func(t *testing.T) {
		// Given a pending response, with its original model already saved.
		s := openRunner(t, Config{})
		thread := freeChat(t, s.Store, "")
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			// When the user chooses another model before the response arrives.
			if err := s.Store.SetThreadModel(r.Context(), thread.ID, "test/gpt-5", ThinkingLow); err != nil {
				t.Error(err)
			}
			chatReply(w)
		})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		run := sendTurn(t, s, SendRequest{ThreadID: thread.ID, Text: "Hello"}, nil)
		// Then the run keeps its original model and the thread keeps the new one.
		saved, err := s.Store.GetThread(t.Context(), thread.ID)
		check(t, err)
		if run.Status != RunCompleted || run.ModelRef != "test/gpt-4o" || saved.ModelRef != "test/gpt-5" || saved.ThinkingLevel != ThinkingLow {
			t.Fatalf("completed %s on %s, next selection %s %q", run.Status, run.ModelRef, saved.ModelRef, saved.ThinkingLevel)
		}
	})
}
