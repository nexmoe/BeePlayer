// Surface: MyGo TV library, six-button controller with no native keystrokes.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Start with the library's own default focus. Jumping to a named control
// would bypass the exact route a gamepad user needs to reach it.
func libraryPad(t *testing.T, w *WelcomeWindow, tt *ui.Tester, first string) func(gamepad.Action, string) {
	t.Helper()
	check := func(want string) {
		t.Helper()
		tt.Advance(300 * time.Millisecond)
		for _, item := range tt.AccessAll() {
			if !item.Focused {
				continue
			}
			r, full := item.Bounds, item.UnclippedBounds
			if item.Name != want || item.Offscreen || r.W <= 0 || r.H <= 0 || r.W+.5 < full.W || r.H+.5 < full.H {
				t.Fatalf("wanted %q fully visible, focused %q at %+v (unclipped %+v)", want, item.Name, r, full)
			}
			return
		}
		t.Fatalf("no focused element, wanted %q", want)
	}
	tt.Advance(time.Second)
	if !w.enterTVContent() {
		t.Fatal("could not enter library")
	}
	check(first)
	return func(a gamepad.Action, want string) {
		t.Helper()
		if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: a, Pressed: true}) {
			t.Fatalf("unhandled action %d towards %q", a, want)
		}
		check(want)
	}
}

func TestTVGamepadLibrary(t *testing.T) {
	for _, width := range []float32{1280, 3840} {
		t.Run(fmt.Sprintf("user reaches search and sorting from a poster and switches categories at %.0fp", width*9/16), func(t *testing.T) {
			// Given the controller starts on the first movie.
			w, tt := tvTabWindow(t, NavAllMedia)
			tt.Resize(width, width*9/16)
			press := libraryPad(t, w, tt, "Dune: Part Two")
			// When moving across all tabs into Search, then choosing a sort and rating.
			press(gamepad.ActionUp, "Library Filter")
			press(gamepad.ActionUp, "All Media")
			for _, name := range []string{"Movies", "TV Shows", "Videos", "Search Welcome"} {
				press(gamepad.ActionRight, name)
			}
			press(gamepad.ActionConfirm, "TV Key a")
			press(gamepad.ActionBack, "Search Welcome")
			press(gamepad.ActionDown, "Library Filter")
			press(gamepad.ActionRight, "Sort Library")
			press(gamepad.ActionConfirm, "Recently Added")
			press(gamepad.ActionDown, "Release Year")
			press(gamepad.ActionConfirm, "Sort Library")
			press(gamepad.ActionLeft, "Library Filter")
			press(gamepad.ActionConfirm, "Decade All")
			press(gamepad.ActionDown, "Year All")
			press(gamepad.ActionDown, "Rating All")
			press(gamepad.ActionRight, "9+")
			press(gamepad.ActionConfirm, "9+")
			press(gamepad.ActionBack, "Library Filter")
			if w.libraryRating.Peek() != "9+" || w.librarySort.Peek() != SortYear {
				t.Fatal("rating or sort did not apply")
			}
			// Then browsing other categories clears category-specific filters but keeps the local sort.
			press(gamepad.ActionUp, "All Media")
			press(gamepad.ActionRight, "Movies")
			press(gamepad.ActionConfirm, "Movies")
			press(gamepad.ActionLeft, "All Media")
			press(gamepad.ActionConfirm, "All Media")
			if w.libraryRating.Peek() != "" || w.librarySort.Peek() != SortYear || !tt.HasExactText("Severance") {
				t.Fatal("category switch lost the sort or retained the old rating filter")
			}
			assertReactiveClean(t, tt)
		})
	}

	t.Run("user crosses a long genre row with a controller and returns from its far edge", func(t *testing.T) {
		// Given a genre row spanning several widths of the handheld screen.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		var genres []string
		for i := 1; i <= 24; i++ {
			genres = append(genres, fmt.Sprintf("Collection %02d", i))
		}
		w := New(WelcomeDeps{Library: &stubLibrary{cards: []MediaCard{{ID: "a", Kind: MediaMovie, Title: "Demo", Genres: genres, Rating: 9.5}}}})
		t.Cleanup(w.Close)
		w.SelectNav(NavAllMedia)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		press := libraryPad(t, w, tt, "Demo")
		// When selecting the last item and reopening the chooser.
		press(gamepad.ActionUp, "Library Filter")
		press(gamepad.ActionConfirm, "Genre All")
		for _, g := range genres {
			press(gamepad.ActionRight, g)
		}
		last := genres[len(genres)-1]
		press(gamepad.ActionConfirm, last)
		press(gamepad.ActionBack, "Library Filter")
		press(gamepad.ActionConfirm, last)
		if !tt.Checked(last) {
			t.Fatal("selected genre was lost")
		}
		// Then the nearest choice in a much shorter row remains reachable.
		press(gamepad.ActionDown, "Unrated")
		press(gamepad.ActionBack, "Library Filter")
		press(gamepad.ActionConfirm, last)
		assertReactiveClean(t, tt)
	})

	t.Run("user combines two plugin filters and resets the indexed guide", func(t *testing.T) {
		// Given a plugin with a multi-select channel group and no online browsing.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		guide := catalogFixtureSource("iptv", "channel")
		guide.Schema.Layout.Preset = "empty"
		guide.Schema.Catalog = nil
		guide.Browse, guide.Search = false, false
		guide.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryTabs] = []vfs.LibraryMutation{{Kind: "insert", ID: "guide", Category: "category:channel", Label: "Live guide"}}
		guide.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryFilters] = []vfs.LibraryMutation{{Kind: "insert", ID: "group", Tabs: []string{"guide"}, Label: "Channel group", Field: "filter:status", Control: "multi-select"}}
		var cards []MediaCard
		for _, name := range []string{"News", "Sport", "Films"} {
			class := guide.Schema.Classify("org.test", "iptv", "Guide", vfs.Entry{Categories: []string{"channel"}, Filters: map[string][]string{"status": {name}}})
			cards = append(cards, MediaCard{ID: name, Title: "Watch " + name, SourceID: guide.ID, Kind: MediaVideo, PluginLibrary: class})
		}
		w, f, tt := catalogFixture(t, 1280, []CatalogSource{guide}, cards)
		tt.Resize(1280, 720)
		press := libraryPad(t, w, tt, "Watch News")
		// When selecting two channels without leaving the plugin row.
		press(gamepad.ActionUp, "Library Filter")
		press(gamepad.ActionConfirm, "Channel group All")
		for _, choice := range []string{"News", "Sport"} {
			press(gamepad.ActionRight, choice)
			press(gamepad.ActionConfirm, choice)
		}
		if !tt.Checked("News") || !tt.Checked("Sport") || !tt.HasExactText("Watch News") || !tt.HasExactText("Watch Sport") || tt.HasExactText("Watch Films") {
			t.Fatal("multi-select did not apply to the indexed channels")
		}
		// Then resetting restores all channels and never requests a remote page.
		press(gamepad.ActionBack, "Library Filter")
		press(gamepad.ActionRight, "Reset Filter")
		press(gamepad.ActionConfirm, "Library Filter")
		if !tt.HasExactText("Watch Films") || len(f.requests) != 0 {
			t.Fatal("reset did not restore the local channel list")
		}
		assertReactiveClean(t, tt)
	})
}
