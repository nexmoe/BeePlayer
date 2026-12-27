package review

import (
	"slices"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

const reviewIconStrokeWidth = 1.7

var (
	reviewIconMu    sync.RWMutex
	reviewIconCache = map[string]*ui.SVG{}
)

// ReviewIcon returns a cached crisp vector *ui.SVG for BeePlayer's Studio Review & Culling UI.
// Icons use uniform 1.65–1.8 stroke weight and currentColor so they tint cleanly via s.TextColor.
func ReviewIcon(name string) *ui.SVG {
	reviewIconMu.RLock()
	if svg, ok := reviewIconCache[name]; ok {
		reviewIconMu.RUnlock()
		return svg
	}
	reviewIconMu.RUnlock()

	var parsed *ui.SVG
	if raw, ok := reviewCustomSVGs[name]; ok {
		parsed = ui.MustParseSVG([]byte(raw))
	} else {
		ctor, ok := reviewLineIconCtors[name]
		if !ok {
			ctor = line.Sliders
		}
		parsed = ctor().SVG(line.Options{
			Variant:     line.Outline,
			StrokeWidth: reviewIconStrokeWidth,
		}, false)
	}

	reviewIconMu.Lock()
	reviewIconCache[name] = parsed
	reviewIconMu.Unlock()
	return parsed
}

// AllReviewIconNames returns every registered bespoke SVG and Kubai Line icon name
// in deterministic sorted order (used by unit tests to ensure zero SVG parse panics).
func AllReviewIconNames() []string {
	seen := make(map[string]struct{}, len(reviewCustomSVGs)+len(reviewLineIconCtors))
	out := make([]string, 0, len(reviewCustomSVGs)+len(reviewLineIconCtors))
	for k := range reviewCustomSVGs {
		seen[k] = struct{}{}
		out = append(out, k)
	}
	for k := range reviewLineIconCtors {
		if _, ok := seen[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// revIcon renders a fixed-size Review vector icon tinted with col.
func revIcon(name string, size float32, col s.Color) ui.Element {
	return ui.Icon(ReviewIcon(name)).
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.TextColor(col),
			s.NoShrink(true),
		)
}

// revIconInherit renders a fixed-size Review vector icon inheriting its parent's TextColor.
func revIconInherit(name string, size float32) ui.Element {
	return ui.Icon(ReviewIcon(name)).
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		)
}

// revIconDyn renders a fixed-size Review vector icon whose name or color updates reactively.
func revIconDyn(nameFn func() string, size float32, colorFn func() s.Color) ui.Element {
	return ui.Icon(func() *ui.SVG {
		return ReviewIcon(nameFn())
	}).
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if colorFn == nil {
					return s.Of()
				}
				return s.TextColor(colorFn())
			}),
		)
}

// Bespoke post-production inline SVGs (24x24 viewBox, uniform 1.7 stroke weight, currentColor).
var reviewCustomSVGs = map[string]string{
	// Transport: Frame step backward (|◀) and forward (▶|)
	"step-back": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><line x1="6" y1="5.5" x2="6" y2="18.5"/><polygon points="18,6 10,12 18,18"/></svg>`,
	"step-forward": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><polygon points="6,6 14,12 6,18"/><line x1="18" y1="5.5" x2="18" y2="18.5"/></svg>`,

	// Transport: NLE Mark In '[' and Mark Out ']' brackets
	"mark-in": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 5H6.5a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1H10"/><path d="M12.5 12h6"/><path d="m15.5 9-3 3 3 3"/></svg>`,
	"mark-out": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 5h3.5a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H14"/><path d="M11.5 12h-6"/><path d="m8.5 9 3 3-3 3"/></svg>`,

	// Transport: Save Subclip ([+] range bracket)
	"subclip": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M7 5H5a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h2"/><path d="M17 5h2a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1h-2"/><line x1="12" y1="8.5" x2="12" y2="15.5"/><line x1="8.5" y1="12" x2="15.5" y2="12"/></svg>`,

	// Transport: Broadcast Marker Pin / Flag
	"marker": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M6 4h12v7.5L12 19l-6-7.5V4Z"/></svg>`,

	// Transport: Timecode Jump target
	"timecode-jump": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8"/><polyline points="12 8 12 12 15 13.5"/><path d="M18.5 5.5 21 3"/></svg>`,

	// Monitoring: Aspect Framing Guides (4 registration corners + inner frame)
	"guides": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M4 8V5.5A1.5 1.5 0 0 1 5.5 4H8"/><path d="M16 4h2.5A1.5 1.5 0 0 1 20 5.5V8"/><path d="M20 16v2.5a1.5 1.5 0 0 1-1.5 1.5H16"/><path d="M8 20H5.5A1.5 1.5 0 0 1 4 18.5V16"/><rect x="8" y="8" width="8" height="8" rx="1"/></svg>`,

	// Monitoring: Waveform Oscilloscope
	"scopes": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4.5" width="18" height="15" rx="2"/><polyline points="5.5 13 8.5 13 10.5 8.5 13.5 15.5 15.5 11.5 18.5 11.5"/></svg>`,

	// Monitoring: Broadcast Audio Meter Bars
	"meters": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><line x1="6" y1="19" x2="6" y2="11"/><line x1="10" y1="19" x2="10" y2="6"/><line x1="14" y1="19" x2="14" y2="9"/><line x1="18" y1="19" x2="18" y2="5"/></svg>`,

	// Monitoring: Pixel Loupe Eyedropper / Sampler
	"loupe": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="m14.5 5.5 4 4"/><path d="m16.8 3.2 4 4a1.8 1.8 0 0 1 0 2.5L18.5 12l-6.5-6.5 2.3-2.3a1.8 1.8 0 0 1 2.5 0Z"/><path d="m13 7-7.2 7.2a2 2 0 0 0-.5.9L4 20l4.9-1.3a2 2 0 0 0 .9-.5L17 11"/></svg>`,

	// Review: Vector Annotation Pen
	"draw": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M16.5 3.5a2.4 2.4 0 1 1 3.4 3.4L8 18.8 4 20l1.2-4L16.5 3.5Z"/></svg>`,

	// Review: Drawing Tool Shapes
	"tool-arrow": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><line x1="5" y1="19" x2="19" y2="5"/><polyline points="11 5 19 5 19 13"/></svg>`,
	"tool-rect": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="4.5" y="6" width="15" height="12" rx="1.5"/></svg>`,
	"tool-ellipse": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><ellipse cx="12" cy="12" rx="8" ry="6"/></svg>`,

	// Color Pipeline: 3D LUT Isometric Cube
	"lut-cube": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 4.5 7.3v9.4L12 21l7.5-4.3V7.3L12 3Z"/><polyline points="4.5 7.3 12 11.7 19.5 7.3"/><line x1="12" y1="11.7" x2="12" y2="21"/></svg>`,

	// Color Pipeline: LUT Bypass (crossed power / bypass slash)
	"lut-bypass": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8"/><line x1="6.3" y1="6.3" x2="17.7" y2="17.7"/></svg>`,

	// Viewport: Zoom Loupe Magnifier
	"zoom": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="6.5"/><line x1="20" y1="20" x2="15.8" y2="15.8"/><line x1="8.5" y1="11" x2="13.5" y2="11"/><line x1="11" y1="8.5" x2="11" y2="13.5"/></svg>`,

	// Workbench: SD / CFexpress Camera Card
	"sd-card": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M7.5 3.5h8.2L19.5 7.3v12.2a1.5 1.5 0 0 1-1.5 1.5H7.5A1.5 1.5 0 0 1 6 19.5V5a1.5 1.5 0 0 1 1.5-1.5Z"/><line x1="10" y1="7" x2="10" y2="10"/><line x1="13" y1="7" x2="13" y2="10"/><line x1="16" y1="7" x2="16" y2="10"/></svg>`,

	// Workbench: Grid View (2x2 tiles)
	"grid": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="6.5" height="6.5" rx="1.2"/><rect x="13.5" y="4" width="6.5" height="6.5" rx="1.2"/><rect x="4" y="13.5" width="6.5" height="6.5" rx="1.2"/><rect x="13.5" y="13.5" width="6.5" height="6.5" rx="1.2"/></svg>`,

	// Workbench: Filmstrip / List View
	"filmstrip": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="5" width="16" height="5.5" rx="1.2"/><rect x="4" y="13.5" width="16" height="5.5" rx="1.2"/><line x1="9.5" y1="5" x2="9.5" y2="10.5"/><line x1="9.5" y1="13.5" x2="9.5" y2="19"/></svg>`,

	// Workbench: Crisp 5-point Star (Outline & Filled)
	"star-outline": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 2.8 14.9 8.7 21.4 9.6 16.7 14.2 17.8 20.6 12 17.6 6.2 20.6 7.3 14.2 2.6 9.6 9.1 8.7 12 2.8"/></svg>`,
	"star-filled": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 2.8 14.9 8.7 21.4 9.6 16.7 14.2 17.8 20.6 12 17.6 6.2 20.6 7.3 14.2 2.6 9.6 9.1 8.7 12 2.8"/></svg>`,

	// Workbench: Filter funnel
	"filter": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><polygon points="3.5 5 20.5 5 14 12.6 14 19 10 17.2 10 12.6 3.5 5"/></svg>`,

	// Workbench: Cloud / Object storage VFS
	"cloud": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M7.5 18.5h10a4 4 0 0 0 .8-7.9A5.5 5.5 0 0 0 7.6 9.2 3.8 3.8 0 0 0 7.5 18.5Z"/></svg>`,
}

// Kubai Line icon mappings for standard transport, workbench, and utility controls.
var reviewLineIconCtors = map[string]func() *line.Icon{
	"rewind":        line.Rewind,
	"play":          line.Play,
	"pause":         line.Pause,
	"fast-forward":  line.FastForward,
	"compare":       line.SquareSplitHorizontal,
	"compare-h":     line.SquareSplitVertical,
	"notes":         line.MessageSquare,
	"drive":         line.HardDrive,
	"server":        line.Server,
	"folder":        line.Folder,
	"folder-open":   line.FolderOpen,
	"sliders":       line.Sliders,
	"export":        line.Export,
	"inspector":     line.PanelRight,
	"chevron-left":  line.ChevronLeft,
	"chevron-right": line.ChevronRight,
	"chevron-down":  line.ChevronDown,
	"film":          line.Film,
	"search":        line.Search,
	"reject":        line.CircleX,
	"check":         line.Check,
	"x":             line.X,
	"undo":          line.RotateCcw,
	"redo":          line.RotateCw,
	"trash":         line.Trash,
	"popout":        line.ExternalLink,
	"layers":        line.Layers,
	"bookmark":      line.Bookmark,
	"eye":           line.Eye,
}
