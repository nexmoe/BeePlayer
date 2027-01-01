package welcome

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestEnglishDetailSeasonUsesLocalizedHeading(t *testing.T) {
	previous := i18n.Locale()
	t.Cleanup(func() { i18n.ApplyLocale(previous) })
	i18n.ApplyLocale("en")
	detail := &MediaDetail{
		MediaCard: MediaCard{Kind: MediaSeries, Title: "Loki"},
		Seasons:   []Season{{Number: 2, DisplayTitle: "洛基 第二季", OriginalTitle: "Loki Season 2"}},
	}
	view, _ := effectiveDetailForSeason(detail, 2)
	if view.Title != "Loki Season 2" {
		t.Errorf("English heading contains the fallback season name: %q", view.Title)
	}
	detail.Seasons[0].OriginalTitle = ""
	view, _ = effectiveDetailForSeason(detail, 2)
	if view.Title != "Loki · Season 2" {
		t.Errorf("missing English season label: %q", view.Title)
	}
}

type recommendationLocaleLibrary struct{ *stubLibrary }

func (l *recommendationLocaleLibrary) EnglishRecommendationTitle(_ context.Context, card MediaCard) string {
	if card.Title == "暗河" {
		return "Dark River"
	}
	return ""
}

func TestMediaLabelsFollowLanguage(t *testing.T) {
	t.Run("user sees special episodes and runtimes in the selected language", func(t *testing.T) {
		// Given a special episode and films of three different lengths.
		view := ui.NewTester(func() {
			ui.Text(formatContinueEpisodeLabel(0, 3))
			for _, mins := range []int{45, 60, 92} {
				ui.Text(detailFormatRuntime(time.Duration(mins) * time.Minute))
			}
		}, 800, 400)
		defer view.Close()
		defer view.SetLocale("")
		for _, tc := range []struct{ locale, episode, short, hour, long string }{
			{"ja", "スペシャル 第3話", "45分", "1時間", "1時間32分"},
			{"ko", "스페셜 3화", "45분", "1시간", "1시간 32분"},
			{"zh-Hans", "特别篇 第3集", "45分钟", "1小时", "1小时32分钟"},
			{"en", "Special E3", "45m", "1h", "1h 32m"},
		} {
			// When the user switches language without reopening the view.
			view.SetLocale(tc.locale)
			view.Frame()
			// Then the episode number and both duration units are localized.
			for _, want := range []string{tc.episode, tc.short, tc.hour, tc.long} {
				if !view.HasExactText(want) {
					t.Errorf("%s: want %q in %v", tc.locale, want, view.Texts())
				}
			}
		}
	})
}

func TestDetailCatalogMetadataFollowsLanguage(t *testing.T) {
	card := MediaCard{
		ID: "catalog:source:night", Kind: MediaSeries, SourceName: "Catalog",
		Title: "夜车 第五季", OriginalTitle: "Night Train", Year: 2025,
		Genres: []string{"剧情", "科幻", "悬疑"}, Countries: []string{"美国"},
		Subtitle: "2025 / 美国 / 剧情",
	}
	det := &MediaDetail{
		MediaCard: MediaCard{ID: "current", Kind: MediaSeries, Title: "Current Series"},
		Genres:    []string{"Drama", "科幻", "悬疑"}, Status: "全8集",
	}
	other := MediaCard{ID: "catalog:source:river", Kind: MediaSeries, Title: "暗河", OriginalTitle: "anhe", Genres: []string{"剧情"}}
	lib := &recommendationLocaleLibrary{&stubLibrary{cards: []MediaCard{card, other}, details: map[string]*MediaDetail{det.ID: det}}}
	w := New(WelcomeDeps{Library: lib})
	view := ui.NewTester(w.View(), 1320, 1200)
	defer w.Close()
	defer view.Close()
	defer view.SetLocale("")
	view.SetLocale("zh-Hans")
	w.OpenDetail(det.ID)
	view.Advance(time.Second)
	if !view.HasText("夜车 第五季") {
		t.Fatalf("Chinese recommendation missing: %v", view.Texts())
	}
	view.SetLocale("en")
	waitUntilWelcome(t, view, func() bool { return view.HasText("Dark River") }, "English title from metadata provider")
	for _, want := range []string{"Drama • Sci-Fi • Mystery", "8 episodes", "Night Train · Season 5", "United States"} {
		if !view.HasText(want) {
			t.Errorf("missing %q in %v", want, view.Texts())
		}
	}
	if view.HasText("夜车 第五季") || view.HasText("全8集") || view.HasText("美国") {
		t.Errorf("Chinese metadata remained visible: %v", view.Texts())
	}
	assertReactiveClean(t, view)
}
