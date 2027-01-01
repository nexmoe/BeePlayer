// Surface: Android TV input bridge and the application's controller manager.
package app

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

func TestTVRemoteInput(t *testing.T) {
	t.Run("user sees the same controller prompts after pressing the D-pad", func(t *testing.T) {
		// Given Android identifies a gamepad by vendor or by product name.
		for _, pad := range []struct {
			name   string
			vendor int
			device gamepad.InputDeviceKind
		}{
			{"Wireless Controller", 0x054c, gamepad.DevicePlayStation},
			{"Pro Controller", 0x057e, gamepad.DeviceSwitch},
			{"Xbox Wireless Controller", 0, gamepad.DeviceXbox},
			{"Living room remote", 0, gamepad.DeviceRemote},
		} {
			// When the user switches from a face button to a directional key.
			for _, code := range []int{96, 21} {
				ev, ok := androidGamepadEvent(mobilebridge.KeyEvent{Code: code, DeviceName: pad.name, VendorID: pad.vendor, Down: true})
				// Then the profile is stable even when the D-pad has a remote key code.
				if !ok || ev.Device != pad.device {
					t.Errorf("%s key %d yielded %v", pad.name, code, ev)
				}
			}
		}
	})
	t.Run("user holds OK without a second short activation or duplicated arrow", func(t *testing.T) {
		// Given the Android TV host already dispatched a native arrow.
		a := &Application{gamepadManager: gamepad.NewManager()}
		var presses []gamepad.Event
		defer a.gamepadManager.Subscribe(func(ev gamepad.Event) {
			presses = append(presses, ev)
		})()
		a.handleMobileKey(mobilebridge.KeyEvent{Code: 21, Down: true, Native: true})
		// When a long OK is classified by the host.
		a.handleMobileKey(mobilebridge.KeyEvent{Code: 23, Down: true, LongPress: true})
		a.handleMobileKey(mobilebridge.KeyEvent{Code: 23, Down: false, LongPress: true})
		// Then only the held press and release reach the semantic input manager.
		if len(presses) != 2 || !presses[0].Pressed || presses[1].Pressed || !presses[1].LongPress || !presses[0].LongPress || presses[0].Action != gamepad.ActionConfirm {
			t.Fatalf("unexpected actions %v", presses)
		}
	})
}
