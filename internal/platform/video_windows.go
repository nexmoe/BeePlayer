package platform

import (
	"context"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/playback"
	"golang.org/x/sys/windows"
)

// ID3D11VideoDevice checks a decode profile, target format and actual size.
// FPS and Dolby Vision metadata are not part of that descriptor.
type decodeFormat struct {
	codec         string
	depth         int
	width, height uint32
}

func (f decodeFormat) matches(codec string, guid windows.GUID) bool {
	if f.codec != "" && codec != f.codec {
		return false
	}
	if f.depth == 0 {
		return true
	}
	switch codec {
	case "hevc":
		return (guid.Data1 == 0x107af0e0) == (f.depth == 10)
	case "vp9":
		return (guid.Data1 == 0xa4c749ef) == (f.depth == 10)
	case "h264":
		return f.depth == 8
	}
	return true
}

func d3dQuery(s playback.Signal) (decodeFormat, bool) {
	if s.Width <= 0 || s.Width > 65535 || s.Height <= 0 || s.Height > 65535 {
		return decodeFormat{}, false
	}
	q := decodeFormat{s.Codec, s.BitDepth, uint32(s.Width), uint32(s.Height)}
	p := strings.ReplaceAll(strings.ToLower(s.Profile), " ", "")
	switch q.codec {
	case "hevc":
		if p == "main10" {
			q.depth = 10
		} else if p != "" && p != "main" {
			return q, false
		}
	case "h264":
		if p == "high10" {
			q.depth = 10
		} else if p != "" && p != "main" && p != "baseline" && p != "high" && p != "constrainedbaseline" {
			return q, false
		}
	case "av1":
		if p != "" && p != "main" && p != "0" {
			return q, false
		}
	case "vp9":
		if p == "profile2" || p == "2" {
			q.depth = 10
		} else if p != "" && p != "profile0" && p != "0" {
			return q, false
		}
	default:
		return q, false
	}
	return q, q.depth == 8 || q.depth == 10
}

var d3dLast struct {
	sync.Mutex
	id      string
	query   decodeFormat
	decoder string
}

func probeVideo(ctx context.Context, s playback.Signal) playback.Capabilities {
	var monitor uintptr
	withPlaybackWindow(ctx, func(window uintptr) {
		monitor, _, _ = monitorFromWindow.Call(window, 0)
	})
	c := dxgiDisplay(monitor)
	q, ok := d3dQuery(s)
	if !ok || ctx.Err() != nil {
		return c
	}
	// A display refresh must not recreate the decoding device every tick.
	d3dLast.Lock()
	defer d3dLast.Unlock()
	if q != d3dLast.query || c.DisplayID != d3dLast.id {
		result, err := probeD3D11Format(ctx, q)
		if err != nil {
			return c
		}
		d3dLast.id, d3dLast.query, d3dLast.decoder = c.DisplayID, q, result[q.codec]
	}
	c.Decoder = d3dLast.decoder
	if c.Decoder != "" && s.FPS == 0 {
		c.Hardware = playback.Yes
	}
	// D3D11 is not the only possible decoder. Without a DXVA2 check,
	// absence here does not prove that the device has no hardware path.
	return c
}

var (
	monitorFromWindow = windows.NewLazySystemDLL("user32.dll").NewProc("MonitorFromWindow")
	createDXGIFactory = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	iidFactory1       = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidOutput6        = windows.GUID{Data1: 0x068346e8, Data2: 0xaaec, Data3: 0x4b84, Data4: [8]byte{0xad, 0xd7, 0x13, 0x7f, 0x51, 0x3f, 0x77, 0xa1}}
)

type dxgiObject struct{ vtable *[28]uintptr }

func (o *dxgiObject) release() { syscall.SyscallN(o.vtable[2], uintptr(unsafe.Pointer(o))) }

func (o *dxgiObject) child(index int, arg uintptr) *dxgiObject {
	var child *dxgiObject
	hr, _, _ := syscall.SyscallN(o.vtable[index], uintptr(unsafe.Pointer(o)), arg, uintptr(unsafe.Pointer(&child)))
	if int32(hr) < 0 {
		return nil
	}
	return child
}

// DXGI_OUTPUT_DESC1 from dxgi1_6.h.
type outputDescription struct {
	device                   [32]uint16
	desktop                  [4]int32
	attached, rotation       uint32
	monitor                  uintptr
	bits, colorSpace         uint32
	primaries                [8]float32
	minimum, peak, fullFrame float32
}

func (o *dxgiObject) description() (d outputDescription) {
	v6 := o.child(0, uintptr(unsafe.Pointer(&iidOutput6)))
	if v6 == nil {
		return d
	}
	defer v6.release()
	hr, _, _ := syscall.SyscallN(v6.vtable[27], uintptr(unsafe.Pointer(v6)), uintptr(unsafe.Pointer(&d)))
	if int32(hr) < 0 {
		return outputDescription{}
	}
	return d
}

func dxgiDisplay(monitor uintptr) (c playback.Capabilities) {
	if monitor == 0 || createDXGIFactory.Find() != nil {
		return c
	}
	var factory *dxgiObject
	hr, _, _ := createDXGIFactory.Call(uintptr(unsafe.Pointer(&iidFactory1)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == nil {
		return c
	}
	defer factory.release()
	for i := uintptr(0); ; i++ {
		adapter := factory.child(7, i) // IDXGIFactory.EnumAdapters
		if adapter == nil {
			break
		}
		for j := uintptr(0); ; j++ {
			output := adapter.child(7, j) // IDXGIAdapter.EnumOutputs
			if output == nil {
				break
			}
			desc := output.description()
			output.release()
			if desc.monitor != monitor || desc.attached == 0 {
				continue
			}
			c.DisplayID = windows.UTF16ToString(desc.device[:])
			// Read the desktop color space, not the accepted HDMI signal.
			switch desc.colorSpace {
			case 12: // RGB_FULL_G2084_NONE_P2020
				c.HDR, c.SurfaceHDR = playback.Yes, playback.Yes
				c.PeakNits = float64(desc.peak)
			case 0: // RGB_FULL_G22_NONE_P709
				c.HDR = playback.No
			}
			adapter.release()
			return c
		}
		adapter.release()
	}
	return c
}
