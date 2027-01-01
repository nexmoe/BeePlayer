package settings

import (
	"runtime"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *SettingsWindow) buildPagePlayback() *Page {
	cfg := w.deps.Config

	repeatOpts := []SelectOption{
		StrOpt(config.RepeatNone, i18n.T("settings.playback.repeat.none")),
		StrOpt(config.RepeatFile, i18n.T("settings.playback.repeat.file")),
		StrOpt(config.RepeatPlaylist, i18n.T("settings.playback.repeat.playlist")),
	}

	errorOpts := []SelectOption{
		StrOpt(config.PlaybackErrorShow, i18n.T("settings.playback.onError.show")),
		StrOpt(config.PlaybackErrorSkip, i18n.T("settings.playback.onError.skip")),
		StrOpt(config.PlaybackErrorClose, i18n.T("settings.playback.onError.close")),
		StrOpt(config.PlaybackErrorIgnore, i18n.T("settings.playback.onError.ignore")),
	}

	skipModeOpts := []SelectOption{
		StrOpt("button", i18n.T("settings.playback.skipModeButton")),
		StrOpt("auto", i18n.T("settings.playback.skipModeAuto")),
		StrOpt("off", i18n.T("settings.playback.skipModeOff")),
	}

	mediaServerBitrateOpts := []SelectOption{
		IntOpt(0, i18n.T("settings.playback.bitrateOriginal")),
		IntOpt(20, "20 Mbps"),
		IntOpt(10, "10 Mbps"),
		IntOpt(4, "4 Mbps"),
	}

	geoRow := ModalEditRow(ModalEditRowOptions{
		Title:          i18n.T("settings.ui.initialGeometry"),
		Icon:           "layout",
		PrefKey:        config.KeyInitialWindowSizePosition,
		DialogSubtitle: i18n.T("settings.ui.initialGeometryDesc"),
		DialogWidth:    460,
		Keywords:       []string{"geometry", "initial size", "initial window size", "initial position"},
		Summary: func() string {
			if raw := cfg.String(config.KeyInitialWindowSizePosition); raw != "" {
				return raw
			}
			return i18n.T("common.default")
		},
		RenderBody: func(rc *renderCtx, _ func()) {
			w.renderGeometryEditor(rc)
		},
	}).desktopOnly()

	secUnit := i18n.T("settings.playback.unitSec")
	mediumLabel := i18n.T("settings.playback.seekMediumCtrl")
	extraLargeLabel := i18n.T("settings.playback.seekExtraLargeCtrlAlt")
	if runtime.GOOS == "darwin" {
		mediumLabel = i18n.T("settings.playback.seekMediumCmd")
		extraLargeLabel = i18n.T("settings.playback.seekExtraLargeCmdOpt")
	}

	return &Page{
		ID:              PagePlayback,
		Title:           i18n.T("settings.playback.title"),
		Icon:            "playback",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PagePlayback, "Window & Speed"),
				Title: i18n.T("settings.playback.sec.windowSpeed"),
				Items: []*Item{
					// Card 1: Window Sizing on Open
					SelectRow(cfg, config.KeyResizeWindowTiming,
						i18n.T("settings.ui.resizeTiming"),
						i18n.T("settings.ui.resizeTimingDesc"),
						[]SelectOption{
							IntOpt(config.ResizeWindowTimingAlways, config.ResizeWindowTimingAlways.Label()),
							IntOpt(config.ResizeWindowTimingOnlyWhenOpen, config.ResizeWindowTimingOnlyWhenOpen.Label()),
							IntOpt(config.ResizeWindowTimingNever, config.ResizeWindowTimingNever.Label()),
						},
						"resize", "auto-resize", "timing", "window",
					).WithIcon("maximize").desktopOnly(),
					SelectRow(cfg, config.KeyResizeWindowOption,
						i18n.T("settings.playback.windowSize"),
						"",
						[]SelectOption{
							IntOpt(config.ResizeWindowOptionFitScreen, config.ResizeWindowOptionFitScreen.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize05, config.ResizeWindowOptionVideoSize05.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize10, config.ResizeWindowOptionVideoSize10.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize15, config.ResizeWindowOptionVideoSize15.Label()),
							IntOpt(config.ResizeWindowOptionVideoSize20, config.ResizeWindowOptionVideoSize20.Label()),
						},
						"resize", "auto-resize", "scale", "fit", "window size",
					).desktopOnly(),
					geoRow,
					SwitchRow(cfg, config.KeyResizeWindowOnceOnVideo,
						i18n.T("settings.playback.resizeOnceOnVideo"),
						"",
						"resize", "once", "video", "window",
					).desktopOnly(),
					SwitchRow(cfg, config.KeyCenterWindowOnStart,
						i18n.T("settings.playback.centerWindowOnStart"),
						"",
						"center", "window", "start", "position",
					).desktopOnly(),
					SwitchRow(cfg, config.KeyLockViewportToVideoSize,
						i18n.T("settings.playback.keepAspectRatio"),
						i18n.T("settings.playback.keepAspectRatioDesc"),
						"aspect", "ratio", "resize", "lock viewport", "unlock window aspect ratio",
					).WithIcon("ratio").desktopOnly(),

					CardBreak(),

					// Card 2: Speed & Error Handling
					boolSelectRow(cfg, config.KeySpeedAudioPitchCorrection,
						i18n.T("settings.playback.speedControlMode"),
						"",
						i18n.T("settings.playback.speedControlHighQuality"),
						i18n.T("settings.playback.speedControlFast"),
						"speed", "pitch", "tempo", "audio",
					).WithIcon("gauge"),
					floatWithDefaultRow(cfg, config.KeySpeedStep,
						i18n.T("settings.playback.speedStep"),
						"",
						0.01, 2.0, 0.1, 0.1, "×",
						"speed", "step", "rate", "unit",
					).WithIcon("sliders"),
					SwitchRow(cfg, config.KeyArrowHoldSpeedEnabled,
						i18n.T("settings.playback.arrowHoldSpeed"),
						i18n.T("settings.playback.arrowHoldSpeedDesc"),
						"speed", "hold", "long press", "arrow", "left", "right", "temporary", "slow", "fast",
					).WithIcon("fast-forward").WithNestedWhen(cfg, config.KeyArrowHoldSpeedEnabled,
						floatWithDefaultRow(cfg, config.KeyArrowHoldSpeedForward,
							i18n.T("settings.playback.arrowHoldSpeedForward"),
							"",
							1.0, 16.0, 0.25, 2.0, "×",
							"speed", "hold", "long press", "right arrow", "fast",
						),
						floatWithDefaultRow(cfg, config.KeyArrowHoldSpeedBackward,
							i18n.T("settings.playback.arrowHoldSpeedBackward"),
							"",
							0.1, 1.0, 0.1, 0.5, "×",
							"speed", "hold", "long press", "left arrow", "slow",
						),
					),
					SelectRow(cfg, config.KeyOnPlaybackError,
						i18n.T("settings.playback.onPlaybackError"),
						"",
						errorOpts,
						"error", "failure", "skip", "close",
					).WithIcon("info"),
				},
			},
			{
				ID:    sectionID(PagePlayback, "Repeat & Shuffle"),
				Title: i18n.T("settings.playback.sec.repeatShuffle"),
				Items: []*Item{
					SelectRow(cfg, config.KeyVideoRepeatMode,
						i18n.T("settings.playback.videoRepeat"),
						"",
						repeatOpts,
						"repeat", "loop", "video",
					).WithIcon("repeat").WithNested(
						SwitchRow(cfg, config.KeyVideoShuffle,
							i18n.T("settings.playback.videoShuffle"),
							"",
							"shuffle", "random", "video",
						),
					),
					SelectRow(cfg, config.KeyAudioRepeatMode,
						i18n.T("settings.playback.audioRepeat"),
						"",
						repeatOpts,
						"repeat", "loop", "audio",
					).WithIcon("music").WithNested(
						SwitchRow(cfg, config.KeyAudioShuffle,
							i18n.T("settings.playback.audioShuffle"),
							"",
							"shuffle", "random", "audio",
						),
					),
				},
			},
			{
				ID:    sectionID(PagePlayback, "Playback Behavior"),
				Title: i18n.T("settings.playback.sec.behavior"),
				Items: []*Item{
					// Card A: Opening, Pause & Resume
					ExpandableSection(i18n.T("settings.general.whenOpened"), "", false, []*Item{
						SwitchRow(cfg, config.KeyPauseWhenOpen, i18n.T("settings.general.pauseWhenOpen"), "", "open", "pause"),
						SwitchRow(cfg, config.KeyFullScreenWhenOpen, i18n.T("settings.general.fullscreenWhenOpen"), "", "open", "fullscreen").desktopOnly(),
						SwitchRow(cfg, config.KeyAutoSwitchToMusicMode, i18n.T("settings.general.autoMusicMode"), "", "music mode", "mini player", "audio").desktopOnly(),
					}, "open", "media", "when media is opened").WithIcon("doc-play"),
					ExpandableSection(i18n.T("settings.general.pauseResumeWhen"), "", false, []*Item{
						SwitchRow(cfg, config.KeyPauseWhenMinimized, i18n.T("settings.general.pauseWhenMinimized"), "", "minimize").desktopOnly(),
						SwitchRow(cfg, config.KeyPauseWhenInactive, i18n.T("settings.general.pauseWhenInactive"), "", "inactive", "focus").desktopOnly(),
						SwitchRow(cfg, config.KeyPlayWhenEnteringFullScreen, i18n.T("settings.general.playWhenEnteringFS"), "", "fullscreen").desktopOnly(),
						SwitchRow(cfg, config.KeyPauseWhenLeavingFullScreen, i18n.T("settings.general.pauseWhenLeavingFS"), "", "fullscreen").desktopOnly(),
						SwitchRow(cfg, config.KeyPauseWhenGoesToSleep, i18n.T("settings.general.pauseWhenSleep"), "", "sleep"),
					}, "pause", "resume", "triggers").WithIcon("playpause-loop"),
					SwitchRow(cfg, config.KeyResumeLastPosition,
						i18n.T("settings.playback.rememberVideoPos"),
						"",
						"resume", "watch later", "position", "video",
					).WithIcon("history"),
					SwitchRow(cfg, config.KeyResumeAudioPosition,
						i18n.T("settings.playback.rememberAudioPos"),
						"",
						"resume", "watch later", "position", "audio",
					).WithIcon("history"),

					CardBreak(),

					// Card B: Media Loading & Display
					SwitchRow(cfg, config.KeyAudioAutoLoadExternal,
						i18n.T("settings.playback.autoLoadExternalAudio"),
						"",
						"audio", "external", "auto-load", "track",
					).WithIcon("audio-lines"),
					SwitchRow(cfg, config.KeyPlaylistAutoAdd,
						i18n.T("settings.playback.loadAdjacentFiles"),
						"",
						"playlist", "auto-load", "folder", "episodes", "next", "previous",
					).WithIcon("playlist"),
					SwitchRow(cfg, config.KeyPlaylistAutoPlayNext,
						i18n.T("settings.playback.autoPlayNext"),
						"",
						"playlist", "autoplay", "next",
					).WithIcon("skip-forward"),
					SwitchRow(cfg, config.KeyAutoRotateVideo,
						i18n.T("settings.playback.autoRotateVideo"),
						"",
						"rotate", "orientation", "metadata",
					).WithIcon("rotate-cw"),
					SwitchRow(cfg, config.KeyUseMediaTitle,
						i18n.T("settings.playback.useMediaTitle"),
						"",
						"title", "metadata", "filename",
					).WithIcon("text"),
					SwitchRow(cfg, config.KeyShowTimeMilliseconds,
						i18n.T("settings.playback.showTimeMilliseconds"),
						"",
						"milliseconds", "time", "precision", "ms",
					).WithIcon("clock"),

					CardBreak(),

					// Card C: Idle & Completion
					SwitchRow(cfg, config.KeyPreventScreenSaver,
						i18n.T("settings.playback.preventScreenSaver"),
						"",
						"sleep", "screensaver", "awake",
					).WithIcon("sleep-slash").WithNested(
						SwitchRow(cfg, config.KeyAllowScreenSaverForAudio,
							i18n.T("settings.general.allowScreenSaverAudio"),
							"",
							"screensaver", "audio",
						),
					),
					SwitchRow(cfg, config.KeyHideCursorDuringPlayback,
						i18n.T("settings.playback.hideCursorDuringPlayback"),
						"",
						"cursor", "mouse", "pointer", "hide",
					).WithIcon("control").desktopOnly(),
					SwitchRow(cfg, config.KeyKeepOpenOnFileEnd,
						i18n.T("settings.general.keepOpenEnd"),
						"",
						"keep open", "finish", "eof",
					).WithIcon("window-keep"),
					SwitchRow(cfg, config.KeyTrashFileOnFinish,
						i18n.T("settings.playback.trashFileOnFinish"),
						i18n.T("settings.playback.trashFileOnFinishDesc"),
						"trash", "delete", "finish", "eof",
					).WithIcon("trash"),
				},
			},
			{
				ID:    sectionID(PagePlayback, "Intro & Media Servers"),
				Title: i18n.T("settings.playback.sec.mediaServers"),
				Items: []*Item{
					SelectRow(cfg, config.KeySkipIntroMode,
						i18n.T("settings.playback.skipIntroMode"),
						i18n.T("settings.playback.skipIntroModeDesc"),
						skipModeOpts,
						"skip", "intro", "opening", "segment", "media server",
					).WithIcon("skip-forward"),
					SelectRow(cfg, config.KeySkipOutroMode,
						i18n.T("settings.playback.skipOutroMode"),
						i18n.T("settings.playback.skipOutroModeDesc"),
						skipModeOpts,
						"skip", "outro", "credits", "ending", "segment", "media server",
					).WithIcon("fast-forward"),
					SelectRow(cfg, config.KeyMediaServerMaxBitrateMbps,
						i18n.T("settings.playback.mediaServerMaxBitrate"),
						i18n.T("settings.playback.mediaServerMaxBitrateDesc"),
						mediaServerBitrateOpts,
						"bitrate", "transcode", "direct play", "jellyfin", "emby", "plex", "media server", "quality", "bandwidth",
					).WithIcon("server"),
				},
			},
			{
				ID:    sectionID(PagePlayback, "Seek Intervals"),
				Title: i18n.T("settings.playback.sec.seekIntervals"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyPauseWhileSeeking,
						i18n.T("settings.playback.pauseWhileSeeking"),
						"",
						"pause", "drag", "seek", "scrub",
					).WithIcon("playpause-loop"),
					InlineRow(
						i18n.T("settings.playback.seekIntervalsHeading"),
						i18n.T("settings.playback.seekIntervalsDesc"),
						nil,
						"seek", "jump", "interval", "arrow", "time",
					).WithIcon("fast-forward").WithNested(
						floatWithDefaultRow(cfg, config.KeySeekStepNormal,
							i18n.T("settings.playback.seekNormal"),
							"",
							0.5, 3600, 1, 5, secUnit,
							"seek", "jump", "interval", "arrow", "left", "right",
						),
						floatWithDefaultRow(cfg, config.KeySeekStepMedium,
							mediumLabel,
							"",
							0.5, 3600, 5, 30, secUnit,
							"seek", "jump", "interval", "arrow", "cmd", "ctrl",
						),
						floatWithDefaultRow(cfg, config.KeySeekStepLarge,
							i18n.T("settings.playback.seekLarge"),
							"",
							0.5, 3600, 10, 60, secUnit,
							"seek", "jump", "interval", "arrow", "shift",
						),
						floatWithDefaultRow(cfg, config.KeySeekStepExtraLarge,
							extraLargeLabel,
							"",
							0.5, 3600, 30, 300, secUnit,
							"seek", "jump", "interval", "arrow", "alt", "opt",
						),
					),
					SwitchRow(cfg, config.KeySeekUseKeyframes,
						i18n.T("settings.playback.seekUseKeyframes"),
						i18n.T("settings.playback.seekUseKeyframesDesc"),
						"seek", "keyframe", "scrub", "fast",
					).WithIcon("layers"),
				},
			},
			{
				ID:    sectionID(PagePlayback, "Picture-in-Picture"),
				Title: i18n.T("settings.ui.sec.pip"),
				Items: []*Item{
					SelectRow(cfg, config.KeyWindowBehaviorWhenPip,
						i18n.T("settings.ui.pipBehavior"),
						"",
						[]SelectOption{
							IntOpt(config.WindowBehaviorWhenPipDoNothing, config.WindowBehaviorWhenPipDoNothing.Label()),
							IntOpt(config.WindowBehaviorWhenPipHide, config.WindowBehaviorWhenPipHide.Label()),
							IntOpt(config.WindowBehaviorWhenPipMinimize, config.WindowBehaviorWhenPipMinimize.Label()),
						},
						"pip", "picture in picture",
					).WithIcon("pip").desktopOnly(),
					SwitchRow(cfg, config.KeyPauseWhenPip,
						i18n.T("settings.ui.pipPause"),
						"",
						"pip", "pause",
					).WithIcon("playpause-loop"),
					SwitchRow(cfg, config.KeyTogglePipByMinimizingWindow,
						i18n.T("settings.ui.pipMinimize"),
						"",
						"pip", "minimize",
					).WithIcon("pip").desktopOnly().WithNested(
						SwitchRow(cfg, config.KeyTogglePipByMinimizingWindowForVideoOnly,
							i18n.T("settings.ui.pipMinimizeVideoOnly"),
							"",
							"pip", "video",
						).desktopOnly(),
					),
				},
			},
		},
	}
}

// boolSelectRow binds a boolean preference to a two-choice Kubai SelectNamed dropdown.
func boolSelectRow(cfg *config.Store, key config.Key, title, desc, trueLabel, falseLabel string, keywords ...string) *Item {
	kws := append(slices.Clone(keywords), trueLabel, falseLabel)
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    kws,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() string {
				if cfg.Bool(key) {
					return "true"
				}
				return "false"
			},
			func(v string) {
				_ = cfg.Set(key, v == "true")
			},
		)
		values := []string{"true", "false"}
		renderSelectOrDrawerRow(rc, it.Icon, title, desc, key, sig, values, func(v string) string {
			if v == "true" {
				return trueLabel
			}
			return falseLabel
		}, 208, 260)
	}
	return it
}

// floatWithDefaultRow binds a float64 preference in clean browse mode (clickable row
// with formatted value summary + chevron) and edits inside the unified dialog/drawer
// with a NumberInput and a Default reset action.
func floatWithDefaultRow(
	cfg *config.Store,
	key config.Key,
	title, desc string,
	minVal, maxVal, step, defaultVal float64,
	unit string,
	keywords ...string,
) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    slices.Clone(keywords),
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() float64 { return cfg.Float(key) },
			func(v float64) { _ = cfg.Set(key, v) },
		)
		draft := ui.NewSignal(sig.Peek())
		save := func(closeFn func()) {
			sig.Set(draft.Peek())
			closeFn()
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			PrefKey:        key,
			DialogTitle:    title,
			DialogSubtitle: desc,
			DialogWidth:    420,
			Summary: func() string {
				return formatNumberValue(sig.Get(), unit)
			},
			OnOpen: func() {
				draft.Set(sig.Peek())
			},
			RenderBody: func(rc *renderCtx, _ func()) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					num := ui.NumberInput(draft, minVal, maxVal, step, ui.NumberInputOptions{KeepPrecision: true}).
						Label(title + " Input").
						Style(s.Grow(1), s.Height(38), s.MinHeight(38), s.FontFeatures("tnum"))
					if rc.disabled != nil {
						num.Disabled(rc.disabled)
					}
					if unit != "" {
						ui.Text(unit).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.NoShrink(true),
							s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().textSecondary)
							}),
						)
					}
				})
			},
			RenderFooterLeading: func(rc *renderCtx, _ func()) {
				resetBtn := studio.Button(i18n.T("settings.playback.defaultBtn"), studio.ButtonGhost, rc.studioColors, func() {
					draft.Set(defaultVal)
					sig.Set(defaultVal)
				})
				resetBtn.Label(i18n.Tf("settings.playback.resetDefault", map[string]any{"name": title}))
				if rc.disabled != nil {
					resetBtn.Disabled(rc.disabled)
				}
			},
			RenderFooter: func(rc *renderCtx, closeFn func()) {
				studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, rc.studioColors, closeFn)
				studio.Button(i18n.T("common.save"), studio.ButtonPrimary, rc.studioColors, func() { save(closeFn) })
			},
		})
		row.Render(rc)
	}
	return it
}

func (w *SettingsWindow) renderGeometryEditor(rc *renderCtx) {
	cfg := w.deps.Config
	geoSig := bindPref(cfg, config.KeyInitialWindowSizePosition,
		func() string { return cfg.String(config.KeyInitialWindowSizePosition) },
		func(v string) { _ = cfg.Set(config.KeyInitialWindowSizePosition, v) },
	)
	geoRowStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(8)}
	if rc.isCompact() {
		geoRowStyle = append(geoRowStyle, s.Wrap(true))
	}
	ui.Row().Style(geoRowStyle...).Children(func() {
		inp := ui.TextInput(geoSig).
			Placeholder(i18n.T("settings.ui.initialGeometryPlaceholder")).
			Label(i18n.T("settings.ui.initialGeometryLabel"))
		if rc.isCompact() {
			inp.Style(s.Grow(1), s.MinWidth(140), kubaiInputStyle(rc.sc))
		} else {
			inp.Style(s.Grow(1), kubaiInputStyle(rc.sc))
		}
		ui.Badge(func() string {
			raw := geoSig.Get()
			if raw == "" {
				return i18n.T("common.default")
			}
			if _, ok := model.ParseGeometry(raw); ok {
				return i18n.T("common.valid")
			}
			return i18n.T("common.invalid")
		}).Style(
			s.Height(22),
			s.Padding(0, 8),
			s.Radius(999),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.FontSize(11.5),
			s.FontWeight(s.Medium),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				raw := geoSig.Get()
				if raw == "" {
					return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
				}
				if _, ok := model.ParseGeometry(raw); ok {
					return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
				}
				return s.Of(s.Background(sc.danger.Alpha(0.14)), s.TextColor(sc.danger))
			}),
		)
		ui.Button(i18n.T("common.clear")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { geoSig.Set("") })
	})
}
