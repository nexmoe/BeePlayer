// Surface: MyGo library and source onboarding with an empty account.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVEmptyLibrary(t *testing.T) {
	t.Run("user enters the empty Videos page, returns to its tab and opens Sources with the controller", func(t *testing.T) {
		// Given the library has no sources and the desktop button is visible.
		resetBigScreenPlatform(t)
		w := New(WelcomeDeps{})
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		w.SelectNav(NavAllMedia)
		tt.Advance(time.Second)
		cardAction := func(name string) ui.AccessInfo {
			t.Helper()
			card := findUnclipped(t, tt, name)
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton && a.Name == "Add Source" && !a.Offscreen && card.Contains(a.Bounds.Center()) {
					return a
				}
			}
			t.Fatalf("missing Add Source in %s", name)
			return ui.AccessInfo{}
		}
		desktop := cardAction("Library Empty Card")
		platform.SetBigScreenMode(true)
		tt.Advance(time.Second)
		if err := tt.Focus("All Media"); err != nil {
			t.Fatal(err)
		}
		// When the controller pages across to Videos, then moves into the empty panel.
		for range 3 {
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: gamepad.ActionNextTab, Pressed: true})
			tt.Advance(time.Second)
		}
		if !tt.Focused("Videos") {
			t.Fatal("should reach the Videos tab before moving down")
		}
		w.NavigateGamepadFocus(gamepad.ActionDown)
		tt.Advance(time.Second)
		btn := cardAction("Library Empty Card")
		if !btn.Focused || btn.Bounds.H < 44 || btn.Bounds.H < desktop.Bounds.H*1.35 || btn.Bounds != btn.UnclippedBounds {
			t.Fatalf("expected large, fully visible, focused Add Source in the empty panel, got %+v (desktop %+v)", btn.Bounds, desktop.Bounds)
		}
		// Then Up restores Videos, Down reaches the same button, and Confirm opens Sources.
		tt.Key(0, ui.KeyUp)
		tt.Advance(time.Second)
		if !tt.Focused("Videos") {
			t.Fatal("Up did not return to Videos")
		}
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Advance(time.Second)
		if _, ok := tt.Find("Welcome Sources Hub"); !ok {
			t.Fatal("Confirm did not open Sources")
		}
		if source := cardAction("Sources Page Intro"); source.Bounds.H < 44 || source.Bounds != source.UnclippedBounds {
			t.Errorf("source action is too small or clipped: %+v", source.Bounds)
		}
		assertReactiveClean(t, tt)
	})
}
