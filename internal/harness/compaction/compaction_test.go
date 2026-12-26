package compaction

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	harness "github.com/nexmoe/BeePlayer/internal/harness/shared"
)

func TestEstimateTokens(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
	}{
		{"", 0}, {"hello world!", 3}, {"你好世界", 2},
		{"漢字かなカナ한글", 4}, {"𠀀𠀁𠀂", 2}, {"你好abcd", 2}, {"🙂🙂", 1},
		{"abcd data:image/png;base64,YWJjZA==", 1602},
		{"DATA:IMAGE/PNG;BASE64," + strings.Repeat("a", 100_000), 1600},
	} {
		if got := EstimateTokens(tc.text); got != tc.want {
			t.Errorf("EstimateTokens(%q) = %d, want %d", tc.text[:min(40, len(tc.text))], got, tc.want)
		}
	}
}

func call(id string) harness.Part {
	return harness.Part{Type: harness.PartToolCall, ToolCallID: id, ToolName: "read_transcript"}
}

func toolResult(id, output string) harness.Part {
	return harness.Part{Type: harness.PartToolResult, ToolCallID: id, ToolName: "read_transcript", Output: output}
}

func TestRepairHistory(t *testing.T) {
	inline := call("inline")
	inline.Output = "inline result"
	denied := call("denied")
	denied.State, denied.ErrorText = "output-denied", "Denied by user"
	history := []harness.Message{
		{ID: "user1", Role: "user", Text: "Get the transcript"},
		{ID: "assistant1", Role: "assistant", RunID: "run1", Parts: []harness.Part{call("open1"), call("complete"), inline, denied}},
		{ID: "tool1", Role: "tool", RunID: "run1", Parts: []harness.Part{toolResult("complete", "ok")}},
		{ID: "user2", Role: "user"},
		{ID: "assistant2", Role: "assistant", RunID: "run2", Parts: []harness.Part{call("open1"), call("wrong-run")}},
		{ID: "tool2", RunID: "run1", Role: "tool", Parts: []harness.Part{toolResult("wrong-run", "from a previous run")}},
		{ID: "tool3", RunID: "run2", Role: "tool", Parts: []harness.Part{toolResult("open1", "new result")}},
	}
	got := (HistoryRepairer{}).RepairHistory(history)
	if len(history[1].Parts) != 4 || len(got[1].Parts) != 6 || len(got[4].Parts) != 3 {
		t.Fatalf("unexpected repaired part lists: %v %v", got[1].Parts, got[4].Parts)
	}
	for i, expected := range []string{"open1", "denied", "wrong-run"} {
		part := []harness.Part{got[1].Parts[4], got[1].Parts[5], got[4].Parts[2]}[i]
		if part.ToolCallID != expected || part.Type != harness.PartToolResult || !part.IsError || part.Output == nil ||
			part.ToolName != "read_transcript" || part.ErrorText == "" {
			t.Fatalf("invalid repair: %+v", part)
		}
	}
	if got[1].Parts[5].ErrorText != denied.ErrorText || !reflect.DeepEqual(got[2], history[2]) {
		t.Fatalf("repair lost error text or altered valid result: %v", got)
	}
	if twice := RepairHistory(got); !reflect.DeepEqual(twice, got) {
		t.Fatalf("repair is not idempotent: %v -> %v", got, twice)
	}
}

func TestRepairDuplicateToolCallWithinMessage(t *testing.T) {
	history := []harness.Message{
		{ID: "assistant", Role: "assistant", Parts: []harness.Part{call("id"), call("id"), toolResult("id", "second result")}},
	}
	repaired := RepairHistory(history)
	parts := repaired[0].Parts
	if len(parts) != 4 || !parts[1].IsError || parts[2].Type != harness.PartToolCall || parts[3].Output != "second result" {
		t.Fatalf("duplicated call repair: %v", parts)
	}
	if !reflect.DeepEqual(repaired, RepairHistory(repaired)) {
		t.Fatal("duplicate calls were repaired again")
	}
}

func TestCompactClearsConsumedOutputsFirst(t *testing.T) {
	old := strings.Repeat("old transcript ", 600)
	recent := "recent search result"
	history := []harness.Message{
		{ID: "u0", Role: "user", Text: "read the transcript"},
		{ID: "c0", ParentID: "u0", Role: "assistant", Parts: []harness.Part{call("old")}},
		{ID: "r0", ParentID: "c0", Role: "tool", Parts: []harness.Part{toolResult("old", old)}},
		{ID: "a0", ParentID: "r0", Role: "assistant", Text: "I read the transcript."},
		{ID: "u1", ParentID: "a0", Role: "user", Text: "What happens at the end?"},
		{ID: "c1", ParentID: "u1", Role: "assistant", Parts: []harness.Part{call("new")}},
		{ID: "r1", ParentID: "c1", Role: "tool", Parts: []harness.Part{toolResult("new", recent)}},
	}
	input := Input{Messages: history, ContextWindow: 1000}
	got, err := Compact(t.Context(), input, func(context.Context, SummaryRequest) (harness.Checkpoint, error) {
		t.Fatal("phase one dropped context below threshold, so summarizer should not run")
		return harness.Checkpoint{}, nil
	})
	if err != nil || got.PrunedOutputs != 1 || got.EstimatedTokens >= 800 || got.Checkpoint != nil || len(got.Messages) != len(history) {
		t.Fatalf("phase one: %+v, %v", got, err)
	}
	stub, ok := got.Messages[2].Parts[0].Output.(ToolOutputStub)
	if !ok || stub.MessageID != "r0" || stub.ToolCallID != "old" {
		t.Fatalf("read_history stub: %#v", got.Messages[2].Parts[0].Output)
	}
	serialized, err := json.Marshal(stub)
	if err != nil || !strings.Contains(string(serialized), `"messageId":"r0"`) {
		t.Fatalf("stub wire format: %s %v", serialized, err)
	}
	if got.Messages[6].Parts[0].Output != recent || history[2].Parts[0].Output != old || got.Messages[3].ParentID != "r0" {
		t.Fatal("compaction changed recent tools, stored history, or branch links")
	}
	input.Messages = got.Messages
	repeated, err := Compact(t.Context(), input, nil)
	if err != nil || repeated.PrunedOutputs != 0 || !reflect.DeepEqual(repeated.Messages, got.Messages) {
		t.Fatalf("second pass: %+v, %v", repeated, err)
	}
}

func TestCompactSummarizesPrefixAndPreservesCheckpoint(t *testing.T) {
	previous := &harness.Checkpoint{
		ThroughMessageID: "old", Goal: "Explain the film", Summary: "Previous chapter",
		WorkingNotes: "old notes", Terminology: map[string]string{"TC": "timecode", "D": "old"},
		CoveredTimeRanges: []harness.TimeRange{{StartSec: 0, EndSec: 20}}, RemainingWork: []string{"review finale"},
	}
	history := []harness.Message{
		{ID: "old", Role: "assistant", Text: strings.Repeat("covered ", 500)},
		{ID: "u0", ParentID: "old", Role: "user", Text: "Read the next part"},
		{ID: "c0", ParentID: "u0", Role: "assistant", Parts: []harness.Part{call("read")}},
		{ID: "r0", ParentID: "c0", Role: "tool", Parts: []harness.Part{toolResult("read", strings.Repeat("transcript ", 500))}},
		{ID: "a0", ParentID: "r0", Role: "assistant", Text: strings.Repeat("phase two stays above threshold ", 200)},
		{ID: "u1", ParentID: "a0", Role: "user", Text: "What happened after that?"},
		{ID: "a1", ParentID: "u1", Role: "assistant", Text: "I will look."},
	}
	input := Input{Messages: history, ContextWindow: 1500, Previous: previous, WorkingNotes: "active notes"}
	calls := 0
	got, err := Compact(t.Context(), input, func(_ context.Context, req SummaryRequest) (harness.Checkpoint, error) {
		calls++
		if req.Previous != previous || req.WorkingNotes != "active notes" || len(req.Messages) != 4 ||
			req.Messages[0].ID != "u0" || req.Messages[3].ID != "a0" {
			t.Fatalf("summary request: %+v", req)
		}
		if _, ok := req.Messages[2].Parts[0].Output.(ToolOutputStub); !ok {
			t.Fatalf("phase one output missing: %v", req.Messages[2].Parts)
		}
		return harness.Checkpoint{
			ThroughMessageID: "incorrect", Summary: "The next chapter ends on a cliffhanger.",
			CoveredTimeRanges: []harness.TimeRange{{StartSec: 0, EndSec: 20}, {StartSec: 20, EndSec: 90}},
			Terminology:       map[string]string{"D": "new"}, WorkingNotes: "model paraphrase",
		}, nil
	})
	if err != nil || calls != 1 || got.PrunedOutputs != 1 || got.EstimatedTokens >= 1200 || len(got.Messages) != 2 {
		t.Fatalf("phase two: %+v, calls %d, error %v", got, calls, err)
	}
	cp := got.Checkpoint
	if cp == nil || cp.ThroughMessageID != "a0" || cp.Goal != "Explain the film" || cp.WorkingNotes != "active notes" ||
		len(cp.CoveredTimeRanges) != 2 || cp.Terminology["TC"] != "timecode" || cp.Terminology["D"] != "new" ||
		!slices.Equal(cp.RemainingWork, []string{"review finale"}) || previous.Terminology["D"] != "old" {
		t.Fatalf("checkpoint: %+v", cp)
	}
	if got.CompactionPart == nil || got.CompactionPart.Type != harness.PartCompaction || got.CompactionPart.Checkpoint != cp ||
		got.Messages[0].ParentID != "a0" || history[3].Parts[0].Output == nil {
		t.Fatalf("checkpoint marker or remaining branch: %+v", got)
	}
	input.Previous = cp
	reused, err := Compact(t.Context(), input, nil)
	if err != nil || reused.Checkpoint != cp || len(reused.Messages) != 2 || reused.CompactionPart != nil {
		t.Fatalf("checkpoint reuse: %+v %v", reused, err)
	}
	input.Previous = &harness.Checkpoint{ThroughMessageID: "other-branch"}
	otherBranch, err := Compact(t.Context(), input, nil)
	if err != nil || otherBranch.Checkpoint != nil || len(otherBranch.Messages) != len(history) {
		t.Fatalf("cross-branch checkpoint was applied: %+v %v", otherBranch, err)
	}
}

func TestCompactThresholdAndToolBoundary(t *testing.T) {
	history := []harness.Message{
		{ID: "p", Role: "assistant", Text: strings.Repeat("a", 400)},
		{ID: "c", Role: "assistant", Parts: []harness.Part{call("one")}},
		{ID: "r", Role: "tool", Parts: []harness.Part{toolResult("one", "ok")}},
	}
	size := estimateHistory(history, nil, 0)
	input := Input{Messages: history, ContextWindow: size * 2, KeepRecent: 1}
	calls := 0
	summary := func(_ context.Context, req SummaryRequest) (harness.Checkpoint, error) {
		calls++
		if len(req.Messages) != 1 || req.Messages[0].ID != "p" {
			t.Fatalf("summarized across a tool call/result boundary: %v", req.Messages)
		}
		return harness.Checkpoint{Goal: "remember p"}, nil
	}
	below, err := Compact(t.Context(), input, summary)
	if err != nil || calls != 0 || below.Checkpoint != nil {
		t.Fatalf("below threshold: %+v %v", below, err)
	}
	input.ContextWindow = 5 * size
	input.OverheadTokens = 3 * size
	got, err := Compact(t.Context(), input, summary)
	if err != nil || calls != 1 || len(got.Messages) != 2 || got.Messages[0].ID != "c" || got.Messages[1].ID != "r" {
		t.Fatalf("exactly at threshold: %+v calls %d, error %v", got, calls, err)
	}
}

func TestCompactFailureAndCancellation(t *testing.T) {
	input := Input{
		ContextWindow: 300,
		Messages: []harness.Message{
			{ID: "old", Role: "assistant", Text: strings.Repeat("old ", 400), Parts: []harness.Part{call("open")}},
			{ID: "user", Role: "user"}, {ID: "recent", Role: "assistant"},
		},
	}
	failed := errors.New("summarizer unavailable")
	got, err := Compact(t.Context(), input, func(context.Context, SummaryRequest) (harness.Checkpoint, error) {
		return harness.Checkpoint{}, failed
	})
	if !errors.Is(err, failed) || len(got.Messages) != 3 || len(got.Messages[0].Parts) != 2 || !got.Messages[0].Parts[1].IsError {
		t.Fatalf("failure should preserve repaired history: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compact(ctx, input, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled compact: %v", err)
	}
	input.Previous = &harness.Checkpoint{ThroughMessageID: "old"}
	input.Messages[0].Role = "user"
	input.Messages[1].Role = "tool"
	input.Messages[1].Parts = []harness.Part{toolResult("open", "ok")}
	got, err = Compact(t.Context(), input, nil)
	if err != nil || got.Checkpoint != nil || len(got.Messages) != len(input.Messages) {
		t.Fatalf("checkpoint split a tool pair: %+v %v", got, err)
	}
}
