package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// StoragePageState holds live feedback messages for storage folder and cache actions.
type StoragePageState struct {
	status *ui.Signal[storageFeedback]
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

func newStoragePageState() *StoragePageState {
	return &StoragePageState{status: ui.NewSignal(storageFeedback{})}
}

func (st *StoragePageState) setMessage(msg string, isErr bool) {
	st.status.Set(storageFeedback{textOverride: msg, isErr: isErr})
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
	status := w.storageState.status
	if dir == "" {
		feedback := storageFeedback{key: "settings.storage.noFolder", folderKey: folderKey, isErr: true}
		status.Set(feedback)
		return errors.New(feedback.text())
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		status.Set(storageFeedback{key: "settings.storage.createFailed", path: dir, detail: err.Error(), isErr: true})
		return err
	}
	if err := w.deps.Extras.OpenInFileManager(dir); err != nil {
		status.Set(storageFeedback{key: "settings.storage.openFailed", path: dir, detail: err.Error(), isErr: true})
		return err
	}
	status.Set(storageFeedback{})
	return nil
}

func (w *SettingsWindow) storageFolderRow(kind config.StorageFolderKind, titleKey, desc, icon string, nested ...*Item) *Item {
	cfg := w.deps.Config
	key := storageFolderKey(kind)
	defaultDir := config.DefaultStorageFolder(kind)

	title := i18n.T(titleKey)
	it := CustomRow(title, desc, func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() string { return cfg.String(key) },
			func(v string) { _ = cfg.Set(key, v) },
		)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			inp := ui.TextInput(sig).
				Placeholder(defaultDir).
				Label(i18n.Tf("settings.storage.folderPath", map[string]any{"folder": title})).
				Style(s.Grow(1), s.MinWidth(0), kubaiInputStyle(rc.sc))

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
							_ = cfg.Set(key, paths[0])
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

			resetBtn := ui.Button(i18n.T("common.reset")).
				Label(i18n.Tf("settings.storage.resetFolder", map[string]any{"folder": title})).
				Tooltip(i18n.T("settings.storage.restoreFolder")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					if err := config.ResetStorageFolder(cfg, kind); err != nil {
						w.storageState.status.Set(storageFeedback{key: "settings.storage.resetFailed", detail: err.Error(), isErr: true})
						return
					}
					w.storageState.status.Set(storageFeedback{})
				})

			if rc.disabled != nil {
				inp.Disabled(rc.disabled)
				chooseBtn.Disabled(rc.disabled)
				openBtn.Disabled(rc.disabled)
				resetBtn.Disabled(rc.disabled)
			}
		})
	}, "storage", "folder", "directory", "path", string(kind)).WithIcon(icon)

	it.PrefKey = key
	if len(nested) > 0 {
		it.WithNested(nested...)
	}
	return it
}

func defaultDownloadDirectory() string {
	if mygo.App.IsReady() {
		if downloads, err := mygo.App.Path(mygo.PathDownloads); err == nil && downloads != "" {
			return filepath.Join(downloads, "BeePlayer")
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads", "BeePlayer")
	}
	return "~/Downloads/BeePlayer"
}

func (w *SettingsWindow) downloadFolderRow() *Item {
	cfg := w.deps.Config
	title := i18n.T("settings.storage.downloadDir")
	desc := i18n.T("settings.storage.downloadDirDesc")
	defaultDir := defaultDownloadDirectory()

	it := CustomRow(title, desc, func(rc *renderCtx) {
		sig := bindPref(cfg, config.KeyDownloadDir,
			func() string { return cfg.String(config.KeyDownloadDir) },
			func(v string) { _ = cfg.Set(config.KeyDownloadDir, strings.TrimSpace(v)) },
		)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			inp := ui.TextInput(sig).
				Placeholder(defaultDir).
				Label(i18n.Tf("settings.storage.folderPath", map[string]any{"folder": title})).
				Style(s.Grow(1), s.MinWidth(0), kubaiInputStyle(rc.sc))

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
							_ = cfg.Set(config.KeyDownloadDir, paths[0])
						}
					}()
				})

			openBtn := ui.Button(i18n.T("common.open")).
				Label(i18n.Tf("settings.storage.openFolder", map[string]any{"folder": title})).
				Tooltip(i18n.T("settings.storage.revealFolder")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					dir := strings.TrimSpace(cfg.String(config.KeyDownloadDir))
					if dir == "" {
						dir = defaultDir
					}
					if err := os.MkdirAll(dir, 0o755); err != nil {
						w.storageState.status.Set(storageFeedback{key: "settings.storage.createFailed", path: dir, detail: err.Error(), isErr: true})
						return
					}
					if err := w.deps.Extras.OpenInFileManager(dir); err != nil {
						w.storageState.status.Set(storageFeedback{key: "settings.storage.openFailed", path: dir, detail: err.Error(), isErr: true})
						return
					}
					w.storageState.status.Set(storageFeedback{})
				})

			resetBtn := ui.Button(i18n.T("common.reset")).
				Label(i18n.Tf("settings.storage.resetFolder", map[string]any{"folder": title})).
				Tooltip(i18n.T("settings.storage.restoreFolder")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = cfg.Set(config.KeyDownloadDir, "")
					w.storageState.status.Set(storageFeedback{})
				})

			if rc.disabled != nil {
				inp.Disabled(rc.disabled)
				chooseBtn.Disabled(rc.disabled)
				openBtn.Disabled(rc.disabled)
				resetBtn.Disabled(rc.disabled)
			}
		})
	}, "download", "offline", "directory", "folder", "path").WithIcon("download")
	it.PrefKey = config.KeyDownloadDir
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

	return &Page{
		ID:              PageStorage,
		Title:           i18n.T("settings.storage.title"),
		Icon:            "storage",
		ShowSubSections: false,
		Sections: []*Section{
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
					StringRow(cfg, config.KeyScreenshotTemplate,
						i18n.T("settings.general.screenshotTemplate"),
						i18n.T("settings.general.screenshotTemplateDesc"),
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
				ID:    sectionID(PageStorage, "Offline Downloads"),
				Title: i18n.T("settings.storage.sec.offlineDownloads"),
				Items: []*Item{
					w.downloadFolderRow(),
					IntRow(cfg, config.KeyDownloadConcurrency,
						i18n.T("settings.storage.downloadConcurrency"),
						i18n.T("settings.storage.downloadConcurrencyDesc"),
						1, 6, "",
						"download", "concurrent", "offline", "queue",
					).WithIcon("layers"),
					IntRow(cfg, config.KeyDownloadSpeedLimitKB,
						i18n.T("settings.storage.downloadSpeedLimit"),
						i18n.T("settings.storage.downloadSpeedLimitDesc"),
						0, 1048576, "KB/s",
						"download", "speed", "limit", "bandwidth", "throttle", "offline",
					).WithIcon("gauge"),
					SwitchRow(cfg, config.KeyDownloadPauseDuringPlayback,
						i18n.T("settings.storage.downloadPausePlayback"),
						i18n.T("settings.storage.downloadPausePlaybackDesc"),
						"download", "pause", "playback", "offline",
					).WithIcon("playpause-loop"),
					SwitchRow(cfg, config.KeyDownloadDeleteOnWatched,
						i18n.T("settings.storage.downloadDeleteWatched"),
						i18n.T("settings.storage.downloadDeleteWatchedDesc"),
						"download", "delete", "watched", "cleanup", "offline",
					).WithIcon("trash"),
				},
			},
			{
				ID:    sectionID(PageStorage, "Clear Cache"),
				Title: i18n.T("settings.utilities.sec.clearCache"),
				Items: []*Item{
					InlineRow(i18n.T("settings.utilities.thumbCache"),
						i18n.T("settings.utilities.thumbCacheDesc"),
						func(rc *renderCtx) {
							ui.Badge(us.thumbCacheMB).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(cacheBadgeMinW))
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
							ui.Badge(us.subCacheMB).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(cacheBadgeMinW))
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
					InlineRow(i18n.T("settings.storage.artworkCache"),
						i18n.T("settings.storage.artworkCacheDesc"),
						func(rc *renderCtx) {
							ui.Badge(us.artworkCacheMB).Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(cacheBadgeMinW))
							ui.Button(i18n.T("common.clear")).
								Label(i18n.T("settings.storage.clearArtworkLabel")).
								Style(kubaiSecondaryBtnStyle(rc.sc), s.MinWidth(cacheClearBtnMinW)).
								OnClick(func() {
									var err error
									if w.deps.Library != nil && w.deps.Library.Artwork != nil {
										err = w.deps.Library.Artwork.Clear()
									} else if w.deps.ArtworkCacheDir != "" {
										err = clearDirectoryContents(w.deps.ArtworkCacheDir)
									}
									if err != nil {
										st.setMessage(i18n.Tf("settings.storage.artworkClearFailed", map[string]any{"err": err.Error()}), true)
										return
									}
									us.RefreshStats()
									st.setMessage(i18n.T("settings.storage.artworkCleared"), false)
								})
						},
						"artwork", "poster", "cover", "cache", "clear", "library",
					).WithIcon("appearance"),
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
				ID:        sectionID(PageStorage, "Status"),
				Frameless: true,
				Items: []*Item{
					{
						Render: func(rc *renderCtx) {
							ui.Show(func() bool { return st.status.Get().active() }, func() {
								ui.Row().
									Label("Storage Status Banner").
									Style(
										s.Width(s.Fill),
										s.Padding(10, 14),
										s.Radius(10),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Gap(10),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											if st.status.Get().isErr {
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
									ui.Text(func() string { return st.status.Get().text() }).Style(
										s.Grow(1),
										s.MinWidth(0),
										s.FontSize(12),
										s.FontWeight(s.Medium),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											if st.status.Get().isErr {
												return s.TextColor(sc.danger)
											}
											return s.TextColor(sc.positive)
										}),
									)
									ui.ButtonBase().
										Label(i18n.T("settings.storage.dismissStatus")).
										OnClick(func() { st.status.Set(storageFeedback{}) }).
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
