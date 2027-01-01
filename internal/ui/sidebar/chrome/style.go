// Package chrome provides the common presentation of the player sidebar and its panes.
package chrome

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	CompactBreakpoint float32 = 380
	TabBarHeight      float32 = 42
)

var (
	ControlPress = &ui.Transition{
		Animation: ui.Animation{
			Duration: 130 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	RowHover = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
)

// Palette holds BeePlayer's clean flat sidebar and floating-window tokens.
type Palette struct {
	Dark             bool
	PanelBg          s.Color
	PanelEdgeBorder  s.Color
	DividerHover     s.Color
	DividerActive    s.Color
	Border           s.Color
	Hairline         s.Color
	HoverBg          s.Color
	MutedBg          s.Color
	InputBg          s.Color
	InputHoverBg     s.Color
	InputPressedBg   s.Color
	InputFocusBg     s.Color
	InputBorder      s.Color
	InputHoverBorder s.Color
	InsetBg          s.Color
	RaisedBg         s.Color
	ComposerBg       s.Color
	PopupBg          s.Color
	PopupBorder      s.Color
	Accent           s.Color
	AccentText       s.Color
	Danger           s.Color
	TextPrimary      s.Color
	TextSecondary    s.Color
	TextMuted        s.Color
}

// Tint returns a neutral translucent surface wash matching the palette polarity:
// white alpha in dark mode and black alpha in light mode.
func (p Palette) Tint(alpha float32) s.Color {
	if p.Dark {
		return s.RGBA(255, 255, 255, alpha)
	}
	return s.RGBA(0, 0, 0, alpha)
}

// PrimaryActionBg returns the monochrome solid action background (e.g. Send button).
func (p Palette) PrimaryActionBg() s.Color {
	if p.Dark {
		return s.Hex("#FAFAFA")
	}
	return s.Hex("#171717")
}

// PrimaryActionText returns the high-contrast foreground color on PrimaryActionBg.
func (p Palette) PrimaryActionText() s.Color {
	if p.Dark {
		return s.Hex("#111111")
	}
	return s.Hex("#FAFAFA")
}

// PopupShadowColor returns the drop shadow tint appropriate for floating popovers.
func (p Palette) PopupShadowColor() s.Color {
	if p.Dark {
		return s.RGBA(0, 0, 0, 0.55)
	}
	return s.RGBA(0, 0, 0, 0.14)
}

// WindowPalette returns the neutral Kubai Studio palette for the floating Agent window.
func WindowPalette(dark bool) Palette {
	if !dark {
		return Light
	}
	return WindowDark
}

var Cinema = Palette{
	Dark:             true,
	PanelBg:          s.Hex("#0A0A0A"),
	PanelEdgeBorder:  s.RGBA(255, 255, 255, 0.11),
	DividerHover:     s.RGBA(255, 255, 255, 0.24),
	DividerActive:    s.RGBA(255, 255, 255, 0.42),
	Border:           s.RGBA(255, 255, 255, 0.14),
	Hairline:         s.RGBA(255, 255, 255, 0.09),
	HoverBg:          s.RGBA(255, 255, 255, 0.06),
	MutedBg:          s.RGBA(255, 255, 255, 0.12),
	InputBg:          s.RGBA(255, 255, 255, 0.02),
	InputHoverBg:     s.RGBA(255, 255, 255, 0.05),
	InputPressedBg:   s.RGBA(255, 255, 255, 0.08),
	InputFocusBg:     s.RGBA(255, 255, 255, 0.03),
	InputBorder:      s.RGBA(255, 255, 255, 0.15),
	InputHoverBorder: s.RGBA(255, 255, 255, 0.26),
	InsetBg:          s.Hex("#111111"),
	RaisedBg:         s.Hex("#242424"),
	ComposerBg:       s.Hex("#2A2A2A"),
	PopupBg:          s.Hex("#181818"),
	PopupBorder:      s.RGBA(255, 255, 255, 0.15),
	Accent:           theme.BrandBlue,
	AccentText:       s.RGB(255, 255, 255),
	Danger:           s.Hex("#FF6568"),
	TextPrimary:      s.Hex("#EDEDED"),
	TextSecondary:    s.Hex("#999999"),
	TextMuted:        s.RGBA(237, 237, 237, 0.44),
}

// WindowDark elevates the floating Agent window above BeePlayer's #0A0A0A dark canvas
// while preserving the neutral Cinema dark elevation hierarchy for bubbles, composer, and menus.
var WindowDark = Palette{
	Dark:             true,
	PanelBg:          s.Hex("#141414"),
	PanelEdgeBorder:  s.RGBA(255, 255, 255, 0.10),
	DividerHover:     s.RGBA(255, 255, 255, 0.24),
	DividerActive:    s.RGBA(255, 255, 255, 0.42),
	Border:           s.RGBA(255, 255, 255, 0.14),
	Hairline:         s.RGBA(255, 255, 255, 0.08),
	HoverBg:          s.RGBA(255, 255, 255, 0.07),
	MutedBg:          s.RGBA(255, 255, 255, 0.12),
	InputBg:          s.RGBA(255, 255, 255, 0.03),
	InputHoverBg:     s.RGBA(255, 255, 255, 0.06),
	InputPressedBg:   s.RGBA(255, 255, 255, 0.09),
	InputFocusBg:     s.RGBA(255, 255, 255, 0.04),
	InputBorder:      s.RGBA(255, 255, 255, 0.14),
	InputHoverBorder: s.RGBA(255, 255, 255, 0.24),
	InsetBg:          s.Hex("#1A1A1A"),
	RaisedBg:         s.Hex("#242424"),
	ComposerBg:       s.Hex("#262626"),
	PopupBg:          s.Hex("#1E1E1E"),
	PopupBorder:      s.RGBA(255, 255, 255, 0.12),
	Accent:           theme.BrandBlue,
	AccentText:       s.RGB(255, 255, 255),
	Danger:           s.Hex("#FF6568"),
	TextPrimary:      s.Hex("#F2F2F2"),
	TextSecondary:    s.Hex("#9A9A9A"),
	TextMuted:        s.RGBA(242, 242, 242, 0.46),
}

// Light maps the Agent workspace onto BeePlayer's neutral Kubai Studio light theme.
var Light = Palette{
	Dark:             false,
	PanelBg:          s.Hex("#FFFFFF"),
	PanelEdgeBorder:  s.RGBA(0, 0, 0, 0.08),
	DividerHover:     s.RGBA(0, 0, 0, 0.18),
	DividerActive:    s.RGBA(0, 0, 0, 0.32),
	Border:           s.RGBA(0, 0, 0, 0.10),
	Hairline:         s.RGBA(0, 0, 0, 0.07),
	HoverBg:          s.RGBA(0, 0, 0, 0.05),
	MutedBg:          s.RGBA(0, 0, 0, 0.08),
	InputBg:          s.RGBA(0, 0, 0, 0.03),
	InputHoverBg:     s.RGBA(0, 0, 0, 0.05),
	InputPressedBg:   s.RGBA(0, 0, 0, 0.08),
	InputFocusBg:     s.Hex("#FFFFFF"),
	InputBorder:      s.RGBA(0, 0, 0, 0.11),
	InputHoverBorder: s.RGBA(0, 0, 0, 0.22),
	InsetBg:          s.Hex("#F5F5F5"),
	RaisedBg:         s.Hex("#F1F1F1"),
	ComposerBg:       s.Hex("#F7F7F7"),
	PopupBg:          s.Hex("#FFFFFF"),
	PopupBorder:      s.RGBA(0, 0, 0, 0.09),
	Accent:           theme.BrandBlue,
	AccentText:       s.RGB(255, 255, 255),
	Danger:           s.Hex("#E40014"),
	TextPrimary:      s.Hex("#171717"),
	TextSecondary:    s.Hex("#666666"),
	TextMuted:        s.RGBA(23, 23, 23, 0.44),
}
