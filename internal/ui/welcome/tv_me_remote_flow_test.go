// Surface: remote control paths from Home into Recents and Favorites.
package welcome

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVMeRemoteFlow(t *testing.T) {
	const (
		up      = gamepad.ActionUp
		down    = gamepad.ActionDown
		left    = gamepad.ActionLeft
		right   = gamepad.ActionRight
		confirm = gamepad.ActionConfirm
		back    = gamepad.ActionBack
	)
	for _, display := range []struct {
		width  float32
		device gamepad.InputDeviceKind
	}{
		{1280, gamepad.DeviceSwitch},
		{3840, gamepad.DeviceRemote},
	} {
		t.Run(fmt.Sprintf("user visits a favorite from recent history and returns at %.0fp", display.width*9/16), func(t *testing.T) {
			// Given a fresh Home page and in-memory history with a network stream.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, history, library, sources, downloads := makeFullFixture(t)
			// Keep the first item in Today even when running shortly after midnight.
			local := history.Search("LocalClip.mp4")[0]
			local.Date = time.Now()
			if err := history.Add(local); err != nil {
				t.Fatal(err)
			}
			w := New(WelcomeDeps{Config: cfg, History: history, Library: library, Sources: sources, Downloads: downloads})
			var playback []string
			w.OnOpenURL = func(url string) { playback = append(playback, url) }
			tt := ui.NewTester(w.View(), display.width, display.width*9/16)
			defer tt.Close()
			tt.Advance(time.Second)
			if key := w.tvFocused(w.tvScope()).key; w.CurrentNav() != NavHome || !strings.HasPrefix(key, "continue:") {
				t.Fatalf("missing initial Home focus, got %q", key)
			}
			send := func(action gamepad.Action, long bool, want string) {
				t.Helper()
				if !w.HandleGamepadAction(gamepad.Event{Action: action, Device: display.device, Pressed: true, LongPress: long}) {
					t.Fatalf("unhandled action %v targeting %q", action, want)
				}
				tt.Advance(time.Second)
				focus := w.tvFocused(w.tvScope())
				if !focus.Valid() || focus.Shown().Empty() || want != "" && !tt.Focused(want) {
					t.Fatalf("expected %q after action %v, focused %q on %q", want, action, focus.key, w.tvScope())
				}
			}
			press := func(action gamepad.Action, want string) { t.Helper(); send(action, false, want) }
			// When switching to Favorites, exploring a long-press action and cancelling it.
			press(back, "Home")
			press(down, "Library")
			press(down, "Sources")
			press(down, "Me")
			press(confirm, "LocalClip.mp4")
			press(down, "Demo Live Stream")
			press(confirm, "Demo Live Stream")
			if len(playback) != 1 || playback[0] != history.Search("Demo Live Stream")[0].URL {
				t.Fatalf("unexpected playback requests %v", playback)
			}
			press(up, "LocalClip.mp4")
			press(up, "Recents")
			press(right, "Favorites")
			if w.meTab.Peek() != MeTabRecents {
				t.Fatal("moving across tabs changed the current collection")
			}
			press(confirm, "Favorites")
			press(right, "Downloads")
			press(right, "Sort Library")
			press(confirm, "Recently Added")
			press(down, "Release Year")
			press(down, "Rating")
			press(confirm, "Sort Library")
			if w.meTab.Peek() != MeTabFavorites || w.meFavoritesSort.Peek() != SortRating {
				t.Fatal("rating sort was not applied to Favorites")
			}
			press(down, "Severance")
			send(confirm, true, "Cancel")
			press(down, "Remove from favorites")
			press(back, "More Actions Severance")
			if len(library.ListMedia(MediaAll, true)) != 1 || w.detailID.Peek() != "" {
				t.Fatal("long press or Back modified the collection or opened details")
			}
			press(left, "Severance")
			press(confirm, "")
			if w.detailID.Peek() != "s-severance" {
				t.Fatal("confirm did not open the favorite's details")
			}
			// Then Back returns to the original favorite and a recent menu affects only its selected entry.
			press(back, "Severance")
			press(up, "Favorites")
			press(left, "Recents")
			press(confirm, "Recents")
			press(down, "LocalClip.mp4")
			press(down, "Demo Live Stream")
			press(gamepad.ActionMenu, "Cancel")
			press(down, "Remove from history")
			press(back, "More Actions Demo Live Stream")
			if len(history.Entries()) != 3 {
				t.Fatal("cancelling removed a recent item")
			}
			press(left, "Demo Live Stream")
			send(confirm, true, "Cancel")
			press(down, "Remove from history")
			press(confirm, "LocalClip.mp4")
			if len(history.Entries()) != 2 || len(history.Search("Demo Live Stream")) != 0 || !tt.HasExactText("OldDoc.mkv") || len(playback) != 1 {
				t.Fatal("removal did not preserve the two local entries")
			}
			press(back, "Me")
			assertReactiveClean(t, tt)
		})
	}
}
