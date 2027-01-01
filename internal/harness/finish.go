// Adapted from Alma turns/runner.go's same-bubble auto-continue (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"errors"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
)

const defaultAutoContinue = 10

var (
	errCutOff        = errors.New("the model repeatedly failed to finish a tool call; try smaller steps")
	errContinue      = errors.New("continue the same assistant reply")
	errOutputLength  = errors.New("the reply was cut off at the model's output limit")
	errContentFilter = errors.New("the provider stopped the reply due to a content filter")
	errReasoningLoop = errors.New(ReasoningLoopMessage)
	errUnfinished    = errors.New("agent reached its step limit without finishing")
)

// checkFinish runs with the turn locked. Only retry completed work with an
// explicit continuation, never send the original question again.
func (t *turn) checkFinish(p *streamProgress, steps []*ai.StepResult, remaining int) error {
	if len(steps) == 0 {
		return nil
	}
	last := steps[len(steps)-1]
	if t.cfg.Kind == ProviderACPCLI {
		// The CLI owns its own tool loop. Re-entering it here repeats the user task.
		switch last.RawFinishReason {
		case "max_tokens":
			return errOutputLength
		case "max_turn_requests":
			return errUnfinished
		case "refusal":
			return errContentFilter
		case "cancelled":
			return context.Canceled
		}
		return nil
	}
	if last.FinishReason == provider.FinishContentFilter {
		return errContentFilter
	}
	cut, unit := p.cutName, p.cutUnit
	p.cutName, p.cutUnit = "", ""
	if cut == "" {
		p.cutStreak = 0
	} else {
		p.cutStreak++
		if p.cutStreak > maxCutOffContinues {
			return errCutOff
		}
	}
	announces := cut == "" && len(t.tools) > 0 && announcedNextStep(last)
	if p.broken && p.brokenLeaks >= byok.MaxBrokenLeakContinues {
		return errCutOff
	}
	if !shouldAutoContinue(last, cut) && !announces && !p.broken {
		return nil
	}
	if len(last.ToolCalls()) > len(last.ToolResults()) {
		return errUnfinished
	}
	if p.continues >= defaultAutoContinue || len(steps) >= remaining || announces && p.announced >= maxAnnouncedContinues {
		if last.FinishReason == provider.FinishLength {
			return errOutputLength
		}
		return errUnfinished
	}
	nudge := "Your turn ended before the task was finished. Continue working from where you left off until it is fully complete."
	switch {
	case p.broken:
		p.brokenLeaks++
		nudge = byok.BrokenLeakNudge
	case unit != "":
		nudge = runawayNudge(cut, unit)
	case cut != "":
		nudge = "Your previous " + cut + " tool call was cut off in transit while its arguments were streaming, so it never ran. Issue it again; if its arguments are very long, split the work into smaller calls."
	case announces:
		p.announced++
		nudge = announcedNudge
	case last.FinishReason == provider.FinishLength:
		nudge = "Your previous message reached the output length limit and was cut off. Continue from exactly where you left off; do not repeat any text you already wrote."
	}
	p.continues++
	if len(last.ToolResults()) == 0 {
		p.steps++
	}
	p.resume = append(slices.Clone(p.request), last.Response.Messages...)
	p.resume = append(p.resume, ai.ModelMessage{Role: "user", Parts: []ai.ModelPart{ai.TextPart("<system-reminder>" + nudge + "</system-reminder>")}})
	p.parts, p.tools = len(t.msg.Parts), len(t.run.Tools)
	p.text, p.thinking, p.thinkingMs = t.msg.Text, t.msg.Thinking, t.msg.ThinkingMs
	return errContinue
}
