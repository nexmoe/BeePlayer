package welcome

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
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
	for _, role := range []ui.AccessRole{ui.RoleButton, ui.RoleTab} {
		if info, ok := tt.AccessByRole(role, name); ok {
			return info.UnclippedBounds
		}
	}
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleButton || info.Role == ui.RoleTab) && info.Name == name {
			return info.UnclippedBounds
		}
	}
	t.Fatalf("button %q not found in accessibility tree", name)
	return ui.Rect{}
}

func TestWelcomeSidebarLeftAlignmentRail(t *testing.T) {
	const tol float32 = 1.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	for _, mode := range []struct {
		name     string
		withLib  bool
		titleBar ui.TitleBar
	}{
		{"pure_local_inset_20", false, ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 14}},
		{"full_library_inset_22", true, ui.TitleBar{Height: 52, Left: 80, Bottom: 30, ControlsLeft: 14}},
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

			railCenterX := (SidebarRailWidth - SidebarRailBorderW) / 2

			railRect := findUnclipped(t, tt, "Welcome Sidebar Rail")
			assertDIPNear(t, "rail.X", railRect.X, 0, tol)
			assertDIPNear(t, "rail.W", railRect.W, SidebarRailWidth, tol)

			if _, exists := tt.Find("BeePlayer Brand Logo"); exists {
				t.Error("sidebar should not render BeePlayer Brand Logo")
			}

			for _, item := range []struct {
				id    string
				label string
			}{
				{NavHome, "Home"},
				{NavAllMedia, "Library"},
				{NavSources, "Sources"},
				{NavMe, "Me"},
			} {
				btn := findButtonUnclipped(t, tt, item.label)
				assertDIPNear(t, item.id+".X", btn.X, SidebarNavTileLeft, tol)
				assertDIPNear(t, item.id+".W", btn.W, SidebarItemTileSize, tol)
				assertDIPNear(t, item.id+".H", btn.H, SidebarItemTileSize, tol)

				icon := findUnclipped(t, tt, "Sidebar Icon "+item.id)
				assertDIPNear(t, item.id+" icon.CenterX", icon.X+icon.W/2, railCenterX, tol)
				if _, exists := tt.Find("Sidebar Label " + item.id); exists {
					t.Errorf("sidebar nav item %q should not render text caption", item.id)
				}
			}

			// Inline search box lives inside the Welcome Header on Home (not inside the sidebar rail).
			searchBox := findUnclipped(t, tt, "Search Welcome")
			if searchBox.X < SidebarRailWidth {
				t.Errorf("expected Search Welcome input in right header (X >= %.1f), got X=%.1f", SidebarRailWidth, searchBox.X)
			}

			for _, ft := range []struct {
				id    string
				label string
			}{
				{"settings", "Settings…"},
			} {
				btn := findButtonUnclipped(t, tt, ft.label)
				icon := findUnclipped(t, tt, "Sidebar Icon "+ft.id)
				assertDIPNear(t, "footer "+ft.id+" btn.X", btn.X, SidebarNavTileLeft, tol)
				assertDIPNear(t, "footer "+ft.id+" btn.W", btn.W, SidebarItemTileSize, tol)
				assertDIPNear(t, "footer "+ft.id+" icon.CenterX", icon.X+icon.W/2, railCenterX, tol)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func TestWelcomeHomeLeftAlignmentPureLocalAndFullLibrary(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := SidebarRailWidth + studio.ContentPadX
	wantCardInnerX := wantContentX + studio.CardInnerRailX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	t.Run("pure_local_mode", func(t *testing.T) {
		w := New(WelcomeDeps{Config: cfg, History: hist})
		tt := ui.NewTester(w.View(), 1080, 900)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.Frame()

		// Top-level Home omits redundant "Home" page title label, places the brand lettering
		// in the header flush with ContentPadX, and aligns content flush to ContentPadX.
		if _, exists := tt.Find("Welcome Page Title"); exists {
			t.Fatal("did not expect redundant Welcome Page Title on Home")
		}
		letterRect := findUnclipped(t, tt, "BeePlayer Brand Lettering")
		assertDIPNear(t, "homeHeaderLettering.X", letterRect.X, wantContentX, tol)
		assertDIPNear(t, "homeHeaderLettering.H", letterRect.H, 24, tol)

		// Continue Watching section header & first card thumbnail & title
		contHdr := findUnclipped(t, tt, "Section Title Continue Watching")
		contBtn := findButtonUnclipped(t, tt, "Continue LocalClip.mp4")
		contThumb := findUnclipped(t, tt, "Continue Thumb LocalClip.mp4")
		contTitle := findUnclipped(t, tt, "Continue Title LocalClip.mp4")
		assertDIPNear(t, "continueHeader.X", contHdr.X, wantContentX, tol)
		assertDIPNear(t, "continueCard.X", contBtn.X, wantContentX, tol)
		assertDIPNear(t, "continueThumb.X", contThumb.X, wantContentX, tol)
		assertDIPNear(t, "continueTitle.X", contTitle.X, wantContentX+15, tol)

		// Quick Open Card outer X aligns with the content rail, and its minimalist
		// actions (Open File… + Connect Source…, without Open URL…) sit centered inside.
		quickCard := findUnclipped(t, tt, "Quick Open Card")
		assertDIPNear(t, "quickOpenCard.X", quickCard.X, wantContentX, tol)
		var quickOpenFileBtn, quickConnectBtn ui.Rect
		for _, info := range tt.AccessAll() {
			if info.Role != ui.RoleButton || info.UnclippedBounds.X < SidebarRailWidth {
				continue
			}
			switch info.Name {
			case "Open File…":
				quickOpenFileBtn = info.UnclippedBounds
			case "Connect Source…":
				quickConnectBtn = info.UnclippedBounds
			case "Open URL…":
				t.Fatalf("did not expect Open URL… button inside minimalist Quick Open Card: %+v", info.UnclippedBounds)
			}
		}
		if quickOpenFileBtn.W <= 0 || quickConnectBtn.W <= 0 {
			t.Fatalf("expected Open File… and Connect Source… inside Quick Open Card, got open=%+v connect=%+v", quickOpenFileBtn, quickConnectBtn)
		}
		cardCenter := quickCard.X + quickCard.W/2
		actionsCenter := (quickOpenFileBtn.X + quickConnectBtn.X + quickConnectBtn.W) / 2
		assertDIPNear(t, "quickOpen.actions.CenterX", actionsCenter, cardCenter, 2.0)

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

		if _, exists := tt.Find("Welcome Page Title"); exists {
			t.Fatal("did not expect redundant Welcome Page Title on Home")
		}

		contHdr := findUnclipped(t, tt, "Section Title Continue Watching")
		contBtn := findButtonUnclipped(t, tt, "Continue Severance")
		contThumb := findUnclipped(t, tt, "Continue Thumb Severance")
		contTitle := findUnclipped(t, tt, "Continue Title Severance")
		assertDIPNear(t, "continueHeader.X", contHdr.X, wantContentX, tol)
		assertDIPNear(t, "continueCard.X", contBtn.X, wantContentX, tol)
		assertDIPNear(t, "continueThumb.X", contThumb.X, wantContentX, tol)
		assertDIPNear(t, "continueTitle.X", contTitle.X, wantContentX+15, tol)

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
	wantContentX := SidebarRailWidth + studio.ContentPadX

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

	// 1. Recents view inside Me page — single-tabbar layout (no 2nd-row filter strip)
	w.SelectNav(NavRecents)
	tt.Frame()

	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect redundant Welcome Page Title on Recents")
	}
	if _, exists := tt.Find("Recents Filter Tabs"); exists {
		t.Fatal("did not expect second-row Recents Filter Tabs")
	}
	recLettering := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	recFirstTab := findButtonUnclipped(t, tt, "Recents")
	firstGridBtn := findButtonUnclipped(t, tt, "LocalClip.mp4")
	firstGridThumb := findUnclipped(t, tt, "Recent Thumb LocalClip.mp4")
	firstGridTitle := findUnclipped(t, tt, "Recent Grid Title LocalClip.mp4")
	assertDIPNear(t, "recents.lettering.X", recLettering.X, wantContentX, tol)
	assertDIPNear(t, "recents.firstTab.X", recFirstTab.X, recLettering.X+recLettering.W+28, tol)
	assertDIPNear(t, "recents.firstGridCard.X", firstGridBtn.X, wantContentX, tol)
	assertDIPNear(t, "recents.firstGridThumb.X", firstGridThumb.X, wantContentX, tol)
	assertDIPNear(t, "recents.firstGridTitle.X", firstGridTitle.X, wantContentX, tol)

	const longTitle = "A001C001_261227_R1AB_SLog3_ProRes422HQ_OriginalCameraRecording.mov"
	if err := hist.Add(model.HistoryEntry{URL: "/media/" + longTitle}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	longThumb := findUnclipped(t, tt, "Recent Thumb "+longTitle)
	longText := findUnclipped(t, tt, "Recent Grid Title "+longTitle)
	if longText.W > longThumb.W+tol {
		t.Fatalf("recent title width %.1f exceeds its thumbnail width %.1f", longText.W, longThumb.W)
	}

	// 2. Unified Library Grid view (Single minimalist top bar: category pills left + quiet controls right)
	w.SelectNav(NavAllMedia)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)

	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect redundant Welcome Page Title on Library")
	}
	libLettering := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	libCatTabs := findUnclipped(t, tt, "Library Category Tabs")
	libActiveBar := findUnclipped(t, tt, "Library Category Tabs Active Bar")
	libFirstTab := findButtonUnclipped(t, tt, "All Media")
	libSortSel := findUnclipped(t, tt, "Sort Library")
	libFilterPanel := findUnclipped(t, tt, "Library Filter Panel")
	firstPosterBtn := findButtonUnclipped(t, tt, "Dune: Part Two")
	firstPosterThumb := findUnclipped(t, tt, "Poster Thumb Dune: Part Two")
	firstPosterTitle := findUnclipped(t, tt, "Poster Title Dune: Part Two")
	assertDIPNear(t, "library.lettering.X", libLettering.X, wantContentX, tol)
	wantLibTabsX := libLettering.X + libLettering.W + 28
	assertDIPNear(t, "library.firstTab.X", libFirstTab.X, wantLibTabsX, tol)
	assertDIPNear(t, "library.activeBar.X", libActiveBar.X, wantLibTabsX, tol)
	if libActiveBar.H > 4 {
		t.Errorf("expected sleek horizontal underline active bar (H <= 4), got H=%.1f", libActiveBar.H)
	}
	if libSortSel.X <= libCatTabs.X+libCatTabs.W {
		t.Errorf("expected Sort Library control (X=%.1f) to sit on the right of Library Category Tabs (Right=%.1f)",
			libSortSel.X, libCatTabs.X+libCatTabs.W)
	}
	assertDIPNear(t, "library.filterPanel.X", libFilterPanel.X, wantContentX, tol)
	assertDIPNear(t, "library.firstPosterCard.X", firstPosterBtn.X, wantContentX, tol)
	assertDIPNear(t, "library.firstPosterThumb.X", firstPosterThumb.X, wantContentX, tol)
	assertDIPNear(t, "library.firstPosterTitle.X", firstPosterTitle.X, wantContentX, tol)

	assertReactiveClean(t, tt)
}

func TestWelcomeBrowserDownloadsDetailAndSearchLeftAlignment(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := SidebarRailWidth + studio.ContentPadX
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

	// 1. Browser view (single minimalist top bar with flat borderless breadcrumbs)
	w.OpenSource("src-r2")
	tt.Frame()

	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect duplicate Welcome Page Title on Source Browser")
	}
	browserLettering := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	crumbCard := findUnclipped(t, tt, "Browser Breadcrumb Bar")
	crumbRoot := findButtonUnclipped(t, tt, "Breadcrumb Root Cloudflare R2")
	entriesCard := findUnclipped(t, tt, "Browser Entries Card")
	colName := findUnclipped(t, tt, "Browser Col Name")
	rowIcon := findUnclipped(t, tt, "Browser Row Icon Cinema")
	rowName := findUnclipped(t, tt, "Browser Row Name Cinema")
	assertDIPNear(t, "browser.lettering.X", browserLettering.X, wantContentX, tol)
	wantBrowserX := browserLettering.X + browserLettering.W + 28
	assertDIPNear(t, "browser.breadcrumbBar.X", crumbCard.X, wantBrowserX, tol)
	assertDIPNear(t, "browser.breadcrumbRoot.X", crumbRoot.X, wantBrowserX, tol)
	assertDIPNear(t, "browser.entriesCard.X", entriesCard.X, wantContentX, tol)
	assertDIPNear(t, "browser.colName.X", colName.X, wantCardInnerX, tol)
	assertDIPNear(t, "browser.rowIcon.X", rowIcon.X, wantCardInnerX, tol)
	assertDIPNear(t, "browser.rowName.X", rowName.X, wantCardRowTextX, tol)

	// Nested browser dir shows Back button after brand lettering
	w.openSourceDir("src-r2", "Cinema")
	tt.Frame()
	backBtn := findButtonUnclipped(t, tt, "Back")
	assertDIPNear(t, "browser.nestedBackBtn.X", backBtn.X, wantBrowserX, tol)

	// 2. Downloads view inside Me page (unified Recents-standard 16:9 media card grids)
	w.SelectNav(NavDownloads)
	tt.Frame()

	if _, exists := tt.Find("Welcome Page Title"); exists {
		t.Fatal("did not expect redundant Welcome Page Title on Me Downloads")
	}
	meLettering := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	meFirstTab := findButtonUnclipped(t, tt, "Recents")
	meActiveBar := findUnclipped(t, tt, "Me Section Tabs Active Bar")
	activeHdr := findUnclipped(t, tt, "Section Title Active")
	activeGrid := findUnclipped(t, tt, "Downloads Active Grid")
	dlThumb := findUnclipped(t, tt, "Download Thumb Dune: Part Two")
	dlRowTitle := findUnclipped(t, tt, "Download Title Dune: Part Two")
	completedHdr := findUnclipped(t, tt, "Section Title Completed")
	completedGrid := findUnclipped(t, tt, "Downloads Completed Grid")
	completedThumb := findUnclipped(t, tt, "Download Thumb Severance S01E01")
	completedTitle := findUnclipped(t, tt, "Download Title Severance S01E01")
	assertDIPNear(t, "me.lettering.X", meLettering.X, wantContentX, tol)
	assertDIPNear(t, "me.firstTab.X", meFirstTab.X, meLettering.X+meLettering.W+28, tol)
	if meActiveBar.H > 4 {
		t.Errorf("expected sleek horizontal underline active bar on Me (H <= 4), got H=%.1f", meActiveBar.H)
	}
	assertDIPNear(t, "downloads.activeHeader.X", activeHdr.X, wantContentX, tol)
	assertDIPNear(t, "downloads.activeGrid.X", activeGrid.X, wantContentX, tol)
	assertDIPNear(t, "downloads.activeThumb.X", dlThumb.X, wantContentX, tol)
	assertDIPNear(t, "downloads.rowTitle.X", dlRowTitle.X, wantContentX, tol)
	assertDIPNear(t, "downloads.activeThumb.Aspect16x9", dlThumb.W/dlThumb.H, 16.0/9.0, 0.05)
	assertDIPNear(t, "downloads.completedHeader.X", completedHdr.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedGrid.X", completedGrid.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedThumb.X", completedThumb.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedTitle.X", completedTitle.X, wantContentX, tol)
	assertDIPNear(t, "downloads.completedThumb.Aspect16x9", completedThumb.W/completedThumb.H, 16.0/9.0, 0.05)

	// 3. Detail view (Full-window cover backdrop with persistent transparent sidebar + left-aligned 108 DIP rail)
	w.OpenDetail("s-severance")
	tt.Frame()

	wantDetailContentX := wantContentX
	detBack := findButtonUnclipped(t, tt, "Back")
	heroStage := findUnclipped(t, tt, "Detail Hero Stage")
	heroTitle := findUnclipped(t, tt, "Detail Hero Title")
	season1Tab := findButtonUnclipped(t, tt, "Season 1")
	epThumb := findUnclipped(t, tt, "Episode Thumb S01E01")
	epTitle := findUnclipped(t, tt, "Episode Title S01E01")
	assertDIPNear(t, "detail.backBtn.X", detBack.X, wantDetailContentX, tol)
	assertDIPNear(t, "detail.heroStage.X", heroStage.X, 0, tol)
	assertDIPNear(t, "detail.heroTitle.X", heroTitle.X, wantDetailContentX, tol)
	assertDIPNear(t, "detail.season1Tab.X", season1Tab.X, wantDetailContentX, tol)
	assertDIPNear(t, "detail.epThumb.X", epThumb.X, wantDetailContentX, tol)
	assertDIPNear(t, "detail.epTitle.X", epTitle.X, wantDetailContentX, tol)
	assertDIPNear(t, "detail.epThumb.Aspect16x9", epThumb.W/epThumb.H, 16.0/9.0, 0.05)

	// Movie detail stills flush-left check
	w.OpenDetail("m-dune")
	tt.Frame()
	stillsHdr := findUnclipped(t, tt, "Section Title Stills")
	still1 := findUnclipped(t, tt, "Still 1")
	assertDIPNear(t, "detail.stillsHdr.X", stillsHdr.X, wantDetailContentX, tol)
	assertDIPNear(t, "detail.still1.X", still1.X, wantDetailContentX, tol)
	w.PopDetail()

	// 4. Inline Search view
	w.searchQuery.Set("Dune")
	tt.Frame()

	sCount := findUnclipped(t, tt, "Welcome Search Results Count")
	sMediaHdr := findUnclipped(t, tt, "Section Title Media Library")
	sPoster := findButtonUnclipped(t, tt, "Dune: Part Two")
	sFilesHdr := findUnclipped(t, tt, "Section Title Source Files")
	sFilesCard := findUnclipped(t, tt, "Search Files Card")
	sFileTitle := findUnclipped(t, tt, "Search File Title Dune.mkv")
	assertDIPNear(t, "search.totalCount.X", sCount.X, wantContentX, tol)
	assertDIPNear(t, "search.mediaHeader.X", sMediaHdr.X, wantContentX, tol)
	assertDIPNear(t, "search.firstPoster.X", sPoster.X, wantContentX, tol)
	assertDIPNear(t, "search.filesHeader.X", sFilesHdr.X, wantContentX, tol)
	assertDIPNear(t, "search.filesCard.X", sFilesCard.X, wantContentX, tol)
	assertDIPNear(t, "search.fileTitle.X", sFileTitle.X, wantCardRowTextX, tol)
	w.searchQuery.Set("")

	// 5. Add Source Modal form fields left-alignment
	w.openAddSourceModalForKind(SourceS3)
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
	wantContentX := SidebarRailWidth + studio.ContentPadX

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

	// 3. MediaVideo Detail view: Shares the unified full-window Welcome Ambient Backdrop + transparent Detail Hero Stage (no duplicate Detail Video Preview).
	w.OpenDetail(ytCard.ID)
	tt.Frame()
	heroStage := findUnclipped(t, tt, "Detail Hero Stage")
	ambient := findUnclipped(t, tt, "Welcome Ambient Backdrop")
	if _, ok := tt.Find("Detail Video Preview"); ok {
		t.Fatal("MediaVideo detail must not mount duplicate Detail Video Preview over Welcome Ambient Backdrop")
	}
	assertDIPNear(t, "detail.ambient.X", ambient.X, 0, tol)
	assertDIPNear(t, "detail.ambient.W", ambient.W, 1080, 1.0)
	assertDIPNear(t, "detail.heroStage.X", heroStage.X, 0, tol)
	assertDIPNear(t, "detail.heroStage.W", heroStage.W, 1080, 1.0)

	assertReactiveClean(t, tt)
}

func TestWelcomeHeaderBrandLetteringAllPagesAndVerticalCentering(t *testing.T) {
	const tol float32 = 1.0
	wantContentX := SidebarRailWidth + studio.ContentPadX
	macTB := ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 20}
	wantRowCenterY := sidebarRailTopSpacer(macTB, false) + SidebarItemTileSize/2

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1120, 800)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(macTB)

	// 1. Desktop: every Browse page renders BeePlayer Brand Lettering at wantContentX, vertically centered with the Home rail tile.
	desktopPages := []struct {
		name string
		goFn func()
	}{
		{NavHome, func() { w.SelectNav(NavHome) }},
		{NavAllMedia, func() { w.SelectNav(NavAllMedia) }},
		{NavSources, func() { w.SelectNav(NavSources) }},
		{NavMe, func() { w.SelectNav(NavMe) }},
		{"browser", func() { w.OpenSource("src-r2") }},
		{NavAbout, func() { w.SelectNav(NavAbout) }},
	}
	for _, tc := range desktopPages {
		tc.goFn()
		tt.Frame()
		tt.Frame()
		letter := findUnclipped(t, tt, "BeePlayer Brand Lettering")
		assertDIPNear(t, tc.name+".lettering.X", letter.X, wantContentX, tol)
		assertDIPNear(t, tc.name+".lettering.H", letter.H, 24, tol)
		assertDIPNear(t, tc.name+".lettering.CenterY", letter.Y+letter.H/2, wantRowCenterY, tol)
	}

	// Empty Sources page on desktop also keeps the header vertically centered with BrandLettering.
	wEmpty := New(WelcomeDeps{Config: cfg, History: hist})
	ttEmpty := ui.NewTester(wEmpty.View(), 1120, 800)
	t.Cleanup(ttEmpty.Close)
	ttEmpty.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 20})
	wEmpty.SelectNav(NavSources)
	ttEmpty.Frame()
	ttEmpty.Frame()
	emptyLetter := findUnclipped(t, ttEmpty, "BeePlayer Brand Lettering")
	assertDIPNear(t, "emptySources.lettering.X", emptyLetter.X, wantContentX, tol)
	assertDIPNear(t, "emptySources.lettering.CenterY", emptyLetter.Y+emptyLetter.H/2, wantRowCenterY, tol)

	// 2. Compact phone (402x874): stacked tab pages (Library/Sources/Me) place BrandLettering in the top row,
	//    and non-stacked pages (Home/About/Browser) place BrandLettering vertically centered in the header row.
	tt.Resize(402, 874)
	for _, tc := range desktopPages {
		tc.goFn()
		tt.Frame()
		tt.Frame()
		letter := findUnclipped(t, tt, "BeePlayer Brand Lettering")
		assertDIPNear(t, "compact."+tc.name+".lettering.X", letter.X, CompactPagePadXWide, tol)
		assertDIPNear(t, "compact."+tc.name+".lettering.H", letter.H, 20, tol)
		assertWithinViewportX(t, "compact."+tc.name+".lettering", letter, 402)
	}

	assertReactiveClean(t, tt)
	assertReactiveClean(t, ttEmpty)
}
