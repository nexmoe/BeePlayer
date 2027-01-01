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

	sections := []*Section{
		{
			ID:    sectionID(PageAdvanced, "Master Toggle"),
				Title: i18n.T("settings.advanced.sec.master"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableAdvancedSettings,
						i18n.T("settings.advanced.enable"),
						i18n.T("settings.advanced.enableDesc"),
						"advanced", "mpv", "enable",
					),
				},
			},
			{
				ID:       sectionID(PageAdvanced, "Logging"),
				Title:    i18n.T("settings.advanced.sec.logging"),
				Disabled: advDisabled,
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableLogging,
						i18n.T("settings.advanced.enableLog"),
						"",
						"logging", "log",
					),
					SelectRow(cfg, config.KeyLogLevel,
						i18n.T("settings.advanced.logLevel"),
						"",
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
					).desktopOnly(),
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
					).desktopOnly(),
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
					),
					SwitchRow(cfg, config.KeyUseUserDefinedConfDir,
						i18n.T("settings.advanced.useCustomConf"),
						i18n.T("settings.advanced.useCustomConfDesc"),
						"mpv.conf", "config dir",
					).desktopOnly(),
					PathChooserRow(cfg, config.KeyUserDefinedConfDir,
						i18n.T("settings.advanced.customConfDir"),
						i18n.T("settings.advanced.customConfDirDesc"),
						true, w.Window,
						"mpv.conf", "directory",
					).desktopOnly(),
					InlineRow(i18n.T("settings.advanced.luaScripts"),
						i18n.T("settings.advanced.luaScriptsDesc"),
						func(rc *renderCtx) { w.renderLuaScriptsToggle(rc) },
						"lua", "scripts", "autoload", "mpv",
					),
					ModalEditRow(ModalEditRowOptions{
						Title:          i18n.T("settings.advanced.additionalOpts"),
						DialogSubtitle: i18n.T("settings.advanced.additionalOptsDesc"),
						DialogWidth:    520,
						Keywords:       []string{"userOptions", "mpv options", "key value"},
						Summary: func() string {
							n := len(w.readUserOptions())
							if n == 0 {
								return i18n.T("common.none")
							}
							return i18n.Tf("settings.ai.providers.countBadge", map[string]any{"count": n})
						},
						RenderBody: func(rc *renderCtx, _ func()) {
							w.renderUserOptionsTable(rc)
						},
					}),
				},
			},
			{
				ID:    sectionID(PageAdvanced, "Network"),
				Title: i18n.T("settings.network.sec.network"),
				Items: []*Item{
					TextModalRow(cfg, config.KeyHttpProxy,
						i18n.T("settings.network.httpProxy"),
						"",
						"http://127.0.0.1:7890",
						i18n.T("common.default"),
						"proxy", "http",
					),
					InlineRow(
						i18n.T("settings.network.lanProxyBypass"),
						i18n.T("settings.network.lanProxyBypassDesc"),
						func(rc *renderCtx) {
							ui.Text(i18n.T("settings.network.lanProxyBypassBadge")).Style(
								s.FontSize(13),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
						},
						"proxy", "lan", "rfc1918", "nas", "minio", "bypass", "local",
					),
					TextModalRow(cfg, config.KeyUserAgent,
						i18n.T("settings.network.userAgent"),
						"",
						i18n.T("common.default"),
						i18n.T("common.default"),
						"user-agent", "user agent", "http",
					),
					SelectRow(cfg, config.KeyTransportRTSPThrough,
						i18n.T("settings.network.rtsp"),
						"",
						[]SelectOption{
							IntOpt(config.RTSPTransportationLavf, config.RTSPTransportationLavf.Label()),
							IntOpt(config.RTSPTransportationTcp, config.RTSPTransportationTcp.Label()),
							IntOpt(config.RTSPTransportationUdp, config.RTSPTransportationUdp.Label()),
							IntOpt(config.RTSPTransportationHttp, config.RTSPTransportationHttp.Label()),
						},
						"rtsp", "tcp", "udp", "http",
					),
				},
			},
	}
	sections = append(sections, w.buildDownloadsSections()...)
	sections = append(sections,
		&Section{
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
							ui.Text(func() string {
								if us.cliPath.Get() != "" {
									return i18n.T("common.installed")
								}
								return i18n.T("common.notInstalledLower")
							}).Style(
								s.FontSize(13),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
							ui.Button(i18n.T("settings.utilities.checkStatus")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
								us.RefreshStats()
								us.setStatus(i18n.Tf("settings.utilities.cliStatusMsg", map[string]any{"status": us.cliStatus.Peek()}), false)
							})
						},
						"cli", "beeplayer-cli", "terminal", "path",
					),
				},
			},
		&Section{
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
					),
				},
			},
	)
	return &Page{
		ID:              PageAdvanced,
		Title:           i18n.T("settings.advanced.title"),
		Icon:            "advanced",
		ShowSubSections: false,
		Sections:        sections,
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
