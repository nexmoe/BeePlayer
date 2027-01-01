package studio

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// Shared pixel-aligned layout rail constants (in DIPs) shared by Settings and Welcome
// so sidebars, traffic-light alignment, headers, cards, and nested rows align identically.
const (
	SidebarWidth        float32 = 236
	SidebarTopGap       float32 = 20 // Breathing room between macOS traffic lights and sidebar search box
	SidebarInnerPadX    float32 = 10 // Shared inner horizontal padding inside search box and nav pills
	SidebarIconBoxSize  float32 = 20 // Fixed 20x20 icon slot shared by search icon and nav icons
	SidebarIconGap      float32 = 10 // Shared gap between icon slot and label/placeholder
	DefaultControlsLeft float32 = 20 // Default traffic-light left X when TitleBar.ControlsLeft == 0

	ContentPadX     float32 = 28 // Shared right-pane outer rail for card borders
	CardBorderWidth float32 = 1  // 1 DIP rounded border on every studio card
	CardPadX        float32 = 16 // Shared inner horizontal padding inside studio cards
	CardInnerRailX  float32 = CardBorderWidth + CardPadX
	CardIconBoxSize float32 = 20 // Fixed 20x20 icon slot inside card rows
	CardIconGap     float32 = 12 // Fixed gap between row icon slot and row title column
	CardIconInset   float32 = CardPadX + CardIconBoxSize + CardIconGap
)

// SidebarOuterPadLeft returns the sidebar outer left/right padding aligned directly
// with the macOS red traffic light's leftmost edge (TitleBar.ControlsLeft).
func SidebarOuterPadLeft(tb ui.TitleBar) float32 {
	if tb.ControlsLeft > 0 {
		return tb.ControlsLeft
	}
	return DefaultControlsLeft
}

// DesktopHeaderInsets returns (topPad, rightPad) for a right-pane desktop header bar.
// On macOS (tb.Right == 0), baseTop and baseRight are preserved unchanged.
// On Windows/Linux with right-side caption buttons (tb.Right > 0), when tb.Bottom > 0
// the header sits cleanly below the caption buttons so right-aligned controls stay flush
// with content cards instead of shifting 138+ DIP inward; if tb.Bottom == 0 it reserves
// horizontal room to the left of tb.Right.
func DesktopHeaderInsets(tb ui.TitleBar, baseTop, baseRight float32) (topPad, rightPad float32) {
	topPad = baseTop
	rightPad = baseRight
	if tb.Right > 0 {
		if tb.Bottom > 0 {
			topPad = max(baseTop, tb.Bottom+4)
		} else {
			rightPad = tb.Right + baseRight
		}
	}
	return topPad, rightPad
}

// FormatShortcut formats a keyboard shortcut for the current OS:
// macOS uses compact glyphs (e.g. "⌘K", "⇧⌘O", "⇧L") while Windows/Linux
// use readable modifier names (e.g. "Ctrl+K", "Ctrl+Shift+O", "Shift+L").
func FormatShortcut(cmd, shift bool, key string) string {
	return FormatShortcutForOS(runtime.GOOS, cmd, shift, key)
}

// FormatShortcutForOS formats a keyboard shortcut for the specified GOOS.
func FormatShortcutForOS(goos string, cmd, shift bool, key string) string {
	if goos == "darwin" {
		var b strings.Builder
		if shift {
			b.WriteString("⇧")
		}
		if cmd {
			b.WriteString("⌘")
		}
		b.WriteString(key)
		return b.String()
	}
	parts := make([]string, 0, 3)
	if cmd {
		parts = append(parts, "Ctrl")
	}
	if shift {
		parts = append(parts, "Shift")
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

var (
	// Fluid Functionalism critically-damped traveling highlight springs matching VidBee's springs.ts:
	// spring.moderate (160ms, bounce 0, exit 120ms) and spring.fast (80ms, bounce 0, exit 60ms).
	SidebarSelectedTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 160 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Pose:         true,
		Opacity:      true,
		Colors:       true,
	}

	SidebarHoverTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 80 * time.Millisecond,
				Bounce:   0,
			},
			Oklab: true,
		},
		ExitDuration: 60 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Pose:         true,
		Opacity:      true,
		Colors:       true,
	}
)

// Shared Kubai Studio Oklab transitions.
var (
	NavTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	RowTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	ChevronRotateTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 180 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		},
		Pose: true,
	}
	DisclosureRevealTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 160 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		},
		Opacity: true,
		Pose:    true,
	}
)

// Colors captures the Kubai Studio light and dark semantic color palette.
type Colors struct {
	Dark       bool
	Appearance appearance.Style

	Canvas        s.Color // --background
	SidebarBg     s.Color // --sidebar
	SidebarBorder s.Color // --sidebar-border
	CardBg        s.Color // --card
	CardBorder    s.Color // --border
	TileSurface   s.Color // --surface
	MutedBg       s.Color // --muted / --secondary / --sidebar-accent
	HoverBg       s.Color // --surface-hover
	PressedBg     s.Color
	Hairline      s.Color

	TextPrimary   s.Color // --foreground
	TextSecondary s.Color // --muted-foreground
	TextMuted     s.Color
	IconMuted     s.Color

	// Monochrome solid primary actions (Kubai signature)
	PrimaryBg      s.Color // --primary
	PrimaryHover   s.Color
	PrimaryPressed s.Color
	PrimaryBorder  s.Color
	PrimaryText    s.Color // --primary-foreground

	// Raised secondary controls (buttons, selects)
	RaisedBg      s.Color
	RaisedHover   s.Color
	RaisedPressed s.Color
	RaisedBorder  s.Color

	// Recessed inputs / search wells
	WellBg          s.Color
	WellHoverBg     s.Color
	WellFocusBg     s.Color
	WellBorder      s.Color
	WellHoverBorder s.Color

	// Semantic & accent tokens
	Brand    s.Color // --brand (#5393FF)
	Positive s.Color // --positive (#00BB7F)
	Warning  s.Color // --warning / stars amber
	Danger   s.Color // --destructive
	Ring     s.Color // --ring
	Shadow   s.Color
}

// Kubai Studio accent colors for layered icons and status indicators.
var (
	AccentBlue   = theme.BrandBlue
	AccentViolet = s.Hex("#8B5CF6")
	AccentPink   = s.Hex("#EC4899")
	AccentOrange = s.Hex("#F97316")
	AccentAmber  = s.Hex("#F59E0B")
	AccentGreen  = s.Hex("#22C55E")
	AccentSlate  = s.Hex("#64748B")
	AccentCyan   = s.Hex("#06B6D4")
)

var (
	LightColors = Colors{
		Dark: false,

		Canvas:        s.Hex("#FFFFFF"),
		SidebarBg:     s.Hex("#FAFAFA"),
		SidebarBorder: s.Hex("#E5E5E5"),
		CardBg:        s.Hex("#FFFFFF"),
		CardBorder:    s.Hex("#E5E5E5"),
		TileSurface:   s.Hex("#F9F9F9"),
		MutedBg:       s.Hex("#F1F1F1"),
		HoverBg:       s.Hex("#F5F5F5"),
		PressedBg:     s.Hex("#EBEBEB"),
		Hairline:      s.Hex("#ECECEC"),

		TextPrimary:   s.Hex("#0A0A0A"),
		TextSecondary: s.Hex("#737373"),
		TextMuted:     s.Hex("#8E8E8E"),
		IconMuted:     s.Hex("#737373"),

		PrimaryBg:      s.Hex("#171717"),
		PrimaryHover:   s.Hex("#2C2C2C"),
		PrimaryPressed: s.Hex("#0A0A0A"),
		PrimaryBorder:  s.Hex("#070707"),
		PrimaryText:    s.Hex("#FAFAFA"),

		RaisedBg:      s.Hex("#FFFFFF"),
		RaisedHover:   s.Hex("#F7F7F7"),
		RaisedPressed: s.Hex("#EFEFEF"),
		RaisedBorder:  s.Hex("#D7D7D7"),

		WellBg:          s.Hex("#F5F5F5"),
		WellHoverBg:     s.Hex("#F0F0F0"),
		WellFocusBg:     s.Hex("#FFFFFF"),
		WellBorder:      s.Hex("#E5E5E5"),
		WellHoverBorder: s.Hex("#CCCCCC"),

		Brand:    theme.BrandBlue,
		Positive: s.Hex("#00BB7F"),
		Warning:  s.Hex("#D97706"),
		Danger:   s.Hex("#E40014"),
		Ring:     s.Hex("#A1A1A1"),
		Shadow:   s.RGBA(0, 0, 0, 0.06),
	}

	DarkColors = Colors{
		Dark: true,

		Canvas:        s.Hex("#0A0A0A"),
		SidebarBg:     s.Hex("#121212"),
		SidebarBorder: s.RGBA(255, 255, 255, 0.09),
		CardBg:        s.Hex("#171717"),
		CardBorder:    s.RGBA(255, 255, 255, 0.10),
		TileSurface:   s.Hex("#1D1D1D"),
		MutedBg:       s.Hex("#262626"),
		HoverBg:       s.Hex("#202020"),
		PressedBg:     s.Hex("#2C2C2C"),
		Hairline:      s.RGBA(255, 255, 255, 0.08),

		TextPrimary:   s.Hex("#FAFAFA"),
		TextSecondary: s.Hex("#A1A1A1"),
		TextMuted:     s.Hex("#737373"),
		IconMuted:     s.Hex("#A1A1A1"),

		PrimaryBg:      s.Hex("#EFEFEF"),
		PrimaryHover:   s.Hex("#FFFFFF"),
		PrimaryPressed: s.Hex("#DADADA"),
		PrimaryBorder:  s.Hex("#B7B7B7"),
		PrimaryText:    s.Hex("#171717"),

		RaisedBg:      s.Hex("#222222"),
		RaisedHover:   s.Hex("#2A2A2A"),
		RaisedPressed: s.Hex("#323232"),
		RaisedBorder:  s.Hex("#3D3D3D"),

		WellBg:          s.Hex("#111111"),
		WellHoverBg:     s.Hex("#181818"),
		WellFocusBg:     s.Hex("#1C1C1C"),
		WellBorder:      s.RGBA(255, 255, 255, 0.14),
		WellHoverBorder: s.RGBA(255, 255, 255, 0.24),

		Brand:    theme.BrandBlue,
		Positive: s.Hex("#00BB7F"),
		Warning:  s.Hex("#F59E0B"),
		Danger:   s.Hex("#FF6568"),
		Ring:     s.Hex("#737373"),
		Shadow:   s.RGBA(0, 0, 0, 0.40),
	}

	LightUITheme = &ui.Theme{
		Dark:            false,
		Background:      LightColors.Canvas,
		Surface:         LightColors.RaisedBg,
		SurfaceHover:    LightColors.RaisedHover,
		SurfacePressed:  LightColors.RaisedPressed,
		Border:          LightColors.CardBorder,
		BorderStrong:    LightColors.RaisedBorder,
		Text:            LightColors.TextPrimary,
		TextMuted:       LightColors.TextSecondary,
		Accent:          LightColors.Brand,
		AccentHover:     theme.BrandBlueDeep,
		AccentPressed:   theme.BrandBluePressed,
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#A1A1A1"),
		Danger:          LightColors.Danger,
		Warning:         s.Hex("#D97706"),
		Success:         LightColors.Positive,
		Selection:       LightColors.Brand.Alpha(0.22),
		Focus:           LightColors.Ring.Alpha(0.65),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(0, 0, 0, 0.20),
		ScrollbarWidth:  6,
		Inverse:         LightColors.PrimaryBg,
		InverseText:     LightColors.PrimaryText,
		Radius:          8,
		FontSize:        13,
		Spacing:         4,
	}

	DarkUITheme = &ui.Theme{
		Dark:            true,
		Background:      DarkColors.Canvas,
		Surface:         DarkColors.RaisedBg,
		SurfaceHover:    DarkColors.RaisedHover,
		SurfacePressed:  DarkColors.RaisedPressed,
		Border:          DarkColors.CardBorder,
		BorderStrong:    DarkColors.RaisedBorder,
		Text:            DarkColors.TextPrimary,
		TextMuted:       DarkColors.TextSecondary,
		Accent:          DarkColors.Brand,
		AccentHover:     theme.BrandBlueLight,
		AccentPressed:   theme.BrandBlueDeep,
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#525252"),
		Danger:          DarkColors.Danger,
		Warning:         s.Hex("#F59E0B"),
		Success:         DarkColors.Positive,
		Selection:       DarkColors.Brand.Alpha(0.32),
		Focus:           DarkColors.Ring.Alpha(0.70),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(255, 255, 255, 0.22),
		ScrollbarWidth:  6,
		Inverse:         DarkColors.PrimaryBg,
		InverseText:     DarkColors.PrimaryText,
		Radius:          8,
		FontSize:        13,
		Spacing:         4,
	}
)

// ResolveDark resolves whether dark mode is active for a user preference and OS setting.
func ResolveDark(pref config.Theme, systemDark bool) bool {
	switch pref {
	case config.ThemeLight:
		return false
	case config.ThemeSystem:
		return systemDark
	default:
		return true
	}
}

// ResolveColors returns the Kubai Studio color palette for the active theme preference.
func ResolveColors(pref config.Theme, systemDark bool) Colors {
	if ResolveDark(pref, systemDark) {
		return DarkColors
	}
	return LightColors
}

// ResolveTheme returns the MyGo *ui.Theme for the active theme preference.
func ResolveTheme(pref config.Theme, systemDark bool) *ui.Theme {
	if ResolveDark(pref, systemDark) {
		return DarkUITheme
	}
	return LightUITheme
}

// WindowButtonsTheme maps a config.Theme preference to mygo.ThemeSource for traffic lights.
func WindowButtonsTheme(pref config.Theme) mygo.ThemeSource {
	switch pref {
	case config.ThemeLight:
		return mygo.ThemeLight
	case config.ThemeSystem:
		return mygo.ThemeSystem
	default:
		return mygo.ThemeDark
	}
}

// MutedIconColor returns the Kubai muted icon color for light or dark mode.
func MutedIconColor(dark bool) s.Color {
	if dark {
		return DarkColors.IconMuted
	}
	return LightColors.IconMuted
}

// SubtleIconColor returns the Kubai subtle icon color for light or dark mode.
func SubtleIconColor(dark bool) s.Color {
	if dark {
		return DarkColors.TextMuted
	}
	return LightColors.TextMuted
}

// PrimaryIconColor returns the Kubai primary text/icon color for light or dark mode.
func PrimaryIconColor(dark bool) s.Color {
	if dark {
		return DarkColors.TextPrimary
	}
	return LightColors.TextPrimary
}

// LayeredIconView renders a genuine layered animated Kubai icon adapted to Light (Soft) and Dark (Color).
func LayeredIconView(ic *kubai.Icon, color s.Color, size float32, hoveredFn func() bool) ui.Element {
	if ic == nil {
		ic = kubai.Settings()
	}
	return ic.View(ui.Current(), kubai.Options{
		Size:  size,
		Color: color,
		VariantFn: func(dark bool) kubai.Variant {
			if dark {
				return kubai.Color
			}
			return kubai.Soft
		},
		Still:     hoveredFn != nil,
		HoveredFn: hoveredFn,
		NoShadow:  true,
	})
}

// LineIconView renders a crisp Kubai line icon.
func LineIconView(ic *line.Icon, size float32, strokeWidth float64, colorFn func(dark bool) s.Color) ui.Element {
	return LineIconVariantView(ic, line.Outline, size, strokeWidth, colorFn)
}

// LineFilledIconView renders a crisp Kubai line icon using its Fill variant.
func LineFilledIconView(ic *line.Icon, size float32, strokeWidth float64, colorFn func(dark bool) s.Color) ui.Element {
	return LineIconVariantView(ic, line.Fill, size, strokeWidth, colorFn)
}

// themeLineIcon changes only the glyph, leaving a focused input or button
// mounted while the skin changes.
func themeLineIcon(colors func() Colors, ic *line.Icon, size float32, stroke float64, color func(bool) s.Color) {
	ui.Dynamic(func() {
		a := colors().Appearance
		variant := line.Outline
		if a.IconStyle == "filled" {
			variant = line.Fill
		}
		LineIconVariantView(ic, variant, a.IconSize(size), stroke, color)
	})
}

// LineIconVariantView renders a crisp Kubai line icon in the requested variant.
func LineIconVariantView(ic *line.Icon, variant line.Variant, size float32, strokeWidth float64, colorFn func(dark bool) s.Color) ui.Element {
	if ic == nil {
		ic = line.Settings()
	}
	if strokeWidth <= 0 {
		strokeWidth = 1.65
	}
	return ic.View(ui.Current(), line.Options{
		Size:        size,
		Variant:     variant,
		StrokeWidth: strokeWidth,
		ColorFn:     colorFn,
		Still:       true,
	})
}

// InputStyle styles a text input with BeePlayer's borderless frosted input well.
func InputStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(6, 12),
		s.Radius(10),
		s.BorderWidth(0),
		s.FontSize(13),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.PlaceholderColor(sc.TextMuted),
				s.CaretColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active)),
				sc.Appearance.Control("input", 36, 12, 10, 13),
				ui.Animate(sc.Appearance.Transition(RowTransition)),
			)
		}),
	)
}

// PillSurfaceColors returns the unified resting, hover, and active/open fill colors
// for BeePlayer's borderless capsule controls (search inputs, select triggers, and
// adjacent circular/pill toolbar buttons) so sibling controls share one cohesive surface.
func PillSurfaceColors(sc Colors) (bg, hover, active s.Color) {
	if sc.Dark {
		return sc.MutedBg, s.Hex("#303030"), s.Hex("#383838")
	}
	return sc.MutedBg, s.Hex("#E7E7E7"), s.Hex("#DFDFDF")
}

// SelectStyle styles a Select control with BeePlayer's unified borderless tvOS frosted pill finish.
func SelectStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(0, 14),
		s.Radius(18),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Focused(s.Background(active), s.Scale(1.03)),
				sc.Appearance.Control("input", 36, 14, 18, 13),
				ui.Animate(sc.Appearance.Transition(RowTransition)),
			)
		}),
	)
}

// SecondaryBtnStyle styles a secondary action button with BeePlayer's borderless frosted capsule.
func SecondaryBtnStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 16),
		s.Radius(9999),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Medium),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hover)),
				s.Pressed(s.Background(active)),
				s.Focused(s.Background(active), s.Scale(1.03)),
				s.Disabled(s.Opacity(0.42)),
				sc.Appearance.Control("button", 34, 16, 17, 13),
				ui.Animate(sc.Appearance.Transition(RowTransition)),
			)
		}),
	)
}

// PrimaryBtnStyle styles a primary button with BeePlayer's solid monochrome borderless capsule.
func PrimaryBtnStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 18),
		s.Radius(9999),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Semibold),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.PrimaryBg),
				s.TextColor(sc.PrimaryText),
				s.Hover(s.Background(sc.PrimaryHover)),
				s.Pressed(s.Background(sc.PrimaryPressed)),
				s.Focused(s.Background(sc.PrimaryHover), s.Scale(1.03)),
				s.Disabled(s.Opacity(0.42)),
				sc.Appearance.Control("button", 34, 18, 17, 13),
				ui.Animate(sc.Appearance.Transition(RowTransition)),
			)
		}),
	)
}

// DangerBtnStyle styles a calm tinted destructive borderless capsule button.
func DangerBtnStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 16),
		s.Radius(9999),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Medium),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.Danger.Alpha(0.13)),
				s.TextColor(sc.Danger),
				s.Hover(s.Background(sc.Danger.Alpha(0.20))),
				s.Pressed(s.Background(sc.Danger.Alpha(0.26))),
				s.Focused(s.Background(sc.Danger.Alpha(0.22)), s.Scale(1.03)),
				s.Disabled(s.Opacity(0.42)),
			)
		}),
	)
}

// DangerSolidBtnStyle styles a high-emphasis solid destructive confirmation capsule button.
func DangerSolidBtnStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 18),
		s.Radius(9999),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Semibold),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.Danger),
				s.TextColor(s.Hex("#FFFFFF")),
				s.Hover(s.Background(sc.Danger.Alpha(0.88))),
				s.Pressed(s.Background(sc.Danger.Alpha(0.78))),
				s.Focused(s.Background(sc.Danger.Alpha(0.90)), s.Scale(1.03)),
				s.Disabled(s.Opacity(0.42)),
			)
		}),
	)
}

// GhostBtnStyle styles a transparent borderless capsule button that reveals a subtle fill on hover/focus.
func GhostBtnStyle(colors func() Colors) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(0, 14),
		s.Radius(9999),
		s.BorderWidth(0),
		s.FontSize(13),
		s.FontWeight(s.Medium),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			sc := colors()
			_, hover, active := PillSurfaceColors(sc)
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(hover), s.TextColor(sc.TextPrimary)),
				s.Pressed(s.Background(active), s.TextColor(sc.TextPrimary)),
				s.Focused(s.Background(hover), s.TextColor(sc.TextPrimary), s.Scale(1.03)),
				s.Disabled(s.Opacity(0.42)),
				sc.Appearance.Control("button", 34, 14, 17, 13),
				ui.Animate(sc.Appearance.Transition(RowTransition)),
			)
		}),
	)
}

// BadgeStyle styles a badge pill with Kubai's calm tone treatment and tabular numerals.
func BadgeStyle(colors func() Colors, tone string) s.Attr {
	return s.Of(
		s.Height(22),
		s.Padding(0, 8),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.FontSize(11.5),
		s.FontWeight(s.Medium),
		s.FontFeatures("tnum"),
		s.Dynamic(func() s.Attr {
			sc := colors()
			switch tone {
			case "brand":
				return s.Of(s.Background(sc.Brand.Alpha(0.14)), s.TextColor(sc.Brand))
			case "positive":
				return s.Of(s.Background(sc.Positive.Alpha(0.14)), s.TextColor(sc.Positive))
			case "warning":
				return s.Of(s.Background(sc.Warning.Alpha(0.14)), s.TextColor(sc.Warning))
			case "danger":
				return s.Of(s.Background(sc.Danger.Alpha(0.14)), s.TextColor(sc.Danger))
			default:
				return s.Of(s.Background(sc.MutedBg), s.TextColor(sc.TextSecondary))
			}
		}),
	)
}

// PillBtnStyle styles a quiet borderless filter or toggle pill button.
func PillBtnStyle(colors func() Colors, active func() bool) s.Attr {
	colors = ensureStudioColors(colors)
	return s.Of(
		s.Height(30),
		s.Padding(0, 12),
		s.Radius(9999),
		s.BorderWidth(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active != nil && active() {
				return s.Of(
					s.Background(sc.PrimaryBg),
					s.TextColor(sc.PrimaryText),
					ui.Animate(sc.Appearance.Transition(RowTransition)),
				)
			}
			bg, hover, _ := PillSurfaceColors(sc)
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextSecondary),
				s.Hover(s.Background(hover), s.TextColor(sc.TextPrimary)),
				s.Focused(s.Background(hover), s.TextColor(sc.TextPrimary), s.Scale(1.03)),
				sc.Appearance.Control("button", 30, 12, 15, 12.5),
				ui.Animate(sc.Appearance.Transition(RowTransition)),
			)
		}),
	)
}
