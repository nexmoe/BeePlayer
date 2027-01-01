package render

import (
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

const frameSlots = 4

type publishedFrame struct {
	picture      ui.VideoPicture
	generation   uint64
	presentation uint64
}

// A mailbox stores two slot numbers in one atomic word. Zero means no slot
// and real slots are numbered 1–4 in the word. A consumer racing a render
// can only claim the latest slot, which the producer already avoids.
type frameMailbox uint32

func (m frameMailbox) latest() int { return int(m&7) - 1 }
func (m frameMailbox) taken() int  { return int(m>>3&7) - 1 }
func (m frameMailbox) next() int {
	slot := (m.latest() + 1) % frameSlots
	if slot == m.taken() {
		slot = (slot + 1) % frameSlots
	}
	return slot
}

type frameSize struct{ w, h int }

type asyncSurface struct {
	ctrl         *mpv.Controller
	signal       chan struct{}
	calls        chan func(FrameSurface)
	stop         chan struct{}
	done         chan struct{}
	wake         func()
	size         atomic.Pointer[frameSize]
	force        atomic.Bool
	hdr          atomic.Bool
	hdrPeak      atomic.Int32
	rendered     atomic.Uint64
	presentation atomic.Uint64 // odd while hidden, changes at each visibility boundary
	output       atomic.Pointer[nativePresenter]
	hdrAvailable atomic.Bool
	mailbox      atomic.Uint32
	frames       [frameSlots]publishedFrame
	failure      atomic.Pointer[error]
}

// nativePresenter reads the IOSurface on the render thread. It returns once
// it has finished reading or reserved the buffer until its queued GPU work completes.
type nativePresenter interface {
	present(buffer uintptr, w, h int)
	drain(buffer uintptr)
	resetTextures()
	clear()
}

type hdrSurface interface {
	supportsHDR() bool
	setHDR(bool, *nativePresenter)
}

func newAsyncSurface(lib *mpv.Library, handle uintptr, ctrl *mpv.Controller, wake func()) (*asyncSurface, error) {
	return startAsyncSurface(func(signal chan struct{}) (FrameSurface, error) {
		return newPlatformSurface(lib, handle, ctrl, signal)
	}, ctrl, wake)
}

func startAsyncSurface(factory func(chan struct{}) (FrameSurface, error), ctrl *mpv.Controller, wake func()) (*asyncSurface, error) {
	s := &asyncSurface{ctrl: ctrl, signal: make(chan struct{}, 1), calls: make(chan func(FrameSurface)),
		stop: make(chan struct{}), done: make(chan struct{}), wake: wake}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(s.done)
		surface, err := factory(s.signal)
		if target, ok := surface.(hdrSurface); ok {
			s.hdrAvailable.Store(target.supportsHDR())
		}
		ready <- err
		if err == nil {
			defer surface.Close()
			s.run(surface)
		}
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return s, nil
}

func signalFrame(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}

type hdrChange struct {
	peak    int32
	enabled bool
	restore func() error
	err     error
}

func (s *asyncSurface) run(surface FrameSurface) {
	var size frameSize
	var hdr bool
	var peak int32
	var output *nativePresenter
	var restore func() error
	var changing chan hdrChange
	var generation uint64
	var lastSlowLog time.Time
	hdrTarget, _ := surface.(hdrSurface)
	for {
		select {
		case <-s.stop:
			if changing != nil {
				change := s.finishHDRChange(surface, changing)
				if change.err == nil {
					restore = change.restore
				}
			}
			if restore != nil {
				changing = make(chan hdrChange, 1)
				go s.configureHDR(false, 0, restore, changing)
				s.finishHDRChange(surface, changing)
			}
			return
		case call := <-s.calls:
			call(surface)
			continue
		case change := <-changing:
			changing = nil
			if change.err != nil {
				logger.Logf(logger.General, logger.LevelWarning, "configure video HDR: %v", change.err)
				s.hdr.Store(false)
				hdr, peak, restore = false, 0, nil
				hdrTarget.setHDR(false, output)
				s.hdrAvailable.Store(false)
			} else {
				hdr, peak, restore = change.enabled, change.peak, change.restore
				hdrTarget.setHDR(hdr, output)
			}
			s.force.Store(true)
		case <-s.signal:
		}

		if hdrTarget != nil {
			// Losing the native backend still requires an options rollback.
			// A pending transition drains first, then we consume the newest
			// request without rendering a frame for an obsolete screen.
			wanted := s.hdr.Load() && s.hdrAvailable.Load() && hdrTarget.supportsHDR()
			nextPeak := s.hdrPeak.Load()
			if changing == nil && (wanted != hdr || (wanted && peak != nextPeak)) {
				changing = make(chan hdrChange, 1)
				go s.configureHDR(wanted, nextPeak, restore, changing)
			}
			if target := s.output.Load(); target != output {
				output = target
				hdrTarget.setHDR(hdr, output)
				s.force.Store(true)
			}
		}
		// Consume the wake before Update. A callback arriving during or
		// after Update stays queued, even if Update reports no new frame.
		newFrame := surface.Update()&mpv.RenderUpdateFrame != 0
		next := s.size.Load()
		presentation := s.presentation.Load()
		if presentation&1 != 0 || changing != nil || next == nil || !validSurfaceSize(next.w, next.h) {
			// Advanced control also requires servicing updates when hidden.
			if newFrame {
				surface.Skip()
				surface.ReportSwap()
			}
			continue
		}
		if force := s.force.Swap(false); !force && !newFrame && size == *next {
			continue
		}
		size = *next
		slot := frameMailbox(s.mailbox.Load()).next()
		started := time.Now()
		pic, err := surface.Render(size.w, size.h, slot)
		if err == nil {
			generation++
			if newFrame {
				s.rendered.Add(1)
			}
			s.frames[slot] = publishedFrame{picture: pic, generation: generation, presentation: presentation}
			s.failure.Store(nil)
			s.publish(slot)
			surface.ReportSwap()
			if s.hdrAvailable.Load() && !hdrTarget.supportsHDR() {
				s.hdrAvailable.Store(false)
				signalFrame(s.signal)
			}
		} else {
			s.failure.Store(&err)
			// A target failure may occur before mpv took the pending image.
			surface.Skip()
			surface.ReportSwap()
			if hdr {
				s.hdr.Store(false)
				s.hdrAvailable.Store(false)
				signalFrame(s.signal)
			}
		}
		elapsed := time.Since(started)
		if elapsed > 33*time.Millisecond && time.Since(lastSlowLog) >= 5*time.Second {
			detail := ""
			if backend, ok := surface.(interface{ timings() string }); ok {
				detail = backend.timings()
			}
			logger.Logf(logger.General, logger.LevelWarning, "slow video render: %s (%dx%d) %s", elapsed.Round(time.Millisecond), size.w, size.h, detail)
			lastSlowLog = time.Now()
		}
		if s.wake != nil && (pic != (ui.VideoPicture{}) || err != nil) {
			s.wake()
		}
	}
}

// A synchronous mpv property command may need the advanced-control renderer
// to service its dispatch queue even while we are closing.
func (s *asyncSurface) finishHDRChange(surface FrameSurface, changing <-chan hdrChange) hdrChange {
	for {
		select {
		case change := <-changing:
			return change
		case <-s.signal:
			if surface.Update()&mpv.RenderUpdateFrame != 0 {
				surface.Skip()
				surface.ReportSwap()
			}
		}
	}
}

func (s *asyncSurface) configureHDR(enabled bool, peak int32, restore func() error, done chan<- hdrChange) {
	change := hdrChange{enabled: enabled, peak: peak}
	if restore != nil {
		change.err = restore()
	}
	if change.err == nil && enabled {
		// In the floating-point path mpv's automatic target compresses
		// highlights below reference white when the OS exposes only a
		// headroom ratio. Retain the tested EDR fallback in that case.
		if peak == 0 {
			change.restore, change.err = s.ctrl.ConfigureHDROutput()
		} else {
			change.restore, change.err = s.ctrl.ConfigureHDROutputAtPeak(int(peak))
		}
	}
	done <- change
}

func (s *asyncSurface) forceRedraw() {
	s.force.Store(true)
	signalFrame(s.signal)
}

func (s *asyncSurface) resize(w, h int) {
	if old := s.size.Load(); old == nil || old.w != w || old.h != h {
		s.size.Store(&frameSize{w, h})
		signalFrame(s.signal)
	}
}

func (s *asyncSurface) publish(slot int) {
	for {
		old := s.mailbox.Load()
		if s.mailbox.CompareAndSwap(old, old&^7|uint32(slot+1)) {
			return
		}
	}
}

func (s *asyncSurface) takeFrame() publishedFrame {
	for {
		old := s.mailbox.Load()
		slot := frameMailbox(old).latest()
		if slot < 0 {
			return publishedFrame{}
		}
		if frameMailbox(old).taken() == slot || s.mailbox.CompareAndSwap(old, uint32(slot+1)<<3|uint32(slot+1)) {
			return s.frames[slot]
		}
	}
}

func (s *asyncSurface) Close() { close(s.stop); <-s.done }

func (s *asyncSurface) call(fn func(FrameSurface)) bool {
	done := make(chan struct{})
	select {
	case s.calls <- func(frame FrameSurface) { fn(frame); close(done) }:
		<-done
		return true
	case <-s.done:
		return false
	}
}
