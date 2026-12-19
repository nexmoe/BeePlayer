package sidebar

import (
	"fmt"
	"math"
	"strconv"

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
	// 1. Primary & Secondary Subtitle Track selectors + visibility toggles
	c.sectionCard("Primary Subtitle", "subtitles", func() {
		subVis := ui.NewSignal(c.snap.Peek().SubVisible)
		ui.Watch(func() bool { return c.snap.Get().SubVisible }, func(v, _ bool) {
			subVis.Set(v)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Show Primary").Style(s.Grow(1), s.FontSize(12))
			ui.Switch(subVis, "").Label("Primary Subtitle Visibility").OnChange(func() {
				if c.core != nil {
					_ = c.core.SetSubVisible(subVis.Peek())
				}
			})
		})

		selectedSub := ui.NewSignal(strconv.Itoa(c.snap.Peek().SID))
		ui.Watch(func() int { return c.snap.Get().SID }, func(id, _ int) {
			selectedSub.Set(strconv.Itoa(id))
		})
		subOptions := ui.NewMemoFunc(func() []string {
			tracks := c.snap.Get().SubTracks
			out := make([]string, 0, len(tracks)+1)
			out = append(out, "0")
			for _, t := range tracks {
				out = append(out, strconv.Itoa(t.ID))
			}
			return out
		}, nil)
		subLabel := func(idStr string) string {
			id, _ := strconv.Atoi(idStr)
			if id <= 0 {
				return "<None>"
			}
			for _, t := range c.snap.Peek().SubTracks {
				if t.ID == id {
					return t.ReadableTitle()
				}
			}
			return fmt.Sprintf("Subtitle #%d", id)
		}
		ui.SelectNamed(selectedSub, subOptions, subLabel).
			Label("Primary Subtitle Track").
			Style(s.Width(s.Fill)).
			OnChange(func() {
				id, _ := strconv.Atoi(selectedSub.Peek())
				if c.core != nil {
					_ = c.core.SetTrack(model.TrackSub, id)
				}
			})
	})

	c.sectionCard("Secondary Subtitle", "subtitles", func() {
		secVis := ui.NewSignal(c.snap.Peek().SecondSubVisible)
		ui.Watch(func() bool { return c.snap.Get().SecondSubVisible }, func(v, _ bool) {
			secVis.Set(v)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Show Secondary").Style(s.Grow(1), s.FontSize(12))
			ui.Switch(secVis, "").Label("Secondary Subtitle Visibility").OnChange(func() {
				if c.core != nil {
					_ = c.core.SetSecondSubVisible(secVis.Peek())
				}
			})
		})

		selectedSec := ui.NewSignal(strconv.Itoa(c.snap.Peek().SecondSID))
		ui.Watch(func() int { return c.snap.Get().SecondSID }, func(id, _ int) {
			selectedSec.Set(strconv.Itoa(id))
		})
		secOptions := ui.NewMemoFunc(func() []string {
			tracks := c.snap.Get().SecondSubTracks
			out := make([]string, 0, len(tracks)+1)
			out = append(out, "0")
			for _, t := range tracks {
				out = append(out, strconv.Itoa(t.ID))
			}
			return out
		}, nil)
		secLabel := func(idStr string) string {
			id, _ := strconv.Atoi(idStr)
			if id <= 0 {
				return "<None>"
			}
			for _, t := range c.snap.Peek().SecondSubTracks {
				if t.ID == id {
					return t.ReadableTitle()
				}
			}
			return fmt.Sprintf("Subtitle #%d", id)
		}
		ui.SelectNamed(selectedSec, secOptions, secLabel).
			Label("Secondary Subtitle Track").
			Style(s.Width(s.Fill)).
			OnChange(func() {
				id, _ := strconv.Atoi(selectedSec.Peek())
				if c.core != nil {
					_ = c.core.SetTrack(model.TrackSecondSub, id)
				}
			})
	})

	// 2. External & Online Subtitles actions
	c.sectionCard("External Subtitles", "search", func() {
		ui.Button("Load External Subtitle…").
			Style(s.Width(s.Fill)).
			OnClick(func() {
				if c.actions.LoadExternalSubDialog != nil {
					c.actions.LoadExternalSubDialog(c.core)
				}
			})
		ui.Button("Search Online Subtitles…").
			Style(s.Width(s.Fill)).
			OnClick(func() {
				if c.actions.ShowOnlineSubChooser != nil {
					c.actions.ShowOnlineSubChooser(c.core)
				}
			})
	})

	// 3. Scale, Position, Delay
	c.sectionCard("Position, Scale & Delay", "subtitles", func() {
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
			ui.Text("Scale").Style(s.Grow(1), s.FontSize(12))
			ui.Text(func() string { return fmt.Sprintf("%.2fx", scaleSig.Get()) }).
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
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
			ui.Text("Position").Style(s.Grow(1), s.FontSize(12))
			ui.Text(func() string { return fmt.Sprintf("%.0f%%", posSig.Get()) }).
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		})
		ui.Slider(posSig, 0, 150).Label("Subtitle Position").Style(s.Width(s.Fill)).OnChange(func() {
			if c.core != nil {
				_ = c.core.SetSubPos(posSig.Peek())
			}
		})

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
			ui.Text("Delay").Style(s.FontSize(12))
			ui.Text(func() string { return fmt.Sprintf("%+.2fs", delaySig.Get()) }).
				Style(s.Grow(1), s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			ui.Stepper(delaySig, -12, 12, 0.05).Label("Subtitle Delay Stepper").OnChange(applyDelay)
			ui.Button("Reset").OnClick(func() {
				delaySig.Set(0)
				if c.core != nil {
					_ = c.core.SetSubDelay(0)
				}
			})
		})
		ui.Slider(delaySig, -12, 12).Label("Subtitle Delay").Style(s.Width(s.Fill)).OnChange(applyDelay)
	})

	// 4. Text Encoding selector
	c.sectionCard("Text Encoding", "subtitles", func() {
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
		ui.SelectNamed(encSig, codes, func(code string) string {
			if name, ok := nameByCode[code]; ok {
				return name
			}
			return code
		}).Label("Subtitle Encoding").Style(s.Width(s.Fill)).OnChange(func() {
			code := encSig.Peek()
			if c.cfg != nil {
				_ = c.cfg.Set(config.KeyDefaultEncoding, code)
			}
			if c.core != nil {
				_ = c.core.SetSubEncoding(code)
			}
		})
	})

	// 5. Quick Style Overrides (Text Size, Color, Border)
	c.sectionCard("Quick Style", "subtitles", func() {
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
			ui.Text("Text Size").Style(s.Grow(1), s.FontSize(12))
			ui.Text(func() string { return fmt.Sprintf("%.0f pt", sizeSig.Get()) }).
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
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
			ui.Text("Border Size").Style(s.Grow(1), s.FontSize(12))
			ui.Text(func() string { return fmt.Sprintf("%.1f", borderSig.Get()) }).
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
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

		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Color").Style(s.Grow(1), s.FontSize(12))
			for _, preset := range subColorPresets {
				p := preset
				ui.ButtonBase().
					Label("Subtitle Color " + p.label).
					Tooltip(p.label).
					Style(s.Dynamic(func() s.Attr {
						bw := float32(1)
						bc := s.Palette.BorderStrong
						if colorSig.Get() == p.mpv {
							bw = 2
							bc = s.Palette.Accent
						}
						return s.Of(
							s.Width(20),
							s.Height(20),
							s.Radius(10),
							s.Background(p.color),
							s.BorderWidth(bw),
							s.BorderColor(bc),
						)
					})).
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
