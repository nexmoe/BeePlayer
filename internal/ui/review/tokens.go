// Package review implements BeePlayer's native MyGo GPU Pro Review & Culling UI.
package review

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// ProHUDTokens captures BeePlayer's Dark Cinema Pro Review HUD palette:
// deep obsidian glass surfaces, crisp hairline borders, high-legibility tabular
// numerals, and pro status accents (amber, cyan, red, green, brand blue).
type ProHUDTokens struct {
	SurfaceObsidian s.Color
	SurfaceGlass    s.Color
	SurfaceElevated s.Color
	SurfacePopover  s.Color
	WellBg          s.Color
	WellFocusBg     s.Color

	BorderHairline s.Color
	BorderSubtle   s.Color
	BorderStrong   s.Color

	ControlBg      s.Color
	ControlHover   s.Color
	ControlPressed s.Color
	ControlActive  s.Color

	TextPrimary   s.Color
	TextSecondary s.Color
	TextMuted     s.Color

	AccentBrand s.Color
	AccentAmber s.Color
	AccentCyan  s.Color
	AccentRed   s.Color
	AccentGreen s.Color
	AccentOrange s.Color

	ScrimTop    s.Color
	ScrimBottom s.Color
	Shadow      s.Color
}

// CinemaSidebarTokens mirrors BeePlayer's dark sidebar tokens from internal/ui/sidebar
// so the docked「批注与标记」pane blends seamlessly beside Transcript / Playlist / Agent.
type CinemaSidebarTokens struct {
	PanelBg          s.Color
	Border           s.Color
	Hairline         s.Color
	HoverBg          s.Color
	MutedBg          s.Color
	InputBg          s.Color
	InputHoverBg     s.Color
	InputFocusBg     s.Color
	InputBorder      s.Color
	InputHoverBorder s.Color
	PopupBg          s.Color
	PopupBorder      s.Color
	Accent           s.Color
	AccentText       s.Color
	Danger           s.Color
	TextPrimary      s.Color
	TextSecondary    s.Color
	TextMuted        s.Color
}

// DarkHUD holds the canonical Dark Cinema Pro HUD tokens.
var DarkHUD = ProHUDTokens{
	SurfaceObsidian: s.RGBA(11, 12, 15, 0.92),
	SurfaceGlass:    s.RGBA(15, 16, 20, 0.78),
	SurfaceElevated: s.RGBA(24, 26, 32, 0.94),
	SurfacePopover:  s.RGBA(17, 18, 22, 0.96),
	WellBg:          s.RGBA(0, 0, 0, 0.34),
	WellFocusBg:     s.RGBA(255, 255, 255, 0.08),

	BorderHairline: s.RGBA(255, 255, 255, 0.085),
	BorderSubtle:   s.RGBA(255, 255, 255, 0.13),
	BorderStrong:   s.RGBA(255, 255, 255, 0.24),

	ControlBg:      s.RGBA(255, 255, 255, 0.065),
	ControlHover:   s.RGBA(255, 255, 255, 0.13),
	ControlPressed: s.RGBA(255, 255, 255, 0.18),
	ControlActive:  theme.BrandBlue.Alpha(0.24),

	TextPrimary:   s.RGBA(248, 250, 252, 0.95),
	TextSecondary: s.RGBA(226, 232, 240, 0.72),
	TextMuted:     s.RGBA(148, 163, 184, 0.56),

	AccentBrand:  theme.BrandBlue,
	AccentAmber:  s.Hex("#F59E0B"),
	AccentCyan:   s.Hex("#06B6D4"),
	AccentRed:    s.Hex("#FF453A"),
	AccentGreen:  s.Hex("#30D158"),
	AccentOrange: s.Hex("#FF9F0A"),

	ScrimTop:    s.RGBA(0, 0, 0, 0.64),
	ScrimBottom: s.RGBA(0, 0, 0, 0.76),
	Shadow:      s.RGBA(0, 0, 0, 0.48),
}

// SidebarDark holds the harmonized dark cinema sidebar tokens.
var SidebarDark = CinemaSidebarTokens{
	PanelBg:          s.Hex("#0A0A0B"),
	Border:           s.RGBA(255, 255, 255, 0.14),
	Hairline:         s.RGBA(255, 255, 255, 0.09),
	HoverBg:          s.RGBA(255, 255, 255, 0.06),
	MutedBg:          s.RGBA(255, 255, 255, 0.12),
	InputBg:          s.RGBA(255, 255, 255, 0.025),
	InputHoverBg:     s.RGBA(255, 255, 255, 0.055),
	InputFocusBg:     s.RGBA(255, 255, 255, 0.04),
	InputBorder:      s.RGBA(255, 255, 255, 0.15),
	InputHoverBorder: s.RGBA(255, 255, 255, 0.26),
	PopupBg:          s.Hex("#111113"),
	PopupBorder:      s.RGBA(255, 255, 255, 0.15),
	Accent:           theme.BrandBlue,
	AccentText:       s.RGB(255, 255, 255),
	Danger:           s.Hex("#FF6568"),
	TextPrimary:      s.Hex("#E7E9EA"),
	TextSecondary:    s.Hex("#888E96"),
	TextMuted:        s.RGBA(231, 233, 234, 0.44),
}

// ReviewDarkTheme is a MyGo *ui.Theme tuned for Dark Cinema HUD popovers, sliders,
// and standalone floating Pro Review windows (such as ScopesWindow).
var ReviewDarkTheme = &ui.Theme{
	Dark:            true,
	Background:      s.RGB(14, 15, 18),
	Surface:         s.RGB(22, 24, 29),
	SurfaceHover:    s.RGB(32, 35, 42),
	SurfacePressed:  s.RGB(42, 46, 54),
	Border:          DarkHUD.BorderHairline,
	BorderStrong:    DarkHUD.BorderStrong,
	Text:            DarkHUD.TextPrimary,
	TextMuted:       DarkHUD.TextSecondary,
	Accent:          theme.BrandBlue,
	AccentHover:     theme.BrandBlueLight,
	AccentPressed:   theme.BrandBlueDeep,
	AccentText:      s.RGB(255, 255, 255),
	InactiveAccent:  s.RGBA(255, 255, 255, 0.30),
	Danger:          DarkHUD.AccentRed,
	Warning:         DarkHUD.AccentAmber,
	Success:         DarkHUD.AccentGreen,
	Selection:       theme.BrandBlue.Alpha(0.32),
	Focus:           DarkHUD.AccentCyan.Alpha(0.55),
	FocusRingWidth:  1.5,
	FocusRingOffset: 1,
	Scrollbar:       s.RGBA(255, 255, 255, 0.20),
	ScrollbarWidth:  5,
	Inverse:         s.RGB(242, 244, 248),
	InverseText:     s.RGB(14, 15, 18),
	Radius:          7,
	FontSize:        12,
	Spacing:         4,
}

// Shared smooth Oklab transitions for Pro Review HUD controls & overlays.
var (
	HUDTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 130 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	ControlTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 110 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	OverlayTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 160 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
			Oklab:    true,
		},
		Colors:  true,
		Opacity: true,
		Pose:    true,
	}
)

// StudioThemeBridge bridges the Welcome Culling Workbench to Kubai Studio's
// light & dark palettes while keeping technical status accents coherent.
type StudioThemeBridge struct {
	Studio studio.Colors
	Theme  *ui.Theme
	HUD    ProHUDTokens
}

// ResolveStudioBridge returns the harmonized light/dark Studio bridge for the Culling Workbench.
func ResolveStudioBridge(pref config.Theme, systemDark bool) StudioThemeBridge {
	return StudioThemeBridge{
		Studio: studio.ResolveColors(pref, systemDark),
		Theme:  studio.ResolveTheme(pref, systemDark),
		HUD:    DarkHUD,
	}
}

// MonoMetricStyle applies crisp tabular numerals and monospace rendering for
// SMPTE timecodes, frame numbers, dBFS/LUFS meters, EV readouts, and pixel values.
func MonoMetricStyle(fontSize float32, color s.Color) s.Attr {
	return s.Of(
		s.Font("monospace"),
		s.FontSize(fontSize),
		s.FontFeatures("tnum"),
		s.TextColor(color),
		s.SingleLine(true),
	)
}

// HUDPillStyle returns the standard Dark Cinema Pro HUD pill button styling.
func HUDPillStyle(active bool, accent s.Color) s.Attr {
	if accent == (s.Color{}) {
		accent = DarkHUD.AccentBrand
	}
	base := s.Of(
		s.Height(26),
		s.Padding(0, 9),
		s.Radius(7),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.Cursor(s.CursorPointer),
		ui.Animate(ControlTransition),
	)
	if active {
		return s.Of(
			base,
			s.Background(accent.Alpha(0.22)),
			s.BorderColor(accent.Alpha(0.62)),
			s.TextColor(DarkHUD.TextPrimary),
			s.Hover(s.Background(accent.Alpha(0.30))),
			s.Pressed(s.Background(accent.Alpha(0.36))),
		)
	}
	return s.Of(
		base,
		s.Background(DarkHUD.ControlBg),
		s.BorderColor(DarkHUD.BorderHairline),
		s.TextColor(DarkHUD.TextSecondary),
		s.Hover(s.Background(DarkHUD.ControlHover), s.BorderColor(DarkHUD.BorderSubtle), s.TextColor(DarkHUD.TextPrimary)),
		s.Pressed(s.Background(DarkHUD.ControlPressed)),
	)
}

// HUDPopoverPanelStyle styles a Dark Cinema Pro HUD popover panel.
func HUDPopoverPanelStyle(width float32) s.Attr {
	return s.Of(
		s.Width(width),
		s.Padding(12),
		s.Radius(11),
		s.BorderWidth(1),
		s.Background(DarkHUD.SurfacePopover),
		s.BorderColor(DarkHUD.BorderSubtle),
		s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: DarkHUD.Shadow}),
		s.Gap(10),
	)
}

// ProColorLabels lists the canonical review color labels shared across clips, subclips, and markers.
var ProColorLabels = []string{"red", "yellow", "green", "blue", "purple"}

// ColorLabelColor returns the s.Color swatch for a review color label string.
func ColorLabelColor(label string) s.Color {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "red", "rose":
		return s.Hex("#FF453A")
	case "orange":
		return s.Hex("#FF9F0A")
	case "yellow", "amber":
		return s.Hex("#F59E0B")
	case "green", "emerald":
		return s.Hex("#30D158")
	case "cyan":
		return s.Hex("#06B6D4")
	case "blue":
		return theme.BrandBlue
	case "purple", "violet":
		return s.Hex("#A855F7")
	default:
		return DarkHUD.TextMuted
	}
}

// DrawColorSwatches provides 6 high-contrast pro review annotation hex colors.
var DrawColorSwatches = []string{
	"#FF3B30", // Red
	"#FFCC00", // Yellow
	"#34C759", // Green
	"#06B6D4", // Cyan
	"#5393FF", // Blue
	"#FFFFFF", // White
}

// ParseHexColor parses a #RGB / #RRGGBB hex string with fallback.
func ParseHexColor(hexStr string, fallback s.Color) s.Color {
	hexStr = strings.TrimSpace(hexStr)
	if hexStr == "" {
		return fallback
	}
	if !strings.HasPrefix(hexStr, "#") {
		return ColorLabelColor(hexStr)
	}
	if len(hexStr) != 4 && len(hexStr) != 7 {
		return fallback
	}
	return s.Hex(hexStr)
}
