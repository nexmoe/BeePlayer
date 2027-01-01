package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/catalog"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// The source governs cancellation and persistence, not task identity. Both
// entry paths use the canonical work ID as soon as its alias is known.
type detailScrapeKey struct {
	id       string
	season   int
	language string
}

type detailScrapeJob struct {
	aliases  []string
	source   catalog.Source
	cancel   context.CancelFunc
	state    welcome.DetailScrapeState
	when     time.Time
	revision uint64
	preview  *catalogEnrichment
}

type detailScrapeRequest struct {
	id, language  string
	source        catalog.Source
	season, count int
	episodes      []library.Episode
	hasLocalLogo  bool
	metadata      detailLibraryMetadata
	saved         library.Work
	view          *catalogView
	run           func(context.Context) (library.Work, error)
}

func (c *catalogEnricher) cancelCatalogJobsLocked(id string) {
	workID := ""
	if e := c.works[id]; e != nil {
		workID = e.work.ID
	}
	for k, job := range c.jobs {
		if k.id == id || k.id == workID || slices.Contains(job.aliases, id) {
			if job.cancel != nil {
				job.cancel()
			}
			delete(c.jobs, k)
		}
	}
}

func (a *Application) cancelDetailScrapes(id string) {
	cache := &a.media.catalog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.cancelCatalogJobsLocked(id)
}

func detailScrapeSeason(d *welcome.MediaDetail, season int) int {
	if d.Kind != welcome.MediaSeries || len(d.Seasons) == 0 {
		return 0
	}
	if season >= 0 {
		return season
	}
	for _, number := range []int{d.CurrentSeason, d.CatalogDefaultSeason} {
		if number > 0 && slices.ContainsFunc(d.Seasons, func(s welcome.Season) bool { return s.Number == number }) {
			return number
		}
	}
	for _, s := range d.Seasons {
		if !s.CatalogUnloaded && len(s.Episodes) > 0 {
			return s.Number
		}
	}
	return 0
}

// Only navigation and an explicit retry start work. Projecting a detail or
// receiving a metadata notification never initiates a lookup.
func (b welcomeLibrary) EnrichOnOpen(d *welcome.MediaDetail) { b.EnrichDetailOnOpen(d, -1) }

// The visible season takes priority. Indexed shows already know their other
// seasons, so process them serially without waiting for another selection.
// Catalog routes have their own cancellable session once the first page loads.
func (b welcomeLibrary) EnrichDetailOnOpen(d *welcome.MediaDetail, season int) {
	if d == nil || d.Live || d.ScrapeLocked {
		return
	}
	season = detailScrapeSeason(d, season)
	b.EnrichDetailSeason(d, season)
	if d.Kind != welcome.MediaSeries || len(d.Seasons) < 2 || strings.HasPrefix(d.ID, "catalog:") {
		return
	}
	language := b.app.scrapeLanguage()
	var pending []int
	for _, s := range d.Seasons {
		if s.Number != season && len(s.Episodes) > 0 {
			pending = append(pending, s.Number)
		}
	}
	id := d.ID
	b.app.mediaBackground(func(ctx context.Context) {
		for _, n := range pending {
			if ctx.Err() != nil || b.app.scrapeLanguage() != language {
				return
			}
			current, ok := b.GetDetail(id)
			if !ok || current.ScrapeLocked {
				return
			}
			if work := b.prepareIndexedDetail(current, n, false); work != nil {
				b.app.media.changes.notifyUI()
				work(ctx)
			}
		}
	})
}

func (b welcomeLibrary) EnrichDetailSeason(d *welcome.MediaDetail, season int) {
	if d == nil || d.Live || d.ScrapeLocked {
		return
	}
	if strings.HasPrefix(d.ID, "catalog:") {
		if d.CatalogCached {
			id, anchor := d.ID, d.RemotePath
			if season >= 0 {
				anchor = ""
			}
			b.app.mediaBackground(func(ctx context.Context) {
				_, _ = b.CachedCatalogDetail(ctx, id, max(season, 0), anchor)
			})
		}
		return
	}
	b.enrichIndexedDetail(d, season, false)
}

func (b welcomeLibrary) RetryDetailScrape(id string) { b.RetryDetailSeason(id, -1) }

func (b welcomeLibrary) RetryDetailSeason(id string, season int) {
	if strings.HasPrefix(id, "catalog:") {
		b.RetryCatalogDetailScrape(id, max(season, 0))
		return
	}
	if d, ok := b.GetDetail(id); ok {
		b.enrichIndexedDetail(d, season, true)
	}
}

func (b welcomeLibrary) RetryCatalogDetailScrape(id string, season int) {
	view, ok := b.catalogView(id)
	if !ok {
		return
	}
	cache := &b.app.media.catalog
	idx := b.indexPtr()
	matches := idx.matchingDetailItems(catalogDetailIdentity(view), id, view.source.ID)
	metadata := idx.libraryDetailMetadata(matches, view.record.Card.MediaKind == "series")
	if season == 0 {
		season = view.defaultSeason
		if season == 0 && len(view.episodes) > 0 {
			season = view.episodes[0].Season
		}
	}
	cache.mu.Lock()
	if w := idx.fullWork(id); w != nil {
		cache.rememberWorkLocked(id, projectCatalogWork(view, w.Localized(b.app.scrapeLanguage())))
	}
	work := cache.prepareEnrichmentLocked(b.app, id, view, season, metadata, true)
	cache.mu.Unlock()
	if work != nil {
		b.app.media.changes.notifyUI()
		b.app.mediaBackground(work)
	}
}

func (b welcomeLibrary) enrichIndexedDetail(d *welcome.MediaDetail, season int, retry bool) {
	if work := b.prepareIndexedDetail(d, season, retry); work != nil {
		b.app.media.changes.notifyUI()
		b.app.mediaBackground(work)
	}
}

func (b welcomeLibrary) prepareIndexedDetail(d *welcome.MediaDetail, season int, retry bool) func(context.Context) {
	if d.Live || d.ScrapeLocked || d.Kind != welcome.MediaMovie && d.Kind != welcome.MediaSeries {
		return nil
	}
	idx := b.indexPtr()
	id, language := d.ID, b.app.scrapeLanguage()
	row := idx.itemByID[id]
	if row == nil || row.ScrapeLocked {
		return nil
	}
	meta := library.DecodeMediaMetadata(row.MetadataJSON)
	onOpen := meta.PluginLibrary != nil && b.app.libraryProviders()[meta.PluginLibrary.Provider].ScrapeOnOpen
	if meta.Live || !retry && !onOpen && meta.ScrapeDisabled {
		return nil
	}
	season = detailScrapeSeason(d, season)
	var episodes []library.Episode
	allSeriesEpisodes := idx.seriesEpisodes(id)
	if d.Kind == welcome.MediaSeries {
		for _, ep := range allSeriesEpisodes {
			if ep.SeasonNum == season {
				episodes = append(episodes, ep)
			}
		}
		if len(episodes) == 0 && len(allSeriesEpisodes) > 0 {
			return nil
		}
	}
	identity := itemDetailIdentity(*row)
	matches := append([]detailMatch{{*row, meta, identity.ExternalIDs}}, idx.matchingDetailItems(identity, id, "")...)
	saved := library.Work{ID: cmp.Or(idx.workIDs[id], d.WorkID), Item: *row, UpdatedAt: row.UpdatedAt, Episodes: allSeriesEpisodes}
	if w := idx.fullWork(id); w != nil {
		saved = *w
	}
	r := detailScrapeRequest{
		id: id, language: language, season: season, count: len(episodes), episodes: episodes, saved: saved,
		source:       catalog.Source{ID: d.SourceID},
		hasLocalLogo: meta.LocalLogoKey != "",
		metadata:     idx.libraryDetailMetadata(matches, d.Kind == welcome.MediaSeries),
		run: func(ctx context.Context) (library.Work, error) {
			return b.app.Library.ScrapeQueue.ScrapeIndexedDetail(ctx, id, language, season)
		},
	}
	if meta.PluginLibrary != nil {
		r.source.Provider = meta.PluginLibrary.Provider
	}
	cache := &b.app.media.catalog
	cache.mu.Lock()
	work := cache.prepareDetailScrapeLocked(b.app, r, retry)
	cache.mu.Unlock()
	return work
}

func (r detailScrapeRequest) covered() bool {
	if r.saved.ScrapeCovers(r.language, r.episodes) {
		return true
	}
	m := r.metadata
	if !m.validFor(r.language, r.season) || !m.completeHeader() {
		return false
	}
	if len(r.episodes) == 0 && r.count == 0 {
		return true
	}
	expected := make([]int, 0, len(r.episodes))
	for _, ep := range r.episodes {
		expected = append(expected, ep.EpisodeNum)
	}
	return m.completeSeason(r.season, expected, r.count)
}

func (c *catalogEnricher) prepareDetailScrapeLocked(a *Application, r detailScrapeRequest, retry bool) func(context.Context) {
	if a.Library == nil || a.Library.ScrapeQueue == nil || a.media.ctx == nil {
		return nil
	}
	key := detailScrapeKey{cmp.Or(r.saved.ID, r.id), r.season, r.language}
	if r.metadata.locked || r.saved.Item.ScrapeLocked {
		c.cancelCatalogJobsLocked(key.id)
		return nil
	}
	for k, job := range c.jobs {
		if k.id != key.id && !slices.Contains(job.aliases, r.id) {
			continue
		}
		if k.language != key.language {
			if job.cancel != nil {
				job.cancel()
			}
			delete(c.jobs, k)
			continue
		}
		if k.season != key.season {
			continue
		}
		if job.cancel != nil || !retry && job.revision == a.Library.ScrapeQueue.ProviderRevision() && time.Since(job.when) < time.Minute {
			if !slices.Contains(job.aliases, r.id) {
				job.aliases = append(job.aliases, r.id)
			}
			return nil
		}
		delete(c.jobs, k)
	}
	if !retry && r.covered() && (r.hasLocalLogo || !a.Library.ScrapeQueue.NeedsTitleLogo(r.saved, r.language)) {
		return nil
	}
	if c.jobs == nil {
		c.jobs = make(map[detailScrapeKey]*detailScrapeJob)
	}
	if len(c.jobs) >= catalogEnrichmentLimit {
		var oldest detailScrapeKey
		for k, job := range c.jobs {
			if job.cancel == nil && (c.jobs[oldest] == nil || job.when.Before(c.jobs[oldest].when)) {
				oldest = k
			}
		}
		if c.jobs[oldest] == nil {
			return nil
		}
		delete(c.jobs, oldest)
	}
	ctx, cancel := context.WithTimeout(a.media.ctx, 30*time.Second)
	if retry {
		ctx = library.WithScrapeRefresh(ctx)
	}
	job := &detailScrapeJob{source: r.source, aliases: append(slices.Clone(r.saved.Aliases), r.id), cancel: cancel, state: welcome.DetailScraping}
	c.jobs[key] = job
	return func(context.Context) {
		defer cancel()
		if a.Plugins != nil {
			_ = a.Plugins.TriggerActivation("onScraperNeeded")
		}
		revision := a.Library.ScrapeQueue.ProviderRevision()
		runCtx := library.WithScrapeProgress(ctx, func(item library.MediaItem, episodes []library.Episode) {
			if ctx.Err() != nil || item.Kind == "" {
				return
			}
			previewWork := library.Work{
				ID:        cmp.Or(r.saved.ID, r.id),
				Item:      item,
				Episodes:  episodes,
				UpdatedAt: time.Now(),
			}
			var preview *catalogEnrichment
			if r.view != nil {
				preview = projectCatalogWork(*r.view, previewWork.Localized(key.language))
			} else {
				preview = projectIndexedWork(r.source, previewWork.Localized(key.language))
			}
			cache := &a.media.catalog
			cache.mu.Lock()
			valid := c.jobs[key] == job && job.cancel != nil && a.scrapeLanguage() == key.language && ctx.Err() == nil
			if valid && r.view != nil {
				_, src, active := a.activeCatalog(r.source.ID)
				valid = active && sourceVersion(src) == r.source
			}
			if valid {
				job.preview = preview
			}
			cache.mu.Unlock()
			if valid {
				a.media.changes.notifyUI()
			}
		})
		work, err := r.run(runCtx)
		state := welcome.DetailScraped
		switch {
		case errors.Is(err, library.ErrNoScrapers):
			state = welcome.DetailScrapeDisabled
		case err != nil || ctx.Err() != nil:
			state = welcome.DetailScrapeFailed
		case work.ID == "":
			state = welcome.DetailScrapeNoMatch
		}
		var entry *catalogEnrichment
		if r.view != nil && work.ID != "" {
			entry = projectCatalogWork(*r.view, work.Localized(key.language))
		}
		cache := &a.media.catalog
		cache.mu.Lock()
		valid := c.jobs[key] == job && a.scrapeLanguage() == key.language && !errors.Is(err, context.Canceled) && !errors.Is(ctx.Err(), context.Canceled)
		if valid && r.view != nil {
			_, src, active := a.activeCatalog(r.source.ID)
			valid = active && sourceVersion(src) == r.source
		}
		if !valid {
			if c.jobs[key] == job {
				delete(c.jobs, key)
			}
			cache.mu.Unlock()
			return
		}
		job.cancel = nil
		job.preview = nil
		job.state, job.when, job.revision = state, time.Now(), revision
		if entry != nil {
			c.rememberWorkLocked(r.id, entry)
		}
		if work.ID != "" && work.ID != key.id {
			delete(c.jobs, key)
			key.id = work.ID
			if c.jobs[key] == nil {
				c.jobs[key] = job
			}
		}
		cache.mu.Unlock()
		if work.ID != "" {
			a.workChanged()
		} else {
			a.media.changes.notifyUI()
		}
	}
}

// Report just this season. A failed retry stays visible alongside the last
// successful projection, and never marks another season as failed.
func (b welcomeLibrary) DetailScrapeState(d *welcome.MediaDetail, season int) welcome.DetailScrapeState {
	if d == nil || d.Live || d.ScrapeLocked || d.Kind != welcome.MediaMovie && d.Kind != welcome.MediaSeries {
		return 0
	}
	language := b.app.scrapeLanguage()
	season = detailScrapeSeason(d, season)
	cache := &b.app.media.catalog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	id := d.WorkID
	var meta library.MediaMetadata
	if d.CatalogItemID != "" {
		if el := cache.views[d.ID]; el != nil {
			view := el.Value.(*catalogViewEntry).view
			if view.source.Revision != d.CatalogRevision {
				return 0
			}
			if d.Kind == welcome.MediaSeries && len(view.seasons) == 0 && view.defaultSeason == 0 {
				season = library.CatalogWorkSeason(view.record.Card.Title, season)
			}
		}
		if e := cache.works[d.ID]; e != nil && e.source.Revision == d.CatalogRevision {
			id, meta = e.work.ID, e.meta
			if t, ok := e.work.Translations[language]; ok && meta.ScrapeLanguage != language {
				meta = t.Metadata
			}
		}
	}
	if job := cache.jobs[detailScrapeKey{cmp.Or(id, d.ID), season, language}]; job != nil {
		return job.state
	}
	for k, job := range cache.jobs {
		if k.language == language && k.season == season && slices.Contains(job.aliases, d.ID) {
			return job.state
		}
	}
	if idx := b.app.media.welcomeIndex.published.Load(); idx != nil && meta.ScrapeLanguage == "" {
		if w := idx.works[d.ID]; w != nil {
			meta = library.DecodeMediaMetadata(w.Item.MetadataJSON)
		} else if row := idx.itemByID[d.ID]; row != nil {
			meta = library.DecodeMediaMetadata(row.MetadataJSON)
		}
	}
	if meta.ScrapeLanguage == language && (d.Kind == welcome.MediaMovie || slices.Contains(meta.ScrapedSeasons, season) || meta.SeasonScrapedAt[season] != 0) {
		return welcome.DetailScraped
	}
	return 0
}

func (b welcomeLibrary) applyCatalogScrapeState(d *welcome.MediaDetail) {
	d.ScrapeState = b.DetailScrapeState(d, -1)
}
