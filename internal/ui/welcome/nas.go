package welcome

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/nas"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func nasFolderPath(cfg SourceConfig) string {
	if cfg.ExportPath == "" {
		return cfg.Share
	}
	return cfg.Share + "/" + cfg.ExportPath
}

func (f *sourceFormState) nasConfig(kind SourceKind) SourceConfig {
	cfg := SourceConfig{Kind: kind, Name: strings.TrimSpace(f.name.Peek()), Username: strings.TrimSpace(f.username.Peek()), Password: f.password.Peek()}
	if kind.IsNASMedia() {
		cfg.URL = strings.TrimSpace(f.url.Peek())
		cfg.UserID = f.userID.Peek()
		cfg.Token = f.apiKey.Peek()
		if cfg.Token != "" {
			cfg.Username, cfg.Password = "", ""
		}
		return cfg
	}
	cfg.Host = strings.TrimSpace(f.host.Peek())
	cfg.Port = strings.TrimSpace(f.port.Peek())
	folder := strings.Trim(strings.ReplaceAll(strings.TrimSpace(f.exportPath.Peek()), "\\", "/"), "/")
	cfg.Share, cfg.ExportPath, _ = strings.Cut(folder, "/")
	cfg.BrowseOnly = f.browseOnly.Peek()
	return cfg
}

func (w *WelcomeWindow) submitNAS(cfg SourceConfig) {
	f := w.sourceForm
	editing := f.editingID.Peek() != ""
	if cfg.Kind.IsNASMedia() {
		if _, err := vfs.NASMediaURL(cfg.Kind, cfg.URL); err != nil {
			f.errMsg.Set(i18n.T("welcome.sourceForm.errURLRequired"))
			return
		}
		// Sign in once on save. Editing just the display name keeps the existing session.
		if cfg.Username != "" && w.deps.MediaAuth != nil {
			w.startJellyfinSignIn(w.finalizeSubmitSourceForm)
			return
		}
		if !editing || cfg.Username != "" || cfg.Password != "" {
			f.errMsg.Set(i18n.T("welcome.sourceForm.nasLogin"))
			return
		}
	} else {
		if _, err := nas.ShareConfig(cfg, false); err != nil {
			f.errMsg.Set(err.Error())
			return
		}
		if (!editing || cfg.Username != "" || cfg.Password != "") && (cfg.Username == "" || cfg.Password == "") {
			f.errMsg.Set(i18n.T("welcome.sourceForm.nasCredentials"))
			return
		}
	}
	w.finalizeSubmitSourceForm()
}

func (w *WelcomeWindow) renderNASFields(kind SourceKind, colors func() studio.Colors) {
	f := w.sourceForm
	if kind.IsNASShare() && f.driveChoosing.Get() {
		p, err := nas.Preview(f.nasConfig(kind))
		w.renderFolderPicker(p, err, colors)
		return
	}
	driveHint(i18n.T("welcome.sourceForm.nasHint."+string(kind)), colors)
	if kind.IsNASMedia() {
		placeholder, _ := vfs.NASMediaURL(kind, "192.168.1.10")
		w.formInputRow(i18n.T("welcome.sourceForm.nasServer"), strings.TrimSuffix(placeholder, "/emby"), f.url, false, colors)
		w.formInputRow(i18n.T("welcome.sourceForm.nasAccount"), "", f.username, false, colors)
		w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
		ui.Show(f.jfSigningIn.Get, func() { driveHint(i18n.T("welcome.sourceForm.jfSigningIn"), colors) })
		studio.DialogErrorBanner(f.jfAuthErr.Get, colors, "")
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
			w.formInputRow(i18n.T("welcome.sourceForm.nasEndpoint"), "192.168.1.10", f.host, false, colors)
		})
		ui.Column().Style(s.Width(96), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
			w.formInputRow(i18n.T("welcome.sourceForm.port"), nas.DefaultPort, f.port, false, colors)
		})
	})
	w.formInputRow(i18n.T("welcome.sourceForm.username"), "", f.username, false, colors)
	w.formInputRow(i18n.T("welcome.sourceForm.password"), "••••••••", f.password, true, colors)
	w.formInputRow(i18n.T("welcome.sourceForm.nasFolder"), i18n.T("welcome.sourceForm.nasPathHint"), f.exportPath, false, colors)
	ui.Show(func() bool {
		return f.editingID.Get() == "" || (strings.TrimSpace(f.username.Get()) != "" && f.password.Get() != "")
	}, func() {
		choose := func() {
			cfg := f.nasConfig(kind)
			if _, err := nas.ShareConfig(cfg, true); err != nil {
				f.errMsg.Set(err.Error())
				return
			}
			if cfg.Username == "" || cfg.Password == "" {
				f.errMsg.Set(i18n.T("welcome.sourceForm.nasCredentials"))
				return
			}
			f.errMsg.Set("")
			f.driveChoosing.Set(true)
		}
		btn := studio.Button(i18n.T("welcome.sourceForm.driveChoose"), studio.ButtonSecondary, colors, choose)
		w.bindSourceAction("drive:choose", btn, choose, false, colors)
	})
	w.formSwitchRow(i18n.T("welcome.sourceForm.driveBrowseOnly"), f.browseOnly, colors)
}
