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
)

var shelfScrollAnimation = ui.Animation{
	Duration: 280 * time.Millisecond,
	Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
}

type horizontalShelfOpts struct {
	key         string
	label       string
	gap         float32
	stepPx      float32
	arrowTop    float32
	padX        float32
	usePagePadX bool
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
				Style(s.Width(s.Fill), s.Overflow(s.ScrollX)).
				Children(func() {
					ui.Row().
						Style(
							s.Align(s.Start),
							s.Gap(opts.gap),
							s.Dynamic(func() s.Attr {
								padR := float32(2)
								padL := float32(0)
								px := opts.padX
								if opts.usePagePadX {
									px = currentPagePadX()
								}
								if px > 0 {
									padR = px
									padL = px
								}
								return s.Padding(2, padR, 4, padL)
							}),
						).
						Children(children)
				})

			// Floating Left "<" button (shown only when scrolled right past start)
			ui.Show(func() bool { return scroll.X() > shelfEdgeEpsilon }, func() {
				renderShelfNavButton(
					"Scroll Left "+opts.label,
					i18n.T("welcome.shelf.prev"),
					"chevron-left",
					s.Left(8),
					opts.arrowTop,
					func() { step(-effectiveShelfStepPx(opts.stepPx)) },
					colors,
				)
			})

			// Floating Right ">" button (shown only when content overflows and not yet at end)
			ui.Show(func() bool {
				maxX := scroll.MaxX()
				return maxX > shelfEdgeEpsilon && scroll.X() < maxX-shelfEdgeEpsilon
			}, func() {
				renderShelfNavButton(
					"Scroll Right "+opts.label,
					i18n.T("welcome.shelf.next"),
					"chevron-right",
					s.Right(8),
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
