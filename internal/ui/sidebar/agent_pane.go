package sidebar

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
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
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
)

const (
	agentOverviewTabKey = "agent:overview"

	// Status dot colors (6px indicators on Agent tabs).
	agentStatusColorRunning = "#F59E0B" // amber
	agentStatusColorUnread  = "#10B981" // emerald
	agentStatusColorError   = "#EF4444" // red

	// Alma motion parity constants (mp_messages.go, chatview_list.go).
	mpFloatDur     = 450 * time.Millisecond
	mpSheenDur     = 900 * time.Millisecond
	mpSheenDelay   = 100 * time.Millisecond
	mpEntryWindow  = 4000 * time.Millisecond
	mpSheenOpacity = float32(0.55)
	mpThreadDur    = 120 * time.Millisecond
	cvBtnHoverDur  = 200 * time.Millisecond
	cvBtnFadeDur   = 180 * time.Millisecond
)

var (
	mpFloatCurve          = ui.CubicBezier(0.22, 1, 0.36, 1)
	mpCSSEaseOut          = ui.CubicBezier(0, 0, 0.58, 1)
	mpThreadCurve         = ui.CubicBezier(0.25, 0.1, 0.25, 1)
	agentScrollSmoothAnim = ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  320 * time.Millisecond,
			Bounce:    0,
			Precision: 0.5,
		},
	}
	cvScrollBtnHoverTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: cvBtnHoverDur,
			Ease:     ui.EaseOut,
		},
		Colors: true,
		Pose:   true,
	}
	cvScrollBtnFadeAnim = ui.Animation{
		Duration:  cvBtnFadeDur,
		Ease:      ui.EaseOut,
		NonMotion: true,
	}
)

// mpFloatIn ports Alma's userMessageFloatIn (mp_messages.go) at linear time
// fraction u ∈ [0, 1]: 0%→70% rises from (y +18, scale .95, opacity 0, shadow
// 0 24 36 .15) to (y -4, scale 1.02, opacity 1, shadow 0 16 24 .10), then
// 70%→100% settles to rest with shadow easing to 0.
func mpFloatIn(u float32) (op, y, sc, shY, shBlur, shA float32) {
	u = min(max(u, 0), 1)
	if u < 0.7 {
		e := mpFloatCurve(u / 0.7)
		return e, 18 + (-4-18)*e, 0.95 + (1.02-0.95)*e, 24 - 8*e, 36 - 12*e, 0.15 - 0.05*e
	}
	e := mpFloatCurve((u - 0.7) / 0.3)
	return 1, -4 * (1 - e), 1.02 - 0.02*e, 16 * (1 - e), 24 * (1 - e), 0.1 * (1 - e)
}

// mpSheen ports Alma's userMessageSheen (mp_messages.go) at linear time
// fraction u ∈ [0, 1]: x as a fraction of the bubble width (-1.2 → +1.4) and
// opacity (0 → .55 at 30% → 0 at 100%) on CSS ease-out.
func mpSheen(u float32) (x, op float32) {
	u = min(max(u, 0), 1)
	x = -1.2 + 2.6*mpCSSEaseOut(u)
	if u < 0.3 {
		return x, mpSheenOpacity * mpCSSEaseOut(u/0.3)
	}
	return x, mpSheenOpacity * (1 - mpCSSEaseOut((u-0.3)/0.7))
}

type agentScrollReq struct {
	seq    uint64
	smooth bool
}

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
	svc            *agent.Service
	unsubEvents    func()
	unbindMedia    func()
	boundMediaKey  string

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

	// Auto-scroll state (persists across view mounts & thread switches).
	scrollState       *ui.ScrollState
	stickToBottom     *ui.Signal[bool]
	scrollToBottomReq *ui.Signal[agentScrollReq]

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
	userEntryAt      map[string]time.Time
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
	draft                   *ui.Signal[string]
	attachments             *ui.Signal[[]harness.ImageAttachment]
	mentionOpen             *ui.Signal[bool]
	mentionQuery            *ui.Signal[string]
	mentionStartRune        *ui.Signal[int]
	mentionIdx              *ui.Signal[int]
	modelMenuOpen           *ui.Signal[bool]
	modelSearch             *ui.Signal[string]
	skillMenuOpen           *ui.Signal[bool]
	historyOpen             *ui.Signal[bool]
	shareDialogOpen         *ui.Signal[bool]
	shareDialogMsg          *ui.Signal[harness.Message]
	replyMoreMsgID          *ui.Signal[string]
	editingMsgID            *ui.Signal[string]
	editingThreadID         string
	editingParentID         string
	editingImageIDs         []string
	composerFocusReq        *ui.Signal[uint64]
	overviewRawMode         *ui.Signal[bool]
	composerError           *ui.Signal[string]
	composerErrorMissingSub *ui.Signal[bool]

	// Optional injectable hooks for deterministic headless testing.
	pickImagesFn     func() ([]string, error)
	saveFileFn       func(suggestedName string, data []byte) (string, error)
	copyImageFn      func(pngBytes []byte) error
	playbackOverride *ui.Signal[agentPlaybackTime]
}

func newAgentShellState(ctrl *Controller) *agentShellState {
	initKey := ""
	if ctrl != nil {
		initKey = agent.MediaKeyForSnapshot(ctrl.snap.Peek())
	}
	return &agentShellState{
		ctrl:                    ctrl,
		configured:              ui.NewSignal(false),
		initErr:                 ui.NewSignal(""),
		mediaKey:                ui.NewSignal(initKey),
		activeTabKey:            ui.NewSignal(agentOverviewTabKey),
		activeThreadID:          ui.NewSignal(""),
		tabsRev:                 ui.NewSignal[uint64](0),
		statusRev:               ui.NewSignal[uint64](0),
		historyRev:              ui.NewSignal[uint64](0),
		providersRev:            ui.NewSignal[uint64](0),
		branchRev:               ui.NewSignal[uint64](0),
		scrollState:             ui.NewScrollState(),
		stickToBottom:           ui.NewSignal(true),
		scrollToBottomReq:       ui.NewSignal(agentScrollReq{}),
		streamMsgID:             ui.NewSignal(""),
		streamMsg:               ui.NewSignalFunc(harness.Message{}, nil),
		streamRun:               ui.NewSignalFunc[*harness.Run](nil, nil),
		streamArts:              ui.NewSignalFunc[[]agent.ArtifactRef](nil, nil),
		streamActive:            ui.NewSignal(false),
		contextStatus:           ui.NewSignalFunc[*harness.ContextStatus](nil, nil),
		threads:                 make(map[string]*harness.Thread),
		latestRuns:              make(map[string]*harness.Run),
		artifacts:               make(map[string][]agent.ArtifactRef),
		tabStatuses:             make(map[string]*agentTabStatus),
		threadToTab:             make(map[string]string),
		userEntryAt:             make(map[string]time.Time),
		providerModels:          make(map[string][]acpcli.ModelInfo),
		probingProviders:        make(map[string]bool),
		probedProviders:         make(map[string]bool),
		replyUIStates:           make(map[string]*AgentReplyUIState),
		revealedSigs:            make(map[string]*ui.Signal[bool]),
		selectedModelRef:        ui.NewSignal(""),
		selectedThinking:        ui.NewSignal(harness.ThinkingLevel("")),
		scanningCLIs:            ui.NewSignal(false),
		draft:                   ui.NewSignal(""),
		attachments:             ui.NewSignalFunc[[]harness.ImageAttachment](nil, nil),
		mentionOpen:             ui.NewSignal(false),
		mentionQuery:            ui.NewSignal(""),
		mentionStartRune:        ui.NewSignal(-1),
		mentionIdx:              ui.NewSignal(0),
		modelMenuOpen:           ui.NewSignal(false),
		modelSearch:             ui.NewSignal(""),
		skillMenuOpen:           ui.NewSignal(false),
		historyOpen:             ui.NewSignal(false),
		shareDialogOpen:         ui.NewSignal(false),
		shareDialogMsg:          ui.NewSignalFunc(harness.Message{}, nil),
		replyMoreMsgID:          ui.NewSignal(""),
		editingMsgID:            ui.NewSignal(""),
		composerFocusReq:        ui.NewSignal[uint64](0),
		overviewRawMode:         ui.NewSignal(false),
		composerError:           ui.NewSignal(""),
		composerErrorMissingSub: ui.NewSignal(false),
		playbackOverride:        ui.NewSignal(agentPlaybackTime{}),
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

	key := ""
	if a.ctrl != nil {
		key = agent.MediaKeyForSnapshot(a.ctrl.snap.Peek())
	}
	a.ctrl.dispatch(func() {
		if a.mediaKey.Peek() != key {
			a.mediaKey.Set(key)
		}
	})
	a.bindMediaForKey(svc, key)
	a.refreshMetadataSync(svc)
	a.reloadMediaThreadsSync(svc, key)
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

func (a *agentShellState) bindMediaForKey(svc *agent.Service, mediaKey string) {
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
	a.boundMediaKey = mediaKey
	a.mu.Unlock()
	if oldUnbind != nil {
		oldUnbind()
	}
}

func (a *agentShellState) onMediaKeyChanged(key string) {
	if a.mediaKey.Peek() != key {
		a.mediaKey.Set(key)
		a.clearComposerError()
	}
	svc := a.service()
	if svc == nil {
		// Strictly lazy: do not initialize Agent on media switch before first Agent interaction.
		return
	}
	a.mu.RLock()
	same := a.boundMediaKey == key
	a.mu.RUnlock()
	if !same {
		a.bindMediaForKey(svc, key)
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
		if curTab := a.activeTabKey.Peek(); strings.HasPrefix(curTab, "agent:chat:") {
			tid := strings.TrimPrefix(curTab, "agent:chat:")
			a.mu.RLock()
			_, belongs := a.threadToTab[tid]
			var fallbackChatID string
			if !belongs && len(a.openChats) > 0 {
				fallbackChatID = a.openChats[0].ID
			}
			a.mu.RUnlock()
			if !belongs {
				if fallbackChatID != "" {
					a.activeTabKey.Set(agentChatTabKey(fallbackChatID))
				} else {
					a.activeTabKey.Set(agentOverviewTabKey)
				}
				a.activeThreadID.Set("")
			}
		}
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
	// Switching or loading a thread snaps cleanly to the latest bottom message.
	a.requestScrollToBottom(false)
}

func (a *agentShellState) requestScrollToBottom(smooth bool) {
	if a == nil {
		return
	}
	a.stickToBottom.Set(true)
	a.scrollToBottomReq.Update(func(prev agentScrollReq) agentScrollReq {
		return agentScrollReq{seq: prev.seq + 1, smooth: smooth}
	})
	if !smooth {
		a.scrollState.ScrollTo(0, math.MaxFloat32)
	}
}

func (a *agentShellState) claimUserEntry(msgID string) bool {
	if a == nil || msgID == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.userEntryAt[msgID]
	if !ok {
		return false
	}
	delete(a.userEntryAt, msgID)
	return time.Since(t) <= mpEntryWindow
}

func (a *agentShellState) lookupBranchMessage(tid, msgID string) (harness.Message, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	th := a.threads[tid]
	if th == nil {
		return harness.Message{}, false
	}
	for _, m := range th.Messages {
		if m.ID == msgID {
			return m, true
		}
	}
	return harness.Message{}, false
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
			if incoming.Role == "user" {
				if _, exists := a.userEntryAt[incoming.ID]; !exists {
					if incoming.CreatedAt.IsZero() || time.Since(incoming.CreatedAt) <= mpEntryWindow {
						a.userEntryAt[incoming.ID] = time.Now()
					}
				}
			}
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
	c.setTrailingGroup(GroupAgent)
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
	c.setTrailingGroup(GroupAgent)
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
	c.setTrailingGroup(GroupAgent)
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
		c.setTrailingGroup(GroupAgent)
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
	c.setTrailingGroup(GroupAgent)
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

type agentSubtitleAvailability uint8

const (
	agentSubAvailable agentSubtitleAvailability = iota
	agentSubNone
	agentSubBitmapOnly
)

func (a *agentShellState) subtitleAvailability() agentSubtitleAvailability {
	if a == nil || a.ctrl == nil || a.ctrl.core == nil {
		return agentSubAvailable
	}
	sn := a.ctrl.snap.Peek()
	for _, tr := range sn.SubTracks {
		if tr.ID > 0 && subtitle.IsTextSubtitleCodec(tr.Codec) {
			return agentSubAvailable
		}
	}
	if len(sn.SubTracks) > 0 {
		return agentSubBitmapOnly
	}
	return agentSubNone
}

func (a *agentShellState) setComposerError(msg string, missingSub bool) {
	a.composerErrorMissingSub.Set(missingSub && msg != "")
	a.composerError.Set(msg)
}

func (a *agentShellState) clearComposerError() {
	if a.composerErrorMissingSub.Peek() {
		a.composerErrorMissingSub.Set(false)
	}
	if a.composerError.Peek() != "" {
		a.composerError.Set("")
	}
}

func tabKeyRequiresTranscript(tabKey string) bool {
	if tabKey == agentOverviewTabKey {
		return true
	}
	if strings.HasPrefix(tabKey, "agent:skill:") {
		return agent.SkillRequiresTranscript(strings.TrimPrefix(tabKey, "agent:skill:"))
	}
	return false
}

// checkTranscriptReadyForPrompt verifies that text subtitles are available
// whenever the user triggers a transcript-dependent skill (summary/overview,
// mind map, FAQ, translate, etc.) or @transcript reference.
func (a *agentShellState) checkTranscriptReadyForPrompt(text, tabKey string) bool {
	needsTranscript := agent.PromptRequiresTranscript(text)
	if !needsTranscript && strings.TrimSpace(text) == "" && tabKeyRequiresTranscript(tabKey) {
		needsTranscript = true
	}
	if !needsTranscript {
		return true
	}
	switch a.subtitleAvailability() {
	case agentSubNone:
		a.setComposerError(
			agentT(
				"sidebar.agent.noSubtitlesError",
				"This video has no subtitles. Load an external subtitle file first to run summary, translation, or other transcript actions.",
			),
			true,
		)
		return false
	case agentSubBitmapOnly:
		a.setComposerError(
			agentT(
				"sidebar.agent.bitmapSubtitlesOnlyError",
				"This video only has image-based subtitles, which cannot be read as text. Load a text subtitle file first to run summary, translation, or other transcript actions.",
			),
			true,
		)
		return false
	default:
		return true
	}
}

func (a *agentShellState) submitEditedMessage(text string, newImageIDs []string) {
	if !a.checkTranscriptReadyForPrompt(text, "") {
		return
	}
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
			a.setComposerError(err.Error(), false)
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
	a.clearComposerError()
	a.requestScrollToBottom(true)
	if _, err := svc.Send(ctx, req); err != nil {
		if resetRoot && prevLeafID != "" {
			_ = svc.Store.SetLeafID(ctx, tid, prevLeafID)
		}
		a.setComposerError(err.Error(), false)
	}
}

func (a *agentShellState) sendPrompt(text string) {
	a.sendPromptWithParent(text, "", nil)
}

func (a *agentShellState) sendPromptWithParent(text, parentID string, imageIDs []string) {
	if !a.checkTranscriptReadyForPrompt(text, "") {
		return
	}
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		if err != nil {
			a.setComposerError(err.Error(), false)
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
	a.clearComposerError()
	a.requestScrollToBottom(true)
	if _, err := svc.Send(context.Background(), req); err != nil {
		a.setComposerError(err.Error(), false)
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
	var parentText string
	a.mu.RLock()
	if th := a.threads[tid]; th != nil {
		var parentID string
		for _, m := range th.Messages {
			if m.ID == assistantID {
				parentID = m.ParentID
				break
			}
		}
		if parentID != "" {
			for _, m := range th.Messages {
				if m.ID == parentID {
					parentText = m.Text
					break
				}
			}
		}
	}
	a.mu.RUnlock()
	if !a.checkTranscriptReadyForPrompt(parentText, a.activeTabKey.Peek()) {
		return
	}
	req := harness.SendRequest{
		ThreadID:      tid,
		ModelRef:      a.selectedModelRef.Peek(),
		ThinkingLevel: a.selectedThinking.Peek(),
		Locale:        i18n.Locale(),
	}
	a.clearComposerError()
	a.requestScrollToBottom(true)
	if _, err := svc.Rerun(context.Background(), req, assistantID); err != nil {
		a.setComposerError(err.Error(), false)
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

	scrollState := a.scrollState
	stickToBottom := a.stickToBottom
	dockHeight := ui.NewSignal(float32(44))
	svHeight := ui.NewSignal(float32(0))
	emptyMinH := ui.NewMemo(func() float32 {
		h := svHeight.Get()
		clearance := max(float32(72), dockHeight.Get()+28)
		avail := h - 20 - clearance
		if avail < 0 {
			return 0
		}
		return avail
	})
	smoothUntilSettled := false

	scrollToBottomNow := func(smooth bool) {
		stickToBottom.Set(true)
		useSmooth := smooth && !c.disableAnimations.Peek()
		smoothUntilSettled = useSmooth
		if useSmooth {
			scrollState.ScrollTo(0, math.MaxFloat32, agentScrollSmoothAnim)
		} else {
			scrollState.ScrollTo(0, math.MaxFloat32)
		}
	}

	// Explicit scroll-to-bottom requests (user send, edit, rerun, thread load, jump button).
	ui.Watch(a.scrollToBottomReq.Get, func(req, _ agentScrollReq) {
		if req.seq == 0 {
			return
		}
		scrollToBottomNow(req.smooth)
	})

	// Switching threads snaps cleanly to the latest bottom message.
	ui.Watch(a.activeThreadID.Get, func(tid, prev string) {
		if tid != "" && tid != prev {
			scrollToBottomNow(false)
		}
	})

	// Automatically dismiss a missing-subtitle notice as soon as a text subtitle loads.
	hasTextSubMemo := ui.NewMemo(func() bool {
		sn := c.snap.Get()
		for _, tr := range sn.SubTracks {
			if tr.ID > 0 && subtitle.IsTextSubtitleCodec(tr.Codec) {
				return true
			}
		}
		return false
	})
	ui.Watch(hasTextSubMemo.Get, func(hasSub, _ bool) {
		if hasSub && a.composerErrorMissingSub.Peek() {
			a.clearComposerError()
		}
	})

	// Track content growth reactively (new user bubble layout, typing footer,
	// expanding thinking/tool rails, streaming prose lines, taller composer dock).
	ui.Watch(scrollState.MaxY, func(maxY, prevMaxY float32) {
		if !stickToBottom.Peek() || maxY <= 0 || maxY <= prevMaxY {
			return
		}
		curY := ui.Untrack(scrollState.Y)
		if smoothUntilSettled && !c.disableAnimations.Peek() {
			if a.streamActive.Peek() && maxY-curY <= 48 {
				smoothUntilSettled = false
				scrollState.ScrollTo(0, math.MaxFloat32)
				return
			}
			scrollState.ScrollTo(0, math.MaxFloat32, agentScrollSmoothAnim)
			return
		}
		scrollState.ScrollTo(0, math.MaxFloat32)
	})

	// Clear smooth-glide flag once programmatic smooth scroll finishes, and
	// catch any final growth that landed on the settling frame.
	ui.Watch(scrollState.Scrolling, func(scrolling, prevScrolling bool) {
		if !scrolling && prevScrolling {
			smoothUntilSettled = false
			if stickToBottom.Peek() {
				maxY := ui.Untrack(scrollState.MaxY)
				curY := ui.Untrack(scrollState.Y)
				if maxY-curY > 1 {
					scrollState.ScrollTo(0, math.MaxFloat32)
				}
			}
		}
	})

	// Detect scroll position changes (scrollbar drag, wheel glide, PageUp/End keys)
	// without ever letting a programmatic ScrollTo(0, MaxFloat32) falsely disarm stickToBottom.
	ui.Watch(scrollState.Y, func(y, prevY float32) {
		maxY := ui.Untrack(scrollState.MaxY)
		var targetY float32
		var hasTarget bool
		ui.Untrack(func() struct{} {
			_, targetY, hasTarget = scrollState.Target()
			return struct{}{}
		})
		if hasTarget && targetY >= maxY-1 {
			return
		}
		dist := maxY - y
		if y < prevY && dist > 40 {
			smoothUntilSettled = false
			if stickToBottom.Peek() {
				stickToBottom.Set(false)
			}
		} else if dist <= 32 && maxY > 0 {
			if !stickToBottom.Peek() {
				stickToBottom.Set(true)
			}
		}
	})

	// Compute stable top-level viewport mode key so sending new messages in the
	// same thread keeps the ui.For message list mounted without remaking prior rows.
	modeKeyMemo := ui.NewMemo(func() string {
		_ = a.branchRev.Get()
		_ = a.providersRev.Get()
		tabKey := a.activeTabKey.Get()
		tid := a.activeThreadID.Get()
		initErr := a.initErr.Get()
		if initErr != "" {
			return "error:" + initErr
		}

		a.mu.RLock()
		var th harness.Thread
		if ptr := a.threads[tid]; ptr != nil {
			th = *ptr
			th.Messages = slices.Clone(ptr.Messages)
		}
		a.mu.RUnlock()

		branch := harness.SelectedBranchMessages(&th)
		hasProvider := a.hasEnabledProvider()
		scanning := a.scanningCLIs.Get()

		if !hasProvider && len(branch) == 0 {
			if scanning {
				return "scanning"
			}
			return "zero-config"
		}
		if len(branch) == 0 {
			if tabKey == agentOverviewTabKey {
				return "empty:overview"
			}
			if strings.HasPrefix(tabKey, "agent:skill:") {
				return "empty:skill:" + strings.TrimPrefix(tabKey, "agent:skill:")
			}
			return "empty:chat"
		}
		if tabKey == agentOverviewTabKey && !a.streamActive.Get() {
			if latestAssistant, ok := latestAssistantMessage(branch); ok {
				parsed := agent.ParseOverviewMarkdown(latestAssistant.Text)
				if agent.HasOverviewStructure(parsed) {
					return fmt.Sprintf("overview-structured:%s:%s:%d", tid, latestAssistant.ID, a.branchRev.Get())
				}
			}
		}
		return "messages:" + tid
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
						if panelWidth != nil {
							if pw := panelWidth.Get(); pw > 0 && pw < sidebarCompactBreakpoint {
								return s.Padding(16, 14, clearance, 14)
							}
						}
						return s.Padding(20, 22, clearance, 22)
					}),
				).
				OnScroll(func(ev ui.ScrollEvent) bool {
					_, dy := ev.Distance()
					maxY := ui.Untrack(scrollState.MaxY)
					curY := ui.Untrack(scrollState.Y)
					// In MyGo v1.0, dy < 0 scrolls UP (decreasing scrollY toward 0)
					// and dy > 0 scrolls DOWN (increasing scrollY toward MaxY).
					if dy < -1 && maxY > 0 {
						smoothUntilSettled = false
						if stickToBottom.Peek() {
							stickToBottom.Set(false)
						}
					} else if dy > 1 && maxY > 0 && maxY-(curY+dy) <= 32 {
						if !stickToBottom.Peek() {
							stickToBottom.Set(true)
						}
					}
					return false
				})

			sv.Children(func() {
				ui.DynamicOn(modeKeyMemo.Get, func(modeKey string) {
					switch {
					case strings.HasPrefix(modeKey, "error:"):
						c.renderAgentErrorBanner(strings.TrimPrefix(modeKey, "error:"))
					case modeKey == "scanning":
						c.renderAgentScanningCLIsState(emptyMinH)
					case modeKey == "zero-config":
						c.renderAgentZeroConfigState(emptyMinH)
					case modeKey == "empty:overview":
						c.renderAgentOverviewEmptyState(emptyMinH)
					case strings.HasPrefix(modeKey, "empty:skill:"):
						c.renderAgentSkillEmptyState(strings.TrimPrefix(modeKey, "empty:skill:"), emptyMinH)
					case modeKey == "empty:chat":
						c.renderAgentChatEmptyState(emptyMinH)
					case strings.HasPrefix(modeKey, "overview-structured:"):
						tid := a.activeThreadID.Peek()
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
						if latestAssistant, ok := latestAssistantMessage(branch); ok {
							parsed := agent.ParseOverviewMarkdown(latestAssistant.Text)
							c.renderAgentOverviewStructuredView(th, latestAssistant, parsed, lastRun, arts, panelWidth)
						}
					case strings.HasPrefix(modeKey, "messages:"):
						tid := strings.TrimPrefix(modeKey, "messages:")
						c.renderAgentMessageBranch(tid, panelWidth)
					}
				})
			})

			svSize := sv.Size()
			ui.Watch(svSize.Get, func(sz, _ ui.Size) {
				if sz.Height > 0 && sz.Height != svHeight.Peek() {
					svHeight.Set(sz.Height)
				}
			})

			// Floating Jump-to-bottom circular button (Alma cvScrollButtonInner):
			// 180ms smooth fade+scale entrance/exit, 200ms hover scale(1.1),
			// and 16px Alma thinking orb while streaming.
			showJump := ui.NewMemo(func() bool {
				return !stickToBottom.Get() && scrollState.MaxY() > 60
			})
			renderJumpButton := func(wrapAttrs ...s.Attr) {
				rowAttrs := []s.Attr{
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Justify(s.Center),
					s.Dynamic(func() s.Attr {
						return s.Bottom(dockHeight.Get() + 18)
					}),
				}
				rowAttrs = append(rowAttrs, wrapAttrs...)
				ui.Row().
					PassThrough(true).
					Style(rowAttrs...).
					Children(func() {
						btnAttrs := []s.Attr{
							s.Width(32),
							s.Height(32),
							s.Radius(16),
							s.Background(s.Hex("#1A1C22").Alpha(0.94)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							s.TextColor(tk.textPrimary),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Origin(0.5, 0.5),
							s.Cursor(s.CursorPointer),
							s.Shadow(s.BoxShadow{Y: 6, Blur: 16, Color: s.RGBA(0, 0, 0, 0.45)}),
							s.Hover(s.Background(s.Hex("#252831")), s.Scale(1.1)),
						}
						if !c.disableAnimations.Peek() {
							btnAttrs = append(btnAttrs, ui.Animate(cvScrollBtnHoverTransition))
						}
						ui.ButtonBase().
							Label(agentT("sidebar.agent.jumpBottom", "Jump to bottom")).
							Tooltip(agentT("sidebar.agent.jumpBottom", "Jump to bottom")).
							Style(btnAttrs...).
							OnClick(func() {
								a.requestScrollToBottom(true)
							}).
							Children(func() {
								ui.Show(a.streamActive.Get, func() {
									renderAlmaLoadingOrb(almaOrbThinking, 16, true, c.disableAnimations.Peek())
								}, func() {
									ui.Icon(sbIcon("arrow-down")).Style(s.Width(15), s.Height(15))
								})
							})
					})
			}

			if c.disableAnimations.Peek() {
				ui.Show(showJump.Get, func() {
					renderJumpButton()
				})
			} else {
				initShow := ui.Untrack(showJump.Get)
				initVal := float32(0)
				if initShow {
					initVal = 1
				}
				jumpMounted := ui.NewSignal(initShow)
				jumpProg := ui.NewAnimated(initVal, cvScrollBtnFadeAnim)
				ui.Watch(showJump.Get, func(vis, _ bool) {
					if vis {
						jumpMounted.Set(true)
						jumpProg.Animate(1, cvScrollBtnFadeAnim)
					} else {
						jumpProg.Animate(0, cvScrollBtnFadeAnim)
					}
				})
				ui.Watch(jumpProg.Settled, func(settled, _ bool) {
					if settled && !ui.Untrack(showJump.Get) && jumpProg.Peek() <= 0.005 {
						jumpMounted.Set(false)
					}
				})
				ui.Show(jumpMounted.Get, func() {
					renderJumpButton(
						ui.LiveOpacity(jumpProg),
						ui.LivePose(func() s.Transform {
							v := jumpProg.Get()
							return s.Transform{
								Y:       6 * (1 - v),
								Scale:   0.85 + 0.15*v,
								OriginX: s.Frac(0.5),
								OriginY: s.Frac(0.5),
							}
						}),
					)
				})
			}

			// Floating composer dock anchored at inset-x-3 bottom-3 (12px; 8px on narrow panels).
			dockEl := ui.Column().
				Label("Agent Composer Dock").
				Style(
					s.Position(s.Absolute),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						inset := float32(12)
						if panelWidth != nil {
							if pw := panelWidth.Get(); pw > 0 && pw < sidebarCompactBreakpoint {
								inset = 8
							}
						}
						return s.Of(s.Left(inset), s.Right(inset), s.Bottom(inset))
					}),
				)
			dockEl.Children(func() {
				// Inline error notice card above the floating composer if any.
				ui.Show(func() bool { return a.composerError.Get() != "" }, func() {
					ui.Row().
						Label("Agent Composer Error Banner").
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
							ui.Show(func() bool {
								return a.composerErrorMissingSub.Get() && c.actions.LoadExternalSubDialog != nil
							}, func() {
								loadLabel := agentT("sidebar.agent.loadSubtitle", "Load Subtitle…")
								ui.ButtonBase().
									Label(loadLabel).
									Style(
										s.Height(24),
										s.Padding(0, 9),
										s.Radius(6),
										s.NoShrink(true),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Background(s.RGBA(255, 255, 255, 0.10)),
										s.BorderWidth(1),
										s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
										s.TextColor(tk.textPrimary),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
									).
									OnClick(func() {
										if c.actions.LoadExternalSubDialog != nil {
											c.actions.LoadExternalSubDialog(c.core)
										}
									}).
									Children(func() {
										ui.Text(loadLabel).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
									})
							})
							ui.ButtonBase().
								Label(agentT("sidebar.agent.dismissError", "Dismiss")).
								Style(
									s.Width(20),
									s.Height(20),
									s.Radius(4),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.TextColor(tk.textSecondary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.hoverBg)),
								).
								OnClick(func() { a.clearComposerError() }).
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

func (c *Controller) renderAgentScanningCLIsState(minH ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	ui.Column().
		Label("Agent Auto Discovering CLIs").
		Style(
			s.Width(s.Fill),
			s.Padding(32, 20),
			s.Gap(12),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if minH != nil {
					if mh := minH.Get(); mh > 0 {
						return s.MinHeight(mh)
					}
				}
				return s.Of()
			}),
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

func (c *Controller) renderAgentZeroConfigState(minH ui.Reader[float32]) {
	a := c.agentShell
	settingsLabel := agentT("sidebar.agent.openAISettings", "Manage AI Settings…")
	scanLabel := agentT("sidebar.agent.scanCLIs", "Scan Local CLIs")

	emptystate.Render(emptystate.Config{
		Label:        "Agent Zero Config Empty State",
		Illustration: emptyIllusAgentSetup(),
		Title:        agentT("sidebar.agent.zeroConfigTitle", "Configure AI Provider or Local CLI"),
		Description:  agentT("sidebar.agent.zeroConfigDesc", "Connect a local Coding CLI (Codex, Claude Code, Gemini) or add an API provider to ask questions, generate overviews, and explore this video."),
		Actions: []emptystate.Action{
			{
				Label:   settingsLabel,
				Primary: true,
				OnClick: func() {
					if c.actions.OpenSettingsWindow != nil {
						c.actions.OpenSettingsWindow("ai")
					}
				},
			},
			{
				Label:    scanLabel,
				Primary:  false,
				Disabled: func() bool { return a.scanningCLIs.Get() },
				TextFn: func() string {
					if a.scanningCLIs.Get() {
						return agentT("sidebar.agent.scanningCLIs", "Scanning…")
					}
					return scanLabel
				},
				OnClick: func() {
					a.scanLocalCLIs()
				},
			},
		},
		MinHeight: minH,
	})
}

func (c *Controller) renderAgentSkillEmptyState(skillName string, minH ui.Reader[float32]) {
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

	emptystate.Render(emptystate.Config{
		Label:        "Agent Skill Empty State",
		Illustration: emptyIllusSkill(skillName),
		Title:        label,
		Description:  desc,
		Actions: []emptystate.Action{
			{
				Label:   runLabel,
				Primary: true,
				OnClick: func() {
					a.sendPrompt("$" + skillName)
				},
			},
		},
		MinHeight: minH,
	})
}

func (c *Controller) renderAgentChatEmptyState(minH ui.Reader[float32]) {
	emptystate.Render(emptystate.Config{
		Label:        "Agent Chat Empty State",
		Illustration: emptyIllusChat(),
		Title:        agentT("sidebar.agent.chatEmptyTitle", "Ask anything about this video"),
		Description:  agentT("sidebar.agent.chatEmptyDesc", "Type a question below or use @ to invoke a skill or reference transcript and chapters."),
		MinHeight:    minH,
	})
}

func (c *Controller) renderAgentMessageBranch(
	tid string,
	panelWidth ui.Reader[float32],
) {
	a := c.agentShell
	replyState := a.replyUIState(tid)
	baseOpts := c.buildAgentReplyOptions(panelWidth, tid)

	// Stable keyed message ID slice so adding a new user/assistant turn mounts
	// ONLY the new row without flickering or tearing down prior messages.
	msgIDsMemo := ui.NewMemoFunc(func() []string {
		_ = a.branchRev.Get()
		a.mu.RLock()
		ptr := a.threads[tid]
		var th harness.Thread
		if ptr != nil {
			th = *ptr
			th.Messages = slices.Clone(ptr.Messages)
		}
		a.mu.RUnlock()
		branch := harness.SelectedBranchMessages(&th)
		ids := make([]string, len(branch))
		for i, m := range branch {
			ids[i] = m.ID
		}
		return ids
	}, slices.Equal)

	// Alma mpThreadFade: 120ms ease fade-in when switching active threads.
	listAttrs := []s.Attr{s.Width(s.Fill), s.Gap(16)}
	if !c.disableAnimations.Peek() {
		fadeAnim := ui.Keyframes([]ui.Keyframe{
			{At: 0, Value: 0},
			{At: mpThreadDur, Value: 1, Ease: mpThreadCurve},
		}, ui.KeyframeOptions{NonMotion: true})
		listAttrs = append(listAttrs, ui.LiveOpacity(fadeAnim))
	}

	ui.Column().
		Label("Agent Message List").
		Style(listAttrs...).
		Children(func() {
			ui.For(msgIDsMemo, func(id string) string { return id }, func(msgID string) {
				initMsg, ok := a.lookupBranchMessage(tid, msgID)
				if !ok {
					return
				}
				if initMsg.Role == "user" {
					c.renderAgentUserMessage(tid, msgID, initMsg)
					return
				}

				startedStreaming := a.streamActive.Peek() && a.streamMsgID.Peek() == msgID
				if startedStreaming {
					liveForMsg := ui.NewMemo(func() bool {
						return a.streamActive.Get() && a.streamMsgID.Get() == msgID
					})
					msgMemo := ui.NewMemoFunc(func() harness.Message {
						if a.streamMsgID.Get() == msgID {
							return a.streamMsg.Get()
						}
						_ = a.branchRev.Get()
						if m, found := a.lookupBranchMessage(tid, msgID); found {
							return m
						}
						return initMsg
					}, func(x, y harness.Message) bool {
						return x.ID == y.ID &&
							x.Text == y.Text &&
							x.ThinkingMs == y.ThinkingMs &&
							len(x.Parts) == len(y.Parts) &&
							reflect.DeepEqual(x.Parts, y.Parts)
					})
					runMemo := ui.NewMemoFunc(func() *harness.Run {
						if a.streamMsgID.Get() == msgID {
							return a.streamRun.Get()
						}
						_ = a.branchRev.Get()
						a.mu.RLock()
						r := a.latestRuns[tid]
						a.mu.RUnlock()
						if r != nil && r.MessageID == msgID {
							return r
						}
						return nil
					}, nil)
					artsMemo := ui.NewMemoFunc(func() []agent.ArtifactRef {
						if a.streamMsgID.Get() == msgID {
							return a.streamArts.Get()
						}
						_ = a.branchRev.Get()
						a.mu.RLock()
						arts := slices.Clone(a.artifacts[tid])
						a.mu.RUnlock()
						return arts
					}, nil)

					revSig := a.revealedSignal(msgID, false)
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
								msgMemo,
								runMemo,
								artsMemo,
								liveForMsg,
								opts,
							)
							ui.Show(func() bool {
								return !liveForMsg.Get() && revSig.Get()
							}, func() {
								_ = a.branchRev.Get()
								a.mu.RLock()
								var th harness.Thread
								if ptr := a.threads[tid]; ptr != nil {
									th = *ptr
									th.Messages = slices.Clone(ptr.Messages)
								}
								a.mu.RUnlock()
								c.renderAgentReplyActions(th, msgMemo.Get(), runMemo.Get())
							})
						})
					return
				}

				// Static historical assistant message (zero streaming signal subscriptions).
				a.mu.RLock()
				var th harness.Thread
				if ptr := a.threads[tid]; ptr != nil {
					th = *ptr
					th.Messages = slices.Clone(ptr.Messages)
				}
				arts := slices.Clone(a.artifacts[tid])
				lastRun := a.latestRuns[tid]
				a.mu.RUnlock()

				revSig := a.revealedSignal(msgID, true)
				opts := baseOpts
				opts.OnRevealed = func(rev bool) {
					if revSig.Peek() != rev {
						revSig.Set(rev)
					}
				}
				var msgRun *harness.Run
				if lastRun != nil && lastRun.MessageID == msgID {
					msgRun = lastRun
				}
				ui.Column().
					Label("Agent Assistant Reply").
					Style(s.Width(s.Fill), s.Gap(6)).
					Children(func() {
						renderAssistantMessageParts(replyState, initMsg, msgRun, arts, false, opts)
						ui.Show(revSig.Get, func() {
							c.renderAgentReplyActions(th, initMsg, msgRun)
						})
					})
			})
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

type userMsgBranchMeta struct {
	canRegenerate   bool
	nextAssistantID string
	siblingIDs      []string
	siblingIdx      int
}

func userMsgBranchMetaEqual(a, b userMsgBranchMeta) bool {
	return a.canRegenerate == b.canRegenerate &&
		a.nextAssistantID == b.nextAssistantID &&
		a.siblingIdx == b.siblingIdx &&
		slices.Equal(a.siblingIDs, b.siblingIDs)
}

func (c *Controller) renderAgentUserMessage(tid, msgID string, msg harness.Message) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ctx := ui.Current()

	hovered := ui.NewSignal(false)
	copied := ui.NewSignal(false)
	var cancelCopied func()
	ui.OnCleanup(func() {
		if cancelCopied != nil {
			cancelCopied()
		}
	})

	a.mu.RLock()
	arts := slices.Clone(a.artifacts[tid])
	a.mu.RUnlock()
	artMap := indexArtifacts(arts)
	replyState := a.replyUIState(tid)

	// Reactive branch metadata (version pager + regenerate target) so updating
	// sibling branches never tears down the user bubble or interrupts entry motion.
	branchMetaMemo := ui.NewMemoFunc(func() userMsgBranchMeta {
		_ = a.branchRev.Get()
		a.mu.RLock()
		ptr := a.threads[tid]
		var th harness.Thread
		if ptr != nil {
			th = *ptr
			th.Messages = slices.Clone(ptr.Messages)
		}
		a.mu.RUnlock()
		branch := harness.SelectedBranchMessages(&th)
		idx := -1
		for i := range branch {
			if branch[i].ID == msgID {
				idx = i
				break
			}
		}
		siblings, siblingIdx := harness.SiblingVersions(&th, msgID)
		sibIDs := make([]string, len(siblings))
		for i, sb := range siblings {
			sibIDs[i] = sb.ID
		}
		nextAssistantID := ""
		if idx >= 0 && idx+1 < len(branch) && branch[idx+1].Role == "assistant" {
			nextAssistantID = branch[idx+1].ID
		}
		canRegen := nextAssistantID != "" || (idx >= 0 && idx == len(branch)-1)
		return userMsgBranchMeta{
			canRegenerate:   canRegen,
			nextAssistantID: nextAssistantID,
			siblingIDs:      sibIDs,
			siblingIdx:      siblingIdx,
		}
	}, userMsgBranchMetaEqual)

	// Alma user bubble entry motion (mp_messages.go):
	// float-in (450ms) + diagonal sheen sweep (900ms after 100ms delay) ONLY for
	// freshly sent messages, never for historical messages loaded from SQLite.
	playEntry := !c.disableAnimations.Peek() && a.claimUserEntry(msgID)
	var floatProgress *ui.Animated
	if playEntry {
		floatProgress = ui.Keyframes([]ui.Keyframe{
			{At: 0, Value: 0},
			{At: mpFloatDur, Value: 1, Ease: ui.Linear},
		})
	}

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

	appendEntryAttrs := func(attrs []s.Attr) []s.Attr {
		if floatProgress == nil {
			return attrs
		}
		return append(attrs,
			ui.LiveOpacity(func() float32 {
				op, _, _, _, _, _ := mpFloatIn(floatProgress.Get())
				return op
			}),
			ui.LivePose(func() s.Transform {
				_, y, sc, _, _, _ := mpFloatIn(floatProgress.Get())
				return s.Transform{
					Y:       y,
					Scale:   sc,
					OriginX: s.Frac(0.5),
					OriginY: s.Frac(0.5),
				}
			}),
			s.Dynamic(func() s.Attr {
				u := floatProgress.Get()
				if u >= 1 {
					return s.Of()
				}
				_, _, _, shY, shBlur, shA := mpFloatIn(u)
				if shA <= 0.001 {
					return s.Of()
				}
				return s.Shadow(s.BoxShadow{
					Y:     shY,
					Blur:  shBlur,
					Color: s.RGBA(0, 0, 0, shA),
				})
			}),
		)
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
				bubbleAttrs := appendEntryAttrs([]s.Attr{
					s.Align(s.End),
					s.MaxWidth(s.Percent(80)),
					s.TextColor(s.Hex("#ededf1")),
					s.Gap(6),
				})
				ui.Column().
					Label("Agent User Bubble").
					Style(bubbleAttrs...).
					Children(func() {
						renderAttachments()
					})
			} else {
				bubbleAttrs := appendEntryAttrs([]s.Attr{
					s.Position(s.Relative),
					s.MaxWidth(s.Percent(80)),
					s.Padding(9.75, 13),
					s.Radius(24, 4, 24, 24),
					s.BorderWidth(0),
					s.Background(s.Hex("#232327")),
					s.TextColor(s.Hex("#ededf1")),
					s.Overflow(s.Clip),
					s.Gap(6),
				})
				ui.Column().
					Label("Agent User Bubble").
					Style(bubbleAttrs...).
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
						// Alma mpSheen: 900ms diagonal sheen sweep starting after 100ms delay,
						// clipped cleanly inside the bubble's rounded corners.
						if playEntry {
							var sheenStart time.Time
							ui.Box().
								Label("Agent User Sheen").
								PassThrough(true).
								Style(
									s.Position(s.Absolute),
									s.Top(0),
									s.Right(0),
									s.Bottom(0),
									s.Left(0),
									s.Radius(24, 4, 24, 24),
								).
								Draw(func(pt *ui.Painter, r ui.Rect) {
									if pt.ReduceMotion() || r.W <= 0 || r.H <= 0 {
										return
									}
									now := pt.Now()
									if sheenStart.IsZero() {
										sheenStart = now
									}
									el := now.Sub(sheenStart) - mpSheenDelay
									if el >= mpSheenDur {
										return
									}
									if el < 0 {
										pt.RepaintAfter(-el)
										return
									}
									pt.AnimationFrameRate(60)
									if el == 0 {
										return
									}
									x, op := mpSheen(float32(el) / float32(mpSheenDur))
									if op <= 0.001 {
										return
									}
									cx, cy := r.X+r.W/2, r.Y+r.H/2
									m := ui.Skewing(-12, 0).Around(cx, cy).Then(ui.Translation(x*r.W, 0))
									pt.Transform(m, func() {
										pt.FillGradient(r, ui.LinearGradient{
											From:  s.RGBA(255, 255, 255, 0.35*op),
											To:    s.RGBA(255, 255, 255, 0),
											Angle: 120,
										}, 0)
									})
								})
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
					ui.Show(func() bool { return branchMetaMemo.Get().canRegenerate }, func() {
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
								meta := ui.Untrack(branchMetaMemo.Get)
								if meta.nextAssistantID != "" {
									a.rerunMessage(meta.nextAssistantID)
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
					})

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
					pagerKeyMemo := ui.NewMemo(func() string {
						meta := branchMetaMemo.Get()
						if len(meta.siblingIDs) <= 1 || meta.siblingIdx < 0 {
							return ""
						}
						return fmt.Sprintf("%d:%s", meta.siblingIdx, strings.Join(meta.siblingIDs, ","))
					})
					ui.DynamicOn(pagerKeyMemo.Get, func(key string) {
						if key == "" {
							return
						}
						meta := ui.Untrack(branchMetaMemo.Get)
						if len(meta.siblingIDs) <= 1 || meta.siblingIdx < 0 {
							return
						}
						ui.Row().
							Label("User Branch Switcher").
							Style(s.Align(s.Center), s.Gap(1)).
							Children(func() {
								prevDisabled := meta.siblingIdx <= 0
								nextDisabled := meta.siblingIdx >= len(meta.siblingIDs)-1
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
										if meta.siblingIdx > 0 {
											a.switchBranch(meta.siblingIDs[meta.siblingIdx-1])
										}
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-left")).Style(s.Width(11.4), s.Height(11.4))
									})
								ui.Text(fmt.Sprintf("%d/%d", meta.siblingIdx+1, len(meta.siblingIDs))).Style(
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
										if meta.siblingIdx+1 < len(meta.siblingIDs) {
											a.switchBranch(meta.siblingIDs[meta.siblingIdx+1])
										}
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-right")).Style(s.Width(11.4), s.Height(11.4))
									})
							})
					})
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
	c.renderAgentShareCardDialog(panelWidth)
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
