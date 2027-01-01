package welcome

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var auxSheetTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 240 * time.Millisecond,
		Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
		Oklab:    true,
	},
	ExitDuration: 170 * time.Millisecond,
	ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
	Opacity:      true,
	Pose:         true,
}

// OpenAuxSheet mounts an auxiliary tool view (such as SubChooser, FilterWindow,
// InspectorWindow, LogWindow, or GuideWindow) inside WelcomeWindow's single-window
// modal/bottom-sheet layer without spawning a separate OS window.
func (w *WelcomeWindow) OpenAuxSheet(title string, view func()) {
	if view == nil {
		return
	}
	w.auxSheetMu.Lock()
	w.auxSheetView = view
	w.auxSheetMu.Unlock()

	w.poster.post(func() {
		w.auxSheetTitle.Set(strings.TrimSpace(title))
		w.auxSheetRev.Set(w.auxSheetRev.Peek() + 1)
		w.auxSheetOpen.Set(true)
	})
}

// CloseAuxSheet dismisses the currently open auxiliary sheet overlay.
func (w *WelcomeWindow) CloseAuxSheet() {
	w.auxSheetMu.Lock()
	w.auxSheetView = nil
	w.auxSheetMu.Unlock()

	w.poster.post(func() {
		if w.auxSheetOpen != nil && w.auxSheetOpen.Peek() {
			w.auxSheetOpen.Set(false)
			w.auxSheetRev.Set(w.auxSheetRev.Peek() + 1)
			w.restoreRememberedFocus()
		}
	})
}

// HasAuxSheet reports whether an auxiliary sheet is currently open.
func (w *WelcomeWindow) HasAuxSheet() bool {
	return w.auxSheetOpen != nil && w.auxSheetOpen.Peek()
}

func (w *WelcomeWindow) auxSheetContent() func() {
	w.auxSheetMu.RLock()
	defer w.auxSheetMu.RUnlock()
	return w.auxSheetView
}

func (w *WelcomeWindow) renderAuxSheetOverlay(colors func() studio.Colors) {
	ui.Show(func() bool {
		return w.auxSheetOpen != nil && w.auxSheetOpen.Get()
	}, func() {
		ui.Box().
			Label("Welcome Aux Sheet Backdrop").
			OnClick(w.CloseAuxSheet).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(26),
				ui.Animate(auxSheetTransition),
				s.Enter(s.Opacity(0)),
				s.Exit(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					big := w.isBigScreen()
					compact := !big && isCompactLayout()
					safe := viewportSafeArea()
					backdrop := s.RGBA(0, 0, 0, 0.56)
					if big || w.isReducedGlass() {
						backdrop = s.RGBA(8, 10, 14, 0.78)
					}
					if compact {
						topPad := max(safe.Top+24, float32(44))
						return s.Of(
							s.Background(backdrop),
							s.Align(s.Stretch),
							s.Justify(s.End),
							s.Padding(topPad, safe.Right, 0, safe.Left),
						)
					}
					padX := max(safe.Left, safe.Right)
					padY := max(safe.Top, safe.Bottom)
					if big {
						tk := w.scaleTokens()
						padX = max(padX, tk.OverscanPadX)
						padY = max(padY, tk.OverscanPadY)
					} else {
						padX = max(padX, float32(20))
						padY = max(padY, float32(20))
					}
					return s.Of(
						s.Background(backdrop),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Padding(padY, padX, padY, padX),
					)
				}),
			).Children(func() {
			ui.Column().
				Label("Welcome Aux Sheet").
				OnClick(func() {}). // absorb clicks inside sheet so backdrop doesn't dismiss
				Style(
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					ui.Animate(auxSheetTransition),
					s.Enter(s.Opacity(0), s.Y(24)),
					s.Exit(s.Opacity(0), s.Y(24)),
					s.Dynamic(func() s.Attr {
						sc := colors()
						big := w.isBigScreen()
						compact := !big && isCompactLayout()
						sz := viewportSize()
						safe := viewportSafeArea()
						bg := sc.CardBg
						border := sc.CardBorder
						if w.isReducedGlass() && sc.Dark {
							bg = s.RGBA(18, 20, 26, 0.98)
							border = s.RGBA(255, 255, 255, 0.16)
						}
						if compact {
							h := float32(520)
							if sz.Height > 0 {
								h = max(float32(300), sz.Height*0.82-safe.Top)
							}
							return s.Of(
								s.Width(s.Fill),
								s.Height(h),
								s.Radius(20, 20, 0, 0),
								s.Background(bg),
								s.BorderColor(border),
								s.Padding(0, 0, safe.Bottom, 0),
							)
						}
						if big {
							tk := w.scaleTokens()
							modalW := float32(960)
							modalH := float32(640)
							if sz.Width > 0 {
								modalW = min(modalW, max(float32(560), sz.Width-2*tk.OverscanPadX))
							}
							if sz.Height > 0 {
								modalH = min(modalH, max(float32(420), sz.Height-2*tk.OverscanPadY))
							}
							return s.Of(
								s.Width(modalW),
								s.Height(modalH),
								s.Radius(20),
								s.Background(bg),
								s.BorderColor(border),
								s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, 0.62)}),
							)
						}
						modalW := clampedModalWidth(740)
						modalH := clampedModalMaxHeight(580)
						return s.Of(
							s.Width(modalW),
							s.Height(modalH),
							s.Radius(16),
							s.Background(bg),
							s.BorderColor(border),
							s.Shadow(s.BoxShadow{Y: 16, Blur: 40, Color: sc.Shadow}),
						)
					}),
				).Children(func() {
				// Sheet Header: Title + Close button
				ui.Row().
					Label("Aux Sheet Header").
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.BorderWidth(0, 0, 1, 0),
						s.Dynamic(func() s.Attr {
							sc := colors()
							if w.isBigScreen() {
								return s.Of(
									s.MinHeight(68),
									s.Padding(12, 24),
									s.Gap(16),
									s.BorderColor(sc.CardBorder),
								)
							}
							return s.Of(
								s.MinHeight(50),
								s.Padding(10, 18),
								s.Gap(12),
								s.BorderColor(sc.CardBorder),
							)
						}),
					).Children(func() {
					ui.Text(func() string {
						if title := w.auxSheetTitle.Get(); title != "" {
							return title
						}
						return "BeePlayer"
					}).
						Label("Aux Sheet Title").
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr {
								fs := float32(16)
								if w.isBigScreen() {
									fs = w.scaleTokens().SectionTitleSize
								}
								return s.Of(
									s.FontSize(fs),
									s.TextColor(colors().TextPrimary),
								)
							}),
						)

					closeLabel := i18n.T("common.close")
					if closeLabel == "" || closeLabel == "common.close" {
						closeLabel = welcomeText("Close", "关闭")
					}
					ui.ButtonBase().
						Label("Close Aux Sheet").
						Tooltip(closeLabel).
						OnClick(w.CloseAuxSheet).
						Style(
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								sc := colors()
								if w.isBigScreen() {
									tk := w.scaleTokens()
									return s.Of(
										s.Height(tk.RowMinHeight),
										s.MinWidth(tk.RowMinHeight),
										s.Padding(0, 22),
										s.Radius(14),
										s.Background(sc.HoverBg),
										s.TextColor(sc.TextPrimary),
										s.BorderWidth(1),
										s.BorderColor(sc.CardBorder),
										bigScreenFocusAttr(sc, tk),
									)
								}
								return s.Of(
									s.Width(34),
									s.Height(34),
									s.Radius(17),
									s.Background(sc.HoverBg),
									s.TextColor(sc.TextPrimary),
								)
							}),
						).Children(func() {
						ui.Show(w.isBigScreen, func() {
							ui.Text(closeLabel).Style(
								s.FontSize(18),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
							)
						}, func() {
							welcomeLineIcon("x", 16, 1.9, studio.PrimaryIconColor)
						})
					})
				})

				// Sheet Body: Embedded auxiliary window view
				ui.Box().
					Label("Aux Sheet Body").
					Style(
						s.Grow(1),
						s.Width(s.Fill),
						s.MinHeight(0),
						s.Overflow(s.Clip),
					).Children(func() {
					ui.Dynamic(func() {
						_ = w.auxSheetRev.Get()
						if view := w.auxSheetContent(); view != nil {
							view()
						}
					})
				})
			})
		})
	})
}
