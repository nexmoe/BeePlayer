package welcome

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func homeSource(id string) CatalogSource {
	src := catalogFixtureSource(id, "ranked")
	src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections] = []vfs.LibraryMutation{
		{ID: "rank", Kind: "insert", Label: "Trending", Category: "category:ranked", Placement: vfs.LibraryPlacement{Position: "before", Anchor: pluginui.AnchorWelcomeHomeRecentlyAdded, Priority: 10}},
		{ID: "theaters", Kind: "insert", Label: "In theaters", Category: "movies", Placement: vfs.LibraryPlacement{Position: "before", Anchor: pluginui.AnchorWelcomeHomeRecentlyAdded, Priority: 20}},
	}
	return src
}

func homeFixture(t *testing.T, sources []CatalogSource, slots *pluginui.SlotRegistry) (*WelcomeWindow, *fixtureCatalog, *ui.Tester) {
	t.Helper()
	f := &fixtureCatalog{stubLibrary: &stubLibrary{details: map[string]*MediaDetail{}}, sources: sources, requests: make(chan catalogCall, 32), detailsRequested: make(chan catalogDetailCall, 32)}
	w := New(WelcomeDeps{Library: f, PluginSlots: slots})
	w.SelectNav(NavHome)
	tt := ui.NewTester(w.View(), 710, 900)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()
	return w, f, tt
}

func TestCatalogHomeIndependentSections(t *testing.T) {
	_, f, tt := homeFixture(t, []CatalogSource{homeSource("A")}, nil)
	tt.Resize(710, 1400)
	tt.Frame()
	a, b := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if a.req.Category == "movies" {
		a, b = b, a
	}
	if a.req.Category != "category:ranked" || b.req.Category != "movies" || a.req.Limit != 12 || a.req.Query != "" || a.source != "A" {
		t.Fatalf("home queries %v %v", a.req, b.req)
	}
	card := MediaCard{ID: "catalog:One", SourceID: "A", Kind: MediaSeries, Title: "Ranked Series"}
	f.details[card.ID] = &MediaDetail{MediaCard: card}
	a.reply <- CatalogPage{Items: []MediaCard{card}}
	close(b.reply)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(card.Title) && tt.HasText("Retry In theaters") }, "independent retry")
	if err := tt.Click("Retry In theaters"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	retry := nextCatalogCall(t, f.requests)
	if !retry.refresh || retry.req.Category != "movies" || len(f.detailsRequested) > 0 {
		t.Fatal("wrong retry or premature detail request")
	}
	retry.reply <- CatalogPage{}
	waitUntilWelcome(t, tt, func() bool { return !tt.HasText("In theaters") && tt.HasText(card.Title) }, "hide empty row")
	if err := tt.Click(card.Title); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := nextCatalogCall(t, f.detailsRequested)
	if d.id != card.ID || f.restored.ID != card.ID {
		t.Fatalf("wrong card on open %s %s", d.id, f.restored.ID)
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeSlotResolutionAndTeardown(t *testing.T) {
	slots := pluginui.NewSlotRegistry()
	const slot = pluginui.SlotWelcomeHomeSections
	if err := slots.RegisterMutation(pluginui.SlotMutation{Kind: "insert", PluginID: "org.example", SlotID: slot, ID: "static", Placement: pluginui.Placement{Position: "before", Anchor: pluginui.AnchorWelcomeHomeRecentlyAdded, Priority: 15}}); err != nil {
		t.Fatal(err)
	}
	a, b := homeSource("A"), homeSource("B")
	a.Schema.Layout.Slots[slot] = append(a.Schema.Layout.Slots[slot],
		vfs.LibraryMutation{ID: "hide", Kind: "hide", TargetAnchor: "builtin:welcome.home.movies"},
		vfs.LibraryMutation{ID: "move", Kind: "reorder", TargetAnchor: "builtin:welcome.home.videos", Placement: vfs.LibraryPlacement{Position: "start"}})
	w, f, tt := homeFixture(t, []CatalogSource{a, b}, slots)
	res, rows := w.homeSections()
	var ids []string
	for _, item := range res.Items {
		ids = append(ids, item.ID)
	}
	i := slices.Index(ids, "rank")
	if len(rows) != 4 || ids[0] != "videos" || slices.Contains(ids, "movies") || i < 0 || i+6 > len(ids) || !slices.Equal(ids[i:i+6], []string{"rank", "rank", "static", "theaters", "theaters", "recentlyAdded"}) {
		t.Fatalf("unexpected layout %v", ids)
	}
	if !tt.HasText("Trending · Feed A") || !tt.HasText("Trending · Feed B") {
		t.Fatal(tt.Texts())
	}
	call := nextCatalogCall(t, f.requests)
	f.sources = nil
	f.notify()
	tt.Frame()
	res, rows = w.homeSections()
	if call.ctx.Err() == nil || len(rows) != 0 || tt.HasText("Trending · Feed A") || !slices.ContainsFunc(res.Items, func(it pluginui.ResolvedItem) bool { return it.ID == "movies" }) {
		t.Fatal("source mutations or request survived removal")
	}
	if items := slots.ResolveSlot(slot, nil, nil).Items; len(items) != 1 || items[0].ID != "static" {
		t.Fatalf("registry polluted: %v", items)
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeSharedRowsFollowActiveSubscription(t *testing.T) {
	a, b, c := homeSource("A"), homeSource("B"), homeSource("C")
	b.Provider = a.Provider
	for _, src := range []CatalogSource{a, b, c} {
		sections := src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections]
		sections[0].SharedKey = "rank"
	}
	w, f, tt := homeFixture(t, []CatalogSource{a, b, c}, nil)
	_, rows := w.homeSections()
	if len(rows) != 5 || rows["@catalog/A:rank"].source != "A" || rows["@catalog/C:rank"].source != "C" {
		t.Fatalf("expected two distinct provider charts and three subscription rows, got %v", rows)
	}
	f.sources = []CatalogSource{b}
	f.notify()
	tt.Frame()
	_, rows = w.homeSections()
	if len(rows) != 2 || rows["@catalog/B:rank"].title != "Trending" {
		t.Fatalf("active subscription did not take over: %v", rows)
	}
	assertReactiveClean(t, tt)
}

func rankingSource(id string) CatalogSource {
	src := homeSource(id)
	rows := src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections]
	for i := range rows {
		rows[i].Presentation = "ranking"
	}
	return src
}

func TestCatalogHomeRankingCards(t *testing.T) {
	w, f, tt := homeFixture(t, []CatalogSource{rankingSource("A")}, nil)
	tt.Resize(1240, 1200)
	tt.Frame()
	rank, movies := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if movies.req.Category != "movies" {
		rank, movies = movies, rank
	}
	if rank.req.Category != "category:ranked" || rank.req.Limit != 5 || movies.req.Limit != 5 {
		t.Fatalf("unexpected ranking requests %v %v", rank.req, movies.req)
	}
	first := MediaCard{ID: "catalog:one", SourceID: "A", Title: "First series", Year: 2026, Genres: []string{"Comedy", "Drama", "Mystery"}, Rating: 8.7}
	entries := []MediaCard{first}
	for _, name := range []string{"Two", "Three", "Four", "Five"} {
		entries = append(entries, MediaCard{ID: "catalog:" + name, SourceID: "A", Title: name})
	}
	rank.reply <- CatalogPage{Items: entries, NextCursor: "p2"}
	close(movies.reply)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Five") && tt.HasText("Retry In theaters") }, "independent chart error")
	if !tt.HasText("2026 · Comedy / Drama") || !tt.HasText("★ 8.7") {
		t.Fatalf("missing metadata %v", tt.Texts())
	}
	find := func(id string) ui.Rect {
		t.Helper()
		rect, ok := tt.Find("Home Ranking @catalog/A:" + id)
		if !ok {
			t.Fatal("missing chart", id)
		}
		return rect
	}
	a, b := find("rank"), find("theaters")
	if a.Y != b.Y || a.X+a.W >= b.X || b.X+b.W > 1240 {
		t.Fatalf("chart cards not side by side: %v %v", a, b)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("Retry In theaters")
	retry := nextCatalogCall(t, f.requests)
	if !retry.refresh || retry.req.Category != "movies" {
		t.Fatal("wrong chart retried")
	}
	retry.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:movie", SourceID: "A", Title: "Cinema pick"}}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Cinema pick") }, "movie retry")
	click("View All Trending")
	next := nextCatalogCall(t, f.requests)
	if next.req.Cursor != "p2" || next.req.Category != rank.req.Category || len(f.detailsRequested) != 0 || len(w.catalogWall.items) != 0 {
		t.Fatal("chart did not use its own cursor")
	}
	sixth := MediaCard{ID: "catalog:six", SourceID: "A", Title: "Six"}
	f.details[sixth.ID] = &MediaDetail{MediaCard: sixth}
	next.reply <- CatalogPage{Items: []MediaCard{first, sixth}, NextCursor: "p3"}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Six") }, "chart dialog")
	// Six items do not fill the chart dialog viewport yet, so virtual scrolling
	// auto-fetches the next page without rendering a "Load more" button.
	third := nextCatalogCall(t, f.requests)
	if third.req.Cursor != "p3" {
		t.Fatal("wrong next page")
	}
	third.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:seven", Title: "Seven", SourceID: "A"}}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Seven") }, "append chart entries")
	if tt.HasText("Load more Trending") || tt.HasText("Load more") || tt.HasText("加载更多") {
		t.Fatalf("unexpected load-more button in virtualized chart dialog: %v", tt.Texts())
	}
	click("Close")
	tt.Advance(350 * time.Millisecond)
	if tt.HasText("Six") || !tt.HasText("Five") || !tt.HasText("Cinema pick") {
		t.Fatal("preview lost after close")
	}
	tt.Resize(375, 760)
	tt.Frame()
	a, b = find("rank"), find("theaters")
	if a.X+a.W > 375 || b.X >= 375 || a.Y != b.Y || len(f.requests) > 0 {
		t.Fatalf("compact layout: %v %v", a, b)
	}
	w.scrollFor(NavHome).ScrollTo(0, 100)
	tt.Frame()
	click("View All Trending")
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Six") }, "reopen without reloading pages")
	click("Six")
	if d := nextCatalogCall(t, f.detailsRequested); d.id != sixth.ID || f.restored.ID != sixth.ID {
		t.Fatal("chart item did not restore its own detail")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeRankingVirtualScroll(t *testing.T) {
	w, f, tt := homeFixture(t, []CatalogSource{rankingSource("A")}, nil)
	tt.Resize(1240, 900)
	tt.Frame()
	rank, movies := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if movies.req.Category != "movies" {
		rank, movies = movies, rank
	}
	makeEntries := func(from, to int) []MediaCard {
		out := make([]MediaCard, 0, to-from+1)
		for i := from; i <= to; i++ {
			title := fmt.Sprintf("Chart %02d", i)
			out = append(out, MediaCard{ID: fmt.Sprintf("catalog:%02d", i), SourceID: "A", Title: title})
		}
		return out
	}
	rank.reply <- CatalogPage{Items: makeEntries(1, 5), NextCursor: "p2"}
	movies.reply <- CatalogPage{}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Chart 05") }, "initial preview")

	if err := tt.Click("View All Trending"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p2 := nextCatalogCall(t, f.requests)
	if p2.req.Cursor != "p2" || p2.req.Limit != rankingPageSize {
		t.Fatalf("unexpected page 2 request: %+v", p2.req)
	}
	p2.reply <- CatalogPage{Items: makeEntries(6, 25), NextCursor: "p3"}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Chart 06") }, "page 2 rendered")
	if tt.HasText("Load more Trending") || tt.HasText("Load more") || tt.HasText("加载更多") {
		t.Fatalf("load more button should not exist: %v", tt.Texts())
	}
	// Page 2 already overflows the dialog viewport: later rows must be virtualized
	// and page 3 must not be fetched until the user scrolls near the end.
	if tt.HasText("Chart 25") {
		t.Fatal("expected far-off row Chart 25 to be virtualized before scrolling")
	}
	select {
	case unexpected := <-f.requests:
		t.Fatalf("unexpected eager page fetch before scrolling: %+v", unexpected.req)
	default:
	}

	listRect, ok := tt.Find("Chart Virtual List @catalog/A:rank")
	if !ok {
		t.Fatal("missing virtual list")
	}
	center := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
	var p3 catalogCall
	gotP3 := false
	for range 12 {
		tt.Scroll(center, 0, 240)
		tt.Frame()
		select {
		case p3 = <-f.requests:
			gotP3 = true
		default:
		}
		if gotP3 {
			break
		}
	}
	if !gotP3 {
		t.Fatal("scrolling virtual list near end did not trigger page 3 fetch")
	}
	if p3.req.Cursor != "p3" {
		t.Fatalf("expected cursor p3, got %+v", p3.req)
	}
	// Verify error recovery keeps a Retry button (without restoring Load more).
	close(p3.reply)
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Retry Trending") }, "page 3 retry")
	if err := tt.Click("Retry Trending"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p3Retry := nextCatalogCall(t, f.requests)
	if !p3Retry.refresh || p3Retry.req.Cursor != "p3" {
		t.Fatalf("unexpected retry request: %+v", p3Retry.req)
	}
	p3Retry.reply <- CatalogPage{Items: makeEntries(26, 30)}
	waitUntilWelcome(t, tt, func() bool {
		tt.Scroll(center, 0, 240)
		tt.Frame()
		return tt.HasText("Chart 30")
	}, "scroll to page 3 end")
	if tt.HasText("Load more Trending") || tt.HasText("Load more") || tt.HasText("加载更多") {
		t.Fatalf("unexpected load more button after paging: %v", tt.Texts())
	}
	_ = w
	assertReactiveClean(t, tt)
}

func TestCatalogHomeRankingEmptyAndRemoved(t *testing.T) {
	_, f, tt := homeFixture(t, []CatalogSource{rankingSource("A")}, nil)
	a, b := nextCatalogCall(t, f.requests), nextCatalogCall(t, f.requests)
	if a.req.Category == "movies" {
		a, b = b, a
	}
	a.reply <- CatalogPage{}
	waitUntilWelcome(t, tt, func() bool { return !tt.HasText("Trending") && tt.HasText("In theaters") }, "hide just the empty chart")
	f.sources = nil
	f.notify()
	tt.Frame()
	select {
	case <-b.ctx.Done():
	default:
		t.Fatal("removed subscription kept a chart request alive")
	}
	tt.Frame()
	if tt.HasText("Stale page") || tt.HasText("In theaters") {
		t.Fatal("removed chart reappeared")
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeRankingShelfBoundary(t *testing.T) {
	src := rankingSource("A")
	const slot = pluginui.SlotWelcomeHomeSections
	src.Schema.Layout.Slots[slot] = append(src.Schema.Layout.Slots[slot], vfs.LibraryMutation{
		Kind: "insert", ID: "regular", Label: "Editors", Category: "all", Presentation: "shelf",
		Placement: vfs.LibraryPlacement{Position: "before", Anchor: pluginui.AnchorWelcomeHomeRecentlyAdded, Priority: 15},
	})
	_, f, tt := homeFixture(t, []CatalogSource{src}, nil)
	for range 3 {
		req := nextCatalogCall(t, f.requests)
		if (req.req.Category == "all") != (req.req.Limit == 12) {
			t.Fatal("wrong layout limit", req.req)
		}
	}
	for _, label := range []string{"Home Rankings @catalog/A:rank", "Home Catalog Row @catalog/A:regular", "Home Rankings @catalog/A:theaters"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatal("missing ordered shelf", label)
		}
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeOrderConfinedToPluginAndAnchor(t *testing.T) {
	src := rankingSource("A")
	rows := src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections]
	for i := range rows {
		rows[i].Settings = &vfs.HomeSectionSettings{Order: "order"}
	}
	const owner = "@catalog/A"
	for pref, swap := range map[string]bool{
		"theaters,rank": true, "rank,theaters": false, "rank,rank": false, "theaters": false, "rank,unknown": false, "theaters,rank,rank": false,
	} {
		items := []pluginui.ResolvedItem{{AnchorID: owner + ":rank"}, {AnchorID: "@catalog/B:rank"}, {AnchorID: owner + ":theaters"}}
		applyHomeOrder(items, homeOrder(owner, rows, map[string]any{"order": pref}))
		first, last := owner+":rank", owner+":theaters"
		if swap {
			first, last = last, first
		}
		if items[0].AnchorID != first || items[1].AnchorID != "@catalog/B:rank" || items[2].AnchorID != last {
			t.Errorf("bad order for %q: %+v", pref, items)
		}
	}
	rows[1].Placement.Anchor = "builtin:welcome.home.movies"
	if len(homeOrder(owner, rows, map[string]any{"order": "theaters,rank"})) != 0 {
		t.Fatal("settings must not move a section between anchors")
	}
}

func libraryTabsHomeSource(id string) CatalogSource {
	return CatalogSource{
		ID: id, Name: "Feed " + id, Provider: "org.test/" + id, Browse: true, Search: true, Revision: 1,
		Schema: vfs.PluginLibrarySchema{
			Catalog: &vfs.CatalogSchema{
				Version:    1,
				Categories: []string{"movies", "series", "category:anime", "category:shows", "category:hot"},
			},
			Categories: []vfs.PluginLibraryField{
				{ID: "anime", Label: "Anime"},
				{ID: "shows", Label: "Shows"},
				{ID: "hot", Label: "Hot Chart"},
			},
			Layout: &vfs.LibraryLayout{
				Preset: "media",
				Slots: map[string][]vfs.LibraryMutation{
					pluginui.SlotWelcomeHomeSections: {
						{
							ID: "hot", Kind: "insert", Label: "Hot Chart", Category: "category:hot",
							Presentation: "ranking",
							Placement:    vfs.LibraryPlacement{Position: "before", Anchor: pluginui.AnchorWelcomeHomeRecentlyAdded, Priority: 10},
						},
					},
					pluginui.SlotWelcomeLibraryTabs: {
						{Kind: "insert", ID: "anime", Category: "category:anime", Label: "Anime", SharedKey: "anime"},
						{Kind: "insert", ID: "shows", Category: "category:shows", Label: "Shows", SharedKey: "shows"},
					},
				},
			},
		},
	}
}

func TestCatalogHomeAutoLibraryShelvesOrderAndViewAll(t *testing.T) {
	w, f, tt := homeFixture(t, []CatalogSource{libraryTabsHomeSource("A")}, nil)
	tt.Resize(1240, 2400)
	tt.Frame()

	// Expect 1 ranking chart (limit 5) + 4 auto library shelves (movies, series, anime, shows, limit 12).
	// Because homeRequests caps concurrency at 4, reply as requests arrive so the 5th request starts.
	got := make(map[string]catalogCall)
	for len(got) < 5 {
		req := nextCatalogCall(t, f.requests)
		got[req.req.Category] = req
		switch req.req.Category {
		case "category:hot":
			if req.req.Limit != rankingPreview {
				t.Fatalf("ranking limit = %d, want %d", req.req.Limit, rankingPreview)
			}
			req.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:hot1", SourceID: "A", Title: "Hot Title"}}}
		case "movies":
			if req.req.Limit != 12 {
				t.Fatalf("movies shelf limit = %d, want 12", req.req.Limit)
			}
			req.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:m1", SourceID: "A", Kind: MediaMovie, Title: "Movie One"}}}
		case "series":
			req.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:s1", SourceID: "A", Kind: MediaSeries, Title: "Series One"}}}
		case "category:anime":
			req.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:a1", SourceID: "A", Kind: MediaSeries, Title: "Anime One"}}}
		case "category:shows":
			req.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:sh1", SourceID: "A", Kind: MediaSeries, Title: "Show One"}}}
		default:
			t.Fatalf("unexpected category request: %+v", req.req)
		}
	}

	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Hot Title") && tt.HasText("Movie One") && tt.HasText("Series One") &&
			tt.HasText("Anime One") && tt.HasText("Show One")
	}, "render ranking chart and all auto-generated library shelves")

	// Verify vertical order: ranking chart at top, followed by Movies, Series, Anime, Shows in Library tab order.
	findRect := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing section %q", label)
		}
		return r
	}
	rankRect := findRect("Home Ranking @catalog/A:hot")
	moviesRect := findRect("Home Catalog @library/A:movies")
	seriesRect := findRect("Home Catalog @library/A:series")
	animeRect := findRect("Home Catalog @library/A:shared:anime")
	showsRect := findRect("Home Catalog @library/A:shared:shows")
	if !(rankRect.Y < moviesRect.Y && moviesRect.Y < seriesRect.Y && seriesRect.Y < animeRect.Y && animeRect.Y < showsRect.Y) {
		t.Fatalf("unexpected vertical order: rank=%v movies=%v series=%v anime=%v shows=%v",
			rankRect, moviesRect, seriesRect, animeRect, showsRect)
	}

	// Clicking "View All" on an auto-generated library shelf navigates to Library with that exact tab selected.
	w.catalogScope.Set(indexScope)
	viewAllLabel := i18n.T("welcome.action.viewAll") + " Anime"
	if err := tt.Click(viewAllLabel); err != nil {
		t.Fatalf("click %q: %v", viewAllLabel, err)
	}
	tt.Frame()
	if gotNav := w.selectedNav.Get(); gotNav != NavAllMedia {
		t.Fatalf("selectedNav = %q, want %q", gotNav, NavAllMedia)
	}
	if gotTab := w.libraryCategory.Get(); gotTab != LibraryCategory("shared:anime") {
		t.Fatalf("libraryCategory = %q, want %q", gotTab, "shared:anime")
	}
	if gotScope := w.catalogScope.Get(); gotScope != "" {
		t.Fatalf("catalogScope = %q, want empty", gotScope)
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeUnifiedLibraryShelvesRespectHidesAndDedup(t *testing.T) {
	src := libraryTabsHomeSource("A")
	src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections] = append(
		src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections],
		vfs.LibraryMutation{
			ID: "hide-movies", Kind: "hide", TargetAnchor: "builtin:welcome.home.movies",
		},
		vfs.LibraryMutation{
			ID: "explicit-anime", Kind: "insert", Label: "Featured Anime", Category: "category:anime",
			Presentation: "shelf",
			Placement:    vfs.LibraryPlacement{Position: "before", Anchor: pluginui.AnchorWelcomeHomeRecentlyAdded, Priority: 20},
		},
	)
	localSeries := []MediaCard{{ID: "local:s1", Kind: MediaSeries, Title: "Local Series"}}
	f := &fixtureCatalog{
		stubLibrary:      &stubLibrary{cards: localSeries, details: map[string]*MediaDetail{}},
		sources:          []CatalogSource{src},
		requests:         make(chan catalogCall, 32),
		detailsRequested: make(chan catalogDetailCall, 32),
	}
	w := New(WelcomeDeps{Library: f})
	t.Cleanup(w.Close)

	resolved, catalogRows := w.homeSections()
	builtins, extras := w.homeLibraryShelves(resolved, catalogRows, localSeries, nil, localSeries, nil)
	if _, hasMovies := builtins[CategoryMovies]; hasMovies {
		t.Fatalf("hidden builtin:welcome.home.movies should not generate a shelf: %+v", builtins)
	}
	seriesShelf, hasSeries := builtins[CategorySeries]
	if !hasSeries {
		t.Fatalf("expected unified series shelf in builtins: %+v", builtins)
	}
	wantSeriesTitle := i18n.T("welcome.nav.series")
	if seriesShelf.title != wantSeriesTitle || len(seriesShelf.localCards) != 1 || seriesShelf.catalog == nil || seriesShelf.catalog.category != "series" {
		t.Fatalf("seriesShelf = %+v, want exact Library tab title %q with both localCards and catalog binding", seriesShelf, wantSeriesTitle)
	}
	if len(extras) != 1 || extras[0].tabID != "shared:shows" || extras[0].catalog == nil || extras[0].catalog.category != "category:shows" || extras[0].title != "Shows" {
		t.Fatalf("expected only shows in extras (anime deduplicated against welcome.home.sections), got %+v", extras)
	}
}

func TestCatalogHomeUnifiedLibraryShelfMergesAndDeduplicates(t *testing.T) {
	src := CatalogSource{
		ID: "onlinecat", Name: "OnlineCatalog", Provider: "org.example.catalog/catalog",
		Browse: true, Search: true, Revision: 1,
		Schema: vfs.PluginLibrarySchema{
			Catalog: &vfs.CatalogSchema{
				Version:    1,
				Categories: []string{"movies"},
			},
			Layout: &vfs.LibraryLayout{
				Preset: "media",
				Slots:  map[string][]vfs.LibraryMutation{},
			},
		},
	}
	// Played/saved catalog movie in SQLite + a separate local movie.
	savedDup := MediaCard{
		ID:          "media:les-mis",
		CatalogID:   "catalog:onlinecat:douban:6860160",
		SourceID:    "onlinecat",
		Kind:        MediaMovie,
		Title:       "悲惨世界",
		Year:        2012,
		ExternalIDs: map[string]string{"douban": "6860160"},
	}
	localOnly := MediaCard{
		ID:       "local:only",
		SourceID: "local",
		Kind:     MediaMovie,
		Title:    "Local Classic",
		Year:     1999,
	}
	f := &fixtureCatalog{
		stubLibrary:      &stubLibrary{cards: []MediaCard{savedDup, localOnly}, details: map[string]*MediaDetail{}},
		sources:          []CatalogSource{src},
		requests:         make(chan catalogCall, 32),
		detailsRequested: make(chan catalogDetailCall, 32),
	}
	w := New(WelcomeDeps{Library: f})
	w.SelectNav(NavHome)
	tt := ui.NewTester(w.View(), 1240, 1400)
	t.Cleanup(tt.Close)
	t.Cleanup(w.Close)
	tt.Frame()

	// Local movies appear immediately inside the single unified Movies row while catalog loads.
	moviesTitle := i18n.T("welcome.nav.movies")
	if !tt.HasText("悲惨世界") || !tt.HasText("Local Classic") {
		t.Fatalf("expected local movies immediately before catalog responds: %v", tt.Texts())
	}
	if tt.HasText(moviesTitle+" · OnlineCatalog") || tt.HasText("电影精选") {
		t.Fatalf("unexpected split or featured movie heading: %v", tt.Texts())
	}

	req := nextCatalogCall(t, f.requests)
	if req.req.Category != "movies" || req.req.Limit != 12 {
		t.Fatalf("unexpected catalog query: %+v", req.req)
	}
	req.reply <- CatalogPage{Items: []MediaCard{
		{
			ID:          "catalog:onlinecat:douban:6860160",
			CatalogID:   "catalog:onlinecat:douban:6860160",
			SourceID:    "onlinecat",
			Kind:        MediaMovie,
			Title:       "悲惨世界",
			Year:        2012,
			ExternalIDs: map[string]string{"douban": "6860160"},
		},
		{
			ID:        "catalog:onlinecat:douban:9999999",
			CatalogID: "catalog:onlinecat:douban:9999999",
			SourceID:  "onlinecat",
			Kind:      MediaMovie,
			Title:     "Catalog Only Film",
			Year:      2025,
		},
	}}

	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Catalog Only Film") }, "merged catalog movie")

	// Count occurrences of "Section Title Movies" and "悲惨世界" inside the Movies shelf:
	// there must be exactly ONE Movies section header and NO duplicate "悲惨世界" poster in that row.
	texts := tt.Texts()
	headerCount := 0
	for _, txt := range texts {
		if txt == "Section Title "+moviesTitle {
			headerCount++
		}
	}
	if headerCount != 1 {
		t.Fatalf("expected exactly 1 unified %q section header, got %d in %v", moviesTitle, headerCount, texts)
	}
	if tt.HasText(moviesTitle+" · OnlineCatalog") || tt.HasText("电影精选") {
		t.Fatalf("unexpected duplicate split section after merge: %v", texts)
	}

	// Verify merged cards deduplicate "悲惨世界" cleanly.
	merged := mergeHomeShelfCards([]MediaCard{savedDup, localOnly}, []MediaCard{
		{ID: "catalog:onlinecat:douban:6860160", CatalogID: "catalog:onlinecat:douban:6860160", SourceID: "onlinecat", Kind: MediaMovie, Title: "悲惨世界", Year: 2012, ExternalIDs: map[string]string{"douban": "6860160"}},
		{ID: "catalog:onlinecat:douban:9999999", CatalogID: "catalog:onlinecat:douban:9999999", SourceID: "onlinecat", Kind: MediaMovie, Title: "Catalog Only Film", Year: 2025},
	}, 12)
	if len(merged) != 3 {
		t.Fatalf("expected 3 deduplicated movies, got %d: %+v", len(merged), merged)
	}

	// Clicking View All on the unified Movies row navigates to Library with CategoryMovies selected.
	viewAllLabel := i18n.T("welcome.action.viewAll") + " " + moviesTitle
	if err := tt.Click(viewAllLabel); err != nil {
		t.Fatalf("click %q: %v", viewAllLabel, err)
	}
	tt.Frame()
	if w.selectedNav.Get() != NavAllMedia || w.libraryCategory.Get() != CategoryMovies {
		t.Fatalf("after View All: nav=%q cat=%q, want (%q, %q)", w.selectedNav.Get(), w.libraryCategory.Get(), NavAllMedia, CategoryMovies)
	}
	assertReactiveClean(t, tt)
}

func TestCatalogHomeAutoLibraryShelvesTeardownOnSourceRemoval(t *testing.T) {
	src := libraryTabsHomeSource("A")
	src.Schema.Layout.Slots[pluginui.SlotWelcomeHomeSections] = nil
	_, f, tt := homeFixture(t, []CatalogSource{src}, nil)

	// Drain up to 4 initial in-flight requests from the auto-generated library shelves.
	var calls []catalogCall
	for range 4 {
		calls = append(calls, nextCatalogCall(t, f.requests))
	}
	f.sources = nil
	f.notify()
	tt.Frame()

	for _, c := range calls {
		select {
		case <-c.ctx.Done():
		default:
			t.Fatalf("auto library shelf request for %q survived source removal", c.req.Category)
		}
	}
	if tt.HasText("Anime") || tt.HasText("Shows") {
		t.Fatalf("auto library shelves survived source removal: %v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}
