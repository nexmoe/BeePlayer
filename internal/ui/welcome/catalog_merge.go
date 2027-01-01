package welcome

import (
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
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

// UniqueWorkCards keeps the first available origin of a favorite. The
// caller passes an owned slice, as with mergeCatalogCards.
func UniqueWorkCards(cards []MediaCard) []MediaCard {
	out, _ := mergeCatalogCards(cards)
	return out
}

// The first card opens the work. Retain the other headers for automatic
// route discovery. Never combine two cuts from a single source by name,
// or trust a provider-private ID as a cross-source identifier.
func mergeCatalogCards(cards []MediaCard) ([]MediaCard, map[string][]MediaCard) {
	type identity struct{ source, id string }
	type sourceKey struct {
		source string
		key    model.WorkKey
	}
	type workRef struct {
		model.WorkIdentity
		id string
	}
	works := make([]workRef, len(cards))
	ambiguous := map[model.WorkKey]bool{}
	knownIDs := map[model.WorkKey]string{}
	seen := map[sourceKey]string{}
	for i := range cards {
		c := &cards[i]
		if c.Live || c.Kind != MediaMovie && c.Kind != MediaSeries {
			continue
		}
		works[i] = workRef{model.NewWorkIdentity(string(c.Kind), c.Title, c.OriginalTitle, c.Year, c.ExternalIDs), c.WorkID}
		for key := range works[i].Keys {
			// An unbound card cannot choose between two persisted works by
			// display name or by an ID those works happen to share.
			if c.WorkID != "" {
				if previous := knownIDs[key]; previous != "" && previous != c.WorkID {
					ambiguous[key] = true
				}
				knownIDs[key] = c.WorkID
			}
			if key.IsExternalID() {
				continue
			}
			k := sourceKey{c.SourceID, key}
			id := firstNonEmptyStr(c.CatalogID, c.ID)
			if old, ok := seen[k]; ok && old != id {
				ambiguous[key] = true
			}
			seen[k] = id
		}
	}
	exact := map[identity]int{}
	byID := map[string]int{}
	byWork := map[model.WorkKey]int{}
	members := map[int][]int{}
	origins := map[string][]MediaCard{}
	out := cards[:0]
	for i := range cards {
		c := cards[i]
		work := works[i]
		ref := identity{c.SourceID, firstNonEmptyStr(c.CatalogID, c.ID)}
		// Validate every origin, even for a known alias. A card missing IDs
		// must not bridge conflicting metadata or distinct persisted works.
		canJoin := func(j int, sameEntry bool) bool {
			if !sameEntry && (out[j].SourceID == c.SourceID || slices.ContainsFunc(origins[out[j].ID], func(o MediaCard) bool {
				return o.SourceID == c.SourceID
			})) {
				return false
			}
			for _, k := range members[j] {
				other := works[k]
				known := work.id != "" && other.id != ""
				if known && work.id != other.id {
					return false
				}
				if known || sameEntry {
					if (work.Kind != "" || other.Kind != "") && !work.Compatible(other.WorkIdentity) {
						return false
					}
				} else if match, strong := work.Match(other.WorkIdentity); !match ||
					(!strong && (len(c.ExternalTargets) > 0 || len(out[j].ExternalTargets) > 0)) {
					return false
				}
			}
			return true
		}
		idx, ok := exact[ref]
		if ok {
			ok = canJoin(idx, true)
		}
		if !ok && work.id != "" {
			if j, exists := byID[work.id]; exists && canJoin(j, false) {
				idx, ok = j, true
			}
		}
		if !ok {
			for key := range work.Keys {
				j, exists := byWork[key]
				if !exists || ambiguous[key] || !canJoin(j, false) {
					continue
				}
				idx, ok = j, true
				break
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
				if len(c.ExternalTargets) > 0 {
					merged := slices.Clone(chosen.ExternalTargets)
					for _, ref := range c.ExternalTargets {
						if !slices.ContainsFunc(merged, func(existing ExternalCatalogRef) bool { return existing.SourceID == ref.SourceID }) {
							merged = append(merged, ref)
						}
					}
					chosen.ExternalTargets = merged
				}
			}
		}
		exact[ref] = idx
		members[idx] = append(members[idx], i)
		if work.id != "" {
			if _, exists := byID[work.id]; !exists {
				byID[work.id] = idx
			}
		}
		for key := range work.Keys {
			byWork[key] = idx
		}
	}
	return out, origins
}
