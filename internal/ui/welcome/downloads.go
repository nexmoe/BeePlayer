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

func (w *WelcomeWindow) partitionDownloadTasks() (active, completed, failed []DownloadTaskView, totalOfflineBytes int64, firstLocalPath string) {
	if w.deps.Downloads == nil {
		return nil, nil, nil, 0, ""
	}
	for _, t := range w.deps.Downloads.ListTasks() {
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
	return active, completed, failed, totalOfflineBytes, firstLocalPath
}

// A task update must not unmount the menu being operated. Resume the
// latest progress snapshot as soon as that menu closes.
func (w *WelcomeWindow) downloadProgress() *ui.Memo[uint64] {
	last := w.progressRev.Peek()
	return ui.NewMemo(func() uint64 {
		if menu := w.tvPopup.Get(); menu == nil || !menu.Get() {
			last = w.progressRev.Get()
		}
		return last
	})
}

func (w *WelcomeWindow) renderDownloadsHeaderRight(colors func() studio.Colors) {
	progress := w.downloadProgress()
	ui.Dynamic(func() {
		_ = w.dataRev.Get()
		_ = progress.Get()
		_, completed, failed, totalOfflineBytes, firstLocalPath := w.partitionDownloadTasks()
		if len(completed) == 0 && len(failed) == 0 {
			return
		}

		ui.Row().Style(
			s.Align(s.Center),
			s.Justify(s.Start),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if isCompactLayout() {
					return s.Gap(8)
				}
				return s.Gap(10)
			}),
		).Children(func() {
			if len(completed) > 0 {
				storageText := i18n.Tf("welcome.downloads.storageUsed", map[string]any{
					"count": len(completed),
					"size":  formatBytes(totalOfflineBytes),
				})
				pillStyle := s.Of(
					s.BorderWidth(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						tk := w.layoutTokens()
						h := headerControlHeight(tk)
						padX := float32(12)
						if tk.BigScreen {
							padX = 18
						} else if h >= 44 {
							padX = 14
						}
						bg, hover, _ := studio.PillSurfaceColors(sc)
						return s.Of(
							s.Height(h),
							s.MinHeight(h),
							s.Padding(0, padX),
							s.Radius(h/2),
							s.Background(bg),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(hover), s.TextColor(sc.TextPrimary)),
							bigScreenFocusPillAttr(sc, tk),
						)
					}),
				)
				textStyle := s.Of(
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						if tk := w.layoutTokens(); tk.BigScreen {
							return s.Of(s.FontSize(tk.Type.Control), s.FontWeight(s.Semibold))
						}
						return s.Of(s.FontSize(12.5), s.FontWeight(s.Medium))
					}),
				)
				if firstLocalPath != "" {
					revealPath := firstLocalPath
					w.tvButton("header:downloads-storage", func() { w.triggerReveal(revealPath) }).
						FocusRing(false).
						Label("Downloads Storage Summary").
						Tooltip(i18n.T("welcome.downloads.reveal")).
						Style(pillStyle, s.Cursor(s.CursorPointer)).
						Children(func() {
							ui.Text(storageText).Role(ui.RoleNone).Style(textStyle)
						})
				} else {
					ui.Box().
						Label("Downloads Storage Summary").
						Style(pillStyle).
						Children(func() {
							ui.Text(storageText).Role(ui.RoleNone).Style(textStyle)
						})
				}
			}

			if len(failed) > 0 {
				failedTasks := append([]DownloadTaskView(nil), failed...)
				clearLabel := i18n.T("welcome.downloads.clearFailed")
				w.meClearButton("clear-failed", clearLabel, colors, func() {
					if w.deps.Downloads == nil {
						return
					}
					for _, ft := range failedTasks {
						_ = w.deps.Downloads.Delete(ft.ID)
					}
					w.Refresh()
				}).FocusRing(false).Tooltip(clearLabel).
					Style(
						s.BorderWidth(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							tk := w.layoutTokens()
							h := headerControlHeight(tk)
							padX := float32(14)
							if tk.BigScreen {
								padX = 20
							} else if h >= 44 {
								padX = 16
							}
							dim := s.Of(s.Height(h), s.MinHeight(h), s.Padding(0, padX), s.Radius(h/2))
							bg, _, _ := studio.PillSurfaceColors(sc)
							hoverAlpha := float32(0.11)
							if sc.Dark {
								hoverAlpha = 0.16
							}
							return s.Of(
								dim,
								s.Background(bg),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(sc.Danger.Alpha(hoverAlpha)), s.TextColor(sc.Danger)),
								s.Focused(s.Background(sc.Danger.Alpha(hoverAlpha+0.04)), s.TextColor(sc.Danger), s.Scale(1.03)),
								bigScreenFocusPillAttr(sc, tk),
							)
						}),
					).Children(func() {
					ui.Text(clearLabel).Role(ui.RoleNone).Style(
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							if tk := w.layoutTokens(); tk.BigScreen {
								return s.Of(s.FontSize(tk.Type.Control), s.FontWeight(s.Semibold))
							}
							return s.Of(s.FontSize(13), s.FontWeight(s.Medium))
						}),
					)
				})
			}
		})
	})
}

func (w *WelcomeWindow) renderMeDownloadsContent(viewCtx context.Context, colors func() studio.Colors) {
	progress := w.downloadProgress()
	ui.Dynamic(func() {
		_ = w.dataRev.Get()
		_ = progress.Get()
		w.renderDownloadTasks(viewCtx, colors)
	})
}

func (w *WelcomeWindow) renderDownloadTasks(viewCtx context.Context, colors func() studio.Colors) {
	active, completed, failed, _, _ := w.partitionDownloadTasks()
	w.bindAgentPage(NavMe, func(fields map[string]any) {
		fields["active"], fields["completed"], fields["failed"] = len(active), len(completed), len(failed)
		var tasks []map[string]any
		for _, group := range [][]DownloadTaskView{active, completed, failed} {
			for _, task := range group[:min(len(group), 8-len(tasks))] {
				tasks = append(tasks, map[string]any{"title": agentText(task.Title), "state": task.State, "percent": int(task.ProgressRatio() * 100)})
			}
		}
		fields["firstTasks"] = tasks
	})
	if len(active) == 0 && len(completed) == 0 && len(failed) == 0 {
		w.renderEmptyState(emptystate.Config{
			Label:        "Downloads Empty Card",
			FillHeight:   true,
			Illustration: emptystate.DownloadIllustration(),
			Title:        i18n.T("welcome.downloads.emptyTitle"),
			Description:  i18n.T("welcome.downloads.emptyHint"),
			Colors:       studio.EmptyStatePalette(colors),
		})
		return
	}

	if len(active) > 0 {
		w.renderMeMediaGrid("Downloads Active Grid", i18n.T("welcome.downloads.sectionActive"), len(active), "", nil, colors, func() {
			for _, task := range active {
				w.meActiveDownloadCard(viewCtx, task, colors)
			}
		})
	}
	if len(completed) > 0 {
		w.renderMeMediaGrid("Downloads Completed Grid", i18n.T("welcome.downloads.sectionCompleted"), len(completed), "", nil, colors, func() {
			for _, task := range completed {
				w.meCompletedDownloadCard(viewCtx, task, colors)
			}
		})
	}
	if len(failed) > 0 {
		w.renderMeMediaGrid("Downloads Failed Grid", i18n.T("welcome.downloads.sectionFailed"), len(failed), "", nil, colors, func() {
			for _, task := range failed {
				w.meFailedDownloadCard(viewCtx, task, colors)
			}
		})
	}
}

func (w *WelcomeWindow) meActiveDownloadCard(viewCtx context.Context, task DownloadTaskView, colors func() studio.Colors) {
	ratio := task.ProgressRatio()
	pct := ratio * 100
	thumbSig := w.resolveMeCardArtwork(viewCtx, task.BackdropKey, task.PosterKey, nil)

	var (
		topLeftBadge     *meMediaCardBadge
		bottomRightBadge *meMediaCardBadge
		metaParts        []string
		progressTone     = "muted"
	)
	switch task.State {
	case DownloadActive:
		progressTone = "brand"
		topLeftBadge = &meMediaCardBadge{
			Text: i18n.T("welcome.downloads.sectionActive"),
			Tone: "brand",
		}
		bottomRightBadge = &meMediaCardBadge{
			Text: fmt.Sprintf("%.0f%%", pct),
		}
		if task.TotalBytes > 0 {
			metaParts = append(metaParts, fmt.Sprintf("%s / %s", formatBytes(task.DoneBytes), formatBytes(task.TotalBytes)))
		}
		if sp := formatSpeed(task.SpeedBytesPerSec); sp != "" {
			metaParts = append(metaParts, sp)
		}
		if eta := formatETA(task.ETA); eta != "" {
			metaParts = append(metaParts, i18n.Tf("welcome.downloads.eta", map[string]any{"eta": eta}))
		}
		if len(metaParts) == 0 {
			metaParts = append(metaParts, fmt.Sprintf("%.0f%%", pct))
		}
	case DownloadPaused:
		topLeftBadge = &meMediaCardBadge{
			Text: i18n.T("welcome.downloads.statePaused"),
		}
		bottomRightBadge = &meMediaCardBadge{
			Text: fmt.Sprintf("%.0f%%", pct),
		}
		metaParts = append(metaParts, i18n.T("welcome.downloads.statePaused"))
		if task.TotalBytes > 0 {
			metaParts = append(metaParts, fmt.Sprintf("%s / %s", formatBytes(task.DoneBytes), formatBytes(task.TotalBytes)))
		}
	case DownloadQueued:
		topLeftBadge = &meMediaCardBadge{
			Text: i18n.T("welcome.downloads.stateQueued"),
		}
		if task.TotalBytes > 0 {
			bottomRightBadge = &meMediaCardBadge{Text: formatBytes(task.TotalBytes)}
		}
		metaParts = append(metaParts, i18n.T("welcome.downloads.stateQueued"))
		if src := strings.TrimSpace(task.SourceName); src != "" {
			metaParts = append(metaParts, src)
		}
	}

	taskID := task.ID
	var actions []meMediaCardAction
	switch task.State {
	case DownloadActive, DownloadQueued:
		pauseLabel := i18n.T("welcome.downloads.pause")
		cancelLabel := i18n.T("welcome.downloads.cancel")
		actions = append(actions,
			meMediaCardAction{
				Label:   pauseLabel + " " + task.Title,
				Tooltip: pauseLabel,
				Icon:    "pause",
				OnClick: func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Pause(taskID)
						w.Refresh()
					}
				},
			},
			meMediaCardAction{
				Label:   cancelLabel + " " + task.Title,
				Tooltip: cancelLabel,
				Icon:    "x",
				Danger:  true,
				OnClick: func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Cancel(taskID)
						w.Refresh()
					}
				},
			},
		)
	case DownloadPaused:
		resumeLabel := i18n.T("welcome.downloads.resume")
		deleteLabel := i18n.T("welcome.downloads.delete")
		actions = append(actions,
			meMediaCardAction{
				Label:   resumeLabel + " " + task.Title,
				Tooltip: resumeLabel,
				Icon:    "play",
				OnClick: func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Resume(taskID)
						w.Refresh()
					}
				},
			},
			meMediaCardAction{
				Label:   deleteLabel + " " + task.Title,
				Tooltip: deleteLabel,
				Icon:    "trash",
				Danger:  true,
				OnClick: func() {
					if w.deps.Downloads != nil {
						_ = w.deps.Downloads.Delete(taskID)
						w.Refresh()
					}
				},
			},
		)
	}

	mediaID := task.MediaID
	state := task.State
	w.renderMeMediaCard(meMediaCardConfig{
		FocusID:    "download:" + task.ID,
		Label:      task.Title,
		Tooltip:    task.Title,
		ThumbLabel: "Download Thumb " + task.Title,
		TitleLabel: "Download Title " + task.Title,
		DetailID:   mediaID,
		OnClick: func(ui.Element) {
			if mediaID != "" {
				w.OpenDetail(mediaID)
				return
			}
			if w.deps.Downloads == nil {
				return
			}
			if state == DownloadPaused {
				_ = w.deps.Downloads.Resume(taskID)
			} else {
				_ = w.deps.Downloads.Pause(taskID)
			}
			w.Refresh()
		},
		Thumb:            thumbSig,
		FallbackIcon:     "download",
		TopLeftBadge:     topLeftBadge,
		BottomRightBadge: bottomRightBadge,
		ProgressRatio:    max(ratio, 0.01),
		ProgressTone:     progressTone,
		Title:            task.Title,
		Subtitle:         strings.Join(metaParts, " · "),
		Actions:          actions,
		AlwaysShowActs:   true,
	}, colors)
}

func (w *WelcomeWindow) meCompletedDownloadCard(viewCtx context.Context, task DownloadTaskView, colors func() studio.Colors) {
	var histHint *model.HistoryEntry
	if task.LocalPath != "" && task.BackdropKey == "" && task.PosterKey == "" {
		histHint = &model.HistoryEntry{URL: task.LocalPath, Name: task.Title}
	}
	thumbSig := w.resolveMeCardArtwork(viewCtx, task.BackdropKey, task.PosterKey, histHint)

	sizeBytes := downloadTaskDisplayBytes(task)
	var bottomRightBadge *meMediaCardBadge
	if sizeBytes > 0 {
		bottomRightBadge = &meMediaCardBadge{Text: formatBytes(sizeBytes)}
	}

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

	var actions []meMediaCardAction
	if task.LocalPath != "" {
		localPath := task.LocalPath
		revealLabel := i18n.T("welcome.downloads.reveal")
		actions = append(actions, meMediaCardAction{
			Label:   revealLabel + " " + task.Title,
			Tooltip: revealLabel,
			Icon:    "folder-open",
			OnClick: func() { w.triggerReveal(localPath) },
		})
	}
	taskID := task.ID
	deleteLabel := i18n.T("welcome.downloads.delete")
	actions = append(actions, meMediaCardAction{
		Label:   deleteLabel + " " + task.Title,
		Tooltip: deleteLabel,
		Icon:    "trash",
		Danger:  true,
		OnClick: func() {
			if w.deps.Downloads != nil {
				_ = w.deps.Downloads.Delete(taskID)
				w.Refresh()
			}
		},
	})

	playURL := task.PlayURL
	localPath := task.LocalPath
	var playLabel string
	if playURL != "" || localPath != "" {
		playLabel = i18n.T("welcome.downloads.play")
	}
	w.renderMeMediaCard(meMediaCardConfig{
		FocusID:          "download:" + task.ID,
		Label:            i18n.T("welcome.downloads.play") + " " + task.Title,
		Tooltip:          i18n.T("welcome.downloads.play"),
		ThumbLabel:       "Download Thumb " + task.Title,
		TitleLabel:       "Download Title " + task.Title,
		PlayOverlayLabel: "Download Play Overlay " + task.Title,
		PlayLabel:        playLabel,
		DetailID:         task.MediaID,
		OnClick: func(cardBtn ui.Element) {
			w.capturePlayerLaunchOrigin(cardBtn, 12)
			if playURL != "" {
				w.playURL(playURL)
			} else if localPath != "" {
				w.playFiles([]string{localPath})
			}
		},
		Thumb:            thumbSig,
		FallbackIcon:     "download",
		BottomRightBadge: bottomRightBadge,
		Title:            task.Title,
		Subtitle:         metaText,
		Actions:          actions,
	}, colors)
}

func (w *WelcomeWindow) meFailedDownloadCard(viewCtx context.Context, task DownloadTaskView, colors func() studio.Colors) {
	isFailed := task.State == DownloadFailed
	thumbSig := w.resolveMeCardArtwork(viewCtx, task.BackdropKey, task.PosterKey, nil)

	topLeftBadge := &meMediaCardBadge{Text: i18n.T("welcome.downloads.stateCancelled")}
	caption := i18n.T("welcome.downloads.stateCancelled")
	if isFailed {
		topLeftBadge = &meMediaCardBadge{Text: i18n.T("welcome.downloads.stateFailed"), Tone: "danger"}
		caption = i18n.T("welcome.downloads.stateFailed")
		if errMsg := strings.TrimSpace(task.Error); errMsg != "" {
			caption += " · " + errMsg
		}
	}

	taskID := task.ID
	var actions []meMediaCardAction
	if isFailed {
		retryLabel := i18n.T("welcome.downloads.retry")
		actions = append(actions, meMediaCardAction{
			Label:   retryLabel + " " + task.Title,
			Tooltip: retryLabel,
			Icon:    "refresh",
			OnClick: func() {
				if w.deps.Downloads != nil {
					_ = w.deps.Downloads.Resume(taskID)
					w.Refresh()
				}
			},
		})
	}
	deleteLabel := i18n.T("welcome.downloads.delete")
	actions = append(actions, meMediaCardAction{
		Label:   deleteLabel + " " + task.Title,
		Tooltip: deleteLabel,
		Icon:    "trash",
		Danger:  true,
		OnClick: func() {
			if w.deps.Downloads != nil {
				_ = w.deps.Downloads.Delete(taskID)
				w.Refresh()
			}
		},
	})

	mediaID := task.MediaID
	w.renderMeMediaCard(meMediaCardConfig{
		FocusID:    "download:" + task.ID,
		Label:      task.Title,
		Tooltip:    task.Title,
		ThumbLabel: "Download Thumb " + task.Title,
		TitleLabel: "Download Title " + task.Title,
		DetailID:   mediaID,
		OnClick: func(ui.Element) {
			if mediaID != "" {
				w.OpenDetail(mediaID)
				return
			}
			if isFailed && w.deps.Downloads != nil {
				_ = w.deps.Downloads.Resume(taskID)
				w.Refresh()
			}
		},
		Thumb:          thumbSig,
		FallbackIcon:   "download",
		TopLeftBadge:   topLeftBadge,
		Title:          task.Title,
		Subtitle:       caption,
		SubtitleDanger: isFailed,
		Actions:        actions,
		AlwaysShowActs: true,
	}, colors)
}
