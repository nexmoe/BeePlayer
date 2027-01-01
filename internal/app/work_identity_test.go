package app

import (
	"slices"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestWorkIdentityCatalogCheckpoints(t *testing.T) {
	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.ensureMediaPlatform())
	b := welcomeLibrary{welcomeBridge{app: a}}
	db := a.LibraryDB
	now := time.Now().UTC().Truncate(time.Second)
	save := func(source, title string, year, season, episode int, offset float64) (string, string) {
		t.Helper()
		path := "site/" + source
		record := library.CatalogRecord{SourceID: source, Card: vfs.CatalogCard{
			ID: "item", MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: title, Year: year},
		}}
		key := library.MediaFileID(source, path)
		play := library.CatalogPlayback{Record: record, Episode: vfs.CatalogEpisode{Path: path, Season: season, Episode: episode}}
		ts := now.Add(time.Duration(offset) * time.Second)
		checkPluginE2E(t, db.PutCatalogProgress(ctx, play, library.WatchProgress{
			MediaKey: key, PositionSec: offset, DurationSec: 1800, LastPlayedAt: ts, UpdatedAt: ts,
		}))
		return library.CatalogItemID(source, record.Card.ID), key
	}
	old, oldKey := save("a", "怪奇物语", 2016, 2, 1, 21)
	latest, latestKey := save("b", "怪奇物语 第一季", 2016, 2, 1, 37)
	checkPluginE2E(t, db.SetFavorite(ctx, old, true))
	checkPluginE2E(t, db.SetFavorite(ctx, latest, true))
	_, differentSeason := save("c", "怪奇物语第二季", 2016, 2, 1, 39)
	_, differentEdition := save("d", "怪奇物语国语版", 2016, 2, 1, 40)
	_, remake := save("e", "怪奇物语", 2017, 2, 1, 43)
	cont := b.ContinueWatching()
	if len(cont) != 4 || cont[3].MediaID != latest || cont[3].Position != 37*time.Second || cont[3].EpisodeCode != "S02E01" {
		t.Fatalf("expected one latest entry per work, got %+v", cont)
	}
	if cards := b.ListMedia(welcome.MediaSeries, true); len(cards) != 1 || cards[0].Position != 37*time.Second {
		t.Fatalf("favorites did not use latest checkpoint: %+v", cards)
	}
	idx := b.indexPtr()
	oldCard := idx.onlineCard(welcome.CatalogSource{}, idx.personal.Items[old], "")
	ep, p := idx.mergedCatalogCheckpoint(&oldCard)
	if ep.Path != "" || ep.Season != 2 || ep.Episode != 1 || p.MediaKey != latestKey {
		t.Fatalf("a checkpoint must not transfer another site's path: %+v, %+v", ep, p)
	}
	keys := idx.personalProgressKeys(personalCatalogMedia(idx.personal.Plays[latestKey]), latestKey)
	slices.Sort(keys)
	want := []string{oldKey, latestKey}
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Fatalf("progress keys %v, want %v", keys, want)
	}
	local := library.MediaItem{ID: "local", Kind: "series", Title: "怪奇物语 第1季", Year: 2016}
	checkPluginE2E(t, db.PutMediaItem(ctx, local))
	checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: "s2e1", SeriesID: local.ID, SeasonNum: 2, EpisodeNum: 1}))
	checkPluginE2E(t, db.PutEpisode(ctx, library.Episode{ID: "s1e1", SeriesID: local.ID, SeasonNum: 1, EpisodeNum: 1}))
	idx = b.indexPtr()
	card := idx.card(local, "")
	if !card.Favorite || card.CurrentSeason != 2 || card.CurrentEpisode != 1 || card.Position != 37*time.Second {
		t.Fatalf("indexed card missing saved catalog state: %+v", card)
	}
	if ep := idx.card(local, "s1e1"); ep.Position != 0 {
		t.Fatalf("an identically numbered episode in another season inherited progress: %+v", ep)
	}
	idx.prebuildCards(nil)
	save("b", "怪奇物语 第一季", 2016, 2, 1, 63)
	fresh, ok := loadWelcomeIndexFrom(ctx, db, idx, library.CatalogProgress)
	if !ok {
		t.Fatal("refresh failed")
	}
	fresh.prebuildCardsFrom(nil, idx, library.CatalogProgress)
	cards, _ := fresh.cachedCards(nil)
	if len(cards) != 1 || cards[0].Position != 63*time.Second {
		t.Fatalf("incremental update retained stale progress: %+v", cards)
	}
	checkPluginE2E(t, b.RemoveContinue(latestKey))
	for _, key := range []string{differentSeason, differentEdition, remake} {
		if _, err := db.GetWatchProgress(ctx, key); err != nil {
			t.Fatalf("another work's progress was removed: %s: %v", key, err)
		}
	}
	for _, key := range want {
		if _, err := db.GetWatchProgress(ctx, key); err == nil {
			t.Fatalf("checkpoint remains after removal: %s", key)
		}
	}
}

func TestWorkIdentityAmbiguousPersonalState(t *testing.T) {
	idx := welcomeLibraryIndex{favorites: map[string]bool{}, progress: map[string]library.WatchProgress{}}
	idx.personal.Items = map[string]library.CatalogRecord{}
	idx.personal.Plays = map[string]library.CatalogPlayback{}
	for _, source := range []string{"a", "b"} {
		r := library.CatalogRecord{SourceID: source, Card: vfs.CatalogCard{
			ID: "movie", MediaKind: "movie", PluginMetadata: vfs.PluginMetadata{Title: "Film", Year: 2024},
			ExternalIDs: map[string]string{"tmdb": source},
		}}
		id := library.CatalogItemID(source, r.Card.ID)
		idx.favorites[id] = true
		idx.personal.Items[id] = r
		idx.personal.Plays[source] = library.CatalogPlayback{Record: r}
		idx.progress[source] = library.WatchProgress{MediaKey: source, PositionSec: 42}
	}
	idx.indexWorkProgress()
	card := welcome.MediaCard{ID: "other", Kind: welcome.MediaMovie, Title: "Film", Year: 2024}
	target := cardDetailIdentity(card)
	if _, p := idx.mergedCatalogCheckpoint(&card); p.MediaKey != "" || idx.workFavorite(target, card.ID) {
		t.Fatal("an ambiguous title inherited personal state")
	}
	if keys := idx.personalProgressKeys(personalMedia{itemID: card.ID, work: target}, "other"); !slices.Equal(keys, []string{"other"}) {
		t.Fatalf("ambiguous progress edit would affect %v", keys)
	}
	if _, keys := idx.catalogWorkFavorites(target, card.ID); !slices.Equal(keys, []string{"other"}) {
		t.Fatalf("ambiguous favorite edit would affect %v", keys)
	}
}
