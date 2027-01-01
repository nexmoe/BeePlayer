package sidebar

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
)

// ---------------------------------------------------------------------------
// Isometric Sidebar Empty-State Illustrations (shared dark + BrandBlue grammar)
// Tight viewBox="0 0 164 108", projection: matrix(0.866 0.5 -0.866 0.5 82 cy)
// Base bottom cy=67, base top cy=62, hero shell cy=46.5, hero top cy=44.
// ---------------------------------------------------------------------------

// vidbeeNoSubtitlesIllustration returns the crisp isometric video frame + waveform +
// lifted subtitle pill illustration used by the Transcript empty state.
var vidbeeNoSubtitlesIllustration = sync.OnceValue(func() *ui.SVG {
	return emptystate.ParseIllustration(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <polygon points="-19,-13.5 -19,-4.5 -11.5,-9" fill="none" stroke="#888E96" stroke-opacity="0.72" stroke-width="1.35" stroke-linejoin="round"/>
    <line x1="-6.5" y1="-10.5" x2="-6.5" y2="-7.5" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="-2.8" y1="-12.5" x2="-2.8" y2="-5.5" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="0.9" y1="-11.2" x2="0.9" y2="-6.8" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="4.6" y1="-14.5" x2="4.6" y2="-3.5" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="8.3" y1="-12.8" x2="8.3" y2="-5.2" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="12" y1="-15.2" x2="12" y2="-2.8" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="15.7" y1="-13.4" x2="15.7" y2="-4.6" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="19.4" y1="-11.4" x2="19.4" y2="-6.6" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="23.1" y1="-12.4" x2="23.1" y2="-5.6" stroke="#888E96" stroke-opacity="0.62" stroke-width="1.65" stroke-linecap="round"/>
    <rect x="-23" y="4" width="46" height="12" rx="6" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="51.7" y1="43" x2="51.7" y2="58.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="90.7" y1="63" x2="90.7" y2="78.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-23" y="4" width="46" height="12" rx="6" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-23" y="4" width="46" height="12" rx="6" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <line x1="-15" y1="10" x2="15" y2="10" stroke="#5393FF" stroke-width="2.8" stroke-linecap="round"/>
  </g>
</svg>`)
})

// emptyIllusBitmapSubtitles renders an isometric video slab with a lifted image-subtitle frame.
var emptyIllusBitmapSubtitles = sync.OnceValue(func() *ui.SVG {
	return emptystate.ParseIllustration(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <polygon points="-21,-16 -21,-9 -15,-12.5" fill="none" stroke="#888E96" stroke-opacity="0.65" stroke-width="1.35" stroke-linejoin="round"/>
    <line x1="-10" y1="-14" x2="15" y2="-14" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="-10" y1="-10" x2="5" y2="-10" stroke="#888E96" stroke-opacity="0.42" stroke-width="1.6" stroke-linecap="round"/>
    <rect x="-20" y="-1" width="40" height="18" rx="4.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="51.7" y1="45.2" x2="51.7" y2="60.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="84.3" y1="64" x2="84.3" y2="79.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="98.5" y1="56.2" x2="98.5" y2="71.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-20" y="-1" width="40" height="18" rx="4.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-20" y="-1" width="40" height="18" rx="4.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="-11" cy="5" r="2.2" fill="#5393FF"/>
    <path d="M-14.5 13 L-6 6.2 L-0.5 10.6 L6.2 5.2 L14.5 13" stroke="#5393FF" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
  </g>
</svg>`)
})
