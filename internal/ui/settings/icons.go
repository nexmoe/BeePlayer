package settings

import (
	"image"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// Kubai studio icon accent palette from icons.kubai.design.
var (
	kubaiBlue   = theme.BrandBlue
	kubaiViolet = s.Hex("#8B5CF6")
	kubaiPink   = s.Hex("#EC4899")
	kubaiOrange = s.Hex("#F97316")
	kubaiAmber  = s.Hex("#F59E0B")
	kubaiGreen  = s.Hex("#22C55E")
	kubaiSlate  = s.Hex("#64748B")
)

type pageIconSpec struct {
	icon  func() *kubai.Icon
	color s.Color
}

var pageIconSpecs = map[string]pageIconSpec{
	"settings":     {icon: kubai.Settings, color: kubaiBlue},
	"library":      {icon: kubai.FolderOpen, color: kubaiAmber},
	"folder-open":  {icon: kubai.FolderOpen, color: kubaiAmber},
	"download":     {icon: kubai.Download, color: kubaiGreen},
	"sync":         {icon: kubai.Sync, color: kubaiBlue},
	"playback":     {icon: kubai.Play, color: kubaiViolet},
	"layout":       {icon: kubai.AppWindow, color: kubaiViolet},
	"video":        {icon: kubai.Film, color: kubaiPink},
	"audio":        {icon: kubai.Volume, color: kubaiOrange},
	"subtitles":    {icon: kubai.Subtitles, color: kubaiGreen},
	"storage":      {icon: kubai.Folder, color: kubaiOrange},
	"associations": {icon: kubai.Link, color: kubaiViolet},
	"network":      {icon: kubai.Globe, color: kubaiBlue},
	"ai":           {icon: kubai.Sparkles, color: kubaiViolet},
	"control":      {icon: kubai.Mouse, color: kubaiSlate},
	"keybind":      {icon: kubai.Keyboard, color: kubaiViolet},
	"advanced":     {icon: kubai.Sliders, color: kubaiOrange},
	"sliders":      {icon: kubai.Sliders, color: kubaiOrange},
	"plugins":      {icon: kubai.Puzzle, color: kubaiGreen},
	"utilities":    {icon: kubai.Wrench, color: kubaiSlate},
	"about":        {icon: kubai.Info, color: kubaiAmber},
	"search":       {icon: kubai.Search, color: kubaiBlue},
}

var lineIconCtors = map[string]func() *line.Icon{
	// 17 category fallbacks
	"settings":     line.Settings,
	"library":      line.FolderOpen,
	"playback":     line.Play,
	"layout":       line.AppWindow,
	"video":        line.Film,
	"audio":        line.Volume,
	"subtitles":    line.Subtitles,
	"storage":      line.Folder,
	"associations": line.Link,
	"network":      line.Globe,
	"ai":           line.Sparkles,
	"control":      line.Mouse,
	"keybind":      line.Keyboard,
	"advanced":     line.Sliders,
	"plugins":      line.Puzzle,
	"utilities":    line.Wrench,
	"about":        line.Info,

	// Navigation & disclosure
	"search":        line.Search,
	"x":             line.X,
	"circle-x":      line.CircleX,
	"chevron-right": line.ChevronRight,
	"chevron-down":  line.ChevronDown,
	"chevron-up":    line.ChevronUp,
	"chevron-left":  line.ChevronLeft,
	"external-link": line.ExternalLink,
	"link":          line.Link,
	"globe":         line.Globe,
	"git-branch":    line.GitBranch,
	"book-open":      line.BookOpen,
	"mail":           line.Mail,
	"message-square": line.MessageSquare,
	"share-2":        line.Share2,
	"play":           line.Play,
	"star":          line.Star,
	"copy":          line.Copy,
	"rotate-cw":     line.RotateCw,

	// Content row icons across all 11 settings pages
	"doc-play":       line.Play,
	"playpause-loop": line.Pause,
	"windows-multi":  line.Sidebar,
	"window-close":   line.CircleX,
	"window-keep":    line.Monitor,
	"fullscreen":     line.Monitor,
	"display-lock":   line.Monitor,
	"sleep-slash":    line.Moon,
	"music":          line.Headphones,
	"update":         line.RotateCw,
	"history":        line.History,
	"playlist":       line.Playlist,
	"repeat":         line.Repeat,
	"camera":         line.Camera,
	"clipboard":      line.Copy,
	"eye":            line.Eye,
	"folder":         line.Folder,
	"folder-open":    line.FolderOpen,
	"cpu":            line.CPU,
	"sun":            line.Sun,
	"moon":           line.Moon,
	"volume":         line.Volume,
	"speaker":        line.Speaker,
	"sparkles":       line.Sparkles,
	"pip":            line.PictureInPicture,
	"accessibility":  line.Toggle,
	"sliders":        line.Sliders,
	"terminal":       line.Terminal,
	"trash":          line.Trash,
	"text":           line.Type,
	"download":       line.Download,
	"trackpad":       line.Trackpad,
	"shortcut":       line.Shortcut,
	"hard-drive":     line.HardDrive,
	"plug":           line.Plug,
	"toolbox":        line.Toolbox,
	"sync":           line.Sync,
	"rotate-ccw":     line.RotateCcw,
	"plus":           line.Plus,
	"minus":          line.Minus,
	"check":          line.Check,
	"save":           line.Save,
	"info":           line.Info,
	"more":           line.MoreHorizontal,
	"languages":      line.Languages,
	"server":         line.Server,
	"wifi":           line.Wifi,
	"file-code":      line.FileCode,
	"clock":          line.Clock,
	"export":         line.Export,
	"import":         line.Import,
	"appearance":     line.Appearance,
	"layers":         line.Layers,
	"shuffle":        line.Shuffle,
	"gauge":          line.Gauge,
	"fast-forward":   line.FastForward,
	"bookmark":       line.Bookmark,
	"ratio":          line.Ratio,
	"maximize":       line.Maximize,
	"skip-forward":   line.SkipForward,
	"audio-lines":    line.AudioLines,
}

func resolvePageIconSpec(name string) pageIconSpec {
	if spec, ok := pageIconSpecs[name]; ok {
		return spec
	}
	return pageIconSpecs["settings"]
}

func resolveLineIcon(name string) *line.Icon {
	if fn, ok := lineIconCtors[name]; ok {
		return fn()
	}
	return line.Settings()
}

// kubaiPageIconView renders a genuine layered animated Kubai icon (20 DIP default)
// adapted to Light (Soft variant) and Dark (Color variant) studio modes.
func kubaiPageIconView(name string, size float32, hoveredFn func() bool) ui.Element {
	spec := resolvePageIconSpec(name)
	return spec.icon().View(ui.Current(), kubai.Options{
		Size:  size,
		Color: spec.color,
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

// kubaiLineIconView renders a crisp Kubai line icon for setting rows and utility controls.
func kubaiLineIconView(name string, size float32, strokeWidth float64, colorFn func(dark bool) s.Color) ui.Element {
	if strokeWidth <= 0 {
		strokeWidth = 1.65
	}
	return resolveLineIcon(name).View(ui.Current(), line.Options{
		Size:        size,
		StrokeWidth: strokeWidth,
		ColorFn:     colorFn,
		Still:       true,
	})
}

type cupertinoBadgePalette struct {
	light s.Color
	dark  s.Color
}

var cupertinoCategoryBadges = map[string]cupertinoBadgePalette{
	"settings":     {light: s.Hex("#5856D6"), dark: s.Hex("#5E6AD2")}, // General: slate-blue / indigo
	"playback":     {light: s.Hex("#007AFF"), dark: s.Hex("#0A84FF")}, // Playback: iOS system blue
	"video":        {light: s.Hex("#E11D48"), dark: s.Hex("#F43F5E")}, // Video: cinema rose
	"subtitles":    {light: s.Hex("#D97706"), dark: s.Hex("#F59E0B")}, // Subtitles: warm amber
	"audio":        {light: s.Hex("#DB2777"), dark: s.Hex("#EC4899")}, // Audio: vibrant pink
	"library":      {light: s.Hex("#059669"), dark: s.Hex("#10B981")}, // Library: emerald
	"folder-open":  {light: s.Hex("#059669"), dark: s.Hex("#10B981")}, // Library alias
	"download":     {light: s.Hex("#0891B2"), dark: s.Hex("#06B6D4")}, // Downloads: cyan
	"sync":         {light: s.Hex("#2563EB"), dark: s.Hex("#3B82F6")}, // Sync: cobalt blue
	"ai":           {light: s.Hex("#7C3AED"), dark: s.Hex("#8B5CF6")}, // AI: violet
	"plugins":      {light: s.Hex("#9333EA"), dark: s.Hex("#A855F7")}, // Plugins: purple
	"control":      {light: s.Hex("#EA580C"), dark: s.Hex("#F97316")}, // Controls & Keybinds: orange
	"keybind":      {light: s.Hex("#EA580C"), dark: s.Hex("#F97316")}, // Keybinds: orange
	"utilities":    {light: s.Hex("#0D9488"), dark: s.Hex("#14B8A6")}, // Utilities: teal
	"storage":      {light: s.Hex("#475569"), dark: s.Hex("#64748B")}, // Storage: slate
	"associations": {light: s.Hex("#0284C7"), dark: s.Hex("#0EA5E9")}, // Associations: sky
	"network":      {light: s.Hex("#2563EB"), dark: s.Hex("#3B82F6")}, // Network: blue
	"advanced":     {light: s.Hex("#DC2626"), dark: s.Hex("#EF4444")}, // Advanced: crimson red
	"sliders":      {light: s.Hex("#DC2626"), dark: s.Hex("#EF4444")}, // Review / Sliders: crimson
	"about":        {light: s.Hex("#4F46E5"), dark: s.Hex("#6366F1")}, // About: indigo
}

func cupertinoCategoryBadgeColor(name string, dark bool) s.Color {
	pal, ok := cupertinoCategoryBadges[name]
	if !ok {
		pal = cupertinoCategoryBadges["settings"]
	}
	if dark {
		return pal.dark
	}
	return pal.light
}

func whiteIconColor(bool) s.Color {
	return s.Hex("#FFFFFF")
}

// compactCategoryIconView renders the same layered Kubai page icon used in the
// desktop Settings sidebar (22 DIP inside a 24x24 slot) so mobile Level 1 and
// compact search results match desktop icons 1:1 in shape, palette, and theme variant.
func compactCategoryIconView(iconName string, art image.Image, iconLabel, label string) ui.Element {
	slot := ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(24),
			s.Height(24),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
		)
	if label != "" {
		slot.Label(label)
	}
	slot.Children(func() {
		if studio.RenderPluginIcon(art, iconLabel, 22, 5.5) {
			return
		}
		kubaiPageIconView(iconName, 22, nil)
	})
	return slot
}

func kubaiMutedIconColor(dark bool) s.Color {
	if dark {
		return kubaiDarkColors.iconMuted
	}
	return kubaiLightColors.iconMuted
}

func kubaiSubtleIconColor(dark bool) s.Color {
	if dark {
		return kubaiDarkColors.textMuted
	}
	return kubaiLightColors.textMuted
}

var (
	githubMarkSVG = line.GitBranch().SVG(line.Options{Variant: line.Outline, StrokeWidth: 1.75}, false)
	starFilledSVG = line.Star().SVG(line.Options{Variant: line.Fill, StrokeWidth: 1.65}, false)

	// Crisp 1.7-stroke device SVGs matching Kubai Line icons for Synced Devices rows.
	devicePhoneSVG  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="2.5" width="12" height="19" rx="2.5"/><path d="M10.5 18.5h3"/></svg>`))
	deviceTabletSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="3" width="16" height="18" rx="2.5"/><path d="M10.5 18h3"/></svg>`))
	deviceTVSVG     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="4.5" width="19" height="13" rx="2.2"/><path d="M8 20.5h8"/></svg>`))
	deviceLaptopSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4.5" width="16" height="11.5" rx="2"/><path d="M2 19h20"/></svg>`))
)

func syncDeviceIconView(platform string, size float32, colors func() kubaiColors) ui.Element {
	svg := deviceLaptopSVG
	switch platform {
	case "ios", "android":
		svg = devicePhoneSVG
	case "ipados":
		svg = deviceTabletSVG
	case "tvos":
		svg = deviceTVSVG
	case "windows", "linux":
		return kubaiLineIconView("window-keep", size, 1.7, kubaiMutedIconColor)
	}
	return ui.Icon(svg).
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if colors != nil && colors().dark {
					return s.TextColor(kubaiDarkColors.iconMuted)
				}
				return s.TextColor(kubaiLightColors.iconMuted)
			}),
		)
}

func githubMarkIconView(size float32, colorAttr s.Attr) ui.Element {
	return ui.Icon(githubMarkSVG).
		Role(ui.RoleNone).
		Style(s.Width(size), s.Height(size), s.NoShrink(true), colorAttr)
}

func starFilledIconView(size float32, colorAttr s.Attr) ui.Element {
	return ui.Icon(starFilledSVG).
		Role(ui.RoleNone).
		Style(s.Width(size), s.Height(size), s.NoShrink(true), colorAttr)
}
