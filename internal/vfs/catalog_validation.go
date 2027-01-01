package vfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func (c *CatalogSort) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &c.ID)
	}
	type wire CatalogSort
	return json.Unmarshal(b, (*wire)(c))
}

func (s PluginLibrarySchema) hasField(key string, fields []PluginLibraryField) bool {
	return slices.ContainsFunc(fields, func(f PluginLibraryField) bool { return f.ID == key })
}

func (s PluginLibrarySchema) validCategory(id string) bool {
	switch id {
	case "all", "movies", "series", "videos":
		return true
	}
	key, ok := strings.CutPrefix(id, "category:")
	return ok && s.hasField(key, s.Categories)
}

func (c *CatalogSchema) supportsCategory(id string) bool {
	return c != nil && (id == "all" || slices.Contains(c.Categories, id))
}

const homeSectionsSlot = "welcome.home.sections"

// HomeSectionAnchors lists the built-ins a source may target on Home.
// The anchor namespace differs from the slot ID.
func HomeSectionAnchors() []string {
	return []string{
		"builtin:welcome.home.continueWatching",
		"builtin:welcome.home.spotlight",
		"builtin:welcome.home.quickOpen",
		"builtin:welcome.home.recents",
		"builtin:welcome.home.recentlyPlayed",
		"builtin:welcome.home.recentlyAdded",
		"builtin:welcome.home.movies",
		"builtin:welcome.home.series",
		"builtin:welcome.home.videos",
		"builtin:welcome.home.favorites",
		"builtin:welcome.home.sources",
	}
}

func (s PluginLibrarySchema) validateHomeSection(m LibraryMutation) error {
	p := m.Placement
	if m.Field != "" || m.Control != "" || m.Tabs != nil ||
		m.Surface != nil || m.OverflowPriority != 0 || p.Group != "" {
		return errors.New("unsupported home section fields")
	}
	switch p.Position {
	case "before", "after":
		if !slices.Contains(HomeSectionAnchors(), p.Anchor) {
			return errors.New("invalid home section placement anchor")
		}
	case "", "start", "end", "first", "last":
		if p.Anchor != "" {
			return errors.New("home section anchor requires before or after")
		}
	default:
		return errors.New("invalid home section placement")
	}
	switch m.Kind {
	case "insert":
		if m.TargetAnchor != "" || !validLibraryLabel(m.Label) || strings.TrimSpace(m.Label) == "" {
			return errors.New("invalid home section label or target")
		}
		if !s.Catalog.supportsCategory(m.Category) {
			return errors.New("home section requires a supported catalog category")
		}
		if m.Presentation != "" && m.Presentation != "shelf" && m.Presentation != "ranking" {
			return errors.New("invalid presentation")
		}
		if b := m.Settings; b != nil {
			if *b == (HomeSectionSettings{}) {
				return errors.New("settings requires at least one preference key")
			}
			for _, key := range []string{b.Visible, b.Presentation, b.Order} {
				if key != "" && !libraryIDPattern.MatchString(key) {
					return fmt.Errorf("invalid home preference key %q", key)
				}
			}
		}
	case "hide", "reorder":
		if m.Label != "" || m.Category != "" || m.SharedKey != "" || !slices.Contains(HomeSectionAnchors(), m.TargetAnchor) {
			return errors.New("invalid home section target")
		}
		if m.Kind == "hide" && p != (LibraryPlacement{}) ||
			m.Kind == "reorder" && (p.Position == "" || p.Anchor == m.TargetAnchor) {
			return errors.New("invalid home section modification placement")
		}
	default:
		return errors.New("invalid home section mutation")
	}
	return nil
}

func (s PluginLibrarySchema) validateCatalogLayout() error {
	if m := s.Migrations; m != nil {
		if !libraryIDPattern.MatchString(m.Field) || len(m.Values) > 64 ||
			len(m.RetiredScan) > 64 {
			return errors.New("invalid subscription migrations")
		}
		for value, msg := range m.Values {
			if !validLibraryLabel(value) || strings.TrimSpace(msg) == "" || !cleanText(msg, 1024) {
				return errors.New("invalid subscription migration notice")
			}
		}
		if !labels(m.RetiredScan, 64) {
			return errors.New("invalid retired scan option")
		}
	}
	if c := s.Catalog; c != nil {
		if c.Version != 1 || c.Categories == nil || len(c.Categories) > maxCatalogCategories || len(c.Sorts) > 20 {
			return errors.New("invalid catalog v1 declaration")
		}
		for i, k := range c.Categories {
			if k == "all" || !s.validCategory(k) || slices.Contains(c.Categories[:i], k) {
				return errors.New("invalid catalog category")
			}
		}
		used := map[string]bool{}
		for _, sort := range c.Sorts {
			if used[sort.ID] {
				return errors.New("duplicate catalog sort")
			}
			used[sort.ID] = true
			switch sort.ID {
			case "title", "year", "rating", "relevance":
				if sort.Label != "" {
					return errors.New("standard sorts use host labels")
				}
			default:
				id, ok := strings.CutPrefix(sort.ID, "sort:")
				if !ok || !libraryIDPattern.MatchString(id) || !validLibraryLabel(sort.Label) {
					return errors.New("invalid catalog sort")
				}
			}
		}
	}
	l := s.Layout
	if s.Catalog != nil && s.Catalog.HomeOnly && (l == nil || l.Preset != "empty" ||
		len(l.Slots["welcome.library.tabs"]) != 0 || len(l.Slots["welcome.library.filters"]) != 0) {
		return errors.New("home-only catalogs require an empty library layout")
	}
	if l == nil {
		return nil
	}
	switch l.Preset {
	case "media", "minimal", "empty":
	default:
		return errors.New("invalid library preset")
	}
	for slot, rows := range l.Slots {
		tabs := slot == "welcome.library.tabs"
		if (!tabs && slot != "welcome.library.filters" && slot != homeSectionsSlot) || len(rows) > 64 {
			return errors.New("invalid library slot")
		}
		used := map[string]bool{}
		shared := map[string]bool{}
		for _, m := range rows {
			if used[m.ID] || !libraryIDPattern.MatchString(m.ID) {
				return errors.New("invalid or duplicate library mutation id")
			}
			used[m.ID] = true
			if (m.Presentation != "" || m.Settings != nil) && (slot != homeSectionsSlot || m.Kind != "insert") {
				return errors.New("presentation and settings require a home section insert")
			}
			if m.Kind == "insert" && (tabs || slot == homeSectionsSlot) && m.SharedKey != "" {
				if shared[m.SharedKey] || !libraryIDPattern.MatchString(m.SharedKey) {
					return fmt.Errorf("invalid or duplicate sharedKey in %s", slot)
				}
				shared[m.SharedKey] = true
			}
			if slot == homeSectionsSlot {
				if err := s.validateHomeSection(m); err != nil {
					return fmt.Errorf("home section %q: %w", m.ID, err)
				}
				continue
			}
			prefix := "builtin:" + slot + "."
			if p := m.Placement; p.Position != "" {
				switch p.Position {
				case "before", "after":
					if !strings.HasPrefix(p.Anchor, prefix) {
						return errors.New("invalid library placement anchor")
					}
				case "start", "end", "first", "last":
				default:
					return errors.New("invalid library placement")
				}
			}
			if len(m.Tabs) > 64 || tabs && len(m.Tabs) > 0 {
				return errors.New("invalid library tab scope")
			}
			for _, id := range m.Tabs {
				if !libraryIDPattern.MatchString(id) {
					return errors.New("invalid tab id")
				}
			}
			switch m.Kind {
			case "hide", "reorder":
				if !strings.HasPrefix(m.TargetAnchor, prefix) || !libraryIDPattern.MatchString(strings.TrimPrefix(m.TargetAnchor, prefix)) ||
					m.Kind == "reorder" && m.Placement.Position == "" {
					return errors.New("invalid library target")
				}
			case "insert":
				if !validLibraryLabel(strings.TrimSpace(m.Label)) {
					return errors.New("invalid library item label")
				}
				if a := m.Surface; a != nil && (a.Mode != "sdui" || !ValidCatalogPath(a.Entry)) {
					return errors.New("invalid library surface")
				}
				if tabs {
					if !s.validCategory(m.Category) || m.Field != "" {
						return errors.New("invalid library tab category")
					}
				} else {
					key, custom := strings.CutPrefix(m.Field, "filter:")
					if custom && !s.hasField(key, s.Filters) || !custom && !slices.Contains([]string{"genre", "region", "decade", "year", "rating", "sort", "source"}, m.Field) {
						return errors.New("unknown library filter")
					}
					if m.Control != "" && m.Control != "select" && m.Control != "chips" && !(custom && m.Control == "multi-select") {
						return errors.New("invalid filter control")
					}
				}
			default:
				return errors.New("invalid library mutation")
			}
		}
	}
	return nil
}

func (s PluginLibrarySchema) ValidateCatalogBinding(scan, list, browse, search, detail bool, allowed func(string) bool) error {
	if s.Catalog == nil {
		if browse || search || detail {
			return errors.New("catalog callbacks require library.catalog")
		}
	} else if s.Catalog.HomeOnly && (scan || list || search || !browse) {
		return errors.New("home-only catalogs require queryCatalog, scan:false and no search or scan callbacks")
	} else if !detail || (!browse && !search) || scan && !list {
		return errors.New("catalog requires browse or search, detail, and explicit scan:false or listForScan")
	}
	if s.Layout != nil {
		for slot, mutations := range s.Layout.Slots {
			for _, m := range mutations {
				if slot == homeSectionsSlot && m.Kind == "insert" && !browse {
					return errors.New("inserting a home section requires queryCatalog")
				}
				perm := "ui-slots"
				if m.Kind != "insert" {
					perm = "ui-modify"
				}
				if allowed == nil || !allowed(perm) {
					return fmt.Errorf("library layout requires %s: %w", perm, fs.ErrPermission)
				}
			}
		}
	}
	return nil
}

func ScanAllowed(p Provider) bool {
	s, ok := p.(interface{ ScanAllowed() bool })
	return !ok || s.ScanAllowed()
}

func (s *PluginSource) ScanAllowed() bool { return s.opts.ScanAllowed == nil || s.opts.ScanAllowed() }

func (s *PluginSource) CatalogCapabilities() (CatalogCapabilities, bool) {
	if s.opts.CatalogCapabilities == nil {
		return CatalogCapabilities{}, false
	}
	return s.opts.CatalogCapabilities()
}

func cleanText(v string, n int) bool {
	return len(v) <= n && utf8.ValidString(v) && strings.IndexFunc(v, unicode.IsControl) < 0
}

func ValidCatalogID(v string) bool {
	return strings.TrimSpace(v) != "" && cleanText(v, 512) && !strings.ContainsAny(v, "?#@") && !strings.Contains(v, "://")
}

func ValidCatalogPath(v string) bool {
	clean, err := CleanPath(v)
	if err != nil || clean != v || v == "" || !cleanText(v, 2048) {
		return false
	}
	for i := 0; i < 3; i++ {
		if strings.ContainsAny(v, "?#@\\") || strings.Contains(v, "://") || !cleanText(v, 2048) {
			return false
		}
		if clean, err := CleanPath(v); err != nil || clean != v {
			return false
		}
		decoded, err := url.PathUnescape(v)
		if err != nil || decoded == v {
			return true
		}
		v = decoded
	}
	return false
}

func labels(vs []string, limit int) bool {
	if len(vs) > limit {
		return false
	}
	for _, v := range vs {
		if !validLibraryLabel(v) {
			return false
		}
	}
	return true
}

func (s PluginLibrarySchema) validFilters(f map[string][]string) bool {
	if len(f) > 16 {
		return false
	}
	for k, vs := range f {
		if !s.hasField(k, s.Filters) || !labels(vs, 32) {
			return false
		}
	}
	return true
}

func (c CatalogCapabilities) ValidateQuery(r CatalogQueryRequest) error {
	spec := c.Schema.Catalog
	if spec == nil ||
		r.Query == "" && (!c.Browse || r.SourceItemsOnly) || r.Query != "" && (!c.Search || strings.TrimSpace(r.Query) == "") ||
		!spec.supportsCategory(r.Category) ||
		r.Limit < 1 || r.Limit > 100 || r.Year < 0 || r.Year > 9999 ||
		!cleanText(r.Cursor, 4096) || !cleanText(r.Query, 1024) ||
		!cleanText(r.Genre, 256) || !cleanText(r.Region, 256) || !c.Schema.validFilters(r.Filters) {
		return fs.ErrInvalid
	}
	if r.Sort != "" && !slices.ContainsFunc(spec.Sorts, func(s CatalogSort) bool { return s.ID == r.Sort }) {
		return fs.ErrInvalid
	}
	return nil
}

func (s *PluginSource) cleanCard(c *CatalogCard, schema PluginLibrarySchema) bool {
	if !ValidCatalogID(c.ID) || strings.TrimSpace(c.Title) == "" || !cleanText(c.Title, 1024) ||
		!slices.Contains([]string{"movie", "series", "video"}, c.MediaKind) ||
		len(c.Categories) > 16 || len(c.ExternalIDs) > 16 || !schema.validFilters(c.Filters) {
		return false
	}
	for _, id := range c.Categories {
		if !schema.hasField(id, schema.Categories) {
			return false
		}
	}
	for k, id := range c.ExternalIDs {
		if !libraryIDPattern.MatchString(k) || !ValidCatalogID(id) {
			return false
		}
	}
	for _, v := range []string{c.OriginalTitle, c.Subtitle, c.Tagline, c.Status, c.Creator, c.Resolution, c.HDRFormat, c.VideoCodec, c.AudioCodec} {
		if !cleanText(v, 1024) {
			return false
		}
	}
	for _, vs := range [][]string{c.Genres, c.Countries, c.Directors, c.Cast} {
		if !labels(vs, 128) {
			return false
		}
	}
	c.Overview = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, c.Overview)
	if len(c.Overview) > 32768 || c.Rating < 0 || c.Rating > 10 || c.Year < 0 || c.Year > 9999 || c.RuntimeSec < 0 || c.RuntimeSec > 365*86400 {
		return false
	}
	c.ArtworkURL = s.artwork(c.ArtworkURL)
	c.BackdropURL = s.artwork(c.BackdropURL)
	return true
}

func (s *PluginSource) QueryCatalog(ctx context.Context, r CatalogQueryRequest) (CatalogPage, error) {
	if r.Query != "" {
		return CatalogPage{}, fs.ErrInvalid
	}
	return s.catalogPage(ctx, r, s.opts.QueryCatalog)
}

func (s *PluginSource) SearchCatalog(ctx context.Context, r CatalogSearchRequest) (CatalogPage, error) {
	if r.Query == "" {
		return CatalogPage{}, fs.ErrInvalid
	}
	return s.catalogPage(ctx, r, s.opts.SearchCatalog)
}

func (s *PluginSource) catalogPage(ctx context.Context, r CatalogQueryRequest, fn func(context.Context, CatalogQueryRequest) (CatalogPage, error)) (CatalogPage, error) {
	caps, ok := s.CatalogCapabilities()
	if !ok || fn == nil || caps.ValidateQuery(r) != nil {
		return CatalogPage{}, fs.ErrInvalid
	}
	p, err := fn(ctx, r)
	if err != nil {
		return CatalogPage{}, err
	}
	if p.Items == nil || len(p.Items) > r.Limit || !cleanText(p.NextCursor, 4096) {
		return CatalogPage{}, fs.ErrInvalid
	}
	f := p.Facets
	if !labels(f.Genres, 128) || !labels(f.Regions, 128) ||
		!caps.Schema.validFilters(f.Filters) || len(f.Years) > 256 ||
		slices.ContainsFunc(f.Years, func(y int) bool { return y <= 0 || y > 9999 }) {
		p.Facets = CatalogFacets{}
	}
	seen := map[string]bool{}
	items := make([]CatalogCard, 0, len(p.Items))
	for _, c := range p.Items {
		if !seen[c.ID] && s.cleanCard(&c, caps.Schema) {
			seen[c.ID] = true
			items = append(items, c)
		}
	}
	p.Items = items
	return p, nil
}

func (s *PluginSource) cleanSeason(cs *CatalogSeason) bool {
	if cs.Number < 0 || cs.Number > 9999 || cs.EpisodeCount < 0 || cs.EpisodeCount > 1000000 || len(cs.ExternalIDs) > 16 {
		return false
	}
	if len(cs.ListingIDs) > 20 || slices.ContainsFunc(cs.ListingIDs, func(id string) bool { return !ValidCatalogID(id) }) {
		return false
	}
	if len(cs.UnavailableSpecials) > 100 {
		cs.UnavailableSpecials = nil
	}
	cs.UnavailableSpecials = slices.DeleteFunc(slices.Clone(cs.UnavailableSpecials), func(sp CatalogSpecial) bool {
		_, err := time.Parse(time.DateOnly, sp.AirDate)
		return err != nil || !cleanText(sp.Name, 1024) || strings.TrimSpace(sp.Name) == ""
	})
	for k, id := range cs.ExternalIDs {
		if !libraryIDPattern.MatchString(k) || !ValidCatalogID(id) {
			return false
		}
	}
	for _, v := range []string{cs.Title, cs.DisplayTitle, cs.OriginalTitle, cs.Tagline, cs.Status, cs.Creator, cs.Resolution, cs.HDRFormat, cs.VideoCodec, cs.AudioCodec} {
		if !cleanText(v, 1024) {
			return false
		}
	}
	for _, vs := range [][]string{cs.Genres, cs.Countries, cs.Directors, cs.Cast} {
		if !labels(vs, 128) {
			return false
		}
	}
	cs.Overview = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, cs.Overview)
	if len(cs.Overview) > 32768 || cs.Rating < 0 || cs.Rating > 10 || cs.Year < 0 || cs.Year > 9999 || cs.RuntimeSec < 0 || cs.RuntimeSec > 365*86400 {
		return false
	}
	cs.ArtworkURL = s.artwork(cs.ArtworkURL)
	cs.BackdropURL = s.artwork(cs.BackdropURL)
	return true
}

func (s *PluginSource) GetCatalogDetail(ctx context.Context, r CatalogDetailRequest) (CatalogDetail, error) {
	caps, ok := s.CatalogCapabilities()
	if !ok || caps.Schema.Catalog == nil || s.opts.GetCatalogDetail == nil ||
		!ValidCatalogID(r.ID) ||
		r.Season < 0 || r.Season > 9999 ||
		!cleanText(r.Cursor, 4096) ||
		r.Limit < 1 || r.Limit > 200 ||
		r.AnchorPath != "" && !ValidCatalogPath(r.AnchorPath) {
		return CatalogDetail{}, fs.ErrInvalid
	}
	d, err := s.opts.GetCatalogDetail(ctx, r)
	if err != nil {
		return CatalogDetail{}, err
	}
	for i := range d.Seasons {
		d.Seasons[i].ListingIDs = nil
	}
	return s.validateDetail(d, r.ID, r.Limit, caps.Schema)
}

// ValidateCachedDetail reapplies current provider permissions to an assembled
// season. A cached season can contain several validated 200-episode pages.
func (s *PluginSource) ValidateCachedDetail(id string, d CatalogDetail) (CatalogDetail, error) {
	caps, ok := s.CatalogCapabilities()
	if !ok || caps.Schema.Catalog == nil || len(d.Episodes) == 0 {
		return CatalogDetail{}, fs.ErrInvalid
	}
	clean, err := s.validateDetail(d, id, len(d.Episodes), caps.Schema)
	if err != nil || len(clean.Episodes) != len(d.Episodes) || len(clean.Seasons) != len(d.Seasons) {
		return CatalogDetail{}, fs.ErrInvalid
	}
	return clean, nil
}

func (s *PluginSource) validateDetail(d CatalogDetail, id string, limit int, schema PluginLibrarySchema) (CatalogDetail, error) {
	if d.Card.ID != id || !s.cleanCard(&d.Card, schema) ||
		d.DefaultSeason < 0 || d.DefaultSeason > 9999 || len(d.Seasons) > 200 ||
		d.Episodes == nil || len(d.Episodes) > limit ||
		!cleanText(d.NextCursor, 4096) || !cleanText(d.UnavailableReason, 1024) {
		return CatalogDetail{}, fs.ErrInvalid
	}
	if len(d.Seasons) > 0 {
		seenSeasons := map[int]bool{}
		seasons := make([]CatalogSeason, 0, len(d.Seasons))
		for _, cs := range d.Seasons {
			if seenSeasons[cs.Number] || !s.cleanSeason(&cs) {
				continue
			}
			seenSeasons[cs.Number] = true
			seasons = append(seasons, cs)
		}
		d.Seasons = seasons
	}
	seen := map[string]bool{}
	entries := make([]CatalogEpisode, 0, len(d.Episodes))
	for _, e := range d.Episodes {
		if !ValidCatalogPath(e.Path) || seen[e.Path] || strings.TrimSpace(e.Name) == "" ||
			!cleanText(e.Name, 1024) ||
			e.Season < 0 || e.Season > 9999 || e.Episode < 0 || e.Episode > 1000000 ||
			!labels(e.Sources, 32) || len(e.Sources) > 0 && schema.PlaybackSourceFilter == "" {
			continue
		}
		if e.AirDate != "" {
			if _, err := time.Parse(time.DateOnly, e.AirDate); err != nil {
				e.AirDate = ""
			}
		}
		e.Special = e.Special && e.Episode == 0
		seen[e.Path] = true
		e.ArtworkURL = s.artwork(e.ArtworkURL)
		entries = append(entries, e)
	}
	if len(entries) == 0 && (len(d.Episodes) > 0 || d.UnavailableReason == "" && d.NextCursor == "") {
		return CatalogDetail{}, fs.ErrInvalid
	}
	d.Episodes = entries
	return d, nil
}
