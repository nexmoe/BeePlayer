// Surface: BYOK and ACP generation, persisted sidebar history.
package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

func TestTrailingAnswer(t *testing.T) {
	t.Run("user gets a completed answer from a reasoning-only gateway without a replay", func(t *testing.T) {
		// Given a provider that returns only a final reasoning field.
		var requests atomic.Int32
		base := serverFor(t, func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			chatFrame(w, `{"role":"assistant","reasoning_content":"## Finished"}`, `"stop"`)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, base, "custom", "reasoner")
		// When a user sends a message and reads the saved reply.
		r := sendTurn(t, s, SendRequest{ThreadID: freeChat(t, s.Store, "demo").ID, Text: "go"}, nil)
		// Then the answer remains available as text and is never submitted twice.
		if r.Status != RunCompleted || requests.Load() != 1 {
			t.Fatalf("requests=%d status=%s %s", requests.Load(), r.Status, r.Error)
		}
		m, err := s.GetThread(t.Context(), r.ThreadID)
		check(t, err)
		reply := m.Messages[len(m.Messages)-1]
		if reply.Text != "## Finished" || AnswerIndex(reply, false, "") < 0 || AnswerIndex(reply, true, RunRunning) != -1 {
			t.Fatal("missing saved answer")
		}
		// A generic completed status must never override the stream's end decision.
		reply.Parts[AnswerIndex(reply, false, "")].State = "done"
		if AnswerIndex(reply, false, RunCompleted) != -1 {
			t.Fatal("ordinary reasoning exposed after reload")
		}
	})
}

func TestACPTaskPresentation(t *testing.T) {
	// Given a local ACP peer whose child call learns its parent on the result frame.
	home := t.TempDir()
	check(t, os.WriteFile(filepath.Join(home, "stream-recovery-mode"), []byte("task"), 0600))
	exe, err := os.Executable()
	check(t, err)
	s := openRunner(t, Config{Host: acpcli.Host{Home: home}, CLIBinaryPath: exe, Tools: []Tool{{ToolDef: ToolDef{Name: "read_fixture"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) { return ToolOutput{}, nil }}}})
	check(t, s.SaveProvider(t.Context(), ProviderConfig{ID: "cli-gemini", Kind: ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
	// When the task streams its own thoughts and text immediately before the main answer.
	run := sendTurn(t, s, SendRequest{ThreadID: freeChat(t, s.Store, "ACP task").ID, Text: "Compare films"}, nil)
	m, err := s.Store.GetMessage(t.Context(), run.MessageID)
	check(t, err)
	// Then the main answer can be copied independently and the child transcript survives reload.
	var owned []PartKind
	for _, p := range m.Parts {
		if p.ParentToolCallID == "task" {
			owned = append(owned, p.Type)
		}
	}
	if run.Status != RunCompleted || m.Text != "Parent answer" || m.Thinking != "" || len(owned) != 4 || owned[0] != PartToolCall || owned[1] != PartToolResult || owned[2] != PartReasoning || owned[3] != PartText {
		t.Fatalf("status=%s err=%s text=%q thinking=%q children=%v", run.Status, run.Error, m.Text, m.Thinking, owned)
	}
}

func postTaskTranscript(post func(*jsjson.Object) error) error {
	meta := jsjson.Obj("claudeCode", jsjson.Obj("parentToolUseId", "task"))
	for _, u := range []*jsjson.Object{
		jsjson.Obj("sessionUpdate", "tool_call", "toolCallId", "task", "title", "Task", "rawInput", jsjson.Obj("description", "Compare films"), "status", "in_progress"),
		jsjson.Obj("sessionUpdate", "tool_call", "toolCallId", "sub", "title", "Read", "rawInput", jsjson.Obj("path", "file"), "status", "in_progress"),
		jsjson.Obj("sessionUpdate", "tool_call_update", "toolCallId", "sub", "_meta", meta, "rawOutput", "Result", "status", "completed"),
		jsjson.Obj("sessionUpdate", "agent_thought_chunk", "_meta", meta, "content", jsjson.Obj("type", "text", "text", "Child thinking")),
		jsjson.Obj("sessionUpdate", "agent_message_chunk", "parentToolCallId", "task", "content", jsjson.Obj("type", "text", "text", "Child answer")),
		jsjson.Obj("sessionUpdate", "tool_call_update", "toolCallId", "task", "rawOutput", "done", "status", "completed"),
		jsjson.Obj("sessionUpdate", "agent_message_chunk", "content", jsjson.Obj("type", "text", "text", "Parent answer")),
	} {
		if err := post(u); err != nil {
			return err
		}
	}
	return nil
}

func TestClaudeTaskTranscript(t *testing.T) {
	// Given a local Claude subagent transcript bound to the current Task by its meta file.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-example", "current", "subagents")
	check(t, os.MkdirAll(dir, 0700))
	check(t, os.WriteFile(filepath.Join(dir, "agent-child.meta.json"), []byte(`{"toolUseId":"task"}`), 0600))
	check(t, os.WriteFile(filepath.Join(dir, "agent-child.jsonl"), []byte(`{"type":"assistant","uuid":"u1","message":{"content":[{"type":"thinking","thinking":"Child notes"},{"type":"text","text":"Child details"}]}}
`), 0600))
	s := openRunner(t, Config{Host: acpcli.Host{Home: home}})
	turn := newChunkTestTurn(t, s, ProviderACPCLI)
	turn.cfg.ID = "cli-claude"
	turn.run.ACPSessionID = "current"
	// When the adapter forwards only child tool activity.
	turn.chunk(ai.StreamPart{Type: "tool-call", ToolCallID: "task", ToolName: "Task"})
	turn.chunk(ai.StreamPart{Type: "tool-call", ToolCallID: "read", ToolName: "Read", ProviderMetadata: provider.ProviderMetadata{"acp": jsjson.Obj("parentToolCallId", "task")}})
	turn.chunk(ai.StreamPart{Type: "tool-result", ToolCallID: "read", ToolName: "Read", Output: "Child output"})
	turn.chunk(ai.StreamPart{Type: "tool-result", ToolCallID: "task", ToolName: "Task", Output: "Compared"})
	turn.chunk(ai.StreamPart{Type: "text-delta", ID: "main", Text: "Conclusion"})
	// Then the card has both blocks once, and switching models only replays the main exchange.
	var words []string
	for _, pt := range turn.msg.Parts {
		if pt.ParentToolCallID == "task" && pt.Text != "" {
			words = append(words, pt.Text)
		}
	}
	if strings.Join(words, "/") != "Child notes/Child details" || turn.msg.Text != "Conclusion" {
		t.Fatalf("transcript %q, main reply %q", words, turn.msg.Text)
	}
	wire, err := json.Marshal(replay(turn.msg, nil, false))
	check(t, err)
	if strings.Contains(string(wire), "Child") || !strings.Contains(string(wire), "Conclusion") || !strings.Contains(string(wire), "Compared") {
		t.Fatalf("replay: %s", wire)
	}
}
