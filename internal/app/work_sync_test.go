package app

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestWorkSyncRestoresSeasonsCorrectionsAndUnlock(t *testing.T) {
	ctx := t.Context()
	cloud := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, cloud), newSyncV2App(t, cloud)
	src := library.Source{ID: "series-online", Name: "Series", Kind: "catalog", ConfigJSON: `{"localSetting":"private-token"}`}
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, src))
	keyFor := func(app *Application) library.CatalogDetailKey {
		t.Helper()
		k, err := app.LibraryDB.CatalogKey(ctx, src.ID, "provider/series@1.2.3", "train", "zh")
		checkPluginE2E(t, err)
		k.Season = 2
		return k
	}
	key := keyFor(a)
	alias := library.CatalogItemID(src.ID, key.ItemID)
	d := vfs.CatalogDetail{Card: vfs.CatalogCard{ID: key.ItemID, MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Train", Year: 2016, ArtworkURL: "https://example.test/show?private-token"}},
		DefaultSeason: 2, Seasons: []vfs.CatalogSeason{{Number: 2}}, Episodes: []vfs.CatalogEpisode{{Name: "E1", Season: 2, Episode: 1, Path: "train/s2/1", Sources: []string{"private-token"}}}}
	checkPluginE2E(t, a.LibraryDB.SaveCatalogDetail(ctx, key, d))
	m := library.MediaMetadata{ScrapeLanguage: "zh", ScrapedSeasons: []int{2}, ManualProvider: "tmdb", ManualExternalID: "33", CastMembers: []library.CastMember{{Name: "Actor", ProfileURL: "https://example.test/p?private-token"}}}
	item := library.MediaItem{Title: "Night Train", Year: 2016, Kind: "series", ExternalIDsJSON: `{"tmdb":"33","token":"private-token"}`, MetadataJSON: library.EncodeMediaMetadata(m), PosterKey: "/private-token", SourceURL: "private-token"}
	w, err := a.LibraryDB.RematchCatalogWork(ctx, key, item, []library.Episode{{SeasonNum: 2, EpisodeNum: 1, Title: "Meeting", StillKey: "https://example.test/still.jpg"}})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.LibraryDB.SetWorkScrapeLocked(ctx, alias, true))
	cp, err := a.SyncV2.ExportDomainCheckpoint(ctx, syncv2.DomainLibrary, "")
	checkPluginE2E(t, err)
	raw, err := json.Marshal(cp)
	checkPluginE2E(t, err)
	if bytes.Contains(raw, []byte("private-token")) {
		t.Fatal("private data exported")
	}
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	verify := func(a *Application, locked bool) {
		t.Helper()
		got, err := a.LibraryDB.GetWork(ctx, alias)
		checkPluginE2E(t, err)
		meta := library.DecodeMediaMetadata(got.Item.MetadataJSON)
		if got.ID != w.ID || got.Item.Title != "Night Train" || got.Item.ScrapeLocked != locked || !meta.ManualMatch || meta.ManualExternalID != "33" || len(got.Episodes) != 1 || got.Episodes[0].Title != "Meeting" {
			t.Fatalf("restored work %+v", got)
		}
		restored, stale, ok := a.LibraryDB.StoredCatalogDetail(ctx, keyFor(a))
		if !ok || stale || len(restored.Episodes) != 1 || restored.Episodes[0].Path != "train/s2/1" || len(restored.Episodes[0].Sources) != 0 {
			t.Fatalf("restored route %+v", restored)
		}
		idx, ok := loadWelcomeIndex(ctx, a.LibraryDB)
		if !ok || idx.opened[alias].Card.ID != "train" || idx.works[alias] == nil {
			t.Fatal("missing cold detail handle")
		}
	}
	verify(b, true)
	records, err := cloud.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	again, err := cloud.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	if len(again) != len(records) {
		t.Fatalf("work import echoed %d batches", len(again)-len(records))
	}
	checkPluginE2E(t, b.LibraryDB.SetWorkScrapeLocked(ctx, alias, false))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	verify(a, false)
	c := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	checkPluginE2E(t, c.SyncV2.ImportDomainCheckpoint(ctx, cp))
	verify(c, true)
}
