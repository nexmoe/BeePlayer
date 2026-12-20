package settings

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"
)

var (
	setIconMu    sync.RWMutex
	setIconCache = map[string]*ui.SVG{}
)

// setIcon returns a cached crisp SF-Symbol-inspired monochrome SVG icon for Settings.
func setIcon(name string) *ui.SVG {
	setIconMu.RLock()
	if svg, ok := setIconCache[name]; ok {
		setIconMu.RUnlock()
		return svg
	}
	setIconMu.RUnlock()

	pathData, ok := setIconPaths[name]
	if !ok {
		pathData = setIconPaths["settings"]
	}
	doc := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">%s</svg>`, pathData)
	parsed := ui.MustParseSVG([]byte(doc))

	setIconMu.Lock()
	setIconCache[name] = parsed
	setIconMu.Unlock()
	return parsed
}

var setIconPaths = map[string]string{
	// 11 Sidebar Category Icons (matching /tmp/iina_settings.png!)
	"settings":  `<circle cx="12" cy="12" r="3.2"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.6 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.6a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`,
	"layout":    `<rect x="2.5" y="4" width="19" height="16" rx="2.5"/><circle cx="6.5" cy="8" r="1" fill="currentColor" stroke="none"/><circle cx="9.5" cy="8" r="1" fill="currentColor" stroke="none"/><circle cx="12.5" cy="8" r="1" fill="currentColor" stroke="none"/>`,
	"video":     `<rect x="2.5" y="4.5" width="19" height="15" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.4" fill="currentColor" stroke="none"/><path d="M21 15.5l-4.5-4.5-6.5 6.5"/><path d="M14 17.5l-3.5-3.5-5 5"/>`,
	"audio":     `<line x1="4" y1="10" x2="4" y2="14" stroke-width="2.2"/><line x1="8" y1="6.5" x2="8" y2="17.5" stroke-width="2.2"/><line x1="12" y1="3.5" x2="12" y2="20.5" stroke-width="2.2"/><line x1="16" y1="7" x2="16" y2="17" stroke-width="2.2"/><line x1="20" y1="10" x2="20" y2="14" stroke-width="2.2"/>`,
	"subtitles": `<path d="M4 5.5A2.5 2.5 0 0 1 6.5 3h11A2.5 2.5 0 0 1 20 5.5v9A2.5 2.5 0 0 1 17.5 17H11l-4 3.5V17H6.5A2.5 2.5 0 0 1 4 14.5v-9z"/><line x1="8" y1="9" x2="13" y2="9"/><line x1="15.5" y1="9" x2="16.5" y2="9"/><line x1="8" y1="12.5" x2="10" y2="12.5"/><line x1="12.5" y1="12.5" x2="16.5" y2="12.5"/>`,
	"network":   `<circle cx="12" cy="12" r="9.5"/><line x1="2.5" y1="12" x2="21.5" y2="12"/><path d="M12 2.5a14.5 14.5 0 0 1 3.8 9.5 14.5 14.5 0 0 1-3.8 9.5 14.5 14.5 0 0 1-3.8-9.5 14.5 14.5 0 0 1 3.8-9.5z"/>`,
	"control":   `<rect x="6" y="2.5" width="12" height="19" rx="6"/><line x1="12" y1="6.5" x2="12" y2="10.5" stroke-width="2.2"/>`,
	"keybind":   `<rect x="2" y="5" width="20" height="14" rx="2.5"/><line x1="6" y1="9.5" x2="6.01" y2="9.5" stroke-width="2.4"/><line x1="10" y1="9.5" x2="10.01" y2="9.5" stroke-width="2.4"/><line x1="14" y1="9.5" x2="14.01" y2="9.5" stroke-width="2.4"/><line x1="18" y1="9.5" x2="18.01" y2="9.5" stroke-width="2.4"/><line x1="7" y1="14.5" x2="17" y2="14.5"/>`,
	"advanced":  `<path d="M9 3h6"/><path d="M10 3v5.5L4.5 18.5A2 2 0 0 0 6.2 21h11.6a2 2 0 0 0 1.7-2.5L14 8.5V3"/><line x1="7.5" y1="15" x2="16.5" y2="15"/>`,
	"plugins":   `<path d="M12 2a2 2 0 0 1 2 2v2h4a2 2 0 0 1 2 2v4h-2a2 2 0 0 0 0 4h2v4a2 2 0 0 1-2 2h-4v-2a2 2 0 0 0-4 0v2H6a2 2 0 0 1-2-2v-4H2a2 2 0 0 1 0-4h2V8a2 2 0 0 1 2-2h4V4a2 2 0 0 1 2-2z"/>`,
	"utilities": `<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/>`,

	// Disclosure & stepper chevrons
	"chevron-right": `<polyline points="9 6 15 12 9 18"/>`,
	"chevron-up":    `<polyline points="6 15 12 9 18 15"/>`,
	"chevron-down":  `<polyline points="6 9 12 15 18 9"/>`,

	// Content row icons matching /tmp/iina_settings.png
	"launch":         `<rect x="3" y="4" width="18" height="16" rx="2.5"/><line x1="3" y1="9" x2="21" y2="9"/><path d="M15.5 12.5l.7 1.5 1.5.7-1.5.7-.7 1.5-.7-1.5-1.5-.7 1.5-.7z" fill="currentColor" stroke="none"/>`,
	"doc-play":       `<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><polygon points="10 12 15 15 10 18 10 12" fill="currentColor" stroke="none"/>`,
	"playpause-loop": `<path d="M21 12a9 9 0 1 1-2.64-6.36"/><polyline points="21 3 21 9 15 9"/><polygon points="9 9.5 13 12 9 14.5 9 9.5" fill="currentColor" stroke="none"/><line x1="15" y1="9.5" x2="15" y2="14.5"/>`,
	"windows-multi":  `<rect x="3" y="4" width="13" height="11" rx="2"/><rect x="8" y="9" width="13" height="11" rx="2"/>`,
	"window-close":   `<rect x="3" y="4" width="18" height="15" rx="2.5"/><circle cx="17.5" cy="17.5" r="3.5" fill="currentColor" stroke="none"/><line x1="16.2" y1="16.2" x2="18.8" y2="18.8" stroke="#ffffff" stroke-width="1.6"/><line x1="18.8" y1="16.2" x2="16.2" y2="18.8" stroke="#ffffff" stroke-width="1.6"/>`,
	"window-keep":    `<rect x="3" y="4" width="18" height="15" rx="2.5"/><circle cx="17.5" cy="17.5" r="3.5" fill="currentColor" stroke="none"/><line x1="16.6" y1="16" x2="16.6" y2="19" stroke="#ffffff" stroke-width="1.5"/><line x1="18.4" y1="16" x2="18.4" y2="19" stroke="#ffffff" stroke-width="1.5"/>`,
	"fullscreen":     `<rect x="3" y="4" width="18" height="16" rx="2.5"/><polyline points="14 8 17 8 17 11"/><polyline points="10 16 7 16 7 13"/><line x1="17" y1="8" x2="13" y2="12"/><line x1="7" y1="16" x2="11" y2="12"/>`,
	"display-lock":   `<rect x="2.5" y="4" width="19" height="13" rx="2"/><line x1="8" y1="20" x2="16" y2="20"/><line x1="12" y1="17" x2="12" y2="20"/>`,
	"sleep-slash":    `<rect x="3" y="5" width="18" height="13" rx="2"/><line x1="3" y1="21" x2="21" y2="3"/>`,
	"music":          `<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="2.8"/><circle cx="18" cy="16" r="2.8"/>`,
	"update":         `<circle cx="12" cy="12" r="9"/><polyline points="8.5 11.5 12 8 15.5 11.5"/><line x1="12" y1="8" x2="12" y2="16"/>`,
	"history":        `<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><polyline points="3 3 3 8 8 8"/><polyline points="12 7 12 12 15.5 14"/>`,
	"playlist":       `<line x1="8" y1="6" x2="20" y2="6"/><line x1="8" y1="12" x2="20" y2="12"/><line x1="8" y1="18" x2="20" y2="18"/><circle cx="4.5" cy="6" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="18" r="1.2" fill="currentColor" stroke="none"/>`,
	"repeat":         `<polyline points="17 2 21 6 17 10"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 22 3 18 7 14"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/>`,
	"camera":         `<path d="M22 18a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2h3.5l2-2.5h5l2 2.5H20a2 2 0 0 1 2 2z"/><circle cx="12" cy="13" r="3.5"/>`,
	"clipboard":      `<path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/><rect x="8" y="2" width="8" height="4" rx="1"/>`,
	"eye":            `<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7z"/><circle cx="12" cy="12" r="3"/>`,
	"folder":         `<path d="M21 18a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h4.5l2 2.5H19a2 2 0 0 1 2 2z"/>`,
	"cpu":            `<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9" y="9" width="6" height="6"/><line x1="9" y1="2" x2="9" y2="6"/><line x1="15" y1="2" x2="15" y2="6"/><line x1="9" y1="18" x2="9" y2="22"/><line x1="15" y1="18" x2="15" y2="22"/><line x1="2" y1="9" x2="6" y2="9"/><line x1="2" y1="15" x2="6" y2="15"/><line x1="18" y1="9" x2="22" y2="9"/><line x1="18" y1="15" x2="22" y2="15"/>`,
	"sun":            `<circle cx="12" cy="12" r="4"/><line x1="12" y1="2" x2="12" y2="5"/><line x1="12" y1="19" x2="12" y2="22"/><line x1="4.93" y1="4.93" x2="7.05" y2="7.05"/><line x1="16.95" y1="16.95" x2="19.07" y2="19.07"/><line x1="2" y1="12" x2="5" y2="12"/><line x1="19" y1="12" x2="22" y2="12"/><line x1="4.93" y1="19.07" x2="7.05" y2="16.95"/><line x1="16.95" y1="7.05" x2="19.07" y2="4.93"/>`,
	"volume":         `<polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" fill="currentColor" stroke="none"/><path d="M15.5 8.5a5 5 0 0 1 0 7"/><path d="M19 5a9.5 9.5 0 0 1 0 14"/>`,
	"sparkles":       `<path d="M12 3l1.8 4.8L18.5 9.5l-4.7 1.7L12 16l-1.8-4.8-4.7-1.7 4.7-1.7L12 3z"/>`,
	"pip":            `<rect x="2.5" y="4.5" width="19" height="15" rx="2.5"/><rect x="12" y="11" width="7" height="5.5" rx="1.2" fill="currentColor" stroke="none"/>`,
	"accessibility":  `<circle cx="12" cy="5.5" r="2"/><path d="M5 9.5h14"/><path d="M12 9.5v5.5"/><path d="M9 20l3-5 3 5"/>`,
	"sliders":        `<line x1="4" y1="21" x2="4" y2="14"/><line x1="4" y1="10" x2="4" y2="3"/><line x1="12" y1="21" x2="12" y2="12"/><line x1="12" y1="8" x2="12" y2="3"/><line x1="20" y1="21" x2="20" y2="16"/><line x1="20" y1="12" x2="20" y2="3"/><circle cx="4" cy="12" r="2"/><circle cx="12" cy="10" r="2"/><circle cx="20" cy="14" r="2"/>`,
	"terminal":       `<polyline points="4 17 10 11 4 5"/><line x1="12" y1="19" x2="20" y2="19"/>`,
	"trash":          `<polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/>`,
	"text":           `<polyline points="4 7 4 4 20 4 20 7"/><line x1="9" y1="20" x2="15" y2="20"/><line x1="12" y1="4" x2="12" y2="20"/>`,
	"download":       `<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/>`,
}
