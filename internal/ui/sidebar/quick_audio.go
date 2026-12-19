package sidebar

import (
	"fmt"
	"math"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// AudioEQPreset pairs a human-friendly preset name with its 10-band dB gains.
type AudioEQPreset struct {
	Name  string
	Gains [10]float64
}

// AudioEQPresets provides IINA's standard equalizer curves (31.25Hz..16kHz).
var AudioEQPresets = []AudioEQPreset{
	{Name: "Flat", Gains: [10]float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}},
	{Name: "Rock", Gains: [10]float64{5, 4, 3, 1.5, -0.5, -1, 0.5, 2.5, 3.5, 4.5}},
	{Name: "Pop", Gains: [10]float64{-1.5, -1, 0, 2, 4, 4, 2, 0, -1, -1.5}},
	{Name: "Classical", Gains: [10]float64{4.75, 3.75, 3, 2.5, -1.5, -1.5, 0, 2.25, 3.25, 3.75}},
	{Name: "Jazz", Gains: [10]float64{4, 3, 1.5, 2.25, -1.5, -1.5, 0, 1.5, 3, 3.75}},
	{Name: "Bass Boost", Gains: [10]float64{5.5, 4.25, 3.5, 2.5, 1.25, 0, 0, 0, 0, 0}},
	{Name: "Vocal", Gains: [10]float64{-1.5, -3, -3, 1.5, 3.75, 3.75, 3, 1.5, 0, -1.5}},
}

var audioEQFreqLabels = [10]string{"31", "62", "125", "250", "500", "1k", "2k", "4k", "8k", "16k"}

func (c *Controller) renderAudioPane() {
	// 1. Audio Track selector + Load External Audio
	c.sectionCard("Audio Track", "audio", func() {
		selectedTrack := ui.NewSignal(strconv.Itoa(c.snap.Peek().AID))
		ui.Watch(func() int { return c.snap.Get().AID }, func(aid, _ int) {
			selectedTrack.Set(strconv.Itoa(aid))
		})

		options := ui.NewMemoFunc(func() []string {
			tracks := c.snap.Get().AudioTracks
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
			for _, t := range c.snap.Peek().AudioTracks {
				if t.ID == id {
					return t.ReadableTitle()
				}
			}
			return fmt.Sprintf("Track #%d", id)
		}

		ui.SelectNamed(selectedTrack, options, labelFor).
			Label("Audio Track").
			Style(s.Width(s.Fill)).
			OnChange(func() {
				id, _ := strconv.Atoi(selectedTrack.Peek())
				if c.core != nil {
					_ = c.core.SetTrack(model.TrackAudio, id)
				}
			})

		ui.Button("Load External Audio…").
			Style(s.Width(s.Fill)).
			OnClick(func() {
				if c.actions.LoadExternalAudDialog != nil {
					c.actions.LoadExternalAudDialog(c.core)
				}
			})
	})

	// 2. Audio Output Device dropdown
	c.sectionCard("Audio Device", "volume", func() {
		initDev := c.snap.Peek().CurrentAudioDevice
		if initDev == "" {
			initDev = "auto"
		}
		selectedDev := ui.NewSignal(initDev)
		ui.Watch(func() string { return c.snap.Get().CurrentAudioDevice }, func(dev, _ string) {
			if dev == "" {
				dev = "auto"
			}
			selectedDev.Set(dev)
		})

		devOptions := ui.NewMemoFunc(func() []string {
			devs := c.snap.Get().AudioDevices
			if len(devs) == 0 {
				return []string{"auto"}
			}
			out := make([]string, 0, len(devs))
			for _, d := range devs {
				out = append(out, d.Name)
			}
			return out
		}, nil)

		devLabel := func(name string) string {
			for _, d := range c.snap.Peek().AudioDevices {
				if d.Name == name {
					if d.Desc != "" {
						return d.Desc
					}
					return d.Name
				}
			}
			if name == "auto" {
				return "Autoselect device"
			}
			return name
		}

		ui.SelectNamed(selectedDev, devOptions, devLabel).
			Label("Audio Output Device").
			Style(s.Width(s.Fill)).
			OnChange(func() {
				if c.core != nil {
					_ = c.core.SetAudioDevice(selectedDev.Peek())
				}
			})
	})

	// 3. Volume slider + Mute
	c.sectionCard("Volume", "volume", func() {
		maxVol := 100.0
		if c.cfg != nil {
			if mv := c.cfg.Int(config.KeyMaxVolume); mv > 0 {
				maxVol = float64(mv)
			}
		}
		volSig := ui.NewSignal(c.snap.Peek().Volume)
		ui.Watch(func() float64 { return c.snap.Get().Volume }, func(v, _ float64) {
			volSig.Set(v)
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.ButtonBase().
				Label("Toggle Mute").
				Style(s.Padding(5), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover))).
				OnClick(func() {
					if c.core != nil {
						_ = c.core.ToggleMute()
					}
				}).
				Children(func() {
					ui.Dynamic(func() {
						name := "volume"
						if c.snap.Get().Muted {
							name = "volume-mute"
						}
						ui.Icon(theme.Icon(name)).Style(s.Width(16), s.Height(16))
					})
				})

			ui.Slider(volSig, 0, maxVol).
				Label("Volume").
				Style(s.Grow(1)).
				OnChange(func() {
					if c.core != nil {
						_ = c.core.SetVolume(volSig.Peek())
					}
				})

			ui.Text(func() string {
				return fmt.Sprintf("%.0f%%", volSig.Get())
			}).Style(s.Width(40), s.TextAlign(s.End), s.FontSize(11.5))
		})
	})

	// 4. Audio Delay (-12s..+12s) + Reset
	c.sectionCard("Audio Delay", "settings", func() {
		delaySig := ui.NewSignal(c.snap.Peek().AudioDelay)
		ui.Watch(func() float64 { return c.snap.Get().AudioDelay }, func(d, _ float64) {
			delaySig.Set(d)
		})

		applyDelay := func() {
			v := math.Round(delaySig.Peek()*20) / 20
			delaySig.Set(v)
			if c.core != nil {
				_ = c.core.SetAudioDelay(v)
			}
		}

		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("%+.2fs", delaySig.Get())
			}).Style(s.Grow(1), s.FontSize(12))
			ui.Stepper(delaySig, -12, 12, 0.05).Label("Audio Delay Stepper").OnChange(applyDelay)
			ui.Button("Reset").OnClick(func() {
				delaySig.Set(0)
				if c.core != nil {
					_ = c.core.SetAudioDelay(0)
				}
			})
		})
		ui.Slider(delaySig, -12, 12).
			Label("Audio Delay").
			Style(s.Width(s.Fill)).
			OnChange(applyDelay)
	})

	// 5. 10-Band Audio Equalizer (-12..+12 dB) + Presets + Reset
	c.sectionCard("Audio Equalizer", "audio", func() {
		initEQ := c.snap.Peek().AudioEQ
		presetName := initEQ.Preset
		if presetName == "" {
			presetName = "Flat"
		}
		presetSig := ui.NewSignal(presetName)
		var bandSigs [10]*ui.Signal[float64]
		for i := range bandSigs {
			bandSigs[i] = ui.NewSignal(initEQ.Gains[i])
		}

		ui.Watch(func() model.AudioEQ { return c.snap.Get().AudioEQ }, func(eq, _ model.AudioEQ) {
			if eq.Preset != "" {
				presetSig.Set(eq.Preset)
			}
			for i := range bandSigs {
				bandSigs[i].Set(eq.Gains[i])
			}
		})

		presetNames := make([]string, len(AudioEQPresets))
		for i, p := range AudioEQPresets {
			presetNames[i] = p.Name
		}

		applyBands := func(preset string) {
			var eq model.AudioEQ
			eq.Preset = preset
			for i := range bandSigs {
				eq.Gains[i] = math.Round(bandSigs[i].Peek()*4) / 4
			}
			if c.core != nil {
				_ = c.core.SetAudioEQ(eq)
			}
		}

		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Select(presetSig, presetNames).
				Label("Audio EQ Preset").
				Style(s.Grow(1)).
				OnChange(func() {
					chosen := presetSig.Peek()
					for _, p := range AudioEQPresets {
						if p.Name == chosen {
							for i := range bandSigs {
								bandSigs[i].Set(p.Gains[i])
							}
							applyBands(p.Name)
							return
						}
					}
				})
			ui.Button("Reset").OnClick(func() {
				presetSig.Set("Flat")
				for i := range bandSigs {
					bandSigs[i].Set(0)
				}
				if c.core != nil {
					_ = c.core.ResetAudioEQ()
				}
			})
		})

		// 10 vertical band sliders
		ui.Row().Style(s.Gap(3), s.Justify(s.SpaceBetween), s.Align(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			for i := 0; i < 10; i++ {
				idx := i
				band := bandSigs[idx]
				freqLabel := audioEQFreqLabels[idx]
				ui.Column().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.SliderBase(band, -12.0, 12.0, ui.SliderOptions{
						Orientation: ui.Vertical,
						Step:        0.5,
					}).
						Label(fmt.Sprintf("EQ %sHz", freqLabel)).
						Style(s.Width(18), s.Height(96)).
						Draw(func(p *ui.Painter, r ui.Rect) {
							val := band.Get()
							trackX := r.X + r.W/2 - 2
							p.Fill(ui.Rect{X: trackX, Y: r.Y + 4, W: 4, H: r.H - 8}, s.Palette.Border, 2)
							norm := float32((val + 12.0) / 24.0)
							thumbY := r.Y + r.H - 6 - norm*(r.H-12)
							midY := r.Y + r.H/2
							fillY := min(midY, thumbY)
							fillH := max(midY, thumbY) - fillY
							p.Fill(ui.Rect{X: trackX, Y: fillY, W: 4, H: fillH}, s.Palette.Accent, 2)
							p.Fill(ui.Rect{X: r.X + r.W/2 - 5, Y: thumbY - 5, W: 10, H: 10}, s.Palette.Text, 5)
						}).
						OnChange(func() {
							presetSig.Set("Custom")
							applyBands("Custom")
						})
					ui.Text(freqLabel).Style(s.FontSize(9.5), s.TextColor(s.Palette.TextMuted))
				})
			}
		})
	})
}
