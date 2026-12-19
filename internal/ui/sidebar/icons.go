package sidebar

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"
)

var (
	sbIconMu    sync.RWMutex
	sbIconCache = map[string]*ui.SVG{}
)

// sbIcon returns a cached crisp SF-Symbol-inspired SVG icon tailored for IINA 1.5+ sidebars.
func sbIcon(name string) *ui.SVG {
	sbIconMu.RLock()
	if svg, ok := sbIconCache[name]; ok {
		sbIconMu.RUnlock()
		return svg
	}
	sbIconMu.RUnlock()

	pathData, ok := sbIconPaths[name]
	if !ok {
		pathData = sbIconPaths["sliders"]
	}
	doc := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">%s</svg>`, pathData)
	parsed := ui.MustParseSVG([]byte(doc))

	sbIconMu.Lock()
	sbIconCache[name] = parsed
	sbIconMu.Unlock()
	return parsed
}

var sbIconPaths = map[string]string{
	// Collapse chevrons (circular glass button)
	"chevron-right": `<polyline points="9 6 15 12 9 18"/>`,
	"chevron-left":  `<polyline points="15 6 9 12 15 18"/>`,

	// IINA 1.5+ QuickSettings top pill icons (paintbrush, photo/video, waveform, captions bubble)
	"paintbrush":      `<path d="M18.37 2.63a2.12 2.12 0 0 1 3 3L14 13l-4-4 8.37-6.37z" fill="currentColor" stroke="none"/><path d="M9 11.5c-2.5 0-4.5 2-4.5 4.5 0 1.2-.8 2.2-2 2.5 1.3 1.5 3.3 2.5 5.5 2.5 3 0 5.5-2.2 5.5-5.2 0-.8-.2-1.6-.6-2.3L9 11.5z" fill="currentColor" stroke="none"/>`,
	"video-frame":     `<rect x="2.5" y="4.5" width="19" height="15" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.4" fill="currentColor" stroke="none"/><path d="M21 15.5l-4.5-4.5-6.5 6.5"/><path d="M14 17.5l-3.5-3.5-5 5"/>`,
	"waveform":        `<line x1="4" y1="10" x2="4" y2="14" stroke-width="2.2"/><line x1="8" y1="6.5" x2="8" y2="17.5" stroke-width="2.2"/><line x1="12" y1="3.5" x2="12" y2="20.5" stroke-width="2.2"/><line x1="16" y1="7" x2="16" y2="17" stroke-width="2.2"/><line x1="20" y1="10" x2="20" y2="14" stroke-width="2.2"/>`,
	"captions-bubble": `<path d="M4 5.5A2.5 2.5 0 0 1 6.5 3h11A2.5 2.5 0 0 1 20 5.5v9A2.5 2.5 0 0 1 17.5 17H11l-4 3.5V17H6.5A2.5 2.5 0 0 1 4 14.5v-9z" fill="currentColor" stroke="none"/><line x1="8" y1="9" x2="13" y2="9" stroke="#18181c" stroke-width="1.8"/><line x1="15" y1="9" x2="16.5" y2="9" stroke="#18181c" stroke-width="1.8"/><line x1="8" y1="12.5" x2="10" y2="12.5" stroke="#18181c" stroke-width="1.8"/><line x1="12" y1="12.5" x2="16.5" y2="12.5" stroke="#18181c" stroke-width="1.8"/>`,

	// Playlist / Chapters / Plugins pill icons
	"playlist": `<line x1="8" y1="6" x2="20" y2="6"/><line x1="8" y1="12" x2="20" y2="12"/><line x1="8" y1="18" x2="20" y2="18"/><circle cx="4.5" cy="6" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="18" r="1.2" fill="currentColor" stroke="none"/>`,
	"chapters": `<path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20"/><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z"/>`,
	"plugins":  `<path d="M12 2a2 2 0 0 1 2 2v2h4a2 2 0 0 1 2 2v4h-2a2 2 0 0 0 0 4h2v4a2 2 0 0 1-2 2h-4v-2a2 2 0 0 0-4 0v2H6a2 2 0 0 1-2-2v-4H2a2 2 0 0 1 0-4h2V8a2 2 0 0 1 2-2h4V4a2 2 0 0 1 2-2z"/>`,

	// Video pane section icons (matching /tmp/iina_sidebar.png)
	"aspectratio": `<rect x="2.5" y="4.5" width="19" height="15" rx="2.2"/><polyline points="7 12 7 9 10 9"/><polyline points="17 12 17 15 14 15"/>`,
	"crop":        `<path d="M6.5 2v13.5a2 2 0 0 0 2 2H22"/><path d="M2 6.5h13.5a2 2 0 0 1 2 2V22"/>`,
	"rotate":      `<path d="M16 3l3 3-3 3"/><path d="M19 6h-4a3 3 0 0 0-3 3"/><rect x="4" y="10" width="10" height="10" rx="2"/>`,
	"flip-h":      `<line x1="12" y1="3" x2="12" y2="21" stroke-dasharray="2 2"/><polygon points="3 17 9 12 3 7 3 17"/><polygon points="21 17 15 12 21 7 21 17"/>`,
	"flip-v":      `<line x1="3" y1="12" x2="21" y2="12" stroke-dasharray="2 2"/><polygon points="7 3 12 9 17 3 7 3"/><polygon points="7 21 12 15 17 21 7 21"/>`,
	"cpu":         `<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9" y="9" width="6" height="6"/><line x1="9" y1="2" x2="9" y2="6"/><line x1="15" y1="2" x2="15" y2="6"/><line x1="9" y1="18" x2="9" y2="22"/><line x1="15" y1="18" x2="15" y2="22"/><line x1="2" y1="9" x2="6" y2="9"/><line x1="2" y1="15" x2="6" y2="15"/><line x1="18" y1="9" x2="22" y2="9"/><line x1="18" y1="15" x2="22" y2="15"/>`,
	"deinterlace": `<line x1="3" y1="6" x2="21" y2="6"/><line x1="3" y1="10" x2="15" y2="10"/><line x1="3" y1="14" x2="21" y2="14"/><line x1="3" y1="18" x2="15" y2="18"/>`,
	"sliders":     `<line x1="4" y1="21" x2="4" y2="14"/><line x1="4" y1="10" x2="4" y2="3"/><line x1="12" y1="21" x2="12" y2="12"/><line x1="12" y1="8" x2="12" y2="3"/><line x1="20" y1="21" x2="20" y2="16"/><line x1="20" y1="12" x2="20" y2="3"/><circle cx="4" cy="12" r="2"/><circle cx="12" cy="10" r="2"/><circle cx="20" cy="14" r="2"/>`,

	// Audio & Subtitles icons
	"clock-delay": `<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><polyline points="3 3 3 8 8 8"/><polyline points="12 7 12 12 15.5 14"/>`,
	"speaker":     `<polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" fill="currentColor" stroke="none"/><path d="M15.5 8.5a5 5 0 0 1 0 7"/><path d="M19 5a9.5 9.5 0 0 1 0 14"/>`,
	"text-size":   `<polyline points="4 7 4 4 20 4 20 7"/><line x1="9" y1="20" x2="15" y2="20"/><line x1="12" y1="4" x2="12" y2="20"/>`,
	"globe":       `<circle cx="12" cy="12" r="9"/><line x1="3" y1="12" x2="21" y2="12"/><path d="M12 3a14 14 0 0 1 3.5 9A14 14 0 0 1 12 21a14 14 0 0 1-3.5-9A14 14 0 0 1 12 3z"/>`,
	"glass":       `<rect x="3" y="5" width="18" height="14" rx="4"/><path d="M7 9l3 3"/><path d="M11 8l2 2"/>`,
	"theme":       `<circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18z" fill="currentColor" stroke="none"/>`,
	"sidebar-pos": `<rect x="3" y="4" width="18" height="16" rx="2.5"/><line x1="15" y1="4" x2="15" y2="20"/>`,
	"osc":         `<rect x="3" y="4" width="18" height="16" rx="2.5"/><rect x="6" y="14" width="12" height="3" rx="1.5" fill="currentColor" stroke="none"/>`,
}
