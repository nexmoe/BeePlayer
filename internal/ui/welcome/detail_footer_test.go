package welcome

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestDetailFooterTracksPlaybackSource(t *testing.T) {
	stream := MediaVersion{
		ID: "stream", Label: "Stream", PlayURL: "beeplayer-vfs:opaque-route",
		Path: "opaque-route", SourceID: "stream", SourceKind: SourcePlugin, SourceName: "Cinema",
	}
	filename := strings.Repeat("LongFilename", 8) + ".mkv"
	indexed := MediaVersion{
		ID: "indexed", Label: "NAS edition", PlayURL: "beeplayer-file:indexed",
		Path: "Series/" + filename, SourceID: "nas", SourceKind: SourceSMB, SourceName: "My NAS",
		Resolution: "2160p", HDRFormat: "Dolby Vision", VideoCodec: "HEVC", AudioCodec: "EAC3", Size: 2 << 30,
	}
	season := Season{
		Number: 2, AirDate: "2026-10-01",
		Episodes: []Episode{
			{ID: "one", SeasonNum: 2, EpisodeNum: 1, PlayURL: stream.PlayURL, Runtime: 24 * time.Minute, Versions: []MediaVersion{stream}},
			{ID: "two", SeasonNum: 2, EpisodeNum: 2, PlayURL: indexed.PlayURL, Runtime: 26 * time.Minute, Versions: []MediaVersion{indexed}},
		},
	}
	det := &MediaDetail{
		MediaCard: MediaCard{ID: "catalog:cinema:series", Kind: MediaSeries, Title: "Test Series", OriginalTitle: "Original Series"},
		Genres:    []string{"Drama", "Science Fiction"}, Countries: []string{"US", "JP"},
		Seasons: []Season{season},
	}
	w := &WelcomeWindow{episodeRoute: ui.NewSignal(""), detailVersion: ui.NewSignal("")}
	colors := func() studio.Colors { return studio.DarkColors }
	tt := ui.NewTester(func() {
		sizes := newVersionSizes(context.Background())
		ui.Dynamic(func() { w.renderDetailFooter(det, &season, sizes, false, false, colors) })
	}, 360, 900)
	t.Cleanup(tt.Close)
	defer tt.SetLocale("")
	tt.SetLocale("en")
	tt.Frame()

	for _, value := range []string{"Title Information", "Original Series", "2026-10-01", "United States / Japan", "S2 E1", "Cinema · Plugin", "24m"} {
		if !tt.HasExactText(value) {
			t.Errorf("automatic stream is missing %q", value)
		}
	}
	for _, label := range []string{"Section Title Title Information", "Section Title Playback Information"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("missing section title %q", label)
		}
	}
	if tt.HasText("opaque-route") || tt.HasExactText("File Name") || tt.HasExactText("2160p") {
		t.Fatal("automatic stream shows file data")
	}

	w.episodeRoute.Set(catalogChoiceKey(indexed, true))
	tt.Frame()
	for _, value := range []string{"My NAS · SMB", "NAS edition", "S2 E2", "26m", "2160p", "Dolby Vision", "HEVC", "EAC3", filename} {
		if !tt.HasExactText(value) {
			t.Errorf("indexed edition is missing %q", value)
		}
	}
	if tt.HasText("opaque-route") || tt.HasText("Cinema") || tt.HasExactText("24m") {
		t.Fatal("indexed edition shows data from the automatic stream")
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, value := range []string{"作品信息", "播放来源", "第2季 第2集", "26分钟"} {
		if !tt.HasExactText(value) {
			t.Errorf("Chinese footer is missing %q", value)
		}
	}
	if rect := findUnclipped(t, tt, filename); rect.X < 0 || rect.X+rect.W > 360 || rect.H <= 25 {
		t.Errorf("long filename does not wrap within the narrow viewport: %v", rect)
	}
	assertReactiveClean(t, tt)
}
