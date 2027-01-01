// Surface: TV search keyboard, title completion, and the full result set.
package welcome

import (
	"strconv"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVSearchCompletion(t *testing.T) {
	t.Run("user can explicitly open the library for matches beyond the preview", func(t *testing.T) {
		// Given more results than the four-column preview includes.
		w, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, NavHome)
		lib := w.deps.Library.(*stubLibrary)
		lib.mu.Lock()
		for i := range 25 {
			id := "voyage-" + strconv.Itoa(i)
			lib.cards = append(lib.cards, MediaCard{ID: id, Title: id, Kind: MediaMovie})
		}
		lib.mu.Unlock()
		lib.notify()
		tt.Advance(time.Second)
		press(gamepad.ActionConfirm)
		tt.Type("voyage")
		tt.Advance(time.Second)
		// When browsing to the last row with a remote.
		press(gamepad.ActionUp, gamepad.ActionRight)
		for range 6 {
			press(gamepad.ActionDown)
		}
		requireTVEpisodeFocus(t, tt, "TV Search Library")
		requireTVSearchValue(t, tt, "TV Keyboard Input", "voyage")
		if w.CurrentNav() != NavHome {
			t.Fatal("browsing left Home before activating the library shortcut")
		}
		// Then only selecting the labeled action changes the page and query.
		press(gamepad.ActionConfirm)
		if w.CurrentNav() != NavAllMedia {
			t.Fatal("the explicit library shortcut did not open Library")
		}
		requireTVSearchValue(t, tt, "Search Welcome", "voyage")
	})

	t.Run("user completes a partial title and opens it with a six-button remote", func(t *testing.T) {
		// Given a partial title entered on the on-screen keyboard.
		_, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, NavHome)
		press(gamepad.ActionConfirm, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "d")
		requireTVEpisodeFocus(t, tt, "TV Key d")
		// When the user accepts the suggested title below the spacebar.
		for range 7 {
			press(gamepad.ActionDown)
		}
		requireTVEpisodeFocus(t, tt, "TV Key Complete")
		press(gamepad.ActionConfirm)
		// Then the completed title is editable, without changing the page.
		requireTVSearchValue(t, tt, "TV Keyboard Input", "Dune: Part Two")
		requireTVEpisodeFocus(t, tt, "TV Key Space")
		if _, ok := tt.Find("TV Key Complete"); ok {
			t.Fatal("an exact title should not offer to complete itself")
		}
		press(gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionConfirm)
		requireTVEpisodeFocus(t, tt, "TV Search Result Dune: Part Two")
		press(gamepad.ActionConfirm)
		if _, ok := tt.Find("Detail Hero Title"); !ok {
			t.Fatal("expected the completed movie to open")
		}
		press(gamepad.ActionBack)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "Dune: Part Two")
	})

	t.Run("user keeps the same keyboard position when a suggestion disappears", func(t *testing.T) {
		// Given an active suggestion on a 4K TV.
		_, tt, press := (tvKeyboardDevice{width: 3840, kind: gamepad.DevicePlayStation}).start(t, NavAllMedia)
		press(gamepad.ActionConfirm)
		tt.Type("du")
		tt.Advance(time.Second)
		for range 7 {
			press(gamepad.ActionDown)
		}
		requireTVEpisodeFocus(t, tt, "TV Key Complete")
		// When incoming keyboard text invalidates that suggestion.
		tt.Type("zzz")
		tt.Advance(time.Second)
		// Then the keyboard returns to the same column and remains usable.
		requireTVEpisodeFocus(t, tt, "TV Key 123")
		press(gamepad.ActionUp)
		requireTVEpisodeFocus(t, tt, "TV Key 4")
	})
}
