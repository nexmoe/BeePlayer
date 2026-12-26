package welcome

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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

func (w *WelcomeWindow) renderDownloadsView(_ context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavDownloads)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Downloads View").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(20),
		).Children(func() {
		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			var tasks []DownloadTaskView
			if w.deps.Downloads != nil {
				tasks = w.deps.Downloads.ListTasks()
			}
			if len(tasks) == 0 {
				studio.StudioCard("Downloads Empty Card", colors, s.Of(s.Padding(44, 24), s.Align(s.Center), s.Gap(10)), func() {
					welcomeLineIcon("download", 28, 1.5, studio.SubtleIconColor)
					ui.Text(i18n.T("welcome.downloads.emptyTitle")).Style(
						s.FontSize(14.5),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(i18n.T("welcome.downloads.emptyHint")).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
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

			if len(active) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.downloads.sectionActive"), len(active), "", nil, colors)
					studio.StudioCard("Downloads Active Card", colors, s.Attr{}, func() {
						for i, task := range active {
							if i > 0 {
								w.cardDivider(colors)
							}
							w.renderDownloadRow(task, colors)
						}
					})
				})
			}

			if len(completed) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.downloads.sectionCompleted"), len(completed), "", nil, colors)
					studio.StudioCard("Downloads Completed Card", colors, s.Attr{}, func() {
						for i, task := range completed {
							if i > 0 {
								w.cardDivider(colors)
							}
							w.renderDownloadRow(task, colors)
						}
					})
				})
			}

			if len(failed) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(i18n.T("welcome.downloads.sectionFailed"), len(failed), "", nil, colors)
					studio.StudioCard("Downloads Failed Card", colors, s.Attr{}, func() {
						for i, task := range failed {
							if i > 0 {
								w.cardDivider(colors)
							}
							w.renderDownloadRow(task, colors)
						}
					})
				})
			}
		})
	})
}

func (w *WelcomeWindow) renderDownloadRow(task DownloadTaskView, colors func() studio.Colors) {
	ratio := task.ProgressRatio()
	pct := ratio * 100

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
		// Clickable main area: clicking a completed download starts playback immediately.
		ui.ButtonBase().
			Label(task.Title).
			OnClick(func() {
				if task.State == DownloadCompleted {
					if task.LocalPath != "" {
						w.playFiles([]string{task.LocalPath})
					} else if task.PlayURL != "" {
						w.playURL(task.PlayURL)
					}
				}
			}).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Gap(6),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(8)).Children(func() {
				ui.Text(task.Title).
					Role(ui.RoleNone).
					Label("Download Title " + task.Title).
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				if task.SourceName != "" {
					ui.Badge(task.SourceName).Style(studio.BadgeStyle(colors, ""), s.Height(19), s.FontSize(10.5))
				}
			})

			// Progress bar for active/paused/queued tasks
			if task.State != DownloadCompleted {
				ui.Box().Style(
					s.Width(s.Fill),
					s.Height(5),
					s.Radius(3),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr { return s.Background(colors().MutedBg) }),
				).Children(func() {
					barColor := studio.AccentBlue
					if task.State == DownloadFailed || task.State == DownloadCancelled {
						barColor = colors().Danger
					} else if task.State == DownloadPaused {
						barColor = colors().TextMuted
					}
					ui.Box().Style(
						s.Width(s.Percent(max(pct, 1))),
						s.Height(5),
						s.Background(barColor),
					)
				})
			}

			// Status meta line: bytes / speed / ETA / error
			var meta string
			switch task.State {
			case DownloadActive:
				meta = fmt.Sprintf("%.0f%% · %s / %s", pct, formatBytes(task.DoneBytes), formatBytes(task.TotalBytes))
				if sp := formatSpeed(task.SpeedBytesPerSec); sp != "" {
					meta += " · " + sp
				}
				if eta := formatETA(task.ETA); eta != "" {
					meta += " · " + i18n.Tf("welcome.downloads.eta", map[string]any{"eta": eta})
				}
			case DownloadPaused:
				meta = i18n.T("welcome.downloads.statePaused") + " · " + fmt.Sprintf("%.0f%%", pct)
			case DownloadQueued:
				meta = i18n.T("welcome.downloads.stateQueued")
			case DownloadCompleted:
				meta = i18n.T("welcome.downloads.stateCompleted")
				if task.TotalBytes > 0 {
					meta += " · " + formatBytes(task.TotalBytes)
				}
			case DownloadFailed:
				meta = i18n.T("welcome.downloads.stateFailed")
				if task.Error != "" {
					meta += " · " + task.Error
				}
			case DownloadCancelled:
				meta = i18n.T("welcome.downloads.stateCancelled")
			}

			ui.Text(meta).Style(
				s.Width(s.Fill),
				s.FontSize(11.5),
				s.FontFeatures("tnum"),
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

		// Trailing controls: Pause/Resume, Cancel, Play, Reveal, Delete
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
						ui.Text(i18n.T("welcome.downloads.pause")).Style(s.FontSize(11.5))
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
						ui.Text(i18n.T("welcome.downloads.cancel")).Style(s.FontSize(11.5))
					})
			case DownloadPaused, DownloadFailed:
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
						ui.Text(i18n.T("welcome.downloads.resume")).Style(s.FontSize(11.5))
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
						ui.Text(i18n.T("welcome.downloads.delete")).Style(s.FontSize(11.5))
					})
			case DownloadCompleted:
				ui.ButtonBase().
					Label(i18n.T("welcome.downloads.play")+" "+task.Title).
					OnClick(func() {
						if task.LocalPath != "" {
							w.playFiles([]string{task.LocalPath})
						} else if task.PlayURL != "" {
							w.playURL(task.PlayURL)
						}
					}).
					Style(studio.PrimaryBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.downloads.play")).Style(s.FontSize(11.5))
					})
				if task.LocalPath != "" {
					ui.ButtonBase().
						Label(i18n.T("welcome.downloads.reveal")+" "+task.Title).
						OnClick(func() { w.triggerReveal(task.LocalPath) }).
						Style(studio.SecondaryBtnStyle(colors), s.Height(26), s.MinHeight(26), s.Padding(0, 9), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Text(i18n.T("welcome.downloads.reveal")).Style(s.FontSize(11.5))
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
						ui.Text(i18n.T("welcome.downloads.delete")).Style(s.FontSize(11.5))
					})
			default:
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
						ui.Text(i18n.T("welcome.downloads.delete")).Style(s.FontSize(11.5))
					})
			}
		})
	})
}
