// Surface: Home ranking previews and the virtual chart dialog on TV.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVHomeRankings(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	for _, tc := range []struct {
		name   string
		device gamepad.InputDeviceKind
		width  float32
	}{
		{"Switch", gamepad.DeviceSwitch, 1280}, {"remote", gamepad.DeviceRemote, 3840}, {"keyboard", gamepad.DeviceKeyboard, 1280}, {"keyboard", gamepad.DeviceKeyboard, 3840},
	} {
		t.Run(fmt.Sprintf("user browses two charts and returns from a ranked title using %s at %.0fp", tc.name, tc.width*9/16), func(t *testing.T) {
			// Given Home with two live charts following Continue Watching.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, _, lib, _, _ := makeFullFixture(t)
			f := &fixtureCatalog{stubLibrary: lib, sources: []CatalogSource{rankingSource("A")}, requests: make(chan catalogCall, 32), detailsRequested: make(chan catalogDetailCall, 32)}
			w := New(WelcomeDeps{Config: cfg, Library: f})
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), tc.width, tc.width*9/16)
			t.Cleanup(tt.Close)
			pad := gamepad.NewManager()
			t.Cleanup(pad.Subscribe(func(e gamepad.Event) { w.HandleGamepadAction(e) }))
			entries := func(prefix string, from, to int) []MediaCard {
				var out []MediaCard
				for i := from; i <= to; i++ {
					title := fmt.Sprintf("%s %02d", prefix, i)
					card := MediaCard{ID: "catalog:" + title, SourceID: "A", Kind: MediaMovie, Title: title}
					f.mu.Lock()
					f.details[card.ID] = &MediaDetail{MediaCard: card}
					f.mu.Unlock()
					out = append(out, card)
				}
				return out
			}
			tt.Advance(time.Second)
			loadPreviews := func(n int) {
				t.Helper()
				for range n {
					call := nextCatalogCall(t, f.requests)
					if call.req.Category == "movies" {
						call.reply <- CatalogPage{Items: entries("Cinema", 1, 5)}
					} else {
						call.reply <- CatalogPage{Items: entries("Trend", 1, 5), NextCursor: "p2"}
					}
				}
				waitUntilWelcome(t, tt, func() bool { return tt.HasText("Cinema 05") && tt.HasText("Trend 05") }, "two charts")
				tt.Advance(time.Second)
			}
			loadPreviews(2)
			requireFocus := func(want string) {
				t.Helper()
				for _, a := range tt.AccessAll() {
					if a.Focused {
						if a.Name != want || a.Offscreen || a.Bounds.H <= 0 || a.Bounds.W <= 0 || a.Bounds.H+1 < a.UnclippedBounds.H || a.Bounds.W+1 < a.UnclippedBounds.W {
							t.Fatalf("want %q, focused %q visible %+v full %+v", want, a.Name, a.Bounds, a.UnclippedBounds)
						}
						return
					}
				}
				t.Fatalf("no focus, want %q", want)
			}
			press := func(a gamepad.Action) {
				t.Helper()
				if tc.device == gamepad.DeviceKeyboard {
					tt.Key(0, tvDetailKeys[a])
				} else {
					pad.InjectEvent(gamepad.Event{Action: a, Device: tc.device, Pressed: true})
					pad.InjectEvent(gamepad.Event{Action: a, Device: tc.device})
				}
				tt.Advance(500 * time.Millisecond)
			}
			move := func(a gamepad.Action, want string) { t.Helper(); press(a); requireFocus(want) }
			requireFocus("Continue Severance")
			move(down, "View All Trending")
			move(ok, "Trend 01")
			move(right, "Trend 01")
			move(up, "Trend 01")
			p2 := nextCatalogCall(t, f.requests)
			if p2.req.Cursor != "p2" {
				t.Fatalf("expected second page, got %v", p2.req)
			}
			p2.reply <- CatalogPage{Items: entries("Trend", 6, 25), NextCursor: "p3"}
			waitUntilWelcome(t, tt, func() bool { return tt.HasText("Trend 06") }, "virtual chart")
			if tt.HasText("Trend 25") {
				t.Fatal("offscreen rows should be virtualized")
			}
			// Then directional scrolling triggers pagination, and Back exits only the chart.
			for i := 2; i <= 25; i++ {
				move(down, fmt.Sprintf("Trend %02d", i))
			}
			p3 := nextCatalogCall(t, f.requests)
			if p3.req.Cursor != "p3" {
				t.Fatal("expected the final chart page")
			}
			close(p3.reply)
			waitUntilWelcome(t, tt, func() bool { return tt.HasText("Retry Trending") }, "page retry")
			move(down, "Retry Trending")
			move(ok, "Trend 25")
			retry := nextCatalogCall(t, f.requests)
			if !retry.refresh || retry.req.Cursor != "p3" {
				t.Fatal("retry did not resume the failed page")
			}
			retry.reply <- CatalogPage{Items: entries("Trend", 26, 27)}
			waitUntilWelcome(t, tt, func() bool { return tt.HasText("Trend 27") }, "end of chart")
			move(down, "Trend 26")
			move(down, "Trend 27")
			move(down, "Trend 27")
			move(up, "Trend 26")
			// The full chart is the parent of Detail, even for virtual rows.
			press(ok)
			if _, found := tt.Find("Media Detail View"); !found || nextCatalogCall(t, f.detailsRequested).id != "catalog:Trend 26" {
				t.Fatal("wrong full chart title opened")
			}
			press(back)
			loadPreviews(1) // Only the other chart needs fetching.
			requireFocus("Trend 26")
			move(up, "Trend 25")
			move(back, "View All Trending")
			move(down, "Trend 01")
			move(down, "Trend 02")
			move(right, "Cinema 02")
			move(right, "Cinema 02")
			// When opening a preview item, Back restores that row and column.
			press(ok)
			if _, found := tt.Find("Media Detail View"); !found || nextCatalogCall(t, f.detailsRequested).id != "catalog:Cinema 02" {
				t.Fatal("wrong ranked title opened")
			}
			press(back)
			loadPreviews(2)
			requireFocus("Cinema 02")
			move(left, "Trend 02")
			assertReactiveClean(t, tt)
		})
	}
}
