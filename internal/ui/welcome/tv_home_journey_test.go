// Surface: TV Home shelves reached from the initial focus by directional controls.
package welcome

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVHomeJourney(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		back  = gamepad.ActionBack
	)
	keys := map[gamepad.Action]ui.Key{up: ui.KeyUp, down: ui.KeyDown, left: ui.KeyLeft, right: ui.KeyRight, back: ui.KeyEscape}
	for _, screen := range []struct {
		width  float32
		device gamepad.InputDeviceKind
	}{
		{1280, gamepad.DeviceSwitch},
		{1920, gamepad.DeviceKeyboard},
		{3840, gamepad.DeviceRemote},
	} {
		for _, rankings := range []bool{false, true} {
			charts := "without charts"
			if rankings {
				charts = "with charts"
			}
			t.Run(fmt.Sprintf("user returns through each Home shelf before reaching Search %s at %.0fp", charts, screen.width*9/16), func(t *testing.T) {
				// Given the same TV feed with and without a pair of catalog charts.
				resetBigScreenPlatform(t)
				platform.SetBigScreenMode(true)
				cfg, history, library, sources, downloads := makeFullFixture(t)
				for i := range 10 {
					card := library.cards[0]
					card.ID, card.Title = fmt.Sprintf("movie-%d", i), fmt.Sprintf("Movie %d", i)
					library.cards = append(library.cards, card)
				}
				f := &fixtureCatalog{stubLibrary: library, requests: make(chan catalogCall, 32)}
				if rankings {
					f.sources = []CatalogSource{rankingSource("A")}
				}
				w := New(WelcomeDeps{Config: cfg, History: history, Library: f, Sources: sources, Downloads: downloads})
				tt := ui.NewTester(w.View(), screen.width, screen.width*9/16)
				defer tt.Close()
				defer w.Close()
				tt.Advance(time.Second)
				if rankings {
					for i := range 2 {
						call := nextCatalogCall(t, f.requests)
						call.reply <- CatalogPage{Items: []MediaCard{
							{ID: fmt.Sprintf("catalog:%d", i), SourceID: "A", Title: fmt.Sprintf("Trending %d", i)},
							{ID: fmt.Sprintf("catalog:next-%d", i), SourceID: "A", Title: fmt.Sprintf("Next %d", i)},
						}}
					}
					waitUntilWelcome(t, tt, func() bool { return tt.HasText("Next 0") && tt.HasText("Next 1") }, "charts")
					tt.Advance(time.Second)
				}
				const (
					watching = "continue:"
					posters  = "poster:home:recent:"
					movies   = "poster:home:movies:"
					series   = "poster:home:series:"
				)
				press := func(a gamepad.Action, want string) string {
					t.Helper()
					from := w.tvFocused(w.tvScope()).key
					if screen.device == gamepad.DeviceKeyboard {
						tt.Key(0, keys[a])
					} else if !w.HandleGamepadAction(gamepad.Event{Action: a, Device: screen.device, Pressed: true}) {
						t.Fatalf("unhandled %v from %s", a, from)
					}
					tt.Advance(time.Second)
					focus := w.tvFocused(w.tvScope())
					match := focus.key == want || strings.HasSuffix(want, ":") && strings.HasPrefix(focus.key, want)
					if !focus.Valid() || !match || focus.key == from || w.CurrentNav() != NavHome {
						t.Fatalf("from %q action %v expected %q, got %q on %s", from, a, want, focus.key, w.CurrentNav())
					}
					checkTVHomeFocus(t, w, tt, focus.key)
					return focus.key
				}
				// When traversing the feed in both directions without manually setting focus.
				first := w.tvFocused(w.tvScope()).key
				if !strings.HasPrefix(first, watching) {
					t.Fatalf("initial Home focus %q", first)
				}
				checkTVHomeFocus(t, w, tt, first)
				second := press(right, watching)
				lastCard := press(right, watching)
				press(right, "header:more:home:continue")
				press(left, lastCard)
				press(left, second)
				press(left, first)
				if rankings {
					chart := press(down, "ranking:")
					if !strings.HasSuffix(chart, ":0") {
						t.Fatalf("expected View All, got %q", chart)
					}
					press(right, "ranking:")
					press(left, chart)
					prefix := strings.TrimSuffix(chart, "0")
					press(down, prefix+"1")
					press(down, prefix+"2")
				}
				press(down, posters)
				// Cross the horizontal viewport, then scroll far enough to hide the top shelf.
				for range 5 {
					press(right, posters)
				}
				press(left, posters)
				press(down, movies)
				press(down, series)
				press(up, movies)
				poster := press(up, posters)
				press(back, NavHome)
				press(right, poster)
				// Then each Up visits the immediately preceding content row, never Search.
				if rankings {
					last := press(up, "ranking:")
					if !strings.HasSuffix(last, ":2") {
						t.Fatalf("expected the final preview, got %q", last)
					}
					prefix := strings.TrimSuffix(last, "2")
					press(up, prefix+"1")
					press(up, prefix+"0")
				}
				restored := press(up, watching)
				if restored == first {
					restored = press(right, watching)
				}
				action := press(up, "hero:")
				press(up, "header:search")
				press(down, action)
				press(down, restored)
				assertReactiveClean(t, tt)
			})
		}
	}
}

func TestTVHomeUnevenCharts(t *testing.T) {
	t.Run("user moves between different length charts and retraces the short column from the poster wall", func(t *testing.T) {
		// Given two charts whose previews have two and five rows.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, lib, _, _ := makeFullFixture(t)
		f := &fixtureCatalog{stubLibrary: lib, sources: []CatalogSource{rankingSource("A")}, requests: make(chan catalogCall, 8)}
		w := New(WelcomeDeps{Config: cfg, Library: f})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		for range 2 {
			call := nextCatalogCall(t, f.requests)
			n := 2
			if call.req.Category == "movies" {
				n = 5
			}
			var page CatalogPage
			for i := range n {
				name := fmt.Sprintf("Column %d entry %d", n, i+1)
				page.Items = append(page.Items, MediaCard{ID: "catalog:" + name, Title: name, SourceID: "A"})
			}
			call.reply <- page
		}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("Column 2 entry 2") && tt.HasText("Column 5 entry 5") }, "uneven charts")
		tt.Advance(time.Second)
		move := func(a gamepad.Action, key string) {
			t.Helper()
			pressTVHomeKey(t, w, tt, a)
			checkTVHomeFocus(t, w, tt, key)
		}
		// When entering the longer column, the whole preview fits in the feed.
		const short = "ranking:@catalog/A:rank:"
		const long = "ranking:@catalog/A:theaters:"
		move(gamepad.ActionDown, short+"0")
		scroll := w.scrollFor(NavHome).Y()
		move(gamepad.ActionRight, long+"0")
		for i := 1; i <= 5; i++ {
			move(gamepad.ActionDown, fmt.Sprintf("%s%d", long, i))
		}
		move(gamepad.ActionLeft, short+"2")
		assertDIPNear(t, "chart scroll position", w.scrollFor(NavHome).Y(), scroll, .05)
		// Then Down exits the short chart and Up returns to its last item.
		pressTVHomeKey(t, w, tt, gamepad.ActionDown)
		if k := w.tvFocused(w.tvScope()).key; !strings.HasPrefix(k, "poster:home:recent:") {
			t.Fatalf("short chart sent Down to %q", k)
		}
		move(gamepad.ActionUp, short+"2")
		assertReactiveClean(t, tt)
	})
}

func TestTVHomeHeldDirection(t *testing.T) {
	t.Run("user holds Up through the poster wall while focus animations are in progress", func(t *testing.T) {
		// Given a remote has just traversed three shelves on a handheld display.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, history, lib, sources, downloads := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: history, Library: lib, Sources: sources, Downloads: downloads})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		hold := func(direction gamepad.Action, rows ...string) {
			t.Helper()
			for i, prefix := range rows {
				e := gamepad.Event{Device: gamepad.DeviceRemote, Action: direction, Pressed: true, Repeat: i > 0}
				if !w.HandleGamepadAction(e) {
					t.Fatalf("direction %v rejected", direction)
				}
				tt.Advance(60 * time.Millisecond)
				if k := w.tvFocused(w.tvScope()).key; !strings.HasPrefix(k, prefix) {
					t.Fatalf("expected %s after %d steps, got %s", prefix, i+1, k)
				}
			}
		}
		hold(gamepad.ActionDown, "poster:home:recent:", "poster:home:movies:", "poster:home:series:")
		// When Up repeats faster than the focus animation.
		hold(gamepad.ActionUp, "poster:home:movies:", "poster:home:recent:", "continue:")
		// Then the content is back at the top and remains focused after settling.
		tt.Advance(time.Second)
		checkTVHomeFocus(t, w, tt, "continue:c-1")
		if y := w.scrollFor(NavHome).Y(); y != 0 {
			t.Fatalf("Continue Watching title left behind at offset %.1f", y)
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVHomeEmpty(t *testing.T) {
	t.Run("user enters an empty Home from the sidebar and returns through Search", func(t *testing.T) {
		// Given there are no sources or viewing history.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w := New(WelcomeDeps{})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		// When reopening the current destination with the remote.
		checkTVHomeFocus(t, w, tt, NavHome)
		pressTVHomeKey(t, w, tt, gamepad.ActionRight)
		checkTVHomeFocus(t, w, tt, "empty:Open File…")
		pressTVHomeKey(t, w, tt, gamepad.ActionRight)
		checkTVHomeFocus(t, w, tt, "empty:Connect Source…")
		// Then the second action remains the return point below Search.
		pressTVHomeKey(t, w, tt, gamepad.ActionUp)
		checkTVHomeFocus(t, w, tt, "header:search")
		pressTVHomeKey(t, w, tt, gamepad.ActionDown)
		checkTVHomeFocus(t, w, tt, "empty:Connect Source…")
		assertReactiveClean(t, tt)
	})
}
