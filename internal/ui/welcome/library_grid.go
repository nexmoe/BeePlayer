package welcome

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func filterAndSortMedia(items []MediaCard, filter LibraryFilter, sortBy LibrarySort) []MediaCard {
	filtered := make([]MediaCard, 0, len(items))
	for _, it := range items {
		if !matchesLibraryFilter(it, filter) {
			continue
		}
		filtered = append(filtered, it)
	}

	slices.SortStableFunc(filtered, func(a, b MediaCard) int {
		switch sortBy {
		case SortYear:
			if a.Year != b.Year {
				return b.Year - a.Year
			}
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		case SortRating:
			if a.Rating != b.Rating {
				if a.Rating > b.Rating {
					return -1
				}
				return 1
			}
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		case SortTitle:
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		default: // SortRecentlyAdded
			if a.AddedAt.After(b.AddedAt) {
				return -1
			}
			if b.AddedAt.After(a.AddedAt) {
				return 1
			}
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		}
	})
	return filtered
}

func matchesLibraryFilter(card MediaCard, filter LibraryFilter) bool {
	switch filter {
	case FilterUnwatched:
		return card.Unwatched || card.UnwatchedCount > 0
	case FilterOffline:
		return card.IsOffline
	case Filter4K:
		for _, t := range card.Tags {
			u := strings.ToUpper(t)
			if strings.Contains(u, "4K") || strings.Contains(u, "2160") {
				return true
			}
		}
		return false
	case FilterHDR:
		for _, t := range card.Tags {
			u := strings.ToUpper(t)
			if strings.Contains(u, "HDR") || strings.Contains(u, "DV") || strings.Contains(u, "DOLBY") {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func libraryCategoryQuery(cat LibraryCategory) (MediaKind, bool) {
	switch cat {
	case CategoryMovies:
		return MediaMovie, false
	case CategorySeries:
		return MediaSeries, false
	case CategoryVideos:
		return MediaVideo, false
	case CategoryFavorites:
		return MediaAll, true
	default:
		return MediaAll, false
	}
}

func (w *WelcomeWindow) renderLibraryGridView(viewCtx context.Context, colors func() studio.Colors) {
	scroll := w.scrollFor(NavAllMedia)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Library Poster Wall "+NavAllMedia).
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(16),
		).Children(func() {
		// Unified calm toolbar row: Category segmented control (left) + Filter & Sort selects (right)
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
				Label("Library Category Tabs").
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
				catTab := func(cat LibraryCategory, label string) {
					kind, favOnly := libraryCategoryQuery(cat)
					countFn := func() int {
						if w.deps.Library == nil {
							return 0
						}
						return len(w.deps.Library.ListMedia(kind, favOnly))
					}
					ui.ButtonBase().
						Label(label).
						OnClick(func() { w.libraryCategory.Set(cat) }).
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
								if w.libraryCategory.Get() == cat {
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
									if w.libraryCategory.Get() == cat {
										return s.FontWeight(s.Semibold)
									}
									return s.FontWeight(s.Medium)
								}),
							)
						ui.Show(func() bool {
							_ = w.dataRev.Get()
							return countFn() > 0
						}, func() {
							ui.Text(func() string {
								_ = w.dataRev.Get()
								return fmt.Sprintf("%d", countFn())
							}).
								Role(ui.RoleNone).
								Style(
									s.FontSize(10.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
								)
						})
					})
				}
				catTab(CategoryAll, i18n.T("welcome.nav.allMedia"))
				catTab(CategoryMovies, i18n.T("welcome.nav.movies"))
				catTab(CategorySeries, i18n.T("welcome.nav.series"))
				catTab(CategoryVideos, i18n.T("welcome.nav.videos"))
				catTab(CategoryFavorites, i18n.T("welcome.nav.favorites"))
			})

			ui.Box().Style(s.Grow(1))

			ui.Row().Style(s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.NoShrink(true)).Children(func() {
				filterOptions := []string{
					string(FilterAll),
					string(FilterUnwatched),
					string(FilterOffline),
					string(Filter4K),
					string(FilterHDR),
				}
				filterLabels := map[string]string{
					string(FilterAll):       i18n.T("welcome.library.filterAll"),
					string(FilterUnwatched): i18n.T("welcome.library.filterUnwatched"),
					string(FilterOffline):   i18n.T("welcome.library.filterOffline"),
					string(Filter4K):        i18n.T("welcome.library.filter4K"),
					string(FilterHDR):       i18n.T("welcome.library.filterHDR"),
				}
				filterStr := ui.NewSignal(string(w.libraryFilter.Peek()))
				ui.Watch(filterStr.Get, func(next, prev string) {
					if next != prev && next != "" && LibraryFilter(next) != w.libraryFilter.Peek() {
						w.libraryFilter.Set(LibraryFilter(next))
					}
				})
				ui.Watch(w.libraryFilter.Get, func(next, _ LibraryFilter) {
					if sNext := string(next); sNext != filterStr.Peek() {
						filterStr.Set(sNext)
					}
				})
				ui.SelectNamed(filterStr, filterOptions, func(v string) string {
					if lbl, ok := filterLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("welcome.library.filterLabel")).Style(s.MinWidth(108), studio.SelectStyle(colors))

				sortOptions := []string{
					string(SortRecentlyAdded),
					string(SortYear),
					string(SortRating),
					string(SortTitle),
				}
				sortLabels := map[string]string{
					string(SortRecentlyAdded): i18n.T("welcome.library.sortAdded"),
					string(SortYear):          i18n.T("welcome.library.sortYear"),
					string(SortRating):        i18n.T("welcome.library.sortRating"),
					string(SortTitle):         i18n.T("welcome.library.sortTitle"),
				}
				sortStr := ui.NewSignal(string(w.librarySort.Peek()))
				ui.Watch(sortStr.Get, func(next, prev string) {
					if next != prev && next != "" && LibrarySort(next) != w.librarySort.Peek() {
						w.librarySort.Set(LibrarySort(next))
					}
				})
				ui.Watch(w.librarySort.Get, func(next, _ LibrarySort) {
					if sNext := string(next); sNext != sortStr.Peek() {
						sortStr.Set(sNext)
					}
				})
				ui.SelectNamed(sortStr, sortOptions, func(v string) string {
					if lbl, ok := sortLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(i18n.T("welcome.library.sortLabel")).Style(s.MinWidth(124), studio.SelectStyle(colors))
			})
		})

		// Crisp 1 DIP hairline divider separating toolbar from poster gallery
		ui.Box().
			Role(ui.RoleNone).
			Label("Library Toolbar Divider").
			Style(
				s.Width(s.Fill),
				s.Height(1),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.Background(colors().Hairline) }),
			)

		w.renderProgressBannerSlot("Library Scan Progress Banner", w.activeScanProgress, colors)
		w.renderTMDBSetupHintSlot("Library TMDB Setup Hint", func() bool {
			cat := w.libraryCategory.Get()
			return cat == CategoryAll || cat == CategoryMovies || cat == CategorySeries
		}, colors)

		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			_ = w.pluginRev.Get()
			kind, favoritesOnly := libraryCategoryQuery(w.libraryCategory.Get())
			var raw []MediaCard
			if w.deps.Library != nil {
				raw = w.deps.Library.ListMedia(kind, favoritesOnly)
			}
			activeFilter := w.libraryFilter.Get()
			items := filterAndSortMedia(raw, activeFilter, w.librarySort.Get())

			if len(items) == 0 {
				filteredEmpty := len(raw) > 0 && activeFilter != FilterAll
				studio.StudioCard("Library Empty Card", colors, s.Of(s.Padding(48, 24), s.Align(s.Center), s.Gap(10)), func() {
					iconName := "film"
					if filteredEmpty {
						iconName = "sliders"
					}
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
						welcomeLineIcon(iconName, 22, 1.55, studio.SubtleIconColor)
					})

					var emptyTitle, emptyHint string
					switch {
					case filteredEmpty:
						emptyTitle = i18n.T("welcome.library.filteredEmptyTitle")
						emptyHint = i18n.T("welcome.library.filteredEmptyHint")
					case favoritesOnly:
						emptyTitle = i18n.T("welcome.library.emptyFavoritesTitle")
						emptyHint = i18n.T("welcome.library.emptyFavoritesHint")
					default:
						emptyTitle = i18n.T("welcome.library.emptyTitle")
						emptyHint = i18n.T("welcome.library.emptyHint")
					}
					ui.Text(emptyTitle).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(emptyHint).Style(
						s.FontSize(12.5),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)

					if filteredEmpty {
						ui.ButtonBase().
							Label(i18n.T("welcome.library.resetFilter")).
							OnClick(func() { w.libraryFilter.Set(FilterAll) }).
							Style(studio.SecondaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								ui.Text(i18n.T("welcome.library.resetFilter")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
							})
					} else if !favoritesOnly {
						ui.ButtonBase().
							Label(i18n.T("welcome.action.addSource")).
							OnClick(func() { w.openAddSourceModal() }).
							Style(studio.PrimaryBtnStyle(colors), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).
							Children(func() {
								ui.Text("+ " + i18n.T("welcome.action.addSource")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
							})
					}
				})
				return
			}

			var posters, videos []MediaCard
			for _, card := range items {
				if card.Kind == MediaVideo {
					videos = append(videos, card)
				} else {
					posters = append(posters, card)
				}
			}

			renderPosterGrid := func(cards []MediaCard) {
				ui.Box().
					Label("Poster Wall Grid").
					Style(
						s.Width(s.Fill),
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(152))),
						s.GapX(18),
						s.GapY(22),
						s.Align(s.Start),
					).Children(func() {
					for _, card := range cards {
						w.posterCard(viewCtx, card, colors)
					}
				})
			}

			renderVideoGrid := func(cards []MediaCard) {
				ui.Box().
					Label("Video Wall Grid").
					Style(
						s.Width(s.Fill),
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(236))),
						s.GapX(16),
						s.GapY(20),
						s.Align(s.Start),
					).Children(func() {
					for _, card := range cards {
						w.videoWideCard(viewCtx, card, colors)
					}
				})
			}

			switch {
			case len(posters) == 0 && len(videos) > 0:
				renderVideoGrid(videos)
			case len(videos) == 0 && len(posters) > 0:
				renderPosterGrid(posters)
			default:
				ui.Column().Style(s.Width(s.Fill), s.Gap(24)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						w.sectionHeader(i18n.T("welcome.library.moviesAndTV"), len(posters), "", nil, colors)
						renderPosterGrid(posters)
					})
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						w.sectionHeader(i18n.T("welcome.nav.videos"), len(videos), "", nil, colors)
						renderVideoGrid(videos)
					})
				})
			}
		})
	})
}
