// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package acpcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	cli, modelID, resumeID string
	busy                   bool
	idleSince              time.Time
	agent                  *agent
}

type agent struct {
	model *acp.Model
	proxy *acp.ToolProxyHost
	stop  func()
}

// Session is an exclusive turn lease. Release after generation (or after
// draining the stream). The manager keeps the process alive between turns.
type Session struct {
	Model   *acp.Model
	release func()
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
	s := m.threads[thread]
	if s == nil {
		s = &slot{}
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
	reuse := s.cli == cliID && a.alive()
	if s.cli != cliID {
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
			a.stop()
		}
		return nil, err
	}
	s.agent, s.cli, s.modelID, s.resumeID = a, cliID, modelID, a.model.SessionID()
	m.mu.Unlock()
	return &Session{Model: a.model, release: sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		s.busy = false
		s.idleSince = m.opt.Now()
		if id := a.model.SessionID(); id != "" {
			s.resumeID = id
		}
	})}, nil
}

func (m *Manager) start(ctx context.Context, thread, cliID, modelID, resume string) (*agent, error) {
	h := m.opt.Host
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
		a, err := m.startOnce(ctx, launch, cwd, modelID, resume, tools)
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

func (m *Manager) startOnce(ctx context.Context, l Launch, cwd, modelID, resume string, tools []acp.Tool) (*agent, error) {
	a := &agent{}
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
	a.stop = sync.OnceFunc(func() {
		end()
		a.model.ForceCleanup()
		if a.proxy != nil {
			a.proxy.Stop()
		}
	})
	a.model.SetPermissionRequestHandler(m.opt.Permission)
	a.model.SetPromptGuard(func(ctx context.Context, _ string, run func() (*jsjson.Object, error)) (*jsjson.Object, error) {
		stop := context.AfterFunc(ctx, a.stop)
		defer stop()
		reply, err := run()
		if ctx.Err() != nil {
			a.stop()
			return nil, ctx.Err()
		}
		return reply, err
	})
	if err := a.model.EnsureConnected(ctx, nil); err != nil {
		a.stop()
		return nil, err
	}
	if a.model.SessionID() == "" {
		a.stop()
		return nil, errors.New("ACP session has no ID")
	}
	if err := a.selectModel(ctx, modelID); err != nil {
		a.stop()
		return nil, err
	}
	return a, nil
}

// New adapters expose a model select, older ones use session/set_model.
// Apply the choice after session/new so the SDK doesn't send the legacy
// method to an agent that only supports session/set_config_option.
func (a *agent) selectModel(ctx context.Context, id string) error {
	model := a.model
	if id == "" || model.CurrentModelID() == id {
		model.SetModelID(id)
		return nil
	}
	for _, opt := range decodeSession(model.SessionResponse()).ConfigOptions {
		if opt.ID == "" || opt.ID != "model" && opt.Category != "model" {
			continue
		}
		if model.CurrentModelID() != "" || opt.CurrentValue != id {
			params := jsjson.Obj("sessionId", model.SessionID(), "configId", opt.ID, "value", id)
			if _, err := model.Connection().SetSessionConfigOption(ctx, params); err != nil {
				return err
			}
		}
		model.SetCurrentModelID(id)
		model.SetModelID(id)
		return nil
	}
	if err := model.SetModel(ctx, id); err != nil {
		return err
	}
	model.SetModelID(id)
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
