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
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var (
	settingsNavTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 130 * time.Millisecond,
			Ease:     ui.EaseOut,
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
	settingsIndicatorTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 200 * time.Millisecond,
				Bounce:   0.1,
			},
			Oklab: true,
		},
		Colors: true,
		Pose:   true,
	}
	chevronRotateTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 160 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		Pose: true,
	}
	disclosureRevealTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		Opacity: true,
		Pose:    true,
	}
)

// Stable page identifiers matching IINA's 11 settings pages.
const (
	PageGeneral     = "general"
	PageUI          = "ui"
	PageVideo       = "video"
	PageAudio       = "audio"
	PageSubtitles   = "subtitles"
	PageNetwork     = "network"
	PageControl     = "control"
	PageKeyBindings = "keybindings"
	PageAdvanced    = "advanced"
	PagePlugin      = "plugin"
	PageUtilities   = "utilities"
)

// settingsColors holds pixel-matched macOS Settings light/dark appearance colors
// matching /tmp/iina_settings.png (Light) and macOS dark mode (Dark).
type settingsColors struct {
	dark            bool
	sidebarBg       s.Color
	sidebarDivider  s.Color
	sidebarSelected s.Color
	sidebarHover    s.Color
	searchBg        s.Color
	searchBorder    s.Color
	timelineLine    s.Color
	timelineDot     s.Color
	contentBg       s.Color
	cardBg          s.Color
	cardBorder      s.Color
	hairline        s.Color
	iconPrimary     s.Color
	iconMuted       s.Color
	textPrimary     s.Color
	textSecondary   s.Color
	textMuted       s.Color
	accent           s.Color
	accentText       s.Color
	danger           s.Color
	controlBg        s.Color
	inputBg          s.Color
	inputHoverBg     s.Color
	inputPressedBg   s.Color
	inputFocusBg     s.Color
	inputBorder      s.Color
	inputHoverBorder s.Color
	popupBg          s.Color
	popupBorder      s.Color
}

func resolveSettingsColors(pref config.Theme, systemDark bool) settingsColors {
	isDark := true
	switch pref {
	case config.ThemeLight:
		isDark = false
	case config.ThemeSystem:
		isDark = systemDark
	default:
		isDark = true
	}

	if !isDark {
		return settingsColors{
			dark:             false,
			sidebarBg:        s.RGB(231, 231, 233), // #E7E7E9
			sidebarDivider:   s.RGB(212, 212, 216),
			sidebarSelected:  s.RGBA(0, 0, 0, 0.11),
			sidebarHover:     s.RGBA(0, 0, 0, 0.05),
			searchBg:         s.RGB(238, 238, 240),
			searchBorder:     s.RGB(204, 204, 210),
			timelineLine:     s.RGB(152, 152, 157), // #98989D
			timelineDot:      s.RGB(130, 130, 136),
			contentBg:        s.RGB(255, 255, 255), // #FFFFFF
			cardBg:           s.RGB(247, 247, 249), // #F7F7F9
			cardBorder:       s.RGB(229, 229, 234), // #E5E5EA
			hairline:         s.RGB(229, 229, 234),
			iconPrimary:      s.RGB(28, 28, 30),
			iconMuted:        s.RGB(110, 110, 115),
			textPrimary:      s.RGB(28, 28, 30),
			textSecondary:    s.RGB(110, 110, 115),
			textMuted:        s.RGB(142, 142, 147),
			accent:           s.RGB(0, 122, 255),
			accentText:       s.RGB(255, 255, 255),
			danger:           s.RGB(255, 59, 48),
			controlBg:        s.RGBA(0, 0, 0, 0.05),
			inputBg:          s.RGBA(0, 0, 0, 0.045),
			inputHoverBg:     s.RGBA(0, 0, 0, 0.08),
			inputPressedBg:   s.RGBA(0, 0, 0, 0.12),
			inputFocusBg:     s.RGB(255, 255, 255),
			inputBorder:      s.RGBA(0, 0, 0, 0.13),
			inputHoverBorder: s.RGBA(0, 0, 0, 0.22),
			popupBg:          s.RGB(252, 252, 254),
			popupBorder:      s.RGBA(0, 0, 0, 0.12),
		}
	}

	return settingsColors{
		dark:             true,
		sidebarBg:        s.RGB(36, 36, 38), // #242426
		sidebarDivider:   s.RGBA(255, 255, 255, 0.10),
		sidebarSelected:  s.RGBA(255, 255, 255, 0.13),
		sidebarHover:     s.RGBA(255, 255, 255, 0.06),
		searchBg:         s.RGB(48, 48, 52),
		searchBorder:     s.RGBA(255, 255, 255, 0.14),
		timelineLine:     s.RGB(152, 152, 157), // #98989D
		timelineDot:      s.RGB(168, 168, 174),
		contentBg:        s.RGB(28, 28, 30), // #1C1C1E
		cardBg:           s.RGB(44, 44, 46), // #2C2C2E
		cardBorder:       s.RGBA(255, 255, 255, 0.09),
		hairline:         s.RGBA(255, 255, 255, 0.08),
		iconPrimary:      s.RGBA(255, 255, 255, 0.92),
		iconMuted:        s.RGBA(255, 255, 255, 0.60),
		textPrimary:      s.RGBA(255, 255, 255, 0.94),
		textSecondary:    s.RGBA(255, 255, 255, 0.62),
		textMuted:        s.RGBA(255, 255, 255, 0.44),
		accent:           s.RGB(10, 132, 255),
		accentText:       s.RGB(255, 255, 255),
		danger:           s.RGB(255, 69, 58),
		controlBg:        s.RGBA(255, 255, 255, 0.08),
		inputBg:          s.RGBA(255, 255, 255, 0.08),
		inputHoverBg:     s.RGBA(255, 255, 255, 0.13),
		inputPressedBg:   s.RGBA(255, 255, 255, 0.18),
		inputFocusBg:     s.RGBA(255, 255, 255, 0.11),
		inputBorder:      s.RGBA(255, 255, 255, 0.14),
		inputHoverBorder: s.RGBA(255, 255, 255, 0.24),
		popupBg:          s.RGB(36, 36, 40),
		popupBorder:      s.RGBA(255, 255, 255, 0.16),
	}
}

func settingsInputStyle(colors func() settingsColors) s.Attr {
	return s.Of(
		s.MinHeight(28),
		s.Padding(5, 10),
		s.Radius(8),
		s.BorderWidth(1),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.inputBg),
				s.BorderColor(sc.inputBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.inputHoverBg), s.BorderColor(sc.inputHoverBorder)),
				s.Focused(s.Background(sc.inputFocusBg), s.BorderColor(sc.accent)),
			)
		}),
	)
}

func settingsSearchStyle(colors func() settingsColors) s.Attr {
	return s.Of(
		s.MinHeight(28),
		s.Padding(5, 26, 5, 28),
		s.Radius(14),
		s.BorderWidth(1),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.inputBg),
				s.BorderColor(sc.inputBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.inputHoverBg), s.BorderColor(sc.inputHoverBorder)),
				s.Focused(s.Background(sc.inputFocusBg), s.BorderColor(sc.accent)),
			)
		}),
	)
}

func settingsSelectNamed(
	colors func() settingsColors,
	selected *ui.Signal[string],
	optionsFn func() []string,
	name func(string) string,
	label string,
) ui.Element {
	sel := ui.SelectBase(selected)
	displayName := func(v string) string {
		if name != nil {
			return name(v)
		}
		return v
	}

	el := sel.Trigger.
		Label(label).
		Style(
			s.Height(28),
			s.MinHeight(28),
			s.Padding(0, 10),
			s.Radius(8),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(6),
			s.Cursor(s.CursorPointer),
			ui.Animate(settingsRowTransition),
			s.Pressed(s.Scale(0.985)),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.inputBg),
					s.BorderColor(sc.inputBorder),
					s.TextColor(sc.textPrimary),
					s.Hover(s.Background(sc.inputHoverBg), s.BorderColor(sc.inputHoverBorder)),
					s.Pressed(s.Background(sc.inputPressedBg)),
					s.Focused(s.BorderColor(sc.accent)),
				)
			}),
		).
		Children(func() {
			ui.Text(func() string { return displayName(selected.Get()) }).Style(
				s.Grow(1),
				s.FontSize(12.5),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
			)
			ui.Icon(setIcon("chevron-down")).Style(
				s.Width(13),
				s.Height(13),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
			)
		})

	sel.Popup(func(panel ui.Element) {
		panel.Style(
			s.Padding(4),
			s.Radius(10),
			s.BorderWidth(1),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.32)}),
			s.Overflow(s.Scroll),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(s.Background(sc.popupBg), s.BorderColor(sc.popupBorder))
			}),
		)
		for _, opt := range ui.Untrack(optionsFn) {
			val := opt
			lbl := displayName(val)
			sel.Item(val).
				Label(lbl).
				Style(
					s.Padding(6, 9),
					s.Radius(6),
					s.Gap(8),
					s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.TextColor(sc.textPrimary),
							s.Hover(s.Background(sc.sidebarHover)),
							s.Focused(s.Background(sc.accent), s.TextColor(sc.accentText)),
						)
					}),
				).
				Children(func() {
					ui.Text(func() string {
						if selected.Get() == val {
							return "✓"
						}
						return ""
					}).Style(s.Width(12), s.NoShrink(true), s.FontSize(11.5), s.FontWeight(s.Semibold))
					ui.Text(lbl).Style(s.FontSize(12.5), s.SingleLine(true))
				})
		}
	})

	return el
}

func settingsNumberInput(
	colors func() settingsColors,
	value *ui.Signal[float64],
	lo, hi, step float64,
	keepPrecision bool,
	label string,
	disabled func() bool,
) {
	format := func(v float64) string {
		if !keepPrecision {
			return fmt.Sprintf("%.0f", math.Round(v))
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	clampVal := func(v float64) float64 {
		v = math.Max(lo, math.Min(hi, v))
		if step > 0 {
			v = math.Min(hi, lo+math.Round((v-lo)/step)*step)
			if keepPrecision {
				v = math.Round(v*10000) / 10000
			}
		}
		return v
	}

	textSig := ui.NewSignal(format(value.Peek()))
	ui.Watch(value.Get, func(v, _ float64) {
		want := format(v)
		if textSig.Peek() != want {
			textSig.Set(want)
		}
	})

	commitText := func() {
		raw := strings.TrimSpace(textSig.Peek())
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
			v := clampVal(parsed)
			value.Set(v)
			textSig.Set(format(v))
			return
		}
		textSig.Set(format(value.Peek()))
	}
	stepBy := func(delta float64) {
		v := clampVal(value.Peek() + delta)
		value.Set(v)
		textSig.Set(format(v))
	}

	ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
		inp := ui.TextInput(textSig).
			OnSubmit(commitText).
			Label(label).
			Style(s.Width(76), s.MinWidth(76), settingsInputStyle(colors))
		if disabled != nil {
			inp.Disabled(disabled)
		}

		ui.Column().
			Style(
				s.Width(24),
				s.Height(28),
				s.Radius(8),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Align(s.Stretch),
				ui.Animate(settingsRowTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.inputBg),
						s.BorderColor(sc.inputBorder),
						s.Hover(s.BorderColor(sc.inputHoverBorder)),
					)
				}),
			).
			Children(func() {
				upBtn := ui.ButtonBase().
					Label(label + " Increment").
					Style(
						s.Grow(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						ui.Animate(settingsRowTransition),
						s.Disabled(s.Opacity(0.35)),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.TextColor(sc.textPrimary),
								s.Hover(s.Background(sc.inputHoverBg)),
								s.Pressed(s.Background(sc.inputPressedBg)),
							)
						}),
					).
					OnClick(func() { stepBy(step) }).
					Children(func() {
						ui.Icon(setIcon("chevron-up")).Style(s.Width(10), s.Height(10))
					})
				if disabled != nil {
					upBtn.Disabled(func() bool { return disabled() || value.Get() >= hi })
				} else {
					upBtn.Disabled(func() bool { return value.Get() >= hi })
				}

				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Dynamic(func() s.Attr {
					return s.Background(colors().hairline)
				}))

				downBtn := ui.ButtonBase().
					Label(label + " Decrement").
					Style(
						s.Grow(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						ui.Animate(settingsRowTransition),
						s.Disabled(s.Opacity(0.35)),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.TextColor(sc.textPrimary),
								s.Hover(s.Background(sc.inputHoverBg)),
								s.Pressed(s.Background(sc.inputPressedBg)),
							)
						}),
					).
					OnClick(func() { stepBy(-step) }).
					Children(func() {
						ui.Icon(setIcon("chevron-down")).Style(s.Width(10), s.Height(10))
					})
				if disabled != nil {
					downBtn.Disabled(func() bool { return disabled() || value.Get() <= lo })
				} else {
					downBtn.Disabled(func() bool { return value.Get() <= lo })
				}
			})
	})
}

// SearchEntry carries full-text search metadata for a settings item across all 11 pages.
type SearchEntry struct {
	PageID      string
	PageTitle   string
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

// SelectOption represents a choice in SelectRow for either string-backed or int-enum-backed preferences.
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
	ShowSubSections bool
	Sections        []*Section
}

// Section represents a titled group of settings cards within a page.
type Section struct {
	ID       string
	Title    string
	Items    []*Item
	Disabled func() bool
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
	Render      func(rc *renderCtx)
}

// WithIcon attaches a monochrome leading icon (from setIcon) to a settings row.
func (it *Item) WithIcon(icon string) *Item {
	it.Icon = icon
	return it
}

// WithNested attaches indented child rows cleanly nested below a parent row
// with left indent + inset hairlines (matching /tmp/iina_settings.png).
func (it *Item) WithNested(children ...*Item) *Item {
	it.Children = append(it.Children, children...)
	orig := it.Render
	it.Render = func(rc *renderCtx) {
		if orig != nil {
			orig(rc)
		}
		childRC := *rc
		childRC.indent = true
		for _, ch := range children {
			if ch == nil || ch.Render == nil {
				continue
			}
			renderInsetHairline(rc, 44)
			ch.Render(&childRC)
		}
	}
	return it
}

// CardBreak splits items within a Section into separate macOS inset grouped cards.
func CardBreak() *Item {
	return &Item{IsCardBreak: true}
}

type renderCtx struct {
	palette      func() theme.Palette
	colors       func() settingsColors
	highlightKey *ui.Signal[string]
	disabled     func() bool
	indent       bool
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

func (rc *renderCtx) sc() settingsColors {
	if rc != nil && rc.colors != nil {
		return rc.colors()
	}
	return resolveSettingsColors(config.ThemeDark, true)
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
		if syncing.Load() {
			return
		}
		syncing.Store(true)
		write(v)
		syncing.Store(false)
	})
	return sig
}

func renderInsetHairline(rc *renderCtx, leftInset float32) {
	ui.Box().Style(
		s.Width(s.Fill),
		s.Padding(0, 0, 0, leftInset),
	).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Dynamic(func() s.Attr {
			return s.Background(rc.sc().hairline)
		}))
	})
}

func renderRowShell(rc *renderCtx, icon, title, desc string, key config.Key, control func()) {
	leftPad := float32(14)
	if rc.indent {
		leftPad = 44
	}
	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(42),
		s.Align(s.Center),
		s.Gap(10),
		s.Padding(9, 14, 9, leftPad),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			if rc.isHighlighted(title, key) {
				return s.Of(
					s.Background(sc.accent.Alpha(0.14)),
				)
			}
			return s.Hover(s.Background(sc.sidebarHover))
		}),
	).Children(func() {
		if !rc.indent && icon != "" {
			ui.Box().Style(s.Width(20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Icon(setIcon(icon)).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().iconMuted)
				}))
			})
		}

		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			fontSize := float32(13)
			if rc.indent {
				fontSize = 12.5
			}
			ui.Text(title).Style(
				s.FontSize(fontSize),
				s.FontWeight(s.Regular),
				s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textPrimary)
				}),
			)
			if desc != "" {
				ui.Text(desc).Style(
					s.FontSize(11.5),
					s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textSecondary)
					}),
				)
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(control)
	})
}

// SwitchRow creates a boolean toggle row bound live to cfg[key].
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

// SelectRow creates a dropdown selection row bound live to cfg[key].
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
			sel := settingsSelectNamed(rc.sc, sig, func() []string { return values }, func(v string) string {
				if lbl, ok := labels[v]; ok {
					return lbl
				}
				return v
			}, title).Style(s.MinWidth(155))
			if rc.disabled != nil {
				sel.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// IntRow creates an integer numeric input row bound live to cfg[key].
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
			settingsNumberInput(rc.sc, sig, float64(minVal), float64(maxVal), 1, false, title, rc.disabled)
			if unit != "" {
				ui.Text(unit).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textSecondary)
				}))
			}
		})
	}
	return it
}

// FloatRow creates a floating-point numeric input row bound live to cfg[key].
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
			settingsNumberInput(rc.sc, sig, minVal, maxVal, step, true, title, rc.disabled)
			if unit != "" {
				ui.Text(unit).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textSecondary)
				}))
			}
		})
	}
	return it
}

// StringRow creates a text input row bound live to cfg[key].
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
			inp := ui.TextInput(sig).Placeholder(placeholder).Label(title).Style(s.Width(210), settingsInputStyle(rc.sc))
			if rc.disabled != nil {
				inp.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// SliderRow creates a continuous or stepped slider row bound live to cfg[key].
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
			ui.Text(func() string {
				v := sig.Get()
				if useInt {
					return fmt.Sprintf("%.0f", v)
				}
				return fmt.Sprintf("%.1f", v)
			}).Style(s.FontSize(12), s.MinWidth(24), s.TextAlign(s.End), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textSecondary)
			}))
			var sl ui.Element
			if step > 0 {
				sl = ui.StepSlider(sig, minVal, maxVal, step)
			} else {
				sl = ui.Slider(sig, minVal, maxVal)
			}
			sl.Label(title).Style(s.Width(148))
			if rc.disabled != nil {
				sl.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// PathChooserRow creates a path input paired with a native file/folder picker button.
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
			inp := ui.TextInput(sig).Label(title).Style(s.Width(180), settingsInputStyle(rc.sc))
			btn := ui.Button("Choose…").OnClick(func() {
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

// ActionRow creates a settings row with a trailing action button.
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
				btn.Style(s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.TextColor(sc.danger), s.BorderColor(sc.danger.Alpha(0.5)))
				}))
			}
			if rc.disabled != nil {
				btn.Disabled(rc.disabled)
			}
		})
	}
	return it
}

// ExpandableSection creates a sleek macOS disclosure row ([icon] label [>])
// whose indented child settings reveal cleanly with inset hairlines (exact match to /tmp/iina_settings.png).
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
			ui.ButtonBase().
				Label(title).
				OnClick(func() { open.Set(!open.Peek()) }).
				Style(
					s.Width(s.Fill),
					s.MinHeight(42),
					s.Padding(9, 14),
					s.Align(s.Center),
					s.Gap(10),
					s.Cursor(s.CursorPointer),
					ui.Animate(settingsRowTransition),
					s.Pressed(s.Scale(0.99)),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						if rc.isHighlighted(title, "") {
							return s.Background(sc.accent.Alpha(0.14))
						}
						return s.Hover(s.Background(sc.sidebarHover))
					}),
				).
				Children(func() {
					if it.Icon != "" {
						ui.Box().Style(s.Width(20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
							ui.Icon(setIcon(it.Icon)).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().iconMuted)
							}))
						})
					}
					ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
						ui.Text(title).Style(
							s.FontSize(13),
							s.FontWeight(s.Regular),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
						if desc != "" {
							ui.Text(desc).Style(
								s.FontSize(11.5),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
						}
					})
					ui.Icon(setIcon("chevron-right")).Style(
						s.Width(13),
						s.Height(13),
						s.NoShrink(true),
						ui.Animate(chevronRotateTransition),
						s.Dynamic(func() s.Attr {
							deg := float32(0)
							if open.Get() {
								deg = 90
							}
							return s.Of(
								s.Rotate(deg),
								s.TextColor(rc.sc().textMuted),
							)
						}),
					)
				})

			ui.Show(open, func() {
				ui.Column().Style(
					s.Width(s.Fill),
					ui.Animate(disclosureRevealTransition),
					s.Enter(s.Opacity(0), s.Y(-4)),
				).Children(func() {
					childRC := *rc
					childRC.indent = true
					for _, child := range children {
						if child == nil || child.Render == nil {
							continue
						}
						renderInsetHairline(rc, 44)
						child.Render(&childRC)
					}
				})
			})
		})
	}
	return it
}

// CustomRow wraps bespoke UI inside the declarative section card structure while participating in search.
func CustomRow(title, desc string, render func(rc *renderCtx), keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
	}
	it.Render = func(rc *renderCtx) {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(11, 14),
			s.Gap(8),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc.isHighlighted(title, "") {
					return s.Of(s.Background(sc.accent.Alpha(0.14)))
				}
				return s.Attr{}
			}),
		).Children(func() {
			if title != "" {
				ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
					if it.Icon != "" {
						ui.Box().Style(s.Width(20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
							ui.Icon(setIcon(it.Icon)).Style(s.Width(16), s.Height(16), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().iconMuted)
							}))
						})
					}
					ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
						ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
							return s.TextColor(rc.sc().textPrimary)
						}))
						if desc != "" {
							ui.Text(desc).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().textSecondary)
							}))
						}
					})
				})
			}
			if render != nil {
				render(rc)
			}
		})
	}
	return it
}
