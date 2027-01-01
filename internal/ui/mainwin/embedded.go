package mainwin

import (
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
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

		w.view()
	}
}

func shouldHideMobileSystemBars(winW, winH float32, controlsVisible bool) bool {
	if winW > winH && winW > 0 {
		// Mobile landscape: always keep system bars hidden for true cinema fullscreen.
		return true
	}
	// Mobile portrait: show light system bars only while controls are visible.
	return !controlsVisible
}

// bindMobileSystemBars syncs mobile status/navigation bars with OSC visibility
// and restores BarStyleAuto + visible bars on cleanup. Called from MainWindow.view()
// so both standalone and embedded mobile players behave identically.
func (w *MainWindow) bindMobileSystemBars() {
	winSize := ui.Current().Size()
	// Keep embeddedLandscapeSig in sync with live viewport aspect so physical device
	// rotation updates the bottom-right mobile fullscreen button icon automatically.
	ui.Watch(func() bool {
		sz := winSize.Get()
		return sz.Width > 0 && sz.Height > 0 && sz.Width > sz.Height
	}, func(isLand, _ bool) {
		if !w.isMobileChromePeek() {
			return
		}
		w.embeddedLandscape.Store(isLand)
		if w.embeddedLandscapeSig != nil && w.embeddedLandscapeSig.Peek() != isLand {
			w.embeddedLandscapeSig.Set(isLand)
		}
	})
	if !platform.IsMobile() {
		return
	}
	ui.Effect(func() {
		sz := winSize.Get()
		vis := w.shouldShowFadeableControls()
		hide := shouldHideMobileSystemBars(sz.Width, sz.Height, vis)
		if !hide {
			mygo.SystemBars.SetStyle(mygo.BarStyleLight)
		}
		mygo.SystemBars.SetHidden(hide)
	})
	ui.OnCleanup(func() {
		mygo.SystemBars.SetStyle(mygo.BarStyleAuto)
		mygo.SystemBars.SetHidden(false)
		mygo.SetOrientations(mygo.OrientationAny)
		w.embeddedLandscape.Store(false)
		if w.embeddedLandscapeSig != nil {
			w.embeddedLandscapeSig.Set(false)
		}
	})
}

func (w *MainWindow) isMobileChrome() bool {
	return (w.IsEmbedded() || platform.IsMobile()) && !w.isBigScreen()
}

func (w *MainWindow) isMobileChromePeek() bool {
	return (w.IsEmbedded() || platform.IsMobile()) && !w.isBigScreenPeek()
}

func (w *MainWindow) supportsMobilePIP() bool {
	if w.goos == "ios" || (w.goos == "" && runtime.GOOS == "ios") {
		return false
	}
	return w.actions.TogglePIP != nil || mobilebridge.Available()
}

const (
	// Maximum physical hardware cutout / Dynamic Island / notch horizontal inset in landscape.
	// iPhone 14 Pro–17 Pro Max Dynamic Island safeAreaInsets are ~59–62 DIP; Android cutouts ~24–48 DIP.
	// Asymmetric single-edge insets >= 76 DIP (e.g. 84–100 DIP) come from hidden floating tab bars
	// on unfolded foldables/tablets rather than physical screen cutouts.
	mobileMaxHardwareSideInset float32 = 68
	mobileTabBarArtifactMin    float32 = 76
)

func mobileHorizontalCutoutInset(safe ui.Insets) float32 {
	l := max(float32(0), safe.Left)
	r := max(float32(0), safe.Right)
	if l == 0 && r >= mobileTabBarArtifactMin {
		r = 0
	} else if r == 0 && l >= mobileTabBarArtifactMin {
		l = 0
	}
	sym := min(max(l, r), mobileMaxHardwareSideInset)
	if sym > 0 && sym < 48 {
		// Android / legacy notch cutouts sit flush against the hardware cutout; add small breathing room.
		sym = min(float32(48), sym+8)
	}
	return sym
}

// ComputeMobilePlayerOuterInsets returns clean, symmetric outer margins for mobile
// player overlays (top bar, bottom OSC, skip pill, top-center HUD, and landscape sheets).
//   - Landscape (winW > winH): Left == Right == max(pad, hardwareCutoutInset) so controls
//     symmetrically clear Dynamic Island / notch / camera cutouts (e.g. 59–62 DIP on iPhone 17),
//     while ignoring asymmetric floating tab-bar artifacts (>= 76 DIP on one side only).
//     Bottom clears the landscape Home Indicator cleanly without dock bloat.
//   - Portrait (winH >= winW): Left == Right == max(pad, hardwareCutoutInset),
//     Top clears physical status bar / Dynamic Island, Bottom clears Home Indicator.
func ComputeMobilePlayerOuterInsets(winW, winH float32, safe ui.Insets) (top, right, bottom, left float32) {
	pad := float32(16)
	if winW >= 560 {
		pad = 20
	}
	side := max(pad, mobileHorizontalCutoutInset(safe))
	safeBottom := max(float32(0), safe.Bottom)
	if winW > winH {
		bottom = max(pad, min(safeBottom, float32(24)))
		return pad, side, bottom, side
	}
	safeTop := max(float32(0), safe.Top)
	top = max(pad, min(safeTop, float32(68)))
	bottom = max(pad, min(safeBottom, float32(34)))
	return top, side, bottom, side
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
	w.PrepareExitTransition()
	w.mu.Lock()
	fn := w.embeddedOnClose
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// PrepareExitTransition immediately hides transient player chrome (OSC, titlebar,
// sheets, popovers, OSD, and touch HUDs) when closing an embedded player route so
// the exit collapse spring animates a clean frozen video frame with zero Liquid
// Glass backdrop blur churn.
func (w *MainWindow) PrepareExitTransition() {
	w.CancelPlaybackPreparation()
	w.dispatch(func() {
		w.cancelControlsAutoHide()
		w.closeOSCPopovers()
		w.closeMobileSheets()
		w.cancelTouchGesture()
		w.cancelTouchDoubleTap()
		w.controlsVisible.Set(false)
		w.clearThumbnailPeek()
		if w.unlockPromptVisibleSig != nil {
			w.unlockPromptVisibleSig.Set(false)
		}
		if w.osdVisibleSig != nil {
			w.osdVisibleSig.Set(false)
		}
	})
}

func (w *MainWindow) requestEmbeddedMinimize() {
	w.mu.Lock()
	fn := w.embeddedOnMin
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// IsPortraitVideoSnapshot reports whether snap represents a vertical/portrait video
// (height > width after accounting for display aspect and rotation).
func IsPortraitVideoSnapshot(snap player.Snapshot) bool {
	vw, vh := playbackVideoSize(snap)
	return vw > 0 && vh > 0 && vh > vw
}

func (w *MainWindow) isMobileFullscreenActive() bool {
	if IsPortraitVideoSnapshot(w.snapSig.Get()) {
		return w.videoFillSig != nil && w.videoFillSig.Get()
	}
	if w.embeddedLandscapeSig != nil {
		return w.embeddedLandscapeSig.Get()
	}
	return w.embeddedLandscape.Load()
}

// toggleMobileSmartFullscreen adapts the bottom-right fullscreen button to the video:
//   - Portrait video (vh > vw): stays in portrait and toggles full-bleed vertical fill.
//   - Landscape video (vw >= vh or unknown): rotates into landscape (allowing automatic
//     left/right landscape flip with the phone), and tapping again returns to portrait
//     before releasing orientation lock back to auto-rotation.
func (w *MainWindow) toggleMobileSmartFullscreen() {
	snap := w.CurrentSnapshot()
	if IsPortraitVideoSnapshot(snap) {
		w.toggleVideoFill()
		return
	}

	next := !w.embeddedLandscape.Load()
	w.embeddedLandscape.Store(next)
	if w.embeddedLandscapeSig != nil {
		w.embeddedLandscapeSig.Set(next)
	}
	if !next && w.IsVideoFillEnabled() {
		w.SetVideoFill(false)
	}
	mygo.Haptics.Selection()
	if !platform.IsMobile() {
		return
	}
	if next {
		// OrientationLandscape includes both LandscapeLeft and LandscapeRight,
		// so iOS/Android automatically flips landscape side as the user turns the phone.
		mygo.SetOrientations(mygo.OrientationLandscape)
		return
	}
	mygo.SetOrientations(mygo.OrientationPortrait)
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx != nil {
		ctx.After(700*time.Millisecond, func() {
			if !w.closed.Load() && !w.embeddedLandscape.Load() {
				mygo.SetOrientations(mygo.OrientationAny)
			}
		})
	}
}

func (w *MainWindow) toggleMobileOrientation() {
	w.toggleMobileSmartFullscreen()
}

// TabletopFoldMetrics describes an active half-open horizontal fold posture
// (such as iPhone Duo in tabletop/flex mode via Context.Reserved().Divisions).
type TabletopFoldMetrics struct {
	Active        bool
	TopHeight     float32 // Upper unobstructed video pane height above the fold crease.
	HingeHeight   float32 // Crease band height separating upper video and lower deck.
	BottomReserve float32 // Distance from window bottom to the fold top edge (winH - TopHeight).
	DeckHeight    float32 // Lower touch control deck height strictly below the fold crease.
}

// ComputeTabletopFoldMetrics resolves half-open tabletop fold metrics when
// enabled (mobile or embedded player) and a horizontal fold leaves > 120 DIP
// below the crease for the Tabletop Flex Deck.
func ComputeTabletopFoldMetrics(res ui.Reserved, winW, winH float32, enabled bool) TabletopFoldMetrics {
	if !enabled || winW <= 0 || winH <= 0 {
		return TabletopFoldMetrics{}
	}
	for _, d := range res.Divisions {
		if d.W >= winW*0.60 && d.Y >= 120 && d.Y+d.H <= winH-120 {
			bottomReserve := max(float32(0), winH-d.Y)
			deckH := max(float32(0), winH-(d.Y+max(float32(0), d.H)))
			if bottomReserve > 120 && deckH > 120 {
				return TabletopFoldMetrics{
					Active:        true,
					TopHeight:     d.Y,
					HingeHeight:   max(float32(0), d.H),
					BottomReserve: bottomReserve,
					DeckHeight:    deckH,
				}
			}
		}
	}
	return TabletopFoldMetrics{}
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
