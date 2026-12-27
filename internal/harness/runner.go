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
	"github.com/nexmoe/BeePlayer/internal/harness/modelcaps"
)

type SendRequest struct {
	ThreadID, ParentID string
	Text               string
	ImageIDs           []string
	// ModelRef accepts a provider ID, or providerID/modelID for a per-turn override.
	ModelRef, ProviderID, ModelID string
	ThinkingLevel                 ThinkingLevel
	MediaContext                  any
	Locale                        string
	SystemPrompt                  string
}

// Runner serializes branch selection and run admission. Once admitted each
// thread streams independently, using its own lock for snapshots and tools.
type Runner struct {
	service *Service
	mu      sync.Mutex
	active  map[string]*turn
	closed  bool
	wg      sync.WaitGroup
}

type turn struct {
	s              *Service
	ctx            context.Context
	cancel         context.CancelCauseFunc
	req            SendRequest
	thread         Thread
	cfg            ProviderConfig
	caps           ModelCapabilities
	secrets        []string
	tools          []Tool
	mu             sync.Mutex
	run            Run
	msg            Message
	user           *Message
	streamErr      error
	watch          *time.Timer
	lastActivity   time.Time
	waiting        int
	blocks         map[string]*textBlock
	ignoredTools   map[string]bool // proxy echo IDs, guarded by mu
	text, thinking strings.Builder
	thinkingSince  time.Time
	firstOutput    time.Time
	dirty          bool
	done           bool
	proxyCalls     sync.WaitGroup
	accepting      bool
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
func (r *Runner) Rerun(ctx context.Context, req SendRequest, assistantID string) (Run, error) {
	if assistantID == "" {
		return Run{}, fs.ErrInvalid
	}
	return r.start(ctx, req, assistantID)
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
			if cfg.Enabled {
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
	key, err := s.secret(cfg)
	if err != nil {
		return Run{}, err
	}
	if req.Locale == "" {
		req.Locale = s.cfg.Locale()
	}
	if req.ThinkingLevel == "" {
		req.ThinkingLevel = thread.ThinkingLevel
	}
	modelRef := cfg.ID
	if cfg.ModelID != "" {
		modelRef += "/" + cfg.ModelID
	}
	now := time.Now().UTC()
	run := Run{ID: rand.Text(), ThreadID: thread.ID, MessageID: rand.Text(), Status: RunRunning, ModelRef: modelRef, ProviderKind: cfg.Kind, CreatedAt: now, UpdatedAt: now}
	parent := thread.LeafID
	if req.ParentID != "" {
		parent = req.ParentID
	}
	if rerun != "" {
		target, err := s.Store.GetMessage(ctx, rerun)
		if err != nil || target.ThreadID != thread.ID || target.Role != "assistant" {
			return Run{}, fs.ErrInvalid
		}
		parent = target.ParentID
	}
	if parent != "" && !slices.ContainsFunc(thread.Messages, func(m Message) bool { return m.ID == parent }) {
		return Run{}, fs.ErrNotExist
	}
	fork := parent != thread.LeafID || rerun != ""
	thread.LeafID = parent
	var resume string
	branch := SelectedBranchMessages(&thread)
	for i := len(branch) - 1; i >= 0; i-- {
		if branch[i].Role == "assistant" && branch[i].RunID != "" {
			previous, err := s.Store.GetRun(ctx, branch[i].RunID)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return Run{}, err
			}
			run.WorkingNotes, run.Checkpoint = previous.WorkingNotes, previous.Checkpoint
			if !fork && previous.Status == RunCompleted && previous.ModelRef == run.ModelRef && previous.ProviderKind == ProviderACPCLI {
				resume = previous.ACPSessionID
			}
			break
		}
	}
	t := &turn{s: s, thread: thread, req: req, cfg: cfg, caps: EffectiveModelCapabilities(cfg), secrets: []string{key}, run: run}
	if rerun == "" {
		if len(req.ImageIDs) > 10 || strings.TrimSpace(req.Text) == "" && len(req.ImageIDs) == 0 {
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
		t.user = &user
		t.thread.Messages = append(t.thread.Messages, user)
		t.thread.LeafID = user.ID
	}
	t.msg = Message{ID: run.MessageID, ThreadID: thread.ID, ParentID: t.thread.LeafID, RunID: run.ID, Role: "assistant", CreatedAt: now}
	t.tools = s.registry()
	if cfg.Kind == ProviderACPCLI {
		catalog := sha256.New()
		for _, tool := range t.tools {
			_ = json.NewEncoder(catalog).Encode(tool.ToolDef)
		}
		ctx = acpcli.WithTurnOptions(ctx, acpcli.TurnOptions{Command: cfg.CLICommand, ResumeSessionID: resume, ToolCatalog: string(catalog.Sum(nil))})
	}
	t.ctx, t.cancel = context.WithCancelCause(ctx)
	if err = t.save(ctx, true); err != nil {
		t.cancel(err)
		return Run{}, err
	}
	if fork || cfg.Kind != ProviderACPCLI {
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
	if run.Status == RunCompleted && t.user != nil && t.thread.FreeChat && t.user.ParentID == "" {
		title = shorten(strings.Join(strings.Fields(t.user.Text), " "), 60)
	}
	if err := t.s.Store.commitPatch(ctx, patch, t.req.ThinkingLevel, title); err != nil {
		return err
	}
	t.s.Events.publish(Event{Type: "thread.patch", ThreadID: run.ThreadID, RunID: run.ID, Patch: patch})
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
	t.waiting++
	t.watch.Stop()
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.waiting--
		t.touch()
	}
}
func (t *turn) touch() {
	t.lastActivity = time.Now()
	if t.waiting == 0 && !t.done {
		t.watch.Reset(t.s.cfg.WatchdogTimeout)
	}
}
func (t *turn) watchdog() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.done && t.waiting == 0 && time.Since(t.lastActivity) >= t.s.cfg.WatchdogTimeout {
		t.cancel(errWatchdog)
	}
}

func (t *turn) execute() {
	defer func() {
		if recover() != nil {
			t.finish(errors.New("agent execution failed"))
		}
	}()
	t.mu.Lock()
	t.lastActivity = time.Now()
	t.watch = time.AfterFunc(t.s.cfg.WatchdogTimeout, t.watchdog)
	t.mu.Unlock()
	err := t.stream()
	t.finish(err)
}

func (t *turn) stream() error {
	prompt, err := t.buildContext()
	if err != nil {
		return err
	}
	options := ai.StreamTextOptions{PromptOptions: ai.PromptOptions{Messages: prompt, AllowSystemInMessages: true},
		StopWhen: []ai.StopCondition{ai.IsStepCount(t.s.cfg.MaxSteps)}, OnChunk: t.chunk, RepairToolCall: repairCall}
	if t.cfg.Kind == ProviderACPCLI {
		session, err := t.s.ACP.Acquire(t.ctx, t.thread.ID, preset(t.cfg), t.cfg.ModelID)
		if err != nil {
			return err
		}
		defer session.Release()
		t.secrets = append(t.secrets, session.ProxyToken())
		if err = session.SetEffort(t.ctx, string(t.req.ThinkingLevel)); err != nil {
			return err
		}
		t.mu.Lock()
		t.accepting = true
		t.run.ACPSessionID = t.clean(session.Model.SessionID())
		t.mu.Unlock()
		session.Model.SetPermissionRequestHandler(t.permission)
		options.Model = session.Model
		options.Tools = session.Model.Tools()
	} else {
		options.Model, err = t.s.languageModel(t.cfg, t.secrets[0])
		if err != nil {
			return err
		}
		configureModel(&options, t.cfg, t.thread.ID, t.req.ThinkingLevel)
		if t.caps.Tools || t.cfg.Caps.Tools == nil && modelcaps.Lookup(preset(t.cfg), t.cfg.ModelID).ContextWindow == 0 {
			options.Tools = t.aiTools()
		}
	}
	result := ai.StreamText(t.ctx, options)
	return result.Err()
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
	t.watch.Stop()
	t.stopThinking()
	t.finishACPText()
	if t.streamErr != nil {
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
	if err != nil {
		t.run.Status = RunError
		t.run.Error = t.clean(err.Error())
		t.run.ErrorCode = ErrorCode(err)
		if t.run.ErrorCode == "aborted" {
			t.run.Status = RunAborted
		}
	}
	if err := t.save(context.Background(), false); err != nil {
		t.s.Events.publish(Event{Type: "run.error", ThreadID: t.thread.ID, RunID: t.run.ID, Data: t.clean(err.Error())})
	}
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
