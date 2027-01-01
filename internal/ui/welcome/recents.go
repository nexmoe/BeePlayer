package welcome

import (
	"context"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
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

func (w *WelcomeWindow) renderRecentsFilterStrip(colors func() studio.Colors) {
	ui.Row().
		Role(ui.RoleNone).
		Label("Recents Filter Tabs").
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(4),
		).
		Children(func() {
			filterPill := func(val RecentsFilter, label string) {
				ui.ButtonBase().
					Label(label).
					OnClick(func() { w.recentsFilter.Set(val) }).
					Style(tvSecondaryChipStyle(colors, func() bool { return w.recentsFilter.Get() == val })).
					Children(func() {
						ui.Text(label).
							Role(ui.RoleNone).
							Style(
								s.FontSize(12),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									if w.recentsFilter.Get() == val {
										return s.FontWeight(s.Semibold)
									}
									return s.FontWeight(s.Medium)
								}),
							)
					})
			}
			filterPill(RecentsAll, i18n.T("welcome.recents.filterAll"))
			filterPill(RecentsLocal, i18n.T("welcome.recents.filterLocal"))
			filterPill(RecentsNetwork, i18n.T("welcome.recents.filterNetwork"))
		})
}

func (w *WelcomeWindow) renderRecentsHeaderRight(colors func() studio.Colors) {
	ui.Row().Style(
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Gap(10),
		s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				return s.Of(s.Width(s.Fill), s.MinWidth(0))
			}
			return s.NoShrink(true)
		}),
	).Children(func() {
		filterOptions := []tvTabOption{
			{id: string(RecentsAll), label: i18n.T("welcome.recents.filterAll")},
			{id: string(RecentsLocal), label: i18n.T("welcome.recents.filterLocal")},
			{id: string(RecentsNetwork), label: i18n.T("welcome.recents.filterNetwork")},
		}
		renderTVSelectPopover(
			"Recents Filter",
			"sliders",
			filterOptions,
			func() string { return string(w.recentsFilter.Get()) },
			func(id string) {
				if id != "" && RecentsFilter(id) != w.recentsFilter.Peek() {
					w.recentsFilter.Set(RecentsFilter(id))
				}
			},
			func() bool { return w.recentsFilter.Get() != RecentsAll },
			108,
			colors,
		)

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
				Style(
					s.Height(36),
					s.MinHeight(36),
					s.Padding(0, 14),
					s.Radius(18),
					s.BorderWidth(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						bg, _, _ := studio.PillSurfaceColors(sc)
						if sc.Dark {
							return s.Of(
								s.Background(bg),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(sc.Danger.Alpha(0.16)), s.TextColor(sc.Danger)),
								s.Focused(s.Background(sc.Danger.Alpha(0.20)), s.TextColor(sc.Danger), s.Scale(1.03)),
							)
						}
						return s.Of(
							s.Background(bg),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.Danger.Alpha(0.11)), s.TextColor(sc.Danger)),
							s.Focused(s.Background(sc.Danger.Alpha(0.15)), s.TextColor(sc.Danger), s.Scale(1.03)),
						)
					}),
				).
				Children(func() {
					ui.Text(i18n.T("welcome.recents.clearAll")).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true))
				})
		})
	})
}

func (w *WelcomeWindow) renderRecentsContent(viewCtx context.Context, query string, colors func() studio.Colors) {
	entries := filterRecentEntries(w.recentEntries(), w.recentsFilter.Get())
	urls := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.URL != "" {
			urls = append(urls, e.URL)
		}
	}
	resolvedMeta := w.resolveHistoryMetadata(urls)

	q := strings.TrimSpace(query)
	if q != "" {
		ql := strings.ToLower(q)
		filtered := make([]model.HistoryEntry, 0, len(entries))
		for _, e := range entries {
			meta := resolvedMeta[e.URL]
			if strings.Contains(strings.ToLower(e.Name), ql) ||
				strings.Contains(strings.ToLower(e.URL), ql) ||
				strings.Contains(strings.ToLower(meta.Title), ql) ||
				strings.Contains(strings.ToLower(meta.Subtitle), ql) {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}

	if len(entries) == 0 {
		if q != "" {
			emptystate.Render(emptystate.Config{
				Label:        "Welcome Search Empty Card",
				FillHeight:   true,
				Illustration: emptystate.SearchIllustration(),
				Title:        i18n.T("welcome.search.emptyTitle"),
				Description:  i18n.T("welcome.search.emptyHint"),
				Colors:       studio.EmptyStatePalette(colors),
				Actions: []emptystate.Action{
					{Label: i18n.T("welcome.search.searchAllMedia"), Primary: true, OnClick: func() {
						w.libraryCategory.Set(CategoryAll)
						w.libraryFacets.Set(nil)
					}},
					{Label: i18n.T("welcome.clearSearch"), OnClick: func() {
						w.searchQuery.Set("")
						w.requestLibrarySearchFocus()
					}},
				},
			})
			return
		}
		emptystate.Render(emptystate.Config{
			Label:        "Recents Empty Card",
			FillHeight:   true,
			Illustration: emptystate.HistoryIllustration(),
			Title:        i18n.T("welcome.recents.emptyTitle"),
			Description:  i18n.T("welcome.recents.emptyHint"),
			Colors:       studio.EmptyStatePalette(colors),
		})
		return
	}

	if q != "" {
		ui.Box().Style(s.Width(s.Fill)).Children(func() {
			ui.Text(i18n.Tf("welcome.search.totalCount", map[string]any{"count": len(entries)})).
				Label("Welcome Search Results Count").
				Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
		})
	}

	groups := GroupRecentsByTime(entries, time.Now())
	for _, grp := range groups {
		g := grp
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			w.sectionHeader(g.Title, len(g.Entries), "", nil, colors)
			ui.Box().
				Label("Recents Grid "+g.Key).
				Style(
					s.Width(s.Fill),
					s.Align(s.Start),
					s.Dynamic(func() s.Attr {
						if isCompactLayout() {
							return s.Of(
								s.Columns(s.RepeatAutoFill(s.Fr(1).Min(150))),
								s.GapX(10),
								s.GapY(12),
							)
						}
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(190))),
							s.GapX(12),
							s.GapY(12),
						)
					}),
				).Children(func() {
				for _, entry := range g.Entries {
					w.recentGridCard(viewCtx, entry, resolvedMeta[entry.URL], colors)
				}
			})
		})
	}
}

func recentDisplayInfo(entry model.HistoryEntry, meta HistoryMetadata) (title, subtitle, playURL string) {
	title = entry.Name
	subtitle = formatRecentHint(entry)
	playURL = entry.URL
	if meta.MediaID == "" {
		return title, subtitle, playURL
	}
	if strings.TrimSpace(meta.Title) != "" {
		title = meta.Title
	}
	if meta.PlayURL != "" {
		playURL = meta.PlayURL
	}
	if meta.EpisodeNum > 0 {
		epLabel := formatContinueEpisodeLabel(meta.SeasonNum, meta.EpisodeNum)
		epTitle := strings.TrimSpace(meta.Subtitle)
		if epTitle != "" && !strings.EqualFold(epTitle, epLabel) && !strings.EqualFold(epTitle, title) {
			subtitle = epLabel + " · " + epTitle
		} else {
			subtitle = epLabel
		}
	} else if strings.TrimSpace(meta.Subtitle) != "" {
		subtitle = strings.TrimSpace(meta.Subtitle)
	}
	return title, subtitle, playURL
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

func (w *WelcomeWindow) recentGridCard(viewCtx context.Context, entry model.HistoryEntry, meta HistoryMetadata, colors func() studio.Colors) {
	title, hint, playURL := recentDisplayInfo(entry, meta)
	var ratio float32
	if entry.Duration > 0 && entry.Progress > 0 {
		ratio = float32(entry.Progress) / float32(entry.Duration)
		if ratio > 1 {
			ratio = 1
		}
	}

	var initialBmp *ui.Bitmap
	resolved := true
	useHeroArt := meta.BackdropKey != ""
	usePosterArt := !useHeroArt && meta.PosterKey != ""
	switch {
	case useHeroArt:
		initialBmp, resolved = w.peekHeroPoster(meta.BackdropKey)
	case usePosterArt:
		initialBmp, resolved = w.peekPoster("art:" + meta.PosterKey)
	default:
		initialBmp, resolved = w.peekPoster("hist:" + entry.URL)
	}
	thumbSig := ui.NewSignal(initialBmp)
	if !resolved {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		switch {
		case useHeroArt && w.deps.ArtworkLoader != nil:
			w.requestHeroArtwork(viewCtx, meta.BackdropKey, func(loaded *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && loaded != nil {
						thumbSig.Set(loaded)
					}
				})
			})
		case usePosterArt && w.deps.ArtworkLoader != nil:
			w.requestArtwork(viewCtx, meta.PosterKey, func(loaded *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && loaded != nil {
						thumbSig.Set(loaded)
					}
				})
			})
		case w.canLoadHistoryPoster(entry):
			w.requestHistoryPoster(viewCtx, entry, func(loaded *ui.Bitmap) {
				w.poster.post(func() {
					if !disposed && loaded != nil {
						thumbSig.Set(loaded)
					}
				})
			})
		}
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
			Label(title).
			Tooltip(entry.URL).
			OnClick(func() { w.playURL(playURL) }).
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
				Label("Recent Thumb "+title).
				Style(
					s.Position(s.Relative),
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
						Style(s.Position(s.Absolute), s.Insets(0), s.ZIndex(0))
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
							s.ZIndex(2),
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
							s.ZIndex(3),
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
				ui.Text(title).
					Role(ui.RoleNone).
					Label("Recent Grid Title "+title).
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
				Label("Recent Row Icon "+entry.Name).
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
					Label("Recent Row Title "+entry.Name).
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
