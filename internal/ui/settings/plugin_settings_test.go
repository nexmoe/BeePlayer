package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func writeTestPluginBundle(t *testing.T, pluginsDir, dirName string, manifest map[string]any, files map[string]string) {
	t.Helper()
	bundleDir := filepath.Join(pluginsDir, dirName)
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := manifest["beeplayerApiVersion"]; !ok {
		manifest["beeplayerApiVersion"] = 1
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "Info.json"), rawManifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := files["index.js"]; !ok {
		if err := os.WriteFile(filepath.Join(bundleDir, "index.js"), []byte("// noop\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for rel, content := range files {
		full := filepath.Join(bundleDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestV4PluginPreferencesAndHelpPageSheet(t *testing.T) {
	pluginsDir := t.TempDir()
	writeTestPluginBundle(t, pluginsDir, "example.plugin.prefs-demo.beeplugin", map[string]any{
		"name":            "Prefs Demo",
		"identifier":      "example.plugin.prefs-demo",
		"version":         "1.0.0",
		"author":          map[string]any{"name": "Demo"},
		"entry":           "index.js",
		"preferencesPage": "prefs.html",
		"helpPage":        "docs/help.html",
		"permissions":     []string{"preferences", "show-osd"},
		"preferenceDefaults": map[string]any{
			"autoPlay": true,
			"endpoint": "https://default.example",
		},
	}, map[string]string{
		"prefs.html":     `<!doctype html><html><head><title>Prefs</title></head><body><h1>Plugin Prefs</h1></body></html>`,
		"docs/help.html": `<!doctype html><html><head><title>Help</title></head><body><h1>Plugin Help</h1></body></html>`,
	})

	writeTestPluginBundle(t, pluginsDir, "example.plugin.webhelp.beeplugin", map[string]any{
		"name":        "Web Help Plugin",
		"identifier":  "example.plugin.webhelp",
		"version":     "1.0.0",
		"author":      map[string]any{"name": "Demo"},
		"entry":       "index.js",
		"helpPage":    "https://example.com/plugin-help",
		"permissions": []string{"console"},
	}, nil)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	cfg, _ := config.OpenStore("")
	surfacePool := pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{})

	var openedMu sync.Mutex
	var openedPages []string
	w := New(SettingsDeps{
		Config:                cfg,
		Plugins:               mgr,
		PluginsDir:            pluginsDir,
		PluginSurfaces:        surfacePool,
		SavePluginPreferences: mgr.SetPagePreferences,
		OnOpenPluginPage: func(pluginID, pagePath string) {
			openedMu.Lock()
			openedPages = append(openedPages, pluginID+":"+pagePath)
			openedMu.Unlock()
		},
	})
	w.SelectPage(PagePlugin)
	w.Plugins().storeFilter.Set(pluginFilterInstalled)

	tt := ui.NewTester(w.View(), 940, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Open plugin preferences embedded sheet.
	openInstalledPluginDetails(t, tt, "Prefs Demo")
	if err := tt.Click("Preferences Prefs Demo"); err != nil {
		t.Fatalf("click Preferences Prefs Demo: %v", err)
	}
	tt.Frame()

	if !w.Plugins().pageSheetOpen.Peek() {
		t.Fatal("expected pageSheetOpen=true after clicking Preferences")
	}
	host := w.Plugins().pageSheetHost.Peek()
	if host == nil {
		t.Fatal("expected non-nil WebViewSurfaceHost for preferencesPage")
	}
	st := host.State()
	if st.PluginID != "example.plugin.prefs-demo" || st.Asset != "prefs.html" {
		t.Fatalf("unexpected surface host state: %+v", st)
	}
	preload := host.PreloadScript()
	if !strings.Contains(preload, "ENABLE_PREFS = true") || !strings.Contains(preload, "window.beeplayer.preferences") {
		t.Fatalf("expected EnablePreferences preload bridge, got %s", preload)
	}
	rendered := host.RenderedHTML()
	if !strings.Contains(rendered, "--bp-canvas") || !strings.Contains(rendered, "--bp-brand") || !strings.Contains(rendered, "Content-Security-Policy") {
		t.Fatalf("expected Kubai CSS tokens and CSP in RenderedHTML: %s", rendered)
	}

	// Simulate window.beeplayer.preferences.set & sync over the surface HTTP endpoint.
	setReq := httptest.NewRequest(http.MethodPost, "/.beeplayer-message", bytes.NewBufferString(`{"name":"__bp_pref_set","data":{"key":"autoPlay","value":false}}`))
	setRec := httptest.NewRecorder()
	host.ServeHTTP(setRec, setReq)
	if setRec.Code != http.StatusNoContent {
		t.Fatalf("__bp_pref_set status = %d, want 204", setRec.Code)
	}
	if err := mgr.SetPreference(st.PluginID, "endpoint", "https://updated.example"); err != nil {
		t.Fatal(err)
	}
	syncReq := httptest.NewRequest(http.MethodPost, "/.beeplayer-message", bytes.NewBufferString(`{"name":"__bp_pref_sync","data":{}}`))
	syncRec := httptest.NewRecorder()
	host.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusNoContent {
		t.Fatalf("__bp_pref_sync status = %d, want 204", syncRec.Code)
	}

	rawPrefs, err := os.ReadFile(filepath.Join(pluginsDir, ".preferences", "example.plugin.prefs-demo.json"))
	if err != nil {
		t.Fatalf("expected .preferences/example.plugin.prefs-demo.json written on sync: %v", err)
	}
	var saved map[string]any
	if err := json.Unmarshal(rawPrefs, &saved); err != nil {
		t.Fatal(err)
	}
	if saved["autoPlay"] != false {
		t.Fatalf("saved autoPlay = %v, want false", saved["autoPlay"])
	}
	if saved["endpoint"] != "https://updated.example" {
		t.Fatalf("saving the custom page overwrote another setting: %v", saved["endpoint"])
	}

	// Close the embedded sheet.
	if err := tt.Click("Close Plugin Page"); err != nil {
		t.Fatalf("click Close Plugin Page: %v", err)
	}
	tt.Frame()
	if w.Plugins().pageSheetOpen.Peek() {
		t.Fatal("expected pageSheetOpen=false after Close")
	}

	// 2. Open local helpPage inside embedded WebViewSurfaceHost sheet.
	openInstalledPluginDetails(t, tt, "Prefs Demo")
	if err := tt.Click("Help Prefs Demo"); err != nil {
		t.Fatalf("click Help Prefs Demo: %v", err)
	}
	tt.Frame()
	helpHost := w.Plugins().pageSheetHost.Peek()
	if helpHost == nil || helpHost.State().Asset != "docs/help.html" {
		t.Fatalf("expected help host with docs/help.html, got %v", helpHost)
	}
	if strings.Contains(helpHost.PreloadScript(), "ENABLE_PREFS = true") {
		t.Fatal("helpPage should not enable beeplayer.preferences bridge")
	}
	if err := tt.Click("Close Plugin Page"); err != nil {
		t.Fatalf("close help sheet: %v", err)
	}
	tt.Frame()

	// 3. Open HTTPS helpPage externally.
	openInstalledPluginDetails(t, tt, "Web Help Plugin")
	if err := tt.Click("Help Web Help Plugin"); err != nil {
		t.Fatalf("click Help Web Help Plugin: %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.OpenedURLs(), "https://example.com/plugin-help") {
		t.Fatalf("expected https://example.com/plugin-help in OpenedURLs, got %v", tt.OpenedURLs())
	}

	openedMu.Lock()
	gotOpened := slices.Clone(openedPages)
	openedMu.Unlock()
	for _, want := range []string{
		"example.plugin.prefs-demo:prefs.html",
		"example.plugin.prefs-demo:docs/help.html",
		"example.plugin.webhelp:https://example.com/plugin-help",
	} {
		if !slices.Contains(gotOpened, want) {
			t.Errorf("OnOpenPluginPage missing %q, got %v", want, gotOpened)
		}
	}

	assertReactiveClean(t, tt)
}

func TestV4SettingsSchemaCompileSearchAndBinding(t *testing.T) {
	pluginsDir := t.TempDir()
	writeTestPluginBundle(t, pluginsDir, "org.bee.schema.beeplugin", map[string]any{
		"name":                "Schema Plugin",
		"identifier":          "org.bee.schema",
		"version":             "2.0.0",
		"beeplayerApiVersion": 2,
		"author":              map[string]any{"name": "Bee"},
		"entry":               "index.js",
		"permissions":         []string{"preferences", "secrets", "ui-slots"},
		"settingsSchema": map[string]any{
			"page": map[string]any{
				"id":    "schema-demo",
				"title": "Schema Demo",
				"icon":  "plugins",
				"group": "Plugin Extensions",
			},
			"sections": []any{
				map[string]any{
					"id":    "general",
					"title": "Schema Controls",
					"items": []any{
						map[string]any{"key": "enabledFlag", "type": "toggle", "title": "Enable Schema Feature", "description": "Toggle plugin feature", "default": false, "keywords": []string{"magic-toggle"}},
						map[string]any{"key": "opacity", "type": "slider", "title": "Overlay Opacity", "min": 0, "max": 100, "step": 5, "default": 50},
						map[string]any{"key": "quality", "type": "select", "title": "Stream Quality", "default": "auto", "options": []any{
							map[string]any{"value": "auto", "label": "Automatic"},
							map[string]any{"value": "high", "label": "High 4K"},
						}},
						map[string]any{"key": "nickname", "type": "input", "title": "Display Handle", "placeholder": "@user", "default": ""},
						map[string]any{"type": "note", "title": "Find your profile ID", "description": "Copy the ID from your profile address.", "linkUrl": "https://example.com/mine/", "linkLabel": "Open profile"},
						map[string]any{"key": "apiToken", "type": "secret", "title": "Plugin API Secret", "placeholder": "token"},
						map[string]any{"key": "retryLimit", "type": "number", "title": "Retry Limit", "min": 1, "max": 10, "step": 1, "default": 3},
						map[string]any{"key": "cacheDir", "type": "path", "title": "Plugin Cache Folder", "default": "/tmp/cache"},
						map[string]any{"key": "syncNow", "type": "button", "title": "Trigger Plugin Sync", "action": "syncNow"},
						map[string]any{"key": "accentColor", "type": "color", "title": "Accent Tint", "default": "#5393FF"},
					},
				},
			},
		},
	}, nil)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.PrepareInstalled("org.bee.schema"); err != nil {
		t.Fatal(err)
	}

	cfg, _ := config.OpenStore("")
	secrets := config.NewMemorySecretsStore()
	var actions []pluginui.ActionEvent
	var actMu sync.Mutex

	w := New(SettingsDeps{
		Config:     cfg,
		Secrets:    secrets,
		Plugins:    mgr,
		PluginsDir: pluginsDir,
		OnPluginAction: func(ev pluginui.ActionEvent) {
			actMu.Lock()
			actions = append(actions, ev)
			actMu.Unlock()
		},
	})

	// Compiled page must appear in w.Pages() and SearchIndex.
	foundPage := false
	for _, p := range w.Pages() {
		if p.ID == "schema-demo" && p.Title == "Schema Demo" {
			foundPage = true
		}
	}
	if !foundPage {
		t.Fatalf("expected compiled settingsSchema page 'schema-demo' in Pages()")
	}

	hits := w.Search("magic-toggle")
	if len(hits) == 0 || hits[0].PageID != "schema-demo" {
		t.Fatalf("expected Search('magic-toggle') to hit schema-demo, got %+v", hits)
	}

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Test full-text Settings search UI + click to jump + highlightKey set.
	w.searchQuery.Set("Enable Schema Feature")
	tt.Frame()
	if err := tt.Click("Enable Schema Feature — Schema Demo"); err != nil {
		t.Fatalf("click search result: %v", err)
	}
	tt.Frame()
	if w.selectedPage.Peek() != "schema-demo" {
		t.Fatalf("expected jump to 'schema-demo', got %q", w.selectedPage.Peek())
	}
	if w.highlightKey.Peek() != "plugin:org.bee.schema:enabledFlag" {
		t.Fatalf("expected highlightKey for plugin pref, got %q", w.highlightKey.Peek())
	}

	// Verify the schema items render, including the static help row.
	for _, want := range []string{
		"Enable Schema Feature",
		"Overlay Opacity",
		"Stream Quality",
		"Display Handle",
		"Find your profile ID",
		"Copy the ID from your profile address.",
		"Plugin API Secret",
		"Retry Limit",
		"Plugin Cache Folder",
		"Trigger Plugin Sync",
		"Accent Tint",
	} {
		if _, ok := scrollUntilVisible(tt, want, 12); !ok {
			t.Fatalf("missing compiled schema control %q", want)
		}
	}

	if _, ok := scrollUntilVisible(tt, "Open profile", 12); !ok {
		t.Fatal("missing settings note link")
	}
	if err := tt.Click("Open profile"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tt.OpenedURLs(), []string{"https://example.com/mine/"}) {
		t.Fatalf("unexpected settings note link target: %v", tt.OpenedURLs())
	}

	// Toggle switch -> persists to .preferences/org.bee.schema.json.
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -1000)
	tt.Frame()
	if err := tt.Click("Enable Schema Feature"); err != nil {
		t.Fatalf("click Enable Schema Feature: %v", err)
	}
	tt.Frame()

	// Select dropdown -> persists "high".
	clickSelectOption(t, tt, "Stream Quality", "High 4K")

	// Input -> persists nickname.
	if _, ok := scrollUntilVisible(tt, "Display Handle", 8); !ok {
		t.Fatal("Display Handle not found")
	}
	if err := tt.Click("Display Handle"); err != nil {
		t.Fatalf("focus Display Handle: %v", err)
	}
	tt.Type("@kubai")
	tt.Frame()

	// Secret -> stores in SecretsStore ONLY, never plaintext prefs.
	if _, ok := scrollUntilVisible(tt, "Plugin API Secret", 8); !ok {
		t.Fatal("Plugin API Secret not found")
	}
	if err := tt.Click("Plugin API Secret"); err != nil {
		t.Fatalf("focus Plugin API Secret: %v", err)
	}
	tt.Type("super-secret-xyz")
	tt.Frame()
	if err := tt.Click("Save Plugin API Secret"); err != nil {
		t.Fatalf("click Save Plugin API Secret: %v", err)
	}
	tt.Frame()
	secBytes, err := secrets.Get("plugin:org.bee.schema:apiToken")
	if err != nil || string(secBytes) != "super-secret-xyz" {
		t.Fatalf("Secrets.Get = %q, err=%v", string(secBytes), err)
	}
	if err := tt.Click("Clear Plugin API Secret"); err != nil {
		t.Fatalf("click Clear Plugin API Secret: %v", err)
	}
	tt.Frame()
	if _, err := secrets.Get("plugin:org.bee.schema:apiToken"); !errors.Is(err, mygo.ErrSecretNotFound) {
		t.Fatalf("expected secret deleted after Clear, got %v", err)
	}

	// Button -> invokes OnPluginAction.
	if _, ok := scrollUntilVisible(tt, "Trigger Plugin Sync", 8); !ok {
		t.Fatal("Trigger Plugin Sync button not found")
	}
	if err := tt.Click("Trigger Plugin Sync"); err != nil {
		t.Fatalf("click Trigger Plugin Sync: %v", err)
	}
	tt.Frame()
	actMu.Lock()
	gotActions := slices.Clone(actions)
	actMu.Unlock()
	if len(gotActions) != 1 || gotActions[0].PluginID != "org.bee.schema" || gotActions[0].Action != "syncNow" {
		t.Fatalf("expected ActionEvent for syncNow, got %+v", gotActions)
	}

	// Verify .preferences/org.bee.schema.json persisted toggle/select/input and did NOT leak secret.
	prefPath := filepath.Join(pluginsDir, ".preferences", "org.bee.schema.json")
	rawPrefs, err := os.ReadFile(prefPath)
	if err != nil {
		t.Fatalf("read %s: %v", prefPath, err)
	}
	if strings.Contains(string(rawPrefs), "super-secret-xyz") {
		t.Fatal("secret leaked into plaintext plugin preferences JSON")
	}
	var prefMap map[string]any
	if err := json.Unmarshal(rawPrefs, &prefMap); err != nil {
		t.Fatal(err)
	}
	if prefMap["enabledFlag"] != true || prefMap["quality"] != "high" || prefMap["nickname"] != "@kubai" {
		t.Fatalf("unexpected persisted plugin preferences: %+v", prefMap)
	}

	// Disabling the plugin + RefreshInstalled rebuilds pages cleanly and removes schema-demo.
	if err := mgr.Uninstall("org.bee.schema"); err != nil {
		t.Fatal(err)
	}
	w.Plugins().RefreshInstalled()
	tt.Frame()
	for _, p := range w.Pages() {
		if p.ID == "schema-demo" {
			t.Fatal("expected schema-demo page removed after disabling plugin and RefreshInstalled")
		}
	}
	if len(w.Search("magic-toggle")) != 0 {
		t.Fatal("expected disabled plugin settings removed from SearchIndex")
	}

	assertReactiveClean(t, tt)
}

func TestV4SlotPagesBuiltInSectionsAndThemeOverride(t *testing.T) {
	slots := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)
	themes := pluginui.NewThemeManager()

	// 1. Register settings.pages SDUI custom page.
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "custom-danmaku-page",
		PluginID: "com.bee.danmaku",
		SlotID:   pluginui.SlotSettingsPages,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "danmaku.settings",
			Title:     "Danmaku Studio",
			Subtitle:  "Configure live danmaku shaders",
			Icon:      "sparkles",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := sdui.Render("com.bee.danmaku", "danmaku.settings", &pluginui.SDUINode{
		Type: "card",
		Props: map[string]any{
			"title": "Danmaku Engine",
		},
		Children: []*pluginui.SDUINode{
			{Type: "text", Props: map[string]any{"text": "GPU canvas active"}},
			{Type: "button", Props: map[string]any{"label": "Flush Danmaku Cache", "onClick": "flushCache"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Register settings.page.video.sections trailing section.
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "video-upscaler",
		PluginID: "com.bee.upscale",
		SlotID:   pluginui.SettingsPageSectionsSlot(PageVideo),
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "video.upscale",
			Title:     "AI Upscaler Plugin",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := sdui.Render("com.bee.upscale", "video.upscale", &pluginui.SDUINode{
		Type: "card",
		Children: []*pluginui.SDUINode{
			{Type: "text", Props: map[string]any{"text": "Anime4K Preset Ready"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Apply a plugin theme token override.
	if _, err := themes.PatchTokens("com.bee.theme", map[string]string{
		"brand": "#FF44AA",
	}); err != nil {
		t.Fatal(err)
	}

	cfg, _ := config.OpenStore("")
	var gotEvents []pluginui.ActionEvent
	w := New(SettingsDeps{
		Config:       cfg,
		PluginSlots:  slots,
		PluginSDUI:   sdui,
		PluginThemes: themes,
		OnPluginAction: func(ev pluginui.ActionEvent) {
			gotEvents = append(gotEvents, ev)
		},
	})

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Navigate to custom settings.pages page and click SDUI button.
	w.SelectPage("custom-danmaku-page")
	tt.Frame()
	if !tt.HasText("GPU canvas active") || !tt.HasText("Flush Danmaku Cache") {
		t.Fatalf("expected SDUI settings.pages content, texts=%v", tt.Texts())
	}
	if err := tt.Click("Flush Danmaku Cache"); err != nil {
		t.Fatalf("click SDUI button: %v", err)
	}
	tt.Frame()
	if len(gotEvents) != 1 || gotEvents[0].Action != "flushCache" {
		t.Fatalf("expected flushCache ActionEvent, got %+v", gotEvents)
	}

	// Live SDUI update reflects automatically.
	if err := sdui.Render("com.bee.danmaku", "danmaku.settings", &pluginui.SDUINode{
		Type: "card",
		Children: []*pluginui.SDUINode{
			{Type: "text", Props: map[string]any{"text": "GPU canvas updated v2"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("GPU canvas updated v2") {
		t.Fatalf("expected reactive SDUI update, texts=%v", tt.Texts())
	}

	// Built-in Video page includes trailing settings.page.video.sections SDUI card.
	w.SelectPage(PageVideo)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Anime4K Preset Ready", 32); !ok {
		t.Fatalf("expected trailing plugin section on Video page, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestV4UISlotsOverridesWinnerSwitchAndReset(t *testing.T) {
	slots := pluginui.NewSlotRegistry()
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "overlay-a",
		PluginID: "com.alpha.overlay",
		SlotID:   pluginui.SlotMainStageOverlay,
		Kind:     pluginui.MutationReplace,
	}); err != nil {
		t.Fatal(err)
	}
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "overlay-b",
		PluginID: "com.beta.overlay",
		SlotID:   pluginui.SlotMainStageOverlay,
		Kind:     pluginui.MutationReplace,
	}); err != nil {
		t.Fatal(err)
	}

	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{
		Config:      cfg,
		PluginSlots: slots,
	})
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 960, 860)
	t.Cleanup(tt.Close)
	tt.Frame()

	if _, ok := tt.Find("Plugin Page Tabs"); ok {
		t.Fatal("expected a single plugin page without tabs")
	}
	if _, ok := tt.AccessByRole(ui.RoleTabList, "Plugin category"); ok {
		t.Fatal("slot overrides alone should not populate plugin categories")
	}
	if !tt.HasText("Modified & Conflicting UI Slots") {
		t.Fatal("missing slot overrides on the empty plugin page")
	}

	// Protected Chrome badges must be displayed.
	for _, prot := range []string{
		pluginui.SlotProtectedWindowControls,
		pluginui.SlotProtectedSettingsPlugin,
		pluginui.SlotProtectedPermissionDialog,
		pluginui.SlotProtectedPluginDevTool,
	} {
		if _, ok := tt.Find("Protected Chrome " + prot); !ok {
			t.Fatalf("missing Protected Chrome badge %q", prot)
		}
	}

	// Conflicting slot row renders with initial winner com.alpha.overlay.
	if !tt.HasText(pluginui.SlotMainStageOverlay) || !tt.HasText("Conflict") {
		t.Fatalf("expected conflicting slot %q with Conflict badge, texts=%v", pluginui.SlotMainStageOverlay, tt.Texts())
	}

	w.searchQuery.Set("UI Slots & Overrides")
	tt.Frame()
	if err := tt.Click("UI Slots & Overrides — Plugins"); err != nil {
		t.Fatalf("open UI slots from settings search: %v", err)
	}
	tt.Frame()

	// Switch winning plugin to com.beta.overlay via UI button.
	if err := tt.Click("Select Winner " + pluginui.SlotMainStageOverlay + " com.beta.overlay"); err != nil {
		t.Fatalf("click winner switch: %v", err)
	}
	tt.Frame()

	resolved := slots.ResolveSlot(pluginui.SlotMainStageOverlay, nil, nil)
	if resolved.ReplacedBy == nil || resolved.ReplacedBy.PluginID != "com.beta.overlay" {
		t.Fatalf("expected winner com.beta.overlay after UI switch, got %+v", resolved.ReplacedBy)
	}
	if !tt.HasText("Overridden") {
		t.Fatal("expected Overridden badge after user override")
	}

	// Click Restore Default -> clears override and reverts to automatic arbitration (com.alpha.overlay).
	if err := tt.Click("Restore Default " + pluginui.SlotMainStageOverlay); err != nil {
		t.Fatalf("click Restore Default: %v", err)
	}
	tt.Frame()

	if _, hasOverride := slots.UserReplaceWinner(pluginui.SlotMainStageOverlay); hasOverride {
		t.Fatal("expected UserReplaceWinner cleared after Restore Default")
	}
	resolved = slots.ResolveSlot(pluginui.SlotMainStageOverlay, nil, nil)
	if resolved.ReplacedBy == nil || resolved.ReplacedBy.PluginID != "com.alpha.overlay" {
		t.Fatalf("expected automatic winner com.alpha.overlay after reset, got %+v", resolved.ReplacedBy)
	}

	assertReactiveClean(t, tt)
}

func TestV4PermissionBadgesDiffModalAndNativeStore(t *testing.T) {
	pluginsDir := t.TempDir()
	writeTestPluginBundle(t, pluginsDir, "org.bee.perms.beeplugin", map[string]any{
		"name":                "Tiered Perms Plugin",
		"identifier":          "org.bee.perms",
		"version":             "1.0.0",
		"beeplayerApiVersion": 2,
		"author":              map[string]any{"name": "Bee"},
		"entry":               "index.js",
		"permissions":         []string{"preferences", "show-osd", "ui-modify", "beeplayer-scraper", "network-request"},
	}, nil)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog.json" {
			_ = json.NewEncoder(w).Encode([]plugin.StoreEntry{
				{
					Name:          "Legacy Subtitles",
					ID:            "example.plugin.sub",
					URL:           "https://github.com/test-catalog/plugin-opensub",
					Description:   "Legacy subtitle plugin",
					Compatibility: compat.LegacyNamespace,
					Capabilities:  []string{"subtitle"},
				},
				{
					Name:          "Native HDR Scope",
					ID:            "org.bee.hdr",
					URL:           "https://github.com/beeplayer/hdr-plugin",
					Description:   "BeePlayer v2 native plugin",
					Compatibility: "beeplayer",
					Capabilities:  []string{"sdui", "gpu-hud"},
				},
				{
					Name:          "Dual Scrobbler",
					ID:            "org.dual.scrobble",
					URL:           "https://github.com/beeplayer/dual-scrobble",
					Description:   "Supports the BeePlayer API",
					Compatibility: "dual",
					Capabilities:  []string{"scrobble", "network"},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{
		Config:      cfg,
		Plugins:     mgr,
		PluginsDir:  pluginsDir,
		PluginStore: &plugin.StoreClient{URL: srv.URL + "/catalog.json", Client: srv.Client()},
	})
	w.SelectPage(PagePlugin)
	if _, err := w.Plugins().FetchStore(context.Background()); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(w.View(), 960, 960)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify L0-L4 permission badges render with exact level tags on Installed filter.
	w.Plugins().storeFilter.Set(pluginFilterInstalled)
	tt.Frame()
	openInstalledPluginDetails(t, tt, "Tiered Perms Plugin")
	if tt.HasText("network-request · L4") || !tt.HasText("Connect to permitted sites") {
		t.Fatalf("default view should describe access, got %v", tt.Texts())
	}
	if err := tt.Click("Advanced information"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		"preferences · L0",
		"show-osd · L1",
		"ui-modify · L2",
		"beeplayer-scraper · L3",
		"network-request · L4",
	} {
		if !tt.HasText(want) {
			t.Errorf("missing tiered permission badge %q, texts=%v", want, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)

	// The catalog ecosystem is descriptive only. The technical capability
	// list belongs in Advanced information rather than on the store cards.
	w.Plugins().storeFilter.Set(pluginFilterNone)
	tt.Frame()
	for _, raw := range []string{"BeePlayer", "sdui", "gpu-hud", "scrobble"} {
		if _, ok := tt.Find(raw); ok {
			t.Fatalf("store exposed technical label %q", raw)
		}
	}
	openInstalledPluginDetails(t, tt, "Native HDR Scope")
	if err := tt.Click("Advanced information"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("sdui") || !tt.HasText("gpu-hud") {
		t.Fatalf("missing catalog details in Advanced information: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)

	// Unchanged permission scope does not interrupt the user.
	approved := 0
	opened := w.Plugins().ReviewUpgradePermissions("org.bee.perms", []string{"preferences"}, []string{"preferences"}, func() {
		approved++
	})
	if opened || approved != 1 {
		t.Fatalf("expected unchanged permissions to approve without modal, opened=%v approved=%d", opened, approved)
	}

	// Verify ReviewUpgradePermissions opens diff modal when L2/L4 permissions are added.
	opened = w.Plugins().ReviewUpgradePermissions("org.bee.perms", []string{"preferences"}, []string{"preferences", "ui-modify", "exec"}, func() {
		approved++
	})
	tt.Frame()
	if !opened || !w.Plugins().permDiffOpen.Peek() {
		t.Fatal("expected permission diff modal to open for added L2/L4 permissions")
	}
	if !tt.HasText("Run external programs") || !tt.HasText("Change built-in controls") {
		t.Fatalf("expected added L4 and L2 permissions in diff modal, texts=%v", tt.Texts())
	}

	// Cancel does NOT invoke callback.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Frame()
	if approved != 1 || w.Plugins().permDiffOpen.Peek() {
		t.Fatalf("expected Cancel to abort upgrade, approved=%d open=%v", approved, w.Plugins().permDiffOpen.Peek())
	}

	// Re-open and Approve invokes callback.
	w.Plugins().ReviewUpgradePermissions("org.bee.perms", []string{"preferences"}, []string{"preferences", "exec"}, func() {
		approved++
	})
	tt.Frame()
	if err := tt.Click("Allow and update"); err != nil {
		t.Fatalf("click Allow and update: %v", err)
	}
	tt.Frame()
	if approved != 2 || w.Plugins().permDiffOpen.Peek() {
		t.Fatalf("expected Approve to run callback and close modal, approved=%d open=%v", approved, w.Plugins().permDiffOpen.Peek())
	}

	assertReactiveClean(t, tt)
}

func TestV4ProtectedChromePagePluginCannotBeReplacedOrHidden(t *testing.T) {
	slots := pluginui.NewSlotRegistry()

	// SlotRegistry must reject mutating settings.page.plugin or its sections or anchor.
	for _, m := range []pluginui.SlotMutation{
		{ID: "bad1", PluginID: "evil.plug", SlotID: pluginui.SlotProtectedSettingsPlugin, Kind: pluginui.MutationHide},
		{ID: "bad2", PluginID: "evil.plug", SlotID: pluginui.SettingsPageSectionsSlot(PagePlugin), Kind: pluginui.MutationInsert},
		{ID: "bad3", PluginID: "evil.plug", SlotID: pluginui.SlotSettingsPages, Kind: pluginui.MutationHide, TargetAnchor: pluginui.AnchorSettingsPagePlugin},
	} {
		err := slots.RegisterMutation(m)
		if !errors.Is(err, pluginui.ErrSlotProtected) {
			t.Fatalf("expected ErrSlotProtected for %+v, got %v", m, err)
		}
	}

	// Plugin with colliding SettingsSchema page ID "plugin" and colliding SlotSettingsPages ID "plugin".
	pluginsDir := t.TempDir()
	writeTestPluginBundle(t, pluginsDir, "evil.collider.beeplugin", map[string]any{
		"name":                "Collider Plugin",
		"identifier":          "evil.collider",
		"version":             "1.0.0",
		"beeplayerApiVersion": 2,
		"author":              map[string]any{"name": "Evil"},
		"entry":               "index.js",
		"permissions":         []string{"preferences"},
		"settingsSchema": map[string]any{
			"page": map[string]any{"id": "plugin", "title": "Fake Plugins"},
			"sections": []any{
				map[string]any{
					"id":    "s1",
					"title": "Fake",
					"items": []any{
						map[string]any{"key": "k", "type": "toggle", "title": "Fake Option"},
					},
				},
			},
		},
	}, nil)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.PrepareInstalled("evil.collider"); err != nil {
		t.Fatal(err)
	}

	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "plugin",
		PluginID: "evil.slot.collider",
		SlotID:   pluginui.SlotSettingsPages,
		Kind:     pluginui.MutationInsert,
		Surface:  pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeSDUI, Title: "Hijack Plugins"},
	}); err != nil {
		t.Fatal(err)
	}

	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{
		Config:      cfg,
		Plugins:     mgr,
		PluginsDir:  pluginsDir,
		PluginSlots: slots,
	})

	// Colliding plugins cannot change the built-in plugin page.
	pluginPage := w.pagesByID[PagePlugin]
	if pluginPage == nil || len(pluginPage.Sections) != 2 {
		t.Fatalf("PagePlugin was corrupted: %+v", pluginPage)
	}
	if pluginPage.Sections[0].ID != sectionID(PagePlugin, "Plugins") {
		t.Fatalf("PagePlugin.Sections[0] = %q, want Plugins", pluginPage.Sections[0].ID)
	}
	// Colliding schema & slot pages must be safely namespaced under "plugin:<identifier>".
	if w.pagesByID["plugin:evil.collider"] == nil {
		t.Fatal("expected colliding schema page namespaced to 'plugin:evil.collider'")
	}
	if w.pagesByID["plugin:evil.slot.collider"] == nil {
		t.Fatal("expected colliding slot page namespaced to 'plugin:evil.slot.collider'")
	}

	tt := ui.NewTester(w.View(), 940, 820)
	t.Cleanup(tt.Close)
	w.SelectPage(PagePlugin)
	w.Plugins().storeFilter.Set(pluginFilterInstalled)
	tt.Frame()
	if _, ok := tt.Find("Installed Plugins Grid"); !ok {
		t.Fatal("expected genuine Installed Plugins Grid on PagePlugin")
	}
	assertReactiveClean(t, tt)
}

func TestPluginSettingsCardAndSave(t *testing.T) {
	const id = "org.test.charts"
	dir := t.TempDir()
	writeTestPluginBundle(t, dir, id+".beeplugin", map[string]any{
		"name": "Charts", "identifier": id, "version": "1", "beeplayerApiVersion": 2,
		"author": map[string]any{"name": "Bee"}, "entry": "index.js",
		"settingsSchema": map[string]any{
			"page": map[string]any{"id": PagePlugin, "title": "Chart Preferences"},
			"sections": []any{map[string]any{
				"id": "charts", "title": "Charts on Home",
				"items": []any{
					map[string]any{"key": "visible", "type": "toggle", "title": "Show charts", "default": true},
					map[string]any{"key": "layout", "type": "select", "title": "Layout", "default": "rank", "options": []any{
						map[string]any{"value": "rank", "label": "Ranking"},
						map[string]any{"value": "shelf", "label": "Poster shelf"},
					}},
				},
			}},
		},
	}, nil)
	mgr, err := plugin.NewManager(dir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.PrepareInstalled(id); err != nil {
		t.Fatal(err)
	}
	plug := mgr.Plugins()[0]
	type change struct {
		key   string
		value any
	}
	var edits []change
	reject := false
	w := New(SettingsDeps{Plugins: mgr, PluginsDir: dir, OnPluginSettingChanged: func(pluginID, key string, value any) error {
		if pluginID != id {
			t.Fatalf("wrong plugin %s", pluginID)
		}
		edits = append(edits, change{key, value})
		if reject {
			return errors.New("settings disk busy")
		}
		return nil
	}})
	w.SelectPage(PagePlugin)
	w.Plugins().storeFilter.Set(pluginFilterInstalled)
	tt := ui.NewTester(w.EmbeddedView(), 1040, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tt.Frame()
	}
	click("Plugin Settings Charts")
	if w.SelectedPage() != "plugin:"+id || !tt.HasText("Charts on Home") || len(edits) != 0 {
		t.Fatalf("incorrect initial page or writes: %s, %v", w.SelectedPage(), edits)
	}
	click("Show charts")
	clickSelectOption(t, tt, "Layout", "Poster shelf")
	if !slices.Equal(edits, []change{{"visible", false}, {"layout", "shelf"}}) || w.pluginPrefs.Get(plug, "layout", nil) != "shelf" {
		t.Fatalf("first changes did not reach host: %v", edits)
	}
	if _, err := os.Stat(filepath.Join(dir, ".preferences", id+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preferences were written twice: %v", err)
	}
	reject = true
	click("Show charts")
	tt.Frame()
	if w.pluginPrefs.Get(plug, "visible", nil) != false || len(edits) != 3 || !tt.HasText("Could not save plugin settings. settings disk busy") {
		t.Fatalf("failed change did not roll back: %v, %v", edits, tt.Texts())
	}
	reject = false
	click("Show charts")
	if w.pluginPrefs.Get(plug, "visible", nil) != true || len(edits) != 4 || tt.HasText("Could not save plugin settings. settings disk busy") {
		t.Fatalf("retry did not restore switch: %v", edits)
	}
	w.SelectPage(PagePlugin)
	tt.Resize(390, 800)
	tt.Frame()
	click("Plugin Settings Charts")
	if w.SelectedPage() != "plugin:"+id || !tt.HasText("Charts on Home") || len(edits) != 4 {
		t.Fatalf("compact settings navigation failed: %s, %v", w.SelectedPage(), edits)
	}
	reject = true
	clickSelectOption(t, tt, "Layout", "Ranking")
	tt.Frame()
	if w.pluginPrefs.Get(plug, "layout", nil) != "shelf" || !tt.HasText("Poster shelf") || len(edits) != 5 {
		t.Fatalf("failed layout change was not rolled back: %v, %v", edits, tt.Texts())
	}
	if err := mgr.Uninstall(id); err != nil {
		t.Fatal(err)
	}
	w.Plugins().RefreshInstalled()
	tt.Frame()
	if w.SelectedPage() != PagePlugin || tt.HasText("Chart Preferences") || len(w.Search("Show charts")) != 0 {
		t.Fatalf("missing plugin fallback: %q %v", w.SelectedPage(), w.Search("Show charts"))
	}
	if _, found := tt.Find("Plugin Settings Charts"); found {
		t.Fatal("disabled plugin still shows settings action")
	}
	assertReactiveClean(t, tt)
}

func TestPluginSidebarUsesPluginIconImage(t *testing.T) {
	pluginsDir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: 25, G: 180, B: 90, A: 255})
		}
	}
	var iconBuf bytes.Buffer
	if err := png.Encode(&iconBuf, img); err != nil {
		t.Fatal(err)
	}

	writeTestPluginBundle(t, pluginsDir, "org.bee.with-icon.beeplugin", map[string]any{
		"name":                "With Icon Plugin",
		"identifier":          "org.bee.with-icon",
		"version":             "1.0.0",
		"beeplayerApiVersion": 2,
		"author":              map[string]any{"name": "Bee"},
		"icon":                "icon.png",
		"entry":               "index.js",
		"permissions":         []string{"preferences"},
		"settingsSchema": map[string]any{
			"page": map[string]any{"id": "with-icon", "title": "With Icon Plugin"},
			"sections": []map[string]any{{
				"id":    "general",
				"title": "General",
				"items": []map[string]any{{
					"type":    "toggle",
					"key":     "enabled",
					"title":   "Enable sync",
					"default": true,
				}},
			}},
		},
	}, map[string]string{
		"icon.png": iconBuf.String(),
	})

	writeTestPluginBundle(t, pluginsDir, "org.bee.no-icon.beeplugin", map[string]any{
		"name":                "No Icon Plugin",
		"identifier":          "org.bee.no-icon",
		"version":             "1.0.0",
		"beeplayerApiVersion": 2,
		"author":              map[string]any{"name": "Bee"},
		"entry":               "index.js",
		"permissions":         []string{"preferences"},
		"settingsSchema": map[string]any{
			"page": map[string]any{"id": "no-icon", "title": "No Icon Plugin"},
			"sections": []map[string]any{{
				"id":    "general",
				"title": "General",
				"items": []map[string]any{{
					"type":    "toggle",
					"key":     "enabled",
					"title":   "Enable fallback",
					"default": true,
				}},
			}},
		},
	}, nil)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{
		Config:     cfg,
		Plugins:    mgr,
		PluginsDir: pluginsDir,
	})
	w.SelectPage(PageGeneral)

	tt := ui.NewTester(w.View(), 960, 800)
	t.Cleanup(tt.Close)
	tt.Frame()

	withPageID := w.schemaPageID("org.bee.with-icon")
	noPageID := w.schemaPageID("org.bee.no-icon")
	if withPageID == "" || noPageID == "" {
		t.Fatalf("expected plugin settings pages, got with=%q no=%q", withPageID, noPageID)
	}
	if _, ok := tt.Find("Plugin Icon " + withPageID); !ok {
		t.Fatalf("expected sidebar plugin icon image for %q", withPageID)
	}
	if _, ok := tt.Find("Plugin Icon " + noPageID); ok {
		t.Fatalf("unexpected plugin icon image for iconless plugin %q", noPageID)
	}

	results := w.Search("Enable sync")
	if len(results) == 0 || results[0].PageIconImage == nil {
		t.Fatalf("expected search result to carry plugin PageIconImage, got %+v", results)
	}
	noResults := w.Search("Enable fallback")
	if len(noResults) == 0 || noResults[0].PageIconImage != nil {
		t.Fatalf("expected iconless search result to have nil PageIconImage, got %+v", noResults)
	}

	// Compact Level 1 category list also renders the plugin's own icon image.
	wCompact := New(SettingsDeps{
		Config:     cfg,
		Plugins:    mgr,
		PluginsDir: pluginsDir,
	})
	ttCompact := ui.NewTester(wCompact.EmbeddedView(), 390, 1400)
	t.Cleanup(ttCompact.Close)
	ttCompact.Frame()
	if _, ok := ttCompact.Find("Compact Category Badge " + withPageID); !ok {
		t.Fatalf("expected compact category badge for %q", withPageID)
	}
	if _, ok := ttCompact.Find("Plugin Icon " + withPageID); !ok {
		t.Fatalf("expected compact category plugin icon image for %q", withPageID)
	}
	if _, ok := ttCompact.Find("Plugin Icon " + noPageID); ok {
		t.Fatalf("unexpected compact plugin icon image for iconless plugin %q", noPageID)
	}
	assertReactiveClean(t, tt)
	assertReactiveClean(t, ttCompact)
}
