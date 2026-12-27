package mainwin

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

type studioSuggestState struct {
	reason    string
	onAccept  func()
	onDismiss func()
}

type reviewStudioState struct {
	mu                sync.RWMutex
	hudCtrl           *uireview.StudioHUDController
	hudState          ui.Reader[uireview.HUDState]
	hudActions        uireview.HUDActions
	audioMeterReader  ui.Reader[mpv.AudioMeterFrame]
	loupeReader       ui.Reader[uireview.LoupeSample]
	drawCtrl          *uireview.DrawController
	onDropLUT         func(path string)
	onDropCompareB    func(path string)
	onQuickMarker     func(drawingJSON string)
	onQuickRate       func(rating int)
	onQuickColorLabel func(label string)
	onToggleReject    func()

	revSig     *ui.Signal[uint64]
	suggestSig *ui.Signal[studioSuggestState]
	altHeld    atomic.Bool
}

var lutExtensions = map[string]bool{
	".cube": true,
	".3dl":  true,
}

// IsLUTFile reports whether path has a supported 1D/3D LUT file extension (.cube or .3dl).
func IsLUTFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	return lutExtensions[ext]
}

// SplitDroppedPathsWithLUTs partitions dropped paths into LUT files (.cube/.3dl),
// external subtitle files, and remaining media files/URLs.
func SplitDroppedPathsWithLUTs(paths []string) (luts, subtitles, media []string) {
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		switch {
		case IsLUTFile(p):
			luts = append(luts, p)
		case IsSubtitleFile(p):
			subtitles = append(subtitles, p)
		default:
			media = append(media, p)
		}
	}
	return luts, subtitles, media
}

func (w *MainWindow) initReviewStudio() {
	w.review.hudCtrl = uireview.NewStudioHUDController()
	w.review.drawCtrl = uireview.NewDrawController()
	w.review.revSig = ui.NewSignal[uint64](0)
	w.review.suggestSig = ui.NewSignalFunc(studioSuggestState{}, nil)
}

func (w *MainWindow) bumpReviewUI() {
	if w.review.revSig == nil {
		return
	}
	w.dispatch(func() {
		w.review.revSig.Set(w.review.revSig.Peek() + 1)
	})
}

// SetReviewHUD wires the reactive Pro Review HUD state and callbacks into MainWindow.
// Passing nil for state disables Studio mode rendering and restores standard Cinema UI.
func (w *MainWindow) SetReviewHUD(state ui.Reader[uireview.HUDState], actions uireview.HUDActions) {
	w.review.mu.Lock()
	if w.review.hudCtrl == nil {
		w.review.hudCtrl = uireview.NewStudioHUDController()
	}
	w.review.hudState = state
	w.review.hudActions = actions
	w.review.mu.Unlock()
	w.bumpReviewUI()
}

// SetAudioMeterReader configures a dedicated live audio meter frame reader for the
// docked Studio Audio Meters panel (falling back to HUDState.AudioMeterFrame if nil).
func (w *MainWindow) SetAudioMeterReader(r ui.Reader[mpv.AudioMeterFrame]) {
	w.review.mu.Lock()
	w.review.audioMeterReader = r
	w.review.mu.Unlock()
	w.bumpReviewUI()
}

// SetLoupeReader configures a dedicated live pixel loupe sample reader for the
// Studio Pixel Loupe HUD (falling back to HUDState.Loupe if nil).
func (w *MainWindow) SetLoupeReader(r ui.Reader[uireview.LoupeSample]) {
	w.review.mu.Lock()
	w.review.loupeReader = r
	w.review.mu.Unlock()
	w.bumpReviewUI()
}

// SetDrawController attaches the frame-level vector drawing controller used by
// RenderDrawOverlay and RenderPassiveDrawings in Studio mode.
func (w *MainWindow) SetDrawController(dc *uireview.DrawController) {
	w.review.mu.Lock()
	if dc == nil {
		dc = uireview.NewDrawController()
	}
	w.review.drawCtrl = dc
	w.review.mu.Unlock()
	w.bumpReviewUI()
}

// SetOnDropLUT registers the handler invoked when a .cube or .3dl file is dropped onto MainWindow.
func (w *MainWindow) SetOnDropLUT(fn func(path string)) {
	w.review.mu.Lock()
	w.review.onDropLUT = fn
	w.review.mu.Unlock()
}

// SetOnDropCompareB registers the handler invoked when Alt/Option is held while
// dropping a video file onto MainWindow in Studio mode to start A/B comparison.
func (w *MainWindow) SetOnDropCompareB(fn func(path string)) {
	w.review.mu.Lock()
	w.review.onDropCompareB = fn
	w.review.mu.Unlock()
}

// SetOnQuickMarker registers the handler invoked by the Studio quick marker shortcut (M),
// passing serialized vector drawings (JSON) from the active DrawController if present.
func (w *MainWindow) SetOnQuickMarker(fn func(drawingJSON string)) {
	w.review.mu.Lock()
	w.review.onQuickMarker = fn
	w.review.mu.Unlock()
}

// SetOnQuickRate registers the Studio rating shortcut handler (keys 1..5 to rate, 0 to clear).
func (w *MainWindow) SetOnQuickRate(fn func(rating int)) {
	w.review.mu.Lock()
	w.review.onQuickRate = fn
	w.review.mu.Unlock()
}

// SetOnQuickColorLabel registers the Studio color-label shortcut handler (Shift+1..5).
func (w *MainWindow) SetOnQuickColorLabel(fn func(label string)) {
	w.review.mu.Lock()
	w.review.onQuickColorLabel = fn
	w.review.mu.Unlock()
}

// SetOnToggleReject registers the Studio reject-toggle shortcut handler (key X).
func (w *MainWindow) SetOnToggleReject(fn func()) {
	w.review.mu.Lock()
	w.review.onToggleReject = fn
	w.review.mu.Unlock()
}

// SetStudioSuggestBanner displays (or clears when reason == "") a sleek non-blocking
// top-right auto-suggest toast pill in Cinema mode (e.g. "ProRes / S-Log3 detected · Switch to Studio").
func (w *MainWindow) SetStudioSuggestBanner(reason string, onAccept func(), onDismiss func()) {
	if w.review.suggestSig == nil {
		return
	}
	trimmed := strings.TrimSpace(reason)
	w.dispatch(func() {
		w.review.suggestSig.Set(studioSuggestState{
			reason:    trimmed,
			onAccept:  onAccept,
			onDismiss: onDismiss,
		})
	})
}

func (w *MainWindow) reviewSnapshot() (ui.Reader[uireview.HUDState], uireview.HUDActions, *uireview.StudioHUDController, *uireview.DrawController) {
	w.review.mu.RLock()
	defer w.review.mu.RUnlock()
	return w.review.hudState, w.review.hudActions, w.review.hudCtrl, w.review.drawCtrl
}

func (w *MainWindow) isStudioMode() bool {
	if w.review.revSig != nil {
		_ = w.review.revSig.Get()
	}
	w.review.mu.RLock()
	st := w.review.hudState
	w.review.mu.RUnlock()
	if st == nil {
		return false
	}
	return st.Get().WorkspaceMode == review.ModeStudio
}

func (w *MainWindow) isStudioModePeek() bool {
	w.review.mu.RLock()
	st := w.review.hudState
	w.review.mu.RUnlock()
	if st == nil {
		return false
	}
	return ui.Untrack(st.Get).WorkspaceMode == review.ModeStudio
}

func (w *MainWindow) anyStudioPopoverOpenPeek() bool {
	w.review.mu.RLock()
	ctrl := w.review.hudCtrl
	w.review.mu.RUnlock()
	if ctrl == nil {
		return false
	}
	return ctrl.ColorPopoverOpen.Peek() ||
		ctrl.GuidesPopoverOpen.Peek() ||
		ctrl.TCJumpPopoverOpen.Peek() ||
		ctrl.LUTPopoverOpen.Peek() ||
		ctrl.ZoomPopoverOpen.Peek()
}

func (w *MainWindow) invokeQuickMarker() bool {
	w.review.mu.RLock()
	onQuick := w.review.onQuickMarker
	dc := w.review.drawCtrl
	hudAction := w.review.hudActions.OnQuickMarker
	w.review.mu.RUnlock()

	if onQuick != nil {
		var drawingJSON string
		if dc != nil {
			if raw, err := dc.ExportJSON(); err == nil {
				drawingJSON = raw
			}
		}
		onQuick(drawingJSON)
		return true
	}
	if hudAction != nil {
		hudAction()
		return true
	}
	return false
}

func (w *MainWindow) trackAltModifier(ev ui.KeyEvent, pressed bool) {
	if ev.Code == ui.CodeAltLeft || ev.Code == ui.CodeAltRight {
		w.review.altHeld.Store(pressed)
		return
	}
	if pressed && ev.Mods&ui.Alt != 0 {
		w.review.altHeld.Store(true)
	} else if !pressed && ev.Mods&ui.Alt == 0 {
		w.review.altHeld.Store(false)
	}
}

func isPrimaryStudioMod(mods ui.Modifiers, goos string) bool {
	if goos == "darwin" {
		return mods == (ui.Shift | ui.Super)
	}
	return mods == (ui.Shift | ui.Ctrl)
}

func (w *MainWindow) handleReviewEscape() bool {
	if !w.isStudioModePeek() {
		return false
	}
	hudState, actions, hudCtrl, drawCtrl := w.reviewSnapshot()
	if w.anyStudioPopoverOpenPeek() && hudCtrl != nil {
		hudCtrl.ClosePopovers()
		return true
	}
	if hudState != nil && ui.Untrack(hudState.Get).DrawActive {
		if actions.OnToggleDraw != nil {
			actions.OnToggleDraw()
			return true
		}
		if drawCtrl != nil {
			drawCtrl.SetActive(false)
			return true
		}
	}
	return false
}

// handleReviewKeyEvent implements Studio Review keyboard shortcuts:
//   - Any mode:
//     Shift+Cmd+P (macOS) / Shift+Ctrl+P (Win/Linux): Toggle Studio <-> Cinema mode
//   - Studio mode only (when no text input is focused):
//     J / K / L          : NLE shuttle reverse / stop / forward
//     Shift+L / Alt+L    : Toggle LUT bypass
//     , / .              : Single-frame step back / forward
//     G                  : Open SMPTE Timecode Jump popover
//     I / O              : Mark In / Mark Out
//     Shift+A            : Create subclip from In/Out marks
//     M                  : Quick marker (attaching active vector drawing JSON if present)
//     D                  : Toggle frame drawing overlay
//     Tab                : Toggle A/B source when CompareActive
//     1..5 / 0           : Rate clip 1..5 stars / clear rating
//     X                  : Toggle clip reject flag
//     Shift+1..5         : Assign color label (red, yellow, green, blue, purple)
//     Escape             : Close open Studio HUD popover or exit active Draw mode
func (w *MainWindow) handleReviewKeyEvent(ev ui.KeyEvent) bool {
	hudState, actions, hudCtrl, drawCtrl := w.reviewSnapshot()

	// Global Studio <-> Cinema toggle: Shift+Cmd+P (macOS) / Shift+Ctrl+P (Win/Linux).
	if ev.Key == ui.KeyP && isPrimaryStudioMod(ev.Mods, w.goos) {
		if actions.OnSwitchMode != nil {
			next := review.ModeStudio
			if w.isStudioModePeek() {
				next = review.ModeCinema
			}
			actions.OnSwitchMode(next)
			return true
		}
		return false
	}

	if !w.isStudioModePeek() {
		return false
	}

	var curState uireview.HUDState
	if hudState != nil {
		curState = ui.Untrack(hudState.Get)
	}

	if ev.Key == ui.KeyEscape && ev.Mods == 0 {
		if w.anyStudioPopoverOpenPeek() && hudCtrl != nil {
			hudCtrl.ClosePopovers()
			return true
		}
		if curState.DrawActive {
			if actions.OnToggleDraw != nil {
				actions.OnToggleDraw()
				return true
			}
			if drawCtrl != nil {
				drawCtrl.SetActive(false)
				return true
			}
		}
		return false
	}

	// Shift+L or Alt+L: Toggle LUT Bypass
	if ev.Key == ui.KeyL && (ev.Mods == ui.Shift || ev.Mods == ui.Alt) {
		if actions.OnToggleLUTBypass != nil {
			actions.OnToggleLUTBypass()
			return true
		}
		return false
	}

	// Shift+A: Create Subclip
	if ev.Key == ui.KeyA && ev.Mods == ui.Shift {
		if actions.OnSaveSubclip != nil {
			actions.OnSaveSubclip()
			return true
		}
		return false
	}

	// Shift+1..5: Color Labels (red, yellow, green, blue, purple)
	if ev.Mods == ui.Shift && ev.Key >= ui.Key1 && ev.Key <= ui.Key5 {
		idx := int(ev.Key - ui.Key1)
		if idx >= 0 && idx < len(uireview.ProColorLabels) {
			w.review.mu.RLock()
			fn := w.review.onQuickColorLabel
			w.review.mu.RUnlock()
			if fn != nil {
				fn(uireview.ProColorLabels[idx])
				return true
			}
		}
		return false
	}

	if ev.Mods != 0 {
		return false
	}

	switch ev.Key {
	case ui.KeyJ:
		if actions.OnShuttleReverse != nil {
			actions.OnShuttleReverse()
			return true
		}
	case ui.KeyK:
		if actions.OnShuttleStop != nil {
			actions.OnShuttleStop()
			return true
		}
	case ui.KeyL:
		if actions.OnShuttleForward != nil {
			actions.OnShuttleForward()
			return true
		}
	case ui.KeyComma:
		if actions.OnStepFrame != nil {
			actions.OnStepFrame(-1)
			return true
		}
	case ui.KeyPeriod:
		if actions.OnStepFrame != nil {
			actions.OnStepFrame(1)
			return true
		}
	case ui.KeyG:
		if hudCtrl != nil {
			hudCtrl.OpenTimecodeJump()
			return true
		}
	case ui.KeyI:
		if actions.OnMarkIn != nil {
			actions.OnMarkIn()
			return true
		}
	case ui.KeyO:
		if actions.OnMarkOut != nil {
			actions.OnMarkOut()
			return true
		}
	case ui.KeyM:
		return w.invokeQuickMarker()
	case ui.KeyD:
		if actions.OnToggleDraw != nil {
			actions.OnToggleDraw()
			return true
		}
		if drawCtrl != nil {
			drawCtrl.SetActive(!drawCtrl.State.Peek().Active)
			return true
		}
	case ui.KeyTab:
		if curState.CompareActive && actions.OnUpdateCompare != nil {
			sess := curState.CompareSession
			if sess.Mode == "" {
				sess = compare.NewSession()
			}
			sess.Mode = compare.ModeToggle
			sess.ShowB = !sess.ShowB
			actions.OnUpdateCompare(sess)
			return true
		}
	case ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5:
		w.review.mu.RLock()
		fn := w.review.onQuickRate
		w.review.mu.RUnlock()
		if fn != nil {
			rating := 0
			if ev.Key != ui.Key0 {
				rating = int(ev.Key-ui.Key1) + 1
			}
			fn(rating)
			return true
		}
	case ui.KeyX:
		w.review.mu.RLock()
		fn := w.review.onToggleReject
		w.review.mu.RUnlock()
		if fn != nil {
			fn()
			return true
		}
	}
	return false
}

// HandleDroppedPathsWithMods routes dropped files with explicit modifier awareness:
//   - .cube / .3dl files invoke onDropLUT(path) instead of opening as media;
//   - Subtitle files load via core.LoadExternalSubtitle;
//   - Video files dropped while holding Alt/Option in Studio mode invoke onDropCompareB(path);
//   - Remaining media files open normally via core.OpenURLs.
func (w *MainWindow) HandleDroppedPathsWithMods(paths []string, altHeld bool) {
	if len(paths) == 0 {
		return
	}
	luts, subs, media := SplitDroppedPathsWithLUTs(paths)

	if len(luts) > 0 {
		w.review.mu.RLock()
		onDropLUT := w.review.onDropLUT
		w.review.mu.RUnlock()
		if onDropLUT != nil {
			for _, lp := range luts {
				onDropLUT(lp)
			}
		}
	}

	if w.core != nil {
		for _, sub := range subs {
			_ = w.core.LoadExternalSubtitle(sub)
		}
	}

	if len(media) == 0 {
		return
	}

	if altHeld && w.isStudioModePeek() {
		w.review.mu.RLock()
		onCompareB := w.review.onDropCompareB
		w.review.mu.RUnlock()
		if onCompareB != nil {
			onCompareB(media[0])
			return
		}
	}

	if w.core != nil {
		w.core.OpenURLs(media)
	}
}

// renderStudioOverlays mounts all Studio viewport overlays in strict z-order over the video
// stage (above video/underlay, below HUD bars and popovers) ONLY when in Studio mode:
//  1. RenderGuidesOverlay (input-transparent aspect masks & safe zones including 9:16)
//  2. RenderPassiveDrawings (saved frame annotations when draw mode is inactive)
//  3. RenderWipeOverlay (draggable A/B split divider + compare toolbar)
//  4. RenderZoomPanOverlay & RenderLoupeHUD (zoom > 1x pan layer & live pixel loupe)
//  5. RenderDrawOverlay (interactive vector annotation canvas when DrawActive)
//  6. RenderAudioMetersPanel (docked right edge when AudioMeterEnabled)
//  7. RenderScopesControlPanel (floating popover when ScopesActive)
func (w *MainWindow) renderStudioOverlays() {
	ui.Show(w.isStudioMode, func() {
		ui.Dynamic(func() {
			if w.review.revSig != nil {
				_ = w.review.revSig.Get()
			}
			w.review.mu.RLock()
			hudState := w.review.hudState
			actions := w.review.hudActions
			audioReader := w.review.audioMeterReader
			loupeReader := w.review.loupeReader
			drawCtrl := w.review.drawCtrl
			w.review.mu.RUnlock()

			if hudState == nil {
				return
			}
			if drawCtrl == nil {
				drawCtrl = uireview.NewDrawController()
			}

			// Keep DrawController.Active synchronized with HUDState.DrawActive.
			ui.Effect(func() {
				want := hudState.Get().DrawActive
				if drawCtrl.State.Peek().Active != want {
					drawCtrl.SetActive(want)
				}
			})

			guideCfg := ui.NewMemoFunc(func() uireview.GuideConfig {
				return hudState.Get().Guides
			}, nil)
			videoAspect := ui.NewMemo(func() float64 {
				return hudState.Get().VideoAspect()
			})
			passiveDrawings := ui.NewMemoFunc(func() []store.VectorDrawing {
				if hudState.Get().DrawActive {
					return nil
				}
				return drawCtrl.State.Get().Drawings
			}, nil)
			audioFrame := ui.NewMemoFunc(func() mpv.AudioMeterFrame {
				if audioReader != nil {
					return audioReader.Get()
				}
				return hudState.Get().AudioMeterFrame
			}, nil)
			soloMask := ui.NewMemo(func() uint32 {
				return hudState.Get().AudioSoloMask
			})
			muteMask := ui.NewMemo(func() uint32 {
				return hudState.Get().AudioMuteMask
			})
			loupeSample := ui.NewMemoFunc(func() uireview.LoupeSample {
				st := hudState.Get()
				if loupeReader != nil {
					sample := loupeReader.Get()
					if !st.LoupeActive && !sample.Visible {
						return uireview.LoupeSample{}
					}
					if st.LoupeActive {
						sample.Visible = true
					}
					return sample
				}
				if !st.LoupeActive {
					return uireview.LoupeSample{}
				}
				sample := st.Loupe
				sample.Visible = true
				return sample
			}, nil)

			ui.Box().
				Label("Studio Overlays Layer").
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				).Children(func() {
				// 1. Guides & Safe Zones (input-transparent)
				uireview.RenderGuidesOverlay(guideCfg, videoAspect)

				// 2. Passive saved frame drawings (input-transparent)
				uireview.RenderPassiveDrawings(passiveDrawings, videoAspect)

				// 3. A/B Compare Wipe / Split / Diff overlay
				uireview.RenderWipeOverlay(hudState, actions)

				// 4. Zoom/Pan & Pixel Loupe overlays
				uireview.RenderZoomPanOverlay(hudState, actions)
				uireview.RenderLoupeHUD(loupeSample)

				// 5. Interactive Vector Draw overlay
				uireview.RenderDrawOverlay(drawCtrl, videoAspect, func() {
					drawCtrl.SetActive(false)
					if actions.OnToggleDraw != nil && ui.Untrack(hudState.Get).DrawActive {
						actions.OnToggleDraw()
					}
				})

				// 6. Docked Audio Meters Panel (right edge, clear of Top & Bottom HUD bars)
				ui.Show(func() bool {
					return hudState.Get().AudioMeterEnabled
				}, func() {
					ui.Box().
						Label("Studio Audio Meters Dock").
						Style(
							s.Position(s.Absolute),
							s.Top(58),
							s.Right(14),
						).Children(func() {
						uireview.RenderAudioMetersPanel(audioFrame, soloMask, muteMask, actions)
					})
				})

				// 7. Floating GPU Scopes Control Panel (top-left, clear of Top bar & Audio Meters)
				ui.Show(func() bool {
					return hudState.Get().ScopesActive
				}, func() {
					ui.Box().
						Label("Studio Scopes Control Dock").
						Style(
							s.Position(s.Absolute),
							s.Top(58),
							s.Left(14),
						).Children(func() {
						uireview.RenderScopesControlPanel(hudState, actions)
					})
				})
			})
		})
	})
}

// renderStudioHUDLayer mounts RenderStudioHUD (Top Bar + Bottom Pro Transport Bar)
// in place of the standard Cinema OSC whenever MainWindow is in Studio mode.
func (w *MainWindow) renderStudioHUDLayer() {
	ui.Show(func() bool {
		return !w.cropActiveSig.Get() && w.isStudioMode()
	}, func() {
		ui.Dynamic(func() {
			if w.review.revSig != nil {
				_ = w.review.revSig.Get()
			}
			hudState, actions, hudCtrl, _ := w.reviewSnapshot()
			if hudState == nil {
				return
			}
			effective := actions
			if effective.OnQuickMarker == nil {
				effective.OnQuickMarker = func() {
					_ = w.invokeQuickMarker()
				}
			}
			uireview.RenderStudioHUD(hudCtrl, hudState, effective)
		})
	})
}

// renderStudioSuggestBanner renders a sleek non-blocking auto-suggest toast pill at top-right
// in Cinema mode when professional footage (e.g. ProRes / S-Log3) is detected.
func (w *MainWindow) renderStudioSuggestBanner(titleBar ui.Reader[ui.TitleBar], headerDocked ui.Reader[bool]) {
	if w.review.suggestSig == nil {
		return
	}
	ui.Show(func() bool {
		return !w.isStudioMode() && !w.cropActiveSig.Get() && w.review.suggestSig.Get().reason != ""
	}, func() {
		ui.Box().
			Label("Studio Suggest Banner Container").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Right(16),
				s.Dynamic(func() s.Attr {
					if headerDocked != nil && headerDocked.Get() {
						return s.Top(14)
					}
					var tbH float32 = 36
					if titleBar != nil {
						tbH = max(tbH, titleBar.Get().Height)
					}
					return s.Top(tbH + 14)
				}),
			).Children(func() {
			ui.Row().
				Label("Studio Suggest Banner").
				Style(
					s.Height(34),
					s.Padding(0, 8, 0, 12),
					s.Radius(17),
					s.BorderWidth(1),
					s.Background(uireview.DarkHUD.SurfaceObsidian),
					s.BorderColor(uireview.DarkHUD.AccentAmber.Alpha(0.45)),
					s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: uireview.DarkHUD.Shadow}),
					s.Align(s.Center),
					s.Gap(8),
				).Children(func() {
				ui.Box().Style(
					s.Width(6),
					s.Height(6),
					s.Radius(3),
					s.Background(uireview.DarkHUD.AccentAmber),
					s.NoShrink(true),
				)
				ui.Text(func() string {
					reason := w.review.suggestSig.Get().reason
					msg := i18n.Tf("review.mode.suggest", map[string]any{"reason": reason})
					if msg == "" || msg == "review.mode.suggest" {
						return reason + " detected · Switch to Studio"
					}
					return msg
				}).Label("Studio Suggest Message").Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.TextColor(uireview.DarkHUD.TextPrimary),
					s.SingleLine(true),
				)

				acceptLabel := i18n.T("review.mode.openStudio")
				if acceptLabel == "" || acceptLabel == "review.mode.openStudio" {
					acceptLabel = "Switch to Studio"
				}
				ui.ButtonBase().
					Label("Switch to Studio").
					Tooltip(acceptLabel).
					OnClick(func() {
						st := w.review.suggestSig.Peek()
						w.review.suggestSig.Set(studioSuggestState{})
						if st.onAccept != nil {
							st.onAccept()
						}
					}).
					Style(
						s.Height(24),
						s.Padding(0, 10),
						s.Radius(12),
						s.Background(uireview.DarkHUD.AccentAmber.Alpha(0.22)),
						s.BorderWidth(1),
						s.BorderColor(uireview.DarkHUD.AccentAmber.Alpha(0.55)),
						s.TextColor(uireview.DarkHUD.AccentAmber),
						s.Hover(s.Background(uireview.DarkHUD.AccentAmber.Alpha(0.32))),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.NoShrink(true),
						ui.Animate(uireview.ControlTransition),
					).Children(func() {
					ui.Text(acceptLabel).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
					)
				})

				ui.ButtonBase().
					Label("Dismiss Studio Suggestion").
					Tooltip("Dismiss").
					OnClick(func() {
						st := w.review.suggestSig.Peek()
						w.review.suggestSig.Set(studioSuggestState{})
						if st.onDismiss != nil {
							st.onDismiss()
						}
					}).
					Style(
						s.Width(22),
						s.Height(22),
						s.Radius(11),
						s.Background(s.Transparent),
						s.TextColor(uireview.DarkHUD.TextMuted),
						s.Hover(s.Background(uireview.DarkHUD.ControlHover), s.TextColor(uireview.DarkHUD.TextPrimary)),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.NoShrink(true),
						ui.Animate(uireview.ControlTransition),
					).Children(func() {
					ui.Text("×").Style(s.FontSize(13), s.FontWeight(s.Bold))
				})
			})
		})
	})
}
