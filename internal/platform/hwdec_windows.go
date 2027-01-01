package platform

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type comObject struct{ vtable *[3]uintptr }

func (o *comObject) release() {
	syscall.SyscallN(o.vtable[2], uintptr(unsafe.Pointer(o)))
}

type videoDevice struct {
	vtable *struct {
		_                                        [11]uintptr // IUnknown and the eight Create* methods in ID3D11VideoDevice.
		count, profile, checkFormat, configCount uintptr
	}
}

type decoderDesc struct {
	profile               windows.GUID
	width, height, format uint32
}

func probeHardware(ctx context.Context) (map[string]string, error) {
	result, err := probeD3D11(ctx)
	if ctx.Err() != nil || len(result) > 0 {
		return result, err
	}
	fallback, fallbackErr := probeDXVA2(ctx)
	if fallbackErr == nil {
		return fallback, nil
	}
	if err == nil {
		return result, nil
	}
	return nil, errors.Join(err, fallbackErr)
}

func probeD3D11(ctx context.Context) (map[string]string, error) {
	return probeD3D11Format(ctx, decodeFormat{width: 1280, height: 720})
}

func probeD3D11Format(ctx context.Context, format decodeFormat) (map[string]string, error) {
	create := windows.NewLazySystemDLL("d3d11.dll").NewProc("D3D11CreateDevice")
	if err := create.Find(); err != nil {
		return nil, fmt.Errorf("D3D11: %w: %v", ErrUnsupported, err)
	}
	const hardwareDriver = 1
	const videoSupport = 0x800
	const sdkVersion = 7
	var device *comObject
	hr, _, _ := create.Call(0, hardwareDriver, 0, videoSupport, 0, 0, sdkVersion,
		uintptr(unsafe.Pointer(&device)), 0, 0)
	if int32(hr) < 0 || device == nil {
		return nil, fmt.Errorf("D3D11 hardware device: %w (HRESULT %#x)", ErrUnsupported, uint32(hr))
	}
	defer device.release()
	iid := windows.GUID{Data1: 0x10ec4d5b, Data2: 0x975a, Data3: 0x4689, Data4: [8]byte{0xb9, 0xe4, 0xd0, 0xaa, 0xc3, 0x0f, 0xe3, 0x33}}
	var video *videoDevice
	hr, _, _ = syscall.SyscallN(device.vtable[0], uintptr(unsafe.Pointer(device)),
		uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&video)))
	if int32(hr) < 0 || video == nil {
		return nil, fmt.Errorf("D3D11 video device: %w (HRESULT %#x)", ErrUnsupported, uint32(hr))
	}
	defer (*comObject)(unsafe.Pointer(video)).release()

	out := make(map[string]string)
	count, _, _ := syscall.SyscallN(video.vtable.count, uintptr(unsafe.Pointer(video)))
	for i := uint32(0); i < uint32(count); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var guid windows.GUID
		hr, _, _ := syscall.SyscallN(video.vtable.profile, uintptr(unsafe.Pointer(video)), uintptr(i), uintptr(unsafe.Pointer(&guid)))
		if codec := windowsDecodeProfiles[guid]; int32(hr) >= 0 && codec != "" && format.matches(codec, guid) && video.supports(guid, format) {
			out[codec] = "d3d11va"
		}
	}
	return out, nil
}

func (v *videoDevice) supports(profile windows.GUID, query decodeFormat) bool {
	const nv12, p010 = 103, 104
	for _, format := range []uint32{nv12, p010} {
		if query.depth != 0 && (query.depth == 10) != (format == p010) {
			continue
		}
		var supported uint32
		hr, _, _ := syscall.SyscallN(v.vtable.checkFormat, uintptr(unsafe.Pointer(v)),
			uintptr(unsafe.Pointer(&profile)), uintptr(format), uintptr(unsafe.Pointer(&supported)))
		if int32(hr) < 0 || supported == 0 {
			continue
		}
		desc := decoderDesc{profile, query.width, query.height, format}
		var count uint32
		hr, _, _ = syscall.SyscallN(v.vtable.configCount, uintptr(unsafe.Pointer(v)),
			uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&count)))
		if int32(hr) >= 0 && count > 0 {
			return true
		}
	}
	return false
}

var windowsDecodeProfiles = map[windows.GUID]string{
	{Data1: 0x1b81be68, Data2: 0xa0c7, Data3: 0x11d3, Data4: [8]byte{0xb9, 0x84, 0, 0xc0, 0x4f, 0x2e, 0x73, 0xc5}}:    "h264",
	{Data1: 0x5b11d51b, Data2: 0x2f4c, Data3: 0x4452, Data4: [8]byte{0xbc, 0xc3, 0x09, 0xf2, 0xa1, 0x16, 0x0c, 0xc0}}: "hevc",
	{Data1: 0x107af0e0, Data2: 0xef1a, Data3: 0x4d19, Data4: [8]byte{0xab, 0xa8, 0x67, 0xa1, 0x63, 0x07, 0x3d, 0x13}}: "hevc",
	{Data1: 0x463707f8, Data2: 0xa1d0, Data3: 0x4585, Data4: [8]byte{0x87, 0x6d, 0x83, 0xaa, 0x6d, 0x60, 0xb8, 0x9e}}: "vp9",
	{Data1: 0xa4c749ef, Data2: 0x6ecf, Data3: 0x48aa, Data4: [8]byte{0x84, 0x48, 0x50, 0xa7, 0xa1, 0x16, 0x5f, 0xf7}}: "vp9",
	{Data1: 0xb8be4ccb, Data2: 0xcf53, Data3: 0x46ba, Data4: [8]byte{0x8d, 0x59, 0xd6, 0xb8, 0xa6, 0xda, 0x5d, 0x2a}}: "av1",
}

// The layouts below match the fixed-width D3D9 and DXVA2 SDK declarations.
type d3dPresentParameters struct {
	width, height, format, count, multiSample, quality, swapEffect               uint32
	window                                                                       uintptr
	windowed, autoDepthStencil, depthStencilFormat, flags, refreshRate, interval uint32
}

type dxvaVideoDesc struct {
	width, height, extendedFormat, format uint32
	inputRate, outputRate                 [2]uint32
	protection, reserved                  uint32
}

type dxvaDecoderService struct {
	vtable *struct {
		_                       [4]uintptr // IUnknown plus IDirectXVideoAccelerationService::CreateSurface.
		guids, targets, configs uintptr
	}
}

func probeDXVA2(ctx context.Context) (map[string]string, error) {
	// D3D9 requires that device creation and final release run on the same thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	create := windows.NewLazySystemDLL("d3d9.dll").NewProc("Direct3DCreate9Ex")
	serviceProc := windows.NewLazySystemDLL("dxva2.dll").NewProc("DXVA2CreateVideoService")
	if err := create.Find(); err != nil {
		return nil, fmt.Errorf("D3D9Ex unavailable: %w", ErrUnsupported)
	}
	if err := serviceProc.Find(); err != nil {
		return nil, fmt.Errorf("DXVA2 unavailable: %w", ErrUnsupported)
	}
	const sdkVersion = 32
	var d3d *struct{ vtable *[21]uintptr }
	hr, _, _ := create.Call(sdkVersion, uintptr(unsafe.Pointer(&d3d)))
	if int32(hr) < 0 || d3d == nil {
		return nil, fmt.Errorf("D3D9Ex: %w (HRESULT %#x)", ErrUnsupported, uint32(hr))
	}
	defer (*comObject)(unsafe.Pointer(d3d)).release()
	hwnd, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("GetDesktopWindow").Call()
	const d3ddevtypeHAL = 1
	const softwareVertexProcessing, multiThreaded, fpPreserve = 0x20, 4, 2
	const createDeviceEx, discard = 20, 1
	params := d3dPresentParameters{width: 1, height: 1, window: hwnd, windowed: 1, swapEffect: discard}
	var device *comObject
	hr, _, _ = syscall.SyscallN(d3d.vtable[createDeviceEx], uintptr(unsafe.Pointer(d3d)), 0, d3ddevtypeHAL, hwnd,
		softwareVertexProcessing|multiThreaded|fpPreserve, uintptr(unsafe.Pointer(&params)), 0, uintptr(unsafe.Pointer(&device)))
	if int32(hr) < 0 || device == nil {
		return nil, fmt.Errorf("D3D9Ex hardware device: %w (HRESULT %#x)", ErrUnsupported, uint32(hr))
	}
	defer device.release()
	iid := windows.GUID{Data1: 0xfc51a551, Data2: 0xd5e7, Data3: 0x11d9, Data4: [8]byte{0xaf, 0x55, 0, 5, 0x4e, 0x43, 0xff, 2}}
	var service *dxvaDecoderService
	hr, _, _ = serviceProc.Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&service)))
	if int32(hr) < 0 || service == nil {
		return nil, fmt.Errorf("DXVA2 decoder service: %w (HRESULT %#x)", ErrUnsupported, uint32(hr))
	}
	defer (*comObject)(unsafe.Pointer(service)).release()
	var count uint32
	var guids *windows.GUID
	hr, _, _ = syscall.SyscallN(service.vtable.guids, uintptr(unsafe.Pointer(service)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&guids)))
	out := make(map[string]string)
	if guids != nil {
		defer freeDXVAMemory(unsafe.Pointer(guids))
	}
	if int32(hr) < 0 || count > 4096 || (guids == nil && count != 0) {
		return nil, fmt.Errorf("DXVA2 decoder profiles: %w (HRESULT %#x)", ErrUnsupported, uint32(hr))
	}
	for _, guid := range unsafe.Slice(guids, count) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if codec := windowsDecodeProfiles[guid]; codec != "" && service.supports(guid) {
			out[codec] = "dxva2"
		}
	}
	return out, nil
}

var freeDXVA = windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree")

func freeDXVAMemory(address unsafe.Pointer) { freeDXVA.Call(uintptr(address)) }

func (s *dxvaDecoderService) supports(guid windows.GUID) bool {
	var formats *uint32
	var count uint32
	hr, _, _ := syscall.SyscallN(s.vtable.targets, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&guid)),
		uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&formats)))
	if formats != nil {
		defer freeDXVAMemory(unsafe.Pointer(formats))
	}
	if int32(hr) < 0 || count > 1024 || formats == nil {
		return false
	}
	const nv12, p010 = 0x3231564e, 0x30313050
	for _, format := range unsafe.Slice(formats, count) {
		if format != nv12 && format != p010 {
			continue
		}
		desc := dxvaVideoDesc{width: 1280, height: 720, format: format, inputRate: [2]uint32{30, 1}, outputRate: [2]uint32{30, 1}}
		var configs uint32
		hr, _, _ := syscall.SyscallN(s.vtable.configs, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&guid)),
			uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&configs)), 0)
		if int32(hr) >= 0 && configs > 0 {
			return true
		}
	}
	return false
}
