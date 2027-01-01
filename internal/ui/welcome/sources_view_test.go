package welcome

import (
	"errors"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestLibraryAddSourceOpensSourcesPage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		emptyCard bool
		kinds     func() []SourceKind
	}{
		{"user opens Sources from the Library toolbar without providers", false, nil},
		{"user opens Sources from the empty Library without providers", true, nil},
		{"user returns to the Sources overview from the Library toolbar after browsing providers", false, testBuiltinSourceKinds},
		{"user returns to the Sources overview from the empty Library after browsing providers", true, testBuiltinSourceKinds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an empty Library with an Add Source button in the toolbar and the empty card.
			w := New(WelcomeDeps{BuiltinSourceKinds: tc.kinds})
			tt := ui.NewTester(w.View(), 1080, 720)
			t.Cleanup(tt.Close)
			tt.Frame()
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			if tc.kinds != nil {
				// Leave Sources scrolled to the available providers.
				click("Sources")
				click("Add Source")
			}
			click("Library")
			card := findUnclipped(t, tt, "Library Empty Card")

			// When the user clicks the chosen Add Source button.
			controls := tt.AccessAll()
			idx := slices.IndexFunc(controls, func(button ui.AccessInfo) bool {
				return button.Role == ui.RoleButton && button.Name == "Add Source" &&
					!button.Offscreen && card.Contains(button.Bounds.Center()) == tc.emptyCard
			})
			if idx < 0 {
				t.Fatal("Add Source button missing")
			}
			tt.ClickAt(controls[idx].Bounds.Center())
			tt.Frame()

			// Then the Sources overview is visible without a settings detour or a configuration sheet.
			hub := findUnclipped(t, tt, "Welcome Sources Hub")
			intro := findUnclipped(t, tt, "Sources Page Intro")
			if !hub.Contains(intro.Center()) {
				t.Fatalf("Sources overview was scrolled out of view: intro=%v hub=%v", intro, hub)
			}
			if _, open := tt.Find("Add Source Sheet"); open {
				t.Fatal("a source form opened before the user chose a provider")
			}
			if tc.kinds == nil {
				// With no providers, settings are available from the Sources page itself.
				click("Add Source")
				if _, ok := tt.Find("Welcome Settings Page"); !ok {
					t.Fatal("could not reach settings to install a source provider")
				}
			}
		})
	}
}

func TestSourcesViewEmptyGuideAndPluginCard(t *testing.T) {
	cfg, _, _, _, _ := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)

	var openedSettings []string
	var openedURLs []string

	entries := sourceplugin.Store().StoreCatalog()
	w := New(WelcomeDeps{
		BuiltinSourceKinds: testBuiltinSourceKinds,
		SourcePluginIcon: func(kind SourceKind, id string) image.Image {
			if id == "" {
				id = "io.beeplayer.source." + string(kind)
			}
			for _, entry := range entries {
				if entry.ID == id {
					return entry.IconImage()
				}
			}
			return nil
		},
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
					Category: "cloud",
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
		"Sources Connected Section",
		"Sources Connected Grid",
		"Section Header Enabled Sources",
		"Section Count Enabled Sources",
		"Sources Page Intro",
		"Source Choices Grid protocol",
		"Source Choices Grid media-server",
		"Source Choices Grid cloud",
		"Quick Connect emby",
		"Quick Connect nfs",
		"Sources Plugin Ecosystem",
		"Sources Plugin Capabilities",
	} {
		if _, ok := tt.Find(lbl); !ok {
			t.Fatalf("expected %q in empty Sources view", lbl)
		}
	}

	for _, kind := range []string{"emby", "jellyfin", "plex", "fnos"} {
		card, _ := tt.Find("Quick Connect " + kind)
		icon, ok := tt.Find("Plugin Icon Quick Connect " + kind)
		if !ok || !card.Contains(icon.Center()) || icon.W != 32 || icon.H != 32 {
			t.Fatalf("missing App Store icon for %s: card=%v icon=%v", kind, card, icon)
		}
	}

	if !tt.HasText("0") || !tt.HasText("No enabled sources yet") {
		t.Fatalf("expected the enabled list to show zero sources and onboarding, texts=%v", tt.Texts())
	}
	for card, group := range map[string]string{
		"Quick Connect nfs": "protocol", "Quick Connect emby": "media-server", "Quick Connect fnos": "media-server",
		"Quick Connect s3": "cloud", "Plugin Source Provider org.community.alist": "cloud",
	} {
		bounds, found := tt.Find(card)
		grid, hasGrid := tt.Find("Source Choices Grid " + group)
		if !found || !hasGrid || !grid.Contains(bounds.Center()) {
			t.Fatalf("%s is outside %s: card=%+v grid=%+v", card, group, bounds, grid)
		}
	}
	list := findUnclipped(t, tt, "Sources Connected Grid")
	quickConnect := findUnclipped(t, tt, "Source Choices Grid protocol")
	if list.Y+list.H > quickConnect.Y {
		t.Errorf("enabled sources should appear above quick connect, list=%+v, quick connect=%+v", list, quickConnect)
	}
	if err := tt.Click("Add Source"); err != nil {
		t.Fatalf("click Add Source in enabled list: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() || w.selectedNav.Peek() != NavSources {
		t.Fatal("expected Add Source to reveal the source cards")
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
	if tt.HasText(i18n.T("welcome.sourceForm.smbShare")) || !tt.HasText(i18n.T("welcome.sourceForm.s3Endpoint")) {
		t.Fatal("expected the selected source form fields")
	}
	if _, ok := tt.Find("Source Type SMB"); ok {
		t.Fatal("the add dialog still contains a protocol selector")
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

func TestSourcesPluginGuideOpensAgent(t *testing.T) {
	prevLocale := i18n.Locale()
	i18n.ApplyLocale(i18n.LangEnglish)
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	t.Run("desktop sends the guide prompt in a new conversation", func(t *testing.T) {
		resetBigScreenPlatform(t)
		request := make(chan string, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), welcomeSourcePluginDocsURL) {
				select {
				case request <- string(body):
				default:
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Which source would you like to connect?\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}))
		t.Cleanup(server.Close)
		w, _, svc := newAgentSetupBrowser(t, "darwin")
		if err := svc.SaveProvider(t.Context(), harness.ProviderConfig{
			ID: "test", Name: "Test", Kind: harness.ProviderBYOK, PresetID: "openai-chat", ModelID: "test-model", BaseURL: server.URL, Enabled: true,
		}, "test-key"); err != nil {
			t.Fatal(err)
		}
		previous, err := svc.CreateThread(t.Context(), "beeplayer:home", "Existing conversation")
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Store.SaveDraft(t.Context(), previous.ID, "Unfinished question"); err != nil {
			t.Fatal(err)
		}
		w.SelectNav(NavSources)
		tt := ui.NewTester(w.View(), 1160, 900)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		if err := tt.Click(i18n.T("welcome.sources.pluginBannerAskAgentBtn")); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if !w.homeAgentOpen() || w.CurrentNav() != NavSources {
			t.Fatal("expected the Agent to open over Sources")
		}
		select {
		case body := <-request:
			if !strings.Contains(body, "BeePlayer source plugin") {
				t.Fatal("model request did not include the plugin development question")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("model did not receive the plugin development question")
		}
		threads, err := svc.ListThreads(t.Context(), "beeplayer:home")
		if err != nil || len(threads) != 2 || svc.Store.LoadDraft(t.Context(), previous.ID) != "Unfinished question" {
			t.Fatalf("expected a new conversation and the original draft, threads=%v, err=%v", threads, err)
		}
	})

	t.Run("TV opens setup and keeps the prompt as a draft", func(t *testing.T) {
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w, _, svc := newAgentSetupBrowser(t, "linux")
		w.SelectNav(NavSources)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		if !w.focusTVControl("plugins:ask-agent") {
			t.Fatal("could not focus the plugin guide action")
		}
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true, Device: gamepad.DeviceRemote}) {
			t.Fatal("plugin guide action did not handle remote confirmation")
		}
		tt.Advance(time.Second)
		if !w.homeAgentOpen() || !tt.HasText(i18n.T("sidebar.agent.chatSetupDesc")) {
			t.Fatal("expected Agent setup without a provider")
		}
		threads, err := svc.ListThreads(t.Context(), "beeplayer:home")
		if err != nil || len(threads) != 1 {
			t.Fatalf("expected one new conversation, threads=%v, err=%v", threads, err)
		}
		want := i18n.Tf("welcome.sources.pluginDevPrompt", map[string]any{"guide": welcomeSourcePluginDocsURL})
		waitForCondition(t, tt, "saved plugin development draft", func() bool {
			return svc.Store.LoadDraft(t.Context(), threads[0].ID) == want
		})
		assertReactiveClean(t, tt)
	})
}

func TestSourcesViewConnectedGrid(t *testing.T) {
	// user manages connected sources without refresh buttons.
	// Given both idle and scanning sources.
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
	// When the user opens Sources.
	w.SelectNav(NavSources)

	tt := ui.NewTester(w.View(), 1160, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Then search and Add Source remain available without bulk or per-row refresh buttons.
	findUnclipped(t, tt, "Search Sources")
	findUnclipped(t, tt, "Add Source")
	for _, label := range []string{"Rescan All", "Refresh Scan Cloudflare R2", "Refresh Scan Home NAS"} {
		if _, ok := tt.Find(label); ok {
			t.Errorf("unexpected refresh button %q in Sources", label)
		}
	}
	if _, ok := tt.Find("Sources Page Intro"); ok {
		t.Fatal("did not expect empty page intro when sources are configured")
	}
	gridRect, ok := tt.Find("Sources Connected Grid")
	if !ok {
		t.Fatal("expected Sources Connected Grid")
	}
	row1, ok := tt.Find("Source Row src-r2")
	if !ok {
		t.Fatal("expected Source Row src-r2")
	}
	row2, ok := tt.Find("Source Row src-nas")
	if !ok {
		t.Fatal("expected Source Row src-nas")
	}
	assertDIPNear(t, "source row 1 width", row1.W, gridRect.W, 1.0)
	assertDIPNear(t, "source row 2 width", row2.W, gridRect.W, 1.0)
	assertDIPNear(t, "source row X alignment", row1.X, row2.X, 1.0)
	if row1.Y < gridRect.Y-1 || row2.Y+row2.H > gridRect.Y+gridRect.H+1 {
		t.Fatalf("expected source rows inside unified card %+v, got row1=%+v row2=%+v", gridRect, row1, row2)
	}
	rowGap := row2.Y - (row1.Y + row1.H)
	if rowGap < 0 || rowGap > 2.5 {
		t.Fatalf("expected hairline divider between rows inside unified card, got gap=%.1f (row1=%+v row2=%+v)", rowGap, row1, row2)
	}
	status1, ok := tt.Find("Source Status src-r2")
	if !ok {
		t.Fatal("expected Source Status src-r2")
	}
	assertDIPNear(t, "source status vertical center", status1.Y+status1.H/2, row1.Y+row1.H/2, 2.0)
	if _, ok := tt.Find("Source Card Progress src-scan"); !ok {
		t.Fatal("expected live scan progress bar on scanning source card")
	}
	if _, ok := tt.Find("Sources Plugin Ecosystem"); !ok {
		t.Fatal("expected Sources Plugin Ecosystem card")
	}
}

func TestSourcesViewIndependentSectionsAndSpacing(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)

	w := New(WelcomeDeps{
		BuiltinSourceKinds: testBuiltinSourceKinds,
		Config:             cfg,
		History:            hist,
		Library:            lib,
		Sources:            srcs,
		Downloads:          dls,
		PluginSourceSchemas: func() []PluginSourceSchema {
			return []PluginSourceSchema{
				{
					PluginID: "org.community.alist",
					Label:    "Alist Cloud",
				},
			}
		},
	})
	w.SelectNav(NavSources)

	tt := ui.NewTester(w.View(), 1160, 1400)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	secNames := []string{
		"Sources Connected Section",
		"Source Choices protocol",
		"Source Choices media-server",
		"Source Choices cloud",
		"Source Choices plugin",
		"Sources Plugin Guide Section",
	}
	rects := make([]ui.Rect, len(secNames))
	for i, name := range secNames {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("expected section %q to be rendered", name)
		}
		if r.H <= 0 {
			t.Fatalf("section %q has non-positive height %.1f", name, r.H)
		}
		rects[i] = r
	}

	for i := 1; i < len(rects); i++ {
		gap := rects[i].Y - (rects[i-1].Y + rects[i-1].H)
		assertDIPNear(t, secNames[i-1]+" -> "+secNames[i]+" gap", gap, sourcesSectionGap, 1.0)
	}
}

func TestSourcesViewCRUDAndSearchFilter(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)

	srcs.mu.Lock()
	srcs.sources = append(srcs.sources, SourceItem{
		ID:        "src-err",
		Name:      "Broken WebDAV",
		Kind:      SourceWebDAV,
		Endpoint:  "https://broken.example.com/dav",
		Status:    SourceError,
		LastError: "connection refused",
		Config: SourceConfig{
			Name: "Broken WebDAV",
			Kind: SourceWebDAV,
			URL:  "https://broken.example.com/dav",
		},
	})
	srcs.mu.Unlock()

	w := New(WelcomeDeps{
		BuiltinSourceKinds: testBuiltinSourceKinds,
		Config:             cfg,
		History:            hist,
		Library:            lib,
		Sources:            srcs,
		Downloads:          dls,
	})
	w.SelectNav(NavSources)

	tt := ui.NewTester(w.View(), 1160, 1000)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// 1. Header Left has brand lettering aligned to content rail with no category tabs; Header Right has Search Sources
	letterRect := findUnclipped(t, tt, "BeePlayer Brand Lettering")
	assertDIPNear(t, "sources.headerLettering.X", letterRect.X, SidebarRailWidth+studio.ContentPadX, 1.0)
	if _, exists := tt.Find("Sources Category Tabs"); exists {
		t.Fatal("did not expect deprecated Sources Category Tabs in Sources Header")
	}
	if _, ok := tt.Find("Search Sources"); !ok {
		t.Fatal("expected Search Sources input in Sources Header")
	}
	if _, exists := tt.Find("Search Welcome"); exists {
		t.Fatal("did not expect global Search Welcome input on Sources Hub")
	}
	w.sourcesSearchQuery.Set("r2")
	tt.Frame()
	if _, ok := tt.Find("Source Row src-r2"); !ok {
		t.Fatal("expected Cloudflare R2 source card when searching 'r2'")
	}
	if _, ok := tt.Find("Source Row src-nas"); ok {
		t.Fatal("did not expect NAS source card when searching 'r2'")
	}

	// Empty filter result + Clear Filters recovery
	w.sourcesSearchQuery.Set("no-such-source-xyz")
	tt.Frame()
	if _, ok := tt.Find("Sources Filtered Empty"); !ok {
		t.Fatal("expected Sources Filtered Empty state card")
	}
	if _, ok := tt.Find("Sources Connected Grid"); !ok {
		t.Fatal("expected the enabled sources list to stay visible after filtering")
	}
	if err := tt.Click("Clear Source Filters"); err != nil {
		t.Fatalf("click Clear Source Filters: %v", err)
	}
	tt.Frame()
	if got := w.sourcesSearchQuery.Peek(); got != "" {
		t.Fatalf("sourcesSearchQuery after clear = %q, want empty", got)
	}
	if _, ok := tt.Find("Source Row src-err"); !ok {
		t.Fatal("expected Broken WebDAV in unfiltered sources list")
	}
	if _, ok := tt.Find("Source Row src-r2"); !ok {
		t.Fatal("expected online Cloudflare R2 in unfiltered sources list")
	}

	// 2. Update: click Edit on a source card, verify source settings, save in place on NavSources
	if err := tt.Click(i18n.T("welcome.sources.editBtn") + " Cloudflare R2"); err != nil {
		t.Fatalf("click Edit Cloudflare R2: %v", err)
	}
	tt.Frame()
	if !w.sourceModalOpen.Peek() {
		t.Fatal("expected Edit Source modal to open")
	}
	if _, ok := tt.Find("Source Type ReadOnly"); ok {
		t.Fatal("the edit dialog still contains a protocol badge")
	}
	if _, ok := tt.Find("Modal Remove Source"); !ok {
		t.Fatal("expected Remove button in Edit Source modal footer")
	}
	w.sourceForm.name.Set("Cloudflare R2 Studio")
	tt.Frame()
	if err := tt.Click(i18n.T("welcome.sourceForm.save")); err != nil {
		t.Fatalf("click Save Source: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatalf("expected Edit Source modal to close after save, err=%q", w.sourceForm.errMsg.Peek())
	}
	if got := w.selectedNav.Peek(); got != NavSources {
		t.Fatalf("expected editing from Sources Hub to stay on NavSources, got %q", got)
	}
	if _, ok := tt.Find("Cloudflare R2 Studio"); !ok {
		t.Fatal("expected updated source title 'Cloudflare R2 Studio' in Sources Hub")
	}

	// 3. Delete via card action + safe confirmation dialog (cancel then confirm)
	if err := tt.Click(i18n.T("welcome.sources.removeBtn") + " Broken WebDAV"); err != nil {
		t.Fatalf("click Remove Broken WebDAV: %v", err)
	}
	tt.Frame()
	if !w.deleteSourceOpen.Peek() {
		t.Fatal("expected Delete Source confirmation dialog to open")
	}
	if _, ok := tt.Find("Delete Source Dialog"); !ok {
		t.Fatal("expected Delete Source Dialog element")
	}
	// Cancel keeps the source intact
	if err := tt.Click(i18n.T("common.cancel")); err != nil {
		t.Fatalf("click Cancel on delete dialog: %v", err)
	}
	tt.Frame()
	if w.deleteSourceOpen.Peek() {
		t.Fatal("expected Delete Source dialog to close on Cancel")
	}
	if _, ok := tt.Find("Source Row src-err"); !ok {
		t.Fatal("expected Broken WebDAV to remain after cancelling delete")
	}

	// Re-open and confirm deletion
	if err := tt.Click(i18n.T("welcome.sources.removeBtn") + " Broken WebDAV"); err != nil {
		t.Fatalf("re-click Remove Broken WebDAV: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Confirm Remove Source"); err != nil {
		t.Fatalf("click Confirm Remove Source: %v", err)
	}
	waitUntilWelcome(t, tt, func() bool { return !w.deleteSourceOpen.Peek() }, "Delete Source dialog closes after confirm")
	if _, ok := tt.Find("Source Row src-err"); ok {
		t.Fatal("expected Broken WebDAV to be removed after confirmation")
	}

	// 4. Delete from inside Edit Source modal footer
	if err := tt.Click(i18n.T("welcome.sources.editBtn") + " Cloudflare R2 Studio"); err != nil {
		t.Fatalf("click Edit Cloudflare R2 Studio: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Modal Remove Source"); err != nil {
		t.Fatalf("click Modal Remove Source: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatal("expected Edit modal to close when transitioning to delete dialog")
	}
	if !w.deleteSourceOpen.Peek() {
		t.Fatal("expected Delete Source dialog to open from Edit modal")
	}
	if err := tt.Click("Confirm Remove Source"); err != nil {
		t.Fatalf("confirm delete from Edit modal: %v", err)
	}
	waitUntilWelcome(t, tt, func() bool { return !w.deleteSourceOpen.Peek() }, "Delete Source dialog closes after confirm from edit modal")
	if _, ok := tt.Find("Source Row src-r2"); ok {
		t.Fatal("expected Cloudflare R2 Studio to be removed")
	}

	// 5. Create via Quick Connect tile
	if err := tt.Click("Quick Connect webdav"); err != nil {
		t.Fatalf("click Quick Connect webdav: %v", err)
	}
	tt.Frame()
	w.sourceForm.name.Set("Office WebDAV")
	w.sourceForm.url.Set("https://office.local/dav")
	tt.Frame()
	if err := tt.Click(i18n.T("welcome.sourceForm.save")); err != nil {
		t.Fatalf("save new WebDAV source: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatalf("expected Add Source modal to close, err=%q", w.sourceForm.errMsg.Peek())
	}
	if len(srcs.added) != 1 || srcs.added[0].Name != "Office WebDAV" || srcs.added[0].Kind != SourceWebDAV {
		t.Fatalf("unexpected added sources: %+v", srcs.added)
	}
	if got := w.CurrentNav(); got != NavAllMedia {
		t.Fatalf("navigation after creating a source = %q, want %q", got, NavAllMedia)
	}
	assertReactiveClean(t, tt)
}

type failingRemoveSources struct {
	*stubSources
	removeErr error
}

func (f *failingRemoveSources) RemoveSource(id string) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	return f.stubSources.RemoveSource(id)
}

func TestSourcesViewBrowserDeleteConfirmAndErrorSurfacing(t *testing.T) {
	cfg, hist, lib, baseSrcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

	srcs := &failingRemoveSources{
		stubSources: baseSrcs,
		removeErr:   errors.New("source scan is in progress"),
	}
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.OpenSource("src-r2")

	tt := ui.NewTester(w.View(), 1160, 900)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Open browser overflow menu -> Remove opens confirmation dialog
	if err := tt.Click("Source Actions"); err != nil {
		t.Fatalf("click Source Actions: %v", err)
	}
	tt.Frame()
	if err := tt.Click(i18n.T("welcome.sources.removeBtn")); err != nil {
		t.Fatalf("click Remove in browser menu: %v", err)
	}
	tt.Frame()
	if !w.deleteSourceOpen.Peek() {
		t.Fatal("expected Delete Source dialog from browser menu")
	}

	// Failing RemoveSource keeps dialog open and surfaces error message
	if err := tt.Click("Confirm Remove Source"); err != nil {
		t.Fatalf("click Confirm Remove Source (failing): %v", err)
	}
	waitUntilWelcome(t, tt, func() bool { return !w.deleteSourceBusy.Peek() && w.deleteSourceErr.Peek() != "" }, "delete source error surfaced")
	if !w.deleteSourceOpen.Peek() {
		t.Fatal("expected Delete Source dialog to stay open when RemoveSource fails")
	}
	if got := w.deleteSourceErr.Peek(); got != "source scan is in progress" {
		t.Fatalf("deleteSourceErr = %q, want %q", got, "source scan is in progress")
	}

	// Clear error and confirm again -> deletes and returns to NavSources
	srcs.removeErr = nil
	if err := tt.Click("Confirm Remove Source"); err != nil {
		t.Fatalf("click Confirm Remove Source (succeeding): %v", err)
	}
	waitUntilWelcome(t, tt, func() bool { return !w.deleteSourceOpen.Peek() }, "Delete Source dialog closes after retry")
	if got := w.selectedNav.Peek(); got != NavSources {
		t.Fatalf("selectedNav after deleting active browsed source = %q, want %q", got, NavSources)
	}
	if _, ok := tt.Find("Source Row src-r2"); ok {
		t.Fatal("expected src-r2 to be removed from Sources Hub")
	}
	assertReactiveClean(t, tt)
}

type blockingRemoveSources struct {
	*stubSources
	started chan struct{}
	release chan struct{}
	calls   int
}

func (b *blockingRemoveSources) RemoveSource(id string) error {
	b.calls++
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-b.release
	return b.stubSources.RemoveSource(id)
}

func TestSourcesViewDeleteSourceAsyncNonBlocking(t *testing.T) {
	cfg, hist, lib, baseSrcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

	srcs := &blockingRemoveSources{
		stubSources: baseSrcs,
		started:     make(chan struct{}, 1),
		release:     make(chan struct{}),
	}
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

	if err := tt.Click(i18n.T("welcome.sources.removeBtn") + " Cloudflare R2"); err != nil {
		t.Fatalf("click Remove Cloudflare R2: %v", err)
	}
	tt.Frame()

	// Confirming returns immediately without blocking the UI thread while RemoveSource runs.
	if err := tt.Click("Confirm Remove Source"); err != nil {
		t.Fatalf("click Confirm Remove Source: %v", err)
	}
	<-srcs.started
	tt.Frame()
	if !w.deleteSourceBusy.Peek() || !w.deleteSourceOpen.Peek() {
		t.Fatalf("expected dialog open and busy while RemoveSource is running: open=%v busy=%v", w.deleteSourceOpen.Peek(), w.deleteSourceBusy.Peek())
	}
	// Closing or re-confirming while busy is ignored.
	w.closeDeleteSourceDialog()
	w.confirmDeleteSource()
	if !w.deleteSourceOpen.Peek() || srcs.calls != 1 {
		t.Fatalf("expected busy dialog to ignore cancel/duplicate confirm: open=%v calls=%d", w.deleteSourceOpen.Peek(), srcs.calls)
	}

	close(srcs.release)
	waitUntilWelcome(t, tt, func() bool { return !w.deleteSourceOpen.Peek() && !w.deleteSourceBusy.Peek() }, "async delete completes")
	if _, ok := tt.Find("Source Row src-r2"); ok {
		t.Fatal("expected Cloudflare R2 to be removed after async delete completes")
	}
	assertReactiveClean(t, tt)
}

func TestIndeterminateBarSpanContinuity(t *testing.T) {
	const w float32 = 240
	var prevX0, prevX1 float32
	var maxSpan float32
	for i := 0; i <= 100; i++ {
		u := float32(i) / 100
		x0, x1 := indeterminateBarSpan(u, w)
		if x0 < -1e-4 || x1 > w+1e-4 || x0 > x1+1e-4 {
			t.Fatalf("u=%.2f: out of bounds span [%.3f, %.3f] for width %.1f", u, x0, x1, w)
		}
		if i > 0 && (x0 < prevX0-1e-4 || x1 < prevX1-1e-4) {
			t.Fatalf("u=%.2f: non-monotonic span [%.3f, %.3f] after [%.3f, %.3f]", u, x0, x1, prevX0, prevX1)
		}
		if span := x1 - x0; span > maxSpan {
			maxSpan = span
		}
		prevX0, prevX1 = x0, x1
	}
	if maxSpan < w*0.30 || maxSpan > w*0.55 {
		t.Fatalf("peak indeterminate span = %.1f (%.1f%%), want 30%%..55%%", maxSpan, maxSpan/w*100)
	}
}

func countRectPixelDiffs(a, b image.Image, r ui.Rect) int {
	if a == nil || b == nil {
		return 0
	}
	ba := a.Bounds()
	x0 := max(ba.Min.X, int(r.X))
	y0 := max(ba.Min.Y, int(r.Y))
	x1 := min(ba.Max.X, int(r.X+r.W)+1)
	y1 := min(ba.Max.Y, int(r.Y+r.H)+1)
	diffs := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a.At(x, y) != b.At(x, y) {
				diffs++
			}
		}
	}
	return diffs
}

func TestScanProgressAnimationZeroLayoutAndZeroSourcesRemakes(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	srcs.sources[1].ItemCount = 24958
	srcs.sources[1].ScanProgress = &ScanProgressView{
		Phase:   "scanning",
		Visited: 3077,
		Updated: 3077,
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.SelectNav(NavSources)

	tt := ui.NewTester(w.View(), 1160, 760)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Open the header scan progress popover so pill bar, popover bar, and source card bar all animate together.
	if err := tt.Click("Header Scan Progress Pill"); err != nil {
		t.Fatalf("click Header Scan Progress Pill: %v", err)
	}
	tt.Advance(350 * time.Millisecond)

	pillBar, ok := tt.Find("Header Scan Progress Pill Bar")
	if !ok {
		t.Fatal("expected Header Scan Progress Pill Bar")
	}
	popBar, ok := tt.Find("Header Scan Progress Popover Bar")
	if !ok {
		t.Fatal("expected Header Scan Progress Popover Bar")
	}

	// 1. Stepping 20 animation frames must perform zero layout, restyle, bindings, or remakes.
	img0 := tt.Image()
	stBefore := tt.Stats()
	remakesBefore := len(tt.Remakes())
	for range 20 {
		tt.Advance(16 * time.Millisecond)
	}
	stAfter := tt.Stats()
	img1 := tt.Image()

	if d := stAfter.Restyled - stBefore.Restyled; d != 0 {
		t.Fatalf("expected 0 restyles across 20 scan animation frames, got %d", d)
	}
	if d := stAfter.Measured - stBefore.Measured; d != 0 {
		t.Fatalf("expected 0 layout measures across 20 scan animation frames, got %d", d)
	}
	if d := stAfter.Arranged - stBefore.Arranged; d != 0 {
		t.Fatalf("expected 0 layout arranges across 20 scan animation frames, got %d", d)
	}
	if d := stAfter.Bindings - stBefore.Bindings; d != 0 {
		t.Fatalf("expected 0 reactive bindings across 20 scan animation frames, got %d", d)
	}
	if d := stAfter.Made - stBefore.Made; d != 0 {
		t.Fatalf("expected 0 nodes made across 20 scan animation frames, got %d", d)
	}
	if d := len(tt.Remakes()) - remakesBefore; d != 0 {
		t.Fatalf("expected 0 view remakes across 20 scan animation frames, got %d", d)
	}
	if diff := countRectPixelDiffs(img0, img1, pillBar); diff == 0 {
		t.Fatalf("expected Header Scan Progress Pill Bar pixels to animate in %+v", pillBar)
	}
	if diff := countRectPixelDiffs(img0, img1, popBar); diff == 0 {
		t.Fatalf("expected Header Scan Progress Popover Bar pixels to animate in %+v", popBar)
	}

	// 2. Periodic 500ms scan progress refreshes must update leaf text without remaking the Sources view.
	remakesBeforeRefresh := len(tt.Remakes())
	for _, step := range []struct {
		visited int
		items   int
	}{
		{3142, 25023},
		{3210, 25091},
	} {
		srcs.mu.Lock()
		srcs.sources[1].ScanProgress = &ScanProgressView{
			Phase:   "scanning",
			Visited: step.visited,
			Updated: step.visited,
		}
		srcs.sources[1].ItemCount = step.items
		srcs.mu.Unlock()
		w.Refresh()
		tt.Frame()
	}
	if d := len(tt.Remakes()) - remakesBeforeRefresh; d != 0 {
		t.Fatalf("expected 0 Sources view remakes across scan progress ticks, got %d: %v", d, tt.Remakes()[remakesBeforeRefresh:])
	}
	if !tt.HasText("3210") {
		t.Fatalf("expected updated scan badge count 3210, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestSourcesViewRevalidatesRestoredOnDemandSource(t *testing.T) {
	src := &hangSources{}
	lib := &stubLibrary{}
	w := New(WelcomeDeps{Library: lib, Sources: src})
	t.Cleanup(w.Close)
	if w.hasConfiguredSources() {
		t.Fatal("expected a cold start")
	}
	item := SourceItem{ID: "catalog-only", Name: "On-demand", Kind: SourcePlugin, Status: SourceOnline, ScanDisabled: true}
	// The source registry was populated before the window had a listener.
	src.sources = []SourceItem{item}
	tt := ui.NewTester(w.View(), 1060, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	if !w.hasConfiguredSources() {
		t.Fatal("pre-mount empty snapshot survived startup")
	}
	// Exercise a late registry change without a scan or index update.
	src.sources = append(src.sources, SourceItem{ID: "late-online", Name: "Second", Kind: SourcePlugin, Status: SourceOnline, ScanDisabled: true})
	before := src.reads.Load()
	w.SelectNav(NavSources)
	tt.Frame()
	for _, id := range []string{item.ID, "late-online"} {
		if _, ok := tt.Find("Source Row " + id); !ok {
			t.Fatalf("missing online subscription %s: %v", id, tt.Texts())
		}
	}
	if _, ok := tt.Find("Sources Page Intro"); ok || src.reads.Load() != before+1 {
		t.Fatal("incorrect empty state or repeated provider reads")
	}
	assertReactiveClean(t, tt)
}

func testBuiltinSourceKinds() []SourceKind {
	return []SourceKind{SourceLocal, SourceS3, SourceSMB, SourceWebDAV, SourceNFS, SourceSFTP, SourceFTP, SourceJellyfin, SourceEmby, SourcePlex, SourceFnOS}
}

func TestSourcesViewShowsStoreMediaServerCards(t *testing.T) {
	var plexEnabled atomic.Bool
	var settingsPage string
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	manager, err := plugin.DiscoverManager(t.TempDir(), plugin.InstanceOptions{}, sourceplugin.NativeSources(cfg, t.TempDir())...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	w := New(WelcomeDeps{
		BuiltinSourceKinds: func() []SourceKind {
			kinds := []SourceKind{SourceLocal}
			if plexEnabled.Load() {
				kinds = append(kinds, SourcePlex)
			}
			return kinds
		},
		StoreSourceKinds: func() []SourceKind { return []SourceKind{SourceEmby, SourcePlex} },
		Actions:          WelcomeActions{OpenSettingsWindow: func(page string) { settingsPage = page }},
	})
	host := settings.New(settings.SettingsDeps{
		Plugins: manager, PluginStore: sourceplugin.Store(),
		OnPluginsChanged: func() {
			installed := manager.Plugin("io.beeplayer.source.plex")
			plexEnabled.Store(installed != nil && installed.Available())
			w.RefreshPluginLayout()
		},
	})
	t.Cleanup(host.Close)
	w.SetSettingsHost(host)
	w.SelectNav(NavSources)
	view := ui.NewTester(w.View(), 1160, 900)
	t.Cleanup(view.Close)
	view.Frame()

	for _, kind := range []string{"emby", "plex"} {
		card, found := view.Find("Store Source " + kind)
		badge, tagged := view.Find("Store Badge " + kind)
		group, hasGroup := view.Find("Source Choices Grid media-server")
		if !found || !tagged || !hasGroup || !card.Contains(badge.Center()) || !group.Contains(card.Center()) {
			t.Fatalf("expected a tagged %s card in Media Servers", kind)
		}
	}
	if err := view.Click("Store Source plex"); err != nil {
		t.Fatal(err)
	}
	if settingsPage != "" || w.selectedNav.Peek() != NavSources || w.sourceModalOpen.Peek() {
		t.Fatal("opening a store plugin should leave the Sources page in place")
	}
	if _, ok := view.Find("Plugin Dialog"); !ok {
		t.Fatal("expected a store card to open the plugin dialog")
	}
	wait := func(predicate func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !predicate() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
			view.Frame()
		}
		if !predicate() {
			t.Fatalf("plugin dialog did not update: %v", view.Texts())
		}
	}
	wait(func() bool { return view.HasText("Connect your library") })
	if err := view.Click("Install Plex"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return plexEnabled.Load() && w.sourceModalOpen.Peek() })
	if w.sourceForm.kind.Peek() != string(SourcePlex) {
		t.Fatal("expected installation to open the Plex connection form")
	}
	view.Advance(200 * time.Millisecond)
	if _, found := view.Find("Plugin Dialog"); found {
		t.Fatal("expected the plugin dialog to close when the connection form opens")
	}
	w.closeSourceModal()
	view.Advance(200 * time.Millisecond)
	if _, found := view.Find("Store Source plex"); found {
		t.Fatal("the enabled provider left a duplicate storefront card")
	}
	if err := view.Click("Quick Connect plex"); err != nil {
		t.Fatal(err)
	}
	if !w.sourceModalOpen.Peek() || w.sourceForm.kind.Peek() != string(SourcePlex) {
		t.Fatal("expected the enabled card to open the Plex connection form")
	}

	w.closeSourceModal()
	if err := manager.Uninstall("io.beeplayer.source.plex"); err != nil {
		t.Fatal(err)
	}
	plexEnabled.Store(false)
	host.Plugins().RefreshInstalled()
	w.RefreshPluginLayout()
	view.Advance(200 * time.Millisecond)
	if err := view.Click("Store Source plex"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Install Plex"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return plexEnabled.Load() && w.sourceModalOpen.Peek() })
	if w.sourceForm.kind.Peek() != string(SourcePlex) {
		t.Fatal("expected reinstalling to open the Plex connection form")
	}
}

func TestSourcePluginCardTracksRegisteredProviders(t *testing.T) {
	const id = "org.example.catalog"
	const providerCard = "Plugin Source Provider " + id
	schema := PluginSourceSchema{PluginID: id, ProviderKey: "catalog", Label: "Test Catalog",
		Fields: []PluginSourceField{{Key: "endpoint", Label: "Catalog Address", Type: "text"}}}
	var registered atomic.Bool
	w := New(WelcomeDeps{
		BuiltinSourceKinds: testBuiltinSourceKinds,
		PluginSourceSchemas: func() []PluginSourceSchema {
			if registered.Load() {
				return []PluginSourceSchema{schema}
			}
			return nil
		},
	})
	w.SelectNav(NavSources)
	tt := ui.NewTester(w.View(), 1160, 960)
	t.Cleanup(tt.Close)
	tt.Frame()
	if _, ok := tt.Find(providerCard); ok {
		t.Fatal("a card appeared without a registered provider")
	}

	registered.Store(true)
	w.RefreshPluginLayout()
	tt.Frame()
	if err := tt.Click(providerCard); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Catalog Address") || w.sourceForm.pluginID.Peek() != id || w.sourceForm.providerKey.Peek() != "catalog" {
		t.Fatal("the card did not open its registered source configuration")
	}

	w.closeSourceModal()
	registered.Store(false)
	w.RefreshPluginLayout()
	tt.Frame()
	if _, ok := tt.Find(providerCard); ok {
		t.Fatal("a card remained after the provider was removed")
	}
}
