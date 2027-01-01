package welcome

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"golang.org/x/net/webdav"
)

func TestCloudDriveConnectionSheet(t *testing.T) {
	for _, tt := range []struct {
		kind     SourceKind
		endpoint string
	}{
		{"123pan", "https://webdav.123pan.cn/webdav/"},
		{"pikpak", "https://dav.mypikpak.com/"},
		{"jianguoyun", "https://dav.jianguoyun.com/dav/"},
		{"koofr", "https://app.koofr.net/dav/Koofr/"},
		{"pcloud", "https://webdav.pcloud.com/"},
		{"yandexdisk", "https://webdav.yandex.ru/"},
		{"nextcloud", ""},
		{"infinicloud", ""},
	} {
		t.Run("user opens the "+string(tt.kind)+" setup sheet and only enters personal details", func(t *testing.T) {
			// Given this provider is shipped with the player.
			w := New(WelcomeDeps{BuiltinSourceKinds: func() []SourceKind { return []SourceKind{tt.kind} }})
			t.Cleanup(w.Close)
			w.SelectNav(NavSources)
			view := ui.NewTester(w.View(), 960, 890)
			t.Cleanup(view.Close)
			view.Frame()
			// When the user chooses it from cloud storage.
			if err := view.Click("Quick Connect " + string(tt.kind)); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			// Then the sheet has a default name, the provider help and only necessary address fields.
			form := w.sourceForm
			cfg := form.toConfig(nil)
			if cfg.Name != sourceKindBadgeLabel(tt.kind) || cfg.URL != tt.endpoint || cfg.Kind != tt.kind {
				t.Fatalf("wrong defaults: %q, %q, %q", cfg.Name, cfg.URL, cfg.Kind)
			}
			if _, ok := view.Find(i18n.T("welcome.sourceForm.serverURL")); ok != (tt.endpoint == "") {
				t.Fatalf("wrong server field visibility: %v", view.Texts())
			}
			for _, key := range []string{"driveFolder", "driveHelp", "driveBrowseOnly"} {
				if _, ok := view.Find(i18n.T("welcome.sourceForm." + key)); !ok {
					t.Fatalf("missing field %s: %v", key, view.Texts())
				}
			}
			// Saving without a required credential leaves the sheet open.
			w.submitSourceForm()
			wantError := "driveCredentialsRequired"
			if tt.endpoint == "" {
				wantError = "driveInvalidURL"
			}
			if !w.sourceModalOpen.Peek() || form.errMsg.Peek() != i18n.T("welcome.sourceForm."+wantError) {
				t.Fatalf("validation: %q", form.errMsg.Peek())
			}
		})
	}
}

func TestCloudDrivePicker(t *testing.T) {
	t.Run("user picks a nested folder on an authenticated drive before saving", func(t *testing.T) {
		// Given a WebDAV server with an authorized media folder, a movie, and a subfolder.
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "Shows", "科幻"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "film.mp4"), []byte("movie"), 0600); err != nil {
			t.Fatal(err)
		}
		dav := &webdav.Handler{FileSystem: webdav.Dir(root), LockSystem: webdav.NewMemLS()}
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if user, pass, ok := r.BasicAuth(); !ok || user != "user" || pass != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			dav.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		p, err := vfs.NewWebDAV(vfs.WebDAVConfig{ID: "test", URL: srv.URL, Client: srv.Client(), Username: "user", Password: "secret"})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		w := New(WelcomeDeps{})
		t.Cleanup(w.Close)
		w.openAddSourceModalForKind("nextcloud")
		w.sourceForm.exportPath.Set("Manual")
		w.sourceForm.driveChoosing.Set(true)
		view := ui.NewTester(func() {
			w.renderDriveFolders(p, func() studio.Colors { return studio.LightColors })
		}, 390, 600)
		t.Cleanup(view.Close)
		waitFor := func(label string) {
			t.Helper()
			waitUntilWelcome(t, view, func() bool { _, ok := view.Find(label); return ok }, label)
		}
		click := func(label string) {
			t.Helper()
			waitFor(label)
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			view.Frame()
		}
		// When the user navigates into a folder, up again, then picks a nested directory.
		waitFor("Shows")
		if view.HasText("film.mp4") {
			t.Fatal("folder picker displayed a media file")
		}
		click("Shows")
		waitFor("科幻")
		click(i18n.T("welcome.sourceForm.driveFolderUp"))
		click("Shows")
		click("科幻")
		waitFor(i18n.T("welcome.sourceForm.driveNoFolders"))
		if w.sourceForm.exportPath.Peek() != "Manual" {
			t.Fatal("tentative selection changed the saved field")
		}
		click(i18n.T("welcome.sourceForm.driveFolderUse"))
		// Then the exact path is filled in and the sheet still awaits explicit submission.
		if w.sourceForm.exportPath.Peek() != "Shows/科幻" || w.sourceForm.driveChoosing.Peek() || !w.sourceModalOpen.Peek() {
			t.Fatalf("selection %q, choosing %v", w.sourceForm.exportPath.Peek(), w.sourceForm.driveChoosing.Peek())
		}
		assertReactiveClean(t, view)
	})
	for _, tc := range []struct {
		status int
		key    string
	}{
		{http.StatusUnauthorized, "driveUnauthorized"},
		{http.StatusTooManyRequests, "driveTooManyRequests"},
		{http.StatusServiceUnavailable, "driveReadFailed"},
	} {
		t.Run("user keeps the current folder when a connection fails with "+http.StatusText(tc.status), func(t *testing.T) {
			// Given an unavailable or rate-limited WebDAV account.
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status) }))
			t.Cleanup(srv.Close)
			p, err := vfs.NewWebDAV(vfs.WebDAVConfig{ID: "test", URL: srv.URL, Client: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			w := New(WelcomeDeps{})
			t.Cleanup(w.Close)
			w.sourceForm.exportPath.Set("Movies")
			// When the user attempts to browse.
			view := ui.NewTester(func() { w.renderDriveFolders(p, func() studio.Colors { return studio.LightColors }) }, 360, 600)
			t.Cleanup(view.Close)
			// Then the provider-specific failure is visible and no unusable folder can be selected.
			waitUntilWelcome(t, view, func() bool { return view.HasText(i18n.T("welcome.sourceForm." + tc.key)) }, tc.key)
			if view.HasText(i18n.T("welcome.sourceForm.driveFolderUse")) || w.sourceForm.exportPath.Peek() != "Movies" {
				t.Fatal("an error was mistaken for an empty folder")
			}
			assertReactiveClean(t, view)
		})
	}
}

func TestCloudDriveEditing(t *testing.T) {
	for _, locale := range i18n.SupportedLanguages {
		t.Run("user edits a saved account without revealing credentials in "+locale, func(t *testing.T) {
			// Given an existing account with locally stored credentials.
			previous := i18n.Locale()
			i18n.ApplyLocale(locale)
			t.Cleanup(func() { i18n.ApplyLocale(previous) })
			w := New(WelcomeDeps{})
			t.Cleanup(w.Close)
			view := ui.NewTester(w.View(), 640, 810)
			t.Cleanup(view.Close)
			view.Frame()
			// When opening its edit sheet.
			w.showEditSourceModal(SourceItem{ID: "library", Kind: "pikpak", Name: "Family", Config: SourceConfig{URL: "https://dav.mypikpak.com/", ExportPath: "Family", BrowseOnly: true}})
			view.Frame()
			// Then a typed folder and browse setting survive, but stored credentials are never requested for the picker.
			cfg := w.sourceForm.toConfig(nil)
			if cfg.Name != "Family" || cfg.ExportPath != "Family" || !cfg.BrowseOnly || cfg.Password != "" || cfg.Username != "" {
				t.Fatalf("unexpected edit form: %+v", cfg)
			}
			if _, ok := view.Find(i18n.T("welcome.sourceForm.driveChoose")); ok {
				t.Fatal("picker should not use a saved password")
			}
			for _, key := range []string{"driveHelp", "driveAppPassword", "driveUsername", "driveBrowseOnly"} {
				if _, ok := view.Find(i18n.T("welcome.sourceForm." + key)); !ok {
					t.Fatalf("missing %s in %v", key, view.Texts())
				}
			}
			assertReactiveClean(t, view)
		})
	}
}
