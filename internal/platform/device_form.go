package platform

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// FormFactor classifies the device layout class.
type FormFactor uint8

const (
	FormDesktop FormFactor = iota
	FormPhone
	FormTablet
	FormTV
)

// ViewportPosture refines mobile/foldable geometry so layouts adapt cleanly
// across standard phones (e.g. iPhone 17 402×874 DIP) and dual-display
// foldables (e.g. iPhone Duo folded cover 466×678 DIP, unfolded landscape
// 951×669 DIP, unfolded portrait 669×951 DIP).
type ViewportPosture uint8

const (
	PostureDesktop ViewportPosture = iota
	PosturePhoneStandard
	PosturePhoneLandscape
	PostureFoldableCover       // Short wide cover screen (e.g. iPhone Duo 466×678 DIP)
	PostureFoldableUnfolded    // Wide unfolded inner screen (e.g. iPhone Duo 951×669 DIP)
	PostureFoldableUnfoldedTal // Tall unfolded portrait inner screen (e.g. iPhone Duo 669×951 DIP)
	PostureTablet
)

var singleWindowOverride atomic.Int32 // 0 = auto, 1 = force single-window, 2 = force multi-window

// IsMobile reports whether the binary is running on iOS or Android.
func IsMobile() bool {
	return runtime.GOOS == "ios" || runtime.GOOS == "android"
}

type screenWatcher struct {
	fn       func()
	detectTV bool
}

var bigScreen struct {
	on, tv atomic.Bool
	sync.Mutex
	next     uint64
	watchers map[uint64]screenWatcher
}

// SetBigScreenMode changes the user preference independently of TV detection.
func SetBigScreenMode(on bool) {
	setScreenFlag(&bigScreen.on, on)
}

func setScreenFlag(flag *atomic.Bool, on bool) {
	bigScreen.Lock()
	if flag.Swap(on) == on {
		bigScreen.Unlock()
		return
	}
	callbacks := make([]func(), 0, len(bigScreen.watchers))
	for _, watcher := range bigScreen.watchers {
		if flag == &bigScreen.on || watcher.detectTV {
			callbacks = append(callbacks, watcher.fn)
		}
	}
	bigScreen.Unlock()
	for _, fn := range callbacks {
		fn()
	}
}

func IsBigScreen() bool { return bigScreen.on.Load() }

// WatchBigScreen subscribes to preference changes. Callbacks run on the
// caller's goroutine, outside the lock, and can unsubscribe themselves.
func WatchBigScreen(fn func()) func() { return watchScreen(fn, false) }

// WatchTVOrBigScreen also updates mounted views when the native TV probe finishes.
func WatchTVOrBigScreen(fn func()) func() { return watchScreen(fn, true) }

func watchScreen(fn func(), detectTV bool) func() {
	if fn == nil {
		return func() {}
	}
	bigScreen.Lock()
	if bigScreen.watchers == nil {
		bigScreen.watchers = make(map[uint64]screenWatcher)
	}
	bigScreen.next++
	id := bigScreen.next
	bigScreen.watchers[id] = screenWatcher{fn, detectTV}
	bigScreen.Unlock()
	return func() {
		bigScreen.Lock()
		delete(bigScreen.watchers, id)
		bigScreen.Unlock()
	}
}

// SetTVDeviceDetected records the Android Leanback capability reported by the host.
func SetTVDeviceDetected(on bool) { setScreenFlag(&bigScreen.tv, on) }

func IsTVOrBigScreen() bool { return IsBigScreen() || bigScreen.tv.Load() }

// IsSingleWindow reports whether the app must host Browse, Settings, Player,
// MiniPlayer, and auxiliary modals as routes inside a single root window
// rather than spawning desktop OS windows.
func IsSingleWindow() bool {
	switch singleWindowOverride.Load() {
	case 1:
		return true
	case 2:
		return false
	default:
		return IsMobile() || IsTVOrBigScreen()
	}
}

// SetSingleWindowOverride overrides IsSingleWindow for headless tests.
// Pass 0 to restore automatic GOOS detection, 1 to force single-window mode,
// or 2 to force desktop multi-window mode.
func SetSingleWindowOverride(mode int32) func() {
	prev := singleWindowOverride.Swap(mode)
	return func() { singleWindowOverride.Store(prev) }
}

// DeviceForm returns the active form factor from GOOS and viewport metrics.
func DeviceForm(viewportW, viewportH float32) FormFactor {
	return deviceForm(viewportW, viewportH, IsMobile())
}

func deviceForm(viewportW, viewportH float32, mobile bool) FormFactor {
	if IsTVOrBigScreen() {
		return FormTV
	}
	if !mobile {
		return FormDesktop
	}
	if viewportW <= 0 || viewportH <= 0 {
		return FormPhone
	}
	shortEdge := min(viewportW, viewportH)
	longEdge := max(viewportW, viewportH)
	// Foldable inner displays (iPhone Duo 669×951 / 951×669 DIP) and iPads/tablets
	// have a short edge >= 600 DIP and long edge >= 900 DIP.
	if shortEdge >= 600 && longEdge >= 900 {
		return FormTablet
	}
	return FormPhone
}

// ClassifyPosture classifies a viewport into a responsive posture, giving
// foldable devices like iPhone Duo first-class ergonomics in every fold state
// while also letting narrow/short viewports on desktop test identically.
func ClassifyPosture(viewportW, viewportH float32) ViewportPosture {
	return classifyPosture(viewportW, viewportH, IsMobile())
}

func classifyPosture(viewportW, viewportH float32, mobile bool) ViewportPosture {
	if viewportW <= 0 || viewportH <= 0 {
		if mobile {
			return PosturePhoneStandard
		}
		return PostureDesktop
	}
	// Foldable cover screen: wide phone (430..540 DIP) with compact height (<= 730 DIP),
	// e.g. iPhone Duo folded cover 466×678 DIP.
	if viewportW >= 430 && viewportW <= 540 && viewportH >= 560 && viewportH <= 730 {
		return PostureFoldableCover
	}
	// Foldable unfolded portrait inner screen: e.g. iPhone Duo 669×951 DIP.
	if viewportW >= 620 && viewportW < 740 && viewportH >= 840 {
		return PostureFoldableUnfoldedTal
	}
	// Foldable unfolded landscape inner screen: wide (840..1040 DIP) and short (580..730 DIP),
	// e.g. iPhone Duo 951×669 DIP.
	if viewportW >= 840 && viewportW <= 1040 && viewportH >= 580 && viewportH <= 730 && mobile {
		return PostureFoldableUnfolded
	}
	if !mobile {
		return PostureDesktop
	}
	if viewportW > viewportH && viewportH <= 500 {
		return PosturePhoneLandscape
	}
	if min(viewportW, viewportH) >= 600 {
		return PostureTablet
	}
	return PosturePhoneStandard
}

// IsShortViewport reports whether vertical space is constrained (e.g. iPhone Duo
// folded 466×678, unfolded landscape 951×669, or landscape phone), where hero
// artwork and vertical chrome should tighten proportionally to stay airy.
func IsShortViewport(viewportH float32) bool {
	return viewportH > 0 && viewportH <= 710
}
