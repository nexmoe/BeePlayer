package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// Scrape results are shared by indexed and on-demand lookups. Only metadata
// requests go through this table. It contains no catalog routes, credentials,
// progress or user rows, and can be dropped without a library migration.
const scrapeCacheSchema = `CREATE TABLE IF NOT EXISTS scrape_cache (
	cache_key TEXT UNIQUE NOT NULL, saved_at INTEGER NOT NULL, payload TEXT NOT NULL
)`

const (
	ScrapeFreshness  = 12 * time.Hour
	maxScrapePayload = 256 << 10
	maxScrapeEntries = 1024
)

type refreshScrapeKey struct{}

type scrapeLoad struct {
	done      chan struct{}
	refreshed bool
}

// WithScrapeRefresh bypasses saved replies for an explicit re-match or retry.
// Successful results replace the old metadata. Failures leave it intact.
func WithScrapeRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshScrapeKey{}, true)
}

func (q *ScrapeQueue) saveScrape(ctx context.Context, key string, data []byte) {
	if q.db == nil || len(data) == 0 || len(data) > maxScrapePayload || ctx.Err() != nil {
		return
	}
	// This auxiliary write does not invalidate the immutable catalog index.
	// Use the rowid of the new insertion so trimming costs one range seek.
	_ = q.db.db.TransactionFuncTables(ctx, 0, func(tx *sqlite.Tx) error {
		if _, err := tx.Execute("INSERT OR REPLACE INTO scrape_cache VALUES (?,?,?)", key, time.Now().Unix(), string(data)); err != nil {
			return err
		}
		_, err := tx.Execute("DELETE FROM scrape_cache WHERE rowid <= last_insert_rowid() - ?", maxScrapeEntries)
		return err
	})
}

func (q *ScrapeQueue) loadScrape(ctx context.Context, key string, dst any) bool {
	if q.db == nil {
		return false
	}
	rows, err := q.db.reader().Query(ctx, "SELECT payload FROM scrape_cache WHERE cache_key=? AND saved_at>?", key, time.Now().Add(-ScrapeFreshness).Unix())
	return err == nil && len(rows.Values) == 1 && json.Unmarshal([]byte(readText(rows.Values[0][0])), dst) == nil
}

// Scope results by the backend that supplied them. metadataURL rejects
// credentials and query strings. API keys and authorization headers are
// deliberately excluded. Plugins can identify their manifest and version.
func (p *TMDB) ScrapeCacheScope() string {
	return p.base.String() + "\n" + p.image.String() + "\n" + p.language + "\nlogos-v1"
}
func (p *Douban) ScrapeCacheScope() string          { return p.base.String() + "\ncelebrities-v2" }
func (p *OMDb) ScrapeCacheScope() string            { return p.base.String() }
func (p *Bangumi) ScrapeCacheScope() string         { return p.api.base.String() }
func (p *ITunes) ScrapeCacheScope() string          { return p.api.base.String() }
func (p *TVmaze) ScrapeCacheScope() string          { return p.api.base.String() }
func (p *YouTubeScraper) ScrapeCacheScope() string  { return p.base.String() }
func (p *BilibiliScraper) ScrapeCacheScope() string { return p.base.String() }

// The key deliberately includes the operation and complete provider request
// (kind, language, year or external ID, and season). A search hit is only a
// candidate and must still pass the caller's matching policy on every read.
func scrapeRequest[T any](ctx context.Context, q *ScrapeQueue, provider ScraperProvider, op string, req any, load func() (T, error), persist func(T) (T, bool)) (T, error) {
	var zero T
	var scope string
	if scoped, ok := provider.(interface{ ScrapeCacheScope() string }); ok {
		scope = scoped.ScrapeCacheScope()
	}
	params, err := json.Marshal([]any{provider.ID(), fmt.Sprintf("%T", provider), scope, op, req})
	if err != nil {
		return zero, err
	}
	sum := sha256.Sum256(params)
	key := hex.EncodeToString(sum[:])
	refresh, _ := ctx.Value(refreshScrapeKey{}).(bool)
	// Concurrent readers wait for the same key. If the first caller leaves
	// early, another reader can populate it under its own context.
	var flight *scrapeLoad
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		q.mu.Lock()
		if pending := q.loading[key]; pending != nil {
			q.mu.Unlock()
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-pending.done:
				refresh = refresh && !pending.refreshed
				continue
			}
		}
		if q.loading == nil {
			q.loading = make(map[string]*scrapeLoad)
		}
		flight = &scrapeLoad{done: make(chan struct{})}
		q.loading[key] = flight
		q.mu.Unlock()
		defer func() {
			q.mu.Lock()
			delete(q.loading, key)
			close(flight.done)
			q.mu.Unlock()
		}()
		break
	}
	var cached T
	if !refresh && q.loadScrape(ctx, key, &cached) {
		return cached, nil
	}
	if err := q.wait(ctx, provider.ID()); err != nil {
		return zero, err
	}
	value, err := load()
	if err == nil && ctx.Err() == nil {
		if safe, ok := persist(value); ok {
			if data, err := json.Marshal(safe); err == nil {
				q.saveScrape(ctx, key, data)
				flight.refreshed = true
			}
		}
	}
	return value, err
}

// SearchProvider is used for automatic matches. Explicit rematch searches
// request live previews; an automatic match only needs IDs, titles and years.
func (q *ScrapeQueue) SearchProvider(ctx context.Context, p ScraperProvider, r ScrapeQuery) ([]ScrapeCandidate, error) {
	return scrapeRequest(ctx, q, p, "search", r, func() ([]ScrapeCandidate, error) { return p.Search(ctx, r) }, func(rows []ScrapeCandidate) ([]ScrapeCandidate, bool) {
		candidates := slices.Clone(rows)
		for i, c := range candidates {
			if c.ExternalID != "" && !publicSourceID.MatchString(c.ExternalID) {
				return nil, false
			}
			candidates[i].PosterURL, candidates[i].Overview = "", ""
		}
		return candidates, len(candidates) > 0
	})
}

func (q *ScrapeQueue) LookupProviderID(ctx context.Context, p ScraperProvider, kind string, ids map[string]string, language string) (string, error) {
	lookup, ok := p.(ExternalIDLookup)
	if !ok || len(ids) == 0 {
		return "", nil
	}
	return scrapeRequest(ctx, q, p, "lookup", []any{kind, ids, language}, func() (string, error) {
		return lookup.LookupExternalID(ctx, kind, maps.Clone(ids), language)
	}, func(id string) (string, bool) { return id, publicSourceID.MatchString(id) })
}

func (d ScrapeDetail) hasMetadata() bool {
	return d.Title != "" || d.OriginalTitle != "" || d.Overview != "" || d.PosterURL != "" || d.BackdropURL != "" || d.LogoURL != "" || len(d.StillURLs) > 0 || d.Rating > 0 || d.Year > 0 ||
		d.RuntimeSec > 0 || d.Creator != "" || d.Platform != "" || d.Status != "" || d.Tagline != "" || len(d.ExternalIDs)+len(d.CastMembers)+len(d.Genres)+len(d.Countries)+len(d.Directors)+len(d.Cast)+len(d.Ratings) > 0
}

func (q *ScrapeQueue) ProviderDetail(ctx context.Context, p ScraperProvider, r DetailRequest) (ScrapeDetail, error) {
	detail, err := scrapeRequest(ctx, q, p, "detail", r, func() (ScrapeDetail, error) {
		d, err := p.GetDetail(ctx, r)
		if err == nil && d.ExternalID != "" && d.ExternalID != r.ExternalID {
			return ScrapeDetail{}, fs.ErrInvalid
		}
		return d, err
	}, func(d ScrapeDetail) (ScrapeDetail, bool) {
		if !d.hasMetadata() {
			return d, false
		}
		return cacheableDetail(d)
	})
	detail.removeUnsupportedTVmazeFields(p.ID())
	return detail, err
}

// ProviderSeason preserves season-specific metadata where supported.
func (q *ScrapeQueue) ProviderSeason(ctx context.Context, p ScraperProvider, r SeasonRequest) (ScrapeSeason, error) {
	op := "season"
	if _, ok := p.(*TMDB); ok {
		op = "season-with-episode-crew"
	}
	season, err := scrapeRequest(ctx, q, p, op, r, func() (ScrapeSeason, error) {
		if sp, ok := p.(SeasonDetailProvider); ok {
			return sp.GetSeasonDetail(ctx, r)
		}
		rows, err := p.GetSeason(ctx, r)
		return ScrapeSeason{Episodes: rows}, err
	}, func(s ScrapeSeason) (ScrapeSeason, bool) {
		if len(s.Episodes) == 0 && len(s.StillsByAirDate) == 0 && s.Detail.Title == "" && s.Detail.Overview == "" && s.Detail.PosterURL == "" && s.Detail.BackdropURL == "" {
			return s, false
		}
		return cacheableSeason(s)
	})
	season.Detail.removeUnsupportedTVmazeFields(p.ID())
	return season, err
}

func (d *ScrapeDetail) removeUnsupportedTVmazeFields(provider string) {
	d.Rating, d.Ratings = withoutTVmazeRatings(d.Rating, d.Ratings)
	if strings.EqualFold(strings.TrimSpace(provider), TVmazeID) {
		d.Rating = 0
		d.LogoURL = ""
	}
}

func cacheableSeason(s ScrapeSeason) (ScrapeSeason, bool) {
	var ok bool
	s.Detail, ok = cacheableDetail(s.Detail)
	if !ok {
		return s, false
	}
	s.Episodes = slices.Clone(s.Episodes)
	for i, ep := range s.Episodes {
		if !cacheableArtwork(ep.StillURL) {
			s.Episodes[i].StillURL = ""
		}
	}
	s.StillsByAirDate = maps.Clone(s.StillsByAirDate)
	maps.DeleteFunc(s.StillsByAirDate, func(_, raw string) bool { return !safeSyncURL(raw) })
	return s, true
}

func cacheableDetail(d ScrapeDetail) (ScrapeDetail, bool) {
	if d.ExternalID != "" && !publicSourceID.MatchString(d.ExternalID) {
		return d, false
	}
	if !cacheableArtwork(d.PosterURL) {
		d.PosterURL = ""
	}
	if !cacheableArtwork(d.BackdropURL) {
		d.BackdropURL = ""
	}
	if !cacheableArtwork(d.LogoURL) {
		d.LogoURL = ""
	}
	d.StillURLs = slices.DeleteFunc(slices.Clone(d.StillURLs), func(u string) bool { return !cacheableArtwork(u) })
	d.ExternalIDs = maps.Clone(d.ExternalIDs)
	// Only known metadata IDs may cross providers. Free-form plugin fields
	// can contain subscription parameters or credentials.
	maps.DeleteFunc(d.ExternalIDs, func(k, id string) bool {
		switch k {
		case TMDBID, "imdb", DoubanID, "tvdb", BangumiID, TVmazeID, OMDbID, ITunesID, "bilibili-pgc":
			return !publicSourceID.MatchString(id)
		}
		return true
	})
	d.CastMembers = slices.Clone(d.CastMembers)
	for i, cm := range d.CastMembers {
		if !cacheableArtwork(cm.ProfileURL) {
			d.CastMembers[i].ProfileURL = ""
		}
	}
	return d, true
}

// Artwork can also be an opaque key in the library's local image cache.
func cacheableArtwork(value string) bool {
	return !strings.ContainsAny(value, ":/\\@?#&=\n\r\x00") || safeSyncURL(value)
}
