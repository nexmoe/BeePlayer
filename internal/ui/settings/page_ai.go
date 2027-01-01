package settings

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type aiFeedback struct {
	msg   string
	isErr bool
}

// AIPageState manages BeePlayer's Settings -> AI state: local Coding CLIs,
// BYOK providers, MCP servers, and the unified Skills library.
type AIPageState struct {
	w *SettingsWindow

	subMu          sync.Mutex
	subSvc         *agent.Service
	unsubEvents    func()
	providersDirty atomic.Bool

	agentReady *ui.Signal[bool]

	// Section 1: Local Coding CLIs
	clis           *ui.Signal[[]acpcli.CLI]
	cliScanning    *ui.Signal[bool]
	cliScannedOnce *ui.Signal[bool]
	cliProbing     *ui.Signal[map[string]bool]
	cliModels      *ui.Signal[map[string][]acpcli.ModelInfo]
	cliFeedback    *ui.Signal[map[string]aiFeedback]

	// Section 2: Model Providers (BYOK + CLI configs stored in agent.Service)
	providers           *ui.Signal[[]harness.ProviderConfig]
	providerBusy        *ui.Signal[map[string]bool]
	providerFeedback    *ui.Signal[map[string]aiFeedback]
	providerModels      *ui.Signal[map[string][]acpcli.ModelInfo]
	providerFormOpen    *ui.Signal[bool]
	providerEditID      *ui.Signal[string]
	providerPreset      *ui.Signal[string]
	providerName        *ui.Signal[string]
	providerBaseURL     *ui.Signal[string]
	providerAPIKey      *ui.Signal[string]
	providerOptions     *ui.Signal[string]
	providerModelID     *ui.Signal[string]
	providerCapsOpen    *ui.Signal[bool]
	providerCtxWindow   *ui.Signal[string]
	providerVision      *ui.Signal[bool]
	providerTools       *ui.Signal[bool]
	providerReasoning   *ui.Signal[bool]
	providerCapsEdited  *ui.Signal[bool]
	providerFormTesting *ui.Signal[bool]
	providerFormStatus  *ui.Signal[string]
	providerFormIsErr   *ui.Signal[bool]

	// Section 3: MCP Servers
	mcpServers      *ui.Signal[[]harness.MCPServerConfig]
	mcpSnapshots    *ui.Signal[map[string]mcp.ServerSnapshot]
	mcpBusy         *ui.Signal[map[string]bool]
	mcpFeedback     *ui.Signal[map[string]aiFeedback]
	mcpNotice       *ui.Signal[string]
	mcpNoticeIsErr  *ui.Signal[bool]
	mcpFormOpen     *ui.Signal[bool]
	mcpEditID       *ui.Signal[string]
	mcpName         *ui.Signal[string]
	mcpTransport    *ui.Signal[string]
	mcpCommand      *ui.Signal[string]
	mcpArgs         *ui.Signal[string]
	mcpEnv          *ui.Signal[string]
	mcpURL          *ui.Signal[string]
	mcpHeaders      *ui.Signal[string]
	mcpApproval     *ui.Signal[string]
	mcpFormErr      *ui.Signal[string]
	mcpImportOpen   *ui.Signal[bool]
	mcpImportJSON   *ui.Signal[string]
	mcpImportErr    *ui.Signal[string]
	mcpExportOutput *ui.Signal[string]

	memory aiMemoryState

	// Skills Library
	sharedSkills                 *ui.Signal[bool]
	extractSkills, autoSaveSkill *ui.Signal[bool]
	extractMin                   *ui.Signal[float64]
	skillsList                   *ui.Signal[[]skills.Skill]
	skillPrefs                   *ui.Signal[map[string]harness.SkillPref]
	skillNotice                  *ui.Signal[string]
	skillNoticeIsErr             *ui.Signal[bool]
	skillEditorOpen              *ui.Signal[bool]
	skillEditorIsNew             *ui.Signal[bool]
	skillEditorName              *ui.Signal[string]
	skillEditorContent           *ui.Signal[string]
	skillEditorErr               *ui.Signal[string]
	skillImportOpen              *ui.Signal[bool]
	skillImportPath              *ui.Signal[string]
	skillImportErr               *ui.Signal[string]
}

func newAIPageState(w *SettingsWindow) *AIPageState {
	as := &AIPageState{
		w:                   w,
		agentReady:          ui.NewSignal(false),
		memory:              newAIMemoryState(),
		clis:                ui.NewSignalFunc([]acpcli.CLI{}, nil),
		cliScanning:         ui.NewSignal(false),
		cliScannedOnce:      ui.NewSignal(false),
		cliProbing:          ui.NewSignalFunc(map[string]bool{}, nil),
		cliModels:           ui.NewSignalFunc(map[string][]acpcli.ModelInfo{}, nil),
		cliFeedback:         ui.NewSignalFunc(map[string]aiFeedback{}, nil),
		providers:           ui.NewSignalFunc([]harness.ProviderConfig{}, nil),
		providerBusy:        ui.NewSignalFunc(map[string]bool{}, nil),
		providerFeedback:    ui.NewSignalFunc(map[string]aiFeedback{}, nil),
		providerModels:      ui.NewSignalFunc(map[string][]acpcli.ModelInfo{}, nil),
		providerFormOpen:    ui.NewSignal(false),
		providerEditID:      ui.NewSignal(""),
		providerPreset:      ui.NewSignal("openai"),
		providerName:        ui.NewSignal(""),
		providerBaseURL:     ui.NewSignal(""),
		providerAPIKey:      ui.NewSignal(""),
		providerOptions:     ui.NewSignal(""),
		providerModelID:     ui.NewSignal(""),
		providerCapsOpen:    ui.NewSignal(false),
		providerCtxWindow:   ui.NewSignal(""),
		providerVision:      ui.NewSignal(true),
		providerTools:       ui.NewSignal(true),
		providerReasoning:   ui.NewSignal(false),
		providerCapsEdited:  ui.NewSignal(false),
		providerFormTesting: ui.NewSignal(false),
		providerFormStatus:  ui.NewSignal(""),
		providerFormIsErr:   ui.NewSignal(false),
		mcpServers:          ui.NewSignalFunc([]harness.MCPServerConfig{}, nil),
		mcpSnapshots:        ui.NewSignalFunc(map[string]mcp.ServerSnapshot{}, nil),
		mcpBusy:             ui.NewSignalFunc(map[string]bool{}, nil),
		mcpFeedback:         ui.NewSignalFunc(map[string]aiFeedback{}, nil),
		mcpNotice:           ui.NewSignal(""),
		mcpNoticeIsErr:      ui.NewSignal(false),
		mcpFormOpen:         ui.NewSignal(false),
		mcpEditID:           ui.NewSignal(""),
		mcpName:             ui.NewSignal(""),
		mcpTransport:        ui.NewSignal("stdio"),
		mcpCommand:          ui.NewSignal(""),
		mcpArgs:             ui.NewSignal(""),
		mcpEnv:              ui.NewSignal(""),
		mcpURL:              ui.NewSignal(""),
		mcpHeaders:          ui.NewSignal(""),
		mcpApproval:         ui.NewSignal(string(mcp.Ask)),
		mcpFormErr:          ui.NewSignal(""),
		mcpImportOpen:       ui.NewSignal(false),
		mcpImportJSON:       ui.NewSignal(""),
		mcpImportErr:        ui.NewSignal(""),
		mcpExportOutput:     ui.NewSignal(""),
		sharedSkills:        ui.NewSignal(false),
		extractSkills:       ui.NewSignal(true), extractMin: ui.NewSignal(5.0), autoSaveSkill: ui.NewSignal(false),
		skillsList:         ui.NewSignalFunc([]skills.Skill{}, nil),
		skillPrefs:         ui.NewSignalFunc(map[string]harness.SkillPref{}, nil),
		skillNotice:        ui.NewSignal(""),
		skillNoticeIsErr:   ui.NewSignal(false),
		skillEditorOpen:    ui.NewSignal(false),
		skillEditorIsNew:   ui.NewSignal(false),
		skillEditorName:    ui.NewSignal(""),
		skillEditorContent: ui.NewSignal(""),
		skillEditorErr:     ui.NewSignal(""),
		skillImportOpen:    ui.NewSignal(false),
		skillImportPath:    ui.NewSignal(""),
		skillImportErr:     ui.NewSignal(""),
	}
	as.Refresh()
	return as
}

func (as *AIPageState) svc() *agent.Service {
	if as == nil || as.w == nil {
		return nil
	}
	return as.w.deps.Agent
}

func (as *AIPageState) runAsync(work func(func(func()))) {
	if !mygo.App.IsReady() {
		work(func(fn func()) { fn() })
		return
	}
	go work(as.w.postMain)
}

func (as *AIPageState) bindServiceEvents() {
	svc := as.svc()
	as.subMu.Lock()
	if as.subSvc == svc {
		as.subMu.Unlock()
		return
	}
	oldUnsub := as.unsubEvents
	as.subSvc = svc
	as.unsubEvents = nil
	if svc != nil {
		as.unsubEvents = svc.Subscribe(func(ev harness.Event) {
			if ev.Type == "memories.updated" {
				if !as.w.postMainAsync(as.refreshMemory) {
					as.providersDirty.Store(true)
				}
				return
			}
			if ev.Type != "providers.updated" && ev.Type != "skills.updated" && ev.Type != "mcp.updated" {
				return
			}
			if !as.w.postMainAsync(func() {
				as.Refresh()
			}) {
				as.providersDirty.Store(true)
			}
		})
	}
	as.subMu.Unlock()
	if oldUnsub != nil {
		oldUnsub()
	}
}

// Close releases live Agent event subscriptions cleanly.
func (as *AIPageState) Close() {
	as.subMu.Lock()
	oldUnsub := as.unsubEvents
	as.unsubEvents = nil
	as.subSvc = nil
	as.subMu.Unlock()
	if oldUnsub != nil {
		oldUnsub()
	}
}

// Refresh reloads providers, MCP servers/snapshots, and skills from agent.Service.
func (as *AIPageState) Refresh() {
	as.providersDirty.Store(false)
	as.bindServiceEvents()
	as.refreshMemory()
	svc := as.svc()
	if svc == nil {
		as.agentReady.Set(false)
		as.providers.Set(nil)
		as.cliModels.Set(map[string][]acpcli.ModelInfo{})
		as.mcpServers.Set(nil)
		as.mcpSnapshots.Set(map[string]mcp.ServerSnapshot{})
		as.skillsList.Set(nil)
		as.skillPrefs.Set(map[string]harness.SkillPref{})
		as.sharedSkills.Set(false)
		return
	}
	as.agentReady.Set(true)
	ctx := context.Background()

	var providers []harness.ProviderConfig
	if list, err := svc.ListProviders(ctx); err == nil {
		providers = list
		as.providers.Set(list)
	}

	// Keep instant/cached CLI model counts up to date automatically.
	mMap := make(map[string][]acpcli.ModelInfo)
	if !isMobileSettings() && svc.SupportsLocalCLIs() {
		for _, p := range providers {
			if p.Kind == harness.ProviderACPCLI {
				if models := svc.InstantCLIModels(p.ID); len(models) > 0 {
					mMap[p.ID] = models
				}
			}
		}
		for _, c := range as.clis.Peek() {
			if _, ok := mMap[c.ID]; !ok && (c.Path != "" || c.AdapterPath != "") {
				if models := svc.InstantCLIModels(c.ID); len(models) > 0 {
					mMap[c.ID] = models
				}
			}
		}
	}
	as.cliModels.Set(mMap)
	if srvs, err := svc.ListMCPServers(ctx); err == nil {
		as.mcpServers.Set(srvs)
	}
	snaps := svc.ListMCPSnapshots()
	snapMap := make(map[string]mcp.ServerSnapshot, len(snaps))
	for _, snap := range snaps {
		snapMap[snap.Name] = snap
	}
	as.mcpSnapshots.Set(snapMap)

	as.sharedSkills.Set(svc.SharedSkillsEnabled())
	extraction := svc.SkillExtraction()
	as.extractSkills.Set(extraction.Enabled)
	as.extractMin.Set(float64(extraction.MinToolCalls))
	as.autoSaveSkill.Set(extraction.AutoSave)
	as.skillsList.Set(svc.ListSkills())

	prefMap := make(map[string]harness.SkillPref)
	if prefs, err := svc.ListSkillPrefs(ctx); err == nil {
		for _, p := range prefs {
			prefMap[p.SkillName] = p
		}
	}
	as.skillPrefs.Set(prefMap)
}

// EnsureCLIsSynced triggers automatic local CLI sync when PageAI opens.
func (as *AIPageState) EnsureCLIsSynced() {
	svc := as.svc()
	if isMobileSettings() || svc == nil || !svc.SupportsLocalCLIs() || as.cliScanning.Peek() {
		return
	}
	as.cliScanning.Set(true)
	as.runAsync(func(post func(func())) {
		found, _ := svc.SyncLocalCLIs(context.Background())
		post(func() {
			as.clis.Set(found)
			as.cliScannedOnce.Set(true)
			as.cliScanning.Set(false)
			as.Refresh()
		})
	})
}

func (as *AIPageState) findSavedProvider(id string) (harness.ProviderConfig, bool) {
	for _, p := range as.providers.Peek() {
		if p.ID == id {
			return p, true
		}
	}
	return harness.ProviderConfig{}, false
}

// ToggleCLI enables or disables a discovered local CLI provider.
func (as *AIPageState) ToggleCLI(ctx context.Context, cli acpcli.CLI, enabled bool) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, ok := as.findSavedProvider(cli.ID)
	if !ok {
		cfg = harness.ProviderConfig{
			ID:       cli.ID,
			Kind:     harness.ProviderACPCLI,
			PresetID: cli.ID,
			Name:     cli.Name,
		}
	}
	cfg.Kind = harness.ProviderACPCLI
	cfg.PresetID = cli.ID
	if cfg.Name == "" {
		cfg.Name = cli.Name
	}
	if cli.AdapterPath != "" && !acpcli.IsLegacyCodexAcp(cli.AdapterPath) {
		cfg.CLICommand = cli.AdapterPath
	}
	cfg.Enabled = enabled
	if err := svc.SaveProvider(ctx, cfg, ""); err != nil {
		as.setCLIFeedback(cli.ID, err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

// ProbeCLIModels fetches available models for a local CLI (including Codex catalog).
func (as *AIPageState) ProbeCLIModels(ctx context.Context, cli acpcli.CLI) ([]acpcli.ModelInfo, error) {
	svc := as.svc()
	if svc == nil {
		return nil, errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, ok := as.findSavedProvider(cli.ID)
	if !ok {
		cfg = harness.ProviderConfig{
			ID:       cli.ID,
			Kind:     harness.ProviderACPCLI,
			PresetID: cli.ID,
			Name:     cli.Name,
			Enabled:  false,
		}
		if cli.AdapterPath != "" && !acpcli.IsLegacyCodexAcp(cli.AdapterPath) {
			cfg.CLICommand = cli.AdapterPath
		}
		if err := svc.SaveProvider(ctx, cfg, ""); err != nil {
			as.setCLIFeedback(cli.ID, err.Error(), true)
			return nil, err
		}
	}
	models, err := svc.FetchModels(ctx, cli.ID)
	if err != nil {
		as.setCLIFeedback(cli.ID, err.Error(), true)
		return nil, err
	}
	mMap := maps.Clone(as.cliModels.Peek())
	if mMap == nil {
		mMap = make(map[string][]acpcli.ModelInfo)
	}
	mMap[cli.ID] = models
	as.cliModels.Set(mMap)
	if cfg.ModelID == "" && len(models) > 0 {
		cfg.ModelID = models[0].ID
		_ = svc.SaveProvider(ctx, cfg, "")
	}
	as.setCLIFeedback(cli.ID, i18n.Tf("settings.ai.cli.modelsCount", map[string]any{"count": len(models)}), false)
	as.Refresh()
	return models, nil
}

// SelectCLIModel persists the active model for a local CLI provider.
func (as *AIPageState) SelectCLIModel(ctx context.Context, cli acpcli.CLI, modelID string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, ok := as.findSavedProvider(cli.ID)
	if !ok {
		cfg = harness.ProviderConfig{
			ID:       cli.ID,
			Kind:     harness.ProviderACPCLI,
			PresetID: cli.ID,
			Name:     cli.Name,
			Enabled:  true,
		}
		if cli.AdapterPath != "" && !acpcli.IsLegacyCodexAcp(cli.AdapterPath) {
			cfg.CLICommand = cli.AdapterPath
		}
	}
	cfg.ModelID = strings.TrimSpace(modelID)
	if err := svc.SaveProvider(ctx, cfg, ""); err != nil {
		as.setCLIFeedback(cli.ID, err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

func (as *AIPageState) setCLIFeedback(id, msg string, isErr bool) {
	fb := maps.Clone(as.cliFeedback.Peek())
	if fb == nil {
		fb = make(map[string]aiFeedback)
	}
	if msg == "" {
		delete(fb, id)
	} else {
		fb[id] = aiFeedback{msg: msg, isErr: isErr}
	}
	as.cliFeedback.Set(fb)
}

func (as *AIPageState) setCLIProbing(id string, busy bool) {
	m := maps.Clone(as.cliProbing.Peek())
	if m == nil {
		m = make(map[string]bool)
	}
	if busy {
		m[id] = true
	} else {
		delete(m, id)
	}
	as.cliProbing.Set(m)
}

// OpenNewProviderForm resets and opens the inline BYOK provider form.
func (as *AIPageState) OpenNewProviderForm() {
	as.providerEditID.Set("")
	as.providerOptions.Set("")
	as.providerAPIKey.Set("")
	as.providerCapsOpen.Set(false)
	as.providerCtxWindow.Set("")
	as.providerVision.Set(true)
	as.providerTools.Set(true)
	as.providerReasoning.Set(false)
	as.providerCapsEdited.Set(false)
	as.providerFormStatus.Set("")
	as.providerFormIsErr.Set(false)
	as.SelectPreset("openai")
	as.providerFormOpen.Set(true)
}

// OpenEditProviderForm populates the inline BYOK form from an existing ProviderConfig.
func (as *AIPageState) OpenEditProviderForm(p harness.ProviderConfig) {
	as.providerEditID.Set(p.ID)
	as.providerPreset.Set(p.PresetID)
	as.providerName.Set(p.Name)
	as.providerBaseURL.Set(p.BaseURL)
	as.providerOptions.Set("")
	as.providerAPIKey.Set("") // Blank on edit preserves existing OS Keychain secret.
	as.providerModelID.Set(p.ModelID)

	hasOverrides := p.Caps.ContextWindow != nil || p.Caps.Vision != nil || p.Caps.Tools != nil || p.Caps.Reasoning != nil
	as.providerCapsEdited.Set(hasOverrides)
	as.providerCapsOpen.Set(hasOverrides)
	if p.Caps.ContextWindow != nil && *p.Caps.ContextWindow > 0 {
		as.providerCtxWindow.Set(strconv.Itoa(*p.Caps.ContextWindow))
	} else {
		as.providerCtxWindow.Set("")
	}
	eff := harness.EffectiveModelCapabilities(p)
	as.providerVision.Set(eff.Vision)
	as.providerTools.Set(eff.Tools)
	as.providerReasoning.Set(eff.Reasoning)
	as.providerFormStatus.Set("")
	as.providerFormIsErr.Set(false)
	as.providerFormOpen.Set(true)
}

// SelectPreset updates preset defaults (BaseURL, ModelID, Name) in the BYOK form.
func (as *AIPageState) SelectPreset(presetID string) {
	if as.providerPreset.Peek() != presetID {
		as.providerOptions.Set("")
	}
	as.providerPreset.Set(presetID)
	for _, p := range harness.BuiltinPresets() {
		if p.ID == presetID {
			if as.providerEditID.Peek() == "" {
				as.providerName.Set(p.Name)
			}
			as.providerBaseURL.Set(p.BaseURL)
			as.providerModelID.Set(p.ModelID)
			return
		}
	}
}

func (as *AIPageState) buildProviderFromForm() (harness.ProviderConfig, string, error) {
	presetID := strings.TrimSpace(as.providerPreset.Peek())
	if presetID == "" {
		presetID = "openai-compatible"
	}
	editID := strings.TrimSpace(as.providerEditID.Peek())
	id := editID
	if id == "" {
		id = presetID + "-" + strings.ToLower(rand.Text()[:8])
	}
	name := strings.TrimSpace(as.providerName.Peek())
	if name == "" {
		name = presetID
	}
	baseURL := strings.TrimSpace(as.providerBaseURL.Peek())
	modelID := strings.TrimSpace(as.providerModelID.Peek())

	enabled := true
	sortOrder := len(as.providers.Peek())
	if existing, ok := as.findSavedProvider(id); ok {
		enabled = existing.Enabled
		sortOrder = existing.SortOrder
	}

	var caps harness.CapabilityOverrides
	if ctxText := strings.TrimSpace(as.providerCtxWindow.Peek()); ctxText != "" {
		n, err := strconv.Atoi(ctxText)
		if err != nil || n <= 0 {
			return harness.ProviderConfig{}, "", errors.New(i18n.T("settings.ai.providers.errContextWindow"))
		}
		caps.ContextWindow = &n
	}
	if as.providerCapsEdited.Peek() {
		v := as.providerVision.Peek()
		t := as.providerTools.Peek()
		r := as.providerReasoning.Peek()
		caps.Vision = &v
		caps.Tools = &t
		caps.Reasoning = &r
	}

	cfg := harness.ProviderConfig{
		ID:        id,
		Kind:      harness.ProviderBYOK,
		PresetID:  presetID,
		Name:      name,
		BaseURL:   baseURL,
		ModelID:   modelID,
		Caps:      caps,
		Enabled:   enabled,
		SortOrder: sortOrder,
	}
	if err := cfg.SetGatewayOptions(as.providerOptions.Peek()); err != nil {
		return harness.ProviderConfig{}, "", err
	}
	return cfg, strings.TrimSpace(as.providerAPIKey.Peek()), nil
}

// TestProviderForm validates and tests the current BYOK form fields.
func (as *AIPageState) TestProviderForm(ctx context.Context) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, secret, err := as.buildProviderFromForm()
	if err != nil {
		as.providerFormIsErr.Set(true)
		as.providerFormStatus.Set(err.Error())
		return err
	}
	if err := svc.TestProvider(ctx, cfg, secret); err != nil {
		as.providerFormIsErr.Set(true)
		as.providerFormStatus.Set(err.Error())
		return err
	}
	as.providerFormIsErr.Set(false)
	as.providerFormStatus.Set(i18n.T("settings.ai.providers.testOK"))
	return nil
}

// SaveProviderForm persists the BYOK form via agent.Service.SaveProvider.
func (as *AIPageState) SaveProviderForm(ctx context.Context) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, secret, err := as.buildProviderFromForm()
	if err != nil {
		as.providerFormIsErr.Set(true)
		as.providerFormStatus.Set(err.Error())
		return err
	}
	if err := svc.SaveProvider(ctx, cfg, secret); err != nil {
		as.providerFormIsErr.Set(true)
		as.providerFormStatus.Set(err.Error())
		return err
	}
	as.providerOptions.Set("")
	as.providerAPIKey.Set("")
	as.providerFormStatus.Set("")
	as.providerFormIsErr.Set(false)
	as.providerFormOpen.Set(false)
	as.Refresh()
	return nil
}

// TestSavedProvider runs TestProvider for an existing provider card and records inline status.
func (as *AIPageState) TestSavedProvider(ctx context.Context, cfg harness.ProviderConfig) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := svc.TestProvider(ctx, cfg, ""); err != nil {
		as.setProviderFeedback(cfg.ID, err.Error(), true)
		return err
	}
	as.setProviderFeedback(cfg.ID, i18n.T("settings.ai.providers.testOK"), false)
	return nil
}

// FetchProviderModels loads available models for a saved BYOK provider.
func (as *AIPageState) FetchProviderModels(ctx context.Context, id string) ([]acpcli.ModelInfo, error) {
	svc := as.svc()
	if svc == nil {
		return nil, errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	models, err := svc.FetchModels(ctx, id)
	if err != nil {
		as.setProviderFeedback(id, err.Error(), true)
		return nil, err
	}
	mMap := maps.Clone(as.providerModels.Peek())
	if mMap == nil {
		mMap = make(map[string][]acpcli.ModelInfo)
	}
	mMap[id] = models
	as.providerModels.Set(mMap)
	as.setProviderFeedback(id, i18n.Tf("settings.ai.providers.modelsLoaded", map[string]any{"count": len(models)}), false)
	return models, nil
}

// SetProviderModel updates ModelID on a saved BYOK provider.
func (as *AIPageState) SetProviderModel(ctx context.Context, cfg harness.ProviderConfig, modelID string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg.ModelID = strings.TrimSpace(modelID)
	if err := svc.SaveProvider(ctx, cfg, ""); err != nil {
		as.setProviderFeedback(cfg.ID, err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

// ToggleProvider enables or disables a saved BYOK provider.
func (as *AIPageState) ToggleProvider(ctx context.Context, cfg harness.ProviderConfig, enabled bool) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg.Enabled = enabled
	if err := svc.SaveProvider(ctx, cfg, ""); err != nil {
		as.setProviderFeedback(cfg.ID, err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

// DeleteProvider removes a saved BYOK provider and its Keychain secret.
func (as *AIPageState) DeleteProvider(ctx context.Context, id string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := svc.DeleteProvider(ctx, id); err != nil {
		as.setProviderFeedback(id, err.Error(), true)
		return err
	}
	as.setProviderFeedback(id, "", false)
	as.Refresh()
	return nil
}

func (as *AIPageState) setProviderBusy(id string, busy bool) {
	m := maps.Clone(as.providerBusy.Peek())
	if m == nil {
		m = make(map[string]bool)
	}
	if busy {
		m[id] = true
	} else {
		delete(m, id)
	}
	as.providerBusy.Set(m)
}

func (as *AIPageState) setProviderFeedback(id, msg string, isErr bool) {
	fb := maps.Clone(as.providerFeedback.Peek())
	if fb == nil {
		fb = make(map[string]aiFeedback)
	}
	if msg == "" {
		delete(fb, id)
	} else {
		fb[id] = aiFeedback{msg: msg, isErr: isErr}
	}
	as.providerFeedback.Set(fb)
}

// OpenNewMCPForm resets and opens the Add MCP Server form.
func (as *AIPageState) OpenNewMCPForm() {
	as.mcpEditID.Set("")
	as.mcpName.Set("")
	as.mcpTransport.Set("stdio")
	as.mcpCommand.Set("")
	as.mcpArgs.Set("")
	as.mcpEnv.Set("")
	as.mcpURL.Set("")
	as.mcpHeaders.Set("")
	as.mcpApproval.Set(string(mcp.Ask))
	as.mcpFormErr.Set("")
	as.mcpFormOpen.Set(true)
}

// OpenEditMCPForm populates the MCP Server form from an existing config.
func (as *AIPageState) OpenEditMCPForm(srv harness.MCPServerConfig) {
	as.mcpEditID.Set(srv.ID)
	as.mcpName.Set(srv.Name)
	transport := srv.Transport
	if transport == "" {
		transport = "stdio"
	}
	as.mcpTransport.Set(transport)
	approval := srv.ApprovalMode
	if approval == "" {
		approval = string(mcp.Ask)
	}
	as.mcpApproval.Set(approval)

	var sc mcp.ServerConfig
	if raw, err := json.Marshal(srv.Config); err == nil {
		_ = json.Unmarshal(raw, &sc)
	}
	as.mcpCommand.Set(sc.Command)
	as.mcpArgs.Set(strings.Join(sc.Args, " "))
	as.mcpEnv.Set(formatKVLines(sc.Env, "="))
	as.mcpURL.Set(sc.URL)
	as.mcpHeaders.Set(formatKVLines(sc.Headers, ": "))
	as.mcpFormErr.Set("")
	as.mcpFormOpen.Set(true)
}

func formatKVLines(m map[string]string, sep string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+sep+m[k])
	}
	return strings.Join(lines, "\n")
}

func parseKVLines(raw string, seps ...string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var k, v string
		var ok bool
		for _, sep := range seps {
			if k, v, ok = strings.Cut(line, sep); ok {
				break
			}
		}
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeMCPID(name string) string {
	id := strings.TrimSpace(name)
	id = strings.ReplaceAll(id, "__", "-")
	id = strings.TrimRight(id, "_")
	if id == "" {
		id = "mcp-" + strings.ToLower(rand.Text()[:6])
	}
	return id
}

// SaveMCPForm validates and saves the MCP server form via agent.Service.SaveMCPServer.
func (as *AIPageState) SaveMCPForm(ctx context.Context) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	name := strings.TrimSpace(as.mcpName.Peek())
	if name == "" {
		err := errors.New(i18n.T("settings.ai.mcp.errNameRequired"))
		as.mcpFormErr.Set(err.Error())
		return err
	}
	id := strings.TrimSpace(as.mcpEditID.Peek())
	if id == "" {
		id = sanitizeMCPID(name)
	}
	transport := strings.TrimSpace(as.mcpTransport.Peek())
	if transport == "" {
		transport = "stdio"
	}
	approval := strings.TrimSpace(as.mcpApproval.Peek())
	if approval == "" {
		approval = string(mcp.Ask)
	}
	enabled := true
	for _, existing := range as.mcpServers.Peek() {
		if existing.ID == id {
			enabled = existing.Enabled
			break
		}
	}

	cfgMap := map[string]any{}
	if transport == "stdio" {
		cmd := strings.TrimSpace(as.mcpCommand.Peek())
		cfgMap["command"] = cmd
		if args := strings.Fields(as.mcpArgs.Peek()); len(args) > 0 {
			cfgMap["args"] = args
		}
		if env := parseKVLines(as.mcpEnv.Peek(), "="); len(env) > 0 {
			cfgMap["env"] = env
		}
	} else {
		cfgMap["url"] = strings.TrimSpace(as.mcpURL.Peek())
		if headers := parseKVLines(as.mcpHeaders.Peek(), ":", "="); len(headers) > 0 {
			cfgMap["headers"] = headers
		}
	}

	srv := harness.MCPServerConfig{
		ID:           id,
		Name:         name,
		Transport:    transport,
		Config:       cfgMap,
		ApprovalMode: approval,
		Enabled:      enabled,
	}
	if err := svc.SaveMCPServer(ctx, srv); err != nil {
		as.mcpFormErr.Set(err.Error())
		return err
	}
	as.mcpFormErr.Set("")
	as.mcpFormOpen.Set(false)
	as.Refresh()
	return nil
}

// ToggleMCP enables or disables a configured MCP server.
func (as *AIPageState) ToggleMCP(ctx context.Context, srv harness.MCPServerConfig, enabled bool) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	srv.Enabled = enabled
	if !enabled {
		_ = svc.DisconnectMCP(srv.ID)
	}
	if err := svc.SaveMCPServer(ctx, srv); err != nil {
		as.setMCPFeedback(srv.ID, err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

// ConnectMCP connects or reconnects an MCP server and updates snapshot/error state.
func (as *AIPageState) ConnectMCP(ctx context.Context, id string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := svc.ConnectMCP(ctx, id); err != nil {
		as.setMCPFeedback(id, err.Error(), true)
		as.Refresh()
		return err
	}
	as.setMCPFeedback(id, "", false)
	as.Refresh()
	return nil
}

// DisconnectMCP closes an active MCP connection.
func (as *AIPageState) DisconnectMCP(id string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	err := svc.DisconnectMCP(id)
	if err != nil {
		as.setMCPFeedback(id, err.Error(), true)
	} else {
		as.setMCPFeedback(id, "", false)
	}
	as.Refresh()
	return err
}

// DeleteMCP deletes a saved MCP server configuration.
func (as *AIPageState) DeleteMCP(ctx context.Context, id string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := svc.DeleteMCPServer(ctx, id); err != nil {
		as.setMCPFeedback(id, err.Error(), true)
		return err
	}
	as.setMCPFeedback(id, "", false)
	as.Refresh()
	return nil
}

// ImportMCPJSON imports a standard mcp.json payload via agent.Service.
func (as *AIPageState) ImportMCPJSON(ctx context.Context, raw []byte) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := svc.ImportMCPJSON(ctx, raw); err != nil {
		as.mcpImportErr.Set(err.Error())
		return err
	}
	as.mcpImportErr.Set("")
	as.mcpImportJSON.Set("")
	as.mcpImportOpen.Set(false)
	as.setMCPNotice(i18n.T("settings.ai.mcp.importSuccess"), false)
	as.Refresh()
	return nil
}

func (as *AIPageState) setMCPNotice(msg string, isErr bool) {
	as.mcpNoticeIsErr.Set(isErr)
	as.mcpNotice.Set(msg)
	if msg == "" {
		return
	}
	if isErr {
		as.w.toastError(msg)
		return
	}
	as.w.toastSuccess(msg)
}

func (as *AIPageState) setSkillNotice(msg string, isErr bool) {
	as.skillNoticeIsErr.Set(isErr)
	as.skillNotice.Set(msg)
	if msg == "" {
		return
	}
	if isErr {
		as.w.toastError(msg)
		return
	}
	as.w.toastSuccess(msg)
}

// ExportMCPJSON exports configured MCP servers as standard mcp.json.
func (as *AIPageState) ExportMCPJSON(ctx context.Context) ([]byte, error) {
	svc := as.svc()
	if svc == nil {
		return nil, errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	b, err := svc.ExportMCPJSON(ctx)
	if err != nil {
		as.setMCPNotice(err.Error(), true)
		return nil, err
	}
	as.mcpExportOutput.Set(string(b))
	as.w.mu.Lock()
	uiCtx := as.w.uiCtx
	as.w.mu.Unlock()
	if uiCtx != nil {
		uiCtx.WriteClipboard(string(b))
	} else if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(string(b))
	}
	as.setMCPNotice(i18n.T("settings.ai.mcp.exportCopied"), false)
	return b, nil
}

func (as *AIPageState) setMCPBusy(id string, busy bool) {
	m := maps.Clone(as.mcpBusy.Peek())
	if m == nil {
		m = make(map[string]bool)
	}
	if busy {
		m[id] = true
	} else {
		delete(m, id)
	}
	as.mcpBusy.Set(m)
}

func (as *AIPageState) setMCPFeedback(id, msg string, isErr bool) {
	fb := maps.Clone(as.mcpFeedback.Peek())
	if fb == nil {
		fb = make(map[string]aiFeedback)
	}
	if msg == "" {
		delete(fb, id)
	} else {
		fb[id] = aiFeedback{msg: msg, isErr: isErr}
	}
	as.mcpFeedback.Set(fb)
}

// SetSharedSkills toggles scanning of shared local skill directories.
func (as *AIPageState) SetSharedSkills(enabled bool) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if err := svc.SetSharedSkillsEnabled(enabled); err != nil {
		as.setSkillNotice(err.Error(), true)
		return err
	}
	as.skillNotice.Set("")
	as.Refresh()
	return nil
}

func (as *AIPageState) skillPrefFor(name string) harness.SkillPref {
	if p, ok := as.skillPrefs.Peek()[name]; ok {
		return p
	}
	return harness.SkillPref{
		SkillName:     name,
		Enabled:       true,
		ShowInSidebar: slices.Contains(agent.DefaultSidebarSkillNames(), name),
	}
}

// SetSkillEnabled updates a skill's Enabled preference.
func (as *AIPageState) SetSkillEnabled(ctx context.Context, name string, enabled bool) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pref := as.skillPrefFor(name)
	pref.SkillName = name
	pref.Enabled = enabled
	if err := svc.SetSkillPref(ctx, pref); err != nil {
		as.setSkillNotice(err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

// SetSkillPinned updates whether a skill is pinned to the Video Sidebar tabs.
func (as *AIPageState) SetSkillPinned(ctx context.Context, name string, pinned bool) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pref := as.skillPrefFor(name)
	pref.SkillName = name
	pref.ShowInSidebar = pinned
	if err := svc.SetSkillPref(ctx, pref); err != nil {
		as.setSkillNotice(err.Error(), true)
		return err
	}
	as.Refresh()
	return nil
}

func isBuiltinSkill(name string) bool {
	if name == "" {
		return false
	}
	_, err := fs.Stat(agent.EmbeddedSkillsFS(), name+"/SKILL.md")
	return err == nil
}

func (as *AIPageState) readRawSkillMarkdown(sk skills.Skill) string {
	svc := as.svc()
	if svc != nil && sk.Source == skills.Personal {
		dataDir := filepath.Dir(filepath.Dir(svc.ArtifactsDir))
		if b, err := os.ReadFile(filepath.Join(dataDir, "skills", sk.Name, "SKILL.md")); err == nil {
			return string(b)
		}
	}
	if sk.Source == skills.Embedded || isBuiltinSkill(sk.Name) {
		if b, err := fs.ReadFile(agent.EmbeddedSkillsFS(), sk.Name+"/SKILL.md"); err == nil {
			return string(b)
		}
	}
	body := ""
	if svc != nil {
		if text, err := svc.ReadSkill(context.Background(), sk.Name, "", ""); err == nil {
			body = text
		}
	}
	return fmt.Sprintf("---\nname: %s\ndescription: %q\n---\n\n%s\n", sk.Name, sk.Description, body)
}

// OpenNewSkillEditor opens the inline SKILL.md editor with a starter template.
func (as *AIPageState) OpenNewSkillEditor() {
	as.skillEditorIsNew.Set(true)
	as.skillEditorName.Set("")
	as.skillEditorContent.Set("---\nname: my-skill\ndescription: \"Describe when the assistant should use this skill.\"\n---\n\nWrite clear instructions here. Use {{uiLanguage}} to respond in the active UI language.\n")
	as.skillEditorErr.Set("")
	as.skillEditorOpen.Set(true)
}

// OpenEditSkillEditor loads an existing skill's SKILL.md into the inline editor.
func (as *AIPageState) OpenEditSkillEditor(sk skills.Skill) {
	as.skillEditorIsNew.Set(false)
	as.skillEditorName.Set(sk.Name)
	as.skillEditorContent.Set(as.readRawSkillMarkdown(sk))
	as.skillEditorErr.Set("")
	as.skillEditorOpen.Set(true)
}

// SaveSkillEditor saves the active SKILL.md content via agent.Service.SaveSkill.
func (as *AIPageState) SaveSkillEditor(_ context.Context) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	name := strings.TrimSpace(as.skillEditorName.Peek())
	content := as.skillEditorContent.Peek()
	if name == "" {
		// Derive name from frontmatter if user edited the template directly on New Skill.
		for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "name" {
				name = strings.Trim(strings.TrimSpace(v), `"'`)
				break
			}
		}
	}
	if err := svc.SaveSkill(name, content); err != nil {
		as.skillEditorErr.Set(err.Error())
		return err
	}
	as.skillEditorErr.Set("")
	as.skillEditorOpen.Set(false)
	as.setSkillNotice(i18n.Tf("settings.ai.skills.savedNotice", map[string]any{"name": name}), false)
	as.Refresh()
	return nil
}

// ImportSkillPath imports a SKILL.md file or skill folder via agent.Service.ImportSkill.
func (as *AIPageState) ImportSkillPath(_ context.Context, path string) (string, error) {
	svc := as.svc()
	if svc == nil {
		return "", errors.New("agent service unavailable")
	}
	name, err := svc.ImportSkill(strings.TrimSpace(path))
	if err != nil {
		as.skillImportErr.Set(err.Error())
		return "", err
	}
	as.skillImportErr.Set("")
	as.skillImportPath.Set("")
	as.skillImportOpen.Set(false)
	as.setSkillNotice(i18n.Tf("settings.ai.skills.importedNotice", map[string]any{"name": name}), false)
	as.Refresh()
	return name, nil
}

// ResetSkill restores a customized built-in skill back to its embedded version.
func (as *AIPageState) ResetSkill(_ context.Context, name string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if err := svc.ResetSkill(name); err != nil {
		as.setSkillNotice(err.Error(), true)
		return err
	}
	as.setSkillNotice(i18n.Tf("settings.ai.skills.resetNotice", map[string]any{"name": name}), false)
	as.Refresh()
	return nil
}

// DeleteSkill removes a personal skill via agent.Service.DeleteSkill.
func (as *AIPageState) DeleteSkill(_ context.Context, name string) error {
	svc := as.svc()
	if svc == nil {
		return errors.New("agent service unavailable")
	}
	if err := svc.DeleteSkill(name); err != nil {
		as.setSkillNotice(err.Error(), true)
		return err
	}
	as.setSkillNotice(i18n.Tf("settings.ai.skills.deletedNotice", map[string]any{"name": name}), false)
	as.Refresh()
	return nil
}

func (w *SettingsWindow) buildPageAI() *Page {
	as := w.aiState
	mcpSettings := []*Item{
		SwitchRow(w.deps.Config, config.KeyMCPServerEnabled,
			i18n.T("settings.ai.mcp.localServer"), i18n.T("settings.ai.mcp.localServerDesc"),
			"mcp", "streamable http", "localhost",
		).desktopOnly(),
		InlineRow(
			i18n.T("settings.ai.mcp.clientConfig"), i18n.T("settings.ai.mcp.clientConfigDesc"),
			w.renderMCPClientConfigButton, "mcp", "mcp.json", "streamable http",
		).desktopOnly(),
		CustomRow(
			i18n.T("settings.ai.mcp.title"),
			i18n.T("settings.ai.mcp.desc"),
			func(rc *renderCtx) { w.renderAISectionMCP(rc, as) },
			"mcp", "model context protocol", "stdio", "sse", "http", "mcp.json", "tools", "server", "approval",
		).WithFullWidth(),
	}
	return &Page{
		ID:              PageAI,
		Title:           i18n.T("settings.ai.title"),
		Icon:            "ai",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:          sectionID(PageAI, "Local Coding CLIs"),
				Title:       i18n.T("settings.ai.sec.localCLIs"),
				DesktopOnly: true,
				Items: []*Item{
					CustomRow(
						i18n.T("settings.ai.cli.title"),
						i18n.T("settings.ai.cli.desc"),
						func(rc *renderCtx) { w.renderAISectionCLIs(rc, as) },
						"cli", "codex", "claude", "gemini", "antigravity", "deepseek", "acp", "local",
					).WithFullWidth(),
				},
			},
			{
				ID:    sectionID(PageAI, "BYOK Model Providers"),
				Title: i18n.T("settings.ai.sec.providers"),
				Items: []*Item{
					CustomRow(
						i18n.T("settings.ai.providers.title"),
						i18n.T("settings.ai.providers.desc"),
						func(rc *renderCtx) { w.renderAISectionProviders(rc, as) },
						"byok", "api key", "openai", "anthropic", "google", "gemini", "deepseek", "openrouter", "ollama", "lm studio", "provider", "keychain", "model",
					).WithFullWidth(),
				},
			},
			{
				ID:    sectionID(PageAI, "MCP Servers"),
				Title: i18n.T("settings.ai.sec.mcp"),
				Items: mcpSettings,
			},
			{
				ID:    sectionID(PageAI, "Memory"),
				Title: i18n.T("settings.ai.sec.memory"),
				Items: []*Item{
					{Title: i18n.T("settings.ai.memory.enabled"), Description: i18n.T("settings.ai.memory.about"), Keywords: []string{"memory", "memories", "recall", "remember", "forget", i18n.T("settings.ai.memory.manage")}, Render: as.renderMemory},
				},
			},
			{
				ID:    sectionID(PageAI, "Skills Library"),
				Title: i18n.T("settings.ai.sec.skills"),
				Items: []*Item{
					{
						Title:    i18n.T("settings.ai.skills.extract"),
						Keywords: []string{"skills", "extraction", "auto save", "tool calls", i18n.T("settings.ai.skills.minCalls"), i18n.T("settings.ai.skills.autoSave")},
						Render:   as.renderSkillExtraction,
					},
					{
						Title:       i18n.T("settings.ai.skills.shareTitle"),
						Description: i18n.T("settings.ai.skills.shareDesc"),
						Keywords:    []string{"skills", "shared", "agents", "claude", "codex", "alma", "privacy"},
						Render: func(rc *renderCtx) {
							renderRowShell(rc, "", i18n.T("settings.ai.skills.shareTitle"), i18n.T("settings.ai.skills.shareDesc"), "", func() {
								sw := settingsSwitch(rc, as.sharedSkills, "").
									Label(i18n.T("settings.ai.skills.shareTitle")).
									Disabled(func() bool { return !as.agentReady.Get() }).
									OnChange(func() {
										_ = as.SetSharedSkills(as.sharedSkills.Peek())
									})
								_ = sw
							})
						},
					},
					CustomRow(
						i18n.T("settings.ai.skills.title"),
						i18n.T("settings.ai.skills.desc"),
						func(rc *renderCtx) { w.renderAISectionSkills(rc, as) },
						"skills", "skill.md", "overview", "translate", "mindmap", "faq", "sidebar", "import", "prompt",
					).WithFullWidth(),
				},
			},
		},
	}
}

func renderAIServicePlaceholder(rc *renderCtx) {
	ui.Row().
		Label("AI Service Placeholder").
		Style(
			s.Width(s.Fill),
			s.Padding(12, 14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
		kubaiLineIconView("sparkles", 15, 1.65, kubaiMutedIconColor)
		ui.Text(i18n.T("settings.ai.serviceUnavailable")).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.FontSize(12),
			s.LineHeight(1.4),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
		)
	})
}

func (w *SettingsWindow) renderAISectionCLIs(rc *renderCtx, as *AIPageState) {
	ui.Dynamic(func() {
		if !as.agentReady.Get() {
			renderAIServicePlaceholder(rc)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Text(i18n.T("settings.ai.cli.autoDesc")).Style(
				s.FontSize(12),
				s.LineHeight(1.45),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)

			ui.Dynamic(func() {
				clis := as.clis.Get()
				savedProviders := as.providers.Get()
				savedMap := make(map[string]harness.ProviderConfig)
				for _, p := range savedProviders {
					if p.Kind == harness.ProviderACPCLI {
						savedMap[p.ID] = p
					}
				}
				modelsMap := as.cliModels.Get()
				fbMap := as.cliFeedback.Get()

				if len(clis) == 0 && len(savedMap) == 0 {
					ui.Box().Style(
						s.Width(s.Fill),
						s.Padding(12, 14),
						s.Radius(10),
						s.BorderWidth(1),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
						}),
					).Children(func() {
						ui.Text(func() string {
							if as.cliScanning.Get() || !as.cliScannedOnce.Get() {
								return i18n.T("sidebar.agent.detectingCLIs")
							}
							return i18n.T("settings.ai.cli.autoEmptyHint")
						}).Style(
							s.FontSize(12),
							s.LineHeight(1.4),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					})
					return
				}

				// If providers.updated populated ACP CLIs before clis slice is populated, synthesize display rows cleanly.
				displayCLIs := clis
				if len(displayCLIs) == 0 && len(savedMap) > 0 {
					for _, p := range savedProviders {
						if p.Kind == harness.ProviderACPCLI {
							displayCLIs = append(displayCLIs, acpcli.CLI{
								ID:          p.ID,
								Name:        p.Name,
								AdapterPath: p.CLICommand,
								Path:        p.CLICommand,
							})
						}
					}
				}

				// Show detected CLIs first, followed by quiet muted undetected rows.
				var detectedCLIs, missingCLIs []acpcli.CLI
				for _, item := range displayCLIs {
					if item.Path != "" || item.AdapterPath != "" || savedMap[item.ID].ID != "" {
						detectedCLIs = append(detectedCLIs, item)
					} else {
						missingCLIs = append(missingCLIs, item)
					}
				}
				ordered := append(detectedCLIs, missingCLIs...)

				ui.Column().Style(
					s.Width(s.Fill),
					s.Radius(10),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					for i, item := range ordered {
						if i > 0 {
							ui.Divider().Style(s.Dynamic(func() s.Attr { return s.Background(rc.sc().hairline) }))
						}
						cli := item
						saved, hasSaved := savedMap[cli.ID]
						w.renderCLIRow(rc, as, cli, saved, hasSaved, modelsMap[cli.ID], fbMap[cli.ID])
					}
				})
			})
		})
	})
}

func (w *SettingsWindow) renderCLIRow(
	rc *renderCtx,
	as *AIPageState,
	cli acpcli.CLI,
	saved harness.ProviderConfig,
	hasSaved bool,
	models []acpcli.ModelInfo,
	fb aiFeedback,
) {
	legacyUpgrade := (cli.ID == "cli-codex") && (acpcli.IsLegacyCodexAcp(cli.AdapterPath) || (hasSaved && acpcli.IsLegacyCodexAcp(saved.CLICommand)))
	detected := cli.Path != "" || cli.AdapterPath != "" || hasSaved

	// Undetected CLIs render quietly as compact muted rows with zero dead buttons or dropdowns.
	if !detected {
		ui.Row().
			Style(s.Width(s.Fill), s.Padding(8, 14), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).
			Children(func() {
				ui.Text(cli.Name).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
				)
				ui.Badge(i18n.T("settings.ai.cli.statusNotFound")).Style(kubaiBadgeStyle(rc.sc, ""))
			})
		return
	}

	statusLabel := i18n.T("settings.ai.cli.statusDetected")
	statusTone := "positive"
	if legacyUpgrade {
		statusLabel = i18n.T("settings.ai.cli.statusUpgradeNeeded")
		statusTone = "warning"
	}

	resolvedPath := cli.Path
	if resolvedPath == "" {
		resolvedPath = cli.AdapterPath
	}

	if len(models) == 0 && as.svc() != nil {
		models = as.svc().InstantCLIModels(cli.ID)
	}

	ui.Column().Style(s.Width(s.Fill), s.Padding(11, 14), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(cli.Name).Style(
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				ui.Badge(statusLabel).Style(kubaiBadgeStyle(rc.sc, statusTone))
				if cli.Version != "" {
					ui.Badge("v" + cli.Version).Style(kubaiBadgeStyle(rc.sc, ""))
				}
				if cli.Login == "authenticated" {
					ui.Badge(i18n.T("settings.ai.cli.loginReady")).Style(kubaiBadgeStyle(rc.sc, "brand"))
				} else if cli.Login == "unauthenticated" {
					ui.Badge(i18n.T("settings.ai.cli.loginRequired")).Style(kubaiBadgeStyle(rc.sc, "warning"))
				}
				if len(models) > 0 {
					ui.Badge(i18n.Tf("settings.ai.cli.modelsPill", map[string]any{"count": len(models)})).
						Style(kubaiBadgeStyle(rc.sc, ""))
				}
			})

			enSig := ui.NewSignal(hasSaved && saved.Enabled)
			change := func() { _ = as.ToggleCLI(context.Background(), cli, enSig.Peek()) }
			sw := settingsSwitch(rc, enSig, "").
				Label(i18n.Tf("settings.ai.cli.enableLabel", map[string]any{"name": cli.Name})).
				OnChange(change)
			rc.registerTV("ai:cli:"+cli.ID, sw, func() {
				enSig.Set(!enSig.Peek())
				change()
			})
		})

		if resolvedPath != "" {
			ui.Text(resolvedPath).Style(
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		}
		if legacyUpgrade {
			ui.Text(i18n.Tf("settings.ai.cli.legacyCodexHint", map[string]any{"pkg": acpcli.CodexAcpPackage})).Style(
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().warning) }),
			)
		}
		if fb.msg != "" {
			ui.Text(fb.msg).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if fb.isErr {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		}
	})
}

func aiProviderActionStyle(rc *renderCtx) s.Attr {
	return s.Dynamic(func() s.Attr {
		if rc.isBigScreen() {
			tk := studio.BigScreenLayoutTokens(0)
			return s.Of(s.Height(tk.Chrome.TabPillHeight), s.MinHeight(tk.Chrome.TabPillHeight),
				s.FontSize(tk.Type.Body), rc.bigScreenPillFocusAttr())
		}
		if isMobileSettings() {
			return s.Of(s.Height(44), s.MinHeight(44))
		}
		return s.Attr{}
	})
}

func (w *SettingsWindow) renderAISectionProviders(rc *renderCtx, as *AIPageState) {
	ui.Dynamic(func() {
		if !as.agentReady.Get() {
			renderAIServicePlaceholder(rc)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			var addButton ui.Element
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				toggleForm := func() {
					if as.providerFormOpen.Peek() {
						as.providerFormOpen.Set(false)
						return
					}
					as.OpenNewProviderForm()
				}
				addButton = ui.PrimaryButton(func() string {
					if as.providerFormOpen.Get() {
						return i18n.T("common.close")
					}
					return i18n.T("settings.ai.providers.addBtn")
				}).
					Label(i18n.T("settings.ai.providers.addBtn")).
					Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true), aiProviderActionStyle(rc)).
					OnClick(toggleForm)
				rc.registerTV("ai:provider:add", addButton, toggleForm)

				ui.Badge(func() string {
					count := 0
					for _, p := range as.providers.Get() {
						if p.Kind != harness.ProviderACPCLI {
							count++
						}
					}
					return i18n.Tf("settings.ai.providers.countBadge", map[string]any{"count": count})
				}).Style(kubaiBadgeStyle(rc.sc, ""))
			})

			ui.Show(as.providerFormOpen.Get, func() {
				w.renderProviderForm(rc, as, func() {
					if rc.isBigScreenPeek() && addButton.Valid() {
						addButton.Focus(ui.FocusOptions{FocusVisible: true})
					}
				})
			})

			ui.Dynamic(func() {
				var byok []harness.ProviderConfig
				for _, p := range as.providers.Get() {
					if p.Kind != harness.ProviderACPCLI {
						byok = append(byok, p)
					}
				}
				if len(byok) == 0 {
					emptystate.Render(emptystate.Config{
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("settings.ai.providers.emptyHint"),
						Colors:       settingsEmptyStatePalette(rc.sc),
						Compact:      true,
					})
					return
				}

				busyMap := as.providerBusy.Get()
				fbMap := as.providerFeedback.Get()
				modelsMap := as.providerModels.Get()

				ui.Column().Style(
					s.Width(s.Fill),
					s.Radius(10),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					for i, item := range byok {
						if i > 0 {
							ui.Divider().Style(s.Dynamic(func() s.Attr { return s.Background(rc.sc().hairline) }))
						}
						cfg := item
						w.renderProviderCard(rc, as, cfg, busyMap[cfg.ID], fbMap[cfg.ID], modelsMap[cfg.ID])
					}
				})
			})
		})
	})
}

func (w *SettingsWindow) renderProviderForm(rc *renderCtx, as *AIPageState, restoreFocus func()) {
	presets := harness.BuiltinPresets()
	presetValues := make([]string, len(presets))
	presetLabels := make(map[string]string, len(presets))
	for i, p := range presets {
		presetValues[i] = p.ID
		presetLabels[p.ID] = p.Name
	}

	actionStyle := aiProviderActionStyle(rc)

	renderPreset := func(layout s.Attr) {
		label := i18n.T("settings.ai.providers.presetLabel")
		name := func(v string) string {
			if lbl, ok := presetLabels[v]; ok {
				return lbl
			}
			return v
		}
		open := ui.NewSignal(false)
		sel := studio.SelectNamed(as.providerPreset, presetValues, name, rc.studioColors,
			studio.WithSelectOpen(open), studio.WithSelectTV(rc.tvControl)).
			Label(label).
			Style(layout, settingsSelectBgAttr(rc), actionStyle).
			OnChange(func() { as.SelectPreset(as.providerPreset.Peek()) })
		rc.registerTV("ai:provider:preset", sel.Element(), func() { open.Set(true) })
	}

	ui.Column().
		Label("BYOK Provider Form").
		Style(
			s.Width(s.Fill),
			s.Padding(14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
		ui.Text(func() string {
			if as.providerEditID.Get() != "" {
				return i18n.T("settings.ai.providers.editFormTitle")
			}
			return i18n.T("settings.ai.providers.addFormTitle")
		}).Style(
			s.FontSize(13),
			s.FontWeight(s.Semibold),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)

		if rc.isCompact() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(i18n.T("settings.ai.providers.presetLabel")).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				renderPreset(s.Of(s.Width(s.Fill), s.MinWidth(0)))
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("settings.ai.providers.presetLabel")).Style(
					s.Width(100),
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				renderPreset(s.Grow(1))
			})
		}

		renderFormInputRow(rc, i18n.T("settings.ai.providers.nameLabel"), i18n.T("settings.ai.providers.namePlaceholder"), as.providerName, false)
		renderFormInputRow(rc, i18n.T("settings.ai.providers.baseURLLabel"), "https://api.openai.com/v1", as.providerBaseURL, false)
		renderFormInputRow(rc, i18n.T("settings.ai.providers.apiKeyLabel"), func() string {
			if as.providerEditID.Peek() != "" {
				return i18n.T("settings.ai.providers.apiKeyEditPlaceholder")
			}
			return i18n.T("settings.ai.providers.apiKeyPlaceholder")
		}(), as.providerAPIKey, true)
		renderFormInputRow(rc, i18n.T("settings.ai.providers.modelIDLabel"), "gpt-5 / claude-sonnet-4-6", as.providerModelID, false)

		// Optional capability overrides disclosure
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			toggleCaps := func() { as.providerCapsOpen.Set(!as.providerCapsOpen.Peek()) }
			btn := ui.Button(func() string {
				if as.providerCapsOpen.Get() {
					return i18n.T("settings.ai.providers.hideCaps")
				}
				return i18n.T("settings.ai.providers.showCaps")
			}).
				Label(i18n.T("settings.ai.providers.showCaps")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5),
					actionStyle, s.Dynamic(func() s.Attr {
						if rc.isBigScreen() {
							return s.Width(s.Fill)
						}
						return s.Attr{}
					})).
				OnClick(toggleCaps)
			rc.registerTV("ai:provider:capabilities", btn, toggleCaps)
		})

		ui.Show(as.providerCapsOpen.Get, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(10, 12),
				s.Radius(8),
				s.BorderWidth(1),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
				ui.Show(func() bool {
					preset := as.providerPreset.Get()
					return preset == "custom" || preset == "openai-compatible"
				}, func() {
					renderFormInputRow(rc, i18n.T("settings.ai.providers.gatewayOptions"), i18n.T("settings.ai.providers.gatewayOptionsHint"), as.providerOptions, true)
				})
				renderFormInputRow(rc, i18n.T("settings.ai.providers.contextWindow"), "128000", as.providerCtxWindow, false)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(16), s.Wrap(true)).Children(func() {
					renderLabeledSwitch(rc, i18n.T("settings.ai.providers.capVision"), as.providerVision, func() {
						as.providerCapsEdited.Set(true)
					})
					renderLabeledSwitch(rc, i18n.T("settings.ai.providers.capTools"), as.providerTools, func() {
						as.providerCapsEdited.Set(true)
					})
					renderLabeledSwitch(rc, i18n.T("settings.ai.providers.capReasoning"), as.providerReasoning, func() {
						as.providerCapsEdited.Set(true)
					})
				})
			})
		})

		ui.Show(func() bool { return as.providerFormStatus.Get() != "" }, func() {
			ui.Text(as.providerFormStatus).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if as.providerFormIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
			cancel := func() {
				as.providerFormOpen.Set(false)
				restoreFocus()
			}
			cancelButton := ui.Button(i18n.T("common.cancel")).
				Style(kubaiSecondaryBtnStyle(rc.sc), actionStyle).
				OnClick(cancel)
			rc.registerTV("ai:provider:cancel", cancelButton, cancel)

			test := func() {
				if as.providerFormTesting.Peek() {
					return
				}
				as.providerFormTesting.Set(true)
				as.providerFormIsErr.Set(false)
				as.providerFormStatus.Set(i18n.T("settings.ai.providers.testing"))
				cfg, secret, buildErr := as.buildProviderFromForm()
				if buildErr != nil {
					as.providerFormIsErr.Set(true)
					as.providerFormStatus.Set(buildErr.Error())
					as.providerFormTesting.Set(false)
					return
				}
				as.runAsync(func(post func(func())) {
					svc := as.svc()
					var err error
					if svc == nil {
						err = errors.New("agent service unavailable")
					} else {
						err = svc.TestProvider(context.Background(), cfg, secret)
					}
					post(func() {
						as.providerFormTesting.Set(false)
						if err != nil {
							as.providerFormIsErr.Set(true)
							as.providerFormStatus.Set(err.Error())
							return
						}
						as.providerFormIsErr.Set(false)
						as.providerFormStatus.Set(i18n.T("settings.ai.providers.testOK"))
					})
				})
			}
			testButton := ui.Button(func() string {
				if as.providerFormTesting.Get() {
					return i18n.T("settings.ai.providers.testing")
				}
				return i18n.T("settings.ai.providers.testBtn")
			}).
				Label(i18n.T("settings.ai.providers.testBtn")).
				Style(kubaiSecondaryBtnStyle(rc.sc), actionStyle).
				Disabled(as.providerFormTesting.Get).
				OnClick(test)
			rc.registerTV("ai:provider:test", testButton, test)

			save := func() {
				if as.SaveProviderForm(context.Background()) == nil {
					restoreFocus()
				}
			}
			saveButton := ui.PrimaryButton(i18n.T("settings.ai.providers.saveBtn")).
				Label(i18n.T("settings.ai.providers.saveBtn")).
				Style(kubaiPrimaryBtnStyle(rc.sc), actionStyle).
				OnClick(save)
			rc.registerTV("ai:provider:save", saveButton, save)
		})
	})
}

func (w *SettingsWindow) renderProviderCard(
	rc *renderCtx,
	as *AIPageState,
	cfg harness.ProviderConfig,
	busy bool,
	fb aiFeedback,
	models []acpcli.ModelInfo,
) {
	caps := harness.EffectiveModelCapabilities(cfg)
	presetLabel := cfg.PresetID
	for _, p := range harness.BuiltinPresets() {
		if p.ID == cfg.PresetID {
			presetLabel = p.Name
			break
		}
	}

	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(cfg.Name).Style(
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				if presetLabel != "" {
					ui.Badge(presetLabel).Style(kubaiBadgeStyle(rc.sc, "brand"))
				}
				if cfg.SecretRef != "" {
					ui.Badge(i18n.T("settings.ai.providers.keySaved")).Style(kubaiBadgeStyle(rc.sc, "positive"))
				}
			})

			enSig := ui.NewSignal(cfg.Enabled)
			settingsSwitch(rc, enSig, "").
				Label(i18n.Tf("settings.ai.providers.enableLabel", map[string]any{"name": cfg.Name})).
				OnChange(func() {
					_ = as.ToggleProvider(context.Background(), cfg, enSig.Peek())
				})
		})

		meta := cfg.BaseURL
		if cfg.ModelID != "" {
			if meta != "" {
				meta += "  ·  "
			}
			meta += cfg.ModelID
		}
		if meta != "" {
			ui.Text(meta).Style(
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		}

		// Capability pills
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			if caps.Vision {
				ui.Badge(i18n.T("settings.ai.providers.capVision")).Style(kubaiBadgeStyle(rc.sc, ""))
			}
			if caps.Tools {
				ui.Badge(i18n.T("settings.ai.providers.capTools")).Style(kubaiBadgeStyle(rc.sc, ""))
			}
			if caps.Reasoning {
				ui.Badge(i18n.T("settings.ai.providers.capReasoning")).Style(kubaiBadgeStyle(rc.sc, ""))
			}
			if caps.ContextWindow > 0 {
				ui.Badge(formatContextWindow(caps.ContextWindow)).Style(kubaiBadgeStyle(rc.sc, ""))
			}
		})

		// Action row
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			ui.Button(i18n.T("settings.ai.providers.testBtn")).
				Label(i18n.T("settings.ai.providers.testBtn")+" "+cfg.Name).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				Disabled(busy).
				OnClick(func() {
					as.setProviderBusy(cfg.ID, true)
					as.runAsync(func(post func(func())) {
						svc := as.svc()
						var err error
						if svc == nil {
							err = errors.New("agent service unavailable")
						} else {
							err = svc.TestProvider(context.Background(), cfg, "")
						}
						post(func() {
							as.setProviderBusy(cfg.ID, false)
							if err != nil {
								as.setProviderFeedback(cfg.ID, err.Error(), true)
								return
							}
							as.setProviderFeedback(cfg.ID, i18n.T("settings.ai.providers.testOK"), false)
						})
					})
				})

			ui.Button(i18n.T("settings.ai.providers.fetchModels")).
				Label(i18n.T("settings.ai.providers.fetchModels")+" "+cfg.Name).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				Disabled(busy).
				OnClick(func() {
					as.setProviderBusy(cfg.ID, true)
					as.runAsync(func(post func(func())) {
						svc := as.svc()
						var fetched []acpcli.ModelInfo
						var err error
						if svc == nil {
							err = errors.New("agent service unavailable")
						} else {
							fetched, err = svc.FetchModels(context.Background(), cfg.ID)
						}
						post(func() {
							as.setProviderBusy(cfg.ID, false)
							if err != nil {
								as.setProviderFeedback(cfg.ID, err.Error(), true)
								return
							}
							mMap := maps.Clone(as.providerModels.Peek())
							if mMap == nil {
								mMap = make(map[string][]acpcli.ModelInfo)
							}
							mMap[cfg.ID] = fetched
							as.providerModels.Set(mMap)
							as.setProviderFeedback(cfg.ID, i18n.Tf("settings.ai.providers.modelsLoaded", map[string]any{"count": len(fetched)}), false)
						})
					})
				})

			ui.Button(i18n.T("common.edit")).
				Label(i18n.T("common.edit")+" "+cfg.Name).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				OnClick(func() {
					as.OpenEditProviderForm(cfg)
				})

			ui.Button(i18n.T("common.delete")).
				Label(i18n.T("common.delete")+" "+cfg.Name).
				Style(kubaiDangerBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				OnClick(func() {
					_ = as.DeleteProvider(context.Background(), cfg.ID)
				})
		})

		// Clickable model chips when FetchModels returned results
		if len(models) > 0 {
			limit := min(len(models), 24)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				for _, m := range models[:limit] {
					modelID := m.ID
					selected := modelID == cfg.ModelID
					ui.Button(modelID).
						Style(
							kubaiSecondaryBtnStyle(rc.sc),
							s.Height(22),
							s.MinHeight(22),
							s.Padding(0, 8),
							s.Radius(999),
							s.FontSize(11),
							s.Dynamic(func() s.Attr {
								if selected {
									sc := rc.sc()
									return s.Of(s.Background(sc.brand.Alpha(0.16)), s.BorderColor(sc.brand), s.TextColor(sc.brand))
								}
								return s.Attr{}
							}),
						).
						OnClick(func() {
							_ = as.SetProviderModel(context.Background(), cfg, modelID)
						})
				}
			})
		}

		if fb.msg != "" {
			ui.Text(fb.msg).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if fb.isErr {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		}
	})
}

func formatContextWindow(tokens int) string {
	if tokens >= 1_000_000 {
		if tokens%1_000_000 == 0 {
			return fmt.Sprintf("%dM ctx", tokens/1_000_000)
		}
		return fmt.Sprintf("%.1fM ctx", float64(tokens)/1_000_000)
	}
	if tokens >= 1000 {
		return fmt.Sprintf("%dk ctx", tokens/1000)
	}
	return fmt.Sprintf("%d ctx", tokens)
}

func (w *SettingsWindow) renderMCPClientConfigButton(rc *renderCtx) {
	copyLabel := i18n.T("settings.ai.mcp.copyClientConfig")
	label := ui.NewSignal(copyLabel)
	ui.Button(label).
		Label(copyLabel).
		Style(kubaiSecondaryBtnStyle(rc.sc)).
		OnClick(func() {
			var url, authorization string
			if w.deps.MCPHTTPConnection != nil {
				url, authorization = w.deps.MCPHTTPConnection()
			}
			if url == "" {
				label.Set(i18n.T("settings.ai.mcp.localServerUnavailable"))
				return
			}
			raw, _ := json.MarshalIndent(map[string]any{
				"mcpServers": map[string]any{
					"beeplayer": map[string]any{
						"type":    "http",
						"url":     url,
						"headers": map[string]string{"Authorization": authorization},
					},
				},
			}, "", "  ")
			w.mu.Lock()
			uiCtx := w.uiCtx
			w.mu.Unlock()
			if uiCtx != nil {
				uiCtx.WriteClipboard(string(raw))
			} else if mygo.App.IsReady() {
				mygo.Clipboard.WriteText(string(raw))
			} else {
				return
			}
			label.Set(i18n.T("settings.ai.mcp.clientConfigCopied"))
		})
}

func (w *SettingsWindow) renderAISectionMCP(rc *renderCtx, as *AIPageState) {
	ui.Dynamic(func() {
		if !as.agentReady.Get() {
			renderAIServicePlaceholder(rc)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.PrimaryButton(func() string {
						if as.mcpFormOpen.Get() {
							return i18n.T("common.close")
						}
						return i18n.T("settings.ai.mcp.addBtn")
					}).
						Label(i18n.T("settings.ai.mcp.addBtn")).
						Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							if as.mcpFormOpen.Peek() {
								as.mcpFormOpen.Set(false)
								return
							}
							as.OpenNewMCPForm()
						})

					ui.Button(i18n.T("settings.ai.mcp.importBtn")).
						Label(i18n.T("settings.ai.mcp.importBtn")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							as.mcpImportErr.Set("")
							as.mcpImportOpen.Set(!as.mcpImportOpen.Peek())
						})

					ui.Button(i18n.T("settings.ai.mcp.exportBtn")).
						Label(i18n.T("settings.ai.mcp.exportBtn")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							_, _ = as.ExportMCPJSON(context.Background())
						})
				})
			})

			ui.Show(as.mcpFormOpen.Get, func() {
				w.renderMCPForm(rc, as)
			})

			ui.Show(as.mcpImportOpen.Get, func() {
				w.renderMCPImportPanel(rc, as)
			})

			ui.Dynamic(func() {
				srvs := as.mcpServers.Get()
				if len(srvs) == 0 {
					emptystate.Render(emptystate.Config{
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("settings.ai.mcp.emptyHint"),
						Colors:       settingsEmptyStatePalette(rc.sc),
						Compact:      true,
					})
					return
				}

				snapMap := as.mcpSnapshots.Get()
				busyMap := as.mcpBusy.Get()
				fbMap := as.mcpFeedback.Get()

				ui.Column().Style(
					s.Width(s.Fill),
					s.Radius(10),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					for i, item := range srvs {
						if i > 0 {
							ui.Divider().Style(s.Dynamic(func() s.Attr { return s.Background(rc.sc().hairline) }))
						}
						srv := item
						w.renderMCPRow(rc, as, srv, snapMap[srv.ID], busyMap[srv.ID], fbMap[srv.ID])
					}
				})
			})
		})
	})
}

func (w *SettingsWindow) renderMCPForm(rc *renderCtx, as *AIPageState) {
	transports := []string{"stdio", "sse", "http"}
	transportLabels := map[string]string{
		"stdio": "Stdio",
		"sse":   "SSE",
		"http":  "HTTP",
	}
	approvals := []string{string(mcp.Ask), string(mcp.Auto), string(mcp.Deny)}
	approvalLabels := map[string]string{
		string(mcp.Ask):  i18n.T("settings.ai.mcp.approvalAsk"),
		string(mcp.Auto): i18n.T("settings.ai.mcp.approvalAuto"),
		string(mcp.Deny): i18n.T("settings.ai.mcp.approvalDeny"),
	}

	ui.Column().
		Label("MCP Server Form").
		Style(
			s.Width(s.Fill),
			s.Padding(14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
		ui.Text(func() string {
			if as.mcpEditID.Get() != "" {
				return i18n.T("settings.ai.mcp.editFormTitle")
			}
			return i18n.T("settings.ai.mcp.addFormTitle")
		}).Style(
			s.FontSize(13),
			s.FontWeight(s.Semibold),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)

		renderFormInputRow(rc, i18n.T("settings.ai.mcp.nameLabel"), "filesystem / notion", as.mcpName, false)

		if rc.isCompact() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(i18n.T("settings.ai.mcp.transportLabel")).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				settingsSelectNamed(rc, as.mcpTransport, transports, func(v string) string {
					if lbl, ok := transportLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("settings.ai.mcp.transportLabel")).Style(s.Width(s.Fill), s.MinWidth(0))
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("settings.ai.mcp.transportLabel")).Style(
					s.Width(100),
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				settingsSelectNamed(rc, as.mcpTransport, transports, func(v string) string {
					if lbl, ok := transportLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("settings.ai.mcp.transportLabel")).Style(s.Grow(1))
			})
		}

		ui.Dynamic(func() {
			if as.mcpTransport.Get() == "stdio" {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					renderFormInputRow(rc, i18n.T("settings.ai.mcp.commandLabel"), "npx", as.mcpCommand, false)
					renderFormInputRow(rc, i18n.T("settings.ai.mcp.argsLabel"), "-y @modelcontextprotocol/server-filesystem /path", as.mcpArgs, false)
					renderFormTextAreaRow(rc, i18n.T("settings.ai.mcp.envLabel"), "KEY=VALUE", as.mcpEnv)
				})
			} else {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					renderFormInputRow(rc, i18n.T("settings.ai.mcp.urlLabel"), "https://mcp.example.com/mcp", as.mcpURL, false)
					renderFormTextAreaRow(rc, i18n.T("settings.ai.mcp.headersLabel"), "X-Custom-Header: value", as.mcpHeaders)
				})
			}
		})

		if rc.isCompact() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(i18n.T("settings.ai.mcp.approvalLabel")).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				settingsSelectNamed(rc, as.mcpApproval, approvals, func(v string) string {
					if lbl, ok := approvalLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("settings.ai.mcp.approvalLabel")).Style(s.Width(s.Fill), s.MinWidth(0))
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("settings.ai.mcp.approvalLabel")).Style(
					s.Width(100),
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
				settingsSelectNamed(rc, as.mcpApproval, approvals, func(v string) string {
					if lbl, ok := approvalLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("settings.ai.mcp.approvalLabel")).Style(s.Grow(1))
			})
		}

		ui.Show(func() bool { return as.mcpFormErr.Get() != "" }, func() {
			ui.Text(as.mcpFormErr).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
			)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(i18n.T("common.cancel")).
				Style(kubaiSecondaryBtnStyle(rc.sc)).
				OnClick(func() { as.mcpFormOpen.Set(false) })
			ui.PrimaryButton(i18n.T("settings.ai.mcp.saveBtn")).
				Label(i18n.T("settings.ai.mcp.saveBtn")).
				Style(kubaiPrimaryBtnStyle(rc.sc)).
				OnClick(func() { _ = as.SaveMCPForm(context.Background()) })
		})
	})
}

func (w *SettingsWindow) renderMCPImportPanel(rc *renderCtx, as *AIPageState) {
	ui.Column().
		Label("MCP Import Panel").
		Style(
			s.Width(s.Fill),
			s.Padding(14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(i18n.T("settings.ai.mcp.importPanelTitle")).Style(
				s.FontSize(13),
				s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
			)
			ui.Button(i18n.T("common.choose")).
				Label(i18n.T("settings.ai.mcp.importChooseFile")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				OnClick(func() {
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Parent: w.Window(),
							Title:  i18n.T("settings.ai.mcp.importBtn"),
						})
						if err == nil && len(paths) > 0 && paths[0] != "" {
							data, readErr := os.ReadFile(paths[0])
							w.postMain(func() {
								if readErr != nil {
									as.mcpImportErr.Set(readErr.Error())
									return
								}
								as.mcpImportJSON.Set(string(data))
								as.mcpImportErr.Set("")
							})
						}
					}()
				})
		})

		ui.TextArea(as.mcpImportJSON).
			Placeholder(`{"mcpServers": {"example": {"command": "npx", "args": ["-y", "..."]}}}`).
			Lines(5, 10).
			Label(i18n.T("settings.ai.mcp.importPanelTitle")).
			Style(s.Width(s.Fill), kubaiTextAreaStyle(rc.sc))

		ui.Show(func() bool { return as.mcpImportErr.Get() != "" }, func() {
			ui.Text(as.mcpImportErr).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
			)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(i18n.T("common.cancel")).
				Style(kubaiSecondaryBtnStyle(rc.sc)).
				OnClick(func() { as.mcpImportOpen.Set(false) })
			ui.PrimaryButton(i18n.T("settings.ai.mcp.importConfirm")).
				Label(i18n.T("settings.ai.mcp.importConfirm")).
				Style(kubaiPrimaryBtnStyle(rc.sc)).
				OnClick(func() {
					_ = as.ImportMCPJSON(context.Background(), []byte(as.mcpImportJSON.Peek()))
				})
		})
	})
}

func (w *SettingsWindow) renderMCPRow(
	rc *renderCtx,
	as *AIPageState,
	srv harness.MCPServerConfig,
	snap mcp.ServerSnapshot,
	busy bool,
	fb aiFeedback,
) {
	statusLabel := i18n.T("settings.ai.mcp.statusDisconnected")
	statusTone := ""
	switch {
	case snap.Connected:
		statusLabel = i18n.Tf("settings.ai.mcp.statusConnected", map[string]any{"tools": len(snap.Tools)})
		statusTone = "positive"
	case fb.isErr && fb.msg != "":
		statusLabel = i18n.T("settings.ai.mcp.statusError")
		statusTone = "danger"
	}

	transportLabel := strings.ToUpper(srv.Transport)
	if srv.Transport == "stdio" || srv.Transport == "" {
		transportLabel = "Stdio"
	}
	approvalLabel := i18n.T("settings.ai.mcp.approvalAsk")
	switch mcp.ApprovalMode(srv.ApprovalMode) {
	case mcp.Auto:
		approvalLabel = i18n.T("settings.ai.mcp.approvalAuto")
	case mcp.Deny:
		approvalLabel = i18n.T("settings.ai.mcp.approvalDeny")
	}

	endpointSummary := ""
	if srv.Config != nil {
		if cmd, _ := srv.Config["command"].(string); cmd != "" {
			endpointSummary = cmd
			if args, ok := srv.Config["args"].([]any); ok && len(args) > 0 {
				var parts []string
				for _, a := range args {
					parts = append(parts, fmt.Sprint(a))
				}
				endpointSummary += " " + strings.Join(parts, " ")
			}
		} else if u, _ := srv.Config["url"].(string); u != "" {
			endpointSummary = u
		}
	}

	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(srv.Name).Style(
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				ui.Badge(statusLabel).Style(kubaiBadgeStyle(rc.sc, statusTone))
				ui.Badge(transportLabel).Style(kubaiBadgeStyle(rc.sc, ""))
				ui.Badge(approvalLabel).Style(kubaiBadgeStyle(rc.sc, "brand"))
			})

			enSig := ui.NewSignal(srv.Enabled)
			settingsSwitch(rc, enSig, "").
				Label(i18n.Tf("settings.ai.mcp.enableLabel", map[string]any{"name": srv.Name})).
				OnChange(func() {
					_ = as.ToggleMCP(context.Background(), srv, enSig.Peek())
				})
		})

		if endpointSummary != "" {
			ui.Text(endpointSummary).Style(
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
		}

		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			if snap.Connected {
				ui.Button(i18n.T("settings.ai.mcp.reconnectBtn")).
					Label(i18n.T("settings.ai.mcp.reconnectBtn")+" "+srv.Name).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
					Disabled(busy).
					OnClick(func() {
						as.setMCPBusy(srv.ID, true)
						as.runAsync(func(post func(func())) {
							svc := as.svc()
							var err error
							if svc == nil {
								err = errors.New("agent service unavailable")
							} else {
								err = svc.ReconnectMCP(context.Background(), srv.ID)
							}
							post(func() {
								as.setMCPBusy(srv.ID, false)
								if err != nil {
									as.setMCPFeedback(srv.ID, err.Error(), true)
								} else {
									as.setMCPFeedback(srv.ID, "", false)
								}
								as.Refresh()
							})
						})
					})

				ui.Button(i18n.T("settings.ai.mcp.disconnectBtn")).
					Label(i18n.T("settings.ai.mcp.disconnectBtn")+" "+srv.Name).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
					Disabled(busy).
					OnClick(func() {
						_ = as.DisconnectMCP(srv.ID)
					})
			} else {
				ui.Button(i18n.T("settings.ai.mcp.connectBtn")).
					Label(i18n.T("settings.ai.mcp.connectBtn")+" "+srv.Name).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
					Disabled(busy || !srv.Enabled).
					OnClick(func() {
						as.setMCPBusy(srv.ID, true)
						as.runAsync(func(post func(func())) {
							svc := as.svc()
							var err error
							if svc == nil {
								err = errors.New("agent service unavailable")
							} else {
								err = svc.ConnectMCP(context.Background(), srv.ID)
							}
							post(func() {
								as.setMCPBusy(srv.ID, false)
								if err != nil {
									as.setMCPFeedback(srv.ID, err.Error(), true)
								} else {
									as.setMCPFeedback(srv.ID, "", false)
								}
								as.Refresh()
							})
						})
					})
			}

			ui.Button(i18n.T("common.edit")).
				Label(i18n.T("common.edit")+" "+srv.Name).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				OnClick(func() { as.OpenEditMCPForm(srv) })

			ui.Button(i18n.T("common.delete")).
				Label(i18n.T("common.delete")+" "+srv.Name).
				Style(kubaiDangerBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				OnClick(func() { _ = as.DeleteMCP(context.Background(), srv.ID) })
		})

		if fb.msg != "" {
			ui.Text(fb.msg).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if fb.isErr {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		}
	})
}

func (w *SettingsWindow) renderAISectionSkills(rc *renderCtx, as *AIPageState) {
	ui.Dynamic(func() {
		if !as.agentReady.Get() {
			renderAIServicePlaceholder(rc)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.PrimaryButton(i18n.T("settings.ai.skills.newBtn")).
						Label(i18n.T("settings.ai.skills.newBtn")).
						Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() { as.OpenNewSkillEditor() })

					ui.Button(i18n.T("settings.ai.skills.importBtn")).
						Label(i18n.T("settings.ai.skills.importBtn")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							as.skillImportErr.Set("")
							as.skillImportOpen.Set(!as.skillImportOpen.Peek())
						})
				})
			})

			ui.Show(as.skillImportOpen.Get, func() {
				w.renderSkillImportPanel(rc, as)
			})

			ui.Show(as.skillEditorOpen.Get, func() {
				w.renderSkillEditorPanel(rc, as)
			})

			ui.Dynamic(func() {
				list := as.skillsList.Get()
				if len(list) == 0 {
					emptystate.Render(emptystate.Config{
						Illustration: emptystate.PluginsIllustration(),
						Title:        i18n.T("settings.ai.skills.emptyHint"),
						Colors:       settingsEmptyStatePalette(rc.sc),
						Compact:      true,
					})
					return
				}

				prefs := as.skillPrefs.Get()
				ui.Column().Style(
					s.Width(s.Fill),
					s.Radius(10),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					for i, item := range list {
						if i > 0 {
							ui.Divider().Style(s.Dynamic(func() s.Attr { return s.Background(rc.sc().hairline) }))
						}
						sk := item
						pref, hasPref := prefs[sk.Name]
						if !hasPref {
							pref = harness.SkillPref{
								SkillName:     sk.Name,
								Enabled:       true,
								ShowInSidebar: slices.Contains(agent.DefaultSidebarSkillNames(), sk.Name),
							}
						}
						w.renderSkillRow(rc, as, sk, pref)
					}
				})
			})
		})
	})
}

func (w *SettingsWindow) renderSkillImportPanel(rc *renderCtx, as *AIPageState) {
	ui.Column().
		Label("Skill Import Panel").
		Style(
			s.Width(s.Fill),
			s.Padding(14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
		ui.Text(i18n.T("settings.ai.skills.importPanelTitle")).Style(
			s.FontSize(13),
			s.FontWeight(s.Semibold),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.TextInput(as.skillImportPath).
				Placeholder("/path/to/SKILL.md").
				Label(i18n.T("settings.ai.skills.importPathLabel")).
				Style(s.Grow(1), kubaiInputStyle(rc.sc))

			ui.Button(i18n.T("common.choose")).
				Label(i18n.T("settings.ai.skills.importChooseFile")).
				Style(kubaiSecondaryBtnStyle(rc.sc)).
				OnClick(func() {
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Parent: w.Window(),
							Title:  i18n.T("settings.ai.skills.importBtn"),
						})
						if err == nil && len(paths) > 0 && paths[0] != "" {
							w.postMain(func() { as.skillImportPath.Set(paths[0]) })
						}
					}()
				})
		})

		ui.Show(func() bool { return as.skillImportErr.Get() != "" }, func() {
			ui.Text(as.skillImportErr).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
			)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(i18n.T("common.cancel")).
				Style(kubaiSecondaryBtnStyle(rc.sc)).
				OnClick(func() { as.skillImportOpen.Set(false) })
			ui.PrimaryButton(i18n.T("settings.ai.skills.importConfirm")).
				Label(i18n.T("settings.ai.skills.importConfirm")).
				Style(kubaiPrimaryBtnStyle(rc.sc)).
				OnClick(func() {
					_, _ = as.ImportSkillPath(context.Background(), as.skillImportPath.Peek())
				})
		})
	})
}

func (w *SettingsWindow) renderSkillEditorPanel(rc *renderCtx, as *AIPageState) {
	ui.Column().
		Label("Skill Markdown Editor").
		Style(
			s.Width(s.Fill),
			s.Padding(14),
			s.Radius(10),
			s.BorderWidth(1),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
		ui.Text(func() string {
			if as.skillEditorIsNew.Get() {
				return i18n.T("settings.ai.skills.newEditorTitle")
			}
			return i18n.Tf("settings.ai.skills.editEditorTitle", map[string]any{"name": as.skillEditorName.Get()})
		}).Style(
			s.FontSize(13),
			s.FontWeight(s.Semibold),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
		)

		ui.Show(as.skillEditorIsNew.Get, func() {
			renderFormInputRow(rc, i18n.T("settings.ai.skills.nameLabel"), "my-skill", as.skillEditorName, false)
		})

		ui.TextArea(as.skillEditorContent).
			Lines(6, 14).
			Label(i18n.T("settings.ai.skills.markdownLabel")).
			Style(s.Width(s.Fill), kubaiTextAreaStyle(rc.sc))

		ui.Show(func() bool { return as.skillEditorErr.Get() != "" }, func() {
			ui.Text(as.skillEditorErr).Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
			)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(i18n.T("common.cancel")).
				Style(kubaiSecondaryBtnStyle(rc.sc)).
				OnClick(func() { as.skillEditorOpen.Set(false) })
			ui.PrimaryButton(i18n.T("settings.ai.skills.saveBtn")).
				Label(i18n.T("settings.ai.skills.saveBtn")).
				Style(kubaiPrimaryBtnStyle(rc.sc)).
				OnClick(func() { _ = as.SaveSkillEditor(context.Background()) })
		})
	})
}

func (w *SettingsWindow) renderSkillRow(rc *renderCtx, as *AIPageState, sk skills.Skill, pref harness.SkillPref) {
	sourceLabel := i18n.T("settings.ai.skills.sourceBuiltin")
	sourceTone := ""
	switch sk.Source {
	case skills.Personal:
		sourceLabel = i18n.T("settings.ai.skills.sourcePersonal")
		sourceTone = "brand"
	case skills.Shared:
		sourceLabel = i18n.T("settings.ai.skills.sourceShared")
		sourceTone = "positive"
	}

	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(sk.Name).Style(
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
				ui.Badge(sourceLabel).Style(kubaiBadgeStyle(rc.sc, sourceTone))
				if sk.Error != "" {
					ui.Badge(i18n.T("settings.ai.skills.errorBadge")).Style(kubaiBadgeStyle(rc.sc, "danger"))
				}
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(12), s.NoShrink(true)).Children(func() {
				pinSig := ui.NewSignal(pref.ShowInSidebar)
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(i18n.T("settings.ai.skills.pinSidebar")).Style(
						s.FontSize(11.5),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
					settingsSwitch(rc, pinSig, "").
						Label(i18n.Tf("settings.ai.skills.pinLabel", map[string]any{"name": sk.Name})).
						OnChange(func() {
							_ = as.SetSkillPinned(context.Background(), sk.Name, pinSig.Peek())
						})
				})

				enSig := ui.NewSignal(pref.Enabled)
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(i18n.T("settings.ai.skills.enabledLabel")).Style(
						s.FontSize(11.5),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
					settingsSwitch(rc, enSig, "").
						Label(i18n.Tf("settings.ai.skills.enableLabel", map[string]any{"name": sk.Name})).
						OnChange(func() {
							_ = as.SetSkillEnabled(context.Background(), sk.Name, enSig.Peek())
						})
				})
			})
		})

		if sk.Description != "" {
			ui.Text(sk.Description).Style(
				s.FontSize(11.5),
				s.LineHeight(1.4),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		}
		if sk.Error != "" {
			ui.Text(sk.Error).Style(
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
			)
		}

		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			ui.Button(i18n.T("common.edit")).
				Label(i18n.T("common.edit")+" "+sk.Name).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
				OnClick(func() { as.OpenEditSkillEditor(sk) })

			if sk.Source == skills.Personal {
				if isBuiltinSkill(sk.Name) {
					ui.Button(i18n.T("settings.ai.skills.resetBtn")).
						Label(i18n.T("settings.ai.skills.resetBtn")+" "+sk.Name).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
						OnClick(func() { _ = as.ResetSkill(context.Background(), sk.Name) })
				} else {
					ui.Button(i18n.T("common.delete")).
						Label(i18n.T("common.delete")+" "+sk.Name).
						Style(kubaiDangerBtnStyle(rc.sc), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.FontSize(11.5)).
						OnClick(func() { _ = as.DeleteSkill(context.Background(), sk.Name) })
				}
			}
		})
	})
}

func kubaiTextAreaStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Padding(8, 10),
		s.Radius(8),
		s.BorderWidth(1),
		s.FontSize(12),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.wellBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.wellHoverBg), s.BorderColor(sc.wellHoverBorder)),
				s.Focused(s.Background(sc.wellFocusBg), s.BorderColor(sc.ring)),
			)
		}),
	)
}

func renderFormInputRow(rc *renderCtx, label, placeholder string, sig *ui.Signal[string], password bool) {
	row, text, field := s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)), s.Width(100), s.Grow(1)
	if rc.isCompact() {
		row, text, field = s.Of(s.Direction(s.Vertical), s.Gap(4)), s.Width(s.Fill), s.Of(s.Width(s.Fill), s.MinWidth(0))
	}
	ui.Box().Style(s.Width(s.Fill), row).Children(func() {
		ui.Text(label).Style(
			text,
			s.FontSize(12),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
		)
		inp := ui.TextInput(sig).Placeholder(placeholder).Password(password)
		inp.Label(label).Style(field, kubaiInputStyle(rc.sc))
		if rc.embedded && rc.tvControl.RegisterInput != nil {
			tk := studio.BigScreenLayoutTokens(0)
			inp.Style(s.Height(tk.Chrome.TabPillHeight), s.MinHeight(tk.Chrome.TabPillHeight),
				s.FontSize(tk.Type.Body), s.Dynamic(rc.bigScreenPillFocusAttr))
			rc.tvControl.RegisterInput("setting:ai:field:"+label, inp, sig, password)
		} else if isMobileSettings() {
			inp.Style(s.Height(44), s.MinHeight(44))
		}
	})
}

func renderFormTextAreaRow(rc *renderCtx, label, placeholder string, sig *ui.Signal[string]) {
	if rc.isCompact() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(label).Style(
				s.FontSize(12),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
			ui.TextArea(sig).
				Placeholder(placeholder).
				Lines(3, 6).
				Label(label).
				Style(s.Width(s.Fill), s.MinWidth(0), kubaiTextAreaStyle(rc.sc))
		})
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
		ui.Text(label).Style(
			s.Width(100),
			s.Padding(6, 0, 0, 0),
			s.FontSize(12),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
		)
		ui.TextArea(sig).
			Placeholder(placeholder).
			Lines(3, 6).
			Label(label).
			Style(s.Grow(1), kubaiTextAreaStyle(rc.sc))
	})
}

func renderLabeledSwitch(rc *renderCtx, label string, sig *ui.Signal[bool], onChange func()) {
	ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Text(label).Style(
			s.FontSize(12),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
		)
		sw := settingsSwitch(rc, sig, "").Label(label)
		rc.registerTV("ai:switch:"+label, sw, func() {
			sig.Set(!sig.Peek())
			if onChange != nil {
				onChange()
			}
		})
		if onChange != nil {
			sw.OnChange(onChange)
		}
	})
}

// Adapted from Alma desktop-native/internal/app/settings_skills.go (skExtraction).
func (as *AIPageState) renderSkillExtraction(rc *renderCtx) {
	save := func() {
		if svc := as.svc(); svc != nil {
			if err := svc.SetSkillExtraction(harness.SkillExtraction{Enabled: as.extractSkills.Peek(), MinToolCalls: int(as.extractMin.Peek()), AutoSave: as.autoSaveSkill.Peek()}); err != nil {
				as.Refresh()
				as.setSkillNotice(err.Error(), true)
			}
		}
	}
	row := func(key string, sig *ui.Signal[bool]) {
		label := i18n.T("settings.ai.skills." + key)
		renderRowShell(rc, "", label, "", "", func() {
			settingsSwitch(rc, sig, "").Label("AI · " + label).Disabled(func() bool { return !as.agentReady.Get() }).OnChange(save)
		})
	}
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		row("extract", as.extractSkills)
		ui.Show(as.extractSkills.Get, func() {
			label := i18n.T("settings.ai.skills.minCalls")
			renderRowShell(rc, "", label, i18n.T("settings.ai.skills.minCallsHint"), "", func() {
				ui.Badge(func() string { return strconv.Itoa(int(as.extractMin.Get())) }).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(34), s.NoShrink(true))
				sl := settingsSlider(rc, "ai.skillExtraction.minToolCalls", as.extractMin, 3, 15, 1).Label("AI · " + label).Disabled(func() bool { return !as.agentReady.Get() })
				if rc.isCompact() {
					sl.Style(s.Grow(1), s.MinWidth(0))
				} else {
					sl.Style(s.Width(156))
				}
				ui.Watch(as.extractMin.Get, func(v, old float64) {
					if v != old {
						save()
					}
				})
			})
			row("autoSave", as.autoSaveSkill)
		})
	})
}
