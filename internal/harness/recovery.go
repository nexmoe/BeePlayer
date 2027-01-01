// Adapted from Alma server-go/internal/turns/{runner,localretry,imagereject_local,thinkreject_local}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/openai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
	"github.com/nexmoe/BeePlayer/internal/harness/visionmem"
)

var errEmptyStream = errors.New("the model returned an empty reply")
var thinkingBindingRE = regexp.MustCompile(`(?i)invalid signature in thinking block|bound to a different conversation|block_binding|invalid.*thought.signature`)

// A tool may itself be the requested result. Never execute it again just
// because a provider failed to return the final prose.
func (t *turn) hasOutput() bool {
	return len(t.run.Tools) > 0 || strings.TrimSpace(t.msg.Text) != "" || streamHasOutput(t.msg.Parts)
}

func streamHasOutput(parts []Part) bool {
	for _, p := range parts {
		if p.Type == PartFile || p.Type == PartToolCall || p.Type == PartToolResult || p.Type == PartText && strings.TrimSpace(p.Text) != "" {
			return true
		}
	}
	return false
}

// Keep the exact model messages for steps that completed tool work. They are
// sent as history after a disconnect, so the completed calls stay answered.
type streamProgress struct {
	callIDs          map[string]bool
	cutName, cutUnit string
	cutStreak        int
	broken           bool
	brokenLeaks      int
	budget           stepBudget
	last             *ai.StepResult
	// Direct models continue from exactly the input accepted by PrepareStep.
	// Keep one current prefix, never an accumulating array of request snapshots.
	request, resume      []ai.ModelMessage
	prefixLen            int // prepared history through the current user input, before any tools
	continues, announced int

	lengthRefusal  error // pending forced compaction for the next attempt
	messages       []ai.ModelMessage
	parts, tools   int
	steps          int
	text, thinking string
	thinkingMs     int64
}

func (t *turn) rememberStreamProgress(progress *streamProgress, step *ai.StepResult) {
	progress.last = step
	if len(step.ToolResults()) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.streamErr != nil || step.FinishReason == "error" || len(step.Response.Messages) == 0 || slices.ContainsFunc(t.run.Tools, func(tool ToolCall) bool {
		return tool.Status == ToolRunning || tool.Status == ToolPendingApproval
	}) {
		return
	}
	progress.announced = 0
	progress.resume = append(slices.Clone(progress.request), step.Response.Messages...)
	progress.parts, progress.tools = len(t.msg.Parts), len(t.run.Tools)
	progress.steps++
	progress.text, progress.thinking, progress.thinkingMs = t.msg.Text, t.msg.Thinking, t.msg.ThinkingMs
}

// ACP reports tools inside one SDK step. Only replay the portion ending in
// completed tool outcomes, using a fresh CLI session whose input is history.
// A call without a result may have had a side effect and is not replayable.
func (t *turn) rememberACPProgress(progress *streamProgress) {
	t.mu.Lock()
	toolCount := len(t.run.Tools)
	if toolCount == progress.tools {
		t.mu.Unlock()
		return
	}
	results := make(map[string]bool, toolCount)
	through := progress.parts
	for i, part := range t.msg.Parts {
		if part.Type == PartToolResult {
			results[part.ToolCallID] = true
			through = i + 1
		}
	}
	if slices.ContainsFunc(t.run.Tools, func(tool ToolCall) bool {
		return tool.Status == ToolRunning || tool.Status == ToolPendingApproval || !results[tool.ID]
	}) {
		t.mu.Unlock()
		return
	}
	for through < len(t.msg.Parts) && t.msg.Parts[through].Type == PartFile && results[t.msg.Parts[through].ToolCallID] {
		through++
	}
	msg := t.msg
	msg.Parts = slices.Clone(msg.Parts[:through])
	t.mu.Unlock()
	artifacts, err := t.s.ListArtifacts(t.ctx, t.thread.ID)
	if err != nil {
		return
	}
	var text, thinking strings.Builder
	for _, part := range msg.Parts {
		if part.ParentToolCallID != "" {
			continue
		}
		switch part.Type {
		case PartText:
			text.WriteString(part.Text)
		case PartReasoning:
			thinking.WriteString(part.Text)
		}
	}
	progress.messages = replay(msg, indexArtifacts(artifacts), t.caps.Vision && !t.noImages)
	progress.parts, progress.tools = through, toolCount
	progress.steps++
	progress.text, progress.thinking, progress.thinkingMs = text.String(), thinking.String(), msg.ThinkingMs
}

// Providers can synthesize an "other" finish after a socket closes without
// a terminal frame. Surface the cut before the SDK treats it as completion or
// executes calls that were still being streamed into the failed step.
func withStreamInterruption(model provider.LanguageModel, progress *streamProgress) provider.LanguageModel {
	return ai.WrapLanguageModel(ai.WrapLanguageModelOptions{Model: model, Middleware: []ai.LanguageModelMiddleware{{
		WrapStream: func(ctx context.Context, call ai.WrapCall) (*provider.StreamResult, error) {
			result, err := call.DoStream()
			if err != nil || result == nil || result.Stream == nil {
				return result, err
			}
			var headers map[string]string
			if result.Response != nil {
				headers = result.Response.Headers
			}
			stream := progress.guardToolInputs(progress.uniqueCallIDs(call.Params.Prompt, dedupeToolCallStream(result.Stream)))
			result.Stream = func(yield func(provider.StreamPart) bool) {
				for part := range stream {
					switch part.Type {
					case provider.StreamError:
						if envelope, ok := part.Error.(*jsjson.Object); ok && envelope != nil && (envelope.Has("message") || envelope.Has("error")) {
							part.Error = openai.NewStreamError(envelope, "", nil, headers)
						}
						yield(part)
						return
					case provider.StreamFinish:
						if part.FinishReason == nil || part.FinishReason.Unified == provider.FinishOther && part.FinishReason.Raw == "" {
							yield(provider.StreamPart{Type: provider.StreamError, Error: io.ErrUnexpectedEOF})
							return
						}
					}
					if !yield(part) {
						return
					}
				}
			}
			return result, nil
		},
	}}})
}

func (t *turn) streamAttempt(progress *streamProgress, fresh bool) error {
	parent := t.ctx
	if fresh && t.cfg.Kind == ProviderACPCLI {
		parent = acpcli.WithoutTurnResume(parent)
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(context.Canceled)
	t.mu.Lock()
	t.cancelStream = cancel
	idle := t.s.cfg.WatchdogTimeout
	if idle <= 0 && t.cfg.Kind == ProviderACPCLI {
		idle = 120 * time.Second
	}
	local := preset(t.cfg) == "ollama" || preset(t.cfg) == "lm-studio"
	var w *byok.Watch
	w = byok.NewWatch(t.cfg.ModelID, idle, local, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.watch != w || t.cancelStream == nil || t.done {
			return
		}
		// A timed out application tool cannot be replayed on another attempt.
		if t.toolRunning() {
			t.cancel(errWatchdog)
		} else {
			cancel(errWatchdog)
		}
	})
	t.watch = w
	t.mu.Unlock()
	err := t.stream(ctx, progress)
	t.mu.Lock()
	t.accepting = false
	t.cancelStream = nil
	t.watch.Stop()
	if cause := context.Cause(ctx); cause != nil {
		err = cause
		t.streamErr = cause
	}
	t.mu.Unlock()
	t.proxyCalls.Wait()
	return err
}

func (t *turn) streamWithRecovery() error {
	ref := t.run.ModelRef
	t.noImages = t.s.vision.Has(ref)
	var progress streamProgress
	var empty int
	var retryState almaRetryState
	var tokenLimitTried bool
	for fresh := false; ; fresh = true {
		steps := progress.steps
		err := t.streamAttempt(&progress, fresh)
		if cause := context.Cause(t.ctx); cause != nil {
			return cause
		}
		if errors.Is(err, errContinue) {
			retryState.Attempt = 0
			continue
		}
		if err == nil {
			t.s.vision.AttemptSucceeded(ref)
			return nil
		}
		if provider.IsErrorNamed(err, "AI_NoOutputGeneratedError") {
			err = errEmptyStream
		}
		msg := generationErrorText(err)
		var api *provider.APICallError
		if errors.As(err, &api) {
			msg = api.Message + "\n" + api.ResponseBody
		}
		if t.cfg.Kind == ProviderACPCLI {
			t.rememberACPProgress(&progress)
		}
		t.mu.Lock()
		produced := t.hasOutput()
		// Keep unknown tool outcomes and unattached file output visible, without
		// submitting the interrupted operation again.
		canRetry := len(t.pendingACPTools) == 0 && len(t.run.Tools) == progress.tools && !slices.ContainsFunc(t.msg.Parts[progress.parts:], func(p Part) bool { return p.Type == PartFile })
		t.mu.Unlock()
		if !canRetry || progress.steps >= t.s.cfg.MaxSteps {
			return err
		}
		if progress.steps > steps {
			retryState.Attempt = 0
		}
		attempt, limit := 0, retryMax
		delay := emptyRetryDelay
		switch {
		case errors.Is(err, errEmptyStream):
			if empty >= maxEmptyStreamRetries {
				return err
			}
			empty++
			attempt, limit = empty, maxEmptyStreamRetries
		case !produced && !t.noImages && t.caps.Vision && (api == nil || visionmem.IsMalformedRequestStatus(api.StatusCode)) && visionmem.IsImageInputRejection(msg) && t.hasImageInput():
			t.noImages = true
			t.s.vision.Reject(ref, true)
		case !produced && !t.noThinking && thinkingBindingRE.MatchString(msg):
			t.noThinking = true
			t.req.ThinkingLevel = ThinkingOff
		case ErrorCode(err) == "context_length" || t.opaqueOverflow(api, progress.request):
			// Alma's TokenLimitTried is per send. A second refusal must
			// not fall through to transient transport retries.
			if tokenLimitTried || (progress.resume == nil && (produced || len(SelectedBranchMessages(&t.thread)) < 2)) {
				return err
			}
			tokenLimitTried = true
			progress.lengthRefusal = err
		default:
			if !budgetFail(&retryState) {
				return err
			}
			attempt = retryState.Attempt
			var retry bool
			if delay, retry = streamRetryDelay(err, msg, api, retryState.Attempt, time.Now()); !retry {
				return err
			}
		}
		if t.cfg.Kind == ProviderACPCLI {
			t.s.ACP.Forget(t.thread.ID)
		}
		t.mu.Lock()
		t.msg.Parts = t.msg.Parts[:progress.parts]
		t.msg.Text, t.msg.Thinking, t.msg.ThinkingMs = progress.text, progress.thinking, progress.thinkingMs
		t.text.Reset()
		t.text.WriteString(progress.text)
		t.thinking.Reset()
		t.thinking.WriteString(progress.thinking)
		clear(t.blocks)
		clear(t.ignoredTools)
		clear(t.pendingACPTools)
		t.streamErr = nil
		t.thinkingSince = time.Time{}
		t.run.Compacting = false
		if attempt > 0 {
			code := statusCodeFromText(msg)
			if api != nil {
				code = api.StatusCode
			}
			status := &RetryStatus{Attempt: attempt, MaxAttempts: limit, StatusCode: code, Message: sanitizeRetryMessage(t.clean(generationErrorText(err))), RetryAt: time.Now().Add(delay)}
			t.run.Retry = status
			t.s.Events.publish(Event{Type: "generation_retry", ThreadID: t.thread.ID, RunID: t.run.ID, Data: *status})
		}
		t.flush()
		t.mu.Unlock()
		wait := t.s.Runner.waitRetry
		if wait == nil {
			wait = waitForStreamRetry
		}
		if err := wait(t.ctx, delay); err != nil {
			return err
		}
	}
}

func waitForStreamRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return nil
	}
}
func (t *turn) hasImageInput() bool {
	for _, m := range SelectedBranchMessages(&t.thread) {
		if len(m.ImageIDs) > 0 {
			return true
		}
		for _, p := range m.Parts {
			if p.Type == PartFile && isImageType(p.MediaType) {
				return true
			}
		}
	}
	return false
}

// Once a tool has run, retry only the rejected model step. Restarting
// StreamText here would execute the previous tools again.
func (t *turn) recoverStep(model provider.LanguageModel) provider.LanguageModel {
	return ai.WrapLanguageModel(ai.WrapLanguageModelOptions{Model: model, Middleware: []ai.LanguageModelMiddleware{{
		WrapStream: func(ctx context.Context, call ai.WrapCall) (*provider.StreamResult, error) {
			result, err := call.DoStream()
			if err == nil || ctx.Err() != nil {
				return result, err
			}
			opts := call.Params
			switch {
			case thinkingBindingRE.MatchString(err.Error()):
				opts.Prompt = stripAssistantReasoning(opts.Prompt)
			default:
				return result, err
			}
			return call.Model.DoStream(ctx, opts)
		},
	}}})
}

// The SDK executes a call before building the next prompt. Allocate its ID
// here, so storage, tool execution and replay use the same ID even if a later
// step compacts away the original call. Re-emissions within a stream have
// already been filtered by Alma's dedupeToolCallStream.
func (p *streamProgress) uniqueCallIDs(prompt provider.Prompt, src iter.Seq[provider.StreamPart]) iter.Seq[provider.StreamPart] {
	return func(yield func(provider.StreamPart) bool) {
		if p.callIDs == nil {
			p.callIDs = make(map[string]bool)
		}
		for _, m := range prompt {
			for _, part := range m.Content {
				if part.ToolCallID != "" {
					p.callIDs[part.ToolCallID] = true
				}
			}
		}
		local := make(map[string]string)
		next := 0
		idFor := func(id string) string {
			if id == "" {
				return ""
			}
			if key, ok := local[id]; ok {
				return key
			}
			key := id
			for p.callIDs[key] {
				next++
				key = fmt.Sprintf("%s_dup_%d", id, next)
			}
			local[id] = key
			p.callIDs[key] = true
			return key
		}
		for part := range src {
			switch part.Type {
			case provider.StreamToolInputStart, provider.StreamToolInputDelta, provider.StreamToolInputEnd:
				part.ID = idFor(part.ID)
			}
			part.ToolCallID = idFor(part.ToolCallID)
			if !yield(part) {
				return
			}
		}
	}
}

func (t *turn) clearRetry() {
	if t.run.Retry == nil {
		return
	}
	t.run.Retry = nil
	t.s.Events.publish(Event{Type: "generation_retry", ThreadID: t.thread.ID, RunID: t.run.ID, Data: map[string]bool{"clear": true}})
}
