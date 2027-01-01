package settings

import (
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func (w *SettingsWindow) buildPageGeneral() *Page {
	cfg := w.deps.Config
	return &Page{
		ID:              PageGeneral,
		Title:           i18n.T("settings.general.title"),
		Icon:            "settings",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageGeneral, "Appearance & Language"),
				Title: i18n.T("settings.general.sec.appearanceLanguage"),
				Items: []*Item{
					SelectRow(cfg, config.KeyAppLanguage,
						i18n.T("settings.general.language"),
						"",
						[]SelectOption{
							StrOpt(i18n.LangSystem, i18n.T("lang.followSystem")),
							StrOpt(i18n.LangEnglish, i18n.T("lang.en")),
							StrOpt(i18n.LangChineseSimplified, i18n.T("lang.zhHans")),
							StrOpt(i18n.LangJapanese, i18n.T("lang.ja")),
							StrOpt(i18n.LangKorean, i18n.T("lang.ko")),
						},
						"language", "locale", "i18n", "语言", "言語", "언어", "english", "chinese", "japanese", "korean",
					).WithIcon("languages"),
					SegmentedRow(cfg, config.KeyThemeMaterial,
						i18n.T("settings.ui.theme"),
						i18n.T("settings.ui.themeDesc"),
						[]SelectOption{
							IntOpt(config.ThemeDark, config.ThemeDark.Label()),
							IntOpt(config.ThemeLight, config.ThemeLight.Label()),
							IntOpt(config.ThemeSystem, config.ThemeSystem.Label()),
						},
						"theme", "dark", "light", "system", "ui",
					).WithIcon("appearance"),
					SwitchRow(cfg, config.KeyEdgeToEdgeVideo,
						i18n.T("settings.ui.edgeToEdge"),
						i18n.T("settings.ui.edgeToEdgeDesc"),
						"titlebar", "borderless", "edge-to-edge",
					).WithIcon("fullscreen").desktopOnly(),
					SwitchRow(cfg, config.KeyDisableAnimations,
						i18n.T("settings.ui.disableAnim"),
						i18n.T("settings.ui.disableAnimDesc"),
						"accessibility", "motion", "animations", "disable ui animations",
					).WithIcon("accessibility"),
				},
			},
			{
				ID:          sectionID(PageGeneral, "App & Windows"),
				Title:       i18n.T("settings.general.sec.appWindows"),
				DesktopOnly: true,
				Items: []*Item{
					SelectRow(cfg, config.KeyActionAfterLaunch,
						i18n.T("settings.general.afterLaunch"),
						i18n.T("settings.general.afterLaunchDesc"),
						[]SelectOption{
							IntOpt(config.ActionAfterLaunchWelcomeWindow, i18n.T("settings.general.afterLaunchWelcome")),
							IntOpt(config.ActionAfterLaunchOpenPanel, i18n.T("settings.general.afterLaunchOpenFile")),
							IntOpt(config.ActionAfterLaunchNone, i18n.T("settings.general.afterLaunchNone")),
						},
						"startup", "launch", "welcome", "open file", "dialog",
					).WithIcon("launch"),
					SwitchRow(cfg, config.KeyAlwaysOpenInNewWindow,
						i18n.T("settings.general.allowMultiWindow"),
						"",
						"window", "multi-window", "always open",
					).WithIcon("windows-multi").WithNested(
						SwitchRow(cfg, config.KeyGroupSimultaneousOpensInPlaylist,
							i18n.T("settings.general.groupSimultaneous"),
							"",
							"group", "playlist", "simultaneous",
						),
						SwitchRow(cfg, config.KeyAllowDuplicatePlayers,
							i18n.T("settings.general.allowDuplicate"),
							"",
							"duplicate", "window",
						),
						SwitchRow(cfg, config.KeyEnableCmdN,
							i18n.T("settings.general.enableCmdN"),
							"",
							"new window", "cmd+n",
						),
					),
					SwitchRow(cfg, config.KeyQuitWhenNoOpenedWindow,
						i18n.T("settings.general.quitNoWindow"),
						"",
						"quit", "close",
					).WithIcon("window-close"),
					SwitchRow(cfg, config.KeyAlwaysFloatOnTop,
						i18n.T("settings.ui.floatOnTop"),
						"",
						"ontop", "pin", "float",
					).WithIcon("layers").WithNested(
						SwitchRow(cfg, config.KeyAlwaysShowOnTopIcon,
							i18n.T("settings.ui.showOnTopIcon"),
							"",
							"ontop", "icon", "pin",
						),
					),
				},
			},
		},
	}
}
