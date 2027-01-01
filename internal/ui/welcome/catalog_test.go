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
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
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
	season             int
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
	return f.CatalogDetailSeason(ctx, id, 0, cursor, anchor, refresh)
}
func (f *fixtureCatalog) CatalogDetailSeason(ctx context.Context, id string, season int, cursor, anchor string, refresh bool) (CatalogDetailPage, error) {
	call := catalogDetailCall{ctx, id, cursor, anchor, season, refresh, make(chan CatalogDetailPage, 1)}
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
	var gotIDs []string
	for _, o := range l.options {
		gotIDs = append(gotIDs, o.id)
	}
	if len(l.bindings["shared:anime"]) != 2 || !slices.Equal(gotIDs, []string{"all", "movies", "shared:anime"}) {
		t.Fatalf("layout: %+v", l.options)
	}
	fields := l.controls("shared:anime")
	hasDecade := func(c catalogControl) bool { return c.Field == "decade" }
	hasYear := func(c catalogControl) bool { return c.Field == "year" }
	hasRating := func(c catalogControl) bool { return c.Field == "rating" }
	if !slices.ContainsFunc(fields, hasDecade) || !slices.ContainsFunc(fields, hasYear) || !slices.ContainsFunc(fields, hasRating) || len(fields) != 9 {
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
	for _, s := range []catalogSelection{
		{scope: indexScope}, {scope: "emby"}, {order: SortRecentlyAdded},
		{libraryMediaFilters: libraryMediaFilters{filter: FilterUnwatched}},
		{libraryMediaFilters: libraryMediaFilters{filter: FilterOffline}},
	} {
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

func TestLibraryTabsOrderOmitsFavoritesRecentsAndAppendsPlugins(t *testing.T) {
	optionIDs := func(opts []tvTabOption) []string {
		ids := make([]string, 0, len(opts))
		for _, o := range opts {
			ids = append(ids, o.id)
		}
		return ids
	}

	// 1. Non-catalog fallback path (local + legacy plugin category):
	//    all, movies, series, videos, [plugin tabs...] (Favorites & Recents live in Me)
	legacyCard := MediaCard{
		ID:       "local:1",
		SourceID: "local",
		PluginLibrary: &vfs.PluginClassification{
			Provider:   "org.example/streams",
			Categories: []vfs.PluginLibraryField{{ID: "live", Label: "电视直播"}},
		},
	}
	w := New(WelcomeDeps{Library: &stubLibrary{cards: []MediaCard{legacyCard}, details: map[string]*MediaDetail{}}})
	t.Cleanup(w.Close)
	gotFallback := optionIDs(w.libraryTabs().options)
	wantFallback := []string{"all", "movies", "series", "videos", pluginCategoryPrefix + "org.example/streams/live"}
	if !slices.Equal(gotFallback, wantFallback) {
		t.Fatalf("fallback libraryTabs = %v, want %v", gotFallback, wantFallback)
	}

	// 2. Mixed local + catalog sources:
	//    all, movies, series, videos, [plugin tabs...]
	src := catalogFixtureSource("A", "anim")
	src.Schema.Catalog.Categories = []string{"movies", "series", "category:anim", "category:shows"}
	src.Schema.Layout.Slots[pluginui.SlotWelcomeLibraryTabs] = []vfs.LibraryMutation{
		{Kind: "insert", ID: "anime", Category: "category:anim", Label: "Anime", SharedKey: "anime", Placement: vfs.LibraryPlacement{Position: "after", Anchor: "builtin:welcome.library.tabs.movies"}},
		{Kind: "insert", ID: "shows", Category: "category:shows", Label: "Shows", SharedKey: "shows"},
	}
	mixed := buildCatalogLayout([]CatalogSource{src}, []MediaCard{legacyCard}, nil, "")
	gotMixed := optionIDs(mixed.options)
	wantMixed := []string{"all", "movies", "series", "videos", pluginCategoryPrefix + "org.example/streams/live", "shared:anime", "shared:shows"}
	if !slices.Equal(gotMixed, wantMixed) {
		t.Fatalf("mixed buildCatalogLayout = %v, want %v", gotMixed, wantMixed)
	}

	// 3. Catalog-only (no videos tab):
	//    all, movies, series, [plugin tabs...]
	catalogOnly := buildCatalogLayout([]CatalogSource{src}, nil, nil, "")
	gotCatalogOnly := optionIDs(catalogOnly.options)
	wantCatalogOnly := []string{"all", "movies", "series", "shared:anime", "shared:shows"}
	if !slices.Equal(gotCatalogOnly, wantCatalogOnly) {
		t.Fatalf("catalog-only buildCatalogLayout = %v, want %v", gotCatalogOnly, wantCatalogOnly)
	}

	// 4. Empty preset without an "all" tab keeps only custom plugin tabs (no Favorites/Recents injected).
	noAll := CatalogSource{
		ID: "C", Name: "Feed C", Provider: "org.example/custom", Browse: true,
		Schema: vfs.PluginLibrarySchema{
			Layout: &vfs.LibraryLayout{
				Preset: "empty",
				Slots: map[string][]vfs.LibraryMutation{
					pluginui.SlotWelcomeLibraryTabs: {
						{Kind: "insert", ID: "live", Category: "category:live", Label: "Live"},
					},
				},
			},
		},
	}
	gotNoAll := optionIDs(buildCatalogLayout([]CatalogSource{noAll}, nil, nil, "").options)
	wantNoAll := []string{pluginCategoryPrefix + "org.example/custom/live"}
	if !slices.Equal(gotNoAll, wantNoAll) {
		t.Fatalf("no-all buildCatalogLayout = %v, want %v", gotNoAll, wantNoAll)
	}
}

func TestLibraryOmitsBuiltInDemoTabs(t *testing.T) {
	categories := []vfs.PluginLibraryField{
		{ID: "cinema", Label: "开放电影"},
		{ID: "hls", Label: "HLS"},
		{ID: "live", Label: "电视直播"},
	}
	for _, provider := range []string{"org.beeplayer.opencinema/opencinema", "org.example/streams"} {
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
	w, f, tt := catalogFixture(t, 480, []CatalogSource{catalogFixtureSource("A", "anim"), catalogFixtureSource("B", "tv")}, nil)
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

func TestCatalogFilterChipsStayInPlaceAcrossQueries(t *testing.T) {
	w, f, tt := catalogFixture(t, 1440, []CatalogSource{catalogFixtureSource("A", "anim")}, []MediaCard{
		{ID: "local", SourceID: "nas", Title: "Local documentary", Kind: MediaMovie, Genres: []string{"Documentary"}, Countries: []string{"GB"}},
	})
	first := nextCatalogCall(t, f.requests)
	first.reply <- CatalogPage{Items: []MediaCard{
		{ID: "catalog:1", SourceID: "A", Title: "Crime story", Kind: MediaMovie, Genres: []string{"Mystery"}, Countries: []string{"US"}},
		{ID: "catalog:2", SourceID: "A", Title: "Unsolved case", Kind: MediaMovie, Genres: []string{"Mystery"}, Countries: []string{"US"}},
		{ID: "catalog:3", SourceID: "A", Title: "Comedy special", Kind: MediaMovie, Genres: []string{"Comedy"}, Countries: []string{"CA"}},
	}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Comedy special") }, "unfiltered catalog")

	names := []string{"Genre All", "Mystery", "Comedy", "Documentary", "Region All",
		localizeLibraryRegion("US"), localizeLibraryRegion("CA"), localizeLibraryRegion("GB")}
	positions := make(map[string]ui.Rect, len(names))
	for _, name := range names {
		positions[name] = findButtonUnclipped(t, tt, name)
	}
	checkPositions := func(stage string) {
		t.Helper()
		for _, name := range names {
			want := positions[name].Center()
			got, ok := tt.Find(name)
			if !ok {
				t.Errorf("%s: %q disappeared", stage, name)
			} else if center := got.Center(); abs32(center.X-want.X) > 0.01 || abs32(center.Y-want.Y) > 0.01 {
				t.Errorf("%s: %q moved from %v to %v", stage, name, want, center)
			}
		}
	}

	clickLibraryOption(t, tt, "Mystery")
	filtered := nextCatalogCall(t, f.requests)
	if filtered.req.Genre != "Mystery" || w.libraryGenre.Peek() != "Mystery" {
		t.Fatalf("selected genre did not reach the catalog: %+v", filtered.req)
	}
	checkPositions("while loading")
	filtered.reply <- CatalogPage{Items: []MediaCard{
		{ID: "catalog:4", SourceID: "A", Title: "Another mystery", Kind: MediaMovie, Genres: []string{"Mystery", "Drama"}, Countries: []string{"US"}},
	}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasExactText("Another mystery") }, "filtered catalog")
	if tt.HasExactText("Comedy special") || tt.HasExactText("Local documentary") {
		t.Fatal("results were not filtered")
	}
	checkPositions("after loading")
	findButtonUnclipped(t, tt, "Drama")

	clickLibraryOption(t, tt, localizeLibraryRegion("US"))
	region := nextCatalogCall(t, f.requests)
	if region.req.Genre != "Mystery" || region.req.Region != "US" {
		t.Fatalf("genre and region were not combined: %+v", region.req)
	}
	checkPositions("after selecting a region")

	clickLibraryOption(t, tt, "Mystery")
	cleared := nextCatalogCall(t, f.requests)
	if cleared.req.Genre != "" || cleared.req.Region != "US" {
		t.Fatalf("clearing the same chip did not preserve the region: %+v", cleared.req)
	}
	checkPositions("after clearing")

	w.selectCatalogSource(indexScope)
	tt.Frame()
	if !tt.HasExactText("Local documentary") || tt.HasExactText("Drama") || tt.HasExactText("Mystery") {
		t.Fatalf("online filter choices survived switching to the local index: %v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestCatalogPageRetryScrollAndReload(t *testing.T) {
	// user browses the library without a refresh button and can retry a failed page.
	// Given local and online titles in the same library.
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, []MediaCard{{ID: "local", Title: "Local", SourceID: "nas", Kind: MediaMovie}})
	first := nextCatalogCall(t, f.requests)
	if !tt.HasText("Local") {
		t.Fatal("local item waited for online source")
	}
	p := CatalogPage{NextCursor: "opaque:2"}
	for i := range 24 {
		p.Items = append(p.Items, MediaCard{ID: fmt.Sprintf("catalog:%d", i), SourceID: "A", Title: fmt.Sprintf("Film %d", i), Kind: MediaMovie})
	}
	// When the first online page loads.
	first.reply <- p
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Film 21") }, "online cards")
	// Then the library offers search and Add Source without manual refresh.
	findUnclipped(t, tt, "Library Search Bar")
	findUnclipped(t, tt, "Add Source")
	if _, ok := tt.Find("Refresh catalog"); ok {
		t.Error("unexpected refresh button in the library")
	}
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

func TestCatalogDetailAutomaticallyLoadsAllEpisodePages(t *testing.T) {
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
	card := MediaCard{ID: "catalog:1", Title: "One Piece", SourceID: "A", Kind: MediaSeries}
	first := nextCatalogCall(t, f.requests)
	first.reply <- CatalogPage{Items: []MediaCard{card}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(card.Title) }, "catalog card")
	f.details[card.ID] = &MediaDetail{MediaCard: card, RemotePath: "season2/1243"}
	if err := tt.Click(card.Title); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	req := nextCatalogCall(t, f.detailsRequested)
	if req.anchor != "season2/1243" {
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
	ep := Episode{ID: "ep1243", Title: "Arrival", SeasonNum: 2, EpisodeNum: 1243, RemotePath: req.anchor, PlayURL: "default", Versions: []MediaVersion{{Label: "A", PlayURL: "first"}, {Label: "B", PlayURL: "second"}}}
	page := func(cursor string, episodes ...Episode) CatalogDetailPage {
		return CatalogDetailPage{Detail: MediaDetail{MediaCard: card, Seasons: []Season{{Number: 2, Episodes: episodes}}}, NextCursor: cursor}
	}
	// The anchor resolves straight to the final page.
	req.reply <- page("", ep)
	start := nextCatalogCall(t, f.detailsRequested)
	if start.cursor != "" || start.anchor != "" {
		t.Fatalf("did not restart at the first page: %+v", start)
	}
	early := Episode{ID: "ep1", Title: "Departure", SeasonNum: 2, EpisodeNum: 1, RemotePath: "season2/1", PlayURL: "earlier"}
	firstEpisodes := []Episode{early}
	for n := 2; n <= largeEpisodeThreshold; n++ {
		firstEpisodes = append(firstEpisodes, Episode{
			ID: fmt.Sprintf("ep%d", n), SeasonNum: 2, EpisodeNum: n,
			RemotePath: fmt.Sprintf("season2/%d", n), PlayURL: "earlier",
		})
	}
	start.reply <- page("s2", firstEpisodes...)
	more := nextCatalogCall(t, f.detailsRequested)
	if more.cursor != "s2" || more.anchor != "" {
		t.Fatalf("wrong episode request %+v", more)
	}
	middle := Episode{ID: "ep966", Title: "Crossing", SeasonNum: 2, EpisodeNum: 966, RemotePath: "season2/966", PlayURL: "middle"}
	firstTwoPages := append(slices.Clone(firstEpisodes), middle)
	more.reply <- page("s3", firstTwoPages...)
	last := nextCatalogCall(t, f.detailsRequested)
	if last.cursor != "s3" || last.anchor != "" {
		t.Fatalf("wrong final episode request %+v", last)
	}
	last.reply <- page("", append(slices.Clone(firstTwoPages), ep)...)
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Departure") && tt.HasText("Crossing") && tt.HasText("Arrival")
	}, "all episode pages")
	if tt.HasText("More episodes") || tt.HasText("加载更多分集") {
		t.Fatal("manual pagination button is still visible")
	}
	if w.detailSeason.Peek() != 2 {
		t.Fatal("incorrect season")
	}
	w.detailEpisodeQuery.Set("966")
	tt.Frame()
	if !tt.HasText("Crossing") || tt.HasText("Departure") || tt.HasText("Arrival") {
		t.Fatal("episode search did not find the match on an earlier page")
	}
	var played string
	w.OnOpenURL = func(url string) { played = url }
	w.playEpisode(&ep)
	if played != "default" {
		t.Fatal("automatic routing should not pin an episode route")
	}
	pinned := catalogChoiceKey(ep.Versions[1], true)
	w.episodeRoute.Set(pinned)
	w.playEpisode(&ep)
	if played != "second" {
		t.Fatal("route ignored")
	}
	played = ""
	w.playEpisode(&early)
	if played != "" || w.episodeRoute.Peek() != pinned {
		t.Fatal("missing pinned source silently opened another route")
	}
	w.PopDetail()
	tt.Frame()
	w.OpenDetail(card.ID)
	tt.Frame()
	req = nextCatalogCall(t, f.detailsRequested)
	req.reply <- page("", ep)
	start = nextCatalogCall(t, f.detailsRequested)
	start.reply <- page("s2", early)
	more = nextCatalogCall(t, f.detailsRequested)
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

func TestCatalogMergedDetail(t *testing.T) {
	t.Run("user opens one work and changes playback without switching details", func(t *testing.T) {
		// Given a film available both locally and online.
		local := MediaCard{ID: "local", Title: "Film", SourceName: "My NAS", SourceID: "nas", Kind: MediaMovie, Year: 2020}
		online := local
		online.ID, online.SourceID, online.SourceName = "catalog:1", "A", "Feed A"
		w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "animation")}, []MediaCard{local})
		local.PlayURL = "beeplayer-file:local"
		f.details[local.ID] = &MediaDetail{MediaCard: local, Versions: []MediaVersion{
			{ID: "local", Label: "Local file", SourceID: local.SourceID, PlayURL: "beeplayer-file:local"},
			{ID: "online", Label: "Route A", SourceID: online.SourceID, PlayURL: "beeplayer-vfs:online"},
		}}
		first := nextCatalogCall(t, f.requests)
		first.reply <- CatalogPage{Items: []MediaCard{online}}
		waitUntilWelcome(t, tt, func() bool { return len(w.catalogWall.origins[local.ID]) == 2 }, "grouped poster")

		// When the user opens the grouped poster.
		if err := tt.Click("Film"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()

		// Then the playback menu is the only selector, even when the other card was evicted.
		if _, ok := tt.Find("Source"); ok || tt.HasText("Feed A · Online") {
			t.Fatal("detail asks the user to choose a source")
		}
		if f.restored.ID != online.ID {
			t.Fatal("the online sibling was not made available for automatic discovery")
		}
		if err := tt.Click("Version"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if err := tt.Click("Route A"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if w.detailID.Peek() != local.ID || w.detailVersion.Peek() != "online" || len(f.detailsRequested) > 0 {
			t.Fatal("changing playback reopened the work")
		}
		assertReactiveClean(t, tt)
	})

	t.Run("user sees why a work without a route cannot play", func(t *testing.T) {
		online := MediaCard{ID: "catalog:1", SourceID: "A", Title: "Film", Kind: MediaMovie}
		w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "animation")}, nil)
		f.details[online.ID] = &MediaDetail{MediaCard: online}
		w.OpenDetail(online.ID)
		tt.Frame()
		d := nextCatalogCall(t, f.detailsRequested)
		d.reply <- CatalogDetailPage{Detail: MediaDetail{MediaCard: online}, UnavailableReason: "No legal playback route"}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("No legal playback route") }, "unavailable reason")
		if _, ok := tt.Find(detailPlayCTALabelForSeason(&MediaDetail{MediaCard: online}, nil)); ok {
			t.Fatal("showed play button for unavailable work")
		}
		assertReactiveClean(t, tt)
	})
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

func TestCatalogMissingEpisode(t *testing.T) {
	w, f, tt := catalogFixture(t, 1080, []CatalogSource{catalogFixtureSource("A", "anim")}, nil)
	first := nextCatalogCall(t, f.requests)
	card := MediaCard{ID: "catalog:one", Title: "Novel", SourceID: "A", Kind: MediaSeries}
	first.reply <- CatalogPage{Items: []MediaCard{card}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(card.Title) }, "catalog series")
	f.details[card.ID] = &MediaDetail{MediaCard: card, RemotePath: "removed"}
	w.OpenDetail(card.ID)
	tt.Frame()
	d := nextCatalogCall(t, f.detailsRequested)
	det := MediaDetail{MediaCard: card, RemotePath: "removed", Seasons: []Season{{Number: 1, Episodes: []Episode{{ID: "first", SeasonNum: 1, EpisodeNum: 1, Title: "A", PlayURL: "wrong", RemotePath: "1"}}}}}
	d.reply <- CatalogDetailPage{Detail: det}
	start := nextCatalogCall(t, f.detailsRequested)
	start.reply <- CatalogDetailPage{Detail: det}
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
	w.openAddSourceModalForKind(SourceLocal)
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

func TestCatalogDetailMultiSeasonLazyLoad(t *testing.T) {
	src := catalogFixtureSource("os", "shows")
	w, f, tt := catalogFixture(t, 1280, []CatalogSource{src}, nil)
	nextCatalogCall(t, f.requests)

	card := MediaCard{
		ID: "catalog:os:douban:37090480", CatalogID: "catalog:os:douban:37090480", CatalogItemID: "douban:37090480",
		CatalogRevision: 1, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "十三邀 第九季", Year: 2026,
	}
	f.details[card.ID] = &MediaDetail{MediaCard: card}
	w.OpenDetail(card.ID)
	tt.Frame()

	first := nextCatalogCall(t, f.detailsRequested)
	if first.season != 0 {
		t.Fatalf("expected initial season 0, got %d", first.season)
	}
	s9Ep := Episode{ID: "ep9-1", SeasonNum: 9, EpisodeNum: 1, Title: "第01集", PlayURL: "beeplayer-vfs:?s=9&e=1", RemotePath: "catalog/douban:37090480/ep-1"}
	first.reply <- CatalogDetailPage{
		DefaultSeason: 9,
		Detail: MediaDetail{
			MediaCard: MediaCard{ID: card.ID, CatalogID: card.ID, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "十三邀", Year: 2026},
			Seasons: []Season{
				{Number: 1, DisplayTitle: "十三邀 第一季", Year: 2016, CatalogUnloaded: true},
				{Number: 8, DisplayTitle: "十三邀 第八季", Year: 2024, CatalogUnloaded: true},
				{Number: 9, DisplayTitle: "十三邀 第九季", Year: 2026, Overview: "第九季简介", Episodes: []Episode{s9Ep}},
			},
		},
	}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("十三邀 第九季") && w.detailSeason.Peek() == 9 }, "season 9 default")
	if tt.HasText("Season 0") || tt.HasText("第 0 季") {
		t.Fatal("unexpected Season 0 tab")
	}

	// Switch to Season 8 and verify lazy season request & hero update.
	tab8 := "Season 8"
	if !tt.HasText(tab8) {
		tab8 = "第 8 季"
	}
	if err := tt.Click(tab8); err != nil {
		t.Fatalf("click %q: %v", tab8, err)
	}
	tt.Frame()
	second := nextCatalogCall(t, f.detailsRequested)
	if second.season != 8 {
		t.Fatalf("expected lazy load for season 8, got %d", second.season)
	}
	s8Ep := Episode{ID: "ep8-1", SeasonNum: 8, EpisodeNum: 1, Title: "许知远重访许倬云", PlayURL: "beeplayer-vfs:?s=8&e=1", RemotePath: "catalog/douban:36969257/ep-1"}
	s8Page := CatalogDetailPage{
		DefaultSeason: 9,
		NextCursor:    "season-8-next",
		Detail: MediaDetail{
			MediaCard: MediaCard{ID: card.ID, CatalogID: card.ID, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "十三邀", Year: 2026},
			Seasons: []Season{
				{Number: 1, DisplayTitle: "十三邀 第一季", Year: 2016, CatalogUnloaded: true},
				{Number: 8, DisplayTitle: "十三邀 第八季", Year: 2024, Overview: "第八季简介", Episodes: []Episode{s8Ep}},
				{Number: 9, DisplayTitle: "十三邀 第九季", Year: 2026, Overview: "第九季简介", Episodes: []Episode{s9Ep}},
			},
		},
	}
	second.reply <- s8Page
	next := nextCatalogCall(t, f.detailsRequested)
	if next.season != 8 || next.cursor != s8Page.NextCursor {
		t.Fatalf("unexpected next request for Season 8: %+v", next)
	}
	next.reply <- s8Page
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Retry") && tt.HasText("1. 许知远重访许倬云") }, "cyclic cursor error with partial episodes")
	if err := tt.Click("Retry"); err != nil {
		t.Fatal(err)
	}
	retry := nextCatalogCall(t, f.detailsRequested)
	if retry.season != 8 || retry.cursor != "" || !retry.refresh {
		t.Fatalf("unexpected retry for Season 8: %+v", retry)
	}
	retry.reply <- s8Page
	next = nextCatalogCall(t, f.detailsRequested)
	lastPage := s8Page
	lastPage.NextCursor = ""
	lastPage.Detail.Seasons = slices.Clone(s8Page.Detail.Seasons)
	lastPage.Detail.Seasons[1].Episodes = []Episode{s8Ep, {ID: "ep8-2", SeasonNum: 8, EpisodeNum: 2, Title: "重逢", PlayURL: "beeplayer-vfs:?s=8&e=2"}}
	next.reply <- lastPage
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("十三邀 第八季") && tt.HasText("第八季简介") && tt.HasText("1. 许知远重访许倬云") && tt.HasText("2. 重逢") && !tt.HasText("Retry")
	}, "season 8 loaded")
	assertReactiveClean(t, tt)
}

func TestCatalogDetailLoadingCapsuleAlignsSpinnerAndText(t *testing.T) {
	tt := ui.NewTester(func() {
		renderDetailActionLoadingSkeleton(nil, false, func() studio.Colors { return studio.LightColors }, "Loading…")
	}, 360, 80)
	t.Cleanup(tt.Close)
	tt.Frame()

	spinner, ok := tt.AccessByRole(ui.RoleProgress, "")
	if !ok {
		t.Fatal("missing loading spinner")
	}
	text := findUnclipped(t, tt, "Catalog Detail Status")
	icon := spinner.UnclippedBounds
	if icon.X+icon.W >= text.X {
		t.Fatalf("spinner must be to the left of the loading text: spinner=%+v text=%+v", icon, text)
	}
	assertDIPNear(t, "loading text center Y", text.Y+text.H/2, icon.Y+icon.H/2, 1)
}

func TestCatalogDetailZeroCLS(t *testing.T) {
	src := catalogFixtureSource("os", "shows")
	w, f, tt := catalogFixture(t, 1280, []CatalogSource{src}, nil)
	nextCatalogCall(t, f.requests)

	// Preview card mirrors a Douban search/ranking card: no overview, no seasons yet, already has top cast.
	card := MediaCard{
		ID: "catalog:os:douban:37090480", CatalogID: "catalog:os:douban:37090480", CatalogItemID: "douban:37090480",
		CatalogRevision: 1, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "十三邀 第九季", Year: 2026,
		Genres: []string{"纪录片", "历史", "脱口秀"}, Countries: []string{"中国大陆"}, Rating: 8.8,
	}
	f.details[card.ID] = &MediaDetail{
		MediaCard: card,
		Genres:    card.Genres,
		Countries: card.Countries,
		Cast:      []string{"许知远", "姚明", "金国威"},
	}
	w.OpenDetail(card.ID)
	tt.Frame()

	first := nextCatalogCall(t, f.detailsRequested)
	// Frame 0: Initial loading state must render skeletons for overview, play capsule, route pill, and season/episode shelf.
	for _, label := range []string{"Detail Overview Skeleton", "Detail Play Loading Capsule", "Detail Route Loading Pill", "Detail Season Section Skeleton", "Detail Episodes Skeleton"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("missing loading skeleton %q", label)
		}
	}
	mustBounds := func(label string) (float32, float32, float32, float32) {
		t.Helper()
		el, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing element %q", label)
		}
		return el.X, el.Y, el.W, el.H
	}
	favLabel := "Favorite"
	if _, ok := tt.Find(favLabel); !ok {
		favLabel = "收藏"
	}
	_, titleY0, _, _ := mustBounds("Detail Hero Title")
	_, actionsY0, _, _ := mustBounds("Detail Hero Actions")
	favX0, favY0, _, _ := mustBounds(favLabel)
	_, castY0, _, _ := mustBounds("Detail Cast Row")

	// Frame 1: Full Season 9 detail arrives (3-line overview, Play CTA + route selector, 9 seasons, 3 episodes).
	s9Ep := Episode{
		ID: "ep9-1", SeasonNum: 9, EpisodeNum: 1, Title: "第01集",
		PlayURL: "beeplayer-vfs:?s=9&e=1", RemotePath: "catalog/douban:37090480/ep-1",
		Versions: []MediaVersion{{ID: "v1", Label: "量子资源", PlayURL: "beeplayer-vfs:?s=9&e=1&r=1"}, {ID: "v2", Label: "非凡资源", PlayURL: "beeplayer-vfs:?s=9&e=1&r=2"}},
	}
	s9Overview := "第九季迎来崭新的开始。在时代巨变中，尝试打破思想的悬浮，深入世界粗砺而真实的肌理。许知远与那些对时代持有独特见解的嘉宾同行，在具体的行动中辨认方向。"
	first.reply <- CatalogDetailPage{
		DefaultSeason: 9,
		Detail: MediaDetail{
			MediaCard: MediaCard{ID: card.ID, CatalogID: card.ID, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "十三邀", Year: 2026, Rating: 8.8},
			Genres:    card.Genres,
			Countries: card.Countries,
			Cast:      []string{"许知远", "姚明", "金国威"},
			Seasons: []Season{
				{Number: 1, DisplayTitle: "十三邀 第一季", Year: 2016, CatalogUnloaded: true},
				{Number: 8, DisplayTitle: "十三邀 第八季", Year: 2024, CatalogUnloaded: true},
				{Number: 9, DisplayTitle: "十三邀 第九季", Year: 2026, Overview: s9Overview, Episodes: []Episode{s9Ep}},
			},
		},
	}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("十三邀 第九季") && !tt.HasText("Detail Episodes Skeleton") }, "season 9 loaded")

	_, titleY1, _, _ := mustBounds("Detail Hero Title")
	_, actionsY1, _, _ := mustBounds("Detail Hero Actions")
	favX1, favY1, _, _ := mustBounds(favLabel)
	_, castY1, _, _ := mustBounds("Detail Cast Row")

	absDiff := func(a, b float32) float32 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if d := absDiff(titleY0, titleY1); d > 24 {
		t.Errorf("Hero Title shifted vertically on load: before=%.1f after=%.1f (delta=%.1f)", titleY0, titleY1, d)
	}
	if d := absDiff(actionsY0, actionsY1); d > 24 {
		t.Errorf("Hero Actions shifted vertically on load: before=%.1f after=%.1f (delta=%.1f)", actionsY0, actionsY1, d)
	}
	if d := absDiff(favX0, favX1); d > 40 {
		t.Errorf("Favorite button shifted horizontally on load: before=%.1f after=%.1f (delta=%.1f)", favX0, favX1, d)
	}
	if d := absDiff(favY0, favY1); d > 24 {
		t.Errorf("Favorite button shifted vertically on load: before=%.1f after=%.1f (delta=%.1f)", favY0, favY1, d)
	}
	if d := absDiff(castY0, castY1); d > 24 {
		t.Errorf("Cast Row shifted vertically on load: before=%.1f after=%.1f (delta=%.1f)", castY0, castY1, d)
	}

	// Frame 2: Switch to unloaded Season 8 — episode shelf & overview skeletons keep Cast Row & Favorite button locked in place!
	tab8 := "Season 8"
	if !tt.HasText(tab8) {
		tab8 = "第 8 季"
	}
	if err := tt.Click(tab8); err != nil {
		t.Fatalf("click %q: %v", tab8, err)
	}
	tt.Frame()
	second := nextCatalogCall(t, f.detailsRequested)
	if _, ok := tt.Find("Detail Episodes Skeleton"); !ok {
		t.Fatal("expected episode skeleton while lazy-loading Season 8")
	}
	if _, ok := tt.Find("Detail Overview Skeleton"); !ok {
		t.Fatal("expected overview skeleton while lazy-loading Season 8")
	}
	favX2, _, _, _ := mustBounds(favLabel)
	_, castY2, _, _ := mustBounds("Detail Cast Row")
	if d := absDiff(favX1, favX2); d > 40 {
		t.Errorf("Favorite button shifted horizontally during season switch: before=%.1f during=%.1f (delta=%.1f)", favX1, favX2, d)
	}
	if d := absDiff(castY1, castY2); d > 24 {
		t.Errorf("Cast Row shifted vertically during season switch: before=%.1f during=%.1f (delta=%.1f)", castY1, castY2, d)
	}

	// Frame 3: Season 8 finishes loading.
	s8Ep := Episode{
		ID: "ep8-1", SeasonNum: 8, EpisodeNum: 1, Title: "第01集",
		PlayURL: "beeplayer-vfs:?s=8&e=1", RemotePath: "catalog/douban:36969257/ep-1",
		Versions: []MediaVersion{{ID: "v81", Label: "量子资源", PlayURL: "beeplayer-vfs:?s=8&e=1&r=1"}, {ID: "v82", Label: "非凡资源", PlayURL: "beeplayer-vfs:?s=8&e=1&r=2"}},
	}
	second.reply <- CatalogDetailPage{
		DefaultSeason: 9,
		Detail: MediaDetail{
			MediaCard: MediaCard{ID: card.ID, CatalogID: card.ID, SourceID: src.ID, SourceName: src.Name, Kind: MediaSeries, Title: "十三邀", Year: 2026, Rating: 8.8},
			Genres:    card.Genres,
			Countries: card.Countries,
			Cast:      []string{"许知远", "姚明", "金国威"},
			Seasons: []Season{
				{Number: 1, DisplayTitle: "十三邀 第一季", Year: 2016, CatalogUnloaded: true},
				{Number: 8, DisplayTitle: "十三邀 第八季", Year: 2024, Overview: s9Overview, Episodes: []Episode{s8Ep}},
				{Number: 9, DisplayTitle: "十三邀 第九季", Year: 2026, Overview: s9Overview, Episodes: []Episode{s9Ep}},
			},
		},
	}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("十三邀 第八季") && !tt.HasText("Detail Episodes Skeleton") }, "season 8 loaded")
	_, castY3, _, _ := mustBounds("Detail Cast Row")
	if d := absDiff(castY2, castY3); d > 24 {
		t.Errorf("Cast Row shifted vertically after season 8 loaded: during=%.1f after=%.1f (delta=%.1f)", castY2, castY3, d)
	}
	assertReactiveClean(t, tt)
}
