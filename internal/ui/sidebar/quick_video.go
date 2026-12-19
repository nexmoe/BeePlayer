package sidebar

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// VideoAspectPresets matches IINA's standard aspect ratio quick-settings presets.
var VideoAspectPresets = []string{"Default", "4:3", "16:9", "16:10", "2.35:1"}

// VideoCropPresets matches IINA's crop ratio quick-settings presets.
var VideoCropPresets = []string{"None", "4:3", "16:9", "16:10", "1:1", "2.35:1"}

// VideoRotationAngles lists IINA's 90-degree rotation stops.
var VideoRotationAngles = []int{0, 90, 180, 270}

func (c *Controller) renderVideoPane() {
	// 1. Video Track selector
	c.sectionCard("Video Track", "video", func() {
		selectedTrack := ui.NewSignal(strconv.Itoa(c.snap.Peek().VID))
		ui.Watch(func() int { return c.snap.Get().VID }, func(vid, _ int) {
			selectedTrack.Set(strconv.Itoa(vid))
		})

		options := ui.NewMemoFunc(func() []string {
			tracks := c.snap.Get().VideoTracks
			out := make([]string, 0, len(tracks)+1)
			out = append(out, "0")
			for _, t := range tracks {
				out = append(out, strconv.Itoa(t.ID))
			}
			return out
		}, nil)

		labelFor := func(idStr string) string {
			id, _ := strconv.Atoi(idStr)
			if id <= 0 {
				return "<None>"
			}
			for _, t := range c.snap.Peek().VideoTracks {
				if t.ID == id {
					return t.ReadableTitle()
				}
			}
			return fmt.Sprintf("Track #%d", id)
		}

		ui.SelectNamed(selectedTrack, options, labelFor).
			Label("Video Track").
			Style(s.Width(s.Fill)).
			OnChange(func() {
				id, _ := strconv.Atoi(selectedTrack.Peek())
				if c.core != nil {
					_ = c.core.SetTrack(model.TrackVideo, id)
				}
			})
	})

	// 2. Aspect Ratio presets + Custom input
	c.sectionCard("Aspect Ratio", "video", func() {
		ui.Row().Style(s.Gap(4), s.Wrap(true)).Children(func() {
			for _, preset := range VideoAspectPresets {
				p := preset
				c.presetButton(p, func() bool {
					cur := c.snap.Get().Aspect
					if p == "Default" {
						return cur == "" || cur == "-1" || cur == "Default"
					}
					return cur == p
				}, func() {
					if c.core != nil {
						val := p
						if p == "Default" {
							val = "-1"
						}
						_ = c.core.SetAspect(val)
					}
				})
			}
		})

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
				Placeholder("Custom (e.g. 21:9)").
				OnSubmit(applyCustom).
				Label("Custom Aspect Ratio").
				Style(s.Grow(1))
			ui.Button("Apply").OnClick(applyCustom)
		})
	})

	// 3. Crop presets + Interactive Crop button
	c.sectionCard("Crop", "crop", func() {
		ui.Row().Style(s.Gap(4), s.Wrap(true)).Children(func() {
			for _, preset := range VideoCropPresets {
				p := preset
				c.presetButton(p, func() bool {
					cur := c.snap.Get().Crop
					if p == "None" {
						return cur == "" || cur == "None"
					}
					return cur == p
				}, func() {
					if c.core != nil {
						val := p
						if p == "None" {
							val = ""
						}
						_ = c.core.SetCrop(val)
					}
				})
			}
		})

		ui.Button("Interactive Crop").
			Label("Interactive Crop").
			Style(s.Width(s.Fill)).
			OnClick(func() {
				if c.actions.EnterInteractiveCrop != nil {
					c.actions.EnterInteractiveCrop(c.core)
				}
			})
	})

	// 4. Rotation & Flip
	c.sectionCard("Rotation & Flip", "settings", func() {
		ui.Row().Style(s.Gap(4)).Children(func() {
			for _, deg := range VideoRotationAngles {
				angle := deg
				label := fmt.Sprintf("%d°", angle)
				c.presetButton(label, func() bool {
					return c.snap.Get().Rotation == angle
				}, func() {
					if c.core != nil {
						_ = c.core.SetRotation(angle)
					}
				})
			}
		})

		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Button("Flip Horizontal").
				Style(s.Grow(1)).
				OnClick(func() {
					if c.core != nil {
						_ = c.core.ToggleFlipHorizontal()
					}
				})
			ui.Button("Flip Vertical").
				Style(s.Grow(1)).
				OnClick(func() {
					if c.core != nil {
						_ = c.core.ToggleFlipVertical()
					}
				})
		})
	})

	// 5. Deinterlace & Hardware Decoding switches
	c.sectionCard("Decoding", "settings", func() {
		deint := ui.NewSignal(c.snap.Peek().Deinterlace)
		ui.Watch(func() bool { return c.snap.Get().Deinterlace }, func(v, _ bool) {
			deint.Set(v)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Deinterlace").Style(s.Grow(1), s.FontSize(12.5))
			ui.Switch(deint, "").Label("Deinterlace").OnChange(func() {
				if c.core != nil {
					_ = c.core.ToggleDeinterlace()
				}
			})
		})

		hwdecOn := ui.NewSignal(c.snap.Peek().HWDec != "no")
		ui.Watch(func() string { return c.snap.Get().HWDec }, func(v, _ string) {
			hwdecOn.Set(v != "no")
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Hardware Decoding").Style(s.Grow(1), s.FontSize(12.5))
			ui.Switch(hwdecOn, "").Label("Hardware Decoding").OnChange(func() {
				if c.core != nil {
					_ = c.core.ToggleHardwareDecoding()
				}
			})
		})
	})

	// 6. 5 Video Equalizer sliders (-100..100) + Reset
	c.sectionCard("Equalizer", "video", func() {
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
			ui.Column().Style(s.Gap(2), s.Align(s.Stretch)).Children(func() {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Grow(1), s.FontSize(12))
					ui.Text(func() string {
						return fmt.Sprintf("%d", int(math.Round(sig.Get())))
					}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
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
			ui.Button("Reset Equalizer").OnClick(func() {
				contrast.Set(0)
				brightness.Set(0)
				saturation.Set(0)
				gamma.Set(0)
				hue.Set(0)
				if c.core != nil {
					_ = c.core.ResetVideoEQ()
				}
			})
		})
	})
}
