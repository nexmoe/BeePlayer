// Surface: MyGo controller navigation and native keyboard routing, without a speaker.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVNavigationFeedback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		device gamepad.InputDeviceKind
		native bool
	}{
		{"remote", gamepad.DeviceRemote, false}, {"controller", gamepad.DeviceSwitch, false}, {"keyboard", gamepad.DeviceKeyboard, true},
	} {
		t.Run("user hears only completed actions on a "+tc.name, func(t *testing.T) {
			// Given the user is on the first tab and the first library category is already visible.
			w, tt := tvTabWindow(t, NavAllMedia)
			if err := tt.Focus("All Media"); err != nil {
				t.Fatal(err)
			}
			press := func(action, feedback gamepad.Action, focused string) {
				t.Helper()
				_, sound := w.routeTVInput(gamepad.Event{Device: tc.device, Action: action, Pressed: true}, tc.native)
				tt.Advance(time.Second)
				if sound != feedback || !tt.Focused(focused) {
					t.Fatalf("after %d expected focus on %q with feedback %d, got %q and %d", action, focused, feedback, w.tvFocused(w.tvScope()).key, sound)
				}
			}
			// When the user tries a boundary then deliberately switches to Movies.
			press(gamepad.ActionUp, 0, "All Media")
			press(gamepad.ActionPrevTab, 0, "All Media")
			press(gamepad.ActionConfirm, 0, "All Media")
			press(gamepad.ActionRight, gamepad.ActionRight, "Movies")
			press(gamepad.ActionConfirm, gamepad.ActionNextTab, "Movies")
			press(gamepad.ActionConfirm, 0, "Movies")
			// Then actual focus, confirmation and Back each get a single appropriate cue.
			press(gamepad.ActionDown, gamepad.ActionDown, "Library Filter")
			press(gamepad.ActionConfirm, gamepad.ActionConfirm, "Decade All")
			press(gamepad.ActionLeft, 0, "Decade All")
			press(gamepad.ActionBack, gamepad.ActionBack, "Library Filter")
			press(gamepad.ActionRight, gamepad.ActionRight, "Sort Library")
			press(gamepad.ActionConfirm, gamepad.ActionConfirm, "Recently Added")
			press(gamepad.ActionUp, 0, "Recently Added")
			press(gamepad.ActionBack, gamepad.ActionBack, "Sort Library")
			for _, ev := range []gamepad.Event{{Action: gamepad.ActionConfirm}, {Action: gamepad.ActionConfirm, Pressed: true, LongPress: true}, {Action: gamepad.ActionConfirm, Pressed: true, Repeat: true}} {
				if _, cue := w.routeTVInput(ev, tc.native); cue != 0 {
					t.Fatalf("unexpected sound %d on %v", cue, ev)
				}
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestTVSearchResultNavigation(t *testing.T) {
	t.Run("user navigates down through files and confirms the intended plugin result once", func(t *testing.T) {
		// Given local media, a matching file and a result from a provider share a search.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, h, l, s, d := makeFullFixture(t)
		calls := 0
		w := New(WelcomeDeps{Config: cfg, History: h, Library: l, Sources: s, Downloads: d,
			PluginSearchProviders: func(query string) []PluginSearchGroup {
				return []PluginSearchGroup{{PluginID: "film", Title: "Catalog", Items: []PluginSearchItem{{ID: "dune", Title: "Dune Encyclopedia", OnClick: func() { calls++ }}}}}
			},
		})
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		w.SelectNav(NavAllMedia)
		w.searchQuery.Set("Dune")
		tt.Advance(time.Second)
		if err := tt.Focus("Dune: Part Two"); err != nil {
			t.Fatal(err)
		}
		// When traversing results, each section can be reached from its neighbor.
		for _, name := range []string{"Dune.mkv", "Dune Encyclopedia"} {
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceXbox, Action: gamepad.ActionDown, Pressed: true})
			tt.Advance(time.Second)
			if !tt.Focused(name) || w.tvFocused(w.tvScope()).Shown().Empty() {
				t.Fatalf("expected %q, got %q", name, w.tvFocused(w.tvScope()).key)
			}
		}
		// Then a single confirm reaches the selected action and Up reaches the file again.
		w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceXbox, Action: gamepad.ActionConfirm, Pressed: true})
		tt.Key(0, ui.KeyUp)
		tt.Advance(time.Second)
		if calls != 1 || !tt.Focused("Dune.mkv") {
			t.Fatalf("got %d actions and focus %q", calls, w.tvFocused(w.tvScope()).key)
		}
		assertReactiveClean(t, tt)
	})
}
