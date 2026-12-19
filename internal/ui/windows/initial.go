package windows

import (
	"fmt"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// InitialWindow implements IINA's iconic dark sleek Welcome Window (640x400).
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
	selectedURL   *ui.Signal[string]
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
		selectedURL:   ui.NewSignal(""),
		dragOver:      ui.NewSignal(false),
	}
	w.Refresh()
	return w
}

// Refresh reloads recent entries from the history store.
func (w *InitialWindow) Refresh() {
	if w.history == nil {
		w.poster.post(func() { w.recentEntries.Set(nil) })
		return
	}
	entries := w.history.Entries()
	if len(entries) > 16 {
		entries = entries[:16]
	}
	w.poster.post(func() { w.recentEntries.Set(entries) })
}

// LastPlayed returns the most recent playback history entry if available.
func (w *InitialWindow) LastPlayed() (model.HistoryEntry, bool) {
	list := w.recentEntries.Peek()
	if len(list) == 0 {
		return model.HistoryEntry{}, false
	}
	return list[0], true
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
		Width:         640,
		Height:        400,
		MinWidth:      560,
		MinHeight:     360,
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

func (w *InitialWindow) openEntry(url string) {
	if url == "" {
		return
	}
	if w.OnOpenURL != nil {
		w.OnOpenURL(url)
	} else if w.OnOpenFiles != nil {
		w.OnOpenFiles([]string{url})
	}
}

type welcomeColors struct {
	leftBg       s.Color
	rightBg      s.Color
	divider      s.Color
	cardBg       s.Color
	cardBorder   s.Color
	btnBg        s.Color
	btnHoverBg   s.Color
	btnBorder    s.Color
	badgeBg      s.Color
	rowHoverBg   s.Color
	rowSelectBg  s.Color
	textPrimary  s.Color
	textSecondary s.Color
	textMuted    s.Color
	accent       s.Color
	accentText   s.Color
	progTrack    s.Color
}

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
			leftBg:        s.RGB(238, 238, 241),
			rightBg:       s.RGB(252, 252, 254),
			divider:       s.RGBA(0, 0, 0, 0.09),
			cardBg:        s.RGBA(0, 0, 0, 0.04),
			cardBorder:    s.RGBA(0, 0, 0, 0.09),
			btnBg:         s.RGBA(0, 0, 0, 0.05),
			btnHoverBg:    s.RGBA(0, 0, 0, 0.10),
			btnBorder:     s.RGBA(0, 0, 0, 0.10),
			badgeBg:       s.RGBA(0, 0, 0, 0.07),
			rowHoverBg:    s.RGBA(0, 0, 0, 0.05),
			rowSelectBg:   s.RGBA(0, 122, 255, 0.12),
			textPrimary:   s.RGB(28, 28, 30),
			textSecondary: s.RGB(108, 108, 114),
			textMuted:     s.RGB(142, 142, 148),
			accent:        s.RGB(0, 122, 255),
			accentText:    s.RGB(255, 255, 255),
			progTrack:     s.RGBA(0, 0, 0, 0.10),
		}
	}

	return welcomeColors{
		leftBg:        s.RGB(26, 26, 30),
		rightBg:       s.RGB(20, 20, 23),
		divider:       s.RGBA(255, 255, 255, 0.08),
		cardBg:        s.RGBA(255, 255, 255, 0.05),
		cardBorder:    s.RGBA(255, 255, 255, 0.10),
		btnBg:         s.RGBA(255, 255, 255, 0.08),
		btnHoverBg:    s.RGBA(255, 255, 255, 0.15),
		btnBorder:     s.RGBA(255, 255, 255, 0.12),
		badgeBg:       s.RGBA(255, 255, 255, 0.09),
		rowHoverBg:    s.RGBA(255, 255, 255, 0.07),
		rowSelectBg:   s.RGBA(10, 132, 255, 0.18),
		textPrimary:   s.RGBA(255, 255, 255, 0.94),
		textSecondary: s.RGBA(255, 255, 255, 0.64),
		textMuted:     s.RGBA(255, 255, 255, 0.42),
		accent:        s.RGB(10, 132, 255),
		accentText:    s.RGB(255, 255, 255),
		progTrack:     s.RGBA(255, 255, 255, 0.14),
	}
}

var welcomeIconShadow = []s.BoxShadow{
	{Y: 6, Blur: 16, Color: s.RGBA(10, 132, 255, 0.32)},
}

// View builds the native MyGo view for InitialWindow (640x400 dark sleek IINA welcome).
func (w *InitialWindow) View() {
	w.poster.bind()
	ctx := ui.Current()
	var titleBar ui.Reader[ui.TitleBar]
	if ctx != nil {
		titleBar = ctx.TitleBar()
	}

	colors := func() welcomeColors {
		return resolveWelcomeColors(w.cfg)
	}

	ui.Row().
		Style(s.Dynamic(func() s.Attr {
			wc := colors()
			attrs := []s.Attr{
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Background(wc.rightBg),
				s.TextColor(wc.textPrimary),
				s.Align(s.Stretch),
			}
			if w.dragOver.Get() {
				attrs = append(attrs, s.BorderWidth(2), s.BorderColor(wc.accent))
			}
			return s.Of(attrs...)
		})).
		OnFileDragOver(func(over bool) { w.dragOver.Set(over) }).
		OnFileDrop(func(files []string) {
			w.dragOver.Set(false)
			if len(files) > 0 && w.OnOpenFiles != nil {
				w.OnOpenFiles(files)
			}
		}).
		Children(func() {
			// Left Column (220px): Brand Emblem + Version Badge + Open Pill Buttons + Resume Card
			ui.Column().
				DragWindow().
				Style(s.Dynamic(func() s.Attr {
					wc := colors()
					topPad := float32(34)
					if titleBar != nil {
						if b := titleBar.Get().Bottom; b > 0 {
							topPad = max(b+10, float32(34))
						}
					}
					return s.Of(
						s.Width(220),
						s.Height(s.Fill),
						s.NoShrink(true),
						s.Padding(topPad, 16, 16, 16),
						s.Gap(12),
						s.Align(s.Stretch),
						s.Background(wc.leftBg),
						s.BorderWidth(0, 1, 0, 0),
						s.BorderColor(wc.divider),
					)
				})).
				Children(func() {
					// Brand Emblem + Title + Version Pill Badge
					ui.Column().Style(s.Align(s.Center), s.Gap(6), s.Padding(2, 0, 4, 0)).Children(func() {
						ui.Box().
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Width(52),
									s.Height(52),
									s.Radius(14),
									s.Background(wc.accent),
									s.Shadow(welcomeIconShadow),
									s.Align(s.Center),
									s.Justify(s.Center),
								)
							})).
							Children(func() {
								ui.Icon(theme.Icon("play")).Style(s.Width(24), s.Height(24), s.Dynamic(func() s.Attr {
									return s.TextColor(colors().accentText)
								}))
							})

						ui.Text("BeePlayer").Style(
							s.FontSize(19),
							s.FontWeight(s.Bold),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
						)

						ui.Box().
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Padding(2, 8),
									s.Radius(10),
									s.Background(wc.badgeBg),
								)
							})).
							Children(func() {
								ui.Text("v" + w.version).Style(
									s.FontSize(10.5),
									s.FontWeight(s.Medium),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
								)
							})
					})

					// Two clean full-width pill action buttons: Open… (⌘O) and Open URL… (⇧⌘O)
					pillAction := func(displayTitle, ariaLabel, shortcut, iconName string, primary bool, onClick func()) {
						ui.ButtonBase().
							Label(ariaLabel).
							OnClick(onClick).
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								bg := wc.btnBg
								hoverBg := wc.btnHoverBg
								fg := wc.textPrimary
								border := wc.btnBorder
								if primary {
									bg = wc.accent
									hoverBg = wc.accent.Alpha(0.88)
									fg = wc.accentText
									border = wc.accent
								}
								return s.Of(
									s.Width(s.Fill),
									s.Height(34),
									s.Padding(0, 12),
									s.Radius(10),
									s.Background(bg),
									s.BorderWidth(1),
									s.BorderColor(border),
									s.TextColor(fg),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(hoverBg)),
								)
							})).
							Children(func() {
								ui.Icon(theme.Icon(iconName)).Style(s.Width(14), s.Height(14))
								ui.Text(displayTitle).Style(s.Grow(1), s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
								ui.Text(shortcut).Style(
									s.FontSize(11),
									s.FontWeight(s.Medium),
									s.Dynamic(func() s.Attr {
										wc := colors()
										if primary {
											return s.TextColor(wc.accentText.Alpha(0.78))
										}
										return s.TextColor(wc.textMuted)
									}),
								)
							})
					}

					ui.Column().Style(s.Gap(8), s.Align(s.Stretch)).Children(func() {
						pillAction("Open…", "Open File…", "⌘O", "folder", true, func() {
							if w.actions.OpenFileDialog != nil {
								w.actions.OpenFileDialog(false)
							}
						})
						pillAction("Open URL…", "Open URL…", "⇧⌘O", "network", false, func() {
							if w.actions.OpenURLWindow != nil {
								w.actions.OpenURLWindow(false)
							}
						})
					})

					ui.Box().Style(s.Grow(1))

					// Resume Last Playback card (shown when history exists)
					ui.Show(func() bool { return len(w.recentEntries.Get()) > 0 }, func() {
						ui.Column().
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Width(s.Fill),
									s.Padding(10),
									s.Gap(6),
									s.Radius(10),
									s.Background(wc.cardBg),
									s.BorderWidth(1),
									s.BorderColor(wc.cardBorder),
									s.Align(s.Stretch),
								)
							})).
							Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
									ui.Icon(theme.Icon("play")).Style(s.Width(11), s.Height(11), s.Dynamic(func() s.Attr {
										return s.TextColor(colors().accent)
									}))
									ui.Text("Resume Last Playback").Style(
										s.FontSize(11),
										s.FontWeight(s.Semibold),
										s.SingleLine(true),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
									)
								})

								ui.Text(func() string {
									list := w.recentEntries.Get()
									if len(list) == 0 {
										return ""
									}
									return list[0].Name
								}).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
								)

								ui.ProgressBar(func() float64 {
									list := w.recentEntries.Get()
									if len(list) == 0 || list[0].Duration <= 0 {
										return 0
									}
									return float64(list[0].Progress) / float64(list[0].Duration)
								}).Label("Last Playback Progress").Style(s.Height(4), s.Radius(2))

								ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
									ui.Text(func() string {
										list := w.recentEntries.Get()
										if len(list) == 0 {
											return ""
										}
										return fmt.Sprintf("%s / %s",
											model.FormatVideoTime(list[0].Progress.Seconds(), false),
											model.FormatVideoTime(list[0].Duration.Seconds(), false),
										)
									}).Style(
										s.Grow(1),
										s.FontSize(10),
										s.SingleLine(true),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
									)

									ui.ButtonBase().
										Label("Resume").
										OnClick(func() {
											if last, ok := w.LastPlayed(); ok {
												w.openEntry(last.URL)
											}
										}).
										Style(s.Dynamic(func() s.Attr {
											wc := colors()
											return s.Of(
												s.Padding(4, 10),
												s.Radius(7),
												s.Background(wc.accent),
												s.TextColor(wc.accentText),
												s.Cursor(s.CursorPointer),
												s.Hover(s.Background(wc.accent.Alpha(0.86))),
											)
										})).
										Children(func() {
											ui.Text("Resume").Style(s.FontSize(11), s.FontWeight(s.Semibold))
										})
								})
							})
					})
				})

			// Right Column: Recent Files list (or subtle drop-zone hint when empty)
			ui.Column().
				Style(s.Of(
					s.Grow(1),
					s.Height(s.Fill),
					s.Padding(18, 18, 16, 18),
					s.Gap(10),
					s.Align(s.Stretch),
				)).
				Children(func() {
					// Draggable top header
					ui.Row().DragWindow().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(2, 4, 2, 4)).Children(func() {
						ui.Text("Recent Files").Style(
							s.Grow(1),
							s.FontSize(13),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
						)
						ui.ButtonBase().
							Label("History…").
							OnClick(func() {
								if w.actions.OpenHistoryWindow != nil {
									w.actions.OpenHistoryWindow()
								}
							}).
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								return s.Of(
									s.Padding(4, 10),
									s.Radius(7),
									s.Background(wc.btnBg),
									s.TextColor(wc.textSecondary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(wc.btnHoverBg), s.TextColor(wc.textPrimary)),
								)
							})).
							Children(func() {
								ui.Text("History…").Style(s.FontSize(11.5), s.FontWeight(s.Medium))
							})
					})

					// Empty drop-zone hint vs Recent Files list
					ui.Show(func() bool { return len(w.recentEntries.Get()) == 0 }, func() {
						ui.Column().
							Label("Drop Media Zone").
							Style(s.Dynamic(func() s.Attr {
								wc := colors()
								border := wc.cardBorder
								bg := wc.cardBg
								if w.dragOver.Get() {
									border = wc.accent
									bg = wc.accent.Alpha(0.12)
								}
								return s.Of(
									s.Grow(1),
									s.Padding(24),
									s.Radius(12),
									s.Background(bg),
									s.BorderWidth(1.5),
									s.BorderStyle(s.Dashed),
									s.BorderColor(border),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Gap(8),
								)
							})).
							Children(func() {
								ui.Icon(theme.Icon("folder")).Style(s.Width(28), s.Height(28), s.Dynamic(func() s.Attr {
									return s.TextColor(colors().textMuted)
								}))
								ui.Text("Drop files here to play").Style(
									s.FontSize(13),
									s.FontWeight(s.Medium),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
								)
								ui.Text("No recent playback history").Style(
									s.FontSize(11.5),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							})
					}, func() {
						ui.List(w.recentEntries, func(e model.HistoryEntry) string {
							return e.URL
						}, func(e model.HistoryEntry, _ ui.ListRow) {
							entry := e
							iconName := "video"
							if entry.IsNetwork {
								iconName = "network"
							}
							var ratio float32
							if entry.Duration > 0 && entry.Progress > 0 {
								ratio = float32(entry.Progress) / float32(entry.Duration)
								if ratio > 1 {
									ratio = 1
								}
							}
							ui.Row().
								Style(s.Dynamic(func() s.Attr {
									wc := colors()
									attrs := []s.Attr{
										s.Width(s.Fill),
										s.Padding(8, 10),
										s.Gap(10),
										s.Radius(8),
										s.Align(s.Center),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(wc.rowHoverBg)),
									}
									if w.selectedURL.Get() == entry.URL {
										attrs = append(attrs, s.Background(wc.rowSelectBg))
									}
									return s.Of(attrs...)
								})).
								OnPointer(func(ev ui.PointerEvent) {
									if ev.Kind == ui.PointerPress && ev.Button == 0 {
										w.selectedURL.Set(entry.URL)
										if ev.Clicks >= 2 {
											w.openEntry(entry.URL)
										}
									}
								}).
								Children(func() {
									ui.Box().
										Style(s.Dynamic(func() s.Attr {
											wc := colors()
											return s.Of(
												s.Width(28),
												s.Height(28),
												s.Radius(7),
												s.Background(wc.cardBg),
												s.Align(s.Center),
												s.Justify(s.Center),
												s.NoShrink(true),
											)
										})).
										Children(func() {
											ui.Icon(theme.Icon(iconName)).Style(s.Width(15), s.Height(15), s.Dynamic(func() s.Attr {
												return s.TextColor(colors().textSecondary)
											}))
										})

									ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
										ui.Text(entry.Name).Style(
											s.FontSize(12.5),
											s.FontWeight(s.Medium),
											s.SingleLine(true),
											s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
										)
										ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
											ui.Text(filepath.Dir(entry.URL)).Style(
												s.Grow(1),
												s.FontSize(10.5),
												s.SingleLine(true),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
											)
											if ratio > 0 {
												ui.Box().
													Style(s.Width(44), s.Height(3), s.Radius(1.5), s.NoShrink(true)).
													Draw(func(p *ui.Painter, r ui.Rect) {
														wc := colors()
														p.Fill(r, wc.progTrack, 1.5)
														p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, wc.accent, 1.5)
													})
											}
										})
									})

									if entry.Duration > 0 {
										ui.Text(model.FormatVideoTime(entry.Duration.Seconds(), false)).
											Style(
												s.FontSize(11),
												s.NoShrink(true),
												s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
											)
									}
								})
						}).
							OnActivate(func(e model.HistoryEntry) { w.openEntry(e.URL) }).
							RowLabel(func(e model.HistoryEntry) string { return e.Name }).
							Label("Recent Files").
							Style(s.Grow(1), s.Width(s.Fill))
					})
				})
		})
}
