package welcome

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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
	tt.Resize(1240, 900)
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
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Six") && tt.HasText("Load more Trending") }, "chart dialog")
	click("Load more Trending")
	third := nextCatalogCall(t, f.requests)
	if third.req.Cursor != "p3" {
		t.Fatal("wrong next page")
	}
	third.reply <- CatalogPage{Items: []MediaCard{{ID: "catalog:seven", Title: "Seven", SourceID: "A"}}}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Seven") }, "append chart entries")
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
	click("View All Trending")
	waitUntilWelcome(t, tt, func() bool { return tt.HasText("Six") }, "reopen without reloading pages")
	click("Six")
	if d := nextCatalogCall(t, f.detailsRequested); d.id != sixth.ID || f.restored.ID != sixth.ID {
		t.Fatal("chart item did not restore its own detail")
	}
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
