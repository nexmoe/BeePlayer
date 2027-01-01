package app

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogBroadcastOrder(t *testing.T) {
	t.Run("user sees the original air dates when an older part has different numbering", func(t *testing.T) {
		// Given two regular episodes, a prologue, and metadata from an older listing.
		v := catalogView{
			record:   library.CatalogRecord{Card: vfs.CatalogCard{MediaKind: "series"}},
			seasons:  []vfs.CatalogSeason{{Number: 2, CombinedParts: true, EpisodeCount: 3}},
			episodes: []vfs.CatalogEpisode{{Season: 2, Special: true}, {Season: 2, Episode: 1}, {Season: 2, Episode: 2}},
		}
		meta := detailLibraryMetadata{episodes: map[detailEpisodeNumber]welcome.Episode{
			{2, 1}: {AirDate: "2024-04-14", StillKey: "wrong-part"},
			{2, 2}: {AirDate: "2023-07-17", StillKey: "same-broadcast"},
		}}
		d := welcome.MediaDetail{Seasons: []welcome.Season{{Number: 2, CombinedParts: true, Episodes: []welcome.Episode{
			{EpisodeNum: 1, AirDate: "2023-07-09"}, {EpisodeNum: 2, AirDate: "2023-07-16"},
		}}}}
		// When scraping, only the two regular episodes need regular metadata.
		input := catalogScrapeInput(v, 2, meta, "")
		meta.apply(&d, "")
		// Then a one-day timezone difference is accepted but a different cour is rejected.
		if input.Season.EpisodeCount != 2 || len(input.Episodes) != 2 || input.Episodes[0].EpisodeNum != 1 ||
			d.Seasons[0].Episodes[0].StillKey != "" || d.Seasons[0].Episodes[1].StillKey != "same-broadcast" {
			t.Fatal("special counted as a missing regular episode or stale episode artwork applied")
		}
	})
	t.Run("user plays specials in broadcast order including a prologue and a post-season special", func(t *testing.T) {
		// Given provider results assembled in an arbitrary order.
		episodes := []vfs.CatalogEpisode{{Path: "ova", Special: true, AirDate: "2023-02-01"}, {Path: "first", Episode: 1, AirDate: "2023-01-08"}, {Path: "zero", Special: true, AirDate: "2023-01-01"}, {Path: "second", Episode: 2, AirDate: "2023-01-22"}, {Path: "middle", Special: true, AirDate: "2023-01-15"}}
		// When combining routes, then the player and detail view follow the same order.
		view := welcome.MediaDetail{Seasons: []welcome.Season{{Number: 1}}}
		for _, ep := range episodes {
			view.Seasons[0].Episodes = append(view.Seasons[0].Episodes, welcome.Episode{ID: ep.Path, EpisodeNum: ep.Episode, Special: ep.Special, AirDate: ep.AirDate})
		}
		sortBroadcasts(episodes, catalogBroadcast)
		sortDetailSeasons(&view)
		session := &catalogPlaybackSession{view: catalogView{
			record:   library.CatalogRecord{SourceID: "catalog", Card: vfs.CatalogCard{ID: "show", MediaKind: "series"}},
			episodes: episodes,
		}, selection: &playbackSelection{}}
		selected := episodes[2]
		ctx := session.withEpisode(t.Context(), selected, "")
		items, start := new(Application).buildSeriesPlaylist(ctx, library.MediaFile{SourceID: "catalog", Path: selected.Path})
		if len(items) != len(episodes) || start != 2 {
			t.Fatalf("player starts at %d of %d", start, len(items))
		}
		for i, want := range []string{"zero", "first", "middle", "second", "ova"} {
			if episodes[i].Path != want || view.Seasons[0].Episodes[i].ID != want || items[i].EpisodeID != library.MediaFileID("catalog", want) {
				t.Fatalf("slot %d, wanted %s", i, want)
			}
		}
	})
	t.Run("user resumes part two episode two only at full season episode fourteen", func(t *testing.T) {
		// Given a checkpoint written before a plugin combined its parts.
		progress := library.WatchProgress{MediaKey: "late", PositionSec: 478, DurationSec: 1440}
		idx := welcomeLibraryIndex{progress: map[string]library.WatchProgress{"late": progress}, personal: library.PersonalCatalog{Plays: map[string]library.CatalogPlayback{
			"late": {Record: library.CatalogRecord{SourceID: "source"}, Episode: vfs.CatalogEpisode{Season: 2, Episode: 2, Path: "part2/ep2"}},
		}}}
		d := welcome.MediaDetail{MediaCard: welcome.MediaCard{Kind: welcome.MediaSeries}, Seasons: []welcome.Season{{Number: 2, CombinedParts: true, Episodes: []welcome.Episode{
			{ID: "early", SeasonNum: 2, EpisodeNum: 2, SourceID: "source", RemotePath: "part1/ep2", PlayURL: "first"},
			{ID: "late", SeasonNum: 2, EpisodeNum: 14, SourceID: "source", RemotePath: "part2/ep2", PlayURL: "second"},
		}}}}
		// When progress is projected, then the old episode number never wins over the path.
		idx.applyDetailWatch(&d, map[detailEpisodeNumber]library.WatchProgress{{2, 2}: progress}, catalogView{})
		if d.ResumeEpisode == nil || d.ResumeEpisode.EpisodeNum != 14 || d.ResumeEpisode.Progress.Seconds() != 478 || d.Seasons[0].Episodes[0].Progress != 0 {
			t.Fatal("progress attached to wrong row")
		}
	})
}
