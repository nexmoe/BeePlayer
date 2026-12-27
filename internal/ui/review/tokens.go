// Package review implements BeePlayer's native MyGo GPU Pro Review & Culling UI.
package review

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// ProHUDTokens captures BeePlayer's calibrated Color-Neutral Dark Room palette:
// strictly achromatic matte neutral charcoals (#111113 / #161618 / #1B1B1E / #0B0B0D)
// with zero blue slate tint, reserving color exclusively for semantic broadcast signals.
type ProHUDTokens struct {
	CanvasBase      s.Color // #111113 matte dark room base
	RailBg          s.Color // #151517 workbench sidebars / inspector
	ToolbarBg       s.Color // #141416 instrument bars & console chrome
	SurfaceObsidian s.Color // #141416 96% HUD bars & floating docks
	SurfaceGlass    s.Color // #161618 92% panel base
	SurfaceElevated s.Color // #1B1B1E cards & elevated surfaces
	SurfaceCardHov  s.Color // #212125 subtle card hover
	SurfacePopover  s.Color // #18181B popover panel surface
	WellBg          s.Color // #0B0B0D recessed LCD readout / input well
	WellFocusBg     s.Color

	BorderHairline s.Color // rgba(255,255,255,0.075)
	BorderSubtle   s.Color // rgba(255,255,255,0.13)
	BorderStrong   s.Color // rgba(255,255,255,0.22)

	ControlBg      s.Color // rgba(255,255,255,0.04)
	ControlHover   s.Color // rgba(255,255,255,0.07)
	ControlPressed s.Color // rgba(255,255,255,0.11)
	ControlActive  s.Color // rgba(255,255,255,0.14)

	TextPrimary   s.Color // #F2F2F4
	TextSecondary s.Color // #A0A0A8
	TextMuted     s.Color // #686870

	// Semantic Pro Signals ONLY
	AccentBrand  s.Color // #3B82F6 Precision Blue: playhead, In/Out range, selection ring, primary CTA
	AccentAmber  s.Color // #F59E0B Broadcast Amber: LUT bypass warning, Studio dot, star rating, draw highlight
	AccentCyan   s.Color // #3B82F6 mapped to Precision Blue to keep toolbar achromatic & calibrated
	AccentRed    s.Color // #EF4444 Signal Red: 0 dBFS clip lamp, Rejected stamp
	AccentGreen  s.Color // #22C55E Broadcast Green: -24..-12 dBFS audio meter zone, Ready Subclip
	AccentOrange s.Color // #F97316 Broadcast Orange: -6..0 dBFS hot audio meter zone

	ScrimTop    s.Color
	ScrimBottom s.Color
	Shadow      s.Color
}

// CinemaSidebarTokens mirrors BeePlayer's dark sidebar tokens harmonized to the
// calibrated matte dark-room palette for the docked Markers & Notes pane.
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

// DarkHUD holds the canonical calibrated Color-Neutral Dark Room Pro Review tokens.
var DarkHUD = ProHUDTokens{
	CanvasBase:      s.Hex("#111113"),
	RailBg:          s.Hex("#151517"),
	ToolbarBg:       s.Hex("#141416"),
	SurfaceObsidian: s.RGBA(20, 20, 22, 0.96),
	SurfaceGlass:    s.RGBA(22, 22, 24, 0.92),
	SurfaceElevated: s.Hex("#1B1B1E"),
	SurfaceCardHov:  s.Hex("#212125"),
	SurfacePopover:  s.RGBA(24, 24, 27, 0.98),
	WellBg:          s.Hex("#0B0B0D"),
	WellFocusBg:     s.RGBA(255, 255, 255, 0.06),

	BorderHairline: s.RGBA(255, 255, 255, 0.075),
	BorderSubtle:   s.RGBA(255, 255, 255, 0.13),
	BorderStrong:   s.RGBA(255, 255, 255, 0.22),

	ControlBg:      s.RGBA(255, 255, 255, 0.035),
	ControlHover:   s.RGBA(255, 255, 255, 0.07),
	ControlPressed: s.RGBA(255, 255, 255, 0.11),
	ControlActive:  s.RGBA(255, 255, 255, 0.14),

	TextPrimary:   s.Hex("#F2F2F4"),
	TextSecondary: s.Hex("#A0A0A8"),
	TextMuted:     s.Hex("#686870"),

	AccentBrand:  s.Hex("#3B82F6"),
	AccentAmber:  s.Hex("#F59E0B"),
	AccentCyan:   s.Hex("#3B82F6"),
	AccentRed:    s.Hex("#EF4444"),
	AccentGreen:  s.Hex("#22C55E"),
	AccentOrange: s.Hex("#F97316"),

	ScrimTop:    s.RGBA(0, 0, 0, 0.62),
	ScrimBottom: s.RGBA(0, 0, 0, 0.78),
	Shadow:      s.RGBA(0, 0, 0, 0.56),
}

// SidebarDark holds the harmonized matte dark-room sidebar tokens.
var SidebarDark = CinemaSidebarTokens{
	PanelBg:          s.Hex("#141416"),
	Border:           s.RGBA(255, 255, 255, 0.13),
	Hairline:         s.RGBA(255, 255, 255, 0.075),
	HoverBg:          s.RGBA(255, 255, 255, 0.07),
	MutedBg:          s.RGBA(255, 255, 255, 0.14),
	InputBg:          s.Hex("#1B1B1E"),
	InputHoverBg:     s.Hex("#212125"),
	InputFocusBg:     s.Hex("#0B0B0D"),
	InputBorder:      s.RGBA(255, 255, 255, 0.13),
	InputHoverBorder: s.RGBA(255, 255, 255, 0.22),
	PopupBg:          s.Hex("#18181B"),
	PopupBorder:      s.RGBA(255, 255, 255, 0.13),
	Accent:           s.Hex("#3B82F6"),
	AccentText:       s.Hex("#FFFFFF"),
	Danger:           s.Hex("#EF4444"),
	TextPrimary:      s.Hex("#F2F2F4"),
	TextSecondary:    s.Hex("#A0A0A8"),
	TextMuted:        s.Hex("#686870"),
}

// ReviewDarkTheme is a MyGo *ui.Theme calibrated strictly to achromatic dark-room
// charcoals for Studio HUD popovers, sliders, inputs, ScopesWindow, and Culling Workbench.
var ReviewDarkTheme = &ui.Theme{
	Dark:            true,
	Background:      s.Hex("#111113"),
	Surface:         s.Hex("#1B1B1E"),
	SurfaceHover:    s.Hex("#232327"),
	SurfacePressed:  s.Hex("#2B2B30"),
	Border:          DarkHUD.BorderHairline,
	BorderStrong:    DarkHUD.BorderStrong,
	Text:            DarkHUD.TextPrimary,
	TextMuted:       DarkHUD.TextSecondary,
	Accent:          DarkHUD.AccentBrand,
	AccentHover:     s.Hex("#60A5FA"),
	AccentPressed:   s.Hex("#2563EB"),
	AccentText:      s.Hex("#FFFFFF"),
	InactiveAccent:  s.RGBA(255, 255, 255, 0.24),
	Danger:          DarkHUD.AccentRed,
	Warning:         DarkHUD.AccentAmber,
	Success:         DarkHUD.AccentGreen,
	Selection:       DarkHUD.AccentBrand.Alpha(0.30),
	Focus:           DarkHUD.AccentBrand.Alpha(0.55),
	FocusRingWidth:  1.5,
	FocusRingOffset: 1,
	Scrollbar:       s.RGBA(255, 255, 255, 0.18),
	ScrollbarWidth:  5,
	Inverse:         s.Hex("#F2F2F4"),
	InverseText:     s.Hex("#111113"),
	Radius:          6,
	FontSize:        12,
	Spacing:         4,
}

// Shared smooth Oklab transitions for Pro Review HUD controls & overlays.
var (
	HUDTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	ControlTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 100 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	OverlayTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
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

// revT resolves a localized review.* string via i18n.T with a clean English fallback.
func revT(key, fallback string) string {
	if v := i18n.T(key); v != "" && v != key {
		return v
	}
	return fallback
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

// HUDNeutralPillStyle returns the calibrated achromatic toolbar button style:
// matte ghost at rest, rgba(255,255,255,0.07) hover, and crisp rgba(255,255,255,0.14)
// active pill with #FFFFFF foreground and rgba(255,255,255,0.22) hairline border.
func HUDNeutralPillStyle(active bool) s.Attr {
	base := s.Of(
		s.Height(26),
		s.Padding(0, 8),
		s.Radius(6),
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
			s.Background(DarkHUD.ControlActive),
			s.BorderColor(DarkHUD.BorderStrong),
			s.TextColor(s.Hex("#FFFFFF")),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18))),
			s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.22))),
		)
	}
	return s.Of(
		base,
		s.Background(s.Transparent),
		s.BorderColor(s.Transparent),
		s.TextColor(DarkHUD.TextSecondary),
		s.Hover(s.Background(DarkHUD.ControlHover), s.BorderColor(DarkHUD.BorderHairline), s.TextColor(DarkHUD.TextPrimary)),
		s.Pressed(s.Background(DarkHUD.ControlPressed)),
	)
}

// HUDPillStyle returns the Dark Room Pro HUD pill button styling.
// Pass a zero s.Color{} for calibrated achromatic active styling, or a semantic
// broadcast color (AccentBrand / AccentAmber / AccentGreen / AccentRed) for explicit status signals.
func HUDPillStyle(active bool, accent s.Color) s.Attr {
	base := s.Of(
		s.Height(26),
		s.Padding(0, 8),
		s.Radius(6),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.Cursor(s.CursorPointer),
		ui.Animate(ControlTransition),
	)
	if active {
		if accent == (s.Color{}) {
			return s.Of(
				base,
				s.Background(DarkHUD.ControlActive),
				s.BorderColor(DarkHUD.BorderStrong),
				s.TextColor(s.Hex("#FFFFFF")),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18))),
				s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.22))),
			)
		}
		return s.Of(
			base,
			s.Background(accent.Alpha(0.18)),
			s.BorderColor(accent.Alpha(0.52)),
			s.TextColor(DarkHUD.TextPrimary),
			s.Hover(s.Background(accent.Alpha(0.26))),
			s.Pressed(s.Background(accent.Alpha(0.32))),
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

// HUDPopoverPanelStyle styles a calibrated Dark Room Pro HUD popover panel.
func HUDPopoverPanelStyle(width float32) s.Attr {
	return s.Of(
		s.Width(width),
		s.Padding(11),
		s.Radius(9),
		s.BorderWidth(1),
		s.Background(DarkHUD.SurfacePopover),
		s.BorderColor(DarkHUD.BorderSubtle),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: DarkHUD.Shadow}),
		s.Gap(9),
	)
}

// ProColorLabels lists the canonical review color labels shared across clips, subclips, and markers.
var ProColorLabels = []string{"red", "yellow", "green", "blue", "purple"}

// ColorLabelColor returns the s.Color swatch for a review color label string.
func ColorLabelColor(label string) s.Color {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "red", "rose":
		return s.Hex("#EF4444")
	case "orange":
		return s.Hex("#F97316")
	case "yellow", "amber":
		return s.Hex("#F59E0B")
	case "green", "emerald":
		return s.Hex("#22C55E")
	case "cyan":
		return s.Hex("#38BDF8")
	case "blue":
		return s.Hex("#3B82F6")
	case "purple", "violet":
		return s.Hex("#A855F7")
	default:
		return DarkHUD.TextMuted
	}
}

// DrawColorSwatches provides 6 high-contrast pro review annotation hex colors.
var DrawColorSwatches = []string{
	"#EF4444", // Red
	"#F59E0B", // Amber
	"#22C55E", // Green
	"#38BDF8", // Cyan
	"#3B82F6", // Blue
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
