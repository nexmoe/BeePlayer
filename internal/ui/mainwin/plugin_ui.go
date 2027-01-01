package mainwin

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// Built-in anchor IDs for MainWindow slots complementing internal/pluginui constants.
const (
	anchorMainTitlebarScreenshot = "builtin:main.titlebar.screenshot"
	anchorMainTitlebarPIP        = "builtin:main.titlebar.pip"
	anchorMainOSCPlay            = "builtin:main.osc.play"
	anchorMainOSCChapter         = "builtin:main.osc.chapter"
	anchorMainOSCSpeed           = "builtin:main.osc.speed"
	anchorMainOSCPlaylist        = "builtin:main.osc.playlist"
)

// SetPluginUI attaches optional PluginUI subsystems to MainWindow.
// Any or all arguments may be nil. Calling SetPluginUI replaces prior subscriptions safely.
func (w *MainWindow) SetPluginUI(
	reg *pluginui.SlotRegistry,
	sdui *pluginui.SDUISurfaceStore,
	stage *pluginui.StageState,
	themes *pluginui.ThemeManager,
	onAction func(pluginui.ActionEvent),
) {
	w.mu.Lock()
	oldUnsubs := w.pluginUnsubs
	w.pluginUnsubs = nil
	w.pluginReg = reg
	w.pluginSDUI = sdui
	w.pluginStage = stage
	w.pluginThemes = themes
	w.onPluginAction = onAction

	var nextUnsubs []func()
	if reg != nil {
		unsub := reg.Subscribe(func() {
			rev := reg.Revision()
			w.postPlayerUpdate(func() {
				w.pluginRegRev.Set(rev)
			})
		})
		nextUnsubs = append(nextUnsubs, unsub)
	}
	if themes != nil {
		unsub := themes.Subscribe(func() {
			w.postPlayerUpdate(func() {
				w.pluginThemeRev.Update(func(v uint64) uint64 { return v + 1 })
			})
		})
		nextUnsubs = append(nextUnsubs, unsub)
	}
	w.pluginUnsubs = nextUnsubs
	w.mu.Unlock()

	for _, fn := range oldUnsubs {
		if fn != nil {
			fn()
		}
	}

	var initRegRev uint64
	if reg != nil {
		initRegRev = reg.Revision()
	}
	w.dispatch(func() {
		w.pluginRegRev.Set(initRegRev)
		w.pluginStageSig.Set(stage)
		w.pluginThemeRev.Update(func(v uint64) uint64 { return v + 1 })
		w.pluginUISig.Update(func(v uint64) uint64 { return v + 1 })
	})
}

// SetPluginOverlayHosts attaches Mode B WebViewSurfaceHost overlays to Video Stage Layer 2.
func (w *MainWindow) SetPluginOverlayHosts(hosts []*pluginui.WebViewSurfaceHost) {
	cp := append([]*pluginui.WebViewSurfaceHost(nil), hosts...)
	w.mu.Lock()
	w.pluginOverlays = cp
	w.mu.Unlock()
	w.dispatch(func() {
		w.pluginOverlayRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

// AttachPluginPopoverWebView binds a native WebView for an anchored OSC plugin popover keyed by "<pluginId>:<mutationId>" or pluginId.
func (w *MainWindow) AttachPluginPopoverWebView(key string, wv ui.NativeWebView) {
	if key == "" {
		return
	}
	w.mu.Lock()
	if w.pluginPopWVs == nil {
		w.pluginPopWVs = make(map[string]ui.NativeWebView)
	}
	if wv == nil {
		delete(w.pluginPopWVs, key)
	} else {
		w.pluginPopWVs[key] = wv
	}
	w.mu.Unlock()
	w.dispatch(func() {
		w.pluginRegRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (w *MainWindow) getPluginPopoverWebView(pluginID, mutID string) ui.NativeWebView {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pluginPopWVs == nil {
		return nil
	}
	if wv, ok := w.pluginPopWVs[pluginID+":"+mutID]; ok {
		return wv
	}
	return w.pluginPopWVs[pluginID]
}

func (w *MainWindow) pluginDeps() (*pluginui.SlotRegistry, *pluginui.SDUISurfaceStore, *pluginui.StageState, func(pluginui.ActionEvent)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pluginReg, w.pluginSDUI, w.pluginStage, w.onPluginAction
}

func (w *MainWindow) cleanupPluginUI() {
	w.mu.Lock()
	unsubs := w.pluginUnsubs
	w.pluginUnsubs = nil
	w.mu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
}

func (w *MainWindow) pluginEvalContext() map[string]any {
	snap := w.snapSig.Peek()
	return map[string]any{
		"window": map[string]any{
			"kind":       "main",
			"fullscreen": w.isFullScreenSig.Peek(),
			"onTop":      w.isOnTopSig.Peek(),
		},
		"playback": map[string]any{
			"playing":  snap.State == model.StatePlaying,
			"paused":   snap.State == model.StatePaused,
			"hasVideo": snap.IsAudioOnly != model.MediaIsAudio,
			"duration": snap.Duration,
			"position": snap.Position,
		},
	}
}

func (w *MainWindow) pluginRenderContext() pluginui.RenderContext {
	_, _, _, onAction := w.pluginDeps()
	return pluginui.RenderContext{
		VisualStyle:   pluginui.SurfaceStyleCinema,
		CinemaPalette: w.palette,
		OnAction:      onAction,
	}
}

func (w *MainWindow) dispatchPluginAction(mut pluginui.SlotMutation, slotID string) {
	_, _, _, onAction := w.pluginDeps()
	if onAction == nil {
		return
	}
	action := mut.Surface.Action
	if action == "" {
		action = mut.ID
	}
	onAction(pluginui.ActionEvent{
		PluginID:  mut.PluginID,
		SurfaceID: mut.Surface.SurfaceID,
		Action:    action,
		Payload: map[string]any{
			"slot":       slotID,
			"mutationId": mut.ID,
		},
	})
}

func resolvePluginIcon(name string) *ui.SVG {
	name = strings.TrimSpace(name)
	if name == "" {
		return theme.Icon("plugins")
	}
	if theme.HasIcon(name) {
		return theme.Icon(name)
	}
	return theme.Icon("plugins")
}

// ComputeCinemaOSCPluginBudget returns the maximum number of plugin buttons visible
// directly in the left and right OSC clusters at stageWidth before collapsing into
// the compact `⋯` overflow popover.
func ComputeCinemaOSCPluginBudget(stageWidth float32) (maxLeft, maxRight int) {
	if stageWidth <= 0 || stageWidth >= 900 {
		return 4, 6
	}
	if stageWidth >= cinemaOSCWideBreakpoint {
		return 1, 2
	}
	if stageWidth >= cinemaOSCMediumBreakpoint {
		return 0, 1
	}
	if stageWidth >= cinemaOSCNarrowBreakpoint {
		return 0, 1
	}
	return 0, 0
}

func mutationMetaBool(meta map[string]any, key string, def bool) bool {
	if meta == nil {
		return def
	}
	if v, ok := meta[key].(bool); ok {
		return v
	}
	return def
}

func mutationHitRegions(meta map[string]any) []pluginui.HitRect {
	if meta == nil {
		return nil
	}
	switch v := meta["hitRegions"].(type) {
	case []pluginui.HitRect:
		return v
	case []any:
		out := make([]pluginui.HitRect, 0, len(v))
		for _, raw := range v {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			out = append(out, pluginui.HitRect{
				X: toFloat32(m["x"]),
				Y: toFloat32(m["y"]),
				W: toFloat32(m["w"]),
				H: toFloat32(m["h"]),
			})
		}
		return out
	default:
		return nil
	}
}

func toFloat32(v any) float32 {
	switch n := v.(type) {
	case float32:
		return n
	case float64:
		return float32(n)
	case int:
		return float32(n)
	case int64:
		return float32(n)
	default:
		return 0
	}
}

// renderPluginStageLayer renders Layer 2 plugin overlays (respecting clickable & hitRegions)
// and Mode C StageState (native GPU danmaku, 4-corner HUD, and Skip-Intro capsule + auto-skip).
func (w *MainWindow) renderPluginStageLayer(stageSize ui.Reader[ui.Size]) {
	// 1. Mode B WebViewSurfaceHost overlays & SlotMainStageOverlay mutations (click-through aware)
	ui.Box().
		Label("Plugin Stage Overlay Layer").
		PassThrough(true).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		)).
		Children(func() {
			ui.Dynamic(func() {
				_ = w.pluginUISig.Get()
				_ = w.pluginOverlayRev.Get()
				_ = w.pluginRegRev.Get()

				w.mu.Lock()
				hosts := append([]*pluginui.WebViewSurfaceHost(nil), w.pluginOverlays...)
				reg := w.pluginReg
				sduiStore := w.pluginSDUI
				w.mu.Unlock()

				for _, host := range hosts {
					if host == nil {
						continue
					}
					st := host.State()
					if !st.Visible {
						continue
					}
					w.renderWebViewOverlayHost(host, st)
				}

				if reg != nil {
					resolved := reg.ResolveSlot(pluginui.SlotMainStageOverlay, nil, w.pluginEvalContext())
					renderOverlayMut := func(mut pluginui.SlotMutation) {
						clickable := mutationMetaBool(mut.Surface.Meta, "clickable", false)
						hitRegions := mutationHitRegions(mut.Surface.Meta)
						passThrough := !clickable && len(hitRegions) == 0
						box := ui.Box().
							Label("Plugin Stage Overlay: "+mut.ID).
							PassThrough(passThrough || len(hitRegions) > 0).
							IgnoreInput(passThrough).
							Style(s.Of(
								s.Position(s.Absolute),
								s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
							))
						box.Children(func() {
							if sduiStore != nil && (mut.Surface.Mode == pluginui.SurfaceModeSDUI || mut.Surface.SurfaceID != "") {
								sid := mut.Surface.SurfaceID
								if sid == "" {
									sid = mut.ID
								}
								if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
									pluginui.RenderSDUI(surf, w.pluginRenderContext())
								}
							}
							for i, hr := range hitRegions {
								region := hr
								idx := i
								ui.Box().
									Label(fmt.Sprintf("Overlay Hit Region %d", idx)).
									Style(s.Of(
										s.Position(s.Absolute),
										s.Left(region.X),
										s.Top(region.Y),
										s.Width(region.W),
										s.Height(region.H),
										s.Cursor(s.CursorPointer),
									)).
									OnClick(func() {
										w.dispatchPluginAction(mut, pluginui.SlotMainStageOverlay)
									})
							}
						})
					}
					if resolved.ReplacedBy != nil {
						renderOverlayMut(*resolved.ReplacedBy)
					} else {
						for _, it := range resolved.Items {
							if !it.IsBuiltin() && it.Mutation != nil {
								renderOverlayMut(*it.Mutation)
							}
						}
					}
				}
			})
		})

	// 2. Mode C StageState: Native GPU Danmaku, 4-Corner HUD, and Skip Prompt + Auto-Skip
	ui.Dynamic(func() {
		stage := w.pluginStageSig.Get()
		if stage == nil {
			return
		}

		// Sync danmaku playback rate & pause state reactively with player.Core snapshot.
		ui.Effect(func() {
			snap := w.snapSig.Get()
			if dm := stage.Danmaku(); dm != nil {
				dm.SetPaused(snap.State != model.StatePlaying, snap.Position)
				dm.SetPlaybackRate(snap.Speed)
			}
		})

		// Native GPU Danmaku Painter Layer (always pass-through so video interaction is unaffected).
		var dmBox ui.Element
		dmBox = ui.Box().
			Label("Plugin Danmaku Overlay").
			PassThrough(true).
			IgnoreInput(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			)).
			Draw(func(p *ui.Painter, r ui.Rect) {
				if dm := stage.Danmaku(); dm != nil {
					pos := ui.Untrack(func() float64 { return w.snapSig.Get().Position })
					dm.RenderDanmakuOverlay(p, r, pos)
				}
			})
		ui.Effect(func() {
			_ = w.snapSig.Get().Position
			_ = w.snapSig.Get().State
			_ = stage.VersionSignal().Get()
			if stageSize != nil {
				_ = stageSize.Get()
			}
			dmBox.Repaint()
		})

		// 4-Corner Native Stage HUD.
		ui.Box().
			Label("Plugin Stage HUD Layer").
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			)).
			Children(func() {
				pluginui.RenderStageHUD(stage, w.pluginRenderContext())
			})

		// Active Skip Segment: Auto-Skip watcher + Floating Dark-Cinema Skip Capsule.
		dismissedSegID := ui.NewSignal("")
		var lastAutoSkippedID string

		activeSkip := ui.NewMemoFunc(func() (seg pluginui.TimelineSegment) {
			_ = stage.VersionSignal().Get()
			pos := w.snapSig.Get().Position
			if s, ok := stage.ActiveSkipSegment(pos); ok {
				return s
			}
			return pluginui.TimelineSegment{}
		}, nil)

		ui.Watch(func() string {
			seg := activeSkip.Get()
			if seg.EndSec <= seg.StartSec {
				return ""
			}
			return seg.ID + "|" + fmt.Sprintf("%.2f", seg.EndSec)
		}, func(key, _ string) {
			if key == "" {
				lastAutoSkippedID = ""
				if dismissedSegID.Peek() != "" {
					dismissedSegID.Set("")
				}
				return
			}
			seg := activeSkip.Peek()
			if seg.AutoSkip && seg.ID != lastAutoSkippedID && w.core != nil && w.snapSig.Peek().State == model.StatePlaying {
				lastAutoSkippedID = seg.ID
				_ = w.core.SeekTo(seg.EndSec)
			}
		})

		ui.Show(func() bool {
			if w.cropActiveSig.Get() {
				return false
			}
			seg := activeSkip.Get()
			if seg.EndSec <= seg.StartSec || !seg.SkipPrompt {
				return false
			}
			if dismissedSegID.Get() != "" && dismissedSegID.Get() == seg.ID {
				return false
			}
			return true
		}, func() {
			ui.Box().
				Style(s.Of(
					s.Position(s.Absolute),
					s.Right(20),
					s.Bottom(112),
				)).
				Children(func() {
					ui.Dynamic(func() {
						seg := activeSkip.Get()
						if seg.EndSec <= seg.StartSec || !seg.SkipPrompt {
							return
						}
						targetEnd := seg.EndSec
						segID := seg.ID
						pluginui.RenderSkipPrompt(seg, func() {
							dismissedSegID.Set(segID)
							if w.core != nil {
								_ = w.core.SeekTo(targetEnd)
							}
						}, func() {
							dismissedSegID.Set(segID)
						})
					})
				})
		})
	})
}

func (w *MainWindow) renderWebViewOverlayHost(host *pluginui.WebViewSurfaceHost, st pluginui.WebViewSurfaceState) {
	passThrough := !st.Clickable && len(st.HitRegions) == 0
	opacity := float32(st.Opacity)
	if opacity <= 0 {
		opacity = 1
	}
	box := ui.Box().
		Label("Plugin WebView Overlay: "+st.SurfaceID).
		PassThrough(passThrough || len(st.HitRegions) > 0).
		IgnoreInput(passThrough).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Opacity(opacity),
		))
	box.Children(func() {
		for i, hr := range st.HitRegions {
			region := hr
			idx := i
			ui.Box().
				Label(fmt.Sprintf("WebView Overlay Hit Region %d", idx)).
				Style(s.Of(
					s.Position(s.Absolute),
					s.Left(region.X),
					s.Top(region.Y),
					s.Width(region.W),
					s.Height(region.H),
					s.Cursor(s.CursorPointer),
				)).
				OnClick(func() {
					_ = host.PostMessage("hitRegionClick", map[string]any{"index": idx})
				})
		}
	})
}

// renderPluginBadgePill renders a sleek cinema augment pill/badge for titlebar or controls.
func renderPluginBadgePill(text string, accent s.Color) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Box().
		PassThrough(true).
		Style(s.Of(
			s.Height(18),
			s.Padding(0, 6),
			s.Radius(999),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(accent.Alpha(0.24)),
		)).
		Children(func() {
			ui.Text(text).Style(s.Of(
				s.FontSize(10.5),
				s.FontWeight(s.Semibold),
				s.TextColor(s.RGB(255, 255, 255)),
				s.SingleLine(true),
			))
		})
}

// renderPluginTitlebarItem renders a plugin-contributed item inside titlebar leading/title/trailing slots.
func (w *MainWindow) renderPluginTitlebarItem(slotID string, mut pluginui.SlotMutation) {
	_, sduiStore, _, _ := w.pluginDeps()
	if mut.Surface.Mode == pluginui.SurfaceModeSDUI && sduiStore != nil {
		sid := mut.Surface.SurfaceID
		if sid == "" {
			sid = mut.ID
		}
		if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
			pluginui.RenderSDUI(surf, w.pluginRenderContext())
			return
		}
	}
	if mut.Surface.Mode == pluginui.SurfaceModeAugment || (mut.Surface.Icon == "" && mut.Surface.Badge != "") {
		label := mut.Surface.Badge
		if label == "" {
			label = mut.Surface.Title
		}
		renderPluginBadgePill(label, w.palette().Accent)
		return
	}
	label := strings.TrimSpace(mut.Surface.Title)
	if label == "" {
		label = mut.ID
	}
	tooltip := strings.TrimSpace(mut.Surface.Tooltip)
	if tooltip == "" {
		tooltip = label
	}
	iconName := strings.TrimSpace(mut.Surface.Icon)
	if iconName == "" || !theme.HasIcon(iconName) {
		iconName = "plugins"
	}
	cinemaTitlebarButton(iconName, label, tooltip, nil, func() {
		w.dispatchPluginAction(mut, slotID)
	})
}

// renderOSCPluginButton renders a single plugin-contributed control in main.osc.left/right,
// dispatching ActionEvent or toggling an anchored SDUI/WebView popover on click.
func (w *MainWindow) renderOSCPluginButton(
	slotID string,
	item pluginui.ResolvedItem,
	iconMetrics func() (float32, float32, float32),
	stageWidth ui.Reader[float32],
) {
	if item.Mutation == nil {
		return
	}
	mut := *item.Mutation
	_, sduiStore, _, _ := w.pluginDeps()
	key := mut.PluginID + ":" + mut.ID
	label := strings.TrimSpace(mut.Surface.Title)
	if label == "" {
		label = mut.ID
	}
	tooltip := strings.TrimSpace(mut.Surface.Tooltip)
	if tooltip == "" {
		tooltip = label
	}
	hasPopover := (mut.Surface.Mode == pluginui.SurfaceModeSDUI && (mut.Surface.SurfaceID != "" || sduiStore != nil)) ||
		mut.Surface.Mode == pluginui.SurfaceModeWebView ||
		mutationMetaBool(mut.Surface.Meta, "popover", false)

	popOpen := ui.NewSignal(false)
	ui.Watch(w.pluginActivePopoverKey.Get, func(activeKey, _ string) {
		want := activeKey == key
		if popOpen.Peek() != want {
			popOpen.Set(want)
		}
	})
	ui.Watch(popOpen.Get, func(open, prev bool) {
		if !open && prev && w.pluginActivePopoverKey.Peek() == key {
			w.pluginActivePopoverKey.Set("")
		}
	})

	ui.Box().
		Style(s.Of(s.Position(s.Relative), s.NoShrink(true))).
		Children(func() {
			btn := w.cinemaIconButton(cinemaIconButtonOpts{
				Label:    label,
				Tooltip:  tooltip,
				IconFunc: func() *ui.SVG { return resolvePluginIcon(mut.Surface.Icon) },
				SizeFunc: iconMetrics,
				ActiveFunc: func() bool {
					return hasPopover && popOpen.Get()
				},
				Color: s.RGBA(255, 255, 255, 0.94),
				OnClick: func() {
					w.dispatchPluginAction(mut, slotID)
					if hasPopover {
						if w.pluginActivePopoverKey.Peek() == key {
							w.pluginActivePopoverKey.Set("")
						} else {
							w.closeOSCPopovers()
							w.pluginActivePopoverKey.Set(key)
						}
					}
				},
			})

			// Optional badge or augment dot on top-right corner of the OSC button
			badgeText := strings.TrimSpace(mut.Surface.Badge)
			if badgeText == "" && len(item.Augments) > 0 {
				badgeText = strings.TrimSpace(item.Augments[0].Surface.Badge)
			}
			if badgeText != "" {
				ui.Box().
					PassThrough(true).
					Style(s.Of(
						s.Position(s.Absolute),
						s.Top(0),
						s.Right(0),
						s.Padding(0, 3),
						s.Radius(999),
						s.Background(w.palette().Accent),
					)).
					Children(func() {
						ui.Text(badgeText).Style(s.Of(
							s.FontSize(8.5),
							s.FontWeight(s.Bold),
							s.TextColor(s.RGB(255, 255, 255)),
							s.SingleLine(true),
						))
					})
			}

			if hasPopover {
				ui.PopoverBase(btn, popOpen, func(panel ui.Element) {
					w.styleCinemaPopover(panel)
					panel.
						Label("Plugin OSC Popover: "+label).
						Style(s.Dynamic(func() s.Attr {
							maxW := clampCinemaPopoverWidth(300, stageWidth.Get())
							return s.Of(s.Width(maxW), s.MaxWidth(maxW), s.Padding(10))
						})).
						Children(func() {
							w.renderOSCPluginPopoverBody(mut)
						})
				}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
			}
		})
}

func (w *MainWindow) renderOSCPluginPopoverBody(mut pluginui.SlotMutation) {
	_, sduiStore, _, _ := w.pluginDeps()
	if mut.Surface.Mode == pluginui.SurfaceModeWebView {
		if wv := w.getPluginPopoverWebView(mut.PluginID, mut.ID); wv != nil {
			ui.WebView(wv).
				Label("Plugin OSC WebView").
				Style(s.Width(s.Fill), s.Height(220))
			return
		}
	}
	if sduiStore != nil {
		sid := mut.Surface.SurfaceID
		if sid == "" {
			sid = mut.ID
		}
		if surf, ok := sduiStore.Get(mut.PluginID, sid); ok {
			pluginui.RenderSDUI(surf, w.pluginRenderContext())
			return
		}
	}
	title := strings.TrimSpace(mut.Surface.Title)
	if title == "" {
		title = mut.ID
	}
	ui.Text(title).Style(s.Of(
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.TextColor(s.RGBA(255, 255, 255, 0.88)),
	))
}

// renderOSCOverflowButton renders the compact `⋯` overflow trigger and popover when
// narrow stage widths collapse plugin OSC controls via pluginui.PartitionOverflow.
func (w *MainWindow) renderOSCOverflowButton(
	overflowItems []pluginui.ResolvedItem,
	iconMetrics func() (float32, float32, float32),
	stageWidth ui.Reader[float32],
) {
	if len(overflowItems) == 0 {
		return
	}
	itemsCopy := append([]pluginui.ResolvedItem(nil), overflowItems...)
	moreBtn := ui.ButtonBase().
		Label("More Plugin Controls").
		Tooltip("More Controls").
		Style(s.Of(
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(s.Transparent),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Scale(1.07), s.TextColor(s.RGB(255, 255, 255)), s.Background(s.RGBA(255, 255, 255, 0.11))),
			s.Pressed(s.Scale(0.92), s.Background(s.RGBA(255, 255, 255, 0.18))),
			ui.Animate(cinemaBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			btnSize, _, hitSlop := iconMetrics()
			fg := s.RGBA(255, 255, 255, 0.94)
			if w.pluginOverflowOpen.Get() {
				fg = w.palette().Accent
			}
			attrs := []s.Attr{
				s.Width(btnSize),
				s.Height(btnSize),
				s.Radius(btnSize / 2),
				s.TextColor(fg),
			}
			if hitSlop > 0 {
				attrs = append(attrs, s.HitSlop(hitSlop))
			}
			return s.Of(attrs...)
		})).
		OnClick(func() {
			w.FadeInControls()
			w.setExclusivePopover(w.pluginOverflowOpen, !w.pluginOverflowOpen.Peek())
		}).
		Children(func() {
			ui.Text("⋯").Style(s.Of(
				s.FontSize(16),
				s.FontWeight(s.Bold),
				s.NoWrap(true),
			))
		})

	ui.PopoverBase(moreBtn, w.pluginOverflowOpen, func(panel ui.Element) {
		w.styleCinemaPopover(panel)
		panel.
			Label("Plugin OSC Overflow Popover").
			Style(s.Dynamic(func() s.Attr {
				maxW := clampCinemaPopoverWidth(240, stageWidth.Get())
				return s.Of(s.Width(maxW), s.MaxWidth(maxW), s.Padding(6))
			})).
			Children(func() {
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch))).Children(func() {
					for _, it := range itemsCopy {
						if it.Mutation == nil {
							continue
						}
						mut := *it.Mutation
						label := strings.TrimSpace(mut.Surface.Title)
						if label == "" {
							label = mut.ID
						}
						ui.ButtonBase().
							Label(label).
							Style(s.Of(
								s.Width(s.Fill),
								s.Height(32),
								s.Padding(0, 10),
								s.Radius(7),
								s.Gap(8),
								s.Align(s.Center),
								s.Background(s.Transparent),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
								s.Pressed(s.Scale(0.98), s.Background(s.RGBA(255, 255, 255, 0.16))),
							)).
							OnClick(func() {
								w.pluginOverflowOpen.Set(false)
								w.dispatchPluginAction(mut, mut.SlotID)
							}).
							Children(func() {
								ui.Icon(resolvePluginIcon(mut.Surface.Icon)).Style(s.Of(
									s.Width(14),
									s.Height(14),
									s.NoShrink(true),
									s.TextColor(s.RGBA(255, 255, 255, 0.84)),
								))
								ui.Text(label).Style(s.Of(
									s.Grow(1),
									s.MinWidth(0),
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
									s.SingleLine(true),
								))
								if badge := strings.TrimSpace(mut.Surface.Badge); badge != "" {
									renderPluginBadgePill(badge, w.palette().Accent)
								}
							})
					}
				})
			})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
}

// renderOSCBarWithReplace checks main.osc.bar exclusive replacement and wraps it in a
// panic Error Boundary that automatically falls back to renderBuiltin if the plugin fails.
func (w *MainWindow) renderOSCBarWithReplace(stageSize ui.Reader[ui.Size], renderBuiltin func()) {
	reg, _, _, _ := w.pluginDeps()
	if reg == nil {
		// Also react if SetPluginUI is called after initial mount.
		ui.Dynamic(func() {
			_ = w.pluginUISig.Get()
			curReg, _, _, _ := w.pluginDeps()
			if curReg == nil {
				renderBuiltin()
				return
			}
			w.renderOSCBarResolved(stageSize, renderBuiltin)
		})
		return
	}
	w.renderOSCBarResolved(stageSize, renderBuiltin)
}

func (w *MainWindow) renderOSCBarResolved(stageSize ui.Reader[ui.Size], renderBuiltin func()) {
	faultRev := ui.NewSignal(0)
	ctx := ui.Current()
	ui.Dynamic(func() {
		_ = w.pluginUISig.Get()
		_ = w.pluginRegRev.Get()
		_ = faultRev.Get()

		reg, sduiStore, _, _ := w.pluginDeps()
		if reg == nil {
			renderBuiltin()
			return
		}
		resolved := reg.ResolveSlot(pluginui.SlotMainOSCBar, nil, w.pluginEvalContext())
		if resolved.ReplacedBy == nil {
			renderBuiltin()
			return
		}
		rep := *resolved.ReplacedBy
		if sduiStore == nil {
			renderBuiltin()
			return
		}
		surfID := rep.Surface.SurfaceID
		if surfID == "" {
			surfID = rep.ID
		}
		surf, ok := sduiStore.Get(rep.PluginID, surfID)
		if !ok {
			renderBuiltin()
			return
		}
		_ = surf.VersionSignal().Get()
		tree := surf.Tree()
		if tree == nil || surf.Snapshot().LastError != "" {
			renderBuiltin()
			return
		}

		failed := false
		rctx := w.pluginRenderContext()
		rctx.OnError = func(err error, _, _ string) {
			failed = true
			surf.RecordError(err)
			if ctx != nil {
				ctx.Post(func() { faultRev.Update(func(v int) int { return v + 1 }) })
			}
		}

		ui.Column().
			Label("Plugin Bottom Playback Controls").
			IgnoreInput(func() bool { return !w.shouldShowFadeableControls() }).
			OnHover(func(in bool) {
				if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
					return
				}
				w.setControlsHovered(in)
			}).
			OnPointerMove(func(_, _ float32) {
				if w.isTouchGestureEnabled() || w.isMobileChromePeek() {
					return
				}
				if !w.cropActiveSig.Peek() {
					w.FadeInControls()
				}
			}).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Left(0), s.Right(0), s.Bottom(0),
				s.Width(s.Fill),
				s.Padding(12, 16),
				ui.GradientFill(cinemaScrimGradient),
				ui.Animate(fadeTransition),
			)).
			Style(s.Dynamic(func() s.Attr {
				if w.shouldShowFadeableControls() {
					return s.Of(s.Opacity(1), s.Y(0))
				}
				return s.Of(s.Opacity(0), s.Y(8))
			})).
			Children(func() {
				func() {
					defer func() {
						if r := recover(); r != nil {
							failed = true
							surf.RecordError(fmt.Errorf("osc bar panic: %v", r))
							if ctx != nil {
								ctx.Post(func() { faultRev.Update(func(v int) int { return v + 1 }) })
							}
						}
					}()
					pluginui.RenderSDUINode(surf.PluginID, surf.SurfaceID, tree, rctx)
				}()
			})

		if failed {
			renderBuiltin()
		}
	})
}
