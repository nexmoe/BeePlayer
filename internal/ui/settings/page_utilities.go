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
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// UtilitiesPageState tracks live cache sizes, CLI status, and utility feedback.
type UtilitiesPageState struct {
	w              *SettingsWindow
	thumbCacheMB   *ui.Signal[string]
	subCacheMB     *ui.Signal[string]
	artworkCacheMB *ui.Signal[string]
	cliPath        *ui.Signal[string]
	cliStatus      *ui.Signal[string]
	statusMsg      *ui.Signal[string]
	statusIsErr    *ui.Signal[bool]
}

func newUtilitiesPageState(w *SettingsWindow) *UtilitiesPageState {
	us := &UtilitiesPageState{
		w:              w,
		thumbCacheMB:   ui.NewSignal("0.00 MB"),
		subCacheMB:     ui.NewSignal("0.00 MB"),
		artworkCacheMB: ui.NewSignal("0.00 MB"),
		cliPath:        ui.NewSignal(""),
		cliStatus:      ui.NewSignal(i18n.T("settings.utilities.cliNotInPath")),
		statusMsg:      ui.NewSignal(""),
		statusIsErr:    ui.NewSignal(false),
	}
	us.RefreshStats()
	return us
}

func (us *UtilitiesPageState) setStatus(msg string, isErr bool) {
	us.statusIsErr.Set(isErr)
	us.statusMsg.Set(msg)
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
	if us.w.deps.Library != nil && us.w.deps.Library.Artwork != nil {
		if n, err := us.w.deps.Library.Artwork.SizeBytes(); err == nil {
			us.artworkCacheMB.Set(formatMB(n))
		}
	} else if us.w.deps.ArtworkCacheDir != "" {
		us.artworkCacheMB.Set(formatMB(dirSizeBytes(us.w.deps.ArtworkCacheDir)))
	} else {
		us.artworkCacheMB.Set("0.00 MB")
	}
	if path, err := exec.LookPath("beeplayer-cli"); err == nil {
		us.cliPath.Set(path)
		us.cliStatus.Set(i18n.Tf("settings.utilities.cliInstalledAt", map[string]any{"path": path}))
	} else {
		us.cliPath.Set("")
		us.cliStatus.Set(i18n.T("settings.utilities.cliNotInPath"))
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
	cliDefaultDesc := i18n.T("settings.utilities.cliDesc")
	return &Page{
		ID:              PageUtilities,
		Title:           i18n.T("settings.utilities.title"),
		Icon:            "utilities",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageUtilities, "Default Application"),
				Title: i18n.T("settings.utilities.sec.defaultApp"),
				Items: []*Item{
					ActionRow(i18n.T("settings.utilities.associations"),
						i18n.T("settings.utilities.associationsDesc"),
						i18n.T("settings.utilities.manageAssociations"),
						false,
						func() { w.SelectPage(PageAssociations) },
						"default player", "file associations", "extensions", "autoplay",
					).WithIcon("associations"),
				},
			},
			{
				ID:    sectionID(PageUtilities, "Command Line"),
				Title: i18n.T("settings.utilities.sec.cli"),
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
							ui.Badge(func() string {
								if us.cliPath.Get() != "" {
									return i18n.T("common.installed")
								}
								return i18n.T("common.notInstalledLower")
							}).Style(
								s.Height(22),
								s.Padding(0, 8),
								s.Radius(999),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.FontSize(11.5),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									if us.cliPath.Get() != "" {
										return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
									}
									return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
								}),
							)
							ui.Button(i18n.T("settings.utilities.checkStatus")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
								us.RefreshStats()
								us.setStatus(i18n.Tf("settings.utilities.cliStatusMsg", map[string]any{"status": us.cliStatus.Peek()}), false)
							})
						},
						"cli", "beeplayer-cli", "terminal", "path",
					).WithIcon("terminal"),
				},
			},
			{
				ID:    sectionID(PageUtilities, "Browser Extensions"),
				Title: i18n.T("settings.utilities.sec.browserExt"),
				Items: []*Item{
					CustomRow(i18n.T("settings.utilities.browserTitle"),
						i18n.T("settings.utilities.browserDesc"),
						func(rc *renderCtx) {
							ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
								ui.Button(i18n.T("settings.utilities.safariExt")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://beeplayer.org") }()
								})
								ui.Button(i18n.T("settings.utilities.chromeStore")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									go func() { _ = mygo.Shell.OpenExternal("https://chrome.google.com/webstore") }()
								})
								ui.Button(i18n.T("settings.utilities.firefoxAddons")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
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
					).WithIcon("rotate-ccw"),
				},
			},
			{
				ID:        sectionID(PageUtilities, "Status"),
				Frameless: true,
				Items: []*Item{
					{
						Render: func(rc *renderCtx) {
							ui.Show(func() bool { return us.statusMsg.Get() != "" }, func() {
								ui.Row().Style(
									s.Width(s.Fill),
									s.Padding(10, 14),
									s.Radius(10),
									s.BorderWidth(1),
									s.Align(s.Center),
									s.Gap(10),
									s.Dynamic(func() s.Attr {
										sc := rc.sc()
										if us.statusIsErr.Get() {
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
									ui.Text(us.statusMsg).Style(
										s.Grow(1),
										s.MinWidth(0),
										s.FontSize(12),
										s.FontWeight(s.Medium),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											if us.statusIsErr.Get() {
												return s.TextColor(sc.danger)
											}
											return s.TextColor(sc.positive)
										}),
									)
									ui.ButtonBase().
										Label(i18n.T("settings.utilities.dismissStatus")).
										OnClick(func() { us.statusMsg.Set("") }).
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
