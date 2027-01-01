// Surface: Big-screen library search, mixed keyboard, pointer and controller input.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVKeyboardEditing(t *testing.T) {
	t.Run("user cancels a new draft and keeps the existing library filter", func(t *testing.T) {
		// Given an existing search, typed directly into Library.
		_, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, NavAllMedia)
		tt.Type("dune")
		tt.Advance(time.Second)
		requireTVSearchValue(t, tt, "Search Welcome", "dune")
		// When the viewer clears the draft and enters a different query.
		press(gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "dune")
		if err := tt.Click("TV Key Clear"); err != nil {
			t.Fatal(err)
		}
		tt.Type("severance")
		tt.Advance(time.Second)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "severance")
		findUnclipped(t, tt, "TV Search Result Severance")
		press(gamepad.ActionBack)
		// Then the previous filter and its single matching movie are still visible.
		requireTVEpisodeFocus(t, tt, "Search Welcome")
		requireTVSearchValue(t, tt, "Search Welcome", "dune")
		if !tt.HasExactText("Dune: Part Two") || tt.HasExactText("Severance") {
			t.Fatal("cancel replaced the filtered library with the live preview")
		}
	})
	t.Run("user switches controllers while typing without activating page shortcuts", func(t *testing.T) {
		// Given a draft started with the Xbox controller.
		w, tt := tvTabWindow(t, NavAllMedia)
		press := func(device gamepad.InputDeviceKind, action gamepad.Action) {
			t.Helper()
			w.HandleGamepadAction(gamepad.Event{Device: device, Action: action, Pressed: true})
			tt.Advance(time.Second)
		}
		press(gamepad.DeviceXbox, gamepad.ActionAudio)
		press(gamepad.DeviceXbox, gamepad.ActionConfirm)
		press(gamepad.DeviceXbox, gamepad.ActionConfirm)
		// When Space and Backspace are invoked with the current controller.
		press(gamepad.DeviceXbox, gamepad.ActionAudio)
		press(gamepad.DeviceSwitch, gamepad.ActionRight)
		press(gamepad.DeviceSwitch, gamepad.ActionConfirm)
		if field, ok := tt.AccessNamed("TV Keyboard Input"); !ok || field.Value != "a b" {
			t.Fatal("the space shortcut should leave the draft open with both letters")
		}
		press(gamepad.DeviceSwitch, gamepad.ActionSubtitle)
		press(gamepad.DevicePlayStation, gamepad.ActionSubtitle)
		// Then each action edits one character without opening a second search.
		if field, ok := tt.AccessNamed("TV Keyboard Input"); !ok || field.Value != "a" {
			t.Fatal("two deletions should leave the first letter")
		}
		press(gamepad.DeviceRemote, gamepad.ActionBack)
		requireTVEpisodeFocus(t, tt, "Search Welcome")
		assertReactiveClean(t, tt)
	})
	t.Run("user pastes only on request, then deletes a complete character with the remote", func(t *testing.T) {
		// Given a remote-only search and clipboard text ending with a joined emoji.
		w, tt := tvTabWindow(t, NavAllMedia)
		press := func(actions ...gamepad.Action) {
			t.Helper()
			for _, a := range actions {
				w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: a, Pressed: true})
				tt.Advance(time.Second)
			}
		}
		tt.SetClipboard("电影👩‍💻")
		press(gamepad.ActionAudio, gamepad.ActionConfirm, gamepad.ActionRight, gamepad.ActionUp)
		requireTVEpisodeFocus(t, tt, "TV Key Paste")
		if input, ok := tt.AccessNamed("TV Keyboard Input"); !ok || input.Value != "" {
			t.Fatal("opening the keyboard should leave the draft empty")
		}
		// When pasting and returning to the previous column.
		press(gamepad.ActionConfirm, gamepad.ActionDown)
		requireTVEpisodeFocus(t, tt, "TV Key b")
		if input, ok := tt.AccessNamed("TV Keyboard Input"); !ok || input.Value != "电影👩‍💻" {
			t.Fatal("paste did not insert the clipboard text")
		}
		for range 4 {
			press(gamepad.ActionRight, gamepad.ActionDown)
		}
		requireTVEpisodeFocus(t, tt, "TV Key Delete")
		// Then Backspace removes one grapheme and Back leaves the original field alone.
		press(gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "电影")
		press(gamepad.ActionBack)
		requireTVSearchValue(t, tt, "Search Welcome", "")
		requireTVEpisodeFocus(t, tt, "Search Welcome")
		assertReactiveClean(t, tt)
	})
	t.Run("user revises a title with the cursor, symbols and a physical keyboard", func(t *testing.T) {
		// Given the user starts in Library and asks to type with a controller.
		w, tt := tvTabWindow(t, NavAllMedia)
		press := func(a gamepad.Action) {
			t.Helper()
			if !w.HandleGamepadAction(gamepad.Event{Action: a, Device: gamepad.DeviceXbox, Pressed: true}) {
				t.Fatalf("unhandled controller action %v", a)
			}
			tt.Advance(time.Second)
		}
		click := func(key string) {
			t.Helper()
			if err := tt.Click("TV Key " + key); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
		}
		check := func(name, want string) {
			t.Helper()
			el, ok := tt.AccessByRole(ui.RoleTextField, name)
			if !ok || !tt.Focused(name) || el.Value != want {
				t.Fatalf("wanted focused %q containing %q, got %+v", name, want, el)
			}
		}
		press(gamepad.ActionAudio)
		press(gamepad.ActionConfirm)
		check("TV Keyboard Input", "")
		// When editing between Chinese characters, adding a number and switching to symbols.
		tt.Type("电影")
		tt.Key(0, ui.KeyLeft)
		tt.Type("Q")
		click("1")
		check("TV Keyboard Input", "电Q1影")
		click("Delete")
		click("Space")
		click("123")
		click("Left")
		click("-")
		click("Right")
		click("ABC")
		click("a")
		check("TV Keyboard Input", "电Q- a影")
		// Then clear empties only the draft and Escape returns to the original field.
		click("Clear")
		check("TV Keyboard Input", "")
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		check("Search Welcome", "")
		assertReactiveClean(t, tt)
	})
}

func TestTVSearchShortcut(t *testing.T) {
	for _, tc := range []struct {
		name, shoulder string
		pad            gamepad.InputDeviceKind
		width          float32
	}{
		{"Switch", "R", gamepad.DeviceSwitch, 1280},
		{"Xbox", "RB", gamepad.DeviceXbox, 1920},
		{"PlayStation", "R1", gamepad.DevicePlayStation, 3840},
	} {
		t.Run("user jumps between columns and resumes typing with "+tc.name, func(t *testing.T) {
			// Given a query entered on a controller, with an available shortcut.
			_, tt, press := (tvKeyboardDevice{tc.name, tc.width, tc.pad}).start(t, NavHome)
			press(gamepad.ActionConfirm, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionConfirm)
			findUnclipped(t, tt, "Glyph Button "+tc.shoulder)
			// When switching columns with the shoulders, the search stays open.
			press(gamepad.ActionNextTab)
			requireTVEpisodeFocus(t, tt, "TV Search Result Dune: Part Two")
			press(gamepad.ActionPrevTab)
			requireTVEpisodeFocus(t, tt, "TV Key d")
			press(gamepad.ActionNextTab)
			// Then typing from a result edits the same draft and changes the hints.
			tt.Type("u")
			tt.Advance(time.Second)
			requireTVSearchValue(t, tt, "TV Keyboard Input", "du")
			requireTVEpisodeFocus(t, tt, "TV Key d")
			findUnclipped(t, tt, "Glyph Button ↓")
			tt.Key(0, ui.KeyDown)
			tt.Advance(time.Second)
			requireTVEpisodeFocus(t, tt, "TV Search Result Dune: Part Two")
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			requireTVEpisodeFocus(t, tt, "TV Key d")
		})
	}
}
