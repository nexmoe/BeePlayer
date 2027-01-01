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
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// DownloadsPageState holds live status feedback for Offline Downloads folder actions.
type DownloadsPageState struct {
	w      *SettingsWindow
	status *ui.Signal[storageFeedback]
}

func newDownloadsPageState(w *SettingsWindow) *DownloadsPageState {
	return &DownloadsPageState{
		w:      w,
		status: ui.NewSignal(storageFeedback{}),
	}
}

func (ds *DownloadsPageState) setStatus(fb storageFeedback) {
	ds.status.Set(fb)
	if !fb.active() {
		return
	}
	if fb.isErr {
		ds.w.toastError(fb.text())
		return
	}
	ds.w.toastSuccess(fb.text())
}

func defaultDownloadDirectory() string {
	if platform.IsMobile() {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "Documents", "Downloads")
		}
	}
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

	it := &Item{
		Title:    title,
		Icon:     "download",
		Keywords: []string{"download", "offline", "directory", "folder", "path"},
		PrefKey:  config.KeyDownloadDir,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, config.KeyDownloadDir,
			func() string { return cfg.String(config.KeyDownloadDir) },
			func(v string) { _ = cfg.Set(config.KeyDownloadDir, strings.TrimSpace(v)) },
		)
		draft := ui.NewSignal(sig.Peek())

		save := func(closeFn func()) {
			_ = cfg.Set(config.KeyDownloadDir, strings.TrimSpace(draft.Peek()))
			closeFn()
		}

		row := ModalEditRow(ModalEditRowOptions{
			Title:          title,
			Icon:           it.Icon,
			PrefKey:        config.KeyDownloadDir,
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
							dir := strings.TrimSpace(draft.Peek())
							if dir == "" {
								dir = defaultDir
							}
							if err := os.MkdirAll(dir, 0o755); err != nil {
								w.downloadsState.setStatus(storageFeedback{key: "settings.storage.createFailed", path: dir, detail: err.Error(), isErr: true})
								return
							}
							if err := w.deps.Extras.OpenInFileManager(dir); err != nil {
								w.downloadsState.setStatus(storageFeedback{key: "settings.storage.openFailed", path: dir, detail: err.Error(), isErr: true})
								return
							}
							w.downloadsState.setStatus(storageFeedback{})
						})

					if rc.disabled != nil {
						inp.Disabled(rc.disabled)
						chooseBtn.Disabled(rc.disabled)
						openBtn.Disabled(rc.disabled)
					}
				})
			},
			RenderFooterLeading: func(rc *renderCtx, _ func()) {
				resetBtn := studio.Button(i18n.T("common.reset"), studio.ButtonGhost, rc.studioColors, func() {
					_ = cfg.Set(config.KeyDownloadDir, "")
					draft.Set("")
					w.downloadsState.setStatus(storageFeedback{})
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
	return it
}

func (w *SettingsWindow) buildDownloadsSections() []*Section {
	cfg := w.deps.Config

	return []*Section{
		{
			ID:    sectionID(PageAdvanced, "Offline Downloads"),
			Title: i18n.T("settings.storage.sec.offlineDownloads"),
			Items: []*Item{
				w.downloadFolderRow(),
				IntRow(cfg, config.KeyDownloadConcurrency,
					i18n.T("settings.storage.downloadConcurrency"),
					"",
					1, 6, "",
					"download", "concurrent", "offline", "queue",
				).WithIcon("layers"),
				IntRow(cfg, config.KeyDownloadSpeedLimitKB,
					i18n.T("settings.storage.downloadSpeedLimit"),
					"",
					0, 1048576, "KB/s",
					"download", "speed", "limit", "bandwidth", "throttle", "offline",
				).WithIcon("gauge"),

				CardBreak(),

				SwitchRow(cfg, config.KeyDownloadPauseDuringPlayback,
					i18n.T("settings.storage.downloadPausePlayback"),
					"",
					"download", "pause", "playback", "offline",
				).WithIcon("playpause-loop"),
				SwitchRow(cfg, config.KeyDownloadDeleteOnWatched,
					i18n.T("settings.storage.downloadDeleteWatched"),
					"",
					"download", "delete", "watched", "cleanup", "offline",
				).WithIcon("trash"),
			},
		},
	}
}
