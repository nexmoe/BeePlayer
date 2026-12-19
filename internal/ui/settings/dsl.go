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
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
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
	if item == nil {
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
	Keywords    []string
	PrefKey     config.Key
	Children    []*Item
	Render      func(rc *renderCtx)
}

type renderCtx struct {
	palette      func() theme.Palette
	highlightKey *ui.Signal[string]
	disabled     func() bool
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

func renderRowShell(rc *renderCtx, title, desc string, key config.Key, control func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(12),
		s.Padding(10, 14),
		s.Dynamic(func() s.Attr {
			p := rc.palette()
			if rc.isHighlighted(title, key) {
				return s.Of(
					s.Background(p.Accent.Alpha(0.16)),
					s.Radius(8),
				)
			}
			return s.Attr{}
		}),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(13),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					return s.TextColor(rc.palette().TextPrimary)
				}),
			)
			if desc != "" {
				ui.Text(desc).Style(
					s.FontSize(11.5),
					s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextSecondary)
					}),
				)
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(control)
	})
}

// SwitchRow creates a boolean toggle row bound live to cfg[key].
func SwitchRow(cfg *config.Store, key config.Key, title, desc string, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
			sig := bindPref(cfg, key,
				func() bool { return cfg.Bool(key) },
				func(v bool) { _ = cfg.Set(key, v) },
			)
			renderRowShell(rc, title, desc, key, func() {
				sw := ui.Switch(sig, "").Label(title)
				if rc.disabled != nil {
					sw.Disabled(rc.disabled)
				}
			})
		},
	}
}

// SelectRow creates a dropdown selection row bound live to cfg[key].
func SelectRow(cfg *config.Store, key config.Key, title, desc string, options []SelectOption, keywords ...string) *Item {
	kws := slices.Clone(keywords)
	for _, opt := range options {
		kws = append(kws, opt.Label)
	}
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    kws,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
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
			renderRowShell(rc, title, desc, key, func() {
				sel := ui.SelectNamed(sig, values, func(v string) string {
					if lbl, ok := labels[v]; ok {
						return lbl
					}
					return v
				}).Label(title).Style(s.MinWidth(150))
				if rc.disabled != nil {
					sel.Disabled(rc.disabled)
				}
			})
		},
	}
}

// IntRow creates an integer numeric input row bound live to cfg[key].
func IntRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal int, unit string, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
			sig := bindPref(cfg, key,
				func() float64 { return float64(cfg.Int(key)) },
				func(v float64) { _ = cfg.Set(key, int(math.Round(v))) },
			)
			renderRowShell(rc, title, desc, key, func() {
				inp := ui.NumberInput(sig, float64(minVal), float64(maxVal), 1).Label(title).Style(s.Width(110))
				if rc.disabled != nil {
					inp.Disabled(rc.disabled)
				}
				if unit != "" {
					ui.Text(unit).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextSecondary)
					}))
				}
			})
		},
	}
}

// FloatRow creates a floating-point numeric input row bound live to cfg[key].
func FloatRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal, step float64, unit string, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
			sig := bindPref(cfg, key,
				func() float64 { return cfg.Float(key) },
				func(v float64) { _ = cfg.Set(key, v) },
			)
			renderRowShell(rc, title, desc, key, func() {
				inp := ui.NumberInput(sig, minVal, maxVal, step, ui.NumberInputOptions{KeepPrecision: true}).
					Label(title).Style(s.Width(110))
				if rc.disabled != nil {
					inp.Disabled(rc.disabled)
				}
				if unit != "" {
					ui.Text(unit).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextSecondary)
					}))
				}
			})
		},
	}
}

// StringRow creates a text input row bound live to cfg[key].
func StringRow(cfg *config.Store, key config.Key, title, desc, placeholder string, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
			sig := bindPref(cfg, key,
				func() string { return cfg.String(key) },
				func(v string) { _ = cfg.Set(key, v) },
			)
			renderRowShell(rc, title, desc, key, func() {
				inp := ui.TextInput(sig).Placeholder(placeholder).Label(title).Style(s.Width(220))
				if rc.disabled != nil {
					inp.Disabled(rc.disabled)
				}
			})
		},
	}
}

// SliderRow creates a continuous or stepped slider row bound live to cfg[key].
func SliderRow(cfg *config.Store, key config.Key, title, desc string, minVal, maxVal, step float64, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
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
			renderRowShell(rc, title, desc, key, func() {
				ui.Text(func() string {
					v := sig.Get()
					if useInt {
						return fmt.Sprintf("%.0f", v)
					}
					return fmt.Sprintf("%.1f", v)
				}).Style(s.FontSize(12), s.MinWidth(24), s.TextAlign(s.End), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.palette().TextSecondary)
				}))
				var sl ui.Element
				if step > 0 {
					sl = ui.StepSlider(sig, minVal, maxVal, step)
				} else {
					sl = ui.Slider(sig, minVal, maxVal)
				}
				sl.Label(title).Style(s.Width(150))
				if rc.disabled != nil {
					sl.Disabled(rc.disabled)
				}
			})
		},
	}
}

// PathChooserRow creates a path input paired with a native file/folder picker button.
func PathChooserRow(cfg *config.Store, key config.Key, title, desc string, chooseDir bool, winFn func() *mygo.Window, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
		Render: func(rc *renderCtx) {
			sig := bindPref(cfg, key,
				func() string { return cfg.String(key) },
				func(v string) { _ = cfg.Set(key, v) },
			)
			renderRowShell(rc, title, desc, key, func() {
				inp := ui.TextInput(sig).Label(title).Style(s.Width(190))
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
		},
	}
}

// ActionRow creates a settings row with a trailing action button.
func ActionRow(title, desc, buttonLabel string, danger bool, onClick func(), keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		Render: func(rc *renderCtx) {
			renderRowShell(rc, title, desc, "", func() {
				btn := ui.Button(buttonLabel).OnClick(func() {
					if onClick != nil {
						onClick()
					}
				})
				if danger {
					btn.Style(s.Dynamic(func() s.Attr {
						return s.Of(s.TextColor(rc.palette().Danger), s.BorderColor(rc.palette().Danger.Alpha(0.5)))
					}))
				}
				if rc.disabled != nil {
					btn.Disabled(rc.disabled)
				}
			})
		},
	}
}

// ExpandableSection creates a collapsible disclosure group whose children are also indexed for search.
func ExpandableSection(title, desc string, defaultOpen bool, children []*Item, keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		Children:    children,
		Render: func(rc *renderCtx) {
			open := ui.NewSignal(defaultOpen)
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 14), s.Gap(4)).Children(func() {
				ui.Collapsible(title, open, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(6, 0, 2, 12),
						s.Gap(2),
						s.Dynamic(func() s.Attr {
							return s.Of(s.BorderWidth(0, 0, 0, 2), s.BorderColor(rc.palette().BorderSubtle))
						}),
					).Children(func() {
						for _, child := range children {
							if child != nil && child.Render != nil {
								child.Render(rc)
							}
						}
					})
				})
				if desc != "" {
					ui.Text(desc).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextSecondary)
					}))
				}
			})
		},
	}
}

// CustomRow wraps bespoke UI inside the declarative section card structure while participating in search.
func CustomRow(title, desc string, render func(rc *renderCtx), keywords ...string) *Item {
	return &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		Render: func(rc *renderCtx) {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(10, 14),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					p := rc.palette()
					if rc.isHighlighted(title, "") {
						return s.Of(s.Background(p.Accent.Alpha(0.16)), s.Radius(8))
					}
					return s.Attr{}
				}),
			).Children(func() {
				if title != "" {
					ui.Column().Style(s.Gap(2)).Children(func() {
						ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
							return s.TextColor(rc.palette().TextPrimary)
						}))
						if desc != "" {
							ui.Text(desc).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.palette().TextSecondary)
							}))
						}
					})
				}
				if render != nil {
					render(rc)
				}
			})
		},
	}
}
