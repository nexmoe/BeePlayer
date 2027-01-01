package library

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func openWorkTest(t *testing.T, path string) *DB {
	t.Helper()
	d, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestWorkIndexAndCatalogConverge(t *testing.T) {
	ctx := t.Context()
	d := openWorkTest(t, ":memory:")
	series := MediaItem{ID: "indexed", Kind: "series", Title: "怪奇物语", Year: 2016}
	if err := d.PutMediaItem(ctx, series); err != nil {
		t.Fatal(err)
	}
	first, err := d.GetWork(ctx, series.ID)
	if err != nil || first.ID == "" {
		t.Fatalf("first work: %+v %v", first, err)
	}
	if rows, err := d.WorkProjections(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("ordinary single index projected: %v %v", rows, err)
	}
	if err := d.PutEpisode(ctx, Episode{ID: "local-1", SeriesID: series.ID, SeasonNum: 1, EpisodeNum: 1, Title: "First"}); err != nil {
		t.Fatal(err)
	}
	alias := CatalogItemID("provider", "a")
	metadata := MediaMetadata{ScrapeLanguage: "zh-CN", ScrapedSeasons: []int{2}, Genres: []string{"drama"}}
	card := MediaItem{Kind: "series", Title: "怪奇物语 第一季", Year: 2016, Overview: "found", ExternalIDsJSON: `{"tmdb":"9"}`, MetadataJSON: EncodeMediaMetadata(metadata)}
	got, err := d.PutWork(ctx, alias, card, []Episode{{SeasonNum: 2, EpisodeNum: 1, Title: "Second"}, {SeasonNum: 2, EpisodeNum: 0, Title: "no number"}})
	if err != nil || got.ID != first.ID || len(got.Episodes) != 2 || got.Episodes[1].Title != "Second" || got.Episodes[0].SeriesID != got.ID {
		t.Fatalf("catalog: %+v %v", got, err)
	}
	seen, err := d.FindWork(ctx, MediaItem{Kind: "series", ExternalIDsJSON: `{"tmdb":"9"}`})
	if err != nil || seen.ID != got.ID {
		t.Fatalf("lookup: %+v %v", seen, err)
	}
	if err := d.PutMediaItem(ctx, series); err != nil {
		t.Fatal(err)
	}
	again, err := d.GetWork(ctx, first.ID)
	if err != nil || again.Item.Overview != "found" || len(again.Episodes) != 2 || !slices.Equal(DecodeMediaMetadata(again.Item.MetadataJSON).ScrapedSeasons, []int{2}) {
		t.Fatalf("rescan: %+v %v", again, err)
	}
	if rows, _ := d.ListMediaItems(ctx); len(rows) != 1 {
		t.Fatalf("extra indexed rows: %+v", rows)
	}
	if rows, _ := d.ListEpisodes(ctx, series.ID); len(rows) != 1 {
		t.Fatalf("extra indexed episodes: %+v", rows)
	}
	if rows, _ := d.WorkProjections(ctx); len(rows) != 1 {
		t.Fatalf("projection: %+v", rows)
	}
	before, _ := d.CatalogSnapshotVersion(ctx)
	aliases, err := d.WorkAliases(ctx)
	after, _ := d.CatalogSnapshotVersion(ctx)
	if err != nil || before != after || aliases[alias] != first.ID || aliases[series.ID] != first.ID {
		t.Fatalf("aliases %+v %v %v %v", aliases, err, before, after)
	}
	for _, other := range []MediaItem{
		{Kind: "series", Title: "怪奇物语", Year: 2017},
		{Kind: "series", Title: "怪奇物语 第二季", Year: 2016, ExternalIDsJSON: card.ExternalIDsJSON},
		{Kind: "series", Title: "怪奇物语国语版", Year: 2016, ExternalIDsJSON: card.ExternalIDsJSON},
		{Kind: "series", Title: "怪奇物语", Year: 2016, ExternalIDsJSON: `{"tmdb":"10"}`},
	} {
		if _, err := d.FindWork(ctx, other); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("matched conflicting work: %+v %v", other, err)
		}
	}
}

func TestWorkCorrectionsPersistAndSync(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	d := openWorkTest(t, path)
	item := MediaItem{ID: "a", Kind: "movie", Title: "Film", Year: 2020, Overview: "original"}
	if err := d.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	original, err := d.GetWork(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	item.Title, item.Overview, item.ScrapeLocked = "Fixed", "correct", true
	item.PosterKey = "https://example.org/signed?token=secret"
	item.SourceURL = "https://example.org/play?token=secret"
	edited, err := d.RematchWork(ctx, item.ID, item, nil)
	if err != nil || edited.ID != original.ID {
		t.Fatalf("manual: %+v %v", edited, err)
	}
	d.Close()
	d = openWorkTest(t, path)
	item.Title, item.ScrapeLocked = "Untrusted", false
	item.UpdatedAt = time.Now().Add(time.Minute)
	if err := d.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	locked, err := d.GetWork(ctx, "a")
	if err != nil || !locked.Item.ScrapeLocked || locked.Item.Title != "Fixed" {
		t.Fatalf("lost lock: %+v %v", locked, err)
	}
	export := func() []OutboxEntry {
		out, err := d.ExportWorkRecords(ctx)
		if err != nil || len(out) != 1 || strings.Contains(string(out[0].Payload), "secret") {
			t.Fatalf("export %+v %v", out, err)
		}
		return out
	}
	stale := export()
	if err := d.SetWorkScrapeLocked(ctx, "a", false); err != nil {
		t.Fatal(err)
	}
	fresh := export()
	other := openWorkTest(t, ":memory:")
	local, err := other.PutWork(ctx, "b", MediaItem{Kind: "movie", Title: "Fixed", Year: 2020}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, rows := range [][]OutboxEntry{stale, fresh, stale} {
		if err := other.ApplyWorkRecords(ctx, rows); err != nil {
			t.Fatal(err)
		}
	}
	got, err := other.GetWork(ctx, original.ID)
	if err != nil || got.ID != min(local.ID, original.ID) || got.Item.ScrapeLocked || got.Item.Title != "Fixed" || DecodeMediaMetadata(got.Item.MetadataJSON).ScrapeEditedAt == 0 {
		t.Fatalf("sync: %+v %v", got, err)
	}
	if all, _ := other.ListWorks(ctx); len(all) != 1 {
		t.Fatalf("duplicates: %+v", all)
	}
}

func TestWorkCatalogSourceRevision(t *testing.T) {
	ctx := t.Context()
	d := openWorkTest(t, ":memory:")
	s := Source{ID: "provider", Kind: "plugin", Name: "one", UpdatedAt: time.Now()}
	if err := d.PutSource(ctx, s); err != nil {
		t.Fatal(err)
	}
	key, err := d.CatalogKey(ctx, s.ID, "provider", "a", "en")
	if err != nil {
		t.Fatal(err)
	}
	item := MediaItem{Kind: "movie", Title: "Fixed", Year: 2020, ScrapeLocked: true}
	if _, err := d.RematchCatalogWork(ctx, key, item, nil); err != nil {
		t.Fatal(err)
	}
	s.Name = "another account"
	if err := d.PutSource(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetWork(ctx, CatalogItemID(s.ID, key.ItemID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale alias: %v", err)
	}
	if _, err := d.PutCatalogWork(ctx, key, item, nil); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("stale write: %v", err)
	}
	record := CatalogRecord{SourceID: "other", Card: vfs.CatalogCard{ID: "title", MediaKind: "movie", PluginMetadata: vfs.PluginMetadata{Title: "Other"}}}
	if _, err := d.ToggleCatalogFavorite(ctx, record); err != nil {
		t.Fatal(err)
	}
	if w, err := d.GetWork(ctx, CatalogItemID(record.SourceID, record.Card.ID)); err != nil || w.Item.Title != "Other" {
		t.Fatalf("favorite: %+v %v", w, err)
	}
	if records, err := d.ExportWorkRecords(ctx); err != nil || len(records) != 0 {
		t.Fatalf("playback header leaked into work sync: %+v %v", records, err)
	}
}

func TestWorkLateScrapeConvergesAndRetainsIDs(t *testing.T) {
	d := openWorkTest(t, filepath.Join(t.TempDir(), "media.db"))
	ctx := t.Context()
	alias := CatalogItemID("source", "foreign")
	remote, err := d.PutWork(ctx, alias, MediaItem{Kind: "series", Title: "怪奇物语", Year: 2016, ExternalIDsJSON: `{"tmdb":"9"}`}, []Episode{{SeasonNum: 2, EpisodeNum: 1, Title: "From catalog"}})
	if err != nil {
		t.Fatal(err)
	}
	local := MediaItem{ID: "from-scan", Kind: "series", Title: "Untitled"}
	if err := d.PutMediaItem(ctx, local); err != nil {
		t.Fatal(err)
	}
	first, err := d.GetWork(ctx, local.ID)
	if err != nil || first.ID == remote.ID {
		t.Fatalf("premature merge: %+v %v", first, err)
	}
	local.Title, local.Year, local.ExternalIDsJSON = "Stranger Things", 2016, remote.Item.ExternalIDsJSON
	if err := d.PutMediaItem(ctx, local); err != nil {
		t.Fatal(err)
	}
	before, _ := d.CatalogSnapshotVersion(ctx)
	if _, err := d.GetWork(ctx, "missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	after, _ := d.CatalogSnapshotVersion(ctx)
	if DirtyTables(before, after) != 0 {
		t.Fatal("materialization forced another catalog scan")
	}
	for _, key := range []string{first.ID, remote.ID, alias, local.ID} {
		if got, err := d.GetWork(ctx, key); err != nil || got.ID != remote.ID || len(got.Episodes) != 1 {
			t.Fatalf("alias %s = %+v, %v", key, got, err)
		}
	}
	if rows, err := d.ListWorks(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("list after rekey: %+v, %v", rows, err)
	}
}

func TestWorkMigratesVersionEightCatalogAndManualChoice(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "version8.db")
	d := openWorkTest(t, path)
	s := Source{ID: "provider", Kind: "plugin", Name: "Legacy", UpdatedAt: time.Now()}
	if err := d.PutSource(ctx, s); err != nil {
		t.Fatal(err)
	}
	key, err := d.CatalogKey(ctx, s.ID, "provider@1", "legacy", "zh")
	if err != nil {
		t.Fatal(err)
	}
	// Start from the previous device-local tables, including a detail that
	// was opened but never favorited or played.
	for _, stmt := range []string{
		"DROP TRIGGER work_source_revision", "DROP TRIGGER work_media_items_INSERT", "DROP TRIGGER work_media_items_UPDATE",
		"DROP TRIGGER work_episodes_INSERT", "DROP TRIGGER work_episodes_UPDATE",
		"DROP TRIGGER work_catalog_links_INSERT", "DROP TRIGGER work_catalog_links_UPDATE",
		"DROP TRIGGER work_catalog_items_INSERT", "DROP TRIGGER work_catalog_items_UPDATE",
		"DROP TABLE work_aliases", "DROP TABLE work_episodes", "DROP TABLE work_keys", "DROP TABLE work_pending", "DROP TABLE works",
		"ALTER TABLE downloads DROP COLUMN route", "ALTER TABLE downloads DROP COLUMN catalog_json",
		"UPDATE schema_versions SET version=8 WHERE version>8",
	} {
		if _, err := d.db.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	detail := vfs.CatalogDetail{Card: vfs.CatalogCard{ID: key.ItemID, MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Legacy", Year: 2016}}, Episodes: []vfs.CatalogEpisode{{Season: 1, Episode: 1, Name: "Pilot", Path: "legacy/1"}}}
	raw, _ := json.Marshal(detail)
	if _, err := d.db.Execute(ctx, `INSERT INTO catalog_details(source_id,source_updated,source_revision,provider,item_id,season,language,saved_at,detail,is_default) VALUES(?,?,?,?,?,?,?,?,?,1)`,
		key.SourceID, timeValue(key.UpdatedAt), key.Revision, key.Provider, key.ItemID, 1, key.Language, time.Now().UnixMicro(), string(raw)); err != nil {
		t.Fatal(err)
	}
	choice := CatalogScrapeChoice{Locked: true, Provider: "tmdb", ID: "8", Language: "zh", Results: []CatalogScrapeResult{{
		Provider: "tmdb", Primary: true, Number: 1, Detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: "Corrected", Year: 2016, ExternalID: "8", Overview: "Opened"}},
		Season: ScrapeSeason{Episodes: []ScrapeEpisode{{Episode: 1, Title: "First episode"}}},
	}}}
	if err := d.SaveCatalogChoice(ctx, key, choice); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openWorkTest(t, path)
	w, err := d.GetWork(ctx, CatalogItemID(s.ID, key.ItemID))
	if err != nil || !w.Item.ScrapeLocked || w.Item.Title != "Corrected" || !DecodeMediaMetadata(w.Item.MetadataJSON).ManualMatch || len(w.Episodes) != 1 || w.Episodes[0].Title != "First episode" {
		t.Fatalf("migrated work %+v %v", w, err)
	}
	if rows, _ := d.ListMediaItems(ctx); len(rows) != 0 {
		t.Fatal("migration created an indexed media item")
	}
	if _, err := d.db.Execute(ctx, "DELETE FROM catalog_details"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.GetWork(ctx, w.ID); err != nil || got.Item.Title != w.Item.Title {
		t.Fatalf("metadata depended on snapshot: %+v %v", got, err)
	}
}

func TestWorkTwoDevicesConvergeWithoutEcho(t *testing.T) {
	ctx := t.Context()
	a, b := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
	ta, tb := CatalogItemID("one", "a"), CatalogItemID("two", "b")
	now := time.Now().UTC().Truncate(time.Microsecond)
	seed := func(db *DB, alias, title string, season int) Work {
		w, err := db.PutWork(ctx, alias, MediaItem{Kind: "series", Title: title, Year: 2016, ExternalIDsJSON: `{"tmdb":"42"}`, UpdatedAt: now}, []Episode{{SeasonNum: season, EpisodeNum: 1, Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	x := seed(a, ta, "怪奇物语", 1)
	y := seed(b, tb, "Stranger Things", 2)
	if x.ID == y.ID {
		t.Fatal("test requires two independently generated IDs")
	}
	want := min(x.ID, y.ID)
	export := func(d *DB) []OutboxEntry {
		rows, err := d.ExportWorkRecords(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("export %+v, %v", rows, err)
		}
		return rows
	}
	left, right := export(a), export(b)
	var previous string
	for i := 0; i < 4; i++ {
		if err := a.ApplyWorkRecords(ctx, right); err != nil {
			t.Fatal(err)
		}
		if err := b.ApplyWorkRecords(ctx, left); err != nil {
			t.Fatal(err)
		}
		left, right = export(a), export(b)
		if left[0].EntityKey != want || right[0].EntityKey != want || left[0].HLC != right[0].HLC || string(left[0].Payload) != string(right[0].Payload) {
			t.Fatalf("round %d: %s / %s", i, left[0].Payload, right[0].Payload)
		}
		if previous != "" && previous != string(left[0].Payload) {
			t.Fatalf("repeated exchange modified payload: %s / %s", previous, left[0].Payload)
		}
		previous = string(left[0].Payload)
		for _, db := range []*DB{a, b} {
			for _, alias := range []string{ta, tb, x.ID, y.ID} {
				w, err := db.GetWork(ctx, alias)
				if err != nil || w.ID != want || len(w.Aliases) != 3 || len(w.Episodes) != 2 || w.Episodes[1].SeriesID != want {
					t.Fatalf("round %d alias %s: %+v, %v", i, alias, w, err)
				}
			}
		}
	}
}

func TestWorkRemoteUnlockAlsoReleasesIndexedScanner(t *testing.T) {
	ctx := t.Context()
	from, to := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
	indexed := MediaItem{ID: "series-id", Kind: "series", Title: "Train", Year: 2016, ExternalIDsJSON: `{"tmdb":"33"}`}
	for _, db := range []*DB{from, to} {
		if err := db.PutMediaItem(ctx, indexed); err != nil {
			t.Fatal(err)
		}
	}
	for _, locked := range []bool{true, false} {
		if err := from.SetWorkScrapeLocked(ctx, indexed.ID, locked); err != nil {
			t.Fatal(err)
		}
		records, err := from.ExportWorkRecords(ctx)
		if err != nil || len(records) != 1 {
			t.Fatal(err, len(records))
		}
		if err := to.ApplyWorkRecords(ctx, records); err != nil {
			t.Fatal(err)
		}
		item, err := to.GetMediaItem(ctx, indexed.ID)
		if err != nil || item.ScrapeLocked != locked {
			t.Fatalf("scanner did not observe lock=%t: %v", locked, err)
		}
		w, err := to.GetWork(ctx, indexed.ID)
		if err != nil || w.Item.ScrapeLocked != locked {
			t.Fatalf("work did not observe lock=%t: %v", locked, err)
		}
	}
}
