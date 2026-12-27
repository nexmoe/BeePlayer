package player

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestSubtitleTrackMatchingAcrossEpisodes(t *testing.T) {
	t.Run("distinguishes simplified, traditional, bilingual, and forced tracks", func(t *testing.T) {
		ep1Tracks := []model.Track{
			{ID: 1, Type: model.TrackSub, Lang: "eng", Title: "English", Codec: "subrip"},
			{ID: 2, Type: model.TrackSub, Lang: "chi", Title: "简体中文", Codec: "ass"},
			{ID: 3, Type: model.TrackSub, Lang: "chi", Title: "繁体中文", Codec: "ass"},
			{ID: 4, Type: model.TrackSub, Lang: "chi", Title: "简英双语", Codec: "ass"},
			{ID: 5, Type: model.TrackSub, Lang: "chi", Title: "Forced", Forced: true, Codec: "subrip"},
		}
		// Episode 2 uses ISO-639-2T ("zho") and reordered track IDs.
		ep2Tracks := []model.Track{
			{ID: 1, Type: model.TrackSub, Lang: "zho", Title: "Forced", Forced: true, Codec: "subrip"},
			{ID: 2, Type: model.TrackSub, Lang: "zho", Title: "繁体中文", Codec: "ass"},
			{ID: 3, Type: model.TrackSub, Lang: "en", Title: "English", Codec: "subrip"},
			{ID: 4, Type: model.TrackSub, Lang: "zho", Title: "简体中文", Codec: "ass"},
			{ID: 5, Type: model.TrackSub, Lang: "zho", Title: "简英双语", Codec: "ass"},
		}

		for _, tc := range []struct {
			name      string
			ep1ID     int
			wantEp2ID int
		}{
			{"simplified", 2, 4},
			{"traditional", 3, 2},
			{"bilingual", 4, 5},
			{"forced", 5, 1},
			{"english", 1, 3},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tr, ord, ok := findSubtitleTrackByID(ep1Tracks, tc.ep1ID)
				if !ok {
					t.Fatalf("track %d not found", tc.ep1ID)
				}
				choice := buildSubtitleTrackChoice(tr, ord, "/shows/Show.S01E01.mkv")
				got := matchRememberedSubtitleTrack(ep2Tracks, choice, "/shows/Show.S01E02.mkv", true, 0)
				if got != tc.wantEp2ID {
					t.Fatalf("matched ep2 track = %d, want %d (choice=%+v)", got, tc.wantEp2ID, choice)
				}
			})
		}
	})

	t.Run("matches external sidecar subtitles with episode numbers in filenames", func(t *testing.T) {
		ep1Track := model.Track{
			ID:               2,
			Type:             model.TrackSub,
			External:         true,
			Title:            "Severance.S01E01.1080p.zh-Hans.ass",
			ExternalFilename: "/tv/Severance/Severance.S01E01.1080p.zh-Hans.ass",
			Lang:             "zh-Hans",
		}
		choice := buildSubtitleTrackChoice(ep1Track, 0, "/tv/Severance/Severance.S01E01.1080p.mkv")
		ep2Tracks := []model.Track{
			{ID: 1, Type: model.TrackSub, External: false, Lang: "eng", Title: "English"},
			{ID: 2, Type: model.TrackSub, External: true, Lang: "en", Title: "Severance.S01E02.1080p.en.srt", ExternalFilename: "/tv/Severance/Severance.S01E02.1080p.en.srt"},
			{ID: 3, Type: model.TrackSub, External: true, Lang: "zh-CN", Title: "Severance.S01E02.1080p.zh-Hans.ass", ExternalFilename: "/tv/Severance/Severance.S01E02.1080p.zh-Hans.ass"},
		}
		got := matchRememberedSubtitleTrack(ep2Tracks, choice, "/tv/Severance/Severance.S01E02.1080p.mkv", true, 0)
		if got != 3 {
			t.Fatalf("matched external sidecar = %d, want 3 (choice=%+v)", got, choice)
		}
	})

	t.Run("ordinal fallback only applies within same scope when metadata is absent", func(t *testing.T) {
		ep1Tracks := []model.Track{
			{ID: 1, Type: model.TrackSub},
			{ID: 2, Type: model.TrackSub},
		}
		tr, ord, _ := findSubtitleTrackByID(ep1Tracks, 2)
		choice := buildSubtitleTrackChoice(tr, ord, "/tv/Ep01.mkv")

		ep2Tracks := []model.Track{
			{ID: 1, Type: model.TrackSub},
			{ID: 2, Type: model.TrackSub},
		}
		if got := matchRememberedSubtitleTrack(ep2Tracks, choice, "/tv/Ep02.mkv", true, 0); got != 2 {
			t.Fatalf("same-scope ordinal match = %d, want 2", got)
		}
		if got := matchRememberedSubtitleTrack(ep2Tracks, choice, "/other/Movie.mkv", false, 0); got != 0 {
			t.Fatalf("global fallback should not blindly pick by ordinal, got %d", got)
		}
	})

	t.Run("never cross-matches distinct languages", func(t *testing.T) {
		choice := SubtitleTrackChoice{Lang: "zh-hans", Title: "简体中文"}
		tracks := []model.Track{
			{ID: 1, Type: model.TrackSub, Lang: "fr", Title: "Français"},
			{ID: 2, Type: model.TrackSub, Lang: "es", Title: "Español"},
		}
		if got := matchRememberedSubtitleTrack(tracks, choice, "/tv/Ep02.mkv", true, 0); got != 0 {
			t.Fatalf("expected 0 when no Chinese track exists, got %d", got)
		}
	})

	t.Run("secondary match excludes primary track ID", func(t *testing.T) {
		choice := SubtitleTrackChoice{Lang: "en", Title: "english"}
		tracks := []model.Track{
			{ID: 1, Type: model.TrackSub, Lang: "en", Title: "English"},
			{ID: 2, Type: model.TrackSub, Lang: "zh", Title: "中文"},
		}
		if got := matchRememberedSubtitleTrack(tracks, choice, "/tv/Ep02.mkv", true, 1); got != 0 {
			t.Fatalf("secondary should exclude primary ID 1, got %d", got)
		}
	})
}
