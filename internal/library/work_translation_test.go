package library

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func translationFixture(language, title string, season int, at time.Time) (MediaItem, []Episode) {
	const private = "https://example.org/images?token=private-secret"
	meta := MediaMetadata{
		ScrapeLanguage: language, LocalizedMerge: true, ScrapedSeasons: []int{season},
		LogoURL: private, LocalLogoKey: artworkReference("nas", "Series Name/clearlogo.png", "123-456"),
		Genres: []string{title + " genre"}, CastMembers: []CastMember{{Name: title, ProfileURL: private}},
		Seasons: map[int]SeasonMetadata{season: {Number: season, Title: title + " season", Overview: title + " summary", PosterURL: private, ExternalIDs: map[string]string{"token": "private-secret"}}},
	}
	return MediaItem{ID: "index", Kind: "series", Title: title, Overview: title + " plot", Year: 2016, ExternalIDsJSON: `{"tmdb":"42"}`, MetadataJSON: EncodeMediaMetadata(meta), UpdatedAt: at, PosterKey: private}, []Episode{{ID: "ep", SeriesID: "index", SeasonNum: season, EpisodeNum: 1, Title: title + " pilot", Overview: title + " episode", StillKey: private}}
}

func workRecord(t *testing.T, d *DB) OutboxEntry {
	t.Helper()
	records, err := d.ExportWorkRecords(t.Context())
	if err != nil || len(records) != 1 || strings.Contains(string(records[0].Payload), "private-secret") || bytes.Contains(records[0].Payload, []byte("clearlogo.png")) {
		t.Fatalf("unsafe or missing work records: %d, %v", len(records), err)
	}
	return records[0]
}

func assertTranslation(t *testing.T, w Work, language, title string, season int) {
	t.Helper()
	view := w.Localized(language)
	m := DecodeMediaMetadata(view.Item.MetadataJSON)
	if view.ID != w.ID || view.Item.ID != w.ID || m.ScrapeLanguage != language || view.Item.Title != title || view.Item.Overview != title+" plot" || !slices.Equal(m.Genres, []string{title + " genre"}) || m.Seasons[season].Title != title+" season" || m.Seasons[season].Overview != title+" summary" {
		t.Fatalf("bad %s work or season: %+v", language, view.Item)
	}
	i := slices.IndexFunc(view.Episodes, func(ep Episode) bool { return ep.SeasonNum == season && ep.EpisodeNum == 1 })
	if i < 0 || view.Episodes[i].SeriesID != w.ID || view.Episodes[i].ID == "" || view.Episodes[i].Title != title+" pilot" || view.Episodes[i].Overview != title+" episode" {
		t.Fatalf("bad %s episode: %+v", language, view.Episodes)
	}
}

func TestWorkTranslations(t *testing.T) {
	t.Run("user changes language and restarts without losing indexed translations", func(t *testing.T) {
		// Given one indexed series and the same episode described in two languages.
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "library.db")
		db := openWorkTest(t, path)
		at := time.Now().UTC().Add(-2 * time.Minute)
		zh, eps := translationFixture("zh-CN", "列车", 1, at)
		en, english := translationFixture("en-US", "Train", 1, at.Add(time.Minute))
		save := func(item MediaItem, list []Episode) {
			if err := db.PutMediaItem(ctx, item); err != nil {
				t.Fatal(err)
			}
			if err := db.PutEpisode(ctx, list[0]); err != nil {
				t.Fatal(err)
			}
		}
		save(zh, eps)
		first, err := db.GetWork(ctx, zh.ID)
		if err != nil {
			t.Fatal(err)
		}
		// When the user requests English and later reopens the database in Chinese.
		save(en, english)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db = openWorkTest(t, path)
		// Then the same work covers both languages, with its own season and episode in each.
		rows, err := db.WorkProjections(ctx)
		if err != nil || len(rows) != 1 || rows[0].ID != first.ID || !rows[0].ScrapeCovers("zh-CN", eps) || !rows[0].ScrapeCovers("en-US", english) || rows[0].ScrapeCovers("ko-KR", english) {
			t.Fatalf("indexed translations not preserved: %+v %v", rows, err)
		}
		assertTranslation(t, rows[0], "zh-CN", "列车", 1)
		assertTranslation(t, rows[0], "en-US", "Train", 1)
		if got, err := db.FindWork(ctx, MediaItem{Kind: "series", Title: "列车", Year: 2016}); err != nil || got.ID != first.ID {
			t.Fatalf("lost translated identity: %s %v", got.ID, err)
		}
		workRecord(t, db)
	})
	t.Run("user syncs independently translated seasons between two devices", func(t *testing.T) {
		// Given two devices with different languages for the same title.
		ctx := t.Context()
		a, b := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
		at := time.Now().UTC().Add(-2 * time.Minute)
		alias := CatalogItemID("series", "train")
		zh, eps := translationFixture("zh-CN", "列车", 1, at)
		en, english := translationFixture("en-US", "Train", 2, at)
		if _, err := a.PutWork(ctx, alias, zh, eps); err != nil {
			t.Fatal(err)
		}
		if _, err := b.PutWork(ctx, alias, en, english); err != nil {
			t.Fatal(err)
		}
		left, right := workRecord(t, a), workRecord(t, b)
		if !WorkAddsTranslations(left.Payload, right.Payload) || !WorkAddsTranslations(right.Payload, left.Payload) {
			t.Fatal("independent translations discarded by clock ordering")
		}
		// When both devices exchange their records repeatedly, even in reverse order.
		for range 3 {
			if err := a.ApplyWorkRecords(ctx, []OutboxEntry{right}); err != nil {
				t.Fatal(err)
			}
			if err := b.ApplyWorkRecords(ctx, []OutboxEntry{left}); err != nil {
				t.Fatal(err)
			}
			left, right = workRecord(t, a), workRecord(t, b)
			// Then both translations survive without claiming untranslated seasons.
			for _, db := range []*DB{a, b} {
				w, err := db.GetWork(ctx, alias)
				if err != nil || !w.ScrapeCovers("zh-CN", eps) || !w.ScrapeCovers("en-US", english) || w.ScrapeCovers("zh-CN", english) || w.ScrapeCovers("en-US", eps) {
					t.Fatalf("wrong coverage: %+v %v", w, err)
				}
				assertTranslation(t, w, "zh-CN", "列车", 1)
				assertTranslation(t, w, "en-US", "Train", 2)
				for _, lang := range []string{"zh-CN", "en-US"} {
					view := w.Localized(lang)
					missing := 0
					if lang == "zh-CN" {
						missing = 1
					}
					if len(view.Episodes) != 2 || view.Episodes[missing].ID != w.Episodes[missing].ID || view.Episodes[missing].Title != "" || view.Episodes[missing].Overview != "" {
						t.Fatalf("untranslated episode missing or mixed: %+v", view.Episodes)
					}
				}
				if !slices.Equal(w.Aliases, []string{alias}) {
					t.Fatalf("wrong aliases: %v", w.Aliases)
				}
			}
			if WorkAddsTranslations(left.Payload, right.Payload) || WorkAddsTranslations(right.Payload, left.Payload) {
				t.Fatal("merged translation would sync again")
			}
			if !bytes.Equal(left.Payload, right.Payload) {
				t.Fatalf("devices disagree: %s vs %s", left.Payload, right.Payload)
			}
		}
	})

	t.Run("user locks the shared match and replaces the incorrectly identified series", func(t *testing.T) {
		// Given two languages and a lock applied after they were saved.
		ctx := t.Context()
		db := openWorkTest(t, ":memory:")
		at := time.Now().Add(-time.Hour)
		zh, eps := translationFixture("zh-CN", "列车", 1, at)
		en, english := translationFixture("en-US", "Train", 1, at)
		if _, err := db.PutWork(ctx, zh.ID, zh, eps); err != nil {
			t.Fatal(err)
		}
		if _, err := db.PutWork(ctx, en.ID, en, english); err != nil {
			t.Fatal(err)
		}
		before := workRecord(t, db)
		if err := db.SetWorkScrapeLocked(ctx, zh.ID, true); err != nil {
			t.Fatal(err)
		}
		locked := workRecord(t, db)
		if WorkAddsTranslations(before.Payload, locked.Payload) {
			t.Fatal("lock counted as a translation")
		}
		// When an automatic refresh races with the lock and a different match is later selected.
		other, updated := translationFixture("en-US", "Wrong", 1, time.Now())
		w, err := db.PutWork(ctx, zh.ID, other, updated)
		if err != nil || !w.Localized("en-US").Item.ScrapeLocked {
			t.Fatalf("lost lock: %v", err)
		}
		assertTranslation(t, w, "en-US", "Train", 1)
		other.ExternalIDsJSON = `{"tmdb":"77"}`
		replacement, err := db.RematchWork(ctx, zh.ID, other, updated)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.ApplyWorkRecords(ctx, []OutboxEntry{locked}); err != nil {
			t.Fatal(err)
		}
		// Then the old translation and stale lock cannot be applied to the new match.
		got, err := db.GetWork(ctx, w.ID)
		if err != nil || got.ID != replacement.ID || got.Item.ScrapeLocked || got.ScrapeCovers("zh-CN", eps) || got.Localized("zh-CN").Item.Title == "列车" {
			t.Fatalf("old translation resurrected: %+v %v", got, err)
		}
		assertTranslation(t, got, "en-US", "Wrong", 1)
	})
	t.Run("user keeps legacy translations through database upgrade and language change", func(t *testing.T) {
		// Given a version nine database with just one active language and no projection.
		path := filepath.Join(t.TempDir(), "v9.db")
		db := openWorkTest(t, path)
		ctx := t.Context()
		at := time.Now().Add(-time.Hour)
		zh, eps := translationFixture("zh-CN", "列车", 1, at)
		original, err := db.PutWork(ctx, zh.ID, zh, eps)
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{"DROP INDEX works_translated", "ALTER TABLE works DROP COLUMN translations", "UPDATE works SET projected=0", "ALTER TABLE downloads DROP COLUMN route", "ALTER TABLE downloads DROP COLUMN catalog_json", "UPDATE schema_versions SET version=9 WHERE version>9"} {
			if _, err := db.db.Execute(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		// When opening this library after upgrade and requesting another language.
		db = openWorkTest(t, path)
		workRecord(t, db)
		en, english := translationFixture("en-US", "Train", 1, time.Now())
		if _, err := db.PutWork(ctx, zh.ID, en, english); err != nil {
			t.Fatal(err)
		}
		// Then both languages can still be selected on the same work.
		works, err := db.WorkProjections(ctx)
		if err != nil || len(works) != 1 || works[0].ID != original.ID {
			t.Fatalf("lost old work: %v %v", works, err)
		}
		assertTranslation(t, works[0], "zh-CN", "列车", 1)
		assertTranslation(t, works[0], "en-US", "Train", 1)
	})
}

func TestWorkCheckpointTranslation(t *testing.T) {
	t.Run("user imports an index before opening a newly translated series", func(t *testing.T) {
		// Given an unopened local translation and a NAS index with the same episode in English.
		ctx := t.Context()
		from, to := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
		zh, eps := translationFixture("zh-CN", "列车", 1, time.Now().Add(-time.Hour))
		en, english := translationFixture("en-US", "Train", 1, time.Now())
		en.BackdropKey = artworkReference("nas", "Series Name/background.jpg", "123-456")
		requireSyncV2OK(t, to.PutMediaItem(ctx, zh))
		requireSyncV2OK(t, to.PutEpisode(ctx, eps[0]))
		requireSyncV2OK(t, from.PutSource(ctx, Source{ID: "nas", Kind: "smb"}))
		requireSyncV2OK(t, from.PutMediaItem(ctx, en))
		requireSyncV2OK(t, from.PutEpisode(ctx, english[0]))
		requireSyncV2OK(t, from.PutMediaFile(ctx, MediaFile{ID: "file", EpisodeID: english[0].ID, SourceID: "nas", Path: "series/episode.mkv"}))
		// When the user restores that index on this device.
		checkpoint, err := from.ExportLibraryIndexCheckpoint(ctx, "nas")
		requireSyncV2OK(t, err)
		requireSyncV2OK(t, to.ImportLibraryIndexCheckpoint(ctx, checkpoint))
		// Then no private artwork credentials travel with it and both translations remain.
		raw, err := json.Marshal(checkpoint)
		requireSyncV2OK(t, err)
		if bytes.Contains(raw, []byte("private-secret")) {
			t.Error("private artwork in index checkpoint")
		}
		if len(checkpoint.Items) != 1 || checkpoint.Items[0].BackdropKey != en.BackdropKey {
			t.Fatalf("missing NAS artwork reference: %+v", checkpoint.Items)
		}
		if got := DecodeMediaMetadata(checkpoint.Items[0].MetadataJSON).LocalLogoKey; got != DecodeMediaMetadata(en.MetadataJSON).LocalLogoKey {
			t.Fatalf("missing NAS title artwork reference: %q", got)
		}
		w, err := to.GetWork(ctx, zh.ID)
		requireSyncV2OK(t, err)
		assertTranslation(t, w, "zh-CN", "列车", 1)
		assertTranslation(t, w, "en-US", "Train", 1)
	})
}

func TestWorkTranslationSeasonRevisions(t *testing.T) {
	t.Run("user combines a newer season from an older device without undoing another season", func(t *testing.T) {
		// Given two devices with newer changes to different seasons in the same language.
		a, b := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
		ctx := t.Context()
		at := time.Now().Add(-time.Hour)
		save := func(db *DB, n int, label string, age time.Duration) {
			item, eps := translationFixture("en-US", label, n, at.Add(age))
			_, err := db.PutWork(ctx, item.ID, item, eps)
			requireSyncV2OK(t, err)
		}
		save(a, 1, "First old", 0)
		save(a, 2, "Second new", 3*time.Minute)
		save(b, 2, "Second old", time.Minute)
		save(b, 1, "First new", 2*time.Minute)
		left, right := workRecord(t, a), workRecord(t, b)
		// When they sync both ways, without newer series metadata masking the older device.
		if !WorkAddsTranslations(left.Payload, right.Payload) || !WorkAddsTranslations(right.Payload, left.Payload) {
			t.Fatal("a newer season was ignored")
		}
		requireSyncV2OK(t, a.ApplyWorkRecords(ctx, []OutboxEntry{right}))
		requireSyncV2OK(t, b.ApplyWorkRecords(ctx, []OutboxEntry{left}))
		// Then both devices have the latest title and episode in each season.
		for _, db := range []*DB{a, b} {
			w, err := db.GetWork(ctx, "index")
			requireSyncV2OK(t, err)
			view := w.Localized("en-US")
			m := DecodeMediaMetadata(view.Item.MetadataJSON)
			if len(view.Episodes) != 2 || view.Episodes[0].Title != "First new pilot" || view.Episodes[1].Title != "Second new pilot" || m.Seasons[1].Title != "First new season" || m.Seasons[2].Title != "Second new season" {
				t.Fatalf("wrong versions: %+v %v", view.Episodes, m.Seasons)
			}
		}
	})
}

func TestIndexedWorkLockTranslation(t *testing.T) {
	t.Run("user locks an old indexed record without refreshing translations", func(t *testing.T) {
		// Given a legacy episode without any scrape timestamp.
		ctx := t.Context()
		db := openWorkTest(t, ":memory:")
		item, eps := translationFixture("zh-CN", "列车", 1, time.Time{})
		requireSyncV2OK(t, db.PutMediaItem(ctx, item))
		requireSyncV2OK(t, db.PutEpisode(ctx, eps[0]))
		before := workRecord(t, db)
		// When the user locks this work, then unlocks it without scraping.
		for _, lock := range []bool{true, false} {
			requireSyncV2OK(t, db.SetWorkScrapeLocked(ctx, item.ID, lock))
			after := workRecord(t, db)
			// Then both devices can keep the previous translation and freshness.
			if WorkAddsTranslations(before.Payload, after.Payload) || WorkAddsTranslations(after.Payload, before.Payload) {
				t.Fatalf("lock=%v changed translation revision", lock)
			}
		}
	})
}

func TestWorkTranslationEpisodeGap(t *testing.T) {
	t.Run("user syncs a missing episode from an older copy of the same season", func(t *testing.T) {
		// Given two copies of one season, each with a different numbered episode.
		ctx := t.Context()
		a, b := openWorkTest(t, ":memory:"), openWorkTest(t, ":memory:")
		item, eps := translationFixture("en-US", "Train", 1, time.Now().Add(-time.Hour))
		_, err := a.PutWork(ctx, item.ID, item, eps)
		requireSyncV2OK(t, err)
		item.UpdatedAt = item.UpdatedAt.Add(time.Minute)
		eps[0].EpisodeNum, eps[0].Title = 2, "Departure"
		_, err = b.PutWork(ctx, item.ID, item, eps)
		requireSyncV2OK(t, err)
		// When the newer device receives the older translation.
		older, newer := workRecord(t, a), workRecord(t, b)
		if !WorkAddsTranslations(newer.Payload, older.Payload) {
			t.Fatal("older episode would be dropped")
		}
		requireSyncV2OK(t, b.ApplyWorkRecords(ctx, []OutboxEntry{older}))
		// Then both episodes are available, and replaying the older record adds nothing.
		w, err := b.GetWork(ctx, item.ID)
		requireSyncV2OK(t, err)
		view := w.Localized("en-US")
		if len(view.Episodes) != 2 || view.Episodes[0].Title != "Train pilot" || view.Episodes[1].Title != "Departure" || WorkAddsTranslations(workRecord(t, b).Payload, older.Payload) {
			t.Fatalf("incorrect episode merge: %+v", view.Episodes)
		}
	})
}
