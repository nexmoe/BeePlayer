//go:build windows

package gamepad

import (
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type xinputState struct {
	packetNumber uint32
	buttons      uint16
	leftTrigger  uint8
	rightTrigger uint8
	leftX, leftY int16
	rightX       int16
	rightY       int16
}

type xinputPoller struct {
	getState *syscall.LazyProc
	info     [4]ControllerInfo
}

// The XInput library and slot metadata are shared across manager lifetimes.
var newPoller = sync.OnceValue(func() poller {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return inactivePoller{}
	}
	for _, name := range []string{"xinput1_4.dll", "xinput9_1_0.dll"} {
		dll := syscall.NewLazyDLL(filepath.Join(systemDir, name))
		getState := dll.NewProc("XInputGetState")
		if err := getState.Find(); err == nil {
			poller := &xinputPoller{getState: getState}
			for slot := range poller.info {
				poller.info[slot] = ControllerInfo{
					ID: strconv.Itoa(slot), Name: "XInput Controller " + strconv.Itoa(slot+1), Kind: DeviceXbox,
				}
			}
			return poller
		}
	}
	return inactivePoller{}
})

func (*xinputPoller) close() {}

var xinputButtons = [...]struct {
	mask   uint16
	action Action
}{
	{0x0001, ActionUp}, {0x0002, ActionDown}, {0x0004, ActionLeft}, {0x0008, ActionRight},
	{0x0010, ActionMenu}, {0x0100, ActionPrevTab}, {0x0200, ActionNextTab},
	{0x1000, ActionConfirm}, {0x2000, ActionBack}, {0x4000, ActionSubtitle}, {0x8000, ActionAudio},
}

func (p *xinputPoller) poll() []controllerSample {
	var samples []controllerSample
	for slot, info := range p.info {
		var raw xinputState
		result, _, _ := p.getState.Call(uintptr(slot), uintptr(unsafe.Pointer(&raw)))
		if result != 0 {
			continue
		}
		state := controls{
			x:  normalizeAxis(raw.leftX),
			y:  -normalizeAxis(raw.leftY),
			rx: normalizeAxis(raw.rightX),
			ry: -normalizeAxis(raw.rightY),
		}
		for _, mapping := range xinputButtons {
			if raw.buttons&mapping.mask != 0 {
				state.buttons |= actionBit(mapping.action)
			}
		}
		const triggerThreshold = 30 // XINPUT_GAMEPAD_TRIGGER_THRESHOLD.
		if raw.leftTrigger > triggerThreshold {
			state.buttons |= actionBit(ActionSeekBack)
		}
		if raw.rightTrigger > triggerThreshold {
			state.buttons |= actionBit(ActionSeekForward)
		}
		samples = append(samples, controllerSample{info: info, state: state})
	}
	return samples
}
