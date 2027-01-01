package welcome

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Only explicitly marked specials are counted separately. Unnumbered entries
// can also be daily shows, live channels, or editions.
func (season *Season) episodeCounts() (regular, specials int) {
	regular = cmp.Or(len(season.Episodes), season.EpisodeCount)
	for i := range season.Episodes {
		if season.Episodes[i].Special {
			regular--
			specials++
		}
	}
	return regular, specials + len(season.UnavailableSpecials)
}

func (season *Season) tabCount() string {
	regular, specials := season.episodeCounts()
	switch {
	case specials > 0 && regular > 0:
		return fmt.Sprintf("%d + %d SP", regular, specials)
	case specials > 0:
		return fmt.Sprintf("%d SP", specials)
	case regular > 0:
		return strconv.Itoa(regular)
	}
	return ""
}

// Display-only entries must never become resume targets, playlist items,
// download requests or selectable routes. Do not change the provider snapshot.
func (season *Season) timeline() *Season {
	if len(season.UnavailableSpecials) == 0 || season.NextCursor != "" {
		return season
	}
	view := *season
	view.Episodes = slices.Clone(season.Episodes)
	for _, sp := range season.UnavailableSpecials {
		view.Episodes = append(view.Episodes, Episode{SeasonNum: season.Number, Title: sp.Name, AirDate: sp.AirDate, Special: true, unavailable: true})
	}
	if !slices.ContainsFunc(season.Episodes, func(ep Episode) bool { return ep.AirDate == "" }) {
		slices.SortStableFunc(view.Episodes, func(a, b Episode) int {
			return cmp.Compare(a.AirDate, b.AirDate)
		})
	}
	return &view
}

func renderUnavailableSpecial(ep Episode, card bool, colors func() studio.Colors, width s.Attr) {
	label := i18n.T("welcome.detail.specialUnavailable")
	ui.Column().Label("Unavailable Special "+ep.AirDate).Tooltip(ep.Title+" · "+label).Style(width, s.MinWidth(0), s.Gap(8)).Children(func() {
		size := s.Height(44)
		if card {
			size = s.AspectRatio(16.0 / 9.0)
		}
		ui.Box().Style(s.Width(s.Fill), size, s.Radius(11), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr { return s.Of(s.Background(colors().TileSurface), s.TextColor(colors().TextMuted)) })).Children(func() {
			if !card {
				ui.Text(ep.Title).Style(s.FontSize(12), s.SingleLine(true))
			}
			ui.Text(label).Style(s.FontSize(12), s.SingleLine(true))
		})
		if card {
			ui.Text(ep.Title).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
			ui.Text(ep.AirDate).Style(s.FontSize(12), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
		}
	})
}
