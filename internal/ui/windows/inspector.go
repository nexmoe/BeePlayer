package windows

import (
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	inspectorHeaderMinH  float32 = 34
	inspectorTabBarH     float32 = 26
	inspectorTabStripPad float32 = 10 // top(2) + bottom(8) around tab capsule
	inspectorFooterH     float32 = 40
	inspectorKeyColW     float32 = 118
)

// Liquid Glass Dark Cinema HUD visual tokens for the Inspector window.
// Always harmonizes with BeePlayer's Dark Cinema player, Music Mode, PiP, and frosted HUD,
// even when macOS is in Light Mode.
var (
	inspectorVibrantWash        = s.RGBA(14, 14, 18, 0.52)
	inspectorFallbackBg         = s.RGBA(18, 18, 22, 0.94)
	inspectorScrollEdgeVibrant  = s.RGBA(14, 14, 18, 0.28)
	inspectorScrollEdgeFallback = s.RGBA(18, 18, 22, 0.96)
	inspectorSectionRule        = s.RGBA(255, 255, 255, 0.065)

	inspectorTextStrong  = s.RGBA(255, 255, 255, 0.95)
	inspectorTextPrimary = s.RGBA(255, 255, 255, 0.92)
	inspectorTextHero    = s.RGBA(255, 255, 255, 0.86)
	inspectorTextTitle   = s.RGBA(255, 255, 255, 0.78)
	inspectorTextSubtle  = s.RGBA(255, 255, 255, 0.78)
	inspectorTextKey     = s.RGBA(255, 255, 255, 0.48)
	inspectorTextSection = s.RGBA(255, 255, 255, 0.42)
	inspectorTextMuted   = s.RGBA(255, 255, 255, 0.34)

	inspectorSegTrackTint   = s.RGBA(255, 255, 255, 0.055)
	inspectorSegActiveBg    = s.RGBA(255, 255, 255, 0.14)
	inspectorSegHoverBg     = s.RGBA(255, 255, 255, 0.07)
	inspectorSegPressedBg   = s.RGBA(255, 255, 255, 0.10)
	inspectorSegInactiveTxt = s.RGBA(255, 255, 255, 0.56)

	inspectorGlassBtnTint   = s.RGBA(255, 255, 255, 0.06)
	inspectorControlBg      = s.RGBA(255, 255, 255, 0.06)
	inspectorControlHoverBg = s.RGBA(255, 255, 255, 0.12)
	inspectorControlPressBg = s.RGBA(255, 255, 255, 0.16)
	inspectorInputFocusBg   = s.RGBA(255, 255, 255, 0.095)
	inspectorCodeWellBg     = s.RGBA(0, 0, 0, 0.22)

	inspectorRowHoverBg    = s.RGBA(255, 255, 255, 0.045)
	inspectorRowSelectedBg = s.RGBA(255, 255, 255, 0.08)
	inspectorRowSelHoverBg = s.RGBA(255, 255, 255, 0.10)

	inspectorAccentBar  = theme.BrandBlue
	inspectorAccentText = theme.BrandBlueLight
	inspectorAccentBg   = theme.BrandBlue.Alpha(0.18)

	inspectorOKText     = s.RGB(82, 214, 138)
	inspectorOKBg       = s.RGBA(48, 209, 88, 0.14)
	inspectorWarnText   = s.RGB(255, 186, 73)
	inspectorWarnBg     = s.RGBA(255, 159, 10, 0.16)
	inspectorDangerText = s.RGB(255, 105, 97)
	inspectorDangerBg   = s.RGBA(255, 69, 58, 0.16)

	inspectorDarkTheme = &ui.Theme{
		Dark:            true,
		Background:      s.RGB(18, 18, 22),
		Surface:         s.RGB(28, 28, 32),
		SurfaceHover:    s.RGB(38, 38, 44),
		SurfacePressed:  s.RGB(48, 48, 54),
		Border:          s.RGBA(255, 255, 255, 0.08),
		BorderStrong:    s.RGBA(255, 255, 255, 0.16),
		Text:            inspectorTextPrimary,
		TextMuted:       inspectorTextKey,
		Accent:          theme.BrandBlue,
		AccentHover:     theme.BrandBlueLight,
		AccentPressed:   theme.BrandBlueDeep,
		AccentText:      s.RGB(255, 255, 255),
		InactiveAccent:  s.RGBA(255, 255, 255, 0.30),
		Danger:          s.RGB(255, 69, 58),
		Warning:         s.RGB(255, 159, 10),
		Success:         s.RGB(48, 209, 88),
		Selection:       theme.BrandBlue.Alpha(0.34),
		Focus:           s.RGBA(255, 255, 255, 0.24),
		FocusRingWidth:  0,
		FocusRingOffset: 0,
		Scrollbar:       s.RGBA(255, 255, 255, 0.18),
		ScrollbarWidth:  5,
		Inverse:         s.RGB(240, 240, 244),
		InverseText:     s.RGB(18, 18, 22),
		Radius:          7,
		FontSize:        11.5,
		Spacing:         3,
	}

	inspectorTabTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 130 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}

	inspectorControlTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 110 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}

	inspectorActiveBarTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 180 * time.Millisecond,
				Bounce:   0,
			},
		},
		Colors:  true,
		Pose:    true,
		Opacity: true,
	}

	inspectorIconOnce  sync.Once
	inspectorCopyIcon  *ui.SVG
	inspectorCheckIcon *ui.SVG
)

func initInspectorIcons() {
	inspectorIconOnce.Do(func() {
		opts := line.Options{
			Variant:     line.Outline,
			StrokeWidth: 1.85,
		}
		inspectorCopyIcon = line.Copy().SVG(opts, false)
		inspectorCheckIcon = line.Check().SVG(opts, false)
	})
}

func getInspectorCopyIcon() *ui.SVG {
	initInspectorIcons()
	return inspectorCopyIcon
}

func getInspectorCheckIcon() *ui.SVG {
	initInspectorIcons()
	return inspectorCheckIcon
}

// Tab indices preserve Watch Later at index 3 for backward compatibility.
const inspectorTabCount = 5

func inspectorTabLabels() [inspectorTabCount]string {
	return [inspectorTabCount]string{
		i18n.T("win.inspector.tab.general"),
		i18n.T("win.inspector.tab.tracks"),
		i18n.T("win.inspector.tab.status"),
		i18n.T("win.inspector.tab.watchLater"),
		i18n.T("win.inspector.tab.system"),
	}
}

// InspectorWindow implements BeePlayer's 5-tab Liquid Glass Dark Cinema HUD Inspector.
// Tabs: General, Tracks, Status, Watch Later, System. Polls live libmpv properties every second while open.
type InspectorWindow struct {
	core *player.Core
	cfg  *config.Store

	mu           sync.Mutex
	win          *mygo.Window
	stopPoll     chan struct{}
	pollInterval time.Duration
	copiedTimer  *time.Timer
	onCopy       func(string)

	activeTab *ui.Signal[int]
	track     *ui.Signal[string]
	snap      *ui.Signal[player.InspectorSnapshot]
	sysInfo   *ui.Signal[player.InspectorSystemInfo]
	watch     *ui.Signal[[]string]
	property  *ui.Signal[string]
	copied    *ui.Signal[bool]
	poster    uiPoster

	// Optional PluginUI subsystems (safe when nil).
	pluginUIMu     sync.RWMutex
	pluginReg      *pluginui.SlotRegistry
	pluginSDUI     *pluginui.SDUISurfaceStore
	onPluginAction func(pluginui.ActionEvent)
	pluginRegUnsub func()
	pluginWebViews map[string]ui.NativeWebView
	pluginUISig    *ui.Signal[uint64]
	pluginRegRev   *ui.Signal[uint64]
	pluginWVRev    *ui.Signal[uint64]
}

// NewInspectorWindow creates a live media inspector window controller.
func NewInspectorWindow(core *player.Core, cfg *config.Store) *InspectorWindow {
	w := &InspectorWindow{
		core:           core,
		cfg:            cfg,
		pollInterval:   time.Second,
		activeTab:      ui.NewSignal(0),
		track:          ui.NewSignal(""),
		snap:           ui.NewSignalFunc(player.InspectorSnapshot{}, nil),
		sysInfo:        ui.NewSignal(player.ReadInspectorSystemInfo()),
		watch:          ui.NewSignalFunc([]string{}, slices.Equal),
		property:       ui.NewSignal(""),
		copied:         ui.NewSignal(false),
		pluginWebViews: make(map[string]ui.NativeWebView),
		pluginUISig:    ui.NewSignal[uint64](0),
		pluginRegRev:   ui.NewSignal[uint64](0),
		pluginWVRev:    ui.NewSignal[uint64](0),
	}
	if core != nil && core.Info != nil {
		initial := player.InspectorSnapshot{Snapshot: core.Info.Snapshot()}
		w.snap.Set(initial)
		w.syncSelectedTrack(initial)
	}
	return w
}

// SetPluginUI attaches optional PluginUI subsystems (SlotRegistry, SDUISurfaceStore, action callback)
// to InspectorWindow. Safe when any or all arguments are nil.
func (w *InspectorWindow) SetPluginUI(
	reg *pluginui.SlotRegistry,
	sdui *pluginui.SDUISurfaceStore,
	onAction func(pluginui.ActionEvent),
) {
	w.pluginUIMu.Lock()
	oldUnsub := w.pluginRegUnsub
	w.pluginRegUnsub = nil
	w.pluginReg = reg
	w.pluginSDUI = sdui
	w.onPluginAction = onAction
	if reg != nil {
		w.pluginRegUnsub = reg.Subscribe(func() {
			rev := reg.Revision()
			w.poster.post(func() {
				w.pluginRegRev.Set(rev)
			})
		})
	}
	w.pluginUIMu.Unlock()

	if oldUnsub != nil {
		oldUnsub()
	}

	var initRev uint64
	if reg != nil {
		initRev = reg.Revision()
	}
	w.poster.post(func() {
		w.pluginRegRev.Set(initRev)
		w.pluginUISig.Update(func(v uint64) uint64 { return v + 1 })
	})
}

// AttachWebView binds a native WebView for a custom inspector plugin tab keyed by "<pluginId>:<mutationId>" or pluginId.
func (w *InspectorWindow) AttachWebView(key string, wv ui.NativeWebView) {
	if key == "" {
		return
	}
	w.pluginUIMu.Lock()
	if w.pluginWebViews == nil {
		w.pluginWebViews = make(map[string]ui.NativeWebView)
	}
	if wv == nil {
		delete(w.pluginWebViews, key)
	} else {
		w.pluginWebViews[key] = wv
	}
	w.pluginUIMu.Unlock()
	w.poster.post(func() {
		w.pluginWVRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (w *InspectorWindow) getPluginWebView(pluginID, mutID string) ui.NativeWebView {
	w.pluginUIMu.RLock()
	defer w.pluginUIMu.RUnlock()
	if wv, ok := w.pluginWebViews[pluginID+":"+mutID]; ok {
		return wv
	}
	return w.pluginWebViews[pluginID]
}

func (w *InspectorWindow) pluginUIDeps() (*pluginui.SlotRegistry, *pluginui.SDUISurfaceStore, func(pluginui.ActionEvent)) {
	w.pluginUIMu.RLock()
	defer w.pluginUIMu.RUnlock()
	return w.pluginReg, w.pluginSDUI, w.onPluginAction
}

func (w *InspectorWindow) resolvedPluginTabs(tracked bool) []pluginui.SlotMutation {
	if tracked {
		_ = w.pluginUISig.Get()
		_ = w.pluginRegRev.Get()
	}
	reg, _, _ := w.pluginUIDeps()
	if reg == nil {
		return nil
	}
	builtins := []pluginui.BuiltinItem{
		{ID: "general", AnchorID: pluginui.AnchorInspectorTabGeneral},
		{ID: "status", AnchorID: pluginui.AnchorInspectorTabStatus},
		{ID: "system", AnchorID: pluginui.AnchorInspectorTabSystem},
	}
	resolved := reg.ResolveSlot(pluginui.SlotInspectorTabs, builtins, nil)
	var out []pluginui.SlotMutation
	for _, it := range resolved.Items {
		if !it.IsBuiltin() && it.Mutation != nil {
			out = append(out, *it.Mutation)
		}
	}
	return out
}

// ActiveTab returns the currently selected tab index
// (0=General, 1=Tracks, 2=Status, 3=Watch Later, 4=System, 5+=Plugin Tabs).
func (w *InspectorWindow) ActiveTab() int { return w.activeTab.Peek() }

// SetActiveTab switches the inspector tab.
func (w *InspectorWindow) SetActiveTab(idx int) {
	maxCount := inspectorTabCount + len(w.resolvedPluginTabs(false))
	if idx < 0 {
		idx = 0
	} else if idx >= maxCount {
		idx = maxCount - 1
	}
	w.activeTab.Set(idx)
}

// UpdateTitle refreshes the OS window title to match the active locale.
func (w *InspectorWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.inspector.title"))
	}
}

// PollOnce triggers an immediate live stats refresh from player.Core.
func (w *InspectorWindow) PollOnce() {
	if w.core == nil || w.core.Info == nil {
		return
	}
	next := w.core.ReadInspector(w.watch.Peek()...)
	w.poster.post(func() {
		if reflect.DeepEqual(w.snap.Peek(), next) {
			return
		}
		w.snap.Set(next)
		w.syncSelectedTrack(next)
	})
}

func (w *InspectorWindow) shouldPoll() bool {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win == nil {
		// Headless/test mode without a native OS window.
		return true
	}
	if win.IsDestroyed() || !win.IsVisible() || win.IsMinimized() {
		return false
	}
	return true
}

func (w *InspectorWindow) syncSelectedTrack(sn player.InspectorSnapshot) {
	tracks := inspectorAllTracks(sn)
	if len(tracks) == 0 {
		if w.track.Peek() != "" {
			w.track.Set("")
		}
		return
	}
	cur := w.track.Peek()
	for _, t := range tracks {
		if inspectorTrackKey(t) == cur {
			return
		}
	}
	for _, t := range tracks {
		if t.Selected {
			w.track.Set(inspectorTrackKey(t))
			return
		}
	}
	w.track.Set(inspectorTrackKey(tracks[0]))
}

func (w *InspectorWindow) startPolling() {
	w.mu.Lock()
	if w.stopPoll != nil {
		w.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	w.stopPoll = stop
	interval := w.pollInterval
	if interval <= 0 {
		interval = time.Second
	}
	w.mu.Unlock()

	go func() {
		if w.shouldPoll() {
			w.PollOnce()
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				w.mu.Lock()
				win := w.win
				w.mu.Unlock()
				if win != nil && win.IsDestroyed() {
					w.stopPolling()
					return
				}
				if win != nil && (!win.IsVisible() || win.IsMinimized()) {
					continue
				}
				w.PollOnce()
			}
		}
	}()
}

func (w *InspectorWindow) stopPolling() {
	w.mu.Lock()
	if w.stopPoll != nil {
		close(w.stopPoll)
		w.stopPoll = nil
	}
	if w.copiedTimer != nil {
		w.copiedTimer.Stop()
		w.copiedTimer = nil
	}
	w.mu.Unlock()
}

// Show creates (if needed) and focuses the InspectorWindow, starting 1s telemetry polling.
func (w *InspectorWindow) Show() *mygo.Window {
	// Refresh cached system diagnostics once when opening Inspector (never on 1s polls).
	w.poster.post(func() {
		w.sysInfo.Set(player.ReadInspectorSystemInfo())
	})

	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		w.startPolling()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             i18n.T("win.inspector.title"),
		Width:             452,
		Height:            430,
		MinWidth:          396,
		MinHeight:         340,
		TitleBarStyle:     mygo.TitleBarHiddenInset,
		TitleBarHeight:    36,
		HideWindowButtons: studio.UseCustomWindowControls(),
		Vibrancy:          mygo.VibrancyGlass,
		VibrancyTint:      "rgba(14, 14, 18, 0.72)",
		StateKey:          "beeplayer.inspector",
		Content:           ui.View(w.View),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	w.startPolling()
	win.OnHide(w.stopPolling)
	win.OnMinimize(w.stopPolling)
	win.OnShow(w.startPolling)
	win.OnFocus(func() {
		if w.shouldPoll() {
			w.startPolling()
		}
	})
	win.OnClosed(func() {
		w.stopPolling()
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	// The first show can synchronously mount the view and query the window controls.
	win.SetWindowButtonsTheme(mygo.ThemeDark)
	return win
}

// Close closes the inspector window and stops background polling.
func (w *InspectorWindow) Close() {
	w.pluginUIMu.Lock()
	unsub := w.pluginRegUnsub
	w.pluginRegUnsub = nil
	w.pluginUIMu.Unlock()
	if unsub != nil {
		unsub()
	}
	w.stopPolling()
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the inspector window is open.
func (w *InspectorWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

func (w *InspectorWindow) copyToClipboard(text string) {
	if text == "" {
		return
	}
	if ctx := ui.Current(); ctx != nil {
		ctx.WriteClipboard(text)
		return
	}
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(text)
	}
}

func (w *InspectorWindow) copyFullReport() {
	report := FormatInspectorReport(w.snap.Peek(), w.sysInfo.Peek())
	w.mu.Lock()
	hook := w.onCopy
	w.mu.Unlock()
	if hook != nil {
		hook(report)
	}
	w.copyToClipboard(report)

	w.copied.Set(true)
	w.mu.Lock()
	if w.copiedTimer != nil {
		w.copiedTimer.Stop()
	}
	w.copiedTimer = time.AfterFunc(1800*time.Millisecond, func() {
		w.poster.post(func() {
			w.copied.Set(false)
		})
	})
	w.mu.Unlock()
}

func (w *InspectorWindow) addWatchedProperty() {
	name := strings.TrimSpace(w.property.Peek())
	if name == "" || slices.Contains(w.watch.Peek(), name) {
		return
	}
	w.watch.Set(append(slices.Clone(w.watch.Peek()), name))
	w.property.Set("")
	w.PollOnce()
}

func (w *InspectorWindow) removeWatchedProperty(name string) {
	w.watch.Set(slices.DeleteFunc(slices.Clone(w.watch.Peek()), func(value string) bool {
		return value == name
	}))
}

func inspectorTopChromeHeight(titleBar ui.Reader[ui.TitleBar]) float32 {
	var tb ui.TitleBar
	if titleBar != nil {
		tb = titleBar.Get()
	}
	return max(tb.Height, inspectorHeaderMinH) + inspectorTabBarH + inspectorTabStripPad
}

// EmbeddedView returns a view closure suitable for mounting inside WelcomeWindow's
// single-window auxiliary sheet without creating a separate OS window.
func (w *InspectorWindow) EmbeddedView(onClose func()) func() {
	return func() {
		ui.OnCleanup(w.Close)
		w.renderView(true, onClose)
	}
}

// View builds the borderless, compact Liquid Glass Dark Cinema HUD Inspector UI.
func (w *InspectorWindow) View() {
	w.renderView(false, nil)
}

func (w *InspectorWindow) renderView(embedded bool, onClose func()) {
	w.poster.bind()
	if embedded {
		if ctx := ui.Current(); ctx != nil {
			ctx.Post(func() {
				w.sysInfo.Set(player.ReadInspectorSystemInfo())
			})
		}
		w.startPolling()
	}
	ui.OnCleanup(func() {
		w.stopPolling()
	})
	ctx := ui.Current()
	var titleBar ui.Reader[ui.TitleBar]
	var vibrant ui.Reader[bool]
	if ctx != nil && !embedded {
		titleBar = ctx.TitleBar()
		vibrant = ctx.Vibrancy()
		ctx.Root().Style(s.Dynamic(func() s.Attr {
			if vibrant.Get() {
				return s.Background(s.Transparent)
			}
			return s.Background(inspectorFallbackBg)
		}))
	}

	topChromeHeight := func() float32 {
		if embedded {
			return inspectorTabBarH + inspectorTabStripPad + 6
		}
		return inspectorTopChromeHeight(titleBar)
	}
	topContentInset := func() float32 {
		return topChromeHeight() + 6
	}
	bottomContentInset := inspectorFooterH + 12

	shellStyle := []s.Attr{
		s.Position(s.Relative),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.TextColor(inspectorTextPrimary),
		s.Align(s.Stretch),
		s.Overflow(s.Clip),
	}
	if vibrant != nil {
		shellStyle = append(shellStyle, s.Dynamic(func() s.Attr {
			if vibrant.Get() {
				return s.Background(inspectorVibrantWash)
			}
			return s.Background(inspectorFallbackBg)
		}))
	} else {
		shellStyle = append(shellStyle, s.Background(inspectorFallbackBg))
	}

	ui.Themed(inspectorDarkTheme).
		Style(shellStyle...).
		Children(func() {
			// Full-bleed tab panels scroll continuously beneath the floating top and bottom glass chrome.
			// Supports the 5 built-in tabs plus dynamic plugin tabs from inspector.tabs.
			ui.Box().
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Left(0),
					s.MinHeight(0),
				).
				Children(func() {
					ui.Dynamic(func() {
						tabIdx := w.activeTab.Get()
						switch tabIdx {
						case 0:
							w.renderGeneralTab(topContentInset, bottomContentInset)
						case 1:
							w.renderTracksTab(topContentInset, bottomContentInset)
						case 2:
							w.renderStatusTab(topContentInset, bottomContentInset)
						case 3:
							w.renderWatchLaterTab(topContentInset, bottomContentInset)
						case 4:
							w.renderSystemTab(topContentInset, bottomContentInset)
						default:
							pluginTabs := w.resolvedPluginTabs(true)
							pIdx := tabIdx - inspectorTabCount
							if pIdx >= 0 && pIdx < len(pluginTabs) {
								w.renderPluginInspectorTab(pluginTabs[pIdx], topContentInset, bottomContentInset)
							} else {
								w.renderGeneralTab(topContentInset, bottomContentInset)
							}
						}
					})
				})

			// Progressive backdrop blur (non-vibrant fallback only, so native macOS VibrancyGlass stays seamlessly translucent)
			// paired with macOS 26 soft scroll edge fade beneath the floating top header + tab bar.
			showFallbackBlur := func() bool {
				return vibrant == nil || !vibrant.Get()
			}
			ui.Show(showFallbackBlur, func() {
				ui.Box().
					PassThrough(true).
					Material(glass.Blur{
						Radius: 10,
						Mask: &ui.LinearGradient{
							From:  s.RGB(0, 0, 0),
							To:    s.Transparent,
							Angle: 180,
						},
					}).
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Left(0),
						s.Right(0),
						s.Dynamic(func() s.Attr {
							return s.Height(topChromeHeight() + 14)
						}),
					)
			})
			topEdge := ui.Box().
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Right(0),
					s.Dynamic(func() s.Attr {
						return s.Height(topChromeHeight() + 14)
					}),
				)
			if vibrant != nil {
				topEdge.MaterialFunc(func() ui.Material {
					bg := inspectorScrollEdgeFallback
					if vibrant.Get() {
						bg = inspectorScrollEdgeVibrant
					}
					return glass.ScrollEdge{Background: bg}
				})
			} else {
				topEdge.Material(glass.ScrollEdge{Background: inspectorScrollEdgeFallback})
			}

			// Floating top chrome: draggable title strip + borderless glass segmented tab bar.
			ui.Column().
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Right(0),
					s.Align(s.Stretch),
				).
				Children(func() {
					if !embedded {
						// Frameless hidden-inset draggable header clearing macOS traffic lights or
						// hosting BeePlayer's custom Windows caption buttons.
						ui.Row().
							DragWindow().
							Style(s.Dynamic(func() s.Attr {
								var tb ui.TitleBar
								if titleBar != nil {
									tb = titleBar.Get()
								}
								h := max(tb.Height, inspectorHeaderMinH)
								if studio.ShowCustomWindowControls(runtime.GOOS, tb) {
									return s.Of(
										s.Width(s.Fill),
										s.Height(h),
										s.NoShrink(true),
										s.Padding(0, 8, 0, 14),
										s.Align(s.Center),
										s.Justify(s.SpaceBetween),
										s.Gap(8),
									)
								}
								side := max(tb.Left, tb.Right)
								if side < 72 {
									side = 72
								}
								return s.Of(
									s.Width(s.Fill),
									s.Height(h),
									s.NoShrink(true),
									s.Padding(0, side),
									s.Align(s.Center),
									s.Justify(s.Center),
								)
							})).
							Children(func() {
								ui.Text(i18n.T("win.inspector.title")).Style(
									s.FontSize(12),
									s.FontWeight(s.Semibold),
									s.LetterSpacing(-0.1),
									s.SingleLine(true),
									s.TextColor(inspectorTextTitle),
								)
								ui.Show(func() bool {
									var tb ui.TitleBar
									if titleBar != nil {
										tb = titleBar.Get()
									}
									return studio.ShowCustomWindowControls(runtime.GOOS, tb)
								}, func() {
									studio.WindowControls(studio.WindowControlsOptions{
										Window:     func() *mygo.Window { w.mu.Lock(); defer w.mu.Unlock(); return w.win },
										Variant:    studio.WindowControlsCinema,
										ButtonSize: 26,
										Radius:     6,
										IconSize:   11.5,
										Gap:        3,
										ForceShow:  true,
									})
								})
							})
					}

					// Floating borderless glass segmented tab bar.
					tabTopPad := float32(2)
					if embedded {
						tabTopPad = 8
					}
					ui.Box().
						Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(tabTopPad, 14, 8, 14)).
						Children(func() {
							w.renderSegmentedTabs()
						})
				})

			// Progressive backdrop blur (non-vibrant fallback) + macOS 26 soft scroll edge fade beneath the floating bottom action bar.
			ui.Show(showFallbackBlur, func() {
				ui.Box().
					PassThrough(true).
					Material(glass.Blur{
						Radius: 12,
						Mask: &ui.LinearGradient{
							From:  s.Transparent,
							To:    s.RGB(0, 0, 0),
							Angle: 180,
						},
					}).
					Style(
						s.Position(s.Absolute),
						s.Bottom(0),
						s.Left(0),
						s.Right(0),
						s.Height(inspectorFooterH+10),
					)
			})
			bottomEdge := ui.Box().
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Bottom(0),
					s.Left(0),
					s.Right(0),
					s.Height(inspectorFooterH+10),
				)
			if vibrant != nil {
				bottomEdge.MaterialFunc(func() ui.Material {
					bg := inspectorScrollEdgeFallback
					if vibrant.Get() {
						bg = inspectorScrollEdgeVibrant
					}
					return glass.ScrollEdge{Bottom: true, Background: bg}
				})
			} else {
				bottomEdge.Material(glass.ScrollEdge{Bottom: true, Background: inspectorScrollEdgeFallback})
			}

			// Floating borderless bottom action bar.
			w.renderFooterBar(onClose)
		})
}

func (w *InspectorWindow) renderSegmentedTabs() {
	ui.Row().
		Role(ui.RoleTabList).
		Label("Inspector Tabs").
		Material(glass.Glass{
			Interactive: true,
			Native:      true,
			Style:       glass.Regular,
			Tint:        inspectorSegTrackTint,
			Clarity:     0.30,
		}).
		Style(
			s.Width(s.Fill),
			s.Height(inspectorTabBarH),
			s.Background(inspectorSegTrackTint),
			s.Radius(999),
			s.Padding(2),
			s.Gap(2),
			s.Align(s.Center),
		).
		Children(func() {
			ui.Dynamic(func() {
				builtInLabels := inspectorTabLabels()
				pluginTabs := w.resolvedPluginTabs(true)
				allTitles := make([]string, 0, inspectorTabCount+len(pluginTabs))
				allTitles = append(allTitles, builtInLabels[:]...)
				for _, pt := range pluginTabs {
					title := strings.TrimSpace(pt.Surface.Title)
					if title == "" {
						title = pt.ID
					}
					allTitles = append(allTitles, title)
				}
				for idx, title := range allTitles {
					tabIdx := idx
					tabTitle := title
					ui.ButtonBase().
						Role(ui.RoleTab).
						Label(tabTitle).
						Checked(func() bool { return w.activeTab.Get() == tabIdx }).
						OnClick(func() { w.SetActiveTab(tabIdx) }).
						Style(s.Dynamic(func() s.Attr {
							active := w.activeTab.Get() == tabIdx
							base := s.Of(
								s.Grow(1),
								s.MinWidth(0),
								s.Height(inspectorTabBarH-4),
								s.Padding(0, 6),
								s.Radius(999),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(inspectorTabTransition),
							)
							if active {
								return s.Of(
									base,
									s.Background(inspectorSegActiveBg),
									s.TextColor(inspectorTextStrong),
								)
							}
							return s.Of(
								base,
								s.Background(s.Transparent),
								s.TextColor(inspectorSegInactiveTxt),
								s.Hover(
									s.Background(inspectorSegHoverBg),
									s.TextColor(inspectorTextPrimary),
								),
								s.Pressed(
									s.Scale(0.985),
									s.Background(inspectorSegPressedBg),
								),
							)
						})).
						Children(func() {
							ui.Text(tabTitle).Style(
								s.FontSize(11.5),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									if w.activeTab.Get() == tabIdx {
										return s.FontWeight(s.Semibold)
									}
									return s.FontWeight(s.Medium)
								}),
							)
						})
				}
			})
		})
}

func (w *InspectorWindow) renderFooterBar(onClose func()) {
	closeAction := w.Close
	if onClose != nil {
		closeAction = onClose
	}
	ui.Row().
		Style(
			s.Position(s.Absolute),
			s.Bottom(0),
			s.Left(0),
			s.Right(0),
			s.Height(inspectorFooterH),
			s.Padding(4, 14, 10, 14),
			s.Gap(8),
			s.Align(s.Center),
		).
		Children(func() {
			// Copy to Clipboard capsule: flips in-place to ✓ Copied (#52D68A) for 1.8s.
			ui.ButtonBase().
				Label(i18n.T("common.copyToClipboard")).
				OnClick(w.copyFullReport).
				Material(glass.Glass{
					Native:      true,
					Style:       glass.Regular,
					Tint:        inspectorGlassBtnTint,
					Interactive: true,
				}).
				Style(
					s.Height(26),
					s.Padding(0, 11),
					s.Radius(999),
					s.NoShrink(true),
					s.Gap(5),
					s.Background(inspectorGlassBtnTint),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(inspectorControlTransition),
					s.Hover(s.Background(inspectorControlHoverBg)),
					s.Pressed(s.Scale(0.96), s.Background(inspectorControlPressBg)),
					s.Dynamic(func() s.Attr {
						if w.copied.Get() {
							return s.Of(
								s.Background(inspectorOKBg),
								s.TextColor(inspectorOKText),
							)
						}
						return s.TextColor(inspectorTextPrimary)
					}),
				).
				Children(func() {
					ui.Icon(func() *ui.SVG {
						if w.copied.Get() {
							return getInspectorCheckIcon()
						}
						return getInspectorCopyIcon()
					}).Style(
						s.Width(12),
						s.Height(12),
						s.NoShrink(true),
					)
					ui.Text(func() string {
						if w.copied.Get() {
							return i18n.T("common.copied")
						}
						return i18n.T("common.copyToClipboard")
					}).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
					)
				})

			ui.Box().Style(s.Grow(1))

			// Close capsule button.
			ui.ButtonBase().
				Label(i18n.T("common.close")).
				OnClick(closeAction).
				Material(glass.Glass{
					Native:      true,
					Style:       glass.Regular,
					Tint:        inspectorGlassBtnTint,
					Interactive: true,
				}).
				Style(
					s.Height(26),
					s.Padding(0, 12),
					s.Radius(999),
					s.NoShrink(true),
					s.Background(inspectorGlassBtnTint),
					s.TextColor(inspectorTextTitle),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(inspectorControlTransition),
					s.Hover(
						s.Background(inspectorControlHoverBg),
						s.TextColor(inspectorTextStrong),
					),
					s.Pressed(
						s.Scale(0.96),
						s.Background(inspectorControlPressBg),
					),
				).
				Children(func() {
					ui.Text(i18n.T("common.close")).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
					)
				})
		})
}

func inspectorTabScrollBody(topInset func() float32, bottomInset float32, children func()) {
	ui.ScrollView().
		Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
		Children(func() {
			ui.Column().
				Style(
					s.Width(s.Fill),
					s.Gap(12),
					s.Align(s.Stretch),
					s.Dynamic(func() s.Attr {
						return s.Padding(topInset(), 16, bottomInset, 16)
					}),
				).
				Children(children)
		})
}

func (w *InspectorWindow) renderGeneralTab(topInset func() float32, bottomInset float32) {
	extraMetaKeys := ui.NewMemoFunc(func() []string {
		return inspectorExtraMetadataKeys(w.snap.Get().Metadata)
	}, slices.Equal)

	hasHero := func() bool {
		sn := w.snap.Get()
		return formatGeneralHeroSummary(sn) != "" || formatInspectorHDRPill(sn) != "" || formatHeroDecoder(sn) != ""
	}
	hasVF := func() bool { return formatVideoFilters(w.snap.Get()) != "" }

	inspectorTabScrollBody(topInset, bottomInset, func() {
		// Minimalist single-line technical summary strip + at most 1–2 borderless accent tags (HDR / HW).
		ui.Show(hasHero, func() {
			ui.Row().
				Style(s.Width(s.Fill), s.Padding(0, 0, 2, 0), s.Gap(6), s.Align(s.Center), s.Wrap(true)).
				Children(func() {
					ui.Show(func() bool { return formatGeneralHeroSummary(w.snap.Get()) != "" }, func() {
						ui.Text(func() string {
							return formatGeneralHeroSummary(w.snap.Get())
						}).Style(
							s.FontSize(11.5),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.TextColor(inspectorTextHero),
						)
					})

					ui.Show(func() bool { return formatInspectorHDRPill(w.snap.Get()) != "" }, func() {
						inspectorDynamicSoftPill(func() string {
							return formatInspectorHDRPill(w.snap.Get())
						}, inspectorWarnBg, inspectorWarnText)
					})

					ui.Show(func() bool { return formatHeroDecoder(w.snap.Get()) != "" }, func() {
						inspectorDynamicSoftPill(func() string {
							return formatHeroDecoder(w.snap.Get())
						}, inspectorAccentBg, inspectorAccentText)
					})
				})
		})

		// Section 1: Pipeline / Filters (PotPlayer-style ultra-compact numbered chain)
		inspectorSection("win.inspector.pipelineFilters", nil, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch)).Children(func() {
				inspectorPipelineRow("(1)", i18n.T("win.inspector.demuxer"), func() string {
					return formatPipelineDemuxer(w.snap.Get())
				})

				inspectorPipelineRow("(2)", i18n.T("win.inspector.videoDecoder"), func() string {
					return formatPipelineVideoDecoder(w.snap.Get())
				})

				ui.Show(hasVF, func() {
					inspectorPipelineRow("(3)", i18n.T("win.inspector.videoFilters"), func() string {
						return formatVideoFilters(w.snap.Get())
					})
				})

				inspectorPipelineRowDynamic(func() string {
					if hasVF() {
						return "(4)"
					}
					return "(3)"
				}, i18n.T("win.inspector.videoRenderer"), func() string {
					return inspectorOrDash(w.snap.Get().VideoOutput)
				})

				inspectorPipelineRowDynamic(func() string {
					if hasVF() {
						return "(5)"
					}
					return "(4)"
				}, i18n.T("win.inspector.audioDecoder"), func() string {
					return formatPipelineAudioDecoder(w.snap.Get())
				})

				inspectorPipelineRowDynamic(func() string {
					if hasVF() {
						return "(6)"
					}
					return "(5)"
				}, i18n.T("win.inspector.audioOutput"), func() string {
					return formatPipelineAudioOutput(w.snap.Get())
				})
			})
		})

		inspectorSectionDivider()

		// Section 2: General / Container Info (MediaInfo style)
		inspectorSection("win.inspector.generalContainer", nil, func() {
			inspectorKVGroup(func() {
				ui.Row().
					Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Start)).
					Children(func() {
						inspectorRowLabel(i18n.T("win.inspector.completePath"))
						ui.Text(func() string {
							return inspectorOrDash(w.snap.Get().CurrentURL)
						}).Selectable().Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(11.5),
							s.Dynamic(func() s.Attr {
								if w.snap.Get().CurrentURL == "" {
									return s.TextColor(inspectorTextMuted)
								}
								return s.TextColor(inspectorTextPrimary)
							}),
						)
						ui.Show(func() bool { return w.snap.Get().CurrentURL != "" }, func() {
							inspectorGhostAction(i18n.T("common.copy"), i18n.T("win.inspector.copyPath"), true, func() {
								w.copyToClipboard(w.snap.Peek().CurrentURL)
							})
						})
					})

				inspectorKVRow(i18n.T("win.inspector.mediaTitle"), false, func() string {
					sn := w.snap.Get()
					if sn.MediaTitle != "" {
						return sn.MediaTitle
					}
					return inspectorOrDash(sn.Title)
				})

				inspectorKVRow(i18n.T("win.inspector.format"), false, func() string {
					return inspectorOrDash(w.snap.Get().FileFormat)
				})

				inspectorKVRow(i18n.T("win.inspector.fileSize"), true, func() string {
					return formatBytes(w.snap.Get().FileSize)
				})

				inspectorKVRow(i18n.T("win.inspector.duration"), true, func() string {
					d := w.snap.Get().Duration
					if d <= 0 {
						return "—"
					}
					return model.FormatVideoTime(d, false)
				})

				inspectorKVRow(i18n.T("win.inspector.overallBitrate"), true, func() string {
					return formatOverallBitrate(w.snap.Get())
				})

				inspectorKVRow(i18n.T("win.inspector.frameRate"), true, func() string {
					return inspectorFPS(w.snap.Get().FPS)
				})

				inspectorKVRow(i18n.T("win.inspector.chapters"), true, func() string {
					return strconv.FormatInt(w.snap.Get().ChapterCount, 10)
				})

				inspectorKVRow(i18n.T("win.inspector.editions"), true, func() string {
					return strconv.FormatInt(w.snap.Get().EditionCount, 10)
				})

				ui.Show(func() bool { return metadataWritingApp(w.snap.Get()) != "" }, func() {
					inspectorKVRow(i18n.T("win.inspector.writingApp"), false, func() string {
						return metadataWritingApp(w.snap.Get())
					})
				})

				ui.Show(func() bool { return w.snap.Get().Metadata["description"] != "" }, func() {
					inspectorKVRow(i18n.T("win.inspector.description"), false, func() string {
						return inspectorOrDash(w.snap.Get().Metadata["description"])
					})
				})

				inspectorKVRow(i18n.T("win.inspector.comment"), false, func() string {
					return inspectorOrDash(w.snap.Get().Comment)
				})

				ui.For(extraMetaKeys, func(k string) string { return k }, func(k string) {
					metaKey := k
					inspectorKVRow(formatMetadataLabel(metaKey), false, func() string {
						return inspectorOrDash(w.snap.Get().Metadata[metaKey])
					})
				})
			})
		})

		inspectorSectionDivider()

		// Section 3: Video Stream (In -> Out)
		inspectorSection("win.inspector.videoStream", nil, func() {
			inspectorKVGroup(func() {
				inspectorKVRow(i18n.T("win.inspector.col.codec"), false, func() string {
					return inspectorOrDash(w.snap.Get().VideoCodec)
				})

				inspectorKVRow(i18n.T("win.inspector.decoder"), false, func() string {
					return inspectorOrDash(w.snap.Get().VideoDecoder)
				})

				inspectorKVRow(i18n.T("win.inspector.formatInOut"), false, func() string {
					return formatVideoPixelInOut(w.snap.Get())
				})

				inspectorKVRow(i18n.T("win.inspector.sizeInOut"), true, func() string {
					return formatVideoSizeInOut(w.snap.Get())
				})

				inspectorKVRow(i18n.T("win.inspector.frameRate"), true, func() string {
					sn := w.snap.Get()
					if sn.FPS > 0 && sn.EstimatedFPS > 0 && math.Abs(sn.FPS-sn.EstimatedFPS) >= 0.05 {
						return fmt.Sprintf("%.2f fps → %.2f fps", sn.FPS, sn.EstimatedFPS)
					}
					if sn.FPS > 0 {
						return inspectorFPS(sn.FPS)
					}
					return inspectorFPS(sn.EstimatedFPS)
				})

				ui.Show(func() bool { return formatInspectorHDRFormat(w.snap.Get()) != "" }, func() {
					inspectorKVRow(i18n.T("win.inspector.hdrFormat"), false, func() string {
						return formatInspectorHDRFormat(w.snap.Get())
					})
				})

				ui.Show(func() bool { return w.snap.Get().DoviProfile > 0 }, func() {
					inspectorKVRow(i18n.T("win.inspector.dolbyVision"), false, func() string {
						return formatInspectorDovi(w.snap.Get())
					})
				})

				ui.Show(func() bool { return w.snap.Get().VideoSignal.TrackID > 0 }, func() {
					for i, key := range videoDetailKeys {
						inspectorKVRow(i18n.T(key), false, func() string { return videoDetails(w.snap.Get())[i] })
					}
				})

				inspectorKVRow("Color Primaries", false, func() string {
					sn := w.snap.Get()
					if sn.Primaries == "" {
						return "—"
					}
					if sn.SignalPeak > 1 {
						return fmt.Sprintf("%s (HDR, %.2f×)", sn.Primaries, sn.SignalPeak)
					}
					return sn.Primaries
				})

				inspectorKVRow(i18n.T("win.inspector.transferMatrix"), false, func() string {
					return formatVideoColorTransferMatrix(w.snap.Get())
				})

				inspectorKVRow(i18n.T("win.inspector.outputColor"), false, func() string {
					return inspectorOrDash(formatVideoOutColor(w.snap.Get()))
				})

				inspectorKVRow(i18n.T("win.inspector.bitrate"), true, func() string {
					return formatBitrate(w.snap.Get().VideoBitrate)
				})
			})
		})

		inspectorSectionDivider()

		// Section 4: Audio Stream (In -> Out)
		inspectorSection("win.inspector.audioStream", nil, func() {
			inspectorKVGroup(func() {
				inspectorKVRow(i18n.T("win.inspector.col.codec"), false, func() string {
					return inspectorOrDash(w.snap.Get().AudioCodec)
				})

				inspectorKVRow(i18n.T("win.inspector.decoder"), false, func() string {
					return inspectorOrDash(w.snap.Get().AudioDecoder)
				})

				inspectorKVRow(i18n.T("win.inspector.sampleRate"), true, func() string {
					return formatAudioRateInOut(w.snap.Get())
				})

				inspectorMonoKVRow(i18n.T("win.inspector.sampleFormat"), func() string {
					return formatAudioFormatInOut(w.snap.Get())
				})

				inspectorKVRow(i18n.T("win.inspector.channels"), true, func() string {
					return formatAudioChannelsInOut(w.snap.Get())
				})

				inspectorKVRow(i18n.T("win.inspector.bitrate"), true, func() string {
					return formatBitrate(w.snap.Get().AudioBitrate)
				})
			})
		})

		w.renderPluginSectionSlot(pluginui.SlotInspectorSectionGeneral)
	})
}

func (w *InspectorWindow) renderTracksTab(topInset func() float32, bottomInset float32) {
	allTracks := ui.NewMemoFunc(func() []player.InspectorTrack {
		return inspectorAllTracks(w.snap.Get())
	}, nil)

	selected := ui.NewMemo(func() player.InspectorTrack {
		tracks := allTracks.Get()
		cur := w.track.Get()
		for _, t := range tracks {
			if inspectorTrackKey(t) == cur {
				return t
			}
		}
		if len(tracks) > 0 {
			return tracks[0]
		}
		return player.InspectorTrack{}
	})

	ui.Show(func() bool { return len(allTracks.Get()) == 0 }, func() {
		ui.Column().
			Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MinHeight(0),
				s.Gap(4),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					return s.Padding(topInset(), 24, bottomInset, 24)
				}),
			).
			Children(func() {
				emptystate.Render(emptystate.Config{
					Illustration: emptystate.MediaIllustration(),
					Title:        i18n.T("win.inspector.noTracks"),
					Description:  i18n.T("win.inspector.openToInspect"),
					Compact:      true,
				})
			})
	}, func() {
		inspectorTabScrollBody(topInset, bottomInset, func() {
			// Section 1: Compact borderless stream rows with ChaptersPopover-style Brand Blue (#5393FF) left accent bar.
			inspectorSection("win.inspector.mediaStreams", func() {
				ui.Text(func() string {
					n := len(allTracks.Get())
					return i18n.Tf("win.inspector.streamCount", map[string]any{"count": n})
				}).Style(
					s.FontSize(10.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.TextColor(inspectorTextMuted),
				)
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch)).Children(func() {
					ui.For(allTracks, inspectorTrackKey, func(t player.InspectorTrack) {
						track := t
						key := inspectorTrackKey(track)
						streamHeader := strings.ToUpper(fmt.Sprintf("%s #%d", trackTypeFullName(track.Type), track.ID))
						isActive := func() bool {
							return inspectorTrackKey(selected.Get()) == key
						}
						title := track.Title
						if title == "" {
							title = trackReadableTitle(track)
						}

						ui.ButtonBase().
							Label(formatTrackSelectLabel(track)).
							OnClick(func() { w.track.Set(key) }).
							Style(s.Dynamic(func() s.Attr {
								active := isActive()
								base := s.Of(
									s.Width(s.Fill),
									s.Height(26),
									s.Padding(0, 8, 0, 5),
									s.Radius(6),
									s.Gap(7),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(inspectorControlTransition),
									s.Pressed(s.Scale(0.99)),
								)
								if active {
									return s.Of(
										base,
										s.Background(inspectorRowSelectedBg),
										s.Hover(s.Background(inspectorRowSelHoverBg)),
									)
								}
								return s.Of(
									base,
									s.Background(s.Transparent),
									s.Hover(s.Background(inspectorRowHoverBg)),
								)
							})).
							Children(func() {
								// Sleek 2.5px × 12px Brand Blue (#5393FF) left accent bar matching ChaptersPopover.
								ui.Box().
									PassThrough(true).
									Style(
										s.Width(2.5),
										s.Height(12),
										s.Radius(1.25),
										s.NoShrink(true),
										ui.Animate(inspectorActiveBarTransition),
										s.Dynamic(func() s.Attr {
											if isActive() {
												return s.Of(
													s.Background(inspectorAccentBar),
													s.ScaleY(1),
													s.Opacity(1),
												)
											}
											return s.Of(
												s.Background(s.Transparent),
												s.ScaleY(0.35),
												s.Opacity(0),
											)
										}),
									)

								ui.Text(streamHeader).Style(
									s.Width(68),
									s.FontSize(10),
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.NoShrink(true),
									s.SingleLine(true),
									s.TextColor(toneTextColor(trackTypeBadgeTone(track.Type))),
								)

								ui.Text(title).Style(
									s.Grow(1),
									s.MinWidth(0),
									s.FontSize(11.5),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr {
										if isActive() {
											return s.Of(s.FontWeight(s.Semibold), s.TextColor(inspectorTextStrong))
										}
										return s.Of(s.FontWeight(s.Regular), s.TextColor(inspectorTextPrimary))
									}),
								)

								if track.Lang != "" {
									ui.Text(strings.ToUpper(track.Lang)).Style(
										s.FontSize(10.5),
										s.FontWeight(s.Medium),
										s.NoShrink(true),
										s.TextColor(inspectorTextKey),
									)
								}

								if track.Codec != "" {
									ui.Text(track.Codec).Style(
										s.Font("monospace"),
										s.FontSize(10.5),
										s.NoShrink(true),
										s.SingleLine(true),
										s.TextColor(inspectorTextKey),
									)
								}
							})
					})
				})
			})

			inspectorSectionDivider()

			// Section 2: Borderless Selected Stream KV grid
			inspectorSection("win.inspector.selectedStream", nil, func() {
				inspectorKVGroup(func() {
					inspectorKVRow(i18n.T("win.inspector.col.type"), false, func() string {
						return trackTypeFullName(selected.Get().Type)
					})

					inspectorKVRow(i18n.T("win.inspector.col.id"), true, func() string {
						t := selected.Get()
						if t.ID <= 0 {
							return "—"
						}
						if t.SourceID > 0 {
							return i18n.Tf("win.inspector.trackIDSource", map[string]any{"id": t.ID, "source": t.SourceID})
						}
						if srcID, ok := w.snap.Get().TrackSourceIDs[inspectorTrackKey(t)]; ok {
							return i18n.Tf("win.inspector.trackIDSource", map[string]any{"id": t.ID, "source": srcID})
						}
						return strconv.Itoa(t.ID)
					})

					inspectorKVRow(i18n.T("win.inspector.mediaTitle"), false, func() string {
						t := selected.Get()
						if t.Title != "" {
							return t.Title
						}
						return inspectorOrDash(trackReadableTitle(t))
					})

					inspectorKVRow(i18n.T("win.inspector.language"), false, func() string {
						return inspectorOrDash(selected.Get().Lang)
					})

					inspectorMonoKVRow(i18n.T("win.inspector.col.codec"), func() string {
						return inspectorOrDash(selected.Get().Codec)
					})

					inspectorKVRow(i18n.T("win.inspector.decoder"), false, func() string {
						return inspectorOrDash(selected.Get().DecoderDesc)
					})

					ui.Show(func() bool {
						t := selected.Get()
						return t.Type == model.TrackVideo || (t.DemuxW > 0 && t.DemuxH > 0)
					}, func() {
						inspectorKVRow(i18n.T("win.inspector.resolution"), true, func() string {
							t := selected.Get()
							if t.DemuxW <= 0 || t.DemuxH <= 0 {
								return "—"
							}
							return fmt.Sprintf("%d × %d", t.DemuxW, t.DemuxH)
						})
						inspectorKVRow(i18n.T("win.inspector.frameRate"), true, func() string {
							return inspectorFPS(selected.Get().DemuxFPS)
						})
					})

					ui.Show(func() bool {
						t := selected.Get()
						return t.Type == model.TrackAudio || t.DemuxSampleRate > 0 || t.DemuxChannels != ""
					}, func() {
						inspectorKVRow(i18n.T("win.inspector.sampleRate"), true, func() string {
							if rate := selected.Get().DemuxSampleRate; rate > 0 {
								return fmt.Sprintf("%d Hz", rate)
							}
							return "—"
						})
						inspectorKVRow(i18n.T("win.inspector.channels"), false, func() string {
							return inspectorOrDash(selected.Get().DemuxChannels)
						})
					})

					inspectorKVRow(i18n.T("win.inspector.bitrate"), true, func() string {
						return formatBitrate(selected.Get().DemuxBitrate)
					})

					ui.Show(func() bool {
						t := selected.Get()
						return t.External || t.ExternalFilename != ""
					}, func() {
						inspectorKVRow(i18n.T("win.inspector.externalFile"), false, func() string {
							return inspectorOrDash(selected.Get().ExternalFilename)
						})
					})

					ui.Row().
						Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Center)).
						Children(func() {
							inspectorRowLabel(i18n.T("win.inspector.flags"))
							ui.Show(func() bool { return trackHasAnyFlag(selected.Get()) }, func() {
								ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
									ui.Show(func() bool { return selected.Get().Selected }, func() {
										inspectorFlagLabel(i18n.T("win.inspector.selected"), inspectorOKText)
									})
									ui.Show(func() bool { return selected.Get().Default }, func() {
										inspectorFlagLabel(i18n.T("common.default"), inspectorAccentText)
									})
									ui.Show(func() bool { return selected.Get().Forced }, func() {
										inspectorFlagLabel(i18n.T("win.inspector.forced"), inspectorWarnText)
									})
									ui.Show(func() bool { return selected.Get().External }, func() {
										inspectorFlagLabel(i18n.T("win.inspector.external"), inspectorTextSubtle)
									})
									ui.Show(func() bool { return selected.Get().AlbumArt }, func() {
										inspectorFlagLabel(i18n.T("win.inspector.albumArt"), inspectorTextSubtle)
									})
								})
							}, func() {
								ui.Text("—").Style(s.FontSize(11.5), s.TextColor(inspectorTextMuted))
							})
						})
				})
			})
		})
	})
}

func (w *InspectorWindow) renderStatusTab(topInset func() float32, bottomInset float32) {
	inspectorTabScrollBody(topInset, bottomInset, func() {
		// Group 1: Playback & Sync
		inspectorSection("win.inspector.playbackSync", nil, func() {
			inspectorKVGroup(func() {
				ui.Row().
					Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Start)).
					Children(func() {
						inspectorRowLabel(i18n.T("win.inspector.state"))
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Box().Style(
								s.Width(5),
								s.Height(5),
								s.Radius(999),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									return s.Background(playerStateColor(w.snap.Get().State))
								}),
							)
							ui.Text(func() string {
								return formatPlayerStateLabel(w.snap.Get().State)
							}).Style(
								s.FontSize(11.5),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									return s.TextColor(playerStateColor(w.snap.Get().State))
								}),
							)
						})
					})

				inspectorKVRow(i18n.T("win.inspector.position"), true, func() string {
					sn := w.snap.Get()
					return fmt.Sprintf("%s / %s",
						model.FormatVideoTime(sn.Position, false),
						model.FormatVideoTime(sn.Duration, false),
					)
				})

				inspectorKVRow(i18n.T("win.inspector.playbackSpeed"), true, func() string {
					speed := w.snap.Get().Speed
					if speed <= 0 {
						return "—"
					}
					return fmt.Sprintf("%.2fx", speed)
				})

				inspectorSemanticKVRow(i18n.T("win.inspector.avSync"), true, func() (string, inspectorBadgeTone) {
					v := w.snap.Get().AVSync
					text := fmt.Sprintf("%+.3f s", v)
					abs := math.Abs(v)
					switch {
					case abs >= 0.050:
						return text, badgeToneDanger
					case abs >= 0.020:
						return text, badgeToneWarn
					default:
						return text, badgeToneNeutral
					}
				})

				inspectorSemanticKVRow(i18n.T("win.inspector.totalAVSync"), true, func() (string, inspectorBadgeTone) {
					v := w.snap.Get().TotalAVSync
					text := fmt.Sprintf("%+.3f s", v)
					abs := math.Abs(v)
					switch {
					case abs >= 0.200:
						return text, badgeToneDanger
					case abs >= 0.050:
						return text, badgeToneWarn
					default:
						return text, badgeToneNeutral
					}
				})
			})
		})

		inspectorSectionDivider()

		// Group 2: Video Pipeline
		inspectorSection("win.inspector.videoPipeline", nil, func() {
			inspectorKVGroup(func() {
				inspectorSemanticKVRow(i18n.T("win.inspector.hwDecoder"), false, func() (string, inspectorBadgeTone) {
					hw := w.snap.Get().HWDecCurrent
					if hw != "" && hw != "no" {
						return hw, badgeToneAccent
					}
					return inspectorOrDash(hw), badgeToneNeutral
				})

				inspectorKVRow(i18n.T("win.inspector.containerFPS"), true, func() string {
					return inspectorFPS(w.snap.Get().FPS)
				})

				inspectorKVRow(i18n.T("win.inspector.outputFPS"), true, func() string {
					return inspectorFPS(w.snap.Get().EstimatedFPS)
				})

				inspectorKVRow(i18n.T("win.inspector.displayFPS"), true, func() string {
					return inspectorFPS(w.snap.Get().DisplayFPS)
				})

				inspectorKVRow(i18n.T("win.inspector.estDisplayFPS"), true, func() string {
					return inspectorFPS(w.snap.Get().EstimatedDisplayFPS)
				})

				inspectorSemanticKVRow(i18n.T("win.inspector.droppedFrames"), true, func() (string, inspectorBadgeTone) {
					n := w.snap.Get().DroppedFrames
					return strconv.FormatInt(n, 10), frameDropTone(n)
				})

				inspectorSemanticKVRow(i18n.T("win.inspector.decoderDrops"), true, func() (string, inspectorBadgeTone) {
					n := w.snap.Get().DecoderDroppedFrames
					return strconv.FormatInt(n, 10), frameDropTone(n)
				})

				inspectorSemanticKVRow(i18n.T("win.inspector.mistimedFrames"), true, func() (string, inspectorBadgeTone) {
					n := w.snap.Get().MistimedFrames
					return strconv.FormatInt(n, 10), frameDropTone(n)
				})
			})
		})

		inspectorSectionDivider()

		// Group 3: Cache & Network
		inspectorSection("win.inspector.cacheNetwork", nil, func() {
			inspectorKVGroup(func() {
				inspectorKVRow(i18n.T("win.inspector.demuxCache"), true, func() string {
					return fmt.Sprintf("%.2f s", w.snap.Get().DemuxCacheDuration)
				})

				inspectorKVRow(i18n.T("win.inspector.cacheSize"), true, func() string {
					return formatBytes(w.snap.Get().CacheBytes)
				})

				inspectorKVRow(i18n.T("win.inspector.inputRate"), true, func() string {
					if bytes := w.snap.Get().CacheSpeed; bytes > 0 {
						return formatBytes(bytes) + "/s"
					}
					return "—"
				})
			})
		})

		w.renderPluginSectionSlot(pluginui.SlotInspectorSectionStatus)
	})
}

func (w *InspectorWindow) renderWatchLaterTab(topInset func() float32, bottomInset float32) {
	resumeDefault := true
	if w.cfg != nil {
		resumeDefault = w.cfg.Bool(config.KeyResumeLastPosition)
	}

	inspectorTabScrollBody(topInset, bottomInset, func() {
		// Section 1: Watched live mpv properties
		inspectorSection("win.inspector.watchedProps", nil, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Stretch)).Children(func() {
				ui.Row().
					Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).
					Children(func() {
						ui.TextInput(w.property).
							Placeholder(i18n.T("win.inspector.propPlaceholder")).
							OnSubmit(w.addWatchedProperty).
							Label(i18n.T("win.inspector.propLabel")).
							Style(inspectorTextInputStyle())

						ui.ButtonBase().
							Label(i18n.T("common.add")).
							OnClick(w.addWatchedProperty).
							Style(
								s.Height(26),
								s.Padding(0, 11),
								s.Radius(7),
								s.NoShrink(true),
								s.Background(s.RGBA(255, 255, 255, 0.10)),
								s.TextColor(inspectorTextStrong),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(inspectorControlTransition),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
								s.Pressed(s.Scale(0.96), s.Background(s.RGBA(255, 255, 255, 0.20))),
							).
							Children(func() {
								ui.Text(i18n.T("common.add")).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
							})
					})

				ui.Show(func() bool { return len(w.watch.Get()) == 0 }, func() {
					ui.Text(i18n.T("win.inspector.watchPropHint")).Style(
						s.FontSize(11),
						s.TextColor(inspectorTextMuted),
					)
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch)).Children(func() {
						ui.For(w.watch, func(name string) string { return name }, func(name string) {
							propName := name
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.MinHeight(24),
									s.Padding(2, 4),
									s.Radius(5),
									s.Gap(8),
									s.Align(s.Center),
									s.Hover(s.Background(inspectorRowHoverBg)),
								).
								Children(func() {
									ui.Text(propName).Style(
										s.Grow(1),
										s.MinWidth(0),
										s.Font("monospace"),
										s.FontSize(11),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.TextColor(inspectorTextKey),
									)

									ui.Text(func() string {
										return inspectorOrDash(w.snap.Get().Watched[propName])
									}).Selectable().Style(
										s.Font("monospace"),
										s.FontSize(11),
										s.FontFeatures("tnum"),
										s.SingleLine(true),
										s.Ellipsis("…"),
										s.MaxWidth(190),
										s.Dynamic(func() s.Attr {
											if w.snap.Get().Watched[propName] == "" {
												return s.TextColor(inspectorTextMuted)
											}
											return s.TextColor(inspectorTextPrimary)
										}),
									)

									ui.ButtonBase().
										Label(i18n.Tf("win.inspector.removeProperty", map[string]any{"property": propName})).
										Tooltip(i18n.Tf("win.inspector.removeProperty", map[string]any{"property": propName})).
										OnClick(func() { w.removeWatchedProperty(propName) }).
										Style(
											s.Width(20),
											s.Height(20),
											s.Radius(5),
											s.NoShrink(true),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.TextColor(inspectorTextMuted),
											s.Cursor(s.CursorPointer),
											ui.Animate(inspectorControlTransition),
											s.Hover(
												s.Background(inspectorDangerBg),
												s.TextColor(inspectorDangerText),
											),
											s.Pressed(s.Scale(0.92)),
										).
										Children(func() {
											ui.Icon(theme.Icon("x")).Style(s.Width(11), s.Height(11))
										})
								})
						})
					})
				})
			})
		})

		inspectorSectionDivider()

		// Section 2: Watch Later hash & saved resume config status
		inspectorSection("win.inspector.watchLaterConfig", func() {
			inspectorGhostAction(i18n.T("common.refresh"), i18n.T("win.inspector.refreshNow"), false, w.PollOnce)
		}, func() {
			inspectorKVGroup(func() {
				inspectorSemanticKVRow(i18n.T("win.inspector.resumePlayback"), false, func() (string, inspectorBadgeTone) {
					sn := w.snap.Get()
					enabled := resumeDefault
					if sn.ResumePlaybackKnown {
						enabled = sn.ResumePlayback
					}
					if enabled {
						return i18n.T("common.enabled"), badgeToneOK
					}
					return i18n.T("common.disabled"), badgeToneNeutral
				})

				ui.Row().
					Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Center)).
					Children(func() {
						inspectorRowLabel(i18n.T("win.inspector.watchLaterMD5"))
						ui.Text(func() string {
							return inspectorOrDash(w.snap.Get().WatchLaterHash)
						}).Selectable().Style(
							s.Grow(1),
							s.MinWidth(0),
							s.Font("monospace"),
							s.FontSize(11),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr {
								if w.snap.Get().WatchLaterHash == "" {
									return s.TextColor(inspectorTextMuted)
								}
								return s.TextColor(inspectorTextPrimary)
							}),
						)
						ui.Show(func() bool { return w.snap.Get().WatchLaterHash != "" }, func() {
							inspectorGhostAction(i18n.T("common.copy"), i18n.T("win.inspector.copyMD5"), true, func() {
								w.copyToClipboard(w.snap.Peek().WatchLaterHash)
							})
						})
					})

				inspectorKVRow(i18n.T("win.inspector.resumeFile"), false, func() string {
					return inspectorOrDash(w.snap.Get().WatchLaterFile)
				})

				inspectorKVRow(i18n.T("win.inspector.currentPosition"), true, func() string {
					return model.FormatVideoTime(w.snap.Get().Position, false)
				})

				ui.Column().
					Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(4), s.Align(s.Stretch)).
					Children(func() {
						ui.Text(i18n.T("win.inspector.savedResumeState")).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.TextColor(inspectorTextKey),
						)
						ui.Box().
							Style(
								s.Width(s.Fill),
								s.Padding(8, 10),
								s.Radius(6),
								s.Background(inspectorCodeWellBg),
							).
							Children(func() {
								ui.Text(func() string {
									sn := w.snap.Get()
									if sn.WatchLaterError != "" {
										return sn.WatchLaterError
									}
									if sn.WatchLaterContents == "" {
										return i18n.T("win.inspector.noResumeSettings")
									}
									return strings.TrimSpace(sn.WatchLaterContents)
								}).Selectable().Style(
									s.Width(s.Fill),
									s.Font("monospace"),
									s.FontSize(11),
									s.Dynamic(func() s.Attr {
										sn := w.snap.Get()
										if sn.WatchLaterError != "" {
											return s.TextColor(inspectorDangerText)
										}
										if sn.WatchLaterContents == "" {
											return s.TextColor(inspectorTextMuted)
										}
										return s.TextColor(inspectorTextPrimary)
									}),
								)
							})
					})
			})
		})
	})
}

func (w *InspectorWindow) renderSystemTab(topInset func() float32, bottomInset float32) {
	inspectorTabScrollBody(topInset, bottomInset, func() {
		// Group 1: OS & Runtime
		inspectorSection("win.inspector.osRuntime", nil, func() {
			inspectorKVGroup(func() {
				inspectorKVRow(i18n.T("win.inspector.operatingSystem"), false, func() string {
					return formatOSName(w.sysInfo.Get().OS)
				})

				inspectorKVRow(i18n.T("win.inspector.osVersion"), false, func() string {
					return inspectorOrDash(w.sysInfo.Get().OSVersion)
				})

				inspectorMonoKVRow(i18n.T("win.inspector.architecture"), func() string {
					return inspectorOrDash(w.sysInfo.Get().Arch)
				})

				inspectorMonoKVRow("libmpv", func() string {
					return inspectorOrDash(w.snap.Get().MPVVersion)
				})

				inspectorMonoKVRow("FFmpeg", func() string {
					return inspectorOrDash(w.snap.Get().FFmpegVersion)
				})

				inspectorKVRow(i18n.T("win.inspector.videoOutput"), false, func() string {
					return inspectorOrDash(w.snap.Get().VideoOutput)
				})

				inspectorKVRow(i18n.T("win.inspector.audioOutput"), false, func() string {
					return formatPipelineAudioOutput(w.snap.Get())
				})

				inspectorMonoKVRow(i18n.T("win.inspector.goRuntime"), func() string {
					return inspectorOrDash(w.sysInfo.Get().GoVersion)
				})
			})
		})

		inspectorSectionDivider()

		// Group 2: CPU
		inspectorSection("win.inspector.cpu", nil, func() {
			inspectorKVGroup(func() {
				inspectorKVRow(i18n.T("win.inspector.cpuModel"), false, func() string {
					return inspectorOrDash(w.sysInfo.Get().CPU)
				})

				inspectorKVRow(i18n.T("win.inspector.logicalCPUs"), true, func() string {
					n := w.sysInfo.Get().LogicalCPUs
					if n <= 0 {
						return "—"
					}
					return strconv.Itoa(n)
				})
			})
		})

		inspectorSectionDivider()

		// Group 3: GPU & Memory
		inspectorSection("win.inspector.gpuMemory", nil, func() {
			inspectorKVGroup(func() {
				inspectorKVRow(i18n.T("win.inspector.graphics"), false, func() string {
					return inspectorOrDash(w.sysInfo.Get().GPU)
				})

				inspectorKVRow(i18n.T("win.inspector.physicalRAM"), true, func() string {
					return formatUintBytes(w.sysInfo.Get().RAMBytes)
				})

				inspectorKVRow(i18n.T("win.inspector.processHeap"), true, func() string {
					return formatUintBytes(w.sysInfo.Get().HeapAlloc)
				})

				inspectorKVRow(i18n.T("win.inspector.processSys"), true, func() string {
					return formatUintBytes(w.sysInfo.Get().SysMem)
				})
			})
		})

		w.renderPluginSectionSlot(pluginui.SlotInspectorSectionSystem)
	})
}

func (w *InspectorWindow) renderPluginInspectorTab(mut pluginui.SlotMutation, topInset func() float32, bottomInset float32) {
	_, sduiStore, onAction := w.pluginUIDeps()
	if mut.Surface.Mode == pluginui.SurfaceModeWebView {
		ui.Box().
			Label("Inspector Plugin WebView Tab").
			Style(s.Dynamic(func() s.Attr {
				return s.Of(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Padding(topInset(), 16, bottomInset, 16),
				)
			})).
			Children(func() {
				ui.Dynamic(func() {
					_ = w.pluginWVRev.Get()
					if wv := w.getPluginWebView(mut.PluginID, mut.ID); wv != nil {
						ui.WebView(wv).
							Label("Inspector Plugin WebView").
							Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.Text(i18n.T("win.inspector.loadingPlugin")).Style(
							s.FontSize(12),
							s.TextColor(inspectorTextMuted),
						)
					}
				})
			})
		return
	}

	inspectorTabScrollBody(topInset, bottomInset, func() {
		ui.Column().
			Label("Inspector Plugin Tab: "+mut.ID).
			Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Stretch)).
			Children(func() {
				if sduiStore != nil {
					surfID := mut.Surface.SurfaceID
					if surfID == "" {
						surfID = mut.ID
					}
					surf := sduiStore.GetOrCreate(mut.PluginID, surfID)
					pluginui.RenderSDUI(surf, pluginui.RenderContext{
						VisualStyle: pluginui.SurfaceStyleCinema,
						OnAction:    onAction,
					})
				} else {
					title := strings.TrimSpace(mut.Surface.Title)
					if title == "" {
						title = mut.ID
					}
					ui.Text(title).Style(s.FontSize(12), s.TextColor(inspectorTextPrimary))
				}
			})
	})
}

func (w *InspectorWindow) renderPluginSectionSlot(slotID string) {
	ui.Dynamic(func() {
		_ = w.pluginUISig.Get()
		_ = w.pluginRegRev.Get()
		reg, sduiStore, onAction := w.pluginUIDeps()
		if reg == nil {
			return
		}
		resolved := reg.ResolveSlot(slotID, nil, nil)
		var muts []pluginui.SlotMutation
		for _, it := range resolved.Items {
			if !it.IsBuiltin() && it.Mutation != nil {
				muts = append(muts, *it.Mutation)
			}
		}
		if len(muts) == 0 {
			return
		}

		inspectorSectionDivider()
		ui.Column().
			Label("Inspector Plugin Section: "+slotID).
			Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).
			Children(func() {
				ui.Text(i18n.T("sidebar.plugins")).Style(
					s.FontSize(10),
					s.FontWeight(s.Semibold),
					s.LetterSpacing(0.65),
					s.SingleLine(true),
					s.TextColor(inspectorTextSection),
				)
				inspectorKVGroup(func() {
					for _, raw := range muts {
						mut := raw
						if mut.Surface.Mode == pluginui.SurfaceModeSDUI && sduiStore != nil {
							sid := mut.Surface.SurfaceID
							if sid == "" {
								sid = mut.ID
							}
							if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
								pluginui.RenderSDUI(surf, pluginui.RenderContext{
									VisualStyle: pluginui.SurfaceStyleCinema,
									OnAction:    onAction,
								})
								continue
							}
						}
						label := strings.TrimSpace(mut.Surface.Title)
						if label == "" {
							label = mut.ID
						}
						val := strings.TrimSpace(mut.Surface.Subtitle)
						if val == "" {
							val = strings.TrimSpace(mut.Surface.Badge)
						}
						if val == "" && mut.Surface.Meta != nil {
							if v, ok := mut.Surface.Meta["value"]; ok && v != nil {
								val = fmt.Sprint(v)
							}
						}
						valCopy := val
						inspectorKVRow(label, true, func() string {
							return inspectorOrDash(valCopy)
						})
					}
				})
			})
	})
}

// FormatInspectorReport formats a MediaInfo + PotPlayer-style plain-text diagnostic report
// covering Pipeline, Video In->Out, Audio In->Out, Container metadata, Tracks, Live Status,
// and System diagnostics for one-click clipboard export.
func FormatInspectorReport(snap player.InspectorSnapshot, sys player.InspectorSystemInfo) string {
	var b strings.Builder
	writeSection := func(name string) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[%s]\n", name)
	}
	writeKV := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			value = "—"
		}
		fmt.Fprintf(&b, "  %-18s : %s\n", label, value)
	}

	b.WriteString(i18n.T("win.inspector.report.title") + "\n")
	b.WriteString("==========================\n")

	// [Pipeline]
	writeSection(i18n.T("win.inspector.report.pipeline"))
	writeKV("(1) "+i18n.T("win.inspector.demuxer"), formatPipelineDemuxer(snap))
	writeKV("(2) "+i18n.T("win.inspector.videoDecoder"), formatPipelineVideoDecoder(snap))
	if vf := formatVideoFilters(snap); vf != "" {
		writeKV("(3) "+i18n.T("win.inspector.videoFilters"), vf)
	} else {
		writeKV("(3) "+i18n.T("win.inspector.videoFilters"), i18n.T("common.none"))
	}
	writeKV("(4) "+i18n.T("win.inspector.videoRenderer"), inspectorOrDash(snap.VideoOutput))
	writeKV("(5) "+i18n.T("win.inspector.audioDecoder"), formatPipelineAudioDecoder(snap))
	writeKV("(6) "+i18n.T("win.inspector.audioOutput"), formatPipelineAudioOutput(snap))

	// [Video]
	writeSection(i18n.T("settings.video.title"))
	writeKV(i18n.T("win.inspector.col.codec"), inspectorOrDash(snap.VideoCodec))
	writeKV(i18n.T("win.inspector.decoder"), inspectorOrDash(snap.VideoDecoder))
	writeKV(strings.ReplaceAll(i18n.T("win.inspector.formatInOut"), "→", "->"), strings.ReplaceAll(formatVideoPixelInOut(snap), "→", "->"))
	writeKV(strings.ReplaceAll(i18n.T("win.inspector.sizeInOut"), "→", "->"), strings.ReplaceAll(formatVideoSizeInOut(snap), "→", "->"))
	if snap.FPS > 0 && snap.EstimatedFPS > 0 && math.Abs(snap.FPS-snap.EstimatedFPS) >= 0.05 {
		writeKV(i18n.T("win.inspector.frameRate"), fmt.Sprintf("%.2f fps -> %.2f fps", snap.FPS, snap.EstimatedFPS))
	} else if snap.FPS > 0 {
		writeKV(i18n.T("win.inspector.frameRate"), inspectorFPS(snap.FPS))
	} else {
		writeKV(i18n.T("win.inspector.frameRate"), inspectorFPS(snap.EstimatedFPS))
	}
	if hdr := formatInspectorHDRFormat(snap); hdr != "" {
		writeKV(i18n.T("win.inspector.hdrFormat"), hdr)
	}
	if dovi := formatInspectorDovi(snap); dovi != "" {
		writeKV(i18n.T("win.inspector.dolbyVision"), dovi)
	}
	if snap.VideoSignal.TrackID > 0 {
		for i, value := range videoDetails(snap) {
			writeKV(i18n.T(videoDetailKeys[i]), value)
		}
	}
	primaries := inspectorOrDash(snap.Primaries)
	if snap.Primaries != "" && snap.SignalPeak > 1 {
		primaries = i18n.Tf("win.inspector.report.hdrPeak", map[string]any{"primaries": snap.Primaries, "peak": fmt.Sprintf("%.2f", snap.SignalPeak)})
	}
	writeKV(i18n.T("win.inspector.colorPrimaries"), primaries)
	writeKV(i18n.T("win.inspector.transferMatrix"), formatVideoColorTransferMatrix(snap))
	writeKV(i18n.T("win.inspector.outputColor"), inspectorOrDash(formatVideoOutColor(snap)))
	writeKV(i18n.T("win.inspector.bitrate"), formatBitrate(snap.VideoBitrate))

	// [Audio]
	writeSection(i18n.T("settings.audio.title"))
	writeKV(i18n.T("win.inspector.col.codec"), inspectorOrDash(snap.AudioCodec))
	writeKV(i18n.T("win.inspector.decoder"), inspectorOrDash(snap.AudioDecoder))
	writeKV(i18n.T("win.inspector.sampleRate"), strings.ReplaceAll(formatAudioRateInOut(snap), "→", "->"))
	writeKV(i18n.T("win.inspector.sampleFormat"), strings.ReplaceAll(formatAudioFormatInOut(snap), "→", "->"))
	writeKV(i18n.T("win.inspector.channels"), strings.ReplaceAll(formatAudioChannelsInOut(snap), "→", "->"))
	writeKV(i18n.T("win.inspector.bitrate"), formatBitrate(snap.AudioBitrate))

	// [General]
	writeSection(i18n.T("win.inspector.tab.general"))
	writeKV(i18n.T("win.inspector.report.completeName"), inspectorOrDash(snap.CurrentURL))
	title := snap.MediaTitle
	if title == "" {
		title = snap.Title
	}
	writeKV(i18n.T("win.inspector.mediaTitle"), inspectorOrDash(title))
	writeKV(i18n.T("win.inspector.format"), inspectorOrDash(snap.FileFormat))
	writeKV(i18n.T("win.inspector.fileSize"), formatBytes(snap.FileSize))
	if snap.Duration > 0 {
		writeKV(i18n.T("win.inspector.duration"), model.FormatVideoTime(snap.Duration, false))
	} else {
		writeKV(i18n.T("win.inspector.duration"), "—")
	}
	writeKV(i18n.T("win.inspector.overallBitrate"), formatOverallBitrate(snap))
	writeKV(i18n.T("win.inspector.frameRate"), inspectorFPS(snap.FPS))
	writeKV(i18n.T("win.inspector.chapters"), strconv.FormatInt(snap.ChapterCount, 10))
	writeKV(i18n.T("win.inspector.editions"), strconv.FormatInt(snap.EditionCount, 10))
	if app := metadataWritingApp(snap); app != "" {
		writeKV(i18n.T("win.inspector.writingApp"), app)
	}
	if desc := snap.Metadata["description"]; desc != "" {
		writeKV(i18n.T("win.inspector.description"), desc)
	}
	if snap.Comment != "" {
		writeKV(i18n.T("win.inspector.comment"), snap.Comment)
	}
	for _, k := range inspectorExtraMetadataKeys(snap.Metadata) {
		writeKV(formatMetadataLabel(k), snap.Metadata[k])
	}

	// [Tracks]
	writeSection(i18n.T("win.inspector.tab.tracks"))
	tracks := inspectorAllTracks(snap)
	if len(tracks) == 0 {
		fmt.Fprintf(&b, "  %s\n", i18n.T("win.inspector.report.noTracks"))
	} else {
		for _, t := range tracks {
			label := fmt.Sprintf("%s #%d", trackTypeFullName(t.Type), t.ID)
			writeKV(label, formatTrackReportLine(t))
		}
	}

	// [Status]
	writeSection(i18n.T("win.inspector.tab.status"))
	writeKV(i18n.T("win.inspector.state"), formatPlayerStateLabel(snap.State))
	speedText := "—"
	if snap.Speed > 0 {
		speedText = fmt.Sprintf("%.2fx", snap.Speed)
	}
	writeKV(i18n.T("win.inspector.position"), fmt.Sprintf("%s / %s (%s)",
		model.FormatVideoTime(snap.Position, false),
		model.FormatVideoTime(snap.Duration, false),
		speedText,
	))
	writeKV(i18n.T("win.inspector.avSync"), i18n.Tf("win.inspector.report.sync", map[string]any{"current": fmt.Sprintf("%+.3f", snap.AVSync), "total": fmt.Sprintf("%+.3f", snap.TotalAVSync)}))
	writeKV("FPS", i18n.Tf("win.inspector.report.fps", map[string]any{"container": inspectorFPS(snap.FPS), "output": inspectorFPS(snap.EstimatedFPS), "display": inspectorFPS(snap.DisplayFPS)}))
	writeKV(i18n.T("win.inspector.droppedFrames"), i18n.Tf("win.inspector.report.drops", map[string]any{"output": snap.DroppedFrames, "decoder": snap.DecoderDroppedFrames, "mistimed": snap.MistimedFrames}))
	rateText := "—"
	if snap.CacheSpeed > 0 {
		rateText = formatBytes(snap.CacheSpeed) + "/s"
	}
	writeKV(i18n.T("win.inspector.report.cache"), fmt.Sprintf("%.2f s | %s | %s",
		snap.DemuxCacheDuration, formatBytes(snap.CacheBytes), rateText))

	// [System]
	writeSection(i18n.T("win.inspector.tab.system"))
	osSummary := formatOSName(sys.OS)
	if sys.OSVersion != "" {
		osSummary += " " + sys.OSVersion
	}
	if sys.Arch != "" {
		osSummary += " (" + sys.Arch + ")"
	}
	writeKV("OS", osSummary)
	cpuSummary := inspectorOrDash(sys.CPU)
	if sys.LogicalCPUs > 0 {
		cpuSummary = i18n.Tf("win.inspector.report.cpu", map[string]any{"model": cpuSummary, "count": sys.LogicalCPUs})
	}
	writeKV("CPU", cpuSummary)
	writeKV("GPU", inspectorOrDash(sys.GPU))
	writeKV(i18n.T("win.inspector.physicalRAM"), formatUintBytes(sys.RAMBytes))
	writeKV(i18n.T("win.inspector.report.processMemory"), i18n.Tf("win.inspector.report.memoryValues", map[string]any{"heap": formatUintBytes(sys.HeapAlloc), "sys": formatUintBytes(sys.SysMem)}))
	writeKV("libmpv", inspectorOrDash(snap.MPVVersion))
	writeKV("FFmpeg", inspectorOrDash(snap.FFmpegVersion))

	return b.String()
}

// --- Borderless Liquid Glass Inspector Primitives ---

type inspectorBadgeTone uint8

const (
	badgeToneNeutral inspectorBadgeTone = iota
	badgeToneAccent
	badgeToneOK
	badgeToneWarn
	badgeToneDanger
)

func toneTextColor(tone inspectorBadgeTone) s.Color {
	switch tone {
	case badgeToneAccent:
		return inspectorAccentText
	case badgeToneOK:
		return inspectorOKText
	case badgeToneWarn:
		return inspectorWarnText
	case badgeToneDanger:
		return inspectorDangerText
	default:
		return inspectorTextPrimary
	}
}

func playerStateColor(state model.PlayerState) s.Color {
	switch state {
	case model.StatePlaying:
		return inspectorOKText
	case model.StatePaused:
		return inspectorWarnText
	case model.StateLoading:
		return inspectorAccentText
	default:
		return inspectorTextKey
	}
}

func inspectorSection(titleKey string, trailing func(), content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 4, 0), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string { return strings.ToUpper(i18n.T(titleKey)) }).Style(
				s.Grow(1),
				s.FontSize(10),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(0.65),
				s.SingleLine(true),
				s.TextColor(inspectorTextSection),
			)
			if trailing != nil {
				trailing()
			}
		})
		content()
	})
}

func inspectorSectionDivider() {
	ui.Box().Style(
		s.Width(s.Fill),
		s.Height(1),
		s.Background(inspectorSectionRule),
	)
}

func inspectorKVGroup(children func()) {
	ui.Column().
		Style(s.Width(s.Fill), s.Gap(3), s.Align(s.Stretch)).
		Children(children)
}

func inspectorRowLabel(label string) {
	ui.Text(label).Style(
		s.Width(inspectorKeyColW),
		s.NoShrink(true),
		s.FontSize(11.5),
		s.FontWeight(s.Regular),
		s.SingleLine(true),
		s.TextColor(inspectorTextKey),
	)
}

func inspectorPipelineRow(step string, label string, value func() string) {
	ui.Row().
		Style(s.Width(s.Fill), s.MinHeight(18), s.Gap(10), s.Align(s.Start)).
		Children(func() {
			ui.Row().Style(s.Width(inspectorKeyColW), s.NoShrink(true), s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Text(step).Style(
					s.Font("monospace"),
					s.FontSize(10.5),
					s.FontFeatures("tnum"),
					s.NoShrink(true),
					s.TextColor(inspectorTextMuted),
				)
				ui.Text(label).Style(
					s.FontSize(11),
					s.SingleLine(true),
					s.TextColor(inspectorTextKey),
				)
			})
			ui.Text(value).Selectable().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(11),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if value() == "—" {
						return s.TextColor(inspectorTextMuted)
					}
					return s.TextColor(inspectorTextSubtle)
				}),
			)
		})
}

func inspectorPipelineRowDynamic(step func() string, label string, value func() string) {
	ui.Row().
		Style(s.Width(s.Fill), s.MinHeight(18), s.Gap(10), s.Align(s.Start)).
		Children(func() {
			ui.Row().Style(s.Width(inspectorKeyColW), s.NoShrink(true), s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Text(step).Style(
					s.Font("monospace"),
					s.FontSize(10.5),
					s.FontFeatures("tnum"),
					s.NoShrink(true),
					s.TextColor(inspectorTextMuted),
				)
				ui.Text(label).Style(
					s.FontSize(11),
					s.SingleLine(true),
					s.TextColor(inspectorTextKey),
				)
			})
			ui.Text(value).Selectable().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(11),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if value() == "—" {
						return s.TextColor(inspectorTextMuted)
					}
					return s.TextColor(inspectorTextSubtle)
				}),
			)
		})
}

func inspectorKVRow(label string, tabular bool, value func() string) {
	ui.Row().
		Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Start)).
		Children(func() {
			inspectorRowLabel(label)
			attrs := []s.Attr{
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr {
					if value() == "—" {
						return s.TextColor(inspectorTextMuted)
					}
					return s.TextColor(inspectorTextPrimary)
				}),
			}
			if tabular {
				attrs = append(attrs, s.FontFeatures("tnum"))
			}
			ui.Text(value).Selectable().Style(attrs...)
		})
}

func inspectorMonoKVRow(label string, value func() string) {
	ui.Row().
		Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Start)).
		Children(func() {
			inspectorRowLabel(label)
			ui.Text(value).Selectable().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Font("monospace"),
				s.FontSize(11),
				s.Dynamic(func() s.Attr {
					if value() == "—" {
						return s.TextColor(inspectorTextMuted)
					}
					return s.TextColor(inspectorTextPrimary)
				}),
			)
		})
}

func inspectorSemanticKVRow(label string, tabular bool, value func() (string, inspectorBadgeTone)) {
	ui.Row().
		Style(s.Width(s.Fill), s.MinHeight(19), s.Gap(10), s.Align(s.Start)).
		Children(func() {
			inspectorRowLabel(label)
			attrs := []s.Attr{
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(11.5),
				s.Dynamic(func() s.Attr {
					v, tone := value()
					if tone != badgeToneNeutral {
						return s.Of(s.TextColor(toneTextColor(tone)), s.FontWeight(s.Semibold))
					}
					if v == "—" {
						return s.TextColor(inspectorTextMuted)
					}
					return s.TextColor(inspectorTextPrimary)
				}),
			}
			if tabular {
				attrs = append(attrs, s.FontFeatures("tnum"))
			}
			ui.Text(func() string {
				v, _ := value()
				return v
			}).Selectable().Style(attrs...)
		})
}

func inspectorSoftPill(text string, bg, fg s.Color) {
	ui.Box().
		Style(
			s.Padding(1.5, 6),
			s.Radius(4),
			s.NoShrink(true),
			s.Background(bg),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Text(text).Style(
				s.FontSize(10),
				s.FontWeight(s.Semibold),
				s.SingleLine(true),
				s.TextColor(fg),
			)
		})
}

func inspectorDynamicSoftPill(text func() string, bg, fg s.Color) {
	ui.Box().
		Style(
			s.Padding(1.5, 6),
			s.Radius(4),
			s.NoShrink(true),
			s.Background(bg),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Text(text).Style(
				s.FontSize(10),
				s.FontWeight(s.Semibold),
				s.SingleLine(true),
				s.TextColor(fg),
			)
		})
}

func inspectorFlagLabel(text string, fg s.Color) {
	ui.Text(text).Style(
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.SingleLine(true),
		s.TextColor(fg),
	)
}

func inspectorGhostAction(text, ariaLabel string, withCopyIcon bool, onClick func()) {
	ui.ButtonBase().
		Label(ariaLabel).
		OnClick(onClick).
		Style(
			s.Height(19),
			s.Padding(0, 6),
			s.Radius(5),
			s.Gap(3),
			s.NoShrink(true),
			s.Background(s.Transparent),
			s.TextColor(inspectorTextKey),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(inspectorControlTransition),
			s.Hover(
				s.Background(inspectorControlHoverBg),
				s.TextColor(inspectorTextPrimary),
			),
			s.Pressed(
				s.Scale(0.95),
				s.Background(inspectorControlPressBg),
			),
		).
		Children(func() {
			if withCopyIcon {
				ui.Icon(getInspectorCopyIcon()).Style(
					s.Width(10.5),
					s.Height(10.5),
					s.NoShrink(true),
				)
			}
			ui.Text(text).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.SingleLine(true))
		})
}

func inspectorTextInputStyle() s.Attr {
	return s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(26),
		s.MinHeight(26),
		s.Padding(0, 9),
		s.Radius(7),
		s.BorderWidth(0),
		s.BorderColor(s.Transparent),
		s.FontSize(11.5),
		s.Background(inspectorControlBg),
		s.TextColor(inspectorTextPrimary),
		ui.Animate(inspectorControlTransition),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.085))),
		s.Focused(s.Background(inspectorInputFocusBg), s.BorderWidth(0), s.BorderColor(s.Transparent)),
	)
}

// --- Formatting, Pipeline & Track Helpers ---

func formatGeneralHeroSummary(sn player.InspectorSnapshot) string {
	var parts []string
	if sn.VideoCodec != "" {
		parts = append(parts, strings.ToUpper(sn.VideoCodec))
	} else if sn.AudioCodec != "" {
		parts = append(parts, strings.ToUpper(sn.AudioCodec))
	}
	if sn.VideoWidth > 0 && sn.VideoHeight > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", sn.VideoWidth, sn.VideoHeight))
	}
	if depth := inspectorBitDepth(sn); depth > 0 {
		parts = append(parts, i18n.Tf("win.inspector.bitDepth", map[string]any{"depth": depth}))
	}
	if sn.FPS > 0 {
		parts = append(parts, inspectorFPS(sn.FPS))
	} else if sn.EstimatedFPS > 0 {
		parts = append(parts, inspectorFPS(sn.EstimatedFPS))
	}
	if sn.Duration > 0 {
		parts = append(parts, model.FormatVideoTime(sn.Duration, false))
	}
	return strings.Join(parts, " · ")
}

func inspectorAllTracks(sn player.InspectorSnapshot) []player.InspectorTrack {
	if len(sn.DetailedTracks) > 0 {
		return sn.DetailedTracks
	}
	total := len(sn.VideoTracks) + len(sn.AudioTracks) + len(sn.SubTracks)
	if total == 0 {
		return nil
	}
	out := make([]player.InspectorTrack, 0, total)
	convert := func(list []model.Track) {
		for _, t := range list {
			key := fmt.Sprintf("%s:%d", t.Type, t.ID)
			out = append(out, player.InspectorTrack{
				ID:               t.ID,
				SourceID:         sn.TrackSourceIDs[key],
				Type:             t.Type,
				Title:            t.Title,
				Lang:             t.Lang,
				Codec:            t.Codec,
				DecoderDesc:      t.DecoderDesc,
				DemuxW:           t.DemuxW,
				DemuxH:           t.DemuxH,
				DemuxFPS:         t.DemuxFPS,
				DemuxChannels:    t.DemuxChannels,
				DemuxSampleRate:  t.DemuxSampleRate,
				DemuxBitrate:     t.DemuxBitrate,
				Default:          t.Default,
				Forced:           t.Forced,
				External:         t.External,
				ExternalFilename: t.ExternalFilename,
				Selected:         t.Selected,
				AlbumArt:         t.AlbumArt,
			})
		}
	}
	convert(sn.VideoTracks)
	convert(sn.AudioTracks)
	convert(sn.SubTracks)
	return out
}

func inspectorTrackKey(track player.InspectorTrack) string {
	return fmt.Sprintf("%s:%d", track.Type, track.ID)
}

func inspectorOrDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "—"
	}
	return v
}

func inspectorFPS(fps float64) string {
	if fps <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f fps", fps)
}

func inspectorBitDepth(sn player.InspectorSnapshot) int {
	if sn.VideoBitDepth > 0 {
		return sn.VideoBitDepth
	}
	return player.InferPixelFormatBitDepth(sn.PixelFormat, sn.HardwarePixelFormat)
}

func formatUintBytes(b uint64) string {
	if b == 0 {
		return "—"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func formatOSName(goos string) string {
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "":
		return "—"
	default:
		return goos
	}
}

func formatPlayerStateLabel(state model.PlayerState) string {
	switch state {
	case model.StateIdle:
		return i18n.T("win.inspector.state.idle")
	case model.StateLoading:
		return i18n.T("win.inspector.state.loading")
	case model.StatePlaying:
		return i18n.T("win.inspector.state.playing")
	case model.StatePaused:
		return i18n.T("win.inspector.state.paused")
	case model.StateStopping:
		return i18n.T("win.inspector.state.stopping")
	case model.StateShuttingDown:
		return i18n.T("win.inspector.state.shuttingDown")
	case model.StateShutDown:
		return i18n.T("win.inspector.state.stopped")
	default:
		return state.String()
	}
}

func frameDropTone(n int64) inspectorBadgeTone {
	switch {
	case n >= 10:
		return badgeToneDanger
	case n > 0:
		return badgeToneWarn
	default:
		return badgeToneNeutral
	}
}

func formatHeroDecoder(sn player.InspectorSnapshot) string {
	hw := strings.TrimSpace(sn.HWDecCurrent)
	if hw != "" && !strings.EqualFold(hw, "no") {
		switch strings.ToLower(hw) {
		case "videotoolbox", "videotoolbox-copy":
			return "VideoToolbox"
		case "d3d11va", "d3d11va-copy":
			return "D3D11VA"
		case "nvdec", "nvdec-copy":
			return "NVDEC"
		case "vaapi", "vaapi-copy":
			return "VA-API"
		case "vulkan", "vulkan-copy":
			return "Vulkan"
		default:
			return hw
		}
	}
	return ""
}

func formatPipelineDemuxer(sn player.InspectorSnapshot) string {
	if sn.Demuxer != "" {
		if sn.FileFormat != "" && !strings.EqualFold(sn.Demuxer, sn.FileFormat) {
			return fmt.Sprintf("%s (%s)", sn.Demuxer, sn.FileFormat)
		}
		return sn.Demuxer
	}
	return inspectorOrDash(sn.FileFormat)
}

func formatPipelineVideoDecoder(sn player.InspectorSnapshot) string {
	base := sn.VideoDecoder
	if base == "" {
		base = sn.VideoCodec
	}
	hw := formatHeroDecoder(sn)
	if base == "" && hw == "" {
		return "—"
	}
	if base == "" {
		return hw
	}
	if hw != "" {
		return fmt.Sprintf("%s (%s)", base, hw)
	}
	return base
}

func formatVideoFilters(sn player.InspectorSnapshot) string {
	if len(sn.VideoFilters) > 0 {
		names := make([]string, 0, len(sn.VideoFilters))
		for _, f := range sn.VideoFilters {
			if f.Name != "" {
				names = append(names, f.Name)
			}
		}
		if len(names) > 0 {
			return strings.Join(names, ", ")
		}
	}
	return strings.TrimSpace(sn.VideoFilterChain)
}

func formatAudioFilters(sn player.InspectorSnapshot) string {
	if len(sn.AudioFilters) > 0 {
		names := make([]string, 0, len(sn.AudioFilters))
		for _, f := range sn.AudioFilters {
			if f.Name != "" {
				names = append(names, f.Name)
			}
		}
		if len(names) > 0 {
			return strings.Join(names, ", ")
		}
	}
	return strings.TrimSpace(sn.AudioFilterChain)
}

func formatPipelineAudioDecoder(sn player.InspectorSnapshot) string {
	base := sn.AudioDecoder
	if base == "" {
		base = sn.AudioCodec
	}
	af := formatAudioFilters(sn)
	if base == "" && af == "" {
		return "—"
	}
	if base == "" {
		return i18n.Tf("win.inspector.audioFiltersValue", map[string]any{"filters": af})
	}
	if af != "" {
		return fmt.Sprintf("%s + [%s]", base, af)
	}
	return base
}

func formatPipelineAudioOutput(sn player.InspectorSnapshot) string {
	switch {
	case sn.AudioDeviceDesc != "" && sn.AudioOutput != "" && !strings.EqualFold(sn.AudioDeviceDesc, sn.AudioOutput):
		return fmt.Sprintf("%s (%s)", sn.AudioDeviceDesc, sn.AudioOutput)
	case sn.AudioDeviceDesc != "":
		return sn.AudioDeviceDesc
	case sn.AudioOutput != "":
		return sn.AudioOutput
	case sn.AudioDevice != "":
		return sn.AudioDevice
	default:
		return "—"
	}
}

func formatOverallBitrate(sn player.InspectorSnapshot) string {
	if sn.FileSize > 0 && sn.Duration > 0 {
		bps := int64((float64(sn.FileSize) * 8) / sn.Duration)
		return formatBitrate(bps)
	}
	if total := sn.VideoBitrate + sn.AudioBitrate; total > 0 {
		return formatBitrate(total)
	}
	return "—"
}

func formatAspectRatio(w, h int, aspect float64) string {
	if aspect <= 0 && w > 0 && h > 0 {
		aspect = float64(w) / float64(h)
	}
	if aspect <= 0 {
		return ""
	}
	known := []struct {
		ratio float64
		label string
	}{
		{16.0 / 9.0, "16:9"},
		{4.0 / 3.0, "4:3"},
		{21.0 / 9.0, "21:9"},
		{16.0 / 10.0, "16:10"},
		{3.0 / 2.0, "3:2"},
		{1.0, "1:1"},
		{9.0 / 16.0, "9:16"},
	}
	for _, k := range known {
		if math.Abs(aspect-k.ratio) < 0.02 {
			return k.label
		}
	}
	return fmt.Sprintf("%.2f:1", aspect)
}

func formatVideoPixelInOut(sn player.InspectorSnapshot) string {
	inFmt := sn.PixelFormat
	if sn.HardwarePixelFormat != "" && !strings.EqualFold(sn.HardwarePixelFormat, sn.PixelFormat) {
		if inFmt != "" {
			inFmt = fmt.Sprintf("%s (%s)", inFmt, sn.HardwarePixelFormat)
		} else {
			inFmt = sn.HardwarePixelFormat
		}
	}
	if depth := inspectorBitDepth(sn); depth > 0 && inFmt != "" {
		inFmt = inFmt + ", " + i18n.Tf("win.inspector.bitDepth", map[string]any{"depth": depth})
	}
	outFmt := sn.VideoOutPixelFormat
	switch {
	case inFmt != "" && outFmt != "" && !strings.EqualFold(inFmt, outFmt):
		return fmt.Sprintf("%s → %s", inFmt, outFmt)
	case inFmt != "":
		return inFmt
	case outFmt != "":
		return outFmt
	default:
		return "—"
	}
}

func formatVideoSizeInOut(sn player.InspectorSnapshot) string {
	formatDim := func(w, h int, aspect float64) string {
		if w <= 0 || h <= 0 {
			return ""
		}
		if ar := formatAspectRatio(w, h, aspect); ar != "" {
			return fmt.Sprintf("%d × %d (%s)", w, h, ar)
		}
		return fmt.Sprintf("%d × %d", w, h)
	}
	inDim := formatDim(sn.VideoWidth, sn.VideoHeight, sn.VideoAspect)
	outDim := formatDim(sn.VideoOutWidth, sn.VideoOutHeight, sn.VideoOutAspect)
	switch {
	case inDim != "" && outDim != "" && inDim != outDim:
		return fmt.Sprintf("%s → %s", inDim, outDim)
	case inDim != "":
		return inDim
	case outDim != "":
		return outDim
	default:
		return "—"
	}
}

var videoDetailKeys = [...]string{
	"win.inspector.selectedSignal", "win.inspector.actualVideo", "win.inspector.requestedOutput", "win.inspector.outputReason", "win.inspector.displayReadback",
}

func videoDetails(sn player.InspectorSnapshot) [len(videoDetailKeys)]string {
	sig, out := sn.VideoSignal, sn.Snapshot.VideoOutput
	source := fmt.Sprintf("#%d · %s", sig.TrackID, inspectorOrDash(sig.Codec))
	if sig.Profile != "" {
		source += " · " + sig.Profile
	}
	if sig.BitDepth > 0 {
		source += fmt.Sprintf(" · %d-bit", sig.BitDepth)
	}
	if sig.DVLevel > 0 {
		source += fmt.Sprintf(" · L%d", sig.DVLevel)
	}
	if sig.DVCompat > 0 {
		source += fmt.Sprintf(" · BL %d", sig.DVCompat)
	}
	if sig.HDR10Plus {
		source += " · HDR10+"
	}
	actual := inspectorOrDash(out.Hardware) + " · " + inspectorOrDash(out.VO)
	if out.Processing != "" {
		actual += " · " + out.Processing
	}
	request := strings.ToUpper(inspectorOrDash(out.Range))
	if out.RequestedFPS > 0 {
		request += fmt.Sprintf(" · %.3f fps", out.RequestedFPS)
	}
	if out.PeakNits > 0 {
		request += fmt.Sprintf(" · %d nits", out.PeakNits)
	}
	switch out.Mapping {
	case "renderer":
		request += " · " + i18n.T("win.inspector.rendererMapping")
	case "display":
		request += " · " + i18n.T("win.inspector.displayMapping")
	}
	reason := inspectorOrDash(out.Reason)
	if out.Decode != "" {
		reason = out.Decode + " · " + reason
	}
	if out.Recovery != "" {
		reason += " · " + out.Recovery
	}
	observed := out.ConfirmedRange
	if observed == "" {
		observed = i18n.T("win.inspector.rangeUnknown")
	}
	if out.RefreshHz > 0 {
		observed += fmt.Sprintf(" · %.3f Hz", out.RefreshHz)
	}
	if out.DisplayID != "" {
		observed += " · " + out.DisplayID
	}
	return [len(videoDetailKeys)]string{source, actual, request, reason, observed}
}

func formatInspectorHDRFormat(sn player.InspectorSnapshot) string {
	if sn.DoviProfile > 0 {
		if strings.TrimSpace(sn.HDRFormat) != "" {
			return strings.TrimSpace(sn.HDRFormat)
		}
		return "Dolby Vision"
	}
	hdr := strings.TrimSpace(sn.HDRFormat)
	if hdr == "" || strings.EqualFold(hdr, "SDR") {
		return ""
	}
	switch strings.ToLower(hdr) {
	case "pq", "smpte2084", "st2084":
		return "HDR10 (PQ)"
	default:
		return hdr
	}
}

func formatInspectorDovi(sn player.InspectorSnapshot) string {
	if sn.DoviProfile <= 0 {
		return ""
	}
	el := strings.ToUpper(strings.TrimSpace(sn.DoviEL))
	if el != "" {
		return fmt.Sprintf("Profile %d (%s)", sn.DoviProfile, el)
	}
	return fmt.Sprintf("Profile %d", sn.DoviProfile)
}

func formatInspectorHDRPill(sn player.InspectorSnapshot) string {
	if sn.DoviProfile > 0 {
		el := strings.ToUpper(strings.TrimSpace(sn.DoviEL))
		if el == "FEL" || el == "MEL" {
			return fmt.Sprintf("DV P%d %s", sn.DoviProfile, el)
		}
		return fmt.Sprintf("DV P%d", sn.DoviProfile)
	}
	hdr := strings.TrimSpace(sn.HDRFormat)
	if hdr != "" && !strings.EqualFold(hdr, "SDR") {
		switch strings.ToLower(hdr) {
		case "dolby vision", "dv":
			return "DV"
		case "hdr10+", "hdr10plus":
			return "HDR10+"
		case "hdr10", "pq", "smpte2084", "st2084":
			return "HDR10"
		case "hlg", "arib-std-b67":
			return "HLG"
		default:
			return hdr
		}
	}
	if sn.SignalPeak > 1 || sn.VideoHDR {
		return "HDR"
	}
	return ""
}

func formatVideoColorTransferMatrix(sn player.InspectorSnapshot) string {
	var parts []string
	if sn.Transfer != "" {
		parts = append(parts, sn.Transfer)
	}
	if sn.ColorMatrix != "" {
		parts = append(parts, sn.ColorMatrix)
	}
	if sn.ColorLevels != "" {
		parts = append(parts, sn.ColorLevels)
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " / ")
}

func formatVideoOutColor(sn player.InspectorSnapshot) string {
	var parts []string
	if sn.VideoOutPrimaries != "" {
		parts = append(parts, sn.VideoOutPrimaries)
	}
	if sn.VideoOutTransfer != "" {
		parts = append(parts, sn.VideoOutTransfer)
	}
	if len(parts) > 0 {
		return strings.Join(parts, " / ")
	}
	return sn.OutputColorSpace
}

func formatAudioRateInOut(sn player.InspectorSnapshot) string {
	switch {
	case sn.SampleRate > 0 && sn.AudioOutSampleRate > 0:
		return fmt.Sprintf("%d Hz → %d Hz", sn.SampleRate, sn.AudioOutSampleRate)
	case sn.SampleRate > 0:
		return fmt.Sprintf("%d Hz", sn.SampleRate)
	case sn.AudioOutSampleRate > 0:
		return fmt.Sprintf("%d Hz", sn.AudioOutSampleRate)
	default:
		return "—"
	}
}

func formatAudioFormatInOut(sn player.InspectorSnapshot) string {
	switch {
	case sn.AudioFormat != "" && sn.AudioOutFormat != "":
		return fmt.Sprintf("%s → %s", sn.AudioFormat, sn.AudioOutFormat)
	case sn.AudioFormat != "":
		return sn.AudioFormat
	case sn.AudioOutFormat != "":
		return sn.AudioOutFormat
	default:
		return "—"
	}
}

func formatAudioChannelsInOut(sn player.InspectorSnapshot) string {
	fmtCh := func(ch string, count int) string {
		switch {
		case ch != "" && count > 0:
			return fmt.Sprintf("%s (%s)", ch, i18n.Tf("win.inspector.channelCount", map[string]any{"count": count}))
		case ch != "":
			return ch
		case count > 0:
			return i18n.Tf("win.inspector.channelCount", map[string]any{"count": count})
		default:
			return ""
		}
	}
	inCh := fmtCh(sn.Channels, sn.AudioChannelCount)
	outCh := fmtCh(sn.AudioOutChannels, sn.AudioOutChannelCount)
	switch {
	case inCh != "" && outCh != "":
		return fmt.Sprintf("%s → %s", inCh, outCh)
	case inCh != "":
		return inCh
	case outCh != "":
		return outCh
	default:
		return "—"
	}
}

func metadataWritingApp(sn player.InspectorSnapshot) string {
	for _, key := range []string{"encoder", "writing_application", "software"} {
		if v := strings.TrimSpace(sn.Metadata[key]); v != "" {
			return v
		}
	}
	return ""
}

func inspectorExtraMetadataKeys(meta map[string]string) []string {
	if len(meta) == 0 {
		return nil
	}
	skip := map[string]bool{
		"title":               true,
		"comment":             true,
		"description":         true,
		"encoder":             true,
		"writing_application": true,
		"software":            true,
	}
	keys := make([]string, 0, len(meta))
	for k, v := range meta {
		if skip[k] || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func formatMetadataLabel(key string) string {
	parts := strings.FieldsFunc(key, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	for i, part := range parts {
		if len(part) > 0 {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	if len(parts) == 0 {
		return key
	}
	return strings.Join(parts, " ")
}

func trackTypeBadgeTone(kind model.TrackType) inspectorBadgeTone {
	switch kind {
	case model.TrackVideo:
		return badgeToneAccent
	case model.TrackAudio:
		return badgeToneOK
	case model.TrackSub:
		return badgeToneWarn
	default:
		return badgeToneNeutral
	}
}

func trackTypeFullName(kind model.TrackType) string {
	switch kind {
	case model.TrackVideo:
		return i18n.T("settings.video.title")
	case model.TrackAudio:
		return i18n.T("settings.audio.title")
	case model.TrackSub:
		return i18n.T("win.inspector.trackSubtitle")
	default:
		return inspectorOrDash(string(kind))
	}
}

func trackReadableTitle(t player.InspectorTrack) string {
	if t.Title != "" {
		return t.Title
	}
	if t.Lang != "" {
		return i18n.Tf("win.inspector.trackWithLanguage", map[string]any{"id": t.ID, "language": t.Lang})
	}
	if t.ID > 0 {
		return i18n.Tf("player.trackNumber", map[string]any{"id": t.ID})
	}
	return ""
}

func formatTrackSelectLabel(t player.InspectorTrack) string {
	title := trackReadableTitle(t)
	var parts []string
	parts = append(parts, fmt.Sprintf("%s #%d", trackTypeFullName(t.Type), t.ID))
	if title != "" {
		parts = append(parts, title)
	}
	if t.Lang != "" {
		parts = append(parts, strings.ToUpper(t.Lang))
	}
	label := strings.Join(parts, " · ")
	if t.Codec != "" {
		label += " (" + t.Codec + ")"
	}
	return label
}

func formatTrackStreamSummary(t player.InspectorTrack) string {
	var parts []string
	switch t.Type {
	case model.TrackVideo:
		if t.DemuxW > 0 && t.DemuxH > 0 {
			parts = append(parts, fmt.Sprintf("%d × %d", t.DemuxW, t.DemuxH))
		}
		if t.DemuxFPS > 0 {
			parts = append(parts, inspectorFPS(t.DemuxFPS))
		}
	case model.TrackAudio:
		if t.DemuxSampleRate > 0 {
			parts = append(parts, fmt.Sprintf("%d Hz", t.DemuxSampleRate))
		}
		if t.DemuxChannels != "" {
			parts = append(parts, t.DemuxChannels)
		}
	case model.TrackSub:
		if t.ExternalFilename != "" {
			parts = append(parts, t.ExternalFilename)
		}
	}
	if t.DemuxBitrate > 0 {
		parts = append(parts, formatBitrate(t.DemuxBitrate))
	}
	if len(parts) == 0 && t.DecoderDesc != "" {
		parts = append(parts, t.DecoderDesc)
	}
	return strings.Join(parts, " · ")
}

func formatTrackReportLine(t player.InspectorTrack) string {
	var parts []string
	if title := trackReadableTitle(t); title != "" {
		parts = append(parts, title)
	}
	if t.Lang != "" {
		parts = append(parts, t.Lang)
	}
	if t.Codec != "" {
		parts = append(parts, t.Codec)
	}
	if summary := formatTrackStreamSummary(t); summary != "" {
		parts = append(parts, strings.ReplaceAll(summary, " × ", "x"))
	}
	var flags []string
	if t.Selected {
		flags = append(flags, i18n.T("win.inspector.selected"))
	}
	if t.Default {
		flags = append(flags, i18n.T("common.default"))
	}
	if t.Forced {
		flags = append(flags, i18n.T("win.inspector.forced"))
	}
	if t.External {
		flags = append(flags, i18n.T("win.inspector.external"))
	}
	if t.AlbumArt {
		flags = append(flags, i18n.T("win.inspector.albumArt"))
	}
	line := strings.Join(parts, " | ")
	if len(flags) > 0 {
		line += " [" + strings.Join(flags, ", ") + "]"
	}
	return inspectorOrDash(line)
}

func trackHasAnyFlag(t player.InspectorTrack) bool {
	return t.Selected || t.Default || t.Forced || t.External || t.AlbumArt
}
