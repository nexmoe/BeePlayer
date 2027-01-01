package studio

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BigScreenFocusTransition is the shared Apple TV-style spring transition for
// 10-foot focus lift, ring, shadow, and high-contrast pill transitions.
var BigScreenFocusTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 150 * time.Millisecond,
			Bounce:   0.08,
		},
		Oklab: true,
	},
	Colors: true,
	Shadow: true,
	Pose:   true,
}

// BigScreenDrawerTransition drives the TV sidebar drawer surface gliding in
// and out when entering or leaving the sidebar rail.
var BigScreenDrawerTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 220 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	ExitDuration: 150 * time.Millisecond,
	ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
	Pose:         true,
	Colors:       true,
	Shadow:       true,
	Opacity:      true,
}

// BigScreenDrawerLabelTransition fades and slides TV sidebar item labels in and
// out as the drawer expands or collapses.
var BigScreenDrawerLabelTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 180 * time.Millisecond,
		Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
	},
	ExitDuration: 110 * time.Millisecond,
	ExitEase:     ui.EaseOut,
	Opacity:      true,
	Pose:         true,
}

// BigScreenPageTransition smoothly reveals a destination or tab view in Big Screen mode.
var BigScreenPageTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 220 * time.Millisecond,
		Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		Oklab:    true,
	},
	Opacity: true,
	Pose:    true,
}

// BigScreenOverlayTransition animates full-screen and floating Big Screen overlays
// such as TV Search and the floating glyph legend bar.
var BigScreenOverlayTransition = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 220 * time.Millisecond,
			Bounce:   0,
		},
		Oklab: true,
	},
	ExitDuration: 150 * time.Millisecond,
	ExitEase:     ui.CubicBezier(0.32, 0.72, 0, 1),
	Opacity:      true,
	Pose:         true,
}

var bigScreenFocusRingTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 130 * time.Millisecond,
		Ease:     ui.EaseOut,
	},
	Opacity: true,
}

// TypeTokens defines the semantic typography ramp in points (pt).
// In Big Screen mode, zero readable text is permitted below 14pt.
type TypeTokens struct {
	DisplayHero  float32 // Hero & Detail main display titles
	PageTitle    float32 // Library / Sources / Downloads / Settings headings
	SectionTitle float32 // Shelf section titles ("Continue Watching", "Featured", etc.)
	CardTitle    float32 // Poster / episode / continue / spotlight / video / catalog titles
	Body         float32 // Hero overview, descriptions, search input, general body text
	Control      float32 // Buttons, Play CTA, Sliding Tabs, "View All", Segmented controls
	Meta         float32 // Card subtitles, year/rating/duration, counts, episode subtitles
	Badge        float32 // 4K/DV/HDR/episode/status badges & keycap legends
}

// SpaceTokens defines the spacing rhythm and the single horizontal alignment axis.
type SpaceTokens struct {
	PagePadX         float32 // THE SINGLE horizontal alignment axis across every screen
	OverscanPadY     float32 // Top/bottom overscan breathing room
	SectionGap       float32 // Vertical gap between major sections
	ShelfHeaderGap   float32 // Gap between a section heading and its shelf/grid
	CardGap          float32 // Horizontal gap between cards in a shelf
	GridGap          float32 // Horizontal & vertical gap between cards in a grid
	ShelfBleedTop    float32 // Vertical shadow/lift bleed above a horizontal shelf
	ShelfBleedBottom float32 // Vertical shadow/lift bleed below a horizontal shelf (< SectionGap)
}

// RailTokens defines the translucent sidebar icon rail metrics.
// Width is fixed so focusing a rail item NEVER shifts the page layout.
type RailTokens struct {
	Width           float32
	TileSize        float32
	IconSize        float32
	Radius          float32
	Gap             float32
	FooterPadBottom float32
	TooltipFontSize float32
}

// ChromeTokens defines header, search, tabs, buttons, and interactive row sizing.
type ChromeTokens struct {
	HeaderHeight       float32
	CircleBtnSize      float32
	CircleBtnIcon      float32
	SearchHeight       float32
	SearchWidth        float32
	TabPlatterHeight   float32
	TabPillHeight      float32
	TabPillPadX        float32
	UnderlineTabHeight float32
	UnderlineTabGap    float32
	CTAHeight          float32
	RowMinHeight       float32
}

// CardTokens defines poster, widescreen video, spotlight, and hero card proportions.
type CardTokens struct {
	PosterWidth        float32
	VideoWidth         float32
	SpotlightActiveW   float32
	SpotlightInactiveW float32
	SpotlightH         float32
	SpotlightStripH    float32
	HeroEditorialMinH  float32
	Radius             float32
}

// FocusTokens defines 10-foot focus visuals and elevation.
type FocusTokens struct {
	RingWidth   float32
	LiftY       float32
	ShadowY     float32
	ShadowBlur  float32
	ShadowAlpha float32
}

// OSCTokens defines 10-foot player On-Screen Controller metrics.
type OSCTokens struct {
	PlayBtnSize     float32
	BtnSize         float32
	TimeFontSize    float32
	ChapterFontSize float32
	ScrubberIdleH   float32
	ScrubberFocusH  float32
	PadX            float32
	PadBottom       float32
}

// SettingsTokens defines 10-foot Settings window typography, sidebar, and row metrics.
type SettingsTokens struct {
	SidebarWidth      float32
	PageTitleFontSize float32
	SectionFontSize   float32
	TitleFontSize     float32
	DescFontSize      float32
	RowMinHeight      float32
	RowPadV           float32
	PadX              float32
	PadY              float32
}

// GlyphPillTokens defines the floating bottom-right controller/remote glyph legend pill.
type GlyphPillTokens struct {
	KeySize       float32
	Height        float32
	KeyFontSize   float32
	LabelFontSize float32
	PadX          float32
	Right         float32
	Bottom        float32
}

// TVPromptInset leaves room for the floating key hints and a focus ring.
// Use it inside scrolling content, never to shorten the viewport.
func TVPromptInset() float32 {
	gp := BigScreenLayoutTokens(0).GlyphPill
	return gp.Height + gp.Bottom + 8
}

// LayoutTokens is the single source of truth for BeePlayer's Desktop and 10-Foot Big Screen
// design token systems across welcome, mainwin, and settings.
type LayoutTokens struct {
	BigScreen bool
	Type      TypeTokens
	Space     SpaceTokens
	Rail      RailTokens
	Chrome    ChromeTokens
	Card      CardTokens
	Focus     FocusTokens
	OSC       OSCTokens
	Settings  SettingsTokens
	GlyphPill GlyphPillTokens
}

// DesktopLayoutTokens returns the standard desktop design tokens.
func DesktopLayoutTokens() LayoutTokens {
	return LayoutTokens{
		BigScreen: false,
		Type: TypeTokens{
			DisplayHero:  40,
			PageTitle:    24,
			SectionTitle: 19.5,
			CardTitle:    13,
			Body:         13.5,
			Control:      14,
			Meta:         12,
			Badge:        10.5,
		},
		Space: SpaceTokens{
			PagePadX:         ContentPadX, // 28
			OverscanPadY:     0,
			SectionGap:       32,
			ShelfHeaderGap:   14,
			CardGap:          16,
			GridGap:          16,
			ShelfBleedTop:    28,
			ShelfBleedBottom: 52,
		},
		Rail: RailTokens{
			Width:           80,
			TileSize:        48,
			IconSize:        20,
			Radius:          9999,
			Gap:             8,
			FooterPadBottom: 16,
			TooltipFontSize: 12.5,
		},
		Chrome: ChromeTokens{
			HeaderHeight:       40,
			CircleBtnSize:      36,
			CircleBtnIcon:      16,
			SearchHeight:       36,
			SearchWidth:        256,
			TabPlatterHeight:   38,
			TabPillHeight:      30,
			TabPillPadX:        14,
			UnderlineTabHeight: 40,
			UnderlineTabGap:    24,
			CTAHeight:          44,
			RowMinHeight:       46,
		},
		Card: CardTokens{
			PosterWidth:        148,
			VideoWidth:         224,
			SpotlightActiveW:   395,
			SpotlightInactiveW: 148,
			SpotlightH:         222,
			SpotlightStripH:    232,
			HeroEditorialMinH:  148,
			Radius:             12,
		},
		Focus: FocusTokens{
			RingWidth:   1,
			LiftY:       0,
			ShadowY:     8,
			ShadowBlur:  22,
			ShadowAlpha: 0.24,
		},
		OSC: OSCTokens{
			PlayBtnSize:     44,
			BtnSize:         34,
			TimeFontSize:    13,
			ChapterFontSize: 13,
			ScrubberIdleH:   4,
			ScrubberFocusH:  6,
			PadX:            20,
			PadBottom:       16,
		},
		Settings: SettingsTokens{
			SidebarWidth:      SidebarWidth, // 236
			PageTitleFontSize: 20,
			SectionFontSize:   14,
			TitleFontSize:     13,
			DescFontSize:      11.5,
			RowMinHeight:      46,
			RowPadV:           10,
			PadX:              ContentPadX, // 28
			PadY:              0,
		},
		GlyphPill: GlyphPillTokens{
			Height:        32,
			KeyFontSize:   12,
			LabelFontSize: 12,
			PadX:          12,
			Right:         20,
			Bottom:        14,
		},
	}
}

// BigScreenLayoutTokens returns the dedicated 10-foot (2.5–3m couch viewing)
// design token system inspired by Apple tvOS HIG.
func BigScreenLayoutTokens(viewportW float32) LayoutTokens {
	const (
		railW   float32 = 120
		padX    float32 = 48
		cardGap float32 = 24
	)

	if viewportW <= 0 {
		viewportW = tvReferenceWidth
	}
	// Fit five columns on a standard TV. Round down so the grid still
	// fits all five tracks at fractional host scaling factors.
	avail := viewportW - railW - 2*padX
	posterW := min(248, max(212, float32(math.Floor(float64((avail-4*cardGap)/5)))))

	spotlightH := posterW * 1.5
	spotlightActiveW := float32(math.Round(float64(spotlightH) * 16.0 / 9.0))

	return LayoutTokens{
		BigScreen: true,
		Type: TypeTokens{
			DisplayHero:  60,
			PageTitle:    38,
			SectionTitle: 30,
			CardTitle:    23,
			Body:         21,
			Control:      21,
			Meta:         18,
			Badge:        16,
		},
		Space: SpaceTokens{
			PagePadX:         padX, // 48 — single alignment axis
			OverscanPadY:     24,
			SectionGap:       42,
			ShelfHeaderGap:   18,
			CardGap:          cardGap, // 24
			GridGap:          24,
			ShelfBleedTop:    16,
			ShelfBleedBottom: 28,
		},
		Rail: RailTokens{
			Width:           railW,
			TileSize:        72,
			IconSize:        36,
			Radius:          9999,
			Gap:             10,
			FooterPadBottom: 24,
			TooltipFontSize: 23,
		},
		Chrome: ChromeTokens{
			HeaderHeight:       68,
			CircleBtnSize:      58,
			CircleBtnIcon:      28,
			SearchHeight:       58,
			SearchWidth:        314,
			TabPlatterHeight:   60,
			TabPillHeight:      50,
			TabPillPadX:        18,
			UnderlineTabHeight: 58,
			UnderlineTabGap:    8,
			CTAHeight:          64,
			RowMinHeight:       72,
		},
		Card: CardTokens{
			PosterWidth:        posterW,
			VideoWidth:         376,
			SpotlightActiveW:   spotlightActiveW,
			SpotlightInactiveW: posterW,
			SpotlightH:         spotlightH,
			SpotlightStripH:    spotlightH + 36,
			HeroEditorialMinH:  210,
			Radius:             14,
		},
		Focus: FocusTokens{
			RingWidth:   3,
			LiftY:       -4,
			ShadowY:     16,
			ShadowBlur:  38,
			ShadowAlpha: 0.58,
		},
		OSC: OSCTokens{
			PlayBtnSize:     66,
			BtnSize:         52,
			TimeFontSize:    21,
			ChapterFontSize: 19,
			ScrubberIdleH:   6,
			ScrubberFocusH:  11,
			PadX:            padX,
			PadBottom:       34,
		},
		Settings: SettingsTokens{
			SidebarWidth:      318,
			PageTitleFontSize: 38,
			SectionFontSize:   26,
			TitleFontSize:     22,
			DescFontSize:      18,
			RowMinHeight:      64,
			RowPadV:           16,
			PadX:              48,
			PadY:              24,
		},
		GlyphPill: GlyphPillTokens{
			KeySize:       30,
			Height:        50,
			KeyFontSize:   15,
			LabelFontSize: 16,
			PadX:          18,
			Right:         40,
			Bottom:        24,
		},
	}
}

// ResolveLayoutTokens returns the active LayoutTokens for either Desktop or 10-Foot Big Screen mode.
func ResolveLayoutTokens(bigScreen bool, viewportW float32) LayoutTokens {
	if !bigScreen {
		return DesktopLayoutTokens()
	}
	return BigScreenLayoutTokens(viewportW)
}

// BigScreenFocusRingOverlayWidth is the crisp border thickness drawn by the
// single PassThrough focus ring overlay on 10-foot media cards.
const BigScreenFocusRingOverlayWidth float32 = 3
const BigScreenFocusScale float32 = 1.04

// SuppressFocusRingTheme returns a shallow copy of base with Focus set to
// s.Transparent when bigScreen is true, so MyGo's built-in automatic focus ring
// never stacks on top of custom 10-foot focus visuals. Returns base unchanged
// in desktop mode.
func SuppressFocusRingTheme(base *ui.Theme, bigScreen bool) *ui.Theme {
	if !bigScreen || base == nil {
		return base
	}
	cp := *base
	cp.Focus = s.Transparent
	return &cp
}

// RenderBigScreenFocusRingOverlay renders ONE single crisp PassThrough rounded
// focus ring overlay flush with the outer edge of a card artwork container.
// Keeping BorderWidth(0) on the Overflow(Clip) thumbnail box lets artwork and
// bottom progress bars bleed 100% edge-to-edge with zero inner dark gap/ring.
func RenderBigScreenFocusRingOverlay(visible func() bool, radius func() float32, colors func() Colors) {
	ui.Show(visible, func() {
		ui.Box().
			Role(ui.RoleNone).
			Label("BigScreen Focus Ring Overlay").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Insets(0),
				s.ZIndex(6),
				s.BorderWidth(BigScreenFocusRingOverlayWidth),
				ui.Animate(bigScreenFocusRingTransition),
				s.Enter(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					r := float32(14)
					if radius != nil {
						r = radius()
					}
					sc := DarkColors
					if colors != nil {
						sc = colors()
					}
					return s.Of(
						s.Radius(r),
						s.BorderColor(BigScreenFocusRingColor(sc)),
					)
				}),
			)
	})
}

// BigScreenFocusCardLiftAttr enlarges the artwork within the shelf bleed.
func BigScreenFocusCardLiftAttr(tk LayoutTokens, focused bool) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	if !focused {
		return s.Of(s.Y(0), s.Scale(1))
	}
	return s.Of(s.Y(tk.Focus.LiftY), s.Scale(BigScreenFocusScale))
}

// BigScreenFocusRingColor returns the crisp luminous focus ring color for 10-foot viewing.
func BigScreenFocusRingColor(sc Colors) s.Color {
	if !sc.Dark {
		return sc.Brand.Alpha(0.88)
	}
	return s.RGBA(255, 255, 255, 1)
}

// BigScreenFocusShadow returns the deep clean ambient cinema elevation shadow
// used on focused 10-foot card surfaces (zero muddy white halo).
func BigScreenFocusShadow(sc Colors, tk LayoutTokens) s.Attr {
	if !sc.Dark {
		return s.Shadow(
			s.BoxShadow{Y: tk.Focus.ShadowY * 0.75, Blur: tk.Focus.ShadowBlur * 0.75, Color: s.RGBA(15, 23, 42, 0.22)},
		)
	}
	return s.Shadow(
		s.BoxShadow{Y: tk.Focus.ShadowY, Blur: tk.Focus.ShadowBlur, Color: s.RGBA(0, 0, 0, tk.Focus.ShadowAlpha)},
	)
}

// BigScreenFocusCardActiveAttrs returns the unwrapped focus ring, vertical lift, and
// ambient cinema shadow attributes for cards whose focus state is tracked via a signal.
func BigScreenFocusCardActiveAttrs(sc Colors, tk LayoutTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	return s.Of(
		s.BorderWidth(tk.Focus.RingWidth),
		s.BorderColor(BigScreenFocusRingColor(sc)),
		s.Y(tk.Focus.LiftY),
		BigScreenFocusShadow(sc, tk),
	)
}

// BigScreenFocusCardAttr returns the Apple TV-style focus ring, vertical lift, and
// deep ambient cinema shadow wrapped in s.Focused(...) for interactive cards.
func BigScreenFocusCardAttr(sc Colors, tk LayoutTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	return s.Focused(BigScreenFocusCardActiveAttrs(sc, tk))
}

// BigScreenFocusPillActiveAttrs returns the unwrapped luminous frosted glass elevation
// attributes for focused buttons, tabs, and action rows in Big Screen mode.
// Preserves full icon & label contrast in both dark and light themes without inverting
// dark buttons to stark opaque white.
func BigScreenFocusPillActiveAttrs(sc Colors, tk LayoutTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	if !sc.Dark {
		return s.Of(
			s.Background(sc.Brand.Alpha(0.14)),
			s.TextColor(sc.TextPrimary),
			s.BorderWidth(tk.Focus.RingWidth),
			s.BorderColor(sc.Brand),
			s.Y(-1.5),
			s.Scale(1.025),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(15, 23, 42, 0.14)}),
		)
	}
	return s.Of(
		s.Background(s.RGBA(255, 255, 255, 0.22)),
		s.TextColor(s.Hex("#FFFFFF")),
		s.BorderWidth(tk.Focus.RingWidth),
		s.BorderColor(s.RGBA(255, 255, 255, 0.72)),
		s.Y(-1.5),
		s.Scale(1.025),
		s.Shadow(s.BoxShadow{Y: 8, Blur: 22, Color: s.RGBA(0, 0, 0, 0.42)}),
	)
}

// BigScreenFocusPillAttr returns the luminous frosted glass elevation treatment
// wrapped in s.Focused(...) for focused buttons, tabs, and action rows in Big Screen mode.
func BigScreenFocusPillAttr(sc Colors, tk LayoutTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	return s.Focused(BigScreenFocusPillActiveAttrs(sc, tk))
}

// Header controls scale in place so focus never shifts the row's centerline.
func BigScreenHeaderFocusAttr(sc Colors, tk LayoutTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	return s.Focused(BigScreenFocusPillActiveAttrs(sc, tk), s.Y(0))
}

// BigScreenFocusPrimaryCTAAttr returns the focused elevation treatment for already-solid
// primary CTAs (such as the Detail Play CTA) in Big Screen mode: instead of drawing a
// redundant border on an already-solid surface, it applies a refined luminous halo shadow,
// upward lift, and subtle scale.
func BigScreenFocusPrimaryCTAAttr(sc Colors, tk LayoutTokens) s.Attr {
	if !tk.BigScreen {
		return s.Attr{}
	}
	ambient := s.RGBA(0, 0, 0, 0.48)
	if !sc.Dark {
		ambient = s.RGBA(15, 23, 42, 0.24)
	}
	return s.Focused(
		s.Y(-2),
		s.Scale(BigScreenFocusScale),
		s.Shadow(
			s.BoxShadow{Y: 10, Blur: 28, Color: ambient},
			s.BoxShadow{Y: 0, Blur: 20, Color: sc.Brand.Alpha(0.45)},
		),
	)
}
