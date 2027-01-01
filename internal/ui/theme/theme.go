package theme

import (
	"slices"
	"sync"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
)

// Palette defines semantic player colors for dark and light themes.
type Palette struct {
	Appearance        appearance.Style
	WindowBg          s.Color
	SurfaceBg         s.Color
	ElevatedBg        s.Color
	ControlBg         s.Color
	ControlHoverBg    s.Color
	BorderSubtle      s.Color
	BorderStrong      s.Color
	TextPrimary       s.Color
	TextSecondary     s.Color
	TextMuted         s.Color
	Accent            s.Color
	AccentText        s.Color
	Danger            s.Color
	SliderTrack       s.Color
	SliderFill        s.Color
	SliderBuffer      s.Color
	SliderABLoop      s.Color
	ScrimTop          s.Color
	ScrimBottom       s.Color
	GlassTint         s.Color
	SidebarFallbackBg s.Color
	OSDFallbackBg     s.Color
}

// Canonical Kubai Brand Blue accent tokens shared across Settings, MainWindow,
// popovers, sidebar, Music Mode, Inspector, and auxiliary windows.
var (
	BrandBlue        = s.Hex("#5393FF") // Primary Brand Blue (RGB 83, 147, 255)
	BrandBlueLight   = s.Hex("#6BA4FF") // Dark Accent Hover / Bright Blue (RGB 107, 164, 255)
	BrandBlueDeep    = s.Hex("#3B82F6") // Light Accent Hover / Deeper Blue (RGB 59, 130, 246)
	BrandBluePressed = s.Hex("#2563EB") // Pressed Blue (RGB 37, 99, 235)
)

var (
	Dark = Palette{
		WindowBg:          s.RGB(18, 18, 20),
		SurfaceBg:         s.RGB(28, 28, 30),
		ElevatedBg:        s.RGB(38, 38, 42),
		ControlBg:         s.RGBA(255, 255, 255, 0.08),
		ControlHoverBg:    s.RGBA(255, 255, 255, 0.16),
		BorderSubtle:      s.RGBA(255, 255, 255, 0.10),
		BorderStrong:      s.RGBA(255, 255, 255, 0.22),
		TextPrimary:       s.RGBA(255, 255, 255, 0.94),
		TextSecondary:     s.RGBA(255, 255, 255, 0.68),
		TextMuted:         s.RGBA(255, 255, 255, 0.44),
		Accent:            BrandBlue,
		AccentText:        s.RGB(255, 255, 255),
		Danger:            s.RGB(255, 69, 58),
		SliderTrack:       s.RGBA(255, 255, 255, 0.22),
		SliderFill:        s.RGBA(255, 255, 255, 0.92),
		SliderBuffer:      s.RGBA(255, 255, 255, 0.36),
		SliderABLoop:      BrandBlue.Alpha(0.80),
		ScrimTop:          s.RGBA(0, 0, 0, 0.55),
		ScrimBottom:       s.RGBA(0, 0, 0, 0.65),
		GlassTint:         s.RGBA(28, 28, 32, 0.28),
		SidebarFallbackBg: s.RGBA(24, 24, 28, 0.86),
		OSDFallbackBg:     s.RGBA(22, 22, 26, 0.78),
	}

	Light = Palette{
		WindowBg:          s.RGB(245, 245, 247),
		SurfaceBg:         s.RGB(255, 255, 255),
		ElevatedBg:        s.RGB(242, 242, 246),
		ControlBg:         s.RGBA(0, 0, 0, 0.05),
		ControlHoverBg:    s.RGBA(0, 0, 0, 0.10),
		BorderSubtle:      s.RGBA(0, 0, 0, 0.09),
		BorderStrong:      s.RGBA(0, 0, 0, 0.20),
		TextPrimary:       s.RGBA(0, 0, 0, 0.90),
		TextSecondary:     s.RGBA(0, 0, 0, 0.62),
		TextMuted:         s.RGBA(0, 0, 0, 0.42),
		Accent:            BrandBlue,
		AccentText:        s.RGB(255, 255, 255),
		Danger:            s.RGB(255, 59, 48),
		SliderTrack:       s.RGBA(0, 0, 0, 0.18),
		SliderFill:        s.RGBA(0, 0, 0, 0.82),
		SliderBuffer:      s.RGBA(0, 0, 0, 0.30),
		SliderABLoop:      BrandBlue.Alpha(0.75),
		ScrimTop:          s.RGBA(0, 0, 0, 0.40),
		ScrimBottom:       s.RGBA(0, 0, 0, 0.50),
		GlassTint:         s.RGBA(255, 255, 255, 0.34),
		SidebarFallbackBg: s.RGBA(246, 246, 250, 0.88),
		OSDFallbackBg:     s.RGBA(242, 242, 247, 0.84),
	}
)

// ResolvePalette selects Dark or Light based on user theme preference and OS dark mode.
func ResolvePalette(pref config.Theme, systemDark bool) Palette {
	switch pref {
	case config.ThemeLight:
		return Light
	case config.ThemeSystem:
		if !systemDark {
			return Light
		}
		return Dark
	default:
		return Dark
	}
}

// SurfaceMaterial returns either cross-platform Liquid Glass (glass.Glass) or frosted Blur
// depending on the user's LiquidGlass preference for OSC / OSD / Sidebar.
func SurfaceMaterial(useLiquidGlass bool, clearOverVideo bool, tint s.Color) ui.Material {
	if useLiquidGlass {
		st := glass.Regular
		if clearOverVideo {
			st = glass.Clear
		}
		return glass.Glass{
			Interactive: true,
			Native:      true,
			Style:       st,
			Tint:        tint,
			Clarity:     0.25,
		}
	}
	return glass.Blur{Radius: 18}
}

// InteractiveGlassMaterial returns interactive Liquid Glass for floating pills / buttons.
func InteractiveGlassMaterial(useLiquidGlass bool, tint s.Color) ui.Material {
	if useLiquidGlass {
		return glass.Glass{
			Native:      true,
			Style:       glass.Regular,
			Tint:        tint,
			Interactive: true,
		}
	}
	return glass.Blur{Radius: 14}
}

// PopupGlassMaterial refracts the window's artwork and controls behind a floating panel.
func PopupGlassMaterial(tint s.Color) ui.Material {
	return popupGlass{Style: glass.Regular, Tint: tint, Clarity: 0.22}
}

// StyledMaterial selects a skin's native surface treatment. Callers provide
// the opaque background for solid surfaces and their default material for auto.
func StyledMaterial(style appearance.Style, fallback ui.Material, tint s.Color) ui.Material {
	switch style.Material {
	case "solid":
		return nil
	case "blur":
		return glass.Blur{Radius: 18}
	case "glass":
		return PopupGlassMaterial(tint)
	default:
		return fallback
	}
}

type popupGlass glass.Glass

func (g popupGlass) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if p.Preferences().ReduceTransparency && g.Tint.A > 0 {
		// MyGo blends the tint into its reduced-transparency fill, including
		// the tint's alpha. Use an opaque tint so that fill stays opaque.
		g.Tint.A = 255
	}
	glass.Glass(g).PaintMaterial(p, box, radii)
}

// Metrics scales spacing and radii consistently for standard vs compact UI mode.
type Metrics struct {
	Compact         bool
	OSCFloatingW    float32
	OSCFloatingH    float32
	OSCRadius       float32
	SidebarDefaultW float32
	SidebarMinW     float32
	SidebarMaxW     float32
	ButtonSize      float32
	ToolbarBtnW     float32
	FontSmall       float32
	FontBody        float32
	FontTitle       float32
	RowHeight       float32
	PadSM           float32
	PadMD           float32
	PadLG           float32
}

// ResolveMetrics returns standard or compact player layout metrics.
func ResolveMetrics(compact bool) Metrics {
	if compact {
		return Metrics{
			Compact:         true,
			OSCFloatingW:    400,
			OSCFloatingH:    60,
			OSCRadius:       14,
			SidebarDefaultW: 256,
			SidebarMinW:     220,
			SidebarMaxW:     440,
			ButtonSize:      22,
			ToolbarBtnW:     20,
			FontSmall:       11,
			FontBody:        12.5,
			FontTitle:       14,
			RowHeight:       26,
			PadSM:           6,
			PadMD:           10,
			PadLG:           14,
		}
	}
	return Metrics{
		Compact:         false,
		OSCFloatingW:    440,
		OSCFloatingH:    68,
		OSCRadius:       16,
		SidebarDefaultW: 280,
		SidebarMinW:     240,
		SidebarMaxW:     480,
		ButtonSize:      26,
		ToolbarBtnW:     24,
		FontSmall:       11.5,
		FontBody:        13,
		FontTitle:       15,
		RowHeight:       30,
		PadSM:           8,
		PadMD:           12,
		PadLG:           18,
	}
}

// Icon cache for crisp vector Kubai Line icons across all playback views and platforms.
var (
	iconMu          sync.RWMutex
	iconCache       = map[string]*ui.SVG{}
	filledIconCache = map[string]*ui.SVG{}
)

// LineStrokeWidth is the unified stroke width used by every Kubai Line icon
// across the playback window, popovers, OSD, and right sidebar.
const LineStrokeWidth = 1.85

// HasIcon reports whether name is explicitly registered in the playback icon registry
// (as opposed to falling back to a default placeholder icon).
func HasIcon(name string) bool {
	_, ok := iconCtors[name]
	return ok
}

// LineIcon returns the underlying Kubai Line icon descriptor for name.
func LineIcon(name string) *line.Icon {
	if ctor, ok := iconCtors[name]; ok {
		return ctor()
	}
	return line.Circle()
}

// IconNames returns a sorted slice of all registered playback icon keys.
func IconNames() []string {
	names := make([]string, 0, len(iconCtors))
	for k := range iconCtors {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// Icon returns a cached *ui.SVG rendered from Kubai Icons' Line (Outline) style
// for a named playback symbol (play, pause, volume, settings, playlist, etc.).
// When drawn with ui.Icon(theme.Icon(name)), MyGo tints the icon dynamically
// using the element's TextColor.
func Icon(name string) *ui.SVG {
	return cachedIcon(name, name == "star-filled")
}

// StyledIcon uses only built-in glyphs. Keep active-state symbols filled
// even in an outline skin so the selection remains visible.
func StyledIcon(name string, style appearance.Style) *ui.SVG {
	if !HasIcon(name) && name != "star-filled" {
		name = "circle"
	}
	return cachedIcon(name, style.IconStyle == "filled" || name == "star-filled")
}

func cachedIcon(name string, filled bool) *ui.SVG {
	cache := iconCache
	variant := line.Outline
	if filled {
		cache = filledIconCache
		variant = line.Fill
	}
	iconMu.RLock()
	if svg, ok := cache[name]; ok {
		iconMu.RUnlock()
		return svg
	}
	iconMu.RUnlock()

	ic := LineIcon(name)
	if name == "star-filled" {
		ic = line.Star()
	}
	parsed := ic.SVG(line.Options{Variant: variant, StrokeWidth: LineStrokeWidth}, false)

	iconMu.Lock()
	cache[name] = parsed
	iconMu.Unlock()
	return parsed
}

var iconCtors = map[string]func() *line.Icon{
	// Core transport & playback
	"play":         line.Play,
	"pause":        line.Pause,
	"backward":     line.Rewind,
	"forward":      line.FastForward,
	"prev":         line.SkipBack,
	"next":         line.SkipForward,
	"cinema-play":  line.Play,
	"cinema-pause": line.Pause,
	"cast":         line.Cast,

	// Volume & audio
	"volume":             line.Volume2,
	"volume-low":         line.Volume1,
	"volume-mute":        line.VolumeX,
	"cinema-volume":      line.Volume2,
	"cinema-volume-low":  line.Volume1,
	"cinema-volume-mute": line.VolumeX,
	"audio":              line.AudioLines,
	"cinema-audio":       line.AudioLines,
	"music":              line.Music,

	// Subtitles, settings, PiP, fullscreen, sidebar
	"subtitles":            line.Subtitles,
	"cinema-subtitles":     line.Subtitles,
	"settings":             line.Settings,
	"cinema-settings":      line.Settings,
	"pip":                  line.PictureInPicture,
	"cinema-pip":           line.PictureInPicture,
	"fullscreen":           line.Maximize,
	"exit-fs":              line.Minimize,
	"cinema-fullscreen":    line.Maximize,
	"cinema-exit-fs":       line.Minimize,
	"cinema-sidebar-right": line.PanelRight,
	"sidebar-right":        line.PanelRight,
	"sidebar":              line.PanelRight,

	// Playlist, chapters, plugins, media tools
	"playlist":   line.Playlist,
	"chapters":   line.BookOpen,
	"screenshot": line.Camera,
	"plugins":    line.Puzzle,
	"livetext":   line.ScanText,
	"pin":        line.Pin,
	"video":      line.Film,
	"layout":     line.LayoutPanelLeft,
	"network":    line.Globe,
	"control":    line.Mouse,
	"keybind":    line.Keyboard,
	"advanced":   line.Terminal,
	"utilities":  line.Wrench,
	"search":     line.Search,
	"crop":       line.Crop,
	"loop":       line.Repeat,
	"shuffle":    line.Shuffle,
	"menu":       line.Menu,
	"close":      line.CircleX,
	"rotate-cw":  line.RotateCw,
	"x":          line.X,
	"star":       line.Star,
	"git-branch": line.GitBranch,
	"plus":       line.Plus,
	"trash":      line.Trash,
	"folder":     line.Folder,
	"clock":      line.Clock,
	"info":       line.Info,
	"circle":     line.Circle,

	// Navigation, speed & hardware badges
	"arrow-up":      line.ArrowUp,
	"arrow-down":    line.ArrowDown,
	"chevron-right": line.ChevronRight,
	"chevron-left":  line.ChevronLeft,
	"chevron-up":    line.ChevronUp,
	"chevron-down":  line.ChevronDown,
	"check":         line.Check,
	"globe":         line.Globe,
	"speed":         line.Gauge,
	"cpu":           line.CPU,
}
