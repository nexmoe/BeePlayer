//go:build linux && !android

package gamepad

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	jsButton = 0x01
	jsAxis   = 0x02
	jsInit   = 0x80

	absX     = 0x00
	absY     = 0x01
	absZ     = 0x02
	absRX    = 0x03
	absRY    = 0x04
	absRZ    = 0x05
	absGas   = 0x09
	absBrake = 0x0a
	absHatX  = 0x10
	absHatY  = 0x11
)

type linuxJoystick struct {
	fd      int
	info    ControllerInfo
	axisMap [64]byte
	keyMap  [512]uint16
	stick   controls
	buttons actionSet
	hat     actionSet
	trigger actionSet
}

type linuxPoller struct {
	devices  [8]*linuxJoystick
	nextScan time.Time
}

func newPoller() poller { return &linuxPoller{} }

func (p *linuxPoller) close() {
	for slot, device := range p.devices {
		if device != nil {
			_ = unix.Close(device.fd)
			p.devices[slot] = nil
		}
	}
}

func (p *linuxPoller) poll() []controllerSample {
	now := time.Now()
	scan := !now.Before(p.nextScan)
	if scan {
		p.nextScan = now.Add(idlePoll)
	}
	var samples []controllerSample
	for slot, device := range p.devices {
		if device == nil && scan {
			device = openJoystick(slot)
			p.devices[slot] = device
		}
		if device == nil {
			continue
		}
		sample, ok := device.read()
		if !ok {
			_ = unix.Close(device.fd)
			p.devices[slot] = nil
			continue
		}
		samples = append(samples, sample)
	}
	return samples
}

func openJoystick(slot int) *linuxJoystick {
	path := "/dev/input/js" + strconv.Itoa(slot)
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	device := &linuxJoystick{fd: fd}
	var name [128]byte
	_ = jsIoctl(fd, 0x13, len(name), unsafe.Pointer(&name)) // JSIOCGNAME
	if jsIoctl(fd, 0x32, len(device.axisMap), unsafe.Pointer(&device.axisMap)) != nil ||
		jsIoctl(fd, 0x34, int(unsafe.Sizeof(device.keyMap)), unsafe.Pointer(&device.keyMap)) != nil {
		_ = unix.Close(fd)
		return nil
	}
	label := string(bytes.TrimRight(name[:], "\x00"))
	if label == "" {
		label = "Joystick " + strconv.Itoa(slot+1)
	}
	device.info = ControllerInfo{ID: path, Name: label, Kind: classifyController(label)}
	return device
}

func jsIoctl(fd, request, size int, output unsafe.Pointer) error {
	// _IOR('j', request, size) uses a different direction shift on these architectures.
	direction := uintptr(2) << 30
	switch runtime.GOARCH {
	case "mips", "mipsle", "mips64", "mips64le", "ppc64", "ppc64le", "sparc64":
		direction = uintptr(2) << 29
	}
	_, _, err := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), direction|uintptr(size)<<16|'j'<<8|uintptr(request), uintptr(output))
	if err != 0 {
		return err
	}
	return nil
}

func (d *linuxJoystick) read() (controllerSample, bool) {
	const eventSize = 8
	var buffer [eventSize * 32]byte
	sample := controllerSample{info: d.info, state: d.currentControls()}
	// Limit work per frame when several devices flood the event queue.
	for range 8 {
		n, err := unix.Read(d.fd, buffer[:])
		switch err {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			return sample, true
		case nil:
			if n == 0 {
				return sample, false
			}
		default:
			return sample, false
		}
		for offset := 0; offset+eventSize <= n; offset += eventSize {
			packet := buffer[offset : offset+eventSize]
			value := int16(binary.NativeEndian.Uint16(packet[4:6]))
			d.applyPacket(packet[6]&^jsInit, packet[7], value)
			state := d.currentControls()
			if state != sample.state {
				sample.history = append(sample.history, state)
				sample.state = state
			}
		}
	}
	return sample, true
}

func (d *linuxJoystick) currentControls() controls {
	state := d.stick
	state.buttons = d.buttons | d.hat | d.trigger
	return state
}

func (d *linuxJoystick) applyPacket(kind, number byte, value int16) {
	switch kind {
	case jsButton:
		action := linuxButton(d.keyMap[number], d.info.Kind)
		if action != 0 {
			setAction(&d.buttons, action, value != 0)
		}
	case jsAxis:
		if int(number) >= len(d.axisMap) {
			return
		}
		switch d.axisMap[number] {
		case absX:
			d.stick.x = normalizeAxis(value)
		case absY:
			d.stick.y = normalizeAxis(value)
		case absRX:
			d.stick.rx = normalizeAxis(value)
		case absRY:
			d.stick.ry = normalizeAxis(value)
		case absHatX:
			setAction(&d.hat, ActionLeft, value < 0)
			setAction(&d.hat, ActionRight, value > 0)
		case absHatY:
			setAction(&d.hat, ActionUp, value < 0)
			setAction(&d.hat, ActionDown, value > 0)
		case absZ:
			setAction(&d.trigger, ActionSeekBack, normalizeAxis(value) > -0.75)
		case absRZ:
			setAction(&d.trigger, ActionSeekForward, normalizeAxis(value) > -0.75)
		case absBrake:
			setAction(&d.trigger, ActionSeekBack, normalizeAxis(value) > 0.25)
		case absGas:
			setAction(&d.trigger, ActionSeekForward, normalizeAxis(value) > 0.25)
		}
	}
}

func setAction(buttons *actionSet, action Action, pressed bool) {
	if pressed {
		*buttons |= actionBit(action)
	} else {
		*buttons &^= actionBit(action)
	}
}

func linuxButton(code uint16, kind InputDeviceKind) Action {
	// Linux input-event-codes.h button usages as returned by JSIOCGBTNMAP.
	switch code {
	case 0x130: // BTN_SOUTH
		if kind == DeviceSwitch {
			return ActionBack
		}
		return ActionConfirm
	case 0x131: // BTN_EAST
		if kind == DeviceSwitch {
			return ActionConfirm
		}
		return ActionBack
	case 0x133: // BTN_NORTH (also BTN_X, used by xpad for Xbox X)
		if kind == DeviceXbox {
			return ActionSubtitle
		}
		return ActionAudio
	case 0x134: // BTN_WEST (also BTN_Y, used by xpad for Xbox Y)
		if kind == DeviceXbox {
			return ActionAudio
		}
		return ActionSubtitle
	case 0x136: // BTN_TL
		return ActionPrevTab
	case 0x137: // BTN_TR
		return ActionNextTab
	case 0x138: // BTN_TL2
		return ActionSeekBack
	case 0x139: // BTN_TR2
		return ActionSeekForward
	case 0x13b: // BTN_START
		return ActionMenu
	case 0x220, 0x2c2: // BTN_DPAD_UP, BTN_TRIGGER_HAPPY3
		return ActionUp
	case 0x221, 0x2c3: // BTN_DPAD_DOWN, BTN_TRIGGER_HAPPY4
		return ActionDown
	case 0x222, 0x2c0: // BTN_DPAD_LEFT, BTN_TRIGGER_HAPPY1
		return ActionLeft
	case 0x223, 0x2c1: // BTN_DPAD_RIGHT, BTN_TRIGGER_HAPPY2
		return ActionRight
	}
	return 0
}
