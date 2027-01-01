package series

import "testing"

func TestSeriesMarkers(t *testing.T) {
	t.Run("user finds season and part variants without splitting words", func(t *testing.T) {
		// Given alternate spellings of series names across catalog languages.
		for _, tc := range []struct {
			title, base  string
			season, part int
			explicit     bool
		}{
			{"Counterpart 2", "Counterpart 2", 1, 0, false},
			{"Discour II", "Discour", 2, 0, true},
			{"北境Part.II", "北境", 1, 2, false},
			{"北境 III 归途 Cour 2", "北境 归途", 3, 2, true},
			{"北境 第二季 归途 第2クール", "北境 归途", 2, 2, true},
			{"The North Season 03 Part IV", "The North", 3, 4, true},
			{"北境 シーズン2", "北境", 2, 0, true},
			{"北境 시즌 2", "北境", 2, 0, true},
			{"北境Ⅷ", "北境", 8, 0, true},
			{"北境 第十二季", "北境", 12, 0, true},
			{"Station 19", "Station 19", 1, 0, false},
			{" ", "", 1, 0, false},
		} {
			// When matching a listing, then only explicit markers can change the season.
			base, season, part, explicit := ParseTitle(tc.title)
			if base != tc.base || season != tc.season || part != tc.part || explicit != tc.explicit {
				t.Errorf("%q matched %q season=%d part=%d explicit=%v", tc.title, base, season, part, explicit)
			}
		}
	})
}
