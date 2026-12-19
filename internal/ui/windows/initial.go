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

// InitialWindow implements IINA's Welcome / InitialWindowController screen.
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
	if w.history == nil {
		w.poster.post(func() { w.recentEntries.Set(nil) })
		return
	}
	entries := w.history.Entries()
	if len(entries) > 12 {
		entries = entries[:12]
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
		Height:        440,
		MinWidth:      560,
		MinHeight:     380,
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

// View builds the native MyGo view for InitialWindow.
func (w *InitialWindow) View() {
	w.poster.bind()
	p := resolvePalette(w.cfg)

	ui.Row().
		Style(windowRootStyle(w.cfg)).
		OnFileDragOver(func(over bool) { w.dragOver.Set(over) }).
		OnFileDrop(func(files []string) {
			w.dragOver.Set(false)
			if len(files) > 0 && w.OnOpenFiles != nil {
				w.OnOpenFiles(files)
			}
		}).
		Children(func() {
			// Left Column: Branding + Drop Zone + Primary Open Buttons
			ui.Column().
				DragWindow().
				Style(s.Of(
					s.Width(280),
					s.Height(s.Fill),
					s.Padding(28, 22, 22, 22),
					s.Gap(16),
					s.Align(s.Stretch),
					s.Background(p.SurfaceBg),
					s.BorderWidth(0, 1, 0, 0),
					s.BorderColor(p.BorderSubtle),
				)).
				Children(func() {
					// Brand Header
					ui.Column().Style(s.Align(s.Center), s.Gap(8), s.Padding(12, 0, 4, 0)).Children(func() {
						ui.Box().
							Style(s.Of(
								s.Width(58),
								s.Height(58),
								s.Radius(14),
								s.Background(p.Accent),
								s.Align(s.Center),
								s.Justify(s.Center),
							)).
							Children(func() {
								ui.Icon(theme.Icon("play")).Style(s.Width(28), s.Height(28), s.TextColor(p.AccentText))
							})
						ui.Text("BeePlayer").Style(s.FontSize(20), s.FontWeight(s.Bold))
						ui.Text(fmt.Sprintf("Version %s", w.version)).
							Style(s.FontSize(11.5), s.TextColor(p.TextMuted))
					})

					// Drag-Drop Zone
					ui.Column().
						Label("Drop Media Zone").
						Style(s.Dynamic(func() s.Attr {
							border := p.BorderStrong
							bg := p.ControlBg
							if w.dragOver.Get() {
								border = p.Accent
								bg = p.Accent.Alpha(0.14)
							}
							return s.Of(
								s.Grow(1),
								s.Padding(14),
								s.Radius(12),
								s.Background(bg),
								s.BorderWidth(1.5),
								s.BorderStyle(s.Dashed),
								s.BorderColor(border),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Gap(6),
							)
						})).
						Children(func() {
							ui.Icon(theme.Icon("folder")).Style(s.Width(24), s.Height(24), s.TextColor(p.TextSecondary))
							ui.Text("Drop files here to play").
								Style(s.FontSize(12.5), s.TextColor(p.TextSecondary))
						})

					// Open File / Open URL buttons
					ui.Column().Style(s.Gap(8), s.Align(s.Stretch)).Children(func() {
						ui.PrimaryButton("Open File…").
							Style(s.Width(s.Fill)).
							OnClick(func() {
								if w.actions.OpenFileDialog != nil {
									w.actions.OpenFileDialog(false)
								}
							})
						ui.Button("Open URL…").
							Style(s.Width(s.Fill)).
							OnClick(func() {
								if w.actions.OpenURLWindow != nil {
									w.actions.OpenURLWindow(false)
								}
							})
					})
				})

			// Right Column: Resume Last Playback Card + Recent Files List
			ui.Column().
				Style(s.Of(
					s.Grow(1),
					s.Height(s.Fill),
					s.Padding(22),
					s.Gap(14),
					s.Align(s.Stretch),
				)).
				Children(func() {
					// Resume Last Playback card
					ui.Show(func() bool { return len(w.recentEntries.Get()) > 0 }, func() {
						ui.Column().Style(cardStyle(p)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Icon(theme.Icon("play")).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent))
								ui.Text("Resume Last Playback").Style(s.FontSize(12), s.FontWeight(s.Semibold))
							})
							ui.Text(func() string {
								list := w.recentEntries.Get()
								if len(list) == 0 {
									return ""
								}
								return list[0].Name
							}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))

							ui.ProgressBar(func() float64 {
								list := w.recentEntries.Get()
								if len(list) == 0 || list[0].Duration <= 0 {
									return 0
								}
								return float64(list[0].Progress) / float64(list[0].Duration)
							}).Label("Last Playback Progress").Style(s.Height(5), s.Radius(3))

							ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Text(func() string {
									list := w.recentEntries.Get()
									if len(list) == 0 {
										return ""
									}
									return fmt.Sprintf("%s / %s",
										model.FormatVideoTime(list[0].Progress.Seconds(), false),
										model.FormatVideoTime(list[0].Duration.Seconds(), false),
									)
								}).Style(s.Grow(1), s.FontSize(11), s.TextColor(p.TextMuted))

								ui.PrimaryButton("Resume").OnClick(func() {
									if last, ok := w.LastPlayed(); ok {
										w.openEntry(last.URL)
									}
								})
							})
						})
					})

					// Recent Files header
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						ui.Text("Recent Files").Style(s.Grow(1), s.FontSize(13), s.FontWeight(s.Semibold))
						ui.Button("History…").OnClick(func() {
							if w.actions.OpenHistoryWindow != nil {
								w.actions.OpenHistoryWindow()
							}
						})
					})

					// Recent list
					ui.Show(func() bool { return len(w.recentEntries.Get()) == 0 }, func() {
						ui.Column().
							Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								ui.Text("No recent playback history").
									Style(s.FontSize(12.5), s.TextColor(p.TextMuted))
							})
					}, func() {
						ui.List(w.recentEntries, func(e model.HistoryEntry) string {
							return e.URL
						}, func(e model.HistoryEntry, _ ui.ListRow) {
							entry := e
							ui.Row().
								Style(s.Of(
									s.Width(s.Fill),
									s.Padding(7, 10),
									s.Gap(8),
									s.Radius(6),
									s.Align(s.Center),
									s.Hover(s.Background(p.ControlHoverBg)),
								)).
								OnClick(func() { w.openEntry(entry.URL) }).
								Children(func() {
									ui.Icon(theme.Icon("video")).Style(s.Width(14), s.Height(14), s.TextColor(p.TextMuted))
									ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
										ui.Text(entry.Name).Style(s.FontSize(12.5), s.SingleLine(true))
										ui.Text(filepath.Dir(entry.URL)).
											Style(s.FontSize(10.5), s.TextColor(p.TextMuted), s.SingleLine(true))
									})
									if entry.Duration > 0 {
										ui.Text(model.FormatVideoTime(entry.Duration.Seconds(), false)).
											Style(s.FontSize(11), s.TextColor(p.TextMuted))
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
