package settings

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var allToolbarButtons = []struct {
	Button config.ToolBarButton
	Icon   string
}{
	{config.ToolBarButtonSettings, "settings"},
	{config.ToolBarButtonPlaylist, "playlist"},
	{config.ToolBarButtonPip, "pip"},
	{config.ToolBarButtonFullScreen, "fullscreen"},
	{config.ToolBarButtonMusicMode, "music"},
	{config.ToolBarButtonSubTrack, "subtitles"},
	{config.ToolBarButtonScreenshot, "screenshot"},
	{config.ToolBarButtonPlugins, "plugins"},
	{config.ToolBarButtonLiveText, "livetext"},
}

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
					ExpandableSection("Liquid Glass", "Configure cross-platform GPU Liquid Glass surfaces independently.", true, []*Item{
						SwitchRow(cfg, config.KeyUseLiquidGlassOSC, "Playback Controls (OSC)", "Use Liquid Glass for floating and docked control bars.", "glass", "osc"),
						SwitchRow(cfg, config.KeyUseLiquidGlassOSD, "On-Screen Display (OSD)", "Use Liquid Glass for OSD notifications and previews.", "glass", "osd"),
						SwitchRow(cfg, config.KeyUseLiquidGlassSidebar, "Sidebar", "Use Liquid Glass for the unified right sidebar.", "glass", "sidebar"),
					}, "liquid glass", "blur", "material").WithIcon("sparkles"),
					SwitchRow(cfg, config.KeyCompactUI,
						"Compact interface",
						"Use tighter spacing and smaller controls across player chrome.",
						"compact", "density",
					).WithIcon("layout"),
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
					CustomRow("OSC Layout",
						"Choose one of IINA's four on-screen controller layouts.",
						func(rc *renderCtx) { w.renderOSCLayoutCards(rc) },
						"osc", "floating", "top", "bottom", "minimal", "layout",
					),
					CustomRow("Toolbar Buttons (up to 5)",
						"Toggle and reorder quick-access buttons shown on the on-screen controller.",
						func(rc *renderCtx) { w.renderOSCToolbarEditor(rc) },
						"toolbar", "buttons", "osc", "customize",
					),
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
					SwitchRow(cfg, config.KeyControlBarStickToCenter,
						"Snap floating controller to horizontal center",
						"",
						"osc", "center",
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
			Style(s.Grow(1))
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

func (w *SettingsWindow) renderOSCLayoutCards(rc *renderCtx) {
	cfg := w.deps.Config
	oscSig := bindPref(cfg, config.KeyOscPosition,
		func() config.OSCPosition { return config.OSCPosition(cfg.Int(config.KeyOscPosition)) },
		func(v config.OSCPosition) { _ = cfg.Set(config.KeyOscPosition, v) },
	)
	layouts := []struct {
		Pos  config.OSCPosition
		Desc string
	}{
		{config.OSCPositionFloating, "Draggable pill"},
		{config.OSCPositionTop, "Under titlebar"},
		{config.OSCPositionBottom, "Full-width bar"},
		{config.OSCPositionMinimal, "Slim overlay"},
	}

	ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		for _, item := range layouts {
			pos := item.Pos
			desc := item.Desc
			ui.ButtonBase().Label("OSC Layout " + pos.Label()).OnClick(func() {
				oscSig.Set(pos)
			}).Style(
				s.Grow(1),
				s.Padding(10, 8),
				s.Radius(10),
				s.BorderWidth(1.5),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					p := rc.palette()
					if oscSig.Get() == pos {
						return s.Of(s.Background(p.Accent.Alpha(0.16)), s.BorderColor(p.Accent))
					}
					return s.Of(s.Background(p.ElevatedBg), s.BorderColor(p.BorderSubtle), s.Hover(s.BorderColor(p.BorderStrong)))
				}),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					// Mini schematic preview of the OSC position inside a player frame
					ui.Column().Style(
						s.Width(s.Fill),
						s.Height(42),
						s.Radius(6),
						s.Padding(4),
						s.Dynamic(func() s.Attr {
							p := rc.palette()
							justify := s.End
							switch pos {
							case config.OSCPositionTop:
								justify = s.Start
							case config.OSCPositionFloating:
								justify = s.End
							}
							return s.Of(
								s.Background(p.WindowBg),
								s.BorderWidth(1),
								s.BorderColor(p.BorderSubtle),
								s.Justify(justify),
								s.Align(s.Center),
							)
						}),
					).Children(func() {
						barW := s.Fill
						barH := float32(8)
						if pos == config.OSCPositionFloating {
							barW = s.Percent(72)
							barH = 10
						} else if pos == config.OSCPositionMinimal {
							barW = s.Percent(52)
							barH = 5
						}
						ui.Box().Style(
							s.Width(barW),
							s.Height(barH),
							s.Radius(4),
							s.Dynamic(func() s.Attr {
								p := rc.palette()
								if oscSig.Get() == pos {
									return s.Background(p.Accent)
								}
								return s.Background(p.TextMuted)
							}),
						)
					})
					ui.Text(pos.Label()).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextPrimary)
					}))
					ui.Text(desc).Style(s.FontSize(10.5), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextMuted)
					}))
				})
			})
		}
	})
}

func (w *SettingsWindow) renderOSCToolbarEditor(rc *renderCtx) {
	cfg := w.deps.Config
	readButtons := func() []config.ToolBarButton {
		var btns []config.ToolBarButton
		_ = cfg.JSON(config.KeyControlBarToolbarButtons, &btns)
		return btns
	}
	buttonsSig := ui.NewSignalFunc(readButtons(), slices.Equal[[]config.ToolBarButton])
	dispatch := uiDispatcher()
	unsub := cfg.Subscribe(config.KeyControlBarToolbarButtons, func(config.Key, any) {
		next := readButtons()
		dispatch(func() { buttonsSig.Set(next) })
	})
	ui.OnCleanup(unsub)

	updateButtons := func(next []config.ToolBarButton) {
		if len(next) > 5 {
			next = next[:5]
		}
		_ = cfg.Set(config.KeyControlBarToolbarButtons, next)
		buttonsSig.Set(next)
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		// Active toolbar preview strip
		ui.Dynamic(func() {
			active := buttonsSig.Get()
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(8, 10),
				s.Radius(8),
				s.Gap(6),
				s.Wrap(true),
				s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					p := rc.palette()
					return s.Of(s.Background(p.ElevatedBg), s.BorderWidth(1), s.BorderColor(p.BorderSubtle))
				}),
			).Children(func() {
				if len(active) == 0 {
					ui.Text("No toolbar buttons selected").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.palette().TextMuted)
					}))
					return
				}
				for i, btn := range active {
					idx := i
					b := btn
					ui.Row().Style(
						s.Padding(4, 8),
						s.Radius(6),
						s.Gap(5),
						s.Align(s.Center),
						s.Dynamic(func() s.Attr {
							p := rc.palette()
							return s.Of(s.Background(p.Accent.Alpha(0.18)), s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.45)))
						}),
					).Children(func() {
						ui.Icon(theme.Icon(toolbarButtonIcon(b))).Style(s.Width(13), s.Height(13))
						ui.Text(b.Label()).Style(s.FontSize(11.5))
						if idx > 0 {
							ui.Button("←").Label("Move " + b.Label() + " left").OnClick(func() {
								cur := slices.Clone(buttonsSig.Peek())
								cur[idx-1], cur[idx] = cur[idx], cur[idx-1]
								updateButtons(cur)
							}).Style(s.Padding(1, 4), s.FontSize(10.5))
						}
						ui.Button("×").Label("Remove " + b.Label()).OnClick(func() {
							cur := slices.Clone(buttonsSig.Peek())
							cur = append(cur[:idx], cur[idx+1:]...)
							updateButtons(cur)
						}).Style(s.Padding(1, 4), s.FontSize(10.5))
					})
				}
			})
		})

		// All 9 IINA toolbar buttons palette
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
			for _, item := range allToolbarButtons {
				btn := item.Button
				iconName := item.Icon
				ui.Button("").Label("Toggle toolbar " + btn.Label()).OnClick(func() {
					cur := slices.Clone(buttonsSig.Peek())
					if pos := slices.Index(cur, btn); pos >= 0 {
						cur = append(cur[:pos], cur[pos+1:]...)
						updateButtons(cur)
						return
					}
					if len(cur) >= 5 {
						return
					}
					cur = append(cur, btn)
					updateButtons(cur)
				}).Style(
					s.Padding(5, 9),
					s.Radius(6),
					s.Gap(5),
					s.Dynamic(func() s.Attr {
						p := rc.palette()
						if slices.Contains(buttonsSig.Get(), btn) {
							return s.Of(s.Background(p.Accent), s.TextColor(p.AccentText))
						}
						return s.Of(s.Background(p.ControlBg), s.TextColor(p.TextPrimary))
					}),
				).Children(func() {
					ui.Icon(theme.Icon(iconName)).Style(s.Width(13), s.Height(13))
					ui.Text(btn.Label()).Style(s.FontSize(11.5))
				})
			}
		})
	})
}

func toolbarButtonIcon(b config.ToolBarButton) string {
	for _, it := range allToolbarButtons {
		if it.Button == b {
			return it.Icon
		}
	}
	return "circle"
}
