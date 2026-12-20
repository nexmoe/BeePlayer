package sidebar

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var (
	sbIconMu    sync.RWMutex
	sbIconCache = map[string]*ui.SVG{}
)

// sbIcon returns a cached crisp Kubai Icons Line-style SVG icon tailored for BeePlayer's right sidebar.
func sbIcon(name string) *ui.SVG {
	sbIconMu.RLock()
	if svg, ok := sbIconCache[name]; ok {
		sbIconMu.RUnlock()
		return svg
	}
	sbIconMu.RUnlock()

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
	"search":   line.Search,
	"trash":    line.Trash,
	"plus":     line.Plus,
	"shuffle":  line.Shuffle,
	"repeat":   line.Repeat,
	"x":        line.X,
	"circle-x": line.CircleX,
	"check":    line.Check,
	"copy":     line.Copy,
	"rotate-cw": line.RotateCw,
	"folder":   line.FolderOpen,
}
