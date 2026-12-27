package harness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/approval"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/netutil"
)

type Config struct {
	DataDir          string
	Secrets          SecretStore
	EmbeddedSkillsFS fs.FS
	SharedSkills     bool
	CLIBinaryPath    string
	Host             acpcli.Host
	Tools            []Tool
	MaxSteps         int
	WatchdogTimeout  time.Duration
	Locale           func() string
	ResolveLanguage  func(content, locale string) string
	MediaPrompt      func(media any) string
}

type Service struct {
	*Runner
	Store        *Store
	Events       *EventBus
	MCP          *mcp.Manager
	ACP          *acpcli.Manager
	Approvals    *approval.Dispatcher
	Questions    *approval.QuestionDispatcher
	ArtifactsDir string
	secrets      SecretStore
	host         acpcli.Host
	http         *http.Client
	cfg          Config
	settings     sync.Mutex
	modelsMu     sync.RWMutex
	models       map[string][]acpcli.ModelInfo
	codexCatalog acpcli.CodexCatalog
	cliSyncMu    sync.Mutex
	cliSync      *localCLISync
	stopCLIScan  context.CancelFunc
	cliScanDone  chan struct{}
	skills       *skills.Manager
	closeOnce    sync.Once
	closeErr     error
}

func NewService(cfg Config) (*Service, error) {
	if cfg.DataDir == "" {
		return nil, fs.ErrInvalid
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 24
	}
	if cfg.WatchdogTimeout <= 0 {
		cfg.WatchdogTimeout = 120 * time.Second
	}
	if cfg.Secrets == nil {
		cfg.Secrets = OSKeychainSecrets{}
	}
	if cfg.Locale == nil {
		cfg.Locale = func() string { return "en" }
	}
	if cfg.ResolveLanguage == nil {
		cfg.ResolveLanguage = func(text, locale string) string { return strings.ReplaceAll(text, "{{uiLanguage}}", locale) }
	}
	seen := make(map[string]bool)
	for _, tool := range cfg.Tools {
		if tool.Name == "" || seen[tool.Name] || strings.HasPrefix(tool.Name, "mcp__") || tool.Execute == nil || len(tool.Parameters) > 0 && !json.Valid(tool.Parameters) {
			return nil, errors.New("invalid or duplicate native tool definition")
		}
		seen[tool.Name] = true
	}
	cfg.Host.DataDir = cfg.DataDir
	dir := filepath.Join(cfg.DataDir, "agent")
	store, err := OpenStore(context.Background(), filepath.Join(dir, "agent.sqlite"))
	if err != nil {
		return nil, err
	}
	s := &Service{Store: store, Events: &EventBus{}, MCP: mcp.NewManager(), cfg: cfg, host: cfg.Host, secrets: cfg.Secrets,
		ArtifactsDir: filepath.Join(dir, "artifacts"), Approvals: approval.NewDispatcher(store), Questions: approval.NewQuestionDispatcher(), http: netutil.NewClient(0)}
	s.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	s.Runner = &Runner{service: s, active: make(map[string]*turn)}
	if data, err := os.ReadFile(s.sharedPath()); err == nil {
		s.cfg.SharedSkills = string(data) == "true"
	}
	s.skills, err = s.newSkills(s.cfg.SharedSkills)
	if err != nil {
		store.Close()
		return nil, err
	}
	s.MCP.HTTP = s.http
	s.MCP.OAuth = &mcp.OAuthClient{ClientID: "io.beeplayer.app", HTTP: s.http, Store: oauthTokens{s.secrets}}
	s.MCP.Approve = approveMCP
	s.Approvals.OnPending = s.approvalPending
	s.Questions.OnPending = s.questionPending
	s.ACP = acpcli.NewManager(acpcli.Options{Host: s.host, CLIBin: cfg.CLIBinaryPath, Tools: s.proxyTools})
	scanCtx, cancel := context.WithCancel(context.Background())
	s.stopCLIScan, s.cliScanDone = cancel, make(chan struct{})
	go func() {
		defer close(s.cliScanDone)
		s.loadLocalCLIModels(scanCtx)
	}()
	return s, nil
}

func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		s.stopCLIScan()
		s.mu.Lock()
		s.closed = true
		for _, t := range s.active {
			t.cancel(context.Canceled)
		}
		s.mu.Unlock()
		s.wg.Wait()
		<-s.cliScanDone
		s.ACP.Close()
		s.MCP.Close()
		s.Events.Close()
		s.http.CloseIdleConnections()
		s.closeErr = s.Store.Close()
	})
	return s.closeErr
}
func (s *Service) Subscribe(fn func(Event)) func() { return s.Events.Subscribe(fn) }
func (s *Service) ResolveApproval(id string, d ApprovalDecision) error {
	return s.Approvals.Decide(id, d)
}
func (s *Service) RespondUI(id string, r UIResponse) error { return s.Questions.Respond(id, r) }
func (s *Service) ListThreads(ctx context.Context, key string) ([]ThreadSummary, error) {
	return s.Store.ListThreads(ctx, key)
}
func (s *Service) GetThread(ctx context.Context, id string) (Thread, error) {
	return s.Store.GetThread(ctx, id)
}
func (s *Service) CreateThread(ctx context.Context, key, title string) (Thread, error) {
	return s.Store.CreateFreeChat(ctx, key, title)
}
func (s *Service) EnsureSkillThread(ctx context.Context, key, name string) (Thread, error) {
	return s.Store.GetOrCreateThread(ctx, key, name)
}
func (s *Service) RenameThread(ctx context.Context, id, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.active[id]; t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
	}
	if err := s.Store.RenameThread(ctx, id, title); err != nil {
		return err
	}
	s.Events.publish(Event{Type: "thread.updated", ThreadID: id, Data: title})
	return nil
}
func (s *Service) DeleteThread(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[id] != nil {
		return ErrBusy
	}
	if err := s.Store.DeleteThread(ctx, id); err != nil {
		return err
	}
	s.ACP.Forget(id)
	s.Events.publish(Event{Type: "thread.deleted", ThreadID: id})
	if filepath.IsLocal(id) && filepath.Base(id) == id && id != "." {
		return os.RemoveAll(filepath.Join(s.ArtifactsDir, id))
	}
	return nil
}
func (s *Service) ListArtifacts(ctx context.Context, id string) ([]Artifact, error) {
	return s.Store.ListArtifacts(ctx, id)
}
func (s *Service) GetArtifact(ctx context.Context, id string) (Artifact, error) {
	return s.Store.GetArtifact(ctx, id)
}

func (s *Service) newSkills(shared bool) (*skills.Manager, error) {
	return skills.NewManager(skills.Config{DataDir: s.cfg.DataDir, Home: s.host.Home, Shared: shared, Embedded: s.cfg.EmbeddedSkillsFS,
		ResolvePrompt: func(text string) string { return text }})
}
func (s *Service) skillManager() *skills.Manager {
	s.settings.Lock()
	defer s.settings.Unlock()
	return s.skills
}
func (s *Service) ListSkills() []skills.Skill              { return s.skillManager().List() }
func (s *Service) SaveSkill(name, content string) error    { return s.skillManager().Save(name, content) }
func (s *Service) DeleteSkill(name string) error           { return s.skillManager().Delete(name) }
func (s *Service) ImportSkill(path string) (string, error) { return s.skillManager().Import(path) }
func (s *Service) ResetSkill(name string) error            { return s.skillManager().Reset(name) }
func (s *Service) SetSkillPref(ctx context.Context, p SkillPref) error {
	return s.Store.PutSkillPref(ctx, p)
}
func (s *Service) ListSkillPrefs(ctx context.Context) ([]SkillPref, error) {
	return s.Store.ListSkillPrefs(ctx)
}
func (s *Service) sharedPath() string { return filepath.Join(s.cfg.DataDir, "agent", "shared-skills") }
func (s *Service) SharedSkillsEnabled() bool {
	s.settings.Lock()
	defer s.settings.Unlock()
	return s.cfg.SharedSkills
}
func (s *Service) SetSharedSkillsEnabled(enabled bool) error {
	s.settings.Lock()
	defer s.settings.Unlock()
	manager, err := s.newSkills(enabled)
	if err != nil {
		return err
	}
	err = os.WriteFile(s.sharedPath(), []byte(strconv.FormatBool(enabled)), 0600)
	if err != nil {
		return err
	}
	s.cfg.SharedSkills, s.skills = enabled, manager
	return nil
}
func (s *Service) ReadSkill(ctx context.Context, name, resource, locale string) (string, error) {
	pref, err := s.Store.GetSkillPref(ctx, name)
	if err == nil && !pref.Enabled {
		return "", errors.New("skill disabled")
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	var text string
	if resource == "" {
		text, err = s.skillManager().ReadSkill(name)
	} else {
		var data []byte
		data, err = s.skillManager().ReadResource(name, resource)
		text = string(data)
	}
	return s.cfg.ResolveLanguage(text, locale), err
}

type oauthTokens struct{ SecretStore }

func tokenRef(key string) string { return fmt.Sprintf("mcp.%x", sha256.Sum256([]byte(key))) }
func (s oauthTokens) Load(_ context.Context, key string) (t mcp.Token, err error) {
	b, err := s.Get(tokenRef(key))
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(b, &t)
}
func (s oauthTokens) Save(_ context.Context, key string, t mcp.Token) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return safeError(s.Set(tokenRef(key), b), t.AccessToken, t.RefreshToken)
}
