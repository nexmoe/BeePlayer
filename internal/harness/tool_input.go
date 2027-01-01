// Adapted from Alma turns/runaway.go and turns/runner.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"iter"

	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

// The stop reason belongs to a single generation, never a process-global
// tool ID. Large single-frame arguments must be checked before the closing
// quote, otherwise a valid JSON suffix conceals even a very long repetition.
func (p *streamProgress) guardToolInputs(src iter.Seq[provider.StreamPart]) iter.Seq[provider.StreamPart] {
	return func(yield func(provider.StreamPart) bool) {
		type input struct {
			name      string
			text      []rune
			unchecked int
		}
		pending := map[string]*input{}
		p.cutName, p.cutUnit = "", ""
		for part := range src {
			switch part.Type {
			case provider.StreamToolInputStart:
				pending[part.ID] = &input{name: part.ToolName}
			case provider.StreamToolInputDelta:
				in := pending[part.ID]
				if in == nil {
					in = &input{name: part.ToolName}
					pending[part.ID] = in
				}
				for _, r := range part.Delta {
					in.text = append(in.text, r)
					in.unchecked++
					if in.unchecked < runawayCheckEvery {
						continue
					}
					in.unchecked = 0
					if len(in.text) > 2*runawayWindow {
						in.text = append([]rune(nil), in.text[len(in.text)-runawayWindow:]...)
					}
					if unit := repeatingUnit(in.text); unit != "" {
						p.cutName, p.cutUnit = in.name, readableUnit(unit)
						if p.cutName == "" {
							p.cutName = "tool"
						}
						// No tool-call or finish frame reaches the SDK for this operation.
						yield(part)
						return
					}
				}
			case provider.StreamToolCall:
				delete(pending, part.ToolCallID)
			case provider.StreamFinish:
				for _, in := range pending {
					if in.name != "" {
						p.cutName = in.name
						break
					}
				}
			}
			if !yield(part) {
				return
			}
		}
	}
}
