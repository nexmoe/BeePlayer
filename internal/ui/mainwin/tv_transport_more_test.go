// Surface: TV player transport overflow with a long list of actions.
package mainwin

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func TestTVTransportMore(t *testing.T) {
	for _, tc := range tvPlayerInputs {
		width := tc.width
		t.Run(fmt.Sprintf("user opens the overflow, cancels and selects its last action using %s at %.0fp", tc.name, width*9/16), func(t *testing.T) {
			// Given more available actions than can fit on the player controls.
			enableBigScreenForTest(t)
			w, _, _, _ := newRealSidebarTestMainWindow(t)
			reg := pluginui.NewSlotRegistry()
			var actions []string
			w.SetPluginUI(reg, nil, nil, nil, func(ev pluginui.ActionEvent) { actions = append(actions, ev.Action) })
			for i := 1; i <= 18; i++ {
				name := fmt.Sprintf("Player action %02d", i)
				if err := reg.RegisterMutation(pluginui.SlotMutation{
					ID: fmt.Sprintf("option-%d", i), PluginID: "io.beeplayer.test", SlotID: pluginui.SlotMainOSCRight, Kind: pluginui.MutationInsert,
					Placement: pluginui.Placement{Position: "before", Anchor: pluginui.AnchorMainOSCSettings, Priority: i}, OverflowPriority: i,
					Surface: pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeAction, Title: name, Action: name},
				}); err != nil {
					t.Fatal(err)
				}
			}
			tt := ui.NewTester(w.View, width, width*9/16)
			defer tt.Close()
			press := func(a gamepad.Action) string {
				t.Helper()
				tapTVPlayerControl(t, w, tt, tc.device, a)
				for _, item := range tt.AccessAll() {
					if !item.Focused {
						continue
					}
					r, full := item.Bounds, item.UnclippedBounds
					if item.Offscreen || r.W+.5 < full.W || r.H+.5 < full.H {
						t.Fatalf("focus clipped on %q: %v of %v", item.Name, r, full)
					}
					return item.Name
				}
				t.Fatal("lost focus")
				return ""
			}
			// When navigating only from the first player control with the D-pad.
			const more = "More Plugin Controls"
			at := press(gamepad.ActionDown)
			seen := make(map[string]bool)
			for i := 0; i < 24 && at != more; i++ {
				at = press(gamepad.ActionRight)
				if strings.HasPrefix(at, "Player action ") {
					seen[at] = true
				}
			}
			if at != more {
				t.Fatalf("cannot reach More, stopped at %q", at)
			}
			first := press(gamepad.ActionConfirm)
			if !strings.HasPrefix(first, "Player action ") {
				t.Fatalf("expected first overflow action, got %q", first)
			}
			if got := press(gamepad.ActionBack); got != more || len(actions) > 0 {
				t.Fatalf("Back focused %q, dispatched %v", got, actions)
			}
			// Then scrolling to the boundary and confirming fires exactly one action and restores focus.
			if got := press(gamepad.ActionConfirm); got != first {
				t.Fatalf("reopened at %q, want %q", got, first)
			}
			seen[first] = true
			last := first
			for i := 0; i < 18; i++ {
				next := press(gamepad.ActionDown)
				if next == last {
					break
				}
				if !strings.HasPrefix(next, "Player action ") || seen[next] {
					t.Fatalf("menu escaped or wrapped at %q", next)
				}
				seen[next] = true
				last = next
			}
			if len(seen) != 18 {
				t.Fatalf("only reached %d of the 18 actions across the bar and overflow", len(seen))
			}
			if got := press(gamepad.ActionConfirm); got != more || len(actions) != 1 || actions[0] != last || w.pluginOverflowOpen.Peek() {
				t.Fatalf("focused %q, actions=%v, expected %q", got, actions, last)
			}
			if len(tt.OwnedWrites())+len(tt.Untracked()) != 0 {
				t.Fatalf("reactive errors %v %v", tt.OwnedWrites(), tt.Untracked())
			}
		})
	}
}
