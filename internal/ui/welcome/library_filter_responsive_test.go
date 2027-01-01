package welcome

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestPluginYearFacetSortedMostRecentFirst(t *testing.T) {
	cards := []MediaCard{
		{
			ID:    "c1",
			Kind:  MediaMovie,
			Title: "Film A",
			PluginLibrary: &vfs.PluginClassification{
				Provider: "vod",
				Name:     "VOD",
				Filters: []vfs.PluginLibraryFilter{
					{
						PluginLibraryField: vfs.PluginLibraryField{ID: "release_year", Label: "发行年份", Order: 1},
						Values:             []string{"1984", "2001", "2026", "1997", "2024", "2012", "2025"},
					},
					{
						PluginLibraryField: vfs.PluginLibraryField{ID: "year", Label: "年代", Order: 2},
						Values:             []string{"更早", "2020s", "2020", "2025", "2026", "其他"},
					},
					{
						PluginLibraryField: vfs.PluginLibraryField{ID: "custom_era", Label: "期数", Order: 3},
						Values:             []string{"1999", "2023", "2010", "2026"},
					},
					{
						PluginLibraryField: vfs.PluginLibraryField{ID: "line", Label: "播放线路", Order: 4},
						Values:             []string{"wjm3u8", "ffm3u8", "hnm3u8"},
					},
				},
			},
		},
	}

	facets := libraryFacets(cards)
	if len(facets) != 4 {
		t.Fatalf("len(facets) = %d, want 4", len(facets))
	}

	wantReleaseYears := []string{"2026", "2025", "2024", "2012", "2001", "1997", "1984"}
	if !slices.Equal(facets[0].options, wantReleaseYears) {
		t.Errorf("release_year options = %v, want %v", facets[0].options, wantReleaseYears)
	}

	wantEra := []string{"2026", "2025", "2020", "2020s", "其他", "更早"}
	if !slices.Equal(facets[1].options, wantEra) {
		t.Errorf("era options = %v, want %v", facets[1].options, wantEra)
	}

	wantCustomYears := []string{"2026", "2023", "2010", "1999"}
	if !slices.Equal(facets[2].options, wantCustomYears) {
		t.Errorf("custom all-year facet options = %v, want %v", facets[2].options, wantCustomYears)
	}

	wantLines := []string{"ffm3u8", "hnm3u8", "wjm3u8"}
	if !slices.Equal(facets[3].options, wantLines) {
		t.Errorf("non-year facet options = %v, want %v", facets[3].options, wantLines)
	}
}

func TestLibraryFilterResponsiveSingleRowAndYearOrder(t *testing.T) {
	cfg, hist, _, srcs, dls := makeFullFixture(t)
	now := time.Now()

	years := []string{
		"1984", "1997", "2001", "2006", "2007", "2008", "2009", "2010", "2011", "2012",
		"2014", "2016", "2018", "2020", "2021", "2022", "2023", "2024", "2025", "2026",
	}
	genres := []string{
		"儿童儿歌", "剧情", "综合", "喜剧", "其他", "真人秀", "新闻", "犯罪", "动作", "大陆综艺",
		"悬疑", "科幻", "恐怖", "纪录片", "战争", "爱情", "刑侦破案", "历史传奇",
	}
	regions := []string{
		"中国大陆", "中国台湾", "中国香港", "中国澳门", "美国", "英国", "韩国", "日本", "加拿大", "印度", "南非", "法国",
	}
	lines := []string{"ffm3u8", "gsm3u8", "hnm3u8", "ukm3u8"}

	cards := make([]MediaCard, 0, len(years))
	for i, y := range years {
		cards = append(cards, MediaCard{
			ID:      "vod-" + y,
			Kind:    MediaMovie,
			Title:   "影片 " + y,
			AddedAt: now.Add(-time.Duration(i) * time.Minute),
			PluginLibrary: &vfs.PluginClassification{
				Provider: "vod",
				Name:     "在线点播",
				Filters: []vfs.PluginLibraryFilter{
					{PluginLibraryField: vfs.PluginLibraryField{ID: "content_type", Label: "内容类型", Order: 1}, Values: []string{genres[i%len(genres)]}},
					{PluginLibraryField: vfs.PluginLibraryField{ID: "country", Label: "国家和地区", Order: 2}, Values: []string{regions[i%len(regions)]}},
					{PluginLibraryField: vfs.PluginLibraryField{ID: "release_year", Label: "发行年份", Order: 3}, Values: []string{y}},
					{PluginLibraryField: vfs.PluginLibraryField{ID: "line", Label: "播放线路", Order: 4}, Values: []string{lines[i%len(lines)]}},
				},
			},
		})
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   &stubLibrary{cards: cards},
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1280, 860)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()

	rowIDs := []string{
		"Library Filter Row plugin:vod/content_type",
		"Library Filter Row plugin:vod/country",
		"Library Filter Row plugin:vod/release_year",
		"Library Filter Row plugin:vod/line",
	}

	// Verify year order: most recent year (2026) appears first to the left of 2025 and 2024.
	y2026 := findButtonUnclipped(t, tt, "2026")
	y2025 := findButtonUnclipped(t, tt, "2025")
	y2024 := findButtonUnclipped(t, tt, "2024")
	if !(y2026.X < y2025.X && y2025.X < y2024.X) {
		t.Fatalf("expected descending year order left-to-right (2026 < 2025 < 2024), got X=(%.1f, %.1f, %.1f)",
			y2026.X, y2025.X, y2024.X)
	}
	if _, ok := tt.Find("1984"); ok {
		t.Fatal("expected oldest year 1984 to be collapsed behind 展开 at 1280px")
	}

	countVisibleYears := func() int {
		n := 0
		for _, y := range years {
			if _, ok := tt.Find(y); ok {
				n++
			}
		}
		return n
	}

	// Dense sweep of window widths from phone (360px) to ultrawide (1920px):
	// every collapsed filter row must stay strictly 1 line high (H <= 38.5) and within viewport bounds.
	widths := []float32{360, 390, 480, 600, 680, 780, 960, 1080, 1280, 1440, 1680, 1920}
	for vw := float32(377); vw < 1600; vw += 29 {
		widths = append(widths, vw)
	}
	visibleByWidth := make(map[float32]int, len(widths))
	for _, vw := range widths {
		tt.Resize(vw, 860)
		tt.Frame()
		tt.Frame()

		panel := findUnclipped(t, tt, "Library Filter Panel")
		assertWithinViewportX(t, "Library Filter Panel", panel, vw)

		for _, rowLabel := range rowIDs {
			r := findUnclipped(t, tt, rowLabel)
			assertWithinViewportX(t, rowLabel, r, vw)
			if r.H > 38.5 {
				t.Errorf("width=%.0f: collapsed %s wrapped onto multiple rows (H=%.1f, want <= 38.5)", vw, rowLabel, r.H)
			}
		}
		visibleByWidth[vw] = countVisibleYears()
	}

	// Verify right-edge utilization at 1440px: 发行年份 should show more than the old hardcoded 10 items.
	if visibleByWidth[1440] <= 12 {
		t.Fatalf("expected 1440px window to fill row with >12 year chips before 展开, got %d", visibleByWidth[1440])
	}

	// Wider windows must adaptively show more chips before collapsing.
	if !(visibleByWidth[390] < visibleByWidth[780] && visibleByWidth[780] < visibleByWidth[1280] && visibleByWidth[1280] < visibleByWidth[1680]) {
		t.Fatalf("expected visible year chip count to grow with window width, got 390:%d 780:%d 1280:%d 1680:%d",
			visibleByWidth[390], visibleByWidth[780], visibleByWidth[1280], visibleByWidth[1680])
	}

	// At 1280px, short 4-item row ("播放线路") fits fully on one row with no "展开" toggle.
	tt.Resize(1280, 860)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("播放线路 展开"); ok {
		t.Fatal("did not expect 展开 button on short 播放线路 row at 1280px")
	}

	// Expanding "发行年份" reveals oldest year 1984 across wrapped rows.
	if err := tt.Click("发行年份 展开"); err != nil {
		t.Fatalf("click 发行年份 展开: %v", err)
	}
	tt.Frame()
	expandedYearRow := findUnclipped(t, tt, "Library Filter Row plugin:vod/release_year")
	if expandedYearRow.H <= 60 {
		t.Fatalf("expected expanded 发行年份 row to wrap onto multiple lines (H > 60), got %.1f", expandedYearRow.H)
	}
	if _, ok := tt.Find("1984"); !ok {
		t.Fatal("expected 1984 visible after expanding 发行年份")
	}

	// Select 1984 and collapse: 1984 stays visible AND row stays strictly 1 single line even when narrowed.
	if err := tt.Click("1984"); err != nil {
		t.Fatalf("click 1984: %v", err)
	}
	tt.Frame()
	if err := tt.Click("发行年份 收起"); err != nil {
		t.Fatalf("click 发行年份 收起: %v", err)
	}
	tt.Frame()

	for _, vw := range []float32{1280, 780, 480} {
		tt.Resize(vw, 860)
		tt.Frame()
		tt.Frame()
		if _, ok := tt.Find("1984"); !ok {
			t.Errorf("width=%.0f: expected active selection 1984 to remain visible when collapsed", vw)
		}
		r := findUnclipped(t, tt, "Library Filter Row plugin:vod/release_year")
		if r.H > 38.5 {
			t.Errorf("width=%.0f: collapsed 发行年份 with active 1984 wrapped (H=%.1f, want <= 38.5)", vw, r.H)
		}
	}

	assertReactiveClean(t, tt)
}

func TestOverflowingLibraryTabs(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	p := &vfs.PluginClassification{Provider: "plugin/source", Name: "Catalog"}
	for i, label := range []string{"Animation", "Entertainment", "Television", "Features", "Documentaries", "Online cinema", "Music videos", "Live concerts"} {
		p.Categories = append(p.Categories, vfs.PluginLibraryField{ID: strings.ReplaceAll(label, " ", "-"), Label: label, Order: i})
	}
	lib.cards = append(lib.cards, MediaCard{ID: "plugin-card", Kind: MediaSeries, Title: "Concert", PluginLibrary: p})
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	tt := ui.NewTester(w.View(), 900, 720)
	defer tt.Close()
	tt.SetLocale("en")
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Library Category Tabs More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("Library Category Tabs Menu"); !ok {
		t.Fatal("overflow menu did not open")
	}
	if err := tt.Click("Live concerts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if w.libraryCategory.Peek() != "plugin:plugin/source/Live-concerts" || !tt.HasText("Concert") {
		t.Fatalf("could not select offscreen tab: %s", w.libraryCategory.Peek())
	}
	if _, open := tt.Find("Library Category Tabs Menu"); open {
		t.Fatal("category menu stayed open after selecting a tab")
	}
	tab, ok := tt.Find("Live concerts")
	more, visible := tt.Find("Library Category Tabs More")
	if !ok || !visible || tab.X < 0 || tab.X+tab.W > more.X+1 {
		t.Fatalf("selected tab clipped: %+v, more menu %+v", tab, more)
	}
}

func TestOverflowingLibraryTabsStableDuringScanTicks(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	srcs.mu.Lock()
	srcs.sources[0].Status = SourceScanning
	srcs.sources[0].ScanProgress = &ScanProgressView{Phase: "scanning", Visited: 12, Updated: 3}
	srcs.mu.Unlock()

	p := &vfs.PluginClassification{Provider: "plugin/source", Name: "Catalog"}
	for i, label := range []string{"动漫", "综艺", "电视直播", "开放电影", "在线点播", "HLS"} {
		p.Categories = append(p.Categories, vfs.PluginLibraryField{ID: label, Label: label, Order: i})
	}
	lib.cards = append(lib.cards, MediaCard{ID: "plugin-card", Kind: MediaSeries, Title: "Concert", PluginLibrary: p})

	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Frame()

	more, ok := tt.Find("Library Category Tabs More")
	if !ok {
		t.Fatal("expected Library Category Tabs More button when tabs overflow")
	}

	// Verify clipped tab strip keeps a clear visual gap before the More button.
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTab && info.Bounds.W > 0 {
			if info.Bounds.X+info.Bounds.W > more.X-4 {
				t.Errorf("tab %q clipped edge %.1f encroaches on More button X=%.1f",
					info.Name, info.Bounds.X+info.Bounds.W, more.X)
			}
		}
	}

	// Open the overflow menu, then simulate rapid scan progress ticks (Refresh -> dataRev++).
	if err := tt.Click("Library Category Tabs More"); err != nil {
		t.Fatalf("click Library Category Tabs More: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Library Category Tabs Menu"); !ok {
		t.Fatal("overflow menu did not open")
	}

	for tick := 13; tick <= 18; tick++ {
		srcs.mu.Lock()
		srcs.sources[0].ScanProgress = &ScanProgressView{Phase: "scanning", Visited: tick, Updated: tick - 8}
		srcs.mu.Unlock()
		w.Refresh()
		tt.Frame()

		if _, ok := tt.Find("Library Category Tabs More"); !ok {
			t.Fatalf("scan tick %d: More button disappeared (flicker)", tick)
		}
		if _, ok := tt.Find("Library Category Tabs Menu"); !ok {
			t.Fatalf("scan tick %d: open overflow menu was torn down on dataRev tick", tick)
		}
	}

	// Selecting an offscreen category from the still-open menu must succeed.
	if err := tt.Click("HLS"); err != nil {
		t.Fatalf("click HLS from overflow menu during scan: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != "plugin:plugin/source/HLS" {
		t.Fatalf("libraryCategory = %q, want plugin:plugin/source/HLS", got)
	}

	assertReactiveClean(t, tt)
}
