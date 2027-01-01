package emptystate

import (
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

type themedSVGEntry struct {
	darkRaw   string
	lightOnce sync.Once
	lightSVG  *ui.SVG
}

var themedIllustrations sync.Map // map[*ui.SVG]*themedSVGEntry

var lightIllustrationReplacer = strings.NewReplacer(
	// Base bottom 3D extrusion slab
	`fill="#23252A" fill-opacity="0.72" stroke="#363A42"`,
	`fill="#DDE3EC" fill-opacity="0.92" stroke="#C7D0DD"`,
	`fill="#252525" fill-opacity="0.72" stroke="#3A3A3A"`,
	`fill="#E5E5E5" fill-opacity="0.92" stroke="#D4D4D4"`,
	// Base top platform slab
	`fill="#18191D" stroke="#3A3F47"`,
	`fill="#FFFFFF" stroke="#CDD5E0"`,
	`fill="#191919" stroke="#3F3F3F"`,
	`fill="#FFFFFF" stroke="#D4D4D4"`,
	// Inner recessed cavity well (must precede generic #0A0A0B / #0A0A0A replacement)
	`fill="#0A0A0B" stroke="#32363E"`,
	`fill="#F1F4F9" stroke="#DCE2EC"`,
	`fill="#0A0A0A" stroke="#363636"`,
	`fill="#F4F4F4" stroke="#E2E2E2"`,
	// Lifted hero 3D extrusion in transferBase (Folder / Download)
	`fill="#234576"`,
	`fill="#C8DFFD"`,
	// Lifted hero top face & hollow node fills
	`fill="#0A0A0B"`,
	`fill="#FFFFFF"`,
	`fill="#0A0A0A"`,
	`fill="#FFFFFF"`,
	// Muted detail wireframes (rows, waveforms, ticks, slots)
	`#888E96`,
	`#64748B`,
	`#909090`,
	`#737373`,
	// Brand blue accent -> richer contrast on light surfaces
	`#5393FF`,
	`#3B82F6`,
)

func lightModeIllustrationSVG(darkRaw string) string {
	return lightIllustrationReplacer.Replace(darkRaw)
}

// ParseIllustration parses a dark-mode isometric empty-state SVG and registers
// its matching light-mode variant so Render can switch seamlessly with theme.
func ParseIllustration(darkRaw string) *ui.SVG {
	dark := ui.MustParseSVG([]byte(darkRaw))
	themedIllustrations.Store(dark, &themedSVGEntry{darkRaw: darkRaw})
	return dark
}

func resolveIllustration(svg *ui.SVG, light bool) *ui.SVG {
	if !light || svg == nil {
		return svg
	}
	v, ok := themedIllustrations.Load(svg)
	if !ok {
		return svg
	}
	entry := v.(*themedSVGEntry)
	entry.lightOnce.Do(func() {
		entry.lightSVG = ui.MustParseSVG([]byte(lightModeIllustrationSVG(entry.darkRaw)))
	})
	return entry.lightSVG
}

type cachedEmptySVG struct {
	once sync.Once
	svg  *ui.SVG
}

func (c *cachedEmptySVG) get(raw string) *ui.SVG {
	c.once.Do(func() {
		c.svg = ParseIllustration(raw)
	})
	return c.svg
}

var svgPlaylistEmpty cachedEmptySVG

// MediaIllustration renders an isometric queue tray with dimmed rows and a lifted blue media card.
func MediaIllustration() *ui.SVG {
	return svgPlaylistEmpty.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-23" y="-17" width="46" height="14" rx="4" fill="#5393FF" fill-opacity="0.16"/>
    <rect x="-22" y="0.5" width="12.5" height="8" rx="2" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.2"/>
    <line x1="-5.5" y1="2.8" x2="19" y2="2.8" stroke="#888E96" stroke-opacity="0.58" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="-5.5" y1="6.4" x2="8.5" y2="6.4" stroke="#888E96" stroke-opacity="0.40" stroke-width="1.6" stroke-linecap="round"/>
    <rect x="-22" y="11.5" width="12.5" height="8" rx="2" stroke="#888E96" stroke-opacity="0.42" stroke-width="1.2"/>
    <line x1="-5.5" y1="13.8" x2="14.5" y2="13.8" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="-5.5" y1="17.4" x2="5.5" y2="17.4" stroke="#888E96" stroke-opacity="0.32" stroke-width="1.6" stroke-linecap="round"/>
  </g>
  <line x1="66.1" y1="33.9" x2="66.1" y2="49.4" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="103.8" y1="55.7" x2="103.8" y2="71.2" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-23" y="-17" width="46" height="14" rx="4" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-23" y="-17" width="46" height="14" rx="4" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <polygon points="-15.5,-13.2 -15.5,-6.8 -9.8,-10" fill="#5393FF" stroke="#5393FF" stroke-width="1" stroke-linejoin="round"/>
    <line x1="-4" y1="-11.7" x2="15.5" y2="-11.7" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <line x1="-4" y1="-7.9" x2="8" y2="-7.9" stroke="#5393FF" stroke-opacity="0.65" stroke-width="1.7" stroke-linecap="round"/>
  </g>
</svg>`)
}

var svgSearchEmpty cachedEmptySVG

// SearchIllustration renders an isometric list card with a lifted blue magnifying glass.
func SearchIllustration() *ui.SVG {
	return svgSearchEmpty.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-21" y1="-14.5" x2="17" y2="-14.5" stroke="#888E96" stroke-opacity="0.42" stroke-width="1.7" stroke-linecap="round"/>
    <line x1="-21" y1="-5" x2="10" y2="-5" stroke="#888E96" stroke-opacity="0.36" stroke-width="1.7" stroke-linecap="round"/>
    <line x1="-21" y1="4.5" x2="19" y2="4.5" stroke="#888E96" stroke-opacity="0.36" stroke-width="1.7" stroke-linecap="round"/>
    <line x1="-21" y1="14" x2="6" y2="14" stroke="#888E96" stroke-opacity="0.30" stroke-width="1.7" stroke-linecap="round"/>
    <circle cx="-4" cy="-3" r="13.5" fill="#5393FF" fill-opacity="0.16"/>
    <line x1="9.5" y1="-3" x2="22" y2="-3" stroke="#5393FF" stroke-opacity="0.18" stroke-width="4.6" stroke-linecap="round"/>
  </g>
  <line x1="64.6" y1="43" x2="64.6" y2="58.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="81.1" y1="52.5" x2="81.1" y2="68" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="103.7" y1="56" x2="103.7" y2="71.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <line x1="9.5" y1="-3" x2="22" y2="-3" stroke="#5393FF" stroke-opacity="0.65" stroke-width="4.3" stroke-linecap="round"/>
    <circle cx="-4" cy="-3" r="13.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <line x1="9.5" y1="-3" x2="22" y2="-3" stroke="#5393FF" stroke-width="3.7" stroke-linecap="round"/>
    <circle cx="-4" cy="-3" r="13.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.75"/>
    <line x1="-8.8" y1="-3" x2="0.8" y2="-3" stroke="#5393FF" stroke-width="2.1" stroke-linecap="round"/>
  </g>
</svg>`)
}

var svgHistoryEmpty cachedEmptySVG

// HistoryIllustration renders an isometric archive plate with a floating blue clock disc.
func HistoryIllustration() *ui.SVG {
	return svgHistoryEmpty.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-22" y1="-16" x2="-10" y2="-16" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.6" stroke-linecap="round"/>
    <line x1="10" y1="16" x2="22" y2="16" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.6" stroke-linecap="round"/>
    <circle cx="0" cy="0" r="14.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="64.2" y1="46.5" x2="64.2" y2="62" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="99.8" y1="46.5" x2="99.8" y2="62" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <circle cx="0" cy="0" r="14.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <circle cx="0" cy="0" r="14.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.7"/>
    <line x1="0" y1="0" x2="0" y2="-7.8" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <line x1="0" y1="0" x2="6.5" y2="3.2" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <circle cx="0" cy="0" r="1.9" fill="#5393FF"/>
  </g>
</svg>`)
}

var svgPluginsEmpty cachedEmptySVG

// PluginsIllustration renders an isometric 2x2 extension board with a lifted glowing plugin module.
func PluginsIllustration() *ui.SVG {
	return svgPluginsEmpty.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-24" y="-19" width="21" height="17" rx="4" stroke="#888E96" stroke-opacity="0.46" stroke-width="1.2"/>
    <rect x="-24" y="2" width="21" height="17" rx="4" stroke="#888E96" stroke-opacity="0.46" stroke-width="1.2"/>
    <rect x="1" y="2" width="23" height="17" rx="4" stroke="#888E96" stroke-opacity="0.46" stroke-width="1.2"/>
    <rect x="1" y="-19" width="23" height="19" rx="4" fill="#5393FF" fill-opacity="0.18"/>
  </g>
  <line x1="84.3" y1="46.4" x2="84.3" y2="62.9" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="102.2" y1="56.6" x2="102.2" y2="73.2" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="117.5" y1="48.2" x2="117.5" y2="64.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 45.5)">
    <rect x="1" y="-19" width="23" height="19" rx="4" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 43)">
    <rect x="1" y="-19" width="23" height="19" rx="4" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <line x1="12.5" y1="-14" x2="12.5" y2="-5" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <line x1="8" y1="-9.5" x2="17" y2="-9.5" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
  </g>
</svg>`)
}

var folderSVG, downloadSVG cachedEmptySVG

const transferBase = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-22" y="-15" width="44" height="30" rx="4" fill="#5393FF" fill-opacity="0.18"/>
  </g>
  <path d="M76 36v18 M88 70v18" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 47)">
    <rect x="-22" y="-15" width="44" height="30" rx="4" fill="#234576" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-22" y="-15" width="44" height="30" rx="4" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
`

// FolderIllustration depicts a lifted folder for source and directory states.
func FolderIllustration() *ui.SVG {
	return folderSVG.get(transferBase + `
    <path d="M-13 -7h9l3 3h14v12h-26z" stroke="#5393FF" stroke-width="2" stroke-linejoin="round"/>
  </g>
</svg>`)
}

// DownloadIllustration depicts a download arrow over a tray.
func DownloadIllustration() *ui.SVG {
	return downloadSVG.get(transferBase + `
    <path d="M0 -9v12 M-5 -2l5 5 5-5 M-11 4v5h22v-5" stroke="#5393FF" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
  </g>
</svg>`)
}
