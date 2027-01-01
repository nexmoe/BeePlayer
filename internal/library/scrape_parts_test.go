package library

import (
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Sparse and out-of-order air dates aren't reproducible reliably from a live provider.
func TestCatalogPartNumbering(t *testing.T) {
	for _, tc := range []struct {
		name              string
		part, year, local int
		want              string
	}{
		{"user starts part two at local episode one", 2, 2024, 1, "2024-04-08"},
		{"user opens an already season-numbered episode", 2, 2024, 14, "2024-04-15"},
		{"user opens a third part", 3, 2024, 1, "2024-10-01"},
		{"user avoids an unconfirmed part", 4, 2024, 1, ""},
		{"user avoids a mismatched release year", 2, 2022, 1, ""},
		{"user avoids an ambiguous partial list", 2, 2024, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a series with two distinct breaks, plus a special.
			rows := []ScrapeEpisode{{Episode: 0}, {Episode: 13, AirDate: "2024-04-08"}, {Episode: 1, AirDate: "2023-10-16"}, {Episode: 12, AirDate: "2024-01-01"}, {Episode: 14, AirDate: "2024-04-15"}, {Episode: 15, AirDate: "2024-10-01"}}
			before := slices.Clone(rows)
			// When metadata is requested for an independently numbered listing.
			got := partEpisodes(rows, []Episode{{SeasonNum: 2, EpisodeNum: tc.local}}, 2, tc.part, tc.year)
			// Then only the corresponding episode can supply its metadata.
			original := ""
			for _, e := range got {
				if e.Episode == tc.local {
					original = e.AirDate
				}
			}
			if original != tc.want || !slices.Equal(rows, before) {
				t.Fatalf("got %q, want %q, cached rows %v", original, tc.want, rows)
			}
		})
	}
	t.Run("user avoids treating missing weekly episodes as a break", func(t *testing.T) {
		// Given a provider returning only the first and thirteenth episodes of a weekly show.
		rows := []ScrapeEpisode{{Episode: 1, AirDate: "2024-01-01"}, {Episode: 13, AirDate: "2024-03-25"}}
		// When opening a separate part, then the gap cannot establish the offset.
		if got := partEpisodes(rows, []Episode{{SeasonNum: 1, EpisodeNum: 1}}, 1, 2, 2024); len(got) != 0 {
			t.Fatalf("missing data caused an unsafe match: %v", got)
		}
	})
	t.Run("user avoids copying the first half across an ordinary New Year", func(t *testing.T) {
		// Given a season title that identifies a split and a different series header.
		c := CatalogScrape{Season: vfs.CatalogSeason{Number: 2, DisplayTitle: "星海 II 归途 Part 2", Year: 2024}, Item: MediaItem{Title: "星海 归途", Year: 2021}}
		// When the provider cannot identify the break.
		part, year := c.splitPart(2)
		rows := []ScrapeEpisode{{Episode: 1, AirDate: "2023-12-25"}, {Episode: 2, AirDate: "2024-01-01"}}
		// Then leave the episode unfilled instead of using episode 1 of the year before.
		if part != 2 || year != 2024 || len(partEpisodes(rows, []Episode{{SeasonNum: 2, EpisodeNum: 1}}, 2, part, year)) != 0 {
			t.Fatal("unsafe part lookup", part, year)
		}
	})
}
