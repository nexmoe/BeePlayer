package review

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
)

// ZoomPresets lists the quick pixel-inspection zoom levels (0 = Fit).
var ZoomPresets = []float64{0, 1.0, 2.0, 4.0}

// FormatZoomLabel returns a compact label for a zoom level (0 -> "Fit", 2.0 -> "200%").
func FormatZoomLabel(zoom float64) string {
	if zoom <= 0 || math.IsNaN(zoom) || math.IsInf(zoom, 0) {
		return i18n.T("review.zoom.fitBadge")
	}
	return fmt.Sprintf("%.0f%%", math.Round(zoom*100))
}

// ClampPan clamps a normalized pan coordinate to [-1, 1].
func ClampPan(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return max(-1.0, min(1.0, v))
}

// RenderZoomPanOverlay provides drag-to-pan interaction when zoomed in (> 1.0x)
// together with quick zoom pills (Fit / 100% / 200% / 400%) and a Reset action.
// When not zoomed in, the full-stage pan area stays hidden so video interactions pass through.
func RenderZoomPanOverlay(state ui.Reader[HUDState], actions HUDActions) {
	ui.Show(func() bool {
		if state == nil {
			return false
		}
		return state.Get().ZoomLevel > 1.0
	}, func() {
		var dragging bool
		var dragStart ui.Point
		var startPanX, startPanY float64
		var panStage ui.Element

		ui.Box().
			Label("Studio Zoom Pan Layer").
			Style(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			).Children(func() {
			panStage = ui.Box().
				Label("Studio Pan Surface").
				Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					s.Cursor(s.CursorGrab),
				).
				OnPointer(func(ev ui.PointerEvent) {
					bounds := panStage.Bounds()
					if bounds.W <= 0 || bounds.H <= 0 {
						return
					}
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						dragging = true
						dragStart = ui.Point{X: ev.X, Y: ev.Y}
						st := ui.Untrack(state.Get)
						startPanX, startPanY = st.PanX, st.PanY
					case ui.PointerMove:
						if !dragging || actions.OnSetPan == nil {
							return
						}
						dx := float64(ev.X-dragStart.X) / float64(bounds.W)
						dy := float64(ev.Y-dragStart.Y) / float64(bounds.H)
						actions.OnSetPan(ClampPan(startPanX+dx), ClampPan(startPanY+dy))
					case ui.PointerRelease, ui.PointerCancel:
						dragging = false
					}
				})

			// Compact floating zoom bar in bottom-left cleanly above 80px transport console
			ui.Row().
				Label("Studio Zoom Controls").
				Style(
					s.Position(s.Absolute),
					s.Left(14),
					s.Bottom(92),
					s.Padding(4, 6),
					s.Radius(8),
					s.BorderWidth(1),
					s.Background(DarkHUD.SurfaceObsidian),
					s.BorderColor(DarkHUD.BorderSubtle),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 22, Color: DarkHUD.Shadow}),
					s.Align(s.Center),
					s.Gap(4),
				).Children(func() {
				revIcon("zoom", 13, DarkHUD.TextMuted)
				for _, preset := range ZoomPresets {
					z := preset
					lbl := FormatZoomLabel(z)
					ui.ButtonBase().
						Label("Zoom " + lbl).
						OnClick(func() {
							if actions.OnSetZoom != nil {
								actions.OnSetZoom(z)
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							cur := state.Get().ZoomLevel
							active := (z == 0 && cur <= 0) || (z > 0 && math.Abs(cur-z) < 0.01)
							return s.Of(
								HUDNeutralPillStyle(active),
								s.Height(22),
								s.Padding(0, 7),
							)
						})).Children(func() {
						ui.Text(lbl).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
					})
				}

				toolbarDivider()

				ui.ButtonBase().
					Label("Reset Zoom").
					Tooltip(revT("review.zoom.reset", "Reset zoom and pan")).
					OnClick(func() {
						if actions.OnResetZoom != nil {
							actions.OnResetZoom()
						} else if actions.OnSetZoom != nil {
							actions.OnSetZoom(0)
						}
					}).
					Style(
						HUDNeutralPillStyle(false),
						s.Height(22),
						s.Padding(0, 7),
					).Children(func() {
					ui.Text(i18n.T("common.reset")).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(DarkHUD.TextSecondary))
				})
			})
		})
	})
}

// RenderLoupeHUD renders the calibrated Dark-Room floating Pixel Loupe readout card showing
// normalized coordinates, 8-bit/10-bit RGB codes, floating-point RGB, estimated HDR
// nits, live swatch preview, and active channel solo pill.
func RenderLoupeHUD(sample ui.Reader[LoupeSample]) {
	ui.Show(func() bool {
		if sample == nil {
			return false
		}
		return sample.Get().Visible
	}, func() {
		ui.Column().
			Label("Studio Pixel Loupe HUD").
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Right(14),
				s.Top(50),
				s.Width(228),
				s.Padding(10, 11),
				s.Radius(9),
				s.BorderWidth(1),
				s.Background(DarkHUD.SurfaceObsidian),
				s.BorderColor(DarkHUD.BorderSubtle),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 26, Color: DarkHUD.Shadow}),
				s.Gap(8),
			).Children(func() {
			// Header row: color swatch + title + channel solo pill
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().
					Label("Loupe Color Swatch").
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(5),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.28)),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sp := sample.Get()
							return s.Background(s.RGB(sp.R8, sp.G8, sp.B8))
						}),
					)

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						revIcon("loupe", 11, DarkHUD.TextMuted)
						ui.Text(strings.ToUpper(revT("review.loupe.title", "Pixel loupe"))).Style(
							s.FontSize(9.5),
							s.FontWeight(s.Bold),
							s.LetterSpacing(0.7),
							s.TextColor(DarkHUD.TextMuted),
						)
					})
					ui.Text(func() string {
						sp := sample.Get()
						return fmt.Sprintf("X %.3f · Y %.3f", sp.NormX, sp.NormY)
					}).Style(MonoMetricStyle(10.5, DarkHUD.TextSecondary))
				})

				ui.Box().
					Label("Loupe Channel Badge").
					Style(
						s.Height(20),
						s.Padding(0, 6),
						s.Radius(4),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Dynamic(func() s.Attr {
							ch := sample.Get().ChannelMode
							if ch == "" || ch == compare.RGB {
								return s.Of(
									s.Background(DarkHUD.WellBg),
									s.BorderColor(DarkHUD.BorderHairline),
								)
							}
							return s.Of(
								s.Background(DarkHUD.ControlActive),
								s.BorderColor(DarkHUD.BorderStrong),
							)
						}),
					).Children(func() {
					ui.Text(func() string {
						ch := sample.Get().ChannelMode
						if ch == "" {
							return string(compare.RGB)
						}
						return string(ch)
					}).Style(MonoMetricStyle(10, DarkHUD.TextPrimary))
				})
			})

			// Recessed metrics readout well
			ui.Column().
				Style(
					s.Width(s.Fill),
					s.Padding(7, 8),
					s.Radius(6),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Gap(4),
				).Children(func() {
				loupeMetricRow("8-bit", func() string {
					sp := sample.Get()
					return fmt.Sprintf("R%3d  G%3d  B%3d", sp.R8, sp.G8, sp.B8)
				}, DarkHUD.TextPrimary)
				loupeMetricRow("10-bit", func() string {
					sp := sample.Get()
					return fmt.Sprintf("R%4d G%4d B%4d", sp.R10, sp.G10, sp.B10)
				}, DarkHUD.TextPrimary)
				loupeMetricRow("Float", func() string {
					sp := sample.Get()
					return fmt.Sprintf("%.3f %.3f %.3f", sp.RF, sp.GF, sp.BF)
				}, DarkHUD.TextSecondary)
			})

			// Estimated HDR Nits readout
			ui.Show(func() bool {
				sp := sample.Get()
				return sp.IsHDR || sp.Nits > 0
			}, func() {
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Padding(4, 7),
						s.Radius(5),
						s.Background(DarkHUD.AccentAmber.Alpha(0.14)),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.AccentAmber.Alpha(0.35)),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
					).Children(func() {
					ui.Text(func() string {
						if sample.Get().IsHDR {
							return i18n.T("review.loupe.hdrLuma")
						}
						return i18n.T("review.loupe.estLuma")
					}).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(DarkHUD.AccentAmber))

					ui.Text(func() string {
						return fmt.Sprintf("%.1f nits", sample.Get().Nits)
					}).Style(MonoMetricStyle(11, DarkHUD.AccentAmber))
				})
			})
		})
	})
}

func loupeMetricRow(label string, valFn func() string, color s.Color) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
		ui.Text(label).Style(s.Width(42), s.FontSize(10), s.TextColor(DarkHUD.TextMuted))
		ui.Text(valFn).Style(MonoMetricStyle(10.5, color))
	})
}
