package render

import (
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"runtime"
)

// FrameSurface owns its render context and all memory underlying pictures.
// Render must keep its previously returned picture valid until it returns a
// replacement. Close must run before the associated mpv handle is destroyed.
type FrameSurface interface {
	Render(width, height int) (ui.VideoPicture, error)
	Update() uint64
	Close()
}

// renderThreadSurface keeps all render calls on one OS thread. In particular,
// this keeps ordinary client API calls off libmpv's render thread.
type renderThreadSurface struct {
	calls   chan func()
	done    chan struct{}
	surface FrameSurface
}

func newFrameSurface(lib *mpv.Library, handle uintptr, wake func()) (FrameSurface, error) {
	return newThreadSurface(func() (FrameSurface, error) { return newPlatformSurface(lib, handle, wake) })
}
func newThreadSurface(factory func() (FrameSurface, error)) (FrameSurface, error) {
	s := &renderThreadSurface{calls: make(chan func()), done: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(s.done)
		var err error
		s.surface, err = factory()
		ready <- err
		if err != nil {
			return
		}
		for call := range s.calls {
			call()
		}
		s.surface.Close()
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return s, nil
}
func (s *renderThreadSurface) Update() uint64 {
	result := make(chan uint64, 1)
	s.calls <- func() { result <- s.surface.Update() }
	return <-result
}

func (s *renderThreadSurface) Render(w, h int) (ui.VideoPicture, error) {
	type result struct {
		p ui.VideoPicture
		e error
	}
	ch := make(chan result, 1)
	s.calls <- func() { p, e := s.surface.Render(w, h); ch <- result{p, e} }
	r := <-ch
	return r.p, r.e
}
func (s *renderThreadSurface) Close() { close(s.calls); <-s.done }
