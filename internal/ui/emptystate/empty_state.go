package emptystate

import (
	"time"

	"github.com/nexmoe/BeePlayer/internal/ui/theme"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Action is an optional primary or secondary button in an empty state.
type Action struct {
	Label     string
	AriaLabel string
	Primary   bool
	Disabled  func() bool
	TextFn    func() string
	OnClick   func()
}

// Colors adapts the empty state to its host surface.
type Colors struct {
	Title, Description s.Color
	Light              bool
}

// Config controls the content and sizing of an empty state.
type Config struct {
	Label        string
	Illustration *ui.SVG
	Icon         *ui.SVG
	Title        string
	Description  string
	Actions      []Action
	Compact      bool
	FillHeight   bool
	MinHeight    ui.Reader[float32]
	Colors       func() Colors
	Style        s.Attr
	Children     func()
	// Scale adjusts artwork, type and action sizes. Zero preserves the default layout.
	Scale float32
	// BindAction lets the host attach its own focus treatment and input bindings.
	BindAction func(btn ui.Element, label string, activate func())
}

var emptyStatePress = &ui.Transition{
	Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut, Oklab: true},
	Colors:    true,
	Pose:      true,
}

// Render renders the centered layout shared by the player sidebar and other pages.
func Render(cfg Config) {
	colors := cfg.Colors
	if colors == nil {
		colors = func() Colors {
			return Colors{Title: s.Hex("#E7E9EA"), Description: s.Hex("#888E96")}
		}
	}

	illusW, illusH := float32(168), float32(110)
	illusMB := float32(14)
	padTop, padBottom, padH := float32(20), float32(20), float32(24)
	titleSize := float32(15)
	descSize := float32(12.5)
	descLH := float32(1.55)
	descMT := float32(6)
	descMaxW := float32(268)
	actionsMT := float32(18)
	actionsGap := float32(8)
	btnH := float32(34)
	btnRadius := float32(9)
	btnFontSize := float32(13)
	btnPadH := float32(18)
	primaryMinW := float32(136)
	secondaryMinW := float32(104)
	if len(cfg.Actions) > 1 {
		primaryMinW = 112
		btnPadH = 14
	}

	if cfg.MinHeight != nil && !cfg.Compact {
		padTop, padBottom, padH = 12, 12, 4
	}
	if cfg.Compact {
		illusW, illusH = 124, 82
		illusMB = 10
		padTop, padBottom, padH = 16, 16, 16
		titleSize = 13.5
		descSize = 12
		descLH = 1.48
		descMT = 5
		descMaxW = 228
		actionsMT = 12
		actionsGap = 8
		btnH = 30
		btnRadius = 8
		btnFontSize = 12
		btnPadH = 12
		primaryMinW = 92
		secondaryMinW = 88
		// Inline / card-embedded empty states need generous vertical breathing room
		// so the illustration and action buttons don't feel cramped against card edges.
		// Slight bottom bias compensates for transparent top whitespace in the 164×108 SVG viewBox.
		if !cfg.FillHeight {
			padTop, padBottom, padH = 30, 38, 24
			illusMB = 12
			descMT = 6
			descMaxW = 320
			actionsMT = 16
		}
	}

	if k := cfg.Scale; k > 0 {
		illusW, illusH = illusW*k, illusH*k
		titleSize, descSize, descMaxW = titleSize*k, descSize*k, descMaxW*k
		btnH, btnRadius, btnPadH, btnFontSize = btnH*k, btnRadius*k, btnPadH*k, btnFontSize*k
		primaryMinW, secondaryMinW = primaryMinW*k, secondaryMinW*k
		actionsMT, actionsGap = actionsMT*k, actionsGap*k
	}

	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(padTop, padH, padBottom, padH),
		s.Gap(0),
	}
	if cfg.FillHeight {
		attrs = append(attrs, s.Height(s.Fill), s.Grow(1))
	}
	if cfg.MinHeight != nil {
		attrs = append(attrs, s.Dynamic(func() s.Attr {
			if mh := cfg.MinHeight.Get(); mh > 0 {
				return s.MinHeight(mh)
			}
			return s.Of()
		}))
	}

	col := ui.Column().Style(append(attrs, cfg.Style)...)
	if cfg.Label != "" {
		col.Label(cfg.Label)
	}
	col.Children(func() {
		if cfg.Illustration != nil {
			illus := cfg.Illustration
			ui.Image(func() ui.ImageSource {
				return resolveIllustration(illus, colors().Light)
			}).
				Fit(ui.Contain).
				Style(
					s.Width(illusW),
					s.MaxWidth(s.Fill),
					s.Height(illusH),
					s.Margin(0, 0, illusMB, 0),
					s.NoShrink(true),
				)
		} else if cfg.Icon != nil {
			ui.Icon(cfg.Icon).Style(
				s.Width(28), s.Height(28),
				s.Margin(0, 0, illusMB, 0),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().Description) }),
			)
		}

		if cfg.Title != "" {
			ui.Text(cfg.Title).Style(
				s.FontSize(titleSize),
				s.FontWeight(s.Semibold),
				s.LineHeight(1.35),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().Title) }),
				s.TextAlign(s.Center),
			)
		}

		if cfg.Description != "" {
			ui.Text(cfg.Description).Style(
				s.Margin(descMT, 0, 0, 0),
				s.FontSize(descSize),
				s.LineHeight(descLH),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().Description) }),
				s.TextAlign(s.Center),
				s.MaxWidth(descMaxW),
			)
		}

		if len(cfg.Actions) > 0 {
			ui.Row().
				Style(
					s.Width(s.Fill),
					s.Margin(actionsMT, 0, 0, 0),
					s.Gap(actionsGap),
					s.Wrap(true),
					s.Align(s.Center),
					s.Justify(s.Center),
				).
				Children(func() {
					for _, act := range cfg.Actions {
						a := act
						aria := a.AriaLabel
						if aria == "" {
							aria = a.Label
						}
						minW := secondaryMinW
						if a.Primary {
							minW = primaryMinW
						}

						btnStyle := []s.Attr{
							s.Height(btnH),
							s.MinWidth(minW),
							s.Padding(0, btnPadH),
							s.Radius(btnRadius),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							ui.Animate(emptyStatePress),
							s.Disabled(s.Opacity(0.42)),
							s.Pressed(s.Scale(0.97)),
						}
						if a.Primary {
							btnStyle = append(btnStyle,
								s.TextColor(s.RGB(255, 255, 255)),
								s.Dynamic(func() s.Attr {
									if colors().Light {
										return s.Of(
											s.Background(theme.BrandBluePressed),
											s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(37, 99, 235, 0.22)}),
											s.Hover(s.Background(s.Hex("#1D4ED8"))),
										)
									}
									return s.Of(
										s.Background(theme.BrandBlue),
										s.Hover(s.Background(theme.BrandBlue.Alpha(0.90))),
									)
								}),
							)
						} else {
							btnStyle = append(btnStyle,
								s.BorderWidth(1),
								s.Dynamic(func() s.Attr {
									palette := colors()
									if palette.Light {
										return s.Of(
											s.TextColor(palette.Title),
											s.Background(s.Hex("#FFFFFF")),
											s.BorderColor(s.RGBA(0, 0, 0, 0.14)),
											s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.05)}),
											s.Hover(
												s.Background(s.Hex("#F5F6F8")),
												s.BorderColor(s.RGBA(0, 0, 0, 0.22)),
											),
										)
									}
									ink := s.RGB(255, 255, 255)
									return s.Of(
										s.TextColor(palette.Title),
										s.Background(ink.Alpha(0.06)),
										s.BorderColor(ink.Alpha(0.14)),
										s.Hover(s.Background(ink.Alpha(0.11)), s.BorderColor(ink.Alpha(0.26))),
									)
								}),
							)
						}

						btn := ui.ButtonBase().
							Label(aria).
							Style(btnStyle...)
						if a.Disabled != nil {
							btn.Disabled(a.Disabled)
						}
						if a.OnClick != nil {
							btn.OnClick(a.OnClick)
							if cfg.BindAction != nil {
								cfg.BindAction(btn, aria, func() {
									if a.Disabled == nil || !ui.Untrack(a.Disabled) {
										a.OnClick()
									}
								})
							}
						}
						btn.Children(func() {
							if a.TextFn != nil {
								ui.Text(a.TextFn).Style(
									s.FontSize(btnFontSize),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
								)
								return
							}
							ui.Text(a.Label).Style(
								s.FontSize(btnFontSize),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
							)
						})
					}
				})
		}
		if cfg.Children != nil {
			ui.Column().Style(s.Margin(actionsMT, 0, 0, 0), s.Gap(actionsGap), s.Align(s.Center)).Children(cfg.Children)
		}
	})
}

// Viewport builds a scroll-view child that grows to at least the visible height.
// Empty states can fill any remaining room below headers or notices in the flow.
func Viewport(style s.Attr, body func()) func() {
	return func() {
		ui.Column().Style(s.Width(s.Fill), s.MinHeight(s.Percent(100)), style).Children(body)
	}
}
