package agent

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

// Config.DataDir is BeePlayer's application data directory. No network
// connections or discovery probes are made while constructing the service.
type Config struct {
	DataDir          string
	Secrets          harness.SecretStore
	EmbeddedSkillsFS fs.FS
	CLIBinaryPath    string
	SharedSkills     bool
	Host             acpcli.Host
	Locale           func() string
	WatchdogTimeout  time.Duration
	MaxSteps         int
}
type Service struct {
	*harness.Service
	mu      sync.RWMutex
	windows map[string]*binding
}
type binding struct{ media MediaContext }
type SendRequest = harness.SendRequest

func NewService(c Config) (*Service, error) {
	if c.EmbeddedSkillsFS == nil {
		c.EmbeddedSkillsFS = EmbeddedSkillsFS()
	}
	core, err := harness.NewService(harness.Config{DataDir: c.DataDir, Secrets: c.Secrets, EmbeddedSkillsFS: c.EmbeddedSkillsFS,
		CLIBinaryPath: c.CLIBinaryPath, Host: c.Host, SharedSkills: c.SharedSkills, Locale: c.Locale, WatchdogTimeout: c.WatchdogTimeout, MaxSteps: c.MaxSteps,
		Tools: NativeTools(), MediaPrompt: mediaPrompt, ResolveLanguage: ResolvePromptUILanguage})
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	for i, name := range DefaultSidebarSkillNames() {
		if _, err = core.Store.GetSkillPref(ctx, name); errors.Is(err, fs.ErrNotExist) {
			err = core.SetSkillPref(ctx, harness.SkillPref{SkillName: name, Enabled: true, ShowInSidebar: true, SortOrder: i})
		}
		if err != nil {
			core.Close()
			return nil, err
		}
	}
	return &Service{Service: core, windows: make(map[string]*binding)}, nil
}
func BuiltinPresets() []harness.ProviderConfig { return harness.BuiltinPresets() }

// BindMedia captures a window's binding. An older window closing cannot
// unregister a newer binding to the same media.
func (s *Service) BindMedia(m MediaContext) func() {
	key := m.MediaKey()
	b := &binding{m}
	s.mu.Lock()
	s.windows[key] = b
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.windows[key] == b {
			delete(s.windows, key)
		}
	}
}
func (s *Service) attach(ctx context.Context, req *SendRequest) error {
	thread, err := s.GetThread(ctx, req.ThreadID)
	if err != nil {
		return err
	}
	var m MediaContext
	if req.MediaContext != nil {
		var ok bool
		m, ok = req.MediaContext.(MediaContext)
		if !ok {
			return fs.ErrInvalid
		}
	} else {
		s.mu.RLock()
		if b := s.windows[thread.MediaKey]; b != nil {
			m = b.media
		}
		s.mu.RUnlock()
	}
	if m != nil {
		if m.MediaKey() != thread.MediaKey {
			return errors.New("media does not match conversation")
		}
		req.MediaContext = &mediaSession{MediaContext: m, key: thread.MediaKey}
	}
	return nil
}
func (s *Service) Send(ctx context.Context, req SendRequest) (harness.Run, error) {
	if err := s.attach(ctx, &req); err != nil {
		return harness.Run{}, err
	}
	return s.Service.Send(ctx, req)
}
func (s *Service) Rerun(ctx context.Context, req SendRequest, assistantID string) (harness.Run, error) {
	if err := s.attach(ctx, &req); err != nil {
		return harness.Run{}, err
	}
	return s.Service.Rerun(ctx, req, assistantID)
}
