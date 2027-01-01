package render

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

var callbackID atomic.Uint64
var surfaceCallbacks sync.Map
var renderCallback = purego.NewCallback(func(id uintptr) uintptr {
	if v, ok := surfaceCallbacks.Load(id); ok {
		signalFrame(v.(chan struct{}))
	}
	return 0
})

// SoftwareSurface renders with mpv's SW API and keeps aligned BGRA buffers.
type SoftwareSurface struct {
	lib     *mpv.Library
	context uintptr
	id      uintptr
	buffers [frameSlots][]byte
	args    mpv.OpenGLRenderArgs
	swWH    [2]int32
	swSt    uintptr
	swFmt   [5]byte
	swParms [5]mpv.RenderParam
}

func newSoftwareSurface(lib *mpv.Library, handle uintptr, signal chan struct{}) (*SoftwareSurface, error) {
	if lib == nil || handle == 0 {
		return nil, errors.New("invalid mpv handle")
	}
	s := &SoftwareSurface{lib: lib, id: uintptr(callbackID.Add(1)), swFmt: [5]byte{'b', 'g', 'r', '0', 0}}
	s.swParms = [5]mpv.RenderParam{
		{Type: 17, Data: unsafe.Pointer(&s.swWH[0])},
		{Type: 18, Data: unsafe.Pointer(&s.swFmt[0])},
		{Type: 19, Data: unsafe.Pointer(&s.swSt)},
		{Type: 20},
		{},
	}
	api := []byte{'s', 'w', 0}
	params := []mpv.RenderParam{{Type: 1, Data: unsafe.Pointer(&api[0])}, {}}
	rc := lib.RenderContextCreate(&s.context, handle, &params[0])
	runtime.KeepAlive(api)
	runtime.KeepAlive(params)
	if rc < 0 {
		return nil, fmt.Errorf("create mpv software render context: %d", rc)
	}
	s.args.Init(s.context)
	surfaceCallbacks.Store(s.id, signal)
	lib.RenderContextSetUpdateCallback(s.context, renderCallback, s.id)
	return s, nil
}
func (s *SoftwareSurface) Update() uint64 { return s.args.Update(s.lib) }
func (s *SoftwareSurface) Render(w, h, slot int) (ui.VideoPicture, error) {
	if s.context == 0 {
		return ui.VideoPicture{}, errors.New("surface closed")
	}
	if !validSurfaceSize(w, h) {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	stride := (w*4 + 63) &^ 63
	size := stride * h
	if len(s.buffers[slot]) != size+63 {
		s.buffers[slot] = make([]byte, size+63)
	}
	storage := s.buffers[slot]
	offset := int((-uintptr(unsafe.Pointer(&storage[0]))) & 63)
	pix := storage[offset : offset+size]
	if err := s.renderInto(pix, w, h, stride); err != nil {
		return ui.VideoPicture{}, err
	}
	return video.PictureBGRA(pix, stride, w, h), nil
}

// renderInto writes top-down BGRA rows for MyGo's software and IOSurface pictures.
func (s *SoftwareSurface) renderInto(pix []byte, w, h, stride int) error {
	s.swWH[0], s.swWH[1] = int32(w), int32(h)
	s.swSt = uintptr(stride)
	s.swParms[3].Data = unsafe.Pointer(&pix[0])
	rc := s.lib.RenderContextRender(s.context, &s.swParms[0])
	runtime.KeepAlive(pix)
	runtime.KeepAlive(s)
	if rc < 0 {
		return fmt.Errorf("render mpv frame: %d", rc)
	}
	fillOpaqueAlphaBGRA(pix, w, h, stride)
	return nil
}

const isLittleEndianArch = runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" || runtime.GOARCH == "386" || runtime.GOARCH == "arm" || runtime.GOARCH == "riscv64"

// fillOpaqueAlphaBGRA sets every pixel's alpha byte (offset +3) to 0xFF.
func fillOpaqueAlphaBGRA(pix []byte, w, h, stride int) {
	if w <= 0 || h <= 0 || len(pix) < (h-1)*stride+w*4 {
		return
	}
	rowBytes := w * 4
	if isLittleEndianArch {
		const alphaMask64 = uint64(0xFF000000FF000000)
		base := unsafe.Pointer(&pix[0])
		for y := 0; y < h; y++ {
			row := unsafe.Add(base, y*stride)
			off := 0
			for ; off+32 <= rowBytes; off += 32 {
				*(*uint64)(unsafe.Add(row, off)) |= alphaMask64
				*(*uint64)(unsafe.Add(row, off+8)) |= alphaMask64
				*(*uint64)(unsafe.Add(row, off+16)) |= alphaMask64
				*(*uint64)(unsafe.Add(row, off+24)) |= alphaMask64
			}
			for ; off+8 <= rowBytes; off += 8 {
				*(*uint64)(unsafe.Add(row, off)) |= alphaMask64
			}
			for ; off+4 <= rowBytes; off += 4 {
				*(*byte)(unsafe.Add(row, off+3)) = 255
			}
		}
		return
	}
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+rowBytes]
		for off := 3; off < rowBytes; off += 4 {
			row[off] = 255
		}
	}
}
func (s *SoftwareSurface) Skip() { s.args.Skip(s.lib) }

func (s *SoftwareSurface) ReportSwap() { s.args.ReportSwap(s.lib) }

func (s *SoftwareSurface) Close() {
	if s.context == 0 {
		return
	}
	s.lib.RenderContextSetUpdateCallback(s.context, 0, 0)
	surfaceCallbacks.Delete(s.id)
	s.lib.RenderContextFree(s.context)
	s.context = 0
	s.buffers = [frameSlots][]byte{}
}
