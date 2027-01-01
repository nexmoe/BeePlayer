// Surface: embedded MyGo settings and the source browser with a six-key remote.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVSettingsAndBrowser(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	keys := map[gamepad.Action]ui.Key{up: ui.KeyUp, down: ui.KeyDown, left: ui.KeyLeft, right: ui.KeyRight, ok: ui.KeyEnter, back: ui.KeyEscape}
	for _, device := range []struct {
		name       string
		controller bool
		width      float32
	}{
		{"Switch", true, 1280}, {"keyboard", false, 1280}, {"TV remote", true, 3840}, {"4K keyboard", false, 3840},
	} {
		run := func(t *testing.T) (*WelcomeWindow, *ui.Tester, func(gamepad.Action, string)) {
			t.Helper()
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			w, _, _ := newEmbeddedSettingsFixture(t)
			tt := ui.NewTester(w.View(), device.width, device.width*9/16)
			t.Cleanup(tt.Close)
			tt.Advance(time.Second)
			press := func(action gamepad.Action, want string) {
				t.Helper()
				if device.controller {
					dev := gamepad.DeviceSwitch
					if device.width > 1280 {
						dev = gamepad.DeviceRemote
					}
					if !w.HandleGamepadAction(gamepad.Event{Action: action, Device: dev, Pressed: true}) {
						t.Fatalf("unhandled action %v targeting %q", action, want)
					}
				} else {
					tt.Key(0, keys[action])
				}
				tt.Advance(time.Second)
				if want == "" {
					return
				}
				for _, item := range tt.AccessAll() {
					if item.Focused {
						if item.Name != want {
							t.Fatalf("expected %q, focused %q with key %s", want, item.Name, w.tvFocused(w.tvScope()).key)
						}
						if item.Bounds.W <= 0 || item.Bounds.H <= 0 {
							t.Fatalf("%q is offscreen", want)
						}
						if hints, ok := tt.Find("Input Glyph Legend Bar"); ok && !item.Bounds.Intersect(hints).Empty() {
							t.Fatalf("%q at %v is behind the controller hints at %v", want, item.Bounds, hints)
						}
						return
					}
				}
				t.Fatalf("no focus after action %v, want %q", action, want)
			}
			press(back, "Home")
			press(down, "Library")
			press(down, "Sources")
			return w, tt, press
		}
		settings := func(t *testing.T) (*WelcomeWindow, *ui.Tester, func(gamepad.Action, string)) {
			t.Helper()
			w, tt, press := run(t)
			press(down, "Me")
			press(down, "Exit Big Screen")
			press(down, "Settings…")
			press(ok, "General")
			return w, tt, press
		}
		t.Run("user navigates dropdowns and adjusts brightness on "+device.name, func(t *testing.T) {
			// Given the embedded Video page opened from the main sidebar.
			w, tt, press := settings(t)
			press(down, "Library")
			press(down, "Playback")
			press(down, "Video")
			press(right, "Hardware decoder")
			// When the user confirms the dropdown then backs out, Down should move to the next setting.
			press(ok, "")
			if w.activeTVMenu() == nil {
				t.Fatal("confirm did not open the decoder dropdown")
			}
			press(down, "Auto (Copy)")
			press(up, "Auto")
			press(back, "Hardware decoder")
			for _, name := range []string{"Deinterlace", "Enable Live Text", "Crop", "Rotation", "Flip horizontal", "Flip vertical", "Contrast", "Brightness"} {
				press(down, name)
			}
			before := w.deps.Config.Int(config.KeyVideoBrightness)
			press(right, "Brightness")
			if w.deps.Config.Int(config.KeyVideoBrightness) != before+1 {
				t.Fatal("Right did not increase brightness by one step")
			}
			press(left, "Brightness")
			// Then the setting is restored, all five sliders are reachable, and Back returns to Video.
			if w.deps.Config.Int(config.KeyVideoBrightness) != before {
				t.Fatal("Left did not restore brightness")
			}
			press(down, "Saturation")
			press(down, "Gamma")
			press(down, "Hue")
			press(down, "Reset Equalizer")
			press(up, "Hue")
			press(back, "Video")
			assertReactiveClean(t, tt)
		})
		t.Run("user searches for a video setting on "+device.name, func(t *testing.T) {
			// Given the first Settings category.
			_, tt, press := settings(t)
			checkHeader := func() {
				t.Helper()
				home := findUnclipped(t, tt, "Sidebar Icon "+NavHome)
				for _, label := range []string{"Search Settings", "Settings Page Title"} {
					r := findUnclipped(t, tt, label)
					assertDIPNear(t, label+" center Y", r.Y+r.H/2, home.Y+home.H/2, .5)
				}
			}
			checkHeader()
			// When entering search, typing and backing out of results.
			press(up, "Search Settings")
			checkHeader()
			press(down, "General")
			press(up, "Search Settings")
			typeQuery := func() { tt.Type("Brightness"); tt.Advance(time.Second) }
			typeQuery()
			press(down, "Brightness — Video")
			press(up, "Search Settings")
			press(down, "Brightness — Video")
			press(left, "Search Settings")
			press(down, "Brightness — Video")
			press(back, "Search Settings")
			if _, found := tt.Find("Settings Search Results Card"); found {
				t.Fatal("Back did not clear query")
			}
			// Then confirming a result focuses the corresponding control.
			typeQuery()
			press(down, "Brightness — Video")
			press(ok, "Brightness")
			press(back, "Video")
			assertReactiveClean(t, tt)
		})
		t.Run("user follows breadcrumbs and closes source actions on "+device.name, func(t *testing.T) {
			// Given a connected source selected via the sidebar.
			w, tt, press := run(t)
			press(ok, "Cloudflare R2")
			press(ok, "Cinema")
			// When moving from files up to the source tools.
			press(up, "Breadcrumb Root Cloudflare R2")
			press(right, "Refresh Scan")
			press(right, "Source Actions")
			press(ok, "")
			if w.activeTVMenu() == nil {
				t.Fatal("source menu did not open")
			}
			press(back, "Source Actions")
			press(left, "Refresh Scan")
			press(left, "Breadcrumb Root Cloudflare R2")
			press(down, "Cinema")
			// Then selecting a breadcrumb navigates directly to its directory.
			press(ok, "4K HDR")
			press(ok, "Dune.mkv")
			press(up, "")
			for n := 0; n < 4 && !tt.Focused("Breadcrumb Cinema"); n++ {
				press(left, "")
			}
			if !tt.Focused("Breadcrumb Cinema") {
				t.Fatalf("could not reach parent breadcrumb, focused %s", w.tvFocused(w.tvScope()).key)
			}
			press(ok, "4K HDR")
			press(back, "Cinema")
			press(back, "Cloudflare R2")
			assertReactiveClean(t, tt)
		})
	}
}
