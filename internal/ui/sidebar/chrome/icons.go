package chrome

import (
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var (
	sbIconMu    sync.RWMutex
	sbIconCache = map[string]*ui.SVG{}
)

// Icon returns a cached crisp Kubai Icons Line-style SVG icon tailored for BeePlayer's right sidebar.
func Icon(name string) *ui.SVG {
	sbIconMu.RLock()
	if svg, ok := sbIconCache[name]; ok {
		sbIconMu.RUnlock()
		return svg
	}
	sbIconMu.RUnlock()

	if raw, ok := sbCustomSVGs[name]; ok {
		parsed := ui.MustParseSVG([]byte(raw))
		sbIconMu.Lock()
		sbIconCache[name] = parsed
		sbIconMu.Unlock()
		return parsed
	}

	ctor, ok := sbIconCtors[name]
	if !ok {
		ctor = line.Sliders
	}
	parsed := ctor().SVG(line.Options{
		Variant:     line.Outline,
		StrokeWidth: theme.LineStrokeWidth,
	}, false)

	sbIconMu.Lock()
	sbIconCache[name] = parsed
	sbIconMu.Unlock()
	return parsed
}

var sbCustomSVGs = map[string]string{
	"more-horizontal": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="5" cy="12" r="1.2" fill="currentColor"/><circle cx="12" cy="12" r="1.2" fill="currentColor"/><circle cx="19" cy="12" r="1.2" fill="currentColor"/></svg>`,
	"stop":            `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="6" width="12" height="12" rx="2.5"/></svg>`,
	"pencil":          `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M17 3a2.83 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z"/></svg>`,
	"quote":           `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 11H6a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1v6c0 2.2-1.5 4-4 4.5"/><path d="M20 11h-4a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1v6c0 2.2-1.5 4-4 4.5"/></svg>`,
	"image":           `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="3" ry="3"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/></svg>`,
	"file":            `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 13H8"/><path d="M16 17H8"/><path d="M16 13h-2"/></svg>`,
	"expand-vertical": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3v7"/><path d="m8.5 6.5 3.5-3.5 3.5 3.5"/><path d="M12 21v-7"/><path d="m8.5 17.5 3.5 3.5 3.5-3.5"/></svg>`,
	"shrink-vertical": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3v7"/><path d="m8.5 6.5 3.5 3.5 3.5-3.5"/><path d="M12 21v-7"/><path d="m8.5 17.5 3.5-3.5 3.5 3.5"/></svg>`,
}

var sbIconCtors = map[string]func() *line.Icon{
	// Collapse & dropdown/stepper chevrons
	"chevron-right":     line.ChevronRight,
	"chevron-left":      line.ChevronLeft,
	"chevron-up":        line.ChevronUp,
	"chevron-down":      line.ChevronDown,
	"panel-right-close": line.PanelRightClose,

	// QuickSettings & transcript icons
	"video-frame":     line.Film,
	"waveform":        line.AudioLines,
	"captions-bubble": line.Subtitles,
	"transcript":      line.Subtitles,
	"captions-off":    line.CaptionsOff,
	"languages":       line.Languages,

	// Playlist / Chapters / Plugins icons
	"playlist": line.Playlist,
	"chapters": line.BookOpen,
	"plugins":  line.Puzzle,
	"music":    line.Music,
	"play":     line.Play,

	// Agent workspace shell icons
	"expand":        line.Expand,
	"shrink":        line.Shrink,
	"minus":         line.Minus,
	"sparkles":      line.Sparkles,
	"history":       line.History,
	"chat":          line.MessageSquare,
	"share":         line.Share2,
	"arrow-up":      line.ArrowUp,
	"arrow-down":    line.ArrowDown,
	"download":      line.Download,
	"export":        line.Export,
	"save":          line.Save,
	"settings":      line.Settings,
	"rotate-ccw":    line.RotateCcw,
	"sync":          line.Sync,
	"menu":          line.Menu,
	"camera":        line.Camera,
	"video":         line.Video,
	"puzzle":        line.Puzzle,
	"terminal":      line.Terminal,
	"branch":        line.GitBranch,
	"bookmark":      line.Bookmark,
	"file-code":     line.FileCode,
	"clock":         line.Clock,
	"external-link": line.ExternalLink,
	"plug":          line.Plug,

	// Video pane section icons
	"aspectratio": line.Ratio,
	"crop":        line.Crop,
	"rotate":      line.RotateCw,
	"flip-h":      line.FoldHorizontal,
	"flip-v":      line.FoldVertical,
	"cpu":         line.CPU,
	"deinterlace": line.AlignJustify,
	"sliders":     line.Sliders,

	// Audio & Subtitles icons
	"clock-delay": line.History,
	"speaker":     line.Volume2,
	"text-size":   line.TextSize,
	"globe":       line.Globe,

	// Common sidebar utility actions
	"search":    line.Search,
	"trash":     line.Trash,
	"plus":      line.Plus,
	"shuffle":   line.Shuffle,
	"repeat":    line.Repeat,
	"x":         line.X,
	"circle-x":  line.CircleX,
	"check":     line.Check,
	"copy":      line.Copy,
	"rotate-cw": line.RotateCw,
	"folder":    line.FolderOpen,
}

func TabIcon(name string) *ui.SVG {
	name = strings.TrimSpace(name)
	if name == "" {
		return Icon("plugins")
	}
	if _, ok := sbIconCtors[name]; ok {
		return Icon(name)
	}
	if theme.HasIcon(name) {
		return theme.Icon(name)
	}
	return Icon("plugins")
}
