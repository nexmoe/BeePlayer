package welcome

import (
	"context"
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

func (w *WelcomeWindow) renderLibraryGridView(viewCtx context.Context, navID string, kind MediaKind, favoritesOnly bool, colors func() studio.Colors) {
	scroll := w.scrollFor(navID)
	ui.ScrollView().
		TrackScroll(scroll).
		Label("Library Poster Wall "+navID).
		Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Padding(6, studio.ContentPadX, 32, studio.ContentPadX),
			s.Gap(18),
		).Children(func() {
		// Filter pills + Sort selector bar
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			pill := func(f LibraryFilter, label string) {
				ui.ButtonBase().
					Label(label).
					OnClick(func() { w.libraryFilter.Set(f) }).
					Style(studio.PillBtnStyle(colors, func() bool { return w.libraryFilter.Get() == f })).
					Children(func() {
						ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium))
					})
			}
			pill(FilterAll, i18n.T("welcome.library.filterAll"))
			pill(FilterUnwatched, i18n.T("welcome.library.filterUnwatched"))
			pill(Filter4K, i18n.T("welcome.library.filter4K"))
			pill(FilterHDR, i18n.T("welcome.library.filterHDR"))

			ui.Box().Style(s.Grow(1))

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
				if next != prev && next != "" {
					w.librarySort.Set(LibrarySort(next))
				}
			})
			ui.SelectNamed(sortStr, sortOptions, func(v string) string {
				if lbl, ok := sortLabels[v]; ok {
					return lbl
				}
				return v
			}).Label(i18n.T("welcome.library.sortLabel")).Style(s.MinWidth(148), studio.SelectStyle(colors))
		})

		ui.Dynamic(func() {
			_ = w.dataRev.Get()
			var raw []MediaCard
			if w.deps.Library != nil {
				raw = w.deps.Library.ListMedia(kind, favoritesOnly)
			}
			items := filterAndSortMedia(raw, w.libraryFilter.Get(), w.librarySort.Get())

			if len(items) == 0 {
				studio.StudioCard("Library Empty Card", colors, s.Of(s.Padding(44, 24), s.Align(s.Center), s.Gap(10)), func() {
					welcomeLineIcon("film", 28, 1.5, studio.SubtleIconColor)
					emptyTitle := i18n.T("welcome.library.emptyTitle")
					emptyHint := i18n.T("welcome.library.emptyHint")
					if favoritesOnly {
						emptyTitle = i18n.T("welcome.library.emptyFavoritesTitle")
						emptyHint = i18n.T("welcome.library.emptyFavoritesHint")
					}
					ui.Text(emptyTitle).Style(
						s.FontSize(14.5),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
					ui.Text(emptyHint).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
					if !favoritesOnly {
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

			ui.Box().
				Label("Poster Wall Grid").
				Style(
					s.Width(s.Fill),
					s.Columns(s.RepeatAutoFill(s.Fr(1).Min(144))),
					s.GapX(14),
					s.GapY(18),
					s.Align(s.Start),
				).Children(func() {
				for _, card := range items {
					w.posterCard(viewCtx, card, colors)
				}
			})
		})
	})
}
