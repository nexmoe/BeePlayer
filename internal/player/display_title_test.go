package player

import (
	"testing"

	mygoi18n "github.com/egoist/mygo/i18n"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func setTestLocale(t *testing.T, loc string) {
	t.Helper()
	prev := i18n.Locale()
	mygoi18n.SetLocaleFunc(func() string { return loc })
	t.Cleanup(func() {
		mygoi18n.SetLocaleFunc(func() string { return prev })
	})
}

func TestDisplayTitleFollowsPlayback(t *testing.T) {
	setTestLocale(t, i18n.LangEnglish)

	const stream = "https://example.org/hls/index.m3u8?key=private"
	s := Snapshot{CurrentURL: stream}
	for _, tc := range []struct {
		m    TrackedMedia
		want string
	}{
		{TrackedMedia{DirectStream: true, Title: "无间特警"}, "无间特警"},
		{TrackedMedia{Live: true, Title: "City TV"}, "City TV"},
		{TrackedMedia{SeriesID: "series", Subtitle: "仙逆", Title: "S01E01 · 第01集"}, "仙逆 · S01E01"},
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

func TestDisplayTitleLocalizedSeasonEpisode(t *testing.T) {
	const stream = "https://example.org/hls/index.m3u8"
	cases := []struct {
		locale string
		media  TrackedMedia
		want   string
	}{
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "怪奇物语", Title: "S01E01 · 第01集"},
			want:   "怪奇物语 · 第1季 第1集",
		},
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "怪奇物语", Title: "S02E05 · 第05集"},
			want:   "怪奇物语 · 第2季 第5集",
		},
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "怪奇物语", Title: "S01E01 · Chapter One"},
			want:   "怪奇物语 · 第1季 第1集 · Chapter One",
		},
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "十三邀", Title: "S09E01 · 第01期"},
			want:   "十三邀 · 第9季 第1期",
		},
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "赛博朋克", Title: "S00E03 · OVA"},
			want:   "赛博朋克 · 特别篇 第3集 · OVA",
		},
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "怪奇物语", Title: "S02E00 · 预告"},
			want:   "怪奇物语 · 第2季 · 预告",
		},
		{
			locale: i18n.LangChineseSimplified,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "名侦探柯南", Title: "S01E1243 · 第1243集"},
			want:   "名侦探柯南 · 第1季 第1243集",
		},
		{
			locale: i18n.LangEnglish,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "Stranger Things", Title: "S01E01 · Episode 1"},
			want:   "Stranger Things · S01E01",
		},
		{
			locale: i18n.LangEnglish,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "Stranger Things", Title: "S00E03 · OVA"},
			want:   "Stranger Things · Special E3 · OVA",
		},
		{
			locale: i18n.LangJapanese,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "ストレンジャー・シングス", Title: "S01E01 · 第1話"},
			want:   "ストレンジャー・シングス · S1 第1話",
		},
		{
			locale: i18n.LangKorean,
			media:  TrackedMedia{SeriesID: "series", Subtitle: "기묘한 이야기", Title: "S02E03 · 3화"},
			want:   "기묘한 이야기 · 시즌 2 3화",
		},
	}

	for _, tc := range cases {
		t.Run(tc.locale+"/"+tc.media.Title, func(t *testing.T) {
			setTestLocale(t, tc.locale)
			s := Snapshot{CurrentURL: stream}
			s.setPlaybackTitle(stream, &tc.media)
			if got := s.DisplayTitle(true); got != tc.want {
				t.Errorf("locale=%s media=%+v DisplayTitle = %q, want %q", tc.locale, tc.media, got, tc.want)
			}
			if s.Title != tc.media.Title {
				t.Errorf("locale=%s Title = %q, want canonical %q", tc.locale, s.Title, tc.media.Title)
			}
		})
	}
}
