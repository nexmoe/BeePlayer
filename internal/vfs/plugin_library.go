package vfs

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PluginLibrarySchema is declared once per provider. Only declared dimensions
// reach the native UI. The host owns their namespace and never evaluates JS
// when reading or filtering an indexed library.
type PluginLibrarySchema struct {
	Migrations             *LibraryMigrations   `json:"migrations,omitempty"`
	Catalog                *CatalogSchema       `json:"catalog,omitempty"`
	Layout                 *LibraryLayout       `json:"layout,omitempty"`
	PlaybackSourceFilter   string               `json:"playbackSourceFilter,omitempty"`
	ScrapeOnOpen           bool                 `json:"scrapeOnOpen,omitempty"`
	GroupMoviesByTitleYear bool                 `json:"groupMoviesByTitleYear,omitempty"`
	Categories             []PluginLibraryField `json:"categories,omitempty"`
	Filters                []PluginLibraryField `json:"filters,omitempty"`
}

type PluginCategoryMatch struct {
	Filter string `json:"filter"`
	Value  string `json:"value"`
}

type PluginLibraryField struct {
	// Category-only options. Match works with filters saved by older providers.
	Match    *PluginCategoryMatch `json:"match,omitempty"`
	Separate bool                 `json:"separate,omitempty"`
	ID       string               `json:"id"`
	Label    string               `json:"label"`
	// Assigned by the host. Each indexed entry stores only the fields it uses.
	Order int `json:"order,omitempty"`
}

type PluginLibraryFilter struct {
	PluginLibraryField
	Values []string `json:"values"`
}

type PluginClassification struct {
	Provider   string                `json:"provider"`
	Name       string                `json:"name"`
	Categories []PluginLibraryField  `json:"categories,omitempty"`
	Filters    []PluginLibraryFilter `json:"filters,omitempty"`
}

var libraryIDPattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$")

func validLibraryLabel(v string) bool {
	return v != "" && utf8.RuneCountInString(v) <= 64 && strings.IndexFunc(v, unicode.IsControl) == -1
}

// PlaybackSiteLabels returns display hints from a validated automatic stream.
// A manual switch still needs the catalog's list for this episode.
func (s *PluginSource) PlaybackSiteLabels(stream PluginStream) []string {
	caps, ok := s.CatalogCapabilities()
	if !ok || caps.Schema.PlaybackSourceFilter == "" || len(stream.Alternatives) == 0 {
		return nil
	}
	var sites []string
	for _, candidate := range append([]PluginStream{stream}, stream.Alternatives...) {
		label := candidate.SourceLabel
		if validLibraryLabel(label) && strings.TrimSpace(label) != "" && !slices.Contains(sites, label) {
			sites = append(sites, label)
		}
	}
	return sites
}

const maxCatalogCategories = 64

func (s PluginLibrarySchema) Validate() error {
	if s.PlaybackSourceFilter != "" && !slices.ContainsFunc(s.Filters, func(f PluginLibraryField) bool { return f.ID == s.PlaybackSourceFilter }) {
		return fmt.Errorf("playbackSourceFilter must reference a declared library filter")
	}
	for kind, fields := range [][]PluginLibraryField{s.Categories, s.Filters} {
		limit := 16
		if kind == 0 && s.Catalog != nil {
			limit = maxCatalogCategories
		}
		if len(fields) > limit {
			return fmt.Errorf("library supports up to %d fields of this kind", limit)
		}
		seen := make(map[string]bool, len(fields))
		for i, f := range fields {
			label := strings.TrimSpace(f.Label)
			if seen[f.ID] || !libraryIDPattern.MatchString(f.ID) || !validLibraryLabel(label) {
				return fmt.Errorf("invalid or duplicate library field %q", f.ID)
			}
			if kind == 1 && (f.Match != nil || f.Separate) {
				return fmt.Errorf("match and separate apply only to library categories")
			}
			if m := f.Match; m != nil {
				m.Value = strings.TrimSpace(m.Value)
				if !validLibraryLabel(m.Value) || !slices.ContainsFunc(s.Filters, func(d PluginLibraryField) bool { return d.ID == m.Filter }) {
					return fmt.Errorf("invalid category match for %q", f.ID)
				}
			}
			seen[f.ID] = true
			fields[i].Label = label
		}
	}
	return s.validateCatalogLayout()
}

func (s PluginLibrarySchema) Classify(pluginID, key, name string, entry Entry) *PluginClassification {
	if entry.IsDir || len(s.Categories)+len(s.Filters) == 0 {
		return nil
	}
	var c PluginClassification
	for i, d := range s.Filters {
		var values []string
		for _, raw := range entry.Filters[d.ID] {
			v := strings.TrimSpace(raw)
			if validLibraryLabel(v) && !slices.Contains(values, v) {
				values = append(values, v)
			}
			if len(values) == 32 {
				break
			}
		}
		if len(values) > 0 {
			d.Order = i
			c.Filters = append(c.Filters, PluginLibraryFilter{d, values})
		}
	}
	c.Categories = s.categoriesFor(c.Filters, func(id string) bool { return slices.Contains(entry.Categories, id) })
	if len(c.Categories)+len(c.Filters) == 0 {
		return nil
	}
	c.Provider = url.PathEscape(pluginID) + "/" + url.PathEscape(key)
	c.Name = name
	return &c
}

// ApplyCategories updates tabs from indexed values without invoking plugin
// callbacks or rewriting the catalog. Derived categories are recomputed on
// every schema change, even if their IDs were used by an older version.
func (s PluginLibrarySchema) ApplyCategories(c *PluginClassification) *PluginClassification {
	if c == nil {
		return nil
	}
	out := *c
	out.Categories = s.categoriesFor(c.Filters, func(id string) bool {
		return slices.ContainsFunc(c.Categories, func(old PluginLibraryField) bool { return old.ID == id && old.Match == nil })
	})
	return &out
}

func (s PluginLibrarySchema) categoriesFor(filters []PluginLibraryFilter, assigned func(string) bool) []PluginLibraryField {
	var categories []PluginLibraryField
	for i, d := range s.Categories {
		if match := d.Match; match != nil {
			if !slices.ContainsFunc(filters, func(f PluginLibraryFilter) bool {
				return f.ID == match.Filter && slices.Contains(f.Values, match.Value)
			}) {
				continue
			}
		} else if !assigned(d.ID) {
			continue
		}
		d.Order = i
		categories = append(categories, d)
	}
	return categories
}
