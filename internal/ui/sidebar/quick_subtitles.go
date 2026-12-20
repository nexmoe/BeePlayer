package sidebar

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type subColorPreset struct {
	label string
	mpv   string
	color s.Color
}

var subColorPresets = []subColorPreset{
	{label: "White", mpv: "1.0/1.0/1.0/1.0", color: s.RGB(255, 255, 255)},
	{label: "Yellow", mpv: "1.0/0.92/0.23/1.0", color: s.RGB(255, 235, 59)},
	{label: "Cyan", mpv: "0.0/0.9/1.0/1.0", color: s.RGB(0, 229, 255)},
	{label: "Green", mpv: "0.4/1.0/0.5/1.0", color: s.RGB(102, 255, 128)},
}

func (c *Controller) renderSubtitlesPane() {
	// 1. Primary Subtitle header + visibility toggle + IINA track selector card
	subVis := ui.NewSignal(c.snap.Peek().SubVisible)
	ui.Watch(func() bool { return c.snap.Get().SubVisible }, func(v, _ bool) {
		subVis.Set(v)
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(0, 2)).Children(func() {
		c.sectionHeader("Primary Subtitle", "captions-bubble")
		ui.Box().Style(s.Grow(1))
		ui.Switch(subVis, "").Label("Primary Subtitle Visibility").OnChange(func() {
			if c.core != nil {
				_ = c.core.SetSubVisible(subVis.Peek())
			}
		})
	})
	c.trackSelectorCard(
		"Primary Subtitle Track",
		func() []model.Track { return c.snap.Get().SubTracks },
		func() int { return c.snap.Get().SID },
		func(id int) {
			if c.core != nil {
				_ = c.core.SetTrack(model.TrackSub, id)
			}
		},
		3,
	)

	// 2. Secondary Subtitle header + visibility toggle + IINA track selector card
	secVis := ui.NewSignal(c.snap.Peek().SecondSubVisible)
	ui.Watch(func() bool { return c.snap.Get().SecondSubVisible }, func(v, _ bool) {
		secVis.Set(v)
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(2, 2, 0, 2)).Children(func() {
		c.sectionHeader("Secondary Subtitle", "captions-bubble")
		ui.Box().Style(s.Grow(1))
		ui.Switch(secVis, "").Label("Secondary Subtitle Visibility").OnChange(func() {
			if c.core != nil {
				_ = c.core.SetSecondSubVisible(secVis.Peek())
			}
		})
	})
	c.trackSelectorCard(
		"Secondary Subtitle Track",
		func() []model.Track { return c.snap.Get().SecondSubTracks },
		func() int { return c.snap.Get().SecondSID },
		func(id int) {
			if c.core != nil {
				_ = c.core.SetTrack(model.TrackSecondSub, id)
			}
		},
		2,
	)

	// 3. External & Online Subtitles actions
	c.sectionCard("", "", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			c.pillActionButton("Load External Subtitle…", func() {
				if c.actions.LoadExternalSubDialog != nil {
					c.actions.LoadExternalSubDialog(c.core)
				}
			}).Style(s.Width(s.Fill))
			c.pillActionButton("Search Online Subtitles…", func() {
				if c.actions.ShowOnlineSubChooser != nil {
					c.actions.ShowOnlineSubChooser(c.core)
				}
			}).Style(s.Width(s.Fill))
		})
	})

	// 4. Scale, Position, Delay
	c.sectionCard("Position, Scale & Delay", "clock-delay", func() {
		initScale := c.snap.Peek().SubScale
		if initScale <= 0 {
			initScale = 1.0
		}
		scaleSig := ui.NewSignal(initScale)
		ui.Watch(func() float64 { return c.snap.Get().SubScale }, func(v, _ float64) {
			if v > 0 {
				scaleSig.Set(v)
			}
		})
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("Scale").Style(s.Grow(1), s.FontSize(12), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}))
			ui.Text(func() string { return fmt.Sprintf("%.2fx", scaleSig.Get()) }).
				Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
					return s.TextColor(c.tokensTracked().textSecondary)
				}))
		})
		ui.Slider(scaleSig, 0.25, 4.0).Label("Subtitle Scale").Style(s.Width(s.Fill)).OnChange(func() {
			if c.core != nil {
				_ = c.core.SetSubScale(scaleSig.Peek())
			}
		})

		posSig := ui.NewSignal(c.snap.Peek().SubPos)
		ui.Watch(func() float64 { return c.snap.Get().SubPos }, func(v, _ float64) {
			posSig.Set(v)
		})
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("Position").Style(s.Grow(1), s.FontSize(12), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}))
			ui.Text(func() string { return fmt.Sprintf("%.0f%%", posSig.Get()) }).
				Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
					return s.TextColor(c.tokensTracked().textSecondary)
				}))
		})
		ui.Slider(posSig, 0, 150).Label("Subtitle Position").Style(s.Width(s.Fill)).OnChange(func() {
			if c.core != nil {
				_ = c.core.SetSubPos(posSig.Peek())
			}
		})

		c.cardHairline()

		delaySig := ui.NewSignal(c.snap.Peek().SubDelay)
		ui.Watch(func() float64 { return c.snap.Get().SubDelay }, func(v, _ float64) {
			delaySig.Set(v)
		})
		applyDelay := func() {
			v := math.Round(delaySig.Peek()*20) / 20
			delaySig.Set(v)
			if c.core != nil {
				_ = c.core.SetSubDelay(v)
			}
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text("Delay").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}))
			ui.Text(func() string { return fmt.Sprintf("%+.2fs", delaySig.Get()) }).
				Style(s.Grow(1), s.FontSize(11.5), s.Dynamic(func() s.Attr {
					return s.TextColor(c.tokensTracked().textSecondary)
				}))
			sidebarStepper(delaySig, -12, 12, 0.05, "Subtitle Delay Stepper", applyDelay)
			c.pillActionButton("Reset", func() {
				delaySig.Set(0)
				if c.core != nil {
					_ = c.core.SetSubDelay(0)
				}
			}).Style(s.Grow(0), s.Padding(0, 10))
		})
		ui.Slider(delaySig, -12, 12).Label("Subtitle Delay").Style(s.Width(s.Fill)).OnChange(applyDelay)
	})

	// 5. Text Encoding selector
	c.sectionCard("Text Encoding", "globe", func() {
		encs := subtitle.Encodings()
		codes := make([]string, 0, len(encs))
		nameByCode := make(map[string]string, len(encs))
		for _, e := range encs {
			codes = append(codes, e.Code)
			nameByCode[e.Code] = e.Name
		}
		initEnc := "auto"
		if c.cfg != nil {
			if v := c.cfg.String(config.KeyDefaultEncoding); v != "" {
				initEnc = v
			}
		}
		encSig := ui.NewSignal(initEnc)
		sidebarSelectNamed(encSig, func() []string { return codes }, func(code string) string {
			if name, ok := nameByCode[code]; ok {
				return name
			}
			return code
		}, "Subtitle Encoding", func() {
			code := encSig.Peek()
			if c.cfg != nil {
				_ = c.cfg.Set(config.KeyDefaultEncoding, code)
			}
			if c.core != nil {
				_ = c.core.SetSubEncoding(code)
			}
		}).Style(s.Width(s.Fill))
	})

	// 6. Quick Style Overrides (Text Size, Border, Color)
	c.sectionCard("Subtitle Style", "text-size", func() {
		initSize := 55.0
		initBorder := 3.0
		initColor := "1.0/1.0/1.0/1.0"
		if c.cfg != nil {
			if sz := c.cfg.Float(config.KeySubTextSize); sz > 0 {
				initSize = sz
			}
			initBorder = c.cfg.Float(config.KeySubBorderSize)
			if col := c.cfg.String(config.KeySubTextColorString); col != "" {
				initColor = col
			}
		}
		sizeSig := ui.NewSignal(initSize)
		borderSig := ui.NewSignal(initBorder)
		colorSig := ui.NewSignal(initColor)

		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("Text Size").Style(s.Grow(1), s.FontSize(12), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}))
			ui.Text(func() string { return fmt.Sprintf("%.0f pt", sizeSig.Get()) }).
				Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
					return s.TextColor(c.tokensTracked().textSecondary)
				}))
		})
		ui.Slider(sizeSig, 16, 120).Label("Subtitle Text Size").Style(s.Width(s.Fill)).OnChange(func() {
			v := math.Round(sizeSig.Peek())
			if c.cfg != nil {
				_ = c.cfg.Set(config.KeySubTextSize, v)
			}
			if c.core != nil && c.core.MPV != nil {
				_ = c.core.MPV.SetDouble("sub-font-size", v)
			}
		})

		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("Border Size").Style(s.Grow(1), s.FontSize(12), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}))
			ui.Text(func() string { return fmt.Sprintf("%.1f", borderSig.Get()) }).
				Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
					return s.TextColor(c.tokensTracked().textSecondary)
				}))
		})
		ui.Slider(borderSig, 0, 10).Label("Subtitle Border Size").Style(s.Width(s.Fill)).OnChange(func() {
			v := math.Round(borderSig.Peek()*2) / 2
			if c.cfg != nil {
				_ = c.cfg.Set(config.KeySubBorderSize, v)
			}
			if c.core != nil && c.core.MPV != nil {
				_ = c.core.MPV.SetDouble("sub-border-size", v)
			}
		})

		c.cardHairline()

		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Color").Style(s.Grow(1), s.FontSize(12), s.Dynamic(func() s.Attr {
				return s.TextColor(c.tokensTracked().textPrimary)
			}))
			for _, preset := range subColorPresets {
				p := preset
				ui.ButtonBase().
					Label("Subtitle Color " + p.label).
					Tooltip(p.label).
					Style(
						s.Width(20),
						s.Height(20),
						s.Radius(10),
						s.Background(p.color),
						s.Cursor(s.CursorPointer),
						ui.Animate(controlPressTransition),
						s.Hover(s.Scale(1.12)),
						s.Pressed(s.Scale(0.92)),
						s.Dynamic(func() s.Attr {
							tk := c.tokensTracked()
							if colorSig.Get() == p.mpv {
								return s.Of(s.BorderWidth(2), s.BorderColor(tk.accent))
							}
							return s.Of(s.BorderWidth(1), s.BorderColor(tk.cardBorder))
						}),
					).
					OnClick(func() {
						colorSig.Set(p.mpv)
						if c.cfg != nil {
							_ = c.cfg.Set(config.KeySubTextColorString, p.mpv)
						}
						if c.core != nil && c.core.MPV != nil {
							_ = c.core.MPV.SetString("sub-color", p.mpv)
						}
					})
			}
		})
	})
}
