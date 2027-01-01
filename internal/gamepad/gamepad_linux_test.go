//go:build linux && !android

package gamepad

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinuxJoystickPackets(t *testing.T) {
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pipe[0])
	defer unix.Close(pipe[1])

	device := linuxJoystick{fd: pipe[0], info: ControllerInfo{Kind: DeviceXbox}}
	device.axisMap[2] = absHatY
	device.axisMap[3] = absZ
	device.axisMap[4] = absRX
	device.axisMap[5] = absRY
	device.keyMap[0] = 0x130
	device.keyMap[2] = 0x133
	write := func(kind, number byte, value int16) {
		t.Helper()
		var packet [8]byte
		binary.NativeEndian.PutUint16(packet[4:6], uint16(value))
		packet[6], packet[7] = kind, number
		if n, err := unix.Write(pipe[1], packet[:]); err != nil || n != len(packet) {
			t.Fatalf("write joystick packet: %d, %v", n, err)
		}
	}

	write(jsAxis|jsInit, 3, -32767)
	write(jsButton, 0, 1)
	write(jsButton, 0, 0)
	write(jsAxis, 2, -32767)
	write(jsButton, 2, 1)
	write(jsAxis, 3, 14000)
	write(jsAxis, 4, -16384)
	write(jsAxis, 5, 32767)
	sample, ok := device.read()
	want := actionBit(ActionUp) | actionBit(ActionSubtitle) | actionBit(ActionSeekBack)
	if !ok || sample.state.actions() != want || len(sample.history) != 7 ||
		sample.history[0].actions() != actionBit(ActionConfirm) || sample.history[1].actions() != 0 {
		t.Fatalf("packet decoding: %+v, connected %v", sample, ok)
	}
	if sample.state.rx != -0.5 || sample.state.ry != 1 {
		t.Fatalf("right stick axes = (%v, %v), want (-0.5, 1)", sample.state.rx, sample.state.ry)
	}
	if sample, ok := device.read(); !ok || sample.state.actions() != want || len(sample.history) != 0 {
		t.Fatalf("idle read must preserve held input: %+v, connected %v", sample, ok)
	}
}
