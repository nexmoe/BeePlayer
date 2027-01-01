package windows

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// FilterWindow edits presets and active filters for both
// Video Filters (config.VideoFilters) and Audio Filters (config.AudioFilters).
type FilterWindow struct {
	kind  config.FilterKind
	core  *player.Core
	store *config.FilterStore
	cfg   *config.Store

	mu        sync.Mutex
	win       *mygo.Window
	infoUnsub func()

	activeFilters *ui.Signal[[]model.Filter]
	savedFilters  *ui.Signal[[]model.SavedFilter]
	showPresetDlg *ui.Signal[bool]
	statusMsg     *ui.Signal[string]
	poster        uiPoster
}

// NewFilterWindow constructs a video or audio filter manager window.
func NewFilterWindow(kind config.FilterKind, core *player.Core, store *config.FilterStore, cfg *config.Store) *FilterWindow {
	if store == nil && cfg != nil {
		store = config.NewFilterStore(cfg)
	}
	w := &FilterWindow{
		kind:          kind,
		core:          core,
		store:         store,
		cfg:           cfg,
		activeFilters: ui.NewSignalFunc([]model.Filter(nil), nil),
		savedFilters:  ui.NewSignalFunc([]model.SavedFilter(nil), nil),
		showPresetDlg: ui.NewSignal(false),
		statusMsg:     ui.NewSignal(""),
	}
	w.reloadSaved()
	if core != nil && core.Info != nil {
		w.syncActiveFromSnapshot(core.Info.Snapshot())
		w.infoUnsub = core.Info.OnChange(func() {
			sn := core.Info.Snapshot()
			w.poster.post(func() { w.syncActiveFromSnapshot(sn) })
		})
	}
	return w
}

func (w *FilterWindow) isVideo() bool { return w.kind == config.VideoFilters }

// Kind returns whether this window manages video or audio filters.
func (w *FilterWindow) Kind() config.FilterKind { return w.kind }

// Title returns the human-readable window title.
func (w *FilterWindow) Title() string {
	if w.isVideo() {
		return i18n.T("win.filter.videoTitle")
	}
	return i18n.T("win.filter.audioTitle")
}

func (w *FilterWindow) syncActiveFromSnapshot(sn player.Snapshot) {
	if w.isVideo() {
		w.activeFilters.Set(slices.Clone(sn.VideoFilters))
	} else {
		w.activeFilters.Set(slices.Clone(sn.AudioFilters))
	}
}

func (w *FilterWindow) reloadSaved() {
	if w.store == nil {
		return
	}
	if list, err := w.store.List(w.kind); err == nil {
		w.poster.post(func() { w.savedFilters.Set(list) })
	}
}

// AddPresetFilter builds a filter from a config.FilterPreset and adds it to core.
func (w *FilterWindow) AddPresetFilter(preset config.FilterPreset, values map[string]string) error {
	f, err := preset.Build(values)
	if err != nil {
		w.statusMsg.Set(err.Error())
		return err
	}
	w.statusMsg.Set("")
	if w.core != nil {
		if err := w.core.AddFilter(w.isVideo(), f); err != nil {
			// Also mirror locally when running without an active mpv backend in tests.
			w.appendLocalFilter(f)
			return err
		}
		return nil
	}
	w.appendLocalFilter(f)
	return nil
}

func (w *FilterWindow) appendLocalFilter(f model.Filter) {
	next := append(slices.Clone(w.activeFilters.Peek()), f)
	w.activeFilters.Set(next)
}

// SaveFilter stores a filter in the Saved Filters library.
func (w *FilterWindow) SaveFilter(name, filterStr string) error {
	name = strings.TrimSpace(name)
	filterStr = strings.TrimSpace(filterStr)
	if name == "" || filterStr == "" {
		return fmt.Errorf("name and filter string are required")
	}
	list := slices.Clone(w.savedFilters.Peek())
	list = append(list, model.SavedFilter{Name: name, FilterString: filterStr})
	w.savedFilters.Set(list)
	if w.store != nil {
		return w.store.Set(w.kind, list)
	}
	return nil
}

// ToggleSavedFilter enables or removes a saved filter on the active filter chain.
func (w *FilterWindow) ToggleSavedFilter(index int) {
	list := slices.Clone(w.savedFilters.Peek())
	if index < 0 || index >= len(list) {
		return
	}
	sf := list[index]
	active := slices.Clone(w.activeFilters.Peek())
	matchIdx := -1
	for i, f := range active {
		if f.StringFormat() == sf.FilterString || f.Label == sf.Name {
			matchIdx = i
			break
		}
	}
	if matchIdx >= 0 {
		sf.IsEnabled = false
		if w.core != nil {
			_ = w.core.RemoveFilter(w.isVideo(), matchIdx)
		}
		active = slices.Delete(active, matchIdx, matchIdx+1)
		w.activeFilters.Set(active)
	} else {
		sf.IsEnabled = true
		f := parseSavedFilter(sf)
		if w.core != nil {
			_ = w.core.AddFilter(w.isVideo(), f)
		}
		w.activeFilters.Set(append(active, f))
	}
	list[index] = sf
	w.savedFilters.Set(list)
	if w.store != nil {
		_ = w.store.Set(w.kind, list)
	}
}

func parseSavedFilter(sf model.SavedFilter) model.Filter {
	raw := strings.TrimSpace(sf.FilterString)
	name, params, hasEq := strings.Cut(raw, "=")
	f := model.Filter{Name: name, Label: sf.Name, Enabled: true}
	if hasEq {
		f.RawParamStr = params
	}
	return f
}

// Show opens or focuses the FilterWindow.
func (w *FilterWindow) Show() *mygo.Window {
	w.reloadSaved()
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     w.Title(),
		Width:     640,
		Height:    460,
		MinWidth:  520,
		MinHeight: 380,
		StateKey:  "beeplayer.filter." + string(w.kind),
		Content:   ui.View(w.View),
	})
	w.mu.Lock()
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

// Close closes the FilterWindow and unsubscribes from Core.
func (w *FilterWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	unsub := w.infoUnsub
	w.infoUnsub = nil
	w.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the window is currently open.
func (w *FilterWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native Filter window title to match the active locale.
func (w *FilterWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(w.Title())
	}
}

// EmbeddedView returns a view closure suitable for mounting inside WelcomeWindow's
// single-window auxiliary sheet without creating a separate OS window.
func (w *FilterWindow) EmbeddedView(onClose func()) func() {
	return func() {
		ui.OnCleanup(w.Close)
		w.renderView(true, onClose)
	}
}

// View renders the active filters list, preset sheet dialog, and saved filters library.
func (w *FilterWindow) View() {
	w.renderView(false, nil)
}

func (w *FilterWindow) renderView(embedded bool, _ func()) {
	w.poster.bind()
	if embedded {
		w.reloadSaved()
	}
	p := resolvePalette(w.cfg)

	ui.Row().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(14), s.Gap(12))).
		Children(func() {
			// Left Pane: Active Filters Chain
			ui.Column().Style(s.Of(cardStyle(p), s.Grow(3))).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string {
						return i18n.Tf("win.filter.activeHeading", map[string]any{"title": w.Title()})
					}).Style(s.Grow(1), s.FontSize(13), s.FontWeight(s.Semibold))
					ui.PrimaryButton(i18n.T("win.filter.addFilterBtn")).OnClick(func() {
						w.statusMsg.Set("")
						w.showPresetDlg.Set(true)
					})
				})

				ui.Show(func() bool { return len(w.activeFilters.Get()) == 0 }, func() {
					emptystate.Render(emptystate.Config{
						Illustration: emptystate.MediaIllustration(),
						Title:        i18n.T("win.filter.noActive"),
						Colors:       studio.EmptyStatePalette(windowStudioColors(w.cfg)),
						Compact:      true,
						FillHeight:   true,
					})
				}, func() {
					ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						ui.Dynamic(func() {
							list := w.activeFilters.Get()
							ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
								for i, flt := range list {
									idx := i
									f := flt
									enabled := ui.NewSignal(f.Enabled)
									ui.Row().
										Style(s.Of(
											s.Padding(6, 8),
											s.Radius(7),
											s.Background(p.ControlBg),
											s.Align(s.Center),
											s.Gap(8),
										)).
										Children(func() {
											windowCheckbox(w.cfg, enabled, "").Label(i18n.Tf("win.filter.enableNamed", map[string]any{"name": f.Name})).OnChange(func() {
												if w.core != nil {
													_ = w.core.ToggleFilter(w.isVideo(), idx)
												}
												cur := slices.Clone(w.activeFilters.Peek())
												if idx < len(cur) {
													cur[idx].Enabled = enabled.Peek()
													w.activeFilters.Set(cur)
												}
											})
											ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
												title := f.Name
												if f.Label != "" {
													title = fmt.Sprintf("%s (%s)", f.Label, f.Name)
												}
												ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
												ui.Text(f.StringFormat()).Style(s.FontSize(10.5), s.TextColor(p.TextMuted), s.SingleLine(true))
											})
											ui.ButtonBase().Label(i18n.Tf("win.filter.saveNumbered", map[string]any{"number": idx + 1})).Tooltip(i18n.T("win.filter.saveToLibrary")).
												Style(s.Padding(3, 6), s.Radius(4), s.Hover(s.Background(p.ControlHoverBg))).
												OnClick(func() {
													label := f.Label
													if label == "" {
														label = f.Name
													}
													_ = w.SaveFilter(label, f.StringFormat())
												}).
												Children(func() { ui.Icon(theme.Icon("star")).Style(s.Width(12), s.Height(12)) })
											ui.ButtonBase().Label(i18n.Tf("win.filter.moveUp", map[string]any{"number": idx + 1})).Disabled(idx <= 0).
												Style(s.Padding(3, 5), s.Radius(4), s.Hover(s.Background(p.ControlHoverBg))).
												OnClick(func() {
													if idx <= 0 {
														return
													}
													if w.core != nil {
														_ = w.core.MoveFilter(w.isVideo(), idx, idx-1)
													}
													cur := slices.Clone(w.activeFilters.Peek())
													if idx < len(cur) {
														cur[idx-1], cur[idx] = cur[idx], cur[idx-1]
														w.activeFilters.Set(cur)
													}
												}).
												Children(func() { ui.Icon(theme.Icon("arrow-up")).Style(s.Width(12), s.Height(12)) })
											ui.ButtonBase().Label(i18n.Tf("win.filter.moveDown", map[string]any{"number": idx + 1})).Disabled(idx+1 >= len(list)).
												Style(s.Padding(3, 5), s.Radius(4), s.Hover(s.Background(p.ControlHoverBg))).
												OnClick(func() {
													if idx+1 >= len(list) {
														return
													}
													if w.core != nil {
														_ = w.core.MoveFilter(w.isVideo(), idx, idx+1)
													}
													cur := slices.Clone(w.activeFilters.Peek())
													if idx+1 < len(cur) {
														cur[idx], cur[idx+1] = cur[idx+1], cur[idx]
														w.activeFilters.Set(cur)
													}
												}).
												Children(func() { ui.Icon(theme.Icon("arrow-down")).Style(s.Width(12), s.Height(12)) })
											ui.ButtonBase().Label(i18n.Tf("win.filter.deleteNumbered", map[string]any{"number": idx + 1})).Tooltip(i18n.T("win.filter.removeFilter")).
												Style(s.Padding(3, 5), s.Radius(4), s.Hover(s.Background(p.ControlHoverBg))).
												OnClick(func() {
													if w.core != nil {
														_ = w.core.RemoveFilter(w.isVideo(), idx)
													}
													cur := slices.Clone(w.activeFilters.Peek())
													if idx < len(cur) {
														w.activeFilters.Set(slices.Delete(cur, idx, idx+1))
													}
												}).
												Children(func() { ui.Icon(theme.Icon("trash")).Style(s.Width(12), s.Height(12)) })
										})
								}
							})
						})
					})
				})
			})

			// Right Pane: Saved Filters Library
			ui.Column().Style(s.Of(cardStyle(p), s.Grow(2))).Children(func() {
				ui.Text(i18n.T("win.filter.savedFilters")).Style(s.FontSize(13), s.FontWeight(s.Semibold))
				ui.Show(func() bool { return len(w.savedFilters.Get()) == 0 }, func() {
					emptystate.Render(emptystate.Config{
						Illustration: emptystate.HistoryIllustration(),
						Title:        i18n.T("win.filter.noSaved"),
						Colors:       studio.EmptyStatePalette(windowStudioColors(w.cfg)),
						Compact:      true,
						FillHeight:   true,
					})
				}, func() {
					ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						ui.Dynamic(func() {
							saved := w.savedFilters.Get()
							ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
								for i, item := range saved {
									idx := i
									sf := item
									ui.Row().
										Style(s.Of(
											s.Padding(6, 8),
											s.Radius(7),
											s.Background(p.ControlBg),
											s.Align(s.Center),
											s.Gap(6),
										)).
										Children(func() {
											ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
												ui.Text(sf.Name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
												ui.Text(sf.FilterString).Style(s.FontSize(10.5), s.TextColor(p.TextMuted), s.SingleLine(true))
											})
											label := i18n.T("common.apply")
											if sf.IsEnabled {
												label = i18n.T("common.remove")
											}
											ui.Button(label).OnClick(func() { w.ToggleSavedFilter(idx) })
											ui.ButtonBase().Label(i18n.Tf("win.filter.deleteSaved", map[string]any{"name": sf.Name})).
												Style(s.Padding(3, 5), s.Radius(4)).
												OnClick(func() {
													next := slices.Delete(slices.Clone(w.savedFilters.Peek()), idx, idx+1)
													w.savedFilters.Set(next)
													if w.store != nil {
														_ = w.store.Set(w.kind, next)
													}
												}).
												Children(func() { ui.Icon(theme.Icon("trash")).Style(s.Width(12), s.Height(12)) })
										})
								}
							})
						})
					})
				})
			})
		})

	// "+" Add Filter Preset Dialog Sheet (unified studio.ModalDialog on DialogBase)
	filterColors := windowStudioColors(w.cfg)
	presets := config.FilterPresets(w.kind)
	ids := make([]string, len(presets))
	byID := make(map[string]config.FilterPreset, len(presets))
	for i, pr := range presets {
		ids[i] = pr.ID
		byID[pr.ID] = pr
	}
	initialID := ""
	if len(ids) > 0 {
		initialID = ids[0]
	}
	selectedID := ui.NewSignal(initialID)
	paramVals := map[string]*ui.Signal[string]{}

	studio.ModalDialog(w.showPresetDlg, filterColors, studio.DialogOptions{
		Label: i18n.T("win.filter.addPreset"),
		TitleFn: func() string {
			return i18n.Tf("win.filter.addPresetTitle", map[string]any{"title": w.Title()})
		},
		ShowClose: true,
		Width:     440,
		Body: func() {
			windowSelectNamed(w.cfg, selectedID, ids, func(id string) string {
				if pr, ok := byID[id]; ok {
					return pr.Label
				}
				return id
			}).Label(i18n.T("win.filter.filterPresetLabel")).Style(s.Width(s.Fill))

			ui.Dynamic(func() {
				pr, ok := byID[selectedID.Get()]
				if !ok {
					return
				}
				paramVals = make(map[string]*ui.Signal[string], len(pr.Parameters))
				if len(pr.Parameters) == 0 {
					ui.Text(i18n.T("win.filter.noParams")).
						Style(s.FontSize(12.5), s.Dynamic(func() s.Attr { return s.TextColor(filterColors().TextSecondary) }))
					return
				}
				ui.Column().Style(s.Gap(10), s.Align(s.Stretch)).Children(func() {
					for _, param := range pr.Parameters {
						pm := param
						sig := ui.NewSignal(pm.Default)
						paramVals[pm.Name] = sig
						ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
							ui.Text(pm.Name).Style(
								s.Width(84),
								s.FontSize(12.5),
								s.FontWeight(s.Medium),
								s.Dynamic(func() s.Attr { return s.TextColor(filterColors().TextSecondary) }),
							)
							if len(pm.Choices) > 0 {
								windowSelect(w.cfg, sig, pm.Choices).Label(pm.Name).Style(s.Grow(1))
							} else {
								ph := pm.Default
								if pm.Numeric {
									ph = fmt.Sprintf("%g..%g", pm.Min, pm.Max)
								}
								studio.TextInput(sig, filterColors).Placeholder(ph).Label(pm.Name).Style(s.Grow(1))
							}
						})
					}
				})
			})

			studio.DialogErrorBanner(w.statusMsg.Get, filterColors, "")
		},
		Footer: func() {
			studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, filterColors, func() {
				w.showPresetDlg.Set(false)
			})
			studio.Button(i18n.T("common.add"), studio.ButtonPrimary, filterColors, func() {
				pr, ok := byID[selectedID.Peek()]
				if !ok {
					return
				}
				vals := make(map[string]string, len(paramVals))
				for k, sig := range paramVals {
					vals[k] = sig.Peek()
				}
				if err := w.AddPresetFilter(pr, vals); err == nil {
					w.showPresetDlg.Set(false)
				}
			})
		},
	})
}
