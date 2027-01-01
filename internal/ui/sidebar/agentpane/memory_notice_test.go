// Surface: Agent chat activity in streamed and saved replies.
package agentpane

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestChatMemoryChanges(t *testing.T) {
	for _, tc := range []struct{ action, tool string }{{"created", "remember"}, {"updated", "remember"}, {"deleted", "forget"}, {"unchanged", "remember"}} {
		t.Run("user sees the confirmed memory outcome "+tc.action, func(t *testing.T) {
			// Given a change that has not yet succeeded.
			msg := harness.Message{ID: "msg", Role: "assistant", Parts: []harness.Part{{Type: harness.PartToolCall, ToolName: tc.tool, ToolCallID: "c", State: "running"}}}
			active := ui.NewSignal(true)
			stream := ui.NewSignalFunc(msg, nil)
			tt := ui.NewTester(func() {
				renderStreamingAssistantMessageParts(newReplyUIState(), stream, nil, nil, active, replyOptions{DisableAnim: true})
			}, 420, 620)
			t.Cleanup(tt.Close)
			tt.Frame()
			label := i18n.T("sidebar.agent.memory." + tc.action)
			if tt.HasText(label) {
				t.Fatalf("claimed success while waiting: %v", tt.Texts())
			}
			// When the tool confirms its result.
			msg.Parts = append(msg.Parts, harness.Part{Type: harness.PartToolResult, ToolName: tc.tool, ToolCallID: "c", State: "output-available", Output: map[string]any{"action": tc.action, "id": "1"}}, harness.Part{Type: harness.PartText, Text: "Done."})
			stream.Set(msg)
			active.Set(false)
			tt.Advance(time.Second)
			// Then the result is visible without opening tool details, also after reopening the chat.
			if !tt.HasText(label) {
				t.Errorf("live: %v", tt.Texts())
			}
			hist := ui.NewTester(func() {
				renderAssistantMessageParts(newReplyUIState(), msg, nil, nil, false, replyOptions{DisableAnim: true})
			}, 420, 620)
			t.Cleanup(hist.Close)
			hist.Frame()
			if !hist.HasText(label) {
				t.Errorf("saved: %v", hist.Texts())
			}
		})
	}
}
