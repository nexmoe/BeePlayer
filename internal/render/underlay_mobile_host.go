//go:build ios || android

package render

import (
	"errors"
	"runtime"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

type mobileUnderlay struct {
	engine *MPVRenderEngine
	output mobileOutput
	notify func(bool)
	view   *mobilebridge.VideoView
	hdr    bool
	active atomic.Bool
}

var _ EmbeddedUnderlay = (*mobileUnderlay)(nil)

func newMobileUnderlay(engine *MPVRenderEngine, notify func(bool), options []videoOutputOption) (UnderlayHost, error) {
	if engine == nil || !mobilebridge.Available() {
		return nil, ErrUnderlayUnavailable
	}
	ctrl := engine.controller()
	if ctrl == nil {
		return nil, ErrUnderlayUnavailable
	}
	h := &mobileUnderlay{engine: engine, notify: notify, output: mobileOutput{
		ctrl: ctrl, options: options, android: runtime.GOOS == "android",
	}}
	h.output.publish = func(active bool) {
		h.active.Store(active)
		engine.setUnderlayActive(active)
	}
	return h, nil
}

// Attach, Layout, SetHDR and Close are called on MyGo's main goroutine.
// The platform UI thread separately provides synchronous surface callbacks.
func (h *mobileUnderlay) Attach(handle uintptr) error {
	if handle == 0 || h.view != nil {
		return ErrUnderlayUnavailable
	}
	var win *mygo.Window
	for _, w := range mygo.Windows() {
		if !w.IsDestroyed() && w.NativeHandle() == handle {
			win = w
			break
		}
	}
	if win == nil || !h.engine.underlaySwitch.TryLock() {
		return ErrUnderlayUnavailable
	}
	view, err := mobilebridge.NewVideoView(win, h.hdr, h.surface)
	if err != nil {
		h.engine.underlaySwitch.Unlock()
		return errors.Join(ErrUnderlayUnavailable, err)
	}
	h.view = view
	if p := h.output.plane; p != nil {
		p.view = view
		go p.watch(&h.output)
	}
	// Mount before waiting for a surface: a hidden SurfaceView never creates
	// one. Keep it mounted across transient destruction and rotation.
	if h.notify != nil {
		h.notify(true)
	}
	return nil
}

func (h *mobileUnderlay) surface(event mobilebridge.SurfaceEvent) {
	active, err := h.output.event(event)
	if err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "mobile video surface: %v", err)
		if !active && h.notify != nil {
			h.notify(false)
		}
	}
}

func (h *mobileUnderlay) Active() bool { return h.active.Load() }
func (h *mobileUnderlay) PlatformView() ui.PlatformView {
	if h.view == nil {
		return nil
	}
	return h.view
}

func (h *mobileUnderlay) Layout(x, y, width, height, winH, scale float64) {
	if h.view != nil {
		h.view.Layout(x, y, width, height)
	}
}

func (h *mobileUnderlay) SetHDR(enabled bool) {
	if h.hdr == enabled {
		return
	}
	h.hdr = enabled
	if h.view != nil {
		h.view.SetHDR(enabled)
	}
}

func (h *mobileUnderlay) Close() {
	if h.view == nil {
		return
	}
	if p := h.output.plane; p != nil {
		close(p.stop)
	}
	if err := h.output.close(); err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "restore video output: %v", err)
	}
	h.view.Close()
	h.view = nil
	h.engine.underlaySwitch.Unlock()
	if h.notify != nil {
		h.notify(false)
	}
}
