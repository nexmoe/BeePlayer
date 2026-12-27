package review

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	corereview "github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

// ColorPresetOption describes an explicit color output preset shown in the Color popover.
type ColorPresetOption struct {
	Preset   color.Preset
	Label    string
	Short    string
	Subtitle string
}

// AllColorPresets lists BeePlayer's explicit, transparent Studio color output presets.
var AllColorPresets = []ColorPresetOption{
	{
		Preset:   color.PresetRec709Gamma24,
		Label:    "Rec.709 (Gamma 2.4)",
		Short:    "Rec.709 2.4",
		Subtitle: "Reference broadcast / Resolve target",
	},
	{
		Preset:   color.PresetRec709Gamma22,
		Label:    "Rec.709 / sRGB (Gamma 2.2)",
		Short:    "Rec.709 2.2",
		Subtitle: "Web & mobile delivery preview",
	},
	{
		Preset:   color.PresetAppleQuickTime196,
		Label:    "QuickTime 1.96 Simulation",
		Short:    "QT 1.96",
		Subtitle: "Apple 1-1-1 gamma shift check",
	},
	{
		Preset:   color.PresetDisplayP3,
		Label:    "Display P3",
		Short:    "Display P3",
		Subtitle: "Wide-gamut P3 monitor output",
	},
	{
		Preset:   color.PresetNativeHDR,
		Label:    "Native HDR (PQ / HLG)",
		Short:    "Native HDR",
		Subtitle: "Hardware EDR / HDR underlay",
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

// StudioHUDController holds reactive popover visibility and inline input state
// for the Studio top bar and bottom transport bar.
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

// RenderStudioHUD renders both the Studio Top Bar and Studio Bottom Pro Transport Bar
// anchored to the top and bottom edges of the video stage.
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

// RenderStudioTopBar renders the Dark Cinema Studio top bar:
//   - Left: STUDIO mode badge (one-click switch back to Cinema), source technical spec pills,
//     and Color Preset selector button + popover (Rec.709 2.4/2.2, QT 1.96, Display P3, Native HDR
//     + Auto/Full/Limited range override).
//   - Right: quick toggles for Guides (+ settings popover), A/B Compare, Scopes, Audio Meters,
//     Draw, Loupe, and Markers sidebar.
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
			s.Height(46),
			s.Padding(0, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(10),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(DarkHUD.BorderHairline),
		).Children(func() {
		// Left cluster: Mode pill + Source Spec pill + Color Preset popover
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Shrink(1)).Children(func() {
			// Mode badge ("STUDIO", click switches back to Cinema)
			ui.ButtonBase().
				Label("Studio Mode Badge").
				Tooltip("Click to return to Cinema mode").
				OnClick(func() {
					if actions.OnSwitchMode != nil {
						actions.OnSwitchMode(corereview.ModeCinema)
					}
				}).
				Style(
					s.Height(26),
					s.Padding(0, 10),
					s.Radius(7),
					s.BorderWidth(1),
					s.Background(DarkHUD.AccentAmber.Alpha(0.18)),
					s.BorderColor(DarkHUD.AccentAmber.Alpha(0.55)),
					s.Hover(s.Background(DarkHUD.AccentAmber.Alpha(0.28))),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(6),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
				).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(DarkHUD.AccentAmber))
				ui.Text("STUDIO").Style(
					s.FontSize(11),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.8),
					s.TextColor(DarkHUD.AccentAmber),
				)
			})

			// Source technical spec pill ("10-bit 4:2:2 · S-Log3 · 23.976 fps")
			ui.Show(func() bool {
				return state != nil && state.Get().TechSpecSummary() != ""
			}, func() {
				ui.Box().
					Label("Studio Tech Spec Pill").
					Style(
						s.Height(26),
						s.Padding(0, 9),
						s.Radius(7),
						s.Background(DarkHUD.WellBg),
						s.BorderWidth(1),
						s.BorderColor(DarkHUD.BorderHairline),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Shrink(1),
						s.MinWidth(0),
					).Children(func() {
					ui.Text(func() string {
						return state.Get().TechSpecSummary()
					}).Style(
						MonoMetricStyle(11, DarkHUD.TextSecondary),
						s.Ellipsis("…"),
					)
				})
			})

			// Color Preset selector button + popover
			colorBtn := ui.ButtonBase().
				Label("Studio Color Preset Button").
				OnClick(func() { ctrl.toggleExclusive(ctrl.ColorPopoverOpen) }).
				Style(s.Dynamic(func() s.Attr {
					open := ctrl.ColorPopoverOpen.Get()
					return HUDPillStyle(open, DarkHUD.AccentCyan)
				})).Children(func() {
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
				}).Style(MonoMetricStyle(11, DarkHUD.TextPrimary))
			})

			renderColorPresetPopover(colorBtn, ctrl.ColorPopoverOpen, state, actions)
		})

		// Right cluster: Tool toggles (Guides, A/B, Scopes, Meters, Draw, Loupe, Markers)
		ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
			// Guides pill + popover
			guidesBtn := ui.ButtonBase().
				Label("Toggle Guides").
				OnClick(func() { ctrl.toggleExclusive(ctrl.GuidesPopoverOpen) }).
				Style(s.Dynamic(func() s.Attr {
					active := ctrl.GuidesPopoverOpen.Get() || (state != nil && state.Get().Guides.Active())
					return HUDPillStyle(active, DarkHUD.AccentCyan)
				})).Children(func() {
				ui.Text(func() string {
					if state != nil {
						g := state.Get().Guides
						if g.Aspect != "" && g.Aspect != GuideAspectNone {
							return "Guides " + string(g.Aspect)
						}
					}
					return "Guides"
				}).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
			})
			renderGuidesPopover(guidesBtn, ctrl.GuidesPopoverOpen, state, actions)

			hudToggleButton("Toggle Compare", "A/B", DarkHUD.AccentCyan, func() bool {
				return state != nil && state.Get().CompareActive
			}, func() {
				if actions.OnToggleCompare != nil {
					actions.OnToggleCompare()
				}
			})

			hudToggleButton("Toggle Scopes", "Scopes", DarkHUD.AccentGreen, func() bool {
				return state != nil && state.Get().ScopesActive
			}, func() {
				if actions.OnToggleScopes != nil {
					actions.OnToggleScopes()
				}
			})

			hudToggleButton("Toggle Audio Meters", "Meters", DarkHUD.AccentGreen, func() bool {
				return state != nil && state.Get().AudioMeterEnabled
			}, func() {
				if actions.OnToggleAudioMeter != nil {
					actions.OnToggleAudioMeter()
				}
			})

			hudToggleButton("Toggle Draw", "Draw", DarkHUD.AccentAmber, func() bool {
				return state != nil && state.Get().DrawActive
			}, func() {
				if actions.OnToggleDraw != nil {
					actions.OnToggleDraw()
				}
			})

			hudToggleButton("Toggle Loupe", "Loupe", DarkHUD.AccentCyan, func() bool {
				return state != nil && state.Get().LoupeActive
			}, func() {
				if actions.OnToggleLoupe != nil {
					actions.OnToggleLoupe()
				}
			})

			hudToggleButton("Toggle Markers Pane", "Notes", DarkHUD.AccentBrand, func() bool {
				return state != nil && state.Get().MarkersPaneOpen
			}, func() {
				if actions.OnToggleMarkersPane != nil {
					actions.OnToggleMarkersPane()
				}
			})
		})
	})
}

func hudToggleButton(ariaLabel, text string, accent s.Color, activeFn func() bool, onClick func()) ui.Element {
	return ui.ButtonBase().
		Label(ariaLabel).
		OnClick(onClick).
		Style(s.Dynamic(func() s.Attr {
			active := activeFn != nil && activeFn()
			return HUDPillStyle(active, accent)
		})).Children(func() {
		ui.Text(text).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
	})
}

// RenderStudioBottomBar renders the Dark Cinema Studio bottom pro transport bar:
//   - Left: Interactive SMPTE Timecode pill (click cycles Source TC / Elapsed / Frames) +
//     Timecode Jump button & inline popover (`01142512` / `+10` / `-24` with live validation).
//   - Center: NLE transport cluster (J/K/L + shuttle speed badge, prev/next frame step,
//     I/O in/out marks + Save Subclip, M quick marker).
//   - Right: LUT Quick Pill (active LUT + L bypass + full LUT/Grade/Channel popover) +
//     Zoom level pill (Fit / 100% / 200% / 400%).
func RenderStudioBottomBar(ctrl *StudioHUDController, state ui.Reader[HUDState], actions HUDActions) {
	if ctrl == nil {
		ctrl = NewStudioHUDController()
	}

	ui.Row().
		Label("Studio Bottom Bar").
		Style(
			s.Position(s.Absolute),
			s.Bottom(0),
			s.Left(0),
			s.Right(0),
			s.Height(56),
			s.Padding(0, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(10),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(DarkHUD.BorderHairline),
		).Children(func() {
		// Left: Interactive SMPTE Timecode pill + Jump (G)
		ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
			ui.ButtonBase().
				Label("Studio Timecode Pill").
				Tooltip("Click to cycle Source TC / Elapsed / Frames").
				OnClick(func() {
					if actions.OnCycleTimecodeDisplay != nil {
						actions.OnCycleTimecodeDisplay()
					}
				}).
				Style(
					s.Height(30),
					s.Padding(0, 10),
					s.Radius(8),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderSubtle),
					s.Hover(s.BorderColor(DarkHUD.AccentCyan.Alpha(0.65))),
					s.Align(s.Center),
					s.Gap(7),
					s.Cursor(s.CursorPointer),
					ui.Animate(ControlTransition),
				).Children(func() {
				ui.Text(func() string {
					if state == nil {
						return "TC"
					}
					return state.Get().DisplayMode.Label()
				}).Style(
					s.FontSize(9.5),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.6),
					s.TextColor(DarkHUD.AccentCyan),
				)
				ui.Text(func() string {
					if state == nil {
						return "00:00:00:00"
					}
					return state.Get().FormattedTimecodeReadout()
				}).Label("Studio Timecode Value").Style(
					MonoMetricStyle(13.5, DarkHUD.TextPrimary),
					s.FontWeight(s.Semibold),
				)
			})

			jumpBtn := ui.ButtonBase().
				Label("Studio Timecode Jump Button").
				Tooltip("Jump to Timecode (G)").
				OnClick(func() { ctrl.toggleExclusive(ctrl.TCJumpPopoverOpen) }).
				Style(s.Dynamic(func() s.Attr {
					return s.Of(HUDPillStyle(ctrl.TCJumpPopoverOpen.Get(), DarkHUD.AccentCyan), s.Height(30), s.Padding(0, 8))
				})).Children(func() {
				ui.Text("G").Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold))
			})
			renderTimecodeJumpPopover(jumpBtn, ctrl, state, actions)
		})

		// Center: NLE Transport Cluster (J/K/L + Shuttle badge + Frame Step + I/O + Subclip + M)
		ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
			// J / K / L shuttle buttons
			ui.ButtonBase().
				Label("Shuttle Reverse J").
				OnClick(func() {
					if actions.OnShuttleReverse != nil {
						actions.OnShuttleReverse()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					active := state != nil && state.Get().Playing && state.Get().ShuttleSpeed < 0
					return s.Of(HUDPillStyle(active, DarkHUD.AccentAmber), s.Height(28), s.Width(28), s.Padding(0))
				})).Children(func() { ui.Text("J").Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold)) })

			ui.ButtonBase().
				Label("Shuttle Stop K").
				OnClick(func() {
					if actions.OnShuttleStop != nil {
						actions.OnShuttleStop()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					paused := state != nil && !state.Get().Playing
					return s.Of(HUDPillStyle(paused, DarkHUD.AccentBrand), s.Height(28), s.Width(28), s.Padding(0))
				})).Children(func() { ui.Text("K").Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold)) })

			ui.ButtonBase().
				Label("Shuttle Forward L").
				OnClick(func() {
					if actions.OnShuttleForward != nil {
						actions.OnShuttleForward()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					active := state != nil && state.Get().Playing && state.Get().ShuttleSpeed > 0
					return s.Of(HUDPillStyle(active, DarkHUD.AccentGreen), s.Height(28), s.Width(28), s.Padding(0))
				})).Children(func() { ui.Text("L").Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold)) })

			// Live shuttle speed badge (-4x..+8x)
			ui.Box().
				Label("Shuttle Speed Badge").
				Style(
					s.Height(28),
					s.MinWidth(54),
					s.Padding(0, 7),
					s.Radius(7),
					s.Background(DarkHUD.WellBg),
					s.BorderWidth(1),
					s.BorderColor(DarkHUD.BorderHairline),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Children(func() {
				ui.Text(func() string {
					if state == nil {
						return "PAUSED"
					}
					st := state.Get()
					return FormatShuttleBadge(st.ShuttleSpeed, st.Playing)
				}).Style(s.Dynamic(func() s.Attr {
					col := DarkHUD.TextMuted
					if state != nil {
						st := state.Get()
						if st.Playing && st.ShuttleSpeed < 0 {
							col = DarkHUD.AccentAmber
						} else if st.Playing && st.ShuttleSpeed > 0 {
							col = DarkHUD.AccentGreen
						}
					}
					return MonoMetricStyle(11, col)
				}))
			})

			toolbarDivider()

			// Prev / Next single-frame step buttons
			ui.ButtonBase().
				Label("Step Previous Frame").
				OnClick(func() {
					if actions.OnStepFrame != nil {
						actions.OnStepFrame(-1)
					}
				}).
				Style(HUDPillStyle(false, DarkHUD.AccentBrand), s.Height(28), s.Padding(0, 8)).
				Children(func() { ui.Text("‹|").Style(MonoMetricStyle(12, DarkHUD.TextPrimary)) })

			ui.ButtonBase().
				Label("Step Next Frame").
				OnClick(func() {
					if actions.OnStepFrame != nil {
						actions.OnStepFrame(1)
					}
				}).
				Style(HUDPillStyle(false, DarkHUD.AccentBrand), s.Height(28), s.Padding(0, 8)).
				Children(func() { ui.Text("|›").Style(MonoMetricStyle(12, DarkHUD.TextPrimary)) })

			toolbarDivider()

			// I / O marks + Save Subclip + M Quick Marker
			ui.ButtonBase().
				Label("Mark In").
				OnClick(func() {
					if actions.OnMarkIn != nil {
						actions.OnMarkIn()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					active := state != nil && state.Get().HasIn
					return s.Of(HUDPillStyle(active, DarkHUD.AccentCyan), s.Height(28), s.Width(28), s.Padding(0))
				})).Children(func() { ui.Text("I").Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold)) })

			ui.ButtonBase().
				Label("Mark Out").
				OnClick(func() {
					if actions.OnMarkOut != nil {
						actions.OnMarkOut()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					active := state != nil && state.Get().HasOut
					return s.Of(HUDPillStyle(active, DarkHUD.AccentCyan), s.Height(28), s.Width(28), s.Padding(0))
				})).Children(func() { ui.Text("O").Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary), s.FontWeight(s.Semibold)) })

			ui.ButtonBase().
				Label("Save Subclip").
				OnClick(func() {
					if actions.OnSaveSubclip != nil {
						actions.OnSaveSubclip()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					ready := state != nil && state.Get().HasIn && state.Get().HasOut
					return s.Of(HUDPillStyle(ready, DarkHUD.AccentGreen), s.Height(28), s.Padding(0, 8))
				})).Children(func() { ui.Text("+ Subclip").Style(s.FontSize(11), s.FontWeight(s.Medium)) })

			ui.ButtonBase().
				Label("Quick Marker").
				OnClick(func() {
					if actions.OnQuickMarker != nil {
						actions.OnQuickMarker()
					}
				}).
				Style(HUDPillStyle(false, DarkHUD.AccentAmber), s.Height(28), s.Padding(0, 8)).
				Children(func() { ui.Text("M").Style(MonoMetricStyle(11.5, DarkHUD.AccentAmber), s.FontWeight(s.Bold)) })
		})

		// Right: LUT Quick Pill + Bypass + Zoom Level Pill
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			// LUT Bypass toggle ("L")
			ui.ButtonBase().
				Label("Toggle LUT Bypass").
				Tooltip("Bypass / Enable LUT (L)").
				OnClick(func() {
					if actions.OnToggleLUTBypass != nil {
						actions.OnToggleLUTBypass()
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					bypass := state != nil && state.Get().LUTBypass
					if bypass {
						return s.Of(HUDPillStyle(true, DarkHUD.AccentAmber), s.Height(28), s.Padding(0, 7))
					}
					return s.Of(HUDPillStyle(false, DarkHUD.AccentBrand), s.Height(28), s.Padding(0, 7))
				})).Children(func() {
				ui.Text(func() string {
					if state != nil && state.Get().LUTBypass {
						return "BYPASS"
					}
					return "LUT"
				}).Style(MonoMetricStyle(10, DarkHUD.TextPrimary), s.FontWeight(s.Bold))
			})

			// LUT Quick Pill + Popover
			lutBtn := ui.ButtonBase().
				Label("Studio LUT Pill").
				OnClick(func() { ctrl.toggleExclusive(ctrl.LUTPopoverOpen) }).
				Style(s.Dynamic(func() s.Attr {
					active := ctrl.LUTPopoverOpen.Get() || (state != nil && !state.Get().LUTBypass && (state.Get().TechLUTName != "" || state.Get().CreativeLUTName != ""))
					return s.Of(HUDPillStyle(active, DarkHUD.AccentBrand), s.Height(28), s.MaxWidth(170))
				})).Children(func() {
				ui.Text(func() string {
					if state == nil {
						return "No LUT"
					}
					return state.Get().ActiveLUTLabel()
				}).Style(
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Ellipsis("…"),
				)
			})
			renderLUTPopover(lutBtn, ctrl, state, actions)

			// Zoom Level Pill + Popover
			zoomBtn := ui.ButtonBase().
				Label("Studio Zoom Pill").
				OnClick(func() { ctrl.toggleExclusive(ctrl.ZoomPopoverOpen) }).
				Style(s.Dynamic(func() s.Attr {
					active := ctrl.ZoomPopoverOpen.Get() || (state != nil && state.Get().ZoomLevel > 0)
					return s.Of(HUDPillStyle(active, DarkHUD.AccentCyan), s.Height(28), s.MinWidth(52))
				})).Children(func() {
				ui.Text(func() string {
					if state == nil {
						return "Fit"
					}
					return FormatZoomLabel(state.Get().ZoomLevel)
				}).Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary))
			})
			renderZoomPopover(zoomBtn, ctrl.ZoomPopoverOpen, state, actions)
		})
	})
}

func renderColorPresetPopover(anchor ui.Element, open *ui.Signal[bool], state ui.Reader[HUDState], actions HUDActions) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Label("Studio Color Preset Popover").Style(HUDPopoverPanelStyle(292))

		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text("COLOR OUTPUT PIPELINE").Style(
				s.FontSize(10),
				s.FontWeight(s.Bold),
				s.LetterSpacing(0.7),
				s.TextColor(DarkHUD.TextMuted),
			)

			// Preset options
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				for _, opt := range AllColorPresets {
					o := opt
					ui.ButtonBase().
						Label("Color Preset " + o.Short).
						OnClick(func() {
							if actions.OnSelectColorPreset != nil {
								actions.OnSelectColorPreset(o.Preset)
							}
							open.Set(false)
						}).
						Style(
							s.Width(s.Fill),
							s.Padding(6, 9),
							s.Radius(7),
							s.BorderWidth(1),
							s.Align(s.Start),
							s.Direction(s.Vertical),
							s.Gap(2),
							s.Cursor(s.CursorPointer),
							ui.Animate(ControlTransition),
							s.Dynamic(func() s.Attr {
								cur := color.PresetRec709Gamma24
								if state != nil && state.Get().ColorPreset != "" {
									cur = state.Get().ColorPreset
								}
								if cur == o.Preset {
									return s.Of(
										s.Background(DarkHUD.AccentCyan.Alpha(0.18)),
										s.BorderColor(DarkHUD.AccentCyan.Alpha(0.55)),
									)
								}
								return s.Of(
									s.Background(DarkHUD.ControlBg),
									s.BorderColor(s.Transparent),
									s.Hover(s.Background(DarkHUD.ControlHover)),
								)
							}),
						).Children(func() {
						ui.Text(o.Label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(DarkHUD.TextPrimary))
						ui.Text(o.Subtitle).Style(s.FontSize(10.5), s.TextColor(DarkHUD.TextMuted))
					})
				}
			})

			// Range override segmented row (Auto / Full / Limited)
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text("SIGNAL RANGE OVERRIDE").Style(
					s.FontSize(10),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.7),
					s.TextColor(DarkHUD.TextMuted),
				)
				ui.Row().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ranges := []struct {
						val   color.RangeOverride
						label string
					}{
						{color.RangeAuto, "Auto"},
						{color.RangeFull, "Full (0-255)"},
						{color.RangeLimited, "Limited"},
					}
					for _, rng := range ranges {
						rOpt := rng
						ui.ButtonBase().
							Label("Range Override " + rOpt.label).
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
								return s.Of(HUDPillStyle(cur == rOpt.val, DarkHUD.AccentAmber), s.Grow(1), s.Height(24))
							})).Children(func() {
							ui.Text(rOpt.label).Style(s.FontSize(11), s.FontWeight(s.Medium))
						})
					}
				})
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 8, EdgeMargin: 8})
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
		panel.Label("Studio Guides Popover").Style(HUDPopoverPanelStyle(276))

		ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
			ui.Text("ASPECT RATIO MASK").Style(s.FontSize(10), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
				for _, asp := range AllGuideAspects {
					a := asp
					lbl := string(a)
					if a == GuideAspectNone {
						lbl = "Off"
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
							return s.Of(HUDPillStyle(cur == a, DarkHUD.AccentCyan), s.Height(24), s.Padding(0, 8))
						})).Children(func() {
						ui.Text(lbl).Style(MonoMetricStyle(11, DarkHUD.TextPrimary))
					})
				}
			})

			ui.Text("MASK OPACITY").Style(s.FontSize(10), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))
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
							return s.Of(HUDPillStyle(math.Abs(float64(cur-o)) < 0.05, DarkHUD.AccentAmber), s.Grow(1), s.Height(24))
						})).Children(func() {
						ui.Text(lbl).Style(MonoMetricStyle(11, DarkHUD.TextPrimary))
					})
				}
			})

			ui.Text("SAFE AREAS & COMPOSITION").Style(s.FontSize(10), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
				toggleOpt := func(lbl string, readFn func(GuideConfig) bool, flip func(*GuideConfig)) {
					ui.ButtonBase().
						Label("Guide Toggle " + lbl).
						OnClick(func() { updateGuides(flip) }).
						Style(s.Dynamic(func() s.Attr {
							on := state != nil && readFn(state.Get().Guides)
							return s.Of(HUDPillStyle(on, DarkHUD.AccentGreen), s.Height(24), s.Padding(0, 8))
						})).Children(func() {
						ui.Text(lbl).Style(s.FontSize(11), s.FontWeight(s.Medium))
					})
				}
				toggleOpt("Action 90%", func(g GuideConfig) bool { return g.ActionSafe }, func(g *GuideConfig) { g.ActionSafe = !g.ActionSafe })
				toggleOpt("Title 80%", func(g GuideConfig) bool { return g.TitleSafe }, func(g *GuideConfig) { g.TitleSafe = !g.TitleSafe })
				toggleOpt("Thirds", func(g GuideConfig) bool { return g.Thirds }, func(g *GuideConfig) { g.Thirds = !g.Thirds })
				toggleOpt("Crosshair", func(g GuideConfig) bool { return g.Crosshair }, func(g *GuideConfig) { g.Crosshair = !g.Crosshair })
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
		panel.Label("Studio Timecode Jump Popover").Style(HUDPopoverPanelStyle(264))

		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text("TIMECODE JUMP").Style(s.FontSize(10), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))

			ui.TextInput(ctrl.TCJumpInput).
				Placeholder("01142512, +10, -24").
				OnSubmit(submit).
				Label("Timecode Jump Input").
				Style(
					s.Width(s.Fill),
					s.Height(30),
					s.Padding(5, 9),
					s.Radius(7),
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
						return "Enter HHMMSSFF or ±frames"
					}
					rate := timecode.Rate{Num: 24, Den: 1}
					if state != nil {
						rate = state.Get().EffectiveRate()
					}
					jump, err := timecode.ParseJump(raw, rate)
					if err != nil {
						return "Invalid timecode"
					}
					if jump.Relative {
						if jump.Offset >= 0 {
							return fmt.Sprintf("Step +%d frames", jump.Offset)
						}
						return fmt.Sprintf("Step %d frames", jump.Offset)
					}
					return "Jump -> " + jump.Timecode.String()
				}).Label("Timecode Jump Preview").Style(s.Dynamic(func() s.Attr {
					raw := strings.TrimSpace(ctrl.TCJumpInput.Get())
					if raw == "" {
						return s.Of(s.FontSize(11), s.TextColor(DarkHUD.TextMuted))
					}
					rate := timecode.Rate{Num: 24, Den: 1}
					if state != nil {
						rate = state.Get().EffectiveRate()
					}
					if _, err := timecode.ParseJump(raw, rate); err != nil {
						return s.Of(s.FontSize(11), s.TextColor(DarkHUD.AccentRed))
					}
					return MonoMetricStyle(11, DarkHUD.AccentGreen)
				}))

				ui.ButtonBase().
					Label("Timecode Jump Go").
					OnClick(submit).
					Style(
						s.Height(24),
						s.Padding(0, 10),
						s.Radius(6),
						s.Background(DarkHUD.AccentBrand),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
					).Children(func() {
					ui.Text("Go").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)))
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
		panel.Label("Studio LUT Popover").Style(HUDPopoverPanelStyle(328))

		ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
			// Header + Technical / Creative slot tabs
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("3D LUT & PRE-GRADE").Style(s.FontSize(10), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))

				ui.Row().Style(s.Gap(4)).Children(func() {
					slotBtn := func(id, lbl string) {
						ui.ButtonBase().
							Label("LUT Slot " + lbl).
							OnClick(func() { ctrl.LUTSlot.Set(id) }).
							Style(s.Dynamic(func() s.Attr {
								return s.Of(HUDPillStyle(ctrl.LUTSlot.Get() == id, DarkHUD.AccentCyan), s.Height(22), s.Padding(0, 8))
							})).Children(func() {
							ui.Text(lbl).Style(s.FontSize(10.5), s.FontWeight(s.Medium))
						})
					}
					slotBtn("technical", "Technical")
					slotBtn("creative", "Creative")
				})
			})

			// Search box
			ui.TextInput(ctrl.LUTQuery).
				Search().
				Placeholder("Search DaVinci / Premiere / FCPX LUTs…").
				Label("LUT Search Input").
				Style(
					s.Width(s.Fill),
					s.Height(28),
					s.Padding(4, 9),
					s.Radius(7),
					s.BorderWidth(1),
					s.Background(DarkHUD.WellBg),
					s.BorderColor(DarkHUD.BorderSubtle),
					s.FontSize(11.5),
					s.TextColor(DarkHUD.TextPrimary),
				)

			// Discovered LUTs list
			ui.ScrollView().
				Label("LUT Library List").
				Style(
					s.Width(s.Fill),
					s.Height(136),
					s.Radius(8),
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
								s.Radius(6),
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
							ui.Text("None (Bypass Slot)").Style(s.FontSize(11.5), s.TextColor(DarkHUD.TextSecondary))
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
									s.Radius(6),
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
									Label("LUT Favorite " + e.Name).
									OnClick(func() {
										if actions.OnToggleLUTFavorite != nil {
											actions.OnToggleLUTFavorite(e.Path, !e.Favorite)
										}
									}).
									Style(s.Width(20), s.Height(20), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
									Children(func() {
										star := "☆"
										col := DarkHUD.TextMuted
										if e.Favorite {
											star = "★"
											col = DarkHUD.AccentAmber
										}
										ui.Text(star).Style(s.FontSize(12), s.TextColor(col))
									})

								ui.ButtonBase().
									Label("LUT Select " + e.Name).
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
							ui.Text("No matching LUTs").Style(s.Padding(8), s.FontSize(11), s.TextColor(DarkHUD.TextMuted))
						}
					})
				})
			})

			// Sliders: Exposure (±4 EV), Temp, Tint, LUT Strength (0-100%)
			lutSliderRow("Exposure", evSig, -4.0, 4.0, func(v float64) string {
				return fmt.Sprintf("%+.2f EV", v)
			})
			lutSliderRow("Temp", tempSig, -1.0, 1.0, func(v float64) string {
				return fmt.Sprintf("%+.2f", v)
			})
			lutSliderRow("Tint", tintSig, -1.0, 1.0, func(v float64) string {
				return fmt.Sprintf("%+.2f", v)
			})
			lutSliderRow("Strength", strengthSig, 0.0, 1.0, func(v float64) string {
				return fmt.Sprintf("%.0f%%", math.Round(v*100))
			})

			// Channel Solo selector (RGB / R / G / B / Luma / Alpha)
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text("CHANNEL SOLO").Style(s.FontSize(10), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))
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
								return s.Of(HUDPillStyle(cur == cOpt, DarkHUD.AccentCyan), s.Grow(1), s.Height(24), s.Padding(0, 4))
							})).Children(func() {
							ui.Text(string(cOpt)).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
						})
					}
				})
			})
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 10, EdgeMargin: 8})
}

func lutSliderRow(label string, sig *ui.Signal[float64], lo, hi float64, fmtFn func(float64) string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(label).Style(s.Width(54), s.FontSize(11), s.TextColor(DarkHUD.TextSecondary))
		ui.Slider(sig, lo, hi).Label("LUT Slider " + label).Style(s.Grow(1))
		ui.Text(func() string {
			return fmtFn(sig.Get())
		}).Style(MonoMetricStyle(11, DarkHUD.TextPrimary), s.Width(52), s.TextAlign(s.End))
	})
}

func renderZoomPopover(anchor ui.Element, open *ui.Signal[bool], state ui.Reader[HUDState], actions HUDActions) {
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Label("Studio Zoom Popover").Style(HUDPopoverPanelStyle(140))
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
						return s.Of(HUDPillStyle(active, DarkHUD.AccentCyan), s.Width(s.Fill), s.Height(26))
					})).Children(func() {
					ui.Text(lbl).Style(MonoMetricStyle(11.5, DarkHUD.TextPrimary))
				})
			}
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 10, EdgeMargin: 8})
}
