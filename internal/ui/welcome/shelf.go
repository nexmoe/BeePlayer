package welcome

import (
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	shelfNavButtonSize     float32 = 44
	shelfNavIconSize       float32 = 20
	shelfNavBaseButtonSize float32 = 34 // caller arrowTop offsets are centered for 34 DIP circles
	shelfSnapThreshold     float32 = 24
	shelfEdgeEpsilon       float32 = 2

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
func (w *WelcomeWindow) renderHorizontalShelf(opts horizontalShelfOpts, pageScroll *ui.ScrollState, colors func() studio.Colors, children func()) {
	scroll := w.scrollFor("shelf:" + opts.key)
	type verticalBleed struct{ top, bottom float32 }
	shadowBleed := ui.NewMemo(func() verticalBleed {
		if w.isBigScreen() {
			space := w.layoutTokens().Space
			return verticalBleed{top: space.ShelfBleedTop, bottom: space.ShelfBleedBottom}
		}
		return verticalBleed{top: shelfShadowBleedTop, bottom: shelfShadowBleedBottom}
	})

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
				OnScroll(w.shelfScrollHandler(scroll, pageScroll)).
				HitTest(func(_, y float32, bounds ui.Rect) bool {
					// The shadow room overlaps adjacent rows and their header buttons.
					bleed := shadowBleed.Peek()
					return y >= bounds.Y+bleed.top && y < bounds.Y+bounds.H-bleed.bottom
				}).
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
						bleed := shadowBleed.Get()
						return s.Margin(-bleed.top, -bleedR, -bleed.bottom, -bleedL)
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
								if w.isBigScreen() {
									gap = max(opts.gap, w.layoutTokens().Space.CardGap)
								}
								bleed := shadowBleed.Get()
								return s.Of(
									s.Gap(gap),
									s.Padding(2+bleed.top, padR, 4+bleed.bottom, padL),
								)
							}),
						).
						Children(children)
				})

			// Floating Left "<" button (desktop/medium only; hidden on compact and Big Screen TV)
			ui.Show(func() bool { return !isCompactLayout() && !w.isBigScreen() && scroll.X() > shelfEdgeEpsilon }, func() {
				w.renderShelfNavButton(
					"Scroll Left "+opts.label,
					i18n.T("welcome.shelf.prev"),
					"chevron-left",
					shelfNavSideAttr(opts, ui.SideLeft),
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
				w.renderShelfNavButton(
					"Scroll Right "+opts.label,
					i18n.T("welcome.shelf.next"),
					"chevron-right",
					shelfNavSideAttr(opts, ui.SideRight),
					opts.arrowTop,
					func() { step(effectiveShelfStepPx(opts.stepPx)) },
					colors,
				)
			})
		})
}

func shelfNavSideAttr(opts horizontalShelfOpts, side ui.Side) s.Attr {
	if !opts.usePagePadX && opts.padX == 0 {
		// Padded shelves already sit inside a parent padded by homePagePad/effectivePagePad,
		// so 0 aligns the buttons flush with the header and section right/left margins.
		if side == ui.SideLeft {
			return s.Left(0)
		}
		return s.Right(0)
	}
	return s.Dynamic(func() s.Attr {
		dockL, dockR := nativeDockEdgeInsets()
		padX := currentPagePadX()
		if side == ui.SideLeft {
			railL := float32(0)
			if opts.bleedUnderRail {
				railL = currentRailLeftOffset()
			}
			return s.Left(railL + padX + dockL)
		}
		railR := float32(0)
		if opts.bleedUnderRail {
			railR = currentRailRightOffset()
		}
		return s.Right(railR + padX + dockR)
	})
}

func shelfNavGlassMaterial(reduced bool) ui.Material {
	if reduced {
		return nil
	}
	// Use MyGo's Regular interactive Liquid Glass shader (matching Home Agent):
	// it samples posters painted in this window, softens busy artwork behind the
	// chevron, and guarantees icon contrast on both bright and dark covers.
	return glass.Glass{
		Style:       glass.Regular,
		Interactive: true,
	}
}

func shelfNavGlassStyle(sc studio.Colors, reduced bool) s.Attr {
	if reduced {
		return s.Of(
			s.BorderWidth(1),
			s.Background(sc.CardBg.Alpha(0.94)),
			s.BorderColor(sc.CardBorder),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
			s.Hover(
				s.Background(sc.CardBg),
				s.BorderColor(sc.WellHoverBorder),
			),
		)
	}
	if !sc.Dark {
		return s.Of(
			s.Background(s.Transparent),
			s.BorderWidth(0),
			s.Shadow(
				s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.10)},
				s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.08)},
				s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.10)},
			),
		)
	}
	return s.Of(
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.36)}),
	)
}

func (w *WelcomeWindow) renderShelfNavButton(
	label string,
	tooltip string,
	iconName string,
	sideAttr s.Attr,
	arrowTop float32,
	onClick func(),
	colors func() studio.Colors,
) {
	top := max(float32(0), arrowTop-(shelfNavButtonSize-shelfNavBaseButtonSize)/2)
	ui.ButtonBase().
		FocusRing(false).
		Label(label).
		Tooltip(tooltip).
		OnClick(onClick).
		MaterialFunc(func() ui.Material {
			return shelfNavGlassMaterial(w.isReducedGlass())
		}).
		Style(
			s.Position(s.Absolute),
			s.Top(top),
			sideAttr,
			s.ZIndex(5),
			s.Width(shelfNavButtonSize),
			s.Height(shelfNavButtonSize),
			s.Radius(shelfNavButtonSize/2),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Enter(s.Opacity(0), s.Scale(0.9)),
			s.Exit(s.Opacity(0), s.Scale(0.9)),
			s.Dynamic(func() s.Attr {
				return shelfNavGlassStyle(colors(), w.isReducedGlass())
			}),
		).Children(func() {
		welcomeLineIcon(iconName, shelfNavIconSize, 2.0, studio.PrimaryIconColor)
	})
}
