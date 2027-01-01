package settings

import (
	"fmt"
	"math"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
)

const (
	settingsTVOverscanMinX float32 = 48
	settingsTVOverscanMinY float32 = 27
	settingsTVOverscanFrac float32 = 0.05
)

var mobileSettingsOverride atomic.Int32 // 0 = auto (platform.IsMobile), 1 = force mobile, 2 = force desktop

func isMobileSettings() bool {
	switch mobileSettingsOverride.Load() {
	case 1:
		return true
	case 2:
		return false
	default:
		return platform.IsMobile()
	}
}

// setMobileSettingsForTest overrides mobile DesktopOnly filtering in headless tests.
func setMobileSettingsForTest(mobile bool) func() {
	mode := int32(2)
	if mobile {
		mode = 1
	}
	prev := mobileSettingsOverride.Swap(mode)
	return func() { mobileSettingsOverride.Store(prev) }
}

// TVSettingsMetrics captures 10-foot TV / Big Screen sizing and overscan tokens for Settings.
type TVSettingsMetrics struct {
	IsBigScreen           bool
	PageTitleFontSize     float32
	SectionHeaderFontSize float32
	TitleFontSize         float32
	DescFontSize          float32
	RowMinHeight          float32
	RowPadV               float32
	OverscanPadX          float32
	OverscanPadY          float32
}

// SettingsTVMetrics returns layout & typography tokens for desktop or 10-foot TV / Big Screen Settings.
func SettingsTVMetrics(bigScreen bool, viewportW, viewportH float32) TVSettingsMetrics {
	if !bigScreen {
		return TVSettingsMetrics{
			IsBigScreen:           false,
			PageTitleFontSize:     20,
			SectionHeaderFontSize: 14,
			TitleFontSize:         13,
			DescFontSize:          11.5,
			RowMinHeight:          46,
			RowPadV:               10,
		}
	}
	ovX := settingsTVOverscanMinX
	if viewportW > 0 {
		ovX = max(settingsTVOverscanMinX, float32(math.Round(float64(viewportW*settingsTVOverscanFrac))))
	}
	ovY := settingsTVOverscanMinY
	if viewportH > 0 {
		ovY = max(settingsTVOverscanMinY, float32(math.Round(float64(viewportH*settingsTVOverscanFrac))))
	}
	return TVSettingsMetrics{
		IsBigScreen:           true,
		PageTitleFontSize:     28,
		SectionHeaderFontSize: 19,
		TitleFontSize:         19,
		DescFontSize:          15.5,
		RowMinHeight:          58,
		RowPadV:               15,
		OverscanPadX:          ovX,
		OverscanPadY:          ovY,
	}
}

// isHighRiskTVSetting reports whether key is a high-risk display/audio setting
// that should use SafeApply 10-second auto-rollback protection in TV/Big Screen mode.
func isHighRiskTVSetting(key config.Key) bool {
	switch key {
	case config.KeyEnableHdrSupport,
		config.KeyHardwareDecoder,
		config.KeyRenderMode,
		config.KeySpdifAC3,
		config.KeySpdifDTS,
		config.KeySpdifDTSHD,
		config.KeySpdifEAC3,
		config.KeySpdifTRUEHD:
		return true
	default:
		return false
	}
}

// SetOnExitBigScreen sets the callback invoked when the user activates the
// "Exit Big Screen Mode" control in Settings.
func (w *SettingsWindow) SetOnExitBigScreen(fn func()) {
	w.mu.Lock()
	w.OnExitBigScreen = fn
	w.mu.Unlock()
}

func (w *SettingsWindow) triggerExitBigScreen() {
	w.mu.Lock()
	fn := w.OnExitBigScreen
	w.mu.Unlock()
	if fn != nil {
		fn()
		return
	}
	platform.SetBigScreenMode(false)
}

func (w *SettingsWindow) isBigScreen() bool {
	if w.bigScreenSig != nil && w.bigScreenSig.Get() {
		return true
	}
	return platform.IsTVOrBigScreen()
}

func (w *SettingsWindow) isBigScreenPeek() bool {
	if w.bigScreenSig != nil && w.bigScreenSig.Peek() {
		return true
	}
	return platform.IsTVOrBigScreen()
}

func (w *SettingsWindow) isBigScreenPref() bool {
	if w.bigScreenPrefSig != nil {
		return w.bigScreenPrefSig.Get()
	}
	return platform.IsBigScreen()
}

func (w *SettingsWindow) syncBigScreenSignals() {
	if w.bigScreenSig != nil {
		next := platform.IsTVOrBigScreen()
		if w.bigScreenSig.Peek() != next {
			w.bigScreenSig.Set(next)
		}
	}
	if w.bigScreenPrefSig != nil {
		next := platform.IsBigScreen()
		if w.bigScreenPrefSig.Peek() != next {
			w.bigScreenPrefSig.Set(next)
		}
	}
}

// BeginSafeApply applies a high-risk TV display/audio setting under a 10-second
// auto-rollback guard and displays the inline Keep / Revert confirmation banner.
func (w *SettingsWindow) BeginSafeApply(label string, apply func() error, rollback func()) error {
	if w.safeApply == nil {
		w.safeApply = tvcontrol.NewSafeApplyController()
	}
	if label == "" {
		label = "display/audio setting"
	}
	wrappedRollback := func() {
		if rollback != nil {
			rollback()
		}
		w.postMain(func() {
			w.stopSafeApplyTicker()
			if w.safeApplyActive != nil {
				w.safeApplyActive.Set(false)
			}
			if w.safeApplyRemaining != nil {
				w.safeApplyRemaining.Set(0)
			}
		})
	}
	if err := w.safeApply.Apply(apply, wrappedRollback); err != nil {
		return err
	}
	rem := w.safeApply.RemainingSeconds()
	if rem <= 0 {
		rem = 10
	}
	w.postMain(func() {
		if w.safeApplyLabel != nil {
			w.safeApplyLabel.Set(label)
		}
		if w.safeApplyRemaining != nil {
			w.safeApplyRemaining.Set(rem)
		}
		if w.safeApplyActive != nil {
			w.safeApplyActive.Set(true)
		}
		w.scheduleSafeApplyTick()
	})
	return nil
}

// ConfirmSafeApply keeps the pending high-risk setting change and dismisses the banner.
func (w *SettingsWindow) ConfirmSafeApply() bool {
	if w.safeApply == nil {
		return false
	}
	ok := w.safeApply.Confirm()
	w.postMain(func() {
		w.stopSafeApplyTicker()
		if w.safeApplyActive != nil {
			w.safeApplyActive.Set(false)
		}
		if w.safeApplyRemaining != nil {
			w.safeApplyRemaining.Set(0)
		}
	})
	return ok
}

// CancelSafeApply immediately reverts the pending high-risk setting change and dismisses the banner.
func (w *SettingsWindow) CancelSafeApply() bool {
	if w.safeApply == nil {
		return false
	}
	ok := w.safeApply.Cancel()
	w.postMain(func() {
		w.stopSafeApplyTicker()
		if w.safeApplyActive != nil {
			w.safeApplyActive.Set(false)
		}
		if w.safeApplyRemaining != nil {
			w.safeApplyRemaining.Set(0)
		}
	})
	return ok
}

// SafeApplyBannerText returns the inline confirmation banner message when a rollback countdown is active.
func (w *SettingsWindow) SafeApplyBannerText() string {
	if w.safeApplyActive == nil || !w.safeApplyActive.Peek() {
		return ""
	}
	rem := 0
	if w.safeApplyRemaining != nil {
		rem = w.safeApplyRemaining.Peek()
	}
	if w.safeApply != nil {
		if live := w.safeApply.RemainingSeconds(); live > 0 {
			rem = live
		}
	}
	lbl := "display/audio setting"
	if w.safeApplyLabel != nil && w.safeApplyLabel.Peek() != "" {
		lbl = w.safeApplyLabel.Peek()
	}
	return fmt.Sprintf("Keep %s? Reverting in %ds", lbl, rem)
}

func (w *SettingsWindow) stopSafeApplyTicker() {
	w.mu.Lock()
	cancel := w.safeApplyTickCancel
	w.safeApplyTickCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *SettingsWindow) scheduleSafeApplyTick() {
	w.stopSafeApplyTicker()
	w.mu.Lock()
	c := w.uiCtx
	w.mu.Unlock()
	if c == nil || w.safeApply == nil {
		return
	}
	cancel := c.After(500*time.Millisecond, func() {
		rem := w.safeApply.RemainingSeconds()
		if rem <= 0 {
			w.safeApplyRemaining.Set(0)
			w.safeApplyActive.Set(false)
			return
		}
		w.safeApplyRemaining.Set(rem)
		w.scheduleSafeApplyTick()
	})
	w.mu.Lock()
	w.safeApplyTickCancel = cancel
	w.mu.Unlock()
}

func (w *SettingsWindow) renderSafeApplyBanner(colors func() kubaiColors) {
	if w.safeApplyActive == nil {
		return
	}
	ui.Show(w.safeApplyActive.Get, func() {
		ui.Row().
			Label("Safe Apply Confirmation Banner").
			Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(14, 20),
				s.Radius(14),
				s.BorderWidth(1.5),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(14),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.warning.Alpha(0.16)),
						s.BorderColor(sc.warning.Alpha(0.55)),
					)
				}),
			).
			Children(func() {
				ui.Text(func() string {
					lbl := "display/audio setting"
					if w.safeApplyLabel != nil && w.safeApplyLabel.Get() != "" {
						lbl = w.safeApplyLabel.Get()
					}
					rem := w.safeApplyRemaining.Get()
					return fmt.Sprintf("Keep %s? Reverting in %ds", lbl, rem)
				}).
					Label("Safe Apply Countdown Text").
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.Dynamic(func() s.Attr {
							m := SettingsTVMetrics(w.isBigScreen(), 0, 0)
							fs := max(float32(14), m.TitleFontSize-1)
							return s.Of(s.FontSize(fs), s.TextColor(colors().textPrimary))
						}),
					)
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
					ui.Button("Keep").
						Label("Keep Setting").
						Style(kubaiPrimaryBtnStyle(colors), s.MinHeight(40), s.Padding(0, 18)).
						OnClick(func() { w.ConfirmSafeApply() })
					ui.Button("Revert").
						Label("Revert Setting").
						Style(kubaiDangerBtnStyle(colors), s.MinHeight(40), s.Padding(0, 18)).
						OnClick(func() { w.CancelSafeApply() })
				})
			})
	})
}

func (w *SettingsWindow) renderExitBigScreenButton(colors func() kubaiColors) {
	ui.Show(w.isBigScreenPref, func() {
		ui.Button(i18n.T("menu.exitBigScreenMode")).
			Label("Exit Big Screen Mode").
			OnClick(w.triggerExitBigScreen).
			Style(
				s.NoShrink(true),
				s.Height(40),
				s.MinHeight(40),
				s.Padding(0, 18),
				s.Radius(20),
				s.FontSize(15),
				s.FontWeight(s.Semibold),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Background(sc.danger.Alpha(0.16)),
						s.TextColor(sc.danger),
						s.Hover(s.Background(sc.danger.Alpha(0.24))),
						s.Focused(
							s.BorderWidth(2.5),
							s.BorderColor(sc.textPrimary),
							s.Background(sc.danger.Alpha(0.28)),
						),
					)
				}),
			)
	})
}

// filterDesktopOnlySection returns a copy of sec with DesktopOnly items/children removed
// when mobile filtering is active. Returns nil if the section itself is DesktopOnly or has no remaining items.
func filterDesktopOnlySection(sec *Section) *Section {
	if sec == nil {
		return nil
	}
	if !isMobileSettings() {
		return sec
	}
	if sec.DesktopOnly {
		return nil
	}
	filtered := make([]*Item, 0, len(sec.Items))
	for _, it := range sec.Items {
		if it == nil {
			continue
		}
		if it.DesktopOnly {
			continue
		}
		if it.IsCardBreak {
			// Avoid leading or consecutive card breaks.
			if len(filtered) > 0 && !filtered[len(filtered)-1].IsCardBreak {
				filtered = append(filtered, it)
			}
			continue
		}
		filtered = append(filtered, it)
	}
	// Trim trailing CardBreak
	for len(filtered) > 0 && filtered[len(filtered)-1].IsCardBreak {
		filtered = filtered[:len(filtered)-1]
	}
	if len(filtered) == 0 {
		return nil
	}
	cp := *sec
	cp.Items = filtered
	return &cp
}
