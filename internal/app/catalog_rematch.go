package app

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
)

func (b welcomeLibrary) catalogWorkKey(ctx context.Context, view catalogView) (library.CatalogDetailKey, error) {
	var key library.CatalogDetailKey
	card := view.record.Card
	if card.Live || card.MediaKind != "movie" && card.MediaKind != "series" {
		return key, fs.ErrInvalid
	}
	if _, src, ok := b.app.activeCatalog(view.source.ID); !ok || sourceVersion(src) != view.source {
		return key, fs.ErrClosed
	}
	return b.app.LibraryDB.CatalogKey(ctx, view.source.ID, view.source.Provider, card.ID, b.app.scrapeLanguage())
}

// Passive reads use the immutable projection. Only opening a detail reads
// durable metadata or looks up a work from another source.
func (b welcomeLibrary) restoreCatalogWork(ctx context.Context, id string, view catalogView) bool {
	if b.app.LibraryDB == nil || view.record.Card.Live {
		return false
	}
	db := b.app.LibraryDB
	w, err := db.GetWork(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		input := catalogScrapeInput(view, view.defaultSeason, detailLibraryMetadata{}, b.app.scrapeLanguage())
		w, err = db.FindWork(ctx, input.Item)
		if err == nil {
			if key, e := b.catalogWorkKey(ctx, view); e == nil {
				w, err = db.PutCatalogWork(ctx, key, input.Item, nil)
			}
		}
	}
	if err != nil {
		return false
	}
	b.publishCatalogWork(id, view, w, false)
	return true
}

func (b welcomeLibrary) publishCatalogWork(id string, view catalogView, w library.Work, userEdit bool) {
	entry := projectCatalogWork(view, w.Localized(b.app.scrapeLanguage()))
	cache := &b.app.media.catalog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, src, ok := b.app.activeCatalog(view.source.ID); !ok || sourceVersion(src) != view.source {
		return
	}
	if userEdit || w.Item.ScrapeLocked {
		cache.cancelCatalogJobsLocked(id)
	}
	cache.rememberWorkLocked(id, entry)
}

func (b welcomeLibrary) catalogScrapeLocked(id string) bool {
	cache := &b.app.media.catalog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.works[id] != nil && cache.works[id].work.Item.ScrapeLocked
}

func (b welcomeLibrary) scrapeCatalogWork(ctx context.Context, view catalogView, input library.CatalogScrape) (library.Work, error) {
	key, err := b.catalogWorkKey(ctx, view)
	if err != nil {
		return library.Work{}, err
	}
	item, episodes, err := b.app.Library.ScrapeQueue.ScrapeCatalog(ctx, input)
	if item.Kind == "" || err != nil && input.Provider != "" {
		return library.Work{}, err
	}
	if ctx.Err() != nil {
		return library.Work{}, ctx.Err()
	}
	if input.Provider == "" && b.app.scrapeLanguage() != input.Language {
		return library.Work{}, context.Canceled
	}
	if input.Provider != "" {
		return b.app.LibraryDB.RematchCatalogWork(ctx, key, item, episodes)
	}
	// Preserve a verified header even when its season lookup failed.
	work, saveErr := b.app.LibraryDB.PutCatalogWork(ctx, key, item, episodes)
	if saveErr != nil {
		return library.Work{}, saveErr
	}
	return work, err
}

func (b welcomeLibrary) searchCatalogRematch(ctx context.Context, id, query string) ([]library.RematchCandidate, error) {
	view, ok := b.catalogView(id)
	if !ok {
		return nil, fs.ErrNotExist
	}
	if _, err := b.catalogWorkKey(ctx, view); err != nil {
		return nil, err
	}
	card := view.record.Card
	query = cmp.Or(strings.TrimSpace(query), card.Title)
	year := 0
	if strings.EqualFold(query, card.Title) {
		year = card.Year
	}
	return b.app.Library.ScrapeQueue.SearchCandidates(ctx, card.MediaKind, query, year)
}

func (b welcomeLibrary) applyCatalogRematch(ctx context.Context, id, provider, externalID string, lock bool) error {
	view, ok := b.catalogView(id)
	if !ok {
		return fs.ErrNotExist
	}
	if provider == "" || externalID == "" {
		return fs.ErrInvalid
	}
	if b.app.Plugins != nil {
		_ = b.app.Plugins.TriggerActivation("onScraperNeeded")
	}
	number := view.defaultSeason
	if number == 0 && len(view.episodes) > 0 {
		number = view.episodes[0].Season
	}
	input := catalogScrapeInput(view, number, detailLibraryMetadata{}, b.app.scrapeLanguage())
	input.Provider, input.ExternalID, input.Lock = provider, externalID, lock
	work, err := b.scrapeCatalogWork(ctx, view, input)
	if err != nil {
		return err
	}
	b.publishCatalogWork(id, view, work, true)
	b.app.workChanged()
	return nil
}

func (b welcomeLibrary) setCatalogScrapeLocked(ctx context.Context, id string, locked bool) error {
	view, ok := b.catalogView(id)
	if !ok {
		return fs.ErrNotExist
	}
	key, err := b.catalogWorkKey(ctx, view)
	if err != nil {
		return err
	}
	db := b.app.LibraryDB
	if _, err = db.GetWork(ctx, id); errors.Is(err, fs.ErrNotExist) {
		input := catalogScrapeInput(view, view.defaultSeason, detailLibraryMetadata{}, key.Language)
		_, err = db.PutCatalogWork(ctx, key, input.Item, input.Episodes)
	}
	if err != nil {
		return err
	}
	if err := db.SetWorkScrapeLocked(ctx, id, locked); err != nil {
		return err
	}
	w, err := db.GetWork(ctx, id)
	if err != nil {
		return err
	}
	b.publishCatalogWork(id, view, w, true)
	return nil
}
