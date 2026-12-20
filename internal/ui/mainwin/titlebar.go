package mainwin

import (
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var fadeTransition = &ui.Transition{
	Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut},
	Opacity:   true,
	Pose:      true,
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
func ComputeTitlebarLayout(tb ui.TitleBar, fullScreen bool, goos string) TitlebarLayout {
	const minH = float32(36)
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

// computeTitleSafePadding returns symmetric left/right horizontal safe padding so the
// centered title layer's midpoint always equals headerWidth / 2 while guaranteeing long
// titles never collide with macOS traffic lights, Windows/Linux window buttons, or
// leading/trailing titlebar controls.
func computeTitleSafePadding(layout TitlebarLayout, stageWidth float32) float32 {
	leftReserved := layout.PadLeft
	if layout.ShowMenuBtn {
		leftReserved += 36 // 28px App Menu button + 8px clearance
	}
	rightReserved := layout.PadRight + 36 // 28px Float-on-Top pin button + 8px clearance
	symPad := max(leftReserved, rightReserved)
	if stageWidth > 0 {
		symPad = min(symPad, max(float32(12), (stageWidth-64)/2))
	}
	return symPad
}

// cinemaTitlebarButton renders a uniform dark-cinema titlebar icon button using
// kubai Line icons in crisp white (even in macOS Light Mode) and Apple Blue when active.
func cinemaTitlebarButton(iconName, label, tooltip string, activeFn func() bool, onClick func()) ui.Element {
	btn := ui.ButtonBase().
		Label(label).
		Tooltip(tooltip).
		Style(s.Of(
			s.Width(28),
			s.Height(28),
			s.Radius(7),
			s.HitSlop(4),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.94)),
			ui.Animate(cinemaBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if activeFn != nil && activeFn() {
				accent := theme.Dark.Accent // #0A84FF Apple Blue
				return s.Of(
					s.Background(accent.Alpha(0.18)),
					s.TextColor(accent),
					s.Hover(s.Background(accent.Alpha(0.26)), s.TextColor(accent)),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(s.RGBA(255, 255, 255, 0.88)),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(s.RGB(255, 255, 255))),
			)
		}))

	if onClick != nil {
		btn.OnClick(onClick)
	}
	btn.Children(func() {
		ui.Icon(theme.Icon(iconName)).Style(s.Of(
			s.Width(16),
			s.Height(16),
			s.NoShrink(true),
		))
	})
	return btn
}

func (w *MainWindow) renderTitlebar(titleBar ui.Reader[ui.TitleBar], winSize ui.Reader[ui.Size]) {
	titlebarHovered := ui.NewSignal(false)

	isVisible := func() bool {
		if w.cropActiveSig.Get() || w.isFullScreenSig.Get() {
			return false
		}
		return w.shouldShowFadeableControls()
	}

	wrapper := ui.Box().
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
			if isVisible() {
				return s.Of(s.Opacity(1), s.Y(0))
			}
			return s.Of(s.Opacity(0), s.Y(-6))
		}))

	// Clean dark-gradient overlay scrim blending seamlessly over the video
	wrapper.Draw(func(p *ui.Painter, r ui.Rect) {
		pal := ui.Untrack(w.palette)
		p.FillGradient(r, ui.LinearGradient{
			From:  pal.ScrimTop,
			To:    s.Transparent,
			Angle: 180,
		}, 0)
	})

	wrapper.Children(func() {
		ui.Show(func() bool { return !w.isFullScreenSig.Get() }, func() {
			ui.Box().
				Label("Window Titlebar").
				DragWindow().
				Style(s.Dynamic(func() s.Attr {
					layout := ComputeTitlebarLayout(titleBar.Get(), w.isFullScreenSig.Get(), w.goos)
					return s.Of(
						s.Width(s.Fill),
						s.Height(layout.Height),
					)
				})).
				Children(func() {
					// Layer 1: Full-width mathematically centered title text with symmetric safe padding
					// so midpoint == headerWidth/2 regardless of asymmetric left/right window controls.
					ui.Row().
						PassThrough(true).
						Style(s.Dynamic(func() s.Attr {
							layout := ComputeTitlebarLayout(titleBar.Get(), w.isFullScreenSig.Get(), w.goos)
							symPad := computeTitleSafePadding(layout, winSize.Get().Width)
							return s.Of(
								s.Position(s.Absolute),
								s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
								s.Padding(0, symPad),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Overflow(s.Clip),
							)
						})).
						Children(func() {
							ui.Text(func() string {
								raw := titleFromSnapshot(w.snapSig.Get())
								layout := ComputeTitlebarLayout(titleBar.Get(), w.isFullScreenSig.Get(), w.goos)
								symPad := computeTitleSafePadding(layout, winSize.Get().Width)
								avail := winSize.Get().Width - 2*symPad
								if avail > 60 {
									maxChars := max(10, int(avail/7.4))
									if utf8.RuneCountInString(raw) > maxChars {
										return TruncateMiddle(raw, maxChars)
									}
								}
								return raw
							}).
								Label("Window Title").
								Style(s.Of(
									s.FontSize(13),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.94)),
									s.SingleLine(true),
								))
						})

					// Layer 2: Leading (Win/Linux menu) & Trailing (Float on Top) titlebar controls.
					ui.Row().
						PassThrough(true).
						Style(s.Dynamic(func() s.Attr {
							layout := ComputeTitlebarLayout(titleBar.Get(), w.isFullScreenSig.Get(), w.goos)
							return s.Of(
								s.Position(s.Absolute),
								s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
								s.Padding(0, layout.PadRight, 0, layout.PadLeft),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
							)
						})).
						Children(func() {
							// Leading slot: subtle app menu button on Windows/Linux
							ui.Row().PassThrough(true).Style(s.Of(s.Align(s.Center), s.MinWidth(28), s.Gap(4))).Children(func() {
								if w.goos != "darwin" {
									cinemaTitlebarButton("menu", "App Menu", "Menu", nil, func() {
										if w.actions.ShowAppContextMenu != nil {
											w.actions.ShowAppContextMenu(w.Window())
										}
									})
								}
							})

							// Trailing slot: subtle pin-on-top button
							ui.Row().PassThrough(true).Style(s.Of(s.Align(s.Center), s.Justify(s.End), s.MinWidth(28), s.Gap(4))).Children(func() {
								ui.Show(func() bool {
									return w.isOnTopSig.Get() || w.alwaysShowPinSig.Get() || titlebarHovered.Get()
								}, func() {
									cinemaTitlebarButton("pin", "Float on Top", "Float on Top", w.isOnTopSig.Get, w.ToggleOnTop)
								})
							})
						})
				})
		})
	})
}
