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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type scrapeProgressKey struct{}

// ScrapeProgressFunc receives an intermediate metadata projection after an
// earlier scraper provider finishes while additional providers are still running.
type ScrapeProgressFunc func(MediaItem, []Episode)

// WithScrapeProgress attaches a progressive callback for multi-provider detail scrapes.
func WithScrapeProgress(ctx context.Context, fn ScrapeProgressFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, scrapeProgressKey{}, fn)
}

func scrapeProgressFromContext(ctx context.Context) ScrapeProgressFunc {
	fn, _ := ctx.Value(scrapeProgressKey{}).(ScrapeProgressFunc)
	return fn
}

const pgcID = "bilibili-pgc"

func seasonSubject(id string) bool {
	return id == pgcID || id == DoubanID || id == BangumiID
}

// Source-specific season hints are separate from the work identity. A PGC
// season ID, for instance, must never be used for the next season.
type CatalogScrape struct {
	Item                 MediaItem
	Episodes             []Episode
	Season               vfs.CatalogSeason
	FirstYear            int
	Primary              bool
	Language             string
	Provider, ExternalID string
	Lock                 bool
}

// CatalogWorkSeason maps independently listed seasons with local S1E1
// numbering to their actual season. Never apply it to a multi-season listing.
func CatalogWorkSeason(title string, local int) int {
	if local <= 1 {
		if _, season, _, ok := series.ParseTitle(title); ok && season > 0 {
			return season
		}
	}
	return local
}

type scrapeTarget struct {
	indexed              bool
	item                 MediaItem
	language             string
	catalog              *CatalogScrape
	provider, externalID string
}

func (t scrapeTarget) titles(p ScraperProvider, aliases []string) (titles []string, year, seasonYear int) {
	item := t.item
	year = item.Year
	add := func(title string) {
		title = strings.TrimSpace(title)
		if title != "" && !slices.ContainsFunc(titles, func(s string) bool { return strings.EqualFold(s, title) }) {
			titles = append(titles, title)
		}
	}
	seriesMultiSeasonProvider := t.catalog != nil && item.Kind == "series" && (p.ID() == TMDBID || p.ID() == TVmazeID)
	if t.catalog != nil && item.Kind == "series" {
		c := t.catalog
		s := c.Season
		base := func(title string) string {
			b, _, _, _ := series.ParseTitle(title)
			return b
		}
		_, parsedSeason, parsedPart, parsedHasSeason := series.ParseTitle(item.Title)
		if seriesMultiSeasonProvider {
			year = cmp.Or(c.FirstYear, year)
			if c.FirstYear == 0 && (s.Number > 1 || parsedHasSeason && parsedSeason > 1) && (year == 0 || year == s.Year || parsedHasSeason) {
				seasonYear, year = cmp.Or(s.Year, year), 0
			} else if c.FirstYear == 0 && parsedPart > 1 && year > 0 {
				seasonYear, year = cmp.Or(s.Year, year), 0
			}
		} else {
			year = cmp.Or(s.Year, year)
			if !IsGenericSeasonTitle(s.DisplayTitle, s.Number) {
				add(s.DisplayTitle)
			}
			if c.Primary {
				add(item.Title)
				add(item.OriginalTitle)
			}
			if !IsGenericSeasonTitle(s.OriginalTitle, s.Number) {
				add(s.OriginalTitle)
			}
		}
		add(base(item.Title))
		add(base(item.OriginalTitle))
	} else {
		add(scrapeTitle(item))
		add(item.OriginalTitle)
	}
	for _, alias := range aliases {
		add(alias)
		if seriesMultiSeasonProvider {
			if b, _, _, _ := series.ParseTitle(alias); b != "" {
				add(b)
			}
		}
	}
	return
}

// search and manual rematch use candidateScore. Catalog cards additionally
// require an exact title and supplied year. Weak filename hints can still use
// approximate matches. Ambiguous winners are never accepted automatically.
func bestCandidate(rows []ScrapeCandidate, titles []string, year, seasonYear int, strict bool) (string, int) {
	id, score, tied := "", 0, false
	for _, row := range rows {
		if row.ExternalID == "" || strict && year > 0 && row.Year != year || seasonYear > 0 && row.Year > seasonYear {
			continue
		}
		rank := 0
		for _, title := range titles {
			rank = max(rank, candidateScore(ScrapeQuery{Title: title, Year: year}, row))
		}
		if rank < 70 || strict && rank < 100 {
			continue
		}
		if rank > score {
			id, score, tied = row.ExternalID, rank, false
		} else if rank == score && row.ExternalID != id {
			tied = true
		}
	}
	if tied {
		return "", 0
	}
	return id, score
}

func (q *ScrapeQueue) resolveProvider(ctx context.Context, t scrapeTarget, p ScraperProvider, known map[string]string, aliases []string, searched map[string]bool) (scrapeMatch, error) {
	var none scrapeMatch
	item := t.item
	explicit := t.provider == p.ID()
	external, score := known[p.ID()], 1000
	if explicit {
		external, score = t.externalID, 2000
	}
	if idOnly, ok := p.(interface{ acceptsExternalID(string) bool }); ok && !idOnly.acceptsExternalID(external) {
		return none, nil
	}
	if external == "" && len(known) > 0 {
		if found, err := q.LookupProviderID(ctx, p, item.Kind, known, t.language); err == nil && found != "" {
			external, score = found, 850
		}
	}
	direct := external != ""
	var seasonYear int
	load := func(id string, score int) (scrapeMatch, error) {
		r := DetailRequest{Kind: item.Kind, ExternalID: id, Language: t.language}
		d, err := q.ProviderDetail(ctx, p, r)
		if err != nil {
			return none, fmt.Errorf("%s detail: %w", p.ID(), err)
		}
		if !d.hasMetadata() {
			return none, nil
		}
		if !direct {
			for key, value := range d.ExternalIDs {
				if value != "" && known[key] != "" && value != known[key] {
					return none, nil
				}
			}
		}
		return scrapeMatch{provider: p, request: r, detail: d, score: score}, nil
	}
	if external == "" {
		titles, year, verifyYear := t.titles(p, aliases)
		seasonYear = verifyYear
		var localizedID string
		for _, title := range titles {
			key := normalizedText(title, false)
			if key == "" || searched[key] {
				continue
			}
			searched[key] = true
			rows, err := q.SearchProvider(ctx, p, ScrapeQuery{Kind: item.Kind, Title: title, Year: year, Language: t.language})
			if err != nil {
				return none, fmt.Errorf("%s search: %w", p.ID(), err)
			}
			if localizedID == "" && item.Kind == "movie" && year > 0 && len(rows) > 0 && rows[0].Year == year &&
				rows[0].OriginalTitle == "" && hasCJK(rows[0].Title) != hasCJK(title) && DecodeMediaMetadata(item.MetadataJSON).PluginLibrary != nil {
				localizedID = rows[0].ExternalID
			}
			external, score = bestCandidate(rows, titles, year, verifyYear, t.catalog != nil && !t.indexed)
			if external != "" {
				break
			}
		}
		if external == "" {
			if localizedID != "" {
				m, err := load(localizedID, 115)
				if err != nil {
					return none, err
				}
				if m.detail.Year == year && samePluginMovieTitle(m.detail.OriginalTitle, titles) {
					return m, nil
				}
			}
			return none, nil
		}
	}
	match, err := load(external, score)
	if err != nil || match.provider == nil || t.catalog == nil || item.Kind != "series" || t.indexed && len(t.catalog.Episodes) == 0 {
		return match, err
	}
	r := SeasonRequest{DetailRequest: match.request, Season: t.catalog.Season.Number}
	season, err := q.ProviderSeason(ctx, p, r)
	_, rich := p.(SeasonDetailProvider)
	if !rich && p.ID() == pgcID && direct && r.Season != 1 && len(season.Episodes) == 0 && err == nil {
		r.Season = 1
		season, err = q.ProviderSeason(ctx, p, r)
	}
	if seasonYear > 0 {
		if err != nil {
			return none, err
		}
		prefix := strconv.Itoa(seasonYear) + "-"
		ok := season.Detail.Year == seasonYear || strings.HasPrefix(season.AirDate, prefix)
		if !ok {
			ok = slices.ContainsFunc(season.Episodes, func(ep ScrapeEpisode) bool { return strings.HasPrefix(ep.AirDate, prefix) })
		}
		if !ok {
			return none, nil
		}
	}
	if err == nil && !rich && seasonSubject(p.ID()) {
		season.Detail = match.detail
	}
	match.season = &season
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	match.seasonErr = err
	return match, err
}

// resolveScrapes is the single provider pipeline for indexed and catalog
// items. Each pass only revisits unresolved providers after another provider
// supplied a new title or ID. Ranking is independent of lookup order.
func (q *ScrapeQueue) resolveScrapes(ctx context.Context, t scrapeTarget) ([]scrapeMatch, error) {
	return q.resolveScrapesWithProgress(ctx, t, nil)
}

func (q *ScrapeQueue) resolveScrapesWithProgress(ctx context.Context, t scrapeTarget, onPartial func([]scrapeMatch)) ([]scrapeMatch, error) {
	providers, ranks := q.orderedProviders(t.language)
	known := decodeExternalIDs(t.item.ExternalIDsJSON)
	if c := t.catalog; c != nil {
		if !c.Primary {
			delete(known, DoubanID)
			delete(known, pgcID)
			delete(known, BangumiID)
		}
		maps.Copy(known, c.Season.ExternalIDs)
	}
	if t.provider != "" {
		if _, ok := ranks[t.provider]; !ok || t.externalID == "" {
			return nil, fs.ErrInvalid
		}
		clear(known)
		known[t.provider] = t.externalID
	}

	var matches []scrapeMatch
	var aliases []string
	var failures error
	supported := false
	visited := make(map[string]bool)
	tried := make(map[string]bool)
	searched := make(map[string]map[string]bool)
	for _, p := range providers {
		if slices.Contains(p.Kinds(), t.item.Kind) {
			supported = true
			searched[p.ID()] = map[string]bool{}
		}
	}
	if !supported {
		return nil, ErrNoScrapers
	}

	sortMatches := func(list []scrapeMatch) {
		slices.SortStableFunc(list, func(a, b scrapeMatch) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(ranks[a.provider.ID()], ranks[b.provider.ID()]))
		})
	}
	var partialMu sync.Mutex
	emittedCount := 0
	emitPartial := func(snapshot []scrapeMatch, hasRemaining bool) {
		if onPartial == nil || !hasRemaining || len(snapshot) == 0 || ctx.Err() != nil {
			return
		}
		partialMu.Lock()
		defer partialMu.Unlock()
		if len(snapshot) <= emittedCount || ctx.Err() != nil {
			return
		}
		emittedCount = len(snapshot)
		sortMatches(snapshot)
		onPartial(snapshot)
	}

	runOne := func(p ScraperProvider, target scrapeTarget, knownSnap map[string]string, aliasSnap []string) (scrapeMatch, error) {
		attempt := ctx
		var cancel context.CancelFunc
		if target.catalog != nil && target.provider == "" {
			attempt, cancel = context.WithTimeout(ctx, 5*time.Second)
		}
		m, err := q.resolveProvider(attempt, target, p, knownSnap, aliasSnap, searched[p.ID()])
		if cancel != nil {
			cancel()
		}
		return m, err
	}

	recordMatchLocked := func(p ScraperProvider, m scrapeMatch) (addedEvidence bool) {
		visited[p.ID()] = true
		matches = append(matches, m)
		if known[p.ID()] == "" && m.request.ExternalID != "" {
			known[p.ID()] = m.request.ExternalID
			addedEvidence = true
		} else {
			known[p.ID()] = m.request.ExternalID
		}
		for key, v := range m.detail.ExternalIDs {
			if known[key] == "" && v != "" {
				known[key] = v
				addedEvidence = true
			}
		}
		for _, alias := range []string{m.detail.OriginalTitle, m.detail.Title} {
			if trimmed := strings.TrimSpace(alias); trimmed != "" && !slices.ContainsFunc(aliases, func(existing string) bool {
				return strings.EqualFold(existing, trimmed)
			}) {
				aliases = append(aliases, trimmed)
				addedEvidence = true
			}
		}
		return addedEvidence
	}

	// Explicit manual rematch runs its chosen provider first so its canonical
	// title/year and external IDs seed any secondary providers.
	if t.provider != "" {
		var chosen ScraperProvider
		for _, p := range providers {
			if p.ID() == t.provider && slices.Contains(p.Kinds(), t.item.Kind) {
				chosen = p
				break
			}
		}
		if chosen == nil {
			return nil, fs.ErrInvalid
		}
		tried[chosen.ID()] = true
		m, err := runOne(chosen, t, maps.Clone(known), slices.Clone(aliases))
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if m.provider == nil {
			return nil, cmp.Or(err, fs.ErrNotExist)
		}
		t.item.Title = cmp.Or(m.detail.Title, t.item.Title)
		t.item.OriginalTitle = m.detail.OriginalTitle
		t.item.Year = cmp.Or(m.detail.Year, t.item.Year)
		recordMatchLocked(chosen, m)
		hasRemaining := slices.ContainsFunc(providers, func(other ScraperProvider) bool {
			return !visited[other.ID()] && slices.Contains(other.Kinds(), t.item.Kind)
		})
		emitPartial(slices.Clone(matches), hasRemaining)
	}

	// Run remaining providers in parallel waves:
	// 1. Seed providers that already have a direct ID (e.g. Douban or TMDB) run
	//    first so their cross-provider IDs (imdb, bilibili-pgc) and original
	//    titles avoid blind searches in secondary providers and emit Batch 1 fast.
	// 2. All remaining unvisited providers run concurrently; a follow-up wave
	//    runs only when new external IDs or title aliases were discovered.
	hasNewEvidence := false
	for {
		var pending []ScraperProvider
		for _, p := range providers {
			if visited[p.ID()] || !slices.Contains(p.Kinds(), t.item.Kind) {
				continue
			}
			if !tried[p.ID()] || hasNewEvidence {
				pending = append(pending, p)
			}
		}
		if len(pending) == 0 {
			break
		}

		var wave []ScraperProvider
		for _, p := range pending {
			if known[p.ID()] != "" {
				wave = append(wave, p)
			}
		}
		if len(wave) == 0 {
			wave = pending
		}

		knownSnap := maps.Clone(known)
		aliasSnap := slices.Clone(aliases)
		targetSnap := t
		baseMatches := len(matches)
		hasNewEvidence = false

		var (
			mu       sync.Mutex
			wg       sync.WaitGroup
			waveErrs = make([]error, len(wave))
		)
		for idx, p := range wave {
			tried[p.ID()] = true
			wg.Add(1)
			go func(slot int, prov ScraperProvider) {
				defer wg.Done()
				m, err := runOne(prov, targetSnap, knownSnap, aliasSnap)
				if ctx.Err() != nil {
					return
				}
				var partialSnap []scrapeMatch
				var remaining bool
				mu.Lock()
				if err != nil {
					visited[prov.ID()] = true
					waveErrs[slot] = err
				}
				if m.provider != nil {
					if recordMatchLocked(prov, m) {
						hasNewEvidence = true
					}
					if onPartial != nil {
						remaining = slices.ContainsFunc(providers, func(other ScraperProvider) bool {
							return !visited[other.ID()] && slices.Contains(other.Kinds(), t.item.Kind)
						})
						if remaining {
							partialSnap = slices.Clone(matches)
						}
					}
				}
				mu.Unlock()
				if partialSnap != nil {
					emitPartial(partialSnap, remaining)
				}
			}(idx, p)
		}
		wg.Wait()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if baseMatches == 0 {
			for _, err := range waveErrs {
				if err != nil {
					failures = errors.Join(failures, err)
				}
			}
		}
	}
	if t.provider != "" && (len(matches) == 0 || matches[0].provider.ID() != t.provider) {
		return nil, fs.ErrInvalid
	}
	sortMatches(matches)
	return matches, failures
}

// ScrapeCatalog uses the same queue, provider selection, merge and season
// projection as Run. Its inputs are metadata only: no file rows or paths.
func (q *ScrapeQueue) ScrapeCatalog(ctx context.Context, input CatalogScrape) (MediaItem, []Episode, error) {
	var item MediaItem
	var episodes []Episode
	err := q.withSlot(ctx, func() error {
		manual := input.Provider != ""
		if manual {
			ctx = WithScrapeRefresh(ctx)
		}
		target := scrapeTarget{item: input.Item, language: input.Language, catalog: &input, provider: input.Provider, externalID: input.ExternalID}
		var onPartial func([]scrapeMatch)
		if progress := scrapeProgressFromContext(ctx); progress != nil {
			onPartial = func(partial []scrapeMatch) {
				if ctx.Err() != nil || len(partial) == 0 {
					return
				}
				sanitized := make([]scrapeMatch, 0, len(partial))
				for _, m := range partial {
					if !publicSourceID.MatchString(m.provider.ID()) || !publicSourceID.MatchString(m.request.ExternalID) {
						continue
					}
					d, ok := cacheableDetail(m.detail)
					if !ok {
						continue
					}
					m.detail = d
					if m.season != nil {
						sc, ok := cacheableSeason(*m.season)
						if !ok {
							continue
						}
						m.season = &sc
					}
					sanitized = append(sanitized, m)
				}
				if len(sanitized) == 0 {
					return
				}
				previewItem := input.Item
				raw, _ := json.Marshal(catalogDetailIDs(decodeExternalIDs(previewItem.ExternalIDsJSON)))
				previewItem.ExternalIDsJSON = string(raw)
				previewTarget := target
				previewTarget.item = previewItem
				apply, _ := q.buildScrape(ctx, previewTarget, input.Episodes, sanitized, manual, input.Lock)
				it, eps := apply(previewItem, slices.Clone(input.Episodes))
				progress(it, eps)
			}
		}
		matches, err := q.resolveScrapesWithProgress(ctx, target, onPartial)
		if len(matches) == 0 {
			return err
		}
		// Work is durable, unlike the transient provider reply. Store only
		// public metadata IDs and artwork, never a playback URL or token.
		raw, _ := json.Marshal(catalogDetailIDs(decodeExternalIDs(input.Item.ExternalIDsJSON)))
		input.Item.ExternalIDsJSON = string(raw)
		for i := range matches {
			m := &matches[i]
			var ok bool
			if m.detail, ok = cacheableDetail(m.detail); !ok || !publicSourceID.MatchString(m.provider.ID()) || !publicSourceID.MatchString(m.request.ExternalID) {
				return fs.ErrInvalid
			}
			if m.season != nil {
				sc, ok := cacheableSeason(*m.season)
				if !ok {
					return fs.ErrInvalid
				}
				m.season = &sc
			}
		}
		target.item = input.Item // Only merge the sanitized catalog identifiers.
		apply, seasonErr := q.buildScrape(ctx, target, input.Episodes, matches, manual, input.Lock)
		item, episodes = apply(input.Item, slices.Clone(input.Episodes))
		return seasonErr
	})
	return item, episodes, err
}

func canonicalCastRole(role string) string {
	trimmed := strings.TrimSpace(role)
	switch strings.ToLower(trimmed) {
	case "actor", "actress", "cast":
		return "cast"
	case "director":
		return "director"
	default:
		return trimmed
	}
}

func normalizeCastMembers(src []CastMember) []CastMember {
	if len(src) == 0 {
		return nil
	}
	out := slices.Clone(src)
	for i := range out {
		out[i].Role = canonicalCastRole(out[i].Role)
	}
	return out
}

func hasCastPortrait(src []CastMember) bool {
	return slices.ContainsFunc(src, func(cm CastMember) bool {
		return strings.TrimSpace(cm.ProfileURL) != ""
	})
}

func hasLegacyPortraitlessCast(src []CastMember) bool {
	if len(src) == 0 || hasCastPortrait(src) {
		return false
	}
	return slices.ContainsFunc(src, func(cm CastMember) bool {
		return cm.Role == "Actor" && strings.TrimSpace(cm.ProfileURL) == ""
	})
}

// mergeLibraryCastMembers combines cast lists across providers without letting
// a portrait-less source (e.g. OMDb or a partial Douban payload) permanently
// shadow a portrait-rich provider (e.g. Douban celebrities, TMDB, Bangumi).
func mergeLibraryCastMembers(existing, incoming []CastMember) []CastMember {
	return mergeLocalizedCastMembers("", existing, incoming)
}

func mergeLocalizedCastMembers(locale string, existing, incoming []CastMember) []CastMember {
	if len(existing) == 0 {
		return normalizeCastMembers(incoming)
	}
	if len(incoming) == 0 {
		return normalizeCastMembers(existing)
	}
	name := func(cm CastMember) string { return cm.Name }
	if PreferLocalizedCredits(locale, existing, incoming, name) {
		existing, incoming = incoming, existing
	}
	out := normalizeCastMembers(existing)
	in := normalizeCastMembers(incoming)
	inByName := make(map[string]CastMember, len(in))
	for _, cm := range in {
		if key := strings.ToLower(strings.TrimSpace(cm.Name)); key != "" {
			if _, dup := inByName[key]; !dup {
				inByName[key] = cm
			}
		}
	}
	for i := range out {
		key := strings.ToLower(strings.TrimSpace(out[i].Name))
		if match, ok := inByName[key]; ok {
			out[i].ProfileURL = cmp.Or(out[i].ProfileURL, match.ProfileURL)
			out[i].Character = LocalizedText(locale, out[i].Character, match.Character)
			if out[i].Role == "" {
				out[i].Role = match.Role
			}
		}
	}
	// If existing still has zero portraits while incoming carries real portraits
	// (for example, Chinese names without avatars vs TMDB/Bangumi with avatars,
	// or OMDb text-only names vs TMDB portraits), adopt the portrait-rich list
	// and preserve any matching character/role metadata from existing.
	if !PreferLocalizedCredits(locale, in, out, name) && !hasCastPortrait(out) && hasCastPortrait(in) {
		outByName := make(map[string]CastMember, len(out))
		for _, cm := range out {
			if key := strings.ToLower(strings.TrimSpace(cm.Name)); key != "" {
				if _, dup := outByName[key]; !dup {
					outByName[key] = cm
				}
			}
		}
		for i := range in {
			key := strings.ToLower(strings.TrimSpace(in[i].Name))
			if match, ok := outByName[key]; ok {
				in[i].Character = LocalizedText(locale, in[i].Character, match.Character)
				if in[i].Role == "" {
					in[i].Role = match.Role
				}
			}
		}
		return in
	}
	return out
}

// ScrapeHeaderComplete and ScrapeEpisodeComplete apply to both the library's
// durable work and the combined projection assembled from several sources.
func ScrapeHeaderComplete(poster, backdrop, overview string, cast int, ids map[string]string) bool {
	if strings.TrimSpace(poster) == "" || strings.TrimSpace(backdrop) == "" || strings.TrimSpace(overview) == "" || cast == 0 {
		return false
	}
	for key, id := range ids {
		if model.CanonicalWorkID(key) && strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

func ScrapeEpisodeComplete(still, title, overview, airDate string) bool {
	return strings.TrimSpace(still) != "" && cmp.Or(strings.TrimSpace(title), strings.TrimSpace(overview), strings.TrimSpace(airDate)) != ""
}

// Complete work survives reply eviction. For partial results, use the time
// of that season's lookup: a scan or an edit to another season is not a hit.
func (w Work) ScrapeCovers(language string, requested []Episode) bool {
	if w.Item.ScrapeLocked {
		return true
	}
	w = w.Localized(language)
	m := DecodeMediaMetadata(w.Item.MetadataJSON)
	if language == "" || m.ScrapeLanguage != language || m.NeedsLocalization(language, w.Item.Overview) {
		return false
	}
	recent := func(at int64) bool {
		// Older work rows lack per-scrape timestamps.
		if at == 0 && m.ScrapedAt == 0 && w.Item.Kind == "series" {
			at = timeValue(w.UpdatedAt)
		}
		age := time.Since(time.UnixMicro(at))
		return age >= 0 && age < ScrapeFreshness
	}
	if hasLegacyPortraitlessCast(m.CastMembers) || NeedsLocalizedCredits(language, m.LocalizedCredits, m.Directors, m.Cast, m.CastMembers) {
		return false
	}
	if !recent(m.ScrapedAt) && !ScrapeHeaderComplete(w.Item.PosterKey, w.Item.BackdropKey, w.Item.Overview, len(m.CastMembers), decodeExternalIDs(w.Item.ExternalIDsJSON)) {
		return false
	}
	if w.Item.Kind != "series" || len(requested) == 0 {
		return true
	}
	var complete map[[2]int]bool
	for _, ep := range requested {
		if sm, ok := m.Seasons[ep.SeasonNum]; ok && (hasLegacyPortraitlessCast(sm.CastMembers) ||
			NeedsLocalizedCredits(language, sm.LocalizedCredits, sm.Directors, sm.Cast, sm.CastMembers)) {
			return false
		}
		at := m.SeasonScrapedAt[ep.SeasonNum]
		if at == 0 && !slices.Contains(m.ScrapedSeasons, ep.SeasonNum) {
			return false
		}
		if recent(at) {
			continue
		}
		if complete == nil {
			complete = make(map[[2]int]bool, len(w.Episodes))
			for _, saved := range w.Episodes {
				complete[[2]int{saved.SeasonNum, saved.EpisodeNum}] = ScrapeEpisodeComplete(saved.StillKey, saved.Title, saved.Overview, saved.AirDate)
			}
		}
		if !complete[[2]int{ep.SeasonNum, ep.EpisodeNum}] {
			return false
		}
	}
	return true
}

// NeedsTitleLogo lets navigation upgrade an existing match once per locale.
// A checked provider can legitimately have no title artwork.
func (q *ScrapeQueue) NeedsTitleLogo(w Work, language string) bool {
	if w.Item.ScrapeLocked || language == "" || w.Item.ExternalIDsJSON == "" {
		return false
	}
	meta := DecodeMediaMetadata(w.Item.MetadataJSON)
	if meta.LocalLogoKey != "" {
		return false
	}
	if translation, ok := w.Translations[language]; ok {
		meta = translation.Metadata
	}
	// Unscraped local and catalog metadata can already satisfy the detail.
	// Only use this automatic backfill for a saved scrape in this locale.
	if meta.ScrapeLanguage != language || meta.LogoURL != "" {
		return false
	}
	ids := decodeExternalIDs(w.Item.ExternalIDsJSON)
	series := w.Item.Kind == "series"
	hasCrossReference := ids["imdb"] != "" || series && ids["tvdb"] != ""
	_, hasTMDB := q.registry.Get(TMDBID)
	return hasTMDB && !meta.TMDBLogoChecked && (ids[TMDBID] != "" || hasCrossReference)
}

// reuseWork materializes a known work onto a newly indexed set of files.
// It never replaces the source's identifiers, local sidecars or episode IDs.
func (q *ScrapeQueue) reuseWork(ctx context.Context, item MediaItem, w Work, language string, indexed []Episode, scope *CatalogScrape) (bool, error) {
	meta := DecodeMediaMetadata(w.Item.MetadataJSON)
	refresh, _ := ctx.Value(refreshScrapeKey{}).(bool)
	if !w.Item.ScrapeLocked && (refresh || language == "" || meta.ScrapeLanguage != language) {
		return false, nil
	}
	if !w.ScrapeCovers(language, indexed) {
		return false, nil
	}
	if scope != nil && q.NeedsTitleLogo(w, language) && DecodeMediaMetadata(item.MetadataJSON).LocalLogoKey == "" {
		return false, nil
	}
	return true, q.commitIndexed(ctx, item, false, scope, func(row MediaItem, episodes []Episode) (MediaItem, []Episode) {
		local := DecodeMediaMetadata(row.MetadataJSON)
		sidecar := row.LocalTitle && local.PluginLibrary == nil && !meta.ManualMatch
		merged := mergeWorkMetadata(meta, local)
		if sidecar {
			merged.Genres = preferList(local.Genres, merged.Genres)
			merged.Countries = preferList(local.Countries, merged.Countries)
			merged.Directors = preferList(local.Directors, merged.Directors)
			merged.Cast = preferList(local.Cast, merged.Cast)
			merged.Status = cmp.Or(local.Status, merged.Status)
			merged.Tagline = cmp.Or(local.Tagline, merged.Tagline)
			merged.RuntimeSec = cmp.Or(local.RuntimeSec, merged.RuntimeSec)
		}
		merged.ScrapeDisabled = local.ScrapeDisabled
		merged.LocalLogoKey = local.LocalLogoKey
		merged.PluginLibrary, merged.PluginTitle, merged.PluginYear, merged.CatalogID = local.PluginLibrary, local.PluginTitle, local.PluginYear, local.CatalogID
		row.MetadataJSON = EncodeMediaMetadata(merged)
		row.ExternalIDsJSON = w.Item.ExternalIDsJSON
		row.ScrapeLocked = w.Item.ScrapeLocked
		choose := func(incoming, existing string) string {
			if sidecar {
				return cmp.Or(existing, incoming)
			}
			return cmp.Or(incoming, existing)
		}
		row.OriginalTitle = choose(w.Item.OriginalTitle, row.OriginalTitle)
		if !row.LocalTitle || meta.ManualMatch {
			row.Title, row.SortTitle = w.Item.Title, w.Item.Title
		} else if local.PluginLibrary != nil {
			title := LocalizedTitle(language, row.Kind, row.Title, w.Item.Title)
			if title != row.Title && row.Kind == "movie" && merged.PluginTitle == "" {
				merged.PluginTitle, merged.PluginYear = row.Title, row.Year
				row.MetadataJSON = EncodeMediaMetadata(merged)
			}
			row.Title, row.SortTitle = title, title
		}
		if !sidecar || row.Year == 0 {
			row.Year = cmp.Or(w.Item.Year, row.Year)
		}
		row.Overview = choose(w.Item.Overview, row.Overview)
		if !sidecar || row.Rating == 0 {
			row.Rating = cmp.Or(w.Item.Rating, row.Rating)
		}
		art := func(old, incoming string) string {
			if strings.HasPrefix(old, "vfs:") {
				return old
			}
			return cmp.Or(incoming, old)
		}
		row.PosterKey = art(row.PosterKey, w.Item.PosterKey)
		row.BackdropKey = art(row.BackdropKey, w.Item.BackdropKey)
		if scope == nil {
			row.scrapePending = false
		}
		row.UpdatedAt = time.Now()
		byNumber := make(map[[2]int]Episode, len(w.Episodes))
		for _, ep := range w.Episodes {
			byNumber[[2]int{ep.SeasonNum, ep.EpisodeNum}] = ep
		}
		for i, ep := range episodes {
			if scope != nil && ep.SeasonNum != scope.Season.Number {
				continue
			}
			data := byNumber[[2]int{ep.SeasonNum, ep.EpisodeNum}]
			ep.Title = choose(data.Title, ep.Title)
			ep.Overview = choose(data.Overview, ep.Overview)
			ep.StillKey = art(ep.StillKey, data.StillKey)
			if !sidecar || ep.RuntimeSec == 0 {
				ep.RuntimeSec = cmp.Or(data.RuntimeSec, ep.RuntimeSec)
			}
			ep.AirDate = choose(data.AirDate, ep.AirDate)
			episodes[i] = ep
		}
		return row, episodes
	})
}
