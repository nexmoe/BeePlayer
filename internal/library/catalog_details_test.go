package library

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestCatalogSnapshotIsolation(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutSource(ctx, Source{ID: "online", Kind: "plugin", Name: "First account"}); err != nil {
		t.Fatal(err)
	}
	src, err := db.GetSource(ctx, "online")
	if err != nil {
		t.Fatal(err)
	}
	key, err := db.CatalogKey(ctx, src.ID, "catalog@1", "adventure", "zh")
	if err != nil {
		t.Fatal(err)
	}
	key.Season = 2
	detail := vfs.CatalogDetail{
		Card:    vfs.CatalogCard{ID: key.ItemID, MediaKind: "series", ExternalIDs: map[string]string{"tmdb": "22", "unknown": "secret"}, Filters: map[string][]string{"route": {"secret"}}, PluginMetadata: vfs.PluginMetadata{Title: "Adventure", ArtworkURL: "https://example.org/p.jpg?key=secret"}},
		Seasons: []vfs.CatalogSeason{{Number: 1, Loaded: true}, {Number: 2, Loaded: true, ExternalIDs: map[string]string{"bilibili-pgc": "1234"}}}, DefaultSeason: 2,
		Episodes: []vfs.CatalogEpisode{{Name: "Arrival", Path: "episodes/two", Season: 2, Episode: 1, Sources: []string{"secret"}}},
	}
	before, err := db.CatalogSnapshotVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCatalogDetail(ctx, key, detail); err != nil {
		t.Fatal(err)
	}
	after, err := db.CatalogSnapshotVersion(ctx)
	if err != nil || DirtyTables(before, after) != CatalogWorks {
		t.Fatalf("unexpected tables invalidated: %v %v", DirtyTables(before, after), err)
	}
	if !detail.Seasons[0].Loaded || len(detail.Episodes[0].Sources) != 1 {
		t.Fatal("sanitizing modified the live detail")
	}
	check := func(ctx context.Context, k CatalogDetailKey, want bool) {
		t.Helper()
		got, ok := db.CachedCatalogDetail(ctx, k)
		if ok != want {
			t.Fatalf("hit=%v, want %v for %+v", ok, want, k)
		}
		if ok && (len(got.Seasons) != 2 || got.Seasons[0].Loaded || !got.Seasons[1].Loaded || got.Seasons[1].ExternalIDs["bilibili-pgc"] != "1234" || got.Card.ExternalIDs["tmdb"] != "22") {
			t.Fatalf("lost public metadata %+v", got)
		}
	}
	check(ctx, key, true)
	raw, err := db.reader().Query(ctx, "SELECT detail FROM catalog_details")
	if err != nil || len(raw.Values) != 1 || strings.Contains(readText(raw.Values[0][0]), "secret") {
		t.Fatal("stored private route/filter/artwork", err)
	}
	for _, change := range []func(*CatalogDetailKey){
		func(k *CatalogDetailKey) { k.Season = 1 }, func(k *CatalogDetailKey) { k.Language = "en" }, func(k *CatalogDetailKey) { k.Provider = "catalog@2" }, func(k *CatalogDetailKey) { k.UpdatedAt = time.Now().Add(time.Hour) },
	} {
		k := key
		change(&k)
		check(ctx, k, false)
	}
	k := key
	k.Season = 0
	check(ctx, k, true)
	for _, change := range []func(*vfs.CatalogDetail){
		func(d *vfs.CatalogDetail) { d.Card.Live = true }, func(d *vfs.CatalogDetail) { d.NextCursor = "next" }, func(d *vfs.CatalogDetail) { d.UnavailableReason = "unavailable" }, func(d *vfs.CatalogDetail) {
			d.Episodes = []vfs.CatalogEpisode{{Path: "https://example.org/movie?token=secret"}}
		},
	} {
		bad := detail
		change(&bad)
		if err := db.SaveCatalogDetail(ctx, key, bad); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("unsafe snapshot accepted: %v", err)
		}
	}
	check(ctx, key, true)
	if _, err := db.db.Execute(ctx, "UPDATE catalog_details SET saved_at=0"); err != nil {
		t.Fatal(err)
	}
	check(ctx, key, true)
	if _, stale, ok := db.StoredCatalogDetail(ctx, key); !ok || !stale {
		t.Fatal("expired season must be available for offline display and marked for revalidation")
	}
	src.Name = "New account"
	if err := db.PutSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCatalogDetail(ctx, key, detail); err != nil {
		t.Fatal(err)
	}
	check(ctx, key, false)
}

func TestCatalogSnapshotLongTermRetention(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := Open(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.PutSource(ctx, Source{ID: "online", Kind: "plugin", Name: "Shows"}); err != nil {
		t.Fatal(err)
	}
	key, err := db.CatalogKey(ctx, "online", "test@1", "0", "zh")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 140 {
		k := key
		k.ItemID = strconv.Itoa(i)
		d := vfs.CatalogDetail{Card: vfs.CatalogCard{ID: k.ItemID, MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Show " + k.ItemID}}, Episodes: []vfs.CatalogEpisode{{Season: 1, Episode: 1, Name: "Episode", Path: "show/" + k.ItemID}}}
		if err = db.SaveCatalogDetail(ctx, k, d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.db.Execute(ctx, "UPDATE catalog_details SET saved_at=?", timeValue(time.Now().Add(-30*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openWorkTest(t, file)
	if d, stale, ok := db.StoredCatalogDetail(ctx, key); !ok || !stale || d.Episodes[0].Path != "show/0" {
		t.Fatal("a complete season was lost to age or eviction")
	}
	if w, err := db.GetWork(ctx, CatalogItemID("online", "0")); err != nil || len(w.Episodes) != 1 {
		t.Fatalf("missing work after restart: %v", err)
	}
}

func TestDevCatalogSnapshotsStayLocalAndClearOnReload(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutSource(ctx, Source{ID: "online", Kind: "plugin", Name: "Dev Catalog", Endpoint: "plugin://com.example.catalog"}); err != nil {
		t.Fatal(err)
	}
	devKey, err := db.CatalogKey(ctx, "online", "com.example.catalog/main@dev:1.0.0", "item-1", "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	relKey, err := db.CatalogKey(ctx, "online", "com.example.other/main@1.0.0", "item-2", "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	devDetail := vfs.CatalogDetail{
		Card:     vfs.CatalogCard{ID: "item-1", MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Dev Show"}},
		Episodes: []vfs.CatalogEpisode{{Season: 1, Episode: 1, Name: "Ep 1", Path: "dev/ep1"}},
	}
	relDetail := vfs.CatalogDetail{
		Card:     vfs.CatalogCard{ID: "item-2", MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Rel Show"}},
		Episodes: []vfs.CatalogEpisode{{Season: 1, Episode: 1, Name: "Ep 1", Path: "rel/ep1"}},
	}
	if err := db.SaveCatalogDetail(ctx, devKey, devDetail); err != nil {
		t.Fatalf("SaveCatalogDetail dev: %v", err)
	}
	if err := db.SaveCatalogDetail(ctx, relKey, relDetail); err != nil {
		t.Fatalf("SaveCatalogDetail rel: %v", err)
	}
	if got, ok := db.CachedCatalogDetail(ctx, devKey); !ok || len(got.Episodes) != 1 || got.Episodes[0].Path != "dev/ep1" {
		t.Fatalf("expected dev snapshot to restore locally, got ok=%v detail=%+v", ok, got)
	}

	// Dev snapshots must never enter cross-device sync export.
	entries, err := db.ExportWorkRecords(ctx)
	if err != nil {
		t.Fatalf("ExportWorkRecords: %v", err)
	}
	for _, e := range entries {
		if e.Kind == SyncKindWorkSeason && strings.Contains(string(e.Payload), "@dev:") {
			t.Fatalf("dev catalog snapshot leaked into sync export: %s", string(e.Payload))
		}
	}

	// Reloading the dev plugin clears only its @dev: rows and keeps other rows intact.
	if err := db.ClearDevCatalogDetails(ctx, "com.example.catalog"); err != nil {
		t.Fatalf("ClearDevCatalogDetails: %v", err)
	}
	if _, ok := db.CachedCatalogDetail(ctx, devKey); ok {
		t.Fatal("expected dev snapshot to be cleared after plugin reload")
	}
	if _, ok := db.CachedCatalogDetail(ctx, relKey); !ok {
		t.Fatal("expected unrelated released snapshot to remain cached")
	}
}
