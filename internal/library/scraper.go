package library

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/plugins/sqlite"
)

// ErrNoScrapers indicates that no provider supports the requested media kind.
var ErrNoScrapers = errors.New("no metadata scrapers configured")

type ScrapeQuery struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Year     int    `json:"year,omitempty"`
	Language string `json:"language,omitempty"`
}

type DetailRequest struct {
	Kind       string `json:"kind"`
	ExternalID string `json:"externalId"`
	Language   string `json:"language,omitempty"`
}

type SeasonRequest struct {
	DetailRequest
	Season int `json:"season"`
}

type ScrapeCandidate struct {
	ExternalID    string `json:"externalId"`
	Title         string `json:"title"`
	OriginalTitle string `json:"originalTitle,omitempty"`
	Year          int    `json:"year,omitempty"`
	Overview      string `json:"overview,omitempty"`
	PosterURL     string `json:"posterUrl,omitempty"`
}

type ScrapeDetail struct {
	ScrapeCandidate
	Creator     string            `json:"creator,omitempty"`
	Platform    string            `json:"platform,omitempty"`
	Rating      float64           `json:"rating,omitempty"`
	Ratings     []MediaRating     `json:"ratings,omitempty"`
	BackdropURL string            `json:"backdropUrl,omitempty"`
	LogoURL     string            `json:"logoUrl,omitempty"`
	StillURLs   []string          `json:"stillUrls,omitempty"`
	ExternalIDs map[string]string `json:"externalIds,omitempty"`
	Genres      []string          `json:"genres,omitempty"`
	Status      string            `json:"status,omitempty"`
	Countries   []string          `json:"countries,omitempty"`
	RuntimeSec  float64           `json:"runtimeSec,omitempty"`
	Directors   []string          `json:"directors,omitempty"`
	Cast        []string          `json:"cast,omitempty"`
	CastMembers []CastMember      `json:"castMembers,omitempty"`
	Tagline     string            `json:"tagline,omitempty"`
}

type RematchCandidate struct {
	ProviderID    string `json:"providerId"`
	ProviderName  string `json:"providerName"`
	ExternalID    string `json:"externalId"`
	Title         string `json:"title"`
	OriginalTitle string `json:"originalTitle,omitempty"`
	Year          int    `json:"year,omitempty"`
	Overview      string `json:"overview,omitempty"`
	PosterURL     string `json:"posterUrl,omitempty"`
	Score         int    `json:"score,omitempty"`
}

type ScrapeEpisode struct {
	Episode    int     `json:"episode"`
	Title      string  `json:"title,omitempty"`
	Overview   string  `json:"overview,omitempty"`
	StillURL   string  `json:"stillUrl,omitempty"`
	AirDate    string  `json:"airDate,omitempty"`
	RuntimeSec float64 `json:"runtimeSec,omitempty"`
}

type ScrapeSeason struct {
	Detail          ScrapeDetail
	AirDate         string
	Episodes        []ScrapeEpisode
	StillsByAirDate map[string]string
}

type ScraperProvider interface {
	ID() string
	Name() string
	Kinds() []string
	Search(context.Context, ScrapeQuery) ([]ScrapeCandidate, error)
	GetDetail(context.Context, DetailRequest) (ScrapeDetail, error)
	GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error)
}

// SeasonDetailProvider is optionally implemented by providers that return
// season-level metadata alongside episodes.
type SeasonDetailProvider interface {
	GetSeasonDetail(context.Context, SeasonRequest) (ScrapeSeason, error)
}

// ExternalIDLookup is optionally implemented by providers that can resolve
// their own external ID directly from cross-provider IDs such as IMDb or TVDB.
type ExternalIDLookup interface {
	LookupExternalID(ctx context.Context, kind string, externalIDs map[string]string, language string) (string, error)
}

type ScraperRegistry struct {
	mu        sync.RWMutex
	providers map[string]ScraperProvider
	revision  uint64
}

func (r *ScraperRegistry) RegisterProvider(p ScraperProvider) error {
	return r.setProvider(p, false)
}

// ReplaceProvider installs a provider without a gap in availability.
func (r *ScraperRegistry) ReplaceProvider(p ScraperProvider) error {
	return r.setProvider(p, true)
}

func (r *ScraperRegistry) setProvider(p ScraperProvider, replace bool) error {
	if p == nil || p.ID() == "" || len(p.Kinds()) == 0 {
		return fs.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !replace && r.providers[p.ID()] != nil {
		return fs.ErrExist
	}
	if r.providers == nil {
		r.providers = make(map[string]ScraperProvider)
	}
	r.providers[p.ID()] = p
	r.revision++
	return nil
}

func (r *ScraperRegistry) UnregisterProvider(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers[id] != nil {
		delete(r.providers, id)
		r.revision++
	}
	return nil
}

func (r *ScraperRegistry) Get(id string) (ScraperProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

func (r *ScraperRegistry) List() []ScraperProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.SortedFunc(maps.Values(r.providers), func(a, b ScraperProvider) int {
		return strings.Compare(a.ID(), b.ID())
	})
}

type ScrapeQueueOptions struct {
	Workers int
	// Interval bounds request starts per provider. A zero value defaults to 250ms.
	Interval time.Duration
	Language string
	// LanguageFunc overrides Language and may be called by concurrent requests.
	LanguageFunc func() string
	// Priority overrides automatic language ordering. Saved lists order
	// sources after TMDB, with unlisted sources in the original default order.
	Priority []string
	// PriorityFunc overrides Priority and may be called by concurrent requests.
	PriorityFunc func() []string
}

type ScrapeQueue struct {
	db       *DB
	registry *ScraperRegistry
	options  ScrapeQueueOptions
	slots    chan struct{}
	mu       sync.Mutex
	gates    map[string]*rateGate
	loading  map[string]*scrapeLoad
}

type rateGate struct {
	token chan struct{}
	last  time.Time
}

func NewScrapeQueue(db *DB, registry *ScraperRegistry, options ScrapeQueueOptions) *ScrapeQueue {
	if options.Workers <= 0 {
		options.Workers = 4
	}
	if options.Interval == 0 {
		options.Interval = 250 * time.Millisecond
	}
	options.Priority = slices.Clone(options.Priority)
	return &ScrapeQueue{db: db, registry: registry, options: options, slots: make(chan struct{}, options.Workers), gates: make(map[string]*rateGate)}
}

// ProviderRevision invalidates in-memory overlays after a scraper is
// replaced, enabled or disabled. Disk entries use the actual provider scope.
func (q *ScrapeQueue) ProviderRevision() uint64 {
	q.registry.mu.RLock()
	defer q.registry.mu.RUnlock()
	return q.registry.revision
}

// OrderedProviders returns the active providers in the order used for scraping.
func (q *ScrapeQueue) OrderedProviders() []ScraperProvider {
	providers, _ := q.orderedProviders(q.language())
	return providers
}

func (q *ScrapeQueue) orderedProviders(language string) ([]ScraperProvider, map[string]int) {
	priority := q.options.Priority
	if q.options.PriorityFunc != nil {
		priority = q.options.PriorityFunc()
	}
	providers := q.registry.List()
	registered := make(map[string]ScraperProvider, len(providers))
	for _, provider := range providers {
		registered[provider.ID()] = provider
	}
	ordered := make([]ScraperProvider, 0, len(providers))
	ranks := make(map[string]int, len(providers))
	appendProvider := func(id string) {
		if provider, ok := registered[id]; ok {
			ranks[id] = len(ordered)
			ordered = append(ordered, provider)
			delete(registered, id)
		}
	}
	for _, id := range ScraperOrder(language, priority) {
		appendProvider(id)
	}
	for _, provider := range providers {
		appendProvider(provider.ID())
	}
	return ordered, ranks
}

func (q *ScrapeQueue) language() string {
	if q.options.LanguageFunc != nil {
		return q.options.LanguageFunc()
	}
	return q.options.Language
}

func (q *ScrapeQueue) wait(ctx context.Context, providerID string) error {
	q.mu.Lock()
	gate := q.gates[providerID]
	if gate == nil {
		gate = &rateGate{token: make(chan struct{}, 1)}
		q.gates[providerID] = gate
	}
	q.mu.Unlock()
	select {
	case gate.token <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-gate.token }()
	interval := q.options.Interval
	if p, ok := q.registry.Get(providerID); ok {
		if limited, ok := p.(interface{ rateLimitInterval() time.Duration }); ok {
			if minInterval := limited.rateLimitInterval(); minInterval > interval {
				interval = minInterval
			}
		}
	}
	if delay := time.Until(gate.last.Add(interval)); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	gate.last = time.Now()
	return nil
}

// Run scrapes the given items with bounded concurrency across simultaneous
// batches. A failed item does not discard successful items in the batch.
func (q *ScrapeQueue) Run(ctx context.Context, ids ...string) error {
	return q.RunWithProgress(ctx, nil, ids...)
}

// RunWithProgress reports the initial total and each completed attempt, with
// serialized callbacks even when items finish concurrently.
func (q *ScrapeQueue) RunWithProgress(ctx context.Context, notify func(done, total int, title string), ids ...string) error {
	if q == nil || q.db == nil || q.registry == nil {
		return fs.ErrInvalid
	}
	total, done := len(ids), 0
	if notify != nil {
		notify(0, total, "")
	}
	jobs := make(chan string)
	var workers sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for range min(total, cap(q.slots)) {
		workers.Go(func() {
			for id := range jobs {
				var title string
				err := q.withSlot(ctx, func() error {
					item, err := q.db.GetMediaItem(ctx, id)
					if err != nil {
						return err
					}
					title = item.Title
					return q.scrape(ctx, item)
				})
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				done++
				if notify != nil {
					notify(done, total, title)
				}
				mu.Unlock()
			}
		})
	}
enqueue:
	for _, id := range ids {
		select {
		case jobs <- id:
		case <-ctx.Done():
			break enqueue
		}
	}
	close(jobs)
	workers.Wait()
	return errors.Join(ctx.Err(), firstErr)
}

func (q *ScrapeQueue) withSlot(ctx context.Context, run func() error) error {
	select {
	case q.slots <- struct{}{}:
		defer func() { <-q.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return run()
}

func candidateScore(query ScrapeQuery, candidate ScrapeCandidate) int {
	want := normalizedText(query.Title, false)
	wantCJK := hasCJK(want)
	wantCompact := strings.ReplaceAll(want, " ", "")
	best := 0
	for _, title := range []string{candidate.Title, candidate.OriginalTitle} {
		got := normalizedText(title, false)
		gotCJK := hasCJK(got)
		gotCompact := strings.ReplaceAll(got, " ", "")
		switch {
		case got == "" || want == "":
		case got == want || wantCJK && gotCompact == wantCompact:
			best = max(best, 100)
		case strings.HasPrefix(got, want+" ") || strings.HasPrefix(want, got+" "):
			best = max(best, 72)
		case wantCJK && strings.HasPrefix(gotCompact, wantCompact) ||
			gotCJK && strings.HasPrefix(wantCompact, gotCompact):
			best = max(best, 72)
		case oneEdit(want, got):
			best = max(best, 75)
		}
	}
	if query.Year > 0 && candidate.Year > 0 {
		if query.Year == candidate.Year {
			best += 15
		} else {
			best -= 35
		}
	}
	return best
}

func hasCJK(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	})
}

func (q *ScrapeQueue) SearchCandidates(ctx context.Context, kind, query string, year int) ([]RematchCandidate, error) {
	if q == nil || q.registry == nil {
		return nil, ErrNoScrapers
	}
	request := ScrapeQuery{Kind: kind, Title: strings.TrimSpace(query), Year: year, Language: q.language()}
	var candidates []RematchCandidate
	var failures []error
	succeeded := false
	providers, ranks := q.orderedProviders(request.Language)
	for _, provider := range providers {
		if !slices.Contains(provider.Kinds(), kind) {
			continue
		}
		id := provider.ID()
		if err := q.wait(ctx, id); err != nil {
			return nil, err
		}
		results, err := provider.Search(ctx, request)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s search: %w", id, err))
			continue
		}
		succeeded = true
		for _, candidate := range results {
			if candidate.ExternalID == "" {
				continue
			}
			candidates = append(candidates, RematchCandidate{
				ProviderID: id, ProviderName: provider.Name(), ExternalID: candidate.ExternalID,
				Title: candidate.Title, OriginalTitle: candidate.OriginalTitle, Year: candidate.Year,
				Overview: candidate.Overview, PosterURL: candidate.PosterURL, Score: candidateScore(request, candidate),
			})
		}
	}
	if !succeeded {
		if len(failures) == 0 {
			return nil, ErrNoScrapers
		}
		return nil, errors.Join(failures...)
	}
	slices.SortStableFunc(candidates, func(a, b RematchCandidate) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(ranks[a.ProviderID], ranks[b.ProviderID]),
			strings.Compare(a.ExternalID, b.ExternalID))
	})
	return candidates, nil
}

type scrapeMatch struct {
	provider  ScraperProvider
	request   DetailRequest
	detail    ScrapeDetail
	score     int
	season    *ScrapeSeason
	seasonErr error
}

func (q *ScrapeQueue) scrape(ctx context.Context, item MediaItem) error {
	_, err := q.scrapeIndexed(ctx, item, nil)
	if errors.Is(err, ErrNoScrapers) {
		return nil
	}
	return err
}

// ScrapeIndexedDetail shares the provider pipeline and queue slots with scans.
// A nil match returns an empty Work even if the row already had external IDs.
func (q *ScrapeQueue) ScrapeIndexedDetail(ctx context.Context, id, language string, season int) (Work, error) {
	if q == nil || q.db == nil || q.registry == nil || season < 0 {
		return Work{}, fs.ErrInvalid
	}
	var matched bool
	err := q.withSlot(ctx, func() error {
		item, err := q.db.GetMediaItem(ctx, id)
		if err != nil {
			return err
		}
		if !eligibleWork(item) {
			return fs.ErrInvalid
		}
		scope := &CatalogScrape{Item: item, Language: language, Primary: true}
		scope.Season.Number = season
		matched, err = q.scrapeIndexed(ctx, item, scope)
		return err
	})
	if !matched {
		return Work{}, err
	}
	work, readErr := q.db.GetWork(ctx, id)
	return work.Localized(language), errors.Join(err, readErr)
}

func (q *ScrapeQueue) scrapeIndexed(ctx context.Context, item MediaItem, scope *CatalogScrape) (bool, error) {
	if item.ScrapeLocked {
		return false, nil
	}
	language := q.language()
	if scope != nil {
		language = scope.Language
	}
	var indexed []Episode
	if item.Kind == "series" {
		var err error
		indexed, err = q.db.ListEpisodes(ctx, item.ID)
		if err != nil {
			return false, err
		}
		if scope != nil {
			number := scope.Season.Number
			scope.Primary = number == 1 || !slices.ContainsFunc(indexed, func(ep Episode) bool { return ep.SeasonNum > 0 && ep.SeasonNum < number })
			hasEpisodes := len(indexed) > 0
			indexed = slices.DeleteFunc(indexed, func(ep Episode) bool { return ep.SeasonNum != number })
			if len(indexed) == 0 && hasEpisodes {
				return false, nil
			}
			scope.Episodes = indexed
		}
	}
	if eligibleWork(item) {
		w, err := q.db.GetWork(ctx, item.ID)
		if err == nil {
			w = w.Localized(language)
			if handled, err := q.reuseWork(ctx, item, w, language, indexed, scope); handled {
				return err == nil, err
			}
			meta := DecodeMediaMetadata(w.Item.MetadataJSON)
			ids := decodeExternalIDs(w.Item.ExternalIDsJSON)
			if !meta.ManualMatch {
				maps.Copy(ids, decodeExternalIDs(item.ExternalIDsJSON))
			}
			if len(ids) > 0 {
				raw, _ := json.Marshal(ids)
				item.ExternalIDsJSON = string(raw)
			}
			if scope != nil && item.Kind == "series" {
				sm := meta.Seasons[scope.Season.Number]
				scope.FirstYear = meta.Seasons[1].Year
				scope.Season.DisplayTitle, scope.Season.OriginalTitle, scope.Season.Year, scope.Season.ExternalIDs = sm.Title, sm.OriginalTitle, sm.Year, sm.ExternalIDs
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	target := scrapeTarget{item: item, language: language, catalog: scope, indexed: true}
	var onPartial func([]scrapeMatch)
	if scope != nil {
		if progress := scrapeProgressFromContext(ctx); progress != nil {
			onPartial = func(partial []scrapeMatch) {
				if ctx.Err() != nil || len(partial) == 0 {
					return
				}
				apply, _ := q.buildScrape(ctx, target, indexed, partial, false, false)
				it, eps := apply(target.item, slices.Clone(indexed))
				progress(it, eps)
			}
		}
	}
	matches, err := q.resolveScrapesWithProgress(ctx, target, onPartial)
	if len(matches) == 0 {
		if scope != nil || err != nil {
			return false, err
		}
		return false, q.finishUnmatchedScrape(ctx, item)
	}
	// A successful match from another provider still delivers metadata.
	// Batch callers receive the provider warnings for the scan log.
	if scope != nil {
		err = nil
	}
	saveErr := q.save(ctx, target, indexed, matches, false, false)
	return true, errors.Join(saveErr, err)
}

func (q *ScrapeQueue) finishUnmatchedScrape(ctx context.Context, before MediaItem) error {
	return q.db.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		item, err := txGet(tx, items, "WHERE id=?", before.ID)
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if item.ScrapeLocked || !item.UpdatedAt.Equal(before.UpdatedAt) {
			return 0, nil
		}
		if isUnenrichedMovieRow(item) {
			attached, err := listMovieSourceFilesTx(tx, item.ID)
			if err != nil {
				return 0, err
			}
			if len(attached) > 0 && canDemoteAttachedMovieFiles(attached) {
				return demoteMovieFilesToVideoTx(tx, item, len(attached), attached, false)
			}
		}
		if _, err := tx.Execute(`UPDATE media_items SET scrape_pending=0
			WHERE id=? AND updated_at=? AND scrape_locked=0`, item.ID, timeValue(item.UpdatedAt)); err != nil {
			return 0, err
		}
		return CatalogItems, nil
	})
}

func canDemoteAttachedMovieFiles(attached []movieFileSource) bool {
	for _, f := range attached {
		if !isStorageSourceKind(f.sourceKind) || isCinemaReleaseName(f.file.Path) {
			return false
		}
	}
	return true
}

// Rematch explicitly replaces the selected metadata match and optionally locks
// future automatic updates. Local sidecar artwork keeps precedence.
func (q *ScrapeQueue) Rematch(ctx context.Context, itemID, providerID, externalID string, lock bool) error {
	if q == nil || q.db == nil || q.registry == nil || externalID == "" {
		return fs.ErrInvalid
	}
	ctx = WithScrapeRefresh(ctx)
	return q.withSlot(ctx, func() error {
		item, err := q.db.GetMediaItem(ctx, itemID)
		if err != nil {
			return err
		}
		if item.Kind == "video" {
			if p, ok := q.registry.Get(providerID); ok && !slices.Contains(p.Kinds(), "video") && slices.Contains(p.Kinds(), "movie") {
				item.Kind = "movie"
			}
		}
		matches, err := q.resolveScrapes(ctx, scrapeTarget{item: item, language: q.language(), provider: providerID, externalID: externalID})
		if len(matches) == 0 {
			return err
		}
		var indexed []Episode
		if item.Kind == "series" {
			indexed, err = q.db.ListEpisodes(ctx, item.ID)
			if err != nil {
				return err
			}
		}
		return q.save(ctx, scrapeTarget{item: item, indexed: true}, indexed, matches, true, lock)
	})
}

func (q *ScrapeQueue) save(ctx context.Context, target scrapeTarget, indexed []Episode, matches []scrapeMatch, manual, lock bool) error {
	apply, seasonErr := q.buildScrape(ctx, target, indexed, matches, manual, lock)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !manual && q.options.LanguageFunc != nil && matches[0].request.Language != q.language() {
		return context.Canceled
	}
	return errors.Join(q.commitIndexed(ctx, target.item, manual, target.catalog, apply), seasonErr)
}

func (q *ScrapeQueue) commitIndexed(ctx context.Context, before MediaItem, manual bool, scope *CatalogScrape, apply func(MediaItem, []Episode) (MediaItem, []Episode)) error {
	return q.db.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		item, err := txGet(tx, items, "WHERE id=?", before.ID)
		if err != nil {
			return 0, err
		}
		if !manual && (item.ScrapeLocked || !item.UpdatedAt.Equal(before.UpdatedAt)) {
			if scope == nil {
				return 0, nil
			}
			// Distinct seasons may finish concurrently. Rebase this season
			// on a sibling's result, never on a rescan or a manual edit.
			now, prev := DecodeMediaMetadata(item.MetadataJSON), DecodeMediaMetadata(before.MetadataJSON)
			number := scope.Season.Number
			if item.ScrapeLocked || item.Kind != "series" || now.ScrapeLanguage != scope.Language || now.ScrapeEditedAt != prev.ScrapeEditedAt ||
				now.ScrapedAt <= prev.ScrapedAt || now.ScrapedAt != timeValue(item.UpdatedAt) || now.SeasonScrapedAt[number] != prev.SeasonScrapedAt[number] {
				return 0, context.Canceled
			}
		}
		var previous []Episode
		if before.Kind == "series" {
			previous, err = txList(tx, episodes, "WHERE series_id=?", item.ID)
			if err != nil {
				return 0, err
			}
		}
		item, updated := apply(item, slices.Clone(previous))
		if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
			return 0, err
		}
		touched := CatalogItems
		const updateEpisodeMetaSQL = "UPDATE episodes SET title=?,overview=?,still_key=?,runtime_sec=?,air_date=? WHERE id=?"
		for i, ep := range updated {
			if ep == previous[i] {
				continue
			}
			if _, err := tx.Execute(updateEpisodeMetaSQL, ep.Title, ep.Overview, ep.StillKey, ep.RuntimeSec, ep.AirDate, ep.ID); err != nil {
				return 0, err
			}
			touched |= CatalogEpisodes
		}
		if manual && eligibleWork(item) {
			if _, err := putWorkTx(tx, Work{Item: item, Episodes: updated, Aliases: []string{item.ID}, UpdatedAt: item.UpdatedAt}, true); err != nil {
				return 0, err
			}
			touched |= CatalogWorks
		}
		return touched, nil
	})
}

// buildScrape resolves remote metadata before opening a write transaction.
// Both indexed files and catalog works apply this exact field, artwork and
// episode merge. Only the indexed path touches playback rows or FTS.
func (q *ScrapeQueue) buildScrape(ctx context.Context, target scrapeTarget, indexed []Episode, matches []scrapeMatch, manual, lock bool) (func(MediaItem, []Episode) (MediaItem, []Episode), error) {
	before := target.item
	language := matches[0].request.Language
	textLocale := language
	if manual {
		// Preserve the exact user-selected match.
		textLocale = ""
	}
	ids := decodeExternalIDs(before.ExternalIDsJSON)
	if manual {
		clear(ids)
	}
	secondary := !manual && before.Kind == "series" && target.catalog != nil && !target.catalog.Primary
	var merged ScrapeDetail
	var checkedTMDBLogo bool
	for _, match := range matches {
		// A provider with one subject per season supplies the selected
		// season's fields below. Its title and plot cannot rename the series.
		if secondary && seasonSubject(match.provider.ID()) {
			continue
		}
		d := match.detail
		merged.Title = LocalizedText(textLocale, merged.Title, d.Title)
		merged.OriginalTitle = firstText(merged.OriginalTitle, d.OriginalTitle)
		merged.Overview = LocalizedText(textLocale, merged.Overview, d.Overview)
		merged.Creator = firstText(merged.Creator, d.Creator)
		merged.Platform = firstText(merged.Platform, d.Platform)
		merged.PosterURL = firstText(merged.PosterURL, d.PosterURL)
		merged.BackdropURL = firstText(merged.BackdropURL, d.BackdropURL)
		merged.LogoURL = firstText(merged.LogoURL, d.LogoURL)
		if before.Kind == "movie" {
			merged.StillURLs = append(merged.StillURLs, d.StillURLs...)
		}
		checkedTMDBLogo = checkedTMDBLogo || match.provider.ID() == TMDBID
		merged.Status = firstText(merged.Status, d.Status)
		merged.Tagline = LocalizedText(textLocale, merged.Tagline, d.Tagline)
		merged.Genres = LocalizedLabels(textLocale, merged.Genres, d.Genres)
		if len(merged.Countries) == 0 && len(d.Countries) > 0 {
			merged.Countries = slices.Clone(d.Countries)
		}
		if merged.RuntimeSec <= 0 && d.RuntimeSec > 0 {
			merged.RuntimeSec = d.RuntimeSec
		}
		merged.Directors = LocalizedCreditNames(textLocale, merged.Directors, d.Directors)
		merged.Cast = LocalizedCreditNames(textLocale, merged.Cast, d.Cast)
		if len(d.CastMembers) > 0 {
			merged.CastMembers = mergeLocalizedCastMembers(textLocale, merged.CastMembers, d.CastMembers)
		}
		if merged.Year == 0 {
			merged.Year = d.Year
		}
		if merged.Rating == 0 && d.Rating > 0 && d.Rating <= 10 {
			merged.Rating = d.Rating
		}
		providerID := strings.ToLower(strings.TrimSpace(match.provider.ID()))
		if len(d.Ratings) > 0 {
			for _, r := range d.Ratings {
				if norm, ok := normalizeMediaRating(r); ok {
					merged.Ratings = upsertMediaRating(merged.Ratings, norm, false)
				}
			}
		} else if d.Rating > 0 && d.Rating <= 10 && providerID != "" {
			merged.Ratings = upsertMediaRating(merged.Ratings, MediaRating{
				Source: providerID,
				Value:  d.Rating,
				Scale:  10,
			}, false)
		}
		ids[match.provider.ID()] = firstText(d.ExternalID, match.request.ExternalID)
		for key, id := range d.ExternalIDs {
			if ids[key] == "" {
				ids[key] = id
			}
		}
	}
	// A season can have its own subject. Preserve the primary series IDs
	// regardless of which entry path supplied the season.
	if secondary {
		header := decodeExternalIDs(before.ExternalIDsJSON)
		for _, provider := range []string{pgcID, DoubanID, BangumiID} {
			if id := header[provider]; id != "" {
				ids[provider] = id
			} else {
				delete(ids, provider)
			}
		}
	}
	raw, _ := json.Marshal(ids)
	type episodeKey struct{ season, number int }
	details := make(map[episodeKey]ScrapeEpisode)
	seasonDetails := make(map[int]SeasonMetadata)
	var scraped, checked []int
	var seasonErr error
	if before.Kind == "series" {
		seasons := make(map[int]bool)
		for _, ep := range indexed {
			seasons[ep.SeasonNum] = true
		}
		for _, season := range slices.Sorted(maps.Keys(seasons)) {
			var curSeasonErr error
			gotSeason := false
			sm := SeasonMetadata{Number: season}
			scope := target.catalog
			if scope == nil && len(seasons) == 1 {
				// A standalone indexed part may be scraped without a detail page.
				scope = &CatalogScrape{Item: before, Primary: true}
				scope.Season.Number = season
			}
			part, partYear := scope.splitPart(season)
			var datedStills map[string]string
			seasonIDs := make(map[string]string)
			for _, match := range matches {
				var sc ScrapeSeason
				var err error
				if match.season != nil {
					sc, err = *match.season, match.seasonErr
				} else {
					sc, err = q.ProviderSeason(ctx, match.provider, SeasonRequest{match.request, season})
				}
				if err == nil && len(sc.StillsByAirDate) != 0 {
					datedStills = sc.StillsByAirDate
				}
				rows, seasonMeta, seasonAirDt := sc.Episodes, sc.Detail, strings.TrimSpace(sc.AirDate)
				if err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						curSeasonErr = errors.Join(curSeasonErr, err)
					}
					continue
				}
				if len(rows) > 0 || seasonMeta.Title != "" || seasonMeta.Overview != "" || seasonMeta.PosterURL != "" || seasonMeta.Rating > 0 {
					gotSeason = true
				}
				if pid := match.provider.ID(); target.catalog != nil && seasonSubject(pid) {
					seasonIDs[pid] = match.request.ExternalID
				}
				mergeScrapeDetailIntoSeason(&sm, seasonIDs, match.provider.ID(), seasonMeta, seasonAirDt, textLocale)
				if !seasonSubject(match.provider.ID()) && part > 1 {
					rows = partEpisodes(rows, indexed, season, part, partYear)
				}
				for _, row := range rows {
					key := episodeKey{season, row.Episode}
					current := details[key]
					current.Title = LocalizedText(textLocale, current.Title, row.Title)
					current.Overview = LocalizedText(textLocale, current.Overview, row.Overview)
					current.StillURL = firstText(current.StillURL, row.StillURL)
					current.AirDate = firstText(current.AirDate, row.AirDate)
					if current.RuntimeSec == 0 {
						current.RuntimeSec = row.RuntimeSec
					}
					details[key] = current
				}
			}
			// Only align after all providers have contributed air dates. Never
			// extrapolate by position across specials or split episodes.
			if len(datedStills) > 0 {
				byDate := make(map[string]episodeKey)
				for _, ep := range indexed {
					if ep.SeasonNum != season {
						continue
					}
					key := episodeKey{season, ep.EpisodeNum}
					date := firstText(ep.AirDate, details[key].AirDate)
					if manual {
						date = firstText(details[key].AirDate, ep.AirDate)
					}
					if datedStills[date] == "" {
						continue
					}
					if _, exists := byDate[date]; exists {
						byDate[date] = episodeKey{}
					} else {
						byDate[date] = key
					}
				}
				for date, key := range byDate {
					if key.number == 0 {
						continue
					}
					row := details[key]
					row.StillURL = firstText(row.StillURL, datedStills[date])
					details[key] = row
				}
			}
			// Derive fallback air date / year / runtime from this season's episodes.
			var epRuntimeSum float64
			var epRuntimeCount int
			var earliestAirDate string
			for key, ep := range details {
				if key.season != season {
					continue
				}
				if ep.AirDate != "" && (earliestAirDate == "" || ep.AirDate < earliestAirDate) {
					earliestAirDate = ep.AirDate
				}
				if ep.RuntimeSec > 0 {
					epRuntimeSum += ep.RuntimeSec
					epRuntimeCount++
				}
			}
			if sm.AirDate == "" && earliestAirDate != "" {
				sm.AirDate = earliestAirDate
			}
			if sm.Year == 0 && sm.AirDate != "" {
				sm.Year = metadataYear(sm.AirDate)
			}
			if sm.RuntimeSec <= 0 && epRuntimeCount > 0 {
				sm.RuntimeSec = epRuntimeSum / float64(epRuntimeCount)
			}
			if len(seasonIDs) > 0 {
				sm.ExternalIDs = seasonIDs
			}
			if seasonMetadataHasContent(sm) {
				seasonDetails[season] = sm
			}
			if gotSeason {
				scraped = append(scraped, season)
			}
			if !gotSeason && curSeasonErr != nil {
				seasonErr = errors.Join(seasonErr, curSeasonErr)
			} else {
				checked = append(checked, season)
			}
		}
	}
	return func(item MediaItem, existingEps []Episode) (MediaItem, []Episode) {
		meta := DecodeMediaMetadata(item.MetadataJSON)
		refresh, _ := ctx.Value(refreshScrapeKey{}).(bool)
		localSidecar := target.indexed && item.LocalTitle && meta.PluginLibrary == nil
		replace := manual || !localSidecar && meta.ScrapeLanguage != "" && (meta.NeedsLocalization(language, item.Overview) || refresh)
		choose := func(old, incoming string) string {
			if replace {
				return firstText(incoming, old)
			}
			return firstText(old, incoming)
		}
		// The scanner's title is a filename fallback until a match is found.
		// A title supplied by an NFO takes precedence over remote metadata.
		if manual && before.Kind != "" && item.Kind != before.Kind {
			if item.Kind == "video" && before.Kind == "movie" {
				item.Platform = ""
				item.SourceURL = ""
				item.Creator = ""
			}
			item.Kind = before.Kind
		}
		switch {
		case manual:
			item.Title = firstText(merged.Title, item.Title)
			item.LocalTitle = false
		case target.catalog != nil && !target.indexed || meta.PluginLibrary != nil:
			item.Title = LocalizedTitle(textLocale, item.Kind, item.Title, merged.Title)
		case !item.LocalTitle:
			item.Title = LocalizedText(textLocale, merged.Title, item.Title)
		}
		if manual || item.Title != before.Title || !item.LocalTitle {
			item.SortTitle = item.Title
		}
		item.OriginalTitle = choose(item.OriginalTitle, merged.OriginalTitle)
		if item.Overview == item.Title && merged.Overview != "" && DecodeMediaMetadata(item.MetadataJSON).PluginLibrary != nil {
			item.Overview = ""
		}
		if !replace && (!item.LocalTitle || meta.PluginLibrary != nil) {
			item.Overview = LocalizedText(textLocale, item.Overview, merged.Overview)
		}
		item.Overview = choose(item.Overview, merged.Overview)
		item.Creator = choose(item.Creator, merged.Creator)
		item.Platform = choose(item.Platform, merged.Platform)
		item.SourceURL = choose(item.SourceURL, canonicalWebVideoURL(merged.Platform, ids[merged.Platform]))
		isLowResArtwork := func(raw string) bool {
			return strings.Contains(raw, "/w342/") ||
				strings.Contains(raw, "/w500/") ||
				strings.Contains(raw, "/w1280/") ||
				strings.Contains(raw, "/600x600bb") ||
				strings.Contains(raw, "/r/") && strings.Contains(raw, "bgm.tv")
		}
		chooseArtwork := func(old, incoming string) string {
			switch {
			case strings.HasPrefix(old, "vfs:"):
				return old
			case strings.HasPrefix(old, "frame:"):
				return firstText(incoming, old)
			case incoming != "" && isLowResArtwork(old):
				return incoming
			}
			return choose(old, incoming)
		}
		item.PosterKey = chooseArtwork(item.PosterKey, merged.PosterURL)
		item.BackdropKey = chooseArtwork(item.BackdropKey, merged.BackdropURL)
		if manual || len(merged.StillURLs) > 0 {
			meta.StillURLs = compactStrings(merged.StillURLs)
		}
		// A wordmark identifies one work in one language. Never carry it
		// across a rematch or a locale change when the new result has none.
		if manual || meta.ScrapeLanguage != language || checkedTMDBLogo || merged.LogoURL != "" {
			meta.LogoURL, meta.TMDBLogoChecked = merged.LogoURL, checkedTMDBLogo
		}
		if merged.Year != 0 && (manual || item.Year == 0) {
			item.Year = merged.Year
		}
		if merged.Rating != 0 && (manual || item.Rating == 0) {
			item.Rating = merged.Rating
		}
		// Retain the plugin identity across a rematch or localized rename.
		if (manual || item.Title != before.Title) && item.Kind == "movie" && meta.PluginLibrary != nil && meta.PluginTitle == "" {
			meta.PluginTitle, meta.PluginYear = before.Title, before.Year
		}
		chooseSlice := func(old, incoming []string) []string {
			if replace {
				if len(incoming) > 0 {
					return incoming
				}
				return old
			}
			if len(old) > 0 {
				return old
			}
			return incoming
		}
		if !replace && (!item.LocalTitle || meta.PluginLibrary != nil) {
			meta.Genres = LocalizedLabels(textLocale, meta.Genres, merged.Genres)
			meta.Tagline = LocalizedText(textLocale, meta.Tagline, merged.Tagline)
		}
		meta.Genres = chooseSlice(meta.Genres, merged.Genres)
		meta.Status = choose(meta.Status, merged.Status)
		meta.Countries = chooseSlice(meta.Countries, merged.Countries)
		if merged.RuntimeSec > 0 && (manual || meta.RuntimeSec <= 0) {
			meta.RuntimeSec = merged.RuntimeSec
		}
		if replace {
			meta.Directors = chooseSlice(meta.Directors, merged.Directors)
			meta.Cast = chooseSlice(meta.Cast, merged.Cast)
			if len(merged.CastMembers) > 0 {
				meta.CastMembers = normalizeCastMembers(merged.CastMembers)
			}
		} else {
			creditLocale := textLocale
			if localSidecar {
				creditLocale = ""
			}
			meta.Directors = LocalizedCreditNames(creditLocale, meta.Directors, merged.Directors)
			meta.Cast = LocalizedCreditNames(creditLocale, meta.Cast, merged.Cast)
			if len(merged.CastMembers) > 0 {
				meta.CastMembers = mergeLocalizedCastMembers(creditLocale, meta.CastMembers, merged.CastMembers)
			}
		}
		meta.Tagline = choose(meta.Tagline, merged.Tagline)
		meta.Ratings = mergeMediaRatings(meta.Ratings, merged.Ratings, replace)
		if len(seasonDetails) > 0 {
			if manual || len(meta.Seasons) == 0 {
				meta.Seasons = seasonDetails
			} else {
				mergedSeasons := maps.Clone(meta.Seasons)
				for sn, incoming := range seasonDetails {
					if replace {
						mergedSeasons[sn] = mergeSeasonMetadata(incoming, mergedSeasons[sn], firstText, textLocale)
					} else {
						mergedSeasons[sn] = mergeSeasonMetadata(mergedSeasons[sn], incoming, chooseArtwork, textLocale)
					}
				}
				meta.Seasons = mergedSeasons
			}
		}
		if manual || meta.ScrapeLanguage != language {
			meta.ScrapedSeasons = nil
			meta.SeasonScrapedAt = nil
		}
		item.UpdatedAt = time.Now()
		meta.ScrapedAt = timeValue(item.UpdatedAt)
		if len(checked) > 0 && meta.SeasonScrapedAt == nil {
			meta.SeasonScrapedAt = make(map[int]int64)
		}
		for _, sn := range checked {
			meta.SeasonScrapedAt[sn] = meta.ScrapedAt
		}
		meta.ScrapeLanguage = language
		meta.LocalizedMerge = language != ""
		meta.LocalizedCredits = textLocale != ""
		meta.ScrapedSeasons = append(meta.ScrapedSeasons, scraped...)
		slices.Sort(meta.ScrapedSeasons)
		meta.ScrapedSeasons = slices.Compact(meta.ScrapedSeasons)
		if manual {
			meta.ManualMatch = true
			meta.ManualProvider = matches[0].provider.ID()
			meta.ManualExternalID = matches[0].request.ExternalID
			meta.ScrapeEditedAt = time.Now().UnixMicro()
		}
		item.MetadataJSON = EncodeMediaMetadata(meta)
		item.ExternalIDsJSON, item.ScrapeLocked = string(raw), lock
		if !target.indexed || target.catalog == nil {
			item.scrapePending = seasonErr != nil
		}
		if len(details) > 0 {
			chooseEpisodeText := func(old, incoming string) string {
				if replace {
					return firstText(incoming, old)
				}
				if localSidecar {
					return firstText(old, incoming)
				}
				if strings.TrimSpace(old) == "" {
					return strings.TrimSpace(incoming)
				}
				return LocalizedText(textLocale, old, strings.TrimSpace(incoming))
			}
			for i, ep := range existingEps {
				data, ok := details[episodeKey{ep.SeasonNum, ep.EpisodeNum}]
				if !ok {
					continue
				}
				ep.Title = chooseEpisodeText(ep.Title, data.Title)
				ep.Overview = chooseEpisodeText(ep.Overview, data.Overview)
				ep.StillKey = chooseArtwork(ep.StillKey, data.StillURL)
				ep.AirDate = choose(ep.AirDate, data.AirDate)
				if data.RuntimeSec > 0 && (manual || ep.RuntimeSec == 0) {
					ep.RuntimeSec = data.RuntimeSec
				}
				existingEps[i] = ep
			}
		}
		return item, existingEps
	}, seasonErr
}

func normalizeMediaRating(r MediaRating) (MediaRating, bool) {
	r.Source = strings.ToLower(strings.TrimSpace(r.Source))
	if r.Source == "" || r.Value <= 0 {
		return MediaRating{}, false
	}
	if r.Scale <= 0 {
		r.Scale = 10
	}
	if r.Value > r.Scale {
		return MediaRating{}, false
	}
	if r.Votes < 0 {
		r.Votes = 0
	}
	r.Label = strings.TrimSpace(r.Label)
	return r, true
}

func upsertMediaRating(list []MediaRating, incoming MediaRating, overwrite bool) []MediaRating {
	for i := range list {
		if strings.EqualFold(list[i].Source, incoming.Source) {
			if overwrite || list[i].Value <= 0 {
				list[i] = incoming
			} else if list[i].Votes == 0 && incoming.Votes > 0 {
				list[i].Votes = incoming.Votes
			}
			return list
		}
	}
	return append(list, incoming)
}

func mergeMediaRatings(existing, incoming []MediaRating, replace bool) []MediaRating {
	if replace {
		if len(incoming) == 0 {
			return existing
		}
		out := make([]MediaRating, 0, len(incoming))
		for _, r := range incoming {
			if norm, ok := normalizeMediaRating(r); ok {
				out = upsertMediaRating(out, norm, true)
			}
		}
		return out
	}
	out := slices.Clone(existing)
	for _, r := range incoming {
		if norm, ok := normalizeMediaRating(r); ok {
			out = upsertMediaRating(out, norm, false)
		}
	}
	return out
}

var genericSeasonTitlePattern = regexp.MustCompile(`(?i)^(?:season\s*0*\d+|series\s*0*\d+|s0*\d+|specials?|第\s*[0-9零〇一二两兩三四五六七八九十百千]+\s*[季期部]|特别篇|特別篇|シーズン\s*\d+|시즌\s*\d+)$`)

// IsGenericSeasonTitle reports whether a season title is merely a generic label
// such as "Season 2" or "第 2 季" rather than a distinct subtitle or arc name.
func IsGenericSeasonTitle(title string, season int) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return true
	}
	if genericSeasonTitlePattern.MatchString(trimmed) {
		return true
	}
	if season > 0 && trimmed == strconv.Itoa(season) {
		return true
	}
	return false
}

func chooseSeasonTitle(existing, incoming string, season int) string {
	existing = strings.TrimSpace(existing)
	incoming = strings.TrimSpace(incoming)
	if incoming == "" {
		return existing
	}
	if existing == "" {
		return incoming
	}
	if IsGenericSeasonTitle(existing, season) && !IsGenericSeasonTitle(incoming, season) {
		return incoming
	}
	return existing
}

func mergeScrapeDetailIntoSeason(sm *SeasonMetadata, ids map[string]string, providerID string, d ScrapeDetail, airDate, locale string) {
	sm.Title = chooseSeasonTitle(sm.Title, d.Title, sm.Number)
	if !IsGenericSeasonTitle(d.Title, sm.Number) {
		sm.Title = LocalizedText(locale, sm.Title, d.Title)
	}
	sm.OriginalTitle = chooseSeasonTitle(sm.OriginalTitle, d.OriginalTitle, sm.Number)
	sm.Overview = LocalizedText(locale, sm.Overview, d.Overview)
	sm.PosterURL = firstText(sm.PosterURL, d.PosterURL)
	sm.BackdropURL = firstText(sm.BackdropURL, d.BackdropURL)
	sm.AirDate = firstText(sm.AirDate, airDate)
	if sm.Year == 0 {
		if d.Year > 0 {
			sm.Year = d.Year
		} else if sm.AirDate != "" {
			sm.Year = metadataYear(sm.AirDate)
		}
	}
	sm.Status = firstText(sm.Status, d.Status)
	sm.Genres = LocalizedLabels(locale, sm.Genres, d.Genres)
	if len(sm.Countries) == 0 && len(d.Countries) > 0 {
		sm.Countries = slices.Clone(d.Countries)
	}
	if sm.RuntimeSec <= 0 && d.RuntimeSec > 0 {
		sm.RuntimeSec = d.RuntimeSec
	}
	sm.Directors = LocalizedCreditNames(locale, sm.Directors, d.Directors)
	sm.Cast = LocalizedCreditNames(locale, sm.Cast, d.Cast)
	if len(d.CastMembers) > 0 {
		sm.CastMembers = mergeLocalizedCastMembers(locale, sm.CastMembers, d.CastMembers)
	}
	sm.LocalizedCredits = locale != ""
	if sm.Rating == 0 && d.Rating > 0 && d.Rating <= 10 {
		sm.Rating = d.Rating
	}
	pid := strings.ToLower(strings.TrimSpace(providerID))
	if len(d.Ratings) > 0 {
		for _, r := range d.Ratings {
			if norm, ok := normalizeMediaRating(r); ok {
				sm.Ratings = upsertMediaRating(sm.Ratings, norm, false)
			}
		}
	} else if d.Rating > 0 && d.Rating <= 10 && pid != "" {
		sm.Ratings = upsertMediaRating(sm.Ratings, MediaRating{
			Source: pid,
			Value:  d.Rating,
			Scale:  10,
		}, false)
	}
	for k, v := range d.ExternalIDs {
		if v != "" && ids[k] == "" {
			ids[k] = v
		}
	}
}

func seasonMetadataHasContent(sm SeasonMetadata) bool {
	return sm.Title != "" || sm.OriginalTitle != "" || sm.Year > 0 || sm.AirDate != "" ||
		sm.Overview != "" || sm.PosterURL != "" || sm.BackdropURL != "" ||
		sm.Rating > 0 || len(sm.Ratings) > 0 || len(sm.Genres) > 0 || sm.Status != "" ||
		len(sm.Countries) > 0 || sm.RuntimeSec > 0 || len(sm.Directors) > 0 ||
		len(sm.Cast) > 0 || len(sm.CastMembers) > 0 || len(sm.ExternalIDs) > 0
}

func mergeSeasonMetadata(existing, incoming SeasonMetadata, chooseArtwork func(old, incoming string) string, locale string) SeasonMetadata {
	out := existing
	if out.Number == 0 {
		out.Number = incoming.Number
	}
	out.Title = chooseSeasonTitle(out.Title, incoming.Title, out.Number)
	if !IsGenericSeasonTitle(incoming.Title, out.Number) {
		out.Title = LocalizedText(locale, out.Title, incoming.Title)
	}
	out.OriginalTitle = chooseSeasonTitle(out.OriginalTitle, incoming.OriginalTitle, out.Number)
	out.Overview = firstText(out.Overview, incoming.Overview)
	out.PosterURL = chooseArtwork(out.PosterURL, incoming.PosterURL)
	out.BackdropURL = chooseArtwork(out.BackdropURL, incoming.BackdropURL)
	out.AirDate = firstText(out.AirDate, incoming.AirDate)
	if out.Year == 0 {
		out.Year = incoming.Year
	}
	out.Status = firstText(out.Status, incoming.Status)
	if len(out.Genres) == 0 && len(incoming.Genres) > 0 {
		out.Genres = slices.Clone(incoming.Genres)
	}
	if len(out.Countries) == 0 && len(incoming.Countries) > 0 {
		out.Countries = slices.Clone(incoming.Countries)
	}
	if out.RuntimeSec <= 0 && incoming.RuntimeSec > 0 {
		out.RuntimeSec = incoming.RuntimeSec
	}
	out.Directors = LocalizedCreditNames(locale, out.Directors, incoming.Directors)
	out.Cast = LocalizedCreditNames(locale, out.Cast, incoming.Cast)
	if len(incoming.CastMembers) > 0 {
		out.CastMembers = mergeLocalizedCastMembers(locale, out.CastMembers, incoming.CastMembers)
	}
	out.LocalizedCredits = out.LocalizedCredits || incoming.LocalizedCredits
	if out.Rating == 0 && incoming.Rating > 0 {
		out.Rating = incoming.Rating
	}
	out.Ratings = mergeMediaRatings(out.Ratings, incoming.Ratings, false)
	if len(incoming.ExternalIDs) > 0 {
		mergedIDs := maps.Clone(out.ExternalIDs)
		if mergedIDs == nil {
			mergedIDs = make(map[string]string, len(incoming.ExternalIDs))
		}
		for k, v := range incoming.ExternalIDs {
			if v != "" && mergedIDs[k] == "" {
				mergedIDs[k] = v
			}
		}
		out.ExternalIDs = mergedIDs
	}
	return out
}
