package welcome

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func findUnclipped(t *testing.T, tt *ui.Tester, name string) ui.Rect {
	t.Helper()
	if r, ok := tt.Find(name); ok {
		return r
	}
	for _, info := range tt.AccessAll() {
		if info.Name == name {
			return info.UnclippedBounds
		}
	}
	t.Fatalf("element %q not found in accessibility tree", name)
	return ui.Rect{}
}

func findButtonUnclipped(t *testing.T, tt *ui.Tester, name string) ui.Rect {
	t.Helper()
	if info, ok := tt.AccessByRole(ui.RoleButton, name); ok {
		return info.UnclippedBounds
	}
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == name {
			return info.UnclippedBounds
		}
	}
	t.Fatalf("button %q not found in accessibility tree", name)
	return ui.Rect{}
}

func TestWelcomeSidebarLeftAlignmentRail(t *testing.T) {
	const tol float32 = 0.5
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	for _, mode := range []struct {
		name      string
		withLib   bool
		titleBar  ui.TitleBar
	}{
		{"pure_local_inset_20", false, ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20}},
		{"full_library_inset_22", true, ui.TitleBar{Height: 52, Left: 80, Bottom: 30, ControlsLeft: 22}},
		{"full_library_fallback_0", true, ui.TitleBar{Height: 48, Left: 0, Bottom: 0, ControlsLeft: 0}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			deps := WelcomeDeps{Config: cfg, History: hist}
			if mode.withLib {
				deps.Library = lib
				deps.Sources = srcs
				deps.Downloads = dls
			}
			w := New(deps)
			tt := ui.NewTester(w.View(), 1080, 720)
			t.Cleanup(tt.Close)
			tt.SetTitleBar(mode.titleBar)
			tt.Frame()

			wantOuterX := studio.SidebarOuterPadLeft(mode.titleBar)
			wantIconX := wantOuterX + studio.SidebarInnerPadX
			wantLabelX := wantIconX + studio.SidebarIconBoxSize + studio.SidebarIconGap

			logoRect := findUnclipped(t, tt, "BeePlayer Brand Logo")
			assertDIPNear(t, "brandLogo.X", logoRect.X, wantOuterX, tol)

			searchRect := findUnclipped(t, tt, "Search Welcome")
			assertDIPNear(t, "search.X", searchRect.X, wantOuterX, tol)
			assertDIPNear(t, "brandLogo.X == search.X", logoRect.X, searchRect.X, tol)

			searchIcon := findUnclipped(t, tt, "Welcome Search Icon")
			assertDIPNear(t, "searchIcon.X", searchIcon.X, wantIconX, tol)

			homeBtn := findButtonUnclipped(t, tt, "Home")
			assertDIPNear(t, "homeBtn.X", homeBtn.X, wantOuterX, tol)

			libBtn := findButtonUnclipped(t, tt, "Library")
			assertDIPNear(t, "libraryBtn.X", libBtn.X, wantOuterX, tol)
			if _, exists := tt.Find("Sidebar Group Library"); exists {
				t.Error("redundant Sidebar Group Library header should be removed")
			}

			srcGroup := findUnclipped(t, tt, "Sidebar Group Sources")
			assertDIPNear(t, "srcGroup.X", srcGroup.X, wantOuterX, tol)
			srcGroupLabel := findUnclipped(t, tt, "Sidebar Group Label Sources")
			assertDIPNear(t, "srcGroupLabel.X", srcGroupLabel.X, wantIconX, tol)

			for _, navID := range []string{NavHome, NavRecents, NavAllMedia, NavDownloads} {
				icon := findUnclipped(t, tt, "Sidebar Icon "+navID)
				lbl := findUnclipped(t, tt, "Sidebar Label "+navID)
				assertDIPNear(t, navID+" icon.X", icon.X, wantIconX, tol)
				assertDIPNear(t, navID+" label.X", lbl.X, wantLabelX, tol)
			}

			if !mode.withLib {
				emptyBtn := findButtonUnclipped(t, tt, "Add Source…")
				assertDIPNear(t, "emptySources.X", emptyBtn.X, wantOuterX, tol)
				emptyIcon := findUnclipped(t, tt, "Sidebar Icon empty-sources")
				emptyLbl := findUnclipped(t, tt, "Sidebar Label empty-sources")
				assertDIPNear(t, "emptySources.icon.X", emptyIcon.X, wantIconX, tol)
				assertDIPNear(t, "emptySources.label.X", emptyLbl.X, wantLabelX, tol)
			} else {
				for _, src := range srcs.sources {
					navID := SourceNavID(src.ID)
					icon := findUnclipped(t, tt, "Sidebar Icon "+navID)
					lbl := findUnclipped(t, tt, "Sidebar Label "+navID)
					assertDIPNear(t, navID+" icon.X", icon.X, wantIconX, tol)
					assertDIPNear(t, navID+" label.X", lbl.X, wantLabelX, tol)
				}
			}

			for _, ft := range []struct {
				id    string
				label string
			}{
				{"open-file", "Open File…"},
				{"open-url", "Open URL…"},
				{"settings", "Settings…"},
			} {
				btn := findButtonUnclipped(t, tt, ft.label)
				icon := findUnclipped(t, tt, "Footer Icon "+ft.id)
				lbl := findUnclipped(t, tt, "Footer Label "+ft.id)
				assertDIPNear(t, "footer "+ft.id+" btn.X", btn.X, wantOuterX, tol)
				assertDIPNear(t, "footer "+ft.id+" icon.X", icon.X, wantIconX, tol)
				assertDIPNear(t, "footer "+ft.id+" label.X", lbl.X, wantLabelX, tol)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func TestWelcomeHomeLeftAlignmentPureLocalAndFullLibrary(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := studio.SidebarWidth + studio.ContentPadX
	wantCardInnerX := wantContentX + studio.CardInnerRailX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	t.Run("pure_local_mode", func(t *testing.T) {
		w := New(WelcomeDeps{Config: cfg, History: hist})
		tt := ui.NewTester(w.View(), 1080, 900)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.Frame()

		// Header title aligns flush to ContentPadX
		title := findUnclipped(t, tt, "Welcome Page Title")
		assertDIPNear(t, "headerTitle.X", title.X, wantContentX, tol)

		// Continue Watching section header & first card thumbnail & title
		contHdr := findUnclipped(t, tt, "Section Title Continue Watching")
		contBtn := findButtonUnclipped(t, tt, "Continue LocalClip.mp4")
		contThumb := findUnclipped(t, tt, "Continue Thumb LocalClip.mp4")
		contTitle := findUnclipped(t, tt, "Continue Title LocalClip.mp4")
		assertDIPNear(t, "continueHeader.X", contHdr.X, wantContentX, tol)
		assertDIPNear(t, "continueCard.X", contBtn.X, wantContentX, tol)
		assertDIPNear(t, "continueThumb.X", contThumb.X, wantContentX, tol)
		assertDIPNear(t, "continueTitle.X", contTitle.X, wantContentX, tol)

		// Quick Open Card outer X & internal left rail
		quickCard := findUnclipped(t, tt, "Quick Open Card")
		assertDIPNear(t, "quickOpenCard.X", quickCard.X, wantContentX, tol)
		openFileBtn := findButtonUnclipped(t, tt, "Open File…")
		// Note: sidebar footer also has "Open File…"; pick the one inside right pane (X >= SidebarWidth).
		var quickOpenFileBtn ui.Rect
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == "Open File…" && info.UnclippedBounds.X >= studio.SidebarWidth {
				quickOpenFileBtn = info.UnclippedBounds
				break
			}
		}
		_ = openFileBtn
		assertDIPNear(t, "quickOpen.OpenFile.X", quickOpenFileBtn.X, wantCardInnerX, tol)

		// Home omits duplicate Recent Local & Streams section (dedicated Recents page handles it)
		if _, exists := tt.Find("Home Recents Row"); exists {
			t.Fatal("did not expect Home Recents Row on Home")
		}
		if _, exists := tt.Find("Section Title Recent Local & Streams"); exists {
			t.Fatal("did not expect Section Title Recent Local & Streams on Home")
		}

		assertReactiveClean(t, tt)
	})

	t.Run("full_library_mode", func(t *testing.T) {
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		tt := ui.NewTester(w.View(), 1080, 1200)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.Frame()

		title := findUnclipped(t, tt, "Welcome Page Title")
		assertDIPNear(t, "headerTitle.X", title.X, wantContentX, tol)

		contHdr := findUnclipped(t, tt, "Section Title Continue Watching")
		contBtn := findButtonUnclipped(t, tt, "Continue Severance")
		contThumb := findUnclipped(t, tt, "Continue Thumb Severance")
		contTitle := findUnclipped(t, tt, "Continue Title Severance")
		assertDIPNear(t, "continueHeader.X", contHdr.X, wantContentX, tol)
		assertDIPNear(t, "continueCard.X", contBtn.X, wantContentX, tol)
		assertDIPNear(t, "continueThumb.X", contThumb.X, wantContentX, tol)
		assertDIPNear(t, "continueTitle.X", contTitle.X, wantContentX, tol)

		if _, exists := tt.Find("Home Recents Row"); exists {
			t.Fatal("did not expect Home Recents Row on full-library Home")
		}
		if _, exists := tt.Find("Section Title Recent Local & Streams"); exists {
			t.Fatal("did not expect Section Title Recent Local & Streams on full-library Home")
		}

		addedHdr := findUnclipped(t, tt, "Section Title Recently Added")
		posterBtn := findButtonUnclipped(t, tt, "Dune: Part Two")
		posterThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
		posterTitle := findUnclipped(t, tt, "Poster Title Dune: Part Two")
		assertDIPNear(t, "recentlyAddedHeader.X", addedHdr.X, wantContentX, tol)
		assertDIPNear(t, "firstPosterCard.X", posterBtn.X, wantContentX, tol)
		assertDIPNear(t, "firstPosterThumb.X", posterThumb.X, wantContentX, tol)
		assertDIPNear(t, "firstPosterTitle.X", posterTitle.X, wantContentX, tol)

		// Sources Overview section & tile (left-aligned, NOT centered)
		srcHdr := findUnclipped(t, tt, "Section Title My Sources")
		srcTile := findButtonUnclipped(t, tt, "Source Overview Cloudflare R2")
		srcTitle := findUnclipped(t, tt, "Source Overview Title Cloudflare R2")
		assertDIPNear(t, "sourcesHeader.X", srcHdr.X, wantContentX, tol)
		assertDIPNear(t, "sourceTile.X", srcTile.X, wantContentX, tol)
		// Icon (24) + gap (12) inside CardInnerRailX (border 1 + pad 16 = 17)
		assertDIPNear(t, "sourceTileTitle.X", srcTitle.X, wantCardInnerX+24+12, tol)

		assertReactiveClean(t, tt)
	})
}

func TestWelcomeRecentsAndLibraryGridLeftAlignment(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := studio.SidebarWidth + studio.ContentPadX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	// 1. Recents view — Grid mode
	w.SelectNav(NavRecents)
	tt.Frame()

	recTitle := findUnclipped(t, tt, "Welcome Page Title")
	allPill := findButtonUnclipped(t, tt, "All")
	todayHdr := findUnclipped(t, tt, "Section Title Today")
	firstGridBtn := findButtonUnclipped(t, tt, "LocalClip.mp4")
	firstGridThumb := findUnclipped(t, tt, "Recent Thumb LocalClip.mp4")
	firstGridTitle := findUnclipped(t, tt, "Recent Grid Title LocalClip.mp4")
	assertDIPNear(t, "recents.headerTitle.X", recTitle.X, wantContentX, tol)
	assertDIPNear(t, "recents.filterAll.X", allPill.X, wantContentX, tol)
	assertDIPNear(t, "recents.todayHeader.X", todayHdr.X, wantContentX, tol)
	assertDIPNear(t, "recents.firstGridCard.X", firstGridBtn.X, wantContentX, tol)
	assertDIPNear(t, "recents.firstGridThumb.X", firstGridThumb.X, wantContentX, tol)
	assertDIPNear(t, "recents.firstGridTitle.X", firstGridTitle.X, wantContentX, tol)

	// 2. Unified Library Grid view (Single merged toolbar row + hairline divider + Poster grid)
	w.SelectNav(NavAllMedia)
	tt.Frame()

	libTitle := findUnclipped(t, tt, "Welcome Page Title")
	libCatTabs := findUnclipped(t, tt, "Library Category Tabs")
	libFilterSel := findUnclipped(t, tt, "Library Filter")
	libDivider := findUnclipped(t, tt, "Library Toolbar Divider")
	firstPosterBtn := findButtonUnclipped(t, tt, "Dune: Part Two")
	firstPosterThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
	firstPosterTitle := findUnclipped(t, tt, "Poster Title Dune: Part Two")
	assertDIPNear(t, "library.headerTitle.X", libTitle.X, wantContentX, tol)
	assertDIPNear(t, "library.categoryTabs.X", libCatTabs.X, wantContentX, tol)
	assertDIPNear(t, "library.toolbarDivider.X", libDivider.X, wantContentX, tol)
	if libFilterSel.X <= libCatTabs.X+libCatTabs.W {
		t.Errorf("expected Library Filter select (X=%.1f) to sit on the right of Library Category Tabs (Right=%.1f)",
			libFilterSel.X, libCatTabs.X+libCatTabs.W)
	}
	assertDIPNear(t, "library.firstPosterCard.X", firstPosterBtn.X, wantContentX, tol)
	assertDIPNear(t, "library.firstPosterThumb.X", firstPosterThumb.X, wantContentX, tol)
	assertDIPNear(t, "library.firstPosterTitle.X", firstPosterTitle.X, wantContentX, tol)

	assertReactiveClean(t, tt)
}

func TestWelcomeBrowserDownloadsDetailAndSearchLeftAlignment(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := studio.SidebarWidth + studio.ContentPadX
	wantCardInnerX := wantContentX + studio.CardInnerRailX
	wantCardRowTextX := wantCardInnerX + studio.CardIconBoxSize + studio.CardIconGap

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	tt := ui.NewTester(w.View(), 1080, 960)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	// 1. Browser view
	w.OpenSource("src-r2")
	tt.Frame()

	bTitle := findUnclipped(t, tt, "Welcome Page Title")
	crumbCard := findUnclipped(t, tt, "Browser Breadcrumb Bar")
	crumbRoot := findButtonUnclipped(t, tt, "Breadcrumb Root Cloudflare R2")
	entriesCard := findUnclipped(t, tt, "Browser Entries Card")
	colName := findUnclipped(t, tt, "Browser Col Name")
	rowIcon := findUnclipped(t, tt, "Browser Row Icon Cinema")
	rowName := findUnclipped(t, tt, "Browser Row Name Cinema")
	assertDIPNear(t, "browser.headerTitle.X", bTitle.X, wantContentX, tol)
	assertDIPNear(t, "browser.breadcrumbBar.X", crumbCard.X, wantContentX, tol)
	assertDIPNear(t, "browser.breadcrumbRoot.X", crumbRoot.X, wantCardInnerX, tol)
	assertDIPNear(t, "browser.entriesCard.X", entriesCard.X, wantContentX, tol)
	assertDIPNear(t, "browser.colName.X", colName.X, wantCardInnerX, tol)
	assertDIPNear(t, "browser.rowIcon.X", rowIcon.X, wantCardInnerX, tol)
	assertDIPNear(t, "browser.rowName.X", rowName.X, wantCardRowTextX, tol)

	// Nested browser dir shows Back button flush left at wantContentX
	w.openSourceDir("src-r2", "Cinema")
	tt.Frame()
	backBtn := findButtonUnclipped(t, tt, "Back")
	assertDIPNear(t, "browser.nestedBackBtn.X", backBtn.X, wantContentX, tol)

	// 2. Downloads view
	w.SelectNav(NavDownloads)
	tt.Frame()

	dlTitle := findUnclipped(t, tt, "Welcome Page Title")
	dlTabs := findUnclipped(t, tt, "Downloads Filter Tabs")
	dlDivider := findUnclipped(t, tt, "Downloads Toolbar Divider")
	activeHdr := findUnclipped(t, tt, "Section Title Active")
	activeCard := findUnclipped(t, tt, "Downloads Active Card")
	dlThumb := findUnclipped(t, tt, "Download Thumb Dune: Part Two")
	dlRowTitle := findUnclipped(t, tt, "Download Title Dune: Part Two")
	completedHdr := findUnclipped(t, tt, "Section Title Completed")
	completedGrid := findUnclipped(t, tt, "Downloads Completed Grid")
	completedThumb := findUnclipped(t, tt, "Download Thumb Severance S01E01")
	completedTitle := findUnclipped(t, tt, "Download Title Severance S01E01")
	assertDIPNear(t, "downloads.headerTitle.X", dlTitle.X, wantContentX, tol)
	assertDIPNear(t, "downloads.filterTabs.X", dlTabs.X, wantContentX, tol)
	assertDIPNear(t, "downloads.toolbarDivider.X", dlDivider.X, wantContentX, tol)
	assertDIPNear(t, "downloads.activeHeader.X", activeHdr.X, wantContentX, tol)
	assertDIPNear(t, "downloads.activeCard.X", activeCard.X, wantContentX, tol)
	assertDIPNear(t, "downloads.activeThumb.X", dlThumb.X, wantCardInnerX, tol)
	assertDIPNear(t, "downloads.rowTitle.X", dlRowTitle.X, wantCardInnerX+88+14, tol)
	assertDIPNear(t, "downloads.completedHeader.X", completedHdr.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedGrid.X", completedGrid.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedThumb.X", completedThumb.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedTitle.X", completedTitle.X, wantContentX, tol)

	// 3. Detail view (Cinematic full-bleed hero + horizontal 16:9 episodes + Movie stills)
	w.OpenDetail("s-severance")
	tt.Frame()

	detBack := findButtonUnclipped(t, tt, "Back")
	heroStage := findUnclipped(t, tt, "Detail Hero Stage")
	heroTitle := findUnclipped(t, tt, "Detail Hero Title")
	season1Tab := findButtonUnclipped(t, tt, "Season 1")
	epThumb := findUnclipped(t, tt, "Episode Thumb S01E01")
	epTitle := findUnclipped(t, tt, "Episode Title S01E01")
	assertDIPNear(t, "detail.backBtn.X", detBack.X, wantContentX, tol)
	assertDIPNear(t, "detail.heroStage.X", heroStage.X, studio.SidebarWidth, tol)
	assertDIPNear(t, "detail.heroTitle.X", heroTitle.X, wantContentX, tol)
	assertDIPNear(t, "detail.season1Tab.X", season1Tab.X, wantContentX, tol)
	assertDIPNear(t, "detail.epThumb.X", epThumb.X, wantContentX, tol)
	assertDIPNear(t, "detail.epTitle.X", epTitle.X, wantContentX, tol)
	assertDIPNear(t, "detail.epThumb.Aspect16x9", epThumb.W/epThumb.H, 16.0/9.0, 0.05)

	// Movie detail stills flush-left check
	w.OpenDetail("m-dune")
	tt.Frame()
	stillsHdr := findUnclipped(t, tt, "Section Title Stills")
	still1 := findUnclipped(t, tt, "Still 1")
	assertDIPNear(t, "detail.stillsHdr.X", stillsHdr.X, wantContentX, tol)
	assertDIPNear(t, "detail.still1.X", still1.X, wantContentX, tol)
	w.PopDetail()

	// 4. Inline Search view
	w.searchQuery.Set("Dune")
	tt.Frame()

	sTitle := findUnclipped(t, tt, "Welcome Page Title")
	sCount := findUnclipped(t, tt, "Welcome Search Results Count")
	sMediaHdr := findUnclipped(t, tt, "Section Title Media Library")
	sPoster := findButtonUnclipped(t, tt, "Dune: Part Two")
	sFilesHdr := findUnclipped(t, tt, "Section Title Source Files")
	sFilesCard := findUnclipped(t, tt, "Search Files Card")
	sFileTitle := findUnclipped(t, tt, "Search File Title Dune.mkv")
	assertDIPNear(t, "search.headerTitle.X", sTitle.X, wantContentX, tol)
	assertDIPNear(t, "search.totalCount.X", sCount.X, wantContentX, tol)
	assertDIPNear(t, "search.mediaHeader.X", sMediaHdr.X, wantContentX, tol)
	assertDIPNear(t, "search.firstPoster.X", sPoster.X, wantContentX, tol)
	assertDIPNear(t, "search.filesHeader.X", sFilesHdr.X, wantContentX, tol)
	assertDIPNear(t, "search.filesCard.X", sFilesCard.X, wantContentX, tol)
	assertDIPNear(t, "search.fileTitle.X", sFileTitle.X, wantCardRowTextX, tol)
	w.searchQuery.Set("")

	// 5. Add Source Modal form fields left-alignment
	w.openAddSourceModal()
	w.sourceForm.kind.Set(string(SourceS3))
	tt.Frame()
	nameInput := findUnclipped(t, tt, "Display Name")
	endpointInput := findUnclipped(t, tt, "Endpoint URL")
	bucketInput := findUnclipped(t, tt, "Bucket")
	assertDIPNear(t, "sourceModal.endpoint.X == name.X", endpointInput.X, nameInput.X, tol)
	assertDIPNear(t, "sourceModal.bucket.X == name.X", bucketInput.X, nameInput.X, tol)

	assertReactiveClean(t, tt)
}

func TestContinueCardCoverFillsFullThumbnailBox(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		ArtworkLoader: func(_ context.Context, _ string) (*ui.Bitmap, bool) {
			return bmp, true
		},
	})
	w.thumbMu.Lock()
	for _, c := range lib.ContinueWatching() {
		if c.BackdropKey != "" {
			w.posters["art:"+c.BackdropKey] = posterCacheEntry{bmp: bmp}
		}
		if c.PosterKey != "" {
			w.posters["art:"+c.PosterKey] = posterCacheEntry{bmp: bmp}
		}
		if c.URL != "" {
			w.posters["hist:"+c.URL] = posterCacheEntry{bmp: bmp}
		}
	}
	w.thumbMu.Unlock()

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	thumbRect := findUnclipped(t, tt, "Continue Thumb Severance")
	imgRect := findUnclipped(t, tt, "Continue Image Severance")
	// BorderWidth(1) consumes 2 DIP vertically & horizontally; image must fill the entire inner 16:9 box.
	assertDIPNear(t, "continue.image.W", imgRect.W, thumbRect.W-2, 1.0)
	assertDIPNear(t, "continue.image.H", imgRect.H, thumbRect.H-2, 1.0)
}

func TestWebVideoGridAndDetailFullBleedAndLeftAlignment(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := studio.SidebarWidth + studio.ContentPadX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, color.RGBA{R: 32, G: 140, B: 210, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)

	ytCard := MediaCard{
		ID:          "v-yt-align",
		Kind:        MediaVideo,
		Title:       "Mastering Color Science",
		Creator:     "Alex Morgan",
		Platform:    "youtube",
		SourceURL:   "https://www.youtube.com/watch?v=test1234567",
		Duration:    15 * time.Minute,
		Year:        2026,
		BackdropKey: "yt-align-thumb",
		PosterKey:   "yt-align-thumb",
		Tags:        []string{"4K"},
		Unwatched:   true,
	}
	lib.cards = append(lib.cards, ytCard)
	lib.details[ytCard.ID] = &MediaDetail{
		MediaCard: ytCard,
		Overview:  "Deep dive into color science.",
		Runtime:   ytCard.Duration,
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		ArtworkLoader: func(_ context.Context, _ string) (*ui.Bitmap, bool) {
			return bmp, true
		},
		Actions: WelcomeActions{
			OpenExternalURL: func(string) {},
		},
	})
	w.thumbMu.Lock()
	w.posters["art:yt-align-thumb"] = posterCacheEntry{bmp: bmp}
	w.thumbMu.Unlock()

	tt := ui.NewTester(w.View(), 1080, 1080)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	// 1. CategoryVideos: 16:9 Video Wall Grid flush-left on 28 DIP rail + edge-to-edge full-bleed Video Image.
	w.SelectNav(NavVideos)
	tt.Frame()

	videoGrid := findUnclipped(t, tt, "Video Wall Grid")
	videoThumb := findUnclipped(t, tt, "Video Thumb Mastering Color Science")
	videoImg := findUnclipped(t, tt, "Video Image Mastering Color Science")
	videoTitle := findUnclipped(t, tt, "Video Title Mastering Color Science")

	assertDIPNear(t, "videos.grid.X", videoGrid.X, wantContentX, tol)
	assertDIPNear(t, "videos.thumb.X", videoThumb.X, wantContentX, tol)
	assertDIPNear(t, "videos.title.X", videoTitle.X, wantContentX, tol)
	// Verify 16:9 aspect ratio on Video Thumb.
	assertDIPNear(t, "videos.thumb.Aspect16x9", videoThumb.W/videoThumb.H, 16.0/9.0, 0.05)
	// Verify full-bleed edge-to-edge cover image (BorderWidth(1) consumes 2 DIP on each axis).
	assertDIPNear(t, "videos.image.W", videoImg.W, videoThumb.W-2, 1.0)
	assertDIPNear(t, "videos.image.H", videoImg.H, videoThumb.H-2, 1.0)

	// 2. Mixed CategoryAll: both Movies & TV and Videos section headers & grids flush-left on 28 DIP rail.
	w.libraryCategory.Set(CategoryAll)
	tt.Frame()
	moviesTVHdr := findUnclipped(t, tt, "Section Title Movies & TV")
	videosHdr := findUnclipped(t, tt, "Section Title Videos")
	posterGrid := findUnclipped(t, tt, "Poster Wall Grid")
	mixedVideoGrid := findUnclipped(t, tt, "Video Wall Grid")
	assertDIPNear(t, "mixed.moviesTVHdr.X", moviesTVHdr.X, wantContentX, tol)
	assertDIPNear(t, "mixed.posterGrid.X", posterGrid.X, wantContentX, tol)
	assertDIPNear(t, "mixed.videosHdr.X", videosHdr.X, wantContentX, tol)
	assertDIPNear(t, "mixed.videoGrid.X", mixedVideoGrid.X, wantContentX, tol)

	// 3. MediaVideo Detail view: Full-bleed edge-to-edge Hero Stage (Detail Video Preview) with Detail Video Image.
	w.OpenDetail(ytCard.ID)
	tt.Frame()
	heroStage := findUnclipped(t, tt, "Detail Hero Stage")
	previewRect := findUnclipped(t, tt, "Detail Video Preview")
	previewImg := findUnclipped(t, tt, "Detail Video Image")
	assertDIPNear(t, "detail.heroStage.X", heroStage.X, studio.SidebarWidth, tol)
	assertDIPNear(t, "detail.videoPreview.W", previewRect.W, 1080-studio.SidebarWidth, 1.0)
	assertDIPNear(t, "detail.videoPreview.H", previewRect.H, 330, 1.0)
	assertDIPNear(t, "detail.videoImage.W", previewImg.W, previewRect.W, 1.0)
	assertDIPNear(t, "detail.videoImage.H", previewImg.H, previewRect.H, 1.0)

	assertReactiveClean(t, tt)
}
