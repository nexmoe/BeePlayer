package welcome

import (
	"context"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// RecentsTimeGroup classifies playback history entries by recency bucket.
type RecentsTimeGroup struct {
	Key     string
	Title   string
	Entries []model.HistoryEntry
}

// GroupRecentsByTime partitions history entries into Today, This Week, and Earlier.
func GroupRecentsByTime(entries []model.HistoryEntry, now time.Time) []RecentsTimeGroup {
	if now.IsZero() {
		now = time.Now()
	}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekStart := todayStart.AddDate(0, 0, -6)

	var today, week, earlier []model.HistoryEntry
	for _, e := range entries {
		t := e.Date
		if t.IsZero() || !t.Before(todayStart) {
			today = append(today, e)
		} else if !t.Before(weekStart) {
			week = append(week, e)
		} else {
			earlier = append(earlier, e)
		}
	}

	var out []RecentsTimeGroup
	if len(today) > 0 {
		out = append(out, RecentsTimeGroup{Key: "today", Title: i18n.T("welcome.recents.groupToday"), Entries: today})
	}
	if len(week) > 0 {
		out = append(out, RecentsTimeGroup{Key: "week", Title: i18n.T("welcome.recents.groupWeek"), Entries: week})
	}
	if len(earlier) > 0 {
		out = append(out, RecentsTimeGroup{Key: "earlier", Title: i18n.T("welcome.recents.groupEarlier"), Entries: earlier})
	}
	return out
}

func filterRecentEntries(entries []model.HistoryEntry, filter RecentsFilter) []model.HistoryEntry {
	if filter == RecentsAll {
		return entries
	}
	out := make([]model.HistoryEntry, 0, len(entries))
	for _, e := range entries {
		switch filter {
		case RecentsLocal:
			if !e.IsNetwork {
				out = append(out, e)
			}
		case RecentsNetwork:
			if e.IsNetwork {
				out = append(out, e)
			}
		}
	}
	return out
}

func (w *WelcomeWindow) renderRecentsView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavRecents)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Welcome Recents View").
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(18),
		).Children(func() {
		// Top Filter & Action Toolbar
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			filterPill := func(val RecentsFilter, label string) {
				ui.ButtonBase().
					Label(label).
					OnClick(func() { w.recentsFilter.Set(val) }).
					Style(studio.PillBtnStyle(colors, func() bool { return w.recentsFilter.Get() == val })).
					Children(func() {
						ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium))
					})
			}
			filterPill(RecentsAll, i18n.T("welcome.recents.filterAll"))
			filterPill(RecentsLocal, i18n.T("welcome.recents.filterLocal"))
			filterPill(RecentsNetwork, i18n.T("welcome.recents.filterNetwork"))

			ui.Box().Style(s.Grow(1))

			w.densityToggle(w.recentsDensity, "Recents", colors)

			ui.Show(func() bool {
				_ = w.dataRev.Get()
				return len(w.recentEntries()) > 0
			}, func() {
				ui.ButtonBase().
					Label(i18n.T("welcome.recents.clearAll")).
					OnClick(func() {
						w.clearPosters()
						if w.deps.History != nil {
							_ = w.deps.History.Clear()
						}
						w.Refresh()
					}).
					Style(studio.DangerBtnStyle(colors), s.Height(28), s.MinHeight(28), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(i18n.T("welcome.recents.clearAll")).Style(s.FontSize(12), s.FontWeight(s.Medium))
					})
			})
		})

		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			entries := filterRecentEntries(w.recentEntries(), w.recentsFilter.Get())
			if len(entries) == 0 {
				studio.StudioCard("Recents Empty Card", colors, s.Of(s.Padding(44, 24), s.Align(s.Center), s.Gap(10)), func() {
					welcomeLineIcon("clock", 28, 1.5, studio.SubtleIconColor)
					ui.Text(i18n.T("welcome.recents.emptyTitle")).Style(
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(i18n.T("welcome.recents.emptyHint")).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				})
				return
			}

			groups := GroupRecentsByTime(entries, time.Now())
			density := w.recentsDensity.Get()
			for _, grp := range groups {
				g := grp
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					w.sectionHeader(g.Title, len(g.Entries), "", nil, colors)
					if density == DensityList {
						studio.StudioCard("Recents Group "+g.Key, colors, s.Attr{}, func() {
							for i, entry := range g.Entries {
								if i > 0 {
									w.cardDivider(colors)
								}
								w.recentListRow(entry, colors)
							}
						})
					} else {
						ui.Box().
							Label("Recents Grid "+g.Key).
							Style(
								s.Width(s.Fill),
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(190))),
								s.GapX(12),
								s.GapY(12),
								s.Align(s.Start),
							).Children(func() {
							for _, entry := range g.Entries {
								w.recentGridCard(viewCtx, entry, colors)
							}
						})
					}
				})
			}
		})
	})
}

func recentIconName(entry model.HistoryEntry) string {
	if entry.IsNetwork {
		return "globe"
	}
	if isAudioFilename(entry.Name) || isAudioFilename(entry.URL) {
		return "music"
	}
	return "video"
}

func (w *WelcomeWindow) recentGridCard(viewCtx context.Context, entry model.HistoryEntry, colors func() studio.Colors) {
	hint := formatRecentHint(entry)
	var ratio float32
	if entry.Duration > 0 && entry.Progress > 0 {
		ratio = float32(entry.Progress) / float32(entry.Duration)
		if ratio > 1 {
			ratio = 1
		}
	}

	initialBmp, resolved := w.peekPoster("hist:" + entry.URL)
	thumbSig := ui.NewSignal(initialBmp)
	if !resolved && w.canLoadHistoryPoster(entry) {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestHistoryPoster(viewCtx, entry, func(loaded *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && loaded != nil {
					thumbSig.Set(loaded)
				}
			})
		})
	}

	cardHovered := ui.NewSignal(false)
	ui.Box().
		OnHover(cardHovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.MinWidth(0),
		).Children(func() {
		ui.ButtonBase().
			Label(entry.Name).
			Tooltip(entry.URL).
			OnClick(func() { w.playURL(entry.URL) }).
			Style(
				s.Direction(s.Vertical),
				s.Align(s.Stretch),
				s.Justify(s.Start),
				s.Width(s.Fill),
				s.MinWidth(0),
				s.Gap(6),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			// 16:9 Thumbnail preview surface
			ui.Box().
				Role(ui.RoleNone).
				Label("Recent Thumb "+entry.Name).
				Style(
					s.Width(s.Fill),
					s.AspectRatio(16.0/9.0),
					s.Radius(8),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Justify(s.Center),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if cardHovered.Get() {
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
				ui.Show(func() bool { return thumbSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return thumbSig.Get() }).
						Fit(ui.Cover).
						Style(s.Width(s.Fill), s.Height(s.Fill))
				}, func() {
					welcomeLineIcon(recentIconName(entry), 20, 1.5, studio.SubtleIconColor)
				})

				if entry.Duration > 0 {
					bottomInset := float32(5)
					if ratio > 0 {
						bottomInset = 7
					}
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Right(5),
							s.Bottom(bottomInset),
							s.Padding(1.5, 5),
							s.Radius(4),
							s.Background(s.RGBA(0, 0, 0, 0.58)),
						).Children(func() {
						ui.Text(model.FormatVideoTime(entry.Duration.Seconds(), false)).Style(
							s.FontSize(10),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
					})
				}

				if ratio > 0 {
					pct := max(ratio*100, float32(3))
					ui.Box().
						PassThrough(true).
						Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Right(0),
							s.Bottom(0),
							s.Height(2.5),
							s.Background(s.RGBA(0, 0, 0, 0.35)),
						).Children(func() {
						ui.Box().Style(
							s.Width(s.Percent(pct)),
							s.Height(2.5),
							s.Background(studio.AccentBlue),
						)
					})
				}
			})

			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(entry.Name).
					Role(ui.RoleNone).
					Label("Recent Grid Title " + entry.Name).
					Style(
						s.FontSize(12.5),
						s.LineHeight(1.32),
						s.MaxLines(2),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							if cardHovered.Get() {
								return s.Of(s.FontWeight(s.Semibold), s.TextColor(colors().TextPrimary))
							}
							return s.Of(s.FontWeight(s.Medium), s.TextColor(colors().TextPrimary))
						}),
					)
				if hint != "" {
					ui.Text(hint).Style(
						s.FontSize(11),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
					)
				}
			})
		})

		// Hover actions: Reveal (local only) & Remove
		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Top(6),
				s.Right(6),
				s.ZIndex(2),
				s.Gap(4),
				ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					if cardHovered.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			).Children(func() {
			if !entry.IsNetwork {
				ui.ButtonBase().
					Label(i18n.T("welcome.recents.reveal")+" "+entry.Name).
					Tooltip(i18n.T("welcome.recents.reveal")).
					OnClick(func() { w.triggerReveal(entry.URL) }).
					Style(
						s.Width(20),
						s.Height(20),
						s.Radius(10),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.RGBA(0, 0, 0, 0.60)),
						s.Cursor(s.CursorPointer),
					).Children(func() {
					welcomeLineIcon("folder-open", 11, 1.8, func(bool) s.Color { return s.Hex("#FFFFFF") })
				})
			}
			ui.ButtonBase().
				Label(i18n.Tf("welcome.recents.removeEntry", map[string]any{"name": entry.Name})).
				Tooltip(i18n.T("welcome.recents.removeTooltip")).
				OnClick(func() {
					w.dropPoster("hist:" + entry.URL)
					if w.deps.History != nil {
						_ = w.deps.History.Remove(entry.URL)
					}
					w.Refresh()
				}).
				Style(
					s.Width(20),
					s.Height(20),
					s.Radius(10),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.RGBA(0, 0, 0, 0.60)),
					s.Cursor(s.CursorPointer),
				).Children(func() {
				welcomeLineIcon("x", 11, 1.8, func(bool) s.Color { return s.Hex("#FFFFFF") })
			})
		})
	})
}

func (w *WelcomeWindow) recentListRow(entry model.HistoryEntry, colors func() studio.Colors) {
	hint := formatRecentHint(entry)
	var progStr string
	if entry.Duration > 0 {
		progStr = model.FormatVideoTime(entry.Progress.Seconds(), false) + " / " + model.FormatVideoTime(entry.Duration.Seconds(), false)
	}

	ui.Row().
		Style(
			s.Width(s.Fill),
			s.MinHeight(46),
			s.Padding(8, studio.CardPadX),
			s.Align(s.Center),
			s.Gap(12),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				return s.Hover(s.Background(colors().HoverBg))
			}),
		).Children(func() {
		ui.ButtonBase().
			Label(entry.Name).
			OnClick(func() { w.playURL(entry.URL) }).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(studio.CardIconGap),
				s.Cursor(s.CursorPointer),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Recent Row Icon " + entry.Name).
				Style(
					s.Width(studio.CardIconBoxSize),
					s.Height(studio.CardIconBoxSize),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
				welcomeLineIcon(recentIconName(entry), 16, 1.65, studio.MutedIconColor)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(2)).Children(func() {
				ui.Text(entry.Name).
					Role(ui.RoleNone).
					Label("Recent Row Title " + entry.Name).
					Style(
						s.FontSize(13),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				if hint != "" {
					ui.Text(hint).Style(
						s.FontSize(11.5),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			})
		})

		if progStr != "" {
			ui.Text(progStr).Style(
				s.FontSize(11.5),
				s.FontFeatures("tnum"),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
			)
		}

		if !entry.IsNetwork && strings.TrimSpace(entry.URL) != "" {
			ui.ButtonBase().
				Label(i18n.T("welcome.recents.reveal")+" "+entry.Name).
				Tooltip(i18n.T("welcome.recents.reveal")).
				OnClick(func() { w.triggerReveal(entry.URL) }).
				Style(
					s.Width(24),
					s.Height(24),
					s.Radius(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
				).Children(func() {
				welcomeLineIcon("folder-open", 13, 1.7, studio.MutedIconColor)
			})
		}

		ui.ButtonBase().
			Label(i18n.Tf("welcome.recents.removeEntry", map[string]any{"name": entry.Name})).
			Tooltip(i18n.T("welcome.recents.removeTooltip")).
			OnClick(func() {
				w.dropPoster("hist:" + entry.URL)
				if w.deps.History != nil {
					_ = w.deps.History.Remove(entry.URL)
				}
				w.Refresh()
			}).
			Style(
				s.Width(24),
				s.Height(24),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().MutedBg)) }),
			).Children(func() {
			welcomeLineIcon("x", 13, 1.7, studio.SubtleIconColor)
		})
	})
}
