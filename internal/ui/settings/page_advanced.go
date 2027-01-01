package settings

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

func (w *SettingsWindow) buildPageAdvanced() *Page {
	cfg := w.deps.Config
	us := w.utilitiesState
	cliDefaultDesc := i18n.T("settings.utilities.cliDesc")
	advDisabled := func() bool {
		return !w.advEnabled.Get()
	}

	return &Page{
		ID:              PageAdvanced,
		Title:           i18n.T("settings.advanced.title"),
		Icon:            "advanced",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageAdvanced, "Master Toggle"),
				Title: i18n.T("settings.advanced.sec.master"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableAdvancedSettings,
						i18n.T("settings.advanced.enable"),
						i18n.T("settings.advanced.enableDesc"),
						"advanced", "mpv", "enable",
					).WithIcon("advanced"),
				},
			},
			{
				ID:       sectionID(PageAdvanced, "Logging"),
				Title:    i18n.T("settings.advanced.sec.logging"),
				Disabled: advDisabled,
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableLogging,
						i18n.T("settings.advanced.enableLog"),
						i18n.T("settings.advanced.enableLogDesc"),
						"logging", "log",
					).WithIcon("terminal"),
					SelectRow(cfg, config.KeyLogLevel,
						i18n.T("settings.advanced.logLevel"),
						i18n.T("settings.advanced.logLevelDesc"),
						[]SelectOption{
							IntOpt(logger.LevelVerbose, i18n.T("enum.logLevel.verbose")),
							IntOpt(logger.LevelDebug, i18n.T("enum.logLevel.debug")),
							IntOpt(logger.LevelWarning, i18n.T("enum.logLevel.warning")),
							IntOpt(logger.LevelError, i18n.T("enum.logLevel.error")),
						},
						"log level", "verbose", "debug", "warning", "error",
					),
					ActionRow(i18n.T("settings.advanced.openLogDir"),
						i18n.T("settings.advanced.openLogDirDesc"),
						i18n.T("settings.advanced.openDirBtn"),
						false,
						func() {
							if w.deps.Extras != nil && w.deps.LogDir != "" {
								_ = w.deps.Extras.OpenInFileManager(w.deps.LogDir)
							}
						},
						"log directory", "folder",
					).WithIcon("folder-open").desktopOnly(),
					ActionRow(i18n.T("settings.advanced.logWindow"),
						i18n.T("settings.advanced.logWindowDesc"),
						i18n.T("settings.advanced.openLogWindowBtn"),
						false,
						func() {
							if w.deps.Actions.OpenLogWindow != nil {
								w.deps.Actions.OpenLogWindow()
							}
						},
						"log window",
					).WithIcon("terminal").desktopOnly(),
				},
			},
			{
				ID:       sectionID(PageAdvanced, "mpv Settings"),
				Title:    i18n.T("settings.advanced.sec.mpv"),
				Disabled: advDisabled,
				Items: []*Item{
					SwitchRow(cfg, config.KeyUseMpvOsd,
						i18n.T("settings.advanced.useMpvOsd"),
						i18n.T("settings.advanced.useMpvOsdDesc"),
						"mpv", "osd",
					).WithIcon("layers"),
					SwitchRow(cfg, config.KeyUseUserDefinedConfDir,
						i18n.T("settings.advanced.useCustomConf"),
						i18n.T("settings.advanced.useCustomConfDesc"),
						"mpv.conf", "config dir",
					).WithIcon("file-code").desktopOnly(),
					PathChooserRow(cfg, config.KeyUserDefinedConfDir,
						i18n.T("settings.advanced.customConfDir"),
						i18n.T("settings.advanced.customConfDirDesc"),
						true, w.Window,
						"mpv.conf", "directory",
					).WithIcon("folder").desktopOnly(),
					InlineRow(i18n.T("settings.advanced.luaScripts"),
						i18n.T("settings.advanced.luaScriptsDesc"),
						func(rc *renderCtx) { w.renderLuaScriptsToggle(rc) },
						"lua", "scripts", "autoload", "mpv",
					).WithIcon("file-code"),
					CustomRow(i18n.T("settings.advanced.additionalOpts"),
						i18n.T("settings.advanced.additionalOptsDesc"),
						func(rc *renderCtx) { w.renderUserOptionsTable(rc) },
						"userOptions", "mpv options", "key value",
					).WithIcon("sliders"),
				},
			},
			{
				ID:          sectionID(PageAdvanced, "Command Line"),
				Title:       i18n.T("settings.utilities.sec.cli"),
				DesktopOnly: true,
				Items: []*Item{
					InlineRowDyn(i18n.T("settings.utilities.cliTitle"),
						cliDefaultDesc,
						func() string {
							if p := us.cliPath.Get(); p != "" {
								return i18n.Tf("settings.utilities.cliInstalledAt", map[string]any{"path": p})
							}
							return cliDefaultDesc
						},
						func(rc *renderCtx) {
							ui.Badge(func() string {
								if us.cliPath.Get() != "" {
									return i18n.T("common.installed")
								}
								return i18n.T("common.notInstalledLower")
							}).Style(
								s.Height(22),
								s.Padding(0, 8),
								s.Radius(999),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.FontSize(11.5),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									if us.cliPath.Get() != "" {
										return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
									}
									return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
								}),
							)
							ui.Button(i18n.T("settings.utilities.checkStatus")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
								us.RefreshStats()
								us.setStatus(i18n.Tf("settings.utilities.cliStatusMsg", map[string]any{"status": us.cliStatus.Peek()}), false)
							})
						},
						"cli", "beeplayer-cli", "terminal", "path",
					).WithIcon("terminal"),
				},
			},
			{
				ID:    sectionID(PageAdvanced, "Reset"),
				Title: i18n.T("settings.utilities.sec.reset"),
				Items: []*Item{
					ActionRow(i18n.T("settings.utilities.resetTitle"),
						i18n.T("settings.utilities.resetDesc"),
						i18n.T("settings.utilities.resetBtn"),
						true,
						func() {
							if err := w.deps.Config.ResetDefaults(); err != nil {
								us.setStatus(i18n.Tf("settings.utilities.resetFailed", map[string]any{"err": err.Error()}), true)
								return
							}
							us.setStatus(i18n.T("settings.utilities.resetDone"), false)
						},
						"reset", "defaults", "factory",
					).WithIcon("rotate-ccw"),
				},
			},
			{
				ID:        sectionID(PageAdvanced, "Status"),
				Frameless: true,
				Items: []*Item{
					{
						Render: func(rc *renderCtx) {
							ui.Show(func() bool { return us.statusMsg.Get() != "" }, func() {
								ui.Row().Style(
									s.Width(s.Fill),
									s.Padding(10, 14),
									s.Radius(10),
									s.BorderWidth(1),
									s.Align(s.Center),
									s.Gap(10),
									s.Dynamic(func() s.Attr {
										sc := rc.sc()
										if us.statusIsErr.Get() {
											return s.Of(
												s.Background(sc.danger.Alpha(0.10)),
												s.BorderColor(sc.danger.Alpha(0.32)),
											)
										}
										return s.Of(
											s.Background(sc.positive.Alpha(0.10)),
											s.BorderColor(sc.positive.Alpha(0.32)),
										)
									}),
								).Children(func() {
									ui.Text(us.statusMsg).Style(
										s.Grow(1),
										s.MinWidth(0),
										s.FontSize(12),
										s.FontWeight(s.Medium),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											if us.statusIsErr.Get() {
												return s.TextColor(sc.danger)
											}
											return s.TextColor(sc.positive)
										}),
									)
									ui.ButtonBase().
										Label(i18n.T("settings.utilities.dismissStatus")).
										OnClick(func() { us.statusMsg.Set("") }).
										Style(
											s.Width(20),
											s.Height(20),
											s.Radius(10),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Dynamic(func() s.Attr {
												return s.Hover(s.Background(rc.sc().hoverBg))
											}),
										).Children(func() {
										kubaiLineIconView("circle-x", 14, 1.75, kubaiSubtleIconColor)
									})
								})
							})
						},
					},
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

	luaInit := false
	ui.Watch(sig.Get, func(on, _ bool) {
		if !luaInit {
			luaInit = true
			return
		}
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

	sw := settingsSwitch(rc, sig, "").Label(i18n.T("settings.advanced.luaScripts"))
	if rc.disabled != nil {
		sw.Disabled(rc.disabled)
	}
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
			kInp := ui.TextInput(newKey).Placeholder(i18n.T("settings.advanced.optKeyPlaceholder")).Label(i18n.T("settings.advanced.optKeyPlaceholder")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
			vInp := ui.TextInput(newVal).Placeholder(i18n.T("settings.advanced.optValPlaceholder")).Label(i18n.T("settings.advanced.optValPlaceholder")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
			addBtn := ui.Button(i18n.T("common.add")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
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
					ui.Text(i18n.T("settings.advanced.noAdditionalOpts")).Style(s.FontSize(12), s.Dynamic(func() s.Attr {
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
						ki := ui.TextInput(kSig).Label(i18n.T("settings.advanced.optKeyPlaceholder")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
						vi := ui.TextInput(vSig).Label(i18n.T("settings.advanced.optValPlaceholder")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
						saveBtn := ui.Button(i18n.T("common.update")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
							next := slices.Clone(optsSig.Peek())
							if idx < len(next) {
								next[idx] = []string{strings.TrimSpace(kSig.Peek()), strings.TrimSpace(vSig.Peek())}
								saveOpts(next)
							}
						})
						rmBtn := ui.Button(i18n.T("common.remove")).Style(kubaiDangerBtnStyle(rc.sc)).OnClick(func() {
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
