package sidebar

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func (c *Controller) renderPlaylistGroup() {
	initTab := 0
	if c.playlistTab.Peek() == beeui.SidebarChapters {
		initTab = 1
	}
	tabIdx := ui.NewSignal(initTab)
	ui.Watch(c.playlistTab.Get, func(t, _ beeui.SidebarTab) {
		if t == beeui.SidebarChapters {
			tabIdx.Set(1)
		} else {
			tabIdx.Set(0)
		}
	})

	ui.Box().
		Style(s.Dynamic(func() s.Attr {
			m := c.metricsTracked()
			return s.Padding(m.PadSM, m.PadMD)
		})).
		Children(func() {
			ui.Segmented(tabIdx, "Playlist", "Chapters").
				FillEqually().
				Label("Playlist or Chapters").
				OnChange(func() {
					if tabIdx.Peek() == 1 {
						c.playlistTab.Set(beeui.SidebarChapters)
					} else {
						c.playlistTab.Set(beeui.SidebarPlaylist)
					}
				})
		})

	ui.Dynamic(func() {
		if c.playlistTab.Get() == beeui.SidebarChapters {
			c.renderChaptersList()
		} else {
			RenderPlaylistPanel(c.core, c.cfg, c.actions, c.snap, c.compactUI.Get())
		}
	})
}

// PlaylistEntry wraps a model.PlaylistItem with its original playlist index.
type PlaylistEntry struct {
	Index int
	Item  model.PlaylistItem
}

// FilterPlaylistItems returns entries matching query across title and filename.
func FilterPlaylistItems(items []model.PlaylistItem, query string) []PlaylistEntry {
	q := strings.TrimSpace(strings.ToLower(query))
	out := make([]PlaylistEntry, 0, len(items))
	for i, it := range items {
		name := playlistDisplayTitle(it)
		if q == "" || strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(it.Filename), q) {
			out = append(out, PlaylistEntry{Index: i, Item: it})
		}
	}
	return out
}

func playlistDisplayTitle(it model.PlaylistItem) string {
	if strings.TrimSpace(it.Title) != "" {
		return it.Title
	}
	if it.Filename == "" {
		return "Untitled"
	}
	return filepath.Base(it.Filename)
}

// RenderPlaylistPanel renders the complete reusable IINA playlist panel.
// Both SidebarController and MiniPlayerWindow embed this component directly.
func RenderPlaylistPanel(
	core *player.Core,
	cfg *config.Store,
	actions beeui.AppActions,
	snap *ui.Signal[player.Snapshot],
	compact bool,
) {
	if snap == nil {
		snap = ui.NewSignalFunc(player.Snapshot{}, nil)
		if core != nil && core.Info != nil {
			snap.Set(core.Info.Snapshot())
		}
	}

	m := theme.ResolveMetrics(compact)
	query := ui.NewSignal("")
	selectedIdx := ui.NewSignal(-1)

	filtered := ui.NewMemoFunc(func() []PlaylistEntry {
		return FilterPlaylistItems(snap.Get().Playlist, query.Get())
	}, nil)

	ui.Column().
		Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			// Search filter bar
			ui.Box().Style(s.Padding(0, m.PadMD, m.PadSM, m.PadMD)).Children(func() {
				ui.SearchField(query).
					Placeholder("Filter playlist…").
					Label("Filter Playlist").
					Style(s.Width(s.Fill))
			})

			// Playlist item list
			ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				ui.Column().
					Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(m.PadLG)).
					Children(func() {
						ui.Text("Playlist is empty").Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
					})
			}, func() {
				ui.List(filtered, func(e PlaylistEntry) string {
					return fmt.Sprintf("%d:%s", e.Index, e.Item.Filename)
				}, func(e PlaylistEntry, row ui.ListRow) {
					entry := e
					ui.Row().
						Style(s.Of(
							s.Width(s.Fill),
							s.Padding(6, m.PadMD),
							s.Gap(8),
							s.Align(s.Center),
							s.When(entry.Item.IsCurrent || entry.Item.IsPlaying,
								s.Background(s.Palette.Accent.Alpha(0.16)),
							),
						)).
						OnPointer(func(ev ui.PointerEvent) {
							if ev.Kind == ui.PointerPress && ev.Button == 0 {
								selectedIdx.Set(entry.Index)
								if ev.Clicks >= 2 && core != nil {
									_ = core.PlayPlaylistIndex(entry.Index)
								}
							}
						}).
						Children(func() {
							// Active / playing indicator
							if entry.Item.IsCurrent || entry.Item.IsPlaying {
								ui.Icon(theme.Icon("play")).
									Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Accent))
							} else {
								ui.Text(fmt.Sprintf("%d", entry.Index+1)).
									Style(s.Width(16), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
							}

							// Title + Duration
							ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
								titleStyle := s.Of(s.FontSize(12.5), s.SingleLine(true))
								if entry.Item.IsCurrent || entry.Item.IsPlaying {
									titleStyle = s.Of(titleStyle, s.FontWeight(s.Semibold))
								}
								ui.Text(playlistDisplayTitle(entry.Item)).Style(titleStyle)
								if entry.Item.Duration > 0 {
									ui.Text(model.FormatVideoTime(entry.Item.Duration, false)).
										Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
								}
							})

							// Quick row actions: move up, move down, remove
							ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
								ui.ButtonBase().
									Label(fmt.Sprintf("Move item %d up", entry.Index+1)).
									Tooltip("Move Up").
									Disabled(entry.Index <= 0).
									Style(s.Padding(3, 5), s.Radius(4), s.Hover(s.Background(s.Palette.SurfaceHover))).
									OnClick(func() {
										if core != nil && entry.Index > 0 {
											_ = core.MovePlaylistItem(entry.Index, entry.Index-1)
										}
									}).
									Children(func() { ui.Text("↑").Style(s.FontSize(11)) })

								ui.ButtonBase().
									Label(fmt.Sprintf("Move item %d down", entry.Index+1)).
									Tooltip("Move Down").
									Style(s.Padding(3, 5), s.Radius(4), s.Hover(s.Background(s.Palette.SurfaceHover))).
									OnClick(func() {
										if core != nil {
											total := len(snap.Peek().Playlist)
											if entry.Index+1 < total {
												_ = core.MovePlaylistItem(entry.Index, entry.Index+2)
											}
										}
									}).
									Children(func() { ui.Text("↓").Style(s.FontSize(11)) })

								ui.ButtonBase().
									Label(fmt.Sprintf("Remove item %d", entry.Index+1)).
									Tooltip("Remove").
									Style(s.Padding(3, 5), s.Radius(4), s.Hover(s.Background(s.Palette.SurfaceHover))).
									OnClick(func() {
										if core != nil {
											_ = core.RemovePlaylistItem(entry.Index)
										}
									}).
									Children(func() {
										ui.Icon(theme.Icon("trash")).Style(s.Width(12), s.Height(12))
									})
							})
						})
				}).
					OnActivate(func(e PlaylistEntry) {
						if core != nil {
							_ = core.PlayPlaylistIndex(e.Index)
						}
					}).
					RowLabel(func(e PlaylistEntry) string { return playlistDisplayTitle(e.Item) }).
					Label("Playlist Items").
					Style(s.Grow(1), s.Width(s.Fill))
			})

			// Bottom toolbar
			ui.Column().
				Style(s.Padding(m.PadSM, m.PadMD), s.Gap(6), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border)).
				Children(func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Button("+ File").
							Label("Add File").
							Style(s.Grow(1)).
							OnClick(func() {
								if actions.OpenFileDialog != nil {
									actions.OpenFileDialog(false)
								}
							})
						ui.Button("+ URL").
							Label("Add URL").
							Style(s.Grow(1)).
							OnClick(func() {
								if actions.OpenURLWindow != nil {
									actions.OpenURLWindow(false)
								}
							})
					})

					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.ButtonBase().
							Label("Loop Playlist").
							Tooltip("Toggle Loop Playlist").
							Style(s.Dynamic(func() s.Attr {
								active := snap.Get().PlaylistLoop
								bg := s.Palette.Surface
								fg := s.Palette.Text
								if active {
									bg = s.Palette.Accent
									fg = s.Palette.AccentText
								}
								return s.Of(s.Padding(5, 8), s.Radius(6), s.Background(bg), s.TextColor(fg))
							})).
							OnClick(func() {
								if core != nil {
									_ = core.TogglePlaylistLoop()
								}
							}).
							Children(func() {
								ui.Icon(theme.Icon("loop")).Style(s.Width(14), s.Height(14))
							})

						ui.ButtonBase().
							Label("Shuffle Playlist").
							Tooltip("Toggle Shuffle").
							Style(s.Dynamic(func() s.Attr {
								active := snap.Get().Shuffle
								bg := s.Palette.Surface
								fg := s.Palette.Text
								if active {
									bg = s.Palette.Accent
									fg = s.Palette.AccentText
								}
								return s.Of(s.Padding(5, 8), s.Radius(6), s.Background(bg), s.TextColor(fg))
							})).
							OnClick(func() {
								if core != nil {
									_ = core.ToggleShuffle()
								}
							}).
							Children(func() {
								ui.Icon(theme.Icon("shuffle")).Style(s.Width(14), s.Height(14))
							})

						ui.Box().Style(s.Grow(1))

						ui.Button("Save").
							Label("Save Playlist").
							OnClick(func() {
								if actions.SavePlaylistDialog != nil {
									actions.SavePlaylistDialog(core)
								}
							})
						ui.Button("Clear").
							Label("Clear Playlist").
							OnClick(func() {
								if core != nil {
									_ = core.ClearPlaylist()
								}
							})
					})
				})
		})
}

func (c *Controller) renderChaptersList() {
	chapters := ui.NewMemoFunc(func() []model.Chapter {
		return c.snap.Get().Chapters
	}, nil)

	ui.Show(func() bool { return len(chapters.Get()) == 0 }, func() {
		ui.Column().
			Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(16)).
			Children(func() {
				ui.Text("No chapters available").Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
			})
	}, func() {
		ui.List(chapters, func(ch model.Chapter) int { return ch.Index }, func(ch model.Chapter, _ ui.ListRow) {
			chapter := ch
			ui.Row().
				Style(s.Dynamic(func() s.Attr {
					m := c.metricsTracked()
					active := c.snap.Get().CurrentChapterIndex == chapter.Index
					base := s.Of(
						s.Width(s.Fill),
						s.Padding(8, m.PadMD),
						s.Gap(8),
						s.Align(s.Center),
						s.Hover(s.Background(s.Palette.SurfaceHover)),
					)
					if active {
						return s.Of(base, s.Background(s.Palette.Accent.Alpha(0.18)))
					}
					return base
				})).
				OnClick(func() {
					if c.core != nil {
						_ = c.core.PlayChapter(chapter.Index)
					}
				}).
				Children(func() {
					title := strings.TrimSpace(chapter.Title)
					if title == "" {
						title = fmt.Sprintf("Chapter %d", chapter.Index+1)
					}
					ui.Text(title).Style(s.Grow(1), s.FontSize(12.5), s.SingleLine(true))
					ui.Text(model.FormatVideoTime(chapter.Time, false)).
						Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
		}).
			OnActivate(func(ch model.Chapter) {
				if c.core != nil {
					_ = c.core.PlayChapter(ch.Index)
				}
			}).
			RowLabel(func(ch model.Chapter) string { return ch.Title }).
			Label("Chapters").
			Style(s.Grow(1), s.Width(s.Fill))
	})
}
