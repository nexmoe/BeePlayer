// Surface: TV search dialog, live results, and returning from a selected detail.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVSearchSplit(t *testing.T) {
	const (
		up        = gamepad.ActionUp
		down      = gamepad.ActionDown
		left      = gamepad.ActionLeft
		right     = gamepad.ActionRight
		ok        = gamepad.ActionConfirm
		back      = gamepad.ActionBack
		input     = "TV Keyboard Input"
		results   = "TV Search Results"
		dune      = "TV Search Result Dune: Part Two"
		severance = "TV Search Result Severance"
	)
	for _, device := range []tvKeyboardDevice{
		{"720p Switch", 1280, gamepad.DeviceSwitch},
		{"720p remote", 1280, gamepad.DeviceRemote},
		{"4K Xbox", 3840, gamepad.DeviceXbox},
		{"4K remote", 3840, gamepad.DeviceRemote},
	} {
		hold := func(w *WelcomeWindow, tt *ui.Tester, direction gamepad.Action) {
			w.HandleGamepadAction(gamepad.Event{Device: device.kind, Action: direction, Pressed: true})
			tt.Advance(350 * time.Millisecond)
			for range 3 {
				w.HandleGamepadAction(gamepad.Event{Device: device.kind, Action: direction, Pressed: true, Repeat: true})
				tt.Advance(100 * time.Millisecond)
			}
			w.HandleGamepadAction(gamepad.Event{Device: device.kind, Action: direction})
		}
		for _, page := range []struct{ name, route string }{{"Home", NavHome}, {"Library", NavAllMedia}} {
			suffix := " from " + page.name + " using " + device.name
			t.Run("user revises an empty search and browses both matches"+suffix, func(t *testing.T) {
				// Given a query with no local matches.
				w, tt, press := device.start(t, page.route)
				press(ok, down, down, right, right, right, right)
				key := findUnclipped(t, tt, "TV Key q")
				press(ok)
				requireTVSearchValue(t, tt, input, "q")
				requireTVEpisodeFocus(t, tt, "TV Key q")
				empty := findUnclipped(t, tt, "TV Search Empty")
				if empty.Intersect(findUnclipped(t, tt, results)).Empty() {
					t.Fatal("empty state outside results")
				}
				// When the physical keyboard replaces the draft, typing keeps focus on the keys.
				tt.Key(0, ui.KeyEnter)
				tt.Advance(400 * time.Millisecond)
				requireTVSearchValue(t, tt, input, "q")
				requireTVEpisodeFocus(t, tt, "TV Key q")
				tt.Key(0, ui.KeyBackspace)
				tt.Type("e")
				tt.Advance(400 * time.Millisecond)
				requireTVSearchValue(t, tt, input, "e")
				requireTVEpisodeFocus(t, tt, "TV Key q")
				after := findUnclipped(t, tt, "TV Key q")
				assertDIPNear(t, "keyboard X after results load", after.X, key.X, 1)
				assertDIPNear(t, "keyboard Y after results load", after.Y, key.Y, 1)
				first, second := dune, severance
				movie, series := findButtonUnclipped(t, tt, first), findButtonUnclipped(t, tt, second)
				assertDIPNear(t, "movie and series share a row", movie.Y, series.Y, 1)
				if movie.X > series.X {
					first, second = second, first
				}
				// Then Down and Enter both browse results, without submitting the draft.
				tt.Key(0, ui.KeyDown)
				tt.Advance(400 * time.Millisecond)
				requireTVEpisodeFocus(t, tt, first)
				press(up)
				requireTVEpisodeFocus(t, tt, first)
				press(right)
				requireTVEpisodeFocus(t, tt, second)
				// A held direction stops at the first poster until a fresh press crosses panes.
				hold(w, tt, left)
				requireTVEpisodeFocus(t, tt, first)
				press(left)
				requireTVEpisodeFocus(t, tt, "TV Key q")
				tt.Key(0, ui.KeyEnter)
				tt.Advance(time.Second)
				requireTVEpisodeFocus(t, tt, first)
				requireTVSearchValue(t, tt, input, "e")
				press(back, back)
				if w.CurrentNav() != page.route {
					t.Fatal("browsing results changed the original page")
				}
				requireTVSearchValue(t, tt, "Search Welcome", "")
			})
			t.Run("user opens a live result and returns to the same search"+suffix, func(t *testing.T) {
				// Given an empty search with the keyboard and results side by side.
				w, tt, press := device.start(t, page.route)
				requireTVEpisodeFocus(t, tt, "Search Welcome")
				press(ok)
				requireTVSearchValue(t, tt, input, "")
				requireTVEpisodeFocus(t, tt, "TV Key a")
				panel := findUnclipped(t, tt, results)
				last := findUnclipped(t, tt, "TV Key f")
				if panel.Empty() || last.X+last.W > panel.X+1 || panel.X+panel.W > device.width+1 || panel.Y+panel.H > device.width*9/16+1 {
					t.Fatalf("results %v must fit to the right of the keyboard ending at %v", panel, last)
				}
				// When typing one letter, matching items appear without submitting.
				press(down, down, down, right, right, right, right, ok)
				requireTVSearchValue(t, tt, input, "w")
				requireTVEpisodeFocus(t, tt, "TV Key w")
				result := findUnclipped(t, tt, dune)
				if result.Empty() || result.Intersect(panel).Empty() {
					t.Fatalf("Dune %v outside results %v", result, panel)
				}
				if _, found := tt.Find(severance); found {
					t.Fatal("Severance should not match w")
				}
				// Held movement stops at x. Only a new Right crosses the column boundary.
				hold(w, tt, right)
				requireTVEpisodeFocus(t, tt, "TV Key x")
				press(right)
				requireTVEpisodeFocus(t, tt, dune)
				press(left)
				requireTVEpisodeFocus(t, tt, "TV Key x")
				press(right, ok)
				if _, found := tt.Find("Detail Hero Title"); !found || !tt.HasExactText("Dune: Part Two") {
					t.Fatal("selected result did not open Dune detail")
				}
				// Then Back restores the selected result, the previous key, and finally the opener.
				press(back)
				requireTVSearchValue(t, tt, input, "w")
				requireTVEpisodeFocus(t, tt, dune)
				press(back)
				requireTVEpisodeFocus(t, tt, "TV Key x")
				press(back)
				requireTVEpisodeFocus(t, tt, "Search Welcome")
				requireTVSearchValue(t, tt, "Search Welcome", "")
				if w.CurrentNav() != page.route {
					t.Fatalf("closing search changed route to %s", w.CurrentNav())
				}
			})
		}
	}
}

func TestTVSearchSplitScroll(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		right = gamepad.ActionRight
		left  = gamepad.ActionLeft
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	for _, tc := range []struct {
		device tvKeyboardDevice
		route  string
	}{
		{tvKeyboardDevice{"720p Switch", 1280, gamepad.DeviceSwitch}, NavHome},
		{tvKeyboardDevice{"4K remote", 3840, gamepad.DeviceRemote}, NavAllMedia},
	} {
		t.Run("user returns to the same scrolled movie and edits the query using "+tc.device.name, func(t *testing.T) {
			// Given a poster wall with four full rows and two more movies matching q.
			w, tt, press := tc.device.start(t, tc.route)
			lib := w.deps.Library.(*stubLibrary)
			lib.mu.Lock()
			for i := 1; i <= 18; i++ {
				card := MediaCard{ID: fmt.Sprintf("quest-%02d", i), Title: fmt.Sprintf("Quest %02d", i), Kind: MediaMovie}
				if i == 18 {
					card.Title += " QR"
				}
				lib.cards = append(lib.cards, card)
				lib.details[card.ID] = &MediaDetail{MediaCard: card}
			}
			lib.mu.Unlock()
			lib.notify()
			tt.Advance(time.Second)
			press(ok, down, down, right, right, right, right, ok)
			requireTVSearchValue(t, tt, "TV Keyboard Input", "q")
			movie := func(i int) string {
				if i == 18 {
					return "TV Search Result Quest 18 QR"
				}
				return fmt.Sprintf("TV Search Result Quest %02d", i)
			}
			viewport := findUnclipped(t, tt, "TV Search Matches")
			if !findButtonUnclipped(t, tt, movie(16)).Intersect(viewport).Empty() {
				t.Fatal("movie 16 should start outside the visible wall")
			}
			first := findButtonUnclipped(t, tt, movie(1))
			prev := first
			for i := 2; i <= 4; i++ {
				r := findButtonUnclipped(t, tt, movie(i))
				assertDIPNear(t, "first row top", r.Y, first.Y, 1)
				if r.H <= r.W || r.X < prev.X+prev.W || r.X+r.W > viewport.X+viewport.W+1 {
					t.Fatalf("movie %d at %v should be a portrait poster to the right of %v in %v", i, r, prev, viewport)
				}
				prev = r
			}
			fifth := findButtonUnclipped(t, tt, movie(5))
			assertDIPNear(t, "second row left", fifth.X, first.X, 1)
			if fifth.Y < first.Y+first.H {
				t.Fatalf("movie 5 at %v overlaps the first row %v", fifth, first)
			}
			// When browsing the wall with only the remote, Right never wraps to a new row.
			press(right, right)
			requireTVEpisodeFocus(t, tt, movie(1))
			move := func(a gamepad.Action, i int) {
				t.Helper()
				press(a)
				requireTVEpisodeFocus(t, tt, movie(i))
				ring := findUnclipped(t, tt, "BigScreen Focus Ring Overlay")
				shown := ring.Intersect(viewport)
				if ring.H <= ring.W || shown.W+1 < ring.W || shown.H+1 < ring.H || ring.Intersect(findButtonUnclipped(t, tt, movie(i))).Empty() {
					t.Fatalf("movie %d focus ring %v should be fully visible in %v", i, ring, viewport)
				}
			}
			for i := 2; i <= 4; i++ {
				move(right, i)
			}
			move(right, 4)
			move(down, 8)
			for i := 7; i >= 5; i-- {
				move(left, i)
			}
			move(down, 9)
			for i := 10; i <= 12; i++ {
				move(right, i)
			}
			move(down, 16)
			before := findUnclipped(t, tt, movie(16))
			press(ok)
			if _, found := tt.Find("Detail Hero Title"); !found || !tt.HasExactText("Quest 16") {
				t.Fatal("selected movie detail did not open")
			}
			// Then Back restores the same position. Up from a short row restores the preferred column.
			press(back)
			requireTVSearchValue(t, tt, "TV Keyboard Input", "q")
			requireTVEpisodeFocus(t, tt, movie(16))
			assertDIPNear(t, "returned movie top", findUnclipped(t, tt, movie(16)).Y, before.Y, 1)
			move(right, 16)
			move(down, 18)
			move(down, 18)
			move(right, 18)
			move(up, 16)
			move(down, 18)
			move(left, 17)
			move(up, 13)
			move(up, 9)
			move(down, 13)
			move(right, 14)
			move(right, 15)
			press(back)
			requireTVEpisodeFocus(t, tt, "TV Key r")
			move(right, 15)
			move(left, 14)
			move(left, 13)
			press(left)
			requireTVEpisodeFocus(t, tt, "TV Key r")
			press(ok)
			requireTVSearchValue(t, tt, "TV Keyboard Input", "qr")
			requireTVEpisodeFocus(t, tt, "TV Key r")
			move(right, 18)
			press(back)
			requireTVEpisodeFocus(t, tt, "TV Key r")
		})
	}
}
