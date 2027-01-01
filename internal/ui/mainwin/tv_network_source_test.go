// Surface: MyGo TV playback, six-button controls for network playback.
package mainwin

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestTVNetworkSource(t *testing.T) {
	for _, width := range []float32{1280, 1920, 3840} {
		t.Run(fmt.Sprintf("user reads network statistics and changes playback sources at %.0fp", width*9/16), func(t *testing.T) {
			// Given an online movie with two available routes and a faster recommendation.
			enableBigScreenForTest(t)
			w, core, _, _ := newRealSidebarTestMainWindow(t)
			p := &stubPlaybackSourceProvider{
				choices:  []player.SourceChoice{{ID: "route-a", Label: "North CDN"}, {ID: "route-b", Label: "South CDN"}},
				active:   "North CDN",
				onSwitch: func(string) { core.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ }) },
			}
			w.sourceProvider = p
			core.Info.Update(func(s *player.Snapshot) { s.IsNetworkResource = true; s.SourceRevision++ })
			tt := ui.NewTester(w.View, width, width*9/16)
			defer tt.Close()
			tap := func(a gamepad.Action, want string) {
				t.Helper()
				// The middle size exercises native D-pad dispatch, including key-up.
				if width == 1920 {
					key := map[gamepad.Action]ui.Key{
						gamepad.ActionLeft: ui.KeyLeft, gamepad.ActionRight: ui.KeyRight,
						gamepad.ActionDown: ui.KeyDown, gamepad.ActionUp: ui.KeyUp,
						gamepad.ActionConfirm: ui.KeyEnter, gamepad.ActionBack: ui.KeyEscape,
					}
					tt.Key(0, key[a])
				} else {
					ev := gamepad.Event{Device: gamepad.DeviceSwitch, Action: a, Pressed: true}
					if !w.HandleGamepadAction(ev) {
						t.Fatalf("unhandled action %d", a)
					}
					ev.Pressed = false
					w.HandleGamepadAction(ev)
				}
				tt.Advance(250 * time.Millisecond)
				for _, it := range tt.AccessAll() {
					if !it.Focused {
						continue
					}
					r, full := it.Bounds, it.UnclippedBounds
					if (want != "" && it.Name != want) || it.Offscreen || r.W <= 0 || r.H <= 0 || r.W+.5 < full.W || r.H+.5 < full.H {
						t.Fatalf("expected %q fully visible after %d, focused %q at %+v (unclipped %+v)", want, a, it.Name, r, full)
					}
					return
				}
				t.Fatalf("no focus after %d, wanted %q", a, want)
			}

			// When moving between the header and transport, then moving right to network speed.
			play, network := i18n.T("osc.playOrPause"), i18n.T("osc.network.label")
			tap(gamepad.ActionDown, play)
			tap(gamepad.ActionUp, "")
			if !w.bigScreen.header.focused().Valid() {
				t.Fatal("could not reach the header from the transport")
			}
			tap(gamepad.ActionDown, play)
			for range 10 {
				if tt.Focused(network) {
					break
				}
				tap(gamepad.ActionRight, "")
			}
			if !tt.Focused(network) || !w.bigScreen.transport.focused().Valid() {
				t.Fatal("network rate was unreachable along the transport row")
			}
			tap(gamepad.ActionConfirm, i18n.T("osc.network.overview"))
			for _, tab := range []struct{ title, detail string }{{"quality", "rate"}, {"cache", "memory"}} {
				label := i18n.T("osc.network." + tab.title)
				tap(gamepad.ActionRight, label)
				tap(gamepad.ActionConfirm, label)
				if !tt.HasExactText(i18n.T("osc.network." + tab.detail)) {
					t.Fatalf("%s did not activate", tab.title)
				}
			}
			tap(gamepad.ActionLeft, i18n.T("osc.network.quality"))
			tap(gamepad.ActionBack, network)

			// Then the user can apply the recommendation and pin a route, each exactly once.
			source := i18n.T("sidebar.switchSource")
			tap(gamepad.ActionRight, source)
			tap(gamepad.ActionConfirm, i18n.T("playbackSource.smart")+" · North CDN")
			tap(gamepad.ActionDown, i18n.T("playbackSource.switchNow"))
			tap(gamepad.ActionConfirm, source)
			if len(p.applied) != 1 || p.applied[0].ID != "route-b" {
				t.Fatalf("recommended switches: %v", p.applied)
			}
			tap(gamepad.ActionConfirm, i18n.T("playbackSource.smart")+" · South CDN")
			tap(gamepad.ActionDown, "South CDN")
			tap(gamepad.ActionDown, "North CDN")
			tap(gamepad.ActionConfirm, source)
			if len(p.switched) != 1 || p.switched[0] != "route-a" {
				t.Fatalf("manual switches: %v", p.switched)
			}
			tap(gamepad.ActionConfirm, "North CDN")
			tap(gamepad.ActionBack, source)
			if w.anyOSCPopoverOpenPeek() || len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
				t.Fatalf("popup still open or reactive errors: %v %v", tt.Untracked(), tt.OwnedWrites())
			}
		})
	}
}
