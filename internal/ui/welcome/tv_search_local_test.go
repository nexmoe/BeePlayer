// Surface: TV search results in sources, settings and the active season.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVLocalSearchResults(t *testing.T) {
	const (
		down     = gamepad.ActionDown
		back     = gamepad.ActionBack
		ok       = gamepad.ActionConfirm
		keyboard = "TV Keyboard Input"
	)
	for _, page := range []struct {
		name, field, query, first, second string
		device                            gamepad.InputDeviceKind
		width                             float32
	}{
		{"sources", "Search Sources", "cinema", "TV Source Cloudflare R2", "", gamepad.DeviceRemote, 1280},
		{"settings", "Search Settings", "brightness", "TV Setting Brightness — Video", "", gamepad.DeviceSwitch, 3840},
		{"episodes", "Detail Episode Search", "115-116", "TV Episode S01E115 第115集", "TV Episode S01E116 第116集", gamepad.DeviceXbox, 1920},
	} {
		t.Run("user previews and opens "+page.name+" results without submitting the query", func(t *testing.T) {
			// Given an empty search field reached from its page with a controller.
			device := tvKeyboardDevice{width: page.width, kind: page.device}
			w, tt, press := device.start(t, page.name)
			var playing string
			w.OnOpenURL = func(url string) { playing = url }
			requireTVEpisodeFocus(t, tt, page.field)
			preview := func() {
				t.Helper()
				press(ok)
				switch page.name {
				case "settings":
					if _, found := tt.Find("TV Setting Language — General"); !found {
						t.Fatal("empty query should offer language settings")
					}
				case "sources":
					if _, found := tt.Find("TV Source Home NAS"); !found {
						t.Fatal("empty query should include Home NAS")
					}
				}
				tt.Type(page.query)
				tt.Advance(time.Second)
				editor, found := tt.AccessByRole(ui.RoleTextField, keyboard)
				hit, shown := tt.AccessNamed(page.first)
				if !found || editor.Value != page.query || !shown || hit.Offscreen || hit.Bounds.X < editor.Bounds.X+editor.Bounds.W {
					t.Fatalf("wanted %q to the right of the draft, got result %v at %v, editor at %v", page.first, shown, hit.Bounds, editor.Bounds)
				}
				if page.second != "" {
					next := findButtonUnclipped(t, tt, page.second)
					assertDIPNear(t, "episode list left edge", next.X, hit.UnclippedBounds.X, 1)
					if next.Y < hit.UnclippedBounds.Y+hit.UnclippedBounds.H {
						t.Fatalf("next episode %v should be below %v", next, hit.UnclippedBounds)
					}
				}
				if page.name == "sources" {
					if _, found := tt.Find("TV Source Home NAS"); found {
						t.Fatal("the bucket search retained an unrelated source")
					}
				}
				tt.Key(0, ui.KeyDown)
				tt.Advance(time.Second)
				requireTVEpisodeFocus(t, tt, page.first)
			}
			// When backing out from the preview, the draft and the underlying field stay independent.
			preview()
			press(back)
			requireTVSearchValue(t, tt, keyboard, page.query)
			requireTVEpisodeFocus(t, tt, "TV Key a")
			press(back)
			requireTVEpisodeFocus(t, tt, page.field)
			requireTVSearchValue(t, tt, page.field, "")
			if playing != "" {
				t.Fatal("preview started playback")
			}
			// Then confirming a live result opens the selected destination directly.
			preview()
			if page.second != "" {
				press(down)
				requireTVEpisodeFocus(t, tt, page.second)
			}
			press(ok)
			if _, found := tt.Find(keyboard); found {
				t.Fatal("selection left the keyboard open")
			}
			switch page.name {
			case "sources":
				if w.CurrentNav() != SourceNavID("src-r2") || !tt.HasExactText("Cinema") {
					t.Fatal("the selected source did not open")
				}
			case "settings":
				requireTVEpisodeFocus(t, tt, "Brightness")
			case "episodes":
				if playing != "http://127.0.0.1:9999/conan/ep0116.mkv" {
					t.Fatalf("wrong episode %q", playing)
				}
			}
		})
	}
}

func TestTVSearchCurrentSetting(t *testing.T) {
	t.Run("user opens the suggested language control on the current settings page", func(t *testing.T) {
		// Given Settings search with no query on the General page.
		device := tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}
		_, tt, press := device.start(t, NavSettings)
		press(gamepad.ActionConfirm)
		// When opening the first suggested control directly.
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		requireTVEpisodeFocus(t, tt, "TV Setting Language — General")
		press(gamepad.ActionConfirm)
		// Then Language itself is ready for use.
		requireTVEpisodeFocus(t, tt, "Language")
	})
}

func TestTVSearchContext(t *testing.T) {
	const (
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
	)
	t.Run("user searches across all connected sources by bucket name", func(t *testing.T) {
		// Given the Sources search keyboard is opened from the header search field.
		device := tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}
		_, tt, press := device.start(t, NavSources)
		press(ok)
		findUnclipped(t, tt, "TV Source Home NAS")
		// When the user enters a bucket name that belongs to Cloudflare R2.
		tt.Type("cinema")
		tt.Advance(time.Second)
		// Then the matching cloud source appears and non-matching sources are excluded.
		findUnclipped(t, tt, "TV Source Cloudflare R2")
		if _, found := tt.Find("TV Source Home NAS"); found {
			t.Fatal("non-matching source remained in results")
		}
	})
	t.Run("user sees a newly indexed episode without retyping the draft", func(t *testing.T) {
		// Given the current season has only 120 episodes.
		device := tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}
		w, tt, press := device.start(t, "episodes")
		press(ok)
		tt.Type("121")
		tt.Advance(time.Second)
		findUnclipped(t, tt, "TV Search Empty")
		// When a library refresh adds the missing episode.
		lib := w.deps.Library.(*stubLibrary)
		lib.mu.Lock()
		lib.details["s-conan"] = makeLargeSeriesFixture(121, true)
		lib.mu.Unlock()
		w.Refresh()
		// Then the existing keyboard finds episode 121 without moving focus.
		tt.Advance(time.Second)
		findUnclipped(t, tt, "TV Episode S01E121 第121集")
		requireTVSearchValue(t, tt, "TV Keyboard Input", "121")
		requireTVEpisodeFocus(t, tt, "TV Key a")
	})
	t.Run("user browses a descending season in the same order in search", func(t *testing.T) {
		// Given the active season is sorted newest first.
		device := tvKeyboardDevice{width: 3840, kind: gamepad.DeviceRemote}
		_, tt, press := device.start(t, "episodes")
		press(right, ok, left)
		requireTVEpisodeFocus(t, tt, "Detail Episode Search")
		// When opening suggestions, then entering an episode range.
		press(ok)
		findUnclipped(t, tt, "TV Episode S01E120 第120集")
		tt.Type("50-52")
		tt.Advance(time.Second)
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		// Then the newest match comes first, and Left preserves the query.
		requireTVEpisodeFocus(t, tt, "TV Episode S01E52 第52集")
		press(left)
		requireTVEpisodeFocus(t, tt, "TV Key a")
		requireTVSearchValue(t, tt, "TV Keyboard Input", "50-52")
	})
}
