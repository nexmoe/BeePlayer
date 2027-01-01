package library

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCloudDriveSync(t *testing.T) {
	for _, brand := range []string{"123pan", "pikpak", "jianguoyun", "nextcloud", "koofr", "infinicloud", "yandexdisk", "pcloud"} {
		t.Run("user restores the selected "+brand+" folder without exposing credentials", func(t *testing.T) {
			// Given a browse-only cloud connection with a folder that contains URL punctuation.
			ctx := t.Context()
			src, dst := openSyncV2TestDB(t, ":memory:"), openSyncV2TestDB(t, ":memory:")
			folder := "Movies/精选 #1"
			raw, err := json.Marshal(map[string]any{"root": folder, "browseOnly": true, "deviceOnly": "private", "pluginId": "io.beeplayer.source." + brand})
			requireSyncV2OK(t, err)
			row := Source{ID: "home-library", Kind: brand, Name: "Family", Endpoint: "https://drive.example.com/dav/", ConfigJSON: string(raw), SecretRef: "local-key"}
			requireSyncV2OK(t, src.PutSource(ctx, row))
			// When the second device restores the connection and receives the library index.
			entries, err := src.ExportLibrarySources(ctx)
			requireSyncV2OK(t, err)
			if len(entries) != 1 {
				t.Fatalf("exported %d connections, want one", len(entries))
			}
			requireSyncV2OK(t, dst.ApplyLibrarySource(ctx, entries[0]))
			index, err := src.ExportLibraryIndexCheckpoint(ctx, row.ID)
			requireSyncV2OK(t, err)
			// Then the brand, folder and scan preference survive while credentials stay local.
			restored, err := dst.GetSource(ctx, row.ID)
			requireSyncV2OK(t, err)
			var cfg struct {
				Folder string `json:"root"`
				Browse bool   `json:"browseOnly"`
				Plugin string `json:"pluginId"`
			}
			requireSyncV2OK(t, json.Unmarshal([]byte(restored.ConfigJSON), &cfg))
			if restored.Kind != brand || index.SourceKind != brand || index.SourceID != row.ID || restored.ScanEnabled || cfg.Folder != folder || !cfg.Browse || cfg.Plugin != "io.beeplayer.source."+brand {
				t.Fatalf("connection changed during sync: %+v", restored)
			}
			if restored.SecretRef != "" || strings.Contains(string(entries[0].Payload), "local-key") || strings.Contains(string(entries[0].Payload), "private") {
				t.Fatal("credentials leaked into the connection snapshot")
			}
		})
	}
	t.Run("user keeps personal credentials isolated if the remote server changes", func(t *testing.T) {
		// Given two devices use different servers for one Nextcloud source.
		ctx := t.Context()
		src, dst := openSyncV2TestDB(t, ":memory:"), openSyncV2TestDB(t, ":memory:")
		row := Source{ID: "home", Kind: "nextcloud", Endpoint: "https://old.example.org/remote.php/dav/", ConfigJSON: `{"url":"https://old.example.org/remote.php/dav/"}`, SecretRef: "old-credential", UpdatedAt: time.Unix(1, 0)}
		requireSyncV2OK(t, dst.PutSource(ctx, row))
		row.Endpoint = "https://new.example.org/remote.php/dav/"
		row.ConfigJSON = `{"url":"https://new.example.org/remote.php/dav/"}`
		row.UpdatedAt = time.Unix(1000, 0)
		requireSyncV2OK(t, src.PutSource(ctx, row))
		// When the remote update changes the server.
		entries, err := src.ExportLibrarySources(ctx)
		requireSyncV2OK(t, err)
		if len(entries) != 1 {
			t.Fatalf("exported %d sources", len(entries))
		}
		requireSyncV2OK(t, dst.ApplyLibrarySource(ctx, entries[0]))
		// Then the new destination cannot access credentials saved for the old one.
		current, err := dst.GetSource(ctx, row.ID)
		requireSyncV2OK(t, err)
		if current.SecretRef != "" || current.Endpoint != row.Endpoint {
			t.Fatalf("unexpected restored source: %+v", current)
		}
	})
}
