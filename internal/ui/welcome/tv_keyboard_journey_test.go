// Surface: TV search fields, on-screen keyboard and physical keyboard hand-off.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type tvKeyboardDevice struct {
	name  string
	width float32
	kind  gamepad.InputDeviceKind
}

func requireTVSearchValue(t *testing.T, tt *ui.Tester, name, want string) {
	t.Helper()
	field, found := tt.AccessByRole(ui.RoleTextField, name)
	if !found || field.Value != want {
		t.Fatalf("expected %q value %q, got %q (present %v)", name, want, field.Value, found)
	}
}

func (device tvKeyboardDevice) start(t *testing.T, route string) (*WelcomeWindow, *ui.Tester, func(...gamepad.Action)) {
	t.Helper()
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	w, _, _ := newEmbeddedSettingsFixture(t)
	t.Cleanup(w.Close)
	if route == "episodes" {
		w.deps.Library.(*stubLibrary).details["s-conan"] = makeLargeSeriesFixture(120, true)
	}
	tt := ui.NewTester(w.View(), device.width, device.width*9/16)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { assertReactiveClean(t, tt) })
	pad := gamepad.NewManager()
	t.Cleanup(pad.Subscribe(func(ev gamepad.Event) { w.HandleGamepadAction(ev) }))
	press := func(actions ...gamepad.Action) {
		for _, action := range actions {
			pad.InjectEvent(gamepad.Event{Device: device.kind, Action: action, Pressed: true})
			pad.InjectEvent(gamepad.Event{Device: device.kind, Action: action})
			tt.Advance(400 * time.Millisecond)
		}
	}
	tt.Advance(time.Second)
	switch route {
	case NavHome:
		press(up, up)
	case NavAllMedia:
		press(back, down, ok, up, up, right, right, right, right)
	case NavSources:
		press(back, down, down, ok, up)
	case NavSettings:
		press(back, down, down, down, down, down, ok, up)
	case "episodes":
		w.OpenDetail("s-conan")
		tt.Advance(time.Second)
		enterTVEpisodeToolbar(t, tt, press)
	}
	return w, tt, press
}

func TestTVKeyboardJourney(t *testing.T) {
	const (
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
		input = "TV Keyboard Input"
	)
	for _, device := range []tvKeyboardDevice{
		{"720p Switch", 1280, gamepad.DeviceSwitch},
		{"1080p Xbox", 1920, gamepad.DeviceXbox},
		{"4K remote", 3840, gamepad.DeviceRemote},
		{"4K PlayStation", 3840, gamepad.DevicePlayStation},
	} {
		for _, page := range []struct{ name, route, field, query, result string }{
			{"Home", NavHome, "Search Welcome", "dune", "TV Search Result Dune: Part Two"},
			{"Library", NavAllMedia, "Search Welcome", "dune", "TV Search Result Dune: Part Two"},
			{"Sources", NavSources, "Search Sources", "cloud", "TV Source Cloudflare R2"},
			{"Settings", NavSettings, "Search Settings", "brightness", "TV Setting Brightness — Video"},
			{"Episodes", "episodes", "Detail Episode Search", "115", "TV Episode S01E115 第115集"},
		} {
			t.Run("user revises an empty "+page.name+" search and returns from a live match using "+device.name, func(t *testing.T) {
				// Given an empty search field reached from its page with the controller.
				w, tt, press := device.start(t, page.route)
				requireTVEpisodeFocus(t, tt, page.field)
				before := w.CurrentNav()
				requireTVSearchValue(t, tt, page.field, "")
				press(ok)
				requireTVSearchValue(t, tt, input, "")
				requireTVEpisodeFocus(t, tt, "TV Key a")
				if _, found := tt.Find("TV Key Done"); found {
					t.Fatal("live search should not require a second submission")
				}
				// When no results match, shortcuts and Enter must leave the user editing.
				press(down, down, down, down, right, ok, ok, ok, ok)
				findUnclipped(t, tt, "TV Search Empty")
				for _, shortcut := range []gamepad.Action{gamepad.ActionMenu, gamepad.ActionNextTab, gamepad.ActionPrevTab} {
					press(shortcut)
					requireTVSearchValue(t, tt, input, "zzzz")
					requireTVEpisodeFocus(t, tt, "TV Key z")
					if w.CurrentNav() != before {
						t.Fatalf("shortcut %v changed %s to %s", shortcut, before, w.CurrentNav())
					}
				}
				tt.Key(0, ui.KeyEnter)
				tt.Advance(time.Second)
				requireTVEpisodeFocus(t, tt, "TV Key z")
				requireTVSearchValue(t, tt, input, "zzzz")
				press(back)
				requireTVEpisodeFocus(t, tt, page.field)
				requireTVSearchValue(t, tt, page.field, "")

				// Then a fresh search reaches a match without submitting a page filter.
				press(ok)
				requireTVSearchValue(t, tt, input, "")
				tt.Type(page.query)
				tt.Advance(time.Second)
				findUnclipped(t, tt, page.result)
				requireTVEpisodeFocus(t, tt, "TV Key a")
				tt.Key(0, ui.KeyEnter)
				tt.Advance(time.Second)
				requireTVEpisodeFocus(t, tt, page.result)
				requireTVSearchValue(t, tt, input, page.query)
				press(left)
				requireTVEpisodeFocus(t, tt, "TV Key a")
				press(back)
				requireTVEpisodeFocus(t, tt, page.field)
				requireTVSearchValue(t, tt, page.field, "")
				if w.CurrentNav() != before {
					t.Fatalf("editing or browsing changed %s to %s", before, w.CurrentNav())
				}
			})
		}
		t.Run("user holds a direction and edits only the draft using "+device.name, func(t *testing.T) {
			// Given a search draft that starts with the first key.
			w, tt, press := device.start(t, NavHome)
			press(ok, ok)
			requireTVSearchValue(t, tt, input, "a")
			// When holding right past the final letter, the selection stays in the row.
			for i := 0; i < 12; i++ {
				w.HandleGamepadAction(gamepad.Event{Device: device.kind, Action: right, Pressed: true, Repeat: i > 0})
				tt.Advance(100 * time.Millisecond)
			}
			w.HandleGamepadAction(gamepad.Event{Device: device.kind, Action: right})
			requireTVEpisodeFocus(t, tt, "TV Key f")
			press(ok, down, down, down, down)
			requireTVEpisodeFocus(t, tt, "TV Key Delete")
			requireTVSearchValue(t, tt, input, "af")
			// Then deleting one character keeps the first, and Back leaves Home unchanged.
			press(ok)
			requireTVSearchValue(t, tt, input, "a")
			press(back)
			requireTVEpisodeFocus(t, tt, "Search Welcome")
			requireTVSearchValue(t, tt, "Search Welcome", "")
		})
		t.Run("user switches to a physical keyboard during a search using "+device.name, func(t *testing.T) {
			// Given a remote search draft and a physical keyboard.
			w, tt, press := device.start(t, NavSources)
			press(ok)
			tt.Type("中文")
			tt.Advance(time.Second)
			requireTVSearchValue(t, tt, input, "中文")
			// When Escape discards one draft and Enter focuses the next match.
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			requireTVSearchValue(t, tt, "Search Sources", "")
			press(ok)
			tt.Type("Cloud")
			tt.Key(0, ui.KeyEnter)
			tt.Advance(time.Second)
			requireTVEpisodeFocus(t, tt, "TV Source Cloudflare R2")
			requireTVSearchValue(t, tt, input, "Cloud")
			if _, found := tt.Find("TV Source Home NAS"); found || w.CurrentNav() != NavSources {
				t.Fatal("browsing the live match should stay within filtered sources")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			requireTVEpisodeFocus(t, tt, "TV Key a")
			// Then physical typing still edits the original field directly, including cursor movement.
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			requireTVEpisodeFocus(t, tt, "Search Sources")
			requireTVSearchValue(t, tt, "Search Sources", "")
			tt.Type("HM")
			tt.Key(0, ui.KeyLeft)
			tt.Type("o")
			tt.Advance(time.Second)
			requireTVSearchValue(t, tt, "Search Sources", "HoM")
			if !tt.HasExactText("Home NAS") || tt.HasExactText("Cloudflare R2") {
				t.Fatal("typing directly did not filter the source list")
			}
		})
	}
}

func TestTVKeyboardSixButtons(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
		input = "TV Keyboard Input"
	)
	t.Run("user chooses an episode by number and returns to the same key using a 720p remote", func(t *testing.T) {
		// Given a season with more than a hundred episodes.
		_, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, "episodes")
		press(ok)
		requireTVEpisodeFocus(t, tt, "TV Key a")
		// When the viewer enters 115 without opening a separate number pad.
		press(down, down, down, down, right, right)
		requireTVEpisodeFocus(t, tt, "TV Key 1")
		press(ok, ok, down, left, ok)
		requireTVSearchValue(t, tt, input, "115")
		press(down, right, right, right)
		requireTVEpisodeFocus(t, tt, "TV Key Results")
		press(ok)
		// Then the exact episode is selected. Back restores Results before leaving search.
		requireTVEpisodeFocus(t, tt, "TV Episode S01E115 第115集")
		press(back)
		requireTVEpisodeFocus(t, tt, "TV Key Results")
		requireTVSearchValue(t, tt, input, "115")
		press(left, ok)
		requireTVEpisodeFocus(t, tt, "TV Key Clear")
		requireTVSearchValue(t, tt, input, "")
		press(back)
		requireTVEpisodeFocus(t, tt, "Detail Episode Search")
	})
	t.Run("user keeps the previous digit column across Space and switches symbols using a 4K remote", func(t *testing.T) {
		// Given a wide spacebar beneath digits 6 and 7.
		_, tt, press := (tvKeyboardDevice{width: 3840, kind: gamepad.DeviceRemote}).start(t, NavAllMedia)
		press(ok, down, down, down, down, down, right, right)
		// When entering digits on both sides of the spacebar.
		for _, key := range []string{"6", "7"} {
			requireTVEpisodeFocus(t, tt, "TV Key "+key)
			press(ok, down)
			requireTVEpisodeFocus(t, tt, "TV Key Space")
			press(ok, up)
			requireTVEpisodeFocus(t, tt, "TV Key "+key)
			press(right)
		}
		requireTVSearchValue(t, tt, input, "6 7 ")
		press(down, left, left, ok)
		requireTVSearchValue(t, tt, input, "6 7 0")
		press(left, ok)
		requireTVEpisodeFocus(t, tt, "TV Key ABC")
		// Then a hyphen can be entered, and the same key switches back to letters.
		press(up, up, up, up, up, up)
		requireTVEpisodeFocus(t, tt, "TV Key -")
		press(ok, down, down, down, down, down, down, ok)
		requireTVEpisodeFocus(t, tt, "TV Key 123")
		press(up, up, up, up, up, up, ok)
		requireTVSearchValue(t, tt, input, "6 7 0-a")
		press(back)
		requireTVEpisodeFocus(t, tt, "Search Welcome")
	})
	t.Run("user sees the remote right arrow only where it reaches results", func(t *testing.T) {
		// Given a live query typed using the TV remote.
		_, tt, press := (tvKeyboardDevice{width: 1920, kind: gamepad.DeviceRemote}).start(t, NavHome)
		press(ok, right, right, right, ok)
		requireTVSearchValue(t, tt, input, "d")
		if _, shown := tt.Find("Glyph Button →"); shown {
			t.Fatal("Right on d moves to e, it cannot enter results")
		}
		// When the last letter is focused, Right now means browse.
		press(right, right)
		requireTVEpisodeFocus(t, tt, "TV Key f")
		findUnclipped(t, tt, "Glyph Button →")
		press(right)
		// Then it takes just one press to focus the first movie and Left returns to f.
		requireTVEpisodeFocus(t, tt, "TV Search Result Dune: Part Two")
		press(left)
		requireTVEpisodeFocus(t, tt, "TV Key f")
	})
}
