package sidebar

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// VideoAspectPresets matches IINA 1.5+'s aspect ratio quick-settings presets.
var VideoAspectPresets = []string{"Default", "4:3", "16:9", "16:10", "21:9", "5:4"}

// VideoCropPresets matches IINA 1.5+'s crop ratio quick-settings presets.
var VideoCropPresets = []string{"None", "4:3", "16:9", "16:10", "21:9", "5:4"}

// VideoRotationAngles lists IINA's 90-degree rotation stops.
var VideoRotationAngles = []int{0, 90, 180, 270}

func (c *Controller) renderVideoPane() {
	// 1. Video Track selector card (exact IINA 1.5+ list with 3x14 blue selection bar + 1px hairlines)
	c.trackSelectorCard(
		"Video Track",
		func() []model.Track { return c.snap.Get().VideoTracks },
		func() int { return c.snap.Get().VID },
		func(id int) {
			if c.core != nil {
				_ = c.core.SetTrack(model.TrackVideo, id)
			}
		},
		4,
	)

	// 2. Geometry card: Aspect Ratio + Crop + Rotation (grouped inside one translucent card like IINA 1.5+)
	c.sectionCard("", "", func() {
		// Aspect Ratio
		c.sectionHeader("Aspect Ratio", "aspectratio")
		c.connectedSegmented(
			"Aspect Ratio",
			VideoAspectPresets,
			func() int {
				cur := c.snap.Get().Aspect
				if cur == "" || cur == "-1" || cur == "Default" {
					return 0
				}
				for i, p := range VideoAspectPresets {
					if i > 0 && cur == p {
						return i
					}
				}
				return -1
			},
			func(idx int) {
				if c.core == nil || idx < 0 || idx >= len(VideoAspectPresets) {
					return
				}
				val := VideoAspectPresets[idx]
				if val == "Default" {
					val = "-1"
				}
				_ = c.core.SetAspect(val)
			},
			true,
		)

		customAspect := ui.NewSignal("")
		applyCustom := func() {
			raw := strings.TrimSpace(customAspect.Peek())
			if raw == "" || c.core == nil {
				return
			}
			if _, ok := model.ParseAspect(raw); ok {
				_ = c.core.SetAspect(raw)
			}
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.TextInput(customAspect).
				Placeholder("Custom (e.g. 2.35:1)").
				OnSubmit(applyCustom).
				Label("Custom Aspect Ratio").
				Style(s.Grow(1), sidebarInputStyle())
			c.pillActionButton("Apply", applyCustom).Style(s.Grow(0), s.Padding(0, 12))
		})

		// Crop
		ui.Box().Style(s.Height(2))
		c.sectionHeader("Crop", "crop")
		c.connectedSegmented(
			"Crop",
			VideoCropPresets,
			func() int {
				cur := c.snap.Get().Crop
				if cur == "" || cur == "None" {
					return 0
				}
				for i, p := range VideoCropPresets {
					if i > 0 && cur == p {
						return i
					}
				}
				return -1
			},
			func(idx int) {
				if c.core == nil || idx < 0 || idx >= len(VideoCropPresets) {
					return
				}
				val := VideoCropPresets[idx]
				if val == "None" {
					val = ""
				}
				_ = c.core.SetCrop(val)
			},
			true,
		)
		c.pillActionButton("Interactive Crop", func() {
			if c.actions.EnterInteractiveCrop != nil {
				c.actions.EnterInteractiveCrop(c.core)
			}
		}).Style(s.Width(s.Fill))

		// Rotation & Flip
		ui.Box().Style(s.Height(2))
		c.sectionHeader("Rotation", "rotate")
		rotLabels := make([]string, len(VideoRotationAngles))
		for i, deg := range VideoRotationAngles {
			rotLabels[i] = fmt.Sprintf("%d°", deg)
		}
		c.connectedSegmented(
			"Rotation",
			rotLabels,
			func() int {
				cur := c.snap.Get().Rotation
				for i, deg := range VideoRotationAngles {
					if cur == deg {
						return i
					}
				}
				return -1
			},
			func(idx int) {
				if c.core != nil && idx >= 0 && idx < len(VideoRotationAngles) {
					_ = c.core.SetRotation(VideoRotationAngles[idx])
				}
			},
			false,
		)

		ui.Row().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
			c.pillActionButton("Flip Horizontal", func() {
				if c.core != nil {
					_ = c.core.ToggleFlipHorizontal()
				}
			})
			c.pillActionButton("Flip Vertical", func() {
				if c.core != nil {
					_ = c.core.ToggleFlipVertical()
				}
			})
		})
	})

	// 3. Hardware Decoding & Deinterlace switches
	c.sectionCard("", "", func() {
		hwdecOn := ui.NewSignal(c.snap.Peek().HWDec != "no")
		ui.Watch(func() string { return c.snap.Get().HWDec }, func(v, _ string) {
			hwdecOn.Set(v != "no")
		})
		c.switchRow("Hardware Decoding", "cpu", hwdecOn, func() {
			if c.core != nil {
				_ = c.core.ToggleHardwareDecoding()
			}
		})

		c.cardHairline()

		deint := ui.NewSignal(c.snap.Peek().Deinterlace)
		ui.Watch(func() bool { return c.snap.Get().Deinterlace }, func(v, _ bool) {
			deint.Set(v)
		})
		c.switchRow("Deinterlace", "deinterlace", deint, func() {
			if c.core != nil {
				_ = c.core.ToggleDeinterlace()
			}
		})
	})

	// 4. 5 Video Equalizer sliders (-100..100) + Reset
	c.sectionCard("Equalizer", "sliders", func() {
		initEQ := c.snap.Peek().VideoEQ
		contrast := ui.NewSignal(float64(initEQ.Contrast))
		brightness := ui.NewSignal(float64(initEQ.Brightness))
		saturation := ui.NewSignal(float64(initEQ.Saturation))
		gamma := ui.NewSignal(float64(initEQ.Gamma))
		hue := ui.NewSignal(float64(initEQ.Hue))

		ui.Watch(func() model.VideoEQ { return c.snap.Get().VideoEQ }, func(eq, _ model.VideoEQ) {
			contrast.Set(float64(eq.Contrast))
			brightness.Set(float64(eq.Brightness))
			saturation.Set(float64(eq.Saturation))
			gamma.Set(float64(eq.Gamma))
			hue.Set(float64(eq.Hue))
		})

		applyEQ := func() {
			if c.core == nil {
				return
			}
			_ = c.core.SetVideoEQ(model.VideoEQ{
				Contrast:   int(math.Round(contrast.Peek())),
				Brightness: int(math.Round(brightness.Peek())),
				Saturation: int(math.Round(saturation.Peek())),
				Gamma:      int(math.Round(gamma.Peek())),
				Hue:        int(math.Round(hue.Peek())),
			})
		}

		eqRow := func(label string, sig *ui.Signal[float64]) {
			ui.Column().Style(s.Gap(3), s.Align(s.Stretch)).Children(func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Grow(1), s.FontSize(12), s.Dynamic(func() s.Attr {
						return s.TextColor(c.tokensTracked().textPrimary)
					}))
					ui.Text(func() string {
						return fmt.Sprintf("%d", int(math.Round(sig.Get())))
					}).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
						return s.TextColor(c.tokensTracked().textSecondary)
					}))
				})
				ui.Slider(sig, -100, 100).Label(label).Style(s.Width(s.Fill)).OnChange(applyEQ)
			})
		}

		eqRow("Contrast", contrast)
		eqRow("Brightness", brightness)
		eqRow("Saturation", saturation)
		eqRow("Gamma", gamma)
		eqRow("Hue", hue)

		ui.Row().Style(s.Justify(s.End)).Children(func() {
			c.pillActionButton("Reset Equalizer", func() {
				contrast.Set(0)
				brightness.Set(0)
				saturation.Set(0)
				gamma.Set(0)
				hue.Set(0)
				if c.core != nil {
					_ = c.core.ResetVideoEQ()
				}
			}).Style(s.Grow(0), s.Padding(0, 12))
		})
	})
}
