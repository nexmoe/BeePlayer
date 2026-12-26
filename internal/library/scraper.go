package library

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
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
	BackdropURL string            `json:"backdropUrl,omitempty"`
	ExternalIDs map[string]string `json:"externalIds,omitempty"`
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

type ScraperProvider interface {
	ID() string
	Name() string
	Kinds() []string
	Search(context.Context, ScrapeQuery) ([]ScrapeCandidate, error)
	GetDetail(context.Context, DetailRequest) (ScrapeDetail, error)
	GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error)
}

type ScraperRegistry struct {
	mu        sync.RWMutex
	providers map[string]ScraperProvider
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
	return nil
}

func (r *ScraperRegistry) UnregisterProvider(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.providers, id)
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
	// Priority orders providers after TMDB. Unlisted providers use the default order.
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

// OrderedProviders returns the active providers in the order used for scraping.
func (q *ScrapeQueue) OrderedProviders() []ScraperProvider {
	providers, _ := q.orderedProviders()
	return providers
}

func (q *ScrapeQueue) orderedProviders() ([]ScraperProvider, map[string]int) {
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
	appendProvider(TMDBID)
	for _, id := range priority {
		appendProvider(strings.TrimSpace(id))
	}
	for _, id := range []string{BangumiID, TVmazeID, ITunesID} {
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
	if delay := time.Until(gate.last.Add(q.options.Interval)); delay > 0 {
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
	providers, ranks := q.orderedProviders()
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
	provider ScraperProvider
	request  DetailRequest
	detail   ScrapeDetail
	score    int
}

func (q *ScrapeQueue) scrape(ctx context.Context, item MediaItem) error {
	if item.ScrapeLocked {
		return nil
	}
	ids := decodeExternalIDs(item.ExternalIDsJSON)
	var matches []scrapeMatch
	var providerErr error
	supported := false
	providers, ranks := q.orderedProviders()
	for _, p := range providers {
		if !slices.Contains(p.Kinds(), item.Kind) {
			continue
		}
		supported = true
		external, score := ids[p.ID()], 1000
		if idOnly, ok := p.(interface{ acceptsExternalID(string) bool }); ok && !idOnly.acceptsExternalID(external) {
			continue
		}
		if external == "" {
			if err := q.wait(ctx, p.ID()); err != nil {
				return err
			}
			query := ScrapeQuery{Kind: item.Kind, Title: item.Title, Year: item.Year, Language: q.language()}
			candidates, err := p.Search(ctx, query)
			if err != nil {
				providerErr = errors.Join(providerErr, fmt.Errorf("%s search: %w", p.ID(), err))
				continue
			}
			score = 0
			for _, candidate := range candidates {
				rank := max(candidateScore(query, candidate), candidateScore(ScrapeQuery{Title: item.OriginalTitle, Year: item.Year}, candidate))
				if candidate.ExternalID != "" && (rank > score || rank == score && candidate.ExternalID < external) {
					external, score = candidate.ExternalID, rank
				}
			}
			if score < 70 {
				continue
			}
		}
		match, err := q.detail(ctx, p, item.Kind, external, score)
		if err != nil {
			providerErr = errors.Join(providerErr, fmt.Errorf("%s detail: %w", p.ID(), err))
			continue
		}
		matches = append(matches, match)
	}
	if len(matches) == 0 {
		if providerErr != nil || !supported {
			return providerErr
		}
		_, err := q.db.db.Execute(ctx, `UPDATE media_items SET scrape_pending=0
			WHERE id=? AND updated_at=? AND scrape_locked=0`, item.ID, timeValue(item.UpdatedAt))
		return err
	}
	slices.SortStableFunc(matches, func(a, b scrapeMatch) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(ranks[a.provider.ID()], ranks[b.provider.ID()]))
	})
	return errors.Join(q.save(ctx, item, matches, false, false, providerErr != nil), providerErr)
}

func (q *ScrapeQueue) detail(ctx context.Context, p ScraperProvider, kind, external string, score int) (scrapeMatch, error) {
	request := DetailRequest{Kind: kind, ExternalID: external, Language: q.language()}
	if err := q.wait(ctx, p.ID()); err != nil {
		return scrapeMatch{}, err
	}
	detail, err := p.GetDetail(ctx, request)
	return scrapeMatch{p, request, detail, score}, err
}

// Rematch explicitly replaces the selected metadata match and optionally locks
// future automatic updates. Local sidecar artwork keeps precedence.
func (q *ScrapeQueue) Rematch(ctx context.Context, itemID, providerID, externalID string, lock bool) error {
	if q == nil || q.db == nil || q.registry == nil || externalID == "" {
		return fs.ErrInvalid
	}
	return q.withSlot(ctx, func() error {
		item, err := q.db.GetMediaItem(ctx, itemID)
		if err != nil {
			return err
		}
		p, ok := q.registry.Get(providerID)
		if !ok || !slices.Contains(p.Kinds(), item.Kind) {
			return fs.ErrInvalid
		}
		match, err := q.detail(ctx, p, item.Kind, externalID, 1000)
		if err != nil {
			return err
		}
		return q.save(ctx, item, []scrapeMatch{match}, true, lock, false)
	})
}

func (q *ScrapeQueue) save(ctx context.Context, before MediaItem, matches []scrapeMatch, manual, lock, retry bool) error {
	ids := decodeExternalIDs(before.ExternalIDsJSON)
	if manual {
		clear(ids)
	}
	var merged ScrapeDetail
	for _, match := range matches {
		d := match.detail
		merged.Title = firstText(merged.Title, d.Title)
		merged.OriginalTitle = firstText(merged.OriginalTitle, d.OriginalTitle)
		merged.Overview = firstText(merged.Overview, d.Overview)
		merged.Creator = firstText(merged.Creator, d.Creator)
		merged.Platform = firstText(merged.Platform, d.Platform)
		merged.PosterURL = firstText(merged.PosterURL, d.PosterURL)
		merged.BackdropURL = firstText(merged.BackdropURL, d.BackdropURL)
		if merged.Year == 0 {
			merged.Year = d.Year
		}
		if merged.Rating == 0 && d.Rating >= 0 && d.Rating <= 10 {
			merged.Rating = d.Rating
		}
		ids[match.provider.ID()] = firstText(d.ExternalID, match.request.ExternalID)
		for key, id := range d.ExternalIDs {
			if ids[key] == "" {
				ids[key] = id
			}
		}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	type episodeKey struct{ season, number int }
	details := make(map[episodeKey]ScrapeEpisode)
	var seasonErr error
	if before.Kind == "series" {
		indexed, err := q.db.ListEpisodes(ctx, before.ID)
		if err != nil {
			return err
		}
		seasons := make(map[int]bool)
		for _, ep := range indexed {
			seasons[ep.SeasonNum] = true
		}
		for _, season := range slices.Sorted(maps.Keys(seasons)) {
			for _, match := range matches {
				if err := q.wait(ctx, match.provider.ID()); err != nil {
					return err
				}
				rows, err := match.provider.GetSeason(ctx, SeasonRequest{match.request, season})
				if err != nil {
					seasonErr = errors.Join(seasonErr, err)
					continue
				}
				for _, row := range rows {
					key := episodeKey{season, row.Episode}
					current := details[key]
					current.Title = firstText(current.Title, row.Title)
					current.Overview = firstText(current.Overview, row.Overview)
					current.StillURL = firstText(current.StillURL, row.StillURL)
					current.AirDate = firstText(current.AirDate, row.AirDate)
					if current.RuntimeSec == 0 {
						current.RuntimeSec = row.RuntimeSec
					}
					details[key] = current
				}
			}
		}
	}
	err = q.db.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		item, err := txGet(tx, items, "WHERE id=?", before.ID)
		if err != nil {
			return err
		}
		if !manual && (item.ScrapeLocked || !item.UpdatedAt.Equal(before.UpdatedAt)) {
			return nil
		}
		choose := func(old, incoming string) string {
			if manual {
				return firstText(incoming, old)
			}
			return firstText(old, incoming)
		}
		// The scanner's title is a filename fallback until a match is found.
		// A title supplied by an NFO takes precedence over remote metadata.
		if manual || !item.LocalTitle {
			item.Title = firstText(merged.Title, item.Title)
			item.SortTitle = item.Title
			if manual {
				item.LocalTitle = false
			}
		}
		item.OriginalTitle = choose(item.OriginalTitle, merged.OriginalTitle)
		item.Overview = choose(item.Overview, merged.Overview)
		item.Creator = choose(item.Creator, merged.Creator)
		item.Platform = choose(item.Platform, merged.Platform)
		item.SourceURL = choose(item.SourceURL, canonicalWebVideoURL(merged.Platform, ids[merged.Platform]))
		chooseArtwork := func(old, incoming string) string {
			switch {
			case strings.HasPrefix(old, "vfs:"):
				return old
			case strings.HasPrefix(old, "frame:"):
				return firstText(incoming, old)
			}
			return choose(old, incoming)
		}
		item.PosterKey = chooseArtwork(item.PosterKey, merged.PosterURL)
		item.BackdropKey = chooseArtwork(item.BackdropKey, merged.BackdropURL)
		if merged.Year != 0 && (manual || item.Year == 0) {
			item.Year = merged.Year
		}
		if merged.Rating != 0 && (manual || item.Rating == 0) {
			item.Rating = merged.Rating
		}
		item.ExternalIDsJSON, item.ScrapeLocked, item.UpdatedAt = string(raw), lock, time.Now()
		item.scrapePending = retry || seasonErr != nil
		if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
			return err
		}
		for key, data := range details {
			ep, err := txGet(tx, episodes, "WHERE series_id=? AND season_num=? AND episode_num=?", item.ID, key.season, key.number)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			ep.Title = choose(ep.Title, data.Title)
			ep.Overview = choose(ep.Overview, data.Overview)
			ep.StillKey = chooseArtwork(ep.StillKey, data.StillURL)
			ep.AirDate = choose(ep.AirDate, data.AirDate)
			if data.RuntimeSec > 0 && (manual || ep.RuntimeSec == 0) {
				ep.RuntimeSec = data.RuntimeSec
			}
			if _, err := tx.Execute(episodes.upsert(), episodes.values(ep)...); err != nil {
				return err
			}
		}
		return nil
	})
	return errors.Join(err, seasonErr)
}
