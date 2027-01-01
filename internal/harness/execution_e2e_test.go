// Surface: OpenAI-compatible streaming HTTP, runner events, real SQLite.
// Ported from Alma turns/{runner,reasoningloop,compact_gate,history}_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAgentExecution(t *testing.T) {
	t.Run("user receives one complete answer after output truncation", func(t *testing.T) {
		// Given a provider that reaches its output limit in the middle of the answer.
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "reached the output length limit") && strings.Contains(string(b), "cut") {
				chatFrame(w, `{"role":"assistant","content":" rest"}`, `"stop"`)
				return
			}
			chatFrame(w, `{"role":"assistant","content":"cut"}`, `"length"`)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Execution")
		// When the user sends one message.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "finish this"}, nil)
		// Then continuation is in the same bubble without an extra user turn.
		thread, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		msgs := SelectedBranchMessages(&thread)
		if run.Status != RunCompleted || len(msgs) != 2 || msgs[1].Text != "cut rest" {
			t.Fatalf("status %v path %+v", run.Status, msgs)
		}
	})
	for _, tc := range []struct{ name, finish, code string }{
		{"gets an explicit failure when every continuation is cut off", "length", "output_length"},
		{"does not receive a successful status for filtered partial content", "content_filter", "content_filter"},
		{"gets an error when a reasoning passage loops", "stop", "reasoning_loop"},
	} {
		t.Run("user "+tc.name, func(t *testing.T) {
			// Given a partial stream with a terminal reason or looping reasoning.
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				delta := map[string]string{"role": "assistant", "content": "partial"}
				if tc.finish == "stop" {
					delta["reasoning_content"] = strings.Repeat("Let me reconsider the approach once more. ", 200)
				}
				b, _ := json.Marshal(delta)
				chatFrame(w, string(b), fmt.Sprintf("%q", tc.finish))
			})
			s := openRunner(t, Config{MaxSteps: 5})
			fixtureProvider(t, s, url, "openai-compatible", "reasoning-model")
			th := freeChat(t, s.Store, "Execution")
			// When the user asks for a complete reply.
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "finish this"}, nil)
			// Then it terminates with an actionable error.
			if run.Status != RunError || run.ErrorCode != tc.code {
				t.Fatalf("status %v error %q %s", run.Status, run.ErrorCode, run.Error)
			}
		})
	}
	t.Run("user can switch from CLI to a strict provider with an old repeated tool result", func(t *testing.T) {
		// Given one historical invocation, five result revisions and damaged arguments.
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			var d struct {
				Messages []struct {
					Role    string
					Content any
					ID      string `json:"tool_call_id"`
					Calls   []struct {
						Function struct{ Name, Arguments string }
					} `json:"tool_calls"`
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
				t.Error(err)
			}
			var outputs []any
			var valid bool
			for _, m := range d.Messages {
				if m.ID == "cid" {
					outputs = append(outputs, m.Content)
				}
				for _, c := range m.Calls {
					valid = c.Function.Name == "Web_search" && c.Function.Arguments == "{}"
				}
			}
			if !valid || len(outputs) != 1 || outputs[0] != "result-5" {
				t.Errorf("valid call %t, outputs %v", valid, outputs)
			}
			chatReply(w)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Execution")
		ctx := t.Context()
		check(t, s.Store.PutMessage(ctx, Message{ID: "q", ThreadID: th.ID, Role: "user", Text: "Initial query."}))
		hist := Message{ID: "a", ThreadID: th.ID, ParentID: "q", Role: "assistant", Parts: []Part{{Type: PartToolCall, ToolName: "Web search", ToolCallID: "cid", Input: "{broken"}}}
		for i := 1; i <= 5; i++ {
			hist.Parts = append(hist.Parts, Part{Type: PartToolResult, ToolName: "Web search", ToolCallID: "cid", Output: fmt.Sprintf("result-%d", i)})
		}
		check(t, s.Store.PutMessage(ctx, hist))
		check(t, s.Store.SetLeafID(ctx, th.ID, "a"))
		// When the user switches to chat completions.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "continue"}, nil)
		// Then the wire has one valid call and result while stored history is unchanged.
		old, err := s.Store.GetMessage(ctx, "a")
		check(t, err)
		if run.Status != RunCompleted || len(old.Parts) != 6 || old.Parts[0].ToolName != "Web search" {
			t.Fatal(run.Status)
		}
	})
	t.Run("user keeps compacted tool progress through a continuation and a later message", func(t *testing.T) {
		// Given measured usage above the threshold with a small local transcript.
		full := strings.Repeat("original-catalog-item ", 160)
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			b := string(raw)
			switch {
			case !strings.Contains(b, "Which item?"):
				chatFrame(w, `{"role":"assistant","content":"## Active work\n- item-127 selected\n\n## Context\nKeep item-127."}`, `"stop"`)
			case !strings.Contains(b, "lookup-id"):
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"answer","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"lookup-id","type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":85000,"completion_tokens":120,"total_tokens":85120}}

data: [DONE]

`)
			case strings.Contains(b, full) || !strings.Contains(b, "item-127"):
				chatFrame(w, `{"role":"assistant","content":"missing compaction"}`, `"stop"`)
			case strings.Contains(b, "Next question") || strings.Contains(b, "reached the output length limit"):
				chatReply(w)
			default:
				chatFrame(w, `{"role":"assistant","content":"almost "}`, `"length"`)
			}
		})
		s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "lookup"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
			return ToolOutput{Text: "item-127 " + full}, nil
		}}}})
		window := 100000
		check(t, s.SaveProvider(t.Context(), ProviderConfig{ID: "test", PresetID: "openai-chat", ModelID: "gpt-4o", BaseURL: url, Enabled: true, Caps: CapabilityOverrides{ContextWindow: &window}}, fixtureSecret))
		th := freeChat(t, s.Store, "Execution")
		// When the model needs a tool and the user then follows up.
		first := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Which item?"}, nil)
		got, err := s.Store.GetMessage(t.Context(), first.MessageID)
		check(t, err)
		// Then both turns inherit compressed results without losing access to the full tool output.
		if first.Status != RunCompleted || !first.ContextStatus.Compacted || got.Text != "almost finished" || len(first.Tools) != 1 || !strings.Contains(jsonText(got.Parts), full) {
			t.Fatalf("first %v %v %q %s", first.Status, first.ContextStatus, got.Text, first.Error)
		}
		second := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Next question"}, nil)
		got, err = s.Store.GetMessage(t.Context(), second.MessageID)
		check(t, err)
		if second.Status != RunCompleted || got.Text != "finished" {
			t.Fatalf("follow-up %v %q", second.Status, got.Text)
		}
	})
}

func TestAgentGuardedRecovery(t *testing.T) {
	for _, when := range []string{"on high measured usage", "after a context refusal"} {
		t.Run("user keeps a completed short tool result while older history shrinks "+when, func(t *testing.T) {
			// Given a long previous exchange and an operation with a tiny result.
			older := strings.Repeat("archived document ", 1000)
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				b := string(raw)
				switch {
				case !strings.Contains(b, "Process current record"):
					chatFrame(w, `{"role":"assistant","content":"## Context\nPrior record is archived."}`, `"stop"`)
				case !strings.Contains(b, "write-17"):
					usage := 10000
					if when == "on high measured usage" {
						usage = 85000
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, `data: {"id":"answer","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"write-17","type":"function","function":{"name":"record","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":%d,"completion_tokens":120}}

data: [DONE]

`, usage)
				case strings.Contains(b, older):
					if when == "on high measured usage" {
						chatFrame(w, `{"role":"assistant","content":"over budget"}`, `"stop"`)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"message":"context length exceeded"}}`)
				case !strings.Contains(b, "receipt-17") || strings.Count(b, "Process current record") != 1:
					chatFrame(w, `{"role":"assistant","content":"missing receipt or wrong question"}`, `"stop"`)
				default:
					chatReply(w)
				}
			})
			s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "record"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
				return ToolOutput{Text: "receipt-17"}, nil
			}}}})
			window := 100000
			ctx := t.Context()
			check(t, s.SaveProvider(ctx, ProviderConfig{ID: "test", PresetID: "openai-chat", ModelID: "gpt-4o", BaseURL: url, Enabled: true, Caps: CapabilityOverrides{ContextWindow: &window}}, fixtureSecret))
			th := freeChat(t, s.Store, "Execution")
			check(t, s.Store.PutMessage(ctx, Message{ID: "q", ThreadID: th.ID, Role: "user", Text: "Prior document"}))
			check(t, s.Store.PutMessage(ctx, Message{ID: "a", ParentID: "q", ThreadID: th.ID, Role: "assistant", Text: older}))
			check(t, s.Store.SetLeafID(ctx, th.ID, "a"))
			// When the user requests an operation in the same conversation.
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Process current record"}, nil)
			msg, err := s.Store.GetMessage(ctx, run.MessageID)
			check(t, err)
			// Then the agent receives the original receipt exactly once and completes the answer.
			if run.Status != RunCompleted || len(run.Tools) != 1 || msg.Text != "finished" || run.Checkpoint == nil || run.Checkpoint.ThroughMessageID != "a" {
				t.Fatalf("status=%v tools=%d reply=%q error=%s", run.Status, len(run.Tools), msg.Text, run.Error)
			}
		})
	}

	t.Run("user continues safely when a tool argument degenerates into a repeated unit", func(t *testing.T) {
		// Given a model stuck writing a syntactically valid but runaway argument.
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "degenerated into") {
				chatReply(w)
				return
			}
			if strings.Contains(string(b), "runaway-call") {
				chatFrame(w, `{"role":"assistant","content":"tool ran"}`, `"stop"`)
				return
			}
			args, _ := json.Marshal(map[string]string{"code": strings.Repeat("time ", 4000)})
			chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"runaway-call","type":"function","function":{"name":"lookup","arguments":%q}}]}`, args), `"tool_calls"`)
		})
		s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "lookup"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
			return ToolOutput{Text: "ran"}, nil
		}}}})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "Recovery")
		// When asking the model to use its tools.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "find it"}, nil)
		// Then the corrupted operation never ran and its replacement completed.
		msg, err := s.Store.GetMessage(t.Context(), run.MessageID)
		check(t, err)
		if len(run.Tools) != 0 || run.Status != RunCompleted || msg.Text != "finished" {
			t.Fatalf("tools=%d status=%s answer=%q", len(run.Tools), run.Status, msg.Text)
		}
	})
	t.Run("user recovers from an opaque oversized request and keeps a lower window for this provider", func(t *testing.T) {
		// Given a relay with a smaller window than the provider catalog declares.
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 400000 {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			chatReply(w)
		})
		s := openRunner(t, Config{})
		window := 600000
		check(t, s.SaveProvider(t.Context(), ProviderConfig{ID: "test", PresetID: "openai-chat", ModelID: "gpt-4o", BaseURL: url, Enabled: true, Caps: CapabilityOverrides{ContextWindow: &window}}, fixtureSecret))
		th := freeChat(t, s.Store, "Context")
		ctx := t.Context()
		check(t, s.Store.PutMessage(ctx, Message{ID: "a", ThreadID: th.ID, Role: "user", Text: "First question"}))
		check(t, s.Store.PutMessage(ctx, Message{ID: "b", ParentID: "a", ThreadID: th.ID, Role: "assistant", Text: strings.Repeat("large response ", 32000)}))
		check(t, s.Store.SetLeafID(ctx, th.ID, "b"))
		// When asking a short follow-up in this long thread.
		run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Next question"}, nil)
		// Then a smaller prompt succeeded and a new thread has the learned ceiling.
		if run.Status != RunCompleted || run.Checkpoint == nil {
			t.Fatalf("status=%v code=%s", run.Status, run.ErrorCode)
		}
		other := freeChat(t, s.Store, "New")
		follow := sendTurn(t, s, SendRequest{ThreadID: other.ID, Text: "short"}, nil)
		if follow.ContextStatus == nil || follow.ContextStatus.ContextWindow >= window || follow.ContextStatus.ContextWindow < 8000 {
			t.Fatalf("window %+v", follow.ContextStatus)
		}
	})
}
