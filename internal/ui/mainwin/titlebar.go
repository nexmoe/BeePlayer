package mainwin

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/glass"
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

// mediaDocIcon matches macOS/IINA's filled video document proxy icon in the titlebar.
var mediaDocIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="currentColor" fill-opacity="0.92" fill-rule="evenodd" d="M3.5 1.5h5.8L13 5.2v8.8a1 1 0 0 1-1 1H3.5a1 1 0 0 1-1-1v-11.5a1 1 0 0 1 1-1zm5.3 1.1v2.9h2.9L8.8 2.6zM4.7 7.6a.7.7 0 0 0-.7.7v3.4a.7.7 0 0 0 .7.7h3.8a.7.7 0 0 0 .7-.7v-.95l1.65 1.05a.35.35 0 0 0 .55-.3V8.5a.35.35 0 0 0-.55-.3L9.2 9.25V8.3a.7.7 0 0 0-.7-.7H4.7z"/></svg>`))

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
// c.TitleBar() metrics (macOS left traffic lights + 86px minimum docIcon leading padding,
// Win/Linux right controls, fullscreen=0).
func ComputeTitlebarLayout(tb ui.TitleBar, fullScreen bool, compact bool, goos string) TitlebarLayout {
	minH := float32(38)
	if compact {
		minH = 32
	}
	h := max(tb.Height, minH)
	if fullScreen {
		h = minH
	}
	padLeft := tb.Left + 10
	if goos == "darwin" {
		// Match IINA Titlebar.swift docIconLeadingPadding = 86 to cleanly clear traffic lights.
		padLeft = max(float32(86), tb.Left+10)
	}
	padRight := tb.Right + 10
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

// TruncateMiddle shortens long filenames in the middle with an ellipsis ("…"),
// matching macOS/IINA's NSLineBreakMode.byTruncatingMiddle titlebar behavior.
func TruncateMiddle(str string, maxRunes int) string {
	if maxRunes < 7 {
		return str
	}
	runes := []rune(str)
	if len(runes) <= maxRunes {
		return str
	}
	// Keep slightly more of the tail so file extension remains readable.
	tail := (maxRunes - 1) / 2
	head := maxRunes - 1 - tail
	if head < 1 {
		head = 1
	}
	if tail < 1 {
		tail = 1
	}
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

func titlebarIsDark(pal theme.Palette) bool {
	return pal.WindowBg.R < 128
}

func (w *MainWindow) renderTitlebar(titleBar ui.Reader[ui.TitleBar], winSize ui.Reader[ui.Size]) {
	titlebarHovered := ui.NewSignal(false)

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
			titlebarHovered.Set(in)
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

	wrapper.MaterialFunc(func() ui.Material {
		pal := w.palette()
		dark := titlebarIsDark(pal)
		if hasTopOSC() && w.liquidGlassOSCSig.Get() {
			tint := s.RGBA(24, 24, 28, 0.48)
			if !dark {
				tint = s.RGBA(245, 245, 248, 0.56)
			}
			return glass.Glass{
				Style:   glass.Regular,
				Tint:    tint,
				Clarity: 0.15,
			}
		}
		return glass.Blur{Radius: 20}
	})

	// Paint authentic IINA frosted dark translucent tint + crisp 1px bottom hairline.
	wrapper.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		pal := ui.Untrack(w.palette)
		dark := titlebarIsDark(pal)
		topGlass := ui.Untrack(hasTopOSC) && ui.Untrack(w.liquidGlassOSCSig.Get)
		if !topGlass {
			tint := s.RGBA(26, 26, 30, 0.62)
			if !dark {
				tint = s.RGBA(245, 245, 248, 0.72)
			}
			p.Fill(r, tint, 0)
		}
		hairline := s.RGBA(255, 255, 255, 0.12)
		if !dark {
			hairline = s.RGBA(0, 0, 0, 0.12)
		}
		p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, hairline, 0)
	})

	ui.Effect(func() {
		_ = w.palette()
		_ = hasTopOSC()
		_ = w.liquidGlassOSCSig.Get()
		wrapper.Repaint()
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
					// Left-aligned media document icon + bold filename (preceded by App Menu on Windows/Linux)
					ui.Row().Style(s.Of(s.Grow(1), s.Align(s.Center), s.Gap(6), s.Overflow(s.Clip))).Children(func() {
						if w.goos != "darwin" {
							components.IconButton(components.IconButtonOptions{
								Icon:       theme.Icon("menu"),
								Label:      "App Menu",
								Tooltip:    "Menu",
								Size:       22,
								IconSize:   14,
								Borderless: true,
								HitSlop:    4,
								Palette:    w.palette,
								OnClick: func() {
									if w.actions.ShowAppContextMenu != nil {
										w.actions.ShowAppContextMenu(w.Window())
									}
								},
							})
						}

						ui.Icon(mediaDocIcon).Style(s.Dynamic(func() s.Attr {
							pal := w.palette()
							fg := s.RGBA(255, 255, 255, 0.92)
							if !titlebarIsDark(pal) {
								fg = pal.TextPrimary
							}
							return s.Of(s.Width(16), s.Height(16), s.TextColor(fg))
						}))

						ui.Text(func() string {
							raw := titleFromSnapshot(w.snapSig.Get())
							layout := ComputeTitlebarLayout(titleBar.Get(), w.isFullScreenSig.Get(), w.compactUISig.Get(), w.goos)
							avail := winSize.Get().Width - layout.PadLeft - layout.PadRight - 64
							if avail > 80 {
								maxChars := max(12, int(avail/7.4))
								if utf8.RuneCountInString(raw) > maxChars {
									return TruncateMiddle(raw, maxChars)
								}
							}
							return raw
						}).Style(s.Dynamic(func() s.Attr {
							pal := w.palette()
							fg := s.RGBA(255, 255, 255, 0.96)
							if !titlebarIsDark(pal) {
								fg = pal.TextPrimary
							}
							fs := float32(13)
							if w.compactUISig.Get() {
								fs = 12
							}
							return s.Of(
								s.FontSize(fs),
								s.FontWeight(s.Bold),
								s.TextColor(fg),
								s.SingleLine(true),
							)
						}))
					})

					// Trailing slot: subtle 16x16 pin-on-top icon (only shown when pinned, alwaysShowOnTopIcon, or titlebar hovered)
					ui.Row().Style(s.Of(s.Align(s.Center), s.Justify(s.End), s.Gap(4))).Children(func() {
						ui.Show(func() bool {
							return w.isOnTopSig.Get() || w.alwaysShowPinSig.Get() || titlebarHovered.Get()
						}, func() {
							components.IconButton(components.IconButtonOptions{
								Icon:       theme.Icon("pin"),
								Label:      "Float on Top",
								Tooltip:    "Float on Top",
								Size:       20,
								IconSize:   16,
								Borderless: true,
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
