// Adapted from Alma server-go/internal/compaction.
// Copyright (c) 2025-2026 yetone. MIT license, see ../modelcaps/LICENSE.alma.

// Package compaction repairs interrupted tool histories and reduces the
// context sent to a model for the selected conversation branch.
package compaction

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	harness "github.com/nexmoe/BeePlayer/internal/harness/shared"
)

const (
	imageTokens    = 1600
	minPruneTokens = 150
)

var imageData = regexp.MustCompile(`(?i)data:image/[a-z0-9.+_-]+(?:;[a-z0-9+=._-]+)*;base64,[a-z0-9+/_=\r\n%-]+`)

// EstimateTokens estimates one token per two CJK characters or four other
// UTF-16 units. Inline images contribute a fixed estimate per image.
func EstimateTokens(text string) int {
	cjk, other, tokens, start := 0, 0, 0, 0
	count := func(fragment string) {
		for _, r := range fragment {
			if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo) {
				cjk++
			} else {
				other += utf16.RuneLen(r)
			}
		}
	}
	if strings.Contains(strings.ToLower(text), "data:image/") {
		for _, span := range imageData.FindAllStringIndex(text, -1) {
			count(text[start:span[0]])
			tokens += imageTokens
			start = span[1]
		}
	}
	count(text[start:])
	return tokens + (cjk+1)/2 + (other+3)/4
}

type openCall struct {
	message int
	index   int
	part    harness.Part
	runID   string
}

// HistoryRepairer is a stateless repair pass reusable for each model request.
type HistoryRepairer struct{}

// RepairHistory returns a copy of the history with synthetic error results for
// unfinished calls. User and system messages delimit an invocation's turn.
func (HistoryRepairer) RepairHistory(messages []harness.Message) []harness.Message {
	return RepairHistory(messages)
}

// RepairHistory closes dangling calls with explicit error tool results. Valid
// inline and separate results are preserved and the pass is idempotent.
func RepairHistory(messages []harness.Message) []harness.Message {
	type position struct{ message, part int }
	messages = settleResults(messages)
	out := slices.Clone(messages)
	pending := make(map[string]openCall)
	insertions := make(map[position][]harness.Part)
	var order []openCall
	closeOpen := func(call openCall, pos position) {
		part := call.part
		reason := part.ErrorText
		if reason == "" {
			reason = "Tool execution was interrupted before a result was recorded."
		}
		insertions[pos] = append(insertions[pos], harness.Part{
			Type: harness.PartToolResult, ToolCallID: part.ToolCallID, ToolName: part.ToolName,
			MCPServer: part.MCPServer, MCPTool: part.MCPTool, SkillName: part.SkillName,
			State: "output-error", ErrorText: reason, Output: reason, IsError: true, Timestamp: part.Timestamp,
		})
	}
	afterCallMessage := func(call openCall) position {
		return position{call.message, len(messages[call.message].Parts)}
	}
	flush := func() {
		for _, call := range order {
			current, ok := pending[call.part.ToolCallID]
			if ok && current.message == call.message && current.index == call.index {
				closeOpen(current, afterCallMessage(current))
			}
		}
		clear(pending)
		order = order[:0]
	}
	for i, message := range messages {
		if startsTurn(message) {
			flush()
		}
		for j, part := range message.Parts {
			if part.ToolCallID == "" {
				continue
			}
			id := part.ToolCallID
			switch part.Type {
			case harness.PartToolCall:
				if current, ok := pending[id]; ok {
					pos := afterCallMessage(current)
					if current.message == i {
						pos = position{i, j}
					}
					closeOpen(current, pos)
					delete(pending, id)
				}
				if !hasInlineResult(part) {
					call := openCall{message: i, index: j, part: part, runID: message.RunID}
					pending[id] = call
					order = append(order, call)
				}
			case harness.PartToolResult:
				if call, ok := pending[id]; ok && sameRun(call.runID, message.RunID) {
					delete(pending, id)
				}
			}
		}
	}
	flush()
	if len(insertions) > 0 {
		for i, message := range messages {
			parts := make([]harness.Part, 0, len(message.Parts))
			if message.Parts == nil {
				parts = nil
			}
			for j, part := range message.Parts {
				parts = append(parts, insertions[position{i, j}]...)
				parts = append(parts, part)
			}
			out[i].Parts = append(parts, insertions[position{i, len(message.Parts)}]...)
		}
	}
	return out
}

// settleResults applies the same one-slot rule to histories written by
// older clients. A new call (even with an identical ID) starts a new slot.
// Never mutate stored parts or carry an outcome across user turns or runs.
func settleResults(messages []harness.Message) []harness.Message {
	type slot struct {
		message, index int
		run            string
	}
	results := make(map[string]slot)
	out := copyHistory(messages)
	for i, m := range messages {
		if startsTurn(m) {
			clear(results)
		}
		out[i].Parts = out[i].Parts[:0]
		for _, p := range m.Parts {
			id := p.ToolCallID
			if id != "" {
				switch p.Type {
				case harness.PartToolCall:
					delete(results, id)
					if p.Output != nil {
						results[id] = slot{i, len(out[i].Parts), m.RunID}
					}
				case harness.PartToolResult:
					if p.ReplayOutput != "" {
						p.Output = p.ReplayOutput
						p.ArtifactIDs = nil
					}
					if at, ok := results[id]; ok && sameRun(at.run, m.RunID) {
						prev := &out[at.message].Parts[at.index]
						if prev.Type == harness.PartToolResult {
							*prev = p
							continue
						}
						// The separate terminal result supersedes an inline result.
						prev.Output = nil
					}
					results[id] = slot{i, len(out[i].Parts), m.RunID}
				}
			}
			out[i].Parts = append(out[i].Parts, p)
		}
	}
	return out
}

func startsTurn(message harness.Message) bool {
	return message.Role == "user" || message.Role == "system"
}

func sameRun(a, b string) bool {
	return a == "" || b == "" || a == b
}

func hasInlineResult(part harness.Part) bool {
	switch part.State {
	case string(harness.ToolRunning), string(harness.ToolPendingApproval), "input-streaming", "input-available", "approval-requested", "approval-responded":
		return false
	case "output-available":
		return true
	default:
		return part.Output != nil
	}
}

func copyHistory(messages []harness.Message) []harness.Message {
	out := slices.Clone(messages)
	for i := range out {
		out[i].Parts = slices.Clone(out[i].Parts)
	}
	return out
}

// Input describes the chronological messages of one selected branch. Overhead
// includes extra prompt or output tokens reserved by the runner.
type Input struct {
	Messages       []harness.Message
	ContextWindow  int
	Force          bool
	TriggerTokens  int
	OverheadTokens int
	KeepRecent     int
	Previous       *harness.Checkpoint
	WorkingNotes   string
}

// SummaryRequest carries the prefix to summarize and the checkpoint it extends.
// Summarizers should treat the supplied history as a read-only snapshot.
type SummaryRequest struct {
	Messages     []harness.Message
	Previous     *harness.Checkpoint
	WorkingNotes string
}

// Summarizer turns a history prefix into a structured checkpoint.
type Summarizer func(context.Context, SummaryRequest) (harness.Checkpoint, error)

// Result contains the replayable suffix and a checkpoint for the prefix, if
// available. The caller can render CompactionPart as a separator in the UI.
type Result struct {
	Messages        []harness.Message
	Checkpoint      *harness.Checkpoint
	CompactionPart  *harness.Part
	PrunedOutputs   int
	EstimatedTokens int
}

// ToolOutputStub points at the stored full tool result for read_history.
type ToolOutputStub struct {
	Type       string `json:"type"`
	MessageID  string `json:"messageId"`
	ToolCallID string `json:"toolCallId,omitempty"`
}

const stubKind = "cleared-tool-output"

// Compact repairs the history and, at 80% of the context window, clears stale
// tool output before attempting a summary of the oldest safe prefix. It returns
// the repaired, phase-one result if the summarizer fails.
func Compact(ctx context.Context, input Input, summarize Summarizer) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result := Result{Messages: RepairHistory(input.Messages)}
	if previous := input.Previous; previous != nil && previous.ThroughMessageID != "" {
		index := slices.IndexFunc(result.Messages, func(message harness.Message) bool { return message.ID == previous.ThroughMessageID })
		if index >= 0 && safePrefixEnd(result.Messages, index+1) == index+1 {
			result.Checkpoint = previous
			result.Messages = result.Messages[index+1:]
		}
	}

	overhead := max(0, input.OverheadTokens)
	result.EstimatedTokens = estimateHistory(result.Messages, result.Checkpoint, overhead)
	if input.ContextWindow <= 0 && !input.Force || len(result.Messages) == 0 {
		return result, nil
	}
	threshold := input.TriggerTokens
	if threshold <= 0 {
		threshold = input.ContextWindow - input.ContextWindow/5
	}
	if !input.Force && result.EstimatedTokens < threshold {
		return result, nil
	}

	// Preserve the recent messages and the complete current user turn.
	keepRecent := input.KeepRecent
	if keepRecent <= 0 {
		keepRecent = 2
	}
	protectFrom := max(0, len(result.Messages)-keepRecent)
	for i := len(result.Messages) - 1; i >= 0; i-- {
		if result.Messages[i].Role == "user" {
			protectFrom = min(protectFrom, i)
			break
		}
	}
	result.PrunedOutputs = pruneOutputs(result.Messages, protectFrom)
	result.EstimatedTokens = estimateHistory(result.Messages, result.Checkpoint, overhead)
	if !input.Force && result.EstimatedTokens < threshold || summarize == nil {
		return result, nil
	}

	end := safePrefixEnd(result.Messages, protectFrom)
	for end > 0 && result.Messages[end-1].ID == "" {
		end = safePrefixEnd(result.Messages, end-1)
	}
	if end == 0 {
		return result, nil
	}
	notes := input.WorkingNotes
	if notes == "" && result.Checkpoint != nil {
		notes = result.Checkpoint.WorkingNotes
	}
	checkpoint, err := summarize(ctx, SummaryRequest{
		Messages: result.Messages[:end:end], Previous: result.Checkpoint, WorkingNotes: notes,
	})
	if err != nil {
		return result, fmt.Errorf("summarize history: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	checkpoint.ThroughMessageID = result.Messages[end-1].ID
	mergeCheckpoint(&checkpoint, result.Checkpoint, notes)
	estimated := estimateHistory(result.Messages[end:], &checkpoint, overhead)
	if estimated >= result.EstimatedTokens {
		return result, nil
	}
	result.Messages = result.Messages[end:]
	result.Checkpoint = &checkpoint
	result.EstimatedTokens = estimated
	result.CompactionPart = &harness.Part{Type: harness.PartCompaction, Text: checkpoint.Summary, Checkpoint: &checkpoint}
	return result, nil
}

func pruneOutputs(messages []harness.Message, protectFrom int) int {
	pruned := 0
	consumed := false
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		for j := len(message.Parts) - 1; j >= 0; j-- {
			part := &message.Parts[j]
			if consumed && i < protectFrom && message.ID != "" && !part.IsError && part.ErrorText == "" &&
				(part.Type == harness.PartToolResult || (part.Type == harness.PartToolCall && hasInlineResult(*part))) &&
				valueTokens(part.Output) >= minPruneTokens {
				part.Output = ToolOutputStub{Type: stubKind, MessageID: message.ID, ToolCallID: part.ToolCallID}
				pruned++
			}
			if message.Role == "assistant" && (part.Type == harness.PartText || part.Type == harness.PartReasoning || part.Type == harness.PartToolCall) {
				consumed = true
			}
		}
		if message.Role == "user" || (message.Role == "assistant" && message.Text != "") {
			consumed = true
		}
	}
	return pruned
}

// safePrefixEnd selects the last boundary before limit without separating a
// tool call from its result. The input is expected to have been repaired.
func safePrefixEnd(messages []harness.Message, limit int) int {
	open := make(map[string]string)
	end := 0
	for i, message := range messages[:limit] {
		for _, part := range message.Parts {
			if part.ToolCallID == "" {
				continue
			}
			switch part.Type {
			case harness.PartToolCall:
				if !hasInlineResult(part) {
					open[part.ToolCallID] = message.RunID
				}
			case harness.PartToolResult:
				if runID, ok := open[part.ToolCallID]; ok && sameRun(runID, message.RunID) {
					delete(open, part.ToolCallID)
				}
			}
		}
		if len(open) == 0 {
			end = i + 1
		}
	}
	return end
}

func valueTokens(value any) int {
	if value == nil {
		return 0
	}
	if text, ok := value.(string); ok {
		return EstimateTokens(text)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return 0
	}
	return EstimateTokens(string(data))
}

func estimateHistory(messages []harness.Message, checkpoint *harness.Checkpoint, overhead int) int {
	tokens := overhead
	if checkpoint != nil {
		tokens += valueTokens(checkpoint)
	}
	for _, message := range messages {
		tokens += 4 + EstimateTokens(message.Role) + valueTokens(message.UIResponse)
		textParts, reasoningParts, imageParts := false, false, 0
		for _, part := range message.Parts {
			tokens += 2 + EstimateTokens(part.ToolName) + EstimateTokens(part.ToolCallID)
			tokens += EstimateTokens(part.Text) + EstimateTokens(part.ErrorText) + valueTokens(part.Input) + valueTokens(part.Output)
			textParts = textParts || (part.Type == harness.PartText && part.Text != "")
			reasoningParts = reasoningParts || (part.Type == harness.PartReasoning && part.Text != "")
			if part.Type == harness.PartFile && strings.HasPrefix(strings.ToLower(part.MediaType), "image/") {
				imageParts++
			}
		}
		tokens += max(imageParts, len(message.ImageIDs)) * imageTokens
		if !textParts {
			tokens += EstimateTokens(message.Text)
		}
		if !reasoningParts {
			tokens += EstimateTokens(message.Thinking)
		}
	}
	return tokens
}

func mergeCheckpoint(next, previous *harness.Checkpoint, notes string) {
	if notes != "" {
		next.WorkingNotes = notes
	}
	if previous == nil {
		return
	}
	if next.Goal == "" {
		next.Goal = previous.Goal
	}
	if next.Summary == "" {
		next.Summary = previous.Summary
	}
	terms := make(map[string]string, len(previous.Terminology)+len(next.Terminology))
	maps.Copy(terms, previous.Terminology)
	maps.Copy(terms, next.Terminology)
	next.Terminology = terms
	ranges := slices.Clone(previous.CoveredTimeRanges)
	for _, span := range next.CoveredTimeRanges {
		if !slices.Contains(ranges, span) {
			ranges = append(ranges, span)
		}
	}
	next.CoveredTimeRanges = ranges
	if next.RemainingWork == nil {
		next.RemainingWork = slices.Clone(previous.RemainingWork)
	}
}
