package streaming

import (
	"cmp"
	"context"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func (p *Provider) QueryCatalog(ctx context.Context, r vfs.CatalogQueryRequest) (vfs.CatalogPage, error) {
	if r.Query != "" {
		return vfs.CatalogPage{}, fs.ErrInvalid
	}
	return p.page(ctx, r)
}
func (p *Provider) SearchCatalog(ctx context.Context, r vfs.CatalogSearchRequest) (vfs.CatalogPage, error) {
	if r.Query == "" {
		return vfs.CatalogPage{}, fs.ErrInvalid
	}
	return p.page(ctx, r)
}

func (p *Provider) page(ctx context.Context, r vfs.CatalogQueryRequest) (vfs.CatalogPage, error) {
	var out vfs.CatalogPage
	r.Category = cmp.Or(r.Category, "all")
	r.Limit = cmp.Or(r.Limit, 30)
	if err := p.caps.ValidateQuery(r); err != nil {
		return out, err
	}
	if err := p.check(ctx); err != nil {
		return out, err
	}
	idx, err := indexes[p.kind]()
	if err != nil {
		return out, err
	}
	start := 0
	if r.Cursor != "" {
		start, err = strconv.Atoi(r.Cursor)
		if err != nil || start <= 0 || strconv.Itoa(start) != r.Cursor || start >= len(idx.works) {
			return out, fs.ErrInvalid
		}
	}
	zh := strings.HasPrefix(r.Language, "zh")
	query := strings.ToLower(strings.TrimSpace(r.Query))
	// Sort positions only, leaving the bundled ranking intact for other readers.
	var matches []int
	for i, w := range idx.works {
		if i%512 == 0 {
			if err := p.check(ctx); err != nil {
				return out, err
			}
		}
		if r.Category == "movies" && w.kind() != "movie" || r.Category == "series" && w.kind() != "series" || r.Year != 0 && w.year != r.Year {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(w.en), query) && !strings.Contains(strings.ToLower(w.zh), query) && query != w.imdb && query != w.id {
			continue
		}
		matches = append(matches, i)
		if r.Sort == "" && len(matches) > start+r.Limit {
			break
		}
	}
	if start > 0 && start >= len(matches) {
		return out, fs.ErrInvalid
	}
	if r.Sort != "" {
		slices.SortStableFunc(matches, func(i, j int) int {
			a, b := idx.works[i], idx.works[j]
			if r.Sort == "year" {
				return cmp.Compare(b.year, a.year)
			}
			return strings.Compare(a.title(zh), b.title(zh))
		})
	}
	end := min(start+r.Limit, len(matches))
	out.Items = make([]vfs.CatalogCard, 0, end-start)
	for _, i := range matches[start:end] {
		out.Items = append(out.Items, idx.works[i].card(zh))
	}
	if end < len(matches) {
		out.NextCursor = strconv.Itoa(end)
	}
	return out, p.check(ctx)
}
