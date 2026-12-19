package mainwin

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var fadeTransition = &ui.Transition{
	Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseInOut, NonMotion: true},
	Opacity:   true,
}

// TitlebarLayout holds computed safe-area insets for the custom frameless titlebar.
type TitlebarLayout struct {
	Height      float32
	PadLeft     float32
	PadRight    float32
	TopOffset   float32
	ShowMenuBtn bool
	ShowTitle   bool
}

// ComputeTitlebarLayout calculates platform-aware titlebar dimensions from MyGo's
// c.TitleBar() metrics (macOS left traffic lights, Win/Linux right controls, fullscreen=0).
func ComputeTitlebarLayout(tb ui.TitleBar, fullScreen bool, compact bool, goos string) TitlebarLayout {
	minH := float32(36)
	if compact {
		minH = 30
	}
	h := max(tb.Height, minH)
	if fullScreen {
		h = minH
	}
	padLeft := tb.Left + 12
	padRight := tb.Right + 12
	if fullScreen {
		padLeft = 14
		padRight = 14
	}
	return TitlebarLayout{
		Height:      h,
		PadLeft:     padLeft,
		PadRight:    padRight,
		TopOffset:   0,
		ShowMenuBtn: goos != "darwin",
		ShowTitle:   !fullScreen,
	}
}

func (w *MainWindow) renderTitlebar(titleBar ui.Reader[ui.TitleBar]) {
	hasTopOSC := func() bool {
		return w.oscPosSig.Get() == config.OSCPositionTop
	}
	isVisible := func() bool {
		if w.cropActiveSig.Get() {
			return false
		}
		if w.isFullScreenSig.Get() && !hasTopOSC() {
			return false
		}
		return w.shouldShowFadeableControls()
	}

	wrapper := ui.Column().
		IgnoreInput(func() bool { return !isVisible() }).
		OnHover(func(in bool) {
			w.setControlsHovered(in)
		}).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0), s.Right(0),
			ui.Animate(fadeTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			op := float32(0)
			if isVisible() {
				op = 1
			}
			return s.Opacity(op)
		}))

	// Subtle top scrim gradient when floating over video without Top OSC glass bar
	wrapper.Draw(func(p *ui.Painter, r ui.Rect) {
		if ui.Untrack(hasTopOSC) {
			return
		}
		pal := ui.Untrack(w.palette)
		p.FillGradient(r, ui.LinearGradient{
			From:  pal.ScrimTop,
			To:    s.Transparent,
			Angle: 180,
		}, 0)
	})

	wrapper.MaterialFunc(func() ui.Material {
		if !hasTopOSC() {
			return nil
		}
		pal := w.palette()
		return theme.SurfaceMaterial(w.liquidGlassOSCSig.Get(), true, pal.GlassTint)
	})

	wrapper.Children(func() {
		// Top title row (hidden in fullscreen when Top OSC takes over)
		ui.Show(func() bool { return !w.isFullScreenSig.Get() }, func() {
			ui.Row().
				DragWindow().
				Style(s.Dynamic(func() s.Attr {
					layout := ComputeTitlebarLayout(titleBar.Get(), w.isFullScreenSig.Get(), w.compactUISig.Get(), w.goos)
					return s.Of(
						s.Width(s.Fill),
						s.Height(layout.Height),
						s.Padding(0, layout.PadRight, 0, layout.PadLeft),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(8),
					)
				})).
				Children(func() {
					// Leading slot: subtle app menu button on Windows/Linux (or spacer on macOS for symmetry)
					ui.Row().Style(s.Of(s.Align(s.Center), s.MinWidth(28), s.Gap(4))).Children(func() {
						if w.goos != "darwin" {
							components.IconButton(components.IconButtonOptions{
								Icon:     theme.Icon("menu"),
								Label:    "App Menu",
								Tooltip:  "Menu",
								Size:     24,
								IconSize: 14,
								HitSlop:  4,
								Palette:  w.palette,
								OnClick: func() {
									if w.actions.ShowAppContextMenu != nil {
										w.actions.ShowAppContextMenu(w.Window())
									}
								},
							})
						}
					})

					// Centered document title
					ui.Row().Style(s.Of(s.Grow(1), s.Justify(s.Center), s.Align(s.Center), s.Overflow(s.Clip))).Children(func() {
						ui.Text(func() string {
							return titleFromSnapshot(w.snapSig.Get())
						}).Style(s.Dynamic(func() s.Attr {
							pal := w.palette()
							fs := float32(13)
							if w.compactUISig.Get() {
								fs = 12
							}
							return s.Of(
								s.FontSize(fs),
								s.FontWeight(s.Medium),
								s.TextColor(pal.TextPrimary),
								s.SingleLine(true),
							)
						}))
					})

					// Trailing slot: pin-on-top button
					ui.Row().Style(s.Of(s.Align(s.Center), s.Justify(s.End), s.MinWidth(28), s.Gap(4))).Children(func() {
						ui.Show(func() bool {
							return w.isOnTopSig.Get() || w.alwaysShowPinSig.Get() || w.controlsHovered.Get()
						}, func() {
							components.IconButton(components.IconButtonOptions{
								Icon:       theme.Icon("pin"),
								Label:      "Float on Top",
								Tooltip:    "Float on Top",
								Size:       24,
								IconSize:   14,
								HitSlop:    4,
								ActiveFunc: w.isOnTopSig.Get,
								Palette:    w.palette,
								OnClick:    w.ToggleOnTop,
							})
						})
					})
				})
		})

		// Integrated Top OSC directly beneath titlebar when oscPosition == Top
		ui.Show(hasTopOSC, func() {
			w.renderTopOSC()
		})
	})
}
