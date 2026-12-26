package welcome

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func formatSpeed(bps int64) string {
	if bps <= 0 {
		return ""
	}
	return formatBytes(bps) + "/s"
}

func formatETA(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins := secs / 60
	if mins < 60 {
		return fmt.Sprintf("%dm %02ds", mins, secs%60)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

func downloadTaskDisplayBytes(task DownloadTaskView) int64 {
	if task.TotalBytes > 0 {
		return task.TotalBytes
	}
	return task.DoneBytes
}

func (w *WelcomeWindow) loadDownloadThumbSignal(viewCtx context.Context, task DownloadTaskView, allowLocalFrame bool) *ui.Signal[*ui.Bitmap] {
	artKey := task.BackdropKey
	if artKey == "" {
		artKey = task.PosterKey
	}

	var initialBmp *ui.Bitmap
	var resolved bool
	if artKey != "" {
		initialBmp, resolved = w.peekPoster("art:" + artKey)
	} else if allowLocalFrame && task.LocalPath != "" {
		initialBmp, resolved = w.peekPoster("hist:" + task.LocalPath)
	}

	bmpSig := ui.NewSignal(initialBmp)
	if !resolved {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		if artKey != "" && w.deps.ArtworkLoader != nil {
			w.requestArtwork(viewCtx, artKey, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && bmp != nil {
						bmpSig.Set(bmp)
					}
				})
			})
		} else if allowLocalFrame && task.LocalPath != "" {
			he := model.HistoryEntry{
				URL:       task.LocalPath,
				Name:      task.Title,
				IsNetwork: false,
			}
			if w.canLoadHistoryPoster(he) {
				w.requestHistoryPoster(viewCtx, he, func(bmp *ui.Bitmap) {
					w.poster.post(func() {
						if !disposed && bmp != nil {
							bmpSig.Set(bmp)
						}
					})
				})
			}
		}
	}
	return bmpSig
}

func (w *WelcomeWindow) renderDownloadsView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavDownloads)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Downloads View").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(16),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			var tasks []DownloadTaskView
			if w.deps.Downloads != nil {
				tasks = w.deps.Downloads.ListTasks()
			}
			if len(tasks) == 0 {
				studio.StudioCard("Downloads Empty Card", colors, s.Of(s.Padding(48, 24), s.Align(s.Center), s.Gap(10)), func() {
					ui.Box().
						Role(ui.RoleNone).
						Style(
							s.Width(48),
							s.Height(48),
							s.Radius(12),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Dynamic(func() s.Attr { return s.Background(colors().TileSurface) }),
						).Children(func() {
						welcomeLineIcon("download", 22, 1.55, studio.SubtleIconColor)
					})
					ui.Text(i18n.T("welcome.downloads.emptyTitle")).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(i18n.T("welcome.downloads.emptyHint")).Style(
						s.FontSize(12.5),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
					ui.ButtonBase().
						Label(i18n.T("welcome.downloads.browseLibrary")).
						OnClick(func() { w.SelectNav(NavAllMedia) }).
						Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.downloads.browseLibrary")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
						})
				})
				return
			}

			var active, completed, failed []DownloadTaskView
			var totalOfflineBytes int64
			var firstLocalPath string
			for _, t := range tasks {
				switch t.State {
				case DownloadCompleted:
					completed = append(completed, t)
					totalOfflineBytes += downloadTaskDisplayBytes(t)
					if firstLocalPath == "" && t.LocalPath != "" {
						firstLocalPath = t.LocalPath
					}
				case DownloadFailed, DownloadCancelled:
					failed = append(failed, t)
				default:
					active = append(active, t)
				}
			}

			// 1. Unified Top Toolbar Row: Segmented Filter Tabs (left) + Storage Summary Pill (right)
			ui.Row().
				Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Gap(10),
					s.Wrap(true),
				).Children(func() {
				ui.Row().
					Role(ui.RoleNone).
					Label("Downloads Filter Tabs").
					Style(
						s.Padding(3),
						s.Gap(2),
						s.Radius(10),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.Background(sc.MutedBg),
								s.BorderColor(sc.CardBorder),
							)
						}),
					).Children(func() {
					filterTab := func(f DownloadsFilter, label string, count int) {
						ui.ButtonBase().
							Label(label).
							OnClick(func() { w.downloadsFilter.Set(f) }).
							Style(
								s.Height(26),
								s.Padding(0, 10),
								s.Radius(7),
								s.BorderWidth(1),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Gap(5),
								s.Cursor(s.CursorPointer),
								ui.Animate(studio.NavTransition),
								s.Dynamic(func() s.Attr {
									sc := colors()
									if w.downloadsFilter.Get() == f {
										return s.Of(
											s.Background(sc.CardBg),
											s.BorderColor(sc.CardBorder),
											s.TextColor(sc.TextPrimary),
											s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.Shadow}),
										)
									}
									return s.Of(
										s.Background(s.Transparent),
										s.BorderColor(s.Transparent),
										s.TextColor(sc.TextSecondary),
										s.Hover(s.TextColor(sc.TextPrimary)),
									)
								}),
							).Children(func() {
							ui.Text(label).
								Role(ui.RoleNone).
								Style(
									s.FontSize(12),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										if w.downloadsFilter.Get() == f {
											return s.FontWeight(s.Semibold)
										}
										return s.FontWeight(s.Medium)
									}),
								)
							if count > 0 {
								ui.Text(fmt.Sprintf("%d", count)).
									Role(ui.RoleNone).
									Style(
										s.FontSize(10.5),
										s.FontWeight(s.Medium),
										s.FontFeatures("tnum"),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
									)
							}
						})
					}
					filterTab(DownloadsFilterAll, i18n.T("welcome.downloads.filterAll"), len(tasks))
					filterTab(DownloadsFilterOffline, i18n.T("welcome.downloads.filterOffline"), len(completed))
					filterTab(DownloadsFilterActive, i18n.T("welcome.downloads.filterActive"), len(active)+len(failed))
				})

				ui.Box().Style(s.Grow(1))

				storageText := i18n.Tf("welcome.downloads.storageUsed", map[string]any{
					"count": len(completed),
					"size":  formatBytes(totalOfflineBytes),
				})
				storageContent := func() {
					welcomeLineIcon("hard-drive", 12.5, 1.7, studio.SubtleIconColor)
					ui.Text(storageText).
						Role(ui.RoleNone).
						Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
				}
				if firstLocalPath != "" {
					revealPath := firstLocalPath
					ui.ButtonBase().
						Label("Downloads Storage Summary").
						Tooltip(i18n.T("welcome.downloads.reveal")).
						OnClick(func() { w.triggerReveal(revealPath) }).
						Style(
							s.Height(28),
							s.Padding(0, 10),
							s.Radius(8),
							s.BorderWidth(1),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(6),
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								sc := colors()
								return s.Of(
									s.Background(sc.TileSurface),
									s.BorderColor(sc.CardBorder),
									s.Hover(s.Background(sc.HoverBg), s.BorderColor(sc.WellHoverBorder)),
								)
							}),
						).Children(storageContent)
				} else {
					ui.Row().
						Label("Downloads Storage Summary").
						Style(
							s.Height(28),
							s.Padding(0, 10),
							s.Radius(8),
							s.BorderWidth(1),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(6),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								sc := colors()
								return s.Of(
									s.Background(sc.TileSurface),
									s.BorderColor(sc.CardBorder),
								)
							}),
						).Children(storageContent)
				}
			})

			// Crisp 1 DIP hairline divider separating toolbar from transfer/offline content
			ui.Box().
				Role(ui.RoleNone).
				Label("Downloads Toolbar Divider").
				Style(
					s.Width(s.Fill),
					s.Height(1),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
				)

			// 2. Filtered Content Area
			ui.Dynamic(func() {
				filter := w.downloadsFilter.Get()
				showActive := (filter == DownloadsFilterAll || filter == DownloadsFilterActive) && len(active) > 0
				showCompleted := (filter == DownloadsFilterAll || filter == DownloadsFilterOffline) && len(completed) > 0
				showFailed := (filter == DownloadsFilterAll || filter == DownloadsFilterActive) && len(failed) > 0

				if !showActive && !showCompleted && !showFailed {
					studio.StudioCard("Downloads Filtered Empty Card", colors, s.Of(s.Padding(44, 24), s.Align(s.Center), s.Gap(10)), func() {
						ui.Box().
							Role(ui.RoleNone).
							Style(
								s.Width(48),
								s.Height(48),
								s.Radius(12),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Dynamic(func() s.Attr { return s.Background(colors().TileSurface) }),
							).Children(func() {
							welcomeLineIcon("sliders", 22, 1.55, studio.SubtleIconColor)
						})
						ui.Text(i18n.T("welcome.downloads.filteredEmptyTitle")).Style(
							s.FontSize(14.5),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
						ui.Text(i18n.T("welcome.downloads.filteredEmptyHint")).Style(
							s.FontSize(12.5),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
						ui.ButtonBase().
							Label(i18n.T("welcome.downloads.showAll")).
							OnClick(func() { w.downloadsFilter.Set(DownloadsFilterAll) }).
							Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								ui.Text(i18n.T("welcome.downloads.showAll")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
							})
					})
					return
				}

				ui.Column().Style(s.Width(s.Fill), s.Gap(22)).Children(func() {
					// Active / Paused / Queued Transfers Card
					if showActive {
						ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							w.sectionHeader(i18n.T("welcome.downloads.sectionActive"), len(active), "", nil, colors)
							studio.StudioCard("Downloads Active Card", colors, s.Attr{}, func() {
								for i, task := range active {
									if i > 0 {
										w.cardDivider(colors)
									}
									w.renderActiveDownloadRow(viewCtx, task, colors)
								}
							})
						})
					}

					// Completed Offline Media Visual 16:9 Card Grid
					if showCompleted {
						ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							w.sectionHeader(i18n.T("welcome.downloads.sectionCompleted"), len(completed), "", nil, colors)
							ui.Box().
								Label("Downloads Completed Grid").
								Style(
									s.Width(s.Fill),
									s.Columns(s.RepeatAutoFill(s.Fr(1).Min(236))),
									s.GapX(16),
									s.GapY(20),
									s.Align(s.Start),
								).Children(func() {
								for _, task := range completed {
									w.downloadCompletedCard(viewCtx, task, colors)
								}
							})
						})
					}

					// Failed & Cancelled Tasks Card
					if showFailed {
						failedTasks := append([]DownloadTaskView(nil), failed...)
						ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							w.sectionHeader(
								i18n.T("welcome.downloads.sectionFailed"),
								len(failedTasks),
								i18n.T("welcome.downloads.clearFailed"),
								func() {
									if w.deps.Downloads == nil {
										return
									}
									for _, ft := range failedTasks {
										_ = w.deps.Downloads.Delete(ft.ID)
									}
									w.Refresh()
								},
								colors,
							)
							studio.StudioCard("Downloads Failed Card", colors, s.Attr{}, func() {
								for i, task := range failedTasks {
									if i > 0 {
										w.cardDivider(colors)
									}
									w.renderFailedDownloadRow(task, colors)
								}
							})
						})
					}
				})
			})
		})
	})
}

func (w *WelcomeWindow) renderActiveDownloadRow(viewCtx context.Context, task DownloadTaskView, colors func() studio.Colors) {
	ratio := task.ProgressRatio()
	pct := ratio * 100
	bmpSig := w.loadDownloadThumbSignal(viewCtx, task, false)

	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(12, studio.CardPadX),
		s.Align(s.Center),
		s.Gap(14),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(colors().HoverBg))
		}),
	).Children(func() {
		// Left: 88x50 rounded-7 16:9 Artwork Thumbnail
		ui.Box().
			Role(ui.RoleNone).
			Label("Download Thumb "+task.Title).
			Style(
				s.Position(s.Relative),
				s.Width(88),
				s.Height(50),
				s.Radius(7),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.TileSurface), s.BorderColor(sc.CardBorder))
				}),
			).Children(func() {
			ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
					Fit(ui.Cover).
					Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
			}, func() {
				welcomeLineIcon("film", 18, 1.5, studio.SubtleIconColor)
			})
		})

		// Middle: Title + Status Badge + Progress Bar + Speed/ETA Meta
		ui.Column().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Align(s.Stretch),
			s.Gap(5),
		).Children(func() {
			// Row 1: Title + State Badge + Source Pill
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
				ui.Text(task.Title).
					Role(ui.RoleNone).
					Label("Download Title " + task.Title).
					Style(
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				switch task.State {
				case DownloadActive:
					ui.Badge(i18n.T("welcome.downloads.sectionActive")).
						Style(studio.BadgeStyle(colors, "brand"), s.Height(18), s.Padding(0, 6), s.FontSize(10), s.NoShrink(true))
				case DownloadPaused:
					ui.Badge(i18n.T("welcome.downloads.statePaused")).
						Style(studio.BadgeStyle(colors, ""), s.Height(18), s.Padding(0, 6), s.FontSize(10), s.NoShrink(true))
				case DownloadQueued:
					ui.Badge(i18n.T("welcome.downloads.stateQueued")).
						Style(studio.BadgeStyle(colors, ""), s.Height(18), s.Padding(0, 6), s.FontSize(10), s.NoShrink(true))
				}
				if task.SourceName != "" {
					ui.Badge(task.SourceName).
						Style(studio.BadgeStyle(colors, ""), s.Height(18), s.Padding(0, 6), s.FontSize(10), s.NoShrink(true))
				}
			})

			// Row 2: Sleek 4px rounded progress bar
			ui.Box().Style(
				s.Width(s.Fill),
				s.Height(4),
				s.Radius(2),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
			).Children(func() {
				ui.Box().Style(
					s.Width(s.Percent(max(pct, 1))),
					s.Height(4),
					s.Radius(2),
					s.Dynamic(func() s.Attr {
						if task.State == DownloadPaused {
							return s.Background(colors().TextMuted)
						}
						return s.Background(studio.AccentBlue)
					}),
				)
			})

			// Row 3: Tabular status meta line
			var metaParts []string
			if sub := strings.TrimSpace(task.Subtitle); sub != "" {
				metaParts = append(metaParts, sub)
			}
			switch task.State {
			case DownloadActive:
				if task.TotalBytes > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%.0f%%", pct), fmt.Sprintf("%s / %s", formatBytes(task.DoneBytes), formatBytes(task.TotalBytes)))
				} else {
					metaParts = append(metaParts, fmt.Sprintf("%.0f%%", pct))
				}
				if sp := formatSpeed(task.SpeedBytesPerSec); sp != "" {
					metaParts = append(metaParts, sp)
				}
				if eta := formatETA(task.ETA); eta != "" {
					metaParts = append(metaParts, i18n.Tf("welcome.downloads.eta", map[string]any{"eta": eta}))
				}
			case DownloadPaused:
				metaParts = append(metaParts, i18n.T("welcome.downloads.statePaused"), fmt.Sprintf("%.0f%%", pct))
				if task.TotalBytes > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%s / %s", formatBytes(task.DoneBytes), formatBytes(task.TotalBytes)))
				}
			case DownloadQueued:
				metaParts = append(metaParts, i18n.T("welcome.downloads.stateQueued"))
				if task.TotalBytes > 0 {
					metaParts = append(metaParts, formatBytes(task.TotalBytes))
				}
			}

			ui.Text(strings.Join(metaParts, " · ")).Style(
				s.Width(s.Fill),
				s.FontSize(11.5),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
		})

		// Right: Compact Pause/Resume + Cancel/Delete controls
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			switch task.State {
			case DownloadActive, DownloadQueued:
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.pause")+" "+task.Title).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Pause(task.ID)
							w.Refresh()
						}
					}).
					Style(studio.SecondaryBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.downloads.pause")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
					})
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.cancel")+" "+task.Title).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Cancel(task.ID)
							w.Refresh()
						}
					}).
					Style(studio.DangerBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.downloads.cancel")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
					})
			case DownloadPaused:
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.resume")+" "+task.Title).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Resume(task.ID)
							w.Refresh()
						}
					}).
					Style(studio.SecondaryBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.downloads.resume")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
					})
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.delete")+" "+task.Title).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Delete(task.ID)
							w.Refresh()
						}
					}).
					Style(studio.DangerBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.downloads.delete")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
					})
			}
		})
	})
}

func (w *WelcomeWindow) downloadCompletedCard(viewCtx context.Context, task DownloadTaskView, colors func() studio.Colors) {
	hovered := ui.NewSignal(false)
	bmpSig := w.loadDownloadThumbSignal(viewCtx, task, true)
	sizeBytes := downloadTaskDisplayBytes(task)

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
		).Children(func() {
		ui.ButtonBase().
			Label(i18n.T("welcome.downloads.play") + " " + task.Title).
			OnClick(func() {
				if task.LocalPath != "" {
					w.playFiles([]string{task.LocalPath})
				} else if task.PlayURL != "" {
					w.playURL(task.PlayURL)
				}
			}).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.MinWidth(0),
				s.Gap(7),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			// 16:9 Artwork Thumbnail Surface
			ui.Box().
				Role(ui.RoleNone).
				Label("Download Thumb "+task.Title).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(10),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if hovered.Get() {
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
							)
						}
						return s.Of(
							s.Background(sc.TileSurface),
							s.BorderColor(sc.CardBorder),
						)
					}),
				).Children(func() {
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
						Fit(ui.Cover).
						Label("Download Image "+task.Title).
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
				}, func() {
					welcomeLineIcon("film", 24, 1.5, studio.SubtleIconColor)
				})

				// Top-left emerald Offline pill
				renderOfflineMicroBadge(
					"Download Offline Badge "+task.Title,
					i18n.T("welcome.badge.offline"),
					s.Position(s.Absolute),
					s.Top(7),
					s.Left(7),
					s.ZIndex(2),
				)

				// Bottom-right dark frosted file size pill
				if sizeBytes > 0 {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(7),
							s.Bottom(7),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(5),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
						).Children(func() {
						ui.Text(formatBytes(sizeBytes)).Style(
							s.FontSize(10),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
					})
				}

				// Center hover Play circle overlay (matching continueWideCard)
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Insets(0),
						s.ZIndex(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					ui.Box().
						PassThrough(true).
						Style(
							s.Width(38),
							s.Height(38),
							s.Radius(19),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.RGBA(0, 0, 0, 0.68)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.25)),
							ui.Animate(studio.RowTransition),
							s.Dynamic(func() s.Attr {
								if hovered.Get() {
									return s.Opacity(1)
								}
								return s.Opacity(0)
							}),
						).Children(func() {
						welcomeLineIcon("play", 16, 1.8, whiteIconColor)
					})
				})
			})

			// Flush-left Title + Metadata below thumbnail
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(task.Title).
					Role(ui.RoleNone).
					Label("Download Title " + task.Title).
					Style(
						s.Width(s.Fill),
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.LineHeight(1.32),
						s.MaxLines(2),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				var metaParts []string
				if sub := strings.TrimSpace(task.Subtitle); sub != "" {
					metaParts = append(metaParts, sub)
				}
				if src := strings.TrimSpace(task.SourceName); src != "" {
					metaParts = append(metaParts, src)
				}
				metaText := strings.Join(metaParts, " · ")
				if metaText == "" {
					metaText = i18n.T("welcome.downloads.stateCompleted")
				}
				ui.Text(metaText).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			})
		})

		// Top-right Hover Quick Action Overlay (Detail / Reveal / Delete)
		quickActionStyle := s.Of(
			s.Width(24),
			s.Height(24),
			s.Radius(12),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(s.RGBA(0, 0, 0, 0.68)),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.RGBA(0, 0, 0, 0.86))),
		)
		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Top(7),
				s.Right(7),
				s.ZIndex(3),
				s.Gap(5),
				ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					if hovered.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			).Children(func() {
			if task.MediaID != "" {
				mediaID := task.MediaID
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.viewDetail")+" "+task.Title).
					Tooltip(i18n.T("welcome.downloads.viewDetail")).
					OnClick(func() { w.OpenDetail(mediaID) }).
					Style(quickActionStyle).
					Children(func() {
						welcomeLineIcon("info", 12.5, 1.9, whiteIconColor)
					})
			}
			if task.LocalPath != "" {
				localPath := task.LocalPath
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.reveal")+" "+task.Title).
					Tooltip(i18n.T("welcome.downloads.reveal")).
					OnClick(func() { w.triggerReveal(localPath) }).
					Style(quickActionStyle).
					Children(func() {
						welcomeLineIcon("folder", 12, 1.9, whiteIconColor)
					})
			}
			taskID := task.ID
			ui.ButtonBase().
				Label(i18n.T("welcome.downloads.delete")+" "+task.Title).
				Tooltip(i18n.T("welcome.downloads.delete")).
				OnClick(func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Delete(taskID)
						w.Refresh()
					}
				}).
				Style(quickActionStyle).
				Children(func() {
					welcomeLineIcon("trash", 12, 1.9, whiteIconColor)
				})
		})
	})
}

func (w *WelcomeWindow) renderFailedDownloadRow(task DownloadTaskView, colors func() studio.Colors) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(12, studio.CardPadX),
		s.Align(s.Center),
		s.Gap(12),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(colors().HoverBg))
		}),
	).Children(func() {
		// Left: 32x32 soft danger-tinted rounded-8 icon box
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(32),
				s.Height(32),
				s.Radius(8),
				s.BorderWidth(1),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Danger.Alpha(0.10)),
						s.BorderColor(sc.Danger.Alpha(0.22)),
					)
				}),
			).Children(func() {
			welcomeLineIcon("x", 14, 2.0, detailDangerIconColor)
		})

		// Middle: Title + Source pill + Crisp red error caption
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6)).Children(func() {
				ui.Text(task.Title).
					Role(ui.RoleNone).
					Label("Download Title " + task.Title).
					Style(
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				if task.SourceName != "" {
					ui.Badge(task.SourceName).
						Style(studio.BadgeStyle(colors, ""), s.Height(18), s.Padding(0, 6), s.FontSize(10), s.NoShrink(true))
				}
			})

			caption := i18n.T("welcome.downloads.stateCancelled")
			if task.State == DownloadFailed {
				caption = i18n.T("welcome.downloads.stateFailed")
				if errMsg := strings.TrimSpace(task.Error); errMsg != "" {
					caption += " · " + errMsg
				}
			}
			ui.Text(caption).Style(
				s.Width(s.Fill),
				s.FontSize(11.5),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr {
					if task.State == DownloadFailed {
						return s.TextColor(colors().Danger)
					}
					return s.TextColor(colors().TextSecondary)
				}),
			)
		})

		// Right: Compact Retry (for failed) + Delete
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			if task.State == DownloadFailed {
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.retry")+" "+task.Title).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Resume(task.ID)
							w.Refresh()
						}
					}).
					Style(studio.SecondaryBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.downloads.retry")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
					})
			}
			ui.ButtonBase().
				Label(i18n.T("welcome.downloads.delete")+" "+task.Title).
				OnClick(func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Delete(task.ID)
						w.Refresh()
					}
				}).
				Style(studio.DangerBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
				Children(func() {
					ui.Text(i18n.T("welcome.downloads.delete")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
				})
		})
	})
}
