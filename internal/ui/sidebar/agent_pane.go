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

	mu          sync.RWMutex
	ensureFn    func() (*agent.Service, error)
	svc         *agent.Service
	unsubEvents func()
	unbindMedia func()
	boundURL    string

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
	threads         map[string]*harness.Thread
	latestRuns      map[string]*harness.Run
	artifacts       map[string][]agent.ArtifactRef
	tabStatuses     map[string]*agentTabStatus
	threadToTab     map[string]string
	pinnedSkills    []agentSkillTabInfo
	allSkills       []skills.Skill
	extraOpenSkills []string
	openChats       []agentChatTabInfo
	allThreads      []harness.ThreadSummary
	providers       []harness.ProviderConfig
	discoveredCLIs  []acpcli.CLI
	replyUIStates   map[string]*AgentReplyUIState
	revealedSigs    map[string]*ui.Signal[bool]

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
	editingText      *ui.Signal[string]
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
		replyUIStates:    make(map[string]*AgentReplyUIState),
		revealedSigs:     make(map[string]*ui.Signal[bool]),
		selectedModelRef: ui.NewSignal(""),
		selectedThinking: ui.NewSignal(harness.ThinkingMedium),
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
		editingText:      ui.NewSignal(""),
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

func (a *agentShellState) ensureService() (*agent.Service, error) {
	a.mu.Lock()
	if a.svc != nil {
		svc := a.svc
		a.mu.Unlock()
		return svc, nil
	}
	fn := a.ensureFn
	a.mu.Unlock()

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
	if a.svc != nil {
		existing := a.svc
		a.mu.Unlock()
		return existing, nil
	}
	a.svc = svc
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
	unsub := svc.Subscribe(a.handleEvent)
	a.mu.Lock()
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
}

func (a *agentShellState) close() {
	a.mu.Lock()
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

	providers, _ := svc.ListProviders(ctx)
	var defaultModelRef string
	for _, p := range providers {
		if p.Enabled {
			defaultModelRef = formatModelRef(p.ID, p.ModelID)
			break
		}
	}

	a.mu.Lock()
	a.allSkills = allSkills
	a.pinnedSkills = pinned
	a.providers = providers
	a.mu.Unlock()

	a.ctrl.dispatch(func() {
		if a.selectedModelRef.Peek() == "" && defaultModelRef != "" {
			a.selectedModelRef.Set(defaultModelRef)
		}
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
		a.providersRev.Update(func(v uint64) uint64 { return v + 1 })
	})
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
	a.ctrl.dispatch(func() {
		a.applyEventOnUI(ev)
	})
}

func (a *agentShellState) applyEventOnUI(ev harness.Event) {
	switch ev.Type {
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

func (a *agentShellState) scanLocalCLIs() {
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		return
	}
	if a.scanningCLIs.Peek() {
		return
	}
	a.scanningCLIs.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		clis := svc.DiscoverCLIs(ctx)
		a.mu.Lock()
		a.discoveredCLIs = clis
		a.mu.Unlock()
		a.ctrl.dispatch(func() {
			a.scanningCLIs.Set(false)
			a.providersRev.Update(func(v uint64) uint64 { return v + 1 })
		})
	}()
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
	}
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

					// Zero-config empty state when no provider is configured and thread has no messages.
					if !hasProvider && len(branch) == 0 {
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
					c.renderAgentUserMessage(th, m, arts)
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

func (c *Controller) renderAgentUserMessage(th harness.Thread, msg harness.Message, arts []agent.ArtifactRef) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	hovered := ui.NewSignal(false)
	artMap := indexArtifacts(arts)
	replyState := a.replyUIState(th.ID)

	ui.Column().
		Style(s.Width(s.Fill), s.Align(s.End), s.Gap(4)).
		OnHover(func(in bool) { hovered.Set(in) }).
		Children(func() {
			ui.Show(func() bool { return a.editingMsgID.Get() == msg.ID }, func() {
				// Inline edit mode for branching resend.
				ui.Column().
					Label("Edit User Message").
					Style(
						s.Width(s.Fill),
						s.Padding(10),
						s.Radius(12),
						s.Background(s.Hex("#1E2026")),
						s.BorderWidth(1),
						s.BorderColor(tk.accent.Alpha(0.50)),
						s.Gap(8),
					).
					Children(func() {
						ta := ui.TextArea(a.editingText).
							Lines(2, 6).
							Placeholder(agentT("sidebar.agent.composerPlaceholder", "Ask about this video…"))
						ta.Style(
							s.Width(s.Fill),
							s.FontSize(13.5),
							s.TextColor(tk.textPrimary),
							s.Background(s.Transparent),
						)
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
							ui.ButtonBase().
								Label(agentT("sidebar.agent.cancel", "Cancel")).
								Style(
									s.Height(26),
									s.Padding(0, 10),
									s.Radius(6),
									s.Background(s.Transparent),
									s.BorderWidth(1),
									s.BorderColor(tk.border),
									s.TextColor(tk.textSecondary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.hoverBg)),
								).
								OnClick(func() {
									a.editingMsgID.Set("")
									a.editingText.Set("")
								}).
								Children(func() {
									ui.Text(agentT("sidebar.agent.cancel", "Cancel")).Style(s.FontSize(12))
								})
							ui.ButtonBase().
								Label(agentT("sidebar.agent.saveAndResend", "Save & Resend")).
								Style(
									s.Height(26),
									s.Padding(0, 10),
									s.Radius(6),
									s.Background(tk.accent),
									s.TextColor(tk.accentText),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.accent.Alpha(0.90))),
								).
								OnClick(func() {
									edited := strings.TrimSpace(a.editingText.Peek())
									a.editingMsgID.Set("")
									a.editingText.Set("")
									if edited != "" {
										a.sendPromptWithParent(edited, msg.ParentID, msg.ImageIDs)
									}
								}).
								Children(func() {
									ui.Text(agentT("sidebar.agent.saveAndResend", "Save & Resend")).Style(s.FontSize(12), s.FontWeight(s.Medium))
								})
						})
					})
			}, func() {
				// Standard right-aligned dark user bubble.
				ui.Column().
					Style(
						s.MaxWidth(340),
						s.Padding(9, 13),
						s.Radius(16, 16, 4, 16),
						s.Background(s.Hex("#202229")),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.10)),
						s.Gap(6),
					).
					Children(func() {
						if len(msg.ImageIDs) > 0 {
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
						if strings.TrimSpace(msg.Text) != "" {
							ui.Text(msg.Text).Style(
								s.FontSize(13.5),
								s.LineHeight(1.5),
								s.TextColor(tk.textPrimary),
							)
						}
					})

				// Hover edit action button.
				ui.Show(hovered.Get, func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.ButtonBase().
							Label(agentT("sidebar.agent.editMessage", "Edit")).
							Tooltip(agentT("sidebar.agent.editMessage", "Edit")).
							Style(
								s.Height(22),
								s.Padding(0, 6),
								s.Radius(5),
								s.Gap(4),
								s.Align(s.Center),
								s.Background(s.Transparent),
								s.TextColor(tk.textMuted),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
							).
							OnClick(func() {
								a.editingText.Set(msg.Text)
								a.editingMsgID.Set(msg.ID)
							}).
							Children(func() {
								ui.Icon(sbIcon("pencil")).Style(s.Width(11), s.Height(11))
								ui.Text(agentT("sidebar.agent.editMessage", "Edit")).Style(s.FontSize(11))
							})
					})
				})
			})
		})
}

// renderAgentOverlays hosts all Sidebar-clamped Agent overlays (Skill Switcher dropdown,
// History sheet, and Share Card dialog) strictly inside the Trailing Sidebar Surface
// so zero pixels ever overflow leftward over the HDR Native Underlay video stage.
func (c *Controller) renderAgentOverlays(panelWidth ui.Reader[float32]) {
	if c.agentShell == nil {
		return
	}
	a := c.agentShell
	ui.Show(a.skillMenuOpen.Get, func() {
		c.renderAgentSkillSwitcherOverlay()
	})
	ui.Show(a.historyOpen.Get, func() {
		c.renderAgentHistorySheet(panelWidth)
	})
	ui.Show(a.shareDialogOpen.Get, func() {
		c.renderAgentShareCardDialog(panelWidth)
	})
}

// renderAgentSkillSwitcherOverlay renders the ▾ Skill & Tab switcher dropdown
// strictly clamped inside the Sidebar surface bounds.
func (c *Controller) renderAgentSkillSwitcherOverlay() {
	tk := cinemaSidebarTokens
	a := c.agentShell

	ui.Box().
		Label("Agent Skill Switcher Backdrop").
		Style(
			s.Position(s.Absolute),
			s.Top(sidebarTabBarHeight),
			s.Right(0),
			s.Bottom(0),
			s.Left(0),
			s.Background(s.RGBA(0, 0, 0, 0.25)),
		).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				a.skillMenuOpen.Set(false)
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				a.skillMenuOpen.Set(false)
				return true
			case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
				return true
			}
			return false
		}).
		Children(func() {
			ui.Column().
				Label("Agent Skill Switcher Menu").
				Style(
					s.Position(s.Absolute),
					s.Top(6),
					s.Right(8),
					s.Width(260),
					s.MaxWidth(360),
					s.MaxHeight(360),
					s.Padding(6),
					s.Radius(10),
					s.Background(s.Hex("#141519")),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.55)}),
					s.Gap(2),
					s.Overflow(s.Scroll),
				).
				OnPointer(func(ev ui.PointerEvent) {
					// Absorb click inside panel so backdrop doesn't close prematurely.
				}).
				Children(func() {
					ui.Text(agentT("sidebar.agent.allSkills", "Skills")).Style(
						s.Padding(4, 8),
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextColor(tk.textMuted),
					)
					ui.Dynamic(func() {
						_ = a.tabsRev.Get()
						a.mu.RLock()
						all := slices.Clone(a.allSkills)
						a.mu.RUnlock()
						if len(all) == 0 {
							for _, name := range agent.DefaultSidebarSkillNames() {
								all = append(all, skills.Skill{Name: name})
							}
						}
						for _, sk := range all {
							skItem := sk
							lbl := skillDisplayLabel(skItem.Name)
							ui.ButtonBase().
								Label(lbl).
								Style(
									s.Width(s.Fill),
									s.Padding(7, 8),
									s.Radius(6),
									s.Gap(8),
									s.Align(s.Center),
									s.Background(s.Transparent),
									s.TextColor(tk.textPrimary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.hoverBg)),
								).
								OnClick(func() {
									a.skillMenuOpen.Set(false)
									c.OpenAgentSkill(skItem.Name)
								}).
								Children(func() {
									ui.Icon(sbIcon(skillIconName(skItem.Name))).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Text(lbl).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))
										if skItem.Description != "" {
											ui.Text(skItem.Description).Style(
												s.FontSize(11),
												s.TextColor(tk.textMuted),
												s.MaxLines(1),
												s.Ellipsis("…"),
											)
										}
									})
								})
						}
					})
				})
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
