package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestHorizontalShelfShadowBleedDoesNotClipOrBlockHeader(t *testing.T) {
	const tol float32 = 1.0
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	wantContentX := SidebarRailWidth + studio.ContentPadX

	// 1. Continue Watching hero shelf: ScrollX clip rect must leave enough vertical room
	// above and below the active card so elevated shadows (up to Y:14, Blur:32) are not clipped.
	contShelf := findUnclipped(t, tt, "Continue Watching Row")
	contCard := findButtonUnclipped(t, tt, "Continue Severance")
	assertDIPNear(t, "continueCard.X", contCard.X, wantContentX, tol)

	topRoom := contCard.Y - contShelf.Y
	bottomRoom := (contShelf.Y + contShelf.H) - (contCard.Y + contCard.H)
	if topRoom < shelfShadowBleedTop {
		t.Errorf("Continue Watching Row top shadow room = %.1f DIP, want >= %.1f", topRoom, shelfShadowBleedTop)
	}
	if bottomRoom < shelfShadowBleedBottom {
		t.Errorf("Continue Watching Row bottom shadow room = %.1f DIP, want >= %.1f", bottomRoom, shelfShadowBleedBottom)
	}

	// 2. Padded shelves (e.g. Recently Added Row) must also bleed horizontally so the first
	// card's hover shadow is not clipped along its left edge while keeping exact card alignment.
	recentShelf := findUnclipped(t, tt, "Recently Added Row")
	firstPoster := findButtonUnclipped(t, tt, "Dune: Part Two")
	assertDIPNear(t, "firstPoster.X", firstPoster.X, wantContentX, tol)

	leftRoom := firstPoster.X - recentShelf.X
	if leftRoom < studio.ContentPadX-tol {
		t.Errorf("Recently Added Row left shadow room = %.1f DIP, want >= %.1f", leftRoom, studio.ContentPadX)
	}
	if firstPoster.Y-recentShelf.Y < shelfShadowBleedTop {
		t.Errorf("Recently Added Row top shadow room = %.1f DIP, want >= %.1f", firstPoster.Y-recentShelf.Y, shelfShadowBleedTop)
	}

	// 3. Negative top margin on the shelf must not intercept clicks on the header View All button.
	contHeader := findUnclipped(t, tt, "Section Title Continue Watching")
	var contViewAll ui.Rect
	foundViewAll := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "View All" {
			r := info.UnclippedBounds
			if r.Y >= contHeader.Y-12 && r.Y <= contHeader.Y+contHeader.H+12 {
				contViewAll = r
				foundViewAll = true
				break
			}
		}
	}
	if !foundViewAll {
		t.Fatal("expected View All button in Continue Watching header")
	}
	tt.ClickAt(ui.Point{X: contViewAll.X + contViewAll.W/2, Y: contViewAll.Y + contViewAll.H/2})
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavMe {
		t.Fatalf("clicking Continue Watching View All selectedNav = %q, want %q", got, NavMe)
	}
	if got := w.meTab.Peek(); got != MeTabRecents {
		t.Fatalf("clicking Continue Watching View All meTab = %q, want %q", got, MeTabRecents)
	}

	assertReactiveClean(t, tt)
}

func TestShelfNavButtonsUseNativeLiquidGlass(t *testing.T) {
	mat, ok := shelfNavGlassMaterial(false).(glass.Glass)
	if !ok || mat.Style != glass.Regular || mat.Clarity != 0 || !mat.Interactive || mat.Native {
		t.Fatalf("shelfNavGlassMaterial(false) = %#v, want Regular Interactive shader glass.Glass", shelfNavGlassMaterial(false))
	}
	if got := shelfNavGlassMaterial(true); got != nil {
		t.Fatalf("shelfNavGlassMaterial(true) = %#v, want nil", got)
	}

	cfg, _, lib, srcs, dls := makeFullFixture(t)
	lib.mu.Lock()
	lib.cont = nil
	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("m-glass-shelf-%02d", i)
		card := MediaCard{
			ID:     id,
			Kind:   MediaMovie,
			Title:  fmt.Sprintf("Glass Shelf Movie %02d", i),
			Year:   2020 + (i % 6),
			Rating: 8.4,
		}
		lib.cards = append(lib.cards, card)
		lib.details[id] = &MediaDetail{MediaCard: card}
	}
	lib.mu.Unlock()

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{name: "dark", theme: config.ThemeDark},
		{name: "light", theme: config.ThemeLight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = cfg.Set(config.KeyThemeMaterial, tc.theme)
			w := New(WelcomeDeps{
				Config:    cfg,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
			})
			tt := ui.NewTester(w.View(), 1080, 2200)
			t.Cleanup(tt.Close)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()

			rightBtn := findButtonUnclipped(t, tt, "Scroll Right Movies Featured Row")
			assertDIPNear(t, "padded shelf right margin", 1080-(rightBtn.X+rightBtn.W), studio.ContentPadX, 0.5)
			if err := tt.Click("Scroll Right Movies Featured Row"); err != nil {
				t.Fatalf("click Scroll Right Movies Featured Row: %v", err)
			}
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			leftBtn := findButtonUnclipped(t, tt, "Scroll Left Movies Featured Row")
			assertDIPNear(t, "padded shelf left inset from rail", leftBtn.X-SidebarRailWidth, studio.ContentPadX, 0.5)

			// Full-bleed hero shelf (usePagePadX: true) must align its left/right nav buttons
			// to the exact same header/page margin as padded shelves and the Home Agent capsule.
			heroRight := findButtonUnclipped(t, tt, "Scroll Right Home Spotlight Strip")
			assertDIPNear(t, "hero shelf right margin", 1080-(heroRight.X+heroRight.W), studio.ContentPadX, 0.5)
			assertDIPNear(t, "hero vs padded right X", heroRight.X, rightBtn.X, 0.5)
			if err := tt.Click("Scroll Right Home Spotlight Strip"); err != nil {
				t.Fatalf("click Scroll Right Home Spotlight Strip: %v", err)
			}
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			heroLeft := findButtonUnclipped(t, tt, "Scroll Left Home Spotlight Strip")
			assertDIPNear(t, "hero shelf left inset from rail", heroLeft.X-SidebarRailWidth, studio.ContentPadX, 0.5)
			assertDIPNear(t, "hero vs padded left X", heroLeft.X, leftBtn.X, 0.5)

			// Header Quick Open button and Home Agent desktop inset must share the same trailing edge.
			quickOpen := findUnclipped(t, tt, "Quick Open")
			assertDIPNear(t, "shelf vs header right edge", rightBtn.X+rightBtn.W, quickOpen.X+quickOpen.W, 0.5)
			assertDIPNear(t, "home agent desktop inset", homeAgentDesktopInset, studio.ContentPadX, 0.5)

			glassImg := tt.Image()
			w.SetReducedGlass(true)
			tt.Frame()
			reducedImg := tt.Image()

			for _, btn := range []struct {
				name string
				rect ui.Rect
			}{
				{name: "right", rect: rightBtn},
				{name: "left", rect: leftBtn},
			} {
				assertDIPNear(t, btn.name+" width", btn.rect.W, shelfNavButtonSize, 0.5)
				assertDIPNear(t, btn.name+" height", btn.rect.H, shelfNavButtonSize, 0.5)
				// Sample off-center inside the circular button to avoid the centered chevron stroke.
				sampleX := int(btn.rect.X + btn.rect.W*0.25)
				sampleY := int(btn.rect.Y + btn.rect.H*0.25)
				if glassImg.RGBAAt(sampleX, sampleY) == reducedImg.RGBAAt(sampleX, sampleY) {
					t.Fatalf("%s shelf nav button pixel at (%d,%d) matched reduced-glass fallback", btn.name, sampleX, sampleY)
				}
			}

			assertReactiveClean(t, tt)
		})
	}
}
