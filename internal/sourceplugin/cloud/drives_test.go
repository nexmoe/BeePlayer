package cloud

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"golang.org/x/net/webdav"
)

func TestDriveBrandAccounts(t *testing.T) {
	for _, d := range Drives() {
		t.Run("user can save independent read-only "+string(d.Kind)+" connections", func(t *testing.T) {
			// Given two accessible media folders on a supported account.
			cfg := vfs.SourceConfig{Kind: d.Kind, Name: "Collection", ExportPath: "/Movies"}
			switch d.Kind {
			case vfs.SourceInfiniCloud:
				cfg.URL = "https://sample.teracloud.jp/dav/"
			case vfs.SourceNextcloud:
				cfg.URL = "https://cloud.example.org/remote.php/dav/files/user/"
			}
			auth := vfs.SourceCredentials{Username: "user", Password: "app password"}
			// When saving each folder as a different source.
			p, err := d.Open(t.Context(), "one", cfg, auth)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			cfg.ExportPath, cfg.Name = "/TV", ""
			q, err := d.Open(t.Context(), "two", cfg, auth)
			if err != nil {
				t.Fatal(err)
			}
			defer q.Close()
			// Then the sources keep the brand, support indexing, and never expose uploads.
			if p.ID() != "one" || q.ID() != "two" || p.Kind() != d.Kind || q.Kind() != d.Kind || p.(interface{ Name() string }).Name() != "Collection" || q.(interface{ Name() string }).Name() != d.DisplayName() || !vfs.ScanAllowed(p) {
				t.Fatalf("incorrect saved source for %s", d.Kind)
			}
			if _, ok := p.(vfs.WritableProvider); ok {
				t.Fatal("a media source exposed WebDAV write access")
			}
			if _, err := d.Open(t.Context(), "no-credential", cfg, vfs.SourceCredentials{}); err == nil {
				t.Fatal("missing credentials accepted")
			}
			if _, err := d.Open(t.Context(), "traversal", vfs.SourceConfig{URL: cfg.URL, ExportPath: "/TV/../outside"}, auth); err == nil {
				t.Fatal("parent directory accepted")
			}
			if _, err := d.Folder("https://example.org/movies"); err == nil {
				t.Fatal("URL accepted as folder")
			}
			if !strings.HasPrefix(d.Help(), "https://") {
				t.Fatal("missing official HTTPS setup guide")
			}
		})
	}
}

func TestDriveSelectedFolder(t *testing.T) {
	t.Run("user lists and seeks video only within the chosen cloud folder", func(t *testing.T) {
		// Given an authenticated HTTPS WebDAV account with files inside and outside the selected folder.
		root := t.TempDir()
		const folder = "精选 #1? 100%"
		if err := os.Mkdir(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{filepath.Join(folder, "Film.mkv"), "private.mkv"} {
			if err := os.WriteFile(filepath.Join(root, file), []byte("start-middle-end"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		dav := &webdav.Handler{Prefix: "/my/nc/remote.php/dav/files/account", FileSystem: webdav.Dir(root), LockSystem: webdav.NewMemLS()}
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if user, _, _ := r.BasicAuth(); user == "throttled" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			if user, pass, ok := r.BasicAuth(); !ok || user != "reader" || pass != "app secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			dav.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		d, ok := Lookup(vfs.SourceNextcloud)
		if !ok {
			t.Fatal("missing Nextcloud")
		}
		cfg := vfs.SourceConfig{URL: srv.URL + dav.Prefix + "/", ExportPath: "/" + folder + "/"}
		auth := vfs.SourceCredentials{Username: "reader", Password: "app secret"}
		// When listing the folder and seeking six bytes into the video.
		p, err := d.open(t.Context(), "home", cfg, auth, srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		entries, err := p.List(t.Context(), "")
		if err != nil || len(entries) != 1 || entries[0].Path != "Film.mkv" || entries[0].SourceID != "home" {
			t.Fatalf("unexpected folder entries %+v, %v", entries, err)
		}
		info, err := p.Stat(t.Context(), entries[0].Path)
		if err != nil || info.Size != 16 {
			t.Fatalf("unexpected file info %+v, %v", info, err)
		}
		stream, size, err := p.OpenRange(t.Context(), entries[0].Path, 6, 6)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		got, err := io.ReadAll(stream)
		// Then the selected bytes are returned, with no access above that folder.
		if err != nil || string(got) != "middle" || size != 16 {
			t.Fatalf("range %q / %d: %v", got, size, err)
		}
		if _, err := p.Stat(t.Context(), "../private.mkv"); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("folder escape: %v", err)
		}
		auth.Password = "revoked"
		revoked, err := d.open(t.Context(), "revoked", cfg, auth, srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		defer revoked.Close()
		if _, err := revoked.List(t.Context(), ""); !errors.Is(err, fs.ErrPermission) || err.Error() != i18n.T("welcome.sourceForm.driveUnauthorized") {
			t.Fatalf("expected denied access, got %v", err)
		}
		auth.Username = "throttled"
		limited, err := d.open(t.Context(), "limited", cfg, auth, srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		defer limited.Close()
		if _, err := limited.List(t.Context(), ""); err == nil || err.Error() != i18n.T("welcome.sourceForm.driveTooManyRequests") {
			t.Fatalf("missing retry guidance, got %v", err)
		}
	})
}

func TestDriveEndpointPolicy(t *testing.T) {
	t.Run("user can switch data regions and select Koofr shared folders", func(t *testing.T) {
		// Given a provider with multiple supported endpoints.
		for kind, raw := range map[vfs.SourceKind]string{
			vfs.SourceKoofr: KoofrShared, vfs.SourcePCloud: PCloudEU, vfs.SourceInfiniCloud: "https://a.infini-cloud.net/dav/",
		} {
			// When choosing an alternate server.
			d, _ := Lookup(kind)
			got, err := d.Server(raw)
			// Then the correct endpoint is used for that brand only.
			if err != nil || got != raw {
				t.Fatalf("expected %s, got %s (%v)", raw, got, err)
			}
			if _, err := d.Server("https://wrong.example.org/"); err == nil {
				t.Fatal("untrusted host accepted")
			}
		}
	})
	t.Run("user is protected from unsafe or stale server configuration", func(t *testing.T) {
		// Given a synchronized server URL with invalid or private components.
		for kind, invalid := range map[vfs.SourceKind][]string{
			vfs.Source123Pan:      {"https://webdav.123pan.cn.example.org/webdav/", "https://attacker@webdav.123pan.cn/webdav/", "http://webdav.123pan.cn/webdav/"},
			vfs.SourcePikPak:      {"https://dav.mypikpak.com/?token=private", "https://dav.mypikpak.com:8080"},
			vfs.SourceJianguoyun:  {"https://dav.jianguoyun.com/dav/other/"},
			vfs.SourceInfiniCloud: {"https://a.teracloud.jp.example.org/dav/", "https://a.teracloud.jp:8443/dav/"},
			vfs.SourceNextcloud:   {"", "https://", "https://user:password@example.org/dav/", "https://example.org/dav/#private", "https://example.org/dav/?token=private", "http://example.org/dav/", "https://example.org:65536/dav/", "https://example.org/public.php/dav/files/token", "https://example.org/%2e%2e/files/"},
		} {
			d, _ := Lookup(kind)
			for _, raw := range invalid {
				// When the connection is restored.
				_, err := d.Open(t.Context(), "id", vfs.SourceConfig{URL: raw}, vfs.SourceCredentials{Username: "user", Password: "secret"})
				// Then it is rejected before any credentials can be transmitted or logged.
				if err == nil || (raw != "" && strings.Contains(err.Error(), raw)) {
					t.Fatalf("unsafe URL handled incorrectly: %v", err)
				}
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		d, _ := Lookup(vfs.Source123Pan)
		if _, err := d.Open(ctx, "id", vfs.SourceConfig{}, vfs.SourceCredentials{}); !errors.Is(err, context.Canceled) {
			t.Fatal("canceled connection proceeded")
		}
	})
}
