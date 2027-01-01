package settings

import (
	"errors"
	"os"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// StoragePageState holds live feedback messages for storage folder and cache actions.
type StoragePageState struct {
	w            *SettingsWindow
	status       *ui.Signal[storageFeedback]
	folderStatus *ui.Signal[storageFeedback]
}

type storageFeedback struct {
	key, folderKey, path, detail string
	textOverride                 string
	isErr                        bool
}

func (f storageFeedback) active() bool {
	return f.key != "" || f.textOverride != ""
}

func (f storageFeedback) text() string {
	if f.textOverride != "" {
		return f.textOverride
	}
	if f.folderKey != "" {
		return i18n.Tf(f.key, map[string]any{"folder": i18n.T(f.folderKey)})
	}
	return i18n.Tf(f.key, map[string]any{"path": f.path, "error": f.detail})
}

func newStoragePageState(w *SettingsWindow) *StoragePageState {
	return &StoragePageState{
		w:            w,
		status:       ui.NewSignal(storageFeedback{}),
		folderStatus: ui.NewSignal(storageFeedback{}),
	}
}

func (st *StoragePageState) setMessage(msg string, isErr bool) {
	st.status.Set(storageFeedback{textOverride: msg, isErr: isErr})
	if msg == "" {
		return
	}
	if isErr {
		st.w.toastError(msg)
		return
	}
	st.w.toastSuccess(msg)
}

func (st *StoragePageState) setFolderStatus(fb storageFeedback) {
	st.folderStatus.Set(fb)
	if !fb.active() {
		return
	}
	if fb.isErr {
		st.w.toastError(fb.text())
		return
	}
	st.w.toastSuccess(fb.text())
}

func storageFolderKey(kind config.StorageFolderKind) config.Key {
	switch kind {
	case config.StorageDefaultOpen:
		return config.KeyDefaultOpenFolder
	case config.StorageTemp:
		return config.KeyTempStorageFolder
	case config.StoragePlaylists:
		return config.KeyPlaylistFolder
	case config.StorageSubtitles:
		return config.KeySubStorageFolder
	case config.StorageScreenshots:
		return config.KeyScreenshotFolder
	case config.StorageRecordVideo:
		return config.KeyRecordVideoFolder
	case config.StorageRecordAudio:
		return config.KeyRecordAudioFolder
	case config.StorageRecordStream:
		return config.KeyRecordStreamFolder
	case config.StorageRecordLive:
		return config.KeyRecordLiveFolder
	default:
		return ""
	}
}

func (w *SettingsWindow) openStorageFolder(kind config.StorageFolderKind, folderKey string) error {
	dir := config.ConfiguredStorageFolder(w.deps.Config, kind)
	if dir == "" {
		feedback := storageFeedback{key: "settings.storage.noFolder", folderKey: folderKey, isErr: true}
		w.storageState.setFolderStatus(feedback)
		return errors.New(feedback.text())
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.storageState.setFolderStatus(storageFeedback{key: "settings.storage.createFailed", path: dir, detail: err.Error(), isErr: true})
		return err
	}
	if err := w.deps.Extras.OpenInFileManager(dir); err != nil {
		w.storageState.setFolderStatus(storageFeedback{key: "settings.storage.openFailed", path: dir, detail: err.Error(), isErr: true})
		return err
	}
	w.storageState.setFolderStatus(storageFeedback{})
	return nil
}

func (w *SettingsWindow) storageFolderRow(kind config.StorageFolderKind, titleKey, desc, icon string, nested ...*Item) *Item {
	cfg := w.deps.Config
	key := storageFolderKey(kind)
	defaultDir := config.DefaultStorageFolder(kind)

	title := i18n.T(titleKey)
	it := &Item{
		Title:    title,
		Icon:     icon,
		Keywords: []string{"storage", "folder", "directory", "path", string(kind)},
		PrefKey:  key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() string { return cfg.String(key) },
			func(v string) { _ = cfg.Set(key, v) },
		)
		draft := ui.NewSignal(sig.Peek())

		save := func(closeFn func()) {
			_ = cfg.Set(key, strings.TrimSpace(draft.Peek()))
			closeFn()
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			PrefKey:        key,
			DialogTitle:    title,
			DialogSubtitle: desc,
			DialogWidth:    460,
			Summary: func() string {
				if v := strings.TrimSpace(sig.Get()); v != "" {
					return v
				}
				return i18n.T("common.default")
			},
			OnOpen: func() {
				draft.Set(sig.Peek())
			},
			RenderBody: func(rc *renderCtx, closeFn func()) {
				inp := studio.TextInput(draft, rc.studioColors).
					Placeholder(defaultDir).
					OnSubmit(func() { save(closeFn) })
				inp.Label(i18n.Tf("settings.storage.folderPath", map[string]any{"folder": title}))
				inp.Style(s.Width(s.Fill))

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					chooseBtn := ui.Button(i18n.T("common.choose")).
						Label(i18n.Tf("settings.storage.chooseFolder", map[string]any{"folder": title})).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							if !mygo.App.IsReady() {
								return
							}
							go func() {
								paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
									Parent:    w.Window(),
									Title:     title,
									Directory: true,
								})
								if err == nil && len(paths) > 0 && paths[0] != "" {
									w.postMain(func() { draft.Set(paths[0]) })
								}
							}()
						})

					openBtn := ui.Button(i18n.T("common.open")).
						Label(i18n.Tf("settings.storage.openFolder", map[string]any{"folder": title})).
						Tooltip(i18n.T("settings.storage.revealFolder")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							_ = w.openStorageFolder(kind, titleKey)
						})

					if rc.disabled != nil {
						inp.Disabled(rc.disabled)
						chooseBtn.Disabled(rc.disabled)
						openBtn.Disabled(rc.disabled)
					}
				})
			},
			RenderFooterLeading: func(rc *renderCtx, closeFn func()) {
				resetBtn := studio.Button(i18n.T("common.reset"), studio.ButtonGhost, rc.studioColors, func() {
					if err := config.ResetStorageFolder(cfg, kind); err != nil {
						w.storageState.setFolderStatus(storageFeedback{key: "settings.storage.resetFailed", detail: err.Error(), isErr: true})
						return
					}
					draft.Set("")
					w.storageState.setFolderStatus(storageFeedback{})
				})
				resetBtn.Label(i18n.Tf("settings.storage.resetFolder", map[string]any{"folder": title}))
			},
			RenderFooter: func(rc *renderCtx, closeFn func()) {
				studio.Button(i18n.T("common.cancel"), studio.ButtonSecondary, rc.studioColors, closeFn)
				studio.Button(i18n.T("common.save"), studio.ButtonPrimary, rc.studioColors, func() { save(closeFn) })
			},
		})
		row.Render(rc)
	}

	if len(nested) > 0 {
		it.WithNested(nested...)
	}
	return it
}

func (w *SettingsWindow) buildPageStorage() *Page {
	cfg := w.deps.Config
	st := w.storageState
	us := w.utilitiesState
	const (
		cacheBadgeMinW    = float32(72)
		cacheClearBtnMinW = float32(68)
	)
	cacheSizeTextStyle := func(rc *renderCtx) s.Attr {
		return s.Of(
			s.FontSize(13),
			s.FontFeatures("tnum"),
			s.MinWidth(cacheBadgeMinW),
			s.TextAlign(s.End),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
		)
	}

	return &Page{
		ID:              PageStorage,
		Title:           i18n.T("settings.storage.title"),
		Icon:            "storage",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageStorage, "Clear Cache"),
				Title: i18n.T("settings.utilities.sec.clearCache"),
				Items: []*Item{
					InlineRow(
						i18n.T("settings.storage.artworkCache"),
						i18n.T("settings.storage.artworkCacheDesc"),
						func(rc *renderCtx) {
							ui.Text(us.artworkCacheMB).Style(cacheSizeTextStyle(rc))
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.storage.clearArtworkLabel")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if err := w.clearArtworkCache(); err != nil {
										st.setMessage(i18n.Tf("settings.storage.artworkClearFailed", map[string]any{"err": err.Error()}), true)
										return
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.storage.artworkCleared"), false)
								})
						},
						"artwork", "poster", "cover", "scrape", "scraper", "metadata", "cache", "clear", "library", "刮削", "刮搜", "海报", "剧照",
					).WithIcon("appearance"),
					InlineRow(i18n.T("settings.utilities.thumbCache"),
						i18n.T("settings.utilities.thumbCacheDesc"),
						func(rc *renderCtx) {
							ui.Text(us.thumbCacheMB).Style(cacheSizeTextStyle(rc))
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.utilities.clearThumbLabel")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if w.deps.ThumbCache != nil {
										if err := w.deps.ThumbCache.Clear(); err != nil {
											st.setMessage(i18n.Tf("settings.utilities.thumbClearFailed", map[string]any{"err": err.Error()}), true)
											return
										}
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.utilities.thumbCleared"), false)
								})
						},
						"thumbnail", "thumbnail cache", "cache", "clear", "clear thumbnail cache", "disk",
					).WithIcon("hard-drive"),
					InlineRow(i18n.T("settings.utilities.subCache"),
						i18n.T("settings.utilities.subCacheDesc"),
						func(rc *renderCtx) {
							ui.Text(us.subCacheMB).Style(cacheSizeTextStyle(rc))
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.utilities.clearSubLabel")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if err := clearDirectoryContents(w.deps.SubCacheDir); err != nil {
										st.setMessage(i18n.Tf("settings.utilities.subClearFailed", map[string]any{"err": err.Error()}), true)
										return
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.utilities.subCleared"), false)
								})
						},
						"subtitle", "cache", "clear", "clear subtitle cache",
					).WithIcon("subtitles"),
					InlineRow(
						i18n.T("settings.storage.pluginTempCache"),
						i18n.T("settings.storage.pluginTempCacheDesc"),
						func(rc *renderCtx) {
							ui.Text(us.pluginTempCacheMB).Style(cacheSizeTextStyle(rc))
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.storage.clearPluginTempLabel")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if err := w.clearPluginTempCache(); err != nil {
										st.setMessage(i18n.Tf("settings.storage.pluginTempClearFailed", map[string]any{"err": err.Error()}), true)
										return
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.storage.pluginTempCleared"), false)
								})
						},
						"plugin", "temp", "temporary", "cache", "clear", "插件", "临时缓存",
					).WithIcon("plugins"),
					InlineRow(
						i18n.T("settings.storage.streamSegments"),
						i18n.T("settings.storage.streamSegmentsDesc"),
						func(rc *renderCtx) {
							ui.Text(us.segmentMB).Style(cacheSizeTextStyle(rc))
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.storage.clearSegments")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if err := player.StreamDiskCache(cfg).Clear(); err != nil {
										st.setMessage(i18n.Tf("settings.storage.allCachesClearFailed", map[string]any{"err": err.Error()}), true)
										return
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.storage.segmentsCleared"), false)
								})
						},
						"hls", "stream", "segments", "分片",
					).WithIcon("hard-drive"),
					InlineRow(
						i18n.T("settings.storage.clearAllCaches"),
						i18n.T("settings.storage.clearAllCachesDesc"),
						func(rc *renderCtx) {
							ui.Text(us.totalCacheMB).Style(cacheSizeTextStyle(rc))
							ui.Button(i18n.T("settings.storage.clearAllBtn")).
								Label(i18n.T("settings.storage.clearAllCachesLabel")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if err := w.clearAllCaches(); err != nil {
										us.RefreshStats()
										st.setMessage(i18n.Tf("settings.storage.allCachesClearFailed", map[string]any{"err": err.Error()}), true)
										return
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.storage.allCachesCleared"), false)
								})
						},
						"cache", "clear", "clear all", "artwork", "thumbnail", "subtitle", "plugin", "全部缓存",
					).WithIcon("rotate-ccw"),

					CardBreak(),

					InlineRow(i18n.T("settings.utilities.history"),
						i18n.T("settings.utilities.historyDesc"),
						func(rc *renderCtx) {
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.utilities.clearHistoryLabel")).
								Style(kubaiDangerBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									if w.deps.History != nil {
										if err := w.deps.History.Clear(); err != nil {
											st.setMessage(i18n.Tf("settings.utilities.historyClearFailed", map[string]any{"err": err.Error()}), true)
											return
										}
									}
									st.setMessage(i18n.T("settings.utilities.historyCleared"), false)
								})
						},
						"history", "clear", "clear playback history",
					).WithIcon("trash"),
				},
			},
			{
				ID:    sectionID(PageStorage, "Streaming Cache"),
				Title: i18n.T("settings.storage.sec.streamingCache"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableCache,
						i18n.T("settings.network.enableCache"),
						i18n.T("settings.network.enableCacheDesc"),
						"cache", "buffer", "stream", "streaming", "流媒体", "播放缓存",
					).WithIcon("hard-drive"),
					scaledIntRow(cfg, config.KeyDefaultCacheSize,
						i18n.T("settings.network.maxCache"),
						i18n.T("settings.network.maxCacheDesc"),
						0, 4096, 50, 1024, "MB",
						"cache", "size", "memory", "stream", "streaming", "流媒体",
					),
					IntRow(cfg, config.KeySecPrefech,
						i18n.T("settings.network.secPrefetch"),
						i18n.T("settings.network.secPrefetchDesc"),
						0, 86400, "s",
						"prefetch", "read-ahead", "cache", "stream", "streaming",
					),
					IntRow(cfg, config.KeyPausedReadAhead, i18n.T("settings.network.pausedReadAhead"), "", 0, 86400, "s", "pause", "buffer"),
					IntRow(cfg, config.KeyRewindSeconds, i18n.T("settings.network.rewindSeconds"), i18n.T("settings.network.rewindDesc"), 0, 600, "s", "rewind", "buffer"),
					SwitchRow(cfg, config.KeyCachePauseInitial,
						i18n.T("settings.network.cachePauseInitial"),
						"",
						"cache", "pause", "stream", "streaming",
					),
					IntRow(cfg, config.KeyStartupSeconds, i18n.T("settings.network.startupSeconds"), "", 0, 120, "s", "startup", "buffer"),
					FloatRow(cfg, config.KeyCachePauseWait,
						i18n.T("settings.network.cachePauseWait"),
						i18n.T("settings.network.cachePauseWaitDesc"),
						0, 120, 0.5, "s",
						"cache", "wait", "stream", "streaming",
					),

					SwitchRow(cfg, config.KeyHLSPreload,
						i18n.T("settings.network.hlsPreload"), i18n.T("settings.network.hlsPreloadDesc"),
						"hls", "m3u8", "prefetch", "分片",
					),
					SwitchRow(cfg, config.KeyAdaptiveBuffer,
						i18n.T("settings.network.adaptiveBuffer"), i18n.T("settings.network.adaptiveBufferDesc"),
						"adaptive", "buffer", "stall", "卡顿",
					),
					SwitchRow(cfg, config.KeyAutoFailover, i18n.T("settings.network.autoFailover"), i18n.T("settings.network.autoFailoverDesc"), "source", "failover", "换源"),
					SwitchRow(cfg, config.KeyPreloadNext, i18n.T("settings.network.preloadNext"), i18n.T("settings.network.preloadNextDesc"), "preload", "episode", "下一集"),
					SwitchRow(cfg, config.KeyDiskBuffer,
						i18n.T("settings.network.diskBuffer"), i18n.T("settings.network.diskBufferDesc"),
						"disk", "cache", "temp", "磁盘",
					),

					scaledIntRow(cfg, config.KeyStreamDiskBudgetMB, i18n.T("settings.network.streamDiskBudgetMB"), i18n.T("settings.network.diskBudgetDesc"), 0, 102400, 50, 1, "MB", "disk", "cache", "hls", "分片"),
					CardBreak(),

					SwitchRow(cfg, config.KeyShowBufferingThrobber,
						i18n.T("settings.network.bufferingIndicator"),
						"",
						"buffering", "spinner", "cache", "stream",
					).WithIcon("eye"),
					SwitchRow(cfg, config.KeyShowSeekingThrobber,
						i18n.T("settings.network.seekingIndicator"),
						"",
						"seeking", "spinner", "cache", "stream",
					).WithIcon("fast-forward"),
				},
			},
			{
				ID:    sectionID(PageStorage, "Screenshots"),
				Title: i18n.T("settings.general.sec.screenshots"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyScreenshotSaveToFile,
						i18n.T("settings.general.screenshotSave"),
						"",
						"screenshot", "save", "file",
					).WithIcon("camera"),
					SelectRow(cfg, config.KeyScreenshotFormat,
						i18n.T("settings.general.screenshotFormat"),
						"",
						[]SelectOption{
							IntOpt(config.ScreenshotFormatPng, config.ScreenshotFormatPng.Label()),
							IntOpt(config.ScreenshotFormatJpg, config.ScreenshotFormatJpg.Label()),
							IntOpt(config.ScreenshotFormatJpeg, config.ScreenshotFormatJpeg.Label()),
							IntOpt(config.ScreenshotFormatWebp, config.ScreenshotFormatWebp.Label()),
							IntOpt(config.ScreenshotFormatJxl, config.ScreenshotFormatJxl.Label()),
							IntOpt(config.ScreenshotFormatAvif, config.ScreenshotFormatAvif.Label()),
						},
						"png", "jpg", "webp", "jxl", "avif",
					).WithIcon("video"),
					TextModalRow(cfg, config.KeyScreenshotTemplate,
						i18n.T("settings.general.screenshotTemplate"),
						"",
						config.DefaultScreenshotTemplate,
						config.DefaultScreenshotTemplate,
						"screenshot", "template",
					).WithIcon("text"),
					SwitchRow(cfg, config.KeyScreenshotIncludeSubtitle,
						i18n.T("settings.general.screenshotIncludeSub"),
						"",
						"screenshot", "subtitles",
					).WithIcon("subtitles"),
					SwitchRow(cfg, config.KeyScreenshotCopyToClipboard,
						i18n.T("settings.general.screenshotCopy"),
						"",
						"screenshot", "clipboard",
					).WithIcon("clipboard"),
					SwitchRow(cfg, config.KeyScreenshotShowPreview,
						i18n.T("settings.general.screenshotPreview"),
						"",
						"screenshot", "preview",
					).WithIcon("eye"),
				},
			},
			{
				ID:    sectionID(PageStorage, "History"),
				Title: i18n.T("settings.general.sec.history"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyRecordPlaybackHistory,
						i18n.T("settings.general.enableHistory"),
						"",
						"history",
					).WithIcon("doc-play"),
					SwitchRow(cfg, config.KeyRecordRecentFiles,
						i18n.T("settings.general.enableRecentMenu"),
						"",
						"recent", "documents",
					).WithIcon("folder").WithNested(
						SwitchRow(cfg, config.KeyTrackAllFilesInRecentOpenMenu,
							i18n.T("settings.general.trackAllRecent"),
							i18n.T("settings.general.trackAllRecentDesc"),
							"recent", "playlist",
						),
					),
				},
			},
			{
				ID:    sectionID(PageStorage, "Default Folders"),
				Title: i18n.T("settings.storage.sec.defaultFolders"),
				Items: []*Item{
					w.storageFolderRow(config.StorageDefaultOpen,
						"settings.storage.defaultOpen",
						i18n.T("settings.storage.defaultOpenDesc"),
						"folder-open",
					),
					w.storageFolderRow(config.StorageTemp,
						"settings.storage.temp",
						i18n.T("settings.storage.tempDesc"),
						"hard-drive",
					),
					w.storageFolderRow(config.StoragePlaylists,
						"settings.storage.playlists",
						i18n.T("settings.storage.playlistsDesc"),
						"playlist",
					),
					w.storageFolderRow(config.StorageSubtitles,
						"settings.storage.subtitles",
						i18n.T("settings.storage.subtitlesDesc"),
						"subtitles",
					),
				},
			},
			{
				ID:    sectionID(PageStorage, "Capture & Recording"),
				Title: i18n.T("settings.storage.sec.captureRecording"),
				Items: []*Item{
					w.storageFolderRow(config.StorageScreenshots,
						"settings.storage.screenshots",
						i18n.T("settings.storage.screenshotsDesc"),
						"camera",
						SwitchRow(cfg, config.KeyScreenshotSaveToMediaDir,
							i18n.T("settings.storage.saveAlongside"),
							i18n.T("settings.storage.saveAlongsideDesc"),
							"screenshot", "media folder", "alongside",
						),
					),
					w.storageFolderRow(config.StorageRecordVideo,
						"settings.storage.recordVideo",
						i18n.T("settings.storage.recordVideoDesc"),
						"video",
						SwitchRow(cfg, config.KeyRecordVideoSaveToMediaDir,
							i18n.T("settings.storage.saveAlongside"),
							i18n.T("settings.storage.saveAlongsideDesc"),
							"record", "video", "media folder", "alongside",
						),
					),
					w.storageFolderRow(config.StorageRecordAudio,
						"settings.storage.recordAudio",
						i18n.T("settings.storage.recordAudioDesc"),
						"audio",
						SwitchRow(cfg, config.KeyRecordAudioSaveToMediaDir,
							i18n.T("settings.storage.saveAlongside"),
							i18n.T("settings.storage.saveAlongsideDesc"),
							"record", "audio", "media folder", "alongside",
						),
					),
					w.storageFolderRow(config.StorageRecordStream,
						"settings.storage.recordStream",
						i18n.T("settings.storage.recordStreamDesc"),
						"network",
					),
					w.storageFolderRow(config.StorageRecordLive,
						"settings.storage.recordLive",
						i18n.T("settings.storage.recordLiveDesc"),
						"wifi",
					),
				},
			},
		},
	}
}
