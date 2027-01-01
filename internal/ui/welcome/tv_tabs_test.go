// Surface: MyGo TV navigation with keyboard and gamepad input.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func tvTabWindow(t *testing.T, route string) (*WelcomeWindow, *ui.Tester) {
	t.Helper()
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	cfg, history, library, sources, downloads := makeFullFixture(t)
	if route == "s-conan" {
		library.details[route] = makeLargeSeriesFixture(120, true)
	}
	w := New(WelcomeDeps{Config: cfg, History: history, Library: library, Sources: sources, Downloads: downloads})
	tt := ui.NewTester(w.View(), 1280, 720)
	t.Cleanup(tt.Close)
	if route == "s-conan" || route == "s-severance" {
		w.OpenDetail(route)
	} else {
		w.SelectNav(route)
	}
	tt.Advance(time.Second)
	return w, tt
}

func TestTVTabs(t *testing.T) {
	for _, tc := range []struct{ page, route, first, next string }{
		{"the media library", NavAllMedia, "All Media", "Movies"},
		{"Me", NavMe, "Recents", "Favorites"},
		{"a series", "s-severance", "Season 1", "Season 2"},
	} {
		t.Run("user explores "+tc.page+" with arrows before choosing "+tc.next, func(t *testing.T) {
			// Given a tab strip with an active first item.
			w, tt := tvTabWindow(t, tc.route)
			if err := tt.Focus(tc.first); err != nil {
				t.Fatalf("%v: %v", err, tt.Texts())
			}
			check := func(focused, selected string) {
				t.Helper()
				tt.Advance(time.Second)
				tab, ok := tt.AccessByRole(ui.RoleTab, selected)
				if !ok || !tab.Selected || !tt.Focused(focused) {
					t.Fatalf("expected focus on %s, selection on %s, got selected=%v checked=%v focused=%v", focused, selected, tab.Selected, tab.Checked, tt.Focused(focused))
				}
			}
			check(tc.first, tc.first)
			// When Right highlights the second tab, it must not replace the current content.
			tt.Key(0, ui.KeyRight)
			check(tc.next, tc.first)
			tt.Key(0, ui.KeyEnter)
			check(tc.next, tc.next)
			// Then the controller can go back without switching until Confirm.
			w.NavigateGamepadFocus(gamepad.ActionLeft)
			check(tc.first, tc.next)
			w.NavigateGamepadFocus(gamepad.ActionConfirm)
			check(tc.first, tc.first)
			assertReactiveClean(t, tt)
		})
	}
	t.Run("user goes down from Season 2 into its first episode without selecting another season", func(t *testing.T) {
		// Given focus starts on Season 1 of a series.
		w, tt := tvTabWindow(t, "s-severance")
		if err := tt.Focus("Season 1"); err != nil {
			t.Fatal(err)
		}
		// When the controller moves to the last season and hits the right edge.
		w.NavigateGamepadFocus(gamepad.ActionRight)
		w.NavigateGamepadFocus(gamepad.ActionRight)
		tt.Advance(time.Second)
		if !tt.Focused("Season 2") || !tt.HasText("Good News About Hell") {
			t.Fatal("season focus wrapped or changed the episode list")
		}
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Advance(time.Second)
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		// Then the second season stays active while focus enters the episode shelf.
		if !tt.Focused("S02E01 Hello, Ms. Cobel") {
			t.Fatalf("missing focused episode: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user browses episode ranges with a controller without losing focus when the page reloads", func(t *testing.T) {
		// Given the resume episode is in the second range.
		w, tt := tvTabWindow(t, "s-conan")
		if err := tt.Focus("Episode Range 51–100"); err != nil {
			t.Fatal(err)
		}
		// When the user moves left and selects the preceding range.
		w.NavigateGamepadFocus(gamepad.ActionLeft)
		tt.Advance(time.Second)
		if _, ok := tt.Find("Episode Tile S01E58"); !ok || !tt.Focused("Episode Range 1–50") {
			t.Fatal("wrong range before confirm")
		}
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Advance(time.Second)
		// Then the first page is visible and the selected range still has focus.
		if _, ok := tt.Find("Episode Tile S01E01"); !ok || !tt.Focused("Episode Range 1–50") {
			t.Fatal("lost the chosen range on page change")
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user skips an unavailable episode and returns to its season", func(t *testing.T) {
		// Given a season with a missing first episode and a playable second one.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, library, _, _ := makeFullFixture(t)
		library.details["s-severance"].Seasons[0].Episodes[0].unavailable = true
		w := New(WelcomeDeps{Config: cfg, Library: library})
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		w.OpenDetail("s-severance")
		tt.Advance(time.Second)
		if err := tt.Focus("Season 1"); err != nil {
			t.Fatal(err)
		}
		// When the user enters the episode row with Down.
		w.NavigateGamepadFocus(gamepad.ActionDown)
		tt.Advance(time.Second)
		if !tt.Focused("S01E02 Half Loop") {
			t.Fatal("the unavailable episode blocked the next playable episode")
		}
		// Then Up goes back to the active season, without changing the episode list.
		tt.Key(0, ui.KeyUp)
		tt.Advance(time.Second)
		if !tt.Focused("Season 1") || !tt.HasText("Half Loop") {
			t.Fatalf("Up did not return to the selected season: season2=%v episode=%v", tt.Focused("Season 2"), tt.Focused("S01E02 Half Loop"))
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user enters Favorites with Down and returns to its selected tab with Up", func(t *testing.T) {
		// Given Favorites has just been selected from the Me page.
		w, tt := tvTabWindow(t, NavMe)
		if err := tt.Focus("Recents"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyRight)
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		// When Down enters the list and Up returns.
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		if !tt.Focused("Severance") {
			t.Fatalf("Down did not enter Favorites: %v", tt.Texts())
		}
		w.NavigateGamepadFocus(gamepad.ActionUp)
		tt.Advance(time.Second)
		// Then the selected tab receives focus and the list stays visible.
		if !tt.Focused("Favorites") || !tt.HasText("Severance") {
			t.Fatalf("Up did not return to Favorites: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user returns to desktop navigation and arrows select tabs immediately again", func(t *testing.T) {
		// Given a TV library switched back to desktop without recreating the window.
		_, tt := tvTabWindow(t, NavAllMedia)
		platform.SetBigScreenMode(false)
		tt.Advance(time.Second)
		if err := tt.Focus("All Media"); err != nil {
			t.Fatal(err)
		}
		// When the desktop user presses Right.
		tt.Key(0, ui.KeyRight)
		tt.Advance(time.Second)
		// Then the movie list opens without pressing Enter.
		if !tt.Focused("Movies") || tt.HasText("Severance") || !tt.HasText("Dune: Part Two") {
			t.Fatalf("desktop tab behavior changed: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
}
