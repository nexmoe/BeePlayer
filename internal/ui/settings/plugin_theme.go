package settings

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func builtinSettingsColors(colors func() kubaiColors) func() kubaiColors {
	return func() kubaiColors {
		if colors().dark {
			return kubaiDarkColors
		}
		return kubaiLightColors
	}
}

func (w *SettingsWindow) pluginStylesSwitch() *Item {
	it := &Item{
		Title:       i18n.T("settings.ui.pluginStyles"),
		Description: i18n.T("settings.ui.pluginStylesDesc"),
		Keywords:    []string{"plugin", "theme", "style", "layout"},
		Icon:        "appearance",
		PrefKey:     config.KeyPluginUIEnabled,
	}
	it.Render = func(rc *renderCtx) {
		tm := w.deps.PluginThemes
		enabled := ui.NewSignal(tm.OverridesEnabled())
		ui.Watch(func() bool {
			_ = rc.sc() // Tracks the window's ThemeManager subscription.
			return tm.OverridesEnabled()
		}, func(now, _ bool) { enabled.Set(now) })
		save := func() {
			next := enabled.Peek()
			if err := w.deps.Config.Set(it.PrefKey, next); err != nil {
				enabled.Set(tm.OverridesEnabled())
				w.toastError(i18n.T("settings.ui.pluginThemeSaveFailed"))
				return
			}
			tm.SetOverridesEnabled(next)
		}
		renderCompactInlineRowShell(rc, it.Icon, it.Title, it.Description, it.PrefKey, func() {
			sw := settingsSwitch(rc, enabled, "").Label(it.Title).OnChange(save)
			rc.registerTV(it.PrefKey, sw, func() {
				enabled.Set(!enabled.Peek())
				save()
			})
		})
	}
	return it
}

func (w *SettingsWindow) pluginThemePicker() *Item {
	it := &Item{
		Title:    i18n.T("settings.ui.pluginTheme"),
		Keywords: []string{"plugin", "theme", "skin", "palette"},
		Icon:     "appearance",
		PrefKey:  config.KeyPluginTheme,
	}
	it.Render = func(rc *renderCtx) {
		tm := w.deps.PluginThemes
		saved, off := config.Signal[config.PluginThemeSelection](w.deps.Config, it.PrefKey, uiDispatcher())
		ui.OnCleanup(off)
		// Rebuild the list only when its contents change. Color patches and
		// changes to the active preset must not dismiss the menu or lose focus.
		presets := ui.NewMemoFunc(func() []pluginui.ThemePreset {
			_ = rc.sc()
			return tm.Presets()
		}, func(a, b []pluginui.ThemePreset) bool {
			return slices.EqualFunc(a, b, func(a, b pluginui.ThemePreset) bool {
				return a.ID == b.ID && a.PluginID == b.PluginID && a.Label == b.Label && a.Base == b.Base && maps.Equal(a.Tokens, b.Tokens)
			})
		})
		ui.Dynamic(func() {
			list := presets.Get()
			options := []string{""}
			byKey := make(map[string]pluginui.ThemePreset, len(list))
			for _, p := range list {
				key := "preset/" + p.ID
				options = append(options, key)
				byKey[key] = p
			}
			current := func() string {
				_ = rc.sc()
				choice := saved.Get()
				if id := tm.ActiveThemeID(); id != "" {
					return "preset/" + id
				}
				if choice.ThemeID != "" {
					// Keep the built-in option selectable to forget an unavailable preset.
					return "missing"
				}
				return ""
			}
			label := func(key string) string {
				if p, ok := byKey[key]; ok {
					return cmp.Or(strings.TrimSpace(p.Label), p.ID)
				}
				return i18n.T("settings.ui.pluginThemeBuiltin")
			}
			selected := ui.NewSignal(ui.Untrack(current))
			ui.Watch(current, func(now, _ string) { selected.Set(now) })
			desc := func() string {
				if selected.Get() == "missing" {
					return i18n.T("settings.ui.pluginThemeUnavailable")
				}
				if len(list) == 0 {
					return i18n.T("settings.ui.pluginThemeEmpty")
				}
				return ""
			}
			renderRowShellDyn(rc, it.Icon, it.Title, desc, it.PrefKey, func() {
				open := ui.NewSignal(false)
				picker := studio.SelectNamed(selected, options, label, rc.studioColors,
					studio.WithSelectOpen(open), studio.WithSelectTV(rc.tvControl),
					studio.WithSelectMenuMinWidth(280),
					studio.WithSelectMenuRow(func(key, label string) {
						w.renderPluginThemePreview(rc, byKey[key], label)
					}),
				).Label(it.Title).Style(settingsSelectBgAttr(rc), s.MinWidth(176), s.MaxWidth(240))
				picker.OnChange(func() {
					if err := w.savePluginTheme(byKey[selected.Peek()]); err != nil {
						selected.Set(ui.Untrack(current))
						w.toastError(i18n.T("settings.ui.pluginThemeSaveFailed"))
					}
				})
				disabled := func() bool { return len(list) == 0 && selected.Get() != "missing" }
				picker.Disabled(disabled)
				rc.registerTV(it.PrefKey, picker.Element(), func() {
					if !ui.Untrack(disabled) {
						open.Set(true)
					}
				})
			})
		})
	}
	return it
}

func (w *SettingsWindow) savePluginTheme(p pluginui.ThemePreset) error {
	tm := w.deps.PluginThemes
	old := tm.ActiveThemeID()
	var previous pluginui.ThemePreset
	for _, preset := range tm.Presets() {
		if preset.ID == old {
			previous = preset
			break
		}
	}
	if err := tm.SelectOwnedTheme(p.PluginID, p.ID); err != nil {
		return err
	}
	var value any
	if p.ID != "" {
		value = config.PluginThemeSelection{PluginID: p.PluginID, ThemeID: p.ID}
	}
	if err := w.deps.Config.Set(config.KeyPluginTheme, value); err != nil {
		_ = tm.SelectOwnedTheme(previous.PluginID, previous.ID)
		return err
	}
	return nil
}

func (w *SettingsWindow) renderPluginThemePreview(rc *renderCtx, p pluginui.ThemePreset, label string) {
	base := studio.DarkColors
	if p.ID == "" {
		w.mu.Lock()
		sysDark := w.lastSysDark
		w.mu.Unlock()
		base = studio.ResolveColors(config.Theme(w.deps.Config.Int(config.KeyThemeMaterial)), sysDark)
	} else if p.Base == "light" {
		base = studio.LightColors
	}
	swatch := func(token string, fallback s.Color) {
		c, err := s.ParseHex(strings.TrimSpace(p.Tokens[token]))
		if err != nil {
			c = fallback
		}
		ui.Box().Role(ui.RoleNone).Style(s.Width(12), s.Height(24), s.Background(c))
	}
	ui.Row().Role(ui.RoleNone).Style(s.NoShrink(true), s.Radius(6), s.Overflow(s.Clip),
		s.BorderWidth(1), s.Dynamic(func() s.Attr { return s.BorderColor(rc.sc().cardBorder) })).Children(func() {
		swatch("canvas", base.Canvas)
		swatch("cardBg", base.CardBg)
		swatch("brand", base.Brand)
		swatch("textPrimary", base.TextPrimary)
	})
	ui.Column().Role(ui.RoleNone).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		titleSize, detailSize := float32(14), float32(12)
		if rc.isBigScreenPeek() {
			titleSize, detailSize = 18, 14
		}
		ui.Text(label).Role(ui.RoleNone).Style(s.FontSize(titleSize), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
		ui.Text(cmp.Or(p.PluginID, "BeePlayer")).Role(ui.RoleNone).Style(s.FontSize(detailSize), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }), s.SingleLine(true), s.Ellipsis("…"))
	})
}
