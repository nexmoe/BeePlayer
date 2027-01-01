// Surface: MyGo TV Home, repeated videos and horizontal shelf restoration.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVHomeVideoShelves(t *testing.T) {
	t.Run("user visits every copy of a video and returns to Spotlight with the controller", func(t *testing.T) {
		// Given a library without viewing history, Spotlight and three shelves share a video.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		lib := &stubLibrary{cards: []MediaCard{{ID: "harbor", Title: "Harbor", Kind: MediaVideo, Favorite: true}}}
		w := New(WelcomeDeps{Library: lib})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		press := func(a gamepad.Action, want string) {
			t.Helper()
			pressTVHomeKey(t, w, tt, a)
			checkTVHomeFocus(t, w, tt, want)
		}
		// When moving down from the initial focus, every shelf is reachable in order.
		checkTVHomeFocus(t, w, tt, "spotlight:harbor")
		press(gamepad.ActionDown, "video:home:recent:harbor")
		press(gamepad.ActionDown, "video:home:videos:harbor")
		press(gamepad.ActionDown, "video:home:favorites:harbor")
		// Then Up retraces the shelves and reaches Spotlight before any toolbar action.
		press(gamepad.ActionUp, "video:home:videos:harbor")
		press(gamepad.ActionUp, "video:home:recent:harbor")
		press(gamepad.ActionUp, "spotlight:harbor")
		assertReactiveClean(t, tt)
	})
}

func checkTVHomeFocus(t *testing.T, w *WelcomeWindow, tt *ui.Tester, want string) {
	t.Helper()

	// The three shelf buttons have the same accessible name. Check the row as well.
	if focused := w.tvFocused(w.tvScope()); focused.key != want {
		t.Fatalf("wanted %q, focused %q", want, focused.key)
	}
	for _, item := range tt.AccessAll() {
		if !item.Focused {
			continue
		}
		r, full := item.Bounds, item.UnclippedBounds
		if item.Offscreen || r.W <= 0 || r.H <= 0 || r.W+.5 < full.W || r.H+.5 < full.H {
			t.Fatalf("%s clipped at %+v, expected %+v", want, r, full)
		}
		return
	}
	t.Fatalf("no visible focus on %s", want)
}

func pressTVHomeKey(t *testing.T, w *WelcomeWindow, tt *ui.Tester, a gamepad.Action) {
	t.Helper()
	if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: a, Pressed: true}) {
		t.Fatalf("unhandled action %d", a)
	}
	tt.Advance(time.Second)
}

func TestTVHomeRestoresScrolledShelf(t *testing.T) {
	t.Run("user returns from the library to a fully visible poster on the far side of Home", func(t *testing.T) {
		// Given one resume card above a shelf wider than the display.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, lib, _, _ := makeFullFixture(t)
		lib.cont = lib.cont[:1]
		for i := 0; i < 14; i++ {
			lib.cards = append(lib.cards, MediaCard{ID: fmt.Sprintf("harbor-%d", i), Title: fmt.Sprintf("Harbor %d", i), Kind: MediaMovie})
		}
		w := New(WelcomeDeps{Config: cfg, Library: lib})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		press := func(a gamepad.Action) {
			t.Helper()
			pressTVHomeKey(t, w, tt, a)
		}
		const target = "poster:home:recent:harbor-6"
		press(gamepad.ActionDown)
		for i := 0; i < 10 && w.tvFocused(w.tvScope()).key != target; i++ {
			press(gamepad.ActionRight)
		}
		checkTVHomeFocus(t, w, tt, target)
		// When switching to Library using the rail, Home is removed and rebuilt on return.
		press(gamepad.ActionBack)
		press(gamepad.ActionDown)
		press(gamepad.ActionConfirm)
		if w.CurrentNav() != NavAllMedia {
			t.Fatalf("did not enter the library, got %q", w.CurrentNav())
		}
		press(gamepad.ActionBack)
		press(gamepad.ActionUp)
		press(gamepad.ActionConfirm)
		// Then the remembered poster must be visible, even after a library refresh.
		if w.CurrentNav() != NavHome {
			t.Fatalf("did not return to Home, got %q", w.CurrentNav())
		}
		checkTVHomeFocus(t, w, tt, target)
		lib.notify()
		tt.Advance(time.Second)
		checkTVHomeFocus(t, w, tt, target)
		assertReactiveClean(t, tt)
	})
}
