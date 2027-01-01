package vfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"testing"
)

func TestCatalogSchemaAndPermissions(t *testing.T) {
	for _, raw := range []string{
		`{"catalog":{"version":2,"categories":[]}}`,
		`{"catalog":{"version":1,"categories":["all"]}}`,
		`{"catalog":{"version":1,"categories":["category:undeclared"]}}`,
		`{"catalog":{"version":1,"categories":["series","series"]}}`,
		`{"catalog":{"version":1,"categories":[],"sorts":["unknown"]}}`,
		`{"layout":{"preset":"other"}}`,
		`{"layout":{"preset":"minimal","slots":{"welcome.library.tabs":[{"id":"hide","kind":"hide","targetAnchor":"builtin:welcome.library.filters.year"}]}}}`,
		`{"layout":{"preset":"media","slots":{"welcome.library.filters":[{"kind":"insert","id":"extra","label":"Test","field":"filter:unknown"}]}}}`,
		`{"layout":{"preset":"empty","slots":{"welcome.library.tabs":[{"id":"a","kind":"insert","label":"A","category":"movies","sharedKey":"same"},{"id":"b","kind":"insert","label":"B","category":"series","sharedKey":"same"}]}}}`,
		`{"layout":{"preset":"minimal","slots":{"welcome.library.tabs":[{"kind":"insert","id":"extra","label":"Test","category":"series","surface":{"mode":"webview","entry":"bad"}}]}}}`,
		`{"layout":{"preset":"media","slots":{"welcome.library.tabs":[{"kind":"insert","id":"extra","label":"Test","category":"movies","presentation":"ranking"}]}}}`,
		`{"layout":{"preset":"media","slots":{"welcome.library.filters":[{"kind":"insert","id":"extra","label":"Test","field":"year","presentation":"shelf"}]}}}`,
		`{"layout":{"preset":"media","slots":{"welcome.library.tabs":[{"kind":"insert","id":"extra","label":"Test","category":"movies","settings":{"visible":"showMovies"}}]}}}`,
		`{"layout":{"preset":"media","slots":{"welcome.library.filters":[{"kind":"insert","id":"extra","label":"Test","field":"year","settings":{"order":"homeOrder"}}]}}}`,
	} {
		var s PluginLibrarySchema
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatal(err)
		}
		if s.Validate() == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	var s PluginLibrarySchema
	err := json.Unmarshal([]byte(`{"catalog":{"version":1,"categories":["movies"],"sorts":["rating",{"id":"sort:hot","label":"热门"}]},"layout":{"preset":"media","slots":{"welcome.library.tabs":[{"kind":"insert","id":"extra","label":"Test","category":"movies"}],"welcome.library.filters":[{"kind":"hide","id":"remove","targetAnchor":"builtin:welcome.library.filters.year"}]}}}`), &s)
	if err != nil || s.Validate() != nil {
		t.Fatal(err, s.Validate())
	}
	for _, perm := range []string{"ui-slots", "ui-modify"} {
		if err := s.ValidateCatalogBinding(false, false, true, false, true, func(v string) bool { return v == perm }); !errors.Is(err, fs.ErrPermission) {
			t.Fatal("missing slot permission was accepted")
		}
	}
	allow := func(string) bool { return true }
	for _, b := range []struct{ scan, list, browse, search, detail, want bool }{
		{false, false, true, false, true, true}, {false, false, false, true, true, true}, {true, true, true, true, true, true},
		{true, false, true, true, true, false}, {false, false, false, false, true, false}, {false, false, true, true, false, false},
	} {
		if err := s.ValidateCatalogBinding(b.scan, b.list, b.browse, b.search, b.detail, allow); (err == nil) != b.want {
			t.Fatal(b, err)
		}
	}
}

func TestHomeSectionSchemaAndBinding(t *testing.T) {
	var s PluginLibrarySchema
	err := json.Unmarshal([]byte(`{
	  "categories":[{"id":"trending","label":"Trending"}],
	  "catalog":{"version":1,"categories":["movies","series","videos","category:trending"]},
	  "layout":{"preset":"media","slots":{"welcome.home.sections":[
	    {"id":"hot","kind":"insert","label":"Trending","category":"category:trending",
	     "placement":{"position":"before","anchor":"builtin:welcome.home.recentlyAdded","priority":5}},
	    {"id":"hide","kind":"hide","targetAnchor":"builtin:welcome.home.movies"},
	    {"id":"move","kind":"reorder","targetAnchor":"builtin:welcome.home.series",
	     "placement":{"position":"after","anchor":"builtin:welcome.home.sources"}}
	  ]}}
	}`), &s)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	allow := func(string) bool { return true }
	if err := s.ValidateCatalogBinding(false, false, true, false, true, allow); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateCatalogBinding(false, false, false, true, true, allow); err == nil {
		t.Fatal("search-only provider inserted a home section")
	}
	for _, perm := range []string{"ui-slots", "ui-modify"} {
		if err := s.ValidateCatalogBinding(false, false, true, false, true, func(p string) bool { return p == perm }); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("granted only %s, got %v", perm, err)
		}
	}
	rows := s.Layout.Slots[homeSectionsSlot]
	for i, pos := range []string{"start", "first", "last", "end", ""} {
		category := []string{"all", "movies", "series", "videos", "category:trending"}[i]
		rows = append(rows, LibraryMutation{ID: fmt.Sprint(i), Kind: "insert", Label: "Shelf", Category: category, Placement: LibraryPlacement{Position: pos}})
	}
	s.Layout.Slots[homeSectionsSlot] = rows
	if err := s.Validate(); err != nil {
		t.Fatalf("six shelves with hide and reorder: %v", err)
	}
	caps := CatalogCapabilities{Schema: s, Browse: true}
	for _, row := range rows {
		if row.Kind == "insert" {
			if err := caps.ValidateQuery(CatalogQueryRequest{Category: row.Category, Limit: 10}); err != nil {
				t.Fatalf("home category %q: %v", row.Category, err)
			}
		}
	}
	for i := len(rows); i < 64; i++ {
		rows = append(rows, LibraryMutation{ID: fmt.Sprintf("extra%d", i), Kind: "insert", Label: "Extra", Category: "all"})
	}
	s.Layout.Slots[homeSectionsSlot] = rows
	if err := s.Validate(); err != nil {
		t.Fatalf("64 home mutations: %v", err)
	}
	s.Layout.Slots[homeSectionsSlot] = append(rows, LibraryMutation{ID: "overflow", Kind: "insert", Label: "Extra", Category: "all"})
	if s.Validate() == nil {
		t.Fatal("accepted more than 64 home mutations")
	}
	s.Catalog = nil
	s.Layout.Slots[homeSectionsSlot] = rows[:1]
	if s.Validate() == nil {
		t.Fatal("accepted insert without a catalog")
	}
	s.Layout.Slots[homeSectionsSlot] = rows[1:3]
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateCatalogBinding(true, false, false, false, false, func(p string) bool { return p == "ui-modify" }); err != nil {
		t.Fatal(err)
	}
}

func TestHomeSectionPresentation(t *testing.T) {
	var s PluginLibrarySchema
	err := json.Unmarshal([]byte(`{
	  "catalog":{"version":1,"categories":["movies","series"]},
	  "layout":{"preset":"media","slots":{"welcome.home.sections":[
	    {"id":"recent","kind":"insert","label":"Recent","category":"all"},
	    {"id":"films","kind":"insert","label":"Films","category":"movies","presentation":"shelf"},
	    {"id":"hot","kind":"insert","label":"Top Series","category":"series","presentation":"ranking"}
	  ]}}
	}`), &s)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateCatalogBinding(false, false, true, false, true, func(p string) bool { return p == "ui-slots" }); err != nil {
		t.Fatal(err)
	}
	rows := s.Layout.Slots[homeSectionsSlot]
	for i, want := range []string{"", "shelf", "ranking"} {
		if got := rows[i].Presentation; got != want {
			t.Errorf("section %s presentation = %q, want %q", rows[i].ID, got, want)
		}
	}
}

func TestHomeSectionSettings(t *testing.T) {
	var row LibraryMutation
	err := json.Unmarshal([]byte(`{"id":"trending","kind":"insert","category":"all","label":"Trending","presentation":"ranking",
		"settings":{"visible":"showTrending","presentation":"homeStyle","order":"homeOrder"}}`), &row)
	if err != nil {
		t.Fatal(err)
	}
	want := HomeSectionSettings{Visible: "showTrending", Presentation: "homeStyle", Order: "homeOrder"}
	if row.Settings == nil || *row.Settings != want || row.Presentation != "ranking" {
		t.Fatalf("lost settings or declared presentation: %+v", row)
	}
	s := PluginLibrarySchema{
		Catalog: &CatalogSchema{Version: 1, Categories: []string{}},
		Layout:  &LibraryLayout{Preset: "media", Slots: map[string][]LibraryMutation{}},
	}
	for _, settings := range []HomeSectionSettings{want, {Visible: "home.show-1"}, {Presentation: "home_style"}, {Order: "homeOrder"}} {
		row.Settings = &settings
		s.Layout.Slots[homeSectionsSlot] = []LibraryMutation{row}
		if err := s.Validate(); err != nil {
			t.Fatalf("settings %+v: %v", settings, err)
		}
	}
}

func TestHomeSectionSharedKeysAreScopedToSlot(t *testing.T) {
	row := LibraryMutation{ID: "today", Kind: "insert", Label: "Trending", Category: "all", SharedKey: "trending.v1"}
	s := PluginLibrarySchema{
		Catalog: &CatalogSchema{Version: 1, Categories: []string{"movies"}},
		Layout: &LibraryLayout{Preset: "media", Slots: map[string][]LibraryMutation{
			"welcome.library.tabs": {row},
			homeSectionsSlot:       {row},
		}},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Home shelf and library tab may share a key: %v", err)
	}
	other := LibraryMutation{ID: "films", Kind: "insert", Label: "Movies", Category: "movies", SharedKey: row.SharedKey}
	s.Layout.Slots[homeSectionsSlot] = []LibraryMutation{row, other}
	if s.Validate() == nil {
		t.Fatal("accepted duplicate shelf keys with different categories")
	}
	s.Layout.Slots[homeSectionsSlot][1].SharedKey = "movies"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRejectInvalidHomeSections(t *testing.T) {
	for _, raw := range []string{
		`"kind":"insert","label":"Test","category":"series"`,
		`"kind":"insert","label":"Test","category":"category:trending"`,
		`"kind":"insert","label":"  ","category":"all"`,
		`"kind":"insert","label":"Test","category":"all","sharedKey":"not valid"`,
		`"kind":"insert","label":"Test","category":"all","sharedKey":"category:trending"`,
		`"kind":"insert","label":"Test","category":"all","presentation":"grid"`,
		`"kind":"hide","targetAnchor":"builtin:welcome.home.movies","presentation":"shelf"`,
		`"kind":"reorder","targetAnchor":"builtin:welcome.home.movies","placement":{"position":"first"},"presentation":"ranking"`,
		`"kind":"insert","label":"Test","category":"all","settings":{}`,
		`"kind":"insert","label":"Test","category":"all","settings":{"visible":"bad key"}`,
		`"kind":"insert","label":"Test","category":"all","settings":{"visible":"valid","presentation":"../bad"}`,
		`"kind":"insert","label":"Test","category":"all","settings":{"order":"one,two"}`,
		`"kind":"hide","targetAnchor":"builtin:welcome.home.movies","settings":{"visible":"showMovies"}`,
		`"kind":"reorder","targetAnchor":"builtin:welcome.home.movies","placement":{"position":"first"},"settings":{"order":"homeOrder"}`,
		`"kind":"hide","targetAnchor":"builtin:welcome.home.movies","sharedKey":"hot"`,
		`"kind":"reorder","targetAnchor":"builtin:welcome.home.movies","placement":{"position":"first"},"sharedKey":"hot"`,
		`"kind":"insert","label":"Test","category":"all","field":"year"`,
		`"kind":"insert","label":"Test","category":"all","tabs":["movies"]`,
		`"kind":"insert","label":"Test","category":"all","control":"chips"`,
		`"kind":"insert","label":"Test","category":"all","surface":{"mode":"sdui","entry":"ui.js"}`,
		`"kind":"insert","label":"Test","category":"all","targetAnchor":"builtin:welcome.home.movies"`,
		`"kind":"insert","label":"Test","category":"all","placement":{"position":"before"}`,
		`"kind":"insert","label":"Test","category":"all","placement":{"position":"after","anchor":"builtin:welcome.home.sections.movies"}`,
		`"kind":"insert","label":"Test","category":"all","placement":{"position":"first","anchor":"builtin:welcome.home.movies"}`,
		`"kind":"insert","label":"Test","category":"all","placement":{"position":"center"}`,
		`"kind":"replace","targetAnchor":"builtin:welcome.home.movies"`,
		`"kind":"hide","targetAnchor":"builtin:welcome.home.other"`,
		`"kind":"hide","targetAnchor":"builtin:welcome.library.tabs.movies"`,
		`"kind":"hide","targetAnchor":"builtin:welcome.home.movies","field":"year"`,
		`"kind":"reorder","targetAnchor":"builtin:welcome.home.movies"`,
		`"kind":"reorder","targetAnchor":"builtin:welcome.home.movies","placement":{"position":"before","anchor":"builtin:welcome.home.movies"}`,
		`"kind":"reorder","targetAnchor":"builtin:welcome.home.movies","placement":{"position":"after","anchor":"builtin:welcome.home.other"}`,
	} {
		s := PluginLibrarySchema{
			Categories: []PluginLibraryField{{ID: "trending", Label: "Trending"}},
			Catalog:    &CatalogSchema{Version: 1, Categories: []string{"movies"}},
			Layout:     &LibraryLayout{Preset: "empty", Slots: map[string][]LibraryMutation{}},
		}
		var row LibraryMutation
		if err := json.Unmarshal([]byte(`{"id":"test",`+raw+`}`), &row); err != nil {
			t.Fatal(err)
		}
		s.Layout.Slots[homeSectionsSlot] = []LibraryMutation{row}
		if s.Validate() == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestCatalogPathsAndRequests(t *testing.T) {
	for _, path := range []string{"", "/root", "../private", "a/../b", "a/%2e%2e/b", "https://example.org/file", "path?token=abc", "path%3Ftoken%3Dabc", "path#fragment", "path\x00", "x/@secret", "a\\b"} {
		if ValidCatalogPath(path) {
			t.Errorf("accepted %q", path)
		}
	}
	if !ValidCatalogPath("catalog/douban:1428175/ep-1") {
		t.Fatal("valid path rejected")
	}
	caps := CatalogCapabilities{Search: true, Browse: true, Schema: PluginLibrarySchema{Catalog: &CatalogSchema{Version: 1, Categories: []string{"series"}}}}
	for _, q := range []CatalogQueryRequest{{Category: "series", Limit: 101}, {Category: "series", Limit: 20, Query: "\n"}, {Category: "all", Limit: 20, Sort: "sort:hot"}, {Category: "all", Limit: 20, Filters: map[string][]string{"unknown": {"abc"}}}} {
		if caps.ValidateQuery(q) == nil {
			t.Fatal(q)
		}
	}
}

func TestCatalogDetailMultiSeasonValidation(t *testing.T) {
	caps := CatalogCapabilities{
		Provider: "org.test/multi",
		Browse:   true,
		Schema: PluginLibrarySchema{
			Catalog:              &CatalogSchema{Version: 1, Categories: []string{"series"}},
			PlaybackSourceFilter: "site",
			Filters:              []PluginLibraryField{{ID: "site", Label: "Site"}},
		},
	}
	src, err := NewPluginSource(PluginSourceOptions{
		ID: "s1", Name: "Multi",
		List:                func(context.Context, string) ([]Entry, error) { return nil, nil },
		Stat:                func(context.Context, string) (Entry, error) { return Entry{}, nil },
		ResolveStream:       func(context.Context, string) (PluginStream, error) { return PluginStream{}, nil },
		AllowsURL:           func(string) bool { return true },
		CatalogCapabilities: func() (CatalogCapabilities, bool) { return caps, true },
		GetCatalogDetail: func(_ context.Context, r CatalogDetailRequest) (CatalogDetail, error) {
			return CatalogDetail{
				Card:          CatalogCard{ID: r.ID, MediaKind: "series", PluginMetadata: PluginMetadata{Title: "十三邀"}},
				DefaultSeason: 9,
				Seasons: []CatalogSeason{
					{Number: 1, DisplayTitle: "十三邀 第一季", PluginMetadata: PluginMetadata{Year: 2016, Rating: 8.4}},
					{Number: 9, DisplayTitle: "十三邀 第九季", Loaded: true, EpisodeCount: 14, PluginMetadata: PluginMetadata{Year: 2026, Rating: 8.8}},
					{Number: 9, DisplayTitle: "duplicate season"},
					{Number: -1, DisplayTitle: "bad season"},
				},
				Episodes: []CatalogEpisode{
					{Path: "catalog/douban:37090480/ep-1", Name: "第01集", Season: 9, Episode: 1, Sources: []string{"量子资源"}},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := src.GetCatalogDetail(t.Context(), CatalogDetailRequest{ID: "douban:37090480", Season: 9, Limit: 200})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d.DefaultSeason != 9 || len(d.Seasons) != 2 || d.Seasons[0].Number != 1 || d.Seasons[1].Number != 9 || !d.Seasons[1].Loaded {
		t.Fatalf("unexpected seasons: %+v", d.Seasons)
	}
	if _, err := src.GetCatalogDetail(t.Context(), CatalogDetailRequest{ID: "douban:37090480", Season: -1, Limit: 200}); err == nil {
		t.Fatal("accepted negative season")
	}
}

func TestCatalogSingleChoiceControls(t *testing.T) {
	for _, field := range []string{"rating", "decade"} {
		t.Run("user adds a single-choice "+field+" filter to a custom catalog", func(t *testing.T) {
			// Given a custom layout that opts into a standard filter.
			var schema PluginLibrarySchema
			if err := json.Unmarshal([]byte(`{"layout":{"preset":"empty","slots":{"welcome.library.filters":[
			{"kind":"insert","id":"choice","field":"`+field+`","label":"Choose","control":"select"}
		]}}}`), &schema); err != nil {
				t.Fatal(err)
			}
			// When the source registers this layout, the host accepts single selection.
			if err := schema.Validate(); err != nil {
				t.Fatal(err)
			}
			// Then it still rejects multiple simultaneous choices.
			schema.Layout.Slots["welcome.library.filters"][0].Control = "multi-select"
			if err := schema.Validate(); err == nil {
				t.Fatal("accepted multiple choices for a single-choice field")
			}
		})
	}
}

func TestHomeOnlyCatalog(t *testing.T) {
	t.Run("user browses home charts without exposing library searches or starting scans", func(t *testing.T) {
		// Given a catalog that advertises a single Home chart.
		var schema PluginLibrarySchema
		err := json.Unmarshal([]byte(`{"catalog":{"version":1,"categories":["movies"],"homeOnly":true},"layout":{"preset":"empty","slots":{"welcome.home.sections":[{"kind":"insert","id":"hot","label":"Top","category":"movies"}]}}}`), &schema)
		if err != nil {
			t.Fatal(err)
		}
		allow := func(key string) bool { return key == "ui-slots" }
		// When the host validates the published capabilities.
		if err := schema.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := schema.ValidateCatalogBinding(false, false, true, false, true, allow); err != nil {
			t.Fatal(err)
		}
		// Then only the read-only Home binding is accepted.
		if schema.ValidateCatalogBinding(false, false, true, true, true, allow) == nil {
			t.Error("exposed search")
		}
		if schema.ValidateCatalogBinding(true, true, true, false, true, allow) == nil {
			t.Error("allowed indexing")
		}
		schema.Layout.Preset = "media"
		if schema.Validate() == nil {
			t.Error("accepted library tabs on a home-only catalog")
		}
	})
}
