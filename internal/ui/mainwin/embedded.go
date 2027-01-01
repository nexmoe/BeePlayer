package mainwin

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// SetEmbeddedHost switches this MainWindow into single-window embedded route
// mode (used on iOS, Android, TV, and single-window tests) so it renders inside
// WelcomeWindow rather than opening an independent desktop OS window.
func (w *MainWindow) SetEmbeddedHost(hostWin func() *mygo.Window, onClose, onMinimize func()) {
	w.mu.Lock()
	w.embedded = true
	w.embeddedHostWin = hostWin
	w.embeddedOnClose = onClose
	w.embeddedOnMin = onMinimize
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		// Unmount the desktop video surface before handing it to the host.
		w.desktopMounted.Set(false)
		win.Hide()
	}
}

// DetachEmbeddedHost returns playback to the desktop without closing the core.
func (w *MainWindow) DetachEmbeddedHost() {
	w.mu.Lock()
	w.embedded = false
	w.embeddedHostWin, w.embeddedOnClose, w.embeddedOnMin = nil, nil, nil
	w.mu.Unlock()
	w.desktopMounted.Set(true)
}

// IsEmbedded reports whether MainWindow is mounted as an inline page route
// inside a single-window root shell.
func (w *MainWindow) IsEmbedded() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.embedded
}

// EmbeddedView returns a view closure suitable for mounting inside WelcomeWindow's
// single-window Player Route layer.
func (w *MainWindow) EmbeddedView() func() {
	return func() {
		w.mu.Lock()
		if !w.embedded {
			w.embedded = true
		}
		w.mu.Unlock()

		// Sync mobile system bars (status bar + home indicator) with OSC visibility.
		if platform.IsMobile() {
			ui.Effect(func() {
				vis := w.shouldShowFadeableControls()
				mygo.SystemBars.SetHidden(!vis)
			})
			ui.OnCleanup(func() {
				mygo.SystemBars.SetHidden(false)
				mygo.SetOrientations(mygo.OrientationAny)
				w.embeddedLandscape.Store(false)
			})
		}

		w.view()
	}
}

// Core returns the underlying player core for this window.
func (w *MainWindow) Core() *player.Core {
	return w.core
}

// CurrentSnapshot returns the latest playback snapshot without subscribing.
func (w *MainWindow) CurrentSnapshot() player.Snapshot {
	if w.snapSig != nil {
		return w.snapSig.Peek()
	}
	if w.core != nil && w.core.Info != nil {
		return w.core.Info.Snapshot()
	}
	return player.Snapshot{}
}

// TogglePlayPause toggles playback state for embedded MiniPlayer / Player Route controls.
func (w *MainWindow) TogglePlayPause() {
	if w.core == nil {
		return
	}
	if w.CurrentSnapshot().State == model.StatePlaying {
		_ = w.core.Pause()
	} else {
		_ = w.core.Play()
	}
}

// WatchSnapshot subscribes to playback snapshot changes and returns an unsubscribe closure.
func (w *MainWindow) WatchSnapshot(onChange func()) func() {
	if w.core == nil || w.core.Info == nil || onChange == nil {
		return func() {}
	}
	return w.core.Info.OnChange(onChange)
}

func (w *MainWindow) requestEmbeddedClose() {
	w.mu.Lock()
	fn := w.embeddedOnClose
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (w *MainWindow) requestEmbeddedMinimize() {
	w.mu.Lock()
	fn := w.embeddedOnMin
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (w *MainWindow) toggleMobileOrientation() {
	next := !w.embeddedLandscape.Load()
	w.embeddedLandscape.Store(next)
	if !platform.IsMobile() {
		return
	}
	if next {
		mygo.SetOrientations(mygo.OrientationLandscape)
	} else {
		mygo.SetOrientations(mygo.OrientationPortrait)
	}
}

// HorizontalFoldDivision detects a horizontal half-open hinge division (such as
// iPhone Duo in tabletop/flex posture via iOS 27.1+ Context.Reserved().Divisions).
// Returns the upper pane height above the fold and the lower pane bottom space.
func HorizontalFoldDivision(res ui.Reserved, winW, winH float32) (topH, bottomReserve float32, ok bool) {
	if winW <= 0 || winH <= 0 {
		return 0, 0, false
	}
	for _, d := range res.Divisions {
		if d.W >= winW*0.60 && d.Y >= 120 && d.Y+d.H <= winH-120 {
			return d.Y, max(float32(0), winH-d.Y), true
		}
	}
	return 0, 0, false
}
