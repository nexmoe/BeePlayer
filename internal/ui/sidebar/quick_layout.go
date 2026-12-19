package sidebar

import (
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func (c *Controller) renderLayoutPane() {
	// 1. Appearance: Theme (Dark / Light / System) + Compact UI
	c.sectionCard("Appearance", "theme", func() {
		themeToIndex := func(t config.Theme) int {
			switch t {
			case config.ThemeLight:
				return 1
			case config.ThemeSystem:
				return 2
			default:
				return 0
			}
		}
		indexToTheme := func(i int) config.Theme {
			switch i {
			case 1:
				return config.ThemeLight
			case 2:
				return config.ThemeSystem
			default:
				return config.ThemeDark
			}
		}

		c.connectedSegmented(
			"Theme",
			[]string{"Dark", "Light", "System"},
			func() int { return themeToIndex(c.themePref.Get()) },
			func(idx int) {
				next := indexToTheme(idx)
				if c.cfg != nil {
					_ = c.cfg.Set(config.KeyThemeMaterial, next)
				} else {
					c.themePref.Set(next)
				}
			},
			false,
		)

		c.cardHairline()

		compactSig := ui.NewSignal(c.compactUI.Peek())
		ui.Watch(c.compactUI.Get, func(v, _ bool) { compactSig.Set(v) })
		c.switchRow("Compact UI", "", compactSig, func() {
			val := compactSig.Peek()
			if c.cfg != nil {
				_ = c.cfg.Set(config.KeyCompactUI, val)
			} else {
				c.compactUI.Set(val)
			}
		})
	})

	// 2. Liquid Glass toggles (OSC / OSD / Sidebar)
	c.sectionCard("Liquid Glass", "glass", func() {
		makeGlassToggle := func(label string, key config.Key, mirror *ui.Signal[bool], first bool) {
			if !first {
				c.cardHairline()
			}
			initVal := true
			if c.cfg != nil {
				initVal = c.cfg.Bool(key)
			} else if mirror != nil {
				initVal = mirror.Peek()
			}
			sig := ui.NewSignal(initVal)
			if mirror != nil {
				ui.Watch(mirror.Get, func(v, _ bool) { sig.Set(v) })
			}
			c.switchRow(label, "", sig, func() {
				val := sig.Peek()
				if c.cfg != nil {
					_ = c.cfg.Set(key, val)
				} else if mirror != nil {
					mirror.Set(val)
				}
			})
		}

		makeGlassToggle("Liquid Glass OSC", config.KeyUseLiquidGlassOSC, nil, true)
		makeGlassToggle("Liquid Glass OSD", config.KeyUseLiquidGlassOSD, nil, false)
		makeGlassToggle("Liquid Glass Sidebar", config.KeyUseLiquidGlassSidebar, c.useLiquidGlass, false)
	})

	// 3. Instant OSC Layout selector
	c.sectionCard("Playback Controls (OSC)", "osc", func() {
		initOSC := 0
		if c.cfg != nil {
			initOSC = c.cfg.Int(config.KeyOscPosition)
		}
		oscSig := ui.NewSignal(initOSC)
		c.connectedSegmented(
			"OSC Layout",
			[]string{"Floating", "Top", "Bottom", "Minimal"},
			oscSig.Get,
			func(idx int) {
				oscSig.Set(idx)
				if c.cfg != nil {
					_ = c.cfg.Set(config.KeyOscPosition, config.OSCPosition(idx))
				}
			},
			false,
		)
	})
}
