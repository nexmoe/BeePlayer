package welcome

import (
	"context"
	"net/url"
	"path"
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
					FocusRing(false).
					Label(label).
					OnClick(func() { w.recentsFilter.Set(val) }).
					Style(tvSecondaryChipStyle(colors, func() bool { return w.recentsFilter.Get() == val })).
					Children(func() {
						ui.Text(label).
							Role(ui.RoleNone).
							Style(
								s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									fs := float32(12)
									if tk := w.layoutTokens(); tk.BigScreen {
										fs = tk.Type.Meta
									}
									if w.recentsFilter.Get() == val {
										return s.Of(s.FontSize(fs), s.FontWeight(s.Semibold))
									}
									return s.Of(s.FontSize(fs), s.FontWeight(s.Medium))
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
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			if isCompactLayout() {
				return s.Gap(8)
			}
			return s.Gap(10)
		}),
	).Children(func() {
		filterOptions := []tvTabOption{
			{id: string(RecentsAll), label: i18n.T("welcome.recents.filterAll")},
			{id: string(RecentsLocal), label: i18n.T("welcome.recents.filterLocal")},
			{id: string(RecentsNetwork), label: i18n.T("welcome.recents.filterNetwork")},
		}
		w.renderTVSelectPopover(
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

		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			if len(w.recentEntries()) == 0 {
				return
			}
			w.meClearButton("clear-history", i18n.T("welcome.recents.clearAll"), colors, func() {
				w.ClearPosterCache()
				if w.deps.History != nil {
					_ = w.deps.History.Clear()
				}
				w.Refresh()
			}).FocusRing(false).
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
						if sc.Dark {
							return s.Of(
								dim,
								s.Background(bg),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(sc.Danger.Alpha(0.16)), s.TextColor(sc.Danger)),
								s.Focused(s.Background(sc.Danger.Alpha(0.20)), s.TextColor(sc.Danger), s.Scale(1.03)),
								bigScreenFocusPillAttr(sc, tk),
							)
						}
						return s.Of(
							dim,
							s.Background(bg),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.Danger.Alpha(0.11)), s.TextColor(sc.Danger)),
							s.Focused(s.Background(sc.Danger.Alpha(0.15)), s.TextColor(sc.Danger), s.Scale(1.03)),
							bigScreenFocusPillAttr(sc, tk),
						)
					}),
				).
				Children(func() {
					ui.Text(i18n.T("welcome.recents.clearAll")).Style(
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							tk := w.layoutTokens()
							if tk.BigScreen {
								return s.Of(s.FontSize(tk.Type.Control), s.FontWeight(s.Semibold))
							}
							return s.Of(s.FontSize(13), s.FontWeight(s.Medium))
						}),
					)
				})
		})
	})
}

func (w *WelcomeWindow) recentMetadata(entries []model.HistoryEntry) map[string]HistoryMetadata {
	urls := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.URL != "" {
			urls = append(urls, e.URL)
		}
	}
	return w.resolveHistoryMetadata(urls)
}

func searchRecentEntries(entries []model.HistoryEntry, metadata map[string]HistoryMetadata, query, pinyin string) []model.HistoryEntry {
	if query == "" {
		return entries
	}
	query = strings.ToLower(query)
	var filtered []model.HistoryEntry
	for _, e := range entries {
		meta := metadata[e.URL]
		title, subtitle, _ := recentDisplayInfo(e, meta)
		if tvPinyinMatch(title, pinyin) {
			filtered = append(filtered, e)
			continue
		}
		for _, value := range []string{title, subtitle, meta.SourceName, e.SourceName, e.Name, e.URL} {
			if strings.Contains(strings.ToLower(value), query) {
				filtered = append(filtered, e)
				break
			}
		}
	}
	return filtered
}

func (w *WelcomeWindow) renderRecentsContent(viewCtx context.Context, query string, colors func() studio.Colors) {
	entries := filterRecentEntries(w.recentEntries(), w.recentsFilter.Get())
	resolvedMeta := w.recentMetadata(entries)
	q := strings.TrimSpace(query)
	entries = searchRecentEntries(entries, resolvedMeta, q, "")
	w.bindAgentPage(NavMe, func(fields map[string]any) {
		fields["count"] = len(entries)
		var titles []string
		for _, entry := range entries[:min(len(entries), 8)] {
			title, _, _ := recentDisplayInfo(entry, resolvedMeta[entry.URL])
			titles = append(titles, agentText(title))
		}
		fields["firstTitles"] = titles
	})
	if len(entries) == 0 {
		if q != "" {
			w.renderEmptyState(emptystate.Config{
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
		w.renderEmptyState(emptystate.Config{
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
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr {
						fs := float32(12)
						if tk := w.layoutTokens(); tk.BigScreen {
							fs = tk.Type.Meta
						}
						return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
					}),
				)
		})
	}

	groups := GroupRecentsByTime(entries, time.Now())
	for _, grp := range groups {
		g := grp
		w.renderMeMediaGrid("Recents Grid "+g.Key, g.Title, len(g.Entries), "", nil, colors, func() {
			for _, entry := range g.Entries {
				w.recentGridCard(viewCtx, entry, resolvedMeta[entry.URL], colors)
			}
		})
	}
}

func recentDisplayInfo(entry model.HistoryEntry, meta HistoryMetadata) (title, subtitle, playURL string) {
	title = entry.Name
	if isSourceHistoryURL(entry.URL) && (title == "" || isSourceHistoryURL(title)) {
		title = i18n.T("common.untitled")
		if u, err := url.Parse(entry.URL); err == nil {
			if name := u.Query().Get("path"); name != "" {
				title = path.Base(name)
			}
		}
	}
	subtitle = formatRecentHint(entry)
	playURL = entry.URL
	if strings.TrimSpace(meta.Title) != "" {
		title = meta.Title
	}
	if meta.SourceName != "" {
		subtitle = meta.SourceName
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

func isSourceHistoryURL(raw string) bool {
	return strings.HasPrefix(raw, "beeplayer-file:") || strings.HasPrefix(raw, "beeplayer-vfs:")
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

func (w *WelcomeWindow) recentCardActions(entry model.HistoryEntry, title string) []meMediaCardAction {
	var actions []meMediaCardAction
	if !entry.IsNetwork && !isSourceHistoryURL(entry.URL) {
		revealURL := entry.URL
		actions = append(actions, meMediaCardAction{
			Label:   i18n.T("welcome.recents.reveal") + " " + title,
			Tooltip: i18n.T("welcome.recents.reveal"),
			Icon:    "folder-open",
			OnClick: func() { w.triggerReveal(revealURL) },
		})
	}
	removeURL := entry.URL
	actions = append(actions, meMediaCardAction{
		Danger:  true,
		Label:   i18n.Tf("welcome.recents.removeEntry", map[string]any{"name": title}),
		Tooltip: i18n.T("welcome.recents.removeTooltip"),
		Icon:    "x",
		OnClick: func() {
			w.dropPoster("hist:" + removeURL)
			if w.deps.History != nil {
				_ = w.deps.History.Remove(removeURL)
			}
			w.Refresh()
		},
	})

	return actions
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

	entryCopy := entry
	thumbSig := w.resolveMeCardArtwork(viewCtx, meta.BackdropKey, meta.PosterKey, &entryCopy)

	var durationBadge *meMediaCardBadge
	if entry.Duration > 0 {
		durationBadge = &meMediaCardBadge{
			Text: model.FormatVideoTime(entry.Duration.Seconds(), false),
		}
	}

	var playLabel string
	if playURL != "" {
		playLabel = i18n.T("welcome.spotlight.playNow")
	}
	w.renderMeMediaCard(meMediaCardConfig{
		FocusID:          "recent:" + entry.URL,
		Label:            title,
		Tooltip:          title,
		ThumbLabel:       "Recent Thumb " + title,
		TitleLabel:       "Recent Grid Title " + title,
		PlayOverlayLabel: "Recent Play Overlay " + title,
		PlayLabel:        playLabel,
		DetailID:         meta.MediaID,
		OnClick: func(cardBtn ui.Element) {
			w.capturePlayerLaunchOrigin(cardBtn, 12)
			w.playURL(playURL)
		},
		Thumb:            thumbSig,
		FallbackIcon:     recentIconName(entry),
		BottomRightBadge: durationBadge,
		ProgressRatio:    ratio,
		Title:            title,
		Subtitle:         hint,
		Actions:          w.recentCardActions(entry, title),
	}, colors)
}

func (w *WelcomeWindow) recentListRow(entry model.HistoryEntry, meta HistoryMetadata, colors func() studio.Colors) {
	title, hint, playURL := recentDisplayInfo(entry, meta)
	var progStr string
	if entry.Duration > 0 {
		progStr = model.FormatVideoTime(entry.Progress.Seconds(), false) + " / " + model.FormatVideoTime(entry.Duration.Seconds(), false)
	}

	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Padding(8, studio.CardPadX),
			s.Align(s.Center),
			s.Gap(12),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				tk := w.layoutTokens()
				return s.Of(s.MinHeight(tk.Chrome.RowMinHeight), s.Hover(s.Background(colors().HoverBg)))
			}),
		).Children(func() {
		key := "media:recent:" + entry.URL
		var rowBtn ui.Element
		rowBtn = w.tvButton(key, func() {
			w.capturePlayerLaunchOrigin(rowBtn, 10)
			w.playURL(playURL)
		}).FocusRing(false).Label(title).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(studio.CardIconGap),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					return studio.BigScreenFocusCardAttr(colors(), w.layoutTokens())
				}),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				Label("Recent Row Icon "+title).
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
				ui.Text(title).
					Role(ui.RoleNone).
					Label("Recent Row Title "+title).
					Style(
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							tk := w.layoutTokens()
							fs := float32(13)
							weight := s.Medium
							if tk.BigScreen {
								fs = tk.Type.CardTitle
								weight = s.Semibold
							}
							return s.Of(s.FontSize(fs), s.FontWeight(weight), s.TextColor(colors().TextPrimary))
						}),
					)
				if hint != "" {
					ui.Text(hint).Style(
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr {
							fs := float32(11.5)
							if tk := w.layoutTokens(); tk.BigScreen {
								fs = tk.Type.Meta
							}
							return s.Of(s.FontSize(fs), s.TextColor(colors().TextSecondary))
						}),
					)
				}
			})
		})

		if progStr != "" {
			ui.Text(progStr).Style(
				s.FontFeatures("tnum"),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					fs := float32(11.5)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.Meta
					}
					return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
				}),
			)
		}

		if w.isBigScreen() {
			w.meTVActions(key, title, w.recentCardActions(entry, title), colors)
			return
		}
		if !entry.IsNetwork && !isSourceHistoryURL(entry.URL) && strings.TrimSpace(entry.URL) != "" {
			ui.ButtonBase().
				FocusRing(false).
				Label(i18n.T("welcome.recents.reveal")+" "+title).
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
			FocusRing(false).
			Label(i18n.Tf("welcome.recents.removeEntry", map[string]any{"name": title})).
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
