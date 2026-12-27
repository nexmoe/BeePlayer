package review

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

const (
	meterMinDBFS  = -60.0
	meterMaxDBFS  = 0.0
	meterSegments = 24
)

// MeterNormalizedHeight maps a dBFS value in [-60..0] to a normalized bar height in [0..1].
func MeterNormalizedHeight(dbfs float64) float32 {
	if math.IsNaN(dbfs) || math.IsInf(dbfs, 0) || dbfs <= meterMinDBFS {
		return 0
	}
	if dbfs >= meterMaxDBFS {
		return 1
	}
	return float32((dbfs - meterMinDBFS) / (meterMaxDBFS - meterMinDBFS))
}

// MeterSegmentColor returns the broadcast-standard color for a dBFS level:
//   - >= 0 dBFS:  Red (clip)
//   - >= -6 dBFS: Orange (hot / headroom warning)
//   - >= -12 dBFS: Amber (nominal high)
//   - < -12 dBFS: Green (safe)
func MeterSegmentColor(dbfs float64) s.Color {
	switch {
	case dbfs >= 0:
		return DarkHUD.AccentRed
	case dbfs >= -6:
		return DarkHUD.AccentOrange
	case dbfs >= -12:
		return DarkHUD.AccentAmber
	default:
		return DarkHUD.AccentGreen
	}
}

// FormatLUFS formats an EBU R128 LUFS measurement compactly with tabular numerals.
func FormatLUFS(lufs float64) string {
	if math.IsNaN(lufs) || math.IsInf(lufs, 0) || lufs <= mpv.AudioMeterFloor+1 {
		return "-inf"
	}
	return fmt.Sprintf("%.1f", lufs)
}

// RenderAudioMetersPanel renders a calibrated Dark-Room multi-channel broadcast audio meter strip
// with segmented dBFS bars (-60..0 dBFS, peak hold & clip indicator), recessed EBU R128 LUFS
// readouts, and per-channel Solo (S) / Mute (M) buttons for up to 8+ channels.
func RenderAudioMetersPanel(
	frame ui.Reader[mpv.AudioMeterFrame],
	soloMask ui.Reader[uint32],
	muteMask ui.Reader[uint32],
	actions HUDActions,
) {
	if frame == nil {
		return
	}

	ui.Column().
		Label("Studio Audio Meters").
		Style(
			s.Padding(10, 10),
			s.Radius(9),
			s.BorderWidth(1),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderColor(DarkHUD.BorderSubtle),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 26, Color: DarkHUD.Shadow}),
			s.Gap(8),
			s.NoShrink(true),
		).Children(func() {
		// Header: Icon + Title + Recessed EBU R128 LUFS readout well
		ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
				revIcon("meters", 13, DarkHUD.TextSecondary)
				ui.Text(strings.ToUpper(revT("review.audio.title", "Audio meters"))).Style(
					s.FontSize(9.5),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.8),
					s.TextColor(DarkHUD.TextMuted),
				)
			})
			ui.Row().
				Style(
					s.Width(s.Fill),
					s.Padding(4, 7),
					s.Radius(5),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
				).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Text("M").Style(MonoMetricStyle(9.5, DarkHUD.TextMuted))
					ui.Text(func() string {
						return FormatLUFS(frame.Get().MomentaryLUFS)
					}).Label("Audio Meter Momentary LUFS").Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold))
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Text("I").Style(MonoMetricStyle(9.5, DarkHUD.TextMuted))
					ui.Text(func() string {
						return FormatLUFS(frame.Get().IntegratedLUFS)
					}).Label("Audio Meter Integrated LUFS").Style(MonoMetricStyle(10.5, DarkHUD.TextSecondary))
				})
				ui.Text("LUFS").Style(MonoMetricStyle(8.5, DarkHUD.TextMuted))
			})
		})

		// Segmented GPU meter canvas + dBFS scale
		ui.Row().Style(s.Align(s.Stretch), s.Gap(6)).Children(func() {
			// dBFS scale column
			ui.Column().
				Style(s.Width(24), s.Height(148), s.Justify(s.SpaceBetween), s.Align(s.End)).
				Children(func() {
					for _, tick := range []string{"0", "-6", "-12", "-24", "-48", "-60"} {
						ui.Text(tick).Style(MonoMetricStyle(9, DarkHUD.TextMuted))
					}
				})

			// Segmented meter bars painted with ui.Painter
			meterCanvas := ui.Box().
				Label("Audio Meter Bars Canvas").
				Style(
					s.Height(148),
					s.Dynamic(func() s.Attr {
						chCount := len(frame.Get().Channels)
						if chCount < 2 {
							chCount = 2
						}
						w := float32(chCount)*26 - 4
						return s.Width(w)
					}),
				)

			meterCanvas.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 {
					return
				}
				fr := ui.Untrack(frame.Get)
				channels := fr.Channels
				if len(channels) == 0 {
					channels = []mpv.AudioMeterChannel{
						{Label: "L", PeakDBFS: mpv.AudioMeterFloor, RMSDBFS: mpv.AudioMeterFloor},
						{Label: "R", PeakDBFS: mpv.AudioMeterFloor, RMSDBFS: mpv.AudioMeterFloor},
					}
				}
				var mMask uint32
				if muteMask != nil {
					mMask = ui.Untrack(muteMask.Get)
				}

				const clipLampH = float32(6)
				const clipGap = float32(4)
				barTop := r.Y + clipLampH + clipGap
				barH := max(float32(10), r.H-(clipLampH+clipGap))
				colStride := r.W / float32(len(channels))
				barW := min(float32(14), max(float32(8), colStride-8))

				for idx, ch := range channels {
					bx := r.X + float32(idx)*colStride + (colStride-barW)/2
					muted := (mMask & (uint32(1) << uint(idx))) != 0

					// Clip indicator lamp at top of channel
					clipColor := s.RGBA(255, 255, 255, 0.07)
					if ch.Clip && !muted {
						clipColor = DarkHUD.AccentRed
					}
					p.Fill(ui.Rect{X: bx, Y: r.Y, W: barW, H: clipLampH}, clipColor, 2)

					// Segmented bar (-60..0 dBFS)
					rmsNorm := MeterNormalizedHeight(ch.RMSDBFS)
					peakNorm := MeterNormalizedHeight(ch.PeakDBFS)
					if muted {
						rmsNorm = 0
						peakNorm = 0
					}

					segGap := float32(1.5)
					segH := (barH - segGap*float32(meterSegments-1)) / float32(meterSegments)
					for seg := 0; seg < meterSegments; seg++ {
						frac := float64(seg+1) / float64(meterSegments)
						segDB := meterMinDBFS + frac*(meterMaxDBFS-meterMinDBFS)
						sy := barTop + barH - float32(seg+1)*segH - float32(seg)*segGap

						segRect := ui.Rect{X: bx, Y: sy, W: barW, H: segH}
						if float32(frac) <= rmsNorm || float32(frac) <= peakNorm {
							col := MeterSegmentColor(segDB)
							if float32(frac) > rmsNorm {
								col = col.Alpha(0.55)
							}
							p.Fill(segRect, col, 1)
						} else {
							p.Fill(segRect, s.RGBA(255, 255, 255, 0.055), 1)
						}
					}

					// Crisp peak-hold hairline
					if peakNorm > 0.01 {
						py := barTop + barH*(1-peakNorm)
						p.Line(bx, py, bx+barW, py, 1.5, MeterSegmentColor(ch.PeakDBFS))
					}
				}
			})

			ui.Effect(func() {
				_ = frame.Get()
				if soloMask != nil {
					_ = soloMask.Get()
				}
				if muteMask != nil {
					_ = muteMask.Get()
				}
				meterCanvas.Repaint()
			})
		})

		// Per-channel labels + S (Solo) / M (Mute) button columns
		ui.Dynamic(func() {
			channels := frame.Get().Channels
			if len(channels) == 0 {
				channels = []mpv.AudioMeterChannel{{Label: "L"}, {Label: "R"}}
			}
			ui.Row().Style(s.Padding(0, 0, 0, 30), s.Gap(4)).Children(func() {
				for i, ch := range channels {
					idx := i
					lbl := ch.Label
					if lbl == "" {
						lbl = fmt.Sprintf("Ch%d", idx+1)
					}
					ui.Column().Style(s.Width(22), s.Align(s.Center), s.Gap(3)).Children(func() {
						ui.Text(lbl).Style(MonoMetricStyle(9.5, DarkHUD.TextSecondary))

						// Solo button ("S")
						ui.ButtonBase().
							Label("Audio Solo " + lbl).
							Tooltip(revT("review.audio.solo", "Solo")).
							OnClick(func() {
								if actions.OnToggleChannelSolo != nil {
									actions.OnToggleChannelSolo(idx)
								}
							}).
							Style(s.Dynamic(func() s.Attr {
								solo := soloMask != nil && (soloMask.Get()&(uint32(1)<<uint(idx))) != 0
								return s.Of(
									HUDPillStyle(solo, DarkHUD.AccentAmber),
									s.Width(20), s.Height(18), s.Padding(0), s.Radius(4),
								)
							})).Children(func() {
							ui.Text("S").Style(MonoMetricStyle(9.5, DarkHUD.TextPrimary), s.FontWeight(s.Bold))
						})

						// Mute button ("M")
						ui.ButtonBase().
							Label("Audio Mute " + lbl).
							Tooltip(revT("review.audio.mute", "Mute")).
							OnClick(func() {
								if actions.OnToggleChannelMute != nil {
									actions.OnToggleChannelMute(idx)
								}
							}).
							Style(s.Dynamic(func() s.Attr {
								muted := muteMask != nil && (muteMask.Get()&(uint32(1)<<uint(idx))) != 0
								return s.Of(
									HUDPillStyle(muted, DarkHUD.AccentRed),
									s.Width(20), s.Height(18), s.Padding(0), s.Radius(4),
								)
							})).Children(func() {
							ui.Text("M").Style(MonoMetricStyle(9.5, DarkHUD.TextPrimary), s.FontWeight(s.Bold))
						})
					})
				}
			})
		})
	})
}
