package settings

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// UtilitiesPageState tracks live cache sizes, CLI status, and utility feedback.
type UtilitiesPageState struct {
	w              *SettingsWindow
	thumbCacheMB   *ui.Signal[string]
	subCacheMB     *ui.Signal[string]
	cliStatus      *ui.Signal[string]
	selectVideo    *ui.Signal[bool]
	selectAudio    *ui.Signal[bool]
	selectPlaylist *ui.Signal[bool]
	statusMsg      *ui.Signal[string]
}

func newUtilitiesPageState(w *SettingsWindow) *UtilitiesPageState {
	us := &UtilitiesPageState{
		w:              w,
		thumbCacheMB:   ui.NewSignal("0.0 MB"),
		subCacheMB:     ui.NewSignal("0.0 MB"),
		cliStatus:      ui.NewSignal("Not installed in PATH"),
		selectVideo:    ui.NewSignal(true),
		selectAudio:    ui.NewSignal(true),
		selectPlaylist: ui.NewSignal(true),
		statusMsg:      ui.NewSignal(""),
	}
	us.RefreshStats()
	return us
}

// RefreshStats recomputes thumbnail cache MB, subtitle cache MB, and beeplayer-cli PATH status.
func (us *UtilitiesPageState) RefreshStats() {
	if us.w.deps.ThumbCache != nil {
		if n, err := us.w.deps.ThumbCache.SizeBytes(); err == nil {
			us.thumbCacheMB.Set(formatMB(n))
		}
	}
	if us.w.deps.SubCacheDir != "" {
		us.subCacheMB.Set(formatMB(dirSizeBytes(us.w.deps.SubCacheDir)))
	}
	if path, err := exec.LookPath("beeplayer-cli"); err == nil {
		us.cliStatus.Set("Installed at " + path)
	} else {
		us.cliStatus.Set("Not installed in PATH")
	}
}

func formatMB(n int64) string {
	return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
}

func dirSizeBytes(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, e := d.Info(); e == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func clearDirectoryContents(dir string) error {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (w *SettingsWindow) buildPageUtilities() *Page {
	us := w.utilitiesState
	return &Page{
		ID:              PageUtilities,
		Title:           "Utilities",
		Icon:            "utilities",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageUtilities, "Default Application"),
				Title: "Default Application",
				Items: []*Item{
					CustomRow("Set BeePlayer as default player",
						"Register BeePlayer for Video, Audio, and Playlist file extensions.",
						func(rc *renderCtx) {
							ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
								ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Wrap(true)).Children(func() {
									ui.Checkbox(us.selectVideo, "Video")
									ui.Checkbox(us.selectAudio, "Audio")
									ui.Checkbox(us.selectPlaylist, "Playlist")
								})
								ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
									ui.PrimaryButton("Set as Default Player").Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
										var exts []string
										if us.selectVideo.Peek() {
											exts = append(exts, model.VideoExtensions...)
										}
										if us.selectAudio.Peek() {
											exts = append(exts, model.AudioExtensions...)
										}
										if us.selectPlaylist.Peek() {
											exts = append(exts, model.PlaylistExtensions...)
										}
										if len(exts) == 0 {
											us.statusMsg.Set("Select at least one media category first.")
											return
										}
										if err := w.deps.Extras.SetAsDefaultPlayer(exts); err != nil {
											us.statusMsg.Set(err.Error())
											return
										}
										us.statusMsg.Set(fmt.Sprintf("Registered BeePlayer for %d media extensions.", len(exts)))
									})
								})
							})
						},
						"default player", "file associations", "video", "audio", "playlist",
					).WithIcon("toolbox"),
				},
			},
			{
				ID:    sectionID(PageUtilities, "Command Line"),
				Title: "Command Line Tool",
				Items: []*Item{
					CustomRow("beeplayer-cli helper",
						"Control BeePlayer from your terminal, pipe stdin, or open URLs via IPC.",
						func(rc *renderCtx) {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
								ui.Badge(us.cliStatus).Style(kubaiBadgeStyle(rc.sc, ""))
								ui.Button("Check Status").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									us.RefreshStats()
									us.statusMsg.Set("CLI status: " + us.cliStatus.Peek())
								})
							})
						},
						"cli", "beeplayer-cli", "terminal", "path",
					).WithIcon("terminal"),
				},
			},
			{
				ID:    sectionID(PageUtilities, "Clear Cache"),
				Title: "Clear Cache & Data",
				Items: []*Item{
					CustomRow("Clear thumbnail cache",
						"Delete cached timeline preview frames stored on disk.",
						func(rc *renderCtx) {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
								ui.Badge(us.thumbCacheMB).Style(kubaiBadgeStyle(rc.sc, ""))
								ui.Button("Clear Thumbnail Cache").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									if w.deps.ThumbCache != nil {
										if err := w.deps.ThumbCache.Clear(); err != nil {
											us.statusMsg.Set("Failed to clear thumbnail cache: " + err.Error())
											return
										}
									}
									us.RefreshStats()
									us.statusMsg.Set("Thumbnail cache cleared.")
								})
							})
						},
						"thumbnail", "cache", "clear", "disk",
					).WithIcon("hard-drive"),
					CustomRow("Clear subtitle cache",
						"Remove temporarily downloaded online subtitles.",
						func(rc *renderCtx) {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
								ui.Badge(us.subCacheMB).Style(kubaiBadgeStyle(rc.sc, ""))
								ui.Button("Clear Subtitle Cache").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									if err := clearDirectoryContents(w.deps.SubCacheDir); err != nil {
										us.statusMsg.Set("Failed to clear subtitle cache: " + err.Error())
										return
									}
									us.RefreshStats()
									us.statusMsg.Set("Subtitle cache cleared.")
								})
							})
						},
						"subtitle", "cache", "clear",
					).WithIcon("subtitles"),
					ActionRow("Clear playback history",
						"Remove all saved entries from Playback History.",
						"Clear History",
						true,
						func() {
							if w.deps.History != nil {
								if err := w.deps.History.Clear(); err != nil {
									us.statusMsg.Set("Failed to clear history: " + err.Error())
									return
								}
							}
							us.statusMsg.Set("Playback history cleared.")
						},
						"history", "clear",
					).WithIcon("trash"),
				},
			},
			{
				ID:    sectionID(PageUtilities, "Browser Extensions"),
				Title: "Browser Extensions",
				Items: []*Item{
					CustomRow("Open web videos in BeePlayer",
						"Install the Open in BeePlayer / IINA browser extension for Safari, Chrome, or Firefox.",
						func(rc *renderCtx) {
							ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
								ui.Button("Safari Extension").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://iina.io") }()
								})
								ui.Button("Chrome Web Store").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://chrome.google.com/webstore") }()
								})
								ui.Button("Firefox Add-ons").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://addons.mozilla.org") }()
								})
							})
						},
						"browser", "extension", "safari", "chrome", "firefox",
					).WithIcon("external-link"),
				},
			},
			{
				ID:    sectionID(PageUtilities, "Reset"),
				Title: "Reset Preferences",
				Items: []*Item{
					ActionRow("Reset all preferences",
						"Restore every BeePlayer preference to its factory default.",
						"Reset All Preferences",
						true,
						func() {
							if err := w.deps.Config.ResetDefaults(); err != nil {
								us.statusMsg.Set("Reset failed: " + err.Error())
								return
							}
							us.statusMsg.Set("All preferences reset to defaults.")
						},
						"reset", "defaults", "factory",
					).WithIcon("rotate-ccw"),
					CustomRow("", "", func(rc *renderCtx) {
						ui.Show(func() bool { return us.statusMsg.Get() != "" }, func() {
							ui.Text(us.statusMsg).Style(s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().positive)
							}))
						})
					}),
				},
			},
		},
	}
}
