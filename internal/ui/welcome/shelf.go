package welcome

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	shelfNavButtonSize float32 = 34
	shelfSnapThreshold float32 = 24
	shelfEdgeEpsilon   float32 = 2

	// Vertical shadow bleed around the Overflow(ScrollX) clip viewport so elevated
	// card shadows (up to Y:14, Blur:32) and hover lifts (Y:-3) are never clipped,
	// while matching negative margins preserve the shelf's outer layout height and
	// card coordinates.
	shelfShadowBleedTop    float32 = 28
	shelfShadowBleedBottom float32 = 52
)

var shelfScrollAnimation = ui.Animation{
	Duration: 280 * time.Millisecond,
	Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
}

type horizontalShelfOpts struct {
	key            string
	label          string
	gap            float32
	stepPx         float32
	arrowTop       float32
	padX           float32
	usePagePadX    bool
	bleedUnderRail bool
}

// renderHorizontalShelf renders a Kubai Studio horizontal card strip with hidden
// scrollbars and floating circular left/right navigation buttons positioned over
// the thumbnail strip.
func (w *WelcomeWindow) renderHorizontalShelf(opts horizontalShelfOpts, colors func() studio.Colors, children func()) {
	scroll := w.scrollFor("shelf:" + opts.key)

	step := func(delta float32) {
		maxX := scroll.MaxX()
		if maxX <= 0 {
			return
		}
		base := scroll.X()
		if tx, _, ok := scroll.Target(); ok {
			base = tx
		}
		next := base + delta
		if delta < 0 && next <= shelfSnapThreshold {
			next = 0
		} else if delta > 0 && next >= maxX-shelfSnapThreshold {
			next = maxX
		}
		if next < 0 {
			next = 0
		} else if next > maxX {
			next = maxX
		}
		scroll.ScrollTo(next, 0, shelfScrollAnimation)
	}

	ui.Box().
		Style(s.Position(s.Relative), s.Width(s.Fill)).
		Children(func() {
			ui.Box().
				Label(opts.label).
				Scrollbars(false).
				TrackScroll(scroll).
				Style(
					s.NoShrink(true),
					s.Overflow(s.ScrollX),
					s.Dynamic(func() s.Attr {
						bleedL := float32(0)
						bleedR := float32(0)
						if !opts.usePagePadX && opts.padX == 0 {
							if opts.bleedUnderRail {
								bleedL = homePagePadLeft()
								bleedR = homePagePadRight()
							} else {
								bleedL = effectivePagePadLeft()
								bleedR = effectivePagePadRight()
							}
						}
						bleedTop := shelfShadowBleedTop
						bleedBottom := shelfShadowBleedBottom
						if w.isBigScreen() {
							tk := w.layoutTokens()
							bleedTop = tk.Space.ShelfBleedTop
							bleedBottom = tk.Space.ShelfBleedBottom
						}
						return s.Margin(-bleedTop, -bleedR, -bleedBottom, -bleedL)
					}),
				).
				Children(func() {
					ui.Row().
						Style(
							s.Align(s.Start),
							s.Dynamic(func() s.Attr {
								padR := float32(2)
								padL := float32(0)
								if opts.usePagePadX || opts.padX == 0 {
									if opts.bleedUnderRail {
										padL = homePagePadLeft()
										padR = homePagePadRight()
									} else {
										padL = effectivePagePadLeft()
										padR = effectivePagePadRight()
									}
								} else if opts.padX > 0 {
									dockL, dockR := nativeDockEdgeInsets()
									padL = opts.padX + dockL
									padR = opts.padX + dockR
								}
								gap := opts.gap
								bleedTop := shelfShadowBleedTop
								bleedBottom := shelfShadowBleedBottom
								if w.isBigScreen() {
									tk := w.layoutTokens()
									gap = max(opts.gap, tk.Space.CardGap)
									bleedTop = tk.Space.ShelfBleedTop
									bleedBottom = tk.Space.ShelfBleedBottom
								}
								return s.Of(
									s.Gap(gap),
									s.Padding(2+bleedTop, padR, 4+bleedBottom, padL),
								)
							}),
						).
						Children(children)
				})

			// Floating Left "<" button (desktop/medium only; hidden on compact and Big Screen TV)
			ui.Show(func() bool { return !isCompactLayout() && !w.isBigScreen() && scroll.X() > shelfEdgeEpsilon }, func() {
				leftSideAttr := s.Left(8)
				if opts.usePagePadX {
					leftSideAttr = s.Dynamic(func() s.Attr {
						dockL, _ := nativeDockEdgeInsets()
						railL := float32(0)
						if opts.bleedUnderRail {
							railL = currentRailLeftOffset()
						}
						return s.Left(railL + 8 + dockL)
					})
				}
				renderShelfNavButton(
					"Scroll Left "+opts.label,
					i18n.T("welcome.shelf.prev"),
					"chevron-left",
					leftSideAttr,
					opts.arrowTop,
					func() { step(-effectiveShelfStepPx(opts.stepPx)) },
					colors,
				)
			})

			// Floating Right ">" button (desktop/medium only; hidden on compact and Big Screen TV)
			ui.Show(func() bool {
				if isCompactLayout() || w.isBigScreen() {
					return false
				}
				maxX := scroll.MaxX()
				return maxX > shelfEdgeEpsilon && scroll.X() < maxX-shelfEdgeEpsilon
			}, func() {
				rightSideAttr := s.Right(8)
				if opts.usePagePadX {
					rightSideAttr = s.Dynamic(func() s.Attr {
						_, dockR := nativeDockEdgeInsets()
						railR := float32(0)
						if opts.bleedUnderRail {
							railR = currentRailRightOffset()
						}
						return s.Right(railR + 8 + dockR)
					})
				}
				renderShelfNavButton(
					"Scroll Right "+opts.label,
					i18n.T("welcome.shelf.next"),
					"chevron-right",
					rightSideAttr,
					opts.arrowTop,
					func() { step(effectiveShelfStepPx(opts.stepPx)) },
					colors,
				)
			})
		})
}

func renderShelfNavButton(
	label string,
	tooltip string,
	iconName string,
	sideAttr s.Attr,
	arrowTop float32,
	onClick func(),
	colors func() studio.Colors,
) {
	ui.ButtonBase().
		FocusRing(false).
		Label(label).
		Tooltip(tooltip).
		OnClick(onClick).
		Style(
			s.Position(s.Absolute),
			s.Top(arrowTop),
			sideAttr,
			s.ZIndex(5),
			s.Width(shelfNavButtonSize),
			s.Height(shelfNavButtonSize),
			s.Radius(shelfNavButtonSize/2),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Enter(s.Opacity(0), s.Scale(0.9)),
			s.Exit(s.Opacity(0), s.Scale(0.9)),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.CardBg.Alpha(0.94)),
					s.BorderColor(sc.CardBorder),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
					s.Hover(
						s.Background(sc.CardBg),
						s.BorderColor(sc.WellHoverBorder),
					),
				)
			}),
		).Children(func() {
		welcomeLineIcon(iconName, 16, 2.0, studio.PrimaryIconColor)
	})
}
