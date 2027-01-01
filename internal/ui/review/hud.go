package review

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	corereview "github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// ColorPresetOption describes an explicit color output preset shown in the Color popover.
type ColorPresetOption struct {
	Preset      color.Preset
	Label       string
	I18nKey     string
	Short       string
	SubtitleKey string
}

// AllColorPresets lists BeePlayer's explicit, transparent Studio color output presets.
var AllColorPresets = []ColorPresetOption{
	{
		Preset:      color.PresetRec709Gamma24,
		Label:       "Rec.709 (Gamma 2.4)",
		I18nKey:     "review.color.rec709Gamma24",
		Short:       "Rec.709 2.4",
		SubtitleKey: "review.color.broadcastHint",
	},
	{
		Preset:      color.PresetRec709Gamma22,
		Label:       "Rec.709 / sRGB (Gamma 2.2)",
		I18nKey:     "review.color.rec709Gamma22",
		Short:       "Rec.709 2.2",
		SubtitleKey: "review.color.webHint",
	},
	{
		Preset:      color.PresetAppleQuickTime196,
		Label:       "QuickTime 1.96 Simulation",
		I18nKey:     "review.color.appleQuickTime196",
		Short:       "QT 1.96",
		SubtitleKey: "review.color.appleHint",
	},
	{
		Preset:      color.PresetDisplayP3,
		Label:       "Display P3",
		I18nKey:     "review.color.displayP3",
		Short:       "Display P3",
		SubtitleKey: "review.color.p3Hint",
	},
	{
		Preset:      color.PresetNativeHDR,
		Label:       "Native HDR (PQ / HLG)",
		I18nKey:     "review.color.nativeHDR",
		Short:       "Native HDR",
		SubtitleKey: "review.color.hdrHint",
	},
}

// ColorPresetShortLabel returns the compact badge label for a color.Preset.
func ColorPresetShortLabel(p color.Preset) string {
	for _, opt := range AllColorPresets {
		if opt.Preset == p {
			return opt.Short
		}
	}
	return "Rec.709 2.4"
}

// AllChannels lists the selectable channel solo inspection modes.
var AllChannels = []compare.Channel{
	compare.RGB,
	compare.R,
	compare.G,
	compare.B,
	compare.Luma,
	compare.Alpha,
}

// ComputeScrubberFraction maps a pointer X coordinate inside a timeline scrubber
// track of width trackWidth into a clamped normalized [0, 1] seek fraction.
func ComputeScrubberFraction(pointerX, trackWidth float32) float64 {
	if trackWidth <= 0 || math.IsNaN(float64(pointerX)) || math.IsNaN(float64(trackWidth)) ||
		math.IsInf(float64(pointerX), 0) || math.IsInf(float64(trackWidth), 0) {
		return 0
	}
	frac := float64(pointerX) / float64(trackWidth)
	if frac < 0 {
		return 0
	}
	if frac > 1 {
		return 1
	}
	return frac
}

// FormatShuttleBadge formats the live J/K/L shuttle speed indicator.
func FormatShuttleBadge(speed float64, playing bool) string {
	if !playing || math.Abs(speed) < 0.01 {
		return "PAUSED"
	}
	sign := "+"
	if speed < 0 {
		sign = "-"
	}
	mag := math.Abs(speed)
	if math.Abs(mag-math.Round(mag)) < 0.05 {
		return fmt.Sprintf("%s%.0fx", sign, math.Round(mag))
	}
	return fmt.Sprintf("%s%.2gx", sign, mag)
}

func hudClipDisplayTitle(st HUDState) string {
	if t := strings.TrimSpace(st.ClipTitle); t != "" {
		return t
	}
	return strings.TrimSpace(st.ClipName)
}

func hudTechSpecLine(st HUDState) string {
	var parts []string
	codec := strings.TrimSpace(st.ClipCodec)
	if codec == "" {
		codec = strings.TrimSpace(st.CodecLabel)
	}
	if codec != "" {
		parts = append(parts, codec)
	}
	w, h := st.ClipWidth, st.ClipHeight
	if w <= 0 || h <= 0 {
		w, h = st.VideoWidth, st.VideoHeight
	}
	if w > 0 && h > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", w, h))
	}
	if st.FPSLabel != "" {
		parts = append(parts, st.FPSLabel+"p")
	} else if err := st.Rate.Validate(); err == nil {
		fps := float64(st.Rate.Num) / float64(st.Rate.Den)
		if st.Rate.Den == 1 {
			parts = append(parts, fmt.Sprintf("%dp", st.Rate.Num))
		} else {
			parts = append(parts, fmt.Sprintf("%.2fp", fps))
		}
	}
	if st.SourceColor.BitDepth > 0 && st.SourceColor.ChromaSubsampling != "" {
		parts = append(parts, fmt.Sprintf("%d-bit %s", st.SourceColor.BitDepth, st.SourceColor.ChromaSubsampling))
	} else if st.SourceColor.BitDepth > 0 {
		parts = append(parts, fmt.Sprintf("%d-bit", st.SourceColor.BitDepth))
	}
	if len(parts) == 0 {
		return st.TechSpecSummary()
	}
	return strings.Join(parts, " · ")
}

func hudSourceSpaceLabel(st HUDState) string {
	if st.SourceColor.DetectedLog != "" {
		return string(st.SourceColor.DetectedLog)
	}
	if t := strings.TrimSpace(st.SourceColor.Transfer); t != "" {
		return t
	}
	if p := strings.TrimSpace(st.SourceColor.Primaries); p != "" {
		return p
	}
	return "Rec.709"
}

func shortTCModeTag(m TimecodeDisplayMode) string {
	switch m {
	case TCDisplayElapsed:
		return "ELP"
	case TCDisplayFrames:
		return "FRM"
	default:
		return "TC"
	}
}

// StudioHUDController holds reactive popover visibility and inline input state
// for the Studio top instrument bar and bottom transport console.
type StudioHUDController struct {
	ColorPopoverOpen  *ui.Signal[bool]
	GuidesPopoverOpen *ui.Signal[bool]
	TCJumpPopoverOpen *ui.Signal[bool]
	LUTPopoverOpen    *ui.Signal[bool]
	ZoomPopoverOpen   *ui.Signal[bool]

	TCJumpInput *ui.Signal[string]
	LUTQuery    *ui.Signal[string]
	LUTSlot     *ui.Signal[string] // "technical" | "creative"
}

// NewStudioHUDController creates a controller with all popovers closed.
func NewStudioHUDController() *StudioHUDController {
	return &StudioHUDController{
		ColorPopoverOpen:  ui.NewSignal(false),
		GuidesPopoverOpen: ui.NewSignal(false),
		TCJumpPopoverOpen: ui.NewSignal(false),
		LUTPopoverOpen:    ui.NewSignal(false),
		ZoomPopoverOpen:   ui.NewSignal(false),
		TCJumpInput:       ui.NewSignal(""),
		LUTQuery:          ui.NewSignal(""),
		LUTSlot:           ui.NewSignal("technical"),
	}
}

// ClosePopovers closes every open HUD popover.
func (c *StudioHUDController) ClosePopovers() {
	if c == nil {
		return
	}
	c.ColorPopoverOpen.Set(false)
	c.GuidesPopoverOpen.Set(false)
	c.TCJumpPopoverOpen.Set(false)
	c.LUTPopoverOpen.Set(false)
	c.ZoomPopoverOpen.Set(false)
}

func (c *StudioHUDController) toggleExclusive(target *ui.Signal[bool]) {
	wasOpen := target.Peek()
	c.ClosePopovers()
	if !wasOpen {
		target.Set(true)
	}
}

// OpenTimecodeJump opens the inline SMPTE Timecode Jump popover (shortcut G).
func (c *StudioHUDController) OpenTimecodeJump() {
	if c == nil {
		return
	}
	c.ClosePopovers()
	c.TCJumpPopoverOpen.Set(true)
}

// RenderStudioHUD renders both the sleek 40px Studio Top Instrument Bar and the
// 80px Studio Bottom Pro Transport Console anchored to the video stage.
func RenderStudioHUD(ctrl *StudioHUDController, state ui.Reader[HUDState], actions HUDActions) {
	if ctrl == nil {
		ctrl = NewStudioHUDController()
	}
	ui.Box().
		Label("Studio Pro HUD").
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		).Children(func() {
		RenderStudioTopBar(ctrl, state, actions)
		RenderStudioBottomBar(ctrl, state, actions)
	})
}

// RenderStudioTopBar renders the calibrated 40px matte dark-room Studio Instrument Bar:
//   - Left: Compact STUDIO badge + clip filename + recessed mono technical spec chip.
//   - Center: Interactive Color Signal Chain pill ([Source] → [LUT + Bypass] → [Output]).
//   - Right: Two grouped vector icon tool clusters (Monitoring | Review).
func RenderStudioTopBar(ctrl *StudioHUDController, state ui.Reader[HUDState], actions HUDActions) {
	if ctrl == nil {
		ctrl = NewStudioHUDController()
	}
	ui.Row().
		Label("Studio Top Bar").
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Left(0),
			s.Right(0),
			s.Height(40),
			s.Padding(0, 12),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(10),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(DarkHUD.BorderHairline),
		).Children(func() {
		// Left zone: Compact STUDIO badge + clip filename + recessed mono spec chip
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
			ui.ButtonBase().
				Label("Studio Mode Badge").
				Tooltip(revT("review.mode.returnCinema", "Return to Cinema")).
				OnClick(func() {
					if actions.OnSwitchMode != nil {
						actions.OnSwitchMode(corereview.ModeCinema)
					}
				}).
				Style(
					s.Height(24),
					s.Padding(0, 8),
					s.Radius(5),
					s.BorderWidth(1),
					s.Background(DarkHUD.SurfaceElevated),
					s.BorderColor(DarkHUD.BorderSubtle),
					s.Hover(s.Background(DarkHUD.SurfaceCardHov), s.BorderColor(DarkHUD.BorderStrong)),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(5),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
				).Children(func() {
				ui.Box().Style(s.Width(5.5), s.Height(5.5), s.Radius(3), s.Background(DarkHUD.AccentAmber))
				ui.Text("STUDIO").Style(
					MonoMetricStyle(10, DarkHUD.TextPrimary),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.8),
				)
			})

			ui.Show(func() bool {
				return state != nil && hudClipDisplayTitle(state.Get()) != ""
			}, func() {
				ui.Text(func() string {
					if state == nil {
						return ""
					}
					return hudClipDisplayTitle(state.Get())
				}).Label("Studio Clip Title").Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.TextColor(DarkHUD.TextPrimary),
					s.SingleLine(true),
					s.MaxWidth(190),
					s.Ellipsis("…"),
				)
			})

			ui.Show(func() bool {
				return state != nil && hudTechSpecLine(state.Get()) != ""
			}, func() {
				ui.Box().
					Label("Studio Tech Spec Pill").
					Style(
						s.Height(22),
						s.Padding(0, 7),
						s.Radius(5),
						s.Background(DarkHUD.WellBg),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.BorderHairline),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Shrink(1),
						s.MinWidth(0),
					).Children(func() {
					ui.Text(func() string {
						if state == nil {
							return ""
						}
						return hudTechSpecLine(state.Get())
					}).Style(
						MonoMetricStyle(10.5, DarkHUD.TextSecondary),
						s.Ellipsis("…"),
					)
				})
			})
		})

		// Center zone: Interactive Color Signal Chain Pill
		// [Source: S-Log3] -> [LUT Cube · Name / BYPASS] [Bypass Icon] -> [Out: Rec.709 2.4]
		ui.Row().
			Label("Studio Color Signal Chain").
			Style(
				s.Height(26),
				s.Padding(0, 4),
				s.Radius(7),
				s.Background(DarkHUD.WellBg),
				s.BorderWidth(1),
				s.BorderColor(DarkHUD.BorderSubtle),
				s.Align(s.Center),
				s.Gap(3),
				s.NoShrink(true),
			).Children(func() {
			// Segment 1: Source space readout
			ui.Row().
				Label("Color Chain Source").
				Style(
					s.Height(20),
					s.Padding(0, 6),
					s.Radius(4),
					s.Align(s.Center),
					s.Gap(4),
				).Children(func() {
				ui.Text(func() string {
					if state == nil {
						return "Rec.709"
					}
					return hudSourceSpaceLabel(state.Get())
				}).Style(MonoMetricStyle(10.5, DarkHUD.TextSecondary))
			})

			ui.Text("→").Style(s.FontSize(10), s.TextColor(DarkHUD.TextMuted))

			// Segment 2: LUT Pill + inline Bypass icon
			lutBtn := ui.ButtonBase().
				Label("Studio LUT Pill").
				Tooltip(revT("review.lut.title", "LUT library")).
				OnClick(func() { ctrl.toggleExclusive(ctrl.LUTPopoverOpen) }).
				Style(
					s.Height(20),
					s.Padding(0, 7),
					s.Radius(4),
					s.Align(s.Center),
					s.Gap(5),
					s.MaxWidth(176),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
					s.Dynamic(func() s.Attr {
						bypass := state != nil && state.Get().LUTBypass
						open := ctrl.LUTPopoverOpen.Get()
						if bypass {
							return s.Of(
								s.Background(DarkHUD.AccentAmber.Alpha(0.18)),
								s.TextColor(DarkHUD.AccentAmber),
								s.Hover(s.Background(DarkHUD.AccentAmber.Alpha(0.26))),
							)
						}
						if open {
							return s.Of(
								s.Background(DarkHUD.ControlActive),
								s.TextColor(s.Hex("#FFFFFF")),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(DarkHUD.TextPrimary),
							s.Hover(s.Background(DarkHUD.ControlHover)),
						)
					}),
				).Children(func() {
				revIconDyn(func() string { return "lut-cube" }, 13, func() s.Color {
					if state != nil && state.Get().LUTBypass {
						return DarkHUD.AccentAmber
					}
					if state != nil && (state.Get().TechLUTName != "" || state.Get().CreativeLUTName != "") {
						return DarkHUD.TextPrimary
					}
					return DarkHUD.TextMuted
				})
				ui.Text(func() string {
					if state == nil {
						return revT("review.lut.none", "No LUT")
					}
					st := state.Get()
					if st.LUTBypass {
						return i18n.T("review.lut.bypassBadge")
					}
					lbl := st.ActiveLUTLabel()
					if lbl == "No LUT" {
						return revT("review.lut.none", "No LUT")
					}
					return lbl
				}).Style(
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr {
						if state != nil && state.Get().LUTBypass {
							return MonoMetricStyle(10.5, DarkHUD.AccentAmber)
						}
						if state != nil && (state.Get().TechLUTName != "" || state.Get().CreativeLUTName != "") {
							return s.TextColor(DarkHUD.TextPrimary)
						}
						return s.TextColor(DarkHUD.TextSecondary)
					}),
				)
			})
			renderLUTPopover(lutBtn, ctrl, state, actions)

			// Tiny inline LUT Bypass icon button (Shift+L)
			ui.ButtonBase().
				Label("Toggle LUT Bypass").
				Tooltip(revT("review.lut.bypass", "Bypass LUTs")+" ("+studio.FormatShortcut(false, true, "L")+")").
				OnClick(func() {
					if actions.OnToggleLUTBypass != nil {
						actions.OnToggleLUTBypass()
					}
				}).
				Style(
					s.Width(20),
					s.Height(20),
					s.Radius(4),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
					s.Dynamic(func() s.Attr {
						if state != nil && state.Get().LUTBypass {
							return s.Of(
								s.Background(DarkHUD.AccentAmber.Alpha(0.22)),
								s.TextColor(DarkHUD.AccentAmber),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(DarkHUD.TextMuted),
							s.Hover(s.Background(DarkHUD.ControlHover), s.TextColor(DarkHUD.TextPrimary)),
						)
					}),
				).Children(func() {
				revIconInherit("lut-bypass", 12)
			})

			ui.Text("→").Style(s.FontSize(10), s.TextColor(DarkHUD.TextMuted))

			// Segment 3: Output Preset & Signal Range trigger
			colorBtn := ui.ButtonBase().
				Label("Studio Color Preset Button").
				Tooltip(revT("review.color.output", "Display output")).
				OnClick(func() { ctrl.toggleExclusive(ctrl.ColorPopoverOpen) }).
				Style(
					s.Height(20),
					s.Padding(0, 7),
					s.Radius(4),
					s.Align(s.Center),
					s.Gap(4),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
					s.Dynamic(func() s.Attr {
						if ctrl.ColorPopoverOpen.Get() {
							return s.Of(s.Background(DarkHUD.ControlActive), s.TextColor(s.Hex("#FFFFFF")))
						}
						return s.Of(s.Background(s.Transparent), s.TextColor(DarkHUD.TextPrimary), s.Hover(s.Background(DarkHUD.ControlHover)))
					}),
				).Children(func() {
				ui.Text(func() string {
					if state == nil {
						return "Rec.709 2.4"
					}
					st := state.Get()
					lbl := ColorPresetShortLabel(st.ColorPreset)
					if st.RangeOverride != "" && st.RangeOverride != color.RangeAuto {
						lbl += " · " + strings.ToUpper(string(st.RangeOverride))
					}
					return lbl
				}).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
				revIcon("chevron-down", 11, DarkHUD.TextMuted)
			})
			renderColorPresetPopover(colorBtn, ctrl.ColorPopoverOpen, state, actions)
		})

		// Right zone: Two grouped neutral icon tool clusters (Monitoring | Review)
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
			// Cluster 1: Monitoring (Guides, Scopes, Audio Meters, Loupe)
			guidesBtn := ui.ButtonBase().
				Label("Toggle Guides").
				Tooltip(revT("review.guides.title", "Framing guides")).
				OnClick(func() { ctrl.toggleExclusive(ctrl.GuidesPopoverOpen) }).
				Style(s.Dynamic(func() s.Attr {
					active := ctrl.GuidesPopoverOpen.Get() || (state != nil && state.Get().Guides.Active())
					hasTag := state != nil && state.Get().Guides.Aspect != "" && state.Get().Guides.Aspect != GuideAspectNone
					if hasTag {
						return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Padding(0, 7))
					}
					return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Width(28), s.Padding(0))
				})).Children(func() {
				revIconInherit("guides", 15)
				ui.Show(func() bool {
					return state != nil && state.Get().Guides.Aspect != "" && state.Get().Guides.Aspect != GuideAspectNone
				}, func() {
					ui.Text(func() string {
						if state == nil {
							return ""
						}
						return string(state.Get().Guides.Aspect)
					}).Style(MonoMetricStyle(10, DarkHUD.TextPrimary))
				})
			})
			renderGuidesPopover(guidesBtn, ctrl.GuidesPopoverOpen, state, actions)

			hudIconToggleButton("Toggle Scopes", "scopes", revT("review.scopes.title", "Video scopes"), func() bool {
				return state != nil && state.Get().ScopesActive
			}, func() {
				if actions.OnToggleScopes != nil {
					actions.OnToggleScopes()
				}
			})

			hudIconToggleButton("Toggle Audio Meters", "meters", revT("review.audio.title", "Audio meters"), func() bool {
				return state != nil && state.Get().AudioMeterEnabled
			}, func() {
				if actions.OnToggleAudioMeter != nil {
					actions.OnToggleAudioMeter()
				}
			})

			hudIconToggleButton("Toggle Loupe", "loupe", revT("review.loupe.title", "Pixel loupe"), func() bool {
				return state != nil && state.Get().LoupeActive
			}, func() {
				if actions.OnToggleLoupe != nil {
					actions.OnToggleLoupe()
				}
			})

			toolbarDivider()

			// Cluster 2: Review (Markers/Notes, Draw, A/B Compare)
			// Keeping Markers away from the far-right edge prevents the sidebar's
			// top-right hover dropdown from landing directly under the pointer when
			// toggling the Markers pane open.
			ui.ButtonBase().
				Label("Toggle Markers Pane").
				Tooltip(revT("review.markers.title", "Markers and notes")).
				OnClick(func() {
					if actions.OnToggleMarkersPane != nil {
						actions.OnToggleMarkersPane()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					active := state != nil && state.Get().MarkersPaneOpen
					hasCount := state != nil && state.Get().MarkerCount > 0
					if hasCount {
						return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Padding(0, 7))
					}
					return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Width(28), s.Padding(0))
				})).Children(func() {
				revIconInherit("notes", 15)
				ui.Show(func() bool {
					return state != nil && state.Get().MarkerCount > 0
				}, func() {
					ui.Text(func() string {
						if state == nil {
							return ""
						}
						return fmt.Sprintf("%d", state.Get().MarkerCount)
					}).Style(MonoMetricStyle(10, DarkHUD.TextPrimary))
				})
			})

			// Draw button uses subtle amber accent when actively drawing
			ui.ButtonBase().
				Label("Toggle Draw").
				Tooltip(revT("review.draw.title", "Draw on frame") + " (D)").
				OnClick(func() {
					if actions.OnToggleDraw != nil {
						actions.OnToggleDraw()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					active := state != nil && state.Get().DrawActive
					if active {
						return s.Of(HUDPillStyle(true, DarkHUD.AccentAmber), s.Height(26), s.Width(28), s.Padding(0), s.TextColor(DarkHUD.AccentAmber))
					}
					return s.Of(HUDNeutralPillStyle(false), s.Height(26), s.Width(28), s.Padding(0))
				})).Children(func() {
				revIconInherit("draw", 15)
			})

			hudIconToggleButton("Toggle Compare", "compare", revT("review.compare.title", "A/B comparison")+" (Tab)", func() bool {
				return state != nil && state.Get().CompareActive
			}, func() {
				if actions.OnToggleCompare != nil {
					actions.OnToggleCompare()
				}
			})
		})
	})
}

func hudIconToggleButton(ariaLabel, iconName, tooltip string, activeFn func() bool, onClick func()) ui.Element {
	return ui.ButtonBase().
		Label(ariaLabel).
		Tooltip(tooltip).
		OnClick(onClick).
		Style(s.Dynamic(func() s.Attr {
			active := activeFn != nil && activeFn()
			return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Width(28), s.Padding(0))
		})).Children(func() {
		revIconInherit(iconName, 15)
	})
}

// RenderStudioBottomBar renders the 80px Pro Transport Console:
//   - Top 26px: Full-width precision timeline scrubber (click/drag seek, Precision Blue
//     In/Out range bracket, colored Marker pins, sharp Playhead needle).
//   - Bottom 54px: 3-zone deck — Recessed LCD SMPTE Timecode + Jump (left), NLE vector
//     transport & marking deck (center), compact Zoom readout pill (right).
func RenderStudioBottomBar(ctrl *StudioHUDController, state ui.Reader[HUDState], actions HUDActions) {
	if ctrl == nil {
		ctrl = NewStudioHUDController()
	}

	ui.Column().
		Label("Studio Bottom Bar").
		Style(
			s.Position(s.Absolute),
			s.Bottom(0),
			s.Left(0),
			s.Right(0),
			s.Height(80),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(DarkHUD.BorderHairline),
		).Children(func() {
		// 26px Precision Timeline Scrubber
		renderPrecisionScrubber(state, actions)

		// 54px 3-Zone Console Deck
		ui.Row().
			Label("Studio Console Deck").
			Style(
				s.Width(s.Fill),
				s.Height(54),
				s.Padding(0, 14),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(12),
			).Children(func() {
			// Left zone: Recessed LCD SMPTE Timecode Readout + Jump icon button
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.ButtonBase().
					Label("Studio Timecode Pill").
					Tooltip(revT("review.timecode.title", "Timecode")+" — "+i18n.T("review.timecode.cycle")).
					OnClick(func() {
						if actions.OnCycleTimecodeDisplay != nil {
							actions.OnCycleTimecodeDisplay()
						}
					}).
					Style(
						s.Height(32),
						s.Padding(0, 10),
						s.Radius(6),
						s.Background(DarkHUD.WellBg),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.BorderSubtle),
						s.Hover(s.BorderColor(DarkHUD.BorderStrong)),
						s.Align(s.Center),
						s.Gap(8),
						s.Cursor(s.CursorPointer),
						ui.Animate(ControlTransition),
					).Children(func() {
					ui.Text(func() string {
						if state == nil {
							return "TC"
						}
						return shortTCModeTag(state.Get().DisplayMode)
					}).Style(
						MonoMetricStyle(9, DarkHUD.TextMuted),
						s.FontWeight(s.Bold),
						s.LetterSpacing(0.6),
					)
					ui.Text(func() string {
						if state == nil {
							return "00:00:00:00"
						}
						return state.Get().FormattedTimecodeReadout()
					}).Label("Studio Timecode Value").Style(
						MonoMetricStyle(15, DarkHUD.TextPrimary),
						s.FontWeight(s.Semibold),
					)
				})

				jumpBtn := ui.ButtonBase().
					Label("Studio Timecode Jump Button").
					Tooltip(revT("review.timecode.jump", "Go to timecode") + " (G)").
					OnClick(func() { ctrl.toggleExclusive(ctrl.TCJumpPopoverOpen) }).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(HUDNeutralPillStyle(ctrl.TCJumpPopoverOpen.Get()), s.Height(30), s.Width(30), s.Padding(0))
					})).Children(func() {
					revIconInherit("timecode-jump", 15)
				})
				renderTimecodeJumpPopover(jumpBtn, ctrl, state, actions)
			})

			// Center zone: Authentic NLE Transport Deck
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				// Recessed segmented J / K / L shuttle cluster + speed badge
				ui.Row().
					Label("Studio Transport Cluster").
					Style(
						s.Height(32),
						s.Padding(2),
						s.Radius(7),
						s.Background(DarkHUD.WellBg),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.BorderHairline),
						s.Align(s.Center),
						s.Gap(2),
					).Children(func() {
					ui.ButtonBase().
						Label("Shuttle Reverse J").
						Tooltip(revT("review.hud.shuttleReverse", "Shuttle backward") + " (J)").
						OnClick(func() {
							if actions.OnShuttleReverse != nil {
								actions.OnShuttleReverse()
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							active := state != nil && state.Get().Playing && state.Get().ShuttleSpeed < 0
							return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Width(28), s.Padding(0), s.Radius(5))
						})).Children(func() { revIconInherit("rewind", 14) })

					ui.ButtonBase().
						Label("Shuttle Stop K").
						Tooltip(revT("review.hud.shuttleStop", "Stop on frame") + " (K)").
						OnClick(func() {
							if actions.OnShuttleStop != nil {
								actions.OnShuttleStop()
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							paused := state != nil && !state.Get().Playing
							return s.Of(HUDNeutralPillStyle(!paused), s.Height(26), s.Width(30), s.Padding(0), s.Radius(5))
						})).Children(func() {
						revIconDyn(func() string {
							if state != nil && state.Get().Playing {
								return "pause"
							}
							return "play"
						}, 14, nil)
					})

					ui.ButtonBase().
						Label("Shuttle Forward L").
						Tooltip(revT("review.hud.shuttleForward", "Shuttle forward") + " (L)").
						OnClick(func() {
							if actions.OnShuttleForward != nil {
								actions.OnShuttleForward()
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							active := state != nil && state.Get().Playing && state.Get().ShuttleSpeed > 0
							return s.Of(HUDNeutralPillStyle(active), s.Height(26), s.Width(28), s.Padding(0), s.Radius(5))
						})).Children(func() { revIconInherit("fast-forward", 14) })

					// Subtle live shuttle speed readout
					ui.Box().
						Label("Shuttle Speed Badge").
						Style(
							s.Height(26),
							s.MinWidth(42),
							s.Padding(0, 6),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
						ui.Text(func() string {
							if state == nil {
								return strings.ToUpper(i18n.T("review.hud.pause"))
							}
							st := state.Get()
							if !st.Playing || math.Abs(st.ShuttleSpeed) < 0.01 {
								return strings.ToUpper(i18n.T("review.hud.pause"))
							}
							return FormatShuttleBadge(st.ShuttleSpeed, st.Playing)
						}).Style(s.Dynamic(func() s.Attr {
							col := DarkHUD.TextMuted
							if state != nil {
								st := state.Get()
								if st.Playing && math.Abs(st.ShuttleSpeed-1.0) > 0.05 {
									col = DarkHUD.AccentAmber
								} else if st.Playing {
									col = DarkHUD.TextSecondary
								}
							}
							return MonoMetricStyle(10, col)
						}))
					})
				})

				toolbarDivider()

				// Frame step buttons (Prev , / Next .)
				ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
					ui.ButtonBase().
						Label("Step Previous Frame").
						Tooltip(revT("review.hud.stepBack", "Previous frame")+" (,)").
						OnClick(func() {
							if actions.OnStepFrame != nil {
								actions.OnStepFrame(-1)
							}
						}).
						Style(HUDNeutralPillStyle(false), s.Height(28), s.Width(28), s.Padding(0)).
						Children(func() { revIconInherit("step-back", 14) })

					ui.ButtonBase().
						Label("Step Next Frame").
						Tooltip(revT("review.hud.stepForward", "Next frame")+" (.)").
						OnClick(func() {
							if actions.OnStepFrame != nil {
								actions.OnStepFrame(1)
							}
						}).
						Style(HUDNeutralPillStyle(false), s.Height(28), s.Width(28), s.Padding(0)).
						Children(func() { revIconInherit("step-forward", 14) })
				})

				toolbarDivider()

				// Marking cluster: Mark In, Mark Out, Save Subclip, Quick Marker
				ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
					ui.ButtonBase().
						Label("Mark In").
						Tooltip(revT("review.hud.markIn", "Mark In") + " (I)").
						OnClick(func() {
							if actions.OnMarkIn != nil {
								actions.OnMarkIn()
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							active := state != nil && state.Get().HasIn
							if active {
								return s.Of(HUDPillStyle(true, DarkHUD.AccentBrand), s.Height(28), s.Width(28), s.Padding(0), s.TextColor(DarkHUD.AccentBrand))
							}
							return s.Of(HUDNeutralPillStyle(false), s.Height(28), s.Width(28), s.Padding(0))
						})).Children(func() { revIconInherit("mark-in", 15) })

					ui.ButtonBase().
						Label("Mark Out").
						Tooltip(revT("review.hud.markOut", "Mark Out") + " (O)").
						OnClick(func() {
							if actions.OnMarkOut != nil {
								actions.OnMarkOut()
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							active := state != nil && state.Get().HasOut
							if active {
								return s.Of(HUDPillStyle(true, DarkHUD.AccentBrand), s.Height(28), s.Width(28), s.Padding(0), s.TextColor(DarkHUD.AccentBrand))
							}
							return s.Of(HUDNeutralPillStyle(false), s.Height(28), s.Width(28), s.Padding(0))
						})).Children(func() { revIconInherit("mark-out", 15) })

					ui.ButtonBase().
						Label("Save Subclip").
						Tooltip(revT("review.hud.saveSubclip", "Save subclip") + " (" + studio.FormatShortcut(false, true, "A") + ")").
						OnClick(func() {
							if actions.OnSaveSubclip != nil {
								actions.OnSaveSubclip()
							}
						}).
						Style(s.Dynamic(func() s.Attr {
							ready := state != nil && state.Get().HasIn && state.Get().HasOut
							if ready {
								return s.Of(HUDPillStyle(true, DarkHUD.AccentGreen), s.Height(28), s.Padding(0, 9), s.TextColor(DarkHUD.AccentGreen))
							}
							return s.Of(HUDPillStyle(false, s.Color{}), s.Height(28), s.Padding(0, 9))
						})).Children(func() {
						revIconInherit("subclip", 14)
						ui.Text(revT("review.subclips.title", "Subclip")).Style(s.FontSize(11), s.FontWeight(s.Medium))
					})

					ui.ButtonBase().
						Label("Quick Marker").
						Tooltip(revT("review.hud.quickMarker", "Add marker")+" (M)").
						OnClick(func() {
							if actions.OnQuickMarker != nil {
								actions.OnQuickMarker()
							}
						}).
						Style(HUDNeutralPillStyle(false), s.Height(28), s.Width(28), s.Padding(0), s.TextColor(DarkHUD.AccentAmber)).
						Children(func() { revIconInherit("marker", 14) })
				})
			})

			// Right zone: Compact Zoom Pill
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				zoomBtn := ui.ButtonBase().
					Label("Studio Zoom Pill").
					Tooltip(revT("review.zoom.title", "Zoom and pan")).
					OnClick(func() { ctrl.toggleExclusive(ctrl.ZoomPopoverOpen) }).
					Style(s.Dynamic(func() s.Attr {
						active := ctrl.ZoomPopoverOpen.Get() || (state != nil && state.Get().ZoomLevel > 0)
						return s.Of(HUDNeutralPillStyle(active), s.Height(28), s.Padding(0, 9))
					})).Children(func() {
					revIconInherit("zoom", 14)
					ui.Text(func() string {
						if state == nil {
							return i18n.T("review.zoom.fitBadge")
						}
						return FormatZoomLabel(state.Get().ZoomLevel)
					}).Style(MonoMetricStyle(11, DarkHUD.TextPrimary))
				})
				renderZoomPopover(zoomBtn, ctrl.ZoomPopoverOpen, state, actions)
			})
		})
	})
}

func renderPrecisionScrubber(state ui.Reader[HUDState], actions HUDActions) {
	hovered := ui.NewSignal(false)
	var dragging bool
	var trackEl ui.Element

	seekFromPointer := func(x float32) {
		if actions.OnSeekSeconds == nil || state == nil {
			return
		}
		bounds := trackEl.Bounds()
		if bounds.W <= 0 {
			return
		}
		const padX = float32(14)
		innerW := bounds.W - padX*2
		if innerW <= 0 {
			return
		}
		frac := ComputeScrubberFraction(x-padX, innerW)
		dur := ui.Untrack(state.Get).DurationSec
		if dur > 0 {
			actions.OnSeekSeconds(frac * dur)
		}
	}

	trackEl = ui.Box().
		Label("Studio Timeline Scrubber").
		Style(
			s.Width(s.Fill),
			s.Height(26),
			s.Cursor(s.CursorPointer),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(DarkHUD.BorderHairline),
		).
		OnHover(func(in bool) {
			if !dragging {
				hovered.Set(in)
			}
		}).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				dragging = true
				hovered.Set(true)
				seekFromPointer(ev.X)
				trackEl.Repaint()
			case ui.PointerMove:
				if !dragging {
					return
				}
				seekFromPointer(ev.X)
				trackEl.Repaint()
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
				trackEl.Repaint()
			}
		})

	trackEl.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		const padX = float32(14)
		tx := r.X + padX
		tw := max(float32(1), r.W-padX*2)

		active := ui.Untrack(hovered.Get) || dragging
		grooveH := float32(4)
		if active {
			grooveH = 6
		}
		grooveY := r.Y + (r.H-grooveH)/2 + 2

		// 1. Dark recessed track groove
		grooveRect := ui.Rect{X: tx, Y: grooveY, W: tw, H: grooveH}
		p.Fill(grooveRect, DarkHUD.WellBg, grooveH/2)
		p.Border(grooveRect, s.RGBA(255, 255, 255, 0.08), 1, grooveH/2)

		if state == nil {
			return
		}
		st := ui.Untrack(state.Get)
		dur := st.DurationSec
		if dur <= 0 {
			return
		}

		clamp01 := func(v float64) float32 {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return 0
			}
			if v > 1 {
				return 1
			}
			return float32(v)
		}

		// 2. Neutral playback progress fill
		prog := clamp01(st.ElapsedSec / dur)
		if prog > 0 {
			p.Fill(ui.Rect{X: tx, Y: grooveY, W: tw * prog, H: grooveH}, s.RGBA(255, 255, 255, 0.34), grooveH/2)
		}

		// 3. Precision Blue In/Out subclip range bar + '[' / ']' ticks
		rate := st.EffectiveRate()
		fps := float64(rate.Num) / float64(max(1, rate.Den))
		inSec := st.InSec
		if st.HasIn && inSec <= 0 && st.InFrame > 0 && fps > 0 {
			inSec = float64(st.InFrame) / fps
		}
		outSec := st.OutSec
		if st.HasOut && outSec <= 0 && st.OutFrame > 0 && fps > 0 {
			outSec = float64(st.OutFrame) / fps
		}
		inX := tx + tw*clamp01(inSec/dur)
		outX := tx + tw*clamp01(outSec/dur)

		if st.HasIn && st.HasOut && outX > inX {
			ioRect := ui.Rect{X: inX, Y: grooveY, W: outX - inX, H: grooveH}
			p.Fill(ioRect, DarkHUD.AccentBrand.Alpha(0.55), 1.5)
			p.Line(inX, grooveY, outX, grooveY, 1.5, DarkHUD.AccentBrand)
		}
		if st.HasIn {
			p.Line(inX, grooveY-3, inX, grooveY+grooveH+3, 1.75, DarkHUD.AccentBrand)
			p.Line(inX, grooveY-3, inX+4, grooveY-3, 1.5, DarkHUD.AccentBrand)
			p.Line(inX, grooveY+grooveH+3, inX+4, grooveY+grooveH+3, 1.5, DarkHUD.AccentBrand)
		}
		if st.HasOut {
			p.Line(outX, grooveY-3, outX, grooveY+grooveH+3, 1.75, DarkHUD.AccentBrand)
			p.Line(outX-4, grooveY-3, outX, grooveY-3, 1.5, DarkHUD.AccentBrand)
			p.Line(outX-4, grooveY+grooveH+3, outX, grooveY+grooveH+3, 1.5, DarkHUD.AccentBrand)
		}

		// 4. Colored Marker pins positioned along the track
		for _, mk := range st.TimelineMarkers {
			sec := mk.TimeSec
			if sec <= 0 && mk.FrameNum > 0 && fps > 0 {
				sec = float64(mk.FrameNum) / fps
			}
			mx := tx + tw*clamp01(sec/dur)
			mCol := ColorLabelColor(mk.ColorLabel)
			if mk.ColorLabel == "" {
				mCol = DarkHUD.AccentAmber
			}
			p.Line(mx, r.Y+4, mx, grooveY+grooveH, 1.25, mCol.Alpha(0.85))
			var pin ui.Path
			pin.MoveTo(mx, grooveY-1)
			pin.LineTo(mx-3, r.Y+4)
			pin.LineTo(mx+3, r.Y+4)
			pin.Close()
			p.FillPath(&pin, mCol)
		}

		// 5. Sharp vertical Precision Blue playhead needle
		px := tx + tw*prog
		p.Line(px, r.Y+3, px, r.Y+r.H-2, 1.75, DarkHUD.AccentBrand)
		var head ui.Path
		head.MoveTo(px-4, r.Y+2)
		head.LineTo(px+4, r.Y+2)
		head.LineTo(px+4, r.Y+6)
		head.LineTo(px, r.Y+9)
		head.LineTo(px-4, r.Y+6)
		head.Close()
		p.FillPath(&head, DarkHUD.AccentBrand)
	})

	ui.Effect(func() {
		_ = hovered.Get()
		if state != nil {
			_ = state.Get()
		}
		trackEl.Repaint()
	})
}

func renderColorPresetPopover(anchor ui.Element, open *ui.Signal[bool], state ui.Reader[HUDState], actions HUDActions) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		styleHUDPopoverPanel(panel.Label("Studio Color Preset Popover"), 288)

		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(strings.ToUpper(revT("review.color.output", "Display output"))).Style(
				s.FontSize(9.5),
				s.FontWeight(s.Bold),
				s.LetterSpacing(0.8),
				s.TextColor(DarkHUD.TextMuted),
			)

			// Preset options
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, opt := range AllColorPresets {
					o := opt
					ui.ButtonBase().
						Label("Color Preset "+o.Short).
						OnClick(func() {
							if actions.OnSelectColorPreset != nil {
								actions.OnSelectColorPreset(o.Preset)
							}
							open.Set(false)
						}).
						Style(
							s.Width(s.Fill),
							s.Padding(6, 8),
							s.Radius(6),
							s.BorderWidth(1),
							s.Align(s.Start),
							s.Direction(s.Vertical),
							s.Gap(1),
							s.Cursor(s.CursorPointer),
							ui.Animate(ControlTransition),
							s.Dynamic(func() s.Attr {
								cur := color.PresetRec709Gamma24
								if state != nil && state.Get().ColorPreset != "" {
									cur = state.Get().ColorPreset
								}
								if cur == o.Preset {
									return s.Of(
										s.Background(DarkHUD.ControlActive),
										s.BorderColor(DarkHUD.BorderStrong),
									)
								}
								return s.Of(
									s.Background(s.Transparent),
									s.BorderColor(s.Transparent),
									s.Hover(s.Background(DarkHUD.ControlHover)),
								)
							}),
						).Children(func() {
						ui.Text(revT(o.I18nKey, o.Label)).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(DarkHUD.TextPrimary))
						ui.Text(i18n.T(o.SubtitleKey)).Style(s.FontSize(10.5), s.TextColor(DarkHUD.TextMuted))
					})
				}
			})

			// Range override segmented row (Auto / Full / Limited)
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(strings.ToUpper(revT("review.color.range", "Output levels"))).Style(
					s.FontSize(9.5),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.8),
					s.TextColor(DarkHUD.TextMuted),
				)
				ui.Row().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ranges := []struct {
						val     color.RangeOverride
						ariaLbl string
						i18nKey string
					}{
						{color.RangeAuto, "Auto", "review.color.rangeAuto"},
						{color.RangeFull, "Full (0-255)", "review.color.rangeFull"},
						{color.RangeLimited, "Limited", "review.color.rangeLimited"},
					}
					for _, rng := range ranges {
						rOpt := rng
						ui.ButtonBase().
							Label("Range Override " + rOpt.ariaLbl).
							OnClick(func() {
								if actions.OnSelectRangeOverride != nil {
									actions.OnSelectRangeOverride(rOpt.val)
								}
							}).
							Style(s.Dynamic(func() s.Attr {
								cur := color.RangeAuto
								if state != nil && state.Get().RangeOverride != "" {
									cur = state.Get().RangeOverride
								}
								return s.Of(HUDPillStyle(cur == rOpt.val, s.Color{}), s.Grow(1), s.Height(24))
							})).Children(func() {
							ui.Text(revT(rOpt.i18nKey, rOpt.ariaLbl)).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
						})
					}
				})
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: 8, EdgeMargin: 8})
}

func renderGuidesPopover(anchor ui.Element, open *ui.Signal[bool], state ui.Reader[HUDState], actions HUDActions) {
	updateGuides := func(mutate func(*GuideConfig)) {
		if actions.OnUpdateGuides == nil {
			return
		}
		cfg := DefaultGuideConfig()
		if state != nil {
			cfg = ui.Untrack(state.Get).Guides
		}
		mutate(&cfg)
		actions.OnUpdateGuides(cfg)
	}

	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		styleHUDPopoverPanel(panel.Label("Studio Guides Popover"), 276)

		ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
			ui.Text(strings.ToUpper(revT("review.guides.aspect", "Aspect mask"))).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted))

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
				for _, asp := range AllGuideAspects {
					a := asp
					lbl := string(a)
					display := lbl
					if a == GuideAspectNone {
						lbl = "Off"
						display = revT("review.guides.none", "Off")
					}
					ui.ButtonBase().
						Label("Guide Aspect " + lbl).
						OnClick(func() {
							updateGuides(func(g *GuideConfig) { g.Aspect = a })
						}).
						Style(s.Dynamic(func() s.Attr {
							cur := GuideAspectNone
							if state != nil {
								cur = state.Get().Guides.Aspect
							}
							return s.Of(HUDPillStyle(cur == a, s.Color{}), s.Height(24), s.Padding(0, 8))
						})).Children(func() {
						ui.Text(display).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
					})
				}
			})

			ui.Text(strings.ToUpper(revT("review.guides.dimming", "Mask opacity"))).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted))
			ui.Row().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, op := range GuideDimOpacities {
					o := op
					lbl := fmt.Sprintf("%.0f%%", o*100)
					ui.ButtonBase().
						Label("Guide Opacity " + lbl).
						OnClick(func() {
							updateGuides(func(g *GuideConfig) { g.DimOpacity = o })
						}).
						Style(s.Dynamic(func() s.Attr {
							cur := float32(0.5)
							if state != nil && state.Get().Guides.DimOpacity > 0 {
								cur = state.Get().Guides.DimOpacity
							}
							return s.Of(HUDPillStyle(math.Abs(float64(cur-o)) < 0.05, s.Color{}), s.Grow(1), s.Height(24))
						})).Children(func() {
						ui.Text(lbl).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
					})
				}
			})

			ui.Text(strings.ToUpper(revT("review.guides.title", "Framing guides"))).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
				toggleOpt := func(ariaLbl, i18nKey, fallback string, readFn func(GuideConfig) bool, flip func(*GuideConfig)) {
					ui.ButtonBase().
						Label("Guide Toggle " + ariaLbl).
						OnClick(func() { updateGuides(flip) }).
						Style(s.Dynamic(func() s.Attr {
							on := state != nil && readFn(state.Get().Guides)
							return s.Of(HUDPillStyle(on, s.Color{}), s.Height(24), s.Padding(0, 8))
						})).Children(func() {
						ui.Text(revT(i18nKey, fallback)).Style(s.FontSize(11), s.FontWeight(s.Medium))
					})
				}
				toggleOpt("Action 90%", "review.guides.safeAction", "Action 90%", func(g GuideConfig) bool { return g.ActionSafe }, func(g *GuideConfig) { g.ActionSafe = !g.ActionSafe })
				toggleOpt("Title 80%", "review.guides.safeTitle", "Title 80%", func(g GuideConfig) bool { return g.TitleSafe }, func(g *GuideConfig) { g.TitleSafe = !g.TitleSafe })
				toggleOpt("Thirds", "review.guides.thirds", "Thirds", func(g GuideConfig) bool { return g.Thirds }, func(g *GuideConfig) { g.Thirds = !g.Thirds })
				toggleOpt("Crosshair", "review.guides.crosshair", "Crosshair", func(g GuideConfig) bool { return g.Crosshair }, func(g *GuideConfig) { g.Crosshair = !g.Crosshair })
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 8, EdgeMargin: 8})
}

func renderTimecodeJumpPopover(anchor ui.Element, ctrl *StudioHUDController, state ui.Reader[HUDState], actions HUDActions) {
	submit := func() {
		raw := strings.TrimSpace(ctrl.TCJumpInput.Peek())
		if raw == "" {
			return
		}
		rate := timecode.Rate{Num: 24, Den: 1}
		if state != nil {
			rate = ui.Untrack(state.Get).EffectiveRate()
		}
		jump, err := timecode.ParseJump(raw, rate)
		if err != nil {
			return
		}
		if actions.OnJumpTimecode != nil {
			actions.OnJumpTimecode(jump)
		}
		ctrl.TCJumpInput.Set("")
		ctrl.TCJumpPopoverOpen.Set(false)
	}

	ui.PopoverBase(anchor, ctrl.TCJumpPopoverOpen, func(panel ui.Element) {
		styleHUDPopoverPanel(panel.Label("Studio Timecode Jump Popover"), 264)

		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(strings.ToUpper(revT("review.timecode.jump", "Go to timecode"))).Style(
				s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
			)

			ui.TextInput(ctrl.TCJumpInput).
				Placeholder("01142512, +10, -24").
				OnSubmit(submit).
				Label("Timecode Jump Input").
				Style(
					s.Width(s.Fill),
					s.Height(30),
					s.Padding(5, 9),
					s.Radius(6),
					s.BorderWidth(1),
					s.Background(DarkHUD.WellBg),
					s.BorderColor(DarkHUD.BorderSubtle),
					MonoMetricStyle(12.5, DarkHUD.TextPrimary),
				)

			// Live validation preview
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string {
					raw := strings.TrimSpace(ctrl.TCJumpInput.Get())
					if raw == "" {
						return revT("review.timecode.inputHint", "Enter HHMMSSFF or ±frames")
					}
					rate := timecode.Rate{Num: 24, Den: 1}
					if state != nil {
						rate = state.Get().EffectiveRate()
					}
					jump, err := timecode.ParseJump(raw, rate)
					if err != nil {
						return revT("review.timecode.invalid", "Invalid timecode")
					}
					if jump.Relative {
						return i18n.Tf("review.timecode.stepPreview", map[string]any{"offset": fmt.Sprintf("%+d", jump.Offset)})
					}
					return i18n.Tf("review.timecode.jumpPreview", map[string]any{"time": jump.Timecode.String()})
				}).Label("Timecode Jump Preview").Style(s.Dynamic(func() s.Attr {
					raw := strings.TrimSpace(ctrl.TCJumpInput.Get())
					if raw == "" {
						return s.Of(s.FontSize(10.5), s.TextColor(DarkHUD.TextMuted), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
					}
					rate := timecode.Rate{Num: 24, Den: 1}
					if state != nil {
						rate = state.Get().EffectiveRate()
					}
					if _, err := timecode.ParseJump(raw, rate); err != nil {
						return s.Of(s.FontSize(10.5), s.TextColor(DarkHUD.AccentRed))
					}
					return MonoMetricStyle(10.5, DarkHUD.AccentGreen)
				}))

				ui.ButtonBase().
					Label("Timecode Jump Go").
					OnClick(submit).
					Style(
						s.Height(24),
						s.Padding(0, 10),
						s.Radius(5),
						s.Background(DarkHUD.AccentBrand),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
					).Children(func() {
					ui.Text(i18n.T("review.timecode.go")).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
				})
			})
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 10, EdgeMargin: 8})
}

func renderLUTPopover(anchor ui.Element, ctrl *StudioHUDController, state ui.Reader[HUDState], actions HUDActions) {
	initEV, initTemp, initTint, initStrength := 0.0, 0.0, 0.0, 1.0
	if state != nil {
		st0 := ui.Untrack(state.Get)
		initEV = st0.ExposureEV
		initTemp = st0.Temperature
		initTint = st0.Tint
		initStrength = st0.LUTStrength
	}
	evSig := ui.NewSignal(initEV)
	tempSig := ui.NewSignal(initTemp)
	tintSig := ui.NewSignal(initTint)
	strengthSig := ui.NewSignal(initStrength)

	ui.Watch(evSig.Get, func(next, prev float64) {
		if math.Abs(next-prev) > 1e-4 && actions.OnSetExposureEV != nil {
			actions.OnSetExposureEV(next)
		}
	})
	ui.Watch(tempSig.Get, func(next, prev float64) {
		if math.Abs(next-prev) > 1e-4 && actions.OnSetTemperature != nil {
			actions.OnSetTemperature(next)
		}
	})
	ui.Watch(tintSig.Get, func(next, prev float64) {
		if math.Abs(next-prev) > 1e-4 && actions.OnSetTint != nil {
			actions.OnSetTint(next)
		}
	})
	ui.Watch(strengthSig.Get, func(next, prev float64) {
		if math.Abs(next-prev) > 1e-4 && actions.OnSetLUTStrength != nil {
			actions.OnSetLUTStrength(next)
		}
	})

	ui.PopoverBase(anchor, ctrl.LUTPopoverOpen, func(panel ui.Element) {
		styleHUDPopoverPanel(panel.Label("Studio LUT Popover"), 332)

		ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
			// Header + Technical / Creative slot tabs
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(strings.ToUpper(revT("review.lut.title", "3D LUT & Pre-Grade"))).Style(
					s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
				)

				ui.Row().Style(s.Gap(3)).Children(func() {
					slotBtn := func(id, ariaLbl, i18nKey string) {
						ui.ButtonBase().
							Label("LUT Slot " + ariaLbl).
							OnClick(func() { ctrl.LUTSlot.Set(id) }).
							Style(s.Dynamic(func() s.Attr {
								return s.Of(HUDPillStyle(ctrl.LUTSlot.Get() == id, s.Color{}), s.Height(22), s.Padding(0, 8))
							})).Children(func() {
							ui.Text(revT(i18nKey, ariaLbl)).Style(s.FontSize(10.5), s.FontWeight(s.Medium))
						})
					}
					slotBtn("technical", "Technical", "review.lut.technical")
					slotBtn("creative", "Creative", "review.lut.creative")
				})
			})

			// Search box (Home-style borderless capsule)
			ui.TextInput(ctrl.LUTQuery).
				Search().
				Placeholder(revT("review.lut.search", "Search LUTs…")).
				Label("LUT Search Input").
				Style(
					s.Width(s.Fill),
					s.Height(28),
					s.Padding(4, 11),
					s.Radius(14),
					s.BorderWidth(0),
					s.Background(DarkHUD.WellBg),
					s.Hover(s.Background(DarkHUD.ControlHover)),
					s.Focused(s.Background(DarkHUD.WellFocusBg)),
					s.FontSize(11.5),
					s.TextColor(DarkHUD.TextPrimary),
				)

			// Discovered LUTs list
			ui.ScrollView().
				Label("LUT Library List").
				Style(
					s.Width(s.Fill),
					s.Height(136),
					s.Radius(7),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Padding(4),
				).Children(func() {
				ui.Dynamic(func() {
					var entries []lut.Entry
					var activePath string
					if state != nil {
						st := state.Get()
						entries = st.LUTLibrary
						if ctrl.LUTSlot.Get() == "creative" {
							activePath = st.CreativeLUTPath
						} else {
							activePath = st.TechLUTPath
						}
					}
					q := strings.ToLower(strings.TrimSpace(ctrl.LUTQuery.Get()))

					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						// Clear LUT row
						ui.ButtonBase().
							Label("LUT Select None").
							OnClick(func() {
								if ctrl.LUTSlot.Peek() == "creative" {
									if actions.OnSelectCreativeLUT != nil {
										actions.OnSelectCreativeLUT("")
									}
								} else {
									if actions.OnSelectTechLUT != nil {
										actions.OnSelectTechLUT("")
									}
								}
							}).
							Style(
								s.Width(s.Fill),
								s.Height(26),
								s.Padding(0, 8),
								s.Radius(5),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									if activePath == "" {
										return s.Background(DarkHUD.ControlActive)
									}
									return s.Hover(s.Background(DarkHUD.ControlHover))
								}),
							).Children(func() {
							ui.Text(revT("review.lut.none", "No LUT")).Style(s.FontSize(11.5), s.TextColor(DarkHUD.TextSecondary))
						})

						shown := 0
						for _, entry := range entries {
							if q != "" && !strings.Contains(strings.ToLower(entry.Name), q) && !strings.Contains(strings.ToLower(entry.Path), q) {
								continue
							}
							shown++
							e := entry
							selected := e.Path == activePath
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Height(26),
									s.Padding(0, 6),
									s.Radius(5),
									s.Align(s.Center),
									s.Gap(6),
									s.Dynamic(func() s.Attr {
										if selected {
											return s.Background(DarkHUD.ControlActive)
										}
										return s.Hover(s.Background(DarkHUD.ControlHover))
									}),
								).Children(func() {
								ui.ButtonBase().
									Label("LUT Favorite "+e.Name).
									OnClick(func() {
										if actions.OnToggleLUTFavorite != nil {
											actions.OnToggleLUTFavorite(e.Path, !e.Favorite)
										}
									}).
									Style(s.Width(20), s.Height(20), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
									Children(func() {
										if e.Favorite {
											revIcon("star-filled", 12, DarkHUD.AccentAmber)
										} else {
											revIcon("star-outline", 12, DarkHUD.TextMuted)
										}
									})

								ui.ButtonBase().
									Label("LUT Select "+e.Name).
									OnClick(func() {
										if ctrl.LUTSlot.Peek() == "creative" {
											if actions.OnSelectCreativeLUT != nil {
												actions.OnSelectCreativeLUT(e.Path)
											}
										} else {
											if actions.OnSelectTechLUT != nil {
												actions.OnSelectTechLUT(e.Path)
											}
										}
									}).
									Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer)).
									Children(func() {
										ui.Text(e.Name).Style(
											s.FontSize(11.5),
											s.SingleLine(true),
											s.Ellipsis("…"),
											s.TextColor(DarkHUD.TextPrimary),
										)
									})
							})
						}

						if shown == 0 && len(entries) > 0 {
							ui.Text(i18n.T("review.lut.noMatches")).Style(s.Padding(8), s.FontSize(11), s.TextColor(DarkHUD.TextMuted))
						}
					})
				})
			})

			// Sliders: Exposure (±4 EV), Temp, Tint, LUT Strength (0-100%)
			lutSliderRow("Exposure", revT("review.color.exposure", "Exposure"), evSig, -4.0, 4.0, func(v float64) string {
				return fmt.Sprintf("%+.2f EV", v)
			})
			lutSliderRow("Temp", revT("review.color.temperature", "Temp"), tempSig, -1.0, 1.0, func(v float64) string {
				return fmt.Sprintf("%+.2f", v)
			})
			lutSliderRow("Tint", revT("review.color.tint", "Tint"), tintSig, -1.0, 1.0, func(v float64) string {
				return fmt.Sprintf("%+.2f", v)
			})
			lutSliderRow("Strength", revT("review.lut.strength", "Strength"), strengthSig, 0.0, 1.0, func(v float64) string {
				return fmt.Sprintf("%.0f%%", math.Round(v*100))
			})

			// Channel Solo selector (RGB / R / G / B / Luma / Alpha)
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(strings.ToUpper(revT("review.loupe.channel", "Channel solo"))).Style(
					s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.8), s.TextColor(DarkHUD.TextMuted),
				)
				ui.Row().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					for _, ch := range AllChannels {
						cOpt := ch
						ui.ButtonBase().
							Label("Channel Solo " + string(cOpt)).
							OnClick(func() {
								if actions.OnSetChannelSolo != nil {
									actions.OnSetChannelSolo(cOpt)
								}
							}).
							Style(s.Dynamic(func() s.Attr {
								cur := compare.RGB
								if state != nil && state.Get().ChannelSolo != "" {
									cur = state.Get().ChannelSolo
								}
								return s.Of(HUDPillStyle(cur == cOpt, s.Color{}), s.Grow(1), s.Height(24), s.Padding(0, 4))
							})).Children(func() {
							ui.Text(string(cOpt)).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
						})
					}
				})
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: 8, EdgeMargin: 8})
}

func lutSliderRow(ariaKey, displayLabel string, sig *ui.Signal[float64], lo, hi float64, fmtFn func(float64) string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(displayLabel).Style(s.Width(68), s.FontSize(11), s.TextColor(DarkHUD.TextSecondary), s.SingleLine(true), s.Ellipsis("…"))
		studio.Slider(sig, lo, hi, func() studio.Colors { return studio.DarkColors }).Label("LUT Slider " + ariaKey).Style(s.Grow(1))
		ui.Text(func() string {
			return fmtFn(sig.Get())
		}).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary), s.Width(54), s.TextAlign(s.End))
	})
}

func renderZoomPopover(anchor ui.Element, open *ui.Signal[bool], state ui.Reader[HUDState], actions HUDActions) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		styleHUDPopoverPanel(panel.Label("Studio Zoom Popover"), 140)
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			for _, z := range ZoomPresets {
				preset := z
				lbl := FormatZoomLabel(preset)
				ui.ButtonBase().
					Label("Zoom Preset " + lbl).
					OnClick(func() {
						if actions.OnSetZoom != nil {
							actions.OnSetZoom(preset)
						}
						open.Set(false)
					}).
					Style(s.Dynamic(func() s.Attr {
						cur := 0.0
						if state != nil {
							cur = state.Get().ZoomLevel
						}
						active := (preset == 0 && cur <= 0) || (preset > 0 && math.Abs(cur-preset) < 0.01)
						return s.Of(HUDPillStyle(active, s.Color{}), s.Width(s.Fill), s.Height(26))
					})).Children(func() {
					ui.Text(lbl).Style(MonoMetricStyle(11, DarkHUD.TextPrimary))
				})
			}
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 10, EdgeMargin: 8})
}
