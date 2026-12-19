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
		select {
		case v.(chan struct{}) <- struct{}{}:
		default:
		}
	}
	return 0
})

// SoftwareSurface renders with mpv's SW API and keeps two aligned BGRA buffers.
type SoftwareSurface struct {
	lib     *mpv.Library
	context uintptr
	id      uintptr
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	buffers [2][]byte
	index   int
}

func NewSoftwareSurface(lib *mpv.Library, handle uintptr, wake func()) (*SoftwareSurface, error) {
	if lib == nil || handle == 0 {
		return nil, errors.New("invalid mpv handle")
	}
	s := &SoftwareSurface{lib: lib, id: uintptr(callbackID.Add(1)), wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	api := []byte{'s', 'w', 0}
	params := []mpv.RenderParam{{Type: 1, Data: unsafe.Pointer(&api[0])}, {}}
	rc := lib.RenderContextCreate(&s.context, handle, &params[0])
	runtime.KeepAlive(api)
	runtime.KeepAlive(params)
	if rc < 0 {
		return nil, fmt.Errorf("create mpv software render context: %d", rc)
	}
	surfaceCallbacks.Store(s.id, s.wake)
	lib.RenderContextSetUpdateCallback(s.context, renderCallback, s.id)
	go func() {
		defer close(s.done)
		for {
			select {
			case <-s.wake:
				if wake != nil {
					go wake()
				}
			case <-s.stop:
				return
			}
		}
	}()
	return s, nil
}
func (s *SoftwareSurface) Update() uint64 { return s.lib.RenderContextUpdate(s.context) }
func (s *SoftwareSurface) Render(w, h int) (ui.VideoPicture, error) {
	if s.context == 0 {
		return ui.VideoPicture{}, errors.New("surface closed")
	}
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return ui.VideoPicture{}, errors.New("invalid surface size")
	}
	stride := (w*4 + 63) &^ 63
	size := stride * h
	s.index ^= 1
	if len(s.buffers[s.index]) != size+63 {
		s.buffers[s.index] = make([]byte, size+63)
	}
	storage := s.buffers[s.index]
	offset := int((-uintptr(unsafe.Pointer(&storage[0]))) & 63)
	pix := storage[offset : offset+size]
	if err := s.renderInto(pix, w, h, stride); err != nil {
		return ui.VideoPicture{}, err
	}
	return video.PictureBGRA(pix, stride, w, h), nil
}

// renderInto writes top-down BGRA rows for MyGo's software and IOSurface pictures.
func (s *SoftwareSurface) renderInto(pix []byte, w, h, stride int) error {
	wh := [2]int32{int32(w), int32(h)}
	st := uintptr(stride)
	format := []byte{'b', 'g', 'r', '0', 0}
	params := []mpv.RenderParam{{Type: 17, Data: unsafe.Pointer(&wh[0])}, {Type: 18, Data: unsafe.Pointer(&format[0])}, {Type: 19, Data: unsafe.Pointer(&st)}, {Type: 20, Data: unsafe.Pointer(&pix[0])}, {}}
	rc := s.lib.RenderContextRender(s.context, &params[0])
	runtime.KeepAlive(pix)
	runtime.KeepAlive(format)
	runtime.KeepAlive(wh)
	runtime.KeepAlive(st)
	runtime.KeepAlive(params)
	if rc < 0 {
		return fmt.Errorf("render mpv frame: %d", rc)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pix[y*stride+x*4+3] = 255
		}
	}
	return nil
}
func (s *SoftwareSurface) Close() {
	if s.context == 0 {
		return
	}
	s.lib.RenderContextSetUpdateCallback(s.context, 0, 0)
	surfaceCallbacks.Delete(s.id)
	close(s.stop)
	<-s.done
	s.lib.RenderContextFree(s.context)
	s.context = 0
	s.buffers = [2][]byte{}
}
