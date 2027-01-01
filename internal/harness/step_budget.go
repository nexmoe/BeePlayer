// Adapted from Alma turns/{compact_gate,compaction}.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/compaction"
)

// Price BeePlayer's typed messages directly. Image data is not base64 text.
func estimateToolMessagesTokens(messages []ai.ModelMessage, _ bool) (int, error) {
	count := 0
	for _, m := range messages {
		count += 10 + compaction.EstimateTokens(m.Content)
		for _, p := range m.Parts {
			count += compaction.EstimateTokens(p.Text)
			if p.Input != nil {
				count += compaction.EstimateTokens(jsonText(p.Input))
			}
			if p.Type == "image" {
				count += 1600
			}
			if p.Output != nil {
				count += compaction.EstimateTokens(jsonText(p.Output))
			}
		}
	}
	return count, nil
}

func (t *turn) stepGate() *compactGate {
	w, limit := t.caps.ContextWindow, t.caps.MaxOutputTokens
	// A catalog output limit larger than a user's entire custom window
	// cannot be reserved. In that case retain the default 20% headroom.
	if limit <= 0 {
		limit = outputTokenMax
	}
	if min(limit, outputTokenMax) >= w {
		limit = w / 5
	}
	reserve := float64(limit)
	return &compactGate{contextWindow: float64(w), threshold: 80, outputLimit: &reserve}
}

type stepBudget struct {
	last        int
	verify      bool
	suspendedAt float64
}

// Verify on the first measured request after compaction, even inside the
// cooldown. Repeatedly summarizing the same working set invalidates caches.
func (b *stepBudget) due(g *compactGate, step int, v gateVerdict) bool {
	if b.verify && v.known {
		b.verify = false
		if v.measured >= g.trigger() {
			b.suspendedAt = v.measured
		}
	}
	if b.last > 0 && step-b.last < minStepsBetweenCompactions {
		return false
	}
	if b.suspendedAt > 0 {
		if v.current >= g.contextWindow*(g.threshold-10)/100 && v.current < thrashReArmThresholdTokens(g.contextWindow, b.suspendedAt) {
			return false
		}
		b.suspendedAt = 0
	}
	return v.compact
}

// compactStep runs before tool continuations and also on step zero of a
// resumed stream. The persisted output is never replaced with its summary.
func (t *turn) compactStep(messages []ai.ModelMessage, active []string, p *streamProgress) ([]ai.ModelMessage, error) {
	refusal := p.lengthRefusal
	p.lengthRefusal = nil
	if p.last == nil && refusal == nil {
		return messages, nil
	}
	var usage ai.Usage
	var results []ai.ModelMessage
	if step := p.last; step != nil {
		p.last = nil
		usage = step.Usage
		for _, m := range step.Response.Messages {
			if m.Role == "tool" {
				results = append(results, m)
			}
		}
	}
	overhead := 0
	if count(usage.InputTokens) == 0 {
		for _, tool := range t.tools {
			if active == nil || slices.Contains(active, tool.Name) {
				overhead += compaction.EstimateTokens(tool.Description + string(tool.Parameters))
			}
		}
	}
	gate := t.stepGate()
	v, ok := gate.decideFull(usage, results, messages, float64(overhead))
	if ok {
		t.mu.Lock()
		t.run.ContextStatus = &ContextStatus{ContextWindow: t.caps.ContextWindow, EstimatedTokens: int(v.current), Compacted: t.run.ContextStatus != nil && t.run.ContextStatus.Compacted}
		t.mu.Unlock()
	}
	if refusal == nil && (!ok || gate.contextWindow <= 0 || !p.budget.due(gate, p.steps, v)) {
		return messages, nil
	}

	type location struct {
		i, j int
		id   string
	}
	var slots []location
	var history strings.Builder
	out := slices.Clone(messages)
	for i, m := range messages {
		if m.Role != "tool" {
			continue
		}
		out[i].Parts = slices.Clone(m.Parts)
		for j, part := range m.Parts {
			if part.Output == nil || part.Output.Type == "execution-denied" || part.ToolCallID == "" {
				continue
			}
			if value, ok := part.Output.Value.(string); ok && strings.HasPrefix(value, compactedResultPrefix) {
				continue
			}
			body := jsonText(part.Output)
			if compaction.EstimateTokens(body) < 150 && (refusal == nil || len(body) <= 256) {
				continue
			}
			fmt.Fprintf(&history, "result: %s (%s) %s\n", part.ToolName, part.ToolCallID, shorten(body, 6000))
			slots = append(slots, location{i, j, part.ToolCallID})
		}
	}
	if len(slots) == 0 {
		return t.compactPrefix(messages, p, refusal)
	}
	note := t.toolSummary(history.String())
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	for n, slot := range slots {
		text := compactedResultPrefix + slot.id
		// Save the summary with the latest result, even if the history also
		// contained large results from earlier turns.
		if n == len(slots)-1 {
			text += "\nTool progress:\n" + note
		}
		out[slot.i].Parts[slot.j].Output = &provider.ToolResultOutput{Type: "text", Value: text}
	}
	before, _ := estimateToolMessagesTokens(messages, false)
	after, _ := estimateToolMessagesTokens(out, false)
	if after >= before {
		return t.compactPrefix(messages, p, refusal)
	}
	p.budget.last, p.budget.verify = p.steps, true
	p.resume = out
	t.mu.Lock()
	// Match the current assistant's results from the tail. A prior run
	// may use the same tool-call ID. Its original message remains unchanged.
	byID := make(map[string]string, len(slots))
	for _, slot := range slots {
		byID[slot.id] = out[slot.i].Parts[slot.j].Output.Value.(string)
	}
	for i := len(t.msg.Parts) - 1; i >= 0; i-- {
		part := &t.msg.Parts[i]
		if part.Type == PartToolResult {
			if saved, ok := byID[part.ToolCallID]; ok {
				part.ReplayOutput = saved
				delete(byID, part.ToolCallID)
			}
		}
	}
	t.run.ContextStatus = &ContextStatus{ContextWindow: t.caps.ContextWindow, EstimatedTokens: max(after, int(v.current)-before+after), Compacted: true}
	t.msg.Parts = append(t.msg.Parts, Part{Type: PartCompaction, Text: note})
	p.parts = len(t.msg.Parts)
	t.flush()
	t.mu.Unlock()
	return out, nil
}

const compactedResultPrefix = "Output compacted. Use read_history for "

// A tiny tool receipt can push a long conversation over the limit. If
// shrinking tool outputs saves nothing, compact only the persisted branch.
// Carry the exact current-turn suffix forward, including tool results and
// any continuation instructions. Never regenerate a completed operation.
func (t *turn) compactPrefix(messages []ai.ModelMessage, p *streamProgress, refusal error) ([]ai.ModelMessage, error) {
	if p.prefixLen <= 0 || p.prefixLen > len(messages) {
		return messages, refusal
	}
	unchanged := errors.New("history cannot be shortened")
	prefix, err := t.buildContext(unchanged)
	if err == unchanged {
		return messages, refusal
	}
	if err != nil {
		return nil, err
	}
	suffix := messages[p.prefixLen:]
	p.prefixLen = len(prefix)
	p.resume = append(prefix, suffix...)
	p.budget.last, p.budget.verify = p.steps, true
	extra, _ := estimateToolMessagesTokens(suffix, false)
	t.mu.Lock()
	p.parts = len(t.msg.Parts)
	if st := t.run.ContextStatus; st != nil {
		status := *st
		status.EstimatedTokens += extra
		t.run.ContextStatus = &status
	}
	t.mu.Unlock()
	return p.resume, nil
}
