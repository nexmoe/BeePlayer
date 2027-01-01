package windows

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// HistoryGroupMode selects Date or Folder grouping in HistoryWindow.
type HistoryGroupMode int

const (
	HistoryGroupByDate HistoryGroupMode = iota
	HistoryGroupByFolder
)

// HistorySection holds a section title and its entries.
type HistorySection struct {
	Title   string
	Entries []model.HistoryEntry
}

// HistoryWindow implements IINA's HistoryWindowController backed by config.HistoryStore.
type HistoryWindow struct {
	store *config.HistoryStore
	cfg   *config.Store

	OnPlayURL func(url string)

	mu  sync.Mutex
	win *mygo.Window

	query     *ui.Signal[string]
	groupMode *ui.Signal[int]
	revision  *ui.Signal[int]
	poster    uiPoster
}

// NewHistoryWindow creates a playback history viewer window controller.
func NewHistoryWindow(store *config.HistoryStore, cfg *config.Store) *HistoryWindow {
	return &HistoryWindow{
		store:     store,
		cfg:       cfg,
		query:     ui.NewSignal(""),
		groupMode: ui.NewSignal(int(HistoryGroupByDate)),
		revision:  ui.NewSignal(0),
	}
}

// Refresh notifies the view to re-query config.HistoryStore.
func (w *HistoryWindow) Refresh() {
	w.poster.post(func() {
		w.revision.Update(func(v int) int { return v + 1 })
	})
}

// SetQuery sets the search filter text.
func (w *HistoryWindow) SetQuery(q string) { w.query.Set(q) }

// SetGroupMode switches between Date and Folder grouping.
func (w *HistoryWindow) SetGroupMode(mode HistoryGroupMode) { w.groupMode.Set(int(mode)) }

// Sections builds the filtered and grouped history sections.
func (w *HistoryWindow) Sections() []HistorySection {
	if w.store == nil {
		return nil
	}
	q := strings.TrimSpace(w.query.Peek())
	mode := HistoryGroupMode(w.groupMode.Peek())
	var entries []model.HistoryEntry
	if q != "" {
		entries = w.store.Search(q)
	} else {
		entries = w.store.Entries()
	}
	return groupHistoryEntries(entries, mode)
}

func groupHistoryEntries(entries []model.HistoryEntry, mode HistoryGroupMode) []HistorySection {
	if len(entries) == 0 {
		return nil
	}
	buckets := make(map[string][]model.HistoryEntry)
	for _, e := range entries {
		var key string
		if mode == HistoryGroupByFolder {
			key = filepath.Dir(e.URL)
			if key == "" || key == "." {
				key = i18n.T("win.history.networkOther")
			}
		} else {
			key = e.Date.In(time.Local).Format(time.DateOnly)
		}
		buckets[key] = append(buckets[key], e)
	}
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	if mode == HistoryGroupByDate {
		sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	} else {
		sort.Strings(keys)
	}
	out := make([]HistorySection, 0, len(keys))
	for _, k := range keys {
		out = append(out, HistorySection{Title: k, Entries: buckets[k]})
	}
	return out
}

// DeleteEntry removes one history entry by URL.
func (w *HistoryWindow) DeleteEntry(url string) {
	if w.store == nil {
		return
	}
	_ = w.store.Remove(url)
}

// ClearAll removes all playback history entries.
func (w *HistoryWindow) ClearAll() {
	if w.store == nil {
		return
	}
	_ = w.store.Clear()
}

// Show creates (if needed) and focuses HistoryWindow.
func (w *HistoryWindow) Show() *mygo.Window {
	w.Refresh()
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     i18n.T("win.history.title"),
		Width:     620,
		Height:    480,
		MinWidth:  480,
		MinHeight: 360,
		StateKey:  "beeplayer.history",
		Content:   ui.View(w.View),
	})
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	return win
}

// Close closes the window.
func (w *HistoryWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the window is open.
func (w *HistoryWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native History window title to match the active locale.
func (w *HistoryWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.history.title"))
	}
}

// View builds the native MyGo playback history viewer UI.
func (w *HistoryWindow) View() {
	w.poster.bind()
	if w.store != nil {
		ui.OnCleanup(w.store.Subscribe(func(bool) { w.Refresh() }))
	}
	p := resolvePalette(w.cfg)

	sections := ui.NewMemoFunc(func() []HistorySection {
		_ = w.revision.Get()
		q := strings.TrimSpace(w.query.Get())
		mode := HistoryGroupMode(w.groupMode.Get())
		if w.store == nil {
			return nil
		}
		var entries []model.HistoryEntry
		if q != "" {
			entries = w.store.Search(q)
		} else {
			entries = w.store.Entries()
		}
		return groupHistoryEntries(entries, mode)
	}, nil)

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(14), s.Gap(10))).
		Children(func() {
			// Toolbar: Search + Group By + Clear All
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				windowSearchInput(w.cfg, w.query).
					Placeholder(i18n.T("win.history.searchPlaceholder")).
					Label(i18n.T("win.history.searchLabel")).
					Style(s.Grow(1))
				windowSegmented(w.cfg, w.groupMode, i18n.T("win.history.groupDate"), i18n.T("win.history.groupFolder")).Label(i18n.T("win.history.groupBy"))
				ui.Button(i18n.T("win.history.clearAll")).OnClick(w.ClearAll)
			})

			// Grouped History List
			ui.Show(func() bool { return len(sections.Get()) == 0 }, func() {
				emptystate.Render(emptystate.Config{
					Illustration: emptystate.HistoryIllustration(),
					Title:        i18n.T("win.history.empty"),
					Colors:       studio.EmptyStatePalette(windowStudioColors(w.cfg)),
					Compact:      true,
					FillHeight:   true,
				})
			}, func() {
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					ui.Dynamic(func() {
						secs := sections.Get()
						ui.Column().Style(s.Gap(12), s.Align(s.Stretch)).Children(func() {
							for _, sec := range secs {
								section := sec
								ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
									ui.Text(section.Title).
										Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(p.TextMuted), s.Padding(2, 4))
									for _, item := range section.Entries {
										entry := item
										progressRatio := 0.0
										if entry.Duration > 0 {
											progressRatio = float64(entry.Progress) / float64(entry.Duration)
										}
										ui.Row().
											Style(s.Of(
												s.Padding(8, 10),
												s.Radius(8),
												s.Background(p.SurfaceBg),
												s.BorderWidth(1),
												s.BorderColor(p.BorderSubtle),
												s.Align(s.Center),
												s.Gap(10),
												s.Hover(s.Background(p.ControlHoverBg)),
											)).
											OnPointer(func(ev ui.PointerEvent) {
												if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
													if w.OnPlayURL != nil {
														w.OnPlayURL(entry.URL)
													}
												}
											}).
											Children(func() {
												ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
													ui.Text(entry.Name).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
													ui.Text(entry.URL).Style(s.FontSize(10.5), s.TextColor(p.TextMuted), s.SingleLine(true))
													ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
														ui.ProgressBar(progressRatio).
															Label(i18n.Tf("win.history.progressFor", map[string]any{"name": entry.Name})).
															Style(s.Grow(1), s.Height(4), s.Radius(2))
														ui.Text(fmt.Sprintf("%s / %s",
															model.FormatVideoTime(entry.Progress.Seconds(), false),
															model.FormatVideoTime(entry.Duration.Seconds(), false),
														)).Style(s.FontSize(10.5), s.TextColor(p.TextMuted))
													})
												})

												ui.Button(i18n.T("common.play")).
													Label(i18n.Tf("win.history.playNamed", map[string]any{"name": entry.Name})).
													OnClick(func() {
														if w.OnPlayURL != nil {
															w.OnPlayURL(entry.URL)
														}
													})
												ui.ButtonBase().
													Label(i18n.Tf("win.history.deleteNamed", map[string]any{"name": entry.Name})).
													Tooltip(i18n.T("win.history.deleteTooltip")).
													Style(s.Padding(5), s.Radius(6), s.Hover(s.Background(p.ControlBg))).
													OnClick(func() { w.DeleteEntry(entry.URL) }).
													Children(func() {
														ui.Icon(theme.Icon("trash")).Style(s.Width(13), s.Height(13))
													})
											})
									}
								})
							}
						})
					})
				})
			})
		})
}
