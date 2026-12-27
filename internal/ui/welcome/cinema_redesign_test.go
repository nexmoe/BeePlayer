package welcome

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func makeGradientBitmap(w, h int, topLeft, bottomRight, glow color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	gx, gy := float64(w)*0.72, float64(h)*0.34
	maxR := math.Hypot(float64(w)*0.55, float64(h)*0.55)
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(h-1, 1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(w-1, 1))
			t := tx*0.55 + ty*0.45
			r := float64(topLeft.R)*(1-t) + float64(bottomRight.R)*t
			g := float64(topLeft.G)*(1-t) + float64(bottomRight.G)*t
			b := float64(topLeft.B)*(1-t) + float64(bottomRight.B)*t

			dist := math.Hypot(float64(x)-gx, float64(y)-gy)
			if dist < maxR {
				k := math.Pow(1-dist/maxR, 2.2) * 0.65
				r = r*(1-k) + float64(glow.R)*k
				g = g*(1-k) + float64(glow.G)*k
				b = b*(1-k) + float64(glow.B)*k
			}
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(min(255, max(0, int(r)))),
				G: uint8(min(255, max(0, int(g)))),
				B: uint8(min(255, max(0, int(b)))),
				A: 255,
			})
		}
	}
	return ui.NewBitmap(img)
}

func TestHomeExpandingShowcaseAndDetailSidebarHiddenLeftAlignment(t *testing.T) {
	const tol float32 = 0.5
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)

	// Enrich fixture with rich scraped metadata matching reference layouts
	lib.mu.Lock()
	lib.cards[0].Genres = []string{"Sci-Fi", "Adventure"}
	lib.cards[0].Countries = []string{"US"}
	lib.cards[0].Status = "Released"
	lib.cards[0].BackdropKey = "bd-dune"
	lib.cards[0].PosterKey = "ps-dune"
	lib.details["m-dune"].MediaCard = lib.cards[0]
	lib.details["m-dune"].Status = "Released"
	lib.details["m-dune"].Countries = []string{"US"}
	lib.details["m-dune"].ExternalIDs = map[string]string{"imdb": "tt15239678", "tmdb": "693134"}

	lib.cards[1].Genres = []string{"Drama", "Crime"}
	lib.cards[1].Countries = []string{"BR"}
	lib.cards[1].Status = "Returning Series"
	lib.cards[1].Year = 2026
	lib.cards[1].Rating = 6.2
	lib.cards[1].BackdropKey = "bd-sev"
	lib.cards[1].PosterKey = "ps-sev"
	lib.details["s-severance"].MediaCard = lib.cards[1]
	lib.details["s-severance"].Genres = []string{"Drama", "Crime"}
	lib.details["s-severance"].Status = "Returning Series"
	lib.details["s-severance"].Countries = []string{"BR"}
	lib.details["s-severance"].Runtime = 56 * time.Minute
	lib.details["s-severance"].ExternalIDs = map[string]string{"imdb": "tt9999999"}
	lib.mu.Unlock()

	var playedURLs []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayURL: func(raw string) { playedURLs = append(playedURLs, raw) },
		},
	})

	tt := ui.NewTester(w.View(), 1200, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// 1. Full-window ambient cover backdrop spans X=0..W, Y=0..H (including behind transparent sidebar rail).
	ambient := findUnclipped(t, tt, "Welcome Ambient Backdrop")
	assertDIPNear(t, "home.ambient.X", ambient.X, 0, tol)
	assertDIPNear(t, "home.ambient.Y", ambient.Y, 0, tol)
	assertDIPNear(t, "home.ambient.W", ambient.W, 1200, 1.0)
	assertDIPNear(t, "home.ambient.H", ambient.H, 900, 1.0)

	// Home Hero Spotlight now showcases Continue Watching directly at the top of Home
	// (no redundant Featured/精选推荐 block above Continue Watching!).
	wantHomeX := SidebarRailWidth + studio.ContentPadX
	hero := findUnclipped(t, tt, "Home Hero Spotlight")
	spotTitle := findUnclipped(t, tt, "Spotlight Title")
	contHeading := findUnclipped(t, tt, "Section Title Continue Watching")
	contStrip := findUnclipped(t, tt, "Continue Watching Row")
	card1 := findButtonUnclipped(t, tt, "Continue Severance")
	card2 := findButtonUnclipped(t, tt, "Continue LocalClip.mp4")

	assertDIPNear(t, "home.hero.X", hero.X, SidebarRailWidth, tol)
	assertDIPNear(t, "home.hero.Y", hero.Y, 0, tol)
	assertDIPNear(t, "home.hero.W", hero.W, 1200-SidebarRailWidth, 1.0)
	assertDIPNear(t, "home.spotTitle.X", spotTitle.X, wantHomeX, tol)
	if spotTitle.Y < 110 {
		t.Errorf("expected generous top whitespace above Spotlight Title (Y >= 110), got %.1f", spotTitle.Y)
	}
	assertDIPNear(t, "home.contHeading.X", contHeading.X, wantHomeX, tol)
	assertDIPNear(t, "home.card1.X", card1.X, wantHomeX, tol)
	assertDIPNear(t, "home.card1.expandedW", card1.W, 332, 1.5)
	assertDIPNear(t, "home.card2.collapsedW", card2.W, 130, 1.5)

	// Home must NOT render the old Spotlight Showcase Heading or multi-row tabbed Home Poster Wall Grid.
	if _, exists := tt.Find("Spotlight Showcase Heading"); exists {
		t.Fatal("Home top should display Continue Watching directly instead of Spotlight Showcase Heading")
	}
	if _, exists := tt.Find("Home Poster Wall Grid"); exists {
		t.Fatal("Home should use single-row category sections instead of multi-row Home Poster Wall Grid")
	}
	for _, wantShelf := range []string{"Continue Watching Row", "Recently Added Row", "Movies Featured Row", "Series Featured Row", "Favorites Featured Row"} {
		if _, ok := tt.Find(wantShelf); !ok {
			t.Errorf("expected single-row Home shelf %q", wantShelf)
		}
	}

	// ZERO-CLS verification: switching from a rich library Continue item (with overview/rating) to a local file
	// (no rating, short subtitle) must NOT shift Section Title Continue Watching.Y or Continue Watching Row.Y!
	headingYBefore := contHeading.Y
	stripYBefore := contStrip.Y

	w.spotlightIdx.Set(1)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	headingYAfter := findUnclipped(t, tt, "Section Title Continue Watching").Y
	stripYAfter := findUnclipped(t, tt, "Continue Watching Row").Y
	assertDIPNear(t, "home.zeroCLS.headingY", headingYAfter, headingYBefore, 0.05)
	assertDIPNear(t, "home.zeroCLS.stripY", stripYAfter, stripYBefore, 0.05)

	card1After := findButtonUnclipped(t, tt, "Continue Severance")
	card2After := findButtonUnclipped(t, tt, "Continue LocalClip.mp4")
	assertDIPNear(t, "home.card1.collapsedAfter", card1After.W, 130, 1.5)
	assertDIPNear(t, "home.card2.expandedAfter", card2After.W, 332, 1.5)

	// Home must NOT render numeric rank badges ("01", "02") on Continue cards.
	if tt.HasExactText("01") || tt.HasExactText("02") {
		t.Fatal("Continue Watching cards should not display 01/02 numeric rank badges")
	}

	// Verify season/episode display on Continue Watching:
	// Severance is now collapsed (idx=1 active), so its collapsed card MUST still show "S1 E4".
	if _, ok := tt.Find("Continue Episode Severance"); !ok {
		t.Fatal("expected collapsed Continue Watching series card to display Continue Episode Severance")
	}
	if !tt.HasText("S1 E4") {
		t.Fatalf("expected localized episode label S1 E4 on Continue Watching card, texts=%v", tt.Texts())
	}

	// Switch back to Severance (idx=0) and confirm Hero metadata + expanded card show S1 E4.
	w.spotlightIdx.Set(0)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Spotlight Episode"); !ok {
		t.Fatal("expected Spotlight Episode in Hero metadata row")
	}
	if _, ok := tt.Find("Continue Episode Severance"); !ok {
		t.Fatal("expected expanded Continue Watching series card to display Continue Episode Severance")
	}

	// 2. Clicking a Continue Watching card plays DIRECTLY in the player (no detour to Detail).
	if err := tt.Click("Continue Severance"); err != nil {
		t.Fatalf("click Continue Severance: %v", err)
	}
	tt.Frame()
	if w.detailID.Peek() != "" {
		t.Fatalf("clicking Continue card should launch player directly without opening Detail, got detailID=%q", w.detailID.Peek())
	}
	if len(playedURLs) != 1 || playedURLs[0] != "http://127.0.0.1:9999/sev-s01e04.mkv" {
		t.Fatalf("playedURLs = %v, want [http://127.0.0.1:9999/sev-s01e04.mkv]", playedURLs)
	}

	// 2a. Clicking a poster card opens Video Detail with a NON-LINEAR spring transition & Magic Move Cover Morph!
	sevPoster := findButtonUnclipped(t, tt, "Severance")
	tt.ClickAt(ui.Point{X: sevPoster.X + sevPoster.W/2, Y: sevPoster.Y + sevPoster.H/2})
	tt.Frame()
	if w.detailID.Peek() != "s-severance" {
		t.Fatalf("detailID = %q, want s-severance", w.detailID.Peek())
	}
	// Verify unified spring entrance: starts offset while the ZIndex(3) cover expands
	// continuously, glides smoothly past midpoint, and settles cleanly to Y=0.
	stageStart := findUnclipped(t, tt, "Welcome Detail Stage")
	if stageStart.Y < 20 {
		t.Errorf("expected Detail Stage enter animation to start offset (Y >= 20), got %.2f", stageStart.Y)
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	stageMid := findUnclipped(t, tt, "Welcome Detail Stage")
	if stageMid.Y >= stageStart.Y*0.45 {
		t.Errorf("expected smooth continuous spring glide (mid Y %.2f < 45%% of start Y %.2f)", stageMid.Y, stageStart.Y)
	}
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	stageEnd := findUnclipped(t, tt, "Welcome Detail Stage")
	assertDIPNear(t, "detail.stage.settledY", stageEnd.Y, 0, 0.5)
	// Sidebar rail remains visible in Video Detail view, floating transparently over the full-window cover backdrop.
	detRail := findUnclipped(t, tt, "Welcome Sidebar Rail")
	assertDIPNear(t, "detail.sidebar.X", detRail.X, 0, tol)
	assertDIPNear(t, "detail.sidebar.W", detRail.W, SidebarRailWidth, tol)

	detAmbient := findUnclipped(t, tt, "Welcome Ambient Backdrop")
	assertDIPNear(t, "detail.ambient.X", detAmbient.X, 0, tol)
	assertDIPNear(t, "detail.ambient.W", detAmbient.W, 1200, 1.0)
	assertDIPNear(t, "detail.ambient.H", detAmbient.H, 900, 1.0)

	wantDetailX := SidebarRailWidth + studio.ContentPadX
	detHero := findUnclipped(t, tt, "Detail Hero Stage")
	detTitle := findUnclipped(t, tt, "Detail Hero Title")
	detMeta1 := findUnclipped(t, tt, "Detail Meta Primary")
	detMeta2 := findUnclipped(t, tt, "Detail Meta Secondary")
	detStatus := findUnclipped(t, tt, "Detail Status Pill")
	detOverview := findUnclipped(t, tt, "Detail Overview Text")
	detActions := findUnclipped(t, tt, "Detail Hero Actions")
	detPlay := findButtonUnclipped(t, tt, "S1 E2")
	detBack := findButtonUnclipped(t, tt, "Back")
	detSeasonTabs := findUnclipped(t, tt, "Detail Season Tabs")

	// Redundant episode indicator & OriginalTitle clutter must not conflict with Play CTA button.
	if _, exists := tt.Find("Detail Episode Indicator"); exists {
		t.Fatal("Detail Episode Indicator should be omitted so SxEx does not conflict with Play CTA button")
	}

	assertDIPNear(t, "detail.hero.X", detHero.X, SidebarRailWidth, tol)
	assertDIPNear(t, "detail.hero.Y", detHero.Y, 0, tol)
	assertDIPNear(t, "detail.hero.W", detHero.W, 1200-SidebarRailWidth, 1.0)
	assertDIPNear(t, "detail.back.X (flush with content rail)", detBack.X, wantDetailX, tol)
	assertDIPNear(t, "detail.title.X", detTitle.X, wantDetailX, tol)
	if detTitle.Y < 115 {
		t.Errorf("expected generous top whitespace above Detail Hero Title (Y >= 115), got %.1f", detTitle.Y)
	}
	assertDIPNear(t, "detail.meta1.X", detMeta1.X, wantDetailX, tol)
	assertDIPNear(t, "detail.meta2.X", detMeta2.X, wantDetailX, tol)
	assertDIPNear(t, "detail.status.X", detStatus.X, wantDetailX, tol)
	assertDIPNear(t, "detail.overview.X", detOverview.X, wantDetailX, tol)
	assertDIPNear(t, "detail.actions.X", detActions.X, wantDetailX, tol)
	assertDIPNear(t, "detail.playBtn.X", detPlay.X, wantDetailX, tol)
	assertDIPNear(t, "detail.seasonTabs.X", detSeasonTabs.X, wantDetailX, tol)

	for _, wantText := range []string{"Drama • Crime", "2026-", "IMDb", "6.2", "Ongoing", "56m", "Brazil", "S1 E2"} {
		if !tt.HasText(wantText) {
			t.Errorf("scraped detail missing expected metadata %q, texts=%v", wantText, tt.Texts())
		}
	}

	// Clicking Back returns to Home cleanly.
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if w.detailID.Peek() != "" {
		t.Fatalf("expected detailID empty after Back, got %q", w.detailID.Peek())
	}
	if _, exists := tt.Find("Home Hero Spotlight"); !exists {
		t.Fatal("expected Home Hero Spotlight restored after Back")
	}

	// 2b. Clicking a poster card in Recently Added triggers the choreographed Magic Move cover expansion into Detail.
	if err := tt.Click("Dune: Part Two"); err != nil {
		t.Fatalf("click Dune: Part Two poster card: %v", err)
	}
	tt.Frame()
	if w.detailID.Peek() != "m-dune" {
		t.Fatalf("detailID = %q, want m-dune", w.detailID.Peek())
	}
	if _, ok := tt.Find("Detail Cover Hero Morph"); !ok {
		t.Fatal("expected Detail Cover Hero Morph when opening Detail from a poster card")
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	morphSettled := findUnclipped(t, tt, "Detail Cover Hero Morph")
	assertDIPNear(t, "detail.morph.X", morphSettled.X, 0, 1.0)
	assertDIPNear(t, "detail.morph.Y", morphSettled.Y, 0, 1.0)
	assertDIPNear(t, "detail.morph.W", morphSettled.W, 1200, 1.0)
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back from morph detail: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	// 3. Single-tabbar Library keeps genres inside the unified header Filter pill (no 2nd tab row).
	w.SelectNav(NavAllMedia)
	tt.Frame()
	if _, ok := tt.Find("Library Poster Density Control"); ok {
		t.Fatal("expected Library Poster Density Control to be removed")
	}
	if _, ok := tt.Find("Library Genre Filter Strip"); ok {
		t.Fatal("did not expect second-row Library Genre Filter Strip")
	}
	if err := tt.Click("Library Filter"); err != nil {
		t.Fatalf("open Library Filter dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Crime"); err != nil {
		t.Fatalf("select Crime genre in Library Filter: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Severance") || tt.HasText("Dune: Part Two") {
		t.Fatalf("expected Crime genre filter to isolate Severance, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestRenderCinemaUIVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_RENDER_UI_SNAPSHOTS")
	if outDir == "" {
		t.Skip("set BEEPLAYER_RENDER_UI_SNAPSHOTS=/path/to/dir to render visual PNG snapshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	prevLocale := i18n.Locale()
	i18n.ApplyLocale("zh-Hans")
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	cfg, hist, _, srcs, dls := makeFullFixture(t)
	now := time.Now()

	// Build rich Chinese cinema dataset mirroring both user reference images!
	artMap := map[string]*ui.Bitmap{
		"bd-dune3":  makeGradientBitmap(960, 540, color.RGBA{26, 20, 14, 255}, color.RGBA{218, 168, 92, 255}, color.RGBA{255, 224, 152, 255}),
		"ps-dune3":  makeGradientBitmap(320, 480, color.RGBA{34, 24, 16, 255}, color.RGBA{196, 134, 62, 255}, color.RGBA{252, 211, 128, 255}),
		"bd-scam":   makeGradientBitmap(960, 540, color.RGBA{8, 18, 22, 255}, color.RGBA{28, 66, 72, 255}, color.RGBA{56, 189, 178, 255}),
		"ps-scam":   makeGradientBitmap(320, 480, color.RGBA{10, 26, 30, 255}, color.RGBA{34, 88, 92, 255}, color.RGBA{94, 234, 212, 255}),
		"ps-lucky":  makeGradientBitmap(320, 480, color.RGBA{38, 178, 214, 255}, color.RGBA{16, 118, 168, 255}, color.RGBA{186, 230, 253, 255}),
		"ps-rocky":  makeGradientBitmap(320, 480, color.RGBA{24, 24, 28, 255}, color.RGBA{72, 72, 82, 255}, color.RGBA{244, 244, 245, 255}),
		"ps-name":   makeGradientBitmap(320, 480, color.RGBA{185, 28, 28, 255}, color.RGBA{127, 29, 29, 255}, color.RGBA{248, 113, 113, 255}),
		"ps-spider": makeGradientBitmap(320, 480, color.RGBA{196, 142, 48, 255}, color.RGBA{153, 27, 27, 255}, color.RGBA{253, 224, 71, 255}),
		"ep-1":      makeGradientBitmap(480, 270, color.RGBA{15, 32, 39, 255}, color.RGBA{44, 83, 100, 255}, color.RGBA{94, 234, 212, 255}),
		"ep-2":      makeGradientBitmap(480, 270, color.RGBA{24, 28, 48, 255}, color.RGBA{67, 56, 128, 255}, color.RGBA{167, 139, 250, 255}),
		"ep-3":      makeGradientBitmap(480, 270, color.RGBA{34, 22, 34, 255}, color.RGBA{112, 48, 72, 255}, color.RGBA{244, 114, 182, 255}),
		"ep-4":      makeGradientBitmap(480, 270, color.RGBA{18, 34, 28, 255}, color.RGBA{36, 92, 74, 255}, color.RGBA{52, 211, 153, 255}),
		"cast-1":    makeGradientBitmap(200, 200, color.RGBA{180, 120, 96, 255}, color.RGBA{72, 42, 36, 255}, color.RGBA{252, 211, 178, 255}),
		"cast-2":    makeGradientBitmap(200, 200, color.RGBA{204, 152, 134, 255}, color.RGBA{96, 56, 62, 255}, color.RGBA{255, 226, 214, 255}),
		"cast-3":    makeGradientBitmap(200, 200, color.RGBA{132, 148, 176, 255}, color.RGBA{46, 58, 78, 255}, color.RGBA{226, 232, 240, 255}),
		"cast-4":    makeGradientBitmap(200, 200, color.RGBA{176, 134, 108, 255}, color.RGBA{88, 54, 42, 255}, color.RGBA{248, 218, 192, 255}),
		"cast-5":    makeGradientBitmap(200, 200, color.RGBA{148, 128, 168, 255}, color.RGBA{64, 52, 82, 255}, color.RGBA{233, 213, 255, 255}),
	}

	cards := []MediaCard{
		{
			ID: "m-dune3", Kind: MediaMovie, Title: "沙丘3", OriginalTitle: "Dune: Messiah",
			Overview: "保罗·厄崔迪夺取帝国统治权二十年后，成为冷酷的皇帝。面对旧盟友回归、新威胁浮现与暗中背叛，保罗深陷一场阴谋，并必须直面帝国命运的抉择。",
			Genres:   []string{"科幻", "冒险"}, Status: "Released", Countries: []string{"US"},
			Year: 2026, Rating: 8.0, PosterKey: "ps-dune3", BackdropKey: "bd-dune3",
			Tags: []string{"4K", "DV"}, Unwatched: true, Favorite: true, AddedAt: now.Add(-1 * time.Hour),
			PlayURL: "http://127.0.0.1:9999/dune3.mkv",
		},
		{
			ID: "s-scam", Kind: MediaSeries, Title: "骗世同盟", OriginalTitle: "Os Donos do Jogo",
			Overview: "身无分文又深陷家庭债务的加布里埃尔受够了这样的日子，于是忍不住想和一帮黑客朋友同流合污，靠网络诈骗过上奢华的生活。",
			Genres:   []string{"剧情", "犯罪"}, Status: "Returning Series", Countries: []string{"BR"},
			Year: 2026, Rating: 6.2, PosterKey: "ps-scam", BackdropKey: "bd-scam",
			Tags: []string{"4K", "HDR"}, UnwatchedCount: 6, Favorite: false, AddedAt: now.Add(-2 * time.Hour),
		},
		{
			ID: "m-lucky", Kind: MediaMovie, Title: "超级倒霉日", Year: 2026, Rating: 7.4,
			Genres: []string{"喜剧", "动作"}, Countries: []string{"US"}, PosterKey: "ps-lucky", BackdropKey: "ps-lucky",
			Tags: []string{"4K"}, AddedAt: now.Add(-3 * time.Hour),
		},
		{
			ID: "m-rocky", Kind: MediaMovie, Title: "我演洛奇", Year: 2025, Rating: 7.9,
			Genres: []string{"传记", "剧情"}, Countries: []string{"US"}, PosterKey: "ps-rocky", BackdropKey: "ps-rocky",
			Tags: []string{"HDR"}, AddedAt: now.Add(-4 * time.Hour),
		},
		{
			ID: "m-name", Kind: MediaMovie, Title: "以他人之名", Year: 2026, Rating: 8.1,
			Genres: []string{"悬疑", "惊悚"}, Countries: []string{"FR"}, PosterKey: "ps-name", BackdropKey: "ps-name",
			Tags: []string{"4K", "DV"}, Favorite: true, AddedAt: now.Add(-5 * time.Hour),
		},
		{
			ID: "m-spider", Kind: MediaMovie, Title: "蜘蛛侠：崭新之日", Year: 2026, Rating: 8.5,
			Genres: []string{"动作", "科幻"}, Countries: []string{"US"}, PosterKey: "ps-spider", BackdropKey: "ps-spider",
			Tags: []string{"4K", "DV"}, AddedAt: now.Add(-6 * time.Hour),
		},
	}

	details := map[string]*MediaDetail{
		"m-dune3": {
			MediaCard: cards[0], Overview: cards[0].Overview, Genres: cards[0].Genres,
			Status: "Released", Countries: []string{"US"}, Runtime: 162 * time.Minute,
			CodecSummary: "HEVC 10-bit · TrueHD Atmos", RemotePath: "Movies/Dune.Part.Three.2026.2160p.DV.mkv",
			ExternalIDs: map[string]string{"imdb": "tt1234567"},
			Directors:   []string{"丹尼斯·维伦纽瓦"},
			Cast:        []string{"提莫西·查拉梅", "赞达亚", "弗洛伦丝·皮尤", "安雅·泰勒-乔伊"},
		},
		"s-scam": {
			MediaCard: cards[1], Overview: cards[1].Overview, Genres: cards[1].Genres,
			Status: "Returning Series", Countries: []string{"BR"}, Runtime: 56 * time.Minute,
			SourceKind: SourceSMB, FileSize: 1513975808,
			CodecSummary: "HEVC 10-bit · EAC3 Atmos", RemotePath: "/Torrent/骗世同盟.S01.2026.2160p.WEB-DL/ScamAlliance.S01E01.2026.2160p.WEB-DL.x265.10bit.EAC3.mkv",
			ExternalIDs: map[string]string{"imdb": "tt7654321"},
			Directors:   []string{"海托尔·达利亚"},
			Cast:        []string{"加布里埃尔·莱昂内", "朱莉安娜·帕斯", "奇科·迪亚斯", "梅尔·玛雅"},
			CastMembers: []CastMember{
				{Name: "加布里埃尔·莱昂内", Character: "Gabriel", Role: "cast", ProfileKey: "cast-1"},
				{Name: "朱莉安娜·帕斯", Character: "Helena", Role: "cast", ProfileKey: "cast-2"},
				{Name: "奇科·迪亚斯", Character: "Marco", Role: "cast", ProfileKey: "cast-3"},
				{Name: "梅尔·玛雅", Character: "Sofia", Role: "cast", ProfileKey: "cast-4"},
				{Name: "海托尔·达利亚", Role: "director", ProfileKey: "cast-5"},
			},
			Versions: []MediaVersion{
				{
					ID: "v-4k", Label: "4K HDR REMUX",
					Path:       "/Torrent/骗世同盟.S01.2026.2160p.WEB-DL/ScamAlliance.S01E01.2026.2160p.WEB-DL.x265.10bit.EAC3.mkv",
					SourceKind: SourceSMB, SourceName: "我的 SMB", Size: 1513975808, Duration: 56 * time.Minute,
					Resolution: "2160p", VideoCodec: "x265 10bit", AudioCodec: "EAC3 Atmos",
					PlayURL: "http://127.0.0.1:9999/scam-4k.mkv",
				},
				{
					ID: "v-1080", Label: "1080p WEB-DL",
					Path:       "/Torrent/骗世同盟.S01.2026.1080p.WEB-DL/ScamAlliance.S01E01.1080p.mkv",
					SourceKind: SourceSMB, SourceName: "我的 SMB", Size: 742000000, Duration: 56 * time.Minute,
					Resolution: "1080p", VideoCodec: "H.264", PlayURL: "http://127.0.0.1:9999/scam-1080.mkv",
				},
			},
			Seasons: []Season{
				{
					Number: 1,
					Title:  "第 1 季",
					Episodes: []Episode{
						{ID: "ep-1", SeasonNum: 1, EpisodeNum: 1, Title: "第一桶金", Overview: "深陷债务的加布里埃尔决定孤注一掷。", StillKey: "ep-1", Runtime: 56 * time.Minute, PlayURL: "http://127.0.0.1:9999/ep1.mkv"},
						{ID: "ep-2", SeasonNum: 1, EpisodeNum: 2, Title: "暗网同盟", Overview: "团队迎来关键黑客成员，计划迅速扩张。", StillKey: "ep-2", Runtime: 54 * time.Minute, Progress: 18 * time.Minute, PlayURL: "http://127.0.0.1:9999/ep2.mkv"},
						{ID: "ep-3", SeasonNum: 1, EpisodeNum: 3, Title: "猎人与猎物", Overview: "警方开始追踪异常资金流向。", StillKey: "ep-3", Runtime: 58 * time.Minute, PlayURL: "http://127.0.0.1:9999/ep3.mkv"},
						{ID: "ep-4", SeasonNum: 1, EpisodeNum: 4, Title: "失控的奢华", Overview: "团队内部信任出现裂痕。", StillKey: "ep-4", Runtime: 55 * time.Minute, PlayURL: "http://127.0.0.1:9999/ep4.mkv"},
					},
				},
				{
					Number: 2,
					Title:  "第 2 季",
					Episodes: []Episode{
						{ID: "ep-201", SeasonNum: 2, EpisodeNum: 1, Title: "卷土重来", StillKey: "ep-2", Runtime: 57 * time.Minute, PlayURL: "http://127.0.0.1:9999/ep201.mkv"},
					},
				},
			},
		},
	}

	lib := &stubLibrary{
		cont: []ContinueItem{
			{
				ID: "c-dune3", MediaID: "m-dune3",
				Title: "沙丘3", Subtitle: "电影 · 4K DV",
				URL: "http://127.0.0.1:9999/dune3.mkv", SourceKind: SourceSMB, SourceBadge: "SMB",
				PosterKey: "ps-dune3", BackdropKey: "bd-dune3",
				Position: 48 * time.Minute, Duration: 162 * time.Minute,
				Remaining: 114 * time.Minute, LastPlayedAt: now.Add(-5 * time.Minute),
			},
			{
				ID: "c-scam", MediaID: "s-scam", EpisodeID: "ep-2",
				SeasonNum: 1, EpisodeNum: 2,
				Title: "骗世同盟", Subtitle: "暗网同盟", EpisodeCode: "S01E02",
				URL: "http://127.0.0.1:9999/ep2.mkv", SourceKind: SourceSMB, SourceBadge: "SMB",
				PosterKey: "ps-scam", BackdropKey: "bd-scam",
				Position: 18 * time.Minute, Duration: 54 * time.Minute,
				Remaining: 36 * time.Minute, LastPlayedAt: now.Add(-10 * time.Minute),
			},
			{
				ID: "c-scam-s2e1", MediaID: "s-scam", EpisodeID: "ep-201",
				SeasonNum: 2, EpisodeNum: 1,
				Title: "骗世同盟", Subtitle: "卷土重来", EpisodeCode: "S02E01",
				URL: "http://127.0.0.1:9999/ep201.mkv", SourceKind: SourceSMB, SourceBadge: "SMB",
				PosterKey: "ps-scam", BackdropKey: "bd-scam",
				Position: 12 * time.Minute, Duration: 57 * time.Minute,
				Remaining: 45 * time.Minute, LastPlayedAt: now.Add(-15 * time.Minute),
			},
			{
				ID: "c-name", MediaID: "m-name",
				Title: "以他人之名", Subtitle: "4K DV",
				URL: "http://127.0.0.1:9999/name.mkv", SourceKind: SourceSMB, SourceBadge: "SMB",
				PosterKey: "ps-name", BackdropKey: "ps-name",
				Position: 22 * time.Minute, Duration: 112 * time.Minute,
				Remaining: 90 * time.Minute, LastPlayedAt: now.Add(-20 * time.Minute),
			},
			{
				ID: "c-spider", MediaID: "m-spider",
				Title: "蜘蛛侠：崭新之日", Subtitle: "4K HDR",
				URL: "http://127.0.0.1:9999/spider.mkv", SourceKind: SourceSMB, SourceBadge: "SMB",
				PosterKey: "ps-spider", BackdropKey: "ps-spider",
				Position: 30 * time.Minute, Duration: 138 * time.Minute,
				Remaining: 108 * time.Minute, LastPlayedAt: now.Add(-30 * time.Minute),
			},
			{
				ID: "c-lucky", MediaID: "m-lucky",
				Title: "超级倒霉日", Subtitle: "4K",
				URL: "http://127.0.0.1:9999/lucky.mkv", SourceKind: SourceSMB, SourceBadge: "SMB",
				PosterKey: "ps-lucky", BackdropKey: "ps-lucky",
				Position: 12 * time.Minute, Duration: 102 * time.Minute,
				Remaining: 90 * time.Minute, LastPlayedAt: now.Add(-40 * time.Minute),
			},
		},
		cards:   cards,
		details: details,
	}

	savePNG := func(name string, img *image.RGBA) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		suffix string
		theme  config.Theme
	}{
		{"dark", config.ThemeDark},
		{"light", config.ThemeLight},
	} {
		_ = cfg.Set(config.KeyThemeMaterial, tc.theme)
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
			ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
				b, ok := artMap[key]
				return b, ok
			},
		})
		w.thumbMu.Lock()
		for k, b := range artMap {
			w.posters["art:"+k] = posterCacheEntry{bmp: b}
		}
		w.thumbMu.Unlock()

		tt := ui.NewTester(w.View(), 1280, 820)
		tt.SetDark(tc.theme == config.ThemeDark)
		tt.SetLocale("zh-Hans")
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.Frame()
		tt.Frame()
		savePNG("home_"+tc.suffix+".png", tt.Image())

		// Also inspect Continue Watching when a series episode card is active/expanded.
		w.spotlightIdx.Set(1)
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		tt.Frame()
		savePNG("home_ep_"+tc.suffix+".png", tt.Image())
		w.spotlightIdx.Set(0)
		tt.Advance(450 * time.Millisecond)
		tt.Frame()

		w.OpenDetail("s-scam")
		tt.Advance(600 * time.Millisecond)
		tt.Frame()
		tt.Frame()
		savePNG("detail_"+tc.suffix+".png", tt.Image())

		// Scroll down to inspect 88x88 Cast Portraits ("相关演员") + 3-line File Info Footer.
		w.scrollFor("detail").ScrollTo(0, 420)
		tt.Frame()
		tt.Frame()
		savePNG("detail_cast_"+tc.suffix+".png", tt.Image())
		w.scrollFor("detail").ScrollTo(0, 0)

		w.PopDetail()
		w.SelectNav(NavAllMedia)
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		tt.Frame()
		savePNG("library_"+tc.suffix+".png", tt.Image())

		tt.Close()
	}
}

func TestHomeContinueSpotlightPrefersSeriesOverview(t *testing.T) {
	cfg, _, _, srcs, dls := makeFullFixture(t)
	lib := &stubLibrary{
		cont: []ContinueItem{
			{
				ID:        "s-edgerunners:ep-201",
				MediaID:   "s-edgerunners",
				EpisodeID: "ep-201",
				Title:     "赛博朋克：边缘行者",
				Subtitle:  "Last Chance for a Slow Dance",
				URL:       "http://127.0.0.1:9999/edgerunners-s02e01.mkv",
				Position:  10 * time.Second,
				Duration:  28 * time.Minute,
			},
			{
				ID:        "s-fallback:ep-101",
				MediaID:   "s-fallback",
				EpisodeID: "ep-101",
				Title:     "无剧集简介测试",
				Subtitle:  "Fallback Subtitle",
				URL:       "http://127.0.0.1:9999/fallback-s01e01.mkv",
				Position:  1 * time.Minute,
				Duration:  24 * time.Minute,
			},
		},
		details: map[string]*MediaDetail{
			"s-edgerunners": {
				MediaCard: MediaCard{ID: "s-edgerunners", Kind: MediaSeries, Title: "赛博朋克：边缘行者", Year: 2022, Rating: 8.3},
				Overview:  "在遭遇不幸悲剧之后，大卫·马丁内斯选择成为一名边缘行者。",
				Seasons: []Season{{
					Number: 2,
					Episodes: []Episode{{
						ID:         "ep-201",
						SeasonNum:  2,
						EpisodeNum: 1,
						Title:      "Last Chance for a Slow Dance",
						Overview:   "A former edgerunner slipping into cyberpsychosis.",
					}},
				}},
			},
			"s-fallback": {
				MediaCard: MediaCard{ID: "s-fallback", Kind: MediaSeries, Title: "无剧集简介测试", Year: 2024},
				Overview:  "",
				Seasons: []Season{{
					Number: 1,
					Episodes: []Episode{{
						ID:         "ep-101",
						SeasonNum:  1,
						EpisodeNum: 1,
						Title:      "Pilot",
						Overview:   "单集简介回退内容。",
					}},
				}},
			},
		},
	}

	w := New(WelcomeDeps{Config: cfg, Library: lib, Sources: srcs, Downloads: dls})
	tt := ui.NewTester(w.View(), 1280, 820)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "在遭遇不幸悲剧之后，大卫·马丁内斯选择成为一名边缘行者。") {
		t.Fatalf("expected series overview in Home Continue Spotlight, got texts:\n%s", texts)
	}
	if strings.Contains(texts, "A former edgerunner slipping into cyberpsychosis.") {
		t.Fatalf("expected Home Continue Spotlight not to override series overview with episode overview, got texts:\n%s", texts)
	}

	// Switching to a series without a series overview should still fall back to the episode overview.
	w.spotlightIdx.Set(1)
	tt.Frame()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "单集简介回退内容。") {
		t.Fatalf("expected episode overview fallback when series overview is empty, got texts:\n%s", texts)
	}
}

func TestContinueHeroCardHoverTransitionNoLagOrDrift(t *testing.T) {
	if !spotlightExpandTransition.Width {
		t.Fatal("spotlightExpandTransition.Width must be true")
	}
	if spotlightExpandTransition.Position {
		t.Fatal("spotlightExpandTransition.Position must be false to prevent double-spring sibling drift in horizontal flex rows")
	}
	if spotlightExpandTransition.Animation.Spring.Bounce != 0 {
		t.Fatalf("spotlightExpandTransition.Spring.Bounce = %v, want 0 (critically damped)", spotlightExpandTransition.Animation.Spring.Bounce)
	}
	if spotlightSurfaceTransition.Width || spotlightSurfaceTransition.Size || spotlightSurfaceTransition.Position {
		t.Fatalf("spotlightSurfaceTransition must not animate layout geometry (got Width=%v Size=%v Position=%v)",
			spotlightSurfaceTransition.Width, spotlightSurfaceTransition.Size, spotlightSurfaceTransition.Position)
	}

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	tt := ui.NewTester(w.View(), 1280, 820)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()

	// Trigger hover switch from card 0 ("Continue Severance") to card 1 ("Continue LocalClip.mp4")
	w.spotlightIdx.Set(1)
	for _, step := range []time.Duration{40 * time.Millisecond, 60 * time.Millisecond, 80 * time.Millisecond} {
		tt.Advance(step)
		tt.Frame()

		c0 := findButtonUnclipped(t, tt, "Continue Severance")
		t0 := findUnclipped(t, tt, "Continue Thumb Severance")
		c1 := findButtonUnclipped(t, tt, "Continue LocalClip.mp4")
		t1 := findUnclipped(t, tt, "Continue Thumb LocalClip.mp4")

		// Inner thumb must stay locked to outer card width on every intermediate frame (no double-spring lag).
		assertDIPNear(t, "mid.card0.thumbWidth", t0.W, c0.W, 0.5)
		assertDIPNear(t, "mid.card1.thumbWidth", t1.W, c1.W, 0.5)

		// Adjacent cards must keep exact 14 DIP flex gap without overlap or tearing.
		gap := c1.X - (c0.X + c0.W)
		assertDIPNear(t, "mid.card0_1.gap", gap, 14, 0.5)
	}
}

func TestContinueEpisodeLabelResolutionAndLocalization(t *testing.T) {
	det := &MediaDetail{
		MediaCard: MediaCard{ID: "s-edgerunners", Kind: MediaSeries, Title: "赛博朋克：边缘行者"},
		Seasons: []Season{
			{
				Number: 1,
				Episodes: []Episode{
					{ID: "ep-101", SeasonNum: 1, EpisodeNum: 1, Title: "Let You Down"},
					{ID: "ep-102", SeasonNum: 1, EpisodeNum: 2, Title: "Like A Boy"},
				},
			},
			{
				Number: 2,
				Episodes: []Episode{
					{ID: "ep-201", SeasonNum: 2, EpisodeNum: 1, Title: "Last Chance for a Slow Dance"},
				},
			},
		},
	}

	tt := ui.NewTester(func() { ui.Box() }, 100, 100)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.Frame()

	cases := []struct {
		name      string
		locale    string
		item      ContinueItem
		det       *MediaDetail
		wantLabel string
		wantSub   string
	}{
		{
			name:      "zh-Hans explicit season and episode",
			locale:    "zh-Hans",
			item:      ContinueItem{MediaID: "s-edgerunners", EpisodeID: "ep-102", SeasonNum: 1, EpisodeNum: 2, Subtitle: "Like A Boy"},
			det:       det,
			wantLabel: "第1季 第2集",
			wantSub:   "第1季 第2集 · Like A Boy",
		},
		{
			name:      "zh-Hans lookup via EpisodeID when EpisodeCode empty",
			locale:    "zh-Hans",
			item:      ContinueItem{MediaID: "s-edgerunners", EpisodeID: "ep-201"},
			det:       det,
			wantLabel: "第2季 第1集",
			wantSub:   "第2季 第1集 · Last Chance for a Slow Dance",
		},
		{
			name:      "zh-Hans parsed from EpisodeCode",
			locale:    "zh-Hans",
			item:      ContinueItem{MediaID: "s-sev", EpisodeCode: "S01E04", Subtitle: "The You You Are"},
			wantLabel: "第1季 第4集",
			wantSub:   "第1季 第4集 · The You You Are",
		},
		{
			name:      "en explicit season and episode",
			locale:    "en",
			item:      ContinueItem{MediaID: "s-edgerunners", SeasonNum: 2, EpisodeNum: 1, Subtitle: "S02E01"},
			wantLabel: "S2 E1",
			wantSub:   "S2 E1",
		},
		{
			name:      "zh-Hans special season 0",
			locale:    "zh-Hans",
			item:      ContinueItem{MediaID: "s-sp", SeasonNum: 0, EpisodeNum: 3, Subtitle: "OVA"},
			wantLabel: "特别篇 第3集",
			wantSub:   "特别篇 第3集 · OVA",
		},
		{
			name:      "unindexed local file S02E05",
			locale:    "zh-Hans",
			item:      ContinueItem{Title: "Cyberpunk.Edgerunners.S02E05.1080p.mkv", URL: "/Movies/Cyberpunk.Edgerunners.S02E05.1080p.mkv"},
			wantLabel: "第2季 第5集",
			wantSub:   "第2季 第5集",
		},
		{
			name:      "unindexed Chinese season folder and episode",
			locale:    "zh-Hans",
			item:      ContinueItem{Title: "第03集.mkv", URL: "/NAS/赛博朋克/第1季/第03集.mkv"},
			wantLabel: "第1季 第3集",
			wantSub:   "第1季 第3集",
		},
		{
			name:      "non-episode local video must not falsely match",
			locale:    "zh-Hans",
			item:      ContinueItem{Title: "44分钟技术解析 2026.mp4", URL: "/Videos/44分钟技术解析 2026.mp4"},
			wantLabel: "",
			wantSub:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt.SetLocale(tc.locale)
			gotLabel := continueEpisodeLabel(tc.item, tc.det)
			if gotLabel != tc.wantLabel {
				t.Fatalf("continueEpisodeLabel() = %q, want %q", gotLabel, tc.wantLabel)
			}
			gotSub := continueEpisodeSubtitle(tc.item, tc.det, gotLabel)
			if gotSub != tc.wantSub {
				t.Fatalf("continueEpisodeSubtitle() = %q, want %q", gotSub, tc.wantSub)
			}
		})
	}
}

type stubHistoryMetaLibrary struct {
	*stubLibrary
	meta map[string]HistoryMetadata
}

func (s *stubHistoryMetaLibrary) ResolveHistoryMetadata(urls []string) map[string]HistoryMetadata {
	out := make(map[string]HistoryMetadata, len(urls))
	for _, u := range urls {
		if m, ok := s.meta[u]; ok {
			out[u] = m
		}
	}
	return out
}

func TestMergedContinueItemsEnrichesHistoryAndDedupsLocalPath(t *testing.T) {
	tt := ui.NewTester(func() { ui.Box() }, 100, 100)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")

	rawPath1 := "/Users/demo/Anime/Cyberpunk.Edgerunners.S02E01/Cyberpunk.Edgerunners.S02E01.mkv"
	rawPath2 := "/Users/demo/Anime/Frieren.S01E01/Frieren.S01E01.mkv"
	rawUnindexed := "/Users/demo/Downloads/SomeShow.S02E01/SomeShow.S02E01.mkv"

	now := time.Now()
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatalf("OpenHistoryStore: %v", err)
	}
	for _, e := range []model.HistoryEntry{
		{URL: rawPath1, Name: "Cyberpunk.Edgerunners.S02E01.mkv", Progress: 5 * time.Minute, Duration: 29 * time.Minute, Date: now},
		{URL: rawPath2, Name: "Frieren.S01E01.mkv", Progress: 10 * time.Minute, Duration: 24 * time.Minute, Date: now.Add(-time.Minute)},
		{URL: rawUnindexed, Name: "SomeShow.S02E01.mkv", Progress: 4 * time.Minute, Duration: 24 * time.Minute, Date: now.Add(-2 * time.Minute)},
	} {
		if err := hist.Add(e); err != nil {
			t.Fatalf("hist.Add: %v", err)
		}
	}

	baseLib := &stubLibrary{
		cont: []ContinueItem{
			{
				ID:           "file-frieren-1",
				MediaID:      "series-frieren",
				EpisodeID:    "ep-frieren-1",
				SeasonNum:    1,
				EpisodeNum:   1,
				Title:        "葬送的芙莉莲",
				Subtitle:     "冒险的终点",
				URL:          "beeplayer-file:file-frieren-1",
				LocalPath:    rawPath2,
				Position:     10 * time.Minute,
				Duration:     24 * time.Minute,
				Remaining:    14 * time.Minute,
				LastPlayedAt: now.Add(-time.Minute),
			},
		},
	}
	lib := &stubHistoryMetaLibrary{
		stubLibrary: baseLib,
		meta: map[string]HistoryMetadata{
			rawPath1: {
				MediaID:     "series-cyberpunk",
				EpisodeID:   "ep-cyberpunk-2-1",
				Title:       "赛博浪客",
				Subtitle:    "新的开始",
				SeasonNum:   2,
				EpisodeNum:  1,
				EpisodeCode: "S02E01",
				PosterKey:   "poster-cp",
				BackdropKey: "backdrop-cp",
				SourceID:    "src-local",
				SourceName:  "Anime",
				SourceKind:  SourceLocal,
				PlayURL:     "beeplayer-file:file-cp-2-1",
			},
			rawPath2: {
				MediaID:     "series-frieren",
				EpisodeID:   "ep-frieren-1",
				Title:       "葬送的芙莉莲",
				Subtitle:    "冒险的终点",
				SeasonNum:   1,
				EpisodeNum:  1,
				EpisodeCode: "S01E01",
				PlayURL:     "beeplayer-file:file-frieren-1",
			},
		},
	}

	w := &WelcomeWindow{deps: WelcomeDeps{
		History: hist,
		Library: lib,
	}}
	items := w.mergedContinueItems()
	if len(items) != 3 {
		t.Fatalf("mergedContinueItems() len = %d, want 3 (deduped Frieren): %+v", len(items), items)
	}

	// Item 0: Cyberpunk enriched from history with scraped metadata and source name badge.
	if items[0].MediaID != "series-cyberpunk" || items[0].Title != "赛博浪客" || items[0].Subtitle != "新的开始" ||
		items[0].BackdropKey != "backdrop-cp" || items[0].URL != "beeplayer-file:file-cp-2-1" ||
		continueSourceBadge(items[0]) != "Anime" {
		t.Fatalf("enriched history item = %+v, badge = %q", items[0], continueSourceBadge(items[0]))
	}
	epLabel := continueEpisodeLabel(items[0], nil)
	if sub := continueEpisodeSubtitle(items[0], nil, epLabel); sub != "第2季 第1集 · 新的开始" {
		t.Fatalf("enriched continueEpisodeSubtitle = %q, want %q", sub, "第2季 第1集 · 新的开始")
	}

	// Item 2: Unindexed local episode should keep "本地" badge and NOT append parent dir name after episode label.
	if gotBadge := continueSourceBadge(items[2]); gotBadge != "本地" {
		t.Fatalf("unindexed continueSourceBadge = %q, want %q", gotBadge, "本地")
	}
	unindexedLabel := continueEpisodeLabel(items[2], nil)
	if sub := continueEpisodeSubtitle(items[2], nil, unindexedLabel); sub != "第2季 第1集" {
		t.Fatalf("unindexed continueEpisodeSubtitle = %q, want %q", sub, "第2季 第1集")
	}

	// recentDisplayInfo enriches Recents cards with scraped title & episode subtitle.
	rTitle, rSub, rPlay := recentDisplayInfo(
		model.HistoryEntry{URL: rawPath1, Name: "Cyberpunk.Edgerunners.S02E01.mkv"},
		lib.meta[rawPath1],
	)
	if rTitle != "赛博浪客" || rSub != "第2季 第1集 · 新的开始" || rPlay != "beeplayer-file:file-cp-2-1" {
		t.Fatalf("recentDisplayInfo(scraped) = (%q, %q, %q)", rTitle, rSub, rPlay)
	}
}

func TestDetailSeasonSwitchUpdatesMetadataCastAndArtwork(t *testing.T) {
	cfg, _, _, srcs, dls := makeFullFixture(t)
	lib := &stubLibrary{
		details: map[string]*MediaDetail{
			"s-edge": {
				MediaCard: MediaCard{
					ID:          "s-edge",
					Kind:        MediaSeries,
					Title:       "赛博朋克：边缘行者",
					Year:        2022,
					Rating:      8.3,
					Ratings:     []MediaRating{{Source: "bangumi", Value: 8.3, Scale: 10}},
					PosterKey:   "s1-poster",
					BackdropKey: "s1-backdrop",
				},
				Overview:  "大卫·马丁内斯在夜之城成为边缘行者。",
				Genres:    []string{"科幻", "战斗"},
				Runtime:   26 * time.Minute,
				Directors: []string{"今石洋之"},
				CastMembers: []CastMember{
					{Name: "KENN", Character: "大卫", Role: "cast"},
				},
				Seasons: []Season{
					{
						Number:       1,
						DisplayTitle: "赛博朋克：边缘行者",
						Year:         2022,
						Overview:     "大卫·马丁内斯在夜之城成为边缘行者。",
						PosterKey:    "s1-poster",
						Rating:       8.3,
						Ratings:      []MediaRating{{Source: "bangumi", Value: 8.3, Scale: 10}},
						Runtime:      26 * time.Minute,
						Directors:    []string{"今石洋之"},
						CastMembers:  []CastMember{{Name: "KENN", Character: "大卫", Role: "cast"}},
						Episodes: []Episode{
							{ID: "ep-101", SeasonNum: 1, EpisodeNum: 1, Title: "让你失望", StillKey: "s1e1-still", RemotePath: "S01/Edgerunners.S01E01.mkv", PlayURL: "play://s1e1"},
						},
					},
					{
						Number:       2,
						DisplayTitle: "赛博朋克：边缘行者 2",
						Year:         2026,
						Overview:     "昔日的传奇微克与流浪者D在夜之城展开新故事。",
						PosterKey:    "s2-poster",
						Rating:       5.4,
						Ratings:      []MediaRating{{Source: "bangumi", Value: 5.4, Scale: 10}},
						Runtime:      28 * time.Minute,
						Directors:    []string{"五十嵐海"},
						CastMembers:  []CastMember{{Name: "利根健太朗", Character: "Weak Kingsley", Role: "cast"}, {Name: "内山昂輝", Character: "D", Role: "cast"}},
						Episodes: []Episode{
							{ID: "ep-201", SeasonNum: 2, EpisodeNum: 1, Title: "最后一支慢舞", StillKey: "s2e1-still", RemotePath: "S02/Edgerunners.S02E01.mkv", PlayURL: "play://s2e1"},
						},
					},
				},
			},
		},
	}

	var played []string
	w := New(WelcomeDeps{
		Config:    cfg,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayURL: func(raw string) { played = append(played, raw) },
		},
	})
	tt := ui.NewTester(w.View(), 1280, 900)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	w.OpenDetail("s-edge")
	tt.Frame()
	tt.Frame()

	// Season 1 initially active: verify S1 metadata, cast, file footer, and backdrop.
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"赛博朋克：边缘行者", "2022", "8.3", "大卫·马丁内斯", "KENN", "Edgerunners.S01E01.mkv"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("Season 1 missing %q in detail view:\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "赛博朋克：边缘行者 2") || strings.Contains(texts, "利根健太朗") {
		t.Fatalf("Season 1 unexpectedly rendered Season 2 metadata:\n%s", texts)
	}
	v1, _ := effectiveDetailForSeason(lib.details["s-edge"], 1)
	if v1.BackdropKey != "s1-backdrop" || v1.PosterKey != "s1-poster" {
		t.Fatalf("Season 1 artwork = (%q, %q), want (s1-backdrop, s1-poster)", v1.BackdropKey, v1.PosterKey)
	}

	// Switch to Season 2 tab: hero title, year, rating, overview, runtime, cast, file footer, Play CTA, and artwork must all update!
	if err := tt.Click("第 2 季"); err != nil {
		t.Fatalf("click 第 2 季 tab: %v", err)
	}
	tt.Frame()
	tt.Frame()

	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"赛博朋克：边缘行者 2", "2026", "5.4", "28分钟", "微克与流浪者D", "利根健太朗", "内山昂輝", "最后一支慢舞", "Edgerunners.S02E01.mkv"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("Season 2 missing %q after switching season:\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "大卫·马丁内斯") || strings.Contains(texts, "KENN") {
		t.Fatalf("Season 2 still rendered Season 1 metadata:\n%s", texts)
	}
	v2, s2 := effectiveDetailForSeason(lib.details["s-edge"], 2)
	if v2.PosterKey != "s2-poster" || v2.BackdropKey != "" {
		t.Fatalf("Season 2 artwork = (%q, %q), want (\"\", s2-poster)", v2.BackdropKey, v2.PosterKey)
	}
	w.playDetailMediaForSeason(v2, s2)
	if len(played) != 1 || played[0] != "play://s2e1" {
		t.Fatalf("Season 2 Play CTA played %v, want [play://s2e1]", played)
	}

	// Switch back to Season 1: all info must revert cleanly.
	if err := tt.Click("第 1 季"); err != nil {
		t.Fatalf("click 第 1 季 tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "大卫·马丁内斯") || !strings.Contains(texts, "KENN") || strings.Contains(texts, "赛博朋克：边缘行者 2") {
		t.Fatalf("Switching back to Season 1 did not restore Season 1 metadata:\n%s", texts)
	}
}
