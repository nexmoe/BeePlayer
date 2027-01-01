// Surface: sidebar conversation, native MyGo stream and restored history.
package agentpane

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func TestAlmaTurnPresentation(t *testing.T) {
	for _, kind := range []harness.ProviderKind{harness.ProviderBYOK, harness.ProviderACPCLI} {
		t.Run("user reads a table split across "+string(kind)+" message blocks", func(t *testing.T) {
			// Given a table with a different output item for the separator and row.
			head := "## Films\n\n| Film | Year |\n"
			tail := "|---|---|\n| Arrival | 2016 |\n"
			m := harness.Message{ID: "answer", Role: "assistant", Parts: []harness.Part{{Type: harness.PartText, Text: head}}}
			msg, live := ui.NewSignalFunc(m, nil), ui.NewSignal(true)
			run := &harness.Run{ProviderKind: kind, Status: harness.RunCompleted}
			tt := ui.NewTester(func() {
				renderStreamingAssistantMessageParts(newReplyUIState(), msg, ui.NewSignalFunc(run, nil), nil, live, replyOptions{SidebarWidth: 420, DisableAnim: true})
			}, 420, 500)
			t.Cleanup(tt.Close)
			tt.Frame()
			// When a second text block arrives and the user later reopens the thread.
			m.Parts = append(slices.Clone(m.Parts), harness.Part{Type: harness.PartText, Text: tail})
			msg.Set(m)
			tt.Advance(time.Second)
			if !tt.HasText("Arrival") || !tt.HasText("2016") {
				t.Fatalf("table during streaming: %v", tt.Texts())
			}
			live.Set(false)
			tt.Advance(time.Second)
			old := ui.NewTester(func() {
				renderAssistantMessageParts(newReplyUIState(), m, run, nil, false, replyOptions{SidebarWidth: 420})
			}, 420, 500)
			t.Cleanup(old.Close)
			old.Frame()
			// Then both presentations expose the actual cells without duplicating the title.
			for _, view := range []*ui.Tester{tt, old} {
				if !view.HasText("Arrival") || !view.HasText("2016") || !view.HasText("Table") {
					t.Errorf("broken table: %v", view.Texts())
				}
			}
		})
	}
	t.Run("user sees a final answer in the last reasoning block only after successful completion", func(t *testing.T) {
		// Given a provider that placed its answer in a reasoning block.
		m := harness.Message{ID: "answer", Role: "assistant", Parts: []harness.Part{{Type: harness.PartReasoning, Text: "## Answer"}}}
		// When the user opens normal, interrupted and signed messages.
		for _, tc := range []struct {
			status harness.RunStatus
			meta   string
			want   bool
		}{{harness.RunCompleted, "", true}, {harness.RunError, "", false}, {harness.RunAborted, "", false}, {harness.RunCompleted, `{"anthropic":{"signature":"opaque"}}`, false}, {harness.RunCompleted, `{"anthropic":{"redactedData":"hidden"}}`, false}} {
			m.Parts[0].ProviderMetadata = json.RawMessage(tc.meta)
			tt := ui.NewTester(func() {
				renderAssistantMessageParts(newReplyUIState(), m, &harness.Run{Status: tc.status}, nil, false, replyOptions{SidebarWidth: 420})
			}, 420, 460)
			tt.Frame()
			// Then only the completed unsigned reply becomes the visible heading.
			if tt.HasText("Answer") != tc.want {
				t.Errorf("status=%s metadata=%q: %v", tc.status, tc.meta, tt.Texts())
			}
			tt.Close()
		}
	})
	t.Run("user opens reasoning with the first of two images without duplicate cards", func(t *testing.T) {
		// Given two generated files referenced both by the message and its artifacts.
		m := harness.Message{ID: "answer", Role: "assistant", RunID: "r", Parts: []harness.Part{{Type: harness.PartReasoning, Text: "Draft notes"}}}
		arts := []agent.ArtifactRef{}
		for _, id := range []string{"draft", "final"} {
			m.Parts = append(m.Parts, harness.Part{Type: harness.PartFile, URL: "artifact://" + id, MediaType: "image/png", Text: id, ArtifactIDs: []string{id}})
			arts = append(arts, agent.ArtifactRef{ID: id, RunID: "r", Kind: "image", Name: id})
		}
		tt := ui.NewTester(func() {
			renderAssistantMessageParts(newReplyUIState(), m, nil, arts, false, replyOptions{SidebarWidth: 400, DisableAnim: true})
		}, 400, 1500)
		t.Cleanup(tt.Close)
		tt.Frame()
		// When the user views the answer and opens the thinking section.
		if tt.HasText("draft") || !tt.HasText("final") {
			t.Errorf("preview should be folded: %v", tt.Texts())
		}
		if err := tt.Click("Expand activity"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		// Then each file appears once, with the draft next to the reasoning.
		for _, label := range []string{"draft", "final", "Draft notes"} {
			count := 0
			for _, s := range tt.Texts() {
				if s == label {
					count++
				}
			}
			if count != 1 {
				t.Errorf("expected %q once, got %v", label, tt.Texts())
			}
		}
	})
	t.Run("user expands an entire reply including a nested task and folds it again", func(t *testing.T) {
		// Given one selected branch with a task, its own notes and tools, then the parent reply.
		var parts []harness.Part
		if err := json.Unmarshal([]byte(`[
 {"type":"reasoning","text":"First inspection"},
 {"type":"tool-call","toolName":"Task","toolCallId":"parent","input":{"description":"Compare films"},"state":"output-available"},
 {"type":"text","text":"Child answer","parentToolCallId":"parent"},
 {"type":"reasoning","text":"Child notes","parentToolCallId":"parent"},
 {"type":"tool-call","toolName":"Read","toolCallId":"reader","parentToolCallId":"parent","state":"output-available","input":{"file_path":"file.txt"}},
 {"type":"tool-result","toolName":"Read","toolCallId":"reader","output":"Child tool output"},
 {"type":"text","text":"Visible conclusion"}]`), &parts); err != nil {
			t.Fatal(err)
		}
		a := New(Host{DisableAnimations: ui.NewSignal(true), ChatScope: "demo", Active: func() bool { return true }, Post: func(f func()) bool { f(); return true }, Show: func() {}})
		a.cacheThread(harness.Thread{ID: "chat", LeafID: "reply", FreeChat: true, Messages: []harness.Message{
			{ID: "ask", Role: "user", Text: "Go"}, {ID: "reply", ParentID: "ask", Role: "assistant", Parts: parts},
		}}, nil, nil)
		a.activeThreadID.Set("chat")
		tt := ui.NewTester(func() { a.renderMessageBranch("chat", ui.NewSignal(float32(460)), ui.NewSignal(float32(1600))) }, 460, 1600)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		if !tt.HasText("Visible conclusion") || !tt.HasText("Child answer") || tt.HasText("Child notes") {
			t.Errorf("unexpected top level: %v", tt.Texts())
		}
		// When the user folds the automatic Task, opens every detail and closes them.
		for _, action := range []string{"Collapse all", "Expand all", "Collapse all"} {
			if err := tt.Click(action); err != nil {
				t.Fatalf("%v, %v", err, tt.Texts())
			}
			tt.Advance(time.Second)
			// Then all sections follow the toggle and the final answer stays visible.
			for _, name := range []string{"First inspection", "Child answer", "Child notes", "Child tool output"} {
				if tt.HasText(name) != (action == "Expand all") {
					t.Errorf("after %s expected %q toggled: %v", action, name, tt.Texts())
				}
			}
			if !tt.HasText("Visible conclusion") {
				t.Fatal("lost conclusion")
			}
		}
		if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
			t.Errorf("reactivity: %v %v", tt.Untracked(), tt.OwnedWrites())
		}
	})
}

// Alma turnfold_test.go TestTurnFoldOneCall and TestTurnFoldWhileStreaming.
func TestTurnFoldWhileStreaming(t *testing.T) {
	// Given a live reply with one tool on the selected branch.
	a := New(Host{DisableAnimations: ui.NewSignal(true), ChatScope: "demo", Active: func() bool { return true }, Post: func(f func()) bool { f(); return true }, Show: func() {}})
	tool := harness.Part{Type: harness.PartToolCall, ToolName: "Read", ToolCallID: "one", State: "output-available", Output: "First result"}
	m := harness.Message{ID: "reply", ParentID: "ask", Role: "assistant", Parts: []harness.Part{tool}}
	a.cacheThread(harness.Thread{ID: "chat", LeafID: m.ID, FreeChat: true, Messages: []harness.Message{{ID: "ask", Role: "user", Text: "Go"}, m}}, nil, nil)
	a.activeThreadID.Set("chat")
	a.streamMsg.Set(m)
	a.streamMsgID.Set(m.ID)
	a.streamActive.Set(true)
	tt := ui.NewTester(func() { a.renderMessageBranch("chat", ui.NewSignal(float32(460)), ui.NewSignal(float32(1200))) }, 460, 1200)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v, %v", err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	// The live segment starts open. Collapse it before expanding every detail.
	click("Collapse all")
	// When the user opens the call, folds it, and another tool arrives.
	click("Expand all")
	if !tt.HasText("First result") {
		t.Fatalf("no detail: %v", tt.Texts())
	}
	click("Collapse all")
	tool.ToolCallID, tool.Output = "two", "Second result"
	m.Parts = append(slices.Clone(m.Parts), tool, harness.Part{Type: harness.PartToolCall, ToolName: "Task", ToolCallID: "later", State: "input-available"}, harness.Part{Type: harness.PartText, Text: "Later task", ParentToolCallID: "later"})
	a.streamMsg.Set(m)
	tt.Advance(time.Second)
	if tt.HasText("First result") || tt.HasText("Second result") || tt.HasText("Later task") {
		t.Fatalf("reopened on update: %v", tt.Texts())
	}
	// Then the rail stayed closed until explicitly reopened, with both outputs.
	click("Expand all")
	if !tt.HasText("First result") || !tt.HasText("Second result") || !tt.HasText("Later task") {
		t.Fatalf("missing results: %v", tt.Texts())
	}
	if len(tt.Untracked())+len(tt.OwnedWrites()) > 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.OwnedWrites())
	}
}

func TestTaskApprovalWhileStreaming(t *testing.T) {
	// Given a running task with a manually closed card.
	task := harness.Part{Type: harness.PartToolCall, ToolName: "Agent", ToolCallID: "agent", State: "input-available"}
	m := harness.Message{ID: "reply", Role: "assistant", Parts: []harness.Part{task, {Type: harness.PartText, ParentToolCallID: "agent", Text: "Checking files"}}}
	msg := ui.NewSignalFunc(m, nil)
	tt := ui.NewTester(func() {
		renderStreamingAssistantMessageParts(newReplyUIState(), msg, nil, nil, ui.NewSignal(true), replyOptions{SidebarWidth: 420, DisableAnim: true})
	}, 420, 1600)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	for i := 0; i < 3; i++ {
		if err := tt.Click("Agent"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if tt.HasText("Checking files") != (i == 1) {
			t.Fatalf("manual toggle: %v", tt.Texts())
		}
	}
	// When its child tool requests approval.
	child := harness.Part{Type: harness.PartToolCall, ToolName: "create_clip", ToolCallID: "two", ParentToolCallID: "agent", State: "approval-requested", Approval: &harness.ApprovalRequest{ID: "clip", ToolName: "create_clip", Reason: "Confirm export"}}
	m.Parts = append(slices.Clone(m.Parts), child)
	msg.Set(m)
	tt.Advance(time.Second)
	// Then the prompt is actionable inside the task, even after another fold attempt.
	if err := tt.Click("Agent"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Confirm export") || !tt.HasText("Allow") {
		t.Fatalf("approval hidden: %v", tt.Texts())
	}
	child.State = "denied"
	m.Parts = append(slices.Clone(m.Parts[:2]), child)
	msg.Set(m)
	tt.Advance(time.Second)
	if tt.HasText("Confirm export") || tt.HasText("Checking files") {
		t.Fatalf("did not restore: %v", tt.Texts())
	}
}

func TestLateImageRegistration(t *testing.T) {
	// Given two file parts whose image cache paths arrive on the next patch.
	m := harness.Message{ID: "reply", Role: "assistant", RunID: "r", Parts: []harness.Part{
		{Type: harness.PartReasoning, Text: "Draft notes", State: "done"},
		{Type: harness.PartFile, URL: "artifact://draft", MediaType: "image/png"},
		{Type: harness.PartFile, URL: "artifact://final", MediaType: "image/png"},
	}}
	arts := ui.NewSignalFunc([]agent.ArtifactRef(nil), nil)
	tt := ui.NewTester(func() {
		renderStreamingAssistantMessageParts(newReplyUIState(), ui.NewSignalFunc(m, nil), nil, arts, ui.NewSignal(false), replyOptions{SidebarWidth: 420, DisableAnim: true})
	}, 420, 1100)
	t.Cleanup(tt.Close)
	tt.Frame()
	if err := tt.Click("Expand activity"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	// When both images are registered without changing the file part IDs.
	arts.Set([]agent.ArtifactRef{{ID: "draft", Name: "First image", Kind: "image", RunID: "r"}, {ID: "final", Name: "Final image", Kind: "image", RunID: "r"}})
	tt.Advance(time.Second)
	// Then the already-mounted draft and final card both resolve their real captions.
	if !tt.HasText("First image") || !tt.HasText("Final image") {
		t.Errorf("stale images: %v", tt.Texts())
	}
}
