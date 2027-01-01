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

type cachedSVG struct {
	once sync.Once
	svg  *ui.SVG
}

func (c *cachedSVG) get(raw string) *ui.SVG {
	c.once.Do(func() {
		c.svg = emptystate.ParseIllustration(raw)
	})
	return c.svg
}

var (
	svgNoSubtitles     cachedSVG
	svgBitmapSubtitles cachedSVG

	svgOverviewEmpty  cachedSVG
	svgAgentSetup     cachedSVG
	svgChatEmpty      cachedSVG
	svgSkillMindmap   cachedSVG
	svgSkillFAQ       cachedSVG
	svgSkillTranslate cachedSVG
	svgSkillDefault   cachedSVG
)

// vidbeeNoSubtitlesIllustration returns the crisp isometric video frame + waveform +
// lifted subtitle pill illustration used by the Transcript empty state.
func vidbeeNoSubtitlesIllustration() *ui.SVG {
	return svgNoSubtitles.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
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
}

// emptyIllusBitmapSubtitles renders an isometric video slab with a lifted image-subtitle frame.
func emptyIllusBitmapSubtitles() *ui.SVG {
	return svgBitmapSubtitles.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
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
}

// emptyIllusOverview renders an isometric video summary card with quote grooves and a lifted sparkle card.
func emptyIllusOverview() *ui.SVG {
	return svgOverviewEmpty.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-21" y="-17" width="42" height="19" rx="5" fill="#5393FF" fill-opacity="0.16"/>
    <line x1="-21" y1="8.5" x2="-21" y2="17" stroke="#888E96" stroke-opacity="0.68" stroke-width="2" stroke-linecap="round"/>
    <line x1="-15" y1="10.5" x2="17" y2="10.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="-15" y1="15" x2="7.5" y2="15" stroke="#888E96" stroke-opacity="0.40" stroke-width="1.6" stroke-linecap="round"/>
  </g>
  <line x1="64" y1="37.3" x2="64" y2="52.8" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="97.9" y1="56.9" x2="97.9" y2="72.4" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-21" y="-17" width="42" height="19" rx="5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-21" y="-17" width="42" height="19" rx="5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <path d="M-11 -13.2 L-9.3 -9 L-5.2 -7.5 L-9.3 -6 L-11 -1.8 L-12.7 -6 L-16.8 -7.5 L-12.7 -9 Z" fill="#5393FF"/>
    <line x1="-1" y1="-11.8" x2="15" y2="-11.8" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <line x1="-1" y1="-7.5" x2="12" y2="-7.5" stroke="#5393FF" stroke-opacity="0.80" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="-1" y1="-3.2" x2="8" y2="-3.2" stroke="#5393FF" stroke-opacity="0.55" stroke-width="1.8" stroke-linecap="round"/>
  </g>
</svg>`)
}

// emptyIllusAgentSetup renders an isometric workbench circuit slab with a lifted blue CLI/AI chip.
func emptyIllusAgentSetup() *ui.SVG {
	return svgAgentSetup.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-24.5" y1="-4.5" x2="-16" y2="-4.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="-24.5" y1="4.5" x2="-16" y2="4.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="16" y1="-4.5" x2="24.5" y2="-4.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="16" y1="4.5" x2="24.5" y2="4.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="-4.5" y1="-20.5" x2="-4.5" y2="-15" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="4.5" y1="-20.5" x2="4.5" y2="-15" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="-4.5" y1="15" x2="-4.5" y2="20.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="4.5" y1="15" x2="4.5" y2="20.5" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.4" stroke-linecap="round"/>
    <rect x="-15" y="-14" width="30" height="28" rx="6.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="60" y1="46" x2="60" y2="61.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="82.9" y1="59.2" x2="82.9" y2="74.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="104" y1="47" x2="104" y2="62.5" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-15" y="-14" width="30" height="28" rx="6.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-15" y="-14" width="30" height="28" rx="6.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <path d="M-7.5 -4.5 L-1.8 0.5 L-7.5 5.5" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>
    <line x1="1.5" y1="5.5" x2="8.5" y2="5.5" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <circle cx="7" cy="-5.2" r="2.1" fill="#5393FF"/>
  </g>
</svg>`)
}

// emptyIllusChat renders an isometric video backdrop with a lifted glowing AI chat bubble.
func emptyIllusChat() *ui.SVG {
	return svgChatEmpty.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <polygon points="-21,-16.5 -21,-9.5 -15,-13" fill="none" stroke="#888E96" stroke-opacity="0.65" stroke-width="1.35" stroke-linejoin="round"/>
    <line x1="-10" y1="-14.5" x2="16" y2="-14.5" stroke="#888E96" stroke-opacity="0.52" stroke-width="1.75" stroke-linecap="round"/>
    <line x1="-10" y1="-10.5" x2="6" y2="-10.5" stroke="#888E96" stroke-opacity="0.38" stroke-width="1.55" stroke-linecap="round"/>
    <rect x="-19" y="-2" width="38" height="19" rx="7" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="54.3" y1="45.5" x2="54.3" y2="61" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="83.7" y1="62.5" x2="83.7" y2="78" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="97.2" y1="55.2" x2="97.2" y2="70.8" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-19" y="-2" width="38" height="19" rx="7" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-19" y="-2" width="38" height="19" rx="7" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <line x1="-11" y1="4.5" x2="10" y2="4.5" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <line x1="-11" y1="10.2" x2="2.5" y2="10.2" stroke="#5393FF" stroke-opacity="0.70" stroke-width="2.2" stroke-linecap="round"/>
    <circle cx="10.5" cy="10.2" r="1.9" fill="#5393FF"/>
  </g>
</svg>`)
}

// emptyIllusSkill returns a tailored isometric illustration for an Agent skill tab.
func emptyIllusSkill(skillName string) *ui.SVG {
	switch skillName {
	case "create-mindmap":
		return emptyIllusSkillMindmap()
	case "generate-faq":
		return emptyIllusSkillFAQ()
	case "translate":
		return emptyIllusSkillTranslate()
	default:
		return emptyIllusSkillDefault()
	}
}

func emptyIllusSkillMindmap() *ui.SVG {
	return svgSkillMindmap.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-21" y1="-17" x2="8" y2="-17" stroke="#888E96" stroke-opacity="0.40" stroke-width="1.6" stroke-linecap="round"/>
    <rect x="-20" y="-11" width="40" height="22" rx="5.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="57.5" y1="42.1" x2="57.5" y2="57.6" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="89.5" y1="60.6" x2="89.5" y2="76.2" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="106.5" y1="51.1" x2="106.5" y2="66.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-20" y="-11" width="40" height="22" rx="5.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-20" y="-11" width="40" height="22" rx="5.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <path d="M-7 0 L2 -5.8 L8.5 -5.8" stroke="#5393FF" stroke-opacity="0.75" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
    <line x1="-7" y1="0" x2="9.5" y2="0" stroke="#5393FF" stroke-opacity="0.75" stroke-width="1.5" stroke-linecap="round"/>
    <path d="M-7 0 L2 5.8 L8.5 5.8" stroke="#5393FF" stroke-opacity="0.75" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
    <circle cx="-10" cy="0" r="3.4" fill="#5393FF"/>
    <circle cx="11" cy="-5.8" r="2.3" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="12" cy="0" r="2.3" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="11" cy="5.8" r="2.3" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
  </g>
</svg>`)
}

func emptyIllusSkillFAQ() *ui.SVG {
	return svgSkillFAQ.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-21" y="-16" width="42" height="19" rx="5" fill="#5393FF" fill-opacity="0.16"/>
    <circle cx="-17" cy="12" r="2.4" stroke="#888E96" stroke-opacity="0.55" stroke-width="1.3"/>
    <line x1="-10.5" y1="10.2" x2="17" y2="10.2" stroke="#888E96" stroke-opacity="0.52" stroke-width="1.75" stroke-linecap="round"/>
    <line x1="-10.5" y1="14.2" x2="8.5" y2="14.2" stroke="#888E96" stroke-opacity="0.38" stroke-width="1.55" stroke-linecap="round"/>
  </g>
  <line x1="63.1" y1="37.8" x2="63.1" y2="53.3" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="97.1" y1="57.4" x2="97.1" y2="72.9" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-21" y="-16" width="42" height="19" rx="5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-21" y="-16" width="42" height="19" rx="5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="-11" cy="-6.5" r="5.2" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="-11" cy="-6.5" r="1.8" fill="#5393FF"/>
    <line x1="-1" y1="-9.8" x2="15" y2="-9.8" stroke="#5393FF" stroke-width="2.2" stroke-linecap="round"/>
    <line x1="-1" y1="-4.8" x2="11" y2="-4.8" stroke="#5393FF" stroke-opacity="0.68" stroke-width="1.8" stroke-linecap="round"/>
  </g>
</svg>`)
}

func emptyIllusSkillTranslate() *ui.SVG {
	return svgSkillTranslate.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <rect x="-23" y="-13" width="21" height="26" rx="4.5" stroke="#888E96" stroke-opacity="0.50" stroke-width="1.25"/>
    <line x1="-18" y1="-6" x2="-7" y2="-6" stroke="#888E96" stroke-opacity="0.58" stroke-width="1.75" stroke-linecap="round"/>
    <line x1="-18" y1="0" x2="-9.5" y2="0" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.65" stroke-linecap="round"/>
    <line x1="-18" y1="6" x2="-8" y2="6" stroke="#888E96" stroke-opacity="0.38" stroke-width="1.65" stroke-linecap="round"/>
    <rect x="2" y="-13" width="21" height="26" rx="4.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="74.2" y1="54.2" x2="74.2" y2="69.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="90.3" y1="63.5" x2="90.3" y2="79" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="111.4" y1="51.7" x2="111.4" y2="67.2" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="2" y="-13" width="21" height="26" rx="4.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="2" y="-13" width="21" height="26" rx="4.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <line x1="7" y1="-6" x2="18" y2="-6" stroke="#5393FF" stroke-width="2.1" stroke-linecap="round"/>
    <line x1="7" y1="0" x2="15.5" y2="0" stroke="#5393FF" stroke-opacity="0.82" stroke-width="1.9" stroke-linecap="round"/>
    <line x1="7" y1="6" x2="17" y2="6" stroke="#5393FF" stroke-opacity="0.60" stroke-width="1.9" stroke-linecap="round"/>
  </g>
</svg>`)
}

func emptyIllusSkillDefault() *ui.SVG {
	return svgSkillDefault.get(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 164 108" fill="none">
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 67)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#23252A" fill-opacity="0.72" stroke="#363A42" stroke-width="1.25"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 62)">
    <rect x="-42" y="-36" width="84" height="72" rx="11" fill="#18191D" stroke="#3A3F47" stroke-width="1.25"/>
    <rect x="-29" y="-24" width="58" height="48" rx="5.5" fill="#0A0A0B" stroke="#32363E" stroke-width="1.15"/>
    <line x1="-20" y1="-15" x2="10" y2="-15" stroke="#888E96" stroke-opacity="0.45" stroke-width="1.7" stroke-linecap="round"/>
    <rect x="-20" y="-7" width="40" height="21" rx="5.5" fill="#5393FF" fill-opacity="0.16"/>
  </g>
  <line x1="54.9" y1="43.6" x2="54.9" y2="59.1" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="86.9" y1="62.1" x2="86.9" y2="77.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <line x1="103" y1="53.1" x2="103" y2="68.7" stroke="#5393FF" stroke-opacity="0.45" stroke-width="1.1" stroke-dasharray="2.5 2.5"/>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 46.5)">
    <rect x="-20" y="-7" width="40" height="21" rx="5.5" fill="#5393FF" fill-opacity="0.28" stroke="#5393FF" stroke-opacity="0.7" stroke-width="1.2"/>
  </g>
  <g transform="matrix(0.866 0.5 -0.866 0.5 82 44)">
    <rect x="-20" y="-7" width="40" height="21" rx="5.5" fill="#0A0A0B" stroke="#5393FF" stroke-width="1.6"/>
    <circle cx="-12" cy="-1.2" r="1.9" fill="#5393FF"/>
    <line x1="-6" y1="-1.2" x2="13" y2="-1.2" stroke="#5393FF" stroke-width="2" stroke-linecap="round"/>
    <circle cx="-12" cy="3.8" r="1.9" fill="#5393FF" fill-opacity="0.78"/>
    <line x1="-6" y1="3.8" x2="10" y2="3.8" stroke="#5393FF" stroke-opacity="0.78" stroke-width="2" stroke-linecap="round"/>
    <circle cx="-12" cy="8.8" r="1.9" fill="#5393FF" fill-opacity="0.56"/>
    <line x1="-6" y1="8.8" x2="6" y2="8.8" stroke="#5393FF" stroke-opacity="0.56" stroke-width="2" stroke-linecap="round"/>
  </g>
</svg>`)
}
