package sidebar

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const (
	agentOverviewTabKey = "agent:overview"

	// Status dot colors (6px indicators on Agent tabs).
	agentStatusColorRunning = "#F59E0B" // amber
	agentStatusColorUnread  = "#10B981" // emerald
	agentStatusColorError   = "#EF4444" // red
)

func agentSkillTabKey(name string) string {
	return "agent:skill:" + strings.TrimSpace(name)
}

func agentChatTabKey(threadID string) string {
	return "agent:chat:" + strings.TrimSpace(threadID)
}

func skillDisplayLabel(name string) string {
	switch name {
	case "overview":
		return agentT("sidebar.agent.overview", "Overview")
	case "generate-faq":
		return agentT("sidebar.agent.skill.generateFaq", "FAQ")
	case "create-mindmap":
		return agentT("sidebar.agent.skill.createMindmap", "Mind Map")
	case "bullet-points":
		return agentT("sidebar.agent.skill.bulletPoints", "Bullet Points")
	case "extract-statistics":
		return agentT("sidebar.agent.skill.extractStatistics", "Statistics")
	case "improve-grammar":
		return agentT("sidebar.agent.skill.improveGrammar", "Grammar")
	case "paraphrase-content":
		return agentT("sidebar.agent.skill.paraphraseContent", "Paraphrase")
	case "translate":
		return agentT("sidebar.agent.skill.translate", "Translate")
	case "article-rewrite":
		return agentT("sidebar.agent.skill.articleRewrite", "Article")
	default:
		parts := strings.Split(strings.ReplaceAll(name, "_", "-"), "-")
		for i, p := range parts {
			if len(p) > 0 {
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
		return strings.Join(parts, " ")
	}
}

func skillIconName(name string) string {
	switch name {
	case "overview":
		return "sparkles"
	case "translate":
		return "languages"
	case "create-mindmap":
		return "branch"
	case "generate-faq":
		return "bookmark"
	case "article-rewrite":
		return "chapters"
	default:
		return "puzzle"
	}
}

type agentSkillTabInfo struct {
	Name        string
	Label       string
	Description string
	Icon        string
}

type agentChatTabInfo struct {
	ID    string
	Title string
}

type agentTabStatus struct {
	running         bool
	pendingApproval bool
	hasError        bool
	completedAt     time.Time
	viewedAt        time.Time
}

type agentPlaybackTime struct {
	active      bool
	currentSec  float64
	durationSec float64
}

type agentShellState struct {
	ctrl *Controller

	mu             sync.RWMutex
	ensureMu       sync.Mutex
	closed         bool
	warmUpStarted  atomic.Bool
	providersDirty atomic.Bool
	ensureFn       func() (*agent.Service, error)
	svc           *agent.Service
	unsubEvents   func()
	unbindMedia   func()
	boundURL      string

	// Core reactive state.
	configured     *ui.Signal[bool]
	initErr        *ui.Signal[string]
	mediaKey       *ui.Signal[string]
	activeTabKey   *ui.Signal[string]
	activeThreadID *ui.Signal[string]

	// Structural revision signals (never bumped on streaming token deltas).
	tabsRev      *ui.Signal[uint64]
	statusRev    *ui.Signal[uint64]
	historyRev   *ui.Signal[uint64]
	providersRev *ui.Signal[uint64]
	branchRev    *ui.Signal[uint64]

	// Active streaming message signals (updated in place on ThreadPatch).
	streamMsgID   *ui.Signal[string]
	streamMsg     *ui.Signal[harness.Message]
	streamRun     *ui.Signal[*harness.Run]
	streamArts    *ui.Signal[[]agent.ArtifactRef]
	streamActive  *ui.Signal[bool]
	contextStatus *ui.Signal[*harness.ContextStatus]

	// In-memory data caches (guarded by mu).
	threads          map[string]*harness.Thread
	latestRuns       map[string]*harness.Run
	artifacts        map[string][]agent.ArtifactRef
	tabStatuses      map[string]*agentTabStatus
	threadToTab      map[string]string
	pinnedSkills     []agentSkillTabInfo
	enabledSkills    []agentSkillTabInfo
	allSkills        []skills.Skill
	extraOpenSkills  []string
	openChats        []agentChatTabInfo
	allThreads       []harness.ThreadSummary
	providers        []harness.ProviderConfig
	providerModels   map[string][]acpcli.ModelInfo
	probingProviders map[string]bool
	probedProviders  map[string]bool
	autoSyncedOnce   bool
	discoveredCLIs   []acpcli.CLI
	replyUIStates    map[string]*AgentReplyUIState
	revealedSigs     map[string]*ui.Signal[bool]

	// Model & reasoning selection.
	selectedModelRef *ui.Signal[string]
	selectedThinking *ui.Signal[harness.ThinkingLevel]
	scanningCLIs     *ui.Signal[bool]

	// Composer & overlays.
	draft            *ui.Signal[string]
	attachments      *ui.Signal[[]harness.ImageAttachment]
	mentionOpen      *ui.Signal[bool]
	mentionQuery     *ui.Signal[string]
	mentionStartRune *ui.Signal[int]
	mentionIdx       *ui.Signal[int]
	modelMenuOpen    *ui.Signal[bool]
	modelSearch      *ui.Signal[string]
	skillMenuOpen    *ui.Signal[bool]
	historyOpen      *ui.Signal[bool]
	shareDialogOpen  *ui.Signal[bool]
	shareDialogMsg   *ui.Signal[harness.Message]
	replyMoreMsgID   *ui.Signal[string]
	editingMsgID     *ui.Signal[string]
	editingThreadID  string
	editingParentID  string
	editingImageIDs  []string
	composerFocusReq *ui.Signal[uint64]
	overviewRawMode  *ui.Signal[bool]
	composerError    *ui.Signal[string]

	// Optional injectable hooks for deterministic headless testing.
	pickImagesFn     func() ([]string, error)
	saveFileFn       func(suggestedName string, data []byte) (string, error)
	copyImageFn      func(pngBytes []byte) error
	playbackOverride *ui.Signal[agentPlaybackTime]
}

func newAgentShellState(ctrl *Controller) *agentShellState {
	initURL := ""
	if ctrl != nil {
		initURL = ctrl.snap.Peek().CurrentURL
	}
	return &agentShellState{
		ctrl:             ctrl,
		configured:       ui.NewSignal(false),
		initErr:          ui.NewSignal(""),
		mediaKey:         ui.NewSignal(agent.MediaKeyForURL(initURL)),
		activeTabKey:     ui.NewSignal(agentOverviewTabKey),
		activeThreadID:   ui.NewSignal(""),
		tabsRev:          ui.NewSignal[uint64](0),
		statusRev:        ui.NewSignal[uint64](0),
		historyRev:       ui.NewSignal[uint64](0),
		providersRev:     ui.NewSignal[uint64](0),
		branchRev:        ui.NewSignal[uint64](0),
		streamMsgID:      ui.NewSignal(""),
		streamMsg:        ui.NewSignalFunc(harness.Message{}, nil),
		streamRun:        ui.NewSignalFunc[*harness.Run](nil, nil),
		streamArts:       ui.NewSignalFunc[[]agent.ArtifactRef](nil, nil),
		streamActive:     ui.NewSignal(false),
		contextStatus:    ui.NewSignalFunc[*harness.ContextStatus](nil, nil),
		threads:          make(map[string]*harness.Thread),
		latestRuns:       make(map[string]*harness.Run),
		artifacts:        make(map[string][]agent.ArtifactRef),
		tabStatuses:      make(map[string]*agentTabStatus),
		threadToTab:      make(map[string]string),
		providerModels:   make(map[string][]acpcli.ModelInfo),
		probingProviders: make(map[string]bool),
		probedProviders:  make(map[string]bool),
		replyUIStates:    make(map[string]*AgentReplyUIState),
		revealedSigs:     make(map[string]*ui.Signal[bool]),
		selectedModelRef: ui.NewSignal(""),
		selectedThinking: ui.NewSignal(harness.ThinkingLevel("")),
		scanningCLIs:     ui.NewSignal(false),
		draft:            ui.NewSignal(""),
		attachments:      ui.NewSignalFunc[[]harness.ImageAttachment](nil, nil),
		mentionOpen:      ui.NewSignal(false),
		mentionQuery:     ui.NewSignal(""),
		mentionStartRune: ui.NewSignal(-1),
		mentionIdx:       ui.NewSignal(0),
		modelMenuOpen:    ui.NewSignal(false),
		modelSearch:      ui.NewSignal(""),
		skillMenuOpen:    ui.NewSignal(false),
		historyOpen:      ui.NewSignal(false),
		shareDialogOpen:  ui.NewSignal(false),
		shareDialogMsg:   ui.NewSignalFunc(harness.Message{}, nil),
		replyMoreMsgID:   ui.NewSignal(""),
		editingMsgID:     ui.NewSignal(""),
		composerFocusReq: ui.NewSignal[uint64](0),
		overviewRawMode:  ui.NewSignal(false),
		composerError:    ui.NewSignal(""),
		playbackOverride: ui.NewSignal(agentPlaybackTime{}),
	}
}

func (a *agentShellState) setProvider(ensure func() (*agent.Service, error)) {
	a.mu.Lock()
	a.ensureFn = ensure
	hasCfg := ensure != nil || a.svc != nil
	a.mu.Unlock()
	a.ctrl.dispatch(func() {
		a.configured.Set(hasCfg)
	})
}

func (a *agentShellState) setService(svc *agent.Service) {
	a.mu.Lock()
	if a.svc == svc && svc != nil {
		a.mu.Unlock()
		return
	}
	oldUnsub := a.unsubEvents
	oldUnbind := a.unbindMedia
	a.unsubEvents = nil
	a.unbindMedia = nil
	a.svc = svc
	a.autoSyncedOnce = false
	clear(a.probingProviders)
	clear(a.probedProviders)
	clear(a.providerModels)
	hasCfg := svc != nil || a.ensureFn != nil
	a.mu.Unlock()

	if oldUnsub != nil {
		oldUnsub()
	}
	if oldUnbind != nil {
		oldUnbind()
	}
	if svc != nil {
		a.attachService(svc)
	}
	a.ctrl.dispatch(func() {
		a.configured.Set(hasCfg)
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (a *agentShellState) warmUpInBackground() {
	if a == nil || !a.configured.Peek() || a.service() != nil {
		return
	}
	if !a.warmUpStarted.CompareAndSwap(false, true) {
		return
	}
	go func() {
		_, _ = a.ensureService()
	}()
}

func (a *agentShellState) ensureService() (*agent.Service, error) {
	a.mu.RLock()
	if a.svc != nil {
		svc := a.svc
		a.mu.RUnlock()
		return svc, nil
	}
	if a.closed {
		a.mu.RUnlock()
		return nil, nil
	}
	a.mu.RUnlock()

	a.ensureMu.Lock()
	defer a.ensureMu.Unlock()

	a.mu.RLock()
	if a.svc != nil {
		svc := a.svc
		a.mu.RUnlock()
		return svc, nil
	}
	if a.closed {
		a.mu.RUnlock()
		return nil, nil
	}
	fn := a.ensureFn
	a.mu.RUnlock()

	if fn == nil {
		return nil, nil
	}
	svc, err := fn()
	if err != nil {
		a.ctrl.dispatch(func() {
			a.initErr.Set(err.Error())
		})
		return nil, err
	}
	if svc == nil {
		return nil, nil
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, nil
	}
	if a.svc != nil {
		existing := a.svc
		a.mu.Unlock()
		return existing, nil
	}
	a.svc = svc
	a.autoSyncedOnce = false
	clear(a.probingProviders)
	clear(a.probedProviders)
	clear(a.providerModels)
	a.mu.Unlock()

	a.attachService(svc)
	a.ctrl.dispatch(func() {
		a.initErr.Set("")
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
	return svc, nil
}

func (a *agentShellState) service() *agent.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.svc
}

func (a *agentShellState) attachService(svc *agent.Service) {
	if svc == nil {
		return
	}
	a.mu.RLock()
	closed := a.closed
	a.mu.RUnlock()
	if closed {
		return
	}
	unsub := svc.Subscribe(a.handleEvent)
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		unsub()
		return
	}
	oldUnsub := a.unsubEvents
	a.unsubEvents = unsub
	a.mu.Unlock()
	if oldUnsub != nil {
		oldUnsub()
	}

	url := ""
	if a.ctrl != nil {
		url = a.ctrl.snap.Peek().CurrentURL
	}
	a.bindMediaForURL(svc, url)
	a.refreshMetadataSync(svc)
	a.reloadMediaThreadsSync(svc, agent.MediaKeyForURL(url))
	if !a.hasEnabledProvider() {
		a.syncLocalCLIsAsync(false)
	}
}

func (a *agentShellState) close() {
	a.mu.Lock()
	a.closed = true
	unsub := a.unsubEvents
	unbind := a.unbindMedia
	a.unsubEvents = nil
	a.unbindMedia = nil
	a.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	if unbind != nil {
		unbind()
	}
}

func (a *agentShellState) bindMediaForURL(svc *agent.Service, mediaURL string) {
	if svc == nil {
		return
	}
	var unbind func()
	if a.ctrl != nil && a.ctrl.core != nil {
		mc := agent.NewPlayerMediaContext(a.ctrl.core, a.ctrl.currentFFmpeg())
		mc.SubtitleCodepage = a.ctrl.defaultSubtitleCodepage()
		mc.SubtitleLanguages = a.ctrl.preferredSubtitleLanguages()
		if a.ctrl.transcriptLoader != nil {
			mc.TranscriptLoader = func(ctx context.Context, u string, track model.Track, tracks []model.Track, codepage string, languages []string) ([]subtitle.Cue, error) {
				return a.ctrl.transcriptLoader.load(ctx, u, track, tracks, codepage, languages, false)
			}
		}
		unbind = svc.BindMedia(mc)
	}
	a.mu.Lock()
	oldUnbind := a.unbindMedia
	a.unbindMedia = unbind
	a.boundURL = mediaURL
	a.mu.Unlock()
	if oldUnbind != nil {
		oldUnbind()
	}
}

func (a *agentShellState) onMediaURLChanged(mediaURL string) {
	key := agent.MediaKeyForURL(mediaURL)
	if a.mediaKey.Peek() != key {
		a.mediaKey.Set(key)
	}
	svc := a.service()
	if svc == nil {
		// Strictly lazy: do not initialize Agent on media switch before first Agent interaction.
		return
	}
	a.mu.RLock()
	same := a.boundURL == mediaURL
	a.mu.RUnlock()
	if !same {
		a.bindMediaForURL(svc, mediaURL)
		a.reloadMediaThreadsSync(svc, key)
	}
}

func (a *agentShellState) isConfiguredTracked() bool {
	return a.configured.Get()
}

func (a *agentShellState) hasActiveOverlay() bool {
	return a.mentionOpen.Peek() ||
		a.modelMenuOpen.Peek() ||
		a.skillMenuOpen.Peek() ||
		a.historyOpen.Peek() ||
		a.shareDialogOpen.Peek() ||
		a.replyMoreMsgID.Peek() != ""
}

func (a *agentShellState) closeAllOverlays() {
	if a.mentionOpen.Peek() {
		a.mentionOpen.Set(false)
	}
	if a.modelMenuOpen.Peek() {
		a.modelMenuOpen.Set(false)
	}
	if a.skillMenuOpen.Peek() {
		a.skillMenuOpen.Set(false)
	}
	if a.historyOpen.Peek() {
		a.historyOpen.Set(false)
	}
	if a.shareDialogOpen.Peek() {
		a.shareDialogOpen.Set(false)
	}
	if a.replyMoreMsgID.Peek() != "" {
		a.replyMoreMsgID.Set("")
	}
}

func (a *agentShellState) activeTabKeyTracked() string {
	return a.activeTabKey.Get()
}

func (a *agentShellState) pinnedSkillTabsTracked() []agentSkillTabInfo {
	_ = a.tabsRev.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.svc == nil && len(a.pinnedSkills) == 0 {
		// Lazy fallback before service initializes: DefaultSidebarSkillNames excluding overview.
		defaults := agent.DefaultSidebarSkillNames()
		out := make([]agentSkillTabInfo, 0, len(defaults))
		for _, name := range defaults {
			if name == "overview" {
				continue
			}
			out = append(out, agentSkillTabInfo{
				Name:  name,
				Label: skillDisplayLabel(name),
				Icon:  skillIconName(name),
			})
		}
		return out
	}
	out := make([]agentSkillTabInfo, 0, len(a.pinnedSkills)+len(a.extraOpenSkills))
	seen := make(map[string]bool, len(a.pinnedSkills))
	for _, sk := range a.pinnedSkills {
		if sk.Name == "overview" {
			continue
		}
		seen[sk.Name] = true
		out = append(out, sk)
	}
	for _, extra := range a.extraOpenSkills {
		if extra == "overview" || seen[extra] {
			continue
		}
		seen[extra] = true
		out = append(out, agentSkillTabInfo{
			Name:  extra,
			Label: skillDisplayLabel(extra),
			Icon:  skillIconName(extra),
		})
	}
	return out
}

func (a *agentShellState) enabledSkillTabsTracked() []agentSkillTabInfo {
	_ = a.tabsRev.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.svc == nil && len(a.enabledSkills) == 0 {
		defaults := agent.DefaultSidebarSkillNames()
		out := make([]agentSkillTabInfo, 0, len(defaults))
		for _, name := range defaults {
			if name == "overview" {
				continue
			}
			out = append(out, agentSkillTabInfo{
				Name:  name,
				Label: skillDisplayLabel(name),
				Icon:  skillIconName(name),
			})
		}
		return out
	}
	return slices.Clone(a.enabledSkills)
}

func (a *agentShellState) openChatTabsTracked() []agentChatTabInfo {
	_ = a.tabsRev.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	return slices.Clone(a.openChats)
}

func (a *agentShellState) tabStatusDotTracked(tabKey string) (show bool, colorHex string, pulse bool) {
	_ = a.statusRev.Get()
	a.mu.RLock()
	st := a.tabStatuses[tabKey]
	a.mu.RUnlock()
	if st == nil {
		return false, "", false
	}
	if st.hasError || st.pendingApproval {
		return true, agentStatusColorError, false
	}
	if st.running {
		return true, agentStatusColorRunning, true
	}
	if !st.completedAt.IsZero() && st.completedAt.After(st.viewedAt) {
		return true, agentStatusColorUnread, false
	}
	return false, "", false
}

func (a *agentShellState) markTabViewed(tabKey string) {
	a.mu.Lock()
	st := a.tabStatuses[tabKey]
	if st == nil {
		st = &agentTabStatus{}
		a.tabStatuses[tabKey] = st
	}
	st.viewedAt = time.Now()
	a.mu.Unlock()
	a.statusRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *agentShellState) setTabStatus(tabKey string, fn func(st *agentTabStatus)) {
	if tabKey == "" {
		return
	}
	a.mu.Lock()
	st := a.tabStatuses[tabKey]
	if st == nil {
		st = &agentTabStatus{}
		a.tabStatuses[tabKey] = st
	}
	fn(st)
	a.mu.Unlock()
	a.statusRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *agentShellState) replyUIState(threadID string) *AgentReplyUIState {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.replyUIStates[threadID]
	if !ok {
		st = NewAgentReplyUIState()
		a.replyUIStates[threadID] = st
	}
	return st
}

func (a *agentShellState) revealedSignal(msgID string, initial bool) *ui.Signal[bool] {
	a.mu.Lock()
	defer a.mu.Unlock()
	sig, ok := a.revealedSigs[msgID]
	if !ok {
		sig = ui.NewSignal(initial)
		a.revealedSigs[msgID] = sig
	}
	return sig
}

func (a *agentShellState) refreshMetadataSync(svc *agent.Service) {
	if svc == nil {
		return
	}
	ctx := context.Background()
	allSkills := svc.ListSkills()
	prefs, _ := svc.ListSkillPrefs(ctx)
	prefMap := make(map[string]harness.SkillPref, len(prefs))
	for _, p := range prefs {
		prefMap[p.SkillName] = p
	}
	skillDesc := make(map[string]string, len(allSkills))
	for _, sk := range allSkills {
		skillDesc[sk.Name] = sk.Description
	}

	type pinnedEntry struct {
		info  agentSkillTabInfo
		order int
	}
	var entries []pinnedEntry
	if len(prefs) > 0 {
		for _, p := range prefs {
			if p.SkillName == "overview" || !p.Enabled || !p.ShowInSidebar {
				continue
			}
			entries = append(entries, pinnedEntry{
				info: agentSkillTabInfo{
					Name:        p.SkillName,
					Label:       skillDisplayLabel(p.SkillName),
					Description: skillDesc[p.SkillName],
					Icon:        skillIconName(p.SkillName),
				},
				order: p.SortOrder,
			})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].order != entries[j].order {
				return entries[i].order < entries[j].order
			}
			return entries[i].info.Name < entries[j].info.Name
		})
	} else {
		for i, name := range agent.DefaultSidebarSkillNames() {
			if name == "overview" {
				continue
			}
			entries = append(entries, pinnedEntry{
				info: agentSkillTabInfo{
					Name:        name,
					Label:       skillDisplayLabel(name),
					Description: skillDesc[name],
					Icon:        skillIconName(name),
				},
				order: i,
			})
		}
	}
	pinned := make([]agentSkillTabInfo, len(entries))
	for i, e := range entries {
		pinned[i] = e.info
	}

	// Build ALL enabled skills (pinned first in sort order, then remaining enabled skills)
	// so the ▾ Workspace Tabs dropdown gives access to unpinned skills too (matching VidBee).
	enabled := make([]agentSkillTabInfo, 0, len(allSkills)+len(pinned))
	seenEnabled := make(map[string]bool, len(pinned))
	for _, sk := range pinned {
		seenEnabled[sk.Name] = true
		enabled = append(enabled, sk)
	}
	var extraEnabled []pinnedEntry
	for _, sk := range allSkills {
		if sk.Name == "overview" || seenEnabled[sk.Name] {
			continue
		}
		if pref, ok := prefMap[sk.Name]; ok && !pref.Enabled {
			continue
		}
		order := 10000
		if pref, ok := prefMap[sk.Name]; ok {
			order = pref.SortOrder
		}
		seenEnabled[sk.Name] = true
		extraEnabled = append(extraEnabled, pinnedEntry{
			info: agentSkillTabInfo{
				Name:        sk.Name,
				Label:       skillDisplayLabel(sk.Name),
				Description: sk.Description,
				Icon:        skillIconName(sk.Name),
			},
			order: order,
		})
	}
	sort.SliceStable(extraEnabled, func(i, j int) bool {
		if extraEnabled[i].order != extraEnabled[j].order {
			return extraEnabled[i].order < extraEnabled[j].order
		}
		return extraEnabled[i].info.Name < extraEnabled[j].info.Name
	})
	for _, e := range extraEnabled {
		enabled = append(enabled, e.info)
	}

	a.mu.Lock()
	a.allSkills = allSkills
	a.pinnedSkills = pinned
	a.enabledSkills = enabled
	a.mu.Unlock()

	a.refreshProvidersFromService(svc)
	a.ctrl.dispatch(func() {
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (a *agentShellState) refreshProvidersFromService(svc *agent.Service) {
	if svc == nil {
		return
	}
	ctx := context.Background()
	providers, _ := svc.ListProviders(ctx)
	modelsMap := make(map[string][]acpcli.ModelInfo, len(providers))
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		if p.Kind == harness.ProviderACPCLI {
			modelsMap[p.ID] = svc.InstantCLIModels(p.ID)
		} else if cached := svc.CachedModels(p.ID); len(cached) > 0 {
			modelsMap[p.ID] = cached
		}
	}

	pickDefaultRef := func() string {
		for _, p := range providers {
			if !p.Enabled {
				continue
			}
			modelID := p.ModelID
			if p.Kind == harness.ProviderACPCLI {
				if models := modelsMap[p.ID]; len(models) > 0 {
					if modelID == "" || (modelID == "default" && models[0].ID != "default") {
						modelID = models[0].ID
					}
				}
				if modelID == "" {
					modelID = "default"
				}
			}
			return formatModelRef(p.ID, modelID)
		}
		return ""
	}
	defaultModelRef := pickDefaultRef()

	a.mu.Lock()
	a.providers = providers
	a.providerModels = modelsMap
	a.mu.Unlock()

	updateSignals := func() {
		cur := a.selectedModelRef.Peek()
		shouldReplace := cur == ""
		if !shouldReplace && cur != "" {
			pid, mid, _ := strings.Cut(cur, "/")
			foundEnabled := false
			for _, p := range providers {
				if p.ID == pid && p.Enabled {
					foundEnabled = true
					// Upgrade placeholder "default" to real model as soon as live/instant models arrive.
					if p.Kind == harness.ProviderACPCLI && (mid == "" || mid == "default") {
						if models := modelsMap[p.ID]; len(models) > 0 && models[0].ID != "" && models[0].ID != "default" {
							a.selectedModelRef.Set(formatModelRef(p.ID, models[0].ID))
						}
					}
					break
				}
			}
			if !foundEnabled {
				shouldReplace = true
			}
		}
		if shouldReplace && defaultModelRef != "" {
			a.selectedModelRef.Set(defaultModelRef)
		}
		a.providersRev.Update(func(v uint64) uint64 { return v + 1 })
	}
	a.ctrl.dispatch(updateSignals)
}

func (a *agentShellState) reloadMediaThreadsSync(svc *agent.Service, mediaKey string) {
	if svc == nil {
		return
	}
	ctx := context.Background()
	summaries, _ := svc.ListThreads(ctx, mediaKey)

	var openChats []agentChatTabInfo
	threadMap := make(map[string]*harness.Thread)
	threadToTab := make(map[string]string)

	for _, sm := range summaries {
		if sm.FreeChat {
			title := strings.TrimSpace(sm.Title)
			if title == "" {
				title = agentT("sidebar.agent.newChat", "New chat")
			}
			threadToTab[sm.ID] = agentChatTabKey(sm.ID)
			openChats = append(openChats, agentChatTabInfo{ID: sm.ID, Title: title})
		} else if sm.PromptID == "overview" {
			threadToTab[sm.ID] = agentOverviewTabKey
		} else if sm.PromptID != "" {
			threadToTab[sm.ID] = agentSkillTabKey(sm.PromptID)
		}
	}

	// Keep up to 4 most recent open free chats in the tab strip initially.
	if len(openChats) > 4 {
		openChats = openChats[:4]
	}

	a.mu.Lock()
	a.allThreads = summaries
	a.openChats = openChats
	a.threadToTab = threadToTab
	for id, th := range a.threads {
		if th.MediaKey == mediaKey {
			threadMap[id] = th
		}
	}
	a.threads = threadMap
	a.mu.Unlock()

	a.ctrl.dispatch(func() {
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
		a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
		// Re-bind the active tab's thread for the new media if we're currently viewing Agent.
		if a.ctrl.trailingGroup.Peek() == GroupAgent {
			a.ensureActiveTabThread()
		}
	})
}

func (a *agentShellState) tabKeyForThread(th harness.Thread) string {
	if th.FreeChat {
		return agentChatTabKey(th.ID)
	}
	if th.PromptID == "overview" {
		return agentOverviewTabKey
	}
	if th.PromptID != "" {
		return agentSkillTabKey(th.PromptID)
	}
	return agentChatTabKey(th.ID)
}

func (a *agentShellState) cacheThread(th harness.Thread, run *harness.Run, arts []agent.ArtifactRef) {
	cp := th
	cp.Messages = slices.Clone(th.Messages)
	tabKey := a.tabKeyForThread(cp)
	a.mu.Lock()
	a.threads[cp.ID] = &cp
	a.threadToTab[cp.ID] = tabKey
	if run != nil {
		rc := *run
		a.latestRuns[cp.ID] = &rc
	}
	if arts != nil {
		a.artifacts[cp.ID] = slices.Clone(arts)
	}
	a.mu.Unlock()
}

func (a *agentShellState) loadThreadIntoActive(svc *agent.Service, threadID string) {
	if svc == nil || threadID == "" {
		return
	}
	ctx := context.Background()
	th, err := svc.GetThread(ctx, threadID)
	if err != nil {
		return
	}
	arts, _ := svc.ListArtifacts(ctx, threadID)
	artRefs := harnessArtifactsToRefs(arts)
	var activeRun *harness.Run
	running := false
	if r, ok := svc.ActiveRun(threadID); ok {
		rc := r
		activeRun = &rc
		running = true
	} else if runs, err := svc.Store.ListRuns(ctx, threadID); err == nil && len(runs) > 0 {
		rc := runs[len(runs)-1]
		activeRun = &rc
	}
	a.cacheThread(th, activeRun, artRefs)

	branch := harness.SelectedBranchMessages(&th)
	var tailMsg harness.Message
	if len(branch) > 0 && branch[len(branch)-1].Role == "assistant" {
		tailMsg = branch[len(branch)-1]
	}

	a.activeThreadID.Set(th.ID)
	if a.editingMsgID.Peek() != "" && a.editingThreadID != th.ID {
		a.cancelEditMessage()
	}
	if th.ModelRef != "" {
		a.selectedModelRef.Set(th.ModelRef)
	}
	if th.ThinkingLevel != "" {
		a.selectedThinking.Set(th.ThinkingLevel)
	}
	if running && tailMsg.ID != "" {
		a.streamMsgID.Set(tailMsg.ID)
		a.streamMsg.Set(tailMsg)
		a.streamRun.Set(activeRun)
		a.streamArts.Set(artRefs)
		a.streamActive.Set(true)
	} else {
		a.streamMsgID.Set("")
		a.streamMsg.Set(harness.Message{})
		a.streamRun.Set(activeRun)
		a.streamArts.Set(artRefs)
		a.streamActive.Set(false)
	}
	if activeRun != nil && activeRun.ContextStatus != nil {
		cs := *activeRun.ContextStatus
		a.contextStatus.Set(&cs)
	} else {
		a.contextStatus.Set(nil)
	}
	a.branchRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *agentShellState) activateCurrentOrOverview() {
	key := a.activeTabKey.Peek()
	if key == "" {
		key = agentOverviewTabKey
		a.activeTabKey.Set(key)
	}
	a.markTabViewed(key)
	a.ensureActiveTabThread()
}

func (a *agentShellState) ensureActiveTabThread() {
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		return
	}
	ctx := context.Background()
	mediaKey := a.mediaKey.Peek()
	key := a.activeTabKey.Peek()

	switch {
	case key == agentOverviewTabKey:
		th, err := svc.EnsureSkillThread(ctx, mediaKey, "overview")
		if err == nil {
			a.loadThreadIntoActive(svc, th.ID)
		}
	case strings.HasPrefix(key, "agent:skill:"):
		skillName := strings.TrimPrefix(key, "agent:skill:")
		th, err := svc.EnsureSkillThread(ctx, mediaKey, skillName)
		if err == nil {
			a.loadThreadIntoActive(svc, th.ID)
		}
	case strings.HasPrefix(key, "agent:chat:"):
		tid := strings.TrimPrefix(key, "agent:chat:")
		a.loadThreadIntoActive(svc, tid)
	}
}

func (a *agentShellState) handleEvent(ev harness.Event) {
	if ev.Type == "providers.updated" {
		if !a.ctrl.dispatchAsync(func() {
			a.applyEventOnUI(ev)
		}) {
			a.providersDirty.Store(true)
		}
		return
	}
	a.ctrl.dispatch(func() {
		a.applyEventOnUI(ev)
	})
}

func (a *agentShellState) applyEventOnUI(ev harness.Event) {
	switch ev.Type {
	case "providers.updated":
		if svc := a.service(); svc != nil {
			a.refreshProvidersFromService(svc)
		}
	case "thread.patch":
		if ev.Patch == nil {
			return
		}
		a.applyThreadPatchOnUI(ev.Patch)
	case "approval.requested":
		if ev.Approval != nil {
			a.mu.RLock()
			tabKey := a.threadToTab[ev.Approval.ThreadID]
			a.mu.RUnlock()
			a.setTabStatus(tabKey, func(st *agentTabStatus) {
				st.pendingApproval = true
			})
		}
	case "thread.updated":
		if svc := a.service(); svc != nil {
			ctx := context.Background()
			summaries, _ := svc.ListThreads(ctx, a.mediaKey.Peek())
			a.mu.Lock()
			a.allThreads = summaries
			for i, ct := range a.openChats {
				for _, sm := range summaries {
					if sm.ID == ct.ID {
						title := strings.TrimSpace(sm.Title)
						if title == "" {
							title = agentT("sidebar.agent.newChat", "New chat")
						}
						a.openChats[i].Title = title
						break
					}
				}
			}
			a.mu.Unlock()
			a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
			a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
		}
	case "thread.deleted":
		a.closeChatTab(ev.ThreadID)
		a.mu.Lock()
		delete(a.threads, ev.ThreadID)
		delete(a.latestRuns, ev.ThreadID)
		delete(a.artifacts, ev.ThreadID)
		a.mu.Unlock()
		if svc := a.service(); svc != nil {
			summaries, _ := svc.ListThreads(context.Background(), a.mediaKey.Peek())
			a.mu.Lock()
			a.allThreads = summaries
			a.mu.Unlock()
			a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
		}
	}
}

func (a *agentShellState) applyThreadPatchOnUI(patch *harness.ThreadPatch) {
	tid := patch.ThreadID
	if tid == "" {
		return
	}

	a.mu.Lock()
	th, ok := a.threads[tid]
	if !ok {
		// Fetch once from store if not yet cached.
		svc := a.svc
		a.mu.Unlock()
		if svc != nil {
			if loaded, err := svc.GetThread(context.Background(), tid); err == nil {
				a.cacheThread(loaded, patch.Run, nil)
				a.mu.Lock()
				th = a.threads[tid]
				ok = th != nil
			} else {
				return
			}
		} else {
			return
		}
	}

	// Capture prior non-streaming branch IDs to detect whether historical structure changed.
	prevBranch := harness.SelectedBranchMessages(th)
	prevNonTailIDs := make([]string, 0, len(prevBranch))
	for i, m := range prevBranch {
		if i == len(prevBranch)-1 && m.Role == "assistant" {
			continue
		}
		prevNonTailIDs = append(prevNonTailIDs, m.ID)
	}
	prevLeaf := th.LeafID

	if patch.Seq > th.Seq {
		th.Seq = patch.Seq
	}
	if patch.LeafID != nil {
		th.LeafID = *patch.LeafID
	}
	if len(patch.RemovedMessageIDs) > 0 {
		rmSet := make(map[string]bool, len(patch.RemovedMessageIDs))
		for _, id := range patch.RemovedMessageIDs {
			rmSet[id] = true
		}
		kept := th.Messages[:0]
		for _, m := range th.Messages {
			if !rmSet[m.ID] {
				kept = append(kept, m)
			}
		}
		th.Messages = kept
	}
	for _, incoming := range patch.Messages {
		idx := slices.IndexFunc(th.Messages, func(m harness.Message) bool { return m.ID == incoming.ID })
		if idx >= 0 {
			th.Messages[idx] = incoming
		} else {
			th.Messages = append(th.Messages, incoming)
		}
	}
	if patch.Run != nil {
		rc := *patch.Run
		a.latestRuns[tid] = &rc
	}
	tabKey := a.tabKeyForThread(*th)
	a.threadToTab[tid] = tabKey

	newBranch := harness.SelectedBranchMessages(th)
	newNonTailIDs := make([]string, 0, len(newBranch))
	for i, m := range newBranch {
		if i == len(newBranch)-1 && m.Role == "assistant" {
			continue
		}
		newNonTailIDs = append(newNonTailIDs, m.ID)
	}
	var tailMsg harness.Message
	if len(newBranch) > 0 && newBranch[len(newBranch)-1].Role == "assistant" {
		tailMsg = newBranch[len(newBranch)-1]
	}
	newLeaf := th.LeafID
	arts := slices.Clone(a.artifacts[tid])
	a.mu.Unlock()

	// Update tab status dot.
	if patch.Run != nil {
		isActive := a.ctrl.trailingGroup.Peek() == GroupAgent && a.activeTabKey.Peek() == tabKey
		hasPendingApproval := false
		for _, tc := range patch.Run.Tools {
			if tc.Status == harness.ToolPendingApproval {
				hasPendingApproval = true
				break
			}
		}
		a.setTabStatus(tabKey, func(st *agentTabStatus) {
			st.pendingApproval = hasPendingApproval
			switch patch.Run.Status {
			case harness.RunRunning:
				st.running = true
				st.hasError = false
			case harness.RunCompleted:
				st.running = false
				st.hasError = false
				now := time.Now()
				st.completedAt = now
				if isActive {
					st.viewedAt = now
				}
			case harness.RunError:
				st.running = false
				st.hasError = true
			case harness.RunAborted, harness.RunInterrupted:
				st.running = false
			}
		})
	}

	// If this thread is the active view, update streaming signals or branch structure.
	if a.activeThreadID.Peek() != tid {
		return
	}

	isRunning := patch.Run != nil && patch.Run.Status == harness.RunRunning
	if patch.Run != nil && patch.Run.ContextStatus != nil {
		cs := *patch.Run.ContextStatus
		a.contextStatus.Set(&cs)
	}

	// Detect whether this is a pure in-place token delta on the active streaming assistant message.
	sameHistory := slices.Equal(prevNonTailIDs, newNonTailIDs)
	sameTail := tailMsg.ID != "" && (a.streamMsgID.Peek() == tailMsg.ID || (prevLeaf == newLeaf && prevLeaf == tailMsg.ID))

	if sameHistory && sameTail && isRunning {
		// Fast streaming path: ZERO structural rebuilds, historical rows untouched!
		if a.streamMsgID.Peek() != tailMsg.ID {
			a.streamMsgID.Set(tailMsg.ID)
		}
		a.streamMsg.Set(tailMsg)
		a.streamRun.Set(patch.Run)
		a.streamArts.Set(arts)
		if !a.streamActive.Peek() {
			a.streamActive.Set(true)
		}
		return
	}

	// Refresh artifacts on completion or structural transitions if service is available.
	if !isRunning {
		if svc := a.service(); svc != nil {
			if loadedArts, err := svc.ListArtifacts(context.Background(), tid); err == nil {
				arts = harnessArtifactsToRefs(loadedArts)
				a.mu.Lock()
				a.artifacts[tid] = arts
				a.mu.Unlock()
			}
		}
	}

	if isRunning && tailMsg.ID != "" {
		a.streamMsgID.Set(tailMsg.ID)
		a.streamMsg.Set(tailMsg)
		a.streamRun.Set(patch.Run)
		a.streamArts.Set(arts)
		a.streamActive.Set(true)
	} else {
		if tailMsg.ID != "" && a.streamMsgID.Peek() == tailMsg.ID {
			a.streamMsg.Set(tailMsg)
			a.streamRun.Set(patch.Run)
			a.streamArts.Set(arts)
			a.streamActive.Set(false)
			a.streamMsgID.Set("")
		} else {
			a.streamActive.Set(false)
			a.streamMsgID.Set("")
		}
	}

	if !sameHistory || !isRunning || prevLeaf != newLeaf {
		a.branchRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

// ---- Public Controller Navigation Methods for Agent Workspace ----

// OpenAgentOverview lazily initializes Agent and opens the Overview tab.
func (c *Controller) OpenAgentOverview() {
	if c.agentShell == nil {
		return
	}
	c.agentShell.closeAllOverlays()
	c.agentShell.activeTabKey.Set(agentOverviewTabKey)
	c.agentShell.markTabViewed(agentOverviewTabKey)
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(GroupAgent)
	c.trailingGroup.Set(GroupAgent)
	c.agentShell.ensureActiveTabThread()
}

// OpenAgentSkill lazily initializes Agent and opens the requested skill tab.
func (c *Controller) OpenAgentSkill(skillName string) {
	if c.agentShell == nil || strings.TrimSpace(skillName) == "" {
		return
	}
	if skillName == "overview" {
		c.OpenAgentOverview()
		return
	}
	c.agentShell.closeAllOverlays()
	c.agentShell.ensureSkillTabVisible(skillName)
	key := agentSkillTabKey(skillName)
	c.agentShell.activeTabKey.Set(key)
	c.agentShell.markTabViewed(key)
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(GroupAgent)
	c.trailingGroup.Set(GroupAgent)
	c.agentShell.ensureActiveTabThread()
}

// OpenAgentFreeChat opens an existing free-chat thread tab.
func (c *Controller) OpenAgentFreeChat(threadID string) {
	if c.agentShell == nil || strings.TrimSpace(threadID) == "" {
		return
	}
	c.agentShell.closeAllOverlays()
	svc, err := c.agentShell.ensureService()
	if err != nil || svc == nil {
		return
	}
	th, err := svc.GetThread(context.Background(), threadID)
	if err != nil {
		return
	}
	if !th.FreeChat {
		c.OpenAgentSkill(th.PromptID)
		return
	}
	c.agentShell.ensureChatTabVisible(th.ID, th.Title)
	key := agentChatTabKey(th.ID)
	c.agentShell.activeTabKey.Set(key)
	c.agentShell.markTabViewed(key)
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(GroupAgent)
	c.trailingGroup.Set(GroupAgent)
	c.agentShell.loadThreadIntoActive(svc, th.ID)
}

// NewAgentFreeChat lazily initializes Agent, creates a new free-chat thread, and opens its tab.
func (c *Controller) NewAgentFreeChat() {
	if c.agentShell == nil {
		return
	}
	c.agentShell.closeAllOverlays()
	svc, err := c.agentShell.ensureService()
	if err != nil || svc == nil {
		c.collapsedEdgeNear.Set(false)
		c.collapsedTabHovered.Set(false)
		c.lastGroup.Set(GroupAgent)
		c.trailingGroup.Set(GroupAgent)
		return
	}
	mediaKey := c.agentShell.mediaKey.Peek()
	title := agentT("sidebar.agent.newChat", "New chat")
	th, err := svc.CreateThread(context.Background(), mediaKey, title)
	if err != nil {
		return
	}
	c.agentShell.ensureChatTabVisible(th.ID, title)
	if summaries, err := svc.ListThreads(context.Background(), mediaKey); err == nil {
		c.agentShell.mu.Lock()
		c.agentShell.allThreads = summaries
		c.agentShell.mu.Unlock()
		c.agentShell.historyRev.Update(func(v uint64) uint64 { return v + 1 })
	}
	key := agentChatTabKey(th.ID)
	c.agentShell.activeTabKey.Set(key)
	c.agentShell.markTabViewed(key)
	c.collapsedEdgeNear.Set(false)
	c.collapsedTabHovered.Set(false)
	c.lastGroup.Set(GroupAgent)
	c.trailingGroup.Set(GroupAgent)
	c.agentShell.loadThreadIntoActive(svc, th.ID)
}

// OpenAgentTranslate lazily initializes Agent and opens the translate skill tab for the current video.
func (c *Controller) OpenAgentTranslate() {
	c.OpenAgentSkill("translate")
	if c.agentShell != nil && c.agentShell.hasEnabledProvider() {
		// If translate thread is empty, auto-dispatch translation cleanly.
		tid := c.agentShell.activeThreadID.Peek()
		c.agentShell.mu.RLock()
		th := c.agentShell.threads[tid]
		empty := th == nil || len(th.Messages) == 0
		c.agentShell.mu.RUnlock()
		if empty {
			c.agentShell.sendPrompt("$translate")
		}
	}
}

// SetAgentTimeOverride overrides playback seconds and duration for AgentOverview playhead testing.
func (c *Controller) SetAgentTimeOverride(currentSec, durationSec float64) {
	if c.agentShell != nil {
		c.agentShell.playbackOverride.Set(agentPlaybackTime{
			active:      true,
			currentSec:  currentSec,
			durationSec: durationSec,
		})
	}
}

// SetAgentImagePicker injects a custom image picker callback (primarily for headless tests).
func (c *Controller) SetAgentImagePicker(fn func() ([]string, error)) {
	if c.agentShell != nil {
		c.agentShell.mu.Lock()
		c.agentShell.pickImagesFn = fn
		c.agentShell.mu.Unlock()
	}
}

func (a *agentShellState) ensureSkillTabVisible(skillName string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, sk := range a.pinnedSkills {
		if sk.Name == skillName {
			return
		}
	}
	if !slices.Contains(a.extraOpenSkills, skillName) {
		a.extraOpenSkills = append(a.extraOpenSkills, skillName)
		a.ctrl.dispatch(func() {
			a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
		})
	}
}

func (a *agentShellState) ensureChatTabVisible(threadID, title string) {
	if strings.TrimSpace(title) == "" {
		title = agentT("sidebar.agent.newChat", "New chat")
	}
	a.mu.Lock()
	found := false
	for i := range a.openChats {
		if a.openChats[i].ID == threadID {
			a.openChats[i].Title = title
			found = true
			break
		}
	}
	if !found {
		a.openChats = append(a.openChats, agentChatTabInfo{ID: threadID, Title: title})
	}
	a.mu.Unlock()
	a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *agentShellState) closeChatTab(threadID string) {
	if threadID == "" {
		return
	}
	a.mu.Lock()
	next := make([]agentChatTabInfo, 0, len(a.openChats))
	for _, ct := range a.openChats {
		if ct.ID != threadID {
			next = append(next, ct)
		}
	}
	a.openChats = next
	a.mu.Unlock()

	if a.activeTabKey.Peek() == agentChatTabKey(threadID) {
		a.activeTabKey.Set(agentOverviewTabKey)
		a.ensureActiveTabThread()
	}
	a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *agentShellState) toggleHistorySheet() {
	_, _ = a.ensureService()
	opening := !a.historyOpen.Peek()
	a.closeAllOverlays()
	if opening {
		if svc := a.service(); svc != nil {
			if list, err := svc.ListThreads(context.Background(), a.mediaKey.Peek()); err == nil {
				a.mu.Lock()
				a.allThreads = list
				a.mu.Unlock()
				a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
			}
		}
		a.historyOpen.Set(true)
	}
}

func (a *agentShellState) toggleSkillMenu() {
	_, _ = a.ensureService()
	opening := !a.skillMenuOpen.Peek()
	a.closeAllOverlays()
	if opening {
		a.skillMenuOpen.Set(true)
	}
}

func (a *agentShellState) openSkillMenu() {
	_, _ = a.ensureService()
	if !a.skillMenuOpen.Peek() {
		a.closeAllOverlays()
		a.skillMenuOpen.Set(true)
	}
}

func (a *agentShellState) hasEnabledProvider() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, p := range a.providers {
		if p.Enabled {
			return true
		}
	}
	return false
}

func (a *agentShellState) activeProviderConfig() (harness.ProviderConfig, bool) {
	ref := a.selectedModelRef.Peek()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if ref != "" {
		pid, mid, _ := strings.Cut(ref, "/")
		for _, p := range a.providers {
			if p.ID == pid && p.Enabled {
				cp := p
				if mid != "" {
					cp.ModelID = mid
				}
				return cp, true
			}
		}
	}
	for _, p := range a.providers {
		if p.Enabled {
			return p, true
		}
	}
	return harness.ProviderConfig{}, false
}

func (a *agentShellState) activeProviderAndModelInfo() (harness.ProviderConfig, acpcli.ModelInfo, bool) {
	p, ok := a.activeProviderConfig()
	if !ok {
		return harness.ProviderConfig{}, acpcli.ModelInfo{}, false
	}
	a.mu.RLock()
	models := a.providerModels[p.ID]
	a.mu.RUnlock()
	for _, m := range models {
		if m.ID == p.ModelID {
			return p, m, true
		}
	}
	return p, acpcli.ModelInfo{ID: p.ModelID, Name: p.ModelID}, true
}

func (a *agentShellState) scanLocalCLIs() {
	a.syncLocalCLIsAsync(true)
}

func (a *agentShellState) syncLocalCLIsAsync(force bool) {
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if !force && a.autoSyncedOnce {
		a.mu.Unlock()
		return
	}
	a.autoSyncedOnce = true
	a.mu.Unlock()

	if a.scanningCLIs.Peek() {
		return
	}
	a.ctrl.dispatch(func() {
		a.scanningCLIs.Set(true)
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		clis, _ := svc.SyncLocalCLIs(ctx)
		a.mu.Lock()
		closed := a.closed
		if !closed {
			a.discoveredCLIs = clis
		}
		a.mu.Unlock()
		if closed {
			return
		}
		if !a.ctrl.dispatchAsync(func() {
			a.refreshProvidersFromService(svc)
			a.scanningCLIs.Set(false)
			a.providersRev.Update(func(v uint64) uint64 { return v + 1 })
		}) {
			a.providersDirty.Store(true)
		}
	}()
}

// probePlaceholderCLIModels kicks off deduplicated background FetchModels for
// any enabled ACP CLI that currently only exposes the placeholder "default" entry.
func (a *agentShellState) probePlaceholderCLIModels() {
	svc := a.service()
	if svc == nil {
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	var toProbe []string
	for _, p := range a.providers {
		if !p.Enabled || p.Kind != harness.ProviderACPCLI {
			continue
		}
		if a.probingProviders[p.ID] || a.probedProviders[p.ID] {
			continue
		}
		models := svc.InstantCLIModels(p.ID)
		if len(models) == 0 || (len(models) == 1 && models[0].ID == "default") {
			a.probingProviders[p.ID] = true
			a.probedProviders[p.ID] = true
			toProbe = append(toProbe, p.ID)
		}
	}
	a.mu.Unlock()

	for _, pid := range toProbe {
		providerID := pid
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = svc.FetchModels(ctx, providerID)
			a.mu.Lock()
			delete(a.probingProviders, providerID)
			closed := a.closed
			a.mu.Unlock()
			if !closed {
				if !a.ctrl.dispatchAsync(func() {
					a.refreshProvidersFromService(svc)
				}) {
					a.providersDirty.Store(true)
				}
			}
		}()
	}
}

func (a *agentShellState) startEditMessage(msg harness.Message) {
	a.editingThreadID = msg.ThreadID
	a.editingParentID = msg.ParentID
	a.editingImageIDs = slices.Clone(msg.ImageIDs)
	a.editingMsgID.Set(msg.ID)
	a.draft.Set(msg.Text)
	a.mentionOpen.Set(false)
	a.modelMenuOpen.Set(false)
	a.composerFocusReq.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *agentShellState) cancelEditMessage() {
	a.editingThreadID = ""
	a.editingParentID = ""
	a.editingImageIDs = nil
	a.editingMsgID.Set("")
	a.draft.Set("")
}

func (a *agentShellState) submitEditedMessage(text string, newImageIDs []string) {
	parentID := a.editingParentID
	origImages := slices.Clone(a.editingImageIDs)
	a.editingThreadID = ""
	a.editingParentID = ""
	a.editingImageIDs = nil
	a.editingMsgID.Set("")

	imgIDs := newImageIDs
	if len(imgIDs) == 0 {
		imgIDs = origImages
	}
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		if err != nil {
			a.composerError.Set(err.Error())
		}
		return
	}
	tid := a.activeThreadID.Peek()
	if tid == "" {
		a.ensureActiveTabThread()
		tid = a.activeThreadID.Peek()
	}
	if tid == "" {
		return
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(imgIDs) == 0 {
		return
	}

	ctx := context.Background()
	var prevLeafID string
	resetRoot := false
	if parentID == "" {
		// Root user message edit: clear thread LeafID so Runner.Send forks from root.
		if th, err := svc.GetThread(ctx, tid); err == nil && th.LeafID != "" {
			prevLeafID = th.LeafID
			if err := svc.Store.SetLeafID(ctx, tid, ""); err == nil {
				resetRoot = true
			}
		}
	}

	req := harness.SendRequest{
		ThreadID:      tid,
		ParentID:      parentID,
		Text:          trimmed,
		ImageIDs:      imgIDs,
		ModelRef:      a.selectedModelRef.Peek(),
		ThinkingLevel: a.selectedThinking.Peek(),
		Locale:        i18n.Locale(),
	}
	a.composerError.Set("")
	if _, err := svc.Send(ctx, req); err != nil {
		if resetRoot && prevLeafID != "" {
			_ = svc.Store.SetLeafID(ctx, tid, prevLeafID)
		}
		a.composerError.Set(err.Error())
	}
}

func (a *agentShellState) sendPrompt(text string) {
	a.sendPromptWithParent(text, "", nil)
}

func (a *agentShellState) sendPromptWithParent(text, parentID string, imageIDs []string) {
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		if err != nil {
			a.composerError.Set(err.Error())
		}
		return
	}
	tid := a.activeThreadID.Peek()
	if tid == "" {
		a.ensureActiveTabThread()
		tid = a.activeThreadID.Peek()
	}
	if tid == "" {
		return
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(imageIDs) == 0 {
		return
	}

	req := harness.SendRequest{
		ThreadID:      tid,
		ParentID:      parentID,
		Text:          trimmed,
		ImageIDs:      imageIDs,
		ModelRef:      a.selectedModelRef.Peek(),
		ThinkingLevel: a.selectedThinking.Peek(),
		Locale:        i18n.Locale(),
	}
	a.composerError.Set("")
	if _, err := svc.Send(context.Background(), req); err != nil {
		a.composerError.Set(err.Error())
	}
}

func (a *agentShellState) abortActiveRun() {
	svc := a.service()
	tid := a.activeThreadID.Peek()
	if svc != nil && tid != "" {
		svc.Abort(tid)
	}
}

func (a *agentShellState) rerunMessage(assistantID string) {
	svc := a.service()
	tid := a.activeThreadID.Peek()
	if svc == nil || tid == "" || assistantID == "" {
		return
	}
	req := harness.SendRequest{
		ThreadID:      tid,
		ModelRef:      a.selectedModelRef.Peek(),
		ThinkingLevel: a.selectedThinking.Peek(),
		Locale:        i18n.Locale(),
	}
	a.composerError.Set("")
	if _, err := svc.Rerun(context.Background(), req, assistantID); err != nil {
		a.composerError.Set(err.Error())
	}
}

func (a *agentShellState) switchBranch(messageID string) {
	svc := a.service()
	tid := a.activeThreadID.Peek()
	if svc == nil || tid == "" || messageID == "" {
		return
	}
	if err := svc.SwitchBranch(context.Background(), tid, messageID); err != nil {
		a.composerError.Set(err.Error())
		return
	}
	a.loadThreadIntoActive(svc, tid)
}

func (a *agentShellState) seekSeconds(sec float64) {
	if a.ctrl != nil {
		a.ctrl.seekTranscriptSeconds(sec)
	}
}

func (a *agentShellState) currentPlaybackTimeTracked() (currentSec, durationSec float64) {
	ov := a.playbackOverride.Get()
	if ov.active {
		return ov.currentSec, ov.durationSec
	}
	sn := a.ctrl.snap.Get()
	return sn.Position, sn.Duration
}

func (a *agentShellState) saveBytesToFile(suggestedName string, data []byte) {
	a.mu.RLock()
	fn := a.saveFileFn
	a.mu.RUnlock()
	if fn != nil {
		_, _ = fn(suggestedName, data)
		return
	}
	if !mygo.App.IsReady() {
		return
	}
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       agentT("sidebar.agent.export.saveTitle", "Save file"),
			DefaultPath: suggestedName,
		})
		if err != nil || strings.TrimSpace(path) == "" {
			return
		}
		_ = os.WriteFile(path, data, 0o600)
	}()
}

func (a *agentShellState) saveArtifact(art agent.ArtifactRef) {
	if strings.TrimSpace(art.FilePath) == "" {
		return
	}
	data, err := os.ReadFile(art.FilePath)
	if err != nil {
		return
	}
	name := art.Name
	if name == "" {
		name = filepath.Base(art.FilePath)
	}
	a.saveBytesToFile(name, data)
}

// ---- Main Agent Workspace Pane ----

func (c *Controller) renderAgentPane(panelWidth ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ctx := ui.Current()

	scrollState := ui.NewScrollState()
	stickToBottom := ui.NewSignal(true)
	dockHeight := ui.NewSignal(float32(44))

	// Stick to bottom while streaming when user has not scrolled up.
	ui.Watch(func() string {
		m := a.streamMsg.Get()
		return m.ID + ":" + fmt.Sprint(len(m.Text), len(m.Parts))
	}, func(_, _ string) {
		if stickToBottom.Peek() && a.streamActive.Peek() {
			ctx.Post(func() {
				if stickToBottom.Peek() {
					scrollState.ScrollTo(0, scrollState.MaxY())
				}
			})
		}
	})

	// Mirrors VidBee AgentConversationLayout: full-height ScrollView with dynamic
	// bottom clearance behind a floating bottom composer dock & jump-to-bottom button.
	ui.Box().
		Label("Agent Workspace Pane").
		Style(
			s.Position(s.Relative),
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Overflow(s.Clip),
		).
		Children(func() {
			// Full-height scrollable conversation / overview viewport.
			sv := ui.ScrollView().
				Label("Agent Messages Scroll").
				TrackScroll(scrollState).
				Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Dynamic(func() s.Attr {
						clearance := max(float32(72), dockHeight.Get()+28)
						return s.Padding(20, 22, clearance, 22)
					}),
				).
				OnScroll(func(ev ui.ScrollEvent) bool {
					_, dy := ev.Distance()
					if dy > 4 {
						stickToBottom.Set(false)
					} else if scrollState.MaxY()-scrollState.Y() <= 32 {
						stickToBottom.Set(true)
					}
					return false
				})

			sv.Children(func() {
				ui.Dynamic(func() {
					_ = a.branchRev.Get()
					_ = a.providersRev.Get()
					tabKey := a.activeTabKey.Get()
					tid := a.activeThreadID.Get()
					initErr := a.initErr.Get()

					if initErr != "" {
						c.renderAgentErrorBanner(initErr)
						return
					}

					a.mu.RLock()
					var th harness.Thread
					if ptr := a.threads[tid]; ptr != nil {
						th = *ptr
						th.Messages = slices.Clone(ptr.Messages)
					}
					arts := slices.Clone(a.artifacts[tid])
					lastRun := a.latestRuns[tid]
					a.mu.RUnlock()

					branch := harness.SelectedBranchMessages(&th)
					hasProvider := a.hasEnabledProvider()
					scanning := a.scanningCLIs.Get()

					// Auto-discovery scanning state before showing zero-config empty state.
					if !hasProvider && len(branch) == 0 {
						if scanning {
							c.renderAgentScanningCLIsState()
							return
						}
						c.renderAgentZeroConfigState()
						return
					}

					// Empty state for Overview or Skill tabs.
					if len(branch) == 0 {
						if tabKey == agentOverviewTabKey {
							c.renderAgentOverviewEmptyState()
							return
						}
						if strings.HasPrefix(tabKey, "agent:skill:") {
							skillName := strings.TrimPrefix(tabKey, "agent:skill:")
							c.renderAgentSkillEmptyState(skillName)
							return
						}
						c.renderAgentChatEmptyState()
						return
					}

					// Dedicated VidBee Overview structured view when overview output has chapter/quote structure.
					if tabKey == agentOverviewTabKey && !a.streamActive.Peek() {
						if latestAssistant, ok := latestAssistantMessage(branch); ok {
							parsed := agent.ParseOverviewMarkdown(latestAssistant.Text)
							if agent.HasOverviewStructure(parsed) {
								c.renderAgentOverviewStructuredView(th, latestAssistant, parsed, lastRun, arts, panelWidth)
								return
							}
						}
					}

					// Standard scrollable conversation message list.
					c.renderAgentMessageBranch(th, branch, lastRun, arts, panelWidth)
				})
			})

			// Floating Jump-to-bottom circular button centered cleanly right above the composer dock.
			ui.Show(func() bool {
				return !stickToBottom.Get() && scrollState.MaxY() > 60
			}, func() {
				ui.Row().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Left(0),
						s.Right(0),
						s.Justify(s.Center),
						s.Dynamic(func() s.Attr {
							return s.Bottom(dockHeight.Get() + 18)
						}),
					).
					Children(func() {
						ui.ButtonBase().
							Label(agentT("sidebar.agent.jumpBottom", "Jump to bottom")).
							Tooltip(agentT("sidebar.agent.jumpBottom", "Jump to bottom")).
							Style(
								s.Width(32),
								s.Height(32),
								s.Radius(16),
								s.Background(s.Hex("#1A1C22")),
								s.BorderWidth(1),
								s.BorderColor(tk.border),
								s.TextColor(tk.textPrimary),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.45)}),
								s.Hover(s.Background(s.Hex("#252831"))),
							).
							OnClick(func() {
								stickToBottom.Set(true)
								scrollState.ScrollTo(0, scrollState.MaxY())
							}).
							Children(func() {
								ui.Icon(sbIcon("arrow-down")).Style(s.Width(15), s.Height(15))
							})
					})
			})

			// Floating composer dock anchored at inset-x-3 bottom-3 (12px).
			dockEl := ui.Column().
				Label("Agent Composer Dock").
				Style(
					s.Position(s.Absolute),
					s.Left(12),
					s.Right(12),
					s.Bottom(12),
					s.Gap(8),
				)
			dockEl.Children(func() {
				// Inline error notice card above the floating composer if any.
				ui.Show(func() bool { return a.composerError.Get() != "" }, func() {
					ui.Row().
						Style(
							s.Width(s.Fill),
							s.NoShrink(true),
							s.Padding(7, 12),
							s.Radius(12),
							s.Gap(8),
							s.Align(s.Center),
							s.Background(s.Hex("#241517")),
							s.BorderWidth(1),
							s.BorderColor(tk.danger.Alpha(0.35)),
						).
						Children(func() {
							ui.Text(func() string { return a.composerError.Get() }).Style(
								s.Grow(1),
								s.FontSize(12),
								s.TextColor(tk.danger),
							)
							ui.ButtonBase().
								Label(agentT("sidebar.agent.dismissError", "Dismiss")).
								Style(
									s.Width(20),
									s.Height(20),
									s.Radius(4),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.TextColor(tk.textSecondary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.hoverBg)),
								).
								OnClick(func() { a.composerError.Set("") }).
								Children(func() {
									ui.Icon(sbIcon("x")).Style(s.Width(12), s.Height(12))
								})
						})
				})

				// VidBee Floating Chat Composer.
				c.renderAgentChatComposer(panelWidth)
			})

			dockSize := dockEl.Size()
			ui.Watch(dockSize.Get, func(sz, _ ui.Size) {
				if sz.Height > 0 && sz.Height != dockHeight.Peek() {
					dockHeight.Set(sz.Height)
				}
			})
		})
}

func latestAssistantMessage(branch []harness.Message) (harness.Message, bool) {
	for i := len(branch) - 1; i >= 0; i-- {
		if branch[i].Role == "assistant" {
			return branch[i], true
		}
	}
	return harness.Message{}, false
}

func (c *Controller) renderAgentErrorBanner(msg string) {
	tk := cinemaSidebarTokens
	ui.Column().
		Style(s.Width(s.Fill), s.Padding(24, 16), s.Gap(10), s.Align(s.Center)).
		Children(func() {
			ui.Icon(sbIcon("circle-x")).Style(s.Width(28), s.Height(28), s.TextColor(tk.danger))
			ui.Text(agentT("sidebar.agent.initError", "Agent unavailable")).Style(
				s.FontSize(14),
				s.FontWeight(s.Semibold),
				s.TextColor(tk.textPrimary),
			)
			ui.Text(msg).Style(
				s.FontSize(12.5),
				s.TextColor(tk.textSecondary),
				s.TextAlign(s.Center),
			)
		})
}

func (c *Controller) renderAgentScanningCLIsState() {
	tk := cinemaSidebarTokens
	ui.Column().
		Label("Agent Auto Discovering CLIs").
		Style(
			s.Width(s.Fill),
			s.Padding(48, 20),
			s.Gap(12),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				renderAlmaLoadingOrb(almaOrbThinking, 16, true, c.disableAnimations.Peek())
				ui.Text(agentT("sidebar.agent.detectingCLIs", "Detecting local Coding CLIs…")).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextColor(tk.textSecondary),
				)
			})
		})
}

func (c *Controller) renderAgentZeroConfigState() {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ui.Column().
		Label("Agent Zero Config Empty State").
		Style(
			s.Width(s.Fill),
			s.Padding(36, 20),
			s.Gap(12),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Box().
				Style(
					s.Width(48),
					s.Height(48),
					s.Radius(24),
					s.Background(tk.accent.Alpha(0.14)),
					s.BorderWidth(1),
					s.BorderColor(tk.accent.Alpha(0.32)),
					s.Align(s.Center),
					s.Justify(s.Center),
				).
				Children(func() {
					ui.Icon(sbIcon("sparkles")).Style(s.Width(22), s.Height(22), s.TextColor(tk.accent))
				})

			ui.Text(agentT("sidebar.agent.zeroConfigTitle", "Configure AI Provider or Local CLI")).Style(
				s.FontSize(15),
				s.FontWeight(s.Semibold),
				s.TextColor(tk.textPrimary),
				s.TextAlign(s.Center),
			)
			ui.Text(agentT("sidebar.agent.zeroConfigDesc", "Connect a local Coding CLI (Codex, Claude Code, Gemini) or add an API provider to ask questions, generate overviews, and explore this video.")).Style(
				s.FontSize(13),
				s.LineHeight(1.55),
				s.TextColor(tk.textSecondary),
				s.TextAlign(s.Center),
				s.MaxWidth(320),
			)

			ui.Row().Style(s.Gap(8), s.Margin(8, 0, 0, 0), s.Align(s.Center)).Children(func() {
				ui.ButtonBase().
					Label(agentT("sidebar.agent.openAISettings", "Manage AI Settings…")).
					Style(
						s.Height(34),
						s.Padding(0, 14),
						s.Radius(8),
						s.Background(tk.accent),
						s.TextColor(tk.accentText),
						s.Gap(6),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.accent.Alpha(0.90))),
					).
					OnClick(func() {
						if c.actions.OpenSettingsWindow != nil {
							c.actions.OpenSettingsWindow("ai")
						}
					}).
					Children(func() {
						ui.Icon(sbIcon("settings")).Style(s.Width(14), s.Height(14))
						ui.Text(agentT("sidebar.agent.openAISettings", "Manage AI Settings…")).Style(s.FontSize(13), s.FontWeight(s.Medium))
					})

				ui.ButtonBase().
					Label(agentT("sidebar.agent.scanCLIs", "Scan Local CLIs")).
					Disabled(func() bool { return a.scanningCLIs.Get() }).
					Style(
						s.Height(34),
						s.Padding(0, 12),
						s.Radius(8),
						s.Background(s.Transparent),
						s.BorderWidth(1),
						s.BorderColor(tk.border),
						s.TextColor(tk.textPrimary),
						s.Gap(6),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.hoverBg)),
					).
					OnClick(func() {
						a.scanLocalCLIs()
					}).
					Children(func() {
						ui.Icon(sbIcon("terminal")).Style(s.Width(14), s.Height(14))
						ui.Text(func() string {
							if a.scanningCLIs.Get() {
								return agentT("sidebar.agent.scanningCLIs", "Scanning…")
							}
							return agentT("sidebar.agent.scanCLIs", "Scan Local CLIs")
						}).Style(s.FontSize(13), s.FontWeight(s.Medium))
					})
			})
		})
}

func (c *Controller) renderAgentSkillEmptyState(skillName string) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	label := skillDisplayLabel(skillName)
	desc := ""
	a.mu.RLock()
	for _, sk := range a.allSkills {
		if sk.Name == skillName {
			desc = sk.Description
			break
		}
	}
	a.mu.RUnlock()

	runLabel := agentTf("sidebar.agent.runSkill", "Run {skill}", map[string]any{"skill": label})

	ui.Column().
		Label("Agent Skill Empty State").
		Style(
			s.Width(s.Fill),
			s.Padding(36, 20),
			s.Gap(10),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Box().
				Style(
					s.Width(44),
					s.Height(44),
					s.Radius(22),
					s.Background(tk.hoverBg),
					s.BorderWidth(1),
					s.BorderColor(tk.hairline),
					s.Align(s.Center),
					s.Justify(s.Center),
				).
				Children(func() {
					ui.Icon(sbIcon(skillIconName(skillName))).Style(s.Width(20), s.Height(20), s.TextColor(tk.accent))
				})
			ui.Text(label).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(tk.textPrimary))
			if desc != "" {
				ui.Text(desc).Style(
					s.FontSize(13),
					s.LineHeight(1.55),
					s.TextColor(tk.textSecondary),
					s.TextAlign(s.Center),
					s.MaxWidth(320),
				)
			}
			ui.ButtonBase().
				Label(runLabel).
				Style(
					s.Margin(8, 0, 0, 0),
					s.Height(36),
					s.Padding(0, 18),
					s.Radius(10),
					s.Background(tk.accent),
					s.TextColor(tk.accentText),
					s.Gap(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.accent.Alpha(0.90))),
				).
				OnClick(func() {
					a.sendPrompt("$" + skillName)
				}).
				Children(func() {
					ui.Icon(sbIcon("sparkles")).Style(s.Width(15), s.Height(15))
					ui.Text(runLabel).Style(s.FontSize(13.5), s.FontWeight(s.Medium))
				})
		})
}

func (c *Controller) renderAgentChatEmptyState() {
	tk := cinemaSidebarTokens
	ui.Column().
		Label("Agent Chat Empty State").
		Style(
			s.Width(s.Fill),
			s.Padding(40, 20),
			s.Gap(8),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Icon(sbIcon("chat")).Style(s.Width(26), s.Height(26), s.TextColor(tk.textMuted))
			ui.Text(agentT("sidebar.agent.chatEmptyTitle", "Ask anything about this video")).Style(
				s.FontSize(14.5),
				s.FontWeight(s.Semibold),
				s.TextColor(tk.textPrimary),
			)
			ui.Text(agentT("sidebar.agent.chatEmptyDesc", "Type a question below or use @ to invoke a skill or reference transcript and chapters.")).Style(
				s.FontSize(12.5),
				s.LineHeight(1.55),
				s.TextColor(tk.textSecondary),
				s.TextAlign(s.Center),
				s.MaxWidth(300),
			)
		})
}

func (c *Controller) renderAgentMessageBranch(
	th harness.Thread,
	branch []harness.Message,
	lastRun *harness.Run,
	arts []agent.ArtifactRef,
	panelWidth ui.Reader[float32],
) {
	a := c.agentShell
	replyState := a.replyUIState(th.ID)
	streamID := a.streamMsgID.Peek()
	isStreaming := a.streamActive.Peek()

	baseOpts := c.buildAgentReplyOptions(panelWidth, th.ID)

	ui.Column().
		Label("Agent Message List").
		Style(s.Width(s.Fill), s.Gap(16)).
		Children(func() {
			for i, msg := range branch {
				m := msg
				isLast := i == len(branch)-1
				if m.Role == "user" {
					c.renderAgentUserMessage(th, branch, i, arts)
					continue
				}

				if isLast && isStreaming && m.ID == streamID {
					revSig := a.revealedSignal(m.ID, false)
					opts := baseOpts
					opts.OnRevealed = func(rev bool) {
						if revSig.Peek() != rev {
							revSig.Set(rev)
						}
					}
					ui.Column().
						Label("Agent Assistant Streaming").
						Style(s.Width(s.Fill), s.Gap(6)).
						Children(func() {
							renderStreamingAssistantMessageParts(
								replyState,
								a.streamMsg,
								a.streamRun,
								a.streamArts,
								a.streamActive,
								opts,
							)
							ui.Show(func() bool {
								return !a.streamActive.Get() && revSig.Get()
							}, func() {
								curMsg := a.streamMsg.Get()
								c.renderAgentReplyActions(th, curMsg, a.streamRun.Get())
							})
						})
					continue
				}

				// Static historical assistant message (zero streaming signal subscriptions).
				revSig := a.revealedSignal(m.ID, true)
				opts := baseOpts
				opts.OnRevealed = func(rev bool) {
					if revSig.Peek() != rev {
						revSig.Set(rev)
					}
				}
				var msgRun *harness.Run
				if lastRun != nil && lastRun.MessageID == m.ID {
					msgRun = lastRun
				}
				ui.Column().
					Label("Agent Assistant Reply").
					Style(s.Width(s.Fill), s.Gap(6)).
					Children(func() {
						renderAssistantMessageParts(replyState, m, msgRun, arts, false, opts)
						ui.Show(revSig.Get, func() {
							c.renderAgentReplyActions(th, m, msgRun)
						})
					})
			}
		})
}

func (c *Controller) buildAgentReplyOptions(panelWidth ui.Reader[float32], threadID string) AgentReplyOptions {
	a := c.agentShell
	return AgentReplyOptions{
		SidebarWidthSig: panelWidth,
		DisableAnim:     c.disableAnimations.Peek(),
		OnSeek: func(sec float64) {
			a.seekSeconds(sec)
		},
		OnDecideTool: func(decision harness.ApprovalDecision) {
			if svc := a.service(); svc != nil {
				_ = svc.ResolveApproval(decision.RequestID, decision)
			}
		},
		OnUIRespond: func(text string, resp harness.UIResponse) {
			if svc := a.service(); svc != nil {
				_ = svc.RespondUI(resp.RequestID, resp)
			}
			if strings.TrimSpace(text) != "" {
				a.sendPrompt(text)
			}
		},
		OnSaveArtifact: func(art agent.ArtifactRef) {
			a.saveArtifact(art)
		},
		OnSaveTableCSV: func(csvData string) {
			a.saveBytesToFile("table.csv", []byte(csvData))
		},
	}
}

func (c *Controller) renderAgentUserMessage(th harness.Thread, branch []harness.Message, idx int, arts []agent.ArtifactRef) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ctx := ui.Current()
	msg := branch[idx]

	hovered := ui.NewSignal(false)
	copied := ui.NewSignal(false)
	var cancelCopied func()
	ui.OnCleanup(func() {
		if cancelCopied != nil {
			cancelCopied()
		}
	})

	artMap := indexArtifacts(arts)
	replyState := a.replyUIState(th.ID)
	siblings, siblingIdx := harness.SiblingVersions(&th, msg.ID)

	nextAssistantID := ""
	if idx+1 < len(branch) && branch[idx+1].Role == "assistant" {
		nextAssistantID = branch[idx+1].ID
	}
	canRegenerate := nextAssistantID != "" || idx == len(branch)-1

	hasText := strings.TrimSpace(msg.Text) != ""
	bare := !hasText && len(msg.ImageIDs) > 0

	renderAttachments := func() {
		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
			for _, imgID := range msg.ImageIDs {
				art, ok := artMap[imgID]
				if !ok {
					continue
				}
				bmpSig := replyState.loadArtifactBitmap(art.FilePath)
				ui.Box().
					Style(
						s.Width(52),
						s.Height(52),
						s.Radius(8),
						s.Background(s.Hex("#141519")),
						s.Overflow(s.Clip),
					).
					Children(func() {
						ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
							ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
								Fit(ui.Cover).
								Style(s.Width(52), s.Height(52))
						})
					})
			}
		})
	}

	userToolbarBtnStyle := []s.Attr{
		s.Width(22.75),
		s.Height(22.75),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Transparent),
		s.TextColor(tk.textMuted),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Hex("#2d2d33").Alpha(0.5)), s.TextColor(tk.textPrimary)),
		s.Disabled(s.Opacity(0.35)),
	}

	toolbarFadeTr := &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		Opacity: true,
	}

	ui.Column().
		Label("Agent User Message").
		Style(s.Width(s.Fill), s.Align(s.End)).
		OnHover(func(in bool) { hovered.Set(in) }).
		Children(func() {
			// Verbatim Alma mzUserBubble (mz_user.go):
			// MaxWidth(80%), Padding(9.75, 13), Radius(24, 4, 24, 24), no border,
			// Background #232327, TextColor #ededf1, Overflow Clip.
			if bare {
				ui.Column().
					Label("Agent User Bubble").
					Style(
						s.Align(s.End),
						s.MaxWidth(s.Percent(80)),
						s.TextColor(s.Hex("#ededf1")),
						s.Gap(6),
					).
					Children(func() {
						renderAttachments()
					})
			} else {
				ui.Column().
					Label("Agent User Bubble").
					Style(
						s.MaxWidth(s.Percent(80)),
						s.Padding(9.75, 13),
						s.Radius(24, 4, 24, 24),
						s.BorderWidth(0),
						s.Background(s.Hex("#232327")),
						s.TextColor(s.Hex("#ededf1")),
						s.Overflow(s.Clip),
						s.Gap(6),
					).
					Children(func() {
						if hasText {
							ui.Text(msg.Text).
								Selectable().
								Style(
									s.FontSize(14),
									s.LineHeight(1.5),
									s.TextColor(s.Hex("#ededf1")),
								)
						}
						if len(msg.ImageIDs) > 0 {
							renderAttachments()
						}
					})
			}

			// Verbatim Alma msgUser hover-faded icon-only toolbar (messages_edit.go).
			tbAttrs := []s.Attr{
				s.Margin(6, 0, 0, 0),
				s.Padding(0, 6.5),
				s.Height(22.75),
				s.Gap(3.25),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Dynamic(func() s.Attr {
					if hovered.Get() || copied.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			}
			if !c.disableAnimations.Peek() {
				tbAttrs = append(tbAttrs, ui.Animate(toolbarFadeTr))
			}

			ui.Row().
				Label("Agent User Toolbar").
				Style(tbAttrs...).
				Children(func() {
					// 1. Clock send time (11px, tnum, tk.textMuted)
					if !msg.CreatedAt.IsZero() {
						ui.Row().
							Style(s.Height(22.75), s.Padding(0, 3.25), s.Align(s.Center)).
							Tooltip(msg.CreatedAt.Local().Format("2006-01-02 15:04:05")).
							Children(func() {
								ui.Text(msg.CreatedAt.Local().Format("15:04")).Style(
									s.FontSize(11),
									s.LineHeight(1.4),
									s.FontFeatures("tnum"),
									s.TextColor(tk.textMuted),
									s.NoWrap(true),
								)
							})
					}

					// 2. Copy icon button (turns Alma sage green #9ac3a4 checkmark for 1.5s)
					if hasText {
						ui.ButtonBase().
							Label(agentT("sidebar.agent.actions.copyUserMessage", "Copy message")).
							Tooltip(agentT("sidebar.agent.actions.copy", "Copy")).
							Style(
								s.Width(22.75),
								s.Height(22.75),
								s.Radius(8),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.Transparent),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(s.Hex("#2d2d33").Alpha(0.5))),
								s.Dynamic(func() s.Attr {
									if copied.Get() {
										return s.TextColor(s.Hex("#9ac3a4"))
									}
									return s.TextColor(tk.textMuted)
								}),
							).
							OnClick(func() {
								copyTextToClipboard(ctx, msg.Text)
								copied.Set(true)
								if cancelCopied != nil {
									cancelCopied()
								}
								cancelCopied = ctx.After(1500*time.Millisecond, func() {
									copied.Set(false)
								})
							}).
							Children(func() {
								ui.Icon(func() *ui.SVG {
									if copied.Get() {
										return sbIcon("check")
									}
									return sbIcon("copy")
								}).Style(s.Width(10), s.Height(10))
							})
					}

					// 3. Regenerate icon button (when assistant reply follows or this is last message)
					if canRegenerate {
						regenDisabled := func() bool {
							_ = a.providersRev.Get()
							return a.streamActive.Get() || !a.hasEnabledProvider()
						}
						ui.ButtonBase().
							Label(agentT("sidebar.agent.actions.regenerate", "Regenerate")).
							Tooltip(agentT("sidebar.agent.actions.regenerate", "Regenerate")).
							Disabled(regenDisabled).
							Style(userToolbarBtnStyle...).
							OnClick(func() {
								if nextAssistantID != "" {
									a.rerunMessage(nextAssistantID)
									return
								}
								// Last user message with no assistant reply: resend cleanly.
								a.editingParentID = msg.ParentID
								a.editingImageIDs = slices.Clone(msg.ImageIDs)
								a.submitEditedMessage(msg.Text, msg.ImageIDs)
							}).
							Children(func() {
								ui.Icon(sbIcon("rotate-ccw")).Style(s.Width(10), s.Height(10))
							})
					}

					// 4. Edit icon button (triggers Alma Edit-in-Composer!)
					ui.ButtonBase().
						Label(agentT("sidebar.agent.editMessage", "Edit")).
						Tooltip(agentT("sidebar.agent.editMessage", "Edit")).
						Style(userToolbarBtnStyle...).
						OnClick(func() {
							a.startEditMessage(msg)
						}).
						Children(func() {
							ui.Icon(sbIcon("pencil")).Style(s.Width(10), s.Height(10))
						})

					// 5. Version Pager (< 1/N >) when user message has sibling branches
					if len(siblings) > 1 && siblingIdx >= 0 {
						ui.Row().
							Label("User Branch Switcher").
							Style(s.Align(s.Center), s.Gap(1)).
							Children(func() {
								prevDisabled := siblingIdx <= 0
								nextDisabled := siblingIdx >= len(siblings)-1
								pagerBtnStyle := []s.Attr{
									s.Width(19.5),
									s.Height(19.5),
									s.Radius(6),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(s.Transparent),
									s.TextColor(tk.textMuted),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(s.Hex("#2d2d33").Alpha(0.5)), s.TextColor(tk.textPrimary)),
									s.Disabled(s.Opacity(0.35)),
								}
								ui.ButtonBase().
									Label(agentT("sidebar.agent.branch.previous", "Previous version")).
									Disabled(prevDisabled).
									Style(pagerBtnStyle...).
									OnClick(func() {
										if siblingIdx > 0 {
											a.switchBranch(siblings[siblingIdx-1].ID)
										}
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-left")).Style(s.Width(11.4), s.Height(11.4))
									})
								ui.Text(fmt.Sprintf("%d/%d", siblingIdx+1, len(siblings))).Style(
									s.FontSize(11),
									s.LineHeight(1.4),
									s.FontFeatures("tnum"),
									s.TextColor(tk.textMuted),
									s.Padding(0, 2),
									s.NoWrap(true),
								)
								ui.ButtonBase().
									Label(agentT("sidebar.agent.branch.next", "Next version")).
									Disabled(nextDisabled).
									Style(pagerBtnStyle...).
									OnClick(func() {
										if siblingIdx+1 < len(siblings) {
											a.switchBranch(siblings[siblingIdx+1].ID)
										}
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-right")).Style(s.Width(11.4), s.Height(11.4))
									})
							})
					}
				})
		})
}

// renderAgentOverlays hosts Sidebar-clamped Agent modal overlays (History sheet
// and Share Card dialog) strictly inside the Trailing Sidebar Surface so zero
// pixels ever overflow leftward over the HDR Native Underlay video stage.
func (c *Controller) renderAgentOverlays(panelWidth ui.Reader[float32]) {
	if c.agentShell == nil {
		return
	}
	a := c.agentShell
	ui.Show(a.historyOpen.Get, func() {
		c.renderAgentHistorySheet(panelWidth)
	})
	ui.Show(a.shareDialogOpen.Get, func() {
		c.renderAgentShareCardDialog(panelWidth)
	})
}

func harnessArtifactsToRefs(list []harness.Artifact) []agent.ArtifactRef {
	if len(list) == 0 {
		return nil
	}
	out := make([]agent.ArtifactRef, len(list))
	for i, art := range list {
		out[i] = agent.ArtifactRef{
			ID:         art.ID,
			ThreadID:   art.ThreadID,
			RunID:      art.RunID,
			Kind:       art.Kind,
			Name:       art.Name,
			FilePath:   art.FilePath,
			PosterPath: art.PosterPath,
			StartSec:   art.StartSec,
			EndSec:     art.EndSec,
			Width:      art.Width,
			Height:     art.Height,
			CreatedAt:  art.CreatedAt,
		}
	}
	return out
}

func formatModelRef(providerID, modelID string) string {
	if providerID == "" {
		return modelID
	}
	if modelID == "" {
		return providerID
	}
	return providerID + "/" + modelID
}
