// Surface: real SQLite conversations and the OpenAI streaming protocol.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestConversationRecovery(t *testing.T) {
	t.Run("user keeps the previous answer when a retry returns no content", func(t *testing.T) {
		// Given a working first answer and a provider returning empty replacements.
		var i atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			if i.Add(1) == 1 {
				chatReply(w)
				return
			}
			chatFrame(w, `{"role":"assistant","content":""}`, `"stop"`)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "")
		orig := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "hello"}, nil)
		// When the user retries the reply.
		events := watchEvents(t, s)
		r, err := s.Rerun(t.Context(), SendRequest{ThreadID: th.ID}, orig.MessageID)
		check(t, err)
		done := terminal(t, events, r, nil)
		saved, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		// Then the old reply remains selected and no empty version survives.
		if done.Status != RunError || saved.LeafID != orig.MessageID || len(saved.Messages) != 2 {
			t.Fatalf("status %s, old path retained %v, messages %d", done.Status, saved.LeafID == orig.MessageID, len(saved.Messages))
		}
	})
	t.Run("user gets an answer after a transient empty stream", func(t *testing.T) {
		// Given a provider that sends an empty first response.
		var i atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			if i.Add(1) == 1 {
				chatFrame(w, `{"role":"assistant","content":""}`, `"stop"`)
				return
			}
			chatReply(w)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "")
		// When submitting a question.
		done := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "hello"}, nil)
		got, err := s.GetThread(t.Context(), th.ID)
		check(t, err)
		// Then one question and one real answer remain.
		if done.Status != RunCompleted || len(got.Messages) != 2 || got.Messages[1].Text != "finished" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("user sees a loop error before a repeating tool exhausts the step limit", func(t *testing.T) {
		// Given a server that repeatedly requests the same lookup.
		var i atomic.Int32
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			n := i.Add(1)
			if n > 26 {
				chatReply(w)
				return
			}
			chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call%d","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`, n), `"tool_calls"`)
		})
		s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "lookup"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
			return ToolOutput{Text: "unchanged"}, nil
		}}}})
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "")
		// When running the task.
		done := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "repeat"}, nil)
		// Then the caller learns that the tool made no progress.
		if done.Status != RunError || len(done.Tools) != 20 || done.ErrorCode != "repeated_tool_call" {
			t.Fatalf("%d %s %q", len(done.Tools), done.Status, done.Error)
		}
	})
}
