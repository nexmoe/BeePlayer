package welcome

import (
	"slices"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func decadeStart(year int) int { return year / 10 * 10 }

// Search or a new catalog page can omit the current selection. Keep it
// available for clearing without modifying the cached descending year list.
func includeSelectedYear(years []int, selected int) []int {
	if selected <= 0 || slices.Contains(years, selected) {
		return years
	}
	out := append(slices.Clone(years), selected)
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

func (w *WelcomeWindow) libraryReleaseRows(years []int, filters libraryMediaFilters) (decade, year libraryFacetRowSpec) {
	decade = libraryFacetRowSpec{
		id:    "decade",
		label: i18n.T("welcome.library.facetDecade"),
		onSelect: func(v string) {
			d, _ := strconv.Atoi(v)
			if d > 0 && decadeStart(w.libraryYear.Peek()) != d {
				w.libraryYear.Set(0)
			}
			w.libraryDecade.Set(d)
		},
	}
	year = libraryFacetRowSpec{
		id:    "year",
		label: i18n.T("welcome.library.facetYear"),
		onSelect: func(v string) {
			y, _ := strconv.Atoi(v)
			w.libraryYear.Set(y)
		},
	}
	if filters.decade > 0 {
		decade.selectedVal = strconv.Itoa(filters.decade)
	}
	if filters.year > 0 {
		year.selectedVal = strconv.Itoa(filters.year)
	}

	// Both lists use the unfiltered years, newest first. Narrow just the
	// individual years so that switching directly to another decade stays possible.
	var decades []int
	for _, y := range includeSelectedYear(years, filters.year) {
		d := decadeStart(y)
		if d > 0 && (len(decades) == 0 || decades[len(decades)-1] != d) {
			decades = append(decades, d)
		}
		if filters.decade == 0 || d == filters.decade {
			value := strconv.Itoa(y)
			year.options = append(year.options, libraryFacetOption{value, value})
		}
	}
	for _, d := range includeSelectedYear(decades, filters.decade) {
		value := strconv.Itoa(d)
		label := i18n.Tf("welcome.library.decadeLabel", map[string]any{"year": value})
		decade.options = append(decade.options, libraryFacetOption{value, label})
	}
	return decade, year
}
