package sidebar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func (c *Controller) renderLayoutPane() {
	// 1. Instant OSC Layout selector
	c.sectionCard("Playback Controls (OSC)", "layout", func() {
		initOSC := 0
		if c.cfg != nil {
			initOSC = c.cfg.Int(config.KeyOscPosition)
		}
		oscSig := ui.NewSignal(initOSC)
		ui.Segmented(oscSig, "Floating", "Top", "Bottom", "Minimal").
			FillEqually().
			Label("OSC Layout").
			OnChange(func() {
				if c.cfg != nil {
					_ = c.cfg.Set(config.KeyOscPosition, config.OSCPosition(oscSig.Peek()))
				}
			})
	})

	// 2. Liquid Glass toggles (OSC / OSD / Sidebar)
	c.sectionCard("Liquid Glass", "layout", func() {
		makeGlassToggle := func(label string, key config.Key, mirror *ui.Signal[bool]) {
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
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(label).Style(s.Grow(1), s.FontSize(12.5))
				ui.Switch(sig, "").Label(label).OnChange(func() {
					val := sig.Peek()
					if c.cfg != nil {
						_ = c.cfg.Set(key, val)
					} else if mirror != nil {
						mirror.Set(val)
					}
				})
			})
		}

		makeGlassToggle("Liquid Glass OSC", config.KeyUseLiquidGlassOSC, nil)
		makeGlassToggle("Liquid Glass OSD", config.KeyUseLiquidGlassOSD, nil)
		makeGlassToggle("Liquid Glass Sidebar", config.KeyUseLiquidGlassSidebar, c.useLiquidGlass)
	})

	// 3. Appearance: Compact UI + Theme (Dark / Light / System)
	c.sectionCard("Appearance", "settings", func() {
		compactSig := ui.NewSignal(c.compactUI.Peek())
		ui.Watch(c.compactUI.Get, func(v, _ bool) { compactSig.Set(v) })
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Compact UI").Style(s.Grow(1), s.FontSize(12.5))
			ui.Switch(compactSig, "").Label("Compact UI").OnChange(func() {
				val := compactSig.Peek()
				if c.cfg != nil {
					_ = c.cfg.Set(config.KeyCompactUI, val)
				} else {
					c.compactUI.Set(val)
				}
			})
		})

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

		themeIdx := ui.NewSignal(themeToIndex(c.themePref.Peek()))
		ui.Watch(c.themePref.Get, func(t, _ config.Theme) {
			themeIdx.Set(themeToIndex(t))
		})
		ui.Segmented(themeIdx, "Dark", "Light", "System").
			FillEqually().
			Label("Theme").
			OnChange(func() {
				next := indexToTheme(themeIdx.Peek())
				if c.cfg != nil {
					_ = c.cfg.Set(config.KeyThemeMaterial, next)
				} else {
					c.themePref.Set(next)
				}
			})
	})

	// 4. Sidebar dock-side toggles (Leading / Trailing)
	c.sectionCard("Sidebar Position", "layout", func() {
		dockRow := func(label string, key config.Key, sig *ui.Signal[bool], group PanelGroup) {
			initIdx := 1
			if sig.Peek() {
				initIdx = 0
			}
			sideIdx := ui.NewSignal(initIdx)
			ui.Watch(sig.Get, func(leading, _ bool) {
				if leading {
					sideIdx.Set(0)
				} else {
					sideIdx.Set(1)
				}
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(label).Style(s.Grow(1), s.FontSize(12))
				ui.Segmented(sideIdx, "Left", "Right").
					Label(label + " Position").
					OnChange(func() {
						leading := sideIdx.Peek() == 0
						if c.cfg != nil {
							_ = c.cfg.Set(key, leading)
						} else {
							sig.Set(leading)
							c.relocateGroupIfVisible(group, sideFromLeading(leading))
						}
					})
			})
		}

		dockRow("Quick Settings", config.KeySidebarSettingsDisplayAtLeading, c.settingsAtLeading, GroupQuickSettings)
		dockRow("Playlist", config.KeySidebarPlaylistDisplayAtLeading, c.playlistAtLeading, GroupPlaylist)
		dockRow("Plugins", config.KeySidebarPluginsDisplayAtLeading, c.pluginsAtLeading, GroupPlugins)
	})
}
