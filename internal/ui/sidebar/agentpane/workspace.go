// Package agentpane implements the shared Agent workspace for browsing and playback.
package agentpane

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// EmptyGreeting customizes the empty chat state for the active page context.
type EmptyGreeting struct {
	Title       string
	Description string
	Starters    []string
}

// HomeChatScope identifies conversations started in the main window.
const HomeChatScope = "beeplayer:home"

// Host connects the workspace to its window. Snapshot resolves the current
// reader on demand because the host can replace it when a view mounts.
// Post returns false when the UI thread is not available. MediaContext,
// Seek, LoadSubtitles and OpenSettings are optional.
type Host struct {
	// ChatScope identifies new chats in a non-player host without binding a video.
	// Leave it empty when supplying a live player Snapshot.
	ChatScope   string
	Preferences *config.Store
	// PageContext reads only this window's mounted UI on the sending thread.
	PageContext func() PageContext
	// EmptyGreeting returns contextual welcome copy and starter prompts for an empty chat.
	EmptyGreeting func() EmptyGreeting
	// BigScreen reports whether 10-foot TV layout and focus affordances are active.
	BigScreen func() bool
	// BindTVControl registers a focusable control inside the host's TV modal navigation scope.
	BindTVControl func(key string, el ui.Element, primary bool, activate func())
	// OpenTVInput opens the host's on-screen keyboard for editing the draft on TV.
	OpenTVInput               func(source ui.Element, draft *ui.Signal[string], submit func())
	Snapshot                  func() ui.Reader[player.Snapshot]
	DisableAnimations         ui.Reader[bool]
	Post                      func(func()) bool
	Show                      func()
	Active                    func() bool
	FloatingChatVisible       func() bool
	MediaContext              func() agent.MediaContext
	PlaybackSnapshot          func() player.Snapshot
	SeekForMedia              func(mediaKey string, sec float64) error
	LoadSubtitles             func()
	ShowOnlineSubtitleResults func(subtitle.SearchResult) error
	ConfigureSubtitleSource   func(providerID string)
	OpenSettings              func()
	OpenMediaLink             func(model.MediaLink) error
	OpenHistoryOrigin         func(harness.ThreadOrigin, string) error
	// Colors optionally provides the host window's reactive Kubai Studio palette
	// so the workspace adapts live to light and dark mode. When nil (e.g. player
	// sidebar), the dark chrome.Cinema palette is used.
	Colors func() studio.Colors
	// LiquidGlass reports whether the host window uses native MyGo Liquid Glass
	// chrome (floating circular glass controls and translucent glass composer).
	LiquidGlass func() bool
	// FloatingHeaderTopInset reserves top scroll padding when the host floats
	// RenderChatHeader above the ScrollView so scrolled content glides beneath it.
	FloatingHeaderTopInset func() float32
	// Morphing reports whether the host floating window is actively playing a
	// GPU-cached capsule/window morph transition.
	Morphing func() bool
}

func (a *Workspace) isBigScreen() bool {
	return a != nil && a.host.BigScreen != nil && a.host.BigScreen()
}

func (a *Workspace) isMorphing() bool {
	return a != nil && a.host.Morphing != nil && a.host.Morphing()
}

func (a *Workspace) useLiquidGlass() bool {
	return a != nil && a.host.LiquidGlass != nil && a.host.LiquidGlass() &&
		(a.host.FloatingHeaderTopInset == nil || a.floatingTopInset() > 0)
}

// composerLiquidGlass keeps the floating composer capsule unified on native
// MyGo Liquid Glass across both the Home Agent window and the player sidebar,
// only falling back when the host explicitly disables glass (e.g. reduced glass).
func (a *Workspace) composerLiquidGlass() bool {
	return a == nil || a.host.LiquidGlass == nil || a.host.LiquidGlass()
}

func (a *Workspace) floatingTopInset() float32 {
	if a != nil && a.host.FloatingHeaderTopInset != nil {
		return a.host.FloatingHeaderTopInset()
	}
	return 0
}

func (a *Workspace) bindTVControl(key string, el ui.Element, primary bool, activate func()) {
	if a != nil && a.host.BindTVControl != nil && el.Valid() {
		a.host.BindTVControl(key, el, primary, activate)
	}
}

type playbackTime struct {
	active      bool
	currentSec  float64
	durationSec float64
}

// Workspace owns the Agent tabs, conversations, composer and overlays for one window.
type Workspace struct {
	ledger   threadLedger
	skillRev *ui.Signal[uint64]
	host     Host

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
	configured       *ui.Signal[bool]
	initErr          *ui.Signal[string]
	mediaKey         *ui.Signal[string]
	sidebarTabKey    *ui.Signal[string]
	chatWindowTabKey *ui.Signal[string]
	activeThreadID   *ui.Signal[string]

	// Structural revision signals (never bumped on streaming token deltas).
	tabsRev      *ui.Signal[uint64]
	statusRev    *ui.Signal[uint64]
	historyRev   *ui.Signal[uint64]
	providersRev *ui.Signal[uint64]
	branchRev    *ui.Signal[uint64]

	// Auto-scroll state (persists across view mounts & thread switches).
	scrollState    *ui.ScrollState
	stickToBottom  *ui.Signal[bool]
	chatList       *ui.ListElement[string, string]
	readingPlaces  map[string]*ui.ScrollState
	activityAnchor *activityScrollAnchor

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
	tabStatuses      map[string]*tabStatus
	threadToTab      map[string]string
	userEntryAt      map[string]time.Time
	pinnedSkills     []string
	enabledSkills    []string
	allSkills        []skills.Skill
	extraOpenSkills  []string
	openChats        []chatTabInfo
	historyThreads   []harness.ThreadSummary
	providers        []harness.ProviderConfig
	providerModels   map[string][]acpcli.ModelInfo
	probingProviders map[string]bool
	probedProviders  map[string]bool
	autoSyncedOnce   bool
	discoveredCLIs   []acpcli.CLI
	replyUIStates    map[string]*replyUIState
	revealedSigs     map[string]*ui.Signal[bool]

	// Composer choices for the active thread.
	selectedModelRef *ui.Signal[string]
	selectedThinking *ui.Signal[harness.ThinkingLevel]
	permissionMode   *ui.Signal[string]
	scanningCLIs     *ui.Signal[bool]

	// Composer & overlays.
	draft                   *ui.Signal[string]
	attachments             *ui.Signal[[]harness.ImageAttachment]
	attachedFiles           *ui.Signal[[]composerFileAttachment]
	plusMenuOpen            *ui.Signal[bool]
	mentionOpen             *ui.Signal[bool]
	mentionQuery            *ui.Signal[string]
	mentionStartRune        *ui.Signal[int]
	mentionIdx              *ui.Signal[int]
	modelMenuOpen           *ui.Signal[bool]
	modelSearch             *ui.Signal[string]
	skillMenuOpen           *ui.Signal[bool]
	historyOpen             *ui.Signal[bool]
	shareDialogOpen         *ui.Signal[bool]
	shareRequest            agent.ShareCardRequest
	dismissShareChild       func() bool
	replyMoreMsgID          *ui.Signal[string]
	editingMsgID            *ui.Signal[string]
	drafts                  map[string]composerDraft
	beforeEdit              *composerDraft
	writer                  draftWriter
	composerFocusReq        *ui.Signal[uint64]
	overviewRawMode         *ui.Signal[bool]
	generationFailure       *ui.Signal[*turnFailure]
	lastRetryKey            retryTurnState
	composerError           *ui.Signal[string]
	composerErrorMissingSub *ui.Signal[bool]

	// Optional injectable hooks for deterministic headless testing.
	pickImagesFn      func() ([]string, error)
	pickFilesFn       func() ([]string, error)
	saveFileFn        func(suggestedName string, data []byte) (string, error)
	copyImageFn       func(pngBytes []byte) error
	pickShareFolderFn func() (string, error)
	playbackOverride  *ui.Signal[playbackTime]
}

func (a *Workspace) isDark() bool {
	if a == nil || a.host.Colors == nil {
		return true
	}
	return a.host.Colors().Dark
}

func (a *Workspace) palette() chrome.Palette {
	if a == nil || (a.host.Colors == nil && a.floatingTopInset() <= 0) {
		return chrome.Cinema
	}
	return chrome.WindowPalette(a.isDark())
}

func (a *Workspace) studioColors() studio.Colors {
	if a == nil || a.host.Colors == nil {
		return studio.DarkColors
	}
	return a.host.Colors()
}

// New allocates per-window UI state. It does not start the Agent service.
func New(host Host) *Workspace {
	if host.ChatScope != "" {
		// Keep the stable conversation key separate from every playback session.
		snapshot := ui.NewSignalFunc(player.Snapshot{MediaKey: host.ChatScope}, nil)
		host.Snapshot = func() ui.Reader[player.Snapshot] { return snapshot }
		host.MediaContext = nil
	}
	initKey := agent.MediaKeyForSnapshot(host.Snapshot().Peek())
	return &Workspace{skillRev: ui.NewSignal(uint64(0)),
		host:                    host,
		configured:              ui.NewSignal(false),
		initErr:                 ui.NewSignal(""),
		mediaKey:                ui.NewSignal(initKey),
		sidebarTabKey:           ui.NewSignal(overviewTabKey),
		chatWindowTabKey:        ui.NewSignal(recentChatKey),
		activeThreadID:          ui.NewSignal(""),
		tabsRev:                 ui.NewSignal[uint64](0),
		statusRev:               ui.NewSignal[uint64](0),
		historyRev:              ui.NewSignal[uint64](0),
		providersRev:            ui.NewSignal[uint64](0),
		branchRev:               ui.NewSignal[uint64](0),
		scrollState:             ui.NewScrollState(),
		stickToBottom:           ui.NewSignal(true),
		readingPlaces:           make(map[string]*ui.ScrollState),
		streamMsgID:             ui.NewSignal(""),
		streamMsg:               ui.NewSignalFunc(harness.Message{}, nil),
		streamRun:               ui.NewSignalFunc[*harness.Run](nil, nil),
		streamArts:              ui.NewSignalFunc[[]agent.ArtifactRef](nil, nil),
		streamActive:            ui.NewSignal(false),
		contextStatus:           ui.NewSignalFunc[*harness.ContextStatus](nil, nil),
		threads:                 make(map[string]*harness.Thread),
		latestRuns:              make(map[string]*harness.Run),
		artifacts:               make(map[string][]agent.ArtifactRef),
		tabStatuses:             make(map[string]*tabStatus),
		threadToTab:             make(map[string]string),
		userEntryAt:             make(map[string]time.Time),
		providerModels:          make(map[string][]acpcli.ModelInfo),
		probingProviders:        make(map[string]bool),
		probedProviders:         make(map[string]bool),
		replyUIStates:           make(map[string]*replyUIState),
		revealedSigs:            make(map[string]*ui.Signal[bool]),
		selectedModelRef:        ui.NewSignal(""),
		selectedThinking:        ui.NewSignal(harness.ThinkingLevel("")),
		permissionMode:          ui.NewSignal(harness.PermissionModeAuto),
		scanningCLIs:            ui.NewSignal(false),
		draft:                   ui.NewSignal(""),
		attachments:             ui.NewSignalFunc[[]harness.ImageAttachment](nil, nil),
		attachedFiles:           ui.NewSignalFunc[[]composerFileAttachment](nil, nil),
		plusMenuOpen:            ui.NewSignal(false),
		mentionOpen:             ui.NewSignal(false),
		mentionQuery:            ui.NewSignal(""),
		mentionStartRune:        ui.NewSignal(-1),
		mentionIdx:              ui.NewSignal(0),
		modelMenuOpen:           ui.NewSignal(false),
		modelSearch:             ui.NewSignal(""),
		skillMenuOpen:           ui.NewSignal(false),
		historyOpen:             ui.NewSignal(false),
		shareDialogOpen:         ui.NewSignal(false),
		replyMoreMsgID:          ui.NewSignal(""),
		editingMsgID:            ui.NewSignal(""),
		composerFocusReq:        ui.NewSignal[uint64](0),
		overviewRawMode:         ui.NewSignal(false),
		generationFailure:       ui.NewSignal[*turnFailure](nil),
		composerError:           ui.NewSignal(""),
		composerErrorMissingSub: ui.NewSignal(false),
		playbackOverride:        ui.NewSignal(playbackTime{}),
	}
}

func (a *Workspace) dispatch(fn func()) {
	if !a.host.Post(fn) {
		fn()
	}
}

// Mount binds player changes for the lifetime of the current sidebar view.
// The workspace stays subscribed while the user is reading another pane.
func (a *Workspace) Mount() {
	ui.Watch(a.draft.Get, func(_, _ string) { a.persistDraft(false) })
	if a.providersDirty.Swap(false) {
		a.dispatch(func() {
			if svc := a.service(); svc != nil {
				a.refreshProvidersFromService(svc)
				a.scanningCLIs.Set(false)
			}
		})
	}
	if a.host.ChatScope != "" {
		return
	}
	ui.Watch(func() string {
		return agent.MediaKeyForSnapshot(a.host.Snapshot().Get())
	}, func(key, _ string) {
		a.onMediaKeyChanged(key)
	})
}

// SetProvider installs a factory without starting the service.
func (a *Workspace) SetProvider(ensure func() (*agent.Service, error)) {
	a.mu.Lock()
	a.ensureFn = ensure
	hasCfg := ensure != nil || a.svc != nil
	a.mu.Unlock()
	a.dispatch(func() {
		a.configured.Set(hasCfg)
	})
}

// SetService attaches an existing service and releases any previous subscriptions.
func (a *Workspace) SetService(svc *agent.Service) {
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
	a.discoveredCLIs = nil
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
	a.dispatch(func() { a.scanningCLIs.Set(false) })
	if svc != nil {
		a.attachService(svc)
	}
	a.dispatch(func() {
		a.configured.Set(hasCfg)
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

// WarmUp starts lazy initialization at most once in the background.
func (a *Workspace) WarmUp() {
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

func (a *Workspace) ensureService() (*agent.Service, error) {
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
		a.dispatch(func() {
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
	a.discoveredCLIs = nil
	clear(a.probingProviders)
	clear(a.probedProviders)
	clear(a.providerModels)
	a.mu.Unlock()

	a.attachService(svc)
	a.dispatch(func() {
		a.initErr.Set("")
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
	return svc, nil
}

func (a *Workspace) service() *agent.Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.svc
}

func (a *Workspace) attachService(svc *agent.Service) {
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
	if a.closed || a.svc != svc {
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

	key := agent.MediaKeyForSnapshot(a.playbackSnapshot())
	a.dispatch(func() {
		if a.mediaKey.Peek() != key {
			a.mediaKey.Set(key)
		}
	})
	a.bindMediaForKey(svc, key)
	a.refreshMetadataSync(svc)
	a.reloadMediaThreadsSync(svc, key)
	if !a.hasEnabledProvider() {
		a.syncLocalCLIsAsync()
	}
}

// Close detaches this window without closing the shared service.
func (a *Workspace) Close() {
	a.persistDraft(true)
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

func (a *Workspace) bindMediaForKey(svc *agent.Service, mediaKey string) {
	if svc == nil {
		return
	}
	var unbind func()
	if a.host.MediaContext != nil {
		unbind = svc.BindMedia(a.host.MediaContext())
	}
	a.mu.Lock()
	// Service warm-up can finish while the window is being closed.
	if a.closed || a.svc != svc {
		a.mu.Unlock()
		if unbind != nil {
			unbind()
		}
		return
	}
	oldUnbind := a.unbindMedia
	a.unbindMedia = unbind
	a.boundMediaKey = mediaKey
	a.mu.Unlock()
	if oldUnbind != nil {
		oldUnbind()
	}
}

func (a *Workspace) onMediaKeyChanged(key string) {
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

// Configured tracks whether a provider factory or service is attached.
func (a *Workspace) Configured() bool {
	return a.configured.Get()
}

// HasActiveOverlay reports whether player shortcuts should defer to the workspace.
func (a *Workspace) HasActiveOverlay() bool {
	return a.plusMenuOpen.Peek() ||
		a.mentionOpen.Peek() ||
		a.modelMenuOpen.Peek() ||
		a.skillMenuOpen.Peek() ||
		a.historyOpen.Peek() ||
		a.shareDialogOpen.Peek() ||
		a.replyMoreMsgID.Peek() != ""
}

// DismissOverlays consumes Back while a workspace menu or sheet is open.
func (a *Workspace) DismissOverlays() bool {
	if a.shareDialogOpen.Peek() && a.dismissShareChild != nil && a.dismissShareChild() {
		return true
	}
	if !a.HasActiveOverlay() {
		return false
	}
	a.closeAllOverlays()
	return true
}

func (a *Workspace) closeAllOverlays() {
	if a.plusMenuOpen.Peek() {
		a.plusMenuOpen.Set(false)
	}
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

// ActiveTabKey tracks the current overview, skill or conversation tab.
// ActiveTabKey tracks the selected docked sidebar tab.
func (a *Workspace) ActiveTabKey() string {
	return a.sidebarTabKey.Get()
}

func (a *Workspace) replyUIState(threadID string) *replyUIState {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.replyUIStates[threadID]
	if !ok {
		st = newReplyUIState()
		a.replyUIStates[threadID] = st
	}
	return st
}

func (a *Workspace) revealedSignal(msgID string, initial bool) *ui.Signal[bool] {
	a.mu.Lock()
	defer a.mu.Unlock()
	sig, ok := a.revealedSigs[msgID]
	if !ok {
		sig = ui.NewSignal(initial)
		a.revealedSigs[msgID] = sig
	}
	return sig
}

// SetTimeOverride overrides playback seconds and duration for AgentOverview playhead testing.
func (a *Workspace) SetTimeOverride(currentSec, durationSec float64) {
	if a != nil {
		a.playbackOverride.Set(playbackTime{
			active:      true,
			currentSec:  currentSec,
			durationSec: durationSec,
		})
	}
}

// SetImagePicker injects a custom image picker callback (primarily for headless tests).
func (a *Workspace) SetImagePicker(fn func() ([]string, error)) {
	if a != nil {
		a.mu.Lock()
		a.pickImagesFn = fn
		a.mu.Unlock()
	}
}

// SetFilePicker injects a custom file picker callback (primarily for headless tests).
func (a *Workspace) SetFilePicker(fn func() ([]string, error)) {
	if a != nil {
		a.mu.Lock()
		a.pickFilesFn = fn
		a.mu.Unlock()
	}
}

func (a *Workspace) seekSeconds(sec float64) {
	a.seekSecondsForThread(a.activeThreadID.Peek(), sec)
}

func (a *Workspace) seekSecondsForThread(threadID string, sec float64) {
	a.mu.RLock()
	var thread harness.Thread
	if cached := a.threads[threadID]; cached != nil {
		thread = *cached
		if thread.MediaKey == "" && thread.Origin.Page == "player" {
			thread.Messages = slices.Clone(thread.Messages)
		}
	}
	a.mu.RUnlock()
	mediaKey := thread.MediaKey
	if mediaKey == "" && thread.Origin.Page == "player" {
		mediaKey = legacyReplyPlaybackKey(thread, a.playbackSnapshot())
	}
	if a.host.SeekForMedia == nil || mediaKey == "" {
		a.setComposerError(i18n.T("sidebar.agent.seekOpenVideo"), false)
		return
	}
	if err := a.host.SeekForMedia(mediaKey, sec); err != nil {
		a.setComposerError(err.Error(), false)
		return
	}
	if msg := a.composerError.Peek(); msg == i18n.T("sidebar.agent.seekOpenVideo") || msg == i18n.T("sidebar.agent.seekUnavailable") {
		a.clearComposerError()
	}
}

func (a *Workspace) playbackSnapshot() player.Snapshot {
	if a.host.PlaybackSnapshot != nil {
		return a.host.PlaybackSnapshot()
	}
	return a.host.Snapshot().Peek()
}

func (a *Workspace) currentPlaybackTimeTracked() (currentSec, durationSec float64) {
	ov := a.playbackOverride.Get()
	if ov.active {
		return ov.currentSec, ov.durationSec
	}
	sn := a.host.Snapshot().Get()
	return sn.Position, sn.Duration
}
