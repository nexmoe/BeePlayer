package welcome

import (
	"testing"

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
	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("clicking Continue Watching View All selectedNav = %q, want %q", got, NavAllMedia)
	}
	if got := w.libraryCategory.Peek(); got != CategoryRecents {
		t.Fatalf("clicking Continue Watching View All libraryCategory = %q, want %q", got, CategoryRecents)
	}

	assertReactiveClean(t, tt)
}
