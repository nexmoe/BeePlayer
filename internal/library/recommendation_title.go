package library

import (
	"context"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/series"
)

// EnglishCatalogTitle resolves a display title without writing a work or
// loading the catalog listing's playable routes.
func (q *ScrapeQueue) EnglishCatalogTitle(ctx context.Context, kind, title string, year int, ids map[string]string) string {
	var result string
	_ = q.withSlot(ctx, func() error {
		for _, provider := range []string{TMDBID, OMDbID, TVmazeID} {
			p, ok := q.registry.Get(provider)
			if !ok {
				continue
			}
			if provider == TMDBID {
				result = q.englishTMDBCatalogTitle(ctx, p, kind, title, year, ids)
			} else if kind == "series" || provider != TVmazeID {
				id := ids[provider]
				if id == "" {
					id, _ = q.LookupProviderID(ctx, p, kind, ids, "en-US")
				}
				if id != "" {
					result = q.englishProviderTitle(ctx, p, DetailRequest{Kind: kind, ExternalID: id, Language: "en-US"}, ids)
				}
			}
			if result != "" || ctx.Err() != nil {
				break
			}
		}
		return nil
	})
	return result
}

func (q *ScrapeQueue) englishTMDBCatalogTitle(ctx context.Context, p ScraperProvider, kind, title string, year int, ids map[string]string) string {
	id := ids[TMDBID]
	if id == "" {
		id, _ = q.LookupProviderID(ctx, p, kind, ids, "en-US")
	}
	season := 0
	if id == "" {
		searchTitle, searchYear := title, year
		if kind == "series" {
			searchTitle, season, _, _ = series.ParseTitle(title)
			if season > 1 {
				searchYear = 0
			}
		}
		if model.NewWorkIdentity(kind, title, "", year, nil).Edition != "" {
			searchTitle = model.NewWorkIdentity(kind, searchTitle, "", year, nil).Title
		}
		rows, err := q.SearchProvider(ctx, p, ScrapeQuery{Kind: kind, Title: searchTitle, Year: searchYear, Language: "zh-CN"})
		if err != nil {
			return ""
		}
		verifyYear := 0
		if season > 1 {
			verifyYear = year
		}
		id, _ = bestCandidate(rows, []string{searchTitle}, searchYear, verifyYear, true)
		if id == "" {
			return ""
		}
	}
	req := DetailRequest{Kind: kind, ExternalID: id, Language: "en-US"}
	result := q.englishProviderTitle(ctx, p, req, ids)
	if result != "" && season > 1 && year > 0 {
		got, err := q.ProviderSeason(ctx, p, SeasonRequest{DetailRequest: req, Season: season})
		if err != nil || got.Detail.Year != year {
			return ""
		}
	}
	return result
}

func (q *ScrapeQueue) englishProviderTitle(ctx context.Context, p ScraperProvider, req DetailRequest, ids map[string]string) string {
	detail, err := q.ProviderDetail(ctx, p, req)
	if err != nil {
		return ""
	}
	for key, known := range ids {
		if got := detail.ExternalIDs[key]; model.CanonicalWorkID(key) && known != "" && got != "" && got != known {
			return ""
		}
	}
	for _, candidate := range []string{detail.Title, detail.OriginalTitle} {
		if localizedScript(req.Language, candidate) {
			return strings.TrimSpace(candidate)
		}
	}
	return ""
}
