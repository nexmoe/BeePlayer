package welcome

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type catalogCall struct {
	ctx     context.Context
	source  string
	req     vfs.CatalogQueryRequest
	refresh bool
	reply   chan CatalogPage
}
type catalogDetailCall struct {
	ctx                context.Context
	id, cursor, anchor string
	refresh            bool
	reply              chan CatalogDetailPage
}
type fixtureCatalog struct {
	*stubLibrary
	sources          []CatalogSource
	requests         chan catalogCall
	detailsRequested chan catalogDetailCall
	restored         MediaCard
}

func (f *fixtureCatalog) RestoreCatalogHeader(c MediaCard) { f.restored = c }
func (f *fixtureCatalog) CatalogSources() []CatalogSource  { return f.sources }
func (f *fixtureCatalog) CatalogPage(ctx context.Context, id string, req vfs.CatalogQueryRequest, refresh bool) (CatalogPage, error) {
	call := catalogCall{ctx, id, req, refresh, make(chan CatalogPage, 1)}
	f.requests <- call
	select {
	case <-ctx.Done():
		return CatalogPage{Items: []MediaCard{{ID: "stale", Title: "Stale page"}}}, nil
	case p, ok := <-call.reply:
		if !ok {
			return p, errors.New("timeout")
		}
		return p, nil
	}
}
func (f *fixtureCatalog) CatalogDetail(ctx context.Context, id, cursor, anchor string, refresh bool) (CatalogDetailPage, error) {
	call := catalogDetailCall{ctx, id, cursor, anchor, refresh, make(chan CatalogDetailPage, 1)}
	f.detailsRequested <- call
	select {
	case <-ctx.Done():
		return CatalogDetailPage{}, ctx.Err()
	case p, ok := <-call.reply:
		if !ok {
			return p, errors.New("timeout")
		}
		return p, nil
	}
}
func nextCatalogCall[T any](t *testing.T, c chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(time.Second):
		t.Fatal("missing catalog request")
		return *new(T)
	}
}
func catalogFixtureSource(id, raw string) CatalogSource {
	return CatalogSource{ID: id, Name: "Feed " + id, Provider: "org.test/" + id, Browse: true, Search: true, Revision: 1, Schema: vfs.PluginLibrarySchema{
		Catalog:    &vfs.CatalogSchema{Version: 1, Categories: []string{"movies", "category:" + raw}, Sorts: []vfs.CatalogSort{{ID: "rating"}}},
		Categories: []vfs.PluginLibraryField{{ID: raw, Label: "Anime"}}, Filters: []vfs.PluginLibraryField{{ID: "status", Label: "Status"}},
		Layout: &vfs.LibraryLayout{Preset: "media", Slots: map[string][]vfs.LibraryMutation{
			pluginui.SlotWelcomeLibraryTabs:    {{Kind: "insert", ID: "anime", Category: "category:" + raw, Label: "Anime", SharedKey: "anime", Placement: vfs.LibraryPlacement{Position: "after", Anchor: "builtin:welcome.library.tabs.movies"}, Surface: &vfs.LibrarySurface{Mode: "sdui", Entry: "missing"}}},
			pluginui.SlotWelcomeLibraryFilters: {{Kind: "insert", ID: "status", Field: "filter:status", Control: "multi-select", Label: "Status", Tabs: []string{"anime"}}, {Kind: "hide", ID: "hide-year", Tabs: []string{"anime"}, TargetAnchor: "builtin:welcome.library.filters.year"}},
		}},
	}}
}
func catalogFixture(t *testing.T, width float32, sources []CatalogSource, cards []MediaCard) (*WelcomeWindow, *fixtureCatalog, *ui.Tester) {
	t.Helper()
	f := &fixtureCatalog{stubLibrary: &stubLibrary{cards: cards, details: map[string]*MediaDetail{}}, sources: sources, requests: make(chan catalogCall, 32), detailsRequested: make(chan catalogDetailCall, 32)}
	w := New(WelcomeDeps{Library: f})
	w.pluginSearchDebounce = time.Millisecond
	w.SelectNav(NavAllMedia)
	tt := ui.NewTester(w.View(), width, 760)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	return w, f, tt
}

func TestCatalogLayoutPresetsAndFields(t *testing.T) {
	a, b := catalogFixtureSource("A", "anim"), catalogFixtureSource("B", "tv")
	b.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryFilters] = b.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryFilters][:1]
	l := buildCatalogLayout([]CatalogSource{a, b}, nil, nil, "")
	if len(l.bindings["shared:anime"]) != 2 || l.options[2].id != "shared:anime" {
		t.Fatalf("layout: %+v", l.options)
	}
	fields := l.controls("shared:anime")
	hasYear := func(c catalogControl) bool { return c.Field == "year" }
	if !slices.ContainsFunc(fields, hasYear) || len(fields) != 7 {
		t.Fatalf("shared controls: %+v", fields)
	}
	if slices.ContainsFunc(buildCatalogLayout([]CatalogSource{a, b}, nil, nil, a.ID).controls("shared:anime"), hasYear) {
		t.Fatal("hidden year leaked into scoped controls")
	}
	sel := catalogSelection{order: SortRating, private: map[string]string{privateControlKey(a.ID, "status"): "old\x00new"}}
	targets := sel.targets(l.bindings["shared:anime"], "One")
	if len(targets) != 1 || targets[0].Request.Category != "category:anim" || targets[0].Request.Query != "One" || targets[0].Request.Sort != "rating" || !slices.Equal(targets[0].Request.Filters["status"], []string{"old", "new"}) {
		t.Fatalf("bad request %+v", targets)
	}
	for _, s := range []catalogSelection{{scope: indexScope}, {scope: "emby"}, {order: SortRecentlyAdded}, {filter: FilterUnwatched}, {filter: FilterOffline}} {
		if got := s.targets(l.bindings["shared:anime"], "private"); len(got) > 0 {
			t.Fatalf("personal search leaked: %+v", got)
		}
	}
	b.Schema.Layout = nil
	if len(sourceTabs(b)) != 3 {
		t.Fatal("implicit layout lost custom category")
	}
	b.Schema.Layout = &vfs.LibraryLayout{Preset: "minimal"}
	if len(sourceTabs(b)) != 1 || len(sourceControls(b, "all")) != 1 {
		t.Fatal("minimal preset")
	}
	b.Schema.Layout.Preset = "empty"
	if len(sourceTabs(b)) != 0 || len(sourceControls(b, "all")) != 0 {
		t.Fatal("empty preset")
	}
	a.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryTabs] = []vfs.LibraryMutation{
		{Kind: "reorder", ID: "first", TargetAnchor: "builtin:welcome.library.tabs.movies", Placement: vfs.LibraryPlacement{Position: "first"}},
		{Kind: "insert", ID: "tail", Category: "category:anim", Label: "Last", Placement: vfs.LibraryPlacement{Position: "after", Anchor: "builtin:welcome.library.tabs.series"}},
	}
	if tabs := sourceTabs(a); len(tabs) != 3 || tabs[0].ID != "movies" || tabs[2].ID != "tail" {
		t.Fatalf("placement: %+v", tabs)
	}
}

func TestLibraryOmitsBuiltInDemoTabs(t *testing.T) {
	categories := []vfs.PluginLibraryField{
		{ID: "cinema", Label: "开放电影"},
		{ID: "hls", Label: "HLS"},
		{ID: "live", Label: "电视直播"},
	}
	for _, provider := range []string{"org.beeplayer.openstream/openstream", "org.beeplayer.opencinema/opencinema", "org.example/streams"} {
		t.Run(provider, func(t *testing.T) {
			want := 1
			if provider == "org.example/streams" {
				want = 3
			}
			card := MediaCard{PluginLibrary: &vfs.PluginClassification{Provider: provider, Categories: categories}}
			if got := pluginCategoryTabs([]MediaCard{card}, nil); len(got) != want || got[len(got)-1].label != "电视直播" {
				t.Fatalf("indexed tabs: %+v", got)
			}
			src := CatalogSource{Provider: provider, Schema: vfs.PluginLibrarySchema{
				Layout: &vfs.LibraryLayout{Preset: "empty", Slots: map[string][]vfs.LibraryMutation{
					pluginui.SlotWelcomeLibraryTabs: {
						{ID: "open-films", Kind: "insert", Category: "category:cinema", Label: "开放电影"},
						{ID: "test-streams", Kind: "insert", Category: "category:hls", Label: "HLS"},
						{ID: "live", Kind: "insert", Category: "category:live", Label: "电视直播"},
					},
				}},
			}}
			if got := sourceTabs(src); len(got) != want || got[len(got)-1].Label != "电视直播" {
				t.Fatalf("declared tabs: %+v", got)
			}
		})
	}
}

func TestCatalogSharedSearchAndSlotNarrow(t *testing.T) {
	w, f, tt := catalogFixture(t, 390, []CatalogSource{catalogFixtureSource("A", "anim"), catalogFixtureSource("B", "tv")}, nil)
	r1, r2 := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if err := tt.Click("Anime"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if r1.ctx.Err() == nil || r2.ctx.Err() == nil {
		t.Fatal("old category not canceled")
	}
	req1, req2 := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	w.searchQuery.Set("One")
	tt.Frame()
	if req1.ctx.Err() == nil || req2.ctx.Err() == nil {
		t.Fatal("old browse not canceled")
	}
	fast, slow := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if fast.source == "B" {
		fast, slow = slow, fast
	}
	if fast.req.Query != "One" || fast.req.Category != "category:anim" || slow.req.Category != "category:tv" {
		t.Fatalf("unexpected search requests: %+v %+v", fast.req, slow.req)
	}
	fast.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:1", SourceID: "A", Title: "One Piece", Subtitle: "Serial", SourceName: "Feed A", Kind: MediaSeries}}, Facets: vfs.CatalogFacets{Filters: map[string][]string{"status": {"Airing", "Finished"}}}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("One Piece") && tt.HasText("Airing") && tt.HasText("Feed A · Serial") }, "first source and facets")
	if tt.HasText("Stale page") || tt.HasText("Catalog Empty") {
		t.Fatal("stale or empty state published")
	}
	if err := tt.Click("Airing"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	filtered := nextCatalogCall(t, f.requests)
	if filtered.source != "A" || !slices.Equal(filtered.req.Filters["status"], []string{"Airing"}) || slow.ctx.Err() == nil {
		t.Fatalf("private filter crossed subscriptions: %+v", filtered)
	}
	filtered.reply <- CatalogPage{}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Catalog Empty") }, "empty filtered result")
	if !tt.HasText("Airing") || !tt.HasText("Finished") {
		t.Fatal("empty page discarded selected or additional multi-select choices")
	}
	w.selectCatalogSource(indexScope)
	tt.Frame()
	w.searchQuery.Set("private")
	tt.Frame()
	if len(f.requests) != 0 {
		t.Fatalf("indexed search reached catalog: %+v", (<-f.requests).req)
	}
	assertReactiveClean(t, tt)
}

func TestCatalogPageRetryScrollAndReload(t *testing.T) {
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, []MediaCard{{ID: "local", Title: "Local", SourceID: "nas", Kind: MediaMovie}})
	first := nextCatalogCall(t, f.requests)
	if !tt.HasText("Local") {
		t.Fatal("local item waited for online source")
	}
	p := CatalogPage{NextCursor: "opaque:2"}
	for i := range 24 {
		p.Items = append(p.Items, MediaCard{ID: fmt.Sprintf("catalog:%d", i), SourceID: "A", Title: fmt.Sprintf("Film %d", i), Kind: MediaMovie})
	}
	first.reply <- p
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Film 21") }, "online cards")
	if len(f.detailsRequested) > 0 {
		t.Fatal("preloaded details")
	}
	scroll := w.scrollFor(NavAllMedia)
	scroll.ScrollTo(0, scroll.MaxY())
	tt.Frame()
	second := nextCatalogCall(t, f.requests)
	if second.req.Cursor != "opaque:2" {
		t.Fatal("cursor not propagated")
	}
	close(second.reply)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Retry Feed A") }, "retry")
	if !tt.HasText("Film 21") {
		t.Fatal("failed page removed previous page")
	}
	scroll.ScrollTo(0, scroll.MaxY())
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Retry Feed A"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	retry := nextCatalogCall(t, f.requests)
	if !retry.refresh || retry.req.Cursor != "opaque:2" {
		t.Fatal("retry must refresh same page")
	}
	retry.reply <- CatalogPage{NextCursor: "opaque:2"}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Retry Feed A") }, "cursor loop")
	f.sources[0].Revision++
	f.notify()
	tt.Frame()
	fresh := nextCatalogCall(t, f.requests)
	if fresh.req.Cursor != "" {
		t.Fatal("old cursor after reload")
	}
	f.sources = nil
	f.notify()
	tt.Frame()
	if fresh.ctx.Err() == nil || tt.HasText("Anime") || tt.HasText("Film 21") {
		t.Fatal("unloaded source still present")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogDetailOnDemand(t *testing.T) {
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
	card := MediaCard{ID: "catalog:1", Title: "One Piece", SourceID: "A", Kind: MediaSeries}
	first := nextCatalogCall(t, f.requests)
	first.reply <- CatalogPage{Items: []MediaCard{card}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(card.Title) }, "catalog card")
	f.details[card.ID] = &MediaDetail{MediaCard: card, RemotePath: "season2/9"}
	if err := tt.Click(card.Title); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	req := nextCatalogCall(t, f.detailsRequested)
	if req.anchor != "season2/9" {
		t.Fatalf("missing resume anchor %q", req.anchor)
	}
	close(req.reply)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Retry") }, "detail retry")
	if err := tt.Click("Retry"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	req = nextCatalogCall(t, f.detailsRequested)
	if !req.refresh {
		t.Fatal("retry did not bypass cached detail")
	}
	ep := Episode{ID: "ep9", Title: "Arrival", SeasonNum: 2, EpisodeNum: 9, RemotePath: req.anchor, PlayURL: "default", Versions: []MediaVersion{{Label: "A", PlayURL: "first"}, {Label: "B", PlayURL: "second"}}}
	req.reply <- CatalogDetailPage{Detail: MediaDetail{MediaCard: card, Seasons: []Season{{Number: 2, Episodes: []Episode{ep}}}}, NextCursor: "s2"}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("More episodes") }, "episode cursor")
	if w.detailSeason.Peek() != 2 {
		t.Fatal("incorrect season")
	}
	var played string
	w.OnOpenURL = func(url string) { played = url }
	w.playEpisode(&ep)
	if played != "default" {
		t.Fatal("automatic routing should not pin an episode route")
	}
	w.episodeRoute.Set("B")
	w.playEpisode(&ep)
	if played != "second" {
		t.Fatal("route ignored")
	}
	if err := tt.Click("More episodes"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	more := nextCatalogCall(t, f.detailsRequested)
	if more.cursor != "s2" || more.anchor != "" {
		t.Fatalf("wrong episode request %+v", more)
	}
	w.PopDetail()
	tt.Frame()
	if more.ctx.Err() == nil || !tt.HasText(card.Title) || len(f.requests) != 0 {
		t.Fatal("back lost state or left detail pending")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogMergeIdentities(t *testing.T) {
	a := MediaCard{ID: "local", Kind: MediaMovie, Title: "Test", Year: 2000, SourceID: "A"}
	b := a
	b.ID = "catalog:b"
	b.SourceID = "B"
	c := b
	c.ID = "catalog:c"
	if got, origins := mergeCatalogCards([]MediaCard{a, b}); len(got) != 1 || got[0].ID != "local" || len(origins[a.ID]) != 2 {
		t.Fatal("movie merge lost local or source")
	}
	if got, _ := mergeCatalogCards([]MediaCard{a, b, c}); len(got) != 3 {
		t.Fatal("ambiguous movie merged")
	}
	a.ExternalIDs = map[string]string{"tmdb": "1", "imdb": "1"}
	b.ExternalIDs = map[string]string{"tmdb": "1", "imdb": "2"}
	if got, _ := mergeCatalogCards([]MediaCard{a, b}); len(got) != 2 {
		t.Fatal("conflicting IDs merged")
	}
	a.ExternalIDs = b.ExternalIDs
	if got, _ := mergeCatalogCards([]MediaCard{a, b}); len(got) != 1 {
		t.Fatal("matching ID not merged")
	}
}

func TestCatalogSDUIAndSourceScope(t *testing.T) {
	a := catalogFixtureSource("A", "animation")
	a.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryFilters][0].Surface = &vfs.LibrarySurface{Mode: "sdui", Entry: "status"}
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{a}, nil)
	first := nextCatalogCall(t, f.requests)
	store := pluginui.NewSDUISurfaceStore()
	store.SetBatchInterval(0)
	if err := store.Render("org.test", "missing", &pluginui.SDUINode{Type: "text", Props: map[string]any{"text": "Custom Anime"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Render("org.test", "status", &pluginui.SDUINode{Type: "button", Props: map[string]any{"label": "My favorite filter", "onClick": map[string]any{"action": "setFilter", "value": "Airing"}}}); err != nil {
		t.Fatal(err)
	}
	w.deps.PluginSDUI = store
	w.bumpPluginRev()
	tt.Frame()
	if !tt.HasText("Custom Anime") {
		t.Fatalf("missing custom tab: %v", tt.Texts())
	}
	if len(f.requests) != 0 || first.ctx.Err() != nil {
		t.Fatal("presentation update started query")
	}
	if err := tt.Click("Anime"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	anime := nextCatalogCall(t, f.requests)
	anime.reply <- CatalogPage{Facets: vfs.CatalogFacets{Filters: map[string][]string{"status": {"Airing", "Finished"}}}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("My favorite filter") }, "custom filter")
	if err := tt.Click("My favorite filter"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	filtered := nextCatalogCall(t, f.requests)
	if !slices.Equal(filtered.req.Filters["status"], []string{"Airing"}) {
		t.Fatalf("SDUI selection ignored: %+v", filtered.req)
	}
	if err := tt.Click("Indexed only"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.catalogScope.Peek() != indexScope || filtered.ctx.Err() == nil || len(f.requests) > 0 {
		t.Fatal("source selection failed")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogMergedOriginSelection(t *testing.T) {
	local := MediaCard{ID: "local", Title: "Film", SourceName: "My NAS", SourceID: "nas", Kind: MediaMovie, Year: 2020}
	online := local
	online.ID = "catalog:1"
	online.SourceID = "A"
	online.SourceName = "Feed A"
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "animation")}, []MediaCard{local})
	f.details[local.ID] = &MediaDetail{MediaCard: local}
	first := nextCatalogCall(t, f.requests)
	first.reply <- CatalogPage{Items: []MediaCard{online}}
	waitUntilWelcome(t, tt, func() bool { return len(w.catalogWall.origins[local.ID]) == 2 }, "grouped poster")
	if err := tt.Click("Film"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.detailID.Peek() != local.ID || len(f.detailsRequested) > 0 {
		t.Fatal("opening primary origin queried another source")
	}
	if err := tt.Click("Source"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Feed A · Online"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := nextCatalogCall(t, f.detailsRequested)
	if d.id != online.ID {
		t.Fatal("selector did not switch origin")
	}
	d.reply <- CatalogDetailPage{Detail: MediaDetail{MediaCard: online}, UnavailableReason: "No legal playback route"}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("No legal playback route") }, "unavailable reason")
	if _, ok := tt.Find(detailPlayCTALabelForSeason(&MediaDetail{MediaCard: online}, nil)); ok {
		t.Fatal("showed play button for unavailable work")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogSourceFormScopes(t *testing.T) {
	f := newSourceFormState()
	schemas := []PluginSourceSchema{
		{PluginID: "bundle", ProviderKey: "first", Fields: []PluginSourceField{{Key: "url", Default: "one"}}},
		{PluginID: "bundle", ProviderKey: "second", Fields: []PluginSourceField{{Key: "url", Default: "two"}}},
	}
	f.resetForNew(SourcePlugin, false)
	for _, schema := range schemas {
		f.pluginID.Set(schema.PluginID)
		f.providerKey.Set(schema.ProviderKey)
		f.seedPluginDefaults(schema)
		cfg := f.toConfig(schemas)
		if cfg.ProviderKey != schema.ProviderKey || cfg.PluginFields["url"] != schema.Fields[0].Default {
			t.Fatalf("provider fields crossed: %+v", cfg)
		}
	}
	f.loadFrom(SourceItem{Kind: SourcePlugin, Config: SourceConfig{Kind: SourcePlugin, PluginID: "bundle", ProviderKey: "first", PluginFields: map[string]string{"url": "edited"}}})
	cfg := f.toConfig(schemas)
	if cfg.ProviderKey != "first" || cfg.PluginFields["url"] != "edited" {
		t.Fatalf("edit lost provider key: %+v", cfg)
	}
}

func TestCatalogEmptyPresetIndexedAndLegacy(t *testing.T) {
	guide := catalogFixtureSource("iptv", "channel")
	guide.Schema.Layout.Preset = "empty"
	guide.Schema.Catalog = nil
	guide.Browse, guide.Search = false, false
	guide.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryTabs] = []vfs.LibraryMutation{{Kind: "insert", ID: "guide", Category: "category:channel", Label: "Live guide"}}
	guide.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryFilters] = []vfs.LibraryMutation{{Kind: "insert", ID: "group", Tabs: []string{"guide"}, Label: "Channel group", Field: "filter:status", Control: "multi-select"}}
	var cards []MediaCard
	for _, name := range []string{"News", "Sport", "Films"} {
		class := guide.Schema.Classify("org.test", "iptv", "Guide", vfs.Entry{Categories: []string{"channel"}, Filters: map[string][]string{"status": {name}}})
		cards = append(cards, MediaCard{ID: name, Title: "Watch " + name, SourceID: guide.ID, Kind: MediaVideo, PluginLibrary: class})
	}
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{guide}, cards)
	if !tt.HasText("Live guide") || tt.HasText("Movies") || tt.HasText("Indexed only") || !tt.HasText("Watch News") {
		t.Fatalf("blank preset ignored: %v", tt.Texts())
	}
	for _, name := range []string{"News", "Sport"} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if tt.HasText("Watch Films") || !tt.HasText("Watch Sport") || !tt.HasText("Watch News") || len(f.requests) > 0 {
		t.Fatal("multi-select local disjunction ignored")
	}
	legacy := cards[2]
	legacy.Title = "Legacy"
	legacy.ID = "legacy"
	legacy.SourceID = "legacy"
	f.cards = append(f.cards, legacy)
	f.notify()
	tt.Frame()
	w.selectLibraryTab("all")
	tt.Frame()
	if !tt.HasText("Legacy") || !tt.HasText("Status · Guide") {
		t.Fatalf("missing legacy facets: %v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestCatalogRefreshAndMissingEpisode(t *testing.T) {
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
	first := nextCatalogCall(t, f.requests)
	card := MediaCard{ID: "catalog:one", Title: "Novel", SourceID: "A", Kind: MediaSeries}
	first.reply <- CatalogPage{Items: []MediaCard{card}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Refresh catalog") }, "refresh control")
	if err := tt.Click("Refresh catalog"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	retry := nextCatalogCall(t, f.requests)
	if !retry.refresh || retry.req.Cursor != "" {
		t.Fatal("manual refresh reused a cached page")
	}
	retry.reply <- CatalogPage{Items: []MediaCard{card}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Novel") }, "refreshed page")
	f.details[card.ID] = &MediaDetail{MediaCard: card, RemotePath: "removed"}
	w.OpenDetail(card.ID)
	tt.Frame()
	d := nextCatalogCall(t, f.detailsRequested)
	det := MediaDetail{MediaCard: card, RemotePath: "removed", Seasons: []Season{{Number: 1, Episodes: []Episode{{ID: "first", SeasonNum: 1, EpisodeNum: 1, Title: "A", PlayURL: "wrong", RemotePath: "1"}}}}}
	d.reply <- CatalogDetailPage{Detail: det}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Previous episode unavailable") }, "missing episode warning")
	if _, ok := tt.Find(detailPlayCTALabelForSeason(&det, &det.Seasons[0])); ok {
		t.Fatal("missing episode enabled default playback")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogDefaultAndManualMovieRoute(t *testing.T) {
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
	first := nextCatalogCall(t, f.requests)
	card := MediaCard{ID: "catalog:m", CatalogItemID: "m:1", CatalogRevision: 1, Title: "Fiery Reef", SourceID: "A", Kind: MediaMovie}
	first.reply <- CatalogPage{Items: []MediaCard{card}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(card.Title) }, "movie")
	w.OpenDetail(card.ID)
	tt.Frame()
	req := nextCatalogCall(t, f.detailsRequested)
	if f.restored.ID != card.ID || f.restored.CatalogItemID != "m:1" || f.restored.CatalogRevision != 1 {
		t.Fatal("evicted card was not restored before requesting detail")
	}
	det := MediaDetail{MediaCard: card, Versions: []MediaVersion{{ID: "v1", Label: "Route A", PlayURL: "forced"}, {ID: "v2", Label: "Route B", PlayURL: "second"}}}
	det.PlayURL = "auto"
	req.reply <- CatalogDetailPage{Detail: det}
	waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Smart") }, "automatic route")
	var played string
	w.OnOpenURL = func(v string) { played = v }
	play := func(want string) {
		t.Helper()
		if err := tt.Click(detailPlayCTALabelForSeason(&det, nil)); err != nil {
			t.Fatal(err)
		}
		if played != want {
			t.Fatalf("played %q, want %q", played, want)
		}
	}
	play("auto")
	if err := tt.Click("Version"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Route B"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	play("second")
	assertReactiveClean(t, tt)
}

func TestCatalogSubscriptionRecoveryInEditForm(t *testing.T) {
	w, _, tt := catalogFixture(t, 1080, nil, nil)
	item := SourceItem{ID: "offline", Name: "Old subscription", Kind: SourcePlugin, LastError: "Install the protocol plugin to restore this source", Config: SourceConfig{PluginID: "org.test", ProviderKey: "legacy"}}
	w.openEditSourceModal(item)
	tt.Frame()
	if !tt.HasText(item.LastError) {
		t.Fatalf("missing recovery help: %v", tt.Texts())
	}
	w.closeSourceModal()
	w.openAddSourceModal()
	tt.Frame()
	if tt.HasText(item.LastError) {
		t.Fatal("editing status leaked into add-source dialog")
	}
}

func TestCatalogCloseAndScopeRemoval(t *testing.T) {
	a, b := catalogFixtureSource("A", "anim"), catalogFixtureSource("B", "tv")
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{a, b}, nil)
	nextCatalogCall(t, f.requests)
	nextCatalogCall(t, f.requests)
	if err := tt.Click(a.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	nextCatalogCall(t, f.requests)
	w.searchQuery.Set("a private title")
	tt.Frame()
	scoped := nextCatalogCall(t, f.requests)
	if scoped.source != a.ID {
		t.Fatal("query escaped selected subscription")
	}
	f.sources = []CatalogSource{b}
	f.notify()
	tt.Frame()
	tt.Frame()
	if w.catalogScope.Peek() != indexScope || scoped.ctx.Err() == nil {
		t.Fatal("removal did not suspend online searches")
	}
	if err := tt.Click(b.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	active := nextCatalogCall(t, f.requests)
	w.Close()
	if active.ctx.Err() == nil {
		t.Fatal("closing the window left a query running")
	}
	assertReactiveClean(t, tt)
}
