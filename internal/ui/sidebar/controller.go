package sidebar

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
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

// Controller manages BeePlayer's Leading and Trailing sidebars (1:1 IINA SidebarController).
type Controller struct {
	core    *player.Core
	cfg     *config.Store
	plugins *plugin.Manager
	actions beeui.AppActions

	// Reactive sidebar visibility & active tab state.
	leadingGroup  *ui.Signal[PanelGroup]
	trailingGroup *ui.Signal[PanelGroup]
	quickTab      *ui.Signal[beeui.SidebarTab]
	playlistTab   *ui.Signal[beeui.SidebarTab]
	activePlugin  *ui.Signal[string]

	// Resizable widths persisted to preferences.
	leadingWidth  *ui.Signal[float32]
	trailingWidth *ui.Signal[float32]

	// Preference-mirrored reactive signals.
	useLiquidGlass    *ui.Signal[bool]
	compactUI         *ui.Signal[bool]
	themePref         *ui.Signal[config.Theme]
	settingsAtLeading *ui.Signal[bool]
	playlistAtLeading *ui.Signal[bool]
	pluginsAtLeading  *ui.Signal[bool]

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

// New creates a dual-sidebar controller wired to core, cfg, plugins, and app actions.
func New(core *player.Core, cfg *config.Store, plugins *plugin.Manager, actions beeui.AppActions) *Controller {
	c := &Controller{
		core:              core,
		cfg:               cfg,
		plugins:           plugins,
		actions:           actions,
		leadingGroup:      ui.NewSignal(GroupNone),
		trailingGroup:     ui.NewSignal(GroupNone),
		quickTab:          ui.NewSignal(beeui.SidebarVideo),
		playlistTab:       ui.NewSignal(beeui.SidebarPlaylist),
		activePlugin:      ui.NewSignal(""),
		leadingWidth:      ui.NewSignal(float32(360)),
		trailingWidth:     ui.NewSignal(float32(360)),
		useLiquidGlass:    ui.NewSignal(true),
		compactUI:         ui.NewSignal(false),
		themePref:         ui.NewSignal(config.ThemeDark),
		settingsAtLeading: ui.NewSignal(false),
		playlistAtLeading: ui.NewSignal(true),
		pluginsAtLeading:  ui.NewSignal(true),
		snap:              ui.NewSignalFunc(player.Snapshot{}, nil),
		webViews:          make(map[string]ui.NativeWebView),
		webViewRev:        ui.NewSignal(0),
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
	c.settingsAtLeading.Set(c.cfg.Bool(config.KeySidebarSettingsDisplayAtLeading))
	c.playlistAtLeading.Set(c.cfg.Bool(config.KeySidebarPlaylistDisplayAtLeading))
	c.pluginsAtLeading.Set(c.cfg.Bool(config.KeySidebarPluginsDisplayAtLeading))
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
	sub(config.KeySidebarSettingsDisplayAtLeading, func() {
		v := c.cfg.Bool(config.KeySidebarSettingsDisplayAtLeading)
		c.settingsAtLeading.Set(v)
		c.relocateGroupIfVisible(GroupQuickSettings, sideFromLeading(v))
	})
	sub(config.KeySidebarPlaylistDisplayAtLeading, func() {
		v := c.cfg.Bool(config.KeySidebarPlaylistDisplayAtLeading)
		c.playlistAtLeading.Set(v)
		c.relocateGroupIfVisible(GroupPlaylist, sideFromLeading(v))
	})
	sub(config.KeySidebarPluginsDisplayAtLeading, func() {
		v := c.cfg.Bool(config.KeySidebarPluginsDisplayAtLeading)
		c.pluginsAtLeading.Set(v)
		c.relocateGroupIfVisible(GroupPlugins, sideFromLeading(v))
	})
}

func sideFromLeading(leading bool) Side {
	if leading {
		return SideLeading
	}
	return SideTrailing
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

func (c *Controller) relocateGroupIfVisible(group PanelGroup, target Side) {
	if target == SideLeading && c.trailingGroup.Peek() == group {
		c.trailingGroup.Set(GroupNone)
		c.leadingGroup.Set(group)
	} else if target == SideTrailing && c.leadingGroup.Peek() == group {
		c.leadingGroup.Set(GroupNone)
		c.trailingGroup.Set(group)
	}
}

// SideForGroup returns which sidebar edge hosts the given PanelGroup according to preferences.
func (c *Controller) SideForGroup(g PanelGroup) Side {
	switch g {
	case GroupQuickSettings:
		return sideFromLeading(c.settingsAtLeading.Peek())
	case GroupPlaylist:
		return sideFromLeading(c.playlistAtLeading.Peek())
	case GroupPlugins:
		return sideFromLeading(c.pluginsAtLeading.Peek())
	default:
		return SideTrailing
	}
}

// Show displays the requested sidebar tab on its configured edge.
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
	if c.SideForGroup(group) == SideLeading {
		if c.trailingGroup.Peek() == group {
			c.trailingGroup.Set(GroupNone)
		}
		c.leadingGroup.Set(group)
	} else {
		if c.leadingGroup.Peek() == group {
			c.leadingGroup.Set(GroupNone)
		}
		c.trailingGroup.Set(group)
	}
}

// Toggle hides tab if currently visible, otherwise opens it.
func (c *Controller) Toggle(tab beeui.SidebarTab) {
	if c.IsShowing(tab) {
		group := TabGroup(tab)
		if c.leadingGroup.Peek() == group {
			c.leadingGroup.Set(GroupNone)
		}
		if c.trailingGroup.Peek() == group {
			c.trailingGroup.Set(GroupNone)
		}
		return
	}
	c.Show(tab)
}

// HideAll closes both Leading and Trailing sidebars.
func (c *Controller) HideAll() {
	c.leadingGroup.Set(GroupNone)
	c.trailingGroup.Set(GroupNone)
}

// HideSide closes one specific edge.
func (c *Controller) HideSide(side Side) {
	if side == SideLeading {
		c.leadingGroup.Set(GroupNone)
	} else {
		c.trailingGroup.Set(GroupNone)
	}
}

// IsShowing reports whether tab is currently displayed in either sidebar.
func (c *Controller) IsShowing(tab beeui.SidebarTab) bool {
	group := TabGroup(tab)
	if group == GroupNone {
		return false
	}
	visible := c.leadingGroup.Peek() == group || c.trailingGroup.Peek() == group
	if !visible {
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

// IsAnyShowing reports whether either Leading or Trailing sidebar is open.
func (c *Controller) IsAnyShowing() bool {
	return c.leadingGroup.Peek() != GroupNone || c.trailingGroup.Peek() != GroupNone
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

// RenderLeading renders the left-side sidebar container into the current MyGo view.
func (c *Controller) RenderLeading() {
	c.bindContextPost()
	c.renderSidePanel(SideLeading)
}

// RenderTrailing renders the right-side sidebar container into the current MyGo view.
func (c *Controller) RenderTrailing() {
	c.bindContextPost()
	c.renderSidePanel(SideTrailing)
}

func (c *Controller) paletteTracked() theme.Palette {
	systemDark := true
	if ctx := ui.Current(); ctx != nil {
		systemDark = ctx.Theme().Dark
	}
	return theme.ResolvePalette(c.themePref.Get(), systemDark)
}

func (c *Controller) metricsTracked() theme.Metrics {
	return theme.ResolveMetrics(c.compactUI.Get())
}

func (c *Controller) renderSidePanel(side Side) {
	groupSig := c.trailingGroup
	widthSig := c.trailingWidth
	if side == SideLeading {
		groupSig = c.leadingGroup
		widthSig = c.leadingWidth
	}

	ui.Show(func() bool {
		return groupSig.Get() != GroupNone
	}, func() {
		var panelStyle = s.Dynamic(func() s.Attr {
			p := c.paletteTracked()
			w := widthSig.Get()
			borderAttr := s.BorderWidth(0, 0, 0, 1)
			if side == SideLeading {
				borderAttr = s.BorderWidth(0, 1, 0, 0)
			}
			return s.Of(
				s.Width(w),
				s.Height(s.Fill),
				s.BorderColor(p.BorderSubtle),
				borderAttr,
				s.TextColor(p.TextPrimary),
				s.Overflow(s.Clip),
			)
		})

		ui.Row().
			Style(panelStyle).
			MaterialFunc(func() ui.Material {
				p := c.paletteTracked()
				return theme.SurfaceMaterial(c.useLiquidGlass.Get(), false, p.GlassTint)
			}).
			Label(sideLabel(side)).
			Children(func() {
				if side == SideTrailing {
					c.renderResizeHandle(side)
				}

				ui.Column().
					Style(s.Grow(1), s.Height(s.Fill), s.Align(s.Stretch)).
					Children(func() {
						c.renderPanelHeader(side, groupSig)
						ui.Dynamic(func() {
							switch groupSig.Get() {
							case GroupQuickSettings:
								c.renderQuickSettingsGroup()
							case GroupPlaylist:
								c.renderPlaylistGroup()
							case GroupPlugins:
								c.renderPluginsPane()
							}
						})
					})

				if side == SideLeading {
					c.renderResizeHandle(side)
				}
			})
	})
}

func sideLabel(side Side) string {
	if side == SideLeading {
		return "Leading Sidebar"
	}
	return "Trailing Sidebar"
}

func (c *Controller) renderResizeHandle(side Side) {
	var dragging bool
	var startWindowX float32
	var startWidth float32

	ui.Box().
		Label(fmt.Sprintf("Resize %s", sideLabel(side))).
		Style(
			s.Width(5),
			s.Height(s.Fill),
			s.Cursor(s.CursorResizeEW),
			s.Hover(s.Background(s.Palette.Accent.Alpha(0.35))),
		).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				dragging = true
				startWindowX = ev.Window.X
				if side == SideLeading {
					startWidth = c.leadingWidth.Peek()
				} else {
					startWidth = c.trailingWidth.Peek()
				}
			case ui.PointerMove:
				if !dragging {
					return
				}
				delta := ev.Window.X - startWindowX
				next := startWidth + delta
				if side == SideTrailing {
					next = startWidth - delta
				}
				m := theme.ResolveMetrics(c.compactUI.Peek())
				clamped := clampWidth(next, m)
				if side == SideLeading {
					c.leadingWidth.Set(clamped)
				} else {
					c.trailingWidth.Set(clamped)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !dragging {
					return
				}
				dragging = false
				if side == SideLeading {
					c.SetLeadingWidth(c.leadingWidth.Peek())
				} else {
					c.SetTrailingWidth(c.trailingWidth.Peek())
				}
			}
		})
}

func (c *Controller) renderPanelHeader(side Side, groupSig *ui.Signal[PanelGroup]) {
	ui.Row().
		Style(s.Dynamic(func() s.Attr {
			p := c.paletteTracked()
			m := c.metricsTracked()
			return s.Of(
				s.Padding(m.PadSM, m.PadMD),
				s.Align(s.Center),
				s.Gap(m.PadSM),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(p.BorderSubtle),
			)
		})).
		Children(func() {
			ui.Text(func() string {
				switch groupSig.Get() {
				case GroupQuickSettings:
					return "Quick Settings"
				case GroupPlaylist:
					return "Playlist & Chapters"
				case GroupPlugins:
					return "Plugins"
				default:
					return ""
				}
			}).Style(s.Grow(1), s.FontWeight(s.Semibold), s.FontSize(13), s.SingleLine(true))

			ui.ButtonBase().
				Label("Close Sidebar").
				Tooltip("Close Sidebar").
				Style(
					s.Padding(4),
					s.Radius(6),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
				).
				OnClick(func() { c.HideSide(side) }).
				Children(func() {
					ui.Icon(theme.Icon("close")).Style(s.Width(14), s.Height(14))
				})
		})
}

func (c *Controller) renderQuickSettingsGroup() {
	tabs := []struct {
		tab   beeui.SidebarTab
		label string
		icon  string
	}{
		{beeui.SidebarVideo, "Video", "video"},
		{beeui.SidebarAudio, "Audio", "audio"},
		{beeui.SidebarSubtitles, "Subtitles", "subtitles"},
		{beeui.SidebarLayout, "Layout", "layout"},
	}

	ui.Row().
		Style(s.Dynamic(func() s.Attr {
			p := c.paletteTracked()
			m := c.metricsTracked()
			return s.Of(
				s.Padding(m.PadSM, m.PadMD),
				s.Gap(4),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(p.BorderSubtle),
			)
		})).
		Children(func() {
			for _, item := range tabs {
				t := item
				ui.ButtonBase().
					Label(t.label).
					Style(s.Dynamic(func() s.Attr {
						p := c.paletteTracked()
						active := c.quickTab.Get() == t.tab
						bg := p.ControlBg
						fg := p.TextSecondary
						if active {
							bg = p.Accent
							fg = p.AccentText
						}
						return s.Of(
							s.Grow(1),
							s.Padding(6, 4),
							s.Radius(7),
							s.Background(bg),
							s.TextColor(fg),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(4),
						)
					})).
					OnClick(func() { c.quickTab.Set(t.tab) }).
					Children(func() {
						ui.Icon(theme.Icon(t.icon)).Style(s.Width(13), s.Height(13))
						ui.Text(t.label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
					})
			}
		})

	ui.ScrollView().
		Style(s.Grow(1), s.Width(s.Fill)).
		Children(func() {
			ui.Column().
				Style(s.Dynamic(func() s.Attr {
					m := c.metricsTracked()
					return s.Of(
						s.Width(s.Fill),
						s.Padding(m.PadMD),
						s.Gap(m.PadMD),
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

// sectionCard draws an IINA-style grouped card inside sidebar panes.
func (c *Controller) sectionCard(title string, iconName string, body func()) {
	ui.Column().
		Style(s.Dynamic(func() s.Attr {
			p := c.paletteTracked()
			m := c.metricsTracked()
			return s.Of(
				s.Padding(m.PadMD),
				s.Gap(m.PadSM),
				s.Radius(10),
				s.Background(p.ControlBg),
				s.BorderWidth(1),
				s.BorderColor(p.BorderSubtle),
				s.Align(s.Stretch),
			)
		})).
		Children(func() {
			if title != "" {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					if iconName != "" {
						ui.Icon(theme.Icon(iconName)).Style(s.Width(14), s.Height(14))
					}
					ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Semibold))
				})
			}
			body()
		})
}

func (c *Controller) presetButton(label string, isActive func() bool, onClick func()) {
	ui.ButtonBase().
		Label(label).
		Style(s.Dynamic(func() s.Attr {
			p := c.paletteTracked()
			bg := p.ControlBg
			fg := p.TextPrimary
			if isActive != nil && isActive() {
				bg = p.Accent
				fg = p.AccentText
			}
			return s.Of(
				s.Padding(5, 8),
				s.Radius(6),
				s.Background(bg),
				s.TextColor(fg),
				s.FontSize(11.5),
				s.Hover(s.Background(p.ControlHoverBg)),
			)
		})).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.NoWrap(true))
		})
}
