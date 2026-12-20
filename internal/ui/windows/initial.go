package windows

import (
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// InitialWindow implements BeePlayer's calm, minimal Welcome Window (580x350).
type InitialWindow struct {
	cfg     *config.Store
	history *config.HistoryStore
	actions beeui.AppActions
	version string

	OnOpenFiles func(paths []string)
	OnOpenURL   func(url string)

	mu  sync.Mutex
	win *mygo.Window

	recentEntries *ui.Signal[[]model.HistoryEntry]
	dragOver      *ui.Signal[bool]
	poster        uiPoster
}

// NewInitialWindow creates a Welcome window controller.
func NewInitialWindow(cfg *config.Store, history *config.HistoryStore, actions beeui.AppActions, version string) *InitialWindow {
	if version == "" {
		version = "1.0.0"
	}
	w := &InitialWindow{
		cfg:           cfg,
		history:       history,
		actions:       actions,
		version:       version,
		recentEntries: ui.NewSignalFunc([]model.HistoryEntry(nil), nil),
		dragOver:      ui.NewSignal(false),
	}
	w.Refresh()
	return w
}

// Refresh reloads recent entries from the history store.
func (w *InitialWindow) Refresh() {
	w.poster.post(func() {
		w.recentEntries.Set(w.recent())
	})
}

func (w *InitialWindow) recent() []model.HistoryEntry {
	if w.history == nil {
		return nil
	}
	return w.history.Entries()
}

// LastPlayed returns the most recent playback history entry if available.
func (w *InitialWindow) LastPlayed() (model.HistoryEntry, bool) {
	if list := w.recent(); len(list) > 0 {
		return list[0], true
	}
	return model.HistoryEntry{}, false
}

// Show creates (if needed) and focuses the InitialWindow.
func (w *InitialWindow) Show() *mygo.Window {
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
		Title:         "Welcome to BeePlayer",
		Width:         580,
		Height:        350,
		MinWidth:      520,
		MinHeight:     320,
		TitleBarStyle: mygo.TitleBarHiddenInset,
		StateKey:      "beeplayer.initial",
		Content:       ui.View(w.View),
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

// Close closes the welcome window.
func (w *InitialWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the window is currently open.
func (w *InitialWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

func (w *InitialWindow) openEntry(u string) {
	if u == "" {
		return
	}
	if w.OnOpenURL != nil {
		w.OnOpenURL(u)
	} else if w.OnOpenFiles != nil {
		w.OnOpenFiles([]string{u})
	}
}

type welcomeColors struct {
	bg                s.Color
	dragBg            s.Color
	dragRing          s.Color
	divider           s.Color
	markBg            s.Color
	markBorder        s.Color
	markFg            s.Color
	actionBg          s.Color
	actionHoverBg     s.Color
	actionPressedBg   s.Color
	actionBorder      s.Color
	actionHoverBorder s.Color
	rowHoverBg        s.Color
	rowPressedBg      s.Color
	textPrimary       s.Color
	textSecondary     s.Color
	textMuted         s.Color
	progTrack         s.Color
	progFill          s.Color
}

var (
	welcomeActionTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	welcomeRowTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 110 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	welcomeDragTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
	}
)

func resolveWelcomeColors(cfg *config.Store) welcomeColors {
	pref := config.ThemeDark
	if cfg != nil {
		pref = config.Theme(cfg.Int(config.KeyThemeMaterial))
	}
	sysDark := true
	if ctx := ui.Current(); ctx != nil {
		sysDark = ctx.Theme().Dark
	}
	isDark := true
	switch pref {
	case config.ThemeLight:
		isDark = false
	case config.ThemeSystem:
		isDark = sysDark
	default:
		isDark = true
	}

	if !isDark {
		return welcomeColors{
			bg:                s.RGB(246, 246, 248),
			dragBg:            s.RGB(239, 239, 242),
			dragRing:          s.RGBA(0, 0, 0, 0.22),
			divider:           s.RGBA(0, 0, 0, 0.07),
			markBg:            s.RGBA(0, 0, 0, 0.045),
			markBorder:        s.RGBA(0, 0, 0, 0.08),
			markFg:            s.RGBA(0, 0, 0, 0.78),
			actionBg:          s.RGBA(0, 0, 0, 0.04),
			actionHoverBg:     s.RGBA(0, 0, 0, 0.08),
			actionPressedBg:   s.RGBA(0, 0, 0, 0.11),
			actionBorder:      s.RGBA(0, 0, 0, 0.08),
			actionHoverBorder: s.RGBA(0, 0, 0, 0.12),
			rowHoverBg:        s.RGBA(0, 0, 0, 0.045),
			rowPressedBg:      s.RGBA(0, 0, 0, 0.08),
			textPrimary:       s.RGBA(0, 0, 0, 0.88),
			textSecondary:     s.RGBA(0, 0, 0, 0.56),
			textMuted:         s.RGBA(0, 0, 0, 0.36),
			progTrack:         s.RGBA(0, 0, 0, 0.09),
			progFill:          s.RGBA(0, 0, 0, 0.38),
		}
	}

	return welcomeColors{
		bg:                s.RGB(22, 22, 24),
		dragBg:            s.RGB(29, 29, 31),
		dragRing:          s.RGBA(255, 255, 255, 0.22),
		divider:           s.RGBA(255, 255, 255, 0.06),
		markBg:            s.RGBA(255, 255, 255, 0.06),
		markBorder:        s.RGBA(255, 255, 255, 0.08),
		markFg:            s.RGBA(255, 255, 255, 0.86),
		actionBg:          s.RGBA(255, 255, 255, 0.05),
		actionHoverBg:     s.RGBA(255, 255, 255, 0.10),
		actionPressedBg:   s.RGBA(255, 255, 255, 0.13),
		actionBorder:      s.RGBA(255, 255, 255, 0.08),
		actionHoverBorder: s.RGBA(255, 255, 255, 0.12),
		rowHoverBg:        s.RGBA(255, 255, 255, 0.06),
		rowPressedBg:      s.RGBA(255, 255, 255, 0.10),
		textPrimary:       s.RGBA(255, 255, 255, 0.90),
		textSecondary:     s.RGBA(255, 255, 255, 0.56),
		textMuted:         s.RGBA(255, 255, 255, 0.36),
		progTrack:         s.RGBA(255, 255, 255, 0.10),
		progFill:          s.RGBA(255, 255, 255, 0.42),
	}
}

func formatRecentHint(e model.HistoryEntry) string {
	if e.IsNetwork {
		if parsed, err := url.Parse(e.URL); err == nil && parsed.Host != "" {
			return parsed.Host
		}
		return e.URL
	}
	dir := filepath.Dir(e.URL)
	if dir == "." || dir == "" {
		return ""
	}
	return dir
}

// View builds the native MyGo view for InitialWindow.
func (w *InitialWindow) View() {
	w.poster.bind()
	if w.history != nil {
		ui.OnCleanup(w.history.Subscribe(func(bool) { w.Refresh() }))
		w.Refresh()
	}
	ctx := ui.Current()
	var titleBar ui.Reader[ui.TitleBar]
	if ctx != nil {
		titleBar = ctx.TitleBar()
	}

	ui.Shortcut(ui.Cmd, ui.KeyO, func() {
		if w.actions.OpenFileDialog != nil {
			w.actions.OpenFileDialog(false)
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() {
		if w.actions.OpenURLWindow != nil {
			w.actions.OpenURLWindow(false)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if w.actions.OpenSettingsWindow != nil {
			w.actions.OpenSettingsWindow("")
		}
	})

	searchQuery := ui.NewSignal("")
	filteredRecent := ui.NewMemoFunc(func() []model.HistoryEntry {
		all := w.recentEntries.Get()
		q := strings.TrimSpace(strings.ToLower(searchQuery.Get()))
		if q == "" {
			return all
		}
		out := make([]model.HistoryEntry, 0, len(all))
		for _, e := range all {
			if strings.Contains(strings.ToLower(e.Name), q) || strings.Contains(strings.ToLower(e.URL), q) {
				out = append(out, e)
			}
		}
		return out
	}, nil)

	colors := func() welcomeColors {
		return resolveWelcomeColors(w.cfg)
	}

	ui.Row().
		Style(s.Dynamic(func() s.Attr {
			wc := colors()
			bg := wc.bg
			border := s.Transparent
			if w.dragOver.Get() {
				bg = wc.dragBg
				border = wc.dragRing
			}
			return s.Of(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Background(bg),
				s.BorderWidth(1),
				s.BorderColor(border),
				s.TextColor(wc.textPrimary),
				s.Align(s.Stretch),
				ui.Animate(welcomeDragTransition),
			)
		})).
		OnFileDragOver(func(over bool) { w.dragOver.Set(over) }).
		OnFileDrop(func(files []string) {
			w.dragOver.Set(false)
			if len(files) > 0 && w.OnOpenFiles != nil {
				w.OnOpenFiles(files)
			}
		}).
		Children(func() {
			// Left Column (208px): Quiet monochrome play mark, BeePlayer title, and subtle action rows.
			ui.Column().
				DragWindow().
				Style(s.Dynamic(func() s.Attr {
					wc := colors()
					topPad := float32(36)
					if titleBar != nil {
						if b := titleBar.Get().Bottom; b > 0 {
							topPad = max(b+10, float32(36))
						}
					}
					return s.Of(
						s.Width(208),
						s.Height(s.Fill),
						s.NoShrink(true),
						s.Padding(topPad, 18, 20, 18),
						s.Align(s.Stretch),
						s.BorderWidth(0, 1, 0, 0),
						s.BorderColor(wc.divider),
					)
				})).
				Children(func() {
					ui.Box().Style(s.Grow(1))

					// Quiet flat monochrome play mark + BeePlayer title
					ui.Column().Style(s.Align(s.Center), s.Gap(10), s.MarginBottom(22)).Children(func() {
						ui.Box().
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Width(44),
									s.Height(44),
									s.Radius(12),
									s.Background(wc.markBg),
									s.BorderWidth(1),
									s.BorderColor(wc.markBorder),
									s.Align(s.Center),
									s.Justify(s.Center),
								)
							})).
							Children(func() {
								ui.Icon(theme.Icon("play")).Style(
									s.Width(17),
									s.Height(17),
									s.MarginLeft(1),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().markFg) }),
								)
							})

						ui.Text("BeePlayer").Style(
							s.FontSize(15.5),
							s.FontWeight(s.Semibold),
							s.LetterSpacing(-0.2),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
						)
					})

					// Matching quiet translucent action rows: Open… (⌘O) and Open URL… (⇧⌘O)
					actionRow := func(displayTitle, ariaLabel, shortcut, iconName string, onClick func()) {
						ui.ButtonBase().
							Label(ariaLabel).
							OnClick(onClick).
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Width(s.Fill),
									s.Height(34),
									s.Padding(0, 11),
									s.Radius(8),
									s.Background(wc.actionBg),
									s.BorderWidth(1),
									s.BorderColor(wc.actionBorder),
									s.TextColor(wc.textPrimary),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									ui.Animate(welcomeActionTransition),
									s.Hover(s.Background(wc.actionHoverBg), s.BorderColor(wc.actionHoverBorder)),
									s.Pressed(s.Scale(0.98), s.Background(wc.actionPressedBg)),
								)
							})).
							Children(func() {
								ui.Icon(theme.Icon(iconName)).Style(
									s.Width(13),
									s.Height(13),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
								)
								ui.Text(displayTitle).Style(
									s.Grow(1),
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
								)
								ui.Text(shortcut).Style(
									s.FontSize(11),
									s.FontWeight(s.Regular),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							})
					}

					ui.Column().Style(s.Gap(8), s.Align(s.Stretch)).Children(func() {
						actionRow("Open…", "Open File…", "⌘O", "folder", func() {
							if w.actions.OpenFileDialog != nil {
								w.actions.OpenFileDialog(false)
							}
						})
						actionRow("Open URL…", "Open URL…", "⇧⌘O", "network", func() {
							if w.actions.OpenURLWindow != nil {
								w.actions.OpenURLWindow(false)
							}
						})
						actionRow("Settings…", "Settings…", "⌘,", "cinema-settings", func() {
							if w.actions.OpenSettingsWindow != nil {
								w.actions.OpenSettingsWindow("")
							}
						})
					})

					ui.Box().Style(s.Grow(1.3))
				})

			// Right Column: Quiet "Recent" header + inline filter (>5 items) + open drop surface or full scrollable recent list.
			ui.Column().
				Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(s.Fill),
					s.Padding(16, 16, 14, 16),
					s.Gap(8),
					s.Align(s.Stretch),
				)).
				Children(func() {
					// Draggable minimal header with quiet Clear link when entries exist
					ui.Row().DragWindow().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(2, 6, 4, 6)).Children(func() {
						ui.Text("Recent").Style(
							s.Grow(1),
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.LetterSpacing(0.2),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
						)
						ui.Show(func() bool { return len(w.recentEntries.Get()) > 0 }, func() {
							ui.ButtonBase().
								Label("Clear Recent").
								Tooltip("Clear Recent").
								OnClick(func() {
									searchQuery.Set("")
									if w.history != nil {
										_ = w.history.Clear()
									}
								}).
								Style(s.Dynamic(func() s.Attr {
									wc := colors()
									return s.Of(
										s.Padding(2, 5),
										s.Radius(5),
										s.TextColor(wc.textMuted),
										s.Cursor(s.CursorPointer),
										ui.Animate(welcomeActionTransition),
										s.Hover(s.Background(wc.rowHoverBg), s.TextColor(wc.textPrimary)),
										s.Pressed(s.Scale(0.97)),
									)
								})).
								Children(func() {
									ui.Text("Clear").Style(s.FontSize(11.5), s.FontWeight(s.Regular))
								})
						})
					})

					// Subtle minimal inline filter (only shown when > 5 history entries exist)
					ui.Show(func() bool { return len(w.recentEntries.Get()) > 5 }, func() {
						ui.TextInput(searchQuery).
							Placeholder("Filter recent…").
							Label("Filter Recent").
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Width(s.Fill),
									s.Height(26),
									s.MinHeight(26),
									s.Padding(0, 9),
									s.Radius(7),
									s.Background(wc.actionBg),
									s.BorderWidth(1),
									s.BorderColor(wc.actionBorder),
									s.TextColor(wc.textPrimary),
									s.FontSize(11.5),
									ui.Animate(welcomeActionTransition),
									s.Hover(s.Background(wc.actionHoverBg), s.BorderColor(wc.actionHoverBorder)),
									s.Focused(s.Background(wc.actionHoverBg), s.BorderColor(wc.dragRing)),
								)
							}))
					})

					// Clean empty drop surface vs full scrollable recent files list
					ui.Show(func() bool { return len(w.recentEntries.Get()) == 0 }, func() {
						ui.Column().
							DragWindow().
							Label("Drop Media Zone").
							Style(s.Of(
								s.Grow(1),
								s.Width(s.Fill),
								s.Padding(0, 16, 20, 16),
								s.Align(s.Center),
								s.Justify(s.Center),
							)).
							Children(func() {
								ui.Text("Drop files to play").Style(
									s.FontSize(12.5),
									s.FontWeight(s.Regular),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							})
					}, func() {
						ui.Show(func() bool { return len(filteredRecent.Get()) == 0 }, func() {
							ui.Column().
								Style(s.Of(
									s.Grow(1),
									s.Width(s.Fill),
									s.Padding(0, 16, 20, 16),
									s.Align(s.Center),
									s.Justify(s.Center),
								)).
								Children(func() {
									ui.Text("No matching items").Style(
										s.FontSize(12),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
									)
								})
						}, func() {
							ui.List(filteredRecent, func(e model.HistoryEntry) string {
								return e.URL
							}, func(e model.HistoryEntry, _ ui.ListRow) {
								entry := e
								hint := formatRecentHint(entry)
								var ratio float32
								if entry.Duration > 0 && entry.Progress > 0 {
									ratio = float32(entry.Progress) / float32(entry.Duration)
									if ratio > 1 {
										ratio = 1
									}
								}
								rowHovered := ui.NewSignal(false)
								ui.Row().
									OnHover(rowHovered.Set).
									Style(s.Dynamic(func() s.Attr {
										wc := colors()
										bg := s.Transparent
										if rowHovered.Get() {
											bg = wc.rowHoverBg
										}
										return s.Of(
											s.Width(s.Fill),
											s.Padding(0, 4, 0, 0),
											s.MarginBottom(2),
											s.Gap(4),
											s.Radius(7),
											s.Background(bg),
											s.Align(s.Center),
											ui.Animate(welcomeRowTransition),
										)
									})).
									Children(func() {
										ui.ButtonBase().
											Label(entry.Name).
											OnClick(func() { w.openEntry(entry.URL) }).
											Style(s.Dynamic(func() s.Attr {
												wc := colors()
												return s.Of(
													s.Grow(1),
													s.MinWidth(0),
													s.Padding(7, 4, 7, 8),
													s.Gap(10),
													s.Radius(7),
													s.Align(s.Center),
													s.Cursor(s.CursorPointer),
													s.Pressed(s.Background(wc.rowPressedBg)),
												)
											})).
											Children(func() {
												ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
													ui.Text(entry.Name).Style(
														s.FontSize(12.5),
														s.FontWeight(s.Medium),
														s.SingleLine(true),
														s.Ellipsis("…"),
														s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
													)
													if hint != "" {
														ui.Text(hint).Style(
															s.FontSize(10.5),
															s.SingleLine(true),
															s.Ellipsis("…"),
															s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
														)
													}
												})

												if entry.Duration > 0 {
													ui.Column().Style(s.NoShrink(true), s.Align(s.End), s.Gap(4)).Children(func() {
														ui.Text(model.FormatVideoTime(entry.Duration.Seconds(), false)).
															Style(
																s.FontSize(11),
																s.SingleLine(true),
																s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
															)
														if ratio > 0 {
															const barW float32 = 34
															fillW := max(barW*ratio, float32(2))
															ui.Box().
																Style(s.Dynamic(func() s.Attr {
																	return s.Of(
																		s.Width(barW),
																		s.Height(2),
																		s.Radius(1),
																		s.Background(colors().progTrack),
																	)
																})).
																Children(func() {
																	ui.Box().Style(s.Dynamic(func() s.Attr {
																		return s.Of(
																			s.Width(fillW),
																			s.Height(2),
																			s.Radius(1),
																			s.Background(colors().progFill),
																		)
																	}))
																})
														}
													})
												}
											})

										// Quiet remove (×) button revealed on row hover
										ui.ButtonBase().
											Label("Remove " + entry.Name).
											Tooltip("Remove from Recent").
											OnClick(func() {
												if w.history != nil {
													_ = w.history.Remove(entry.URL)
												}
											}).
											Style(s.Dynamic(func() s.Attr {
												wc := colors()
												op := float32(0)
												if rowHovered.Get() {
													op = 1
												}
												return s.Of(
													s.Width(22),
													s.Height(22),
													s.Radius(6),
													s.NoShrink(true),
													s.Align(s.Center),
													s.Justify(s.Center),
													s.Opacity(op),
													s.TextColor(wc.textMuted),
													s.Cursor(s.CursorPointer),
													ui.Animate(welcomeActionTransition),
													s.Hover(s.Background(wc.actionHoverBg), s.TextColor(wc.textPrimary)),
													s.Pressed(s.Scale(0.92), s.Background(wc.actionPressedBg)),
												)
											})).
											Children(func() {
												ui.Icon(theme.Icon("close")).Style(s.Width(11), s.Height(11))
											})
									})
							}).
								RowLabel(func(e model.HistoryEntry) string { return e.Name }).
								Label("Recent").
								Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
						})
					})
				})
		})
}
