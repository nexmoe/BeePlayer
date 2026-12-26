package settings

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// DownloadsPageState holds live inline status feedback for Offline Downloads folder actions.
type DownloadsPageState struct {
	status *ui.Signal[storageFeedback]
}

func newDownloadsPageState() *DownloadsPageState {
	return &DownloadsPageState{status: ui.NewSignal(storageFeedback{})}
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
						w.downloadsState.status.Set(storageFeedback{key: "settings.storage.createFailed", path: dir, detail: err.Error(), isErr: true})
						return
					}
					if err := w.deps.Extras.OpenInFileManager(dir); err != nil {
						w.downloadsState.status.Set(storageFeedback{key: "settings.storage.openFailed", path: dir, detail: err.Error(), isErr: true})
						return
					}
					w.downloadsState.status.Set(storageFeedback{})
				})

			resetBtn := ui.Button(i18n.T("common.reset")).
				Label(i18n.Tf("settings.storage.resetFolder", map[string]any{"folder": title})).
				Tooltip(i18n.T("settings.storage.restoreFolder")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = cfg.Set(config.KeyDownloadDir, "")
					w.downloadsState.status.Set(storageFeedback{})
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

func (w *SettingsWindow) buildPageDownloads() *Page {
	cfg := w.deps.Config
	ds := w.downloadsState

	return &Page{
		ID:              PageDownloads,
		Title:           i18n.T("settings.downloads.title"),
		Icon:            "download",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageDownloads, "Location & Queue"),
				Title: i18n.T("settings.downloads.sec.locationQueue"),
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
				},
			},
			{
				ID:    sectionID(PageDownloads, "Playback Integration"),
				Title: i18n.T("settings.downloads.sec.playback"),
				Items: []*Item{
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
				ID:        sectionID(PageDownloads, "Status"),
				Frameless: true,
				Items: []*Item{
					{
						Render: func(rc *renderCtx) {
							ui.Show(func() bool { return ds.status.Get().active() }, func() {
								ui.Row().
									Label("Downloads Status Banner").
									Style(
										s.Width(s.Fill),
										s.Padding(10, 14),
										s.Radius(10),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Gap(10),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											if ds.status.Get().isErr {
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
									ui.Text(func() string { return ds.status.Get().text() }).Style(
										s.Grow(1),
										s.MinWidth(0),
										s.FontSize(12),
										s.FontWeight(s.Medium),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											if ds.status.Get().isErr {
												return s.TextColor(sc.danger)
											}
											return s.TextColor(sc.positive)
										}),
									)
									ui.ButtonBase().
										Label(i18n.T("settings.downloads.dismissStatus")).
										OnClick(func() { ds.status.Set(storageFeedback{}) }).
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
