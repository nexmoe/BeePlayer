package welcome

import (
	"slices"
	"strings"
)

// Apply custom category *bindings* to indexed cards, not the visible tab IDs.
// The same shared tab may refer to completely different raw source categories.
func (l catalogLayout) indexed(cards []MediaCard, cat LibraryCategory, scope string) []MediaCard {
	categories := map[string]string{}
	for _, b := range l.bindings[string(cat)] {
		categories[b.source.ID] = b.tab.Category
	}
	sel := catalogSelection{scope: scope}
	out := make([]MediaCard, 0, len(cards))
	for i := range cards {
		c := &cards[i]
		if !sel.matchesSource(c.SourceID) {
			continue
		}
		category := string(cat)
		if l.managed[c.SourceID] {
			category = categories[c.SourceID]
		}
		if catalogCategoryMatches(c, category) {
			out = append(out, *c)
		}
	}
	return out
}

func catalogCategoryMatches(c *MediaCard, category string) bool {
	switch LibraryCategory(category) {
	case CategoryAll:
		return true
	case CategoryMovies:
		return c.Kind == MediaMovie && !hasDedicatedCategory(c)
	case CategorySeries:
		return c.Kind == MediaSeries && !hasDedicatedCategory(c)
	case CategoryVideos:
		return c.Kind == MediaVideo && !hasDedicatedCategory(c)
	}
	if p := c.PluginLibrary; p != nil {
		for _, field := range p.Categories {
			if category == "category:"+field.ID || category == pluginCategoryPrefix+p.Provider+"/"+field.ID {
				return true
			}
		}
	}
	return false
}

func matchesCatalogFields(c *MediaCard, selection map[string]string) bool {
	for key, val := range selection {
		owner, raw, private := strings.Cut(key, "\x00")
		if private && owner != c.SourceID {
			return false
		}
		if c.PluginLibrary == nil {
			return false
		}
		matched := false
		for _, f := range c.PluginLibrary.Filters {
			if private && raw != f.ID || !private && key != c.PluginLibrary.Provider+"/"+f.ID {
				continue
			}
			for _, option := range strings.Split(val, "\x00") {
				if slices.Contains(f.Values, option) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

type catalogTitleKey struct {
	title string
	year  int
}

func movieGroupingKey(c *MediaCard) catalogTitleKey {
	if c.Kind != MediaMovie || c.Year <= 0 || c.Live || len(c.ExternalIDs) != 0 {
		return catalogTitleKey{}
	}
	return catalogTitleKey{strings.ToLower(strings.TrimSpace(c.Title)), c.Year}
}

func consistentIDs(a, b map[string]string) bool {
	for key, x := range a {
		if y := b[key]; y != "" && x != "" && x != y {
			return false
		}
	}
	return true
}

// Merge for display only. The first card owns the primary action, other IDs
// remain independent entry points. Never combine two cuts from a single source
// by name, or trust a provider-private ID as a cross-source identifier.
func mergeCatalogCards(cards []MediaCard) ([]MediaCard, map[string][]MediaCard) {
	type identity struct{ source, id string }
	type external struct {
		kind         MediaKind
		field, value string
	}
	exact := map[identity]int{}
	ext := map[external]int{}
	byTitle := map[catalogTitleKey]int{}
	ambiguous := map[catalogTitleKey]bool{}
	seen := map[struct {
		source string
		k      catalogTitleKey
	}]bool{}
	for i := range cards {
		k := movieGroupingKey(&cards[i])
		if k.title == "" {
			continue
		}
		key := struct {
			source string
			k      catalogTitleKey
		}{cards[i].SourceID, k}
		if seen[key] {
			ambiguous[k] = true
		}
		seen[key] = true
	}
	origins := map[string][]MediaCard{}
	out := cards[:0]
	for i := range cards {
		c := cards[i]
		ref := identity{c.SourceID, firstNonEmptyStr(c.CatalogID, c.ID)}
		idx, ok := exact[ref]
		if !ok {
			k := movieGroupingKey(&c)
			if k.title != "" && !ambiguous[k] {
				idx, ok = byTitle[k]
				if !ok {
					byTitle[k] = len(out)
				}
			}
			for _, field := range []string{"tmdb", "imdb", "tvdb", "douban", "bangumi"} {
				val := c.ExternalIDs[field]
				if val == "" {
					continue
				}
				if j, exists := ext[external{c.Kind, field, val}]; exists && out[j].SourceID != c.SourceID && consistentIDs(c.ExternalIDs, out[j].ExternalIDs) {
					if slices.ContainsFunc(origins[out[j].ID], func(o MediaCard) bool {
						return o.SourceID == c.SourceID || !consistentIDs(c.ExternalIDs, o.ExternalIDs)
					}) {
						continue
					}
					idx, ok = j, true
					break
				}
			}
		}
		if !ok {
			idx = len(out)
			out = append(out, c)
		} else if chosen := &out[idx]; chosen.ID != c.ID {
			if len(origins[chosen.ID]) == 0 {
				origins[chosen.ID] = []MediaCard{*chosen}
			}
			if !slices.ContainsFunc(origins[chosen.ID], func(o MediaCard) bool { return o.ID == c.ID }) {
				origins[chosen.ID] = append(origins[chosen.ID], c)
				chosen.MultipleSources = true
			}
		}
		exact[ref] = idx
		for field, val := range c.ExternalIDs {
			if val != "" {
				ext[external{c.Kind, field, val}] = idx
			}
		}
	}
	return out, origins
}
