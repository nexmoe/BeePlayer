package mainwin

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	tvOverscanMinX      float32 = 48
	tvOverscanMinY      float32 = 27
	tvOverscanRatio     float32 = 0.05
	tvOSCScaleFactor    float32 = 1.4
	tvProgressIdleH     float32 = 6
	tvProgressFocusedH  float32 = 11
	tvBackGuardToastDur         = 1500 * time.Millisecond
	tvNextEpisodeWindow         = 30.0
	tvDefaultOLEDDimmer         = 2 * time.Minute
	tvOLEDOrbitInterval         = 15 * time.Second
)

// TVAdjustmentKind identifies a continuous playback setting that collapses into
// the minimal translucent bottom bar in TV / Big Screen mode.
type TVAdjustmentKind uint8

const (
	TVAdjustNone TVAdjustmentKind = iota
	TVAdjustSubtitleDelay
	TVAdjustAudioDelay
	TVAdjustVideoZoom
	TVAdjustBrightness
	TVAdjustContrast
	TVAdjustAudioEQ
	TVAdjustCrop
)

var tvCropPresets = []string{"", "16:9", "16:10", "21:9", "4:3", "5:4"}

type progressiveSeekHUDState struct {
	Active  bool
	Preview tvcontrol.SeekPreview
}

type minimalAdjustmentState struct {
	Kind        TVAdjustmentKind
	SubDelay    float64
	AudioDelay  float64
	VideoZoom   float64
	Brightness  int
	Contrast    int
	EQBandIndex int
	EQGains     [10]float64
	CropIndex   int
	ReturnMenu  bool
}

type bigScreenPlayerState struct {
	transport, menu, header tvButtonGroup
	playlist, retry         tvButtonGroup
	onlineSubtitles         tvButtonGroup
	playlistOpener          ui.Element
	networkSection          *ui.Signal[int]
	settingsFromRoot        bool
	controlSize             ui.Reader[ui.Size]
	bigScreenSig            *ui.Signal[bool]
	subHdrPeak              *ui.Signal[float64]

	inputDeviceSig *ui.Signal[gamepad.InputDeviceKind]

	progressiveSeeker  *tvcontrol.ProgressiveSeeker
	progressiveSeekSig *ui.Signal[progressiveSeekHUDState]

	minimalAdjustSig *ui.Signal[minimalAdjustmentState]

	tempSpeed2xSig    *ui.Signal[bool]
	tempSpeed2xActive bool
	tempSpeedPrior    float64

	nextEpDismissedURL string
	nextEpDismissedGen uint64
	nextEpDismissRev   *ui.Signal[uint64]

	backGuard            *tvcontrol.BackGuard
	backGuardToastSig    *ui.Signal[string]
	backGuardToastCancel func()

	oledDimmerActiveSig *ui.Signal[bool]
	oledShiftStepSig    *ui.Signal[int]
	oledLastActivity    time.Time
	oledIdleDelay       time.Duration
	oledTimerCancel     func()
	oledOrbitCancel     func()
}

func (w *MainWindow) initBigScreenState() {
	isTV := platform.IsTVOrBigScreen()
	defaultDev := gamepad.DeviceKeyboard
	if isTV && platform.IsMobile() {
		defaultDev = gamepad.DeviceRemote
	}
	subPeak := float64(203)
	if w.cfg != nil {
		if v := w.cfg.Float(config.KeySubHdrPeak); v > 0 {
			subPeak = v
		}
	}

	w.bigScreen = bigScreenPlayerState{
		bigScreenSig:        ui.NewSignal(isTV),
		subHdrPeak:          ui.NewSignal(subPeak),
		inputDeviceSig:      ui.NewSignal(defaultDev),
		progressiveSeekSig:  ui.NewSignal(progressiveSeekHUDState{}),
		minimalAdjustSig:    ui.NewSignal(minimalAdjustmentState{}),
		tempSpeed2xSig:      ui.NewSignal(false),
		nextEpDismissRev:    ui.NewSignal[uint64](0),
		backGuard:           tvcontrol.NewBackGuard(isTV),
		backGuardToastSig:   ui.NewSignal(""),
		oledDimmerActiveSig: ui.NewSignal(false),
		oledShiftStepSig:    ui.NewSignal(0),
		oledLastActivity:    time.Now(),
		oledIdleDelay:       tvDefaultOLEDDimmer,
	}

	w.bigScreen.progressiveSeeker = tvcontrol.NewProgressiveSeeker(
		func(p tvcontrol.SeekPreview) {
			w.postPlayerUpdate(func() {
				w.bigScreen.progressiveSeekSig.Set(progressiveSeekHUDState{
					Active:  true,
					Preview: p,
				})
			})
		},
		func(deltaSec float64) {
			w.postPlayerUpdate(func() {
				w.bigScreen.progressiveSeekSig.Set(progressiveSeekHUDState{})
				if w.core != nil && deltaSec != 0 {
					exact := w.exactSeekSig != nil && w.exactSeekSig.Peek() == config.SeekOptionExact
					_ = w.core.Seek(deltaSec, exact)
				}
			})
		},
	)
}

func (w *MainWindow) cleanupBigScreenState() {
	if w.bigScreen.progressiveSeeker != nil {
		w.bigScreen.progressiveSeeker.Cancel()
	}
	w.cancelBackGuardToast()
	w.cancelOLEDDimmerTimers()
	w.endTempSpeed2x()
}

func (w *MainWindow) isBigScreen() bool {
	if w.bigScreen.bigScreenSig != nil && w.bigScreen.bigScreenSig.Get() {
		return true
	}
	return platform.IsTVOrBigScreen()
}

func (w *MainWindow) isBigScreenPeek() bool {
	if w.bigScreen.bigScreenSig != nil && w.bigScreen.bigScreenSig.Peek() {
		return true
	}
	return platform.IsTVOrBigScreen()
}

func (w *MainWindow) syncBigScreenState() {
	on := platform.IsTVOrBigScreen()
	if w.bigScreen.bigScreenSig != nil && w.bigScreen.bigScreenSig.Peek() != on {
		w.bigScreen.bigScreenSig.Set(on)
	}
	if w.bigScreen.backGuard != nil {
		w.bigScreen.backGuard.SetEnabled(on)
	}
	if on && platform.IsMobile() && w.bigScreen.inputDeviceSig != nil && w.bigScreen.inputDeviceSig.Peek() == gamepad.DeviceKeyboard {
		w.bigScreen.inputDeviceSig.Set(gamepad.DeviceRemote)
	}
	if !on {
		w.CloseMinimalAdjustmentBar(false)
		// The gamepad subscription may end before a held key is released.
		w.cleanupBigScreenState()
		if w.bigScreen.progressiveSeekSig != nil {
			w.bigScreen.progressiveSeekSig.Set(progressiveSeekHUDState{})
		}
		w.WakeOLEDDimmer()
	} else {
		w.rescheduleOLEDDimmer()
	}
}

// ComputeTVOverscanPadding returns 5% overscan safe padding (at least 48 DIP horizontal, 27 DIP vertical).
func ComputeTVOverscanPadding(stageW, stageH float32) (padX, padY float32) {
	padX = tvOverscanMinX
	if stageW > 0 {
		padX = max(tvOverscanMinX, float32(math.Round(float64(stageW*tvOverscanRatio))))
	}
	padY = tvOverscanMinY
	if stageH > 0 {
		padY = max(tvOverscanMinY, float32(math.Round(float64(stageH*tvOverscanRatio))))
	}
	return padX, padY
}

// ComputeHDRDimFactor returns the UI/OSD/pill surface dimming multiplier for HDR playback
// in TV/Big Screen mode, synchronized with sub-hdr-peak (default 203 nits).
// For SDR or desktop mode, it returns 1.0 (no dimming).
func ComputeHDRDimFactor(snap player.Snapshot, bigScreen bool, subHDRPeak float64) float32 {
	if !bigScreen || FormatHDRBadge(snap) == "" {
		return 1.0
	}
	peak := subHDRPeak
	if peak <= 0 || math.IsNaN(peak) || math.IsInf(peak, 0) {
		peak = 203
	}
	// Map 50..400 nits smoothly to 0.56..0.84 (approx 0.72 at default 203 nits).
	clamped := min(400, max(50, peak))
	norm := (clamped - 50) / 350.0
	return float32(0.56 + norm*0.28)
}

func (w *MainWindow) hdrSurfaceDimFactor() float32 {
	var snap player.Snapshot
	if w.structSnapSig != nil {
		snap = w.structSnapSig.Get()
	} else if w.snapSig != nil {
		snap = w.snapSig.Get()
	}
	peak := float64(203)
	if w.bigScreen.subHdrPeak != nil {
		peak = w.bigScreen.subHdrPeak.Get()
	}
	return ComputeHDRDimFactor(snap, w.isBigScreen(), peak)
}

func (w *MainWindow) tvFocusRingStyle() s.Attr {
	if !w.isBigScreen() {
		return s.Attr{}
	}
	return s.Of(tvMenuFocusRingStyle(), s.Focused(s.Y(-1.5), s.Scale(1.05)))
}

// Keep full-width menu rows within their scroll viewport at both edges.
func tvMenuFocusRingStyle() s.Attr {
	return s.Focused(
		s.Background(s.RGBA(255, 255, 255, 0.24)),
		s.BorderWidth(3),
		s.BorderColor(s.RGBA(255, 255, 255, 0.72)),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.40)}),
	)
}

// SetInputDevice selects the active input device kind for adaptive on-screen glyph hints.
func (w *MainWindow) SetInputDevice(dev gamepad.InputDeviceKind) {
	if w.bigScreen.inputDeviceSig == nil {
		return
	}
	w.dispatch(func() {
		w.bigScreen.inputDeviceSig.Set(dev)
	})
}

// InputDevice returns the current active input device kind.
func (w *MainWindow) InputDevice() gamepad.InputDeviceKind {
	if w.bigScreen.inputDeviceSig == nil {
		return gamepad.DeviceKeyboard
	}
	return w.bigScreen.inputDeviceSig.Peek()
}

func (w *MainWindow) confirmGlyphLabel(dev gamepad.InputDeviceKind) string {
	return gamepad.ButtonLabel(dev, gamepad.ActionConfirm, w.cfg != nil && w.cfg.Bool(config.KeyTVSwapConfirmBack))
}

// ProgressiveSeekPreview returns the active progressive seeker preview state, if any.
func (w *MainWindow) ProgressiveSeekPreview() (tvcontrol.SeekPreview, bool) {
	if w.bigScreen.progressiveSeekSig == nil {
		return tvcontrol.SeekPreview{}, false
	}
	st := w.bigScreen.progressiveSeekSig.Peek()
	return st.Preview, st.Active
}

// OpenMinimalAdjustmentBar collapses popovers into a single translucent bottom adjustment bar
// leaving ~90% of the video stage unobstructed.
func (w *MainWindow) OpenMinimalAdjustmentBar(kind TVAdjustmentKind) {
	if kind == TVAdjustNone {
		w.CloseMinimalAdjustmentBar(false)
		return
	}
	wasMenuOpen := w.anyOSCPopoverOpenPeek()
	w.closeOSCPopovers()

	snap := w.CurrentSnapshot()
	cropIdx := 0
	for i, preset := range tvCropPresets {
		if strings.EqualFold(strings.TrimSpace(snap.Crop), preset) {
			cropIdx = i
			break
		}
	}
	var eqGains [10]float64
	if w.cfg != nil {
		eqGains = config.ReadAudioEQGains(w.cfg)
	}
	var zoom float64
	if w.core != nil && w.core.MPV != nil {
		if z, err := w.core.MPV.GetDouble("video-zoom"); err == nil && !math.IsNaN(z) {
			zoom = z
		}
	}
	st := minimalAdjustmentState{
		Kind:       kind,
		SubDelay:   snap.SubDelay,
		AudioDelay: snap.AudioDelay,
		VideoZoom:  zoom,
		Brightness: snap.VideoEQ.Brightness,
		Contrast:   snap.VideoEQ.Contrast,
		EQGains:    eqGains,
		CropIndex:  cropIdx,
		ReturnMenu: wasMenuOpen,
	}
	w.dispatch(func() {
		w.bigScreen.minimalAdjustSig.Set(st)
	})
}

// CloseMinimalAdjustmentBar closes the minimal bottom adjustment bar, optionally
// returning cleanly to the Quick Settings menu if it was opened from there.
func (w *MainWindow) CloseMinimalAdjustmentBar(returnToMenu bool) {
	if w.bigScreen.minimalAdjustSig == nil {
		return
	}
	prev := w.bigScreen.minimalAdjustSig.Peek()
	if prev.Kind == TVAdjustNone {
		return
	}
	w.dispatch(func() {
		w.bigScreen.minimalAdjustSig.Set(minimalAdjustmentState{})
		if returnToMenu && prev.ReturnMenu {
			w.controlsVisible.Set(true)
			w.setExclusivePopover(w.settingsPopoverOpen, true)
		}
	})
}

// ActiveMinimalAdjustment returns the currently active minimal bottom adjustment kind.
func (w *MainWindow) ActiveMinimalAdjustment() (TVAdjustmentKind, bool) {
	if w.bigScreen.minimalAdjustSig == nil {
		return TVAdjustNone, false
	}
	k := w.bigScreen.minimalAdjustSig.Peek().Kind
	return k, k != TVAdjustNone
}

// StepMinimalAdjustment increments or decrements the active continuous adjustment by delta steps.
func (w *MainWindow) StepMinimalAdjustment(delta int) bool {
	if w.bigScreen.minimalAdjustSig == nil || delta == 0 {
		return false
	}
	st := w.bigScreen.minimalAdjustSig.Peek()
	if st.Kind == TVAdjustNone {
		return false
	}
	switch st.Kind {
	case TVAdjustSubtitleDelay:
		st.SubDelay = math.Round((st.SubDelay+float64(delta)*0.05)*1000) / 1000
		if w.core != nil {
			_ = w.core.SetSubDelay(st.SubDelay)
		}
	case TVAdjustAudioDelay:
		st.AudioDelay = math.Round((st.AudioDelay+float64(delta)*0.05)*1000) / 1000
		if w.core != nil {
			_ = w.core.SetAudioDelay(st.AudioDelay)
		}
	case TVAdjustVideoZoom:
		st.VideoZoom = min(2.0, max(-1.0, math.Round((st.VideoZoom+float64(delta)*0.05)*100)/100))
		if w.core != nil && w.core.MPV != nil {
			_ = w.core.MPV.SetDouble("video-zoom", st.VideoZoom)
		}
	case TVAdjustBrightness:
		st.Brightness = min(100, max(-100, st.Brightness+delta*5))
		if w.core != nil {
			eq := w.CurrentSnapshot().VideoEQ
			eq.Brightness = st.Brightness
			_ = w.core.SetVideoEQ(eq)
		}
	case TVAdjustContrast:
		st.Contrast = min(100, max(-100, st.Contrast+delta*5))
		if w.core != nil {
			eq := w.CurrentSnapshot().VideoEQ
			eq.Contrast = st.Contrast
			_ = w.core.SetVideoEQ(eq)
		}
	case TVAdjustAudioEQ:
		band := st.EQBandIndex
		if band < 0 || band >= len(st.EQGains) {
			band = 0
		}
		st.EQGains[band] = min(12, max(-12, math.Round((st.EQGains[band]+float64(delta)*1.0)*10)/10))
		if w.core != nil {
			_ = w.core.SetAudioEQ(model.AudioEQ{Preset: "Custom", Gains: st.EQGains})
		}
	case TVAdjustCrop:
		n := len(tvCropPresets)
		st.CropIndex = ((st.CropIndex+delta)%n + n) % n
		if w.core != nil {
			_ = w.core.SetCrop(tvCropPresets[st.CropIndex])
		}
	}
	w.dispatch(func() {
		w.bigScreen.minimalAdjustSig.Set(st)
	})
	return true
}

// FormatMinimalAdjustmentBar returns the concise single-line text for the active minimal bar.
func FormatMinimalAdjustmentBar(st minimalAdjustmentState) (label, value, stepHint string) {
	switch st.Kind {
	case TVAdjustSubtitleDelay:
		ms := int(math.Round(st.SubDelay * 1000))
		return "Subtitle Delay", fmt.Sprintf("%+dms", ms), "◀ -50ms | +50ms ▶"
	case TVAdjustAudioDelay:
		ms := int(math.Round(st.AudioDelay * 1000))
		return "Audio Delay", fmt.Sprintf("%+dms", ms), "◀ -50ms | +50ms ▶"
	case TVAdjustVideoZoom:
		pct := int(math.Round(math.Pow(2, st.VideoZoom) * 100))
		return "Video Zoom", fmt.Sprintf("%d%%", pct), "◀ -5% | +5% ▶"
	case TVAdjustBrightness:
		return "Brightness", fmt.Sprintf("%+d", st.Brightness), "◀ -5 | +5 ▶"
	case TVAdjustContrast:
		return "Contrast", fmt.Sprintf("%+d", st.Contrast), "◀ -5 | +5 ▶"
	case TVAdjustAudioEQ:
		band := st.EQBandIndex
		if band < 0 || band >= len(config.AudioEQFreqLabels) {
			band = 0
		}
		return fmt.Sprintf("10-Band EQ (%s)", config.AudioEQFreqLabels[band]), fmt.Sprintf("%+.0f dB", st.EQGains[band]), "◀ -1 dB | +1 dB ▶"
	case TVAdjustCrop:
		preset := "None"
		if st.CropIndex >= 0 && st.CropIndex < len(tvCropPresets) && tvCropPresets[st.CropIndex] != "" {
			preset = tvCropPresets[st.CropIndex]
		}
		return "Crop", preset, "◀ Prev | Next ▶"
	default:
		return "", "", ""
	}
}

// MinimalAdjustmentText returns the formatted single-line summary for the active adjustment bar.
func (w *MainWindow) MinimalAdjustmentText() string {
	if w.bigScreen.minimalAdjustSig == nil {
		return ""
	}
	st := w.bigScreen.minimalAdjustSig.Peek()
	if st.Kind == TVAdjustNone {
		return ""
	}
	lbl, val, hint := FormatMinimalAdjustmentBar(st)
	return fmt.Sprintf("%s  %s   %s", lbl, val, hint)
}

func (w *MainWindow) beginTempSpeed2x() bool {
	if w.bigScreen.tempSpeed2xActive {
		return true
	}
	if w.cfg != nil && !w.cfg.Bool(config.KeyArrowHoldSpeedEnabled) {
		return false
	}
	speed := config.ArrowHoldSpeedForward(w.cfg)
	snap := w.CurrentSnapshot()
	prior := snap.Speed
	if prior <= 0 {
		prior = 1.0
	}
	w.bigScreen.tempSpeedPrior = prior
	w.bigScreen.tempSpeed2xActive = true
	w.dispatch(func() {
		if w.touchTempSpeedValSig != nil {
			w.touchTempSpeedValSig.Set(speed)
		}
		w.bigScreen.tempSpeed2xSig.Set(true)
		if w.osdVisibleSig != nil && w.osdVisibleSig.Peek() && w.osdMsgSig != nil && w.osdMsgSig.Peek().Type == model.OSDSpeed {
			w.cancelOSDFade()
			w.osdVisibleSig.Set(false)
		}
	})
	if w.core != nil {
		_ = w.core.BeginTemporarySpeed(speed)
	}
	return true
}

func (w *MainWindow) endTempSpeed2x() bool {
	if !w.bigScreen.tempSpeed2xActive {
		return false
	}
	w.bigScreen.tempSpeed2xActive = false
	w.dispatch(func() {
		w.bigScreen.tempSpeed2xSig.Set(false)
	})
	if w.core != nil {
		w.suppressTempSpeedOSD.Store(true)
		_ = w.core.EndTemporarySpeed()
		w.postPlayerUpdate(func() {
			w.suppressTempSpeedOSD.Store(false)
		})
	}
	return true
}

// IsTempSpeed2xActive reports whether long-press Confirm temporary 2x playback speed is engaged.
func (w *MainWindow) IsTempSpeed2xActive() bool {
	return w.bigScreen.tempSpeed2xActive || (w.bigScreen.tempSpeed2xSig != nil && w.bigScreen.tempSpeed2xSig.Peek())
}

// Inline actions share Confirm with the transport and must not cover it.
func (w *MainWindow) tvControlsOwnConfirm() bool {
	return w.anyOSCPopoverOpen() || w.isAnySidebarOpenTracked() || w.bigScreen.minimalAdjustSig.Get().Kind != TVAdjustNone || (w.controlsVisible.Get() && (w.bigScreen.transport.focused().Valid() || w.bigScreen.header.focused().Valid()))
}

func (w *MainWindow) tvActionBottom(padding float32) float32 {
	if w.shouldShowFadeableControls() && w.bigScreen.controlSize != nil {
		return max(padding, w.bigScreen.controlSize.Get().Height)
	}
	return padding
}

func (w *MainWindow) nextEpisodeCountdownState(snap player.Snapshot, tracked bool) (nextTitle string, remainingSec int, visible bool) {
	if tracked {
		if !w.isBigScreen() || w.cropActiveSig.Get() || w.tvControlsOwnConfirm() {
			return "", 0, false
		}
		_ = w.bigScreen.nextEpDismissRev.Get()
	} else {
		if !w.isBigScreenPeek() || w.cropActiveSig.Peek() || ui.Untrack(w.tvControlsOwnConfirm) {
			return "", 0, false
		}
	}
	if snap.InMiniPlayer || snap.ActiveSegment != nil {
		return "", 0, false
	}
	if snap.State != model.StatePlaying && snap.State != model.StatePaused {
		return "", 0, false
	}
	if snap.Duration <= 0 || math.IsNaN(snap.Duration) || math.IsNaN(snap.Position) {
		return "", 0, false
	}
	rem := snap.Duration - snap.Position
	if rem <= 0 || rem > tvNextEpisodeWindow {
		return "", 0, false
	}
	if w.bigScreen.nextEpDismissedURL == snap.CurrentURL &&
		w.bigScreen.nextEpDismissedGen == snap.PlaybackGeneration &&
		(snap.CurrentURL != "" || snap.PlaybackGeneration != 0) {
		return "", 0, false
	}
	// Also support empty URL/Gen in synthetic unit tests via sentinel flag.
	if w.bigScreen.nextEpDismissedURL == "\x00dismissed" && w.bigScreen.nextEpDismissedGen == snap.PlaybackGeneration {
		return "", 0, false
	}
	nextItem, ok := adjacentPlaylistItem(snap, +1)
	if !ok {
		return "", 0, false
	}
	return playlistItemDisplayTitle(nextItem), max(1, int(math.Ceil(rem))), true
}

// IsNextEpisodeCountdownVisible reports whether the TV/Big Screen Next Episode countdown pill is currently visible.
func (w *MainWindow) IsNextEpisodeCountdownVisible() bool {
	_, _, ok := w.nextEpisodeCountdownState(w.CurrentSnapshot(), false)
	return ok
}

// NextEpisodeCountdownText returns the formatted Next Episode countdown text when visible.
func (w *MainWindow) NextEpisodeCountdownText() string {
	_, rem, ok := w.nextEpisodeCountdownState(w.CurrentSnapshot(), false)
	if !ok {
		return ""
	}
	glyph := w.confirmGlyphLabel(w.InputDevice())
	return i18n.Tf("tv.nextCountdown", map[string]any{"seconds": rem, "button": glyph})
}

func (w *MainWindow) dismissNextEpisodeCountdown() {
	snap := w.CurrentSnapshot()
	if snap.CurrentURL == "" && snap.PlaybackGeneration == 0 {
		w.bigScreen.nextEpDismissedURL = "\x00dismissed"
	} else {
		w.bigScreen.nextEpDismissedURL = snap.CurrentURL
	}
	w.bigScreen.nextEpDismissedGen = snap.PlaybackGeneration
	if w.bigScreen.nextEpDismissRev != nil {
		w.dispatch(func() {
			w.bigScreen.nextEpDismissRev.Set(w.bigScreen.nextEpDismissRev.Peek() + 1)
		})
	}
}

func (w *MainWindow) showBackGuardToast(text string) {
	w.cancelBackGuardToast()
	w.dispatch(func() {
		w.bigScreen.backGuardToastSig.Set(text)
	})
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx != nil {
		cancel := ctx.After(tvBackGuardToastDur, func() {
			w.bigScreen.backGuardToastSig.Set("")
		})
		w.mu.Lock()
		w.bigScreen.backGuardToastCancel = cancel
		w.mu.Unlock()
	}
}

func (w *MainWindow) cancelBackGuardToast() {
	w.mu.Lock()
	cancel := w.bigScreen.backGuardToastCancel
	w.bigScreen.backGuardToastCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if w.bigScreen.backGuardToastSig != nil && w.bigScreen.backGuardToastSig.Peek() != "" {
		w.dispatch(func() {
			w.bigScreen.backGuardToastSig.Set("")
		})
	}
}

// BackGuardToast returns the currently visible Back Guard toast text (empty if hidden).
func (w *MainWindow) BackGuardToast() string {
	if w.bigScreen.backGuardToastSig == nil {
		return ""
	}
	return w.bigScreen.backGuardToastSig.Peek()
}

func (w *MainWindow) isPlaybackActiveForBackGuard() bool {
	snap := w.CurrentSnapshot()
	switch snap.State {
	case model.StatePlaying, model.StatePaused, model.StateLoading:
		return true
	default:
		return false
	}
}

// handleBigScreenBack executes the TV/Big Screen Back stack:
// submenu → popover → adjustment → countdown → speed/seek → sidebar → controls → exit guard.
func (w *MainWindow) handleBigScreenBack() bool {
	if w.settingsPopoverOpen.Peek() && w.bigScreen.settingsFromRoot && w.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
		w.settingsPopoverPage.Set(components.QuickSettingsPageRoot)
		return true
	}
	if w.anyOSCPopoverOpenPeek() {
		w.closeOSCPopovers()
		return true
	}
	if _, active := w.ActiveMinimalAdjustment(); active {
		w.CloseMinimalAdjustmentBar(true)
		return true
	}
	if host, ok := w.sidebars.(interface{ CloseOnlineSubtitles() bool }); ok && host.CloseOnlineSubtitles() {
		if !w.onlineSubtitlePageShowing() {
			w.restoreTVAfterOnlineSubtitles()
		}
		return true
	}
	if w.tvPlaylistShowing() {
		w.closeTVPlaylist()
		return true
	}
	if w.IsNextEpisodeCountdownVisible() {
		w.dismissNextEpisodeCountdown()
		return true
	}
	if w.endTempSpeed2x() {
		return true
	}
	if _, active := w.ProgressiveSeekPreview(); active {
		if w.bigScreen.progressiveSeeker != nil {
			w.bigScreen.progressiveSeeker.Cancel()
		}
		w.dispatch(func() {
			w.bigScreen.progressiveSeekSig.Set(progressiveSeekHUDState{})
		})
		return true
	}

	if w.isAnySidebarOpenPeek() {
		w.sidebars.HideAll()
		return true
	}
	if w.controlsVisible.Peek() {
		w.FadeOutControls()
		return true
	}
	if w.bigScreen.backGuard != nil {
		w.bigScreen.backGuard.SetEnabled(w.isBigScreenPeek() && w.cfg.Bool(config.KeyTVBackDoublePressExit))
		decision := w.bigScreen.backGuard.Press(w.isPlaybackActiveForBackGuard())
		if decision == tvcontrol.BackPromptConfirm {
			w.showBackGuardToast(i18n.T("tv.backAgain"))
			return true
		}
	}
	w.cancelBackGuardToast()
	w.Close()
	return true
}

// WakeOLEDDimmer wakes the TV/Big Screen OLED burn-in dimmer and resets its idle timer.
func (w *MainWindow) WakeOLEDDimmer() {
	if !w.isBigScreenPeek() && (w.bigScreen.oledDimmerActiveSig == nil || !w.bigScreen.oledDimmerActiveSig.Peek()) {
		return
	}
	w.bigScreen.oledLastActivity = time.Now()
	if w.bigScreen.oledDimmerActiveSig != nil && w.bigScreen.oledDimmerActiveSig.Peek() {
		w.dispatch(func() {
			w.bigScreen.oledDimmerActiveSig.Set(false)
		})
	}
	w.rescheduleOLEDDimmer()
}

// IsOLEDDimmerActive reports whether the TV/Big Screen OLED burn-in dimmer overlay is active.
func (w *MainWindow) IsOLEDDimmerActive() bool {
	return w.bigScreen.oledDimmerActiveSig != nil && w.bigScreen.oledDimmerActiveSig.Peek()
}

func (w *MainWindow) oledDimmerEligible(snap player.Snapshot) bool {
	if !w.isBigScreenPeek() {
		return false
	}
	if snap.State == model.StatePaused {
		return true
	}
	return snap.IsAudioOnly == model.MediaIsAudio && snap.State != model.StateIdle
}

// EvaluateOLEDDimmer evaluates whether the OLED burn-in dimmer should engage at now.
func (w *MainWindow) EvaluateOLEDDimmer(now time.Time) bool {
	if !w.oledDimmerEligible(w.CurrentSnapshot()) {
		if w.IsOLEDDimmerActive() {
			w.dispatch(func() { w.bigScreen.oledDimmerActiveSig.Set(false) })
		}
		return false
	}
	delay := w.bigScreen.oledIdleDelay
	if delay <= 0 {
		delay = tvDefaultOLEDDimmer
	}
	if !now.Before(w.bigScreen.oledLastActivity.Add(delay)) {
		w.dispatch(func() {
			w.bigScreen.oledDimmerActiveSig.Set(true)
		})
		return true
	}
	return false
}

func (w *MainWindow) cancelOLEDDimmerTimers() {
	w.mu.Lock()
	t1 := w.bigScreen.oledTimerCancel
	t2 := w.bigScreen.oledOrbitCancel
	w.bigScreen.oledTimerCancel = nil
	w.bigScreen.oledOrbitCancel = nil
	w.mu.Unlock()
	if t1 != nil {
		t1()
	}
	if t2 != nil {
		t2()
	}
}

func (w *MainWindow) rescheduleOLEDDimmer() {
	w.cancelOLEDDimmerTimers()
	if !w.oledDimmerEligible(w.CurrentSnapshot()) {
		return
	}
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	delay := w.bigScreen.oledIdleDelay
	if delay <= 0 {
		delay = tvDefaultOLEDDimmer
	}
	cancel := ctx.After(delay, func() {
		if w.oledDimmerEligible(w.CurrentSnapshot()) {
			w.bigScreen.oledDimmerActiveSig.Set(true)
			w.scheduleOLEDOrbit()
		}
	})
	w.mu.Lock()
	w.bigScreen.oledTimerCancel = cancel
	w.mu.Unlock()
}

func (w *MainWindow) scheduleOLEDOrbit() {
	w.mu.Lock()
	ctx := w.viewCtx
	prev := w.bigScreen.oledOrbitCancel
	w.bigScreen.oledOrbitCancel = nil
	w.mu.Unlock()
	if prev != nil {
		prev()
	}
	if ctx == nil || !w.IsOLEDDimmerActive() {
		return
	}
	cancel := ctx.After(tvOLEDOrbitInterval, func() {
		if !w.IsOLEDDimmerActive() {
			return
		}
		w.bigScreen.oledShiftStepSig.Set((w.bigScreen.oledShiftStepSig.Peek() + 1) % 8)
		w.scheduleOLEDOrbit()
	})
	w.mu.Lock()
	w.bigScreen.oledOrbitCancel = cancel
	w.mu.Unlock()
}

func (w *MainWindow) dispatchTVAction(ev gamepad.Event) bool {
	if ev.Action == 0 || ev.Action == gamepad.ActionScroll {
		return false
	}
	if ev.Pressed {
		w.SetInputDevice(ev.Device)
		w.WakeOLEDDimmer()
		if w.isBigScreenPeek() {
			if ev.Repeat && ev.Action > gamepad.ActionRight {
				return true
			}
			if ev.Action != gamepad.ActionBack {
				w.bigScreen.backGuard.Reset()
				w.cancelBackGuardToast()
			}
			if w.handleTVNavigation(ev) {
				return true
			}
			switch ev.Action {
			case gamepad.ActionLeft, gamepad.ActionRight, gamepad.ActionSeekBack, gamepad.ActionSeekForward:
				if !w.CurrentSnapshot().CanSeek() {
					return true
				}
			}
		}
	}

	switch ev.Action {
	case gamepad.ActionUp, gamepad.ActionDown:
		if !ev.Pressed {
			return false
		}
		if kind, active := w.ActiveMinimalAdjustment(); active && kind == TVAdjustAudioEQ {
			st := w.bigScreen.minimalAdjustSig.Peek()
			delta := 1
			if ev.Action == gamepad.ActionUp {
				delta = -1
			}
			n := len(st.EQGains)
			st.EQBandIndex = ((st.EQBandIndex+delta)%n + n) % n
			w.dispatch(func() { w.bigScreen.minimalAdjustSig.Set(st) })
			return true
		}
		return false

	case gamepad.ActionLeft, gamepad.ActionRight:
		dir := tvcontrol.SeekRight
		step := 1
		if ev.Action == gamepad.ActionLeft {
			dir = tvcontrol.SeekLeft
			step = -1
		}
		if _, active := w.ActiveMinimalAdjustment(); active {
			if ev.Pressed {
				return w.StepMinimalAdjustment(step)
			}
			return true
		}
		if w.bigScreen.progressiveSeeker == nil {
			return false
		}
		if ev.Pressed {
			if !ev.Repeat {
				w.bigScreen.progressiveSeeker.Press(dir, w.CurrentSnapshot().Position)
			}
		} else {
			w.bigScreen.progressiveSeeker.Release(dir)
		}
		return true

	case gamepad.ActionSeekBack, gamepad.ActionSeekForward:
		dir := tvcontrol.SeekRight
		if ev.Action == gamepad.ActionSeekBack {
			dir = tvcontrol.SeekLeft
		}
		if w.bigScreen.progressiveSeeker == nil {
			return false
		}
		if ev.Pressed {
			if !ev.Repeat {
				w.bigScreen.progressiveSeeker.Press(dir, w.CurrentSnapshot().Position)
			}
		} else {
			w.bigScreen.progressiveSeeker.Release(dir)
		}
		return true

	case gamepad.ActionConfirm:
		if ev.LongPress {
			if ev.Pressed {
				// Long-press Confirm engages temporary 2x speed when OSC is hidden during playback.
				if !w.controlsVisible.Peek() && !w.anyOSCPopoverOpenPeek() {
					return w.beginTempSpeed2x()
				}
				return false
			}
			return w.endTempSpeed2x()
		}
		if !ev.Pressed {
			if w.bigScreen.tempSpeed2xActive {
				return w.endTempSpeed2x()
			}
			return false
		}
		// Short Confirm press:
		snap := w.CurrentSnapshot()
		if snap.ActiveSegment != nil && !w.cropActiveSig.Peek() && !snap.InMiniPlayer {
			if w.core != nil {
				w.core.SkipActiveSegment()
			}
			return true
		}
		if w.IsNextEpisodeCountdownVisible() {
			if w.core != nil {
				_ = w.core.PlaylistNext()
			}
			w.dismissNextEpisodeCountdown()
			return true
		}
		w.TogglePlayPause()
		return true

	case gamepad.ActionBack:
		if !ev.Pressed {
			return false
		}
		return w.handleBigScreenBack()

	case gamepad.ActionPrevTab:
		if !ev.Pressed {
			return false
		}
		if w.core != nil {
			_ = w.core.PlaylistPrev()
		}
		return true

	case gamepad.ActionNextTab:
		if !ev.Pressed {
			return false
		}
		if w.core != nil {
			_ = w.core.PlaylistNext()
		}
		return true

	case gamepad.ActionSubtitle:
		if !ev.Pressed {
			return false
		}
		w.FadeInControls()
		w.togglePrimarySubtitlePopover()
		return true

	case gamepad.ActionAudio:
		if !ev.Pressed {
			return false
		}
		w.FadeInControls()
		w.toggleAudioTrackPopover()
		return true

	case gamepad.ActionMenu:
		if !ev.Pressed {
			return false
		}
		if w.anyOSCPopoverOpenPeek() {
			w.closeOSCPopovers()
			return true
		}
		if w.controlsVisible.Peek() {
			w.FadeOutControls()
		} else if w.isBigScreenPeek() {
			w.focusTVControls()
		} else {
			w.FadeInControls()
		}
		return true

	case gamepad.ActionPlayPause:
		if !ev.Pressed {
			return false
		}
		w.TogglePlayPause()
		return true
	}

	return false
}

// renderBigScreenTimelineSlider renders the borderless 10-foot Apple TV / tvOS
// progress bar: when focused or scrubbed, the track smoothly thickens (6px -> 11px),
// the played fill brightens, and a crisp glowing 18x18 circular scrub thumb appears.
func (w *MainWindow) renderBigScreenTimelineSlider(layout ui.Reader[CinemaOSCLayout]) {
	posSig := ui.NewSignal(ui.Untrack(func() float64 { return w.snapSig.Get().Position }))
	dragging := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	initialIdleH := ui.Untrack(func() float32 {
		if h := layout.Get().ProgressIdleHeight; h > 0 {
			return h
		}
		return tvProgressIdleH
	})
	barHAnim := ui.NewAnimated(initialIdleH, ui.Animation{
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseOut,
	})

	ui.Watch(func() float64 { return w.snapSig.Get().Position }, func(p, _ float64) {
		if !dragging.Peek() {
			posSig.Set(p)
		}
	})

	ui.Watch(func() bool {
		return focused.Get() || hovered.Get() || dragging.Get()
	}, func(active, _ bool) {
		lay := ui.Untrack(layout.Get)
		target := lay.ProgressIdleHeight
		if target <= 0 {
			target = tvProgressIdleH
		}
		if active {
			target = lay.ProgressFocusedHeight
			if target <= 0 {
				target = tvProgressFocusedH
			}
		}
		barHAnim.Set(target)
	})

	durFn := func() float64 {
		d := w.snapSig.Get().Duration
		if d <= 0 || math.IsNaN(d) || math.IsInf(d, 0) {
			return 1
		}
		return d
	}

	sl := ui.SliderBase(posSig, 0.0, durFn, ui.SliderOptions{Step: 10}).
		FocusRing(false).
		Label("TV Progress Bar").
		Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Height(32),
			s.BorderWidth(0),
			s.Background(s.Transparent),
			s.Cursor(s.CursorPointer),
		).
		OnHover(func(in bool) {
			hovered.Set(in)
		}).
		OnFocus(func(in bool) {
			focused.Set(in)
			if in {
				w.FadeInControls()
			}
		}).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					dragging.Set(true)
					w.beginTimelineScrub()
				}
			case ui.PointerRelease, ui.PointerCancel:
				if dragging.Peek() {
					dragging.Set(false)
					w.endTimelineScrub()
				}
			}
		})

	ui.Watch(posSig.Get, func(next, _ float64) {
		if w.core == nil {
			return
		}
		cur := ui.Untrack(func() float64 { return w.snapSig.Get().Position })
		if dragging.Peek() || math.Abs(next-cur) >= 1.0 {
			exact := w.cfg.Bool(config.KeyFollowGlobalSeekTypeWhenAdjustSlider) && w.exactSeekSig.Peek() == config.SeekOptionExact
			_ = w.core.SeekAbsolute(next, exact)
		}
	})

	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		dim := ui.Untrack(w.hdrSurfaceDimFactor)
		active := p.Hovered() || focused.Peek() || dragging.Peek()
		barH := barHAnim.Peek()
		if barH <= 0 {
			barH = tvProgressIdleH
		}
		dur := ui.Untrack(durFn)
		pos := max(0, min(dur, posSig.Peek()))
		frac := float32(pos / max(1, dur))

		padX := float32(12)
		trackW := max(float32(1), r.W-2*padX)
		trackX := r.X + padX
		trackY := r.Y + (r.H-barH)/2
		radius := barH / 2

		trackAlpha := float32(0.24)
		fillAlpha := float32(0.84)
		if active {
			trackAlpha = 0.34
			fillAlpha = 1.0
		}
		p.Fill(ui.Rect{X: trackX, Y: trackY, W: trackW, H: barH}, s.RGBA(255, 255, 255, trackAlpha*dim), radius)
		fillW := trackW * frac
		if fillW > 0 {
			p.Fill(ui.Rect{X: trackX, Y: trackY, W: fillW, H: barH}, s.RGBA(255, 255, 255, fillAlpha*dim), radius)
		}

		knobCX := trackX + fillW
		knobCY := r.Y + r.H/2
		if active {
			// Soft ambient shadow + subtle luminous glow halo behind crisp 18x18 circular thumb.
			shadowD := float32(22)
			p.Fill(ui.Rect{X: knobCX - shadowD/2, Y: knobCY - shadowD/2 + 2, W: shadowD, H: shadowD}, s.RGBA(0, 0, 0, 0.34*dim), shadowD/2)
			haloD := float32(24)
			p.Fill(ui.Rect{X: knobCX - haloD/2, Y: knobCY - haloD/2, W: haloD, H: haloD}, s.RGBA(255, 255, 255, 0.22*dim), haloD/2)
			knobD := float32(18)
			p.Fill(ui.Rect{X: knobCX - knobD/2, Y: knobCY - knobD/2, W: knobD, H: knobD}, s.RGBA(255, 255, 255, 0.99*dim), knobD/2)
		} else {
			knobD := float32(10)
			p.Fill(ui.Rect{X: knobCX - knobD/2, Y: knobCY - knobD/2, W: knobD, H: knobD}, s.RGBA(255, 255, 255, 0.88*dim), knobD/2)
		}
	})

	ui.Effect(func() {
		_ = posSig.Get()
		_ = focused.Get()
		_ = hovered.Get()
		_ = dragging.Get()
		_ = barHAnim.Get()
		_ = w.snapSig.Get().Duration
		sl.Repaint()
	})
}

func (w *MainWindow) renderBigScreenGlyphLegend(stageWidth ui.Reader[float32]) {
	ui.Show(w.isBigScreen, func() {
		swap := studio.TVButtonSwap(w.cfg)
		canSeek := ui.NewMemo(func() bool { return w.snapSig.Get().CanSeek() })
		inlineAction := ui.NewMemo(func() bool {
			snap := w.snapSig.Get()
			_, _, next := w.nextEpisodeCountdownState(snap, true)
			return snap.ActiveSegment != nil || next
		})
		ui.Row().Label("TV Input Glyph Legend").PassThrough(true).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(studio.TVPromptItemGap), s.Padding(6, 0), s.TextColor(s.Hex("#FFFFFF"))).Children(func() {
			ui.Dynamic(func() {
				dev := w.bigScreen.inputDeviceSig.Get()
				confirm, back := i18n.T("osc.playOrPause"), i18n.T("tv.hideControls")
				popup := w.anyOSCPopoverOpen()
				button := w.bigScreen.retry.focused()
				if !button.Valid() {
					button = w.bigScreen.transport.focused()
				}
				if !button.Valid() {
					button = w.bigScreen.header.focused()
				}
				inRow := button.Valid()
				if popup {
					confirm = i18n.T("tv.select")
				} else if inRow {
					confirm = button.label
				} else if inlineAction.Get() {
					// The active pill already explains what Confirm will do.
					confirm = ""
				}
				if popup {
					back = i18n.T("common.back")
				}
				items := []studio.TVPrompt{{Action: gamepad.ActionConfirm, Label: confirm}, {Action: gamepad.ActionBack, Label: back}}
				if !popup {
					if canSeek.Get() && (dev.IsController() || !inRow) {
						items = append(items, studio.TVPrompt{Action: gamepad.ActionSeekBack, Pair: gamepad.ActionSeekForward, Label: i18n.T("tv.seek")})
					}
					if dev != gamepad.DeviceRemote {
						items = append(items, studio.TVPrompt{Action: gamepad.ActionSubtitle, Label: i18n.T("osc.subtitles")}, studio.TVPrompt{Action: gamepad.ActionAudio, Label: i18n.T("tv.audio")})
					}
				}
				studio.RenderTVPrompts(dev, swap(), stageWidth.Get()*.89, items...)
			})
		})
	})
}

// renderBigScreenOverlays renders all TV / Big Screen stage overlays:
// Progressive Seek HUD, Temp 2x Speed capsule, Minimal Bottom Adjustment Bar,
// Next Episode countdown pill, Back Guard toast, and OLED Burn-in Dimmer.
func (w *MainWindow) renderBigScreenOverlays(stageSize ui.Reader[ui.Size]) {
	// 1. Progressive Seek / Shuttle HUD pill
	ui.Show(func() bool {
		return w.bigScreen.progressiveSeekSig.Get().Active && !w.cropActiveSig.Get()
	}, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.Dynamic(func() {
					st := w.bigScreen.progressiveSeekSig.Get()
					if !st.Active {
						return
					}
					dim := w.hdrSurfaceDimFactor()
					p := st.Preview
					headline := FormatTouchSeekOffset(p.DeltaSec)
					if p.Speed > 0 {
						if p.DeltaSec < 0 {
							headline = fmt.Sprintf("<< %dx  %s", p.Speed, FormatTouchSeekOffset(p.DeltaSec))
						} else {
							headline = fmt.Sprintf("%dx >>  %s", p.Speed, FormatTouchSeekOffset(p.DeltaSec))
						}
					}
					seekPill := ui.Column().
						Label("Progressive Seek Preview HUD").
						PassThrough(true).
						Style(
							s.Padding(16, 28),
							s.Radius(18),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(6),
							s.Overflow(s.Clip),
						)
					components.ApplyCinemaGlassSurface(seekPill, components.CinemaSurfaceOptions{
						Kind:           components.CinemaSurfaceHUD,
						Radius:         18,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						DimFactor:      w.hdrSurfaceDimFactor,
					})
					seekPill.Children(func() {
						ui.Text(headline).PassThrough(true).Style(
							s.Font("monospace"),
							s.FontSize(26),
							s.FontWeight(s.Bold),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
						)
						ui.Text(FormatTouchSeekTarget(p.PositionSec)).PassThrough(true).Style(
							s.Font("monospace"),
							s.FontSize(18),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.78*dim)),
						)
					})
				})
			})
	})

	// 2. Temporary hold-speed top capsule is rendered in the unified Top Center HUD Stack
	// via renderTempSpeedHUDInline() so it never duplicates or overlaps playback OSD.

	// 3. Minimal Bottom Adjustment Bar (leaves ~90% of video unobstructed)
	ui.Show(func() bool {
		return w.bigScreen.minimalAdjustSig.Get().Kind != TVAdjustNone && !w.cropActiveSig.Get()
	}, func() {
		ui.Box().
			Style(s.Dynamic(func() s.Attr {
				var sw, sh float32
				if stageSize != nil {
					sz := stageSize.Get()
					sw, sh = sz.Width, sz.Height
				}
				padX, padY := ComputeTVOverscanPadding(sw, sh)
				return s.Of(
					s.Position(s.Absolute),
					s.Left(padX),
					s.Right(padX),
					s.Bottom(padY),
					s.Align(s.Center),
				)
			})).
			Children(func() {
				ui.Dynamic(func() {
					st := w.bigScreen.minimalAdjustSig.Get()
					if st.Kind == TVAdjustNone {
						return
					}
					dim := w.hdrSurfaceDimFactor()
					tk := studio.ResolveLayoutTokens(true, 0)
					lbl, val, hint := FormatMinimalAdjustmentBar(st)
					adjBar := ui.Row().
						Label("Minimal Adjustment Bar").
						Style(
							s.Height(tk.Chrome.RowMinHeight),
							s.Padding(0, 26),
							s.Radius(999),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(18),
							s.Overflow(s.Clip),
						)
					components.ApplyCinemaGlassSurface(adjBar, components.CinemaSurfaceOptions{
						Kind:           components.CinemaSurfaceHUD,
						Radius:         999,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						DimFactor:      w.hdrSurfaceDimFactor,
					})
					adjBar.Children(func() {
						ui.Text(lbl).Style(
							s.FontSize(tk.Type.Control),
							s.FontWeight(s.Semibold),
							s.TextColor(s.RGBA(255, 255, 255, 0.90*dim)),
						)
						ui.Text(val).Style(
							s.Font("monospace"),
							s.FontSize(tk.OSC.TimeFontSize),
							s.FontWeight(s.Bold),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.98*dim)),
						)
						ui.ButtonBase().
							FocusRing(false).
							Label("Decrease Adjustment").
							OnClick(func() { w.StepMinimalAdjustment(-1) }).
							Style(
								s.Padding(6, 14),
								s.Radius(10),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(255, 255, 255, 0.10*dim)),
								w.tvFocusRingStyle(),
							).
							Children(func() {
								ui.Text(hint).PassThrough(true).Style(
									s.FontSize(tk.Type.Meta),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.86*dim)),
								)
							})
						ui.ButtonBase().
							FocusRing(false).
							Label("Increase Adjustment").
							OnClick(func() { w.StepMinimalAdjustment(+1) }).
							Style(
								s.Padding(6, 14),
								s.Radius(10),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(255, 255, 255, 0.10*dim)),
								w.tvFocusRingStyle(),
							).
							Children(func() {
								ui.Text("+").PassThrough(true).Style(
									s.FontSize(tk.Type.Control),
									s.FontWeight(s.Bold),
									s.TextColor(s.RGBA(255, 255, 255, 0.92*dim)),
								)
							})
					})
				})
			})
	})

	// 4. Next Episode Countdown Pill (final 30s when next playlist item exists)
	ui.Show(func() bool {
		if !w.isBigScreen() {
			return false
		}
		snap := w.structSnapSig.Get()
		if len(snap.Playlist) <= 1 || snap.Duration <= 0 {
			return false
		}
		snap.Position = w.posSig.Get()
		_, _, ok := w.nextEpisodeCountdownState(snap, true)
		return ok
	}, func() {
		ui.Box().
			Style(s.Dynamic(func() s.Attr {
				var sw, sh float32
				if stageSize != nil {
					sz := stageSize.Get()
					sw, sh = sz.Width, sz.Height
				}
				padX, padY := ComputeTVOverscanPadding(sw, sh)
				bottom := w.tvActionBottom(padY)
				return s.Of(
					s.Position(s.Absolute),
					s.Right(padX),
					s.Bottom(bottom),
				)
			})).
			Children(func() {
				nextEpBtn := ui.ButtonBase().
					FocusRing(false).
					Label("Next Episode Countdown Pill").
					OnClick(func() {
						if w.core != nil {
							_ = w.core.PlaylistNext()
						}
						w.dismissNextEpisodeCountdown()
					}).
					Style(s.Dynamic(func() s.Attr {
						tk := studio.ResolveLayoutTokens(true, 0)
						return s.Of(
							s.Height(tk.Chrome.CTAHeight),
							s.Padding(0, 26),
							s.Radius(999),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Overflow(s.Clip),
							w.tvFocusRingStyle(),
						)
					}))
				components.ApplyCinemaGlassSurface(nextEpBtn, components.CinemaSurfaceOptions{
					Kind:           components.CinemaSurfaceControl,
					Radius:         999,
					UseLiquidGlass: w.useVideoGlass,
					IOS:            w.isIOSPlatform,
					DimFactor:      w.hdrSurfaceDimFactor,
				})
				nextEpBtn.Children(func() {
					ui.Text(func() string {
						_, rem, ok := w.nextEpisodeCountdownState(w.snapSig.Get(), true)
						if !ok {
							return ""
						}
						glyph := w.confirmGlyphLabel(w.bigScreen.inputDeviceSig.Get())
						return i18n.Tf("tv.nextCountdown", map[string]any{"seconds": rem, "button": glyph})
					}).PassThrough(true).Style(s.Dynamic(func() s.Attr {
						dim := w.hdrSurfaceDimFactor()
						tk := studio.ResolveLayoutTokens(true, 0)
						return s.Of(
							s.FontSize(tk.Type.Control),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
						)
					}))
				})
			})
	})

	// 5. Back Guard Toast ("Press Back again to exit")
	ui.Show(func() bool {
		return w.bigScreen.backGuardToastSig.Get() != ""
	}, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Dynamic(func() s.Attr {
				var sw, sh float32
				if stageSize != nil {
					sz := stageSize.Get()
					sw, sh = sz.Width, sz.Height
				}
				_, padY := ComputeTVOverscanPadding(sw, sh)
				return s.Of(
					s.Position(s.Absolute),
					s.Bottom(padY+16),
					s.Left(0),
					s.Right(0),
					s.Align(s.Center),
				)
			})).
			Children(func() {
				toastBox := ui.Box().
					Label("Back Guard Toast").
					PassThrough(true).
					Style(
						s.Padding(12, 24),
						s.Radius(999),
						s.Overflow(s.Clip),
					)
				components.ApplyCinemaGlassSurface(toastBox, components.CinemaSurfaceOptions{
					Kind:           components.CinemaSurfaceHUD,
					Radius:         999,
					UseLiquidGlass: w.useVideoGlass,
					IOS:            w.isIOSPlatform,
					DimFactor:      w.hdrSurfaceDimFactor,
				})
				toastBox.Children(func() {
					ui.Text(w.bigScreen.backGuardToastSig).PassThrough(true).Style(s.Dynamic(func() s.Attr {
						dim := w.hdrSurfaceDimFactor()
						return s.Of(
							s.FontSize(18),
							s.FontWeight(s.Semibold),
							s.TextColor(s.RGBA(255, 255, 255, 0.95*dim)),
						)
					}))
				})
			})
	})

	// 6. OLED Burn-in Dimmer Overlay (after prolonged pause or audio-only idle)
	ui.Show(func() bool {
		return w.bigScreen.oledDimmerActiveSig.Get()
	}, func() {
		orbitOffsets := [8][2]float32{
			{-40, -24}, {36, -20}, {48, 18}, {-32, 28},
			{0, -34}, {-52, 6}, {24, 32}, {-12, -8},
		}
		ui.Box().
			Label("OLED Burn-in Dimmer").
			OnClick(func() { w.WakeOLEDDimmer() }).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Background(s.RGBA(0, 0, 0, 0.86)),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.Column().
					PassThrough(true).
					Style(s.Dynamic(func() s.Attr {
						step := w.bigScreen.oledShiftStepSig.Get() % len(orbitOffsets)
						off := orbitOffsets[step]
						return s.Of(
							s.Align(s.Center),
							s.Gap(8),
							s.X(off[0]),
							s.Y(off[1]),
						)
					})).
					Children(func() {
						ui.Text(func() string {
							_ = w.bigScreen.oledShiftStepSig.Get()
							return time.Now().Format("15:04")
						}).PassThrough(true).Style(
							s.Font("monospace"),
							s.FontSize(42),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.34)),
						)
						ui.Text(func() string {
							return titleFromSnapshot(w.snapSig.Get(), w.useMediaTitleSig.Get())
						}).PassThrough(true).Style(
							s.FontSize(18),
							s.FontWeight(s.Medium),
							s.TextColor(s.RGBA(255, 255, 255, 0.28)),
						)
					})
			})
	})
}

// formatBigScreenOSDTextSize raises OSD text size comfortably in 10-foot TV/Big Screen mode.
func (w *MainWindow) effectiveOSDTextSize() float32 {
	sz := float32(w.osdTextSizeSig.Get())
	if w.isBigScreen() && sz < 22 {
		return 22
	}
	return sz
}
