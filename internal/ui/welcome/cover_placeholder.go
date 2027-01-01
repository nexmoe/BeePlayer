package welcome

import (
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func cinemaAccentPair(title string) (primary, secondary s.Color) {
	n := len(detailCastTintPalette)
	if n == 0 {
		return studio.AccentBlue, studio.AccentCyan
	}
	var h uint32
	for _, r := range title {
		h = h*31 + uint32(r)
	}
	idx := int(h) % n
	secIdx := (idx + n - 1) % n
	if idx == 0 {
		secIdx = n - 1
	}
	return detailCastTintPalette[idx], detailCastTintPalette[secIdx]
}

func titleInitialGlyph(title string) string {
	for _, r := range strings.TrimSpace(title) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return ""
}

type cinemaPlaceholderOpts struct {
	title     string
	icon      string
	loading   func() bool
	bottomGap func() float32
	compact   func() bool
}

// renderCinemaPlaceholderCover paints an editorial typographic cinema canvas
// (multi-tone Oklab gradient + radial light bloom + subtle monogram watermark)
// whenever a card has no poster or video thumbnail.
func renderCinemaPlaceholderCover(opts cinemaPlaceholderOpts, colors func() studio.Colors) {
	_ = opts.icon
	primary, secondary := cinemaAccentPair(opts.title)
	glyph := titleInitialGlyph(opts.title)

	ui.Box().
		Role(ui.RoleNone).
		Label("Cinema Placeholder "+opts.title).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Insets(0),
			s.ZIndex(0),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if sc.Dark {
					top := primary.Mix(s.Hex("#11151F"), 0.54)
					mid := secondary.Mix(s.Hex("#10141D"), 0.72)
					bot := s.Hex("#0D1018")
					return ui.GradientFill(ui.LinearGradient{
						Angle: 146,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: top, At: 0.0},
							{Color: mid, At: 0.56},
							{Color: bot, At: 1.0},
						},
					})
				}
				top := primary.Mix(sc.TileSurface, 0.76)
				mid := secondary.Mix(sc.TileSurface, 0.86)
				return ui.GradientFill(ui.LinearGradient{
					Angle: 146,
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: top, At: 0.0},
						{Color: mid, At: 0.56},
						{Color: sc.TileSurface, At: 1.0},
					},
				})
			}),
		).Children(func() {
		// Off-center radial cinema light bloom
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Dynamic(func() s.Attr {
					sc := colors()
					a, b := primary.Alpha(0.36), secondary.Alpha(0.14)
					if !sc.Dark {
						a, b = primary.Alpha(0.20), secondary.Alpha(0.08)
					}
					return ui.GradientFill(ui.RadialGradient{
						Center: ui.Point{X: 0.80, Y: 0.18},
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: a, At: 0.0},
							{Color: b, At: 0.48},
							{Color: s.Transparent, At: 1.0},
						},
					})
				}),
			)

		// Subtle editorial monogram watermark
		if glyph != "" {
			ui.Text(glyph).
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(8),
					s.Right(14),
					s.FontWeight(s.Bold),
					s.LineHeight(0.95),
					s.Dynamic(func() s.Attr {
						sc := colors()
						isCompact := opts.compact != nil && opts.compact()
						fs := float32(72)
						if isCompact {
							fs = 52
						}
						col := s.RGBA(255, 255, 255, 0.065)
						if !sc.Dark {
							col = primary.Alpha(0.11)
						}
						return s.Of(s.FontSize(fs), s.TextColor(col))
					}),
				)
		}

		// Centered spinner while loading artwork or frame
		if opts.loading != nil {
			ui.Show(opts.loading, func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Dynamic(func() s.Attr {
							padB := float32(0)
							if opts.bottomGap != nil {
								padB = opts.bottomGap()
							}
							if padB > 0 {
								return s.Padding(0, 0, padB, 0)
							}
							return s.Attr{}
						}),
					).Children(func() {
					artworkSpinner(22)
				})
			})
		}
	})
}

// renderCinemaAmbientBackdrop renders the full-window atmospheric glow behind
// Home & Detail backdrops, tinted to the active item's palette when artwork is
// absent or crossfading.
func renderCinemaAmbientBackdrop(title func() string, colors func() studio.Colors) {
	ui.Box().
		Role(ui.RoleNone).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Insets(0),
			s.ZIndex(0),
			s.Dynamic(func() s.Attr {
				sc := colors()
				t := ""
				if title != nil {
					t = strings.TrimSpace(title())
				}
				if t == "" {
					glowA := s.Hex("#D97706").Alpha(0.18)
					glowB := studio.AccentBlue.Alpha(0.12)
					if !sc.Dark {
						glowA = s.Hex("#F59E0B").Alpha(0.10)
						glowB = studio.AccentBlue.Alpha(0.08)
					}
					return ui.GradientFill(ui.RadialGradient{
						Center: ui.Point{X: 0.76, Y: 0.28},
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: glowA, At: 0.0},
							{Color: glowB, At: 0.45},
							{Color: sc.Canvas, At: 1.0},
						},
					})
				}
				primary, secondary := cinemaAccentPair(t)
				if sc.Dark {
					return ui.GradientFill(ui.LinearGradient{
						Angle: 148,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: primary.Mix(sc.Canvas, 0.74), At: 0.0},
							{Color: secondary.Mix(sc.Canvas, 0.86), At: 0.45},
							{Color: sc.Canvas, At: 1.0},
						},
					})
				}
				return ui.GradientFill(ui.LinearGradient{
					Angle: 148,
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: primary.Mix(sc.Canvas, 0.86), At: 0.0},
						{Color: secondary.Mix(sc.Canvas, 0.92), At: 0.45},
						{Color: sc.Canvas, At: 1.0},
					},
				})
			}),
		).Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Dynamic(func() s.Attr {
					sc := colors()
					t := ""
					if title != nil {
						t = strings.TrimSpace(title())
					}
					if t == "" {
						return s.Attr{}
					}
					primary, secondary := cinemaAccentPair(t)
					glowA, glowB := primary.Alpha(0.32), secondary.Alpha(0.14)
					if !sc.Dark {
						glowA, glowB = primary.Alpha(0.16), secondary.Alpha(0.07)
					}
					return ui.GradientFill(ui.RadialGradient{
						Center: ui.Point{X: 0.74, Y: 0.24},
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: glowA, At: 0.0},
							{Color: glowB, At: 0.48},
							{Color: s.Transparent, At: 1.0},
						},
					})
				}),
			)
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Dynamic(func() s.Attr {
					sc := colors()
					t := ""
					if title != nil {
						t = strings.TrimSpace(title())
					}
					if t == "" {
						return s.Attr{}
					}
					_, secondary := cinemaAccentPair(t)
					glow := secondary.Alpha(0.16)
					if !sc.Dark {
						glow = secondary.Alpha(0.08)
					}
					return ui.GradientFill(ui.RadialGradient{
						Center: ui.Point{X: 0.18, Y: 0.34},
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: glow, At: 0.0},
							{Color: s.Transparent, At: 0.65},
						},
					})
				}),
			)
	})
}
