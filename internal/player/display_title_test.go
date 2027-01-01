package player

import "testing"

func TestDisplayTitleFollowsPlayback(t *testing.T) {
	const stream = "https://example.org/hls/index.m3u8?key=private"
	s := Snapshot{CurrentURL: stream}
	for _, tc := range []struct {
		m    TrackedMedia
		want string
	}{
		{TrackedMedia{DirectStream: true, Title: "无间特警"}, "无间特警"},
		{TrackedMedia{Live: true, Title: "City TV"}, "City TV"},
		{TrackedMedia{SeriesID: "series", Subtitle: "仙逆", Title: "S01E01 · 第01集"}, "仙逆 · 第01集"},
		{TrackedMedia{SeriesID: "series", Subtitle: "Show", Title: "S02E04 · The River"}, "Show · S02E04 · The River"},
		{TrackedMedia{SeriesID: "series", Subtitle: "Show", Title: "Show · 4"}, "Show · 4"},
	} {
		s.setPlaybackTitle(stream, &tc.m)
		for _, tag := range []string{"", "index.m3u8", stream, "segment-001.ts"} {
			s.MediaTitle = tag
			if s.DisplayTitle(true) != tc.want || s.DisplayTitle(false) != tc.want || s.Title != tc.m.Title {
				t.Fatalf("title %q, playlist label %q, want %q and %q", s.DisplayTitle(true), s.Title, tc.want, tc.m.Title)
			}
		}
	}
	s.setPlaybackTitle(stream, nil)
	s.MediaTitle = stream
	if got := s.DisplayTitle(true); got != "index.m3u8" {
		t.Errorf("unexpected network fallback %q", got)
	}
	s.CurrentURL = "/tmp/film.mp4"
	s.setPlaybackTitle(s.CurrentURL, nil)
	s.MediaTitle = "Embedded Title"
	if s.DisplayTitle(true) != "Embedded Title" || s.DisplayTitle(false) != "film.mp4" {
		t.Fatal("stale title or ignored local media title preference")
	}
}
