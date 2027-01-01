package welcome

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cloud"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func validateDriveForm(d cloud.Drive, cfg SourceConfig, editing bool) string {
	if _, err := d.Server(cfg.URL); err != nil {
		return err.Error()
	}
	if !editing && (cfg.Username == "" || cfg.Password == "") {
		return i18n.T("welcome.sourceForm.driveCredentialsRequired")
	}
	if _, err := d.Folder(cfg.ExportPath); err != nil {
		return err.Error()
	}
	return ""
}

func driveHint(text string, colors func() studio.Colors) {
	ui.Text(text).Style(s.Width(s.Fill), s.FontSize(12), s.TextAlign(s.Start),
		s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
}

func (w *WelcomeWindow) tvDriveBack() bool {
	f := w.sourceForm
	if !w.isBigScreenPeek() || !f.driveChoosing.Peek() {
		return false
	}
	if f.driveLocation != nil && f.driveLocation.Peek() != "" {
		driveFolderUp(f.driveLocation)
	} else {
		f.driveChoosing.Set(false)
	}
	return true
}

func driveFolderUp(location *ui.Signal[string]) {
	parent := path.Dir(location.Peek())
	if parent == "." {
		parent = ""
	}
	location.Set(parent)
}

func (w *WelcomeWindow) renderDriveFields(d cloud.Drive, colors func() studio.Colors) {
	f := w.sourceForm
	if f.driveChoosing.Get() {
		w.renderDrivePicker(d, colors)
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			driveHint(i18n.T("welcome.sourceForm.driveHint."+string(d.Kind)), colors)
		})
		help := func() { w.openAboutExternalURL(d.Help()) }
		btn := studio.Button(i18n.T("welcome.sourceForm.driveHelp"), studio.ButtonGhost, colors, help).Style(s.NoShrink(true))
		w.bindSourceAction("drive:help", btn, help, false, colors)
	})
	switch d.Kind {
	case vfs.SourceNextcloud, vfs.SourceInfiniCloud:
		placeholder := "https://cloud.example.com/remote.php/dav/files/user/"
		if d.Kind == vfs.SourceInfiniCloud {
			placeholder = "https://example.teracloud.jp/dav/"
		}
		w.formInputRow(i18n.T("welcome.sourceForm.serverURL"), placeholder, f.url, false, colors)
	case vfs.SourceKoofr:
		shared := ui.NewSignal(f.url.Peek() == cloud.KoofrShared)
		w.formSwitchRow(i18n.T("welcome.sourceForm.driveShared"), shared, colors)
		ui.Watch(shared.Get, func(on, previous bool) {
			if on == previous {
				return
			}
			if on {
				f.url.Set(cloud.KoofrShared)
			} else {
				f.url.Set(d.DefaultURL)
			}
		})
	case vfs.SourcePCloud:
		initial := 0
		if f.url.Peek() == cloud.PCloudEU {
			initial = 1
		}
		region := ui.NewSignal(initial)
		change := func() {
			if region.Peek() == 1 {
				f.url.Set(cloud.PCloudEU)
			} else {
				f.url.Set(d.DefaultURL)
			}
		}
		choice := studio.Segmented(region, []string{i18n.T("welcome.sourceForm.driveUS"), i18n.T("welcome.sourceForm.driveEU")}, colors).
			Label("pCloud Region").Style(s.Width(s.Fill)).OnChange(change)
		for i, key := range []string{"drive:us", "drive:eu"} {
			btn := choice.Choice(i).Style(s.Grow(1), s.MinWidth(0))
			w.bindSourceAction(key, btn, func() {
				region.Set(i)
				change()
			}, false, colors)
		}
	}
	user, password := "username", "driveAppPassword"
	if d.Kind == vfs.Source123Pan || d.Kind == vfs.SourcePikPak {
		user = "driveUsername"
	}
	if d.Kind == vfs.SourcePCloud {
		password = "password"
	}
	w.formInputRow(i18n.T("welcome.sourceForm."+user), "", f.username, false, colors)
	w.formInputRow(i18n.T("welcome.sourceForm."+password), "••••••••", f.password, true, colors)
	w.formInputRow(i18n.T("welcome.sourceForm.driveFolder"), i18n.T("welcome.sourceForm.driveFolderHint"), f.exportPath, false, colors)
	ui.Show(func() bool {
		return f.editingID.Get() == "" || (strings.TrimSpace(f.username.Get()) != "" && f.password.Get() != "")
	}, func() {
		choose := func() {
			cfg := f.toConfig(nil)
			cfg.ExportPath = "" // The picker can recover from an invalid manually entered path.
			msg := validateDriveForm(d, cfg, false)
			f.errMsg.Set(msg)
			if msg == "" {
				f.driveChoosing.Set(true)
			}
		}
		btn := studio.Button(i18n.T("welcome.sourceForm.driveChoose"), studio.ButtonSecondary, colors, choose)
		w.bindSourceAction("drive:choose", btn, choose, false, colors)
	})
	w.formSwitchRow(i18n.T("welcome.sourceForm.driveBrowseOnly"), f.browseOnly, colors)
	ui.Show(func() bool {
		return !f.browseOnly.Get() && strings.Trim(strings.TrimSpace(f.exportPath.Get()), "/.") == ""
	}, func() { driveHint(i18n.T("welcome.sourceForm.driveScanRoot"), colors) })
}

func driveFolderError(err error) string {
	var status interface{ HTTPStatusCode() int }
	switch {
	case errors.Is(err, fs.ErrPermission):
		return i18n.T("welcome.sourceForm.driveUnauthorized")
	case errors.As(err, &status) && status.HTTPStatusCode() == http.StatusTooManyRequests:
		return i18n.T("welcome.sourceForm.driveTooManyRequests")
	default:
		return i18n.T("welcome.sourceForm.driveReadFailed")
	}
}

// Directory browsing is a temporary session. Nothing is registered or saved
// until the user confirms the folder and submits the source form.
func (w *WelcomeWindow) renderDrivePicker(d cloud.Drive, colors func() studio.Colors) {
	f := w.sourceForm
	cfg := f.toConfig(nil)
	auth := vfs.SourceCredentials{Username: cfg.Username, Password: cfg.Password}
	cfg.Username, cfg.Password, cfg.ExportPath = "", "", ""
	// Open only constructs the local adapter. Network I/O starts with List,
	// which runs off the UI thread and shares this connection while browsing.
	p, err := d.Open(context.Background(), "drive-preview", cfg, auth)
	w.renderFolderPicker(p, err, colors)
}

func (w *WelcomeWindow) renderFolderPicker(p vfs.Provider, err error, colors func() studio.Colors) {
	f := w.sourceForm
	if err != nil {
		driveHint(err.Error(), colors)
	} else {
		ui.OnCleanup(func() { _ = p.Close() })
		w.renderDriveFolders(p, colors)
	}
	cancel := func() { f.driveChoosing.Set(false) }
	btn := studio.Button(i18n.T("common.cancel"), studio.ButtonGhost, colors, cancel)
	w.bindSourceAction("drive:cancel", btn, cancel, true, colors)
}

func (w *WelcomeWindow) renderDriveFolders(p vfs.Provider, colors func() studio.Colors) {
	f := w.sourceForm
	location := ui.NewSignal("")
	if w.isBigScreenPeek() {
		f.driveLocation = location
		ui.OnCleanup(func() {
			if f.driveLocation == location {
				f.driveLocation = nil
			}
		})
	}
	ui.DynamicOn(location.Get, func(dir string) {
		display := dir
		if display == "" {
			display = i18n.T("welcome.sourceForm.driveRoot")
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			if dir != "" {
				up := func() { driveFolderUp(location) }
				btn := studio.Button(i18n.T("welcome.sourceForm.driveFolderUp"), studio.ButtonGhost, colors, up).Style(s.NoShrink(true))
				w.bindSourceAction("drive:up", btn, up, true, colors)
			}
			ui.Text(display).Tooltip(display).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(13),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
		})
		// Rebuilding this branch cancels outstanding requests when navigating,
		// dismissing the modal or starting a new connection.
		result := ui.NewAsync(nil, func(ctx context.Context, _ bool) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			entries, err := p.List(ctx, dir)
			if err != nil {
				return nil, err
			}
			var folders []string
			for _, e := range entries {
				if e.IsDir && !(p.Kind().IsNASShare() && dir == "" && strings.HasSuffix(e.Name, "$")) {
					folders = append(folders, e.Path)
				}
			}
			slices.Sort(folders)
			return folders, nil
		})
		ui.Errored(func(err error, _ func()) {
			if p.Kind().IsNASShare() {
				driveHint(i18n.T("welcome.sourceForm.nasBrowseError"), colors)
				return
			}
			driveHint(driveFolderError(err), colors)
		}, func() {
			ui.Loading(func() {
				driveHint(i18n.T("welcome.sourceForm.driveConnecting"), colors)
			}, func() {
				ui.Dynamic(func() {
					folders := result.Get()
					if len(folders) == 0 {
						driveHint(i18n.T("welcome.sourceForm.driveNoFolders"), colors)
					} else {
						height := float32(36)
						if w.isBigScreenPeek() {
							height = studio.BigScreenLayoutTokens(viewportWidthPeek()).Chrome.TabPillHeight
						}
						initial := true
						ui.List(folders, func(folder string) string { return folder }, func(folder string, _ ui.ListRow) {
							label := path.Base(folder)
							enter := func() { location.Set(folder) }
							btn := studio.Button(label, studio.ButtonGhost, colors, enter).
								Tooltip(label).Style(s.Width(s.Fill), s.Justify(s.Start), s.Height(height-2), s.Overflow(s.Clip))
							w.bindSourceAction("drive:folder:"+folder, btn, enter, initial, colors)
							initial = false
						}).RowHeight(height).Label("Drive Folders").Style(s.Width(s.Fill), s.Height(height*float32(min(6, len(folders)))))
					}
					if p.Kind().IsNASShare() && dir == "" {
						return
					}
					use := func() {
						f.exportPath.Set(dir)
						f.driveChoosing.Set(false)
					}
					btn := studio.Button(i18n.T("welcome.sourceForm.driveFolderUse"), studio.ButtonPrimary, colors, use)
					w.bindSourceAction("drive:use", btn, use, len(folders) == 0, colors)
				})
			})
		})
	})
}
