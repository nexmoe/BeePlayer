package library

import (
	"encoding/json"
	"errors"
	"io/fs"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestWorkSeasonSyncRejectsOtherOriginAndUnsafeRoutes(t *testing.T) {
	ctx := t.Context()
	a, b := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
	key := func(db *DB, endpoint string) CatalogDetailKey {
		t.Helper()
		if err := db.PutSource(ctx, Source{ID: "catalog", Kind: "plugin", Name: "Movies", Endpoint: endpoint}); err != nil {
			t.Fatal(err)
		}
		k, err := db.CatalogKey(ctx, "catalog", "test/movies@1", "item", "zh")
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	from := key(a, "https://one.example")
	to := key(b, "https://two.example")
	d := vfs.CatalogDetail{Card: vfs.CatalogCard{ID: from.ItemID, MediaKind: "movie", PluginMetadata: vfs.PluginMetadata{Title: "Movie"}}, Episodes: []vfs.CatalogEpisode{{Name: "Full", Path: "film/main"}}}
	if err := a.SaveCatalogDetail(ctx, from, d); err != nil {
		t.Fatal(err)
	}
	rows, err := a.ExportWorkRecords(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var route OutboxEntry
	for _, r := range rows {
		if r.Kind == SyncKindWorkSeason {
			route = r
		}
	}
	if route.EntityKey == "" {
		t.Fatal("missing season")
	}
	if err := b.ApplyWorkRecords(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.CachedCatalogDetail(ctx, to); ok {
		t.Fatal("bound route to a different source")
	}
	to = key(b, "https://one.example")
	var s workSeason
	if err := json.Unmarshal(route.Payload, &s); err != nil {
		t.Fatal(err)
	}
	s.Detail.Episodes[0].Path = "https://example.test/movie?token=secret"
	bad := route
	bad.Payload, err = json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ApplyWorkRecords(ctx, []OutboxEntry{bad}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("unsafe path accepted: %v", err)
	}
	if _, ok := b.CachedCatalogDetail(ctx, to); ok {
		t.Fatal("persisted a signed stream")
	}
	if err := b.ApplyWorkRecords(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if got, ok := b.CachedCatalogDetail(ctx, to); !ok || got.Episodes[0].Path != "film/main" {
		t.Fatal("valid relative route not restored")
	}
}
