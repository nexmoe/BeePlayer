package settings

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var (
	settingsNavTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	settingsRowTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	chevronRotateTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 180 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		},
		Pose: true,
	}
	disclosureRevealTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 160 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		},
		Opacity: true,
		Pose:    true,
	}
)

// Stable page identifiers matching BeePlayer's 14 settings pages.
const (
	PageGeneral      = "general"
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
	PagePlugin       = "plugin"
	PageAdvanced     = "advanced"
	PageUtilities    = "utilities"
	PageAbout        = "about"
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

var (
	kubaiLightColors = kubaiColors{
		dark: false,

		canvas:        s.Hex("#FFFFFF"),
		sidebarBg:     s.Hex("#FAFAFA"),
		sidebarBorder: s.Hex("#E5E5E5"),
		cardBg:        s.Hex("#FFFFFF"),
		cardBorder:    s.Hex("#E5E5E5"),
		tileSurface:   s.Hex("#F9F9F9"),
		mutedBg:       s.Hex("#F1F1F1"),
		hoverBg:       s.Hex("#F5F5F5"),
		pressedBg:     s.Hex("#EBEBEB"),
		hairline:      s.Hex("#ECECEC"),

		textPrimary:   s.Hex("#0A0A0A"),
		textSecondary: s.Hex("#737373"),
		textMuted:     s.Hex("#8E8E8E"),
		iconMuted:     s.Hex("#737373"),

		primaryBg:      s.Hex("#171717"),
		primaryHover:   s.Hex("#2C2C2C"),
		primaryPressed: s.Hex("#0A0A0A"),
		primaryBorder:  s.Hex("#070707"),
		primaryText:    s.Hex("#FAFAFA"),

		raisedBg:      s.Hex("#FFFFFF"),
		raisedHover:   s.Hex("#F7F7F7"),
		raisedPressed: s.Hex("#EFEFEF"),
		raisedBorder:  s.Hex("#D7D7D7"),

		wellBg:          s.Hex("#F5F5F5"),
		wellHoverBg:     s.Hex("#F0F0F0"),
		wellFocusBg:     s.Hex("#FFFFFF"),
		wellBorder:      s.Hex("#E5E5E5"),
		wellHoverBorder: s.Hex("#CCCCCC"),

		brand:    theme.BrandBlue,
		positive: s.Hex("#00BB7F"),
		warning:  s.Hex("#D97706"),
		danger:   s.Hex("#E40014"),
		ring:     s.Hex("#A1A1A1"),
		shadow:   s.RGBA(0, 0, 0, 0.06),
	}

	kubaiDarkColors = kubaiColors{
		dark: true,

		canvas:        s.Hex("#0A0A0A"),
		sidebarBg:     s.Hex("#121212"),
		sidebarBorder: s.RGBA(255, 255, 255, 0.09),
		cardBg:        s.Hex("#171717"),
		cardBorder:    s.RGBA(255, 255, 255, 0.10),
		tileSurface:   s.Hex("#1D1D1D"),
		mutedBg:       s.Hex("#262626"),
		hoverBg:       s.Hex("#202020"),
		pressedBg:     s.Hex("#2C2C2C"),
		hairline:      s.RGBA(255, 255, 255, 0.08),

		textPrimary:   s.Hex("#FAFAFA"),
		textSecondary: s.Hex("#A1A1A1"),
		textMuted:     s.Hex("#737373"),
		iconMuted:     s.Hex("#A1A1A1"),

		primaryBg:      s.Hex("#EFEFEF"),
		primaryHover:   s.Hex("#FFFFFF"),
		primaryPressed: s.Hex("#DADADA"),
		primaryBorder:  s.Hex("#B7B7B7"),
		primaryText:    s.Hex("#171717"),

		raisedBg:      s.Hex("#222222"),
		raisedHover:   s.Hex("#2A2A2A"),
		raisedPressed: s.Hex("#323232"),
		raisedBorder:  s.Hex("#3D3D3D"),

		wellBg:          s.Hex("#111111"),
		wellHoverBg:     s.Hex("#181818"),
		wellFocusBg:     s.Hex("#1C1C1C"),
		wellBorder:      s.RGBA(255, 255, 255, 0.14),
		wellHoverBorder: s.RGBA(255, 255, 255, 0.24),

		brand:    theme.BrandBlue,
		positive: s.Hex("#00BB7F"),
		warning:  s.Hex("#F59E0B"),
		danger:   s.Hex("#FF6568"),
		ring:     s.Hex("#737373"),
		shadow:   s.RGBA(0, 0, 0, 0.40),
	}

	kubaiLightUITheme = &ui.Theme{
		Dark:            false,
		Background:      kubaiLightColors.canvas,
		Surface:         kubaiLightColors.raisedBg,
		SurfaceHover:    kubaiLightColors.raisedHover,
		SurfacePressed:  kubaiLightColors.raisedPressed,
		Border:          kubaiLightColors.cardBorder,
		BorderStrong:    kubaiLightColors.raisedBorder,
		Text:            kubaiLightColors.textPrimary,
		TextMuted:       kubaiLightColors.textSecondary,
		Accent:          kubaiLightColors.brand,
		AccentHover:     theme.BrandBlueDeep,
		AccentPressed:   theme.BrandBluePressed,
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#A1A1A1"),
		Danger:          kubaiLightColors.danger,
		Warning:         s.Hex("#D97706"),
		Success:         kubaiLightColors.positive,
		Selection:       kubaiLightColors.brand.Alpha(0.22),
		Focus:           kubaiLightColors.ring.Alpha(0.65),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(0, 0, 0, 0.20),
		ScrollbarWidth:  6,
		Inverse:         kubaiLightColors.primaryBg,
		InverseText:     kubaiLightColors.primaryText,
		Radius:          8,
		FontSize:        13,
		Spacing:         4,
	}

	kubaiDarkUITheme = &ui.Theme{
		Dark:            true,
		Background:      kubaiDarkColors.canvas,
		Surface:         kubaiDarkColors.raisedBg,
		SurfaceHover:    kubaiDarkColors.raisedHover,
		SurfacePressed:  kubaiDarkColors.raisedPressed,
		Border:          kubaiDarkColors.cardBorder,
		BorderStrong:    kubaiDarkColors.raisedBorder,
		Text:            kubaiDarkColors.textPrimary,
		TextMuted:       kubaiDarkColors.textSecondary,
		Accent:          kubaiDarkColors.brand,
		AccentHover:     theme.BrandBlueLight,
		AccentPressed:   theme.BrandBlueDeep,
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#525252"),
		Danger:          kubaiDarkColors.danger,
		Warning:         s.Hex("#F59E0B"),
		Success:         kubaiDarkColors.positive,
		Selection:       kubaiDarkColors.brand.Alpha(0.32),
		Focus:           kubaiDarkColors.ring.Alpha(0.70),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(255, 255, 255, 0.22),
		ScrollbarWidth:  6,
		Inverse:         kubaiDarkColors.primaryBg,
		InverseText:     kubaiDarkColors.primaryText,
		Radius:          8,
		FontSize:        13,
		Spacing:         4,
	}
)

func resolveKubaiDark(pref config.Theme, systemDark bool) bool {
	switch pref {
	case config.ThemeLight:
		return false
	case config.ThemeSystem:
		return systemDark
	default:
		return true
	}
}

func resolveKubaiColors(pref config.Theme, systemDark bool) kubaiColors {
	if resolveKubaiDark(pref, systemDark) {
		return kubaiDarkColors
	}
	return kubaiLightColors
}

func resolveKubaiTheme(pref config.Theme, systemDark bool) *ui.Theme {
	if resolveKubaiDark(pref, systemDark) {
		return kubaiDarkUITheme
	}
	return kubaiLightUITheme
}

// kubaiInputStyle styles native ui.TextInput with Kubai's recessed control well.
func kubaiInputStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(5, 10),
		s.Radius(8),
		s.BorderWidth(1),
		s.FontSize(12.5),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.wellBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.wellHoverBg), s.BorderColor(sc.wellHoverBorder)),
				s.Focused(s.Background(sc.wellFocusBg), s.BorderColor(sc.ring)),
			)
		}),
	)
}

// kubaiSearchStyle styles native ui.SearchField matching icons.kubai.design's crisp rounded input.
func kubaiSearchStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(34),
		s.MinHeight(34),
		s.Padding(6, 28, 6, 30),
		s.Radius(10),
		s.BorderWidth(1),
		s.FontSize(12.5),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.wellBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.wellHoverBg), s.BorderColor(sc.wellHoverBorder)),
				s.Focused(s.Background(sc.wellFocusBg), s.BorderColor(sc.ring)),
			)
		}),
	)
}

// kubaiSelectStyle styles native ui.SelectNamed with Kubai's raised control treatment.
func kubaiSelectStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 10),
		s.Radius(8),
		s.BorderWidth(1),
		s.FontSize(12.5),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.raisedBg),
				s.BorderColor(sc.raisedBorder),
				s.TextColor(sc.textPrimary),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow}),
				s.Hover(s.Background(sc.raisedHover)),
				s.Pressed(s.Background(sc.raisedPressed)),
			)
		}),
	)
}

// kubaiSecondaryBtnStyle styles native ui.Button with Kubai's raised monochrome surface.
func kubaiSecondaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 12),
		s.Radius(8),
		s.BorderWidth(1),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.raisedBg),
				s.BorderColor(sc.raisedBorder),
				s.TextColor(sc.textPrimary),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow}),
				s.Hover(s.Background(sc.raisedHover)),
				s.Pressed(s.Background(sc.raisedPressed)),
			)
		}),
	)
}

// kubaiPrimaryBtnStyle styles native ui.PrimaryButton with Kubai's solid monochrome action finish.
func kubaiPrimaryBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(0, 14),
		s.Radius(8),
		s.BorderWidth(1),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.primaryBg),
				s.BorderColor(sc.primaryBorder),
				s.TextColor(sc.primaryText),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow}),
				s.Hover(s.Background(sc.primaryHover)),
				s.Pressed(s.Background(sc.primaryPressed)),
			)
		}),
	)
}

// kubaiDangerBtnStyle styles a destructive native ui.Button calmly in Kubai's aesthetic.
func kubaiDangerBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		kubaiSecondaryBtnStyle(colors),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.TextColor(sc.danger),
				s.BorderColor(sc.danger.Alpha(0.35)),
				s.Hover(s.Background(sc.danger.Alpha(0.08)), s.BorderColor(sc.danger.Alpha(0.55))),
				s.Pressed(s.Background(sc.danger.Alpha(0.14))),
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
			case "danger":
				return s.Of(s.Background(sc.danger.Alpha(0.14)), s.TextColor(sc.danger))
			default:
				return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
			}
		}),
	)
}

// kubaiSegmentedStyle styles native ui.Segmented with Kubai's recessed well and raised thumb.
func kubaiSegmentedStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Padding(3),
		s.Gap(2),
		s.Radius(10),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.cardBorder),
			)
		}),
	)
}

func kubaiSegmentItemStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(26),
		s.Padding(0, 12),
		s.Radius(7),
		s.FontSize(12.5),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.TextColor(sc.textSecondary),
				s.Hover(s.TextColor(sc.textPrimary), s.Background(sc.hoverBg)),
				s.Checked(
					s.Background(sc.raisedBg),
					s.TextColor(sc.textPrimary),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow}),
				),
			)
		}),
	)
}

// SearchEntry carries full-text search metadata for a settings item across all 11 pages.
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
	for _, p := range pages {
		for _, sec := range p.Sections {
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
	ID              string
	Title           string
	Icon            string
	Group           string
	ShowSubSections bool
	Sections        []*Section
}

// Section represents a titled group of settings cards within a page.
type Section struct {
	ID        string
	Title     string
	Items     []*Item
	Disabled  func() bool
	Frameless bool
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
	fullWidth   bool
	Render      func(rc *renderCtx)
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
			if ch == nil || ch.Render == nil {
				continue
			}
			renderInsetHairline(rc, inset, ch.Title)
			ch.Render(&childRC)
		}
	}
	return it
}

// CardBreak splits items within a Section into separate rounded studio cards.
func CardBreak() *Item {
	return &Item{IsCardBreak: true}
}

type renderCtx struct {
	colors       func() kubaiColors
	highlightKey *ui.Signal[string]
	disabled     func() bool
	indent       bool
	iconColumn   bool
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

func (rc *renderCtx) nestedLeftInset() float32 {
	if rc != nil && rc.iconColumn {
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
	ui.Box().Style(
		s.Width(s.Fill),
		s.Padding(0, settingsCardPadX, 0, leftInset),
	).Children(func() {
		lbl := "Settings Inset Hairline"
		if beforeTitle != "" {
			lbl = "Hairline before " + beforeTitle
		}
		ui.Divider().Role(ui.RoleNone).Label(lbl).Style(s.Dynamic(func() s.Attr {
			return s.Background(rc.sc().hairline)
		}))
	})
}

func renderCardIconSlot(icon, title string) {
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

func renderRowShellDyn(rc *renderCtx, icon, title string, descFn func() string, key config.Key, control func()) {
	leftPad := settingsCardPadX
	if rc.indent {
		leftPad = rc.nestedLeftInset()
	}
	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(46),
		s.Align(s.Center),
		s.Gap(settingsCardIconGap),
		s.Padding(10, settingsCardPadX, 10, leftPad),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if rc.isHighlighted(title, key) {
				return s.Background(sc.brand.Alpha(0.12))
			}
			return s.Hover(s.Background(sc.hoverBg))
		}),
	).Children(func() {
		if !rc.indent && (icon != "" || rc.iconColumn) {
			renderCardIconSlot(icon, title)
		}

		ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			fontSize := float32(13)
			if rc.indent {
				fontSize = 12.5
			}
			ui.Text(title).Style(
				s.FontSize(fontSize),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textPrimary)
				}),
			)
			if descFn != nil {
				ui.Show(func() bool { return descFn() != "" }, func() {
					ui.Text(descFn).Style(
						s.FontSize(11.5),
						s.LineHeight(1.4),
						s.Dynamic(func() s.Attr {
							return s.TextColor(rc.sc().textSecondary)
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
			func(v bool) { _ = cfg.Set(key, v) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			sw := ui.Switch(sig, "").Label(title)
			if rc.disabled != nil {
				sw.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// SelectRow creates a native ui.SelectNamed dropdown row bound live to cfg[key].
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
			sel := ui.SelectNamed(sig, values, func(v string) string {
				if lbl, ok := labels[v]; ok {
					return lbl
				}
				return v
			}).Label(title).Style(s.MinWidth(176), s.MaxWidth(240), kubaiSelectStyle(rc.sc))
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
			seg := ui.Segmented(sig, labels...)
			seg.Label(title).Style(kubaiSegmentedStyle(rc.sc))
			for i := range options {
				seg.Choice(i).Style(kubaiSegmentItemStyle(rc.sc))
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
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() float64 { return float64(cfg.Int(key)) },
			func(v float64) { _ = cfg.Set(key, int(math.Round(v))) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			num := ui.NumberInput(sig, float64(minVal), float64(maxVal), 1).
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
				Label(title).
				Style(s.Width(220), kubaiInputStyle(rc.sc))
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
			var sl ui.Element
			if step > 0 {
				sl = ui.StepSlider(sig, minVal, maxVal, step)
			} else {
				sl = ui.Slider(sig, minVal, maxVal)
			}
			sl.Label(title).Style(s.Width(156))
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
			inp := ui.TextInput(sig).Label(title).Style(s.Width(186), kubaiInputStyle(rc.sc))
			btn := ui.Button(i18n.T("common.choose")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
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
					s.MinHeight(46),
					s.Padding(10, settingsCardPadX),
					s.Align(s.Center),
					s.Gap(settingsCardIconGap),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if rc.isHighlighted(title, "") {
							return s.Background(sc.brand.Alpha(0.12))
						}
						return s.Hover(s.Background(sc.hoverBg))
					}),
				).
				Children(func() {
					if it.Icon != "" || rc.iconColumn {
						renderCardIconSlot(it.Icon, title)
					}
					ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(title).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
						if desc != "" {
							ui.Text(desc).Style(
								s.FontSize(11.5),
								s.LineHeight(1.4),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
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
					if child == nil || child.Render == nil {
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
						renderCardIconSlot(it.Icon, title)
					}
					ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
							return s.TextColor(rc.sc().textPrimary)
						}))
						if desc != "" {
							ui.Text(desc).Style(s.FontSize(11.5), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().textSecondary)
							}))
						}
					})
				})
			}
			if render != nil {
				if title != "" && !it.fullWidth && (it.Icon != "" || rc.iconColumn) {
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
