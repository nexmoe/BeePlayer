// Surface: TV Home chart focus during a library refresh.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVHomeRankingRefresh(t *testing.T) {
	const trending, theaters = "View All Trending", "View All In theaters"
	for _, tc := range []struct {
		name     string
		count    int
		moveAway bool
		want     string
	}{
		{"user keeps the same rank", 2, false, "Cinema 2"},
		{"user can enter a shortened chart", 1, false, theaters},
		{"user moves to another chart while waiting", 2, true, trending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given two charts with focus on the second item in the second column.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, _, lib, _, _ := makeFullFixture(t)
			movies := []MediaCard{
				{ID: "catalog:one", SourceID: "A", Title: "Cinema 1", Kind: MediaMovie},
				{ID: "catalog:two", SourceID: "A", Title: "Cinema 2", Kind: MediaMovie},
			}
			lib.details[movies[1].ID] = &MediaDetail{MediaCard: movies[1]}
			f := &fixtureCatalog{stubLibrary: lib, sources: []CatalogSource{rankingSource("A")}, requests: make(chan catalogCall, 4), detailsRequested: make(chan catalogDetailCall, 1)}
			w := New(WelcomeDeps{Config: cfg, Library: f})
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), 3840, 2160)
			t.Cleanup(tt.Close)
			tt.Advance(time.Second)
			load := func(count int) {
				t.Helper()
				for range 2 {
					c := nextCatalogCall(t, f.requests)
					items := []MediaCard{{ID: "catalog:trend", SourceID: "A", Title: "Trend 1"}}
					if c.req.Category == "movies" {
						items = movies[:count]
					}
					c.reply <- CatalogPage{Items: items}
				}
				waitUntilWelcome(t, tt, func() bool { return tt.HasText("Trend 1") && tt.HasText("Cinema 1") }, "chart previews")
				tt.Advance(time.Second)
			}
			focus := func(want string) {
				t.Helper()
				if !tt.Focused(want) {
					t.Fatalf("expected focus on %q, got %q", want, w.tvFocused(w.tvScope()).key)
				}
			}
			press := func(key ui.Key, want string) {
				t.Helper()
				tt.Key(0, key)
				tt.Advance(time.Second)
				focus(want)
			}
			load(2)
			press(ui.KeyDown, trending)
			press(ui.KeyRight, theaters)
			press(ui.KeyDown, "Cinema 1")
			press(ui.KeyDown, "Cinema 2")
			tt.Key(0, ui.KeyEnter)
			waitUntilWelcome(t, tt, func() bool { _, ok := tt.Find("Media Detail View"); return ok }, "movie detail")
			press(ui.KeyEscape, theaters)
			load(2)
			focus("Cinema 2")

			// When the library refresh remounts the charts, keep focus on the original heading.
			f.notify()
			tt.Advance(time.Second)
			focus(theaters)
			if tc.moveAway {
				press(ui.KeyLeft, trending)
			}
			// Then restore only an existing rank, and respect any intervening navigation.
			load(tc.count)
			focus(tc.want)
			if tc.count == 1 {
				press(ui.KeyDown, "Cinema 1")
			}
			assertReactiveClean(t, tt)
		})
	}
}
