package sidebar

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// Side identifies the left (leading) or right (trailing) edge of the player window.
type Side uint8

const (
	SideLeading Side = iota
	SideTrailing
)

// PanelGroup groups related sidebar tabs that share a dock-side preference.
type PanelGroup uint8

const (
	GroupNone PanelGroup = iota
	GroupQuickSettings
	GroupPlaylist
	GroupPlugins
)

// TabGroup returns the PanelGroup owning tab.
func TabGroup(tab beeui.SidebarTab) PanelGroup {
	switch tab {
	case beeui.SidebarVideo, beeui.SidebarAudio, beeui.SidebarSubtitles, beeui.SidebarLayout:
		return GroupQuickSettings
	case beeui.SidebarPlaylist, beeui.SidebarChapters:
		return GroupPlaylist
	case beeui.SidebarPlugins:
		return GroupPlugins
	default:
		return GroupNone
	}
}

// sidebarVisualTokens holds IINA 1.5+ Liquid Glass sidebar color tokens.
type sidebarVisualTokens struct {
	dark            bool
	panelTint       s.Color
	panelFallbackBg s.Color
	panelEdgeBorder s.Color
	pillTint        s.Color
	pillBorder      s.Color
	pillActiveBg    s.Color
	pillHoverBg     s.Color
	cardBg          s.Color
	cardBorder      s.Color
	hairline        s.Color
	segBg           s.Color
	segDivider      s.Color
	segHoverBg      s.Color
	accent          s.Color
	accentText      s.Color
	textPrimary     s.Color
	textSecondary   s.Color
	textMuted       s.Color
	langBadgeBg     s.Color
}

func resolveSidebarTokens(pref config.Theme, systemDark bool) sidebarVisualTokens {
	isDark := true
	switch pref {
	case config.ThemeLight:
		isDark = false
	case config.ThemeSystem:
		isDark = systemDark
	default:
		isDark = true
	}

	if !isDark {
		return sidebarVisualTokens{
			dark:            false,
			panelTint:       s.RGBA(246, 246, 250, 0.44),
			panelFallbackBg: s.RGBA(244, 244, 248, 0.90),
			panelEdgeBorder: s.RGBA(0, 0, 0, 0.14),
			pillTint:        s.RGBA(255, 255, 255, 0.36),
			pillBorder:      s.RGBA(0, 0, 0, 0.12),
			pillActiveBg:    s.RGBA(255, 255, 255, 0.78),
			pillHoverBg:     s.RGBA(0, 0, 0, 0.06),
			cardBg:          s.RGBA(255, 255, 255, 0.56),
			cardBorder:      s.RGBA(0, 0, 0, 0.10),
			hairline:        s.RGBA(0, 0, 0, 0.09),
			segBg:           s.RGBA(0, 0, 0, 0.07),
			segDivider:      s.RGBA(0, 0, 0, 0.14),
			segHoverBg:      s.RGBA(0, 0, 0, 0.06),
			accent:          s.RGB(0, 122, 255),
			accentText:      s.RGB(255, 255, 255),
			textPrimary:     s.RGBA(0, 0, 0, 0.90),
			textSecondary:   s.RGBA(0, 0, 0, 0.62),
			textMuted:       s.RGBA(0, 0, 0, 0.45),
			langBadgeBg:     s.RGBA(0, 0, 0, 0.08),
		}
	}

	return sidebarVisualTokens{
		dark:            true,
		panelTint:       s.RGBA(22, 22, 26, 0.36),
		panelFallbackBg: s.RGBA(22, 22, 26, 0.88),
		panelEdgeBorder: s.RGBA(255, 255, 255, 0.16),
		pillTint:        s.RGBA(255, 255, 255, 0.08),
		pillBorder:      s.RGBA(255, 255, 255, 0.22),
		pillActiveBg:    s.RGBA(255, 255, 255, 0.24),
		pillHoverBg:     s.RGBA(255, 255, 255, 0.12),
		cardBg:          s.RGBA(255, 255, 255, 0.06),
		cardBorder:      s.RGBA(255, 255, 255, 0.12),
		hairline:        s.RGBA(255, 255, 255, 0.10),
		segBg:           s.RGBA(255, 255, 255, 0.10),
		segDivider:      s.RGBA(255, 255, 255, 0.18),
		segHoverBg:      s.RGBA(255, 255, 255, 0.14),
		accent:          s.RGB(10, 132, 255),
		accentText:      s.RGB(255, 255, 255),
		textPrimary:     s.RGBA(255, 255, 255, 0.96),
		textSecondary:   s.RGBA(255, 255, 255, 0.72),
		textMuted:       s.RGBA(255, 255, 255, 0.48),
		langBadgeBg:     s.RGBA(255, 255, 255, 0.12),
	}
}

// Controller manages BeePlayer's unified right-side (trailing) Liquid Glass sidebar.
type Controller struct {
	core    *player.Core
	cfg     *config.Store
	plugins *plugin.Manager
	actions beeui.AppActions

	// Reactive unified right sidebar visibility & active tab state.
	trailingGroup *ui.Signal[PanelGroup]
	quickTab      *ui.Signal[beeui.SidebarTab]
	playlistTab   *ui.Signal[beeui.SidebarTab]
	activePlugin  *ui.Signal[string]

	// Resizable widths persisted to preferences.
	leadingWidth  *ui.Signal[float32]
	trailingWidth *ui.Signal[float32]

	// Preference-mirrored reactive signals.
	useLiquidGlass *ui.Signal[bool]
	compactUI      *ui.Signal[bool]
	themePref      *ui.Signal[config.Theme]

	// Mirrored playback snapshot signal.
	snap *ui.Signal[player.Snapshot]

	// Attached plugin webviews.
	wvMu       sync.RWMutex
	webViews   map[string]ui.NativeWebView
	webViewRev *ui.Signal[int]

	// UI thread post callback when mounted in a view.
	postMu sync.RWMutex
	postFn func(func())

	cleanups []func()
	closeMu  sync.Mutex
	closed   bool
}

var _ beeui.SidebarHost = (*Controller)(nil)

// New creates a unified right-sidebar controller wired to core, cfg, plugins, and app actions.
func New(core *player.Core, cfg *config.Store, plugins *plugin.Manager, actions beeui.AppActions) *Controller {
	c := &Controller{
		core:           core,
		cfg:            cfg,
		plugins:        plugins,
		actions:        actions,
		trailingGroup:  ui.NewSignal(GroupNone),
		quickTab:       ui.NewSignal(beeui.SidebarVideo),
		playlistTab:    ui.NewSignal(beeui.SidebarPlaylist),
		activePlugin:   ui.NewSignal(""),
		leadingWidth:   ui.NewSignal(float32(360)),
		trailingWidth:  ui.NewSignal(float32(360)),
		useLiquidGlass: ui.NewSignal(true),
		compactUI:      ui.NewSignal(false),
		themePref:      ui.NewSignal(config.ThemeDark),
		snap:           ui.NewSignalFunc(player.Snapshot{}, nil),
		webViews:       make(map[string]ui.NativeWebView),
		webViewRev:     ui.NewSignal(0),
	}

	if cfg != nil {
		c.syncFromConfig()
		c.subscribeConfig()
	}
	if core != nil && core.Info != nil {
		c.snap.Set(core.Info.Snapshot())
		off := core.Info.OnChange(func() {
			next := core.Info.Snapshot()
			c.dispatch(func() { c.snap.Set(next) })
		})
		c.cleanups = append(c.cleanups, off)
	}
	return c
}

// Close releases preference and playback subscriptions.
func (c *Controller) Close() {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return
	}
	c.closed = true
	cleanups := c.cleanups
	c.cleanups = nil
	c.closeMu.Unlock()
	for _, fn := range cleanups {
		if fn != nil {
			fn()
		}
	}
}

func (c *Controller) dispatch(fn func()) {
	c.postMu.RLock()
	post := c.postFn
	c.postMu.RUnlock()
	if post != nil {
		post(fn)
		return
	}
	fn()
}

func (c *Controller) bindContextPost() {
	ctx := ui.Current()
	if ctx == nil {
		return
	}
	c.postMu.Lock()
	c.postFn = ctx.Post
	c.postMu.Unlock()
	ui.OnCleanup(func() {
		c.postMu.Lock()
		c.postFn = nil
		c.postMu.Unlock()
	})
}

func (c *Controller) syncFromConfig() {
	compact := c.cfg.Bool(config.KeyCompactUI)
	m := theme.ResolveMetrics(compact)
	c.compactUI.Set(compact)
	c.useLiquidGlass.Set(c.cfg.Bool(config.KeyUseLiquidGlassSidebar))
	c.themePref.Set(config.Theme(c.cfg.Int(config.KeyThemeMaterial)))
	c.leadingWidth.Set(clampWidth(float32(c.cfg.Int(config.KeyLeadingSidebarWidth)), m))
	c.trailingWidth.Set(clampWidth(float32(c.cfg.Int(config.KeyTrailingSidebarWidth)), m))
}

func (c *Controller) subscribeConfig() {
	sub := func(key config.Key, fn func()) {
		off := c.cfg.Subscribe(key, func(config.Key, any) {
			c.dispatch(fn)
		})
		c.cleanups = append(c.cleanups, off)
	}
	sub(config.KeyUseLiquidGlassSidebar, func() {
		c.useLiquidGlass.Set(c.cfg.Bool(config.KeyUseLiquidGlassSidebar))
	})
	sub(config.KeyCompactUI, func() {
		compact := c.cfg.Bool(config.KeyCompactUI)
		c.compactUI.Set(compact)
		m := theme.ResolveMetrics(compact)
		c.leadingWidth.Set(clampWidth(c.leadingWidth.Peek(), m))
		c.trailingWidth.Set(clampWidth(c.trailingWidth.Peek(), m))
	})
	sub(config.KeyThemeMaterial, func() {
		c.themePref.Set(config.Theme(c.cfg.Int(config.KeyThemeMaterial)))
	})
	sub(config.KeyLeadingSidebarWidth, func() {
		m := theme.ResolveMetrics(c.compactUI.Peek())
		c.leadingWidth.Set(clampWidth(float32(c.cfg.Int(config.KeyLeadingSidebarWidth)), m))
	})
	sub(config.KeyTrailingSidebarWidth, func() {
		m := theme.ResolveMetrics(c.compactUI.Peek())
		c.trailingWidth.Set(clampWidth(float32(c.cfg.Int(config.KeyTrailingSidebarWidth)), m))
	})
}

func clampWidth(w float32, m theme.Metrics) float32 {
	if w <= 0 {
		return m.SidebarDefaultW
	}
	if w < m.SidebarMinW {
		return m.SidebarMinW
	}
	if w > m.SidebarMaxW {
		return m.SidebarMaxW
	}
	return w
}

// SideForGroup returns SideTrailing for all panel groups in the unified right-sidebar layout.
func (c *Controller) SideForGroup(PanelGroup) Side {
	return SideTrailing
}

// Show displays the requested sidebar tab in the unified right sidebar.
func (c *Controller) Show(tab beeui.SidebarTab) {
	group := TabGroup(tab)
	if group == GroupNone {
		return
	}
	switch group {
	case GroupQuickSettings:
		c.quickTab.Set(tab)
	case GroupPlaylist:
		c.playlistTab.Set(tab)
	case GroupPlugins:
		if c.activePlugin.Peek() == "" && c.plugins != nil {
			if list := c.plugins.SidebarTabPlugins(); len(list) > 0 {
				c.activePlugin.Set(list[0].Manifest.Identifier)
			}
		}
	}
	c.trailingGroup.Set(group)
}

// Toggle hides the unified right sidebar if tab is currently showing, otherwise switches to tab.
func (c *Controller) Toggle(tab beeui.SidebarTab) {
	if c.IsShowing(tab) {
		c.trailingGroup.Set(GroupNone)
		return
	}
	c.Show(tab)
}

// HideAll closes the unified right sidebar.
func (c *Controller) HideAll() {
	c.trailingGroup.Set(GroupNone)
}

// HideSide closes the unified right sidebar.
func (c *Controller) HideSide(Side) {
	c.trailingGroup.Set(GroupNone)
}

// IsShowing reports whether tab is currently displayed in the unified right sidebar.
func (c *Controller) IsShowing(tab beeui.SidebarTab) bool {
	group := TabGroup(tab)
	if group == GroupNone || c.trailingGroup.Peek() != group {
		return false
	}
	switch group {
	case GroupQuickSettings:
		return c.quickTab.Peek() == tab
	case GroupPlaylist:
		return c.playlistTab.Peek() == tab
	case GroupPlugins:
		return true
	default:
		return false
	}
}

// IsAnyShowing reports whether the unified right sidebar is open.
func (c *Controller) IsAnyShowing() bool {
	return c.trailingGroup.Peek() != GroupNone
}

// LeadingWidth returns the current Leading sidebar width in DIPs.
func (c *Controller) LeadingWidth() float32 { return c.leadingWidth.Peek() }

// TrailingWidth returns the current Trailing sidebar width in DIPs.
func (c *Controller) TrailingWidth() float32 { return c.trailingWidth.Peek() }

// SetLeadingWidth updates and persists the Leading sidebar width.
func (c *Controller) SetLeadingWidth(w float32) {
	m := theme.ResolveMetrics(c.compactUI.Peek())
	clamped := clampWidth(w, m)
	c.leadingWidth.Set(clamped)
	if c.cfg != nil {
		_ = c.cfg.Set(config.KeyLeadingSidebarWidth, int(clamped))
	}
}

// SetTrailingWidth updates and persists the Trailing sidebar width.
func (c *Controller) SetTrailingWidth(w float32) {
	m := theme.ResolveMetrics(c.compactUI.Peek())
	clamped := clampWidth(w, m)
	c.trailingWidth.Set(clamped)
	if c.cfg != nil {
		_ = c.cfg.Set(config.KeyTrailingSidebarWidth, int(clamped))
	}
}

// UseLiquidGlass reports whether Liquid Glass is enabled for sidebars.
func (c *Controller) UseLiquidGlass() bool { return c.useLiquidGlass.Peek() }

// AttachWebView binds a *mygo.WebView for a plugin sidebar tab.
func (c *Controller) AttachWebView(pluginID string, wv *mygo.WebView) {
	if wv == nil {
		c.AttachNativeWebView(pluginID, nil)
		return
	}
	c.AttachNativeWebView(pluginID, wv)
}

// AttachNativeWebView binds any ui.NativeWebView (including *mygo.WebView or *ui.TestWebView) for pluginID.
func (c *Controller) AttachNativeWebView(pluginID string, wv ui.NativeWebView) {
	if pluginID == "" {
		return
	}
	c.wvMu.Lock()
	if wv == nil {
		delete(c.webViews, pluginID)
	} else {
		c.webViews[pluginID] = wv
	}
	c.wvMu.Unlock()
	c.dispatch(func() {
		c.webViewRev.Update(func(v int) int { return v + 1 })
	})
}

func (c *Controller) getWebView(pluginID string) ui.NativeWebView {
	c.wvMu.RLock()
	defer c.wvMu.RUnlock()
	return c.webViews[pluginID]
}

// RenderLeading is a no-op because all sidebar panels are unified on the right (trailing) edge.
func (c *Controller) RenderLeading() {}

// RenderTrailing renders the unified right-side Liquid Glass sidebar into the current MyGo view.
func (c *Controller) RenderTrailing() {
	c.bindContextPost()
	c.renderTrailingPanel()
}

func (c *Controller) tokensTracked() sidebarVisualTokens {
	systemDark := true
	if ctx := ui.Current(); ctx != nil {
		systemDark = ctx.Theme().Dark
	}
	return resolveSidebarTokens(c.themePref.Get(), systemDark)
}

func (c *Controller) metricsTracked() theme.Metrics {
	return theme.ResolveMetrics(c.compactUI.Get())
}

func (c *Controller) currentActiveTabTracked() beeui.SidebarTab {
	switch c.trailingGroup.Get() {
	case GroupQuickSettings:
		return c.quickTab.Get()
	case GroupPlaylist:
		return c.playlistTab.Get()
	case GroupPlugins:
		return beeui.SidebarPlugins
	default:
		return beeui.SidebarVideo
	}
}

func (c *Controller) renderTrailingPanel() {
	ui.Show(func() bool {
		return c.trailingGroup.Get() != GroupNone
	}, func() {
		panelStyle := s.Dynamic(func() s.Attr {
			tk := c.tokensTracked()
			w := c.trailingWidth.Get()
			attrs := []s.Attr{
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(0),
				s.Width(w),
				s.BorderColor(tk.panelEdgeBorder),
				s.BorderWidth(0, 0, 0, 1),
				s.TextColor(tk.textPrimary),
				s.Overflow(s.Clip),
			}
			if !c.useLiquidGlass.Get() {
				attrs = append(attrs, s.Background(tk.panelFallbackBg))
			}
			return s.Of(attrs...)
		})

		ui.Row().
			Style(panelStyle).
			MaterialFunc(func() ui.Material {
				tk := c.tokensTracked()
				if c.useLiquidGlass.Get() {
					return glass.Glass{
						Style:   glass.Regular,
						Tint:    tk.panelTint,
						Clarity: 0.2,
					}
				}
				return glass.Blur{Radius: 18}
			}).
			Label("Trailing Sidebar").
			Children(func() {
				c.renderResizeHandle()

				ui.Column().
					Style(s.Grow(1), s.Height(s.Fill), s.Align(s.Stretch)).
					Children(func() {
						c.renderTopHeaderBar()
						ui.Dynamic(func() {
							switch c.trailingGroup.Get() {
							case GroupQuickSettings:
								c.renderQuickSettingsBody()
							case GroupPlaylist:
								c.renderPlaylistBody()
							case GroupPlugins:
								c.renderPluginsPane()
							}
						})
					})
			})
	})
}

func (c *Controller) renderResizeHandle() {
	var dragging bool
	var startWindowX float32
	var startWidth float32

	ui.Box().
		Label("Resize Trailing Sidebar").
		Style(
			s.Width(4),
			s.Height(s.Fill),
			s.Cursor(s.CursorResizeEW),
			s.Hover(s.Background(s.RGB(10, 132, 255).Alpha(0.35))),
		).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				dragging = true
				startWindowX = ev.Window.X
				startWidth = c.trailingWidth.Peek()
			case ui.PointerMove:
				if !dragging {
					return
				}
				delta := ev.Window.X - startWindowX
				next := startWidth - delta
				m := theme.ResolveMetrics(c.compactUI.Peek())
				c.trailingWidth.Set(clampWidth(next, m))
			case ui.PointerRelease, ui.PointerCancel:
				if !dragging {
					return
				}
				dragging = false
				c.SetTrailingWidth(c.trailingWidth.Peek())
			}
		})
}

type headerTabItem struct {
	tab          beeui.SidebarTab
	label        string
	icon         string
	dividerBefore bool
}

// renderTopHeaderBar renders IINA 1.5+'s signature Liquid Glass top header for the unified right sidebar:
// Circular 32x32 collapse button (>) on left + single unified Liquid Glass pill segmented switcher on right
// spanning Quick Settings (Layout, Video, Audio, Subtitles), Media (Playlist, Chapters), and Plugins.
// ONLY the active tab displays its icon + text inside an inner highlighted capsule; inactive tabs show icons only.
func (c *Controller) renderTopHeaderBar() {
	ui.Row().
		Style(s.Dynamic(func() s.Attr {
			padTop := float32(10)
			if c.compactUI.Get() {
				padTop = 8
			}
			return s.Of(
				s.Width(s.Fill),
				s.Padding(padTop, 12, 8, 10),
				s.Align(s.Center),
				s.Gap(8),
			)
		})).
		Children(func() {
			// Left: Circular 32x32 Liquid Glass collapse button (>)
			ui.ButtonBase().
				Label("Close Sidebar").
				Tooltip("Close Sidebar").
				MaterialFunc(func() ui.Material {
					tk := c.tokensTracked()
					if c.useLiquidGlass.Get() {
						return glass.Glass{
							Style:       glass.Regular,
							Tint:        tk.pillTint,
							Interactive: true,
						}
					}
					return glass.Blur{Radius: 12}
				}).
				Style(s.Dynamic(func() s.Attr {
					tk := c.tokensTracked()
					attrs := []s.Attr{
						s.Width(32),
						s.Height(32),
						s.Radius(16),
						s.NoShrink(true),
						s.BorderWidth(1),
						s.BorderColor(tk.pillBorder),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.TextColor(tk.textPrimary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.pillHoverBg)),
					}
					if !c.useLiquidGlass.Get() {
						attrs = append(attrs, s.Background(tk.cardBg))
					}
					return s.Of(attrs...)
				})).
				OnClick(func() { c.HideAll() }).
				Children(func() {
					ui.Icon(sbIcon("chevron-right")).Style(s.Width(14), s.Height(14))
				})

			ui.Box().Style(s.Grow(1))

			// Right: Unified Liquid Glass segmented pill switcher across all right-sidebar tabs
			ui.Dynamic(func() {
				_ = c.webViewRev.Get()
				tabs := []headerTabItem{
					{tab: beeui.SidebarLayout, label: "Layout", icon: "paintbrush"},
					{tab: beeui.SidebarVideo, label: "Video", icon: "video-frame"},
					{tab: beeui.SidebarAudio, label: "Audio", icon: "waveform"},
					{tab: beeui.SidebarSubtitles, label: "Subtitles", icon: "captions-bubble"},
					{tab: beeui.SidebarPlaylist, label: "Playlist", icon: "playlist", dividerBefore: true},
					{tab: beeui.SidebarChapters, label: "Chapters", icon: "chapters"},
				}
				if len(c.sidebarPluginsSorted()) > 0 || c.trailingGroup.Get() == GroupPlugins {
					tabs = append(tabs, headerTabItem{
						tab:           beeui.SidebarPlugins,
						label:         "Plugins",
						icon:          "plugins",
						dividerBefore: true,
					})
				}
				c.renderUnifiedGlassTabPill(tabs)
			})
		})
}

func (c *Controller) renderUnifiedGlassTabPill(items []headerTabItem) {
	ui.Row().
		MaterialFunc(func() ui.Material {
			tk := c.tokensTracked()
			if c.useLiquidGlass.Get() {
				return glass.Glass{
					Style:       glass.Regular,
					Tint:        tk.pillTint,
					Interactive: true,
				}
			}
			return glass.Blur{Radius: 14}
		}).
		Style(s.Dynamic(func() s.Attr {
			tk := c.tokensTracked()
			attrs := []s.Attr{
				s.Radius(18),
				s.Padding(3, 3),
				s.Gap(2),
				s.Align(s.Center),
				s.BorderWidth(1),
				s.BorderColor(tk.pillBorder),
			}
			if !c.useLiquidGlass.Get() {
				attrs = append(attrs, s.Background(tk.cardBg))
			}
			return s.Of(attrs...)
		})).
		Children(func() {
			for _, item := range items {
				t := item
				if t.dividerBefore {
					ui.Box().Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Width(1),
							s.Height(14),
							s.Margin(0, 2),
							s.Background(c.tokensTracked().segDivider),
						)
					}))
				}
				ui.ButtonBase().
					Label(t.label).
					Tooltip(t.label).
					Style(s.Dynamic(func() s.Attr {
						tk := c.tokensTracked()
						active := c.currentActiveTabTracked() == t.tab
						if active {
							return s.Of(
								s.Height(28),
								s.Padding(0, 9),
								s.Radius(14),
								s.Background(tk.pillActiveBg),
								s.TextColor(tk.textPrimary),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Gap(5),
								s.Cursor(s.CursorPointer),
							)
						}
						return s.Of(
							s.Height(28),
							s.Padding(0, 7),
							s.Radius(14),
							s.TextColor(tk.textPrimary),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.pillHoverBg)),
						)
					})).
					OnClick(func() { c.Show(t.tab) }).
					Children(func() {
						ui.Icon(sbIcon(t.icon)).Style(s.Width(15), s.Height(15))
						ui.Show(func() bool { return c.currentActiveTabTracked() == t.tab }, func() {
							ui.Text(t.label).Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
							)
						})
					})
			}
		})
}

func (c *Controller) renderQuickSettingsBody() {
	ui.ScrollView().
		Style(s.Grow(1), s.Width(s.Fill)).
		Children(func() {
			ui.Column().
				Style(s.Dynamic(func() s.Attr {
					pad := float32(12)
					gap := float32(12)
					if c.compactUI.Get() {
						pad = 10
						gap = 8
					}
					return s.Of(
						s.Width(s.Fill),
						s.Padding(4, pad, 16, pad),
						s.Gap(gap),
						s.Align(s.Stretch),
					)
				})).
				Children(func() {
					ui.Dynamic(func() {
						switch c.quickTab.Get() {
						case beeui.SidebarVideo:
							c.renderVideoPane()
						case beeui.SidebarAudio:
							c.renderAudioPane()
						case beeui.SidebarSubtitles:
							c.renderSubtitlesPane()
						case beeui.SidebarLayout:
							c.renderLayoutPane()
						}
					})
				})
		})
}

// sectionCard draws an IINA 1.5+ translucent grouped card inside sidebar panes.
func (c *Controller) sectionCard(title string, iconName string, body func()) {
	ui.Column().
		Style(s.Dynamic(func() s.Attr {
			tk := c.tokensTracked()
			pad := float32(12)
			gap := float32(10)
			if c.compactUI.Get() {
				pad = 9
				gap = 7
			}
			return s.Of(
				s.Padding(pad),
				s.Gap(gap),
				s.Radius(10),
				s.Background(tk.cardBg),
				s.BorderWidth(1),
				s.BorderColor(tk.cardBorder),
				s.Align(s.Stretch),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			if title != "" {
				c.sectionHeader(title, iconName)
			}
			body()
		})
}

func (c *Controller) sectionHeader(title, iconName string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
		if iconName != "" {
			ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textSecondary)
			}))
		}
		ui.Text(title).Style(
			s.FontSize(13),
			s.FontWeight(s.Bold),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}),
		)
	})
}

func (c *Controller) cardHairline() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Dynamic(func() s.Attr {
		return s.Background(c.tokensTracked().hairline)
	}))
}

// formatTrackRow formats a track identically to real IINA's SidebarTrackSelector:
// e.g. "No Title (h264, 1280×720, 30fps, Default)".
func formatTrackRow(t model.Track) string {
	name := strings.TrimSpace(t.Title)
	if name == "" {
		name = "No Title"
	}
	details := make([]string, 0, 5)
	if t.Codec != "" {
		details = append(details, t.Codec)
	}
	if t.DemuxW > 0 && t.DemuxH > 0 {
		details = append(details, fmt.Sprintf("%d×%d", t.DemuxW, t.DemuxH))
	}
	if t.DemuxFPS > 0 {
		if t.DemuxFPS == float64(int(t.DemuxFPS)) {
			details = append(details, fmt.Sprintf("%.0ffps", t.DemuxFPS))
		} else {
			details = append(details, fmt.Sprintf("%.2ffps", t.DemuxFPS))
		}
	}
	if t.DemuxChannels != "" {
		details = append(details, t.DemuxChannels)
	}
	if t.DemuxSampleRate > 0 {
		details = append(details, fmt.Sprintf("%.1fkHz", float64(t.DemuxSampleRate)/1000))
	}
	if t.Default {
		details = append(details, "Default")
	}
	if t.Forced {
		details = append(details, "Forced")
	}
	if t.External {
		details = append(details, "External")
	}
	if len(details) > 0 {
		return fmt.Sprintf("%s (%s)", name, strings.Join(details, ", "))
	}
	return name
}

// trackSelectorCard renders IINA 1.5+'s signature track list card (seen at top of /tmp/iina_sidebar.png):
// Clean rows separated by 1px horizontal hairlines with a 3px x 14px rounded macOS blue
// vertical indicator bar (#0A84FF) on the left of the selected track.
func (c *Controller) trackSelectorCard(
	label string,
	tracksFn func() []model.Track,
	selectedIDFn func() int,
	onSelect func(trackID int),
	minRows int,
) {
	ui.Column().
		Label(label).
		Style(s.Dynamic(func() s.Attr {
			tk := c.tokensTracked()
			return s.Of(
				s.Width(s.Fill),
				s.Radius(10),
				s.Background(tk.cardBg),
				s.BorderWidth(1),
				s.BorderColor(tk.cardBorder),
				s.Align(s.Stretch),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			ui.Dynamic(func() {
				tracks := tracksFn()
				selectedID := selectedIDFn()
				tk := c.tokensTracked()

				renderRow := func(id int, title string, lang string, isNone bool, isFirst bool) {
					if !isFirst {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.hairline))
					}
					chosen := (isNone && selectedID <= 0) || (!isNone && selectedID == id)
					textColor := tk.textPrimary
					if isNone {
						textColor = tk.textSecondary
					}
					ui.ButtonBase().
						Label(title).
						Style(s.Of(
							s.Width(s.Fill),
							s.Height(28),
							s.Padding(0, 10, 0, 8),
							s.Gap(8),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.pillHoverBg)),
						)).
						OnClick(func() {
							if onSelect != nil {
								onSelect(id)
							}
						}).
						Children(func() {
							// 3px x 14px rounded macOS blue vertical indicator bar
							indicatorBg := s.Color{}
							if chosen {
								indicatorBg = tk.accent
							}
							ui.Box().Style(
								s.Width(3),
								s.Height(14),
								s.Radius(1.5),
								s.NoShrink(true),
								s.Background(indicatorBg),
							)

							ui.Text(title).Style(
								s.Grow(1),
								s.FontSize(12.5),
								s.SingleLine(true),
								s.TextColor(textColor),
							)

							if lang != "" {
								ui.Box().Style(
									s.Padding(1, 5),
									s.Radius(4),
									s.Background(tk.langBadgeBg),
									s.NoShrink(true),
								).Children(func() {
									ui.Text(lang).Style(
										s.FontSize(10.5),
										s.FontWeight(s.Medium),
										s.TextColor(tk.textSecondary),
									)
								})
							}
						})
				}

				renderRow(0, "<None>", "", true, true)
				for _, tr := range tracks {
					t := tr
					renderRow(t.ID, formatTrackRow(t), t.Lang, false, false)
				}

				// Pad empty hairline rows to match IINA's minimum 4-row table aesthetic.
				totalRows := len(tracks) + 1
				for i := totalRows; i < minRows; i++ {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(tk.hairline))
					ui.Box().Style(s.Width(s.Fill), s.Height(26))
				}
			})
		})
}

// connectedSegmented renders IINA 1.5+'s connected translucent pill segmented bar
// (exact match to Aspect Ratio / Crop / Rotation in /tmp/iina_sidebar.png):
// Single translucent pill bar with 1px subtle vertical dividers and vibrant macOS blue (#0A84FF) fill on selected.
func (c *Controller) connectedSegmented(
	groupLabel string,
	labels []string,
	activeIdxFn func() int,
	onSelect func(idx int),
	showChevron bool,
) {
	ui.Row().
		Label(groupLabel).
		Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).
		Children(func() {
			ui.Row().
				Style(s.Dynamic(func() s.Attr {
					tk := c.tokensTracked()
					return s.Of(
						s.Grow(1),
						s.Height(26),
						s.Radius(7),
						s.Background(tk.segBg),
						s.Align(s.Stretch),
						s.Overflow(s.Clip),
					)
				})).
				Children(func() {
					for i, raw := range labels {
						idx := i
						lbl := raw
						if idx > 0 {
							ui.Box().Style(s.Dynamic(func() s.Attr {
								tk := c.tokensTracked()
								active := activeIdxFn()
								if active == idx || active == idx-1 {
									return s.Of(s.Width(1), s.Height(14), s.AlignSelf(s.Center))
								}
								return s.Of(
									s.Width(1),
									s.Height(14),
									s.AlignSelf(s.Center),
									s.Background(tk.segDivider),
								)
							}))
						}
						ui.ButtonBase().
							Label(lbl).
							Style(s.Dynamic(func() s.Attr {
								tk := c.tokensTracked()
								selected := activeIdxFn() == idx
								if selected {
									return s.Of(
										s.Grow(1),
										s.Padding(0, 6),
										s.Radius(6),
										s.Background(tk.accent),
										s.TextColor(tk.accentText),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
									)
								}
								return s.Of(
									s.Grow(1),
									s.Padding(0, 6),
									s.TextColor(tk.textPrimary),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.segHoverBg)),
								)
							})).
							OnClick(func() {
								if onSelect != nil {
									onSelect(idx)
								}
							}).
							Children(func() {
								ui.Text(lbl).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.NoWrap(true),
								)
							})
					}
				})

			if showChevron {
				ui.Icon(sbIcon("chevron-right")).Style(
					s.Width(12),
					s.Height(12),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.TextColor(c.tokensTracked().textSecondary)
					}),
				)
			}
		})
}

func (c *Controller) pillActionButton(label string, onClick func()) ui.Element {
	return ui.ButtonBase().
		Label(label).
		Style(s.Dynamic(func() s.Attr {
			tk := c.tokensTracked()
			return s.Of(
				s.Grow(1),
				s.Height(28),
				s.Padding(0, 10),
				s.Radius(7),
				s.Background(tk.segBg),
				s.BorderWidth(1),
				s.BorderColor(tk.cardBorder),
				s.TextColor(tk.textPrimary),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(tk.segHoverBg)),
			)
		})).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
		})
}

func (c *Controller) switchRow(label, iconName string, sig *ui.Signal[bool], onChange func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(2, 0)).Children(func() {
		if iconName != "" {
			ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textSecondary)
			}))
		}
		ui.Text(label).Style(
			s.Grow(1),
			s.FontSize(12.5),
			s.Dynamic(func() s.Attr { return s.TextColor(c.tokensTracked().textPrimary) }),
		)
		ui.Switch(sig, "").Label(label).OnChange(onChange)
	})
}
