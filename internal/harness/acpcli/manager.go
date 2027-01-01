// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package acpcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

type Options struct {
	Host   Host
	CLIBin string
	// Tools returns the native and forwarded MCP tools for this thread.
	Tools       func(threadID string) []acp.Tool
	Permission  acp.PermissionRequestHandler
	IdleTimeout time.Duration
	CancelGrace time.Duration
	Now         func() time.Time
	Ticks       <-chan time.Time
}

type Manager struct {
	opt     Options
	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
	mu      sync.Mutex
	threads map[string]*slot
	close   sync.Once
}

type slot struct {
	usage                  ContextUsage
	cli, modelID, resumeID string
	command, catalog       string
	busy                   bool
	idleSince              time.Time
	agent                  *agent
}

type agent struct {
	state           sessionState
	model           *acp.Model
	proxy           *acp.ToolProxyHost
	stop            func()
	modelID, effort string // pinned by the exclusive turn lease
}

// A failed session/new or model switch may echo the MCP server config
// before the caller has a Session from which to obtain the proxy token.
func (a *agent) stopWithError(err error) error {
	if a.proxy != nil {
		if token := a.proxy.AuthToken(); token != "" && strings.Contains(err.Error(), token) {
			err = errors.New(strings.ReplaceAll(err.Error(), token, "[REDACTED]"))
		}
	}
	a.stop()
	return err
}

// Session is an exclusive turn lease. Release after generation (or after
// draining the stream). The manager keeps the process alive between turns.
type Session struct {
	Compacted bool
	agent     *agent
	Model     *acp.Model
	release   func()
}

func (s *Session) Release() { s.release() }

func NewManager(opt Options) *Manager {
	opt.Host = opt.Host.defaults()
	if opt.CLIBin == "" {
		opt.CLIBin = "beeplayer-cli"
	}
	if opt.IdleTimeout <= 0 {
		opt.IdleTimeout = 5 * time.Minute
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Permission == nil {
		opt.Permission = func(context.Context, *jsjson.Object) (any, error) {
			return jsjson.Obj("outcome", jsjson.Obj("outcome", "cancelled")), nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{opt: opt, ctx: ctx, cancel: cancel, threads: make(map[string]*slot)}
	m.workers.Go(m.reaper)
	return m
}

func (m *Manager) reaper() {
	ticks := m.opt.Ticks
	if ticks == nil {
		ticker := time.NewTicker(min(m.opt.IdleTimeout, 15*time.Second))
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-m.ctx.Done():
			return
		case now, ok := <-ticks:
			if !ok {
				return
			}
			var expired []*agent
			m.mu.Lock()
			for _, s := range m.threads {
				if !s.busy && s.agent != nil && now.Sub(s.idleSince) >= m.opt.IdleTimeout {
					if id := s.agent.model.SessionID(); id != "" {
						s.resumeID = id
					}
					expired = append(expired, s.agent)
					s.agent = nil
				}
			}
			m.mu.Unlock()
			for _, a := range expired {
				a.stop()
			}
		}
	}
}

func (a *agent) alive() bool {
	if a == nil {
		return false
	}
	conn := a.model.Connection()
	if conn == nil {
		return false
	}
	select {
	case <-conn.Done():
		return false
	default:
		return true
	}
}

// Acquire starts or reuses one thread's agent. A second concurrent turn on
// the same ACP stream would interleave responses and is rejected.
func (m *Manager) Acquire(ctx context.Context, thread, cliID, modelID string) (*Session, error) {
	if !validThread(thread) {
		return nil, errors.New("invalid thread ID")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return nil, errors.New("ACP manager closed")
	}
	opt, _ := ctx.Value(turnKey{}).(TurnOptions)
	if cliID == "cli-claude" && opt.WindowOverride <= 0 {
		const key = "CLAUDE_CODE_AUTO_COMPACT_WINDOW"
		value := m.opt.Host.Getenv(key)
		if size, ok := CompactWindowOf(map[string]*string{key: &value}); ok {
			opt.WindowOverride = size
			ctx = WithTurnOptions(ctx, opt)
		}
	}
	s := m.threads[thread]
	if s == nil {
		s = &slot{cli: cliID, command: opt.Command, resumeID: opt.ResumeSessionID, usage: opt.Previous}
		m.threads[thread] = s
	}
	if s.busy {
		m.mu.Unlock()
		return nil, errors.New("thread already in use")
	}
	s.busy = true
	m.workers.Add(1)
	defer m.workers.Done()
	a := s.agent
	resume := s.resumeID
	reuse := s.cli == cliID && s.command == opt.Command && s.catalog == opt.ToolCatalog && a.alive()
	usage := s.usage
	if s.cli != cliID || s.command != opt.Command {
		resume = ""
		usage = ContextUsage{}
	}
	due := (reuse || resume != "") && usage.due(opt)
	if due && usage.Command != "/compact" && usage.Command != "/compress" {
		reuse = false
		resume = ""
	}
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	detach := context.AfterFunc(m.ctx, cancel)
	defer detach()
	var err error
	if !reuse {
		if a != nil {
			a.stop()
		}
		a, err = m.start(ctx, thread, cliID, modelID, resume)
	} else if s.modelID != modelID {
		err = a.selectModel(ctx, modelID)
	}
	if err == nil && due && usage.Command != "" && !a.model.IsFreshSession() {
		// If the agent refuses the command, the only safe alternative is a
		// bounded replay in a new session. Never send the question twice.
		if err = a.compactFirst(ctx, usage.Command); err != nil && ctx.Err() == nil {
			a.stop()
			a, err = m.start(ctx, thread, cliID, modelID, "")
		}
	}
	m.mu.Lock()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = m.ctx.Err()
	}
	if err != nil {
		s.busy = false
		s.agent = nil
		m.mu.Unlock()
		if a != nil {
			err = a.stopWithError(err)
		}
		return nil, err
	}
	s.command, s.catalog = opt.Command, opt.ToolCatalog
	s.agent, s.cli, s.modelID, s.resumeID = a, cliID, modelID, a.model.SessionID()
	m.mu.Unlock()
	return &Session{Compacted: due, Model: a.model, agent: a, release: sync.OnceFunc(func() {
		a.model.WaitForStream()
		a.model.SetElicitationHandler(nil)
		a.state.mu.Lock()
		a.state.onCompaction = nil
		a.state.mu.Unlock()
		a.state.results.Clear()

		m.mu.Lock()
		defer m.mu.Unlock()
		a.model.SetPermissionRequestHandler(m.opt.Permission)
		s.busy = false
		s.usage = a.usage()
		s.idleSince = m.opt.Now()
		if id := a.model.SessionID(); id != "" {
			s.resumeID = id
		}
	})}, nil
}

func (m *Manager) start(ctx context.Context, thread, cliID, modelID, resume string) (*agent, error) {
	opt, _ := ctx.Value(turnKey{}).(TurnOptions)
	h, err := m.opt.Host.WithAdapter(cliID, opt.Command)
	if err != nil {
		return nil, err
	}
	launch, err := h.ResolveLaunch(ctx, cliID)
	if err != nil {
		return nil, err
	}
	var tools []acp.Tool
	if m.opt.Tools != nil {
		tools = m.opt.Tools(thread)
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cwd, err := h.sandbox(thread)
		if err != nil {
			return nil, err
		}
		a, err := m.startOnce(ctx, launch, cliID, cwd, modelID, resume, tools)
		if err == nil {
			return a, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !launch.Npx || attempt == 1 {
			return nil, fmt.Errorf("ACP launch failed (%s): %w", launch.InstallHint, err)
		}
		// Purge only our private cache, never ~/.npm or the user's npm prefix.
		if err = os.RemoveAll(filepath.Join(h.DataDir, "agent", "npm-cache")); err != nil {
			return nil, err
		}
	}
}

func (m *Manager) startOnce(ctx context.Context, l Launch, cliID, cwd, modelID, resume string, tools []acp.Tool) (*agent, error) {
	a := &agent{}
	opt, _ := ctx.Value(turnKey{}).(TurnOptions)
	a.state.claude = IsClaudeCodeAcp(l.Command, l.Args)
	if resume != "" {
		a.state.usage = opt.Previous
	}
	if a.state.claude {
		a.state.usage.Command = "/compact"
		if opt.WindowOverride >= 1000 && opt.WindowOverride <= ImplausibleWindow {
			const prefix = "CLAUDE_CODE_AUTO_COMPACT_WINDOW="
			l.Env = slices.DeleteFunc(l.Env, func(k string) bool { return strings.HasPrefix(k, prefix) })
			l.Env = append(l.Env, fmt.Sprint(prefix, opt.WindowOverride))
		}
	}
	params := jsjson.Obj("cwd", cwd)
	config := acp.BeePlayerCLIProxyServer(m.opt.CLIBin, "")
	if len(tools) > 0 {
		a.proxy = acp.NewToolProxyHost("beeplayer")
		a.proxy.ServerConfig = config
		for _, tool := range tools {
			a.proxy.RegisterTool(tool)
		}
		server, err := a.proxy.Start()
		if err != nil {
			return nil, err
		}
		params.Set("mcpServers", []any{server})
	}
	// The SDK merges os.Environ into Settings.Env. Discard that merged copy
	// at the spawn boundary so omitted credentials cannot reappear.
	lifetime, end := context.WithCancel(m.ctx)
	settings := acp.Settings{
		Command: l.Command, Args: l.Args, Stderr: io.Discard,
		Session: params, ToolProxyServer: config,
		Initialize:     jsjson.Obj("clientCapabilities", jsjson.Obj("fs", false, "terminal", false)),
		PersistSession: true, ResumeSessionID: resume, SystemPromptAppend: true,
		Spawn: func(cmd string, args []string, dir string, _ []string, stderr io.Writer) (*acp.AgentProcess, error) {
			if err := lifetime.Err(); err != nil {
				return nil, err
			}
			return mcp.SpawnStdio(cmd, args, dir, l.Env, stderr)
		},
	}
	a.model = acp.NewModel("", "", settings)
	a.state.done = lifetime.Done()
	if cliID == "cli-agy" || isAgyAdapter(l.Command) {
		a.state.parents = make(map[string]string)
		a.state.agy = newAgySubagents(a.model.Inject, func(id, parent string) {
			a.state.mu.Lock()
			a.state.parents[id] = parent
			a.state.mu.Unlock()
		})
		a.state.agy.roots = func() []string { return agyDataDirs(m.opt.Host.Home) }
	}
	a.stop = sync.OnceFunc(func() {
		end()
		a.model.ForceCleanup()
		if a.proxy != nil {
			a.proxy.Stop()
		}
	})
	a.model.SetPermissionRequestHandler(m.opt.Permission)
	// Foreground sidebar turns wait for session/prompt to settle. Alma only
	// uses EndAtReply for unattended jobs.
	a.state.results = NewSideChannel()
	a.state.guard = NewTurnGuard(TurnHooks{OnCancelIgnored: a.stop}, m.opt.CancelGrace)
	a.model.SetPromptGuard(a.guarded)
	a.model.SetSessionUpdateObserver(a.observe)
	a.model.ExpectSystemPrompt(opt.System)
	if err := a.model.EnsureConnected(ctx, nil); err != nil {
		return nil, a.stopWithError(err)
	}
	if a.model.SessionID() == "" {
		a.stop()
		return nil, errors.New("ACP session has no ID")
	}
	if resume != "" && a.model.IsFreshSession() {
		// The agent rejected session/load and the SDK started a new session.
		// Retain command advertisements from session/new, not old usage.
		a.state.mu.Lock()
		a.state.usage = ContextUsage{Command: a.state.usage.Command}
		a.state.mu.Unlock()
	}
	if err := a.selectModel(ctx, modelID); err != nil {
		return nil, a.stopWithError(err)
	}
	a.model.SetAfterStartSession(func(ctx context.Context) {
		if err := a.selectModel(ctx, a.modelID); err != nil {
			log.Printf("[ACP] Could not reapply the pinned model: %v", err)
			return
		}
		if err := applyEffort(ctx, a.model, a.effort); err != nil {
			log.Printf("[ACP] Could not reapply the pinned effort: %v", err)
		}
	})
	return a, nil
}

// New adapters advertise a model option; older agents use session/set_model.
func (a *agent) selectModel(ctx context.Context, id string) error {
	if id == "" {
		a.modelID = id
		return nil
	}
	model := a.model
	response := decodeSession(model.SessionResponse())
	if opt := findOption(response.ConfigOptions, "model", "model"); opt != nil {
		if id == "default" && !slices.Contains(optionValues(opt), id) {
			a.modelID = id
			return nil
		}
		if opt.CurrentValue != id {
			if err := model.SetSessionConfigOption(ctx, opt.ID, id); err != nil {
				return err
			}
		}
		model.SetCurrentModelID(id)
	} else if id != "default" || slices.ContainsFunc(response.Models.AvailableModels, func(m struct{ ModelID, Name string }) bool {
		return m.ModelID == id
	}) {
		if model.CurrentModelID() != id {
			if err := model.SetModel(ctx, id); err != nil {
				return err
			}
		}
	}
	a.modelID = id
	return nil
}

func (m *Manager) Close() {
	m.close.Do(func() {
		m.mu.Lock()
		m.cancel()
		m.mu.Unlock()
		m.workers.Wait()
		m.mu.Lock()
		slots := m.threads
		m.threads = nil
		m.mu.Unlock()
		for _, s := range slots {
			if s.agent != nil {
				s.agent.stop()
			}
		}
	})
}

// Forget retires an idle conversation when the selected history changes.
// The next Acquire will replay the selected branch in a fresh session.
func (m *Manager) Forget(thread string) {
	m.mu.Lock()
	slot := m.threads[thread]
	if slot == nil || slot.busy {
		m.mu.Unlock()
		return
	}
	delete(m.threads, thread)
	m.mu.Unlock()
	if slot.agent != nil {
		slot.agent.stop()
	}
}

// SetEffort applies an explicit choice after the model. An empty choice
// leaves the agent's default alone, including after a session restart.
func (s *Session) SetEffort(ctx context.Context, level string) error {
	if err := applyEffort(ctx, s.Model, level); err != nil {
		return err
	}
	if s.agent != nil {
		s.agent.effort = level
	}
	return nil
}

func applyEffort(ctx context.Context, model *acp.Model, level string) error {
	if level == "" {
		return nil
	}
	opt := findOption(decodeSession(model.SessionResponse()).ConfigOptions, "thought_level",
		"reasoning_effort", "effort", "thought_level", "thinking_effort")
	if opt == nil {
		return nil
	}
	value := resolveEffort(level, optionValues(opt))
	if value == "" || opt.CurrentValue == value {
		return nil
	}
	return model.SetSessionConfigOption(ctx, opt.ID, value)
}

func resolveEffort(level string, values []string) string {
	if level == "off" {
		for _, value := range []string{"none", "default"} {
			if slices.Contains(values, value) {
				return value
			}
		}
		return ""
	}
	if slices.Contains(values, level) {
		return level
	}
	order := []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
	rank := slices.Index(order, level)
	if rank < 0 {
		return ""
	}
	fallback := ""
	for i, candidate := range order {
		if slices.Contains(values, candidate) {
			if i > rank {
				return candidate
			}
			fallback = candidate
		}
	}
	return fallback
}

// ProxyToken is for redaction in the owning harness only.
func (s *Session) ProxyToken() string {
	if s.agent == nil || s.agent.proxy == nil {
		return ""
	}
	return s.agent.proxy.AuthToken()
}

// TurnOptions binds a configured adapter, a saved session and a tool catalog
// to one Acquire. A different catalog requires a fresh proxy registration.
type TurnOptions struct {
	Command                string
	ResumeSessionID        string
	ToolCatalog            string
	System                 string
	Window, WindowOverride int
	Previous               ContextUsage
}
type turnKey struct{}

func WithTurnOptions(ctx context.Context, opt TurnOptions) context.Context {
	return context.WithValue(ctx, turnKey{}, opt)
}

// WithoutTurnResume keeps the adapter and tools when an interrupted prompt is
// retried in a fresh session. The old session may have accepted that prompt.
func WithoutTurnResume(ctx context.Context) context.Context {
	opt, _ := ctx.Value(turnKey{}).(TurnOptions)
	opt.ResumeSessionID = ""
	opt.Previous = ContextUsage{}
	return WithTurnOptions(ctx, opt)
}
