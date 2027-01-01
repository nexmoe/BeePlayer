package welcome

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *WelcomeWindow) meTabs() []tvTabOption {
	return []tvTabOption{
		{id: string(MeTabRecents), label: i18n.T("welcome.nav.recents")},
		{id: string(MeTabFavorites), label: i18n.T("welcome.nav.favorites")},
		{id: string(MeTabDownloads), label: i18n.T("welcome.nav.downloads")},
	}
}

func (w *WelcomeWindow) meTabHasHeaderActions() bool {
	switch w.meTab.Get() {
	case MeTabRecents:
		return true
	case MeTabFavorites:
		rev := w.dataRev.Get()
		return len(w.cachedCategoryMedia(rev, CategoryFavorites)) > 0
	case MeTabDownloads:
		_ = w.dataRev.Get()
		_ = w.progressRev.Get()
		if w.deps.Downloads == nil {
			return false
		}
		for _, t := range w.deps.Downloads.ListTasks() {
			if t.State == DownloadCompleted || t.State == DownloadFailed || t.State == DownloadCancelled {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (w *WelcomeWindow) renderMeHeaderLeft(colors func() studio.Colors) {
	options := w.meTabs()
	w.renderUnderlineSlidingTabBar(
		"Me Section Tabs",
		options,
		func() string { return string(w.meTab.Get()) },
		func(id string) {
			if id != "" && MeTab(id) != w.meTab.Peek() {
				w.meTab.Set(MeTab(id))
			}
		},
		colors,
	)
}

func (w *WelcomeWindow) renderMeHeaderRight(colors func() studio.Colors) {
	ui.Dynamic(func() {
		switch w.meTab.Get() {
		case MeTabFavorites:
			w.renderMeFavoritesHeaderRight(colors)
		case MeTabDownloads:
			w.renderDownloadsHeaderRight(colors)
		default:
			w.renderRecentsHeaderRight(colors)
		}
	})
}

func (w *WelcomeWindow) renderMeFavoritesHeaderRight(colors func() studio.Colors) {
	ui.Show(func() bool {
		rev := w.dataRev.Get()
		return len(w.cachedCategoryMedia(rev, CategoryFavorites)) > 0
	}, func() {
		sortOptions := []tvTabOption{
			{id: string(SortRecentlyAdded), label: i18n.T("welcome.library.sortAdded")},
			{id: string(SortYear), label: i18n.T("welcome.library.sortYear")},
			{id: string(SortRating), label: i18n.T("welcome.library.sortRating")},
			{id: string(SortTitle), label: i18n.T("welcome.library.sortTitle")},
		}
		w.renderTVSelectPopover(
			i18n.T("welcome.library.sortLabel"),
			"list",
			sortOptions,
			func() string { return string(w.meFavoritesSort.Get()) },
			func(id string) {
				if id != "" && LibrarySort(id) != w.meFavoritesSort.Peek() {
					w.meFavoritesSort.Set(LibrarySort(id))
				}
			},
			nil,
			142,
			colors,
		)
	})
}

func (w *WelcomeWindow) renderMeView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.pageScrolls[NavMe]
	ui.ScrollView().
		Label("Welcome Me View").
		TrackScroll(scroll).
		Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.MinHeight(0),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				return s.Padding(PagePadTop, effectivePagePadRight(), w.pageBottomPadding(), effectivePagePadLeft())
			}),
		).Children(emptystate.Viewport(s.Dynamic(func() s.Attr {
		if tk := w.layoutTokens(); tk.BigScreen {
			return s.Gap(tk.Space.SectionGap)
		}
		return s.Gap(24)
	}), func() {
		lastTab := MeTab("")
		ui.Dynamic(func() {
			tab := w.meTab.Get()
			animateTab := w.isBigScreenPeek() && lastTab != "" && lastTab != tab
			lastTab = tab
			renderTab := func() {
				switch tab {
				case MeTabFavorites:
					w.renderMeFavoritesContent(viewCtx, colors)
				case MeTabDownloads:
					w.renderMeDownloadsContent(viewCtx, colors)
				default:
					_ = w.dataRev.Get()
					w.renderRecentsContent(viewCtx, "", colors)
				}
			}
			if !animateTab {
				renderTab()
				return
			}
			ui.Column().Role(ui.RoleNone).Style(
				s.Width(s.Fill),
				s.Grow(1),
				ui.Animate(studio.BigScreenPageTransition),
				s.Enter(s.Opacity(0), s.Y(8)),
			).Children(renderTab)
		})
	}))
}

func (w *WelcomeWindow) renderMeFavoritesContent(viewCtx context.Context, colors func() studio.Colors) {
	rev := w.dataRev.Get()
	sortBy := w.meFavoritesSort.Get()
	_, items := w.cachedLibraryGridMedia(rev, CategoryFavorites, "", FilterAll, sortBy)
	w.bindAgentPage(NavMe, func(fields map[string]any) {
		fields["count"], fields["firstTitles"] = len(items), agentTitles(items)
	})
	if len(items) == 0 {
		w.renderEmptyState(emptystate.Config{
			Label:        "Me Favorites Empty Card",
			FillHeight:   true,
			Illustration: emptystate.MediaIllustration(),
			Title:        i18n.T("welcome.library.emptyFavoritesTitle"),
			Description:  i18n.T("welcome.library.emptyFavoritesHint"),
			Colors:       studio.EmptyStatePalette(colors),
		})
		return
	}

	w.renderMeMediaGrid("Me Favorites Grid", "", len(items), "", nil, colors, func() {
		for i := range items {
			w.meFavoriteCard(viewCtx, items[i], colors)
		}
	})
}

func favoriteCardSubtitle(card MediaCard) string {
	var parts []string
	if card.Year > 0 {
		parts = append(parts, fmt.Sprintf("%d", card.Year))
	}
	switch card.Kind {
	case MediaMovie:
		parts = append(parts, i18n.T("welcome.nav.movies"))
	case MediaSeries:
		parts = append(parts, i18n.T("welcome.nav.series"))
	case MediaVideo:
		parts = append(parts, i18n.T("welcome.nav.videos"))
	}
	if sub := strings.TrimSpace(card.Subtitle); sub != "" {
		parts = append(parts, sub)
	} else if code := strings.TrimSpace(card.EpisodeCode); code != "" {
		parts = append(parts, code)
	} else if src := strings.TrimSpace(card.SourceName); src != "" {
		parts = append(parts, src)
	}
	return strings.Join(parts, " · ")
}

func favoriteFallbackIcon(kind MediaKind) string {
	switch kind {
	case MediaMovie, MediaSeries:
		return "film"
	default:
		return "video"
	}
}

func (w *WelcomeWindow) meFavoriteCard(viewCtx context.Context, card MediaCard, colors func() studio.Colors) {
	thumbSig := w.resolveMeCardArtwork(viewCtx, card.BackdropKey, card.PosterKey, nil)

	var topLeftBadge *meMediaCardBadge
	switch {
	case card.IsOffline:
		topLeftBadge = &meMediaCardBadge{
			Text: i18n.T("welcome.badge.offline"),
			Tone: "positive",
		}
	case card.IsDownloading:
		topLeftBadge = &meMediaCardBadge{
			Text: i18n.T("welcome.badge.downloading"),
			Tone: "brand",
		}
	}

	var bottomRightBadge *meMediaCardBadge
	switch {
	case card.Rating > 0:
		bottomRightBadge = &meMediaCardBadge{
			Text: fmt.Sprintf("★ %.1f", card.Rating),
		}
	case card.Duration > 0:
		bottomRightBadge = &meMediaCardBadge{
			Text: model.FormatVideoTime(card.Duration.Seconds(), false),
		}
	}

	var actions []meMediaCardAction
	if card.ID != "" && w.deps.Library != nil {
		mediaID := card.ID
		unfavLabel := i18n.T("welcome.me.unfavorite")
		actions = append(actions, meMediaCardAction{
			Label:   unfavLabel + " " + card.Title,
			Tooltip: unfavLabel,
			Icon:    "x",
			Danger:  true,
			OnClick: func() {
				if w.deps.Library != nil {
					w.deps.Library.ToggleFavorite(mediaID)
					w.Refresh()
				}
			},
		})
	}

	mediaID := card.ID
	playURL := card.PlayURL
	var playLabel string
	if mediaID == "" && playURL != "" {
		playLabel = i18n.T("welcome.spotlight.playNow")
	}
	w.renderMeMediaCard(meMediaCardConfig{
		FocusID:    "favorite:" + firstNonEmptyStr(card.ID, card.PlayURL, card.Title),
		Label:      card.Title,
		Tooltip:    card.Title,
		ThumbLabel: "Favorite Thumb " + card.Title,
		TitleLabel: "Favorite Title " + card.Title,
		Favorite:   &card,
		PlayLabel:  playLabel,
		OnClick: func(cardBtn ui.Element) {
			if mediaID != "" {
				w.OpenDetail(mediaID)
				return
			}
			if playURL != "" {
				w.capturePlayerLaunchOrigin(cardBtn, 12)
				w.playURL(playURL)
			}
		},
		Thumb:            thumbSig,
		FallbackIcon:     favoriteFallbackIcon(card.Kind),
		TopLeftBadge:     topLeftBadge,
		BottomRightBadge: bottomRightBadge,
		ProgressRatio:    card.ProgressRatio(),
		Title:            card.Title,
		Subtitle:         favoriteCardSubtitle(card),
		Actions:          actions,
	}, colors)
}
