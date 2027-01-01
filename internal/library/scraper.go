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
	for _, id := range []string{DoubanID, OMDbID, BangumiID, TVmazeID, ITunesID} {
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
	searched := make(map[string]map[string]bool)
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
			searchTitles := []string{scrapeTitle(item)}
			var localizedID string
			addSearchTitle := func(t string) {
				t = strings.TrimSpace(t)
				if t == "" {
					return
				}
				for _, prev := range searchTitles {
					if strings.EqualFold(prev, t) {
						return
					}
				}
				searchTitles = append(searchTitles, t)
			}
			addSearchTitle(item.OriginalTitle)
			for _, m := range matches {
				addSearchTitle(m.detail.OriginalTitle)
				addSearchTitle(m.detail.Title)
			}
			score = 0
			for _, st := range searchTitles {
				if err := q.wait(ctx, p.ID()); err != nil {
					return err
				}
				query := ScrapeQuery{Kind: item.Kind, Title: st, Year: item.Year, Language: q.language()}
				markSearched(searched, p.ID(), st)
				candidates, err := p.Search(ctx, query)
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					providerErr = errors.Join(providerErr, fmt.Errorf("%s search: %w", p.ID(), err))
					break
				}
				// Some catalogs return only a translated title in search.
				// Inspect at most one same-year detail; a year alone is never a match.
				if localizedID == "" && len(candidates) > 0 && item.Year > 0 && item.Kind == "movie" {
					top := candidates[0]
					if top.Year == item.Year && top.OriginalTitle == "" && hasCJK(top.Title) != hasCJK(st) &&
						DecodeMediaMetadata(item.MetadataJSON).PluginLibrary != nil {
						localizedID = top.ExternalID
					}
				}
				candID, candScore := bestCandidate(candidates, searchTitles, item.Year)
				if candScore > score || (candScore == score && candScore > 0 && (external == "" || candID < external)) {
					external, score = candID, candScore
				}
				if score >= 70 {
					break
				}
			}
			if score < 70 {
				if localizedID != "" {
					match, err := q.detail(ctx, p, item.Kind, localizedID, 0)
					if err != nil {
						providerErr = errors.Join(providerErr, err)
					} else if match.detail.Year == item.Year && samePluginMovieTitle(match.detail.OriginalTitle, searchTitles) {
						match.score = 115
						matches = append(matches, match)
					}
				}
				continue
			}
		}
		match, err := q.detail(ctx, p, item.Kind, external, score)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			providerErr = errors.Join(providerErr, fmt.Errorf("%s detail: %w", p.ID(), err))
			continue
		}
		matches = append(matches, match)
	}
	if len(matches) == 0 {
		if providerErr != nil || !supported {
			return providerErr
		}
		_, err := q.db.db.ExecuteTables(ctx, CatalogItems, `UPDATE media_items SET scrape_pending=0
			WHERE id=? AND updated_at=? AND scrape_locked=0`, item.ID, timeValue(item.UpdatedAt))
		return err
	}
	extra, err := q.enrichMatches(ctx, item, matches, ids, searched, providers, ranks)
	if err != nil {
		return err
	}
	matches = append(matches, extra...)
	slices.SortStableFunc(matches, func(a, b scrapeMatch) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(ranks[a.provider.ID()], ranks[b.provider.ID()]))
	})
	return errors.Join(q.save(ctx, item, matches, false, false), providerErr)
}

func markSearched(searched map[string]map[string]bool, providerID, title string) {
	key := normalizedText(title, false)
	if key == "" {
		return
	}
	if searched[providerID] == nil {
		searched[providerID] = make(map[string]bool)
	}
	searched[providerID][key] = true
}

func alreadySearched(searched map[string]map[string]bool, providerID, title string) bool {
	key := normalizedText(title, false)
	return key == "" || searched[providerID][key]
}

func bestCandidate(candidates []ScrapeCandidate, titles []string, year int) (string, int) {
	var external string
	score := 0
	for _, candidate := range candidates {
		if candidate.ExternalID == "" {
			continue
		}
		rank := 0
		for _, title := range titles {
			if strings.TrimSpace(title) == "" {
				continue
			}
			rank = max(rank, candidateScore(ScrapeQuery{Title: title, Year: year}, candidate))
		}
		if rank > score || (rank == score && rank > 0 && (external == "" || candidate.ExternalID < external)) {
			external, score = candidate.ExternalID, rank
		}
	}
	return external, score
}

// enrichMatches queries remaining registered providers using external IDs and
// alternate titles discovered from existing matches (hybrid scraping).
// Secondary provider failures are best-effort unless the context is cancelled.
func (q *ScrapeQueue) enrichMatches(
	ctx context.Context,
	item MediaItem,
	base []scrapeMatch,
	initialIDs map[string]string,
	searched map[string]map[string]bool,
	providers []ScraperProvider,
	ranks map[string]int,
) ([]scrapeMatch, error) {
	if len(base) == 0 {
		return nil, nil
	}
	matched := make(map[string]bool, len(base))
	knownIDs := make(map[string]string, len(initialIDs)+len(base)*2)
	for k, v := range initialIDs {
		if v != "" {
			knownIDs[k] = v
		}
	}
	var titles []string
	seenTitle := make(map[string]bool)
	addTitle := func(raw string) {
		raw = strings.TrimSpace(raw)
		key := normalizedText(raw, false)
		if key == "" || seenTitle[key] {
			return
		}
		seenTitle[key] = true
		titles = append(titles, raw)
	}
	year := 0
	for _, m := range base {
		matched[m.provider.ID()] = true
		if ext := firstText(m.detail.ExternalID, m.request.ExternalID); ext != "" {
			knownIDs[m.provider.ID()] = ext
		}
		for k, v := range m.detail.ExternalIDs {
			if v != "" && knownIDs[k] == "" {
				knownIDs[k] = v
			}
		}
		addTitle(m.detail.OriginalTitle)
		addTitle(m.detail.Title)
		if year == 0 && m.detail.Year > 0 {
			year = m.detail.Year
		}
	}
	addTitle(item.OriginalTitle)
	addTitle(item.Title)
	if year == 0 {
		year = item.Year
	}

	var extra []scrapeMatch
	lang := q.language()
	lastLookupSig := make(map[string]string)
	for {
		progressed := false
		idSig := externalIDsSignature(knownIDs)
		for _, p := range providers {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if matched[p.ID()] || !slices.Contains(p.Kinds(), item.Kind) {
				continue
			}
			external, score := knownIDs[p.ID()], 900
			if idOnly, ok := p.(interface{ acceptsExternalID(string) bool }); ok && !idOnly.acceptsExternalID(external) {
				continue
			}
			if external == "" && idSig != "" && lastLookupSig[p.ID()] != idSig {
				if lookup, ok := p.(ExternalIDLookup); ok {
					lastLookupSig[p.ID()] = idSig
					if err := q.wait(ctx, p.ID()); err != nil {
						return nil, err
					}
					found, err := lookup.LookupExternalID(ctx, item.Kind, knownIDs, lang)
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					if err == nil && found != "" {
						external, score = found, 850
					}
				}
			}
			if external == "" {
				score = 0
				for _, title := range titles {
					if alreadySearched(searched, p.ID(), title) {
						continue
					}
					if err := q.wait(ctx, p.ID()); err != nil {
						return nil, err
					}
					markSearched(searched, p.ID(), title)
					candidates, err := p.Search(ctx, ScrapeQuery{Kind: item.Kind, Title: title, Year: year, Language: lang})
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					if err != nil {
						continue
					}
					candID, candScore := bestCandidate(candidates, titles, year)
					if candScore > score || (candScore == score && candScore > 0 && (external == "" || candID < external)) {
						external, score = candID, candScore
					}
					if score >= 100 {
						break
					}
				}
				if score < 70 {
					continue
				}
			}
			match, err := q.detail(ctx, p, item.Kind, external, score)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				continue
			}
			matched[p.ID()] = true
			prevIDCount, prevTitleCount := len(knownIDs), len(titles)
			if ext := firstText(match.detail.ExternalID, match.request.ExternalID); ext != "" {
				knownIDs[p.ID()] = ext
			}
			for k, v := range match.detail.ExternalIDs {
				if v != "" && knownIDs[k] == "" {
					knownIDs[k] = v
				}
			}
			addTitle(match.detail.OriginalTitle)
			addTitle(match.detail.Title)
			if year == 0 && match.detail.Year > 0 {
				year = match.detail.Year
			}
			if len(knownIDs) > prevIDCount || len(titles) > prevTitleCount {
				progressed = true
			}
			extra = append(extra, match)
		}
		if !progressed {
			break
		}
	}
	slices.SortStableFunc(extra, func(a, b scrapeMatch) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(ranks[a.provider.ID()], ranks[b.provider.ID()]))
	})
	return extra, nil
}

func externalIDsSignature(ids map[string]string) string {
	if len(ids) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(ids))
	var b strings.Builder
	for _, k := range keys {
		if v := strings.TrimSpace(ids[k]); v != "" {
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(v)
			b.WriteByte(';')
		}
	}
	return b.String()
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
		providers, ranks := q.orderedProviders()
		extra, err := q.enrichMatches(ctx, item, []scrapeMatch{match}, nil, make(map[string]map[string]bool), providers, ranks)
		if err != nil {
			return err
		}
		all := make([]scrapeMatch, 0, 1+len(extra))
		all = append(all, match)
		all = append(all, extra...)
		return q.save(ctx, item, all, true, lock)
	})
}

func (q *ScrapeQueue) save(ctx context.Context, before MediaItem, matches []scrapeMatch, manual, lock bool) error {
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
		merged.Status = firstText(merged.Status, d.Status)
		merged.Tagline = firstText(merged.Tagline, d.Tagline)
		if len(merged.Genres) == 0 && len(d.Genres) > 0 {
			merged.Genres = slices.Clone(d.Genres)
		}
		if len(merged.Countries) == 0 && len(d.Countries) > 0 {
			merged.Countries = slices.Clone(d.Countries)
		}
		if merged.RuntimeSec <= 0 && d.RuntimeSec > 0 {
			merged.RuntimeSec = d.RuntimeSec
		}
		if len(merged.Directors) == 0 && len(d.Directors) > 0 {
			merged.Directors = slices.Clone(d.Directors)
		}
		if len(merged.Cast) == 0 && len(d.Cast) > 0 {
			merged.Cast = slices.Clone(d.Cast)
		}
		if len(merged.CastMembers) == 0 && len(d.CastMembers) > 0 {
			merged.CastMembers = slices.Clone(d.CastMembers)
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
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	type episodeKey struct{ season, number int }
	details := make(map[episodeKey]ScrapeEpisode)
	seasonDetails := make(map[int]SeasonMetadata)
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
			var curSeasonErr error
			gotSeason := false
			sm := SeasonMetadata{Number: season}
			var datedStills map[string]string
			seasonIDs := make(map[string]string)
			for _, match := range matches {
				if err := q.wait(ctx, match.provider.ID()); err != nil {
					return err
				}
				var (
					rows        []ScrapeEpisode
					seasonMeta  ScrapeDetail
					seasonAirDt string
					err         error
				)
				if sdp, ok := match.provider.(SeasonDetailProvider); ok {
					var sc ScrapeSeason
					sc, err = sdp.GetSeasonDetail(ctx, SeasonRequest{match.request, season})
					if err == nil && len(sc.StillsByAirDate) != 0 {
						datedStills = sc.StillsByAirDate
					}
					rows, seasonMeta, seasonAirDt = sc.Episodes, sc.Detail, strings.TrimSpace(sc.AirDate)
				} else {
					rows, err = match.provider.GetSeason(ctx, SeasonRequest{match.request, season})
				}
				if err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						curSeasonErr = errors.Join(curSeasonErr, err)
					}
					continue
				}
				if len(rows) > 0 || seasonMeta.Title != "" || seasonMeta.Overview != "" || seasonMeta.PosterURL != "" || seasonMeta.Rating > 0 {
					gotSeason = true
				}
				mergeScrapeDetailIntoSeason(&sm, seasonIDs, match.provider.ID(), seasonMeta, seasonAirDt)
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
			if !gotSeason && curSeasonErr != nil {
				seasonErr = errors.Join(seasonErr, curSeasonErr)
			}
		}
	}
	err = q.db.db.TransactionFuncTablesDynamic(ctx, func(tx *sqlite.Tx) (CatalogMask, error) {
		item, err := txGet(tx, items, "WHERE id=?", before.ID)
		if err != nil {
			return 0, err
		}
		if !manual && (item.ScrapeLocked || !item.UpdatedAt.Equal(before.UpdatedAt)) {
			return 0, nil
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
		if item.Overview == item.Title && merged.Overview != "" && DecodeMediaMetadata(item.MetadataJSON).PluginLibrary != nil {
			item.Overview = ""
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
		if merged.Year != 0 && (manual || item.Year == 0) {
			item.Year = merged.Year
		}
		if merged.Rating != 0 && (manual || item.Rating == 0) {
			item.Rating = merged.Rating
		}
		meta := DecodeMediaMetadata(item.MetadataJSON)
		// A manual match may rename the film. Keep the original catalog
		// identity so its other language and quality versions remain selectable.
		if manual && item.Kind == "movie" && meta.PluginLibrary != nil && meta.PluginTitle == "" {
			meta.PluginTitle, meta.PluginYear = before.Title, before.Year
		}
		chooseSlice := func(old, incoming []string) []string {
			if manual {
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
		meta.Genres = chooseSlice(meta.Genres, merged.Genres)
		meta.Status = choose(meta.Status, merged.Status)
		meta.Countries = chooseSlice(meta.Countries, merged.Countries)
		if merged.RuntimeSec > 0 && (manual || meta.RuntimeSec <= 0) {
			meta.RuntimeSec = merged.RuntimeSec
		}
		meta.Directors = chooseSlice(meta.Directors, merged.Directors)
		meta.Cast = chooseSlice(meta.Cast, merged.Cast)
		if manual {
			if len(merged.CastMembers) > 0 {
				meta.CastMembers = slices.Clone(merged.CastMembers)
			}
		} else if len(meta.CastMembers) == 0 && len(merged.CastMembers) > 0 {
			meta.CastMembers = slices.Clone(merged.CastMembers)
		}
		meta.Tagline = choose(meta.Tagline, merged.Tagline)
		meta.Ratings = mergeMediaRatings(meta.Ratings, merged.Ratings, manual)
		if len(seasonDetails) > 0 {
			if manual || len(meta.Seasons) == 0 {
				meta.Seasons = seasonDetails
			} else {
				mergedSeasons := maps.Clone(meta.Seasons)
				for sn, incoming := range seasonDetails {
					mergedSeasons[sn] = mergeSeasonMetadata(mergedSeasons[sn], incoming, chooseArtwork)
				}
				meta.Seasons = mergedSeasons
			}
		}
		item.MetadataJSON = EncodeMediaMetadata(meta)
		item.ExternalIDsJSON, item.ScrapeLocked, item.UpdatedAt = string(raw), lock, time.Now()
		item.scrapePending = seasonErr != nil
		if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
			return 0, err
		}
		touched := CatalogItems
		if len(details) > 0 {
			preferCJK := isCJKLanguage(q.language())
			chooseEpisodeText := func(old, incoming string) string {
				if manual {
					return firstText(incoming, old)
				}
				if strings.TrimSpace(old) == "" {
					return strings.TrimSpace(incoming)
				}
				if preferCJK && strings.TrimSpace(incoming) != "" && hasCJK(incoming) && !hasCJK(old) {
					return strings.TrimSpace(incoming)
				}
				return old
			}
			existingEps, err := txList(tx, episodes, "WHERE series_id=?", item.ID)
			if err != nil {
				return 0, err
			}
			byKey := make(map[episodeKey]Episode, len(existingEps))
			for _, ep := range existingEps {
				byKey[episodeKey{ep.SeasonNum, ep.EpisodeNum}] = ep
			}
			const updateEpisodeMetaSQL = "UPDATE episodes SET title=?,overview=?,still_key=?,runtime_sec=?,air_date=? WHERE id=?"
			for key, data := range details {
				ep, ok := byKey[key]
				if !ok {
					continue
				}
				previous := ep
				ep.Title = chooseEpisodeText(ep.Title, data.Title)
				ep.Overview = chooseEpisodeText(ep.Overview, data.Overview)
				ep.StillKey = chooseArtwork(ep.StillKey, data.StillURL)
				ep.AirDate = choose(ep.AirDate, data.AirDate)
				if data.RuntimeSec > 0 && (manual || ep.RuntimeSec == 0) {
					ep.RuntimeSec = data.RuntimeSec
				}
				if ep == previous {
					continue
				}
				if _, err := tx.Execute(updateEpisodeMetaSQL, ep.Title, ep.Overview, ep.StillKey, ep.RuntimeSec, ep.AirDate, ep.ID); err != nil {
					return 0, err
				}
				touched |= CatalogEpisodes
			}
		}
		return touched, nil
	})
	return errors.Join(err, seasonErr)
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

func isCJKLanguage(lang string) bool {
	lower := strings.ToLower(strings.TrimSpace(lang))
	return strings.HasPrefix(lower, "zh") || strings.HasPrefix(lower, "ja") || strings.HasPrefix(lower, "ko")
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

func mergeScrapeDetailIntoSeason(sm *SeasonMetadata, ids map[string]string, providerID string, d ScrapeDetail, airDate string) {
	sm.Title = chooseSeasonTitle(sm.Title, d.Title, sm.Number)
	sm.OriginalTitle = chooseSeasonTitle(sm.OriginalTitle, d.OriginalTitle, sm.Number)
	sm.Overview = firstText(sm.Overview, d.Overview)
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
	if len(sm.Genres) == 0 && len(d.Genres) > 0 {
		sm.Genres = slices.Clone(d.Genres)
	}
	if len(sm.Countries) == 0 && len(d.Countries) > 0 {
		sm.Countries = slices.Clone(d.Countries)
	}
	if sm.RuntimeSec <= 0 && d.RuntimeSec > 0 {
		sm.RuntimeSec = d.RuntimeSec
	}
	if len(sm.Directors) == 0 && len(d.Directors) > 0 {
		sm.Directors = slices.Clone(d.Directors)
	}
	if len(sm.Cast) == 0 && len(d.Cast) > 0 {
		sm.Cast = slices.Clone(d.Cast)
	}
	if len(sm.CastMembers) == 0 && len(d.CastMembers) > 0 {
		sm.CastMembers = slices.Clone(d.CastMembers)
	}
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

func mergeSeasonMetadata(existing, incoming SeasonMetadata, chooseArtwork func(old, incoming string) string) SeasonMetadata {
	out := existing
	if out.Number == 0 {
		out.Number = incoming.Number
	}
	out.Title = chooseSeasonTitle(out.Title, incoming.Title, out.Number)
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
	if len(out.Directors) == 0 && len(incoming.Directors) > 0 {
		out.Directors = slices.Clone(incoming.Directors)
	}
	if len(out.Cast) == 0 && len(incoming.Cast) > 0 {
		out.Cast = slices.Clone(incoming.Cast)
	}
	if len(out.CastMembers) == 0 && len(incoming.CastMembers) > 0 {
		out.CastMembers = slices.Clone(incoming.CastMembers)
	}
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
