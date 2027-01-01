package miniplayer

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

var (
	appleIconMu    sync.RWMutex
	appleIconCache = map[string]*ui.SVG{}
)

// appleMusicIcon returns Apple Music-styled vector glyphs matching SF Symbols
// (solid rounded transport controls, quote bubble lyrics, speaker fills, etc.).
func appleMusicIcon(name string) *ui.SVG {
	appleIconMu.RLock()
	if svg, ok := appleIconCache[name]; ok {
		appleIconMu.RUnlock()
		return svg
	}
	appleIconMu.RUnlock()

	raw, ok := appleMusicSVGData[name]
	if !ok {
		return miniIcon(name)
	}
	parsed, err := ui.ParseSVG([]byte(raw))
	if err != nil || parsed == nil {
		return miniIcon(name)
	}

	appleIconMu.Lock()
	appleIconCache[name] = parsed
	appleIconMu.Unlock()
	return parsed
}

var appleMusicSVGData = map[string]string{
	// Solid rounded Apple Music play triangle.
	"play": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M6.6 4.4C6.6 3.35 7.75 2.71 8.65 3.25L19.45 9.85C20.32 10.38 20.32 11.62 19.45 12.15L8.65 18.75C7.75 19.29 6.6 18.65 6.6 17.6V4.4Z" fill="currentColor" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/>
</svg>`,

	// Solid rounded Apple Music pause bars.
	"pause": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <rect x="5.5" y="3.5" width="4.8" height="17" rx="2.1" fill="currentColor"/>
  <rect x="13.7" y="3.5" width="4.8" height="17" rx="2.1" fill="currentColor"/>
</svg>`,

	// Solid double rounded backward triangles.
	"prev": `<svg viewBox="0 0 28 20" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M2.6 10.87C1.93 10.48 1.93 9.52 2.6 9.13L12.6 3.36C13.27 2.97 14.1 3.45 14.1 4.23V15.77C14.1 16.55 13.27 17.03 12.6 16.64L2.6 10.87Z" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/>
  <path d="M13.6 10.87C12.93 10.48 12.93 9.52 13.6 9.13L23.6 3.36C24.27 2.97 25.1 3.45 25.1 4.23V15.77C25.1 16.55 24.27 17.03 23.6 16.64L13.6 10.87Z" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/>
</svg>`,

	// Solid double rounded forward triangles.
	"next": `<svg viewBox="0 0 28 20" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M25.4 10.87C26.07 10.48 26.07 9.52 25.4 9.13L15.4 3.36C14.73 2.97 13.9 3.45 13.9 4.23V15.77C13.9 16.55 14.73 17.03 15.4 16.64L25.4 10.87Z" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/>
  <path d="M14.4 10.87C15.07 10.48 15.07 9.52 14.4 9.13L4.4 3.36C3.73 2.97 2.9 3.45 2.9 4.23V15.77C2.9 16.55 3.73 17.03 4.4 16.64L14.4 10.87Z" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/>
</svg>`,

	// Horizontal three-dot ellipsis.
	"ellipsis": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <circle cx="5.5" cy="12" r="1.9" fill="currentColor"/>
  <circle cx="12" cy="12" r="1.9" fill="currentColor"/>
  <circle cx="18.5" cy="12" r="1.9" fill="currentColor"/>
</svg>`,

	// Apple Music quote.bubble outline icon.
	"lyrics": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M5.6 3.5H18.4C19.84 3.5 21 4.66 21 6.1V14.7C21 16.14 19.84 17.3 18.4 17.3H12.2L7.7 20.6C7.18 20.98 6.45 20.61 6.45 19.97V17.3H5.6C4.16 17.3 3 16.14 3 14.7V6.1C3 4.66 4.16 3.5 5.6 3.5Z" stroke="currentColor" stroke-width="1.85" stroke-linejoin="round"/>
  <path d="M8.8 8.3C8.8 7.86 9.16 7.5 9.6 7.5H10.1C10.54 7.5 10.9 7.86 10.9 8.3V10.1C10.9 11.2 10.22 12.1 9.25 12.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/>
  <path d="M13.2 8.3C13.2 7.86 13.56 7.5 14.0 7.5H14.5C14.94 7.5 15.3 7.86 15.3 8.3V10.1C15.3 11.2 14.62 12.1 13.65 12.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/>
</svg>`,

	// Apple Music quote.bubble.fill icon.
	"lyrics-fill": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path fill-rule="evenodd" clip-rule="evenodd" d="M5.4 3.2H18.6C20.15 3.2 21.4 4.45 21.4 6V14.8C21.4 16.35 20.15 17.6 18.6 17.6H12.4L7.7 21C7.08 21.45 6.2 21.01 6.2 20.24V17.6H5.4C3.85 17.6 2.6 16.35 2.6 14.8V6C2.6 4.45 3.85 3.2 5.4 3.2ZM8.3 7.8C8.3 7.3 8.7 6.9 9.2 6.9H9.9C10.4 6.9 10.8 7.3 10.8 7.8V9.8C10.8 11.08 10.02 12.08 8.95 12.55C8.58 12.71 8.15 12.49 8.05 12.1C7.96 11.77 8.14 11.43 8.45 11.27C8.92 11.03 9.24 10.58 9.29 10.02H9.2C8.7 10.02 8.3 9.62 8.3 9.12V7.8ZM13.1 7.8C13.1 7.3 13.5 6.9 14 6.9H14.7C15.2 6.9 15.6 7.3 15.6 7.8V9.8C15.6 11.08 14.82 12.08 13.75 12.55C13.38 12.71 12.95 12.49 12.85 12.1C12.76 11.77 12.94 11.43 13.25 11.27C13.72 11.03 14.04 10.58 14.09 10.02H14C13.5 10.02 13.1 9.62 13.1 9.12V7.8Z" fill="currentColor"/>
</svg>`,

	// Apple Music list.bullet queue icon.
	"queue": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <circle cx="4.6" cy="6.5" r="1.35" fill="currentColor"/>
  <rect x="8" y="5.5" width="12.5" height="2" rx="1" fill="currentColor"/>
  <circle cx="4.6" cy="12" r="1.35" fill="currentColor"/>
  <rect x="8" y="11" width="12.5" height="2" rx="1" fill="currentColor"/>
  <circle cx="4.6" cy="17.5" r="1.35" fill="currentColor"/>
  <rect x="8" y="16.5" width="12.5" height="2" rx="1" fill="currentColor"/>
</svg>`,

	// Solid Apple speaker.fill (left of volume bar).
	"speaker-low": `<svg viewBox="0 0 16 16" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M2.5 6.1C2.5 5.66 2.86 5.3 3.3 5.3H5.55L9.25 2.45C9.8 2.02 10.6 2.41 10.6 3.11V12.89C10.6 13.59 9.8 13.98 9.25 13.55L5.55 10.7H3.3C2.86 10.7 2.5 10.34 2.5 9.9V6.1Z" fill="currentColor"/>
</svg>`,

	// Solid Apple speaker.wave.3.fill (right of volume bar).
	"speaker-high": `<svg viewBox="0 0 22 18" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M1.8 6.8C1.8 6.36 2.16 6 2.6 6H4.8L8.4 3.2C8.95 2.77 9.75 3.16 9.75 3.86V14.14C9.75 14.84 8.95 15.23 8.4 14.8L4.8 12H2.6C2.16 12 1.8 11.64 1.8 11.2V6.8Z" fill="currentColor"/>
  <path d="M12.3 6.3C13.15 7.2 13.6 8.05 13.6 9C13.6 9.95 13.15 10.8 12.3 11.7" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/>
  <path d="M14.9 4.35C16.25 5.7 16.95 7.25 16.95 9C16.95 10.75 16.25 12.3 14.9 13.65" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/>
  <path d="M17.5 2.4C19.35 4.25 20.3 6.45 20.3 9C20.3 11.55 19.35 13.75 17.5 15.6" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/>
</svg>`,

	// Muted speaker.
	"speaker-mute": `<svg viewBox="0 0 18 16" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M2.2 6.1C2.2 5.66 2.56 5.3 3 5.3H5.2L8.85 2.45C9.4 2.02 10.2 2.41 10.2 3.11V12.89C10.2 13.59 9.4 13.98 8.85 13.55L5.2 10.7H3C2.56 10.7 2.2 10.34 2.2 9.9V6.1Z" fill="currentColor"/>
  <path d="M12.5 5.8L16.3 10.2M16.3 5.8L12.5 10.2" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/>
</svg>`,

	// Repeat-1 icon.
	"repeat-one": `<svg viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
  <path d="M17 2L21 6L17 10" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>
  <path d="M3 11V9C3 7.34 4.34 6 6 6H20.5" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>
  <path d="M7 22L3 18L7 14" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>
  <path d="M21 13V15C21 16.66 19.66 18 18 18H3.5" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>
  <path d="M12.2 9.2V14.8M12.2 9.2L10.7 10.4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`,
}
