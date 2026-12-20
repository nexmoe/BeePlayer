package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func (w *SettingsWindow) buildPageUI() *Page {
	cfg := w.deps.Config
	return &Page{
		ID:              PageUI,
		Title:           "Interface",
		Icon:            "layout",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageUI, "Appearance"),
				Title: "Appearance",
				Items: []*Item{
					SelectRow(cfg, config.KeyThemeMaterial,
						"Theme",
						"Choose Dark, Light, or follow the operating system appearance.",
						[]SelectOption{
							IntOpt(config.ThemeDark, config.ThemeDark.Label()),
							IntOpt(config.ThemeLight, config.ThemeLight.Label()),
							IntOpt(config.ThemeSystem, config.ThemeSystem.Label()),
						},
						"theme", "dark", "light", "system", "ui",
					).WithIcon("sun"),
					SwitchRow(cfg, config.KeyEdgeToEdgeVideo,
						"Edge-to-edge video",
						"Extend video under the translucent title bar.",
						"titlebar", "borderless",
					).WithIcon("fullscreen"),
				},
			},
			{
				ID:    sectionID(PageUI, "Window"),
				Title: "Window",
				Items: []*Item{
					CustomRow("Initial window size & position",
						"Specify mpv-style geometry (for example 1280x720, 60%, or 800x600+100+80).",
						func(rc *renderCtx) { w.renderGeometryEditor(rc) },
						"geometry", "initial size", "initial position",
					),
					SelectRow(cfg, config.KeyResizeWindowTiming,
						"Auto-resize window timing",
						"Choose when BeePlayer resizes the window to match video dimensions.",
						[]SelectOption{
							IntOpt(config.ResizeWindowTimingAlways, config.ResizeWindowTimingAlways.Label()),
							IntOpt(config.ResizeWindowTimingOnlyWhenOpen, config.ResizeWindowTimingOnlyWhenOpen.Label()),
							IntOpt(config.ResizeWindowTimingNever, config.ResizeWindowTimingNever.Label()),
						},
						"resize", "timing",
					),
					SelectRow(cfg, config.KeyResizeWindowOption,
						"Auto-resize window scale",
						"",
						[]SelectOption{
							IntOpt(config.ResizeWindowOptionFitScreen, config.ResizeWindowOptionFitScreen.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize05, config.ResizeWindowOptionVideoSize05.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize10, config.ResizeWindowOptionVideoSize10.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize15, config.ResizeWindowOptionVideoSize15.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize20, config.ResizeWindowOptionVideoSize20.Label()),
						},
						"resize", "scale", "fit",
					),
					SwitchRow(cfg, config.KeyUsePhysicalResolution,
						"Use physical resolution on HiDPI / Retina displays",
						"Scale 100% video size to physical pixels rather than logical DIPs.",
						"retina", "hidpi", "dpi", "resolution",
					),
					SwitchRow(cfg, config.KeyAlwaysFloatOnTop,
						"Always float on top while playing",
						"",
						"ontop", "pin", "float",
					),
					SwitchRow(cfg, config.KeyAlwaysShowOnTopIcon,
						"Always show on-top pin icon in title bar",
						"",
						"ontop", "icon", "pin",
					),
					SwitchRow(cfg, config.KeyUnlockWindowAspectRatio,
						"Unlock window aspect ratio",
						"Allow resizing the player window freely without locking to video aspect ratio.",
						"aspect", "resize",
					),
				},
			},
			{
				ID:    sectionID(PageUI, "On-Screen Controller"),
				Title: "On-Screen Controller",
				Items: []*Item{
					SelectRow(cfg, config.KeyArrowButtonAction,
						"Arrow button action",
						"Behavior of the left/right arrow buttons beside Play/Pause.",
						[]SelectOption{
							IntOpt(config.ArrowButtonActionSpeed, config.ArrowButtonActionSpeed.Label()),
							IntOpt(config.ArrowButtonActionPlaylist, config.ArrowButtonActionPlaylist.Label()),
							IntOpt(config.ArrowButtonActionSeek, config.ArrowButtonActionSeek.Label()),
						},
						"arrow", "speed", "playlist", "seek",
					),
					SwitchRow(cfg, config.KeyEnableControlBarAutoHide,
						"Auto-hide on-screen controller",
						"Fade out controls after pointer inactivity.",
						"osc", "autohide",
					),
					FloatRow(cfg, config.KeyControlBarAutoHideTimeout,
						"Auto-hide timeout",
						"Seconds of mouse inactivity before hiding the controller.",
						0, 60, 0.5, "s",
						"osc", "timeout",
					),
					SwitchRow(cfg, config.KeyShowChapterPos,
						"Show chapter tick marks on progress bar",
						"",
						"chapters", "slider",
					),
					SwitchRow(cfg, config.KeyShowRemainingTime,
						"Show remaining time instead of total duration",
						"",
						"remaining", "time",
					),
					SwitchRow(cfg, config.KeyScaleRemainingTime,
						"Scale remaining time by playback speed",
						"",
						"remaining", "speed",
					),
					SwitchRow(cfg, config.KeyDisablePlaySliderScrolling,
						"Disable scroll wheel over progress slider",
						"",
						"scroll", "slider",
					),
					SwitchRow(cfg, config.KeyDisableVolumeSliderScrolling,
						"Disable scroll wheel over volume slider",
						"",
						"scroll", "volume",
					),
				},
			},
			{
				ID:    sectionID(PageUI, "On-Screen Display"),
				Title: "On-Screen Display",
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableOSD,
						"Enable On-Screen Display (OSD)",
						"Show status messages for playback, volume, speed, and subtitle actions.",
						"osd", "overlay",
					),
					ExpandableSection("Suppress OSD messages", "Hide specific categories of OSD notifications.", false, []*Item{
						SwitchRow(cfg, config.KeyDisableOSDFileStartMsg, "File start / filename message", "", "osd", "filename"),
						SwitchRow(cfg, config.KeyDisableOSDPauseResumeMsgs, "Pause / Resume messages", "", "osd", "pause"),
						SwitchRow(cfg, config.KeyDisableOSDSeekMsg, "Seek messages", "", "osd", "seek"),
						SwitchRow(cfg, config.KeyDisableOSDSpeedMsg, "Speed change messages", "", "osd", "speed"),
					}, "osd", "suppress", "filename", "chapter"),
					FloatRow(cfg, config.KeyOsdAutoHideTimeout,
						"OSD auto-hide timeout",
						"",
						0.1, 30, 0.5, "s",
						"osd", "timeout",
					),
					FloatRow(cfg, config.KeyOsdTextSize,
						"OSD text size",
						"",
						8, 120, 1, "pt",
						"osd", "font size",
					),
					SwitchRow(cfg, config.KeyDisplayTimeAndBatteryInFullScreen,
						"Display clock, battery, and title in fullscreen",
						"",
						"fullscreen", "battery", "clock", "osd",
					),
				},
			},
			{
				ID:    sectionID(PageUI, "Thumbnails"),
				Title: "Thumbnails",
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableThumbnailPreview,
						"Enable timeline thumbnail preview",
						"Display decoded video frame previews when hovering the progress bar.",
						"thumbnail", "preview",
					),
					IntRow(cfg, config.KeyThumbnailWidth,
						"Thumbnail width",
						"Width in logical pixels for generated timeline thumbnails.",
						40, 640, "px",
						"thumbnail", "width",
					),
					IntRow(cfg, config.KeyMaxThumbnailPreviewCacheSize,
						"Maximum thumbnail cache size",
						"Disk space budget for cached timeline thumbnails.",
						0, 10000, "MB",
						"thumbnail", "cache",
					),
					SwitchRow(cfg, config.KeyEnableThumbnailForRemoteFiles,
						"Generate thumbnails for remote / network files",
						"",
						"thumbnail", "remote", "network",
					),
				},
			},
			{
				ID:    sectionID(PageUI, "Picture-in-Picture"),
				Title: "Picture-in-Picture",
				Items: []*Item{
					SelectRow(cfg, config.KeyWindowBehaviorWhenPip,
						"Window behavior when entering PiP",
						"",
						[]SelectOption{
							IntOpt(config.WindowBehaviorWhenPipDoNothing, config.WindowBehaviorWhenPipDoNothing.Label()),
							IntOpt(config.WindowBehaviorWhenPipHide, config.WindowBehaviorWhenPipHide.Label()),
							IntOpt(config.WindowBehaviorWhenPipMinimize, config.WindowBehaviorWhenPipMinimize.Label()),
						},
						"pip", "picture in picture",
					).WithIcon("pip"),
					SwitchRow(cfg, config.KeyPauseWhenPip,
						"Pause playback when closing PiP",
						"",
						"pip", "pause",
					).WithIcon("playpause-loop"),
					SwitchRow(cfg, config.KeyTogglePipByMinimizingWindow,
						"Enter PiP automatically when minimizing window",
						"",
						"pip", "minimize",
					).WithIcon("pip").WithNested(
						SwitchRow(cfg, config.KeyTogglePipByMinimizingWindowForVideoOnly,
							"Only enter PiP on minimize for video files",
							"",
							"pip", "video",
						),
					),
				},
			},
			{
				ID:    sectionID(PageUI, "Accessibility"),
				Title: "Accessibility",
				Items: []*Item{
					SwitchRow(cfg, config.KeyDisableAnimations,
						"Disable UI animations",
						"Reduce motion for OSC fades, sidebar transitions, and overlays.",
						"accessibility", "motion", "animations",
					).WithIcon("accessibility"),
				},
			},
		},
	}
}

func (w *SettingsWindow) renderGeometryEditor(rc *renderCtx) {
	cfg := w.deps.Config
	geoSig := bindPref(cfg, config.KeyInitialWindowSizePosition,
		func() string { return cfg.String(config.KeyInitialWindowSizePosition) },
		func(v string) { _ = cfg.Set(config.KeyInitialWindowSizePosition, v) },
	)
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.TextInput(geoSig).
			Placeholder("e.g. 1280x720+100+80 or 60%").
			Label("Initial window geometry").
			Style(s.Grow(1), settingsInputStyle(rc.sc))
		ui.Text(func() string {
			raw := geoSig.Get()
			if raw == "" {
				return "Default"
			}
			if _, ok := model.ParseGeometry(raw); ok {
				return "Valid"
			}
			return "Invalid"
		}).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
			p := rc.palette()
			raw := geoSig.Get()
			if raw == "" {
				return s.TextColor(p.TextMuted)
			}
			if _, ok := model.ParseGeometry(raw); ok {
				return s.TextColor(p.Accent)
			}
			return s.TextColor(p.Danger)
		}))
		ui.Button("Clear").OnClick(func() { geoSig.Set("") })
	})
}
