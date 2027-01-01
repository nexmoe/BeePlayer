package welcome

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Season tabs and the play button carry the season number. A named story
// arc or a separate part still needs its full title.
func heroLogoKey(title, key string, det *MediaDetail) string {
	if det == nil {
		return key
	}
	if det.Live || det.Kind == MediaVideo {
		return ""
	}
	if det.Title != title {
		base, _, part, numbered := series.ParseTitle(title)
		if det.Kind != MediaSeries || !numbered || part != 0 || normalizeCompareTitle(base) != normalizeCompareTitle(det.Title) {
			return ""
		}
	}
	return det.LogoKey
}

func (w *WelcomeWindow) renderHeroTitle(ctx context.Context, title, logoKey, matchID string, detail, framedPoster bool, textAttrs ...s.Attr) {
	label := "Spotlight Title"
	if detail {
		label = "Detail Hero Title"
	}
	var transition s.Attr
	if matchID != "" {
		transition = ui.Animate(heroTitleMatchTransition(matchID))
		textAttrs = append(textAttrs, transition)
	}
	renderText := func() {
		ui.Text(title).Role(ui.RoleNone).Label(label).Style(textAttrs...)
	}
	if logoKey == "" {
		renderText()
		return
	}

	// Use the original bitmap cache. Resized card previews can be JPEGs,
	// which discard the transparent area around the lettering.
	logo := w.loadHeroArtwork(ctx, logoKey, false)
	ui.Show(func() bool { return logo.Get().Ready() }, func() {
		ui.Image(logo.Get().bmp).Fit(ui.Contain).ObjectPosition(0, 1).
			Label(title).
			Style(s.Width(s.Fill), s.NoShrink(true), transition, s.Dynamic(func() s.Attr {
				// Extend into the existing whitespace above the title slot.
				// Compact details can have a poster immediately above them.
				if isCompactLayout() || isMobileShortLandscape() {
					top := float32(-24)
					if framedPoster && isCompactLayout() && !isFoldableUnfoldedPortrait() {
						top = 0
					}
					return s.Of(s.MaxWidth(252), s.Height(60), s.Margin(top, 0, 0, 0))
				}
				if w.isBigScreen() {
					return s.Of(s.MaxWidth(500), s.Height(132), s.Margin(-60, 0, 0, 0))
				}
				return s.Of(s.MaxWidth(380), s.Height(96), s.Margin(-48, 0, 0, 0))
			}))
	}, func() {
		ui.Show(func() bool { return logo.Get().Loading() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text(title).Role(ui.RoleNone).Label(label).Style(textAttrs...).Style(s.Width(s.Auto), s.Shrink(1), s.MinWidth(0))
				artworkSpinner(16)
			})
		}, renderText)
	})
}

func (w *WelcomeWindow) renderSpotlightTitle(ctx context.Context, id, title, logoKey string, colors func() studio.Colors) {
	// Keep the metadata row in place while titles change on the home carousel.
	ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Align(s.Start),
			s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.MinHeight(36)
				}
				if w.isBigScreen() {
					return s.MinHeight(72)
				}
				return s.MinHeight(48)
			}),
		).Children(func() {
		titleAttrs := []s.Attr{
			s.Width(s.Fill),
			s.FontWeight(s.Bold),
			s.LetterSpacing(-0.9),
			s.Ellipsis("…"),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				fs := tk.Type.DisplayHero
				lh := float32(1.12)
				linesAttr := s.SingleLine(true)
				if isCompactLayout() {
					fs = 28
					if vw := viewportWidth(); vw > 0 && vw < 430 {
						fs = 26
					}
					lh = 1.18
					linesAttr = s.MaxLines(2)
				}
				if colors().Dark {
					return s.Of(
						s.FontSize(fs),
						s.LineHeight(lh),
						linesAttr,
						s.TextColor(s.Hex("#FFFFFF")),
						ui.TextShadow(0, 2, 20, s.RGBA(0, 0, 0, 0.55)),
					)
				}
				return s.Of(s.FontSize(fs), s.LineHeight(lh), linesAttr, s.TextColor(s.Hex("#111827")))
			}),
		}
		w.renderHeroTitle(ctx, title, logoKey, id, false, false, titleAttrs...)
	})
}
