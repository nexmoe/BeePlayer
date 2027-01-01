// Surface: playback preparation failures in the big-screen player.
package mainwin

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestTVPlaybackRetry(t *testing.T) {
	for _, tc := range tvPlayerInputs {
		t.Run(fmt.Sprintf("user returns from the controls and retries a failed video with %s at %.0fp", tc.name, tc.width*9/16), func(t *testing.T) {
			// Given a failed request on a running player, without forcing focus.
			enableBigScreenForTest(t)
			w, _, _, _ := newRealSidebarTestMainWindow(t)
			tt := ui.NewTester(w.View, tc.width, tc.width*9/16)
			defer tt.Close()
			press := func(a gamepad.Action) {
				t.Helper()
				tapTVPlayerControl(t, w, tt, tc.device, a)
			}
			press(gamepad.ActionDown)
			calls := 0
			_, finish := w.BeginPlaybackPreparation(func() { calls++; w.BeginPlaybackPreparation(nil) })
			defer w.CancelPlaybackPreparation()
			finish(model.ErrPlaybackSourceUnavailable)
			tt.Advance(time.Second)
			label := i18n.T("player.failure.retry")
			if !tt.Focused(label) {
				t.Fatalf("Retry did not receive focus on failure (rendered=%t)", tt.HasExactText(label))
			}
			// When visiting the transport and moving back up to the failed request.
			press(gamepad.ActionDown)
			if !w.bigScreen.transport.focused().Valid() {
				t.Fatal("could not reach playback controls")
			}
			press(gamepad.ActionUp)
			if !tt.Focused(label) {
				t.Fatal("could not return to Retry")
			}
			press(gamepad.ActionConfirm)
			// Then playback starts preparing exactly once and the old action disappears.
			if calls != 1 || !tt.HasExactText(i18n.T("player.preparing")) || tt.HasExactText(label) {
				t.Fatalf("retry count %d, texts %v", calls, tt.Texts())
			}
			if len(tt.Untracked())+len(tt.OwnedWrites()) != 0 {
				t.Fatalf("reactive errors %v %v", tt.Untracked(), tt.OwnedWrites())
			}
		})
	}
}
