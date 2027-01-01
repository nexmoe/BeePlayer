package settings

import (
	"fmt"
	"image"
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
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

var (
	settingsNavTransition      = studio.NavTransition
	settingsRowTransition      = studio.RowTransition
	chevronRotateTransition    = studio.ChevronRotateTransition
	disclosureRevealTransition = studio.DisclosureRevealTransition
)

// Stable page identifiers matching BeePlayer's 12 settings pages (plus legacy aliases).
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
	PageAbout        = "about"
)

// kubaiColors captures the exact icons.kubai.design light and dark studio palette.
type kubaiColors struct {
	dark       bool
	appearance appearance.Style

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
		appearance:      c.Appearance,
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
		Appearance:      c.appearance,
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

func settingsControlStyle(colors func() kubaiColors, component string, height, paddingX, radius, fontSize float32) s.Attr {
	return s.Dynamic(func() s.Attr {
		style := colors().appearance
		return s.Of(style.Control(component, height, paddingX, radius, fontSize), ui.Animate(style.Transition(settingsRowTransition)))
	})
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
		settingsControlStyle(colors, "input", 34, 12, 10, 13),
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
	return studio.SelectStyle(func() studio.Colors { return toStudioColors(colors()) })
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
		settingsControlStyle(colors, "button", 32, 14, 16, 12.5),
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
		settingsControlStyle(colors, "button", 32, 15, 16, 12.5),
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
	PageID        string
	PageTitle     string
	PageIcon      string
	PageIconImage image.Image
	SectionID     string
	Section       string
	Title         string
	Description   string
	Keywords      []string
	PrefKey       config.Key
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
			PageID:        p.ID,
			PageTitle:     p.Title,
			PageIcon:      p.Icon,
			PageIconImage: p.IconImage,
			SectionID:     sec.ID,
			Section:       sec.Title,
			Title:         item.Title,
			Description:   item.Description,
			Keywords:      slices.Clone(item.Keywords),
			PrefKey:       item.PrefKey,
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
	return idx.search(query, "")
}

func (idx *SearchIndex) search(query, pinyin string) []SearchEntry {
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
		if pinyin != "" {
			full, initials := library.PinyinKeys(e.Title)
			switch {
			case full == pinyin || initials == pinyin:
				ok, score = true, max(score, 100)
			case strings.HasPrefix(full, pinyin) || strings.HasPrefix(initials, pinyin):
				ok, score = true, max(score, 60)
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
	IconImage       image.Image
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
	inlineTV    bool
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

// inlineOnTV exposes this group's fields in the page's focus order.
func (it *Item) inlineOnTV() *Item {
	it.inlineTV = true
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
	tvControl     studio.TVControls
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

func (rc *renderCtx) registerTV(key string, el ui.Element, activate func()) {
	if rc == nil || !rc.embedded || rc.tvControl.Register == nil || activate == nil {
		return
	}
	rc.focusSearchHit(key, el)
	rc.tvControl.Register("setting:"+key, el, func() {
		if rc.disabled == nil || !rc.disabled() {
			activate()
		}
	})
}

func (rc *renderCtx) focusSearchHit(key string, el ui.Element) {
	if rc.highlightKey != nil && key != "" && rc.highlightKey.Peek() == key {
		el.AutoFocus(ui.FocusOptions{FocusVisible: true})
	}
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
	return toStudioColors(rc.sc())
}

func (rc *renderCtx) bigScreenPillFocusAttr() s.Attr {
	if rc == nil || !rc.isBigScreen() {
		return s.Attr{}
	}
	return studio.BigScreenFocusPillAttr(rc.studioColors(), studio.BigScreenLayoutTokens(0))
}

func settingsSelectBgAttr(rc *renderCtx) s.Attr {
	return s.Dynamic(func() s.Attr {
		sc := rc.sc()
		var bg, hover, active s.Color
		if sc.dark {
			bg = s.RGBA(255, 255, 255, 0.09)
			hover = s.RGBA(255, 255, 255, 0.14)
			active = s.RGBA(255, 255, 255, 0.18)
		} else {
			bg = s.RGBA(15, 23, 42, 0.075)
			hover = s.RGBA(15, 23, 42, 0.115)
			active = s.RGBA(15, 23, 42, 0.15)
		}
		return s.Of(
			s.Background(bg),
			s.Hover(s.Background(hover)),
			s.Pressed(s.Background(active)),
			s.Focused(s.Background(active)),
			sc.appearance.Control("input", 38, 14, 19, 13.5),
			rc.bigScreenPillFocusAttr(),
		)
	})
}

func settingsSelect[V ui.ListValue[string]](rc *renderCtx, selected *ui.Signal[string], options V) *studio.SelectElement {
	sel := studio.Select(selected, options, rc.studioColors)
	sel.Style(settingsSelectBgAttr(rc))
	return sel
}

func settingsSelectNamed[V ui.ListValue[string]](rc *renderCtx, selected *ui.Signal[string], options V, name func(string) string) *studio.SelectElement {
	sel := studio.SelectNamed(selected, options, name, rc.studioColors)
	sel.Style(settingsSelectBgAttr(rc))
	return sel
}

func settingsSwitch(rc *renderCtx, on *ui.Signal[bool], label string) ui.Element {
	sw := studio.Switch(on, label, rc.studioColors)
	sw.Style(s.Dynamic(func() s.Attr {
		if rc == nil || !rc.isBigScreen() {
			return s.Attr{}
		}
		return s.Of(
			s.Padding(4),
			s.Radius(999),
			rc.bigScreenPillFocusAttr(),
		)
	}))
	return sw
}

func settingsCheckbox(rc *renderCtx, checked *ui.Signal[bool], label string) ui.Element {
	cb := studio.Checkbox(checked, label, rc.studioColors)
	cb.Style(s.Dynamic(func() s.Attr {
		if rc == nil || !rc.isBigScreen() {
			return s.Attr{}
		}
		return s.Of(
			s.Padding(4),
			s.Radius(10),
			rc.bigScreenPillFocusAttr(),
		)
	}))
	return cb
}

func settingsSegmented(rc *renderCtx, selected *ui.Signal[int], labels ...string) *studio.SegmentedElement {
	return studio.Segmented(selected, labels, rc.studioColors)
}

func settingsSlider(rc *renderCtx, key config.Key, value *ui.Signal[float64], minVal, maxVal, step float64) ui.Element {
	var sl ui.Element
	if step > 0 {
		sl = studio.Slider(value, minVal, maxVal, rc.studioColors, ui.SliderOptions{Step: step})
	} else {
		sl = studio.Slider(value, minVal, maxVal, rc.studioColors)
	}
	sl.Style(s.Dynamic(func() s.Attr {
		if rc == nil || !rc.isBigScreen() {
			return s.Attr{}
		}
		return s.Of(
			s.Padding(4, 10),
			s.Radius(12),
			rc.bigScreenPillFocusAttr(),
		)
	}))
	// Ensure smooth D-pad / Left-Right arrow stepping in TV/Big Screen & keyboard navigation.
	effStep := step
	if effStep <= 0 {
		effStep = (maxVal - minVal) / 20.0
		if effStep <= 0 {
			effStep = 1
		}
	}
	stepBy := func(delta int) bool {
		before := value.Peek()
		next := min(maxVal, max(minVal, before+float64(delta)*effStep))
		if next == before {
			return false
		}
		value.Set(next)
		return true
	}
	if rc != nil && rc.embedded && rc.tvControl.RegisterSlider != nil {
		rc.tvControl.RegisterSlider("setting:"+string(key), sl, func(delta int) bool {
			return (rc.disabled == nil || !ui.Untrack(rc.disabled)) && stepBy(delta)
		})
		rc.focusSearchHit(string(key), sl)
	} else {
		sl.OnKey(func(ev ui.KeyEvent) bool {
			if rc != nil && rc.disabled != nil && rc.disabled() {
				return false
			}
			switch ev.Key {
			case ui.KeyLeft:
				stepBy(-1)
			case ui.KeyRight:
				stepBy(1)
			default:
				return false
			}
			return true
		})
	}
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
	leftPad := settingsRowLeftPad(rc)

	if stackWhenCompact && rc.isCompact() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Gap(10),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				minH := rc.rowMinHeight()
				padV := rc.rowPadY()
				attrs := []s.Attr{
					s.MinHeight(minH),
					s.Padding(padV, padX, padV, leftPad),
				}
				if rc.isHighlighted(title, key) {
					attrs = append(attrs, s.Background(sc.brand.Alpha(0.12)))
				} else {
					attrs = append(attrs, s.Hover(s.Background(rc.rowHoverBg(sc))))
				}
				return s.Of(attrs...)
			}),
		).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(rc.rowIconGap()),
			).Children(func() {
				renderSettingsRowLabel(rc, icon, title, descFn)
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
		s.Gap(rc.rowIconGap()),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			minH := rc.rowMinHeight()
			padV := rc.rowPadY()
			attrs := []s.Attr{
				s.MinHeight(minH),
				s.Padding(padV, padX, padV, leftPad),
			}
			if rc.isHighlighted(title, key) {
				attrs = append(attrs, s.Background(sc.brand.Alpha(0.12)))
			} else {
				attrs = append(attrs, s.Hover(s.Background(rc.rowHoverBg(sc))))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		renderSettingsRowLabel(rc, icon, title, descFn)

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
			rc.registerTV(string(key), sw, func() { sig.Set(!sig.Peek()) })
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
		renderSelectOrDrawerRow(rc, it.Icon, title, desc, key, sig, values, func(v string) string {
			if lbl, ok := labels[v]; ok {
				return lbl
			}
			return v
		}, 176, 240)
	}
	return it
}

// renderSelectOrDrawerRow renders a desktop dropdown select on wide viewports and a
// native clickable row + swipe-dismissable bottom drawer picker on compact/mobile viewports.
func renderSelectOrDrawerRow(
	rc *renderCtx,
	icon, title, desc string,
	key config.Key,
	sig *ui.Signal[string],
	values []string,
	labelFor func(string) string,
	desktopMinW, desktopMaxW float32,
) {
	if labelFor == nil {
		labelFor = func(v string) string { return v }
	}
	if !rc.isCompact() {
		renderRowShell(rc, icon, title, desc, key, func() {
			var sel *studio.SelectElement
			if rc.tvControl.Register != nil {
				open := ui.NewSignal(false)
				sel = studio.SelectNamed(sig, values, labelFor, rc.studioColors, studio.WithSelectOpen(open), studio.WithSelectTV(rc.tvControl)).Label(title)
				sel.Style(settingsSelectBgAttr(rc))
				rc.registerTV(string(key), sel.Element(), func() { open.Set(true) })
			} else {
				sel = settingsSelectNamed(rc, sig, values, labelFor).Label(title)
			}
			sel.Style(s.MinWidth(desktopMinW), s.MaxWidth(desktopMaxW))
			if rc.disabled != nil {
				sel.Disabled(rc.disabled)
			}
		})
		return
	}

	open := ui.NewSignal(false)
	closeDrawer := func() { open.Set(false) }

	padX := rc.cardPadX()
	leftPad := settingsRowLeftPad(rc)
	var descFn func() string
	if desc != "" {
		descFn = func() string { return desc }
	}

	btn := ui.ButtonBase().
		FocusRing(false).
		Label(title).
		OnClick(func() {
			open.Set(true)
		}).
		Style(
			s.Width(s.Fill),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(rc.rowIconGap()),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				pressedBg := sc.pressedBg
				if rc.embedded {
					if sc.dark {
						pressedBg = s.RGBA(255, 255, 255, 0.08)
					} else {
						pressedBg = s.RGBA(0, 0, 0, 0.06)
					}
				}
				attrs := []s.Attr{
					s.MinHeight(rc.rowMinHeight()),
					s.Padding(rc.rowPadY(), padX, rc.rowPadY(), leftPad),
					s.Background(s.Transparent),
					s.Pressed(s.Background(pressedBg)),
				}
				if rc.isHighlighted(title, key) {
					attrs = append(attrs, s.Background(sc.brand.Alpha(0.12)))
				} else {
					attrs = append(attrs, s.Hover(s.Background(rc.rowHoverBg(sc))))
				}
				return s.Of(attrs...)
			}),
		)
	if rc.disabled != nil {
		btn.Disabled(rc.disabled)
	}
	btn.Children(func() {
		renderSettingsRowLabel(rc, icon, title, descFn)

		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
			ui.Text(func() string {
				return labelFor(sig.Get())
			}).
				Role(ui.RoleNone).
				Style(
					s.FontSize(13),
					s.MaxWidth(156),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.End),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Width(16),
					s.Height(16),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				kubaiLineIconView("chevron-right", 14, 1.85, kubaiSubtleIconColor)
			})
		})
	})

	studio.ModalDialog(open, rc.studioColors, studio.DialogOptions{
		Label:      title + " Picker",
		Title:      title,
		Subtitle:   desc,
		ShowClose:  true,
		CloseLabel: i18n.T("common.close"),
		OnClose:    closeDrawer,
		Width:      420,
		ScrollBody: true,
		BodyGap:    4,
		Body: func() {
			for _, v := range values {
				optVal := v
				optLabel := labelFor(optVal)
				optBtn := ui.ButtonBase().
					FocusRing(false).
					Label(optLabel).
					OnClick(func() {
						if mygo.App.IsReady() {
							mygo.Haptics.Selection()
						}
						sig.Set(optVal)
						closeDrawer()
					}).
					Style(
						s.Width(s.Fill),
						s.MinHeight(46),
						s.Padding(10, 14),
						s.Radius(12),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(12),
						s.Cursor(s.CursorPointer),
						ui.Animate(settingsRowTransition),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							selected := sig.Get() == optVal
							if selected {
								return s.Of(
									s.Background(sc.brand.Alpha(0.14)),
									s.TextColor(sc.brand),
								)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.TextColor(sc.textPrimary),
								s.Hover(s.Background(sc.hoverBg)),
								s.Pressed(s.Background(sc.pressedBg)),
							)
						}),
					)
				optBtn.Children(func() {
					ui.Text(optLabel).
						Role(ui.RoleNone).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(14.5),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr {
								if sig.Get() == optVal {
									return s.FontWeight(s.Semibold)
								}
								return s.FontWeight(s.Medium)
							}),
						)
					ui.Show(func() bool { return sig.Get() == optVal }, func() {
						kubaiLineIconView("check", 16, 2.2, func(bool) s.Color { return rc.sc().brand })
					})
				})
			}
		},
	})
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
				seg.Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true))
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

func formatNumberValue(v float64, unit string) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if unit == "" {
		return s
	}
	if unit == "%" || unit == "×" || unit == "°" {
		return s + unit
	}
	return s + " " + unit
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
		draft := ui.NewSignal(sig.Peek())
		save := func(closeFn func()) {
			sig.Set(draft.Peek())
			closeFn()
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			PrefKey:        key,
			DialogTitle:    title,
			DialogSubtitle: desc,
			DialogWidth:    400,
			Summary: func() string {
				return formatNumberValue(math.Round(sig.Get()), unit)
			},
			OnOpen: func() {
				draft.Set(sig.Peek())
			},
			RenderBody: func(rc *renderCtx, _ func()) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					num := ui.NumberInput(draft, float64(minVal), float64(maxVal), float64(step)).
						Label(title+" Input").
						Style(s.Grow(1), s.Height(38), s.MinHeight(38), s.FontFeatures("tnum"))
					if rc.disabled != nil {
						num.Disabled(rc.disabled)
					}
					if unit != "" {
						ui.Text(unit).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.NoShrink(true),
							s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					}
				})
			},
			RenderFooter: func(rc *renderCtx, closeFn func()) {
				studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, rc.studioColors, closeFn)
				studio.Button(i18n.T("common.save"), studio.ButtonPrimary, rc.studioColors, func() { save(closeFn) })
			},
		})
		row.Render(rc)
	}
	return it
}

// FloatRow creates a floating-point numeric preference in browse mode (clickable row
// with formatted value summary + chevron) that edits inside the unified dialog/drawer.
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
		draft := ui.NewSignal(sig.Peek())
		save := func(closeFn func()) {
			sig.Set(draft.Peek())
			closeFn()
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			PrefKey:        key,
			DialogTitle:    title,
			DialogSubtitle: desc,
			DialogWidth:    400,
			Summary: func() string {
				return formatNumberValue(sig.Get(), unit)
			},
			OnOpen: func() {
				draft.Set(sig.Peek())
			},
			RenderBody: func(rc *renderCtx, _ func()) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					num := ui.NumberInput(draft, minVal, maxVal, step, ui.NumberInputOptions{KeepPrecision: true}).
						Label(title+" Input").
						Style(s.Grow(1), s.Height(38), s.MinHeight(38), s.FontFeatures("tnum"))
					if rc.disabled != nil {
						num.Disabled(rc.disabled)
					}
					if unit != "" {
						ui.Text(unit).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.NoShrink(true),
							s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					}
				})
			},
			RenderFooter: func(rc *renderCtx, closeFn func()) {
				studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, rc.studioColors, closeFn)
				studio.Button(i18n.T("common.save"), studio.ButtonPrimary, rc.studioColors, func() { save(closeFn) })
			},
		})
		row.Render(rc)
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
			inp := ui.TextInput(sig).Placeholder(placeholder)
			inp.Label(title)
			if rc.isCompact() {
				inp.Style(s.Width(s.Fill), s.MinWidth(0), kubaiInputStyle(rc.sc), s.Height(38), s.MinHeight(38))
			} else {
				inp.Style(s.Width(220), kubaiInputStyle(rc.sc))
			}
			if rc.disabled != nil {
				inp.Disabled(rc.disabled)
			}
			if rc.embedded && rc.tvControl.RegisterInput != nil {
				rc.focusSearchHit(string(key), inp.Element)
				rc.tvControl.RegisterInput("setting:"+string(key), inp, sig, false)
				tk := studio.BigScreenLayoutTokens(0)
				inp.Style(s.Height(tk.Chrome.TabPillHeight), s.MinHeight(tk.Chrome.TabPillHeight),
					s.FontSize(tk.Type.Body), s.Dynamic(rc.bigScreenPillFocusAttr))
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
			}).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(34), s.NoShrink(true))
			sl := settingsSlider(rc, key, sig, minVal, maxVal, step)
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

// PathChooserRow renders a path preference in clean browse mode (clickable row with
// current path summary and trailing chevron) and opens the unified dialog/drawer
// with path input, native file/folder chooser, and reset action.
func PathChooserRow(cfg *config.Store, key config.Key, title, desc string, chooseDir bool, winFn func() *mygo.Window, keywords ...string) *Item {
	it := &Item{
		Title:    title,
		Keywords: keywords,
		PrefKey:  key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() string { return cfg.String(key) },
			func(v string) { _ = cfg.Set(key, v) },
		)
		draft := ui.NewSignal(sig.Peek())
		save := func(closeFn func()) {
			sig.Set(strings.TrimSpace(draft.Peek()))
			closeFn()
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			PrefKey:        key,
			DialogTitle:    title,
			DialogSubtitle: desc,
			DialogWidth:    460,
			Summary: func() string {
				if v := strings.TrimSpace(sig.Get()); v != "" {
					return v
				}
				return i18n.T("common.default")
			},
			OnOpen: func() {
				draft.Set(sig.Peek())
			},
			RenderBody: func(rc *renderCtx, closeFn func()) {
				inp := studio.TextInput(draft, rc.studioColors).
					OnSubmit(func() { save(closeFn) })
				inp.Label(title + " Input")
				inp.Style(s.Width(s.Fill))

				btn := ui.Button(i18n.T("common.choose")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
					OnClick(func() {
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
								if mygo.App.IsReady() {
									mygo.RunOnMain(func() { draft.Set(paths[0]) })
								} else {
									draft.Set(paths[0])
								}
							}
						}()
					})
				if rc.disabled != nil {
					inp.Disabled(rc.disabled)
					btn.Disabled(rc.disabled)
				}
			},
			RenderFooterLeading: func(rc *renderCtx, _ func()) {
				ui.Show(func() bool { return strings.TrimSpace(draft.Get()) != "" }, func() {
					studio.Button(i18n.T("common.reset"), studio.ButtonGhost, rc.studioColors, func() {
						draft.Set("")
					})
				})
			},
			RenderFooter: func(rc *renderCtx, closeFn func()) {
				studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, rc.studioColors, closeFn)
				studio.Button(i18n.T("common.save"), studio.ButtonPrimary, rc.studioColors, func() { save(closeFn) })
			},
		})
		row.Render(rc)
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
		renderCompactInlineRowShell(rc, it.Icon, title, desc, "", func() {
			btn := ui.Button(buttonLabel).OnClick(func() {
				if onClick != nil {
					onClick()
				}
			})
			rc.registerTV("action:"+title, btn, onClick)
			compactBtnAttr := s.Attr{}
			if rc.isCompact() {
				compactBtnAttr = s.Of(s.Height(32), s.MinHeight(32), s.Padding(0, 12))
			}
			if danger {
				btn.Style(kubaiDangerBtnStyle(rc.sc), compactBtnAttr, s.Dynamic(func() s.Attr {
					if rc == nil || !rc.isBigScreen() {
						return s.Attr{}
					}
					return settingsBigScreenDangerFocusAttr(rc.sc())
				}))
			} else {
				btn.Style(kubaiSecondaryBtnStyle(rc.sc), compactBtnAttr, s.Dynamic(func() s.Attr {
					return rc.bigScreenPillFocusAttr()
				}))
			}
			if rc.disabled != nil {
				btn.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// ExpandableSection renders a clean clickable row (with trailing chevron) that opens
// its child settings inside the unified studio.ModalDialog (modal on desktop, swipeable
// bottom drawer on mobile) instead of inline collapsible expansion. All child items
// remain indexed for settings search.
func ExpandableSection(title, desc string, _ bool, children []*Item, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    slices.Clone(keywords),
		Children:    children,
	}
	it.Render = func(rc *renderCtx) {
		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			DialogTitle:    title,
			DialogSubtitle: desc,
			DialogWidth:    480,
			RenderBody: func(rc *renderCtx, _ func()) {
				visible := make([]*Item, 0, len(children))
				for _, ch := range children {
					if ch == nil || ch.Render == nil || (isMobileSettings() && ch.DesktopOnly) {
						continue
					}
					visible = append(visible, ch)
				}
				if len(visible) == 0 {
					return
				}
				childRC := *rc
				childRC.indent = false
				childRC.iconColumn = false
				renderCard := studio.StudioCard
				if rc.embedded {
					renderCard = studio.SoftCard
				}
				renderCard(
					title+" Items",
					rc.studioColors,
					s.Radius(14),
					func() {
						for i, ch := range visible {
							if i > 0 {
								renderInsetHairline(&childRC, childRC.cardPadX(), ch.Title)
							}
							ch.Render(&childRC)
						}
					},
				)
			},
		})
		row.Render(rc)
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
		renderSettingsBlock(rc, it, render)
	}
	return it
}

// ModalEditRowOptions configures ModalEditRow, a calm browse-state settings row
// that displays a compact summary value/badge inline (consistent across desktop
// and mobile) and opens BeePlayer's unified studio.ModalDialog (centered modal on
// desktop, swipe-dismissable bottom drawer on mobile) when edited.
type ModalEditRowOptions struct {
	Title               string
	Description         string
	Icon                string
	PrefKey             config.Key
	Keywords            []string
	ButtonLabel         string                     // Defaults to localized "Edit"
	ButtonAriaLabel     string                     // Optional accessible label for the trigger button
	Summary             func() string              // Optional inline summary text shown before the edit button
	Badge               func() (text, tone string) // Optional inline status badge shown before the edit button
	DialogLabel         string                     // Accessible label for the dialog/drawer panel
	DialogTitle         string                     // Defaults to Title
	DialogSubtitle      string                     // Defaults to Description
	DialogWidth         float32                    // Defaults to 440
	OnOpen              func()                     // Called immediately before opening the dialog/drawer
	OnClose             func()                     // Optional custom close hook (dialog still closes)
	RenderBody          func(rc *renderCtx, close func())
	RenderFooterLeading func(rc *renderCtx, close func())
	RenderFooter        func(rc *renderCtx, close func())
}

// ModalEditRow renders a clean single-line clickable browse row (entire row opens the
// dialog/drawer, with trailing summary/badge and disclosure chevron) and mounts a
// responsive studio.ModalDialog (desktop modal / mobile bottom drawer) for editing.
func ModalEditRow(opts ModalEditRowOptions) *Item {
	it := &Item{
		Title:       opts.Title,
		Description: opts.Description,
		Icon:        opts.Icon,
		Keywords:    slices.Clone(opts.Keywords),
		PrefKey:     opts.PrefKey,
	}
	it.Render = func(rc *renderCtx) {
		open := ui.NewSignal(false)
		closeDialog := func() {
			open.Set(false)
			if opts.OnClose != nil {
				opts.OnClose()
			}
		}
		ariaLabel := opts.ButtonAriaLabel
		if ariaLabel == "" {
			ariaLabel = opts.Title
		}
		dialogTitle := opts.DialogTitle
		if dialogTitle == "" {
			dialogTitle = opts.Title
		}
		dialogSubtitle := opts.DialogSubtitle
		if dialogSubtitle == "" {
			dialogSubtitle = opts.Description
		}
		dialogLabel := opts.DialogLabel
		if dialogLabel == "" {
			dialogLabel = dialogTitle + " Dialog"
		}
		dialogWidth := opts.DialogWidth
		if dialogWidth <= 0 {
			dialogWidth = 440
		}

		padX := rc.cardPadX()
		leftPad := settingsRowLeftPad(rc)
		var descFn func() string
		if opts.Description != "" {
			descFn = func() string { return opts.Description }
		}

		btn := ui.ButtonBase().
			FocusRing(false).
			Label(ariaLabel).
			OnClick(func() {
				if opts.OnOpen != nil {
					opts.OnOpen()
				}
				open.Set(true)
			}).
			Style(
				s.Width(s.Fill),
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(rc.rowIconGap()),
				s.Cursor(s.CursorPointer),
				ui.Animate(settingsRowTransition),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					minH := rc.rowMinHeight()
					padV := rc.rowPadY()
					pressedBg := sc.pressedBg
					if rc.embedded {
						if sc.dark {
							pressedBg = s.RGBA(255, 255, 255, 0.08)
						} else {
							pressedBg = s.RGBA(0, 0, 0, 0.06)
						}
					}
					attrs := []s.Attr{
						s.MinHeight(minH),
						s.Padding(padV, padX, padV, leftPad),
						s.Background(s.Transparent),
						s.Pressed(s.Background(pressedBg)),
					}
					if rc.isHighlighted(opts.Title, opts.PrefKey) {
						attrs = append(attrs, s.Background(sc.brand.Alpha(0.12)))
					} else {
						attrs = append(attrs, s.Hover(s.Background(rc.rowHoverBg(sc))))
					}
					if rc.isBigScreen() {
						attrs = append(attrs, s.Radius(12), rc.bigScreenPillFocusAttr())
					}
					return s.Of(attrs...)
				}),
			)
		if rc.disabled != nil {
			btn.Disabled(rc.disabled)
		}
		btn.Children(func() {
			renderSettingsRowLabel(rc, it.Icon, opts.Title, descFn)

			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				if opts.Badge != nil {
					ui.Dynamic(func() {
						txt, _ := opts.Badge()
						if txt == "" {
							return
						}
						ui.Text(txt).
							Role(ui.RoleNone).
							Style(
								s.FontSize(13),
								s.SingleLine(true),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
					})
				}
				if opts.Summary != nil {
					ui.Show(func() bool { return opts.Summary() != "" }, func() {
						maxW := float32(220)
						if rc.isCompact() {
							maxW = 148
						}
						ui.Text(opts.Summary).
							Role(ui.RoleNone).
							Style(
								s.FontSize(13),
								s.MaxWidth(maxW),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.End),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
					})
				}
				ui.Box().
					Role(ui.RoleNone).
					Style(
						s.Width(16),
						s.Height(16),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
					).Children(func() {
					kubaiLineIconView("chevron-right", 14, 1.85, kubaiSubtleIconColor)
				})
			})
		})

		studio.ModalDialog(open, rc.studioColors, studio.DialogOptions{
			Label:      dialogLabel,
			Title:      dialogTitle,
			Subtitle:   dialogSubtitle,
			ShowClose:  true,
			CloseLabel: i18n.T("common.close"),
			OnClose:    closeDialog,
			Width:      dialogWidth,
			Body: func() {
				if opts.RenderBody != nil {
					opts.RenderBody(rc, closeDialog)
				}
			},
			FooterLeading: func() {
				if opts.RenderFooterLeading != nil {
					opts.RenderFooterLeading(rc, closeDialog)
				}
			},
			Footer: func() {
				if opts.RenderFooter != nil {
					opts.RenderFooter(rc, closeDialog)
					return
				}
				studio.Button(i18n.T("common.close"), studio.ButtonPrimary, rc.studioColors, closeDialog)
			},
		})
	}
	return it
}

// TextModalRow renders a config.Store string preference in clean browse mode
// (inline summary + Edit pill) and edits it inside the unified studio.ModalDialog
// (modal on desktop, swipe-dismissable bottom drawer on mobile).
func TextModalRow(cfg *config.Store, key config.Key, title, desc, placeholder, emptySummary string, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    slices.Clone(keywords),
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		valSig := bindPref(cfg, key,
			func() string { return cfg.String(key) },
			func(v string) { _ = cfg.Set(key, v) },
		)
		draft := ui.NewSignal(valSig.Peek())

		save := func(closeFn func()) {
			valSig.Set(strings.TrimSpace(draft.Peek()))
			closeFn()
		}

		fallbackEmpty := emptySummary
		if fallbackEmpty == "" {
			fallbackEmpty = i18n.T("common.default")
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:       title,
			Description: desc,
			Icon:        it.Icon,
			PrefKey:     key,
			Keywords:    keywords,
			Summary: func() string {
				if v := strings.TrimSpace(valSig.Get()); v != "" {
					return v
				}
				return fallbackEmpty
			},
			OnOpen: func() {
				draft.Set(valSig.Peek())
			},
			RenderBody: func(rc *renderCtx, closeFn func()) {
				inp := studio.TextInput(draft, rc.studioColors).
					Placeholder(placeholder).
					OnSubmit(func() { save(closeFn) })
				inp.Label(title + " Input")
				inp.Style(s.Width(s.Fill))
				if rc.disabled != nil {
					inp.Disabled(rc.disabled)
				}
			},
			RenderFooterLeading: func(rc *renderCtx, closeFn func()) {
				ui.Show(func() bool { return strings.TrimSpace(draft.Get()) != "" }, func() {
					studio.Button(i18n.T("common.reset"), studio.ButtonGhost, rc.studioColors, func() {
						draft.Set("")
					})
				})
			},
			RenderFooter: func(rc *renderCtx, closeFn func()) {
				studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, rc.studioColors, closeFn)
				studio.Button(i18n.T("common.save"), studio.ButtonPrimary, rc.studioColors, func() { save(closeFn) })
			},
		})
		row.Render(rc)
	}
	return it
}

func settingsRowLeftPad(rc *renderCtx) float32 {
	if rc.indent {
		return rc.nestedLeftInset()
	}
	return rc.cardPadX()
}

func (rc *renderCtx) rowMinHeight() float32 {
	minH := float32(46)
	if rc.embedded || rc.isCompact() {
		minH = 54
	}
	if rc.isBigScreen() {
		minH = max(minH, SettingsTVMetrics(true, 0, 0).RowMinHeight)
	} else {
		minH = max(44, rc.sc().appearance.Height(minH))
	}
	return minH
}

func (rc *renderCtx) rowSizeStyle() s.Attr {
	return s.MinHeight(rc.rowMinHeight())
}

func (rc *renderCtx) rowPadY() float32 {
	pad := float32(10)
	if rc.embedded {
		pad = 13
	} else if rc.isCompact() {
		pad = 12
	}
	if rc.isBigScreen() {
		pad = max(pad, SettingsTVMetrics(true, 0, 0).RowPadV)
	} else {
		style := rc.sc().appearance
		pad = style.Spacing(style.Height(pad))
	}
	return pad
}

func (rc *renderCtx) rowIconGap() float32 {
	if rc.embedded {
		return settingsEmbeddedIconGap
	}
	return settingsCardIconGap
}

func (rc *renderCtx) rowHoverBg(sc kubaiColors) s.Color {
	if rc.embedded {
		if sc.dark {
			return s.RGBA(255, 255, 255, 0.035)
		}
		return s.RGBA(0, 0, 0, 0.025)
	}
	return sc.hoverBg
}

func renderSettingsRowLabel(rc *renderCtx, icon, title string, desc func() string) {
	if !rc.indent && (icon != "" || rc.iconColumn) {
		renderCardIconSlot(rc, icon, title)
	}
	ui.Column().Role(ui.RoleNone).Label("Row Text "+title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Text(title).Style(s.Dynamic(func() s.Attr {
			titleSize, weight := float32(13), s.Medium
			if rc.embedded {
				titleSize, weight = 13.5, s.Semibold
			}
			if rc.isBigScreen() {
				titleSize = SettingsTVMetrics(true, 0, 0).TitleFontSize
				weight = s.Semibold
			} else if rc.indent {
				titleSize = 12.5
			}
			sc := rc.sc()
			return s.Of(s.FontSize(titleSize), s.FontWeight(weight), sc.appearance.Typography(titleSize),
				s.TextColor(sc.appearance.Foreground("card", sc.textPrimary)))
		}))
		if desc != nil {
			ui.Show(func() bool { return desc() != "" }, func() {
				ui.Text(desc).Style(s.LineHeight(1.42), s.Dynamic(func() s.Attr {
					descSize := float32(11.5)
					if rc.embedded {
						descSize = 12
					}
					if rc.isBigScreen() {
						descSize = SettingsTVMetrics(true, 0, 0).DescFontSize
					}
					sc := rc.sc()
					return s.Of(s.FontSize(descSize), sc.appearance.Typography(descSize),
						s.TextColor(sc.appearance.Foreground("card", sc.textSecondary)))
				}))
			})
		}
	})
}

func renderSettingsBlock(rc *renderCtx, item *Item, body func(*renderCtx)) {
	padLeft := settingsRowLeftPad(rc)
	ui.Column().Style(
		s.Width(s.Fill),
		s.Gap(10),
		s.Dynamic(func() s.Attr {
			padY := rc.rowPadY()
			attrs := []s.Attr{s.Padding(padY, rc.cardPadX(), padY, padLeft)}
			if rc.isHighlighted(item.Title, item.PrefKey) {
				attrs = append(attrs, s.Background(rc.sc().brand.Alpha(0.12)))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		if item.Title != "" {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(rc.rowIconGap())).Children(func() {
				renderSettingsRowLabel(rc, item.Icon, item.Title, func() string { return item.Description })
			})
		}
		if body != nil {
			if item.Title != "" && !item.fullWidth && !rc.isCompact() && !rc.indent && (item.Icon != "" || rc.iconColumn) {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, 0, 0, rc.nestedLeftInset()-padLeft),
				).Children(func() { body(rc) })
			} else {
				body(rc)
			}
		}
	})
}
