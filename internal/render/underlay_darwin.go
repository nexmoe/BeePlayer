//go:build darwin && !ios

package render

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

var macVKClass struct {
	sync.Once
	view objc.Class
	err  error
}

var macVKEnvironment sync.Mutex

// The two native backends share NSView ownership and asynchronous rollback.
// macvk embeds the view itself. AVFoundation embeds its display layer.
type macVKUnderlay struct {
	avFoundation bool
	displayLayer objc.ID
	engine       *MPVRenderEngine
	ctrl         *mpv.Controller
	notify       func(bool)
	view         atomic.Uintptr
	active       atomic.Bool
	stop         chan struct{}
	closeOnce    sync.Once
	hdr          atomic.Bool
	wake         chan struct{}
	icd          string
}

// NewMacVKUnderlay probes the loaded libmpv without initializing a VO.
func NewMacVKUnderlay(engine *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	if engine == nil || engine.controller() == nil {
		return nil, ErrUnderlayUnavailable
	}
	ctrl := engine.controller()
	lib, _, err := ctrl.NativeHandle()
	if err != nil {
		return nil, errors.Join(ErrUnderlayUnavailable, err)
	}
	if !lib.MacVKEmbedding {
		return nil, fmt.Errorf("%w: libmpv lacks macvk NSView embedding", ErrUnderlayUnavailable)
	}
	// The temporary handle has no initialized AppKit objects.
	if err := lib.ProbeOptions(map[string]string{"vo": "gpu-next", "gpu-api": "vulkan", "gpu-context": "macvk"}); err != nil {
		return nil, errors.Join(ErrUnderlayUnavailable, err)
	}
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	dirs := []string{filepath.Join(filepath.Dir(exe), "..", "Frameworks"), filepath.Dir(exe)}
	if path := os.Getenv("BEEPLAYER_MPV_LIB"); path != "" {
		dirs = append(dirs, filepath.Dir(path))
	}
	for range 8 {
		dirs = append(dirs, filepath.Join(cwd, "deps", "darwin-"+runtime.GOARCH))
		parent := filepath.Dir(cwd)
		if parent == cwd {
			break
		}
		cwd = parent
	}
	icd := moltenVKICD(os.Getenv("VK_DRIVER_FILES"), os.Getenv("VK_ICD_FILENAMES"), dirs)
	if icd == "" {
		return nil, fmt.Errorf("%w: no MoltenVK manifest", ErrUnderlayUnavailable)
	}
	return &macVKUnderlay{engine: engine, ctrl: ctrl, notify: notify, stop: make(chan struct{}), wake: make(chan struct{}, 1), icd: icd}, nil
}

var loadAVFoundation = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/AVFoundation.framework/AVFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	return err
})

func newAVFoundationUnderlay(engine *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	if os.Getenv("BEEPLAYER_EXPERIMENTAL_AVFOUNDATION") != "1" || os.Getenv("PLEZY_DV_CONVERSION_MODE") == "hevc_strip" || engine == nil {
		return nil, ErrUnderlayUnavailable
	}
	ctrl := engine.controller()
	if ctrl == nil {
		return nil, ErrUnderlayUnavailable
	}
	mode, err := ctrl.GetString("options/hwdec")
	if err != nil || mode != "auto" && mode != "auto-safe" && mode != "videotoolbox" {
		return nil, ErrUnderlayUnavailable
	}
	lib, _, err := ctrl.NativeHandle()
	if err != nil {
		return nil, err
	}
	if err := lib.ProbeOptions(map[string]string{"vo": "avfoundation", "hwdec": "videotoolbox", "avfoundation-presentation": "host", "avfoundation-composite-osd": "yes"}); err != nil {
		return nil, err
	}
	if err := loadAVFoundation(); err != nil {
		return nil, err
	}
	return &macVKUnderlay{engine: engine, ctrl: ctrl, notify: notify, stop: make(chan struct{}), wake: make(chan struct{}, 1), avFoundation: true}, nil
}

func NewNativeUnderlay(engine *MPVRenderEngine, notify func(bool)) (UnderlayHost, error) {
	if h, err := newAVFoundationUnderlay(engine, notify); err == nil {
		return h, nil
	}
	return NewMacVKUnderlay(engine, notify)
}

func (h *macVKUnderlay) Attach(window uintptr) error {
	if window == 0 || h.view.Load() != 0 {
		return ErrUnderlayUnavailable
	}
	if err := loadEDR(); err != nil {
		return err
	}
	sel := objc.RegisterName
	macVKClass.Do(func() {
		macVKClass.view, macVKClass.err = objc.RegisterClass("BeePlayerMacVKUnderlay", objc.GetClass("NSView"), nil, nil, []objc.MethodDef{
			{Cmd: sel("hitTest:"), Fn: func(_ objc.ID, _ objc.SEL, _ edrPoint) objc.ID { return 0 }},
		})
	})
	if macVKClass.err != nil {
		return macVKClass.err
	}
	content := objc.ID(window).Send(sel("contentView"))
	if content == 0 {
		return ErrUnderlayUnavailable
	}
	view := objc.ID(macVKClass.view).Send(sel("new"))
	if view == 0 {
		return ErrUnderlayUnavailable
	}
	layerName := "CAMetalLayer"
	if h.avFoundation {
		layerName = "AVSampleBufferDisplayLayer"
	}
	cls := objc.GetClass(layerName)
	if cls == 0 {
		edrRelease(view)
		return ErrUnderlayUnavailable
	}
	layer := objc.ID(cls).Send(sel("new"))
	if layer == 0 {
		edrRelease(view)
		return ErrUnderlayUnavailable
	}
	if h.avFoundation {
		h.displayLayer = layer
	} else {
		layer.Send(sel("setWantsExtendedDynamicRangeContent:"), uintptr(1))
		edrAPI.drawableSize(layer, edrAPI.sizeSEL, edrSize{w: 1, h: 1})
	}
	view.Send(sel("setLayer:"), layer)
	view.Send(sel("setWantsLayer:"), uintptr(1))
	edrRelease(layer)
	content.Send(sel("addSubview:positioned:relativeTo:"), view, ^uintptr(0), uintptr(0))
	h.view.Store(uintptr(view))
	go h.run(view)
	return nil
}

func (h *macVKUnderlay) run(view objc.ID) {
	// This lock serializes switches across view replacement. No AppKit caller
	// waits for it or for mpv, whose VO can synchronously call the main queue.
	h.engine.underlaySwitch.Lock()
	defer h.engine.underlaySwitch.Unlock()
	defer mygo.RunOnMain(func() {
		h.view.Store(0)
		view.Send(objc.RegisterName("removeFromSuperview"))
		edrRelease(view)
	})
	select {
	case <-h.stop:
		return
	default:
	}
	var options []videoOutputOption
	expectedVO := "gpu-next"
	if h.avFoundation {
		expectedVO = "avfoundation"
		options = []videoOutputOption{
			{"wid", strconv.FormatUint(uint64(h.displayLayer), 10)},
			{"avfoundation-presentation", "host"}, {"avfoundation-composite-osd", "yes"}, {"hwdec", "videotoolbox"}, {"vo", expectedVO},
		}
	} else {
		if err := installMoltenVKEnvironment(h.icd); err != nil {
			if h.notify != nil {
				h.notify(false)
			}
			return
		}
		options = []videoOutputOption{
			{"wid", strconv.FormatUint(uint64(view), 10)},
			{"gpu-api", "vulkan"}, {"gpu-context", "macvk"},
			{"target-colorspace-hint", yesNo(h.hdr.Load())},
			{"vo", "gpu-next"},
		}
	}
	restore, err := switchVideoOutput(h.ctrl, options)
	if err != nil {
		if h.notify != nil {
			h.notify(false)
		}
		return
	}
	defer func() {
		restore()
		if h.Active() {
			h.setActive(false)
		} else if h.notify != nil {
			h.notify(false)
		}
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for {
		vo, err := h.ctrl.GetString("current-vo")
		ready := err == nil && vo == expectedVO
		if ready && h.avFoundation {
			hw, _ := h.ctrl.GetString("hwdec-current")
			configured, _ := h.ctrl.GetFlag("vo-configured")
			ready = hw == "videotoolbox" && configured
		}
		if ready {
			if !h.Active() {
				h.setActive(true)
				ticker.Reset(2 * time.Second)
			}
		} else if time.Now().After(deadline) {
			return
		}
		select {
		case <-h.stop:
			return
		case <-ticker.C:
		case <-h.wake:
			// Record the last value we own so restore preserves manual edits.
			for i, option := range options {
				if option.name != "target-colorspace-hint" {
					continue
				}
				key, next := "options/"+option.name, yesNo(h.hdr.Load())
				if value, err := h.ctrl.GetString(key); err != nil || value != option.value {
					continue
				}
				if err := h.ctrl.SetString(key, next); err != nil {
					return
				}
				options[i].value = next
			}
		}
	}
}

func (h *macVKUnderlay) setActive(v bool) {
	if h.active.Swap(v) != v {
		h.engine.setUnderlayActive(v)
		if h.notify != nil {
			h.notify(v)
		}
	}
}

func (h *macVKUnderlay) Layout(x, y, w, height, winH, scale float64) {
	if view := objc.ID(h.view.Load()); view != 0 {
		edrAPI.setFrame(view, edrAPI.frameSEL, edrRect{origin: edrPoint{x: x, y: winH - y - height}, size: edrSize{w: w, h: height}})
		if layer := view.Send(objc.RegisterName("layer")); layer != 0 && !h.avFoundation {
			edrAPI.drawableSize(layer, edrAPI.sizeSEL, edrSize{w: max(1, w*scale), h: max(1, height*scale)})
		}
	}
}
func (h *macVKUnderlay) SetHDR(enabled bool)           { h.hdr.Store(enabled); signalFrame(h.wake) }
func (h *macVKUnderlay) Active() bool                  { return h.active.Load() }
func (h *macVKUnderlay) Close()                        { h.closeOnce.Do(func() { close(h.stop) }) }
func (h *macVKUnderlay) NativeView() uintptr           { return h.view.Load() }
func (h *macVKUnderlay) PlatformView() ui.PlatformView { return h }

type edrUnderlay struct {
	*EDROutput
	active *atomic.Bool
}

func (e *MPVRenderEngine) NewEDRUnderlay(window uintptr, notify func(bool)) (UnderlayHost, error) {
	active := new(atomic.Bool)
	out, err := e.NewEDROutput(window, func(shown bool) {
		active.Store(shown)
		e.setUnderlayActive(shown)
		if notify != nil {
			notify(shown)
		}
	})
	if err != nil {
		return nil, err
	}
	return &edrUnderlay{EDROutput: out, active: active}, nil
}
func (o *edrUnderlay) Attach(uintptr) error { return nil }
func (o *edrUnderlay) SetHDR(enabled bool)  { o.engine.SetHDR(enabled) }
func (o *edrUnderlay) Active() bool         { return o.active.Load() }
func (o *edrUnderlay) Close() {
	o.SetHDR(false)
	o.active.Store(false)
	o.engine.setUnderlayActive(false)
	o.EDROutput.Close()
	o.engine.SetViewportSize(0, 0, 1)
}

// CGO_ENABLED=0 leaves Go's environment and libc's environment independent.
// Vulkan uses libc getenv; child processes inherit Go's environment.
func installMoltenVKEnvironment(icd string) error {
	macVKEnvironment.Lock()
	defer macVKEnvironment.Unlock()
	if os.Getenv("VK_DRIVER_FILES") != "" || os.Getenv("VK_ICD_FILENAMES") != "" {
		return nil
	}
	libc, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return err
	}
	defer purego.Dlclose(libc)
	addr, err := purego.Dlsym(libc, "setenv")
	if err != nil {
		return err
	}
	var setenv func(string, string, int32) int32
	purego.RegisterFunc(&setenv, addr)
	if rc := setenv("VK_DRIVER_FILES", icd, 0); rc != 0 {
		return fmt.Errorf("set Vulkan driver manifest: %d", rc)
	}
	return os.Setenv("VK_DRIVER_FILES", icd)
}
