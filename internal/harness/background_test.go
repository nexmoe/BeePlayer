package harness

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

// A TaskOutput from a newer prompt must not steal the active branch or
// overwrite a tool with a reused ID in the new run.
func TestTaskOutputSettlesOriginalRun(t *testing.T) {
	s := openRunner(t, Config{})
	ctx := t.Context()
	tr := newChunkTestTurn(t, s, ProviderACPCLI)
	tid := tr.thread.ID
	old := Message{ID: "previous", Role: "assistant", ThreadID: tid, RunID: "old", Parts: []Part{
		{Type: PartToolCall, ToolCallID: "call", ToolName: "Task", State: string(ToolBackground)},
		{Type: PartToolResult, ToolCallID: "call", ToolName: "Task", State: string(ToolBackground), Output: "launched", BackgroundTaskID: "job"},
	}}
	check(t, s.Store.PutMessage(ctx, old))
	check(t, s.Store.PutRun(ctx, Run{ID: "old", ThreadID: tid, MessageID: old.ID, Status: RunCompleted, Tools: []ToolCall{{ID: "call", Name: "Task", Status: ToolBackground}}}))
	tr.msg.ParentID = old.ID
	tr.run.Tools = []ToolCall{{ID: "call", Name: "Read", Status: ToolRunning}}
	check(t, s.Store.PutMessage(ctx, tr.msg))
	check(t, s.Store.PutRun(ctx, tr.run))
	check(t, s.Store.SetLeafID(ctx, tid, tr.msg.ID))
	before, err := s.GetThread(ctx, tid)
	check(t, err)
	tr.thread = before
	answer := func(status string) {
		tr.taskOutput(Part{ToolName: "TaskOutput", Input: map[string]any{"task_id": "job"}, Output: map[string]any{"task": map[string]any{"status": status, "result": "found"}}})
	}
	answer("running")
	answer("completed")
	answer("failed") // duplicate stale notification
	if s.updateTask(ctx, old.ID, "call", nil, &acpcli.SideChannelResult{Output: "late", IsError: true}) {
		t.Fatal("late update replaced a terminal result")
	}
	after, err := s.GetThread(ctx, tid)
	check(t, err)
	if after.LeafID != tr.msg.ID || after.Seq != before.Seq+1 {
		t.Fatalf("branch changed, seq %d -> %d, leaf %q", before.Seq, after.Seq, after.LeafID)
	}
	r, err := s.Store.GetRun(ctx, tr.run.ID)
	check(t, err)
	if r.Status != RunRunning || r.Tools[0].Status != ToolRunning {
		t.Fatal(r)
	}
	r, err = s.Store.GetRun(ctx, old.RunID)
	check(t, err)
	if r.Status != RunCompleted || r.Tools[0].Status != ToolCompleted {
		t.Fatal(r)
	}
	m, err := s.Store.GetMessage(ctx, old.ID)
	check(t, err)
	if m.Parts[0].State != "completed" || m.Parts[1].State != "output-available" || m.Parts[1].IsError {
		t.Fatal(m.Parts)
	}
}
