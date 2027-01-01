// Surface: native NAS library and network share setup.
package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestNASLibrarySetup(t *testing.T) {
	for _, kind := range []vfs.SourceKind{"ugreen", "zspace"} {
		t.Run("user connects a "+string(kind)+" media library without installing Emby", func(t *testing.T) {
			// Given a server exposing only the media library account and an empty view.
			prefix := ""
			if kind == "zspace" {
				prefix = "/emby"
			}
			mux := http.NewServeMux()
			mux.HandleFunc("POST "+prefix+"/Users/AuthenticateByName", func(w http.ResponseWriter, r *http.Request) {
				var data struct{ Username, Pw string }
				if json.NewDecoder(r.Body).Decode(&data) != nil || data.Username != "viewer" || data.Pw != "media-password" {
					http.Error(w, "unauthorized", 401)
					return
				}
				fmt.Fprint(w, `{"AccessToken":"private-token","User":{"Id":"user1"}}`)
			})
			mux.HandleFunc("GET "+prefix+"/Users/user1/Views", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Emby-Token") != "private-token" {
					http.Error(w, "unauthorized", 401)
					return
				}
				fmt.Fprint(w, `{"Items":[]}`)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			a := newV2App(t, t.TempDir())
			checkPluginE2E(t, a.ensureMediaPlatform())
			installTestSource(t, a, kind)
			// When the user signs in and saves the connection.
			auth, err := a.AuthenticateJellyfinSource(t.Context(), kind, srv.URL, "viewer", "media-password")
			checkPluginE2E(t, err)
			row, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: kind, URL: srv.URL, UserID: auth.UserID, APIKey: auth.AccessToken, Password: "media-password"})
			checkPluginE2E(t, err)
			// Then the library retains the brand and stores only a session token in secrets.
			if !a.isMediaServer(t.Context(), row.ID) || row.Kind != string(kind) || row.Name == "" || row.SecretRef == "" || strings.Contains(row.ConfigJSON, "private-token") || strings.Contains(row.ConfigJSON, "media-password") {
				t.Fatalf("invalid saved media library %s", row.Kind)
			}
			secret, err := a.Secrets.Get(row.SecretRef)
			checkPluginE2E(t, err)
			if strings.Contains(string(secret), "media-password") || !strings.Contains(string(secret), "private-token") {
				t.Fatal("incorrect credentials retained")
			}
			p, err := a.sourceProvider(t.Context(), row.ID)
			checkPluginE2E(t, err)
			if _, ok := p.(vfs.MediaServerProvider); !ok || p.Kind() != kind {
				t.Fatal("missing remote library")
			}
			_, err = p.List(t.Context(), "")
			checkPluginE2E(t, err)
		})
	}
}

func TestNASFolderSetup(t *testing.T) {
	for _, kind := range []vfs.SourceKind{"xiaomi", "huawei", "hikvision", "lenovo", "terramaster", "synology", "qnap"} {
		t.Run("user saves a scoped "+string(kind)+" folder and keeps credentials on this NAS", func(t *testing.T) {
			// Given a local account with access to a specific media folder.
			a := newV2App(t, t.TempDir())
			checkPluginE2E(t, a.ensureMediaPlatform())
			installTestSource(t, a, kind)
			cfg := welcome.SourceConfig{Kind: kind, Host: "nas.local", Share: "Media", ExportPath: "Shows/电影", BrowseOnly: true, Username: "viewer", Password: "test-only"}
			// When the user adds the connection in browse-only mode.
			row, err := a.AddVFSSource(t.Context(), cfg)
			checkPluginE2E(t, err)
			saved, err := sourceSettings(row)
			checkPluginE2E(t, err)
			// Then the folder and plugin survive editing, with no silent credential reuse on another destination.
			if saved.PluginID != "io.beeplayer.source."+string(kind) || saved.Name == "" || row.ScanEnabled || !saved.BrowseOnly || saved.Share != "Media" || saved.Port != "445" || saved.ExportPath != cfg.ExportPath || row.SecretRef == "" || strings.Contains(row.ConfigJSON, "viewer") || strings.Contains(row.ConfigJSON, "test-only") {
				t.Fatal("incorrect public NAS configuration")
			}
			saved.Name = "Renamed"
			_, err = a.UpdateVFSSource(t.Context(), row.ID, saved)
			checkPluginE2E(t, err)
			saved.Port = "1445"
			if _, err = a.UpdateVFSSource(t.Context(), row.ID, saved); err == nil {
				t.Fatal("reused credentials on a new port")
			}
			p, err := a.sourceProvider(t.Context(), row.ID)
			checkPluginE2E(t, err)
			if p.Kind() != kind || a.isMediaServer(t.Context(), row.ID) {
				t.Fatal("lost NAS source identity")
			}
		})
	}
}

func TestNASShareSamba(t *testing.T) {
	port := os.Getenv("BEEPLAYER_TEST_SAMBA_PORT")
	if port == "" {
		t.Skip("set BEEPLAYER_TEST_SAMBA_PORT for the loopback Samba fixture")
	}
	t.Run("user chooses a shared folder and seeks in an original file", func(t *testing.T) {
		// Given a read-only Samba share with Media/Shows/Test.mp4 on localhost.
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.ensureMediaPlatform())
		installTestSource(t, a, vfs.SourceXiaomi)
		cfg := welcome.SourceConfig{Kind: "xiaomi", Host: "127.0.0.1", Port: port, Share: "Media", ExportPath: "Shows", BrowseOnly: true, Username: "viewer", Password: "nas-test-only"}
		// When opening a saved connection scoped to Shows.
		row, err := a.AddVFSSource(t.Context(), cfg)
		checkPluginE2E(t, err)
		p, err := a.sourceProvider(t.Context(), row.ID)
		checkPluginE2E(t, err)
		entries, err := p.List(t.Context(), "")
		checkPluginE2E(t, err)
		if len(entries) != 1 || entries[0].Path != "Test.mp4" {
			t.Fatalf("unexpected folder %v", entries)
		}
		stream, total, err := p.OpenRange(t.Context(), "Test.mp4", 5, 4)
		checkPluginE2E(t, err)
		defer stream.Close()
		b, err := io.ReadAll(stream)
		// Then only the selected bytes are read and the full media length is known.
		if err != nil || string(b) != "5678" || total != 36 {
			t.Fatal(string(b), total, err)
		}
	})
}
