// Surface: opening and navigating composer menus in the player.
package agentpane_test

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestAgentMenuMotion(t *testing.T) {
	for _, tc := range []struct {
		trigger, panel, row string
		instant             bool
	}{
		{"Agent Model Selector", "Agent Model Select Popover", "Permission mode", false},
		{"Add to message", "Agent Composer Plus Menu", "Skills", false},
		{"Agent Model Selector", "Agent Model Select Popover", "Permission mode", true},
	} {
		name := "user opens and returns from " + tc.row
		if tc.instant {
			name += " without animations"
		}
		t.Run(name, func(t *testing.T) {
			// Given a player with a working composer, with motion enabled or disabled.
			cfg := sidebartest.OpenConfig(t)
			if err := cfg.Set(config.KeyDisableAnimations, tc.instant); err != nil {
				t.Fatal(err)
			}
			svc := sidebartest.NewService(t, true)
			ctrl := sidebar.New(sidebartest.NewPlayer("/movies/menu.mp4"), cfg, nil, beeui.AppActions{})
			t.Cleanup(ctrl.Close)
			ctrl.SetAgentService(svc)
			ctrl.NewAgentFreeChat()
			tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 960, 720)
			t.Cleanup(tt.Close)
			tt.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			rect := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %s: %v", label, tt.Texts())
				}
				return r
			}
			// When the menu opens and the user drills into a larger submenu.
			click(tc.trigger)
			tt.Advance(40 * time.Millisecond)
			opening := rect(tc.panel)
			tt.Advance(time.Second)
			root := rect(tc.panel)
			rootRow := rect(tc.row)
			click(tc.row)
			tt.Advance(45 * time.Millisecond)
			forward, back := rect(tc.panel), rect("Back")
			tt.Advance(time.Second)
			sub, backSettled := rect(tc.panel), rect("Back")
			click("Back")
			tt.Advance(45 * time.Millisecond)
			reverse, row := rect(tc.panel), rect(tc.row)
			tt.Advance(time.Second)
			// Then the bottom stays anchored while the pages slide in opposite directions.
			if rect(tc.panel) != root || sub.H <= root.H {
				t.Fatalf("menu did not return to its original size: %v -> %v -> %v", root, sub, rect(tc.panel))
			}
			if tc.instant {
				if opening != root || forward != sub || reverse != root || back != backSettled || row != rootRow {
					t.Fatalf("motion was disabled: %v %v %v", opening, forward, reverse)
				}
				return
			}
			if opening.W >= root.W {
				t.Errorf("menu did not scale in: %v -> %v", opening, root)
			}
			for _, mid := range []ui.Rect{forward, reverse} {
				if mid.H <= root.H || mid.H >= sub.H || math.Abs(float64((mid.Y+mid.H)-(root.Y+root.H))) > 1 {
					t.Errorf("expected intermediate height at the same anchor: %v -> %v -> %v", root, mid, sub)
				}
			}
			if back.X <= backSettled.X || row.X >= rootRow.X {
				t.Errorf("page directions: forward %v -> %v, back %v -> %v", back, backSettled, row, rootRow)
			}
		})
	}
}
