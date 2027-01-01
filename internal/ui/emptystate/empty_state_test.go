package emptystate

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestFillHeightCentersBelowScrollContent(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(Viewport(s.Of(), func() {
			ui.Box().Style(s.Height(60))
			Render(Config{Label: "Empty", Title: "Nothing here", FillHeight: true})
		}))
	}, 360, 600)
	t.Cleanup(tt.Close)
	empty, ok := tt.Find("Empty")
	if !ok || math.Abs(float64(empty.Y-60)) > 1 || math.Abs(float64(empty.H-540)) > 1 {
		t.Fatalf("empty state should fill the viewport below controls, got %+v", empty)
	}
}

func TestActionsWrapAndStayClickable(t *testing.T) {
	clicked := false
	tt := ui.NewTester(func() {
		Render(Config{
			Title: "No matching media",
			Actions: []Action{
				{Label: "Search all media", Primary: true},
				{Label: "Reset filters", OnClick: func() { clicked = true }},
				{Label: "Clear search"},
			},
		})
	}, 240, 400)
	t.Cleanup(tt.Close)

	first, ok := tt.Find("Search all media")
	if !ok {
		t.Fatal("primary action is missing")
	}
	last, ok := tt.Find("Clear search")
	if !ok || last.Y <= first.Y || last.X < 0 || last.X+last.W > 240 {
		t.Fatalf("actions should wrap inside the viewport, first=%+v, last=%+v", first, last)
	}
	if err := tt.Click("Reset filters"); err != nil {
		t.Fatal(err)
	}
	if !clicked {
		t.Fatal("wrapped action did not receive the click")
	}
}

func TestIllustrationsAdaptToLightMode(t *testing.T) {
	for name, svg := range map[string]*ui.SVG{
		"media":    MediaIllustration(),
		"search":   SearchIllustration(),
		"history":  HistoryIllustration(),
		"plugins":  PluginsIllustration(),
		"folder":   FolderIllustration(),
		"download": DownloadIllustration(),
	} {
		light := resolveIllustration(svg, true)
		if light == nil || light == svg {
			t.Fatalf("%s illustration should resolve to a dedicated light-mode SVG", name)
		}
		if dark := resolveIllustration(svg, false); dark != svg {
			t.Fatalf("%s dark illustration should return the base SVG", name)
		}
	}

	lightRaw := lightModeIllustrationSVG(transferBase + `</g></svg>`)
	for _, darkToken := range []string{"#0A0A0B", "#18191D", "#23252A", "#234576", "#5393FF"} {
		if strings.Contains(lightRaw, darkToken) {
			t.Fatalf("light-mode SVG still contains dark token %s", darkToken)
		}
	}
}

func TestInlineCompactCardHasGenerousVerticalPadding(t *testing.T) {
	light := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Background(s.Hex("#F5F5F5"))).Children(func() {
			Render(Config{
				Label:        "Inline Card Empty",
				Illustration: FolderIllustration(),
				Title:        "No enabled sources yet",
				Description:  "Connect local folders, cloud storage, or NAS shares.",
				Compact:      true,
				Colors: func() Colors {
					if light.Get() {
						return Colors{Title: s.Hex("#0A0A0A"), Description: s.Hex("#737373"), Light: true}
					}
					return Colors{Title: s.Hex("#FAFAFA"), Description: s.Hex("#A1A1A1"), Light: false}
				},
				Actions: []Action{
					{Label: "Add Source", Primary: true},
					{Label: "Learn More"},
				},
			})
		})
	}, 640, 480)
	t.Cleanup(tt.Close)
	tt.Frame()

	card, ok := tt.Find("Inline Card Empty")
	if !ok {
		t.Fatal("missing inline card empty state")
	}
	btn, ok := tt.Find("Add Source")
	if !ok {
		t.Fatal("missing Add Source button")
	}
	bottomPad := (card.Y + card.H) - (btn.Y + btn.H)
	if bottomPad < 30 {
		t.Fatalf("inline card bottom padding too cramped: got %.1fpx, want >= 30px (card=%+v, btn=%+v)", bottomPad, card, btn)
	}

	// Switching theme dynamically should stay reactive-clean.
	light.Set(false)
	tt.Frame()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned signal writes: %v", ow)
	}
}

func TestEmptyStateVisualGallery(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_EMPTY_GALLERY_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_EMPTY_GALLERY_DIR to export empty-state screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}

	save := func(name string, w, h float32, dark bool, view func()) {
		t.Helper()
		tt := ui.NewTesterWith(view, w, h, ui.TesterOptions{Dark: dark})
		t.Cleanup(tt.Close)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	lightPalette := func() Colors { return Colors{Title: s.Hex("#0A0A0A"), Description: s.Hex("#737373"), Light: true} }
	darkPalette := func() Colors { return Colors{Title: s.Hex("#FAFAFA"), Description: s.Hex("#A1A1A1"), Light: false} }

	// 1. Sources empty card (Light & Dark)
	for _, tc := range []struct {
		name    string
		dark    bool
		bg      s.Color
		cardBg  s.Color
		palette func() Colors
	}{
		{"sources_card_light.png", false, s.Hex("#FFFFFF"), s.Hex("#F5F5F5"), lightPalette},
		{"sources_card_dark.png", true, s.Hex("#0A0A0A"), s.Hex("#171717"), darkPalette},
	} {
		tc := tc
		save(tc.name, 900, 360, tc.dark, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tc.bg), s.Padding(28)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Radius(14), s.Overflow(s.Clip), s.Background(tc.cardBg)).Children(func() {
					Render(Config{
						Illustration: FolderIllustration(),
						Title:        "暂无已启用的片源",
						Description:  "连接本地文件夹、云存储、NAS、媒体服务器或片源插件，自动构建统一海报墙。",
						Compact:      true,
						Colors:       tc.palette,
						Actions: []Action{
							{Label: "添加片源", Primary: true},
						},
					})
				})
			})
		})
	}

	// 2. Home Quick Open Card (Light & Dark)
	for _, tc := range []struct {
		name    string
		dark    bool
		bg      s.Color
		cardBg  s.Color
		palette func() Colors
	}{
		{"home_quickopen_light.png", false, s.Hex("#FFFFFF"), s.Hex("#F5F5F5"), lightPalette},
		{"home_quickopen_dark.png", true, s.Hex("#0A0A0A"), s.Hex("#171717"), darkPalette},
	} {
		tc := tc
		save(tc.name, 1100, 360, tc.dark, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tc.bg), s.Padding(28)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Radius(14), s.Overflow(s.Clip), s.Background(tc.cardBg), s.Position(s.Relative)).Children(func() {
					Render(Config{
						Illustration: MediaIllustration(),
						Title:        "打开视频，或添加你的片源",
						Description:  "拖放视频文件到窗口即可直接播放",
						Compact:      true,
						Colors:       tc.palette,
						Actions: []Action{
							{Label: "打开文件…", Primary: true},
							{Label: "添加片源…"},
						},
					})
				})
			})
		})
	}

	// 3. All 6 illustrations grid in Light Mode
	save("all_illustrations_light.png", 760, 440, false, func() {
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#FFFFFF")), s.Padding(20),
			s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(16),
		).Children(func() {
			items := []struct {
				title string
				svg   *ui.SVG
			}{
				{"Media", MediaIllustration()},
				{"Search", SearchIllustration()},
				{"History", HistoryIllustration()},
				{"Plugins", PluginsIllustration()},
				{"Folder", FolderIllustration()},
				{"Download", DownloadIllustration()},
			}
			for _, it := range items {
				it := it
				ui.Column().Style(s.Radius(14), s.Background(s.Hex("#F5F5F5")), s.Overflow(s.Clip)).Children(func() {
					Render(Config{
						Illustration: it.svg,
						Title:        it.title,
						Compact:      true,
						Colors:       lightPalette,
					})
				})
			}
		})
	})
}
