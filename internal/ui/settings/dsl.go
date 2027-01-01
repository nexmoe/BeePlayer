package settings

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var (
	settingsNavTransition      = studio.NavTransition
	settingsRowTransition      = studio.RowTransition
	chevronRotateTransition    = studio.ChevronRotateTransition
	disclosureRevealTransition = studio.DisclosureRevealTransition
)

// Stable page identifiers matching BeePlayer's 13 settings pages (plus legacy aliases).
const (
	PageGeneral      = "general"
	PageLibrary      = "library"
	PageDownloads    = "downloads"
	PageSync         = "sync"
	PagePlayback     = "playback"
	PageUI           = "ui"
	PageVideo        = "video"
	PageAudio        = "audio"
	PageSubtitles    = "subtitles"
	PageControl      = "control"
	PageKeyBindings  = "keybindings"
	PageStorage      = "storage"
	PageAssociations = "associations"
	PageNetwork      = "network"
	PageAI           = "ai"
	PagePlugin       = "plugin"
	PageAdvanced     = "advanced"
	PageUtilities    = "utilities"
)

// kubaiColors captures the exact icons.kubai.design light and dark studio palette.
type kubaiColors struct {
	dark bool

	canvas        s.Color // --background
	sidebarBg     s.Color // --sidebar
	sidebarBorder s.Color // --sidebar-border
	cardBg        s.Color // --card
	cardBorder    s.Color // --border
	tileSurface   s.Color // --surface
	mutedBg       s.Color // --muted / --secondary / --sidebar-accent
	hoverBg       s.Color // --surface-hover
	pressedBg     s.Color
	hairline      s.Color

	textPrimary   s.Color // --foreground
	textSecondary s.Color // --muted-foreground
	textMuted     s.Color
	iconMuted     s.Color

	// Monochrome solid primary actions (Kubai signature)
	primaryBg      s.Color // --primary
	primaryHover   s.Color
	primaryPressed s.Color
	primaryBorder  s.Color
	primaryText    s.Color // --primary-foreground

	// Raised secondary controls (buttons, selects)
	raisedBg      s.Color
	raisedHover   s.Color
	raisedPressed s.Color
	raisedBorder  s.Color

	// Recessed inputs / search wells
	wellBg          s.Color
	wellHoverBg     s.Color
	wellFocusBg     s.Color
	wellBorder      s.Color
	wellHoverBorder s.Color

	// Semantic & accent tokens
	brand    s.Color // --brand (#5393FF)
	positive s.Color // --positive (#00BB7F)
	warning  s.Color // --warning / stars amber
	danger   s.Color // --destructive
	ring     s.Color // --ring
	shadow   s.Color
}

func fromStudioColors(c studio.Colors) kubaiColors {
	return kubaiColors{
		dark:            c.Dark,
		canvas:          c.Canvas,
		sidebarBg:       c.SidebarBg,
		sidebarBorder:   c.SidebarBorder,
		cardBg:          c.CardBg,
		cardBorder:      c.CardBorder,
		tileSurface:     c.TileSurface,
		mutedBg:         c.MutedBg,
		hoverBg:         c.HoverBg,
		pressedBg:       c.PressedBg,
		hairline:        c.Hairline,
		textPrimary:     c.TextPrimary,
		textSecondary:   c.TextSecondary,
		textMuted:       c.TextMuted,
		iconMuted:       c.IconMuted,
		primaryBg:       c.PrimaryBg,
		primaryHover:    c.PrimaryHover,
		primaryPressed:  c.PrimaryPressed,
		primaryBorder:   c.PrimaryBorder,
		primaryText:     c.PrimaryText,
		raisedBg:        c.RaisedBg,
		raisedHover:     c.RaisedHover,
		raisedPressed:   c.RaisedPressed,
		raisedBorder:    c.RaisedBorder,
		wellBg:          c.WellBg,
		wellHoverBg:     c.WellHoverBg,
		wellFocusBg:     c.WellFocusBg,
		wellBorder:      c.WellBorder,
		wellHoverBorder: c.WellHoverBorder,
		brand:           c.Brand,
		positive:        c.Positive,
		warning:         c.Warning,
		danger:          c.Danger,
		ring:            c.Ring,
		shadow:          c.Shadow,
	}
}

func settingsEmptyStatePalette(colors func() kubaiColors) func() emptystate.Colors {
	return studio.EmptyStatePalette(func() studio.Colors { return toStudioColors(colors()) })
}

func toStudioColors(c kubaiColors) studio.Colors {
	return studio.Colors{
		Dark:            c.dark,
		Canvas:          c.canvas,
		SidebarBg:       c.sidebarBg,
		SidebarBorder:   c.sidebarBorder,
		CardBg:          c.cardBg,
		CardBorder:      c.cardBorder,
		TileSurface:     c.tileSurface,
		MutedBg:         c.mutedBg,
		HoverBg:         c.hoverBg,
		PressedBg:       c.pressedBg,
		Hairline:        c.hairline,
		TextPrimary:     c.textPrimary,
		TextSecondary:   c.textSecondary,
		TextMuted:       c.textMuted,
		IconMuted:       c.iconMuted,
		PrimaryBg:       c.primaryBg,
		PrimaryHover:    c.primaryHover,
		PrimaryPressed:  c.primaryPressed,
		PrimaryBorder:   c.primaryBorder,
		PrimaryText:     c.primaryText,
		RaisedBg:        c.raisedBg,
		RaisedHover:     c.raisedHover,
		RaisedPressed:   c.raisedPressed,
		RaisedBorder:    c.raisedBorder,
		WellBg:          c.wellBg,
		WellHoverBg:     c.wellHoverBg,
		WellFocusBg:     c.wellFocusBg,
		WellBorder:      c.wellBorder,
		WellHoverBorder: c.wellHoverBorder,
		Brand:           c.brand,
		Positive:        c.positive,
		Warning:         c.warning,
		Danger:          c.danger,
		Ring:            c.ring,
		Shadow:          c.shadow,
	}
}

var (
	kubaiLightColors  = fromStudioColors(studio.LightColors)
	kubaiDarkColors   = fromStudioColors(studio.DarkColors)
	kubaiLightUITheme = studio.LightUITheme
	kubaiDarkUITheme  = studio.DarkUITheme
)

func resolveKubaiDark(pref config.Theme, systemDark bool) bool {
	return studio.ResolveDark(pref, systemDark)
}

func resolveKubaiColors(pref config.Theme, systemDark bool) kubaiColors {
	return fromStudioColors(studio.ResolveColors(pref, systemDark))
}

func resolveKubaiTheme(pref config.Theme, systemDark bool) *ui.Theme {
	return studio.ResolveTheme(pref, systemDark)
}

// kubaiInputStyle styles native ui.TextInput with Welcome's borderless frosted input well.
func kubaiInputStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(6, 12),
		s.Radius(10),
		s.BorderWidth(0),
		s.FontSize(13),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if sc.dark {
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, 0.08)),
					s.TextColor(sc.textPrimary),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.12))),
					s.Focused(s.Background(s.RGBA(255, 255, 255, 0.15))),
				)
			}
			return s.Of(
				s.Background(s.RGBA(15, 23, 42, 0.055)),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(s.RGBA(15, 23, 42, 0.085))),
				s.Focused(s.Background(s.RGBA(15, 23, 42, 0.11))),
			)
		}),
	)
}

// kubaiSearchStyle styles native ui.SearchField matching Welcome's frosted capsule search bar.
func kubaiSearchStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(7, 28, 7, 32),
		s.Radius(18),
		s.BorderWidth(0),
		s.FontSize(13),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if sc.dark {
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, 0.08)),
					s.TextColor(sc.textPrimary),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.12))),
					s.Focused(s.Background(s.RGBA(255, 255, 255, 0.15))),
				)
			}
			return s.Of(
				s.Background(s.RGBA(15, 23, 42, 0.055)),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(s.RGBA(15, 23, 42, 0.085))),
				s.Focused(s.Background(s.RGBA(15, 23, 42, 0.11))),
			)
		}),
	)
}

// kubaiSelectStyle styles a Select control with the unified borderless tvOS frosted pill look.
func kubaiSelectStyle(colors func() kubaiColors) s.Attr {
	return studio.SelectStyle(func() studio.Colors {
		if colors().dark {
			return studio.DarkColors
		}
		return studio.LightColors
	})
}

// kubaiSecondaryBtnStyle styles native ui.Button with Welcome's borderless quiet frosted pill.
func kubaiSecondaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(32),
		s.MinHeight(32),
		s.Padding(0, 14),
		s.Radius(16),
		s.BorderWidth(0),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if sc.dark {
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, 0.08)),
					s.TextColor(sc.textPrimary),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
					s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.19))),
				)
			}
			return s.Of(
				s.Background(s.RGBA(0, 0, 0, 0.06)),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(s.RGBA(0, 0, 0, 0.11))),
				s.Pressed(s.Background(s.RGBA(0, 0, 0, 0.15))),
			)
		}),
	)
}

// kubaiPrimaryBtnStyle styles native ui.PrimaryButton with Welcome's solid monochrome pill.
func kubaiPrimaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(32),
		s.MinHeight(32),
		s.Padding(0, 15),
		s.Radius(16),
		s.BorderWidth(0),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.primaryBg),
				s.TextColor(sc.primaryText),
				s.Hover(s.Background(sc.primaryHover)),
				s.Pressed(s.Background(sc.primaryPressed)),
			)
		}),
	)
}

// kubaiDangerBtnStyle styles a destructive button as a calm tinted borderless pill.
func kubaiDangerBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(32),
		s.MinHeight(32),
		s.Padding(0, 14),
		s.Radius(16),
		s.BorderWidth(0),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.danger.Alpha(0.11)),
				s.TextColor(sc.danger),
				s.Hover(s.Background(sc.danger.Alpha(0.18))),
				s.Pressed(s.Background(sc.danger.Alpha(0.24))),
			)
		}),
	)
}

// kubaiBadgeStyle styles native ui.Badge with Kubai's calm pill treatment and tabular numerals.
func kubaiBadgeStyle(colors func() kubaiColors, tone string) s.Attr {
	return s.Of(
		s.Height(22),
		s.Padding(0, 8),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.FontSize(11.5),
		s.FontWeight(s.Medium),
		s.FontFeatures("tnum"),
		s.Dynamic(func() s.Attr {
			sc := colors()
			switch tone {
			case "brand":
				return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
			case "positive":
				return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
			case "warning":
				return s.Of(s.Background(sc.warning.Alpha(0.14)), s.TextColor(sc.warning))
			case "danger":
				return s.Of(s.Background(sc.danger.Alpha(0.14)), s.TextColor(sc.danger))
			default:
				return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
			}
		}),
	)
}

// kubaiSegmentedStyle styles native ui.Segmented as a borderless frosted pill platter.
func kubaiSegmentedStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Padding(3),
		s.Gap(2),
		s.Radius(17),
		s.BorderWidth(0),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if sc.dark {
				return s.Background(s.RGBA(255, 255, 255, 0.08))
			}
			return s.Background(s.RGBA(15, 23, 42, 0.06))
		}),
	)
}

func kubaiSegmentItemStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(28),
		s.Padding(0, 12),
		s.Radius(14),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			hovBg := s.RGBA(0, 0, 0, 0.05)
			if sc.dark {
				hovBg = s.RGBA(255, 255, 255, 0.07)
			}
			return s.Of(
				s.TextColor(sc.textSecondary),
				s.Hover(s.TextColor(sc.textPrimary), s.Background(hovBg)),
				s.Checked(
					s.Background(sc.primaryBg),
					s.TextColor(sc.primaryText),
				),
			)
		}),
	)
}

// SearchEntry carries full-text search metadata for a settings item across all pages.
type SearchEntry struct {
	PageID      string
	PageTitle   string
	PageIcon    string
	SectionID   string
	Section     string
	Title       string
	Description string
	Keywords    []string
	PrefKey     config.Key
}

// SearchIndex indexes all SearchEntry records across every settings page.
type SearchIndex struct {
	entries []SearchEntry
}

// NewSearchIndex builds a full-text search index from the given pages.
func NewSearchIndex(pages []*Page) *SearchIndex {
	idx := &SearchIndex{}
	mobile := isMobileSettings()
	for _, p := range pages {
		for _, sec := range p.Sections {
			if sec == nil || (mobile && sec.DesktopOnly) {
				continue
			}
			for _, item := range sec.Items {
				idx.collectItem(p, sec, item)
			}
		}
	}
	return idx
}

func (idx *SearchIndex) collectItem(p *Page, sec *Section, item *Item) {
	if item == nil || item.IsCardBreak {
		return
	}
	if isMobileSettings() && item.DesktopOnly {
		return
	}
	if item.Title != "" || item.Description != "" || len(item.Keywords) > 0 || item.PrefKey != "" {
		idx.entries = append(idx.entries, SearchEntry{
			PageID:      p.ID,
			PageTitle:   p.Title,
			PageIcon:    p.Icon,
			SectionID:   sec.ID,
			Section:     sec.Title,
			Title:       item.Title,
			Description: item.Description,
			Keywords:    slices.Clone(item.Keywords),
			PrefKey:     item.PrefKey,
		})
	}
	for _, child := range item.Children {
		idx.collectItem(p, sec, child)
	}
}

// Entries returns a snapshot of all indexed settings entries.
func (idx *SearchIndex) Entries() []SearchEntry {
	return slices.Clone(idx.entries)
}

// Search matches all whitespace-separated query tokens case-insensitively against
// title, description, section, page title, keywords, and preference key.
func (idx *SearchIndex) Search(query string) []SearchEntry {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return nil
	}
	type scored struct {
		entry SearchEntry
		score int
		order int
	}
	var matches []scored
	for i, e := range idx.entries {
		titleL := strings.ToLower(e.Title)
		descL := strings.ToLower(e.Description)
		secL := strings.ToLower(e.Section)
		pageL := strings.ToLower(e.PageTitle)
		keyL := strings.ToLower(string(e.PrefKey))
		kwL := strings.ToLower(strings.Join(e.Keywords, " "))
		haystack := titleL + " " + descL + " " + secL + " " + pageL + " " + keyL + " " + kwL

		ok := true
		score := 0
		for _, tok := range tokens {
			if !strings.Contains(haystack, tok) {
				ok = false
				break
			}
			switch {
			case titleL == tok:
				score += 100
			case strings.HasPrefix(titleL, tok):
				score += 60
			case strings.Contains(titleL, tok):
				score += 40
			case strings.Contains(kwL, tok) || strings.Contains(keyL, tok):
				score += 25
			case strings.Contains(secL, tok) || strings.Contains(pageL, tok):
				score += 15
			default:
				score += 10
			}
		}
		if ok {
			matches = append(matches, scored{entry: e, score: score, order: i})
		}
	}
	slices.SortStableFunc(matches, func(a, b scored) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return a.order - b.order
	})
	out := make([]SearchEntry, len(matches))
	for i, m := range matches {
		out[i] = m.entry
	}
	return out
}

// SelectOption represents a choice in SelectRow or SegmentedRow for string- or int-enum-backed preferences.
type SelectOption struct {
	Value    string
	Label    string
	IntValue int
	UseInt   bool
}

// StrOpt creates a string-valued SelectOption.
func StrOpt(value, label string) SelectOption {
	if label == "" {
		label = value
	}
	return SelectOption{Value: value, Label: label}
}

// IntOpt creates an integer-enum-valued SelectOption.
func IntOpt[T ~int](value T, label string) SelectOption {
	return SelectOption{
		Value:    strconv.Itoa(int(value)),
		Label:    label,
		IntValue: int(value),
		UseInt:   true,
	}
}

// Page represents one top-level Settings category page.
type Page struct {
	schemaPluginID  string // Owner of a compiled settingsSchema page, independent of its assigned ID.
	ID              string
	Title           string
	Icon            string
	Group           string
	ShowSubSections bool
	Sections        []*Section
}

// Section represents a titled group of settings cards within a page.
type Section struct {
	ID          string
	Title       string
	Items       []*Item
	Disabled    func() bool
	Visible     func() bool
	Frameless   bool
	DesktopOnly bool
}

// desktopOnly marks the entire section as desktop-only so it is automatically
// hidden and excluded from search on mobile platforms.
func (sec *Section) desktopOnly() *Section {
	if sec != nil {
		sec.DesktopOnly = true
	}
	return sec
}

// Item represents one declarative row or block inside a Section.
type Item struct {
	Title       string
	Description string
	Icon        string
	Keywords    []string
	PrefKey     config.Key
	Children    []*Item
	IsCardBreak bool
	DesktopOnly bool
	fullWidth   bool
	Render      func(rc *renderCtx)
}

// desktopOnly marks this settings item as desktop-only so it is automatically
// hidden and excluded from search on mobile platforms.
func (it *Item) desktopOnly() *Item {
	if it != nil {
		it.DesktopOnly = true
	}
	return it
}

// WithIcon attaches a crisp Kubai line icon to a settings row.
func (it *Item) WithIcon(icon string) *Item {
	it.Icon = icon
	return it
}

// WithFullWidth lets a CustomRow's body span the full inner card width (e.g. wide tables)
// instead of indenting to align with the row's text rail.
func (it *Item) WithFullWidth() *Item {
	it.fullWidth = true
	return it
}

// WithNested attaches indented child rows cleanly nested below a parent row
// with consistent left indentation and fine 1px inset hairlines.
func (it *Item) WithNested(children ...*Item) *Item {
	it.Children = append(it.Children, children...)
	orig := it.Render
	it.Render = func(rc *renderCtx) {
		if orig != nil {
			orig(rc)
		}
		childRC := *rc
		childRC.indent = true
		inset := rc.nestedLeftInset()
		for _, ch := range children {
			if ch == nil || ch.Render == nil || (isMobileSettings() && ch.DesktopOnly) {
				continue
			}
			renderInsetHairline(rc, inset, ch.Title)
			ch.Render(&childRC)
		}
	}
	return it
}

// WithNestedWhen attaches indented child rows below a parent row that stay
// tidily collapsed while cfg[key] is false and expand with exact 0px alignment
// and inset hairlines when true. All children remain indexed for settings search.
func (it *Item) WithNestedWhen(cfg *config.Store, key config.Key, children ...*Item) *Item {
	it.Children = append(it.Children, children...)
	orig := it.Render
	it.Render = func(rc *renderCtx) {
		if orig != nil {
			orig(rc)
		}
		showSig := bindPref(cfg, key,
			func() bool { return cfg.Bool(key) },
			func(bool) {},
		)
		ui.Show(showSig.Get, func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				childRC := *rc
				childRC.indent = true
				inset := rc.nestedLeftInset()
				for _, ch := range children {
					if ch == nil || ch.Render == nil || (isMobileSettings() && ch.DesktopOnly) {
						continue
					}
					renderInsetHairline(rc, inset, ch.Title)
					ch.Render(&childRC)
				}
			})
		})
	}
	return it
}

// CardBreak splits items within a Section into separate rounded studio cards.
func CardBreak() *Item {
	return &Item{IsCardBreak: true}
}

type renderCtx struct {
	colors        func() kubaiColors
	highlightKey  *ui.Signal[string]
	disabled      func() bool
	compact       func() bool
	bigScreen     func() bool
	bigScreenPeek func() bool
	safeApply     func(label string, apply func() error, rollback func()) error
	embedded      bool
	indent        bool
	iconColumn    bool
}

func (rc *renderCtx) isCompact() bool {
	return rc != nil && rc.compact != nil && rc.compact()
}

func (rc *renderCtx) isBigScreen() bool {
	return rc != nil && rc.bigScreen != nil && rc.bigScreen()
}

func (rc *renderCtx) isBigScreenPeek() bool {
	if rc == nil {
		return false
	}
	if rc.bigScreenPeek != nil {
		return rc.bigScreenPeek()
	}
	if rc.bigScreen != nil {
		return ui.Untrack(rc.bigScreen)
	}
	return false
}

func (rc *renderCtx) isHighlighted(title string, key config.Key) bool {
	if rc == nil || rc.highlightKey == nil {
		return false
	}
	h := rc.highlightKey.Get()
	if h == "" {
		return false
	}
	return (key != "" && h == string(key)) || h == title
}

func (rc *renderCtx) sc() kubaiColors {
	if rc != nil && rc.colors != nil {
		return rc.colors()
	}
	return kubaiDarkColors
}

func (rc *renderCtx) studioColors() studio.Colors {
	if rc.sc().dark {
		return studio.DarkColors
	}
	return studio.LightColors
}

func settingsSelect[V ui.ListValue[string]](rc *renderCtx, selected *ui.Signal[string], options V) *studio.SelectElement {
	return studio.Select(selected, options, rc.studioColors)
}

func settingsSelectNamed[V ui.ListValue[string]](rc *renderCtx, selected *ui.Signal[string], options V, name func(string) string) *studio.SelectElement {
	return studio.SelectNamed(selected, options, name, rc.studioColors)
}

func settingsSwitch(rc *renderCtx, on *ui.Signal[bool], label string) ui.Element {
	return studio.Switch(on, label, rc.studioColors)
}

func settingsCheckbox(rc *renderCtx, checked *ui.Signal[bool], label string) ui.Element {
	return studio.Checkbox(checked, label, rc.studioColors)
}

func settingsSegmented(rc *renderCtx, selected *ui.Signal[int], labels ...string) *studio.SegmentedElement {
	return studio.Segmented(selected, labels, rc.studioColors)
}

func settingsSlider(rc *renderCtx, value *ui.Signal[float64], minVal, maxVal, step float64) ui.Element {
	var sl ui.Element
	if step > 0 {
		sl = studio.Slider(value, minVal, maxVal, rc.studioColors, ui.SliderOptions{Step: step})
	} else {
		sl = studio.Slider(value, minVal, maxVal, rc.studioColors)
	}
	// Ensure smooth D-pad / Left-Right arrow stepping in TV/Big Screen & keyboard navigation.
	effStep := step
	if effStep <= 0 {
		effStep = (maxVal - minVal) / 20.0
		if effStep <= 0 {
			effStep = 1
		}
	}
	sl.OnKey(func(ev ui.KeyEvent) bool {
		if rc != nil && rc.disabled != nil && rc.disabled() {
			return false
		}
		switch ev.Key {
		case ui.KeyLeft:
			next := max(minVal, value.Peek()-effStep)
			value.Set(next)
			return true
		case ui.KeyRight:
			next := min(maxVal, value.Peek()+effStep)
			value.Set(next)
			return true
		}
		return false
	})
	return sl
}

func (rc *renderCtx) cardPadX() float32 {
	if rc != nil && rc.embedded {
		return settingsEmbeddedCardPadX
	}
	return settingsCardPadX
}

func (rc *renderCtx) nestedLeftInset() float32 {
	if rc != nil && rc.embedded {
		if rc.iconColumn {
			if rc.isCompact() {
				return settingsEmbeddedCardPadX + 12
			}
			return settingsEmbeddedCardIconInset
		}
		return settingsEmbeddedCardPadX + 14
	}
	if rc != nil && rc.iconColumn {
		if rc.isCompact() {
			return settingsCardPadX + 12
		}
		return settingsCardIconInset
	}
	return settingsCardPadX
}

func uiDispatcher() func(func()) {
	c := ui.Current()
	return func(fn func()) {
		if mygo.App.IsReady() && c != nil {
			c.Post(fn)
			return
		}
		fn()
	}
}

// bindPref mirrors a config.Store preference into a *ui.Signal[T] with two-way sync.
func bindPref[T comparable](cfg *config.Store, key config.Key, read func() T, write func(T)) *ui.Signal[T] {
	sig := ui.NewSignal(read())
	if cfg == nil {
		return sig
	}
	var syncing atomic.Bool
	initialized := false
	dispatch := uiDispatcher()
	unsub := cfg.Subscribe(key, func(config.Key, any) {
		if syncing.Load() {
			return
		}
		next := read()
		dispatch(func() {
			syncing.Store(true)
			sig.Set(next)
			syncing.Store(false)
		})
	})
	ui.OnCleanup(unsub)
	ui.Watch(sig.Get, func(v, _ T) {
		if !initialized {
			initialized = true
			return
		}
		if syncing.Load() {
			return
		}
		syncing.Store(true)
		write(v)
		syncing.Store(false)
	})
	return sig
}

func renderInsetHairline(rc *renderCtx, leftInset float32, beforeTitle string) {
	padRight := rc.cardPadX()
	ui.Box().Style(
		s.Width(s.Fill),
		s.Padding(0, padRight, 0, leftInset),
	).Children(func() {
		lbl := "Settings Inset Hairline"
		if beforeTitle != "" {
			lbl = "Hairline before " + beforeTitle
		}
		ui.Divider().Role(ui.RoleNone).Label(lbl).Style(s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if rc != nil && rc.embedded {
				if sc.dark {
					return s.Background(s.RGBA(255, 255, 255, 0.06))
				}
				return s.Background(s.RGBA(0, 0, 0, 0.055))
			}
			return s.Background(sc.hairline)
		}))
	})
}

func renderCardIconSlot(rc *renderCtx, icon, title string) {
	if rc != nil && rc.embedded {
		slot := ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(settingsEmbeddedIconWellSize),
				s.Height(settingsEmbeddedIconWellSize),
				s.Radius(settingsEmbeddedIconWellSize/2),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if icon == "" {
						return s.Background(s.Transparent)
					}
					if rc.sc().dark {
						return s.Background(s.RGBA(255, 255, 255, 0.06))
					}
					return s.Background(s.RGBA(0, 0, 0, 0.05))
				}),
			)
		if icon != "" && title != "" {
			slot.Label("Row Icon " + title)
		}
		slot.Children(func() {
			if icon != "" {
				kubaiLineIconView(icon, 15, 1.7, kubaiMutedIconColor)
			}
		})
		return
	}

	slot := ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(settingsCardIconBoxSize),
			s.Height(settingsCardIconBoxSize),
			s.Align(s.Start),
			s.Justify(s.Center),
			s.NoShrink(true),
		)
	if icon != "" && title != "" {
		slot.Label("Row Icon " + title)
	}
	slot.Children(func() {
		if icon != "" {
			kubaiLineIconView(icon, 16, 1.65, kubaiMutedIconColor)
		}
	})
}

func renderRowShell(rc *renderCtx, icon, title, desc string, key config.Key, control func()) {
	var descFn func() string
	if desc != "" {
		descFn = func() string { return desc }
	}
	renderRowShellDyn(rc, icon, title, descFn, key, control)
}

func renderCompactInlineRowShell(rc *renderCtx, icon, title, desc string, key config.Key, control func()) {
	var descFn func() string
	if desc != "" {
		descFn = func() string { return desc }
	}
	renderRowShellCore(rc, icon, title, descFn, key, false, control)
}

func renderRowShellDyn(rc *renderCtx, icon, title string, descFn func() string, key config.Key, control func()) {
	renderRowShellCore(rc, icon, title, descFn, key, true, control)
}

func renderRowShellCore(rc *renderCtx, icon, title string, descFn func() string, key config.Key, stackWhenCompact bool, control func()) {
	padX := rc.cardPadX()
	leftPad := padX
	if rc.indent {
		leftPad = rc.nestedLeftInset()
	}
	rowMinH := float32(46)
	rowPadV := float32(10)
	iconGap := settingsCardIconGap
	titleFontSize := float32(13)
	titleWeight := s.Medium
	descFontSize := float32(11.5)
	if rc != nil && rc.embedded {
		rowMinH = 54
		rowPadV = 13
		iconGap = settingsEmbeddedIconGap
		titleFontSize = 13.5
		titleWeight = s.Semibold
		descFontSize = 12
	}
	rowHoverBg := func(sc kubaiColors) s.Color {
		if rc != nil && rc.embedded {
			if sc.dark {
				return s.RGBA(255, 255, 255, 0.035)
			}
			return s.RGBA(0, 0, 0, 0.025)
		}
		return sc.hoverBg
	}
	resolveRowMetrics := func() (minH, padV, titleFS, descFS float32, semibold bool) {
		minH, padV, titleFS, descFS = rowMinH, rowPadV, titleFontSize, descFontSize
		semibold = titleWeight == s.Semibold
		if rc.isBigScreen() {
			m := SettingsTVMetrics(true, 0, 0)
			minH = max(minH, m.RowMinHeight)
			padV = max(padV, m.RowPadV)
			titleFS = m.TitleFontSize
			descFS = m.DescFontSize
			semibold = true
		} else if rc.indent {
			titleFS = 12.5
		}
		return
	}
	resolveWeight := func(semibold bool) s.Attr {
		if semibold {
			return s.FontWeight(s.Semibold)
		}
		return s.FontWeight(s.Medium)
	}

	if stackWhenCompact && rc.isCompact() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Gap(10),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				minH, padV, _, _, _ := resolveRowMetrics()
				attrs := []s.Attr{
					s.MinHeight(minH),
					s.Padding(padV, padX, padV, leftPad),
				}
				if rc.isHighlighted(title, key) {
					attrs = append(attrs, s.Background(sc.brand.Alpha(0.12)))
				} else {
					attrs = append(attrs, s.Hover(s.Background(rowHoverBg(sc))))
				}
				return s.Of(attrs...)
			}),
		).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(iconGap),
			).Children(func() {
				if !rc.indent && (icon != "" || rc.iconColumn) {
					renderCardIconSlot(rc, icon, title)
				}
				ui.Column().Role(ui.RoleNone).Label("Row Text "+title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(
						s.Dynamic(func() s.Attr {
							_, _, titleFS, _, semibold := resolveRowMetrics()
							return s.Of(
								s.FontSize(titleFS),
								resolveWeight(semibold),
								s.TextColor(rc.sc().textPrimary),
							)
						}),
					)
					if descFn != nil {
						ui.Show(func() bool { return descFn() != "" }, func() {
							ui.Text(descFn).Style(
								s.LineHeight(1.42),
								s.Dynamic(func() s.Attr {
									_, _, _, descFS, _ := resolveRowMetrics()
									return s.Of(
										s.FontSize(descFS),
										s.TextColor(rc.sc().textSecondary),
									)
								}),
							)
						})
					}
				})
			})

			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(8),
				s.Wrap(true),
			).Children(control)
		})
		return
	}

	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(iconGap),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			minH, padV, _, _, _ := resolveRowMetrics()
			attrs := []s.Attr{
				s.MinHeight(minH),
				s.Padding(padV, padX, padV, leftPad),
			}
			if rc.isHighlighted(title, key) {
				attrs = append(attrs, s.Background(sc.brand.Alpha(0.12)))
			} else {
				attrs = append(attrs, s.Hover(s.Background(rowHoverBg(sc))))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		if !rc.indent && (icon != "" || rc.iconColumn) {
			renderCardIconSlot(rc, icon, title)
		}

		ui.Column().Role(ui.RoleNone).Label("Row Text "+title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(
				s.Dynamic(func() s.Attr {
					_, _, titleFS, _, semibold := resolveRowMetrics()
					return s.Of(
						s.FontSize(titleFS),
						resolveWeight(semibold),
						s.TextColor(rc.sc().textPrimary),
					)
				}),
			)
			if descFn != nil {
				ui.Show(func() bool { return descFn() != "" }, func() {
					ui.Text(descFn).Style(
						s.LineHeight(1.42),
						s.Dynamic(func() s.Attr {
							_, _, _, descFS, _ := resolveRowMetrics()
							return s.Of(
								s.FontSize(descFS),
								s.TextColor(rc.sc().textSecondary),
							)
						}),
					)
				})
			}
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(control)
	})
}

// SwitchRow creates a boolean toggle row bound live to cfg[key] using native ui.Switch.
func SwitchRow(cfg *config.Store, key config.Key, title, desc string, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() bool { return cfg.Bool(key) },
			func(v bool) {
				if rc != nil && rc.safeApply != nil && rc.isBigScreenPeek() && isHighRiskTVSetting(key) {
					prev := cfg.Bool(key)
					if prev == v {
						return
					}
					_ = rc.safeApply(title, func() error {
						return cfg.Set(key, v)
					}, func() {
						_ = cfg.Set(key, prev)
					})
					return
				}
				_ = cfg.Set(key, v)
			},
		)
		renderCompactInlineRowShell(rc, it.Icon, title, desc, key, func() {
			sw := settingsSwitch(rc, sig, "").Label(title)
			if rc.disabled != nil {
				sw.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// SelectRow creates a unified borderless tvOS Select dropdown row bound live to cfg[key].
func SelectRow(cfg *config.Store, key config.Key, title, desc string, options []SelectOption, keywords ...string) *Item {
	kws := slices.Clone(keywords)
	for _, opt := range options {
		kws = append(kws, opt.Label)
	}
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    kws,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		useInt := len(options) > 0 && options[0].UseInt
		values := make([]string, len(options))
		labels := make(map[string]string, len(options))
		intByVal := make(map[string]int, len(options))
		for i, o := range options {
			values[i] = o.Value
			labels[o.Value] = o.Label
			intByVal[o.Value] = o.IntValue
		}
		read := func() string {
			if useInt {
				return strconv.Itoa(cfg.Int(key))
			}
			return cfg.String(key)
		}
		write := func(v string) {
			if rc != nil && rc.safeApply != nil && rc.isBigScreenPeek() && isHighRiskTVSetting(key) {
				if useInt {
					prev := cfg.Int(key)
					next, ok := intByVal[v]
					if !ok {
						n, err := strconv.Atoi(v)
						if err != nil {
							return
						}
						next = n
					}
					if prev == next {
						return
					}
					_ = rc.safeApply(title, func() error {
						return cfg.Set(key, next)
					}, func() {
						_ = cfg.Set(key, prev)
					})
					return
				}
				prev := cfg.String(key)
				if prev == v {
					return
				}
				_ = rc.safeApply(title, func() error {
					return cfg.Set(key, v)
				}, func() {
					_ = cfg.Set(key, prev)
				})
				return
			}
			if useInt {
				if n, ok := intByVal[v]; ok {
					_ = cfg.Set(key, n)
					return
				}
				if n, err := strconv.Atoi(v); err == nil {
					_ = cfg.Set(key, n)
				}
				return
			}
			_ = cfg.Set(key, v)
		}
		sig := bindPref(cfg, key, read, write)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			sel := settingsSelectNamed(rc, sig, values, func(v string) string {
				if lbl, ok := labels[v]; ok {
					return lbl
				}
				return v
			}).Label(title)
			if rc.isCompact() {
				sel.Style(s.Width(s.Fill), s.MinWidth(0))
			} else {
				sel.Style(s.MinWidth(176), s.MaxWidth(240))
			}
			if rc.disabled != nil {
				sel.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// SegmentedRow creates a Kubai-styled native ui.Segmented control row bound live to cfg[key].
func SegmentedRow(cfg *config.Store, key config.Key, title, desc string, options []SelectOption, keywords ...string) *Item {
	kws := slices.Clone(keywords)
	for _, opt := range options {
		kws = append(kws, opt.Label)
	}
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    kws,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		useInt := len(options) > 0 && options[0].UseInt
		labels := make([]string, len(options))
		for i, o := range options {
			labels[i] = o.Label
		}
		read := func() int {
			if useInt {
				cur := cfg.Int(key)
				for i, o := range options {
					if o.IntValue == cur {
						return i
					}
				}
				return 0
			}
			cur := cfg.String(key)
			for i, o := range options {
				if o.Value == cur {
					return i
				}
			}
			return 0
		}
		write := func(idx int) {
			if idx < 0 || idx >= len(options) {
				return
			}
			if useInt {
				_ = cfg.Set(key, options[idx].IntValue)
			} else {
				_ = cfg.Set(key, options[idx].Value)
			}
		}
		sig := bindPref(cfg, key, read, write)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			seg := settingsSegmented(rc, sig, labels...).Label(title)
			if rc.isCompact() {
				seg.Style(s.Wrap(true))
			}
			if rc.disabled != nil {
				seg.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// IntRow creates an integer numeric input row bound live to cfg[key] using native ui.NumberInput.
func IntRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal int, unit string, keywords ...string) *Item {
	return scaledIntRow(cfg, key, title, desc, minVal, maxVal, 1, 1, unit, keywords...)
}

// Limits and step use display units. Scale converts one display unit to
// stored units, keeping existing preferences and the player API unchanged.
func scaledIntRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal, step, scale int, unit string, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() float64 { return math.Round(float64(cfg.Int(key)) / float64(scale)) },
			func(v float64) { _ = cfg.Set(key, int(math.Round(v))*scale) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			num := ui.NumberInput(sig, float64(minVal), float64(maxVal), float64(step)).
				Label(title).
				Style(s.Height(30), s.FontFeatures("tnum"))
			if rc.disabled != nil {
				num.Disabled(rc.disabled)
			}
			if unit != "" {
				ui.Text(unit).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.MinWidth(28),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textSecondary)
					}),
				)
			}
		})
	}
	return it
}

// FloatRow creates a floating-point numeric input row bound live to cfg[key] using native ui.NumberInput.
func FloatRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal, step float64, unit string, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() float64 { return cfg.Float(key) },
			func(v float64) { _ = cfg.Set(key, v) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			num := ui.NumberInput(sig, minVal, maxVal, step, ui.NumberInputOptions{KeepPrecision: true}).
				Label(title).
				Style(s.Height(30), s.FontFeatures("tnum"))
			if rc.disabled != nil {
				num.Disabled(rc.disabled)
			}
			if unit != "" {
				ui.Text(unit).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.MinWidth(28),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textSecondary)
					}),
				)
			}
		})
	}
	return it
}

// StringRow creates a native ui.TextInput row bound live to cfg[key].
func StringRow(cfg *config.Store, key config.Key, title, desc, placeholder string, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() string { return cfg.String(key) },
			func(v string) { _ = cfg.Set(key, v) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			inp := ui.TextInput(sig).
				Placeholder(placeholder).
				Label(title)
			if rc.isCompact() {
				inp.Style(s.Width(s.Fill), s.MinWidth(0), kubaiInputStyle(rc.sc))
			} else {
				inp.Style(s.Width(220), kubaiInputStyle(rc.sc))
			}
			if rc.disabled != nil {
				inp.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// SliderRow creates a native ui.Slider / ui.StepSlider row paired with a crisp tabular value pill.
func SliderRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal, step float64, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		useInt := step >= 1 && step == math.Floor(step)
		sig := bindPref(cfg, key,
			func() float64 {
				if useInt {
					return float64(cfg.Int(key))
				}
				return cfg.Float(key)
			},
			func(v float64) {
				if useInt {
					_ = cfg.Set(key, int(math.Round(v)))
				} else {
					_ = cfg.Set(key, v)
				}
			},
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			ui.Badge(func() string {
				v := sig.Get()
				if useInt {
					return fmt.Sprintf("%.0f", v)
				}
				return fmt.Sprintf("%.1f", v)
			}).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(34))
			sl := settingsSlider(rc, sig, minVal, maxVal, step)
			if rc.isCompact() {
				sl.Label(title).Style(s.Grow(1), s.MinWidth(0))
			} else {
				sl.Label(title).Style(s.Width(156))
			}
			if rc.disabled != nil {
				sl.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// PathChooserRow creates a path input paired with a Kubai-styled native file/folder picker button.
func PathChooserRow(cfg *config.Store, key config.Key, title, desc string, chooseDir bool, winFn func() *mygo.Window, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() string { return cfg.String(key) },
			func(v string) { _ = cfg.Set(key, v) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			inp := ui.TextInput(sig).Label(title)
			if rc.isCompact() {
				inp.Style(s.Grow(1), s.MinWidth(120), kubaiInputStyle(rc.sc))
			} else {
				inp.Style(s.Width(186), kubaiInputStyle(rc.sc))
			}
			btn := ui.Button(i18n.T("common.choose")).Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).OnClick(func() {
				go func() {
					var parent *mygo.Window
					if winFn != nil {
						parent = winFn()
					}
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Parent:    parent,
						Title:     title,
						Directory: chooseDir,
					})
					if err == nil && len(paths) > 0 && paths[0] != "" {
						_ = cfg.Set(key, paths[0])
					}
				}()
			})
			if rc.disabled != nil {
				inp.Disabled(rc.disabled)
				btn.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// ActionRow creates a settings row with a Kubai-styled trailing action button.
func ActionRow(title, desc, buttonLabel string, danger bool, onClick func(), keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
	}
	it.Render = func(rc *renderCtx) {
		renderRowShell(rc, it.Icon, title, desc, "", func() {
			btn := ui.Button(buttonLabel).OnClick(func() {
				if onClick != nil {
					onClick()
				}
			})
			if danger {
				btn.Style(kubaiDangerBtnStyle(rc.sc))
			} else {
				btn.Style(kubaiSecondaryBtnStyle(rc.sc))
			}
			if rc.disabled != nil {
				btn.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// ExpandableSection creates a native MyGo ui.CollapsibleBase disclosure row
// with a rotating Kubai chevron and indented child rows.
func ExpandableSection(title, desc string, defaultOpen bool, children []*Item, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		Children:    children,
	}
	it.Render = func(rc *renderCtx) {
		open := ui.NewSignal(defaultOpen)
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			co := ui.CollapsibleBase(open)
			co.Trigger.
				Label(title).
				Style(
					s.Width(s.Fill),
					s.Padding(10, settingsCardPadX),
					s.Align(s.Center),
					s.Gap(settingsCardIconGap),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						minH := float32(46)
						if rc.isBigScreen() {
							minH = SettingsTVMetrics(true, 0, 0).RowMinHeight
						}
						if rc.isHighlighted(title, "") {
							return s.Of(s.MinHeight(minH), s.Background(sc.brand.Alpha(0.12)))
						}
						return s.Of(s.MinHeight(minH), s.Hover(s.Background(sc.hoverBg)))
					}),
				).
				Children(func() {
					if it.Icon != "" || rc.iconColumn {
						renderCardIconSlot(rc, it.Icon, title)
					}
					ui.Column().Role(ui.RoleNone).Label("Row Text "+title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(title).Style(
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr {
								fs := float32(13)
								if rc.isBigScreen() {
									fs = SettingsTVMetrics(true, 0, 0).TitleFontSize
								}
								return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textPrimary))
							}),
						)
						if desc != "" {
							ui.Text(desc).Style(
								s.LineHeight(1.4),
								s.Dynamic(func() s.Attr {
									fs := float32(11.5)
									if rc.isBigScreen() {
										fs = SettingsTVMetrics(true, 0, 0).DescFontSize
									}
									return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textSecondary))
								}),
							)
						}
					})
					ui.Box().Style(
						s.Width(16),
						s.Height(16),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						ui.Animate(chevronRotateTransition),
						s.Dynamic(func() s.Attr {
							deg := float32(0)
							if open.Get() {
								deg = 90
							}
							return s.Rotate(deg)
						}),
					).Children(func() {
						kubaiLineIconView("chevron-right", 14, 1.75, kubaiSubtleIconColor)
					})
				})

			co.Panel(func(panel ui.Element) {
				panel.Style(
					s.Width(s.Fill),
					ui.Animate(disclosureRevealTransition),
					s.Enter(s.Opacity(0), s.Y(-4)),
				)
				childRC := *rc
				childRC.indent = true
				inset := rc.nestedLeftInset()
				for _, child := range children {
					if child == nil || child.Render == nil || (isMobileSettings() && child.DesktopOnly) {
						continue
					}
					renderInsetHairline(rc, inset, child.Title)
					child.Render(&childRC)
				}
			})
		})
	}
	return it
}

// InlineRow creates a standard single-line settings row with custom trailing controls
// aligned to the exact same icon, text, and right-edge rails as SwitchRow and ActionRow.
func InlineRow(title, desc string, control func(rc *renderCtx), keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
	}
	it.Render = func(rc *renderCtx) {
		renderRowShell(rc, it.Icon, title, desc, "", func() {
			if control != nil {
				control(rc)
			}
		})
	}
	return it
}

// InlineRowDyn is like InlineRow with a reactive description function while keeping
// the static desc indexed for settings search.
func InlineRowDyn(title, desc string, descFn func() string, control func(rc *renderCtx), keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
	}
	it.Render = func(rc *renderCtx) {
		renderRowShellDyn(rc, it.Icon, title, descFn, "", func() {
			if control != nil {
				control(rc)
			}
		})
	}
	return it
}

// CustomRow wraps bespoke UI inside the declarative section card structure while participating in search.
// When the row sits inside an icon-column card, the custom body aligns to the card's text rail unless WithFullWidth is set.
func CustomRow(title, desc string, render func(rc *renderCtx), keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
	}
	it.Render = func(rc *renderCtx) {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(12, settingsCardPadX),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc.isHighlighted(title, "") {
					return s.Background(sc.brand.Alpha(0.12))
				}
				return s.Attr{}
			}),
		).Children(func() {
			if title != "" {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
					if it.Icon != "" || rc.iconColumn {
						renderCardIconSlot(rc, it.Icon, title)
					}
					ui.Column().Role(ui.RoleNone).Label("Row Text "+title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(title).Style(s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
							fs := float32(13)
							if rc.isBigScreen() {
								fs = SettingsTVMetrics(true, 0, 0).TitleFontSize
							}
							return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textPrimary))
						}))
						if desc != "" {
							ui.Text(desc).Style(s.LineHeight(1.4), s.Dynamic(func() s.Attr {
								fs := float32(11.5)
								if rc.isBigScreen() {
									fs = SettingsTVMetrics(true, 0, 0).DescFontSize
								}
								return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textSecondary))
							}))
						}
					})
				})
			}
			if render != nil {
				if title != "" && !it.fullWidth && !rc.isCompact() && (it.Icon != "" || rc.iconColumn) {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(0, 0, 0, settingsCardIconBoxSize+settingsCardIconGap),
					).Children(func() {
						render(rc)
					})
				} else {
					render(rc)
				}
			}
		})
	}
	return it
}
