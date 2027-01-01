package harness

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/byok"
	"github.com/nexmoe/BeePlayer/internal/harness/modelcaps"
)

type SendRequest struct {
	ThreadID, ParentID string
	// ReplaceAt identifies an edited user message, including a root.
	ReplaceAt string
	Files     []FileAttachment
	Text      string
	ImageIDs  []string
	// ModelRef accepts a provider ID, or providerID/modelID for a per-turn override.
	ModelRef, ProviderID, ModelID string
	ThinkingLevel                 ThinkingLevel
	MediaContext                  any
	// DisableMediaFallback lets a UI turn opt out of resolving media from another window.
	DisableMediaFallback bool `json:"-"`
	Locale               string
	SystemPrompt         string
	// PageContext is a JSON snapshot for this turn only. Keep it out of
	// messages, titles, checkpoints and exports.
	PageContext string `json:"-"`
}

// Runner serializes branch selection and run admission. Once admitted each
// thread streams independently, using its own lock for snapshots and tools.
type Runner struct {
	service   *Service
	mu        sync.Mutex
	active    map[string]*turn
	closed    bool
	wg        sync.WaitGroup
	waitRetry func(context.Context, time.Duration) error
}

type turn struct {
	s                     *Service
	ctx                   context.Context
	cancel                context.CancelCauseFunc
	req                   SendRequest
	thread                Thread
	cfg                   ProviderConfig
	caps                  ModelCapabilities
	secrets               []string
	tools                 []Tool
	mu                    sync.Mutex
	run                   Run
	msg                   Message
	user                  *Message
	repeats               repeatGuard
	activeTools           map[string]bool
	previousLeaf, rerunID string
	noThinking, noImages  bool
	systemHash            string
	memoryEnabled         bool
	pendingAnswer         *int // promoted only on a successful, uncancelled finish
	titleEdited           bool // user renamed this conversation while the turn was running
	streamErr             error
	cancelStream          context.CancelCauseFunc
	watch                 *byok.Watch

	subagents       map[string]*acpcli.SubagentTranscriptReader
	blocks          map[string]*textBlock
	ignoredTools    map[string]bool // proxy echo IDs, guarded by mu
	session         *acpcli.Session
	backgroundTasks map[string]*acpcli.BackgroundTask
	pendingACPTools map[string]bool // tool announcements without a result, guarded by mu
	text, thinking  strings.Builder
	thinkingSince   time.Time
	firstOutput     time.Time
	dirty           bool
	done            bool
	proxyCalls      sync.WaitGroup
	accepting       bool
}

func (r *Runner) current(id string) *turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active[id]
}
func (r *Runner) ActiveRun(id string) (Run, bool) {
	t := r.current(id)
	if t == nil {
		return Run{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	run := t.run
	run.Tools = slices.Clone(run.Tools)
	return run, !t.done
}
func (r *Runner) Abort(threadID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.active[threadID]; t != nil {
		t.cancel(context.Canceled)
		return true
	}
	return false
}

// Send returns after the new branch and running state are durable. The caller's
// context remains the cancellation parent until the terminal patch.
func (r *Runner) Send(ctx context.Context, req SendRequest) (Run, error) {
	return r.start(ctx, req, "")
}
func (r *Runner) Rerun(ctx context.Context, req SendRequest, messageID string) (Run, error) {
	if messageID == "" {
		return Run{}, fs.ErrInvalid
	}
	return r.start(ctx, req, messageID)
}

func (s *Service) resolveProvider(ctx context.Context, req SendRequest, thread Thread) (ProviderConfig, error) {
	ref := req.ModelRef
	if req.ProviderID != "" {
		ref = req.ProviderID
	}
	if ref == "" {
		ref = thread.ModelRef
	}
	var p ProviderConfig
	if ref == "" {
		all, err := s.ListProviders(ctx)
		if err != nil {
			return p, err
		}
		for _, cfg := range all {
			if cfg.Enabled && (cfg.Kind != ProviderACPCLI || s.SupportsLocalCLIs()) {
				p = cfg
				break
			}
		}
	} else {
		id, model, _ := strings.Cut(ref, "/")
		cfg, err := s.Store.GetProvider(ctx, id)
		if err != nil {
			return p, err
		}
		p = cfg
		if model != "" {
			p.ModelID = model
		}
	}
	if !p.Enabled {
		return p, errors.New("select an enabled provider")
	}
	if p.Kind == ProviderACPCLI && !s.SupportsLocalCLIs() {
		return p, errors.ErrUnsupported
	}
	if req.ModelID != "" {
		p.ModelID = req.ModelID
	}
	return p, nil
}

func (r *Runner) start(ctx context.Context, req SendRequest, rerun string) (Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return Run{}, ErrClosed
	}
	if r.active[req.ThreadID] != nil {
		return Run{}, ErrBusy
	}
	s := r.service
	thread, err := s.Store.GetThread(ctx, req.ThreadID)
	if err != nil {
		return Run{}, err
	}
	cfg, err := s.resolveProvider(ctx, req, thread)
	if err != nil {
		return Run{}, err
	}
	key, err := s.secret(&cfg)
	if err != nil {
		return Run{}, err
	}
	if req.Locale == "" {
		req.Locale = s.cfg.Locale()
	}
	modelRef := cfg.ID
	if cfg.ModelID != "" {
		modelRef += "/" + cfg.ModelID
	}
	if req.ThinkingLevel == "" && modelRef == thread.ModelRef {
		req.ThinkingLevel = thread.ThinkingLevel
	}
	now := time.Now().UTC()
	run := Run{ID: rand.Text(), ThreadID: thread.ID, MessageID: rand.Text(), Status: RunRunning, ModelRef: modelRef, ProviderKind: cfg.Kind, CreatedAt: now, UpdatedAt: now}
	parent := thread.LeafID
	if req.ParentID != "" {
		parent = req.ParentID
	}
	if req.ReplaceAt != "" && (req.ParentID != "" || rerun != "") {
		return Run{}, fs.ErrInvalid
	}
	if rerun != "" || req.ReplaceAt != "" {
		id, role := rerun, "assistant"
		if req.ReplaceAt != "" {
			id, role = req.ReplaceAt, "user"
		}
		path := SelectedBranchMessages(&thread)
		// Alma retryFailedTurn: an exhausted empty stream removes its
		// assistant placeholder. Answer the existing user leaf in place,
		// preserving its attachments, selected skills and parent path.
		if rerun != "" && len(path) > 0 && path[len(path)-1].ID == rerun && path[len(path)-1].Role == "user" {
			parent = rerun
		} else {
			idx := slices.IndexFunc(path, func(m Message) bool { return m.ID == id && m.Role == role })
			if idx < 0 {
				return Run{}, fs.ErrInvalid
			}
			parent = path[idx].ParentID
		}
	}
	previousLeaf := thread.LeafID
	if parent != "" && !slices.ContainsFunc(thread.Messages, func(m Message) bool { return m.ID == parent }) {
		return Run{}, fs.ErrNotExist
	}
	fork := parent != thread.LeafID || rerun != "" || req.ReplaceAt != ""
	thread.LeafID = parent
	var resume string
	var usage acpcli.ContextUsage
	var memory memoryState
	if slices.ContainsFunc(s.cfg.Tools, func(tool Tool) bool { return tool.RequiresMemory }) {
		memory, err = decodeMemoryState(s.Store.db.Query(ctx, memoryStateSQL))
		if err != nil {
			return Run{}, err
		}
	}
	resetMemory := false
	branch := SelectedBranchMessages(&thread)
	for i := len(branch) - 1; i >= 0; i-- {
		if branch[i].Role == "assistant" && branch[i].RunID != "" {
			previous, err := s.Store.GetRun(ctx, branch[i].RunID)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return Run{}, err
			}
			run.WorkingNotes, run.Checkpoint = previous.WorkingNotes, previous.Checkpoint
			resetMemory = memory.ChangedAt > previous.CreatedAt.UnixMicro()
			if !fork && !resetMemory && previous.Status == RunCompleted && previous.ModelRef == run.ModelRef && previous.ProviderKind == ProviderACPCLI {
				resume = previous.ACPSessionID
				if st := previous.ContextStatus; st != nil && st.ACPReported {
					usage = acpcli.ContextUsage{Known: true, Used: st.EstimatedTokens, Window: st.ContextWindow, Command: st.ACPCommand}
				}
			}
			break
		}
	}
	t := &turn{previousLeaf: previousLeaf, rerunID: rerun, s: s, thread: thread, req: req, cfg: cfg, caps: EffectiveModelCapabilities(cfg), secrets: cfg.options.Secrets(key), run: run}
	t.memoryEnabled = memory.Enabled

	if rerun == "" {
		if len(req.ImageIDs) > 80 || len(req.Files) > 10 || strings.TrimSpace(req.Text) == "" && len(req.ImageIDs) == 0 && len(req.Files) == 0 {
			return Run{}, fs.ErrInvalid
		}
		user := Message{ID: rand.Text(), ThreadID: thread.ID, Role: "user", ParentID: parent, Text: t.clean(req.Text), ImageIDs: slices.Clone(req.ImageIDs), CreatedAt: now}
		if user.Text != "" {
			user.Parts = []Part{{Type: PartText, Text: user.Text}}
		}
		for _, id := range user.ImageIDs {
			a, err := s.Store.GetArtifact(ctx, id)
			if err != nil || a.ThreadID != thread.ID || a.Kind != "image" {
				return Run{}, errors.New("image unavailable in this thread")
			}
			user.Parts = append(user.Parts, artifactPart(a))
		}
		if err := t.addAttachments(ctx, &user); err != nil {
			return Run{}, err
		}
		t.user = &user
		t.thread.Messages = append(t.thread.Messages, user)
		t.thread.LeafID = user.ID
	}
	t.msg = Message{ID: run.MessageID, ThreadID: thread.ID, ParentID: t.thread.LeafID, RunID: run.ID, Role: "assistant", CreatedAt: now}
	if cfg.Kind == ProviderACPCLI || t.caps.Tools || cfg.Caps.Tools == nil && cfg.selectedModel().Caps.Tools == nil && modelcaps.Lookup(preset(cfg), cfg.ModelID).ContextWindow == 0 {
		t.tools = s.registry(req.MediaContext != nil)
		if !t.memoryEnabled {
			t.tools = slices.DeleteFunc(t.tools, func(tool Tool) bool { return tool.RequiresMemory })
		}
		if cfg.Kind != ProviderACPCLI {
			t.offerAttachedFiles()
		}
		t.deferTools()
	}
	if cfg.Kind == ProviderACPCLI {
		catalog := sha256.New()
		for _, tool := range t.tools {
			_ = json.NewEncoder(catalog).Encode(tool.ToolDef)
		}
		ctx = acpcli.WithTurnOptions(ctx, acpcli.TurnOptions{
			Command: cfg.CLICommand, ResumeSessionID: resume, ToolCatalog: string(catalog.Sum(nil)),
			Previous: usage, Window: t.caps.ContextWindow, WindowOverride: count(cfg.Caps.ContextWindow),
		})
	}
	t.ctx, t.cancel = context.WithCancelCause(ctx)
	if cfg.Kind != ProviderACPCLI {
		t.applyObservedWindow()
	}
	if err = t.save(ctx, true); err != nil {
		t.cancel(err)
		return Run{}, err
	}
	if fork || resetMemory || cfg.Kind != ProviderACPCLI || resume == "" {
		s.ACP.Forget(thread.ID)
	}
	r.active[thread.ID] = t
	r.wg.Go(t.execute)
	return run, nil
}

func (r *Runner) SwitchBranch(ctx context.Context, threadID, messageID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[threadID] != nil {
		return ErrBusy
	}
	s := r.service
	th, err := s.GetThread(ctx, threadID)
	if err != nil {
		return err
	}
	latest := make(map[string]string)
	found := false
	for _, m := range th.Messages {
		latest[m.ParentID] = m.ID
		found = found || m.ID == messageID
	}
	if !found {
		return fs.ErrNotExist
	}
	leaf := messageID
	for latest[leaf] != "" {
		next := latest[leaf]
		delete(latest, leaf)
		leaf = next
	}
	if err = s.Store.SetLeafID(ctx, threadID, leaf); err != nil {
		return err
	}
	s.ACP.Forget(threadID)
	row, err := threads.get(ctx, s.Store, threadID)
	if err != nil {
		return err
	}
	s.Events.publish(Event{Type: "thread.patch", ThreadID: threadID, Patch: &ThreadPatch{ThreadID: threadID, Seq: row.Seq, LeafID: &leaf}})
	return nil
}
func (t *turn) clean(text string) string { return RedactSecrets(text, t.secrets) }

func (t *turn) save(ctx context.Context, initial bool) error {
	t.s.Events.discard(t.thread.ID)
	t.dirty = false
	now := time.Now()
	t.run.UpdatedAt = now.UTC()
	if t.done && !t.firstOutput.IsZero() {
		// CreatedAt to UpdatedAt is the completed turn's wall-clock time.
		// Throughput measures only the interval after the first output.
		t.run.Usage.TokensPerSecond = float64(t.run.Usage.OutputTokens) / max(.001, now.Sub(t.firstOutput).Seconds())
	}
	run := t.run
	run.Tools = slices.Clone(run.Tools)
	msg := t.msg
	msg.Parts = slices.Clone(msg.Parts)
	msg.Text = t.clean(msg.Text)
	msg.Thinking = t.clean(msg.Thinking)
	for i, p := range msg.Parts {
		msg.Parts[i].Text = t.clean(p.Text)
	}
	leaf := msg.ID
	patch := &ThreadPatch{ThreadID: run.ThreadID, Run: &run, LeafID: &leaf, Messages: []Message{msg}}
	if initial && t.user != nil {
		patch.Messages = []Message{*t.user, msg}
	}
	var title string
	if initial && t.user != nil && t.thread.FreeChat && t.thread.Title == "" {
		title = chatTitleFromMessage(t.user.Text)
	}
	replacement := t.rerunID != "" || t.req.ReplaceAt != ""
	if t.done && t.run.Status != RunCompleted && !t.hasOutput() && (replacement || errors.Is(t.streamErr, errEmptyStream)) {
		patch.Messages = nil
		patch.RemovedMessageIDs = []string{msg.ID}
		leaf = msg.ParentID
		if replacement {
			leaf = t.previousLeaf
			// A failed regeneration removes the new placeholder. Only the
			// original target is safe to retry, never an unrelated restored leaf.
			patch.RetryMessageID = t.rerunID
			if t.user != nil {
				patch.RemovedMessageIDs = append(patch.RemovedMessageIDs, t.user.ID)
			}
		}
	}
	if err := t.s.Store.commitPatch(ctx, patch, initial, t.req.ThinkingLevel, title); err != nil {
		return err
	}
	t.s.Events.publish(Event{Type: "thread.patch", ThreadID: run.ThreadID, RunID: run.ID, Patch: patch})
	if title != "" {
		t.s.Events.publish(Event{Type: "thread.updated", ThreadID: run.ThreadID, Data: title})
	}
	return nil
}
func (t *turn) flush() {
	if t.done {
		return
	}
	if err := t.save(context.Background(), false); err != nil {
		t.cancel(err)
	}
}
func (t *turn) schedule() {
	if t.dirty {
		return
	}
	t.dirty = true
	t.s.Events.schedule(t.thread.ID, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.dirty {
			t.flush()
		}
	})
}

// Human decisions are not model inactivity. Re-arm on the last response.
func (t *turn) pause() func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.watch.Pause()
}

func (t *turn) toolRunning() bool {
	return slices.ContainsFunc(t.run.Tools, func(tool ToolCall) bool { return tool.Status == ToolRunning })
}
func (t *turn) touch() {
	if t.watch != nil && !t.done {
		t.watch.Activity(t.toolRunning())
	}
}

func (t *turn) execute() {
	defer func() {
		if recover() != nil {
			t.finish(errors.New("agent execution failed"))
		}
	}()
	err := t.streamWithRecovery()
	if err != nil && t.cfg.Kind == ProviderACPCLI {
		t.s.ACP.Forget(t.thread.ID)
	}
	t.finish(err)
}

func (t *turn) stream(ctx context.Context, progress *streamProgress) error {
	prompt := progress.resume
	var err error
	if prompt == nil {
		prompt, err = t.buildContext(progress.lengthRefusal)
		progress.lengthRefusal = nil
		if err != nil {
			return err
		}
	}
	remaining := t.s.cfg.MaxSteps - progress.steps
	if remaining <= 0 {
		return errors.New("agent reached its tool step limit without finishing")
	}
	if t.cfg.Kind == ProviderACPCLI && len(progress.messages) != 0 {
		prompt[0].Content += "\nThe previous response was interrupted. Continue from the completed tool results in the attached conversation history. Do not repeat those tool calls or restate their work."
	}
	noSDKRetries := 0
	options := ai.StreamTextOptions{PromptOptions: ai.PromptOptions{Messages: append(prompt, progress.messages...), AllowSystemInMessages: true},
		MaxRetries: &noSDKRetries, StopWhen: []ai.StopCondition{ai.IsStepCount(remaining)}, OnChunk: t.chunk, RepairToolCall: repairCall}
	var session *acpcli.Session
	if t.cfg.Kind == ProviderACPCLI {
		session, err = t.s.ACP.Acquire(acpcli.WithSystem(ctx, prompt[0].Content), t.thread.ID, preset(t.cfg), t.cfg.ModelID)
		if err != nil {
			return err
		}
		defer func() {
			session.Release()
			u := session.Usage()
			t.mu.Lock()
			defer t.mu.Unlock()
			if st := t.run.ContextStatus; st != nil {
				next := *st
				next.Compacted = next.Compacted || session.Compacted
				if u.Known {
					next.EstimatedTokens, next.ACPReported, next.ACPCommand = u.Used, true, u.Command
					if u.Window > 0 && t.cfg.Caps.ContextWindow == nil {
						next.ContextWindow = u.Window
					}
				}
				t.run.ContextStatus = &next
			}
		}()
		if session.Model.IsFreshSession() {
			replay := acpcli.PrepareReplay(options.PromptOptions.Messages, t.caps.ContextWindow, preset(t.cfg), t.cfg.CLICommand)
			if replay.Changed {
				options.PromptOptions.Messages = replay.Messages
				t.recordCompaction("", replay.EstimatedTokens)
			}
		}
		t.secrets = append(t.secrets, session.ProxyToken())
		if err = session.SetEffort(ctx, string(t.req.ThinkingLevel)); err != nil {
			return err
		}
		t.mu.Lock()
		t.accepting = true
		t.session = session
		t.run.ACPSessionID = t.clean(session.Model.SessionID())
		t.mu.Unlock()
		session.Model.SetPermissionRequestHandler(t.permission)
		session.Model.SetElicitationHandler(t.elicit)
		session.OnCompaction(func(kind acpcli.CompactionKind) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.accepting || t.done {
				return
			}
			t.run.Compacting = kind == acpcli.CompactionStarted
			if kind == acpcli.CompactionCompleted && t.run.ContextStatus != nil {
				status := *t.run.ContextStatus
				status.Compacted = true
				t.run.ContextStatus = &status
			}
			t.touch()
			t.flush()
		})
		options.Model = session.Model
		// As in Alma turns/runner.go, ACP owns the entire tool loop. Its
		// dynamic tool reports CLI activity to the SDK. The on-demand MCP
		// catalog is filtered separately by the proxy, never by PrepareStep.
		options.Tools = session.Model.Tools()
		options.StopWhen = []ai.StopCondition{func(steps []*ai.StepResult) bool { return len(steps) >= 1 }}
	} else {
		options.Model, err = t.s.languageModel(t.cfg, t.secrets[0], t.thread.ID, t.watch)
		if err != nil {
			return err
		}
		configureModel(&options, t.cfg, t.thread.ID, t.req.ThinkingLevel)
		if len(t.tools) > 0 {
			options.Tools = t.aiTools()
		}
		options.Model = withStreamInterruption(byok.Wrap(withReasoningReplay(options.Model)), progress)
		t.prepareRequest(&options, progress)
		options.OnStepFinish = func(step *ai.StepResult) { t.rememberStreamProgress(progress, step) }
	}
	t.mu.Lock()
	before := len(t.msg.Parts)
	t.mu.Unlock()
	ctx, broken := byok.TrackBroken(ctx)
	result := ai.StreamText(ctx, options)
	err = result.Err()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.streamErr != nil {
		return t.streamErr
	}
	if err != nil {
		return err
	}
	steps, _ := result.Steps()
	progress.broken = broken.Load()
	if err := t.checkFinish(progress, steps, remaining); err != nil {
		return err
	}
	if session != nil {
		// Drain the remaining complete lines once, in Task order.
		if len(t.subagents) != 0 {
			for _, tool := range t.run.Tools {
				if t.subagents[tool.ID] != nil {
					t.syncSubagent(tool.ID)
				}
			}
		}
		// Only settle after a normal end. A transport failure with an
		// unknown outcome must stay ineligible for automatic replay.
		for _, tool := range t.run.Tools {
			if tool.Status != ToolRunning || !t.pendingACPTools[tool.ID] {
				continue
			}
			call := t.callPart(tool.ID)
			if call == nil {
				continue
			}
			result := session.SettleTool(tool.ID, call.State, call.Output)
			var failure error
			if result.State == "output-error" {
				failure = errors.New(result.ErrorText)
			}
			t.result(tool.ID, tool.Name, ToolOutput{JSON: result.Output}, failure)
			delete(t.pendingACPTools, tool.ID)
		}
	}
	// Apply the native answer rule before the empty-stream retry gate.
	// Never promote a cut-off, refused, interrupted or signed block.
	if len(steps) > 0 {
		last := steps[len(steps)-1]
		if last.FinishReason == provider.FinishStop {
			if i := t.finalReasoningIndex(last.RawFinishReason); i >= before {
				t.pendingAnswer = &i
				return nil
			}
		}
	}
	if !streamHasOutput(t.msg.Parts[before:]) {
		return errEmptyStream
	}

	return nil
}
func (t *turn) finish(err error) {
	t.mu.Lock()
	t.accepting = false
	t.mu.Unlock()
	t.proxyCalls.Wait()
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	t.done = true
	t.clearRetry()
	t.run.Compacting = false
	t.watch.Stop()
	t.stopThinking()
	t.finishACPText()
	if t.streamErr != nil && !errors.Is(err, errEmptyStream) {
		err = t.streamErr
	}
	if cause := context.Cause(t.ctx); cause != nil {
		err = cause
	}
	for _, tool := range t.run.Tools {
		if tool.Status == ToolRunning || tool.Status == ToolPendingApproval {
			t.toolStatus(tool.ID, ToolError, "Tool execution interrupted")
			if p := t.callPart(tool.ID); p != nil {
				p.State = "output-error"
				p.ErrorText = "Tool execution interrupted"
			}
		}
	}
	t.run.Status = RunCompleted
	if err == nil && t.pendingAnswer != nil {
		part := &t.msg.Parts[*t.pendingAnswer]
		part.State = "answer"
		if t.msg.Text != "" {
			t.msg.Text += "\n\n"
		}
		t.msg.Text += part.Text
	}
	if err != nil {
		t.streamErr = err
		t.run.Status = RunError
		t.run.Error = SanitizeDiagnostic(t.clean(generationErrorText(err)))
		t.run.ErrorCode = ErrorCode(err)
		if t.run.ErrorCode == "aborted" {
			t.run.Status = RunAborted
		}
	}
	if err := t.save(context.Background(), false); err != nil {
		t.s.Events.publish(Event{Type: "run.error", ThreadID: t.thread.ID, RunID: t.run.ID, Data: t.clean(err.Error())})
	} else if t.run.Status == RunCompleted && t.s.cfg.AfterTurn && !t.s.closed {
		t.scheduleAfterTurn()
	}
	t.followBackgroundTasks()
	delete(t.s.active, t.thread.ID)
	t.cancel(context.Canceled)
}

// Only repair a trailing comma immediately before the outer closing brace.
func repairCall(o ai.RepairToolCallOptions) (*provider.StreamPart, error) {
	call := o.ToolCall
	input := strings.TrimSpace(call.Input)
	if !strings.HasSuffix(input, "}") {
		return nil, nil
	}
	before := strings.TrimSpace(strings.TrimSuffix(input, "}"))
	if !strings.HasSuffix(before, ",") {
		return nil, nil
	}
	call.Input = strings.TrimSuffix(before, ",") + "}"
	if !json.Valid([]byte(call.Input)) {
		return nil, nil
	}
	return &call, nil
}
