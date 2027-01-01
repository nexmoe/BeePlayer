package library

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestNASSourceSync(t *testing.T) {
	for _, tc := range []struct {
		kind, endpoint, old, incoming string
	}{
		{"xiaomi", "nas.local", `{"host":"nas.local","port":"445","share":"Media"}`,
			`{"host":"nas.local","port":"1445","share":"Media #1","root":"Shows/精选 @home","browseOnly":true,"deviceOnly":"private"}`},
		{"ugreen", "https://other.example.org:9443", `{"url":"https://nas.local:9443"}`,
			`{"url":"https://other.example.org:9443","userID":"private"}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			// Given a saved account, changing the target must not transfer its credential.
			ctx := t.Context()
			src, dst := openSyncV2TestDB(t, ":memory:"), openSyncV2TestDB(t, ":memory:")
			row := Source{ID: "home", Kind: tc.kind, Endpoint: "nas.local", SecretRef: "private", ConfigJSON: tc.old, UpdatedAt: time.Unix(1, 0)}
			if tc.kind == "ugreen" {
				row.Endpoint = "https://nas.local:9443"
			}
			requireSyncV2OK(t, dst.PutSource(ctx, row))
			row.Endpoint, row.ConfigJSON, row.UpdatedAt = tc.endpoint, tc.incoming, time.Unix(1000, 0)
			requireSyncV2OK(t, src.PutSource(ctx, row))
			entries, err := src.ExportLibrarySources(ctx)
			requireSyncV2OK(t, err)
			if len(entries) != 1 || strings.Contains(string(entries[0].Payload), "private") {
				t.Fatal("missing or unsafe connection export")
			}
			requireSyncV2OK(t, dst.ApplyLibrarySource(ctx, entries[0]))
			got, err := dst.GetSource(ctx, row.ID)
			requireSyncV2OK(t, err)
			if got.SecretRef != "" || got.Endpoint != tc.endpoint || got.Kind != tc.kind {
				t.Fatal("credentials were retained or the target changed")
			}
			var cfg vfs.SourceConfig
			requireSyncV2OK(t, json.Unmarshal([]byte(got.ConfigJSON), &cfg))
			if tc.kind == "xiaomi" && (cfg.Share != "Media #1" || cfg.ExportPath != "Shows/精选 @home" || cfg.Port != "1445" || !cfg.BrowseOnly || got.ScanEnabled) {
				t.Fatal("restored a different shared folder")
			}
		})
	}
}
