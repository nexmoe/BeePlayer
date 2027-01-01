package welcome

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Category and filter keys are provider-scoped. Two plugins may use the same
// field IDs, and a plugin cannot accidentally select a native category.
const pluginCategoryPrefix = "plugin:"

func hiddenDemoLibraryCategory(provider, category string) bool {
	return provider == "org.beeplayer.opencinema/opencinema" &&
		(category == "cinema" || category == "hls")
}

func hasLiveCategory(card *MediaCard) bool {
	return card.Live && card.PluginLibrary != nil && len(card.PluginLibrary.Categories) != 0
}

// Only move cards out of their native type tab if a replacement exists.
// All Media, favorites, recent items and the playback kind remain unchanged.
func hasDedicatedCategory(card *MediaCard) bool {
	p := card.PluginLibrary
	if p == nil {
		return false
	}
	for _, category := range p.Categories {
		if category.Separate || card.Live {
			return true
		}
	}
	return false
}

func nativeTypeCards(cards []MediaCard) []MediaCard {
	for i := range cards {
		if hasDedicatedCategory(&cards[i]) {
			out := make([]MediaCard, i, len(cards))
			copy(out, cards[:i])
			for j := i + 1; j < len(cards); j++ {
				if !hasDedicatedCategory(&cards[j]) {
					out = append(out, cards[j])
				}
			}
			return out
		}
	}
	return cards
}

func pluginCategoryCards(all []MediaCard, cat LibraryCategory) []MediaCard {
	var out []MediaCard
	for i := range all {
		p := all[i].PluginLibrary
		if p == nil {
			continue
		}
		for _, c := range p.Categories {
			if pluginCategoryPrefix+p.Provider+"/"+c.ID == string(cat) && !hiddenDemoLibraryCategory(p.Provider, c.ID) {
				out = append(out, all[i])
				break
			}
		}
	}
	return out
}

func pluginCategoryTabs(all []MediaCard, builtins []tvTabOption) []tvTabOption {
	type tabPosition struct {
		provider string
		order    int
	}
	positions := map[string]tabPosition{}
	counts := map[string]int{}
	names := map[string]string{}
	for _, o := range builtins {
		counts[o.label]++
	}
	var tabs []tvTabOption
	for i := range all {
		p := all[i].PluginLibrary
		if p == nil {
			continue
		}
		for _, c := range p.Categories {
			if hiddenDemoLibraryCategory(p.Provider, c.ID) {
				continue
			}
			id := pluginCategoryPrefix + p.Provider + "/" + c.ID
			if _, ok := positions[id]; ok {
				continue
			}
			positions[id] = tabPosition{p.Provider, c.Order}
			names[id] = p.Name
			counts[c.Label]++
			tabs = append(tabs, tvTabOption{id: id, label: c.Label})
		}
	}
	for i, t := range tabs {
		if counts[t.label] > 1 {
			tabs[i].label = t.label + " · " + names[t.id]
		}
	}
	slices.SortFunc(tabs, func(a, b tvTabOption) int {
		x, y := positions[a.id], positions[b.id]
		return cmp.Or(strings.Compare(x.provider, y.provider), cmp.Compare(x.order, y.order), strings.Compare(a.id, b.id))
	})
	return tabs
}

type libraryFacet struct {
	key, label, provider string
	order                int
	options              []string
	seen                 map[string]bool
}

func parseFacetYear(v string) (year int, exact bool, ok bool) {
	s := strings.TrimSpace(v)
	if len(s) < 4 {
		return 0, false, false
	}
	for i := 0; i < 4; i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false, false
		}
	}
	y, err := strconv.Atoi(s[:4])
	if err != nil || y < 1000 || y > 9999 {
		return 0, false, false
	}
	rest := strings.TrimSpace(s[4:])
	if rest == "" {
		return y, true, true
	}
	switch rest {
	case "年", "s", "S", "年代":
		return y, false, true
	}
	if strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, "–") || strings.HasPrefix(rest, "~") {
		return y, false, true
	}
	return 0, false, false
}

func isDecadeFacet(f libraryFacet) bool {
	id := pluginFacetFieldID(f)
	return id == "decade" || id == "decades"
}

func isExactYearFacet(f libraryFacet) bool {
	if isDecadeFacet(f) {
		return false
	}
	switch pluginFacetFieldID(f) {
	case "year", "years", "release_year", "releaseyear", "pub_year", "pubyear",
		"air_year", "airyear", "vod_year", "vodyear":
		return true
	}
	lbl := strings.ToLower(strings.TrimSpace(f.label))
	if base, _, ok := strings.Cut(lbl, " · "); ok {
		lbl = strings.TrimSpace(base)
	}
	if lbl == "年代" || lbl == "연도" || strings.Contains(lbl, "年份") || strings.Contains(lbl, "year") {
		return true
	}
	if len(f.options) == 0 {
		return false
	}
	for _, opt := range f.options {
		if _, _, ok := parseFacetYear(opt); !ok {
			return false
		}
	}
	return true
}

func sortYearFacetOptions(opts []string) {
	slices.SortFunc(opts, func(a, b string) int {
		ya, exactA, okA := parseFacetYear(a)
		yb, exactB, okB := parseFacetYear(b)
		if okA != okB {
			if okA {
				return -1
			}
			return 1
		}
		if okA {
			if ya != yb {
				return yb - ya
			}
			if exactA != exactB {
				if exactA {
					return -1
				}
				return 1
			}
		}
		return strings.Compare(a, b)
	})
}

func libraryFacets(cards []MediaCard) []libraryFacet {
	byID := map[string]int{}
	labels := map[string]int{}
	names := map[string]string{}
	var out []libraryFacet
	for i := range cards {
		p := cards[i].PluginLibrary
		if p == nil {
			continue
		}
		for _, f := range p.Filters {
			key := p.Provider + "/" + f.ID
			idx, exists := byID[key]
			if !exists {
				idx = len(out)
				byID[key] = idx
				labels[f.Label]++
				names[key] = p.Name
				out = append(out, libraryFacet{key: key, label: f.Label, provider: p.Provider, order: f.Order, seen: map[string]bool{}})
			}
			field := &out[idx]
			for _, v := range f.Values {
				if !field.seen[v] {
					field.seen[v] = true
					field.options = append(field.options, v)
				}
			}
		}
	}
	for i := range out {
		f := &out[i]
		if isDecadeFacet(*f) || isExactYearFacet(*f) {
			sortYearFacetOptions(f.options)
		} else {
			slices.Sort(f.options)
		}
		if labels[f.label] > 1 {
			f.label += " · " + names[f.key]
		}
	}
	slices.SortFunc(out, func(a, b libraryFacet) int {
		return cmp.Or(strings.Compare(a.provider, b.provider), cmp.Compare(a.order, b.order), strings.Compare(a.key, b.key))
	})
	return out
}

func filterPluginCards(cards []MediaCard, selected map[string]string) []MediaCard {
	if len(selected) == 0 {
		return cards
	}
	out := make([]MediaCard, 0, min(len(cards), 64))
	for i := range cards {
		p := cards[i].PluginLibrary
		if p == nil {
			continue
		}
		matches := 0
		for _, f := range p.Filters {
			if v, ok := selected[p.Provider+"/"+f.ID]; ok && slices.Contains(f.Values, v) {
				matches++
			}
		}
		if matches == len(selected) {
			out = append(out, cards[i])
		}
	}
	return out
}

// validLibraryFacets prunes stale plugin facet selections against the fields
// actually present in the active category.
func (w *WelcomeWindow) validLibraryFacets(fields []libraryFacet) map[string]string {
	if len(fields) == 0 {
		return nil
	}
	selected := w.libraryFacets.Get()
	var valid map[string]string
	for _, field := range fields {
		if v := selected[field.key]; field.seen[v] {
			if valid == nil {
				valid = map[string]string{}
			}
			valid[field.key] = v
		}
	}
	return valid
}

func (w *WelcomeWindow) setLibraryFacetValue(valid map[string]string, field libraryFacet, value string) {
	if valid[field.key] == value {
		return
	}
	next := maps.Clone(valid)
	if next == nil {
		next = map[string]string{}
	}
	// Filters from different providers cannot intersect.
	for k := range next {
		if !strings.HasPrefix(k, field.provider+"/") {
			delete(next, k)
		}
	}
	if value == "" {
		delete(next, field.key)
	} else {
		next[field.key] = value
	}
	w.libraryFacets.Set(next)
}

func (w *WelcomeWindow) resetLibraryFilters() {
	w.libraryFacets.Set(nil)
	w.libraryFilter.Set(FilterAll)
	w.libraryGenre.Set("")
	w.libraryRegion.Set("")
	w.libraryDecade.Set(0)
	w.libraryYear.Set(0)
	w.libraryRating.Set("")
}
