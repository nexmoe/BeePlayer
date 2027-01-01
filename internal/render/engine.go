package render

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/diagnostics"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// MPVRenderEngine adapts libmpv to MyGo's VideoEngine.
type MPVRenderEngine struct {
	framePacer                          *diagnostics.FramePacer
	mu                                  sync.Mutex
	ctrl                                *mpv.Controller
	detach                              func()
	closeDone                           chan struct{}
	surface                             *asyncSurface
	wake                                func()
	seekHandler                         func(time.Duration)
	seekWake                            chan struct{}
	seekTarget                          time.Duration
	seekPending                         bool
	dirty, have, closed                 bool
	picture                             ui.VideoPicture
	generation                          uint64
	state                               ui.VideoState
	err                                 error
	position, duration                  time.Duration
	width, height, viewportW, viewportH int
	scale                               float64
	hdr                                 bool
	hdrPeak                             int
	videoPlane                          atomic.Bool
	planeConvert                        atomic.Bool
	planeRequest                        atomic.Pointer[videoPlaneRequest]
	suppressed                          bool
	requestedMode                       RenderMode
	underlayActive                      atomic.Bool
	underlaySwitch                      sync.Mutex
	lastSlowFrameLog                    atomic.Int64
	frameWakePending                    atomic.Bool
}

var _ ui.VideoEngine = (*MPVRenderEngine)(nil)

func NewMPVRenderEngine() *MPVRenderEngine {
	return &MPVRenderEngine{state: ui.VideoLoading, scale: 1, framePacer: diagnostics.NewFramePacer()}
}

// FrameStats samples the rendering history without acquiring the surface lock.
func (e *MPVRenderEngine) FrameStats() diagnostics.FramePacerSnapshot {
	return e.framePacer.Snapshot()
}

// SetRenderMode records the requested strategy. The shared renderer remains
// active until a native host has been initialized successfully.
func (e *MPVRenderEngine) SetRenderMode(mode RenderMode) error {
	if mode > RenderModeSharedTexture {
		return errors.New("invalid render mode")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("engine closed")
	}
	e.requestedMode = mode
	return nil
}

// RenderModes returns the requested mode and the mode actually presenting
// video. The existing shared renderer is the safe fallback on every platform.
func (e *MPVRenderEngine) RenderModes() (requested, active RenderMode) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.underlayActive.Load() {
		return e.requestedMode, RenderModeNativeUnderlay
	}
	return e.requestedMode, RenderModeSharedTexture
}
func (e *MPVRenderEngine) setUnderlayActive(active bool) {
	e.underlayActive.Store(active)
	if active {
		e.releaseSharedBuffers()
	}
}

func (e *MPVRenderEngine) releaseSharedBuffers() {
	e.mu.Lock()
	s := e.surface
	e.mu.Unlock()
	if s == nil {
		return
	}
	s.call(func(surface FrameSurface) {
		if releasable, ok := surface.(interface{ releasePool() }); ok {
			releasable.releasePool()
		}
	})
}

func (e *MPVRenderEngine) AttachMPV(c *mpv.Controller) error {
	if c == nil {
		return errors.New("nil mpv controller")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("engine closed")
	}
	if e.surface != nil {
		return errors.New("engine already attached")
	}
	detach, err := c.AttachNative(func(l *mpv.Library, h uintptr) error {
		s, err := newAsyncSurface(l, h, c, e.onUpdate)
		if err != nil {
			return err
		}
		s.hdrPeak.Store(int32(e.hdrPeak))
		if e.suppressed {
			s.presentation.Store(1)
		}
		s.hdr.Store(e.hdr)
		e.surface = s
		return nil
	}, func() { _ = e.Close() })
	if err != nil {
		return err
	}
	e.detach = detach
	e.ctrl = c
	e.dirty = true
	return nil
}
func (e *MPVRenderEngine) onUpdate() {
	if e.frameWakePending.Swap(true) {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.dirty = true
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}
func (e *MPVRenderEngine) SetWake(f func()) {
	e.mu.Lock()
	e.wake = f
	pending := e.dirty
	e.mu.Unlock()
	if f != nil && pending {
		f()
	}
}
func (e *MPVRenderEngine) Frame(_ time.Time) (ui.VideoPicture, bool, bool) {
	started := time.Now()
	defer func() {
		elapsed := time.Since(started)
		if e.framePacer != nil {
			e.framePacer.Record(elapsed)
		}
		if elapsed <= 33*time.Millisecond {
			return
		}
		now := time.Now().UnixNano()
		last := e.lastSlowFrameLog.Load()
		if now-last >= int64(5*time.Second) && e.lastSlowFrameLog.CompareAndSwap(last, now) {
			logger.Logf(logger.General, logger.LevelWarning, "slow video Frame: %s", elapsed.Round(time.Millisecond))
		}
	}()
	e.mu.Lock()
	defer e.mu.Unlock()
	// Clear before taking the latest frame. A later publication can schedule
	// a new wake even if one arrived during this Frame call.
	e.frameWakePending.Store(false)
	if e.closed || e.surface == nil {
		return ui.VideoPicture{}, false, false
	}
	if e.suppressed {
		e.dirty = false
		return ui.VideoPicture{}, false, false
	}
	if !e.dirty {
		return e.picture, false, e.have
	}
	w, h := e.viewportW, e.viewportH
	if w <= 0 || h <= 0 {
		w, h = e.width, e.height
	}
	if w <= 0 || h <= 0 {
		return e.picture, false, e.have
	}
	e.surface.resize(w, h)
	frame := e.surface.takeFrame()
	e.dirty = false
	if err := e.surface.failure.Load(); err != nil {
		e.err = *err
		e.state = ui.VideoFailed
		return e.picture, false, e.have
	}
	if frame.presentation != e.surface.presentation.Load() || frame.generation == 0 || frame.generation < e.generation || frame.picture == (ui.VideoPicture{}) {
		return e.picture, false, e.have
	}
	changed := frame.generation != e.generation
	e.generation = frame.generation
	e.picture = frame.picture
	e.have = true
	if e.state == ui.VideoLoading || e.state == ui.VideoFailed {
		e.state, e.err = ui.VideoReady, nil
	}
	return e.picture, changed, true
}
func (e *MPVRenderEngine) Interval() time.Duration { return 0 }
func (e *MPVRenderEngine) State() (ui.VideoState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state, e.err
}
func (e *MPVRenderEngine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.width, e.height
}
func (e *MPVRenderEngine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.duration
}
func (e *MPVRenderEngine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.position
}
func (e *MPVRenderEngine) controller() *mpv.Controller {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ctrl
}
func (e *MPVRenderEngine) Play() {
	if c := e.controller(); c != nil {
		_ = c.SetFlag("pause", false)
	}
}
func (e *MPVRenderEngine) Pause() {
	if c := e.controller(); c != nil {
		_ = c.SetFlag("pause", true)
	}
}

// SetSeekHandler routes view seeks through the player's non-blocking queue.
func (e *MPVRenderEngine) SetSeekHandler(handler func(time.Duration)) {
	e.mu.Lock()
	e.seekHandler = handler
	e.mu.Unlock()
}
func (e *MPVRenderEngine) Seek(d time.Duration) {
	e.mu.Lock()
	handler := e.seekHandler
	if handler != nil {
		e.mu.Unlock()
		handler(d)
		return
	}
	if e.closed || e.ctrl == nil {
		e.mu.Unlock()
		return
	}
	if e.seekWake == nil {
		e.seekWake = make(chan struct{}, 1)
		go e.runSeekWorker(e.seekWake)
	}
	e.seekTarget, e.seekPending = d, true
	select {
	case e.seekWake <- struct{}{}:
	default:
	}
	e.mu.Unlock()
}

func (e *MPVRenderEngine) runSeekWorker(wake <-chan struct{}) {
	for range wake {
		e.mu.Lock()
		target, pending, ctrl := e.seekTarget, e.seekPending, e.ctrl
		e.seekPending = false
		e.mu.Unlock()
		if pending && ctrl != nil {
			_ = ctrl.CommandAsync(0, "seek", strconv.FormatFloat(target.Seconds(), 'f', -1, 64), "absolute")
		}
	}
}

func (e *MPVRenderEngine) SetLoop(b bool) {
	if c := e.controller(); c != nil {
		v := "no"
		if b {
			v = "inf"
		}
		_ = c.SetString("loop-file", v)
	}
}
func (e *MPVRenderEngine) SetRate(v float64) {
	if c := e.controller(); c != nil {
		_ = c.SetDouble("speed", v)
	}
}
func (e *MPVRenderEngine) SetVolume(v float64) {
	if c := e.controller(); c != nil {
		_ = c.SetDouble("volume", v*100)
	}
}
func (e *MPVRenderEngine) SetMuted(v bool) {
	if c := e.controller(); c != nil {
		_ = c.SetFlag("mute", v)
	}
}
func (e *MPVRenderEngine) Close() error {
	e.mu.Lock()
	if e.closed {
		done := e.closeDone
		e.mu.Unlock()
		if done != nil {
			<-done
		}
		return nil
	}
	e.closed = true
	e.closeDone = make(chan struct{})
	done := e.closeDone
	s, detach := e.surface, e.detach
	e.surface = nil
	e.detach = nil
	e.ctrl = nil
	e.wake = nil
	e.seekHandler = nil
	if e.seekWake != nil {
		close(e.seekWake)
		e.seekWake = nil
	}
	e.picture = ui.VideoPicture{}
	e.have = false
	e.mu.Unlock()
	if s != nil {
		s.Close()
	}
	if detach != nil {
		detach()
	}
	close(done)
	return nil
}
func (e *MPVRenderEngine) Uninit() { _ = e.Close() }
func (e *MPVRenderEngine) SetViewportSize(w, h int, scale float64) {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	e.mu.Lock()
	px, py := int(float64(w)*scale), int(float64(h)*scale)
	if px == e.viewportW && py == e.viewportH && scale == e.scale {
		e.mu.Unlock()
		return
	}
	e.viewportW, e.viewportH = px, py
	e.scale = scale
	if e.surface != nil {
		w, h := e.viewportW, e.viewportH
		if w <= 0 || h <= 0 {
			w, h = e.width, e.height
		}
		e.surface.resize(w, h)
	}
	e.dirty = true
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}
func (e *MPVRenderEngine) SetHDR(enabled bool) {
	e.mu.Lock()
	if e.hdr != enabled {
		e.hdr = enabled
		if e.surface != nil {
			e.surface.hdr.Store(enabled)
			e.surface.forceRedraw()
		}
	}
	e.mu.Unlock()
}
func (e *MPVRenderEngine) ForceRedraw() {
	e.mu.Lock()
	if e.surface != nil {
		e.surface.forceRedraw()
	}
	e.dirty = true
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}
func (e *MPVRenderEngine) UpdatePlaybackMetrics(state ui.VideoState, pos, dur time.Duration, w, h int, err error) {
	e.mu.Lock()
	sizeChanged := e.width != w || e.height != h
	changed := e.state != state || sizeChanged
	e.dirty = e.dirty || sizeChanged
	e.state = state
	e.position = pos
	e.duration = dur
	e.width = w
	e.height = h
	e.err = err
	wake := e.wake
	e.mu.Unlock()
	if changed && wake != nil {
		wake()
	}
}

// VideoPlaneActive reports a configured Android decoder plane. It does not
// imply that the decoder or the sink accepted dynamic metadata.
func (e *MPVRenderEngine) VideoPlaneActive() bool { return e.videoPlane.Load() }

// FrameSerial counts new pictures rendered by libmpv's shared surface. The
// native VO path bypasses that surface and must be observed separately.
func (e *MPVRenderEngine) FrameSerial() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.surface == nil {
		return 0
	}
	return e.surface.rendered.Load()
}

func (e *MPVRenderEngine) HDRSurfaceAvailable() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.surface != nil && e.surface.hdrAvailable.Load()
}

// SetHDRPeak changes the current or next floating-point renderer. Zero uses
// the tested EDR fallback. An SDR surface never acquires HDR options.
func (e *MPVRenderEngine) SetHDRPeak(nits int) {
	if nits < 10 || nits > 10000 {
		nits = 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.hdrPeak == nits {
		return
	}
	e.hdrPeak = nits
	if s := e.surface; s != nil {
		s.hdrPeak.Store(int32(nits))
		if e.hdr {
			signalFrame(s.signal)
		}
	}
}

// SetVideoSuppressed hides old and pending frames while the player validates
// the selected track. Keep advancing libmpv's render queue while hidden.
func (e *MPVRenderEngine) SetVideoSuppressed(hidden bool) {
	e.mu.Lock()
	if e.closed || e.suppressed == hidden {
		e.mu.Unlock()
		return
	}
	e.suppressed, e.have, e.dirty = hidden, false, true
	e.picture = ui.VideoPicture{}
	if s := e.surface; s != nil {
		// A frame in flight when the gate closed must also stay hidden
		// after it reopens. A fresh render carries the new serial.
		s.presentation.Add(1)
		s.forceRedraw()
	}
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}
