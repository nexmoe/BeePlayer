// Surface: Big Screen Welcome, physical size of the lower-right key hints.
package welcome

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

func TestTVViewingSize(t *testing.T) {
	// Product regression bands around 20 mm on this TV and 2.9 mm handheld.
	// These are keycap heights, not text sizes or accessibility standards.
	for _, screen := range []struct {
		name           string
		inches, pixels float64
		scale          float32
		minMM, maxMM   float64
	}{
		{"user watches a 43 inch UHD TV at 100% scale", 43, 3840, 1, 17.5, 22.5},
		{"user watches a 43 inch UHD TV at 150% scale", 43, 3840, 1.5, 17.5, 22.5},
		{"user watches a 43 inch UHD TV at 200% scale", 43, 3840, 2, 17.5, 22.5},
		{"user watches a 43 inch UHD TV at 300% scale", 43, 3840, 3, 17.5, 22.5},
		{"user plays handheld on a 6.2 inch Switch", 6.2, 1280, 1, 2.5, 3.3},
	} {
		t.Run(screen.name, func(t *testing.T) {
			// Given a fullscreen 16:9 panel with square pixels and OS scaling.
			w, tt := tvHistoryWindow(t)
			width := float32(screen.pixels) / screen.scale
			height := width * 9 / 16
			tt.Resize(width, height)
			tt.SetScale(screen.scale)
			mmPerPixel := screen.inches * 25.4 / math.Hypot(screen.pixels, screen.pixels*9/16)

			// When the user switches from keyboard to remote to Switch controller.
			for _, input := range []struct {
				device        gamepad.InputDeviceKind
				confirm, back string
				replaced      string
			}{
				{gamepad.DeviceRemote, "OK", "BACK", "Enter"},
				{gamepad.DeviceSwitch, "A", "B", "OK"},
			} {
				w.HandleGamepadAction(gamepad.Event{Device: input.device, Pressed: true, Action: gamepad.ActionRight})
				tt.Advance(time.Second)
				// Then the new keycaps fit the lower-right bar and retain their physical size.
				bar, ok := tt.Find("Input Glyph Legend Bar")
				if !ok || bar.X < 0 || bar.Y < height*.8 || bar.X+bar.W < width*.9 || bar.X+bar.W > width || bar.Y+bar.H > height {
					t.Fatalf("expected a visible lower-right legend, got %v", bar)
				}
				if _, stale := tt.Find("Glyph Button " + input.replaced); stale {
					t.Fatalf("previous hint %s is still visible", input.replaced)
				}
				for _, key := range []string{input.confirm, input.back} {
					r, ok := tt.Find("Glyph Button " + key)
					if !ok || r.X < bar.X || r.Y < bar.Y || r.X+r.W > bar.X+bar.W || r.Y+r.H > bar.Y+bar.H {
						t.Fatalf("%s keycap %v missing or outside %v", key, r, bar)
					}
					// Find already includes the app's zoom. Only apply device scale here.
					mm := float64(r.H*screen.scale) * mmPerPixel
					t.Logf("%s %.2f DIP × %g = %.2f px = %.2f mm", key, r.H, screen.scale, r.H*screen.scale, mm)
					if mm < screen.minMM || mm > screen.maxMM {
						t.Errorf("%s height %.2f mm outside %.1f–%.1f mm", key, mm, screen.minMM, screen.maxMM)
					}
				}
			}
			tt.Key(0, ui.KeyLeft)
			tt.Frame()
			kbConfirm := gamepad.ButtonLabel(gamepad.DeviceKeyboard, gamepad.ActionConfirm, false)
			if _, ok := tt.Find("Glyph Button " + kbConfirm); !ok {
				t.Fatalf("keyboard hints did not return (%s)", kbConfirm)
			}
		})
	}
}
