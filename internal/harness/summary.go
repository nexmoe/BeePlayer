// Adapted from Alma server-go/internal/turns/compaction_summary.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
	"github.com/nexmoe/BeePlayer/internal/harness/compaction"
)

// Background calls have no tools, page, filesystem attachments or inherited
// session. Never silently send local CLI conversations to a cloud provider.
func (t *turn) auxiliary(ctx context.Context, system, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	opts := ai.StreamTextOptions{PromptOptions: ai.PromptOptions{Instructions: ai.InstructionsText(system), Prompt: &prompt}}
	if t.cfg.Kind == ProviderACPCLI {
		// Always start an independent session with no BeePlayer proxy. Never
		// resume the user's agent or grant a CLI permission for a side request.
		mgr := acpcli.NewManager(acpcli.Options{Host: t.s.host, CLIBin: t.s.cfg.CLIBinaryPath, Permission: func(context.Context, *jsjson.Object) (any, error) {
			return jsjson.Obj("outcome", jsjson.Obj("outcome", "cancelled")), nil
		}})
		auxID := "aux-" + rand.Text()
		defer func() {
			mgr.Close()
			// Remove the empty per-call sandbox only. A CLI may have left
			// a diagnostic file there, in which case leave the directory intact.
			_ = os.Remove(filepath.Join(t.s.host.DataDir, "agent", "sandbox", auxID))
		}()
		ctx = acpcli.WithTurnOptions(ctx, acpcli.TurnOptions{Command: t.cfg.CLICommand})
		sess, err := mgr.Acquire(ctx, auxID, preset(t.cfg), t.cfg.ModelID)
		if err != nil {
			return "", err
		}
		defer sess.Release()
		opts.Model = sess.Model
	} else {
		model, err := t.s.languageModel(t.cfg, t.secrets[0], "", nil)
		if err != nil {
			return "", err
		}
		opts.Model = byok.Wrap(model)
		configureModel(&opts, t.cfg, "", ThinkingOff)
	}
	text, err := ai.StreamText(ctx, opts).Text()
	return strings.TrimSpace(t.clean(text)), err
}

var bareTaskID = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9_]{1,32}-[0-9]{2,16}\b`)

// Some providers omit the bold labels required by Alma's checkpoint format.
// Keep the handles they did report if they occur in the transcript as well.
func (t *turn) modelSummary(ctx context.Context, transcript, previous string) string {

	transcript, _ = compaction.ClipForSummary(transcript, min(100000, max(1024, t.caps.ContextWindow*2)))
	req, ok := compaction.SummarizationRequest(transcript, previous)
	if !ok {
		return ""
	}
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := t.auxiliary(ctx, req.Instructions, req.Prompt)
		if err != nil {
			return ""
		}
		body, truncated := compaction.ExtractSummaryBody(raw)
		if truncated || body == "" {
			req = compaction.RetryRequest(req)
			continue
		}
		handles := bareTaskID.FindAllString(body, 32)
		if !strings.Contains(body, "## ") {
			body = "## Context\n" + body
		}
		body = compaction.EnsureActiveWork(body, compaction.ActiveWorkSources{Previous: previous, Formatted: transcript})
		body = compaction.MarkIdentifiers(body, transcript, previous)
		gaps := compaction.GapCandidates(transcript, body, previous)
		facts := compaction.GapBackstop(gaps, transcript, previous)
		body, _ = compaction.FinalizeSummaryWithTranscript(body, previous, transcript, facts, nil)
		for _, id := range handles {
			if !strings.Contains(body, id) && strings.Contains(transcript, id) {
				body += "\n- `" + id + "`"
			}
		}
		return compaction.TrimCheckpointForBudget(body, compaction.TrimCheckpointForBudgetOpts{
			BodyTokens: compaction.EstimateTokens, TotalTokens: compaction.EstimateTokens,
			OriginalTokenCount: compaction.EstimateTokens(transcript) + compaction.EstimateTokens(previous),
			TargetTokenLimit:   float64(t.caps.ContextWindow) * 0.8,
		})
	}
	return ""
}

func transcript(messages []Message) string {
	var out strings.Builder
	for _, m := range messages {
		fmt.Fprintf(&out, "%s:\n%s\n", strings.ToUpper(m.Role), shorten(m.Text, 24000))
		for _, p := range m.Parts {
			switch p.Type {
			case PartToolCall:
				fmt.Fprintf(&out, "call: %s %s\n", p.ToolName, shorten(jsonText(p.Input), 1000))
			case PartToolResult:
				fmt.Fprintf(&out, "result: %s %s\n", p.ToolName, shorten(jsonText(p.Output), 2000))
			}
		}
	}
	return out.String()
}
func (t *turn) summarize(ctx context.Context, in compaction.SummaryRequest) (Checkpoint, error) {
	cp, err := summarize(ctx, in)
	var previous string
	if in.Previous != nil {
		previous = in.Previous.Summary
	}
	if body := t.modelSummary(ctx, transcript(in.Messages), previous); body != "" {
		cp.Summary = body
	}
	return cp, err
}

func (t *turn) toolSummary(history string) string {
	limit := min(1200, max(120, t.caps.ContextWindow/4))
	summary := t.modelSummary(t.ctx, history, "")
	if summary == "" {
		summary = history
	}
	return shorten(summary, limit)
}

func (t *turn) recordCompaction(summary string, count int) {
	t.mu.Lock()
	if count == 0 && t.run.ContextStatus != nil {
		count = t.run.ContextStatus.EstimatedTokens
	}
	t.run.ContextStatus = &ContextStatus{ContextWindow: t.caps.ContextWindow, EstimatedTokens: count, Compacted: true}
	t.msg.Parts = append(t.msg.Parts, Part{Type: PartCompaction, Text: summary})
	t.flush()
	t.mu.Unlock()
}
