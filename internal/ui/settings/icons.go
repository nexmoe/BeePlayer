package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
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
	"launch":         line.AppWindow,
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
)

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
