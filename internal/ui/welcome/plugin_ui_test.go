package welcome

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func TestPluginSidebarNavGroupsBadgesAndCustomPages(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	slots := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)
	pool := pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{})
	themes := pluginui.NewThemeManager()

	// 1. Register plugin sidebar group + nav items + built-in augment + hide
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "anime-group",
		PluginID: "io.test.anime",
		SlotID:   pluginui.SlotWelcomeSidebarGroups,
		Kind:     pluginui.MutationInsert,
		Placement: pluginui.Placement{
			Position: "before",
			Anchor:   pluginui.AnchorWelcomeSidebarSources,
		},
		Surface: pluginui.SurfaceSpec{
			Title: "Anime Hub",
			Group: "anime",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation group failed: %v", err)
	}

	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "anime-discover",
		PluginID: "io.test.anime",
		SlotID:   pluginui.SlotWelcomeSidebarNav,
		Kind:     pluginui.MutationInsert,
		Placement: pluginui.Placement{
			Group: "anime",
		},
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "welcome.page:anime/discover",
			Route:     "anime/discover",
			Title:     "Discover Anime",
			Icon:      "sparkles",
			Badge:     "12",
			Group:     "anime",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation discover nav failed: %v", err)
	}

	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "anime-web",
		PluginID: "io.test.anime",
		SlotID:   pluginui.SlotWelcomeSidebarNav,
		Kind:     pluginui.MutationInsert,
		Placement: pluginui.Placement{
			Group: "anime",
		},
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeWebView,
			SurfaceID: "welcome.page:anime/web",
			Route:     "anime/web",
			Title:     "Web Calendar",
			Icon:      "globe",
			Group:     "anime",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation web nav failed: %v", err)
	}

	// Augment built-in Home row with a live count pill
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:           "home-badge",
		PluginID:     "io.test.anime",
		SlotID:       pluginui.SlotWelcomeSidebarNav,
		Kind:         pluginui.MutationAugment,
		TargetAnchor: pluginui.AnchorWelcomeSidebarHome,
		Surface: pluginui.SurfaceSpec{
			Badge: "NEW",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation home augment failed: %v", err)
	}

	// Header trailing action visible on plugin pages
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "hdr-sync",
		PluginID: "io.test.anime",
		SlotID:   pluginui.SlotWelcomeHeaderActions,
		Kind:     pluginui.MutationInsert,
		When:     "nav == 'plugin:anime/discover'",
		Surface: pluginui.SurfaceSpec{
			Title:  "Sync Catalog",
			Icon:   "refresh",
			Action: "syncCatalog",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation header action failed: %v", err)
	}

	// Register SDUI trees for root route and sub-route (enough rows to scroll > 120 DIP)
	discoverChildren := []*pluginui.SDUINode{
		{Type: "heading", Key: "discover-h", Props: map[string]any{"text": "Seasonal Airing", "level": 2}},
		{Type: "button", Key: "open-item-btn", Props: map[string]any{
			"label":   "Open Frieren",
			"variant": "primary",
			"onClick": map[string]any{"action": "openItem", "id": "42"},
		}},
	}
	for i := range 30 {
		discoverChildren = append(discoverChildren, &pluginui.SDUINode{
			Type:  "card",
			Key:   "anime-row-" + string(rune('a'+i%26)),
			Props: map[string]any{"title": "Anime Entry", "padding": 16},
			Children: []*pluginui.SDUINode{
				{Type: "text", Props: map[string]any{"text": "Episode airing weekly"}},
			},
		})
	}
	if err := sdui.Render("io.test.anime", "welcome.page:anime/discover", &pluginui.SDUINode{
		Type:     "column",
		Key:      "discover-root",
		Props:    map[string]any{"gap": 12},
		Children: discoverChildren,
	}); err != nil {
		t.Fatalf("Render discover SDUI failed: %v", err)
	}

	if err := sdui.Render("io.test.anime", "welcome.page:anime/detail/42", &pluginui.SDUINode{
		Type:  "column",
		Key:   "detail-subroute",
		Props: map[string]any{"gap": 10},
		Children: []*pluginui.SDUINode{
			{Type: "heading", Key: "sub-h", Props: map[string]any{"text": "Frieren: Episode Guide", "level": 2}},
			{Type: "text", Key: "sub-desc", Props: map[string]any{"text": "28 Episodes · Madhouse"}},
		},
	}); err != nil {
		t.Fatalf("Render subroute SDUI failed: %v", err)
	}

	webHost := pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID:    "io.test.anime",
		SurfaceID:   "welcome.page:anime/web",
		VisualStyle: pluginui.SurfaceStyleStudio,
	})
	webHost.SetSimpleContent("", `<div id="cal">Calendar</div>`)
	pool.Register(webHost)

	var (
		mu             sync.Mutex
		actions        []pluginui.ActionEvent
		activatedRoute []string
	)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.SetPluginUI(WelcomeDeps{
		PluginSlots:    slots,
		PluginSDUI:     sdui,
		PluginSurfaces: pool,
		PluginThemes:   themes,
		MountPluginWebView: func(pluginID, surfaceID, entry string) *pluginui.WebViewSurfaceHost {
			return webHost
		},
		OnPluginAction: func(ev pluginui.ActionEvent) {
			mu.Lock()
			actions = append(actions, ev)
			mu.Unlock()
		},
		OnPluginRouteActivate: func(route string) {
			mu.Lock()
			activatedRoute = append(activatedRoute, route)
			mu.Unlock()
		},
	})

	tt := ui.NewTester(w.View(), 1080, 760)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Verify group header + plugin nav items + badges + home augment badge
	if _, ok := tt.Find("Sidebar Group Anime Hub"); !ok {
		t.Fatal("expected Sidebar Group Anime Hub")
	}
	if _, ok := tt.Find("Discover Anime"); !ok {
		t.Fatal("expected Discover Anime sidebar nav item")
	}
	if _, ok := tt.Find("Sidebar Badge plugin:anime/discover"); !ok {
		t.Fatal("expected badge pill on Discover Anime nav item")
	}
	if _, ok := tt.Find("Sidebar Badge home home-badge"); !ok {
		t.Fatal("expected augment badge pill on built-in Home nav item")
	}

	// Verify Anime Hub sits before Sources in sidebar
	animeGrpRect, _ := tt.Find("Sidebar Group Anime Hub")
	srcGrpRect, _ := tt.Find("Sidebar Group Sources")
	if animeGrpRect.Y >= srcGrpRect.Y {
		t.Errorf("expected Anime Hub (Y=%.1f) before Sources (Y=%.1f)", animeGrpRect.Y, srcGrpRect.Y)
	}

	// Click Discover Anime nav item -> activates route + renders SDUI page + header action
	if err := tt.Click("Discover Anime"); err != nil {
		t.Fatalf("Click Discover Anime failed: %v", err)
	}
	tt.Frame()

	var gotHeaderTitle string
	for _, info := range tt.AccessAll() {
		if info.Name == "Welcome Page Title" {
			gotHeaderTitle = info.Value
			break
		}
	}
	if gotHeaderTitle != "Discover Anime" && w.resolvePluginRouteTitle("anime/discover") != "Discover Anime" {
		t.Fatalf("expected HeaderBar title 'Discover Anime', got %q", gotHeaderTitle)
	}
	if _, ok := tt.Find("Open Frieren"); !ok {
		t.Fatal("expected SDUI button Open Frieren on custom plugin page")
	}
	if _, ok := tt.Find("Sync Catalog"); !ok {
		t.Fatal("expected welcome.header.actions button Sync Catalog")
	}
	// Back button should NOT be visible on single-entry route stack
	if _, ok := tt.Find("Back"); ok {
		t.Fatal("did not expect Back button when pluginRouteStack len == 1")
	}

	// Click SDUI button and header action button -> check OnPluginAction
	if err := tt.Click("Open Frieren"); err != nil {
		t.Fatalf("Click Open Frieren failed: %v", err)
	}
	if err := tt.Click("Sync Catalog"); err != nil {
		t.Fatalf("Click Sync Catalog failed: %v", err)
	}
	tt.Frame()

	mu.Lock()
	if len(actions) != 2 || actions[0].Action != "openItem" || actions[0].Payload["route"] != "anime/discover" || actions[1].Action != "syncCatalog" {
		t.Fatalf("unexpected plugin actions: %+v", actions)
	}
	mu.Unlock()

	// Test scroll state preservation + sub-route push + Esc back
	rootScroll := w.scrollFor("plugin-route:anime/discover")
	if rootScroll.MaxY() < 120 {
		t.Fatalf("expected rootScroll MaxY >= 120, got %.1f", rootScroll.MaxY())
	}
	rootScroll.ScrollTo(0, 120, ui.Animation{Duration: 100 * time.Millisecond})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	scrolledY := rootScroll.Y()
	if scrolledY < 100 {
		t.Fatalf("expected rootScroll scrolled near 120 before push, got %.1f", scrolledY)
	}

	w.PushPluginRoute("anime/detail/42")
	tt.Frame()

	if stack := w.PluginRouteStack(); len(stack) != 2 || stack[0] != "anime/discover" || stack[1] != "anime/detail/42" {
		t.Fatalf("unexpected PluginRouteStack: %v", stack)
	}
	if _, ok := tt.Find("Back"); !ok {
		t.Fatal("expected HeaderBar Back button when pluginRouteStack len > 1")
	}
	if _, ok := tt.Find("sub-desc"); !ok {
		t.Fatal("expected sub-route SDUI content sub-desc")
	}

	// Press Esc -> pops back to anime/discover and restores ScrollState
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if stack := w.PluginRouteStack(); len(stack) != 1 || stack[0] != "anime/discover" {
		t.Fatalf("expected PluginRouteStack popped to [anime/discover], got %v", stack)
	}
	if _, ok := tt.Find("Back"); ok {
		t.Fatal("expected Back button hidden after popping sub-route")
	}
	if gotY := w.scrollFor("plugin-route:anime/discover").Y(); gotY != scrolledY {
		t.Errorf("expected preserved root scroll Y=%.1f, got %.1f", scrolledY, gotY)
	}

	// Switch to Mode B WebView custom page -> verifies headless representation & CSS tokens
	if err := tt.Click("Web Calendar"); err != nil {
		t.Fatalf("Click Web Calendar failed: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("Plugin WebView Page anime/web"); !ok {
		t.Fatal("expected headless Plugin WebView Page anime/web")
	}
	st := webHost.State()
	if !st.Visible || st.Route != "anime/web" {
		t.Fatalf("expected WebViewSurfaceHost visible with route anime/web, got %+v", st)
	}
	if htmlDoc := webHost.RenderedHTML(); !strings.Contains(htmlDoc, "--bp-canvas:") {
		t.Fatalf("expected CSS design tokens in RenderedHTML, got %s", htmlDoc)
	}

	// Test hide on built-in sidebar item (e.g. hide Recents)
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:           "hide-recents",
		PluginID:     "io.test.anime",
		SlotID:       pluginui.SlotWelcomeSidebarNav,
		Kind:         pluginui.MutationHide,
		TargetAnchor: "builtin:welcome.sidebar.recents",
	}); err != nil {
		t.Fatalf("RegisterMutation hide recents failed: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Recents"); ok {
		t.Fatal("expected Recents nav item hidden by SlotWelcomeSidebarNav hide mutation")
	}

	mu.Lock()
	if len(activatedRoute) < 3 {
		t.Fatalf("expected OnPluginRouteActivate calls, got %v", activatedRoute)
	}
	mu.Unlock()

	assertReactiveClean(t, tt)
}

func TestPluginHomeSectionsInsertHideReorderReplaceAndErrorBoundary(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	slots := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	// 1. Insert SDUI section before Recently Added, hide Movies, reorder Series before Continue Watching
	if err := sdui.Render("io.test.feed", "home-picks", &pluginui.SDUINode{
		Type:  "card",
		Key:   "picks-card",
		Props: map[string]any{"title": "Curated Picks"},
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "picks-body", Props: map[string]any{"text": "Top picks this week"}},
		},
	}); err != nil {
		t.Fatalf("Render home-picks failed: %v", err)
	}

	for _, mut := range []pluginui.SlotMutation{
		{
			ID:       "insert-picks",
			PluginID: "io.test.feed",
			SlotID:   pluginui.SlotWelcomeHomeSections,
			Kind:     pluginui.MutationInsert,
			Placement: pluginui.Placement{
				Position: "before",
				Anchor:   pluginui.AnchorWelcomeHomeRecentlyAdded,
			},
			Surface: pluginui.SurfaceSpec{
				Mode:      pluginui.SurfaceModeSDUI,
				SurfaceID: "home-picks",
				Title:     "Weekly Picks",
			},
		},
		{
			ID:           "hide-movies",
			PluginID:     "io.test.feed",
			SlotID:       pluginui.SlotWelcomeHomeSections,
			Kind:         pluginui.MutationHide,
			TargetAnchor: "builtin:welcome.home.movies",
		},
		{
			ID:           "reorder-series-first",
			PluginID:     "io.test.feed",
			SlotID:       pluginui.SlotWelcomeHomeSections,
			Kind:         pluginui.MutationReorder,
			TargetAnchor: "builtin:welcome.home.series",
			Placement: pluginui.Placement{
				Position: "before",
				Anchor:   pluginui.AnchorWelcomeHomeContinueWatching,
			},
		},
	} {
		if err := slots.RegisterMutation(mut); err != nil {
			t.Fatalf("RegisterMutation %s failed: %v", mut.ID, err)
		}
	}

	w := New(WelcomeDeps{
		Config:      cfg,
		History:     hist,
		Library:     lib,
		Sources:     srcs,
		Downloads:   dls,
		PluginSlots: slots,
		PluginSDUI:  sdui,
	})

	tt := ui.NewTester(w.View(), 1080, 1400)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Hidden Movies section must not render
	if _, ok := tt.Find("Section Title Movies"); ok {
		t.Fatal("expected Movies section to be hidden")
	}

	// Verify order: TV Shows (reordered) < Continue Watching < Weekly Picks (inserted) < Recently Added
	seriesR := findUnclipped(t, tt, "Section Title TV Shows")
	contR := findUnclipped(t, tt, "Section Title Continue Watching")
	picksR := findUnclipped(t, tt, "Section Title Weekly Picks")
	recentR := findUnclipped(t, tt, "Section Title Recently Added")

	if !(seriesR.Y < contR.Y && contR.Y < picksR.Y && picksR.Y < recentR.Y) {
		t.Errorf("unexpected Home section order: series=%.1f continue=%.1f picks=%.1f recent=%.1f",
			seriesR.Y, contR.Y, picksR.Y, recentR.Y)
	}

	// 2. Exclusive replace with valid SDUI tree
	if err := sdui.Render("io.test.home", "custom-home", &pluginui.SDUINode{
		Type:  "column",
		Key:   "custom-home-root",
		Props: map[string]any{"gap": 12},
		Children: []*pluginui.SDUINode{
			{Type: "heading", Key: "custom-home-title", Props: map[string]any{"text": "Custom Plugin Home", "level": 1}},
		},
	}); err != nil {
		t.Fatalf("Render custom-home failed: %v", err)
	}
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "replace-home",
		PluginID: "io.test.home",
		SlotID:   pluginui.SlotWelcomeHomeSections,
		Kind:     pluginui.MutationReplace,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "custom-home",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation replace-home failed: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("custom-home-title"); !ok {
		t.Fatal("expected custom-home-title when exclusive replace is active")
	}
	if _, ok := tt.Find("Section Title Continue Watching"); ok {
		t.Fatal("expected built-in home feed replaced by exclusive replace")
	}

	// 3. Error Boundary fallback when replacing SDUI tree panics
	if err := sdui.Render("io.test.home", "custom-home", &pluginui.SDUINode{
		Type: "column",
		Key:  "broken-home",
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "boom", Props: map[string]any{"text": "boom", "__panic": "home replace boom"}},
		},
	}); err != nil {
		t.Fatalf("Render broken-home failed: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("Section Title Continue Watching"); !ok {
		t.Fatal("expected Error Boundary fallback to built-in home feed on SDUI panic")
	}
	if snap, ok := sdui.SurfaceSnapshot("io.test.home", "custom-home"); !ok || snap.LastError == "" {
		t.Fatalf("expected LastError recorded on panicking SDUI surface, got %+v ok=%v", snap, ok)
	}

	// 4. Error Boundary fallback when replace targets missing/nil SDUI tree
	slots.UnregisterPlugin("io.test.home")
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "replace-home-nil",
		PluginID: "io.test.missing",
		SlotID:   pluginui.SlotWelcomeHomeSections,
		Kind:     pluginui.MutationReplace,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "does-not-exist",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation replace-home-nil failed: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("Section Title Continue Watching"); !ok {
		t.Fatal("expected Error Boundary fallback to built-in home feed when SDUI tree is nil")
	}

	assertReactiveClean(t, tt)
}

func TestPluginPosterCardBadgesAndContextMenu(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	slots := pluginui.NewSlotRegistry()

	// Badge shown only on movies via `When`
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "tmdb-badge",
		PluginID: "io.test.tmdb",
		SlotID:   pluginui.SlotWelcomeCardBadges,
		Kind:     pluginui.MutationInsert,
		When:     "mediaKind == 'movie'",
		Surface: pluginui.SurfaceSpec{
			Badge: "TMDB",
			Meta:  map[string]any{"tone": "brand"},
		},
	}); err != nil {
		t.Fatalf("RegisterMutation card badge failed: %v", err)
	}

	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "card-refresh-meta",
		PluginID: "io.test.tmdb",
		SlotID:   pluginui.SlotWelcomeCardContextMenu,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:  "Refresh TMDB Metadata",
			Action: "refreshMetadata",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation card contextMenu failed: %v", err)
	}

	var gotActions []pluginui.ActionEvent
	w := New(WelcomeDeps{
		Config:      cfg,
		History:     hist,
		Library:     lib,
		Sources:     srcs,
		Downloads:   dls,
		PluginSlots: slots,
		OnPluginAction: func(ev pluginui.ActionEvent) {
			gotActions = append(gotActions, ev)
		},
	})

	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Movie card m-dune (Dune: Part Two) has TMDB badge; series card s-severance (Severance) does not.
	if _, ok := tt.Find("Card Plugin Badge m-dune TMDB"); !ok {
		t.Fatal("expected TMDB plugin badge on movie poster card m-dune")
	}
	if _, ok := tt.Find("Card Plugin Badge s-severance TMDB"); ok {
		t.Fatal("did not expect TMDB plugin badge on series card s-severance due to When condition")
	}

	// Right-click Dune: Part Two -> choose plugin context menu item -> fires OnPluginAction with mediaId
	if err := tt.RightClick("Dune: Part Two"); err != nil {
		t.Fatalf("RightClick Dune: Part Two failed: %v", err)
	}
	tt.Frame()

	menuItems := tt.Menu()
	if len(menuItems) == 0 || menuItems[0] != "Refresh TMDB Metadata" {
		t.Fatalf("expected context menu item 'Refresh TMDB Metadata', got %v", menuItems)
	}
	if err := tt.ChooseMenuItem("Refresh TMDB Metadata"); err != nil {
		t.Fatalf("ChooseMenuItem failed: %v", err)
	}
	tt.Frame()

	if len(gotActions) != 1 || gotActions[0].Action != "refreshMetadata" || gotActions[0].Payload["mediaId"] != "m-dune" {
		t.Fatalf("expected OnPluginAction with mediaId=m-dune, got %+v", gotActions)
	}

	assertReactiveClean(t, tt)
}

func TestPluginGlobalSearchProviders(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	var gotActions []pluginui.ActionEvent
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		PluginSearchProviders: func(query string) []PluginSearchGroup {
			if !strings.Contains(strings.ToLower(query), "dune") {
				return nil
			}
			return []PluginSearchGroup{
				{
					PluginID: "io.test.bangumi",
					Title:    "Bangumi Catalog",
					Items: []PluginSearchItem{
						{
							ID:       "bgm-1",
							Title:    "Dune Encyclopedia",
							Subtitle: "Plugin Entry · 2024",
							Badge:    "Wiki",
							Action:   "openEntry",
							Payload:  map[string]any{"entryId": "bgm-1"},
						},
					},
				},
			}
		},
		OnPluginAction: func(ev pluginui.ActionEvent) {
			gotActions = append(gotActions, ev)
		},
	})

	res := w.Search("dune")
	if len(res.PluginGroups) != 1 || res.PluginGroups[0].Items[0].Title != "Dune Encyclopedia" {
		t.Fatalf("unexpected Search PluginGroups: %+v", res.PluginGroups)
	}
	if res.Total() != len(res.Media)+len(res.Recents)+len(res.Files)+1 {
		t.Fatalf("expected SearchResults.Total() to include plugin item count, got %d", res.Total())
	}

	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)
	w.searchQuery.Set("dune")
	tt.Frame()

	if _, ok := tt.Find("Section Title Bangumi Catalog"); !ok {
		t.Fatal("expected Bangumi Catalog search group header")
	}
	if _, ok := tt.Find("Dune Encyclopedia"); !ok {
		t.Fatal("expected Dune Encyclopedia search result item")
	}

	if err := tt.Click("Dune Encyclopedia"); err != nil {
		t.Fatalf("Click Dune Encyclopedia failed: %v", err)
	}
	tt.Frame()

	if len(gotActions) != 1 || gotActions[0].Action != "openEntry" || gotActions[0].Payload["entryId"] != "bgm-1" {
		t.Fatalf("expected openEntry action, got %+v", gotActions)
	}

	assertReactiveClean(t, tt)
}

func TestPluginDetailUpgradesSDUIWebViewAutoHeightLoadHTMLAndHero(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	slots := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)
	pool := pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{})
	themes := pluginui.NewThemeManager()

	// 1. welcome.detail.actions + welcome.detail.meta + welcome.detail.sections (SDUI)
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "detail-sub-btn",
		PluginID: "io.test.sub",
		SlotID:   pluginui.SlotWelcomeDetailActions,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Title:  "Fetch Subtitles",
			Icon:   "subtitles",
			Action: "fetchSubtitles",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation detail action failed: %v", err)
	}
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "detail-douban-meta",
		PluginID: "io.test.douban",
		SlotID:   pluginui.SlotWelcomeDetailMeta,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Badge: "Douban 8.3",
			Meta:  map[string]any{"tone": "positive"},
		},
	}); err != nil {
		t.Fatalf("RegisterMutation detail meta failed: %v", err)
	}

	if err := sdui.Render("io.test.sub", "sub-status-card", &pluginui.SDUINode{
		Type:  "card",
		Key:   "sub-card",
		Props: map[string]any{"title": "Subtitle Tracks"},
		Children: []*pluginui.SDUINode{
			{Type: "kv", Key: "sub-kv", Props: map[string]any{"label": "Assumed Match", "value": "Chinese + English"}},
		},
	}); err != nil {
		t.Fatalf("Render sub-status-card failed: %v", err)
	}

	var gotActions []pluginui.ActionEvent
	w := New(WelcomeDeps{
		Config:         cfg,
		History:        hist,
		Library:        lib,
		Sources:        srcs,
		Downloads:      dls,
		PluginSlots:    slots,
		PluginSDUI:     sdui,
		PluginSurfaces: pool,
		PluginThemes:   themes,
		DetailSections: func(det *MediaDetail) []DetailSection {
			return []DetailSection{
				{
					ID:        "sub-status-card",
					Title:     "Subtitle Assistant",
					PluginID:  "io.test.sub",
					SurfaceID: "sub-status-card",
					Mode:      "sdui",
				},
				{
					ID:        "wv-cast-card",
					Title:     "Trivia WebView",
					PluginID:  "io.test.trivia",
					SurfaceID: "wv-cast-card",
					Mode:      "webview",
				},
				{
					ID:    "legacy-html-card",
					Title: "Legacy HTML Card",
					LoadHTML: func(context.Context) ([]byte, error) {
						return []byte(`<p>Legacy HTML Content</p>`), nil
					},
				},
			}
		},
		OnPluginAction: func(ev pluginui.ActionEvent) {
			gotActions = append(gotActions, ev)
		},
	})

	tt := ui.NewTester(w.View(), 1080, 1200)
	t.Cleanup(tt.Close)
	w.OpenDetail("m-dune")
	tt.Frame()

	// Wait briefly for LoadHTML goroutine to complete and render
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt.Frame()
		if _, ok := tt.Find("Plugin Detail WebView Legacy HTML Card"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Verify detail action button & meta pill
	if _, ok := tt.Find("Fetch Subtitles"); !ok {
		t.Fatal("expected welcome.detail.actions button Fetch Subtitles")
	}
	if err := tt.Click("Fetch Subtitles"); err != nil {
		t.Fatalf("Click Fetch Subtitles failed: %v", err)
	}
	if len(gotActions) != 1 || gotActions[0].Action != "fetchSubtitles" || gotActions[0].Payload["mediaId"] != "m-dune" {
		t.Fatalf("expected fetchSubtitles action with mediaId=m-dune, got %+v", gotActions)
	}

	if _, ok := tt.Find("Detail Plugin Meta Douban 8.3"); !ok {
		t.Fatal("expected welcome.detail.meta badge Douban 8.3")
	}

	// Verify SDUI section rendered
	if _, ok := tt.Find("Chinese + English"); !ok {
		t.Fatal("expected Mode A SDUI detail section value 'Chinese + English'")
	}

	// Verify legacy LoadHTML section rendered cleanly in headless mode
	if _, ok := tt.Find("Plugin Detail WebView Legacy HTML Card"); !ok {
		t.Fatal("expected backward-compatible LoadHTML WebView card to render")
	}

	// Verify Mode B WebView AutoHeight reactive clamping [48, 2400]
	wvHost, ok := pool.Get("io.test.trivia", "wv-cast-card")
	if !ok || wvHost == nil {
		t.Fatal("expected Trivia WebView surface registered in SurfacePool")
	}
	if !strings.Contains(wvHost.PreloadScript(), "window.beeplayer") {
		t.Fatal("expected window.beeplayer preload in WebViewSurfaceHost")
	}

	sendAutoHeight := func(px float32) {
		body, _ := json.Marshal(map[string]any{
			"action":  "setAutoHeight",
			"payload": map[string]any{"height": px},
		})
		req := httptest.NewRequest(http.MethodPost, "/.beeplayer-surface", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		wvHost.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("setAutoHeight(%v) status = %d", px, rec.Code)
		}
	}

	sendAutoHeight(680)
	tt.Frame()
	r := findUnclipped(t, tt, "Plugin Detail WebView Trivia WebView")
	if r.H != 680 {
		t.Errorf("expected Trivia WebView height=680, got %.1f", r.H)
	}

	sendAutoHeight(10) // clamps to 48
	tt.Frame()
	r = findUnclipped(t, tt, "Plugin Detail WebView Trivia WebView")
	if r.H != 48 {
		t.Errorf("expected Trivia WebView min-clamped height=48, got %.1f", r.H)
	}

	sendAutoHeight(5000) // clamps to 2400
	tt.Frame()
	r = findUnclipped(t, tt, "Plugin Detail WebView Trivia WebView")
	if r.H != 2400 {
		t.Errorf("expected Trivia WebView max-clamped height=2400, got %.1f", r.H)
	}

	// Verify welcome.detail.hero exclusive replace + Error Boundary fallback
	if err := sdui.Render("io.test.hero", "custom-hero", &pluginui.SDUINode{
		Type:  "card",
		Key:   "hero-card",
		Props: map[string]any{"title": "Custom Hero Banner"},
		Children: []*pluginui.SDUINode{
			{Type: "heading", Key: "custom-hero-h", Props: map[string]any{"text": "IMAX Enhanced Hero", "level": 1}},
		},
	}); err != nil {
		t.Fatalf("Render custom-hero failed: %v", err)
	}
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "replace-hero",
		PluginID: "io.test.hero",
		SlotID:   pluginui.SlotWelcomeDetailHero,
		Kind:     pluginui.MutationReplace,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "custom-hero",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation replace-hero failed: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("custom-hero-h"); !ok {
		t.Fatal("expected custom-hero-h when welcome.detail.hero replace is active")
	}
	if _, ok := tt.Find("Detail Hero Stage"); ok {
		t.Fatal("expected built-in Detail Hero Stage replaced")
	}

	// Inject panic -> Error Boundary falls back to built-in Detail Hero Stage
	if err := sdui.Render("io.test.hero", "custom-hero", &pluginui.SDUINode{
		Type: "column",
		Key:  "broken-hero",
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "panic-hero", Props: map[string]any{"text": "x", "__panic": "hero panic"}},
		},
	}); err != nil {
		t.Fatalf("Render broken-hero failed: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("Detail Hero Stage"); !ok {
		t.Fatal("expected Error Boundary fallback to built-in Detail Hero Stage")
	}

	assertReactiveClean(t, tt)
}

func TestPluginSourceModalSchemaSubmissionAndThemeOverride(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	themes := pluginui.NewThemeManager()
	pool := pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{})

	wvHost := pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID:    "io.test.theme",
		SurfaceID:   "theme-watch",
		VisualStyle: pluginui.SurfaceStyleStudio,
	})
	pool.Register(wvHost)

	if _, err := themes.RegisterTheme(pluginui.ThemePreset{
		ID:       "cyber-noir",
		PluginID: "io.test.theme",
		Label:    "Cyber Noir",
		Base:     "dark",
		Tokens: map[string]string{
			"canvas": "#101420",
			"brand":  "#ff4d8d",
		},
	}); err != nil {
		t.Fatalf("RegisterTheme failed: %v", err)
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	// Test SetPluginUI post-New wiring
	w.SetPluginUI(WelcomeDeps{
		PluginThemes:   themes,
		PluginSurfaces: pool,
		PluginSourceSchemas: func() []PluginSourceSchema {
			return []PluginSourceSchema{
				{
					PluginID: "io.test.alist",
					Label:    "Alist",
					Fields: []PluginSourceField{
						{Key: "endpoint", Label: "Alist URL", Type: "text", Placeholder: "https://alist.example.com", Required: true},
						{Key: "token", Label: "API Token", Type: "secret", Placeholder: "secret-token", Required: true},
						{Key: "driver", Label: "Driver", Type: "select", Options: []string{"115", "quark"}, Default: "115"},
						{Key: "proxy", Label: "Use Proxy", Type: "toggle", Default: "false"},
						{Key: "concurrency", Label: "Max Threads", Type: "number", Default: "4"},
						{Key: "cacheDir", Label: "Cache Folder", Type: "path", Default: "/tmp/alist"},
					},
				},
			}
		},
	})

	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Select plugin theme preset -> verify ThemeManager override applies & syncs to WebView pool
	if err := themes.SelectTheme("cyber-noir"); err != nil {
		t.Fatalf("SelectTheme failed: %v", err)
	}
	tt.Frame()

	snap := wvHost.RenderedHTML()
	if !strings.Contains(snap, "--bp-canvas:#101420") || !strings.Contains(snap, "--bp-brand:#ff4d8d") {
		t.Fatalf("expected overridden CSS tokens in WebView RenderedHTML, got %s", snap)
	}
	sc := themes.ResolveStudioColors(config.ThemeDark, true)
	if sc.Canvas.R != 0x10 || sc.Canvas.G != 0x14 || sc.Canvas.B != 0x20 {
		t.Fatalf("expected Cyber Noir canvas color #101420, got %+v", sc.Canvas)
	}
	uiTh := studioColorsToUITheme(sc)
	if uiTh.Accent != sc.Brand || uiTh.Background != sc.Canvas {
		t.Fatalf("expected studioColorsToUITheme to adapt ui.Theme from PluginThemes, got %+v", uiTh)
	}

	// Open Add Source Modal -> select plugin source "Alist" -> fill fields -> submit
	w.openAddSourceModal()
	tt.Frame()

	if err := tt.Click("Source Type Alist"); err != nil {
		t.Fatalf("Click Source Type Alist failed: %v", err)
	}
	tt.Frame()

	// Validate required field check before filling
	w.sourceForm.name.Set("My Alist")
	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("Click Save Source failed: %v", err)
	}
	tt.Frame()
	if w.sourceForm.errMsg.Peek() == "" {
		t.Fatal("expected required field error when Alist URL is empty")
	}

	// Fill all plugin fields via UI / form signals
	if err := tt.Click("Alist URL"); err != nil {
		t.Fatalf("Click Alist URL failed: %v", err)
	}
	tt.Type("https://alist.myhost.dev")
	if err := tt.Click("API Token"); err != nil {
		t.Fatalf("Click API Token failed: %v", err)
	}
	tt.Type("tok_987654")
	if err := tt.Click("Use Proxy"); err != nil {
		t.Fatalf("Click Use Proxy toggle failed: %v", err)
	}
	tt.Frame()

	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("Click Save Source failed: %v", err)
	}
	tt.Frame()

	srcs.mu.Lock()
	added := append([]SourceConfig(nil), srcs.added...)
	srcs.mu.Unlock()
	if len(added) == 0 {
		t.Fatal("expected SourceConfig submitted to Sources.AddSource")
	}
	got := added[len(added)-1]
	if got.Kind != SourcePlugin || got.PluginID != "io.test.alist" || got.Name != "My Alist" {
		t.Fatalf("unexpected submitted SourceConfig: %+v", got)
	}
	if got.PluginFields["endpoint"] != "https://alist.myhost.dev" ||
		got.PluginFields["token"] != "tok_987654" ||
		got.PluginFields["driver"] != "115" ||
		got.PluginFields["proxy"] != "true" ||
		got.PluginFields["concurrency"] != "4" ||
		got.PluginFields["cacheDir"] != "/tmp/alist" {
		t.Fatalf("unexpected submitted PluginFields: %+v", got.PluginFields)
	}

	assertReactiveClean(t, tt)
}
