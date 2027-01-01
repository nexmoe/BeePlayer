package mainwin

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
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

// renderHDRBadgeInline renders the transient HDR / Dolby Vision format pill inside
// the unified top-center HUD stack using the shared borderless Liquid Glass surface.
func (w *MainWindow) renderHDRBadgeInline(stageSize ui.Reader[ui.Size]) {
	ui.Show(func() bool {
		return w.showHdrBadgeSig.Get() && w.hdrBadgeVisibleSig.Get() && w.hdrBadgeTextSig.Get() != "" && !w.cropActiveSig.Get()
	}, func() {
		pill := ui.Row().
			Role(ui.RoleNone).
			Label("HDR Format Badge").
			PassThrough(true).
			Style(
				s.Height(26),
				s.Padding(0, 11),
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(6),
				s.Overflow(s.Clip),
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
					return s.MaxWidth(max(float32(80), stageW-32))
				}),
			)
		components.ApplyCinemaGlassSurface(pill, components.CinemaSurfaceOptions{
			Kind:           components.CinemaSurfaceHUD,
			Radius:         999,
			UseLiquidGlass: w.useVideoGlass,
			IOS:            w.isIOSPlatform,
			DimFactor:      w.hdrSurfaceDimFactor,
		})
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
}
