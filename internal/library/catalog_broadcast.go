package library

import (
	"cmp"
	"context"
	"io/fs"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/series"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// CatalogBroadcast preserves a publisher's broadcast number, including zero
// and fractional numbers that the regular season scraper cannot represent.
type CatalogBroadcast struct {
	Sort              float64
	Title, AirDate    string
	Special, Prologue bool
}

// CatalogBroadcast is optional. Only the registered Bangumi mirror may supply
// the index. Pass the card ID only if it identifies the selected season.
func (q *ScrapeQueue) CatalogBroadcast(ctx context.Context, card vfs.CatalogCard, season vfs.CatalogSeason) []CatalogBroadcast {
	provider, _ := q.registry.Get(BangumiID)
	b, ok := provider.(*Bangumi)
	if !ok || ctx.Err() != nil || season.CombinedParts {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw := cmp.Or(season.ExternalIDs[BangumiID], card.ExternalIDs[BangumiID])
	if raw == "" {
		raw = q.broadcastSubject(ctx, b, card, season)
	}
	id, err := metadataID(raw)
	if err != nil {
		return nil
	}
	req := DetailRequest{Kind: "series", ExternalID: id, Language: q.language()}
	rows, err := scrapeRequest(ctx, q, b, "catalog-broadcast", req, func() ([]CatalogBroadcast, error) {
		return b.broadcasts(ctx, req)
	}, func(rows []CatalogBroadcast) ([]CatalogBroadcast, bool) { return rows, len(rows) > 0 })
	if err != nil || ctx.Err() != nil {
		return nil
	}
	return rows
}

func (q *ScrapeQueue) broadcastSubject(ctx context.Context, b *Bangumi, card vfs.CatalogCard, s vfs.CatalogSeason) string {
	year := cmp.Or(s.Year, card.Year)
	if year == 0 || !slices.Contains(card.Categories, "anime") && !slices.ContainsFunc(card.Genres, func(g string) bool {
		switch strings.ToLower(g) {
		case "anime", "animation", "动画", "動畫", "动漫", "動漫", "アニメ":
			return true
		}
		return false
	}) {
		return ""
	}
	// Only public titles are search terms. The candidate must independently
	// agree on title, release year, season and part. Reject tied identities.
	var keyword string
	var keys []string
	part := 0
	for _, name := range []string{s.OriginalTitle, s.DisplayTitle, s.Title, card.OriginalTitle, card.Title} {
		if IsGenericSeasonTitle(name, s.Number) {
			continue
		}
		base, n, p, explicit := series.ParseTitle(name)
		if explicit && n != s.Number || utf8.RuneCountInString(base) < 2 || !vfs.ValidCatalogID(base) {
			continue
		}
		if p > 0 && part > 0 && part != p {
			return ""
		}
		part = cmp.Or(part, p)
		// Bangumi search can miss the combined title and subtitle. Keep the
		// complete parsed title for matching, even when searching a shorter stem.
		stem, _, _ := strings.Cut(strings.ReplaceAll(base, "~", "～"), "～")
		keyword = cmp.Or(keyword, strings.TrimSpace(stem), base)
		keys = append(keys, model.NormalizeWorkTitle(base))
	}
	if keyword == "" {
		return ""
	}
	// zh keeps the localized name alongside the original in ScrapeCandidate.
	rows, err := q.SearchProvider(ctx, b, ScrapeQuery{Kind: "series", Title: keyword, Year: year, Language: "zh-CN"})
	if err != nil {
		return ""
	}
	var match string
	for _, row := range rows {
		if row.Year != year {
			continue
		}
		for _, name := range []string{row.Title, row.OriginalTitle} {
			base, n, p, _ := series.ParseTitle(name)
			if n == s.Number && max(p, 1) == max(part, 1) && slices.Contains(keys, model.NormalizeWorkTitle(base)) {
				if match != "" && match != row.ExternalID {
					return ""
				}
				match = row.ExternalID
			}
		}
	}
	return match
}

// Use one bounded mixed-type response. A truncated list is not a reliable
// count and must not move a regular episode into the specials section.
func (b *Bangumi) broadcasts(ctx context.Context, req DetailRequest) ([]CatalogBroadcast, error) {
	var page struct {
		Total int
		Data  []struct {
			Type          *int
			Sort          *float64
			Name, AirDate string
			NameCN        string `json:"name_cn"`
		}
	}
	params := url.Values{"subject_id": {req.ExternalID}, "limit": {"100"}}
	if err := b.api.get(ctx, "v0/episodes", params, &page); err != nil {
		return nil, err
	}
	if page.Total > len(page.Data) || len(page.Data) > 100 {
		return nil, fs.ErrInvalid
	}
	var rows []CatalogBroadcast
	for _, ep := range page.Data {
		if ep.Type == nil {
			return nil, fs.ErrInvalid
		}
		if *ep.Type != 0 && *ep.Type != 1 {
			continue
		}
		date, err := time.Parse(time.DateOnly, ep.AirDate)
		if ep.Sort == nil || *ep.Sort < 0 || *ep.Sort > 1000000 || err != nil || date.Year() == 0 {
			// Dropping an undated regular could make episode two look
			// like the first broadcast of a separately numbered part.
			if *ep.Type == 0 {
				return nil, fs.ErrInvalid
			}
			continue
		}
		n := *ep.Sort
		if *ep.Type == 0 && n > 0 && bangumiEpisodeNumber(n) == 0 {
			continue
		}
		title := strings.TrimSpace(bangumiTitle(ep.Name, ep.NameCN, req.Language))
		if len(title) > 960 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
			title = ""
		}
		rows = append(rows, CatalogBroadcast{
			Sort: n, Title: title, AirDate: ep.AirDate,
			Special: *ep.Type == 1 || n == 0, Prologue: *ep.Type == 0 && n == 0,
		})
	}
	slices.SortStableFunc(rows, func(a, b CatalogBroadcast) int { return cmp.Compare(a.AirDate, b.AirDate) })
	last := 0
	for _, row := range rows {
		if row.Special {
			continue
		}
		if last > 0 && int(row.Sort) != last+1 {
			return nil, fs.ErrInvalid
		}
		last = int(row.Sort)
	}
	if last == 0 {
		return nil, fs.ErrInvalid
	}
	return rows, nil
}
