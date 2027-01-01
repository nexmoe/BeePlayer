// Surface: Big Screen player, remote and keyboard feedback.
package mainwin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestTVPlaybackFeedback(t *testing.T) {
	// Inspect the semantic sound sent to the mixer without opening a speaker on CI.
	fixture := func(t *testing.T) (*ui.Tester, func(gamepad.Action, gamepad.Action)) {
		t.Helper()
		enableBigScreenForTest(t)
		w, _, _, _ := newRealSidebarTestMainWindow(t)
		tt := ui.NewTester(w.View, 1280, 720)
		t.Cleanup(tt.Close)
		return tt, func(a, want gamepad.Action) {
			t.Helper()
			ev := gamepad.Event{Pressed: true, Device: gamepad.DeviceRemote, Action: a}
			handled, sound := w.routeTVInput(ev)
			if !handled || sound != want {
				t.Fatalf("action %d: handled=%v, sound=%d, want %d", a, handled, sound, want)
			}
			ev.Pressed = false
			if _, sound := w.routeTVInput(ev); sound != 0 {
				t.Fatalf("release of %d sounded", a)
			}
			tt.Frame()
		}
	}

	t.Run("user hears only real movements and menu transitions during playback", func(t *testing.T) {
		// Given the playback controls have no selected button.
		tt, tap := fixture(t)
		// When the user enters the controls, presses against the edge and toggles mute.
		tap(gamepad.ActionDown, gamepad.ActionDown)
		tap(gamepad.ActionLeft, 0)
		tap(gamepad.ActionConfirm, 0)
		tap(gamepad.ActionRight, gamepad.ActionRight)
		if !tt.Focused(i18n.T("osc.toggleMute")) {
			t.Fatal("speaker did not receive focus")
		}
		tap(gamepad.ActionConfirm, 0)
		// Then opening subtitles sounds once, an unavailable direction is quiet and Back sounds once.
		tap(gamepad.ActionSubtitle, gamepad.ActionConfirm)
		if !tt.Focused(i18n.T("common.off")) {
			t.Fatal("expected the subtitles picker")
		}
		tap(gamepad.ActionRight, 0)
		tap(gamepad.ActionBack, gamepad.ActionBack)
		if _, ok := tt.Find("Quick Settings Popover"); ok {
			t.Fatal("the subtitles picker did not close")
		}
	})

	t.Run("user seeks, cancels seeking and toggles playback without a chime", func(t *testing.T) {
		// Given a movie playing with the controls hidden.
		_, tap := fixture(t)
		tap(gamepad.ActionBack, gamepad.ActionBack)
		// When the user seeks both ways and cancels each preview.
		tap(gamepad.ActionRight, 0)
		tap(gamepad.ActionBack, 0)
		tap(gamepad.ActionSeekBack, 0)
		tap(gamepad.ActionBack, 0)
		// Then both playback shortcuts are also silent.
		tap(gamepad.ActionPlayPause, 0)
		tap(gamepad.ActionConfirm, 0)
	})

	t.Run("user holds a direction to browse controls without a stream of ticks", func(t *testing.T) {
		// Given a keyboard user has focused Play and then moved right to the speaker.
		enableBigScreenForTest(t)
		w, _, _, _ := newRealSidebarTestMainWindow(t)
		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		tt.Key(0, ui.KeyDown)
		tt.KeyPress(0, ui.KeyRight)
		if !tt.Focused(i18n.T("osc.toggleMute")) {
			t.Fatal("expected focus on the speaker")
		}
		// When auto-repeat advances one more control.
		ev := gamepad.Event{Device: gamepad.DeviceKeyboard, Action: gamepad.ActionRight, Pressed: true, Repeat: true}
		handled, sound := w.routeTVInput(ev)
		tt.KeyRelease(0, ui.KeyRight)
		// Then navigation continues quietly and a held confirmation does not change the readout.
		if !handled || sound != 0 || !tt.Focused(i18n.T("osc.toggleRemainingTime")) {
			t.Fatalf("held Right failed to move quietly: handled=%v sound=%d", handled, sound)
		}
		ev.Action, ev.Repeat, ev.LongPress = gamepad.ActionConfirm, false, true
		_, sound = w.routeTVInput(ev)
		tt.Frame()
		if sound != 0 || tt.HasExactText("-1:30") {
			t.Fatal("unexpected confirmation on long press")
		}
	})

}
