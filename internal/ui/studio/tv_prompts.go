package studio

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
)

const (
	tvReferenceWidth  float32 = 1440
	tvReferenceHeight         = tvReferenceWidth * 9 / 16
)

// BindTVZoom keeps the viewing angle of the entire UI consistent on HD and
// UHD TVs. Work in window DIPs so the zoom never compounds on a resize.
func BindTVZoom(active func() bool) {
	c := ui.Current()
	var desktopZoom float32
	ui.Effect(func() {
		if !active() {
			if desktopZoom > 0 {
				c.SetZoom(desktopZoom)
				desktopZoom = 0
			}
			return
		}
		size, z := c.Size().Get(), c.Zoom()
		if desktopZoom == 0 {
			desktopZoom = z
		}
		// A 1440 × 810 layout leaves extra shelf space relative to HD.
		// Allow downscaling too, e.g. a 720p handheld or a HiDPI TV.
		if size.Width <= 0 || size.Height <= 0 {
			return
		}
		scale := min(size.Width*z/tvReferenceWidth, size.Height*z/tvReferenceHeight)
		// Quantize away fractional rounding noise in the zoomed window size.
		target := float32(math.Round(float64(scale*64))) / 64
		if z != target {
			c.SetZoom(target)
		}
	})
}

// TVButtonSwap tracks the same preference as the controller input manager.
func TVButtonSwap(cfg *config.Store) func() bool {
	if cfg == nil {
		return func() bool { return false }
	}
	c := ui.Current()
	value := ui.NewSignal(cfg.Bool(config.KeyTVSwapConfirmBack))
	ui.OnCleanup(cfg.Subscribe(config.KeyTVSwapConfirmBack, func(_ config.Key, v any) {
		c.Post(func() { value.Set(v.(bool)) })
	}))
	return value.Get
}

// TVPrompt groups a button or pair of shoulder buttons under a single action label.
// Key, when non-empty, overrides the resolved gamepad.ButtonLabel (used for
// platform-specific keyboard shortcuts without a 1:1 controller action).
type TVPrompt struct {
	Action gamepad.Action
	Pair   gamepad.Action
	Key    string
	Label  string
}

// TVPromptItemGap is the horizontal spacing between prompt items and should be
// shared by any container Row wrapping RenderTVPrompts / RenderTVPromptsOn.
const TVPromptItemGap float32 = 18

var tvSymbols = map[string]*ui.SVG{
	"×":       tvSymbol("M6 6L18 18M6 18L18 6"),
	"○":       tvSymbol("M21 12a9 9 0 1 1-18 0a9 9 0 1 1 18 0"),
	"□":       tvSymbol("M4.5 4.5H19.5V19.5H4.5Z"),
	"△":       tvSymbol("M12 3.5L21.5 19.5H2.5Z"),
	"BACK":    tvSymbol("M9 5L4 10L9 15M5 10H15a5.5 5.5 0 0 1 0 11H10"),
	"Menu":    tvSymbol("M5 7H19M5 12H19M5 17H19"),
	"MENU":    tvSymbol("M5 7H19M5 12H19M5 17H19"),
	"Options": tvSymbol("M5 7H19M5 12H19M5 17H19"),
	"←":       tvSymbol("M4 12H20M11 5L4 12L11 19"),
	"→":       tvSymbol("M4 12H20M13 5L20 12L13 19"),
	"◀":       tvSymbol("M12 5L3 12L12 19ZM21 5L12 12L21 19Z"),
	"▶":       tvSymbol("M3 5L12 12L3 19ZM12 5L21 12L12 19Z"),
	"+":       tvSymbol("M5 12H19M12 5V19"),
}

func tvSymbol(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.0" stroke-linecap="round" stroke-linejoin="round"><path d="` + path + `"/></svg>`))
}

func tvKeyColors(dark bool, device gamepad.InputDeviceKind, key string) (bg, border, ink s.Color) {
	if dark {
		bg = s.RGBA(255, 255, 255, 0.13)
		border = s.RGBA(255, 255, 255, 0.22)
		ink = s.RGBA(255, 255, 255, 0.94)
		switch device {
		case gamepad.DeviceXbox:
			switch key {
			case "A":
				return s.RGBA(52, 211, 153, 0.20), s.RGBA(110, 231, 183, 0.46), s.Hex("#7AEFB8")
			case "B":
				return s.RGBA(248, 113, 113, 0.20), s.RGBA(252, 165, 165, 0.46), s.Hex("#FFA3A3")
			case "X":
				return s.RGBA(96, 165, 250, 0.20), s.RGBA(147, 197, 253, 0.46), s.Hex("#93C5FD")
			case "Y":
				return s.RGBA(251, 191, 36, 0.20), s.RGBA(253, 224, 71, 0.46), s.Hex("#FDE047")
			}
		case gamepad.DevicePlayStation:
			switch key {
			case "×":
				return s.RGBA(96, 165, 250, 0.20), s.RGBA(147, 197, 253, 0.46), s.Hex("#93C5FD")
			case "○":
				return s.RGBA(248, 113, 113, 0.20), s.RGBA(252, 165, 165, 0.46), s.Hex("#FFA3A3")
			case "□":
				return s.RGBA(244, 114, 182, 0.20), s.RGBA(249, 168, 212, 0.46), s.Hex("#F9A8D4")
			case "△":
				return s.RGBA(45, 212, 191, 0.20), s.RGBA(94, 234, 212, 0.46), s.Hex("#5EEAD4")
			}
		}
		return bg, border, ink
	}
	bg = s.RGBA(15, 23, 42, 0.07)
	border = s.RGBA(15, 23, 42, 0.14)
	ink = s.RGBA(15, 23, 42, 0.90)
	switch device {
	case gamepad.DeviceXbox:
		switch key {
		case "A":
			return s.RGBA(22, 163, 74, 0.14), s.RGBA(22, 163, 74, 0.34), s.Hex("#15803D")
		case "B":
			return s.RGBA(220, 38, 38, 0.13), s.RGBA(220, 38, 38, 0.32), s.Hex("#B91C1C")
		case "X":
			return s.RGBA(37, 99, 235, 0.13), s.RGBA(37, 99, 235, 0.32), s.Hex("#1D4ED8")
		case "Y":
			return s.RGBA(217, 119, 6, 0.15), s.RGBA(217, 119, 6, 0.34), s.Hex("#B45309")
		}
	case gamepad.DevicePlayStation:
		switch key {
		case "×":
			return s.RGBA(37, 99, 235, 0.13), s.RGBA(37, 99, 235, 0.32), s.Hex("#1D4ED8")
		case "○":
			return s.RGBA(220, 38, 38, 0.13), s.RGBA(220, 38, 38, 0.32), s.Hex("#B91C1C")
		case "□":
			return s.RGBA(219, 39, 119, 0.13), s.RGBA(219, 39, 119, 0.32), s.Hex("#BE185D")
		case "△":
			return s.RGBA(13, 148, 136, 0.14), s.RGBA(13, 148, 136, 0.34), s.Hex("#0F766E")
		}
	}
	return bg, border, ink
}

// RenderTVPrompts renders key prompts for dark cinema surfaces (such as the
// player OSC). Callers supply essential actions first; optional hints drop
// before shrinking text.
func RenderTVPrompts(device gamepad.InputDeviceKind, swap bool, available float32, items ...TVPrompt) {
	RenderTVPromptsOn(true, device, swap, available, items...)
}

// RenderTVPromptsOn consumes the actual text widths in the current locale and
// adapts keycap and label styling for dark or light floating surfaces.
func RenderTVPromptsOn(dark bool, device gamepad.InputDeviceKind, swap bool, available float32, items ...TVPrompt) {
	gp := BigScreenLayoutTokens(0).GlyphPill
	keyStyle := s.Of(s.FontSize(gp.KeyFontSize), s.FontWeight(s.Semibold), s.SingleLine(true))
	labelInk := s.RGBA(255, 255, 255, 0.80)
	if !dark {
		labelInk = s.RGBA(15, 23, 42, 0.72)
	}
	labelStyle := s.Of(s.FontSize(gp.LabelFontSize), s.FontWeight(s.Medium), s.SingleLine(true), s.TextColor(labelInk))
	const (
		keyPairGap  float32 = 4
		keyLabelGap float32 = 8
	)
	used := float32(0)
	for _, item := range items {
		if item.Label == "" {
			continue
		}
		var keys []string
		if item.Key != "" {
			keys = []string{item.Key}
		} else {
			keys = []string{gamepad.ButtonLabel(device, item.Action, swap)}
			if keys[0] == "" {
				continue
			}
			if item.Pair != 0 {
				keys = append(keys, gamepad.ButtonLabel(device, item.Pair, swap))
			}
		}
		// Both shoulders share a keycap shape even when the font makes
		// one label (e.g. R1) just wider than the circular key size.
		keyWidth := gp.KeySize
		for _, key := range keys {
			if tvSymbols[key] == nil {
				keyWidth = max(keyWidth, ui.Current().ShapeText(key, keyStyle, 0).Width+18)
			}
		}
		width := ui.Current().ShapeText(item.Label, labelStyle, 0).Width + keyLabelGap + keyWidth
		if len(keys) == 2 {
			width += keyPairGap + keyWidth
		}
		if used > 0 && used+width > available {
			continue
		}
		used += width + TVPromptItemGap
		ui.Row().Style(s.Align(s.Center), s.Gap(keyLabelGap), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(keyPairGap)).Children(func() {
				radius := float32(8)
				if device != gamepad.DeviceKeyboard {
					radius = gp.KeySize / 2
				}
				for _, key := range keys {
					bg, border, ink := tvKeyColors(dark, device, key)
					ui.Box().Label("Glyph Button "+key).Style(
						s.Width(keyWidth), s.Height(gp.KeySize), s.Radius(radius), s.NoShrink(true),
						s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
						s.TextColor(ink), s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						if symbol := tvSymbols[key]; symbol != nil {
							ui.Icon(symbol).Style(s.Width(gp.KeySize*.54), s.Height(gp.KeySize*.54), s.TextColor(ink))
						} else {
							ui.Text(key).Style(keyStyle, s.TextColor(ink))
						}
					})
				}
			})
			ui.Text(item.Label).Style(labelStyle)
		})
	}
}
