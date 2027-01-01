package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type desktopTitleQuery struct {
	Title   string
	Aliases []string
	Year    int
	Kind    string
}

func (q desktopTitleQuery) matches(kind string, year int) bool {
	return (q.Kind == "" || q.Kind == kind) && (q.Year == 0 || year == 0 || q.Year == year)
}

func (q desktopTitleQuery) matchLevel(titles ...string) string {
	for _, input := range append([]string{q.Title}, q.Aliases...) {
		for _, title := range titles {
			if title != "" && model.NormalizeWorkTitle(title) == model.NormalizeWorkTitle(input) {
				return "exact"
			}
		}
	}
	return "candidate"
}

func (a *Application) desktopMediaSearch(ctx context.Context, raw json.RawMessage, limit int) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var p struct {
		Titles    []desktopTitleQuery
		SourceIDs []string
		Limit     int
	}
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil || len(p.Titles) == 0 || len(p.Titles) > ipc.MaxMediaLinkQueries || len(p.SourceIDs) > 10 {
		return nil, errors.New("ERR_INVALID_REQUEST: provide 1 to 20 titles and up to 10 configured source IDs")
	}
	for _, q := range p.Titles {
		if len(q.Aliases) > 4 || q.Year < 0 || q.Kind != "" && !slices.Contains([]string{"movie", "series", "video"}, q.Kind) {
			return nil, fs.ErrInvalid
		}
		for _, title := range append([]string{q.Title}, q.Aliases...) {
			if (model.MediaLink{Query: strings.TrimSpace(title)}).URL() == "" {
				return nil, errors.New("ERR_INVALID_REQUEST: each title and alias must contain 1 to 256 characters")
			}
		}
	}
	sources := make([]string, 0, len(p.SourceIDs))
	for _, id := range p.SourceIDs {
		if strings.TrimSpace(id) == "" {
			return nil, fs.ErrInvalid
		}
		if !slices.Contains(sources, id) {
			sources = append(sources, id)
		}
	}
	limit = min(limit, 30)
	results := make([]desktopRow, len(p.Titles))
	perTitle := make([][]desktopRow, len(p.Titles))
	var index *welcomeLibraryIndex
	for i, title := range p.Titles {
		rows := make([]desktopRow, 0)
		seen := make(map[string]bool)
		for _, query := range append([]string{title.Title}, title.Aliases...) {
			hits, err := a.desktopLibraryHits(ctx, query, limit)
			if err != nil {
				return nil, err
			}
			for _, hit := range hits {
				if seen[hit.Item.ID] || !title.matches(hit.Item.Kind, hit.Item.Year) {
					continue
				}
				seen[hit.Item.ID] = true
				if index == nil {
					lib := welcomeLibrary{welcomeBridge{app: a}}
					snapshot := lib.index()
					snapshot.providers = a.libraryProviders()
					index = &snapshot
				}
				card := index.card(hit.Item, "")
				row := libraryEntry(hit.Item)
				row["match"] = title.matchLevel(hit.Item.Title, hit.Item.OriginalTitle)
				row["sourceId"], row["sourceName"], row["availability"] = card.SourceID, card.SourceName, "indexed"
				switch {
				case card.IsOffline:
					row["availability"] = "offline"
				case card.PlayURL == "":
					row["availability"] = "metadata_only"
				}
				rows = append(rows, row)
			}
		}
		perTitle[i] = make([]desktopRow, len(sources))
		results[i] = desktopRow{
			"title": title.Title, "searchUrl": (model.MediaLink{Query: strings.TrimSpace(title.Title)}).URL(),
			"library": rankDesktopMatches(rows, limit), "sources": perTitle[i],
		}
	}
	budget, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	var work sync.WaitGroup
	for j, id := range sources {
		work.Go(func() {
			for i, title := range p.Titles {
				perTitle[i][j] = a.desktopSearchSource(budget, id, title, limit)
			}
		})
	}
	work.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return desktopRow{"results": results}, nil
}

func rankDesktopMatches(rows []desktopRow, limit int) []desktopRow {
	slices.SortStableFunc(rows, func(a, b desktopRow) int {
		if a["match"] == b["match"] {
			return 0
		}
		if a["match"] == "exact" {
			return -1
		}
		return 1
	})
	return rows[:min(len(rows), limit)]
}

func (a *Application) desktopSearchSource(ctx context.Context, id string, title desktopTitleQuery, limit int) desktopRow {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	rows := make([]desktopRow, 0)
	output := desktopRow{"sourceId": id, "items": rows}
	if ctx.Err() != nil {
		output["status"] = "timeout"
		return output
	}
	p, err := a.sourceProviderForUse(ctx, id)
	if err == nil {
		lib := welcomeLibrary{welcomeBridge{app: a}}
		_, src, online := a.activeCatalog(id)
		seen := make(map[string]bool)
		for _, query := range append([]string{title.Title}, title.Aliases...) {
			if online && src.Search {
				var page welcome.CatalogPage
				page, err = lib.CatalogPage(ctx, id, vfs.CatalogQueryRequest{Query: query, Year: title.Year, Limit: limit}, false)
				for _, c := range page.Items {
					if seen[c.ID] || !title.matches(string(c.Kind), c.Year) {
						continue
					}
					seen[c.ID] = true
					row := catalogCardRow(c)
					row["match"] = title.matchLevel(c.Title, c.OriginalTitle)
					row["availability"] = "catalog"
					if src.ExternalOnly {
						row["availability"] = "external_only"
					}
					rows = append(rows, row)
				}
			} else if plugin, ok := p.(*vfs.PluginSource); ok && plugin.CanSearch() {
				var entries []vfs.Entry
				entries, err = plugin.Search(ctx, query)
				for _, entry := range entries {
					if seen[entry.Path] || !title.matches(entry.MediaKind, 0) {
						continue
					}
					seen[entry.Path] = true
					row := catalogEntry(entry)
					row["match"] = title.matchLevel(entry.Name)
					row["availability"] = "source_entry"
					if entry.IsDir {
						row["availability"] = "directory"
					}
					rows = append(rows, row)
				}
			} else {
				output["status"] = "unsupported"
				return output
			}
			if err != nil {
				break
			}
		}
	}
	output["items"] = rankDesktopMatches(rows, limit)
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		output["status"] = "timeout"
	case errors.Is(err, fs.ErrNotExist):
		output["status"] = "unavailable"
	case err != nil:
		output["status"] = "failed"
	case len(rows) > 0:
		output["status"] = "matched"
	default:
		output["status"] = "no_match"
	}
	return output
}
