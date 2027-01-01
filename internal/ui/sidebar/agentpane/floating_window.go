package agentpane

import (
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var floatingWindowMorphAnim = ui.Animation{
	Spring: ui.SpringOptions{
		Duration:  320 * time.Millisecond,
		Bounce:    0.08,
		Precision: 0.004,
	},
}

// floatingWindowMorphEffect caches the laid-out Agent workspace subtree in a
// single native-resolution GPU texture while the outer bubble morphs between
// capsule and window bounds. Because the outer panel animates untransformed
// (no non-uniform affine scale on rounded clips), MyGo uses pure analytic GPU
// shader clipping and shadow-splitting with zero CPU raster.ClipMask work and
// zero scale-bucket CoreText glyph re-rasterization.
type floatingWindowMorphEffect struct {
	box   func() ui.Rect
	alpha func() float32
}

func (fx *floatingWindowMorphEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx *floatingWindowMorphEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	dst := fx.box()
	if dst.W <= 0 || dst.H <= 0 || content == nil {
		return
	}
	sc := p.Scale()
	src := ui.Rect{
		X: inset.X,
		Y: inset.Y,
		W: box.W * sc,
		H: box.H * sc,
	}
	var opts []ui.ImageOptions
	if fx.alpha != nil {
		a := min(max(fx.alpha(), 0), 1)
		if a <= 0.002 {
			return
		}
		if a < 0.999 {
			opts = []ui.ImageOptions{{Tint: s.RGBA(255, 255, 255, a)}}
		}
	}
	p.ImageRegion(content, src, dst, opts...)
}

func lerp32(a, b, t float32) float32 {
	return a + (b-a)*t
}

func resetMorphProg(a *ui.Animated, v float32) {
	if a == nil {
		return
	}
	a.Jump(v)
	a.Stop()
}

var floatingWindowTVTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  320 * time.Millisecond,
			Bounce:    0.08,
			Precision: 0.004,
		},
		Oklab: true,
	},
	Position:     true,
	Size:         true,
	Radius:       true,
	Pose:         true,
	Opacity:      true,
	ScaleContent: true,
	ExitDuration: 180 * time.Millisecond,
	ExitEase:     ui.CubicBezier(0.32, 0, 0.67, 0),
}

// FloatingWindow holds the frame and capsule transition for a shared Agent dialog.
type FloatingWindow struct {
	Expanded                   *ui.Signal[bool]
	open, closing, morphActive *ui.Signal[bool]
	frame                      *ui.Signal[ui.Rect]
	morphProg                  *ui.Animated
	morphFrom, morphTo         ui.Rect
	morphFromRadius            float32
	morphToRadius              float32
	preferred                  ui.Size
	cfg                        *config.Store
	disabled                   ui.Reader[bool]
}

func NewFloatingWindow(cfg *config.Store, disabled ui.Reader[bool], open *ui.Signal[bool]) *FloatingWindow {
	if open == nil {
		open = ui.NewSignal(false)
	}
	h := &FloatingWindow{
		open: open, closing: ui.NewSignal(false), morphActive: ui.NewSignal(false),
		frame:     ui.NewSignal(ui.Rect{}),
		preferred: ui.Size{Width: 400, Height: 520}, cfg: cfg, disabled: disabled,
		Expanded: ui.NewSignal(cfg != nil && cfg.Bool(config.KeyAgentWindowExpanded)),
	}
	if cfg != nil {
		var saved ui.Size
		if cfg.JSON(config.KeyAgentWindowSize, &saved) == nil && saved.Width > 0 && saved.Height > 0 {
			h.preferred = saved
		}
	}
	return h
}

// Mount binds the spring to the host view's animation clock.
func (h *FloatingWindow) Mount() {
	h.morphProg = ui.NewAnimated(1, floatingWindowMorphAnim)
}

func (h *FloatingWindow) IsOpen() bool         { return h.open.Get() }
func (h *FloatingWindow) IsClosing() bool      { return h.closing.Get() }
func (h *FloatingWindow) IsMorphing() bool     { return h.morphActive.Get() }
func (h *FloatingWindow) MorphOrigin() ui.Rect { return h.morphFrom }

func (h *FloatingWindow) Visible() bool {
	return h.open.Get() || h.closing.Get()
}

func (h *FloatingWindow) SetExpanded(expanded bool) {
	h.Expanded.Set(expanded)
	if h.cfg != nil {
		_ = h.cfg.Set(config.KeyAgentWindowExpanded, expanded)
	}
}

func (h *FloatingWindow) stopMorph() {
	h.closing.Set(false)
	h.morphActive.Set(false)
	resetMorphProg(h.morphProg, 1)
}

func (h *FloatingWindow) setMorphOrigin(anchor ui.Rect) {
	h.morphFrom = anchor
	h.morphFromRadius = anchor.H / 2
}

func (h *FloatingWindow) Show(anchor ui.Rect, animate bool) {
	if h.open.Peek() {
		return
	}
	if animate && h.morphProg != nil && !h.disabled.Peek() {
		if h.closing.Peek() {
			h.closing.Set(false)
		} else {
			h.setMorphOrigin(anchor)
			resetMorphProg(h.morphProg, 0)
		}
		h.morphActive.Set(true)
		h.morphProg.Animate(1, floatingWindowMorphAnim)
	} else {
		h.stopMorph()
	}
	h.open.Set(true)
}

func (h *FloatingWindow) Hide(anchor ui.Rect, animate, resetFrame bool) {
	if h.open.Peek() && animate && h.morphProg != nil && !h.disabled.Peek() && h.morphTo.W > 0 && h.morphTo.H > 0 && anchor.W > 0 && anchor.H > 0 {
		h.setMorphOrigin(anchor)
		h.closing.Set(true)
		h.morphActive.Set(true)
		h.morphProg.Animate(0, floatingWindowMorphAnim)
	} else {
		h.stopMorph()
	}
	h.open.Set(false)
	if resetFrame {
		h.frame.Set(ui.Rect{})
	}
}

// LauncherMaterial is the interactive glass used by the Agent capsule.
func LauncherMaterial(reduced bool) ui.Material {
	if reduced {
		return nil
	}
	return glass.Glass{Interactive: true}
}

type FloatingWindowOptions struct {
	Workspace              *Workspace
	Colors                 func() studio.Colors
	Area                   func(expanded bool, bar ui.TitleBar) ui.Rect
	AlignLeft              func() bool
	AlignRightWhenExpanded func() bool
	SquareWhenExpanded     func() bool
	ReducedGlass           func() bool
	BigScreen              func() bool
	Dismiss                func()
	Minimize               func()
	Back                   func() bool
	OnTVKey                func(ui.KeyEvent) bool
	RenderTVFooter         func(ui.Reader[float32])
	TVBackdropMotion       *ui.Transition
}

// Render mounts the same dialog over the current host view.
func (h *FloatingWindow) Render(opts FloatingWindowOptions) {
	progress := h.morphProg
	ui.Watch(progress.Settled, func(settled, _ bool) {
		if settled {
			if h.closing.Peek() && progress.Peek() <= 0.02 {
				h.closing.Set(false)
			}
			h.morphActive.Set(false)
		}
	})
	if opts.BigScreen == nil {
		opts.BigScreen = func() bool { return false }
	}
	if opts.ReducedGlass == nil {
		opts.ReducedGlass = func() bool { return false }
	}
	ui.Show(h.Visible, func() {
		ui.Overlay(func() { h.render(opts) })
	})
}

func snapAgentDIP(v float32) float32 {
	return float32(math.Round(float64(v)))
}

func (h *FloatingWindow) render(opts FloatingWindowOptions) {
	colors, workspace := opts.Colors, opts.Workspace
	bar := ui.Current().TitleBar()
	bounds := ui.NewMemo(func() ui.Rect { return opts.Area(false, bar.Get()) })
	normalFrame := ui.NewMemo(func() ui.Rect {
		b := bounds.Get()
		frame := h.frame.Get()
		if frame == (ui.Rect{}) {
			frame = ui.Rect{X: b.X + b.W, Y: b.Y + b.H, W: h.preferred.Width, H: h.preferred.Height}
			if opts.AlignLeft != nil && opts.AlignLeft() {
				frame.X = b.X
			}
		}
		return fitAgentFrame(frame, b)
	})
	dragging := ui.NewSignal(false)
	label := i18n.T("settings.ai.title")

	// Target settled frame of the Agent window (never changes during capsule morph).
	targetFrame := ui.NewMemo(func() ui.Rect {
		if opts.BigScreen() {
			return bounds.Get()
		}
		r := normalFrame.Get()
		if h.Expanded.Get() {
			area := opts.Area(true, bar.Get())
			r.Y, r.H = area.Y, area.H
			if opts.AlignRightWhenExpanded != nil && opts.AlignRightWhenExpanded() {
				r.W = min(r.W, area.W)
				r.X = max(area.X, area.X+area.W-r.W)
			}
		}
		return r
	})
	targetRadius := ui.NewMemo(func() float32 {
		if h.Expanded.Get() && opts.SquareWhenExpanded != nil && opts.SquareWhenExpanded() {
			return 0
		}
		return 28
	})

	// Keep the latest settled frame available for closing and maximize/restore morphs.
	ui.Watch(targetFrame.Get, func(r, _ ui.Rect) {
		if !h.closing.Peek() && r.W > 0 && r.H > 0 {
			h.morphTo = r
			h.morphToRadius = targetRadius.Peek()
		}
	})
	if initTo := targetFrame.Peek(); initTo.W > 0 && initTo.H > 0 {
		h.morphTo = initTo
		h.morphToRadius = targetRadius.Peek()
	}

	// Live morphing geometry driven by a single scalar spring (identical Bounce=0.08 curve).
	curMorphRect := func() (ui.Rect, float32, bool) {
		tv := opts.BigScreen()
		if tv || dragging.Get() || h.disabled.Get() || !h.morphActive.Get() {
			return targetFrame.Get(), targetRadius.Get(), false
		}
		t := h.morphProg.Get()
		from := h.morphFrom
		to := h.morphTo
		toRad := h.morphToRadius
		if !h.closing.Get() {
			to = targetFrame.Get()
			toRad = targetRadius.Get()
		}
		if from.W <= 0 || from.H <= 0 || to.W <= 0 || to.H <= 0 {
			return to, toRad, false
		}
		r := ui.Rect{
			X: snapAgentDIP(lerp32(from.X, to.X, t)),
			Y: snapAgentDIP(lerp32(from.Y, to.Y, t)),
			W: max(1, snapAgentDIP(lerp32(from.W, to.W, t))),
			H: max(1, snapAgentDIP(lerp32(from.H, to.H, t))),
		}
		rad := max(0, lerp32(h.morphFromRadius, toRad, t))
		rad = min(rad, r.W/2, r.H/2)
		return r, rad, true
	}

	// In Big Screen mode, dim the background behind the centered 10-foot dialog.
	ui.Show(opts.BigScreen, func() {
		ui.Box().
			Label("Agent TV Backdrop").
			OnClick(func() {
				if !workspace.HasActiveOverlay() {
					opts.Dismiss()
				}
			}).
			Style(
				s.Position(s.Absolute), s.Insets(0),
				s.Background(s.RGBA(8, 10, 14, 0.72)),
				s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
				ui.Animate(opts.TVBackdropMotion),
			)
	})

	panelTheme := ui.NewMemo(func() *ui.Theme {
		if colors().Dark {
			return studio.DarkUITheme
		}
		return studio.LightUITheme
	})
	panel := ui.Themed(panelTheme).Role(ui.RoleDialog).Label(label).
		Focusable().AutoFocus().
		PassThrough(func() bool { return h.closing.Get() }).
		MaterialFunc(func() ui.Material {
			if opts.ReducedGlass() {
				return nil
			}
			return glass.Glass{Style: glass.Regular, Clarity: 0.72}
		}).
		OnPressOutside(func() {
			// The workspace also opens window-level rename, delete and share dialogs.
			if !h.closing.Peek() && !workspace.HasActiveOverlay() {
				opts.Dismiss()
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			if h.closing.Peek() {
				return false
			}
			if ev.Key == ui.KeyEscape {
				return opts.Back()
			}
			if ui.Untrack(opts.BigScreen) {
				return opts.OnTVKey(ev)
			}
			return false
		}).
		Style(
			s.Position(s.Absolute), s.Direction(s.Vertical), s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				dark := colors().Dark
				tk := chrome.WindowPalette(dark)
				tv := opts.BigScreen()
				reduced := opts.ReducedGlass()
				r, radius, _ := curMorphRect()

				var shadow s.Attr
				if dark {
					shadow = s.Shadow(
						s.BoxShadow{Y: 22, Blur: 56, Color: s.RGBA(0, 0, 0, 0.54)},
						s.BoxShadow{Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, 0.28)},
					)
				} else {
					shadow = s.Shadow(
						s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.08)},
						s.BoxShadow{Y: 16, Blur: 48, Color: s.RGBA(0, 0, 0, 0.14)},
						s.BoxShadow{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, 0.06)},
					)
				}

				base := s.Of(
					s.Left(r.X), s.Top(r.Y), s.Width(r.W), s.Height(r.H), s.Radius(radius),
					s.TextColor(tk.TextPrimary),
					shadow,
				)
				if tv {
					var motion *ui.Transition
					if !h.disabled.Get() {
						motion = floatingWindowTVTransition
					}
					base = s.Of(
						base,
						s.Origin(0.5, 0.5),
						s.Enter(s.Scale(0.92), s.Opacity(0)),
						s.Exit(s.Scale(0.94), s.Opacity(0)),
						ui.Animate(motion),
					)
				}
				if reduced {
					return s.Of(base, s.Background(tk.PanelBg), s.BorderWidth(1), s.BorderColor(tk.PanelEdgeBorder))
				}
				return s.Of(base, s.Background(s.Transparent), s.BorderWidth(0))
			}),
		)

	// Fixed settled size reader so workspace layout never churns during the morph.
	settledSize := ui.NewMemo(func() ui.Size {
		r := targetFrame.Get()
		if h.closing.Get() && h.morphTo.W > 0 && h.morphTo.H > 0 {
			r = h.morphTo
		}
		return ui.Size{Width: r.W, Height: r.H}
	})
	width := ui.NewMemo(func() float32 { return settledSize.Get().Width })

	panel.Children(func() {
		contentHost := ui.Column().
			PassThrough(func() bool { return h.morphActive.Get() }).
			Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0),
				s.Dynamic(func() s.Attr {
					sz := settledSize.Get()
					return s.Of(s.Width(sz.Width), s.Height(sz.Height))
				}),
			)

		morphFx := &floatingWindowMorphEffect{
			box: func() ui.Rect {
				r, _, _ := curMorphRect()
				return r
			},
			alpha: func() float32 {
				if !h.closing.Peek() {
					return 1
				}
				return min(max(h.morphProg.Peek()*1.25, 0), 1)
			},
		}
		applyEffect := func(active bool) {
			if active && !ui.Untrack(opts.BigScreen) && !dragging.Peek() && !h.disabled.Peek() {
				contentHost.Effect(morphFx)
			} else {
				contentHost.Effect(nil)
			}
		}
		applyEffect(h.morphActive.Peek())
		ui.Watch(func() bool {
			return h.morphActive.Get() && !opts.BigScreen() && !dragging.Get() && !h.disabled.Get()
		}, func(active, _ bool) {
			applyEffect(active)
		})
		ui.Watch(func() float32 {
			active := h.morphActive.Get() && !opts.BigScreen() && !dragging.Get() && !h.disabled.Get()
			if !active {
				return -1
			}
			return h.morphProg.Get()
		}, func(v, _ float32) {
			if v >= 0 {
				contentHost.Repaint()
			}
		})

		// Trigger smooth GPU-cached morph on maximize/restore toggles too.
		ui.Watch(h.Expanded.Get, func(_, _ bool) {
			if ui.Untrack(opts.BigScreen) || dragging.Peek() || h.closing.Peek() || (h.disabled.Peek()) {
				return
			}
			cur := panel.Bounds()
			if cur.W <= 0 || cur.H <= 0 {
				return
			}
			h.morphFrom = cur
			h.morphFromRadius = h.morphToRadius
			resetMorphProg(h.morphProg, 0)
			h.morphActive.Set(true)
			h.morphProg.Animate(1, floatingWindowMorphAnim)
		})

		contentHost.Children(func() {
			// Siri-style vertical readability veil: velvety deep/bright top fading
			// smoothly into pure refracting Liquid Glass across the lower region.
			// Placed inside contentHost so header Liquid Glass controls sample the
			// real veil tone while contentHost is cached in its GPU texture.
			ui.Show(func() bool { return !opts.ReducedGlass() }, func() {
				ui.Box().
					Role(ui.RoleNone).
					Label("Agent Window Glass Veil").
					PassThrough(true).
					Style(
						s.Position(s.Absolute), s.Insets(0),
						s.Dynamic(func() s.Attr {
							if colors().Dark {
								return ui.GradientFill(ui.LinearGradient{
									Angle: 180,
									Stops: []ui.GradientStop{
										{Color: s.RGBA(10, 10, 10, 0.92), At: 0.00},
										{Color: s.RGBA(10, 10, 10, 0.86), At: 0.36},
										{Color: s.RGBA(10, 10, 10, 0.64), At: 0.58},
										{Color: s.RGBA(10, 10, 10, 0.26), At: 0.78},
										{Color: s.RGBA(10, 10, 10, 0.04), At: 0.92},
										{Color: s.RGBA(10, 10, 10, 0.00), At: 1.00},
									},
								})
							}
							return ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(255, 255, 255, 0.92), At: 0.00},
									{Color: s.RGBA(255, 255, 255, 0.84), At: 0.36},
									{Color: s.RGBA(255, 255, 255, 0.60), At: 0.58},
									{Color: s.RGBA(255, 255, 255, 0.22), At: 0.78},
									{Color: s.RGBA(255, 255, 255, 0.04), At: 0.92},
									{Color: s.RGBA(255, 255, 255, 0.00), At: 1.00},
								},
							})
						}),
					)
			})
			workspace.Render(width)
			handle := workspace.RenderChatHeader(settledSize, h.Expanded, h.SetExpanded, opts.Minimize, opts.Dismiss)
			drag := agentWindowDrag{
				frame: h.frame, normalFrame: normalFrame, area: bounds, dragging: dragging, expanded: h.Expanded,
				colors: colors,
				onResize: func(before, after ui.Rect) {
					if before.W != after.W {
						h.preferred.Width = after.W
					}
					if before.H != after.H {
						h.preferred.Height = after.H
					}
					if cfg := h.cfg; cfg != nil {
						_ = cfg.Set(config.KeyAgentWindowSize, h.preferred)
					}
				},
			}
			titleDrag := drag.handler(0, 0)
			handle.Style(s.Dynamic(func() s.Attr {
				switch {
				case opts.BigScreen() || h.Expanded.Get():
					return s.Cursor(s.CursorDefault)
				case dragging.Get():
					return s.Cursor(s.CursorGrabbing)
				default:
					return s.Cursor(s.CursorGrab)
				}
			})).OnPointer(func(ev ui.PointerEvent) {
				if !ui.Untrack(opts.BigScreen) {
					titleDrag(ev)
				}
			})
			workspace.RenderOverlays()
			ui.Show(func() bool { return !opts.BigScreen() }, drag.renderHandles)
			if opts.RenderTVFooter != nil {
				ui.Show(opts.BigScreen, func() { opts.RenderTVFooter(width) })
			}
		})
	})
}
