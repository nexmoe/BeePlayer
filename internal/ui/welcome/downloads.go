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
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const downloadsSectionGap float32 = 28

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

func downloadQuietDangerIconBtnStyle(colors func() studio.Colors) s.Attr {
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Width(30),
		s.Padding(0),
		s.Radius(15),
		s.BorderWidth(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(aboutSoftPillBg(sc)),
				s.Hover(s.Background(sc.Danger.Alpha(0.14))),
			)
		}),
	)
}

func renderDownloadSourceTag(sourceName string, colors func() studio.Colors) {
	if strings.TrimSpace(sourceName) == "" {
		return
	}
	ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Height(18),
			s.Padding(0, 7),
			s.Radius(6),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.Background(aboutSoftPillBg(colors())) }),
		).Children(func() {
		ui.Text(sourceName).Role(ui.RoleNone).Style(
			s.FontSize(10.5),
			s.FontWeight(s.Medium),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
		)
	})
}

func renderDownloadStatePill(state DownloadState, colors func() studio.Colors) {
	switch state {
	case DownloadActive:
		ui.Row().
			Role(ui.RoleNone).
			Style(
				s.Height(18),
				s.Padding(0, 7),
				s.Radius(9),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.Brand.Alpha(0.14)),
						s.TextColor(sc.Brand),
					)
				}),
			).Children(func() {
			renderPulsingDot(4.5, func() s.Color { return colors().Brand })
			ui.Text(i18n.T("welcome.downloads.sectionActive")).Role(ui.RoleNone).Style(
				s.FontSize(10.5),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
			)
		})
	case DownloadPaused, DownloadQueued:
		label := i18n.T("welcome.downloads.statePaused")
		if state == DownloadQueued {
			label = i18n.T("welcome.downloads.stateQueued")
		}
		ui.Row().
			Role(ui.RoleNone).
			Style(
				s.Height(18),
				s.Padding(0, 7),
				s.Radius(9),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(aboutSoftPillBg(sc)),
						s.TextColor(sc.TextSecondary),
					)
				}),
			).Children(func() {
			ui.Box().Role(ui.RoleNone).Style(
				s.Width(4.5),
				s.Height(4.5),
				s.Radius(2.25),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.Background(colors().TextMuted) }),
			)
			ui.Text(label).Role(ui.RoleNone).Style(
				s.FontSize(10.5),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
			)
		})
	}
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

func (w *WelcomeWindow) renderDownloadsHeaderLeft(colors func() studio.Colors) {
	ui.DynamicOn(func() bool {
		_ = w.dataRev.Get()
		return w.deps.Downloads != nil && len(w.deps.Downloads.ListTasks()) > 0
	}, func(hasTasks bool) {
		if !hasTasks {
			ui.Show(isCompactLayout, func() {
				ui.Text(i18n.T("welcome.nav.downloads")).
					Label("Welcome Page Title").
					Style(
						s.MinWidth(0),
						s.FontSize(20),
						s.FontWeight(s.Bold),
						s.LetterSpacing(-0.35),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
			})
			return
		}
		renderUnderlineSlidingTabBar(
			"Downloads Filter Tabs",
			[]tvTabOption{
				{id: string(DownloadsFilterAll), label: i18n.T("welcome.downloads.filterAll")},
				{id: string(DownloadsFilterOffline), label: i18n.T("welcome.downloads.filterOffline")},
				{id: string(DownloadsFilterActive), label: i18n.T("welcome.downloads.filterActive")},
			},
			func() string { return string(w.downloadsFilter.Get()) },
			func(id string) { w.downloadsFilter.Set(DownloadsFilter(id)) },
			colors,
		)
	})
}

func (w *WelcomeWindow) renderDownloadsHeaderRight(colors func() studio.Colors) {
	ui.Dynamic(func() {
		_ = w.dataRev.Get()
		if w.deps.Downloads == nil {
			ui.Show(isCompactLayout, func() {
				w.renderCompactAboutHeaderBtn(colors, nil)
			})
			return
		}
		tasks := w.deps.Downloads.ListTasks()
		if len(tasks) == 0 {
			ui.Show(isCompactLayout, func() {
				w.renderCompactAboutHeaderBtn(colors, nil)
			})
			return
		}
		var completedCount int
		var totalOfflineBytes int64
		var firstLocalPath string
		for _, t := range tasks {
			if t.State == DownloadCompleted {
				completedCount++
				totalOfflineBytes += downloadTaskDisplayBytes(t)
				if firstLocalPath == "" && t.LocalPath != "" {
					firstLocalPath = t.LocalPath
				}
			}
		}
		storageText := i18n.Tf("welcome.downloads.storageUsed", map[string]any{
			"count": completedCount,
			"size":  formatBytes(totalOfflineBytes),
		})
		storageContent := func() {
			welcomeLineIcon("hard-drive", 14, 1.8, studio.MutedIconColor)
			ui.Text(storageText).
				Role(ui.RoleNone).
				Style(
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
				)
		}

		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(8),
			s.NoShrink(true),
		).Children(func() {
			if firstLocalPath != "" {
				revealPath := firstLocalPath
				ui.ButtonBase().
					Label("Downloads Storage Summary").
					Tooltip(i18n.T("welcome.downloads.reveal")).
					OnClick(func() { w.triggerReveal(revealPath) }).
					Style(
						s.Height(36),
						s.MinHeight(36),
						s.Padding(0, 14),
						s.Radius(18),
						s.BorderWidth(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(7),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							bg, hover, activeBg := studio.PillSurfaceColors(sc)
							return s.Of(
								s.Background(bg),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(hover), s.TextColor(sc.TextPrimary)),
								s.Focused(s.Background(activeBg), s.TextColor(sc.TextPrimary)),
							)
						}),
					).Children(storageContent)
			} else {
				ui.Row().
					Label("Downloads Storage Summary").
					Style(
						s.Height(36),
						s.MinHeight(36),
						s.Padding(0, 14),
						s.Radius(18),
						s.BorderWidth(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(7),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sc := colors()
							bg, _, _ := studio.PillSurfaceColors(sc)
							return s.Of(
								s.Background(bg),
								s.TextColor(sc.TextSecondary),
							)
						}),
					).Children(storageContent)
			}
			ui.Show(isCompactLayout, func() {
				w.renderCompactAboutHeaderBtn(colors, nil)
			})
		})
	})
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
			s.Gap(16),
			s.Dynamic(func() s.Attr {
				px := currentPagePadX()
				return s.Padding(PagePadTop, px, PagePadBottom, px)
			}),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			var tasks []DownloadTaskView
			if w.deps.Downloads != nil {
				tasks = w.deps.Downloads.ListTasks()
			}
			if len(tasks) == 0 {
				emptystate.Render(emptystate.Config{
					Label:        "Downloads Empty Card",
					Style:        s.MinHeight(s.Percent(100)),
					Illustration: emptystate.DownloadIllustration(),
					Title:        i18n.T("welcome.downloads.emptyTitle"),
					Description:  i18n.T("welcome.downloads.emptyHint"),
					Colors:       studio.EmptyStatePalette(colors),
					Actions: []emptystate.Action{
						{Label: i18n.T("welcome.downloads.browseLibrary"), Primary: true, OnClick: func() { w.SelectNav(NavAllMedia) }},
					},
				})
				return
			}

			var active, completed, failed []DownloadTaskView
			for _, t := range tasks {
				switch t.State {
				case DownloadCompleted:
					completed = append(completed, t)
				case DownloadFailed, DownloadCancelled:
					failed = append(failed, t)
				default:
					active = append(active, t)
				}
			}

			// Filtered Content Area
			ui.Dynamic(func() {
				filter := w.downloadsFilter.Get()
				showActive := (filter == DownloadsFilterAll || filter == DownloadsFilterActive) && len(active) > 0
				showCompleted := (filter == DownloadsFilterAll || filter == DownloadsFilterOffline) && len(completed) > 0
				showFailed := (filter == DownloadsFilterAll || filter == DownloadsFilterActive) && len(failed) > 0

				if !showActive && !showCompleted && !showFailed {
					emptystate.Render(emptystate.Config{
						Label:        "Downloads Filtered Empty Card",
						Style:        s.MinHeight(s.Percent(100)),
						Illustration: emptystate.SearchIllustration(),
						Title:        i18n.T("welcome.downloads.filteredEmptyTitle"),
						Description:  i18n.T("welcome.downloads.filteredEmptyHint"),
						Colors:       studio.EmptyStatePalette(colors),
						Actions: []emptystate.Action{
							{Label: i18n.T("welcome.downloads.showAll"), OnClick: func() { w.downloadsFilter.Set(DownloadsFilterAll) }},
						},
					})
					return
				}

				ui.Column().Style(s.Width(s.Fill), s.Gap(downloadsSectionGap)).Children(func() {
					// Active / Paused / Queued Transfers Card
					if showActive {
						ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
							w.sectionHeader(i18n.T("welcome.downloads.sectionActive"), len(active), "", nil, colors)
							aboutSoftCard("Downloads Active Card", colors, s.Attr{}, func() {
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
						ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
							w.sectionHeader(i18n.T("welcome.downloads.sectionCompleted"), len(completed), "", nil, colors)
							ui.Box().
								Label("Downloads Completed Grid").
								Style(
									s.Width(s.Fill),
									s.Align(s.Start),
									s.Dynamic(func() s.Attr {
										if isCompactLayout() {
											return s.Of(
												s.Columns(s.RepeatAutoFill(s.Fr(1).Min(260))),
												s.GapX(12),
												s.GapY(16),
											)
										}
										return s.Of(
											s.Columns(s.RepeatAutoFill(s.Fr(1).Min(236))),
											s.GapX(16),
											s.GapY(20),
										)
									}),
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
						ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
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
							aboutSoftCard("Downloads Failed Card", colors, s.Attr{}, func() {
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
		s.Align(s.Center),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				return s.Of(
					s.Padding(12, 14),
					s.Gap(10),
					s.Wrap(true),
					s.Hover(s.Background(colors().HoverBg)),
				)
			}
			return s.Of(
				s.Padding(14, studio.CardPadX),
				s.Gap(14),
				s.Hover(s.Background(colors().HoverBg)),
			)
		}),
	).Children(func() {
		// Left: 88x50 (68x38 on compact) borderless rounded-9 16:9 Artwork Thumbnail
		ui.Box().
			Role(ui.RoleNone).
			Label("Download Thumb "+task.Title).
			Style(
				s.Position(s.Relative),
				s.Radius(9),
				s.BorderWidth(0),
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					wThumb, hThumb := float32(88), float32(50)
					if isCompactLayout() {
						wThumb, hThumb = 68, 38
					}
					return s.Of(
						s.Width(wThumb),
						s.Height(hThumb),
						s.Background(sourcesIconWellBg(colors())),
					)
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

		// Middle: Title + State/Source Micro-tags + Sleek Progress Bar + Speed/ETA Meta
		ui.Column().Style(
			s.Grow(1),
			s.Align(s.Stretch),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.MinWidth(160)
				}
				return s.MinWidth(0)
			}),
		).Children(func() {
			// Row 1: Title + State Indicator + Source Micro-tag
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(7)).Children(func() {
				ui.Text(task.Title).
					Role(ui.RoleNone).
					Label("Download Title "+task.Title).
					Style(
						s.MinWidth(0),
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				renderDownloadStatePill(task.State, colors)
				renderDownloadSourceTag(task.SourceName, colors)
			})

			// Row 2: Sleek 3px rounded progress bar
			ui.Box().Style(
				s.Width(s.Fill),
				s.Height(3),
				s.Radius(1.5),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr { return s.Background(aboutSoftPillBg(colors())) }),
			).Children(func() {
				ui.Box().Style(
					s.Width(s.Percent(max(pct, 1))),
					s.Height(3),
					s.Radius(1.5),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if task.State == DownloadActive {
							return s.Background(sc.Brand)
						}
						return s.Background(sc.TextMuted.Alpha(0.55))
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
				s.FontSize(12),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
			)
		})

		// Right: Calm quiet pill actions matching Sources & About rows
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			switch task.State {
			case DownloadActive, DownloadQueued:
				pauseLabel := i18n.T("welcome.downloads.pause")
				ui.ButtonBase().
					Label(pauseLabel+" "+task.Title).
					Tooltip(pauseLabel).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Pause(task.ID)
							w.Refresh()
						}
					}).
					Style(aboutQuietPillStyle(colors, 30), s.Padding(0, 12)).
					Children(func() {
						ui.Text(pauseLabel).Role(ui.RoleNone).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					})
				cancelLabel := i18n.T("welcome.downloads.cancel")
				ui.ButtonBase().
					Label(cancelLabel + " " + task.Title).
					Tooltip(cancelLabel).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Cancel(task.ID)
							w.Refresh()
						}
					}).
					Style(downloadQuietDangerIconBtnStyle(colors)).
					Children(func() {
						welcomeLineIcon("x", 13.5, 1.9, func(dark bool) s.Color {
							return colors().Danger.Alpha(0.85)
						})
					})
			case DownloadPaused:
				resumeLabel := i18n.T("welcome.downloads.resume")
				ui.ButtonBase().
					Label(resumeLabel+" "+task.Title).
					Tooltip(resumeLabel).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Resume(task.ID)
							w.Refresh()
						}
					}).
					Style(aboutQuietPillStyle(colors, 30), s.Padding(0, 12)).
					Children(func() {
						ui.Text(resumeLabel).Role(ui.RoleNone).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					})
				deleteLabel := i18n.T("welcome.downloads.delete")
				ui.ButtonBase().
					Label(deleteLabel + " " + task.Title).
					Tooltip(deleteLabel).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Delete(task.ID)
							w.Refresh()
						}
					}).
					Style(downloadQuietDangerIconBtnStyle(colors)).
					Children(func() {
						welcomeLineIcon("trash", 13.5, 1.8, func(dark bool) s.Color {
							return colors().Danger.Alpha(0.85)
						})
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
			Label(i18n.T("welcome.downloads.play")+" "+task.Title).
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
				s.Gap(8),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			// 16:9 Artwork Thumbnail Surface (matching continueWideCard & posterCard)
			ui.Box().
				Role(ui.RoleNone).
				Label("Download Thumb "+task.Title).
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(12),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(detailCardTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if hovered.Get() {
							return s.Of(
								s.Background(sc.TileSurface),
								s.BorderColor(sc.WellHoverBorder),
								s.Y(-2),
								s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: sc.Shadow}),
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

				// Bottom dark gradient scrim over artwork so size pill stays legible
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(48),
							s.ZIndex(1),
							ui.GradientFill(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: s.RGBA(0, 0, 0, 0.0), At: 0.0},
									{Color: s.RGBA(0, 0, 0, 0.56), At: 1.0},
								},
							}),
						)
				})

				// Top-left emerald Offline pill
				renderOfflineMicroBadge(
					"Download Offline Badge "+task.Title,
					i18n.T("welcome.badge.offline"),
					s.Position(s.Absolute),
					s.Top(8),
					s.Left(8),
					s.ZIndex(2),
				)

				// Bottom-right dark frosted file size pill
				if sizeBytes > 0 {
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(8),
							s.Bottom(8),
							s.ZIndex(2),
							s.Padding(2, 6),
							s.Radius(5),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
							s.Background(s.RGBA(10, 12, 16, 0.72)),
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
					Label("Download Title "+task.Title).
					Style(
						s.Width(s.Fill),
						s.FontSize(13.5),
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
					s.FontSize(12),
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
			s.Width(26),
			s.Height(26),
			s.Radius(13),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(s.RGBA(10, 12, 16, 0.72)),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.RGBA(10, 12, 16, 0.90))),
		)
		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Top(8),
				s.Right(8),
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
					Label(i18n.T("welcome.downloads.viewDetail") + " " + task.Title).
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
					Label(i18n.T("welcome.downloads.reveal") + " " + task.Title).
					Tooltip(i18n.T("welcome.downloads.reveal")).
					OnClick(func() { w.triggerReveal(localPath) }).
					Style(quickActionStyle).
					Children(func() {
						welcomeLineIcon("folder", 12, 1.9, whiteIconColor)
					})
			}
			taskID := task.ID
			ui.ButtonBase().
				Label(i18n.T("welcome.downloads.delete") + " " + task.Title).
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
	isFailed := task.State == DownloadFailed

	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		ui.Animate(studio.RowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			layoutAttr := s.Of(s.Padding(14, studio.CardPadX), s.Gap(14))
			if isCompactLayout() {
				layoutAttr = s.Of(s.Padding(12, 14), s.Gap(10), s.Wrap(true))
			}
			baseBg := s.Transparent
			hoverBg := sc.HoverBg
			if isFailed {
				baseBg = sc.Danger.Alpha(0.04)
				hoverBg = sc.Danger.Alpha(0.08)
			}
			return s.Of(
				layoutAttr,
				s.Background(baseBg),
				s.Hover(s.Background(hoverBg)),
			)
		}),
	).Children(func() {
		// Left: 40x40 borderless tinted icon well (matching Sources rows)
		ui.Box().
			Role(ui.RoleNone).
			Style(
				s.Width(40),
				s.Height(40),
				s.Radius(10),
				s.BorderWidth(0),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if isFailed {
						return s.Background(sc.Danger.Alpha(0.12))
					}
					return s.Background(sourcesIconWellBg(sc))
				}),
			).Children(func() {
			if isFailed {
				welcomeLineIcon("x", 16, 2.0, detailDangerIconColor)
			} else {
				welcomeLineIcon("x", 16, 2.0, studio.MutedIconColor)
			}
		})

		// Middle: Title + Source micro-tag + Crisp error caption
		ui.Column().Style(
			s.Grow(1),
			s.Align(s.Stretch),
			s.Gap(3),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.MinWidth(160)
				}
				return s.MinWidth(0)
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(7)).Children(func() {
				ui.Text(task.Title).
					Role(ui.RoleNone).
					Label("Download Title "+task.Title).
					Style(
						s.MinWidth(0),
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				renderDownloadSourceTag(task.SourceName, colors)
			})

			caption := i18n.T("welcome.downloads.stateCancelled")
			if isFailed {
				caption = i18n.T("welcome.downloads.stateFailed")
				if errMsg := strings.TrimSpace(task.Error); errMsg != "" {
					caption += " · " + errMsg
				}
			}
			ui.Text(caption).Style(
				s.Width(s.Fill),
				s.FontSize(12),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr {
					if isFailed {
						return s.TextColor(colors().Danger)
					}
					return s.TextColor(colors().TextSecondary)
				}),
			)
		})

		// Right: Quiet Retry pill + circular quiet Delete icon pill (matching Sources rows)
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			if isFailed {
				retryLabel := i18n.T("welcome.downloads.retry")
				ui.ButtonBase().
					Label(retryLabel+" "+task.Title).
					Tooltip(retryLabel).
					OnClick(func() {
						if w.deps.Downloads != nil {
							_ = w.deps.Downloads.Resume(task.ID)
							w.Refresh()
						}
					}).
					Style(aboutQuietPillStyle(colors, 30), s.Padding(0, 12)).
					Children(func() {
						ui.Text(retryLabel).Role(ui.RoleNone).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					})
			}
			deleteLabel := i18n.T("welcome.downloads.delete")
			ui.ButtonBase().
				Label(deleteLabel + " " + task.Title).
				Tooltip(deleteLabel).
				OnClick(func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Delete(task.ID)
						w.Refresh()
					}
				}).
				Style(downloadQuietDangerIconBtnStyle(colors)).
				Children(func() {
					welcomeLineIcon("trash", 13.5, 1.8, func(dark bool) s.Color {
						return colors().Danger.Alpha(0.85)
					})
				})
		})
	})
}
