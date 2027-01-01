package app

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type libraryProviders map[string]vfs.PluginLibrarySchema

func (a *Application) libraryProviders() libraryProviders {
	if a == nil || a.pluginHosts == nil {
		return nil
	}
	providers := make(libraryProviders)
	for _, binding := range a.pluginHosts.list("", "source") {
		if meta, ok := binding.data.(pluginSourceMeta); ok {
			providers[url.PathEscape(meta.pluginID)+"/"+url.PathEscape(meta.key)] = meta.library
		}
	}
	return providers
}

func (p libraryProviders) classify(c *vfs.PluginClassification) *vfs.PluginClassification {
	if c == nil {
		return nil
	}
	if schema, ok := p[c.Provider]; ok {
		return schema.ApplyCategories(c)
	}
	return c
}

func (p libraryProviders) groupedMovies() map[string]bool {
	var grouped map[string]bool
	for key, schema := range p {
		if schema.GroupMoviesByTitleYear {
			if grouped == nil {
				grouped = make(map[string]bool)
			}
			grouped[key] = true
		}
	}
	return grouped
}

// A projection of a single immutable catalog snapshot. Original IDs, playback
// records, offline copies and source paths are never rewritten.
type movieGroup struct {
	provider string
	item     library.MediaItem
	meta     catalogItemMetadata
	hasMeta  bool
	files    []library.MediaFile
	members  []string
	favorite bool
}

func (idx welcomeLibraryIndex) buildMovieGroups() map[string]*movieGroup {
	type identity struct {
		provider, title string
		year            int
	}
	type key struct {
		identity
		source string
	}
	type candidate struct {
		item     library.MediaItem
		meta     catalogItemMetadata
		file     library.MediaFile
		score    int
		enriched bool
	}
	groups := map[key][]candidate{}
	sources := map[identity]int{}
	orphans := map[identity][]string{}
	hasPredecoded := len(idx.itemMeta) == len(idx.items)
	for i, item := range idx.items {
		if item.Kind != "movie" || item.Year <= 0 || item.Title == "" {
			continue
		}
		var meta catalogItemMetadata
		if hasPredecoded {
			meta = idx.itemMeta[i]
		} else {
			meta = decodeCatalogItemMetadata(item.MetadataJSON)
		}
		if meta.PluginLibrary == nil {
			continue
		}
		title, edition := library.PluginMovieTitle(item.Title)
		year := item.Year
		if meta.PluginTitle != "" {
			title, edition = library.PluginMovieTitle(meta.PluginTitle)
			year = meta.PluginYear
		}
		if year <= 0 {
			continue
		}
		id := identity{meta.PluginLibrary.Provider, strings.ToLower(strings.Join(strings.Fields(title), " ")), year}
		files := idx.files[item.ID]
		if len(files) == 0 {
			orphans[id] = append(orphans[id], item.ID)
			continue
		}
		if len(files) != 1 {
			continue
		}
		file := files[0]
		k := key{id, file.SourceID}
		if len(groups[k]) == 0 {
			sources[id]++
		}
		score := 0
		if edition == "" {
			score += 50
		}
		for _, f := range meta.PluginLibrary.Filters {
			score += len(f.Values)
		}
		if item.PosterKey != "" {
			score += 10
		}
		enriched := item.ExternalIDsJSON != "" && item.ExternalIDsJSON != "{}" && item.ExternalIDsJSON != "null"
		if enriched {
			score += 100
		}
		if _, ok := idx.completedDownload(file); ok {
			score += 1000
		}
		if p := idx.progress[file.ID]; p.Watched || p.PositionSec > 0 {
			score += 2000
		}
		if idx.favorites[item.ID] {
			score += 4000
		}
		groups[k] = append(groups[k], candidate{item, meta, file, score, enriched})
	}
	out := map[string]*movieGroup{}
	for k, rows := range groups {
		// Old subscriptions can leave metadata without a file. Associate it
		// only when there is one unambiguous subscription for that film.
		var stale []string
		if sources[k.identity] == 1 {
			stale = orphans[k.identity]
		}
		if len(rows) == 1 && len(stale) == 0 {
			continue
		}
		slices.SortStableFunc(rows, func(a, b candidate) int {
			pa, pb := idx.progress[a.file.ID], idx.progress[b.file.ID]
			if !pa.LastPlayedAt.Equal(pb.LastPlayedAt) {
				return pb.LastPlayedAt.Compare(pa.LastPlayedAt)
			}
			if a.score != b.score {
				return b.score - a.score
			}
			return strings.Compare(a.file.ID, b.file.ID)
		})
		g := &movieGroup{provider: k.provider, item: rows[0].item}
		// Resume from the watched file, but keep metadata from the matched
		// edition when playback moves to another language or bitrate.
		matched := false
		for _, r := range rows {
			if r.item.ScrapeLocked {
				g.item = r.item
				break
			}
			if r.enriched && !matched {
				g.item = r.item
				matched = true
			}
		}
		if !g.item.ScrapeLocked {
			g.item.Title, _ = library.PluginMovieTitle(g.item.Title)
		}
		meta := library.DecodeMediaMetadata(g.item.MetadataJSON)
		for _, r := range rows {
			g.files = append(g.files, r.file)
			g.members = append(g.members, r.item.ID)
			if r.item.ID != g.item.ID {
				mergeClassification(meta.PluginLibrary, r.meta.PluginLibrary)
				g.item.Overview = firstNonempty(g.item.Overview, r.item.Overview)
				g.item.PosterKey = firstNonempty(g.item.PosterKey, r.item.PosterKey)
				g.item.BackdropKey = firstNonempty(g.item.BackdropKey, r.item.BackdropKey)
			}
		}
		g.hasMeta = true
		g.item.MetadataJSON = library.EncodeMediaMetadata(meta)
		g.meta = decodeCatalogItemMetadata(g.item.MetadataJSON)
		g.members = append(g.members, stale...)
		for _, id := range g.members {
			g.favorite = g.favorite || idx.favorites[id]
			out[id] = g
		}
	}
	return out
}

func mergeClassification(dst, src *vfs.PluginClassification) {
	for _, c := range src.Categories {
		if !slices.ContainsFunc(dst.Categories, func(d vfs.PluginLibraryField) bool { return d.ID == c.ID }) {
			dst.Categories = append(dst.Categories, c)
		}
	}
	for _, f := range src.Filters {
		i := slices.IndexFunc(dst.Filters, func(d vfs.PluginLibraryFilter) bool { return d.ID == f.ID })
		if i < 0 {
			dst.Filters = append(dst.Filters, f)
			continue
		}
		for _, v := range f.Values {
			if !slices.Contains(dst.Filters[i].Values, v) {
				dst.Filters[i].Values = append(dst.Filters[i].Values, v)
			}
		}
	}
}

func (idx welcomeLibraryIndex) movieGroup(id string) *movieGroup {
	g := idx.movies[id]
	if g != nil && idx.providers[g.provider].GroupMoviesByTitleYear {
		return g
	}
	return nil
}

func (idx welcomeLibraryIndex) groupMovieHits(hits []library.SearchResult, providers map[string]bool) []library.SearchResult {
	if len(providers) == 0 {
		return hits
	}
	if idx.movies == nil {
		idx.movies = idx.buildMovieGroups()
	}
	seen := make(map[string]bool)
	out := make([]library.SearchResult, 0, len(hits))
	for _, hit := range hits {
		if g := idx.movies[hit.Item.ID]; g != nil && providers[g.provider] {
			hit.Item = g.item
			if seen[hit.Item.ID] {
				continue
			}
			seen[hit.Item.ID] = true
		}
		out = append(out, hit)
	}
	return out
}
