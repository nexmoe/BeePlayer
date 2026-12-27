package mainwin

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

const hdrBadgeDisplayDuration = 3500 * time.Millisecond

var hdrBadgeTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 220 * time.Millisecond,
		Ease:     ui.EaseOut,
	},
	Opacity: true,
	Pose:    true,
}

// FormatHDRBadge produces the crisp transient pill label for HDR / Dolby Vision playback
// (e.g., "DV P7 FEL", "DV P7 MEL", "DV P8", "DV P5", "HDR10+", "HDR10", "HLG").
// Returns an empty string for SDR or non-HDR content.
func FormatHDRBadge(snap player.Snapshot) string {
	if snap.DoviProfile > 0 {
		el := strings.ToUpper(strings.TrimSpace(snap.DoviEL))
		if el == "FEL" || el == "MEL" {
			return fmt.Sprintf("DV P%d %s", snap.DoviProfile, el)
		}
		return fmt.Sprintf("DV P%d", snap.DoviProfile)
	}
	hdr := strings.TrimSpace(snap.HDRFormat)
	if hdr == "" {
		return ""
	}
	switch strings.ToLower(hdr) {
	case "sdr":
		return ""
	case "dolby vision", "dv":
		return "DV"
	case "hdr10+", "hdr10plus":
		return "HDR10+"
	case "hdr10", "pq", "smpte2084", "st2084":
		return "HDR10"
	case "hlg", "arib-std-b67":
		return "HLG"
	default:
		return hdr
	}
}

func (w *MainWindow) updateHDRBadgeForSnapshot(previous, snap player.Snapshot) {
	if snap.State == model.StateIdle || snap.State == model.StateStopping || snap.State == model.StateShuttingDown || snap.State == model.StateShutDown {
		w.hdrBadgeLastKey = ""
		w.hideHDRBadge()
		return
	}
	if snap.CurrentURL != previous.CurrentURL {
		w.hdrBadgeLastKey = ""
	}
	if !w.showHdrBadgeSig.Peek() {
		w.hideHDRBadge()
		return
	}
	if snap.State != model.StatePlaying {
		return
	}
	label := FormatHDRBadge(snap)
	if label == "" {
		return
	}
	key := snap.CurrentURL + "\x00" + label
	if key == w.hdrBadgeLastKey {
		return
	}
	w.hdrBadgeLastKey = key
	w.showHDRBadge(label)
}

func (w *MainWindow) showHDRBadge(label string) {
	if label == "" {
		return
	}
	w.hdrBadgeTextSig.Set(label)
	w.hdrBadgeVisibleSig.Set(true)
	w.scheduleHDRBadgeFade()
}

func (w *MainWindow) hideHDRBadge() {
	w.cancelHDRBadgeFade()
	if w.hdrBadgeVisibleSig != nil && w.hdrBadgeVisibleSig.Peek() {
		w.hdrBadgeVisibleSig.Set(false)
	}
}

func (w *MainWindow) scheduleHDRBadgeFade() {
	w.cancelHDRBadgeFade()
	w.mu.Lock()
	ctx := w.viewCtx
	w.mu.Unlock()
	if ctx == nil {
		return
	}
	cancel := ctx.After(hdrBadgeDisplayDuration, func() {
		w.hdrBadgeVisibleSig.Set(false)
	})
	w.mu.Lock()
	w.hdrBadgeCancel = cancel
	w.mu.Unlock()
}

func (w *MainWindow) cancelHDRBadgeFade() {
	w.mu.Lock()
	cancel := w.hdrBadgeCancel
	w.hdrBadgeCancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *MainWindow) renderHDRBadge(titleBar ui.Reader[ui.TitleBar], headerDocked ui.Reader[bool], stageSize ui.Reader[ui.Size]) {
	safeArea := ui.Current().SafeArea()
	rightInsetFor := func(stageW float32, safe ui.Insets) float32 {
		base := float32(18)
		if stageW > 0 && stageW < cinemaOSCMediumBreakpoint {
			base = 12
		}
		return base + max(float32(0), safe.Right)
	}

	ui.Show(func() bool {
		return w.showHdrBadgeSig.Get() && w.hdrBadgeVisibleSig.Get() && w.hdrBadgeTextSig.Get() != "" && !w.cropActiveSig.Get()
	}, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Dynamic(func() s.Attr {
				safe := safeArea.Get()
				top := float32(16)
				if !headerDocked.Get() {
					tb := titleBar.Get()
					top = max(tb.Height, float32(36)) + max(float32(0), safe.Top) + 14
				}
				if w.isFullScreenSig.Get() && w.showFSInfoSig.Get() {
					top += 34
				}
				var stageW float32
				if stageSize != nil {
					stageW = stageSize.Get().Width
				}
				return s.Of(
					s.Position(s.Absolute),
					s.Top(top),
					s.Right(rightInsetFor(stageW, safe)),
				)
			})).
			Children(func() {
				pill := ui.Row().
					Role(ui.RoleNone).
					Label("HDR Format Badge").
					PassThrough(true).
					Style(
						s.Height(26),
						s.Padding(0, 10),
						s.Radius(999),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(6),
						s.Overflow(s.Clip),
						s.Background(s.RGBA(14, 14, 18, 0.78)),
						s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.32)}),
						s.Enter(s.Opacity(0), s.Y(-4)),
						s.Exit(s.Opacity(0), s.Y(-4)),
						s.Dynamic(func() s.Attr {
							var stageW float32
							if stageSize != nil {
								stageW = stageSize.Get().Width
							}
							if stageW <= 0 {
								return s.Attr{}
							}
							ri := rightInsetFor(stageW, safeArea.Get())
							return s.MaxWidth(max(float32(80), stageW-2*ri))
						}),
					)
				if !w.disableAnimSig.Peek() {
					pill.Style(ui.Animate(hdrBadgeTransition))
				}
				pill.Children(func() {
					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Width(6),
							s.Height(6),
							s.Radius(3),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if strings.HasPrefix(w.hdrBadgeTextSig.Get(), "DV") {
									return s.Background(s.RGB(255, 196, 86))
								}
								return s.Background(s.RGB(106, 178, 255))
							}),
						)
					ui.Text(w.hdrBadgeTextSig).
						PassThrough(true).
						Style(
							s.Shrink(1),
							s.MinWidth(0),
							s.FontSize(11.5),
							s.FontWeight(s.Semibold),
							s.LetterSpacing(0.4),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
						)
				})
			})
	})
}
