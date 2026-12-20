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

func (c *Controller) renderPlaylistBody() {
	ui.Dynamic(func() {
		if c.playlistTab.Get() == beeui.SidebarChapters {
			c.renderChaptersList()
		} else {
			RenderPlaylistPanel(c.core, c.cfg, c.actions, c.snap, false)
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
	return playlistFilename(it)
}

func playlistFilename(it model.PlaylistItem) string {
	if it.Filename == "" {
		return "Untitled"
	}
	return filepath.Base(it.Filename)
}

func playlistMetadata(it model.PlaylistItem) string {
	details := make([]string, 0, 2)
	if it.Artist != "" {
		details = append(details, it.Artist)
	}
	if it.Duration > 0 {
		details = append(details, model.FormatVideoTime(it.Duration, false))
	}
	return strings.Join(details, " · ")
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

	metadataKey := config.KeyPlaylistShowMetadata
	if compact {
		metadataKey = config.KeyPlaylistShowMetadataInMusicMode
	}
	metadata := ui.NewSignal(true)
	if cfg != nil {
		signal, off := config.Signal[bool](cfg, metadataKey, ui.Current().Post)
		ui.OnCleanup(off)
		metadata = signal
	}
	display := func(it model.PlaylistItem) string {
		if metadata.Get() {
			return playlistDisplayTitle(it)
		}
		return playlistFilename(it)
	}
	m := theme.ResolveMetrics(compact)
	query := ui.NewSignal("")
	selectedIdx := ui.NewSignal(-1)

	tokens := func() sidebarVisualTokens {
		return cinemaSidebarTokens
	}

	filtered := ui.NewMemoFunc(func() []PlaylistEntry {
		items := snap.Get().Playlist
		if !metadata.Get() {
			items = append([]model.PlaylistItem(nil), items...)
			for i := range items {
				items[i].Title = ""
			}
		}
		return FilterPlaylistItems(items, query.Get())
	}, nil)

	ui.Column().
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).
		Children(func() {
			// Search filter bar
			ui.Box().Style(s.Padding(4, m.PadMD, m.PadSM, m.PadMD), s.NoShrink(true)).Children(func() {
				ui.SearchField(query).
					Placeholder("Filter playlist…").
					Label("Filter Playlist").
					Style(s.Width(s.Fill), sidebarSearchStyle())
			})

			// Playlist item list inside translucent card
			ui.Column().
				Style(s.Dynamic(func() s.Attr {
					tk := tokens()
					return s.Of(
						s.Grow(1),
						s.MinHeight(0),
						s.Margin(0, m.PadMD, m.PadSM, m.PadMD),
						s.Radius(10),
						s.Background(tk.cardBg),
						s.BorderWidth(1),
						s.BorderColor(tk.cardBorder),
						s.Overflow(s.Clip),
					)
				})).
				Children(func() {
					ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
						ui.Column().
							Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(m.PadLG)).
							Children(func() {
								ui.Text("Playlist is empty").Style(s.FontSize(12.5), s.Dynamic(func() s.Attr {
									return s.TextColor(tokens().textMuted)
								}))
							})
					}, func() {
						ui.List(filtered, func(e PlaylistEntry) string {
							return fmt.Sprintf("%d:%s", e.Index, e.Item.Filename)
						}, func(e PlaylistEntry, row ui.ListRow) {
							entry := e
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Padding(7, 10),
									s.Gap(8),
									s.Align(s.Center),
									s.BorderWidth(0, 0, 1, 0),
									s.BorderColor(cinemaSidebarTokens.hairline),
									ui.Animate(rowHoverTransition),
									s.Hover(s.Background(cinemaSidebarTokens.pillHoverBg)),
									s.When(entry.Item.IsCurrent || entry.Item.IsPlaying, s.Background(cinemaSidebarTokens.accent.Alpha(0.16))),
								).
								OnPointer(func(ev ui.PointerEvent) {
									if ev.Kind == ui.PointerPress && ev.Button == 0 {
										selectedIdx.Set(entry.Index)
										if ev.Clicks >= 2 && core != nil {
											_ = core.PlayPlaylistIndex(entry.Index)
										}
									}
								}).
								Children(func() {
									// Active blue bar indicator (matching IINA track selector style)
									activeItem := entry.Item.IsCurrent || entry.Item.IsPlaying
									barBg := s.Color{}
									barScaleY := float32(0.35)
									if activeItem {
										barBg = cinemaSidebarTokens.accent
										barScaleY = 1
									}
									ui.Box().Style(
										s.Width(3),
										s.Height(14),
										s.Radius(1.5),
										s.NoShrink(true),
										s.Background(barBg),
										s.ScaleY(barScaleY),
										ui.Animate(activeBarTransition),
									)

									// Active / playing index
									if entry.Item.IsCurrent || entry.Item.IsPlaying {
										ui.Icon(theme.Icon("play")).
											Style(s.Width(11), s.Height(11), s.Dynamic(func() s.Attr {
												return s.TextColor(tokens().accent)
											}))
									} else {
										ui.Text(fmt.Sprintf("%d", entry.Index+1)).
											Style(s.Width(14), s.FontSize(11), s.Dynamic(func() s.Attr {
												return s.TextColor(tokens().textMuted)
											}))
									}

									// Title + Duration
									ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
										ui.Text(func() string { return display(entry.Item) }).Style(s.Dynamic(func() s.Attr {
											tk := tokens()
											w := s.Regular
											if entry.Item.IsCurrent || entry.Item.IsPlaying {
												w = s.Semibold
											}
											return s.Of(s.FontSize(12.5), s.FontWeight(w), s.SingleLine(true), s.TextColor(tk.textPrimary))
										}))
										if details := playlistMetadata(entry.Item); details != "" {
											ui.Show(metadata.Get, func() {
												ui.Text(details).Style(s.FontSize(10.5), s.SingleLine(true), s.Dynamic(func() s.Attr {
													return s.TextColor(tokens().textSecondary)
												}))
											})
										}
									})

									// Quick row actions: move up, move down, remove
									ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
										rowIconStyle := s.Of(
											s.Padding(3, 5),
											s.Radius(4),
											s.TextColor(cinemaSidebarTokens.textSecondary),
											s.Cursor(s.CursorPointer),
											ui.Animate(controlPressTransition),
											s.Hover(s.Background(cinemaSidebarTokens.pillHoverBg), s.TextColor(cinemaSidebarTokens.textPrimary)),
											s.Pressed(s.Scale(0.92)),
										)
										ui.ButtonBase().
											Label(fmt.Sprintf("Move item %d up", entry.Index+1)).
											Tooltip("Move Up").
											Disabled(entry.Index <= 0).
											Style(rowIconStyle).
											OnClick(func() {
												if core != nil && entry.Index > 0 {
													_ = core.MovePlaylistItem(entry.Index, entry.Index-1)
												}
											}).
											Children(func() { ui.Text("↑").Style(s.FontSize(11)) })

										ui.ButtonBase().
											Label(fmt.Sprintf("Move item %d down", entry.Index+1)).
											Tooltip("Move Down").
											Style(rowIconStyle).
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
											Style(rowIconStyle).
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
							RowLabel(func(e PlaylistEntry) string { return display(e.Item) }).
							Label("Playlist Items").
							Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
					})
				})

			// Bottom toolbar
			ui.Column().
				Style(s.Dynamic(func() s.Attr {
					tk := tokens()
					return s.Of(
						s.Padding(m.PadSM, m.PadMD, 12, m.PadMD),
						s.Gap(6),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(tk.hairline),
					)
				})).
				Children(func() {
					actionBtn := func(label, aria string, onClick func()) {
						tk := cinemaSidebarTokens
						ui.ButtonBase().
							Label(aria).
							Style(
								s.Grow(1),
								s.Height(28),
								s.Padding(0, 10),
								s.Radius(7),
								s.Background(tk.segBg),
								s.BorderWidth(1),
								s.BorderColor(tk.cardBorder),
								s.TextColor(tk.textPrimary),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Hover(s.Background(tk.segHoverBg), s.BorderColor(tk.pillBorder)),
								s.Pressed(s.Scale(0.96)),
							).
							OnClick(onClick).
							Children(func() {
								ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium))
							})
					}

					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						actionBtn("+ File", "Add File", func() {
							if actions.OpenFileDialog != nil {
								actions.OpenFileDialog(false)
							}
						})
						actionBtn("+ URL", "Add URL", func() {
							if actions.OpenURLWindow != nil {
								actions.OpenURLWindow(false)
							}
						})
					})

					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.ButtonBase().
							Label("Loop Playlist").
							Tooltip("Toggle Loop Playlist").
							Style(
								s.Padding(5, 9),
								s.Radius(7),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Pressed(s.Scale(0.94)),
								s.Dynamic(func() s.Attr {
									tk := cinemaSidebarTokens
									if snap.Get().PlaylistLoop {
										return s.Of(s.Background(tk.accent), s.TextColor(tk.accentText))
									}
									return s.Of(s.Background(tk.segBg), s.TextColor(tk.textPrimary), s.Hover(s.Background(tk.segHoverBg)))
								}),
							).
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
							Style(
								s.Padding(5, 9),
								s.Radius(7),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Pressed(s.Scale(0.94)),
								s.Dynamic(func() s.Attr {
									tk := cinemaSidebarTokens
									if snap.Get().Shuffle {
										return s.Of(s.Background(tk.accent), s.TextColor(tk.accentText))
									}
									return s.Of(s.Background(tk.segBg), s.TextColor(tk.textPrimary), s.Hover(s.Background(tk.segHoverBg)))
								}),
							).
							OnClick(func() {
								if core != nil {
									_ = core.ToggleShuffle()
								}
							}).
							Children(func() {
								ui.Icon(theme.Icon("shuffle")).Style(s.Width(14), s.Height(14))
							})

						ui.Box().Style(s.Grow(1))

						ui.ButtonBase().
							Label("Save Playlist").
							Style(
								s.Height(26),
								s.Padding(0, 10),
								s.Radius(7),
								s.Background(cinemaSidebarTokens.segBg),
								s.TextColor(cinemaSidebarTokens.textPrimary),
								s.Align(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Hover(s.Background(cinemaSidebarTokens.segHoverBg)),
								s.Pressed(s.Scale(0.95)),
							).
							OnClick(func() {
								if actions.SavePlaylistDialog != nil {
									actions.SavePlaylistDialog(core)
								}
							}).
							Children(func() { ui.Text("Save").Style(s.FontSize(12)) })

						ui.ButtonBase().
							Label("Clear Playlist").
							Style(
								s.Height(26),
								s.Padding(0, 10),
								s.Radius(7),
								s.Background(cinemaSidebarTokens.segBg),
								s.TextColor(cinemaSidebarTokens.textPrimary),
								s.Align(s.Center),
								s.Cursor(s.CursorPointer),
								ui.Animate(controlPressTransition),
								s.Hover(s.Background(cinemaSidebarTokens.segHoverBg)),
								s.Pressed(s.Scale(0.95)),
							).
							OnClick(func() {
								if core != nil {
									_ = core.ClearPlaylist()
								}
							}).
							Children(func() { ui.Text("Clear").Style(s.FontSize(12)) })
					})
				})
		})
}

func (c *Controller) renderChaptersList() {
	chapters := ui.NewMemoFunc(func() []model.Chapter {
		return c.snap.Get().Chapters
	}, nil)

	tk := cinemaSidebarTokens
	m := theme.ResolveMetrics(false)
	ui.Column().
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Margin(4, m.PadMD, 14, m.PadMD),
			s.Radius(10),
			s.Background(tk.cardBg),
			s.BorderWidth(1),
			s.BorderColor(tk.cardBorder),
			s.Overflow(s.Clip),
		).
		Children(func() {
			ui.Show(func() bool { return len(chapters.Get()) == 0 }, func() {
				ui.Column().
					Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(16)).
					Children(func() {
						ui.Text("No chapters available").Style(s.FontSize(12.5), s.Dynamic(func() s.Attr {
							return s.TextColor(c.tokensTracked().textMuted)
						}))
					})
			}, func() {
				ui.List(chapters, func(ch model.Chapter) int { return ch.Index }, func(ch model.Chapter, _ ui.ListRow) {
					chapter := ch
					ui.Row().
						Style(
							s.Width(s.Fill),
							s.Padding(8, 10),
							s.Gap(8),
							s.Align(s.Center),
							s.BorderWidth(0, 0, 1, 0),
							s.BorderColor(tk.hairline),
							s.Cursor(s.CursorPointer),
							ui.Animate(rowHoverTransition),
							s.Hover(s.Background(tk.pillHoverBg)),
							s.Pressed(s.Scale(0.99)),
							s.Dynamic(func() s.Attr {
								if c.snap.Get().CurrentChapterIndex == chapter.Index {
									return s.Background(tk.accent.Alpha(0.16))
								}
								return s.Attr{}
							}),
						).
						OnClick(func() {
							if c.core != nil {
								_ = c.core.PlayChapter(chapter.Index)
							}
						}).
						Children(func() {
							ui.Box().Style(
								s.Width(3),
								s.Height(14),
								s.Radius(1.5),
								s.NoShrink(true),
								ui.Animate(activeBarTransition),
								s.Dynamic(func() s.Attr {
									if c.snap.Get().CurrentChapterIndex == chapter.Index {
										return s.Of(s.Background(tk.accent), s.ScaleY(1))
									}
									return s.Of(s.Background(s.Color{}), s.ScaleY(0.35))
								}),
							)
							title := strings.TrimSpace(chapter.Title)
							if title == "" {
								title = fmt.Sprintf("Chapter %d", chapter.Index+1)
							}
							ui.Text(title).Style(s.Grow(1), s.FontSize(12.5), s.SingleLine(true), s.Dynamic(func() s.Attr {
								return s.TextColor(c.tokensTracked().textPrimary)
							}))
							ui.Text(model.FormatVideoTime(chapter.Time, false)).
								Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
									return s.TextColor(c.tokensTracked().textSecondary)
								}))
						})
				}).
					OnActivate(func(ch model.Chapter) {
						if c.core != nil {
							_ = c.core.PlayChapter(ch.Index)
						}
					}).
					RowLabel(func(ch model.Chapter) string { return ch.Title }).
					Label("Chapters").
					Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			})
		})
}
