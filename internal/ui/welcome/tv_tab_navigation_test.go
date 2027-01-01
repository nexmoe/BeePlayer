// Surface: MyGo big-screen window, gamepad shoulders and keyboard equivalents.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVTabNavigation(t *testing.T) {
	for _, tc := range []struct{ route, first, second string }{
		{NavAllMedia, "All Media", "Movies"},
		{NavMe, "Recents", "Favorites"},
		{"s-severance", "Season 1", "Season 2"},
	} {
		t.Run("user switches tabs inside "+tc.route+" with the shoulder buttons", func(t *testing.T) {
			// Given the first tab is active.
			w, tt := tvTabWindow(t, tc.route)
			if err := tt.Focus(tc.first); err != nil {
				t.Fatal(err)
			}
			check := func(name string) {
				t.Helper()
				tt.Advance(time.Second)
				tab, ok := tt.AccessByRole(ui.RoleTab, name)
				if !ok || !tab.Selected && !tab.Checked || !tt.Focused(name) {
					t.Fatalf("wanted %q selected and focused, route %s, focus %q", name, w.tvScope(), w.tvFocused(w.tvScope()).key)
				}
			}
			// When pressing R the page stays put and the second tab becomes active.
			w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionNextTab, Device: gamepad.DeviceSwitch, Pressed: true})
			check(tc.second)
			// Then PageUp moves back once and stops at the first tab.
			tt.Key(0, ui.KeyPageUp)
			check(tc.first)
			tt.Key(0, ui.KeyPageUp)
			check(tc.first)
			assertReactiveClean(t, tt)
		})
	}
	t.Run("user goes from a card to the active tab and reenters the same column", func(t *testing.T) {
		// Given a user browsing the second card in All Media.
		w, tt := tvTabWindow(t, NavAllMedia)
		w.enterTVContent()
		move := func(a gamepad.Action) { w.NavigateGamepadFocus(a); tt.Advance(time.Second) }
		move(gamepad.ActionRight)
		want := w.tvCard.Peek().MediaID
		if want != "s-severance" {
			t.Fatalf("expected Severance, got %q", want)
		}
		// When moving up through the collapsed filter entry to the current tab.
		move(gamepad.ActionUp)
		if got := w.tvFocused(w.tvScope()).key; got != "filter:toggle" {
			t.Fatalf("Up focused %q instead of filters", got)
		}
		move(gamepad.ActionUp)
		if !tt.Focused("All Media") {
			t.Fatal("Up missed the selected tab")
		}
		// Then moving down twice returns to the same card.
		move(gamepad.ActionDown)
		move(gamepad.ActionDown)
		if got := w.tvCard.Peek().MediaID; got != want {
			t.Fatalf("Down restored %q, wanted %q", got, want)
		}
		assertReactiveClean(t, tt)
	})
}
