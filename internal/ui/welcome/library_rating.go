package welcome

import (
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// Use the same primary ten-point score as the poster and SortRating.
// A missing score is distinct from even the lowest positive score.
type libraryRatingFilter string

func (f libraryRatingFilter) matches(score float64) bool {
	switch f {
	case "9+":
		return score >= 9
	case "8+":
		return score >= 8
	case "7+":
		return score >= 7
	case "6+":
		return score >= 6
	case "below6":
		return score > 0 && score < 6
	case "unrated":
		return score <= 0
	default:
		return true
	}
}

func hasLibraryRatings(cards []MediaCard) bool {
	for i := range cards {
		if cards[i].Rating > 0 {
			return true
		}
	}
	return false
}

func (w *WelcomeWindow) libraryRatingRow(selected libraryRatingFilter) libraryFacetRowSpec {
	row := libraryFacetRowSpec{
		id:          "rating",
		label:       i18n.T("welcome.library.facetRating"),
		selectedVal: string(selected),
		onSelect:    func(v string) { w.libraryRating.Set(libraryRatingFilter(v)) },
	}
	for _, min := range []int{9, 8, 7, 6} {
		row.options = append(row.options, libraryFacetOption{
			value: strconv.Itoa(min) + "+",
			label: i18n.Tf("welcome.library.ratingAtLeast", map[string]any{"score": min}),
		})
	}
	row.options = append(row.options,
		libraryFacetOption{"below6", i18n.Tf("welcome.library.ratingBelow", map[string]any{"score": 6})},
		libraryFacetOption{"unrated", i18n.T("welcome.library.ratingUnrated")},
	)
	return row
}
