package sidebar

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarEmptyAction configures a primary or secondary CTA pill in a sidebar empty screen.
type sidebarEmptyAction struct {
	Label     string
	AriaLabel string
	Primary   bool
	Disabled  func() bool
	TextFn    func() string
	OnClick   func()
}

// sidebarEmptyStateConfig defines BeePlayer's desktop-proportioned sidebar empty screen:
// tight isometric illustration (~138px drawn width) -> 15px semibold title -> 12.5px
// calm description (max 268px) -> desktop-scale 34px rounded-9 CTA pill(s).
type sidebarEmptyStateConfig struct {
	Label        string
	Illustration *ui.SVG
	Title        string
	Description  string
	Actions      []sidebarEmptyAction
	Compact      bool
	FillHeight   bool
	MinHeight    ui.Reader[float32]
}

func renderSidebarEmptyState(cfg sidebarEmptyStateConfig) {
	tk := cinemaSidebarTokens

	// Optical desktop scale harmonized with the 420px cinema sidebar chrome:
	//   Illustration drawn width ~138px (168x110 tight viewBox)
	//   Title 15px Semibold -> 6px gap -> Desc 12.5px (max 268px) -> 18px gap -> 34px button(s)
	illusW, illusH := float32(168), float32(110)
	illusMB := float32(14)
	padTop, padH, padBot := float32(20), float32(24), float32(36)
	titleSize := float32(15)
	descSize := float32(12.5)
	descLH := float32(1.55)
	descMT := float32(6)
	descMaxW := float32(268)
	actionsMT := float32(18)
	actionsGap := float32(8)
	btnH := float32(34)
	btnRadius := float32(9)
	btnFontSize := float32(13)
	btnPadH := float32(18)
	primaryMinW := float32(136)
	secondaryMinW := float32(104)
	if len(cfg.Actions) > 1 {
		primaryMinW = 112
		btnPadH = 14
	}

	if cfg.MinHeight != nil && !cfg.Compact {
		padTop, padH, padBot = 12, 4, 24
	}
	if cfg.Compact {
		illusW, illusH = 124, 82
		illusMB = 10
		padTop, padH, padBot = 12, 16, 16
		titleSize = 13.5
		descSize = 12
		descLH = 1.48
		descMT = 5
		descMaxW = 228
		actionsMT = 12
		actionsGap = 8
		btnH = 30
		btnRadius = 8
		btnFontSize = 12
		btnPadH = 12
		primaryMinW = 92
		secondaryMinW = 88
	}

	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(padTop, padH, padBot, padH),
		s.Gap(0),
	}
	if cfg.FillHeight {
		attrs = append(attrs, s.Height(s.Fill), s.Grow(1))
	}
	if cfg.MinHeight != nil {
		attrs = append(attrs, s.Dynamic(func() s.Attr {
			if mh := cfg.MinHeight.Get(); mh > 0 {
				return s.MinHeight(mh)
			}
			return s.Of()
		}))
	}

	col := ui.Column().Style(attrs...)
	if cfg.Label != "" {
		col.Label(cfg.Label)
	}
	col.Children(func() {
		if cfg.Illustration != nil {
			illus := cfg.Illustration
			ui.Box().
				Style(
					s.Width(illusW),
					s.Height(illusH),
					s.Margin(0, 0, illusMB, 0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).
				Draw(func(p *ui.Painter, r ui.Rect) {
					p.Image(illus, r, ui.Contain)
				})
		}

		if cfg.Title != "" {
			ui.Text(cfg.Title).Style(
				s.FontSize(titleSize),
				s.FontWeight(s.Semibold),
				s.LineHeight(1.35),
				s.TextColor(tk.textPrimary),
				s.TextAlign(s.Center),
			)
		}

		if cfg.Description != "" {
			ui.Text(cfg.Description).Style(
				s.Margin(descMT, 0, 0, 0),
				s.FontSize(descSize),
				s.LineHeight(descLH),
				s.TextColor(tk.textSecondary),
				s.TextAlign(s.Center),
				s.MaxWidth(descMaxW),
			)
		}

		if len(cfg.Actions) > 0 {
			ui.Row().
				Style(
					s.Margin(actionsMT, 0, 0, 0),
					s.Gap(actionsGap),
					s.Wrap(true),
					s.Align(s.Center),
					s.Justify(s.Center),
				).
				Children(func() {
					for _, act := range cfg.Actions {
						a := act
						aria := a.AriaLabel
						if aria == "" {
							aria = a.Label
						}
						minW := secondaryMinW
						if a.Primary {
							minW = primaryMinW
						}

						btnStyle := []s.Attr{
							s.Height(btnH),
							s.MinWidth(minW),
							s.Padding(0, btnPadH),
							s.Radius(btnRadius),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							ui.Animate(controlPressTransition),
							s.Pressed(s.Scale(0.97)),
						}
						if a.Primary {
							btnStyle = append(btnStyle,
								s.Background(tk.accent),
								s.TextColor(tk.accentText),
								s.Hover(s.Background(tk.accent.Alpha(0.90))),
							)
						} else {
							btnStyle = append(btnStyle,
								s.Background(s.RGBA(255, 255, 255, 0.06)),
								s.BorderWidth(1),
								s.BorderColor(tk.border),
								s.TextColor(tk.textPrimary),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11)), s.BorderColor(tk.inputHoverBorder)),
							)
						}

						btn := ui.ButtonBase().
							Label(aria).
							Style(btnStyle...)
						if a.Disabled != nil {
							btn.Disabled(a.Disabled)
						}
						if a.OnClick != nil {
							btn.OnClick(a.OnClick)
						}
						btn.Children(func() {
							if a.TextFn != nil {
								ui.Text(a.TextFn).Style(
									s.FontSize(btnFontSize),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
								)
								return
							}
							ui.Text(a.Label).Style(
								s.FontSize(btnFontSize),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
							)
						})
					}
				})
		}
	})
}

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
		c.svg = ui.MustParseSVG([]byte(raw))
	})
	return c.svg
}

var (
	svgNoSubtitles     cachedSVG
	svgBitmapSubtitles cachedSVG
	svgPlaylistEmpty   cachedSVG
	svgSearchEmpty     cachedSVG
	svgOverviewEmpty   cachedSVG
	svgAgentSetup      cachedSVG
	svgChatEmpty       cachedSVG
	svgSkillMindmap    cachedSVG
	svgSkillFAQ        cachedSVG
	svgSkillTranslate  cachedSVG
	svgSkillDefault    cachedSVG
	svgHistoryEmpty    cachedSVG
	svgPluginsEmpty    cachedSVG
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

// emptyIllusPlaylist renders an isometric queue tray with dimmed rows and a lifted blue media card.
func emptyIllusPlaylist() *ui.SVG {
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

// emptyIllusSearchEmpty renders an isometric list card with a lifted blue magnifying glass.
func emptyIllusSearchEmpty() *ui.SVG {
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

// emptyIllusHistory renders an isometric archive plate with a floating blue clock disc.
func emptyIllusHistory() *ui.SVG {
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

// emptyIllusPlugins renders an isometric 2x2 extension board with a lifted glowing plugin module.
func emptyIllusPlugins() *ui.SVG {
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
