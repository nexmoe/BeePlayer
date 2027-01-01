// Surface: Big Screen Welcome, scrolling through Me → Recents.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVScrolledRecents(t *testing.T) {
	for _, device := range []string{"gamepad", "keyboard"} {
		t.Run("user returns through every recent item to the tab and back with a "+device, func(t *testing.T) {
			// Given the first entry has focus in a list longer than the screen.
			w, tt := tvTabWindow(t, NavMe)
			const first, second, third = "LocalClip.mp4", "Demo Live Stream", "OldDoc.mkv"
			if err := tt.Focus(first); err != nil {
				t.Fatal(err)
			}
			move := func(direction gamepad.Action, want string) {
				t.Helper()
				if device == "keyboard" {
					key := ui.KeyUp
					if direction == gamepad.ActionDown {
						key = ui.KeyDown
					}
					tt.Key(0, key)
				} else {
					w.NavigateGamepadFocus(direction)
				}
				tt.Advance(time.Second)
				if !tt.Focused(want) {
					t.Fatalf("expected focus on %q after moving through the list", want)
				}
			}
			// When the user scrolls to the third entry, the first scrolls out of view.
			move(gamepad.ActionDown, second)
			move(gamepad.ActionDown, third)
			if r, ok := tt.Find(first); ok && r.Y >= 0 {
				t.Fatalf("expected the first entry above the viewport, got %v", r)
			}
			// Then Up visits every entry before the pinned tab. Down re-enters the list.
			move(gamepad.ActionUp, second)
			move(gamepad.ActionUp, first)
			move(gamepad.ActionUp, "Recents")
			move(gamepad.ActionDown, first)
			assertReactiveClean(t, tt)
		})
	}
}
