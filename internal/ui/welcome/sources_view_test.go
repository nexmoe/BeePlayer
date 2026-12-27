package welcome

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestSourcesViewEmptyGuideAndPluginCard(t *testing.T) {
	cfg, _, _, _, _ := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)

	var openedSettings []string
	var openedURLs []string

	w := New(WelcomeDeps{
		Config: cfg,
		Actions: WelcomeActions{
			OpenSettingsWindow: func(pageID string) { openedSettings = append(openedSettings, pageID) },
			OpenExternalURL:    func(rawURL string) { openedURLs = append(openedURLs, rawURL) },
		},
		PluginSourceSchemas: func() []PluginSourceSchema {
			return []PluginSourceSchema{
				{
					PluginID: "org.community.alist",
					Label:    "Alist Cloud",
					Fields: []PluginSourceField{
						{Key: "endpoint", Label: "Endpoint", Type: "url", Default: "https://alist.local"},
					},
				},
			}
		},
	})
	w.SelectNav(NavSources)

	tt := ui.NewTester(w.View(), 1160, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Empty intro aligns with standard Welcome content rail.
	intro := findUnclipped(t, tt, "Sources Page Intro")
	wantX := SidebarRailWidth + studio.ContentPadX
	assertDIPNear(t, "sources.intro.X", intro.X, wantX, 0.5)

	for _, lbl := range []string{
		"Welcome Sources Hub",
		"Sources Page Intro",
		"Sources Quick Connect Grid",
		"Quick Connect emby",
		"Quick Connect nfs",
		"Sources Plugin Ecosystem",
		"Installed Source Plugins Grid",
		"Sources Plugin Capabilities",
	} {
		if _, ok := tt.Find(lbl); !ok {
			t.Fatalf("expected %q in empty Sources view", lbl)
		}
	}

	// Clicking a Quick Connect tile opens Add Source modal pre-selected to that protocol.
	if err := tt.Click("Quick Connect s3"); err != nil {
		t.Fatalf("click Quick Connect s3: %v", err)
	}
	tt.Frame()
	if !w.sourceModalOpen.Peek() {
		t.Fatal("expected Add Source modal to open after clicking Quick Connect s3")
	}
	if got := w.sourceForm.kind.Peek(); got != string(SourceS3) {
		t.Fatalf("sourceForm.kind = %q, want %q", got, SourceS3)
	}
	w.closeSourceModal()
	tt.Frame()

	// Clicking an installed plugin chip opens Add Source modal pre-selected to that plugin.
	if err := tt.Click("Plugin Source Provider org.community.alist"); err != nil {
		t.Fatalf("click installed plugin provider: %v", err)
	}
	tt.Frame()
	if !w.sourceModalOpen.Peek() {
		t.Fatal("expected Add Source modal to open for installed plugin source")
	}
	if got := w.sourceForm.kind.Peek(); got != string(SourcePlugin) {
		t.Fatalf("sourceForm.kind = %q, want %q", got, SourcePlugin)
	}
	if got := w.sourceForm.pluginID.Peek(); got != "org.community.alist" {
		t.Fatalf("sourceForm.pluginID = %q, want %q", got, "org.community.alist")
	}
	w.closeSourceModal()
	tt.Frame()

	// Plugin management and dev docs buttons route cleanly.
	if err := tt.Click(i18n.T("welcome.sources.managePluginsBtn")); err != nil {
		t.Fatalf("click manage plugins: %v", err)
	}
	tt.Frame()
	if !slices.Equal(openedSettings, []string{"plugin"}) {
		t.Fatalf("OpenSettingsWindow calls = %v, want [plugin]", openedSettings)
	}

	if err := tt.Click(i18n.T("welcome.sources.pluginBannerDocsBtn")); err != nil {
		t.Fatalf("click plugin docs: %v", err)
	}
	tt.Frame()
	if !slices.Equal(openedURLs, []string{welcomeSourcePluginDocsURL}) {
		t.Fatalf("OpenExternalURL calls = %v, want [%s]", openedURLs, welcomeSourcePluginDocsURL)
	}
}

func TestSourcesViewConnectedGrid(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

	srcs.mu.Lock()
	srcs.sources = append(srcs.sources, SourceItem{
		ID:         "src-scan",
		Name:       "Cloud R2 Movies",
		Kind:       SourceS3,
		Endpoint:   "https://r2.example.com/movies",
		Status:     SourceScanning,
		ItemCount:  12,
		LastScanAt: time.Now(),
		ScanProgress: &ScanProgressView{
			Phase:       "scraping",
			ScrapeDone:  4,
			ScrapeTotal: 10,
		},
	})
	srcs.mu.Unlock()

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.SelectNav(NavSources)

	tt := ui.NewTester(w.View(), 1160, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	if _, ok := tt.Find("Sources Page Intro"); ok {
		t.Fatal("did not expect empty page intro when sources are configured")
	}
	if _, ok := tt.Find("Sources Connected Grid"); !ok {
		t.Fatal("expected Sources Connected Grid")
	}
	if _, ok := tt.Find("Source Card Progress src-scan"); !ok {
		t.Fatal("expected live scan progress bar on scanning source card")
	}
	if _, ok := tt.Find("Sources Plugin Ecosystem"); !ok {
		t.Fatal("expected Sources Plugin Ecosystem card")
	}
}
