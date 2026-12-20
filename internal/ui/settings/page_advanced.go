package settings

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

func (w *SettingsWindow) buildPageAdvanced() *Page {
	cfg := w.deps.Config

	advEnabled := ui.NewSignal(cfg.Bool(config.KeyEnableAdvancedSettings))
	_ = cfg.Subscribe(config.KeyEnableAdvancedSettings, func(config.Key, any) {
		advEnabled.Set(cfg.Bool(config.KeyEnableAdvancedSettings))
	})
	advDisabled := func() bool {
		return !advEnabled.Get()
	}

	// Keep logger level live-synced when KeyLogLevel changes.
	if w.deps.Logger != nil {
		_ = cfg.Subscribe(config.KeyLogLevel, func(config.Key, any) {
			w.deps.Logger.SetLevel(logger.Level(cfg.Int(config.KeyLogLevel)))
		})
	}

	return &Page{
		ID:              PageAdvanced,
		Title:           "Advanced",
		Icon:            "advanced",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageAdvanced, "Master Toggle"),
				Title: "Advanced Settings",
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableAdvancedSettings,
						"Enable advanced settings",
						"Unlock logging controls, custom mpv.conf directory, and raw mpv user options.",
						"advanced", "mpv", "enable",
					).WithIcon("advanced"),
				},
			},
			{
				ID:       sectionID(PageAdvanced, "Logging"),
				Title:    "Logging",
				Disabled: advDisabled,
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableLogging,
						"Enable logging",
						"Write diagnostic logs to disk for troubleshooting.",
						"logging", "log",
					).WithIcon("terminal"),
					SelectRow(cfg, config.KeyLogLevel,
						"Log level",
						"Minimum severity recorded in BeePlayer logs.",
						[]SelectOption{
							IntOpt(logger.LevelVerbose, "Verbose"),
							IntOpt(logger.LevelDebug, "Debug"),
							IntOpt(logger.LevelWarning, "Warning"),
							IntOpt(logger.LevelError, "Error"),
						},
						"log level", "verbose", "debug", "warning", "error",
					),
					ActionRow("Open log directory",
						"Reveal the BeePlayer log folder in your file manager.",
						"Open Directory",
						false,
						func() {
							if w.deps.Extras != nil && w.deps.LogDir != "" {
								_ = w.deps.Extras.OpenInFileManager(w.deps.LogDir)
							}
						},
						"log directory", "folder",
					).WithIcon("folder-open"),
					ActionRow("Log Window",
						"Open the live streaming Log Window.",
						"Open Log Window",
						false,
						func() {
							if w.deps.Actions.OpenLogWindow != nil {
								w.deps.Actions.OpenLogWindow()
							}
						},
						"log window",
					).WithIcon("terminal"),
				},
			},
			{
				ID:       sectionID(PageAdvanced, "mpv Settings"),
				Title:    "mpv Settings",
				Disabled: advDisabled,
				Items: []*Item{
					SwitchRow(cfg, config.KeyUseMpvOsd,
						"Use mpv's built-in OSD",
						"Prefer mpv's native on-screen display instead of BeePlayer's OSD.",
						"mpv", "osd",
					).WithIcon("layers"),
					SwitchRow(cfg, config.KeyUseUserDefinedConfDir,
						"Use custom mpv config directory",
						"Load mpv.conf and scripts from the directory specified below.",
						"mpv.conf", "config dir",
					).WithIcon("file-code"),
					PathChooserRow(cfg, config.KeyUserDefinedConfDir,
						"Custom mpv config directory",
						"Path containing custom mpv.conf (default ~/.config/mpv/).",
						true, w.Window,
						"mpv.conf", "directory",
					).WithIcon("folder"),
					CustomRow("Auto-load mpv Lua scripts",
						"Controls the mpv load-scripts option in Additional mpv options.",
						func(rc *renderCtx) { w.renderLuaScriptsToggle(rc) },
						"lua", "scripts", "autoload", "mpv",
					).WithIcon("file-code"),
					CustomRow("Additional mpv options",
						"Extra key-value options passed to libmpv on startup (userOptions).",
						func(rc *renderCtx) { w.renderUserOptionsTable(rc) },
						"userOptions", "mpv options", "key value",
					).WithIcon("sliders"),
				},
			},
		},
	}
}

func (w *SettingsWindow) readUserOptions() [][]string {
	var opts [][]string
	_ = w.deps.Config.JSON(config.KeyUserOptions, &opts)
	return opts
}

func (w *SettingsWindow) renderLuaScriptsToggle(rc *renderCtx) {
	cfg := w.deps.Config
	isEnabled := func() bool {
		for _, pair := range w.readUserOptions() {
			if len(pair) >= 2 && strings.EqualFold(strings.TrimSpace(pair[0]), "load-scripts") {
				v := strings.ToLower(strings.TrimSpace(pair[1]))
				return v == "yes" || v == "true" || v == "1"
			}
		}
		return false
	}
	sig := ui.NewSignal(isEnabled())
	dispatch := uiDispatcher()
	unsub := cfg.Subscribe(config.KeyUserOptions, func(config.Key, any) {
		next := isEnabled()
		dispatch(func() { sig.Set(next) })
	})
	ui.OnCleanup(unsub)

	ui.Watch(sig.Get, func(on, _ bool) {
		opts := w.readUserOptions()
		val := "no"
		if on {
			val = "yes"
		}
		updated := false
		for i := range opts {
			if len(opts[i]) >= 1 && strings.EqualFold(strings.TrimSpace(opts[i][0]), "load-scripts") {
				opts[i] = []string{"load-scripts", val}
				updated = true
				break
			}
		}
		if !updated {
			opts = append(opts, []string{"load-scripts", val})
		}
		_ = cfg.Set(config.KeyUserOptions, opts)
	})

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text("Load Lua scripts from mpv config directory").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
			return s.TextColor(rc.sc().textSecondary)
		}))
		sw := ui.Switch(sig, "").Label("Auto-load mpv Lua scripts")
		if rc.disabled != nil {
			sw.Disabled(rc.disabled)
		}
	})
}

func (w *SettingsWindow) renderUserOptionsTable(rc *renderCtx) {
	cfg := w.deps.Config
	optsSig := ui.NewSignalFunc(w.readUserOptions(), nil)
	newKey := ui.NewSignal("")
	newVal := ui.NewSignal("")
	dispatch := uiDispatcher()

	unsub := cfg.Subscribe(config.KeyUserOptions, func(config.Key, any) {
		next := w.readUserOptions()
		dispatch(func() { optsSig.Set(next) })
	})
	ui.OnCleanup(unsub)

	saveOpts := func(next [][]string) {
		_ = cfg.Set(config.KeyUserOptions, next)
		optsSig.Set(next)
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			kInp := ui.TextInput(newKey).Placeholder("Option name (e.g. profile)").Label("mpv Option Key").Style(s.Grow(1), kubaiInputStyle(rc.sc))
			vInp := ui.TextInput(newVal).Placeholder("Value (e.g. high-quality)").Label("mpv Option Value").Style(s.Grow(1), kubaiInputStyle(rc.sc))
			addBtn := ui.Button("Add").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				k := strings.TrimSpace(newKey.Peek())
				if k == "" {
					return
				}
				v := strings.TrimSpace(newVal.Peek())
				next := slices.Clone(optsSig.Peek())
				next = append(next, []string{k, v})
				saveOpts(next)
				newKey.Set("")
				newVal.Set("")
			})
			if rc.disabled != nil {
				kInp.Disabled(rc.disabled)
				vInp.Disabled(rc.disabled)
				addBtn.Disabled(rc.disabled)
			}
		})

		ui.Dynamic(func() {
			rows := optsSig.Get()
			if len(rows) == 0 {
				ui.Box().Style(
					s.Width(s.Fill),
					s.Padding(12, 14),
					s.Radius(10),
					s.BorderWidth(1),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					ui.Text("No additional mpv options configured.").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textMuted)
					}))
				})
				return
			}
			ui.Column().Style(
				s.Width(s.Fill),
				s.Radius(10),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
				for i, pair := range rows {
					if i > 0 {
						ui.Divider().Style(s.Dynamic(func() s.Attr { return s.Background(rc.sc().hairline) }))
					}
					idx := i
					k, v := "", ""
					if len(pair) > 0 {
						k = pair[0]
					}
					if len(pair) > 1 {
						v = pair[1]
					}
					kSig := ui.NewSignal(k)
					vSig := ui.NewSignal(v)
					ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(8, 10),
						s.Align(s.Center),
						s.Gap(8),
					).Children(func() {
						ki := ui.TextInput(kSig).Label("Option Key").Style(s.Grow(1), kubaiInputStyle(rc.sc))
						vi := ui.TextInput(vSig).Label("Option Value").Style(s.Grow(1), kubaiInputStyle(rc.sc))
						saveBtn := ui.Button("Update").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
							next := slices.Clone(optsSig.Peek())
							if idx < len(next) {
								next[idx] = []string{strings.TrimSpace(kSig.Peek()), strings.TrimSpace(vSig.Peek())}
								saveOpts(next)
							}
						})
						rmBtn := ui.Button("Remove").Style(kubaiDangerBtnStyle(rc.sc)).OnClick(func() {
							next := slices.Clone(optsSig.Peek())
							if idx < len(next) {
								next = append(next[:idx], next[idx+1:]...)
								saveOpts(next)
							}
						})
						if rc.disabled != nil {
							ki.Disabled(rc.disabled)
							vi.Disabled(rc.disabled)
							saveBtn.Disabled(rc.disabled)
							rmBtn.Disabled(rc.disabled)
						}
					})
				}
			})
		})
	})
}
