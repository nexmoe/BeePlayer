package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestTrimLeadingDuplicateHeading(t *testing.T) {
	cases := []struct {
		name   string
		md     string
		titles []string
		want   string
	}{
		{
			name:   "strips matching H1",
			md:     "# Emby\n\n## Connect your library\n\n1. Install.",
			titles: []string{"Emby"},
			want:   "## Connect your library\n\n1. Install.",
		},
		{
			name:   "case insensitive match",
			md:     "# emby\n\nBody text",
			titles: []string{"Emby"},
			want:   "Body text",
		},
		{
			name:   "keeps non-matching H1",
			md:     "# Getting Started\n\nBody text",
			titles: []string{"Emby"},
			want:   "# Getting Started\n\nBody text",
		},
		{
			name:   "keeps H2",
			md:     "## Emby\n\nBody text",
			titles: []string{"Emby"},
			want:   "## Emby\n\nBody text",
		},
		{
			name:   "keeps single line H1 with no body",
			md:     "# Emby",
			titles: []string{"Emby"},
			want:   "# Emby",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := trimLeadingDuplicateHeading(tc.md, tc.titles...); got != tc.want {
				t.Fatalf("trimLeadingDuplicateHeading() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBundledStorePluginsHaveLocalizedReadmes(t *testing.T) {
	stores := []struct {
		name   string
		client *plugin.StoreClient
	}{
		{name: "store", client: sourceplugin.Store()},
		{name: "bundled", client: sourceplugin.BundledPackages()},
	}
	for _, s := range stores {
		for _, entry := range s.client.BundledEntries {
			en := s.client.BundledReadmeIn(entry, i18n.LangEnglish)
			if en == "" {
				t.Errorf("%s/%s: missing English README", s.name, entry.ID)
			}
			for _, loc := range []string{i18n.LangChineseSimplified, i18n.LangJapanese, i18n.LangKorean} {
				localized := s.client.BundledReadmeIn(entry, loc)
				if localized == "" {
					t.Errorf("%s/%s: missing %s README", s.name, entry.ID, loc)
					continue
				}
				if localized == en {
					t.Errorf("%s/%s: %s README fell back to English instead of localized content", s.name, entry.ID, loc)
				}
			}
		}
	}
}

func TestPluginDialogLocalizedReadmeAndHeader(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
		t.Fatal(err)
	}

	w := New(SettingsDeps{
		Config:      cfg,
		PluginStore: sourceplugin.Store(),
	})
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 900, 760)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})

	cases := []struct {
		locale          string
		wantHeading     string
		wantReadmeChunk string
	}{
		{i18n.LangEnglish, "Guide", "Connect your library"},
		{i18n.LangChineseSimplified, "使用说明", "连接媒体库"},
		{i18n.LangJapanese, "使い方", "ライブラリを接続"},
		{i18n.LangKorean, "사용 안내", "라이브러리 연결"},
	}

	w.OpenPluginDialog("io.beeplayer.source.emby")
	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			tt.SetLocale(tc.locale)
			tt.Frame()
			tt.Advance(200 * time.Millisecond)

			if _, ok := tt.Find("Plugin Dialog"); !ok {
				t.Fatal("Plugin Dialog not found")
			}
			if !tt.HasText(tc.wantHeading) {
				t.Fatalf("expected localized README heading %q, texts=%v", tc.wantHeading, tt.Texts())
			}
			if !tt.HasText(tc.wantReadmeChunk) {
				t.Fatalf("expected localized README content %q, texts=%v", tc.wantReadmeChunk, tt.Texts())
			}
			if !tt.HasText("io.beeplayer.source.emby") {
				t.Fatalf("expected plugin identifier in footer, texts=%v", tt.Texts())
			}
		})
	}
	w.ClosePluginDialog()
	tt.Advance(200 * time.Millisecond)
}

func TestPluginDialogLocalPackageInstallAndUpgrade(t *testing.T) {
	pack := func(version, desc, readme, script string) string {
		t.Helper()
		src := t.TempDir()
		manifest := `{
			"beeplayerApiVersion": 2,
			"identifier": "org.beeplayer.test.localdialog",
			"name": "LocalDialog",
			"description": "` + desc + `",
			"version": "` + version + `",
			"author": {"name": "Local Author"},
			"entry": "main.js",
			"globalEntry": "main.js",
			"activationEvents": ["onStartup"],
			"permissions": ["console", "network-request"],
			"allowedDomains": ["api.example.com"]
		}`
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "README.md"), []byte(readme), 0600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "localdialog-"+version+".beeplugin")
		if err := plugin.PackPlugin(src, out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	v1 := pack("1.0.0", "First release", "Local package guide v1.", `globalThis.__v = "1.0.0";`)
	v2 := pack("1.2.0", "Second release", "Local package guide v2.", `globalThis.__v = "1.2.0";`)

	pluginsDir := t.TempDir()
	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config:     cfg,
		Plugins:    mgr,
		PluginsDir: pluginsDir,
	})
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 900, 760)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})
	tt.SetLocale(i18n.LangEnglish)
	tt.Frame()

	// Opening a local package previews it in the dialog without installing yet.
	if err := w.OpenLocalPluginPackage(v1); err != nil {
		t.Fatalf("OpenLocalPluginPackage(v1): %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	if _, ok := tt.Find("Plugin Dialog"); !ok {
		t.Fatal("Plugin Dialog not found")
	}
	for _, want := range []string{"LocalDialog", "First release", "Local package guide v1.", "api.example.com", "localdialog-1.0.0.beeplugin", "org.beeplayer.test.localdialog"} {
		if !tt.HasText(want) {
			t.Fatalf("expected dialog text %q, got %v", want, tt.Texts())
		}
	}
	if mgr.Plugin("org.beeplayer.test.localdialog") != nil {
		t.Fatal("expected plugin not to be installed before user clicks Install")
	}

	// Cancelling closes the dialog without installing.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if w.IsPluginDialogOpen() {
		t.Fatal("expected dialog closed after Cancel")
	}
	if mgr.Plugin("org.beeplayer.test.localdialog") != nil {
		t.Fatal("expected plugin still not installed after Cancel")
	}

	// Reopen and confirm installation via the dialog.
	if err := w.OpenLocalPluginPackage(v1); err != nil {
		t.Fatalf("reopen v1: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Install LocalDialog"); err != nil {
		t.Fatalf("click Install LocalDialog: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if p := mgr.Plugin("org.beeplayer.test.localdialog"); p != nil && p.Available() && w.PendingLocalPluginArchive() == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	p := mgr.Plugin("org.beeplayer.test.localdialog")
	if p == nil || !p.Available() || p.Manifest.Version != "1.0.0" || p.EffectiveOrigin() != plugin.OriginLocal {
		t.Fatalf("expected local v1.0.0 enabled, got %+v", p)
	}
	if !tt.HasText("Installed") {
		t.Fatalf("expected dialog to transition to Installed state, texts=%v", tt.Texts())
	}

	// Opening v2 shows version delta and Update button without upgrading until confirmed.
	if err := w.OpenLocalPluginPackage(v2); err != nil {
		t.Fatalf("OpenLocalPluginPackage(v2): %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("v1.0.0 → v1.2.0 · Local Author · Playback") {
		t.Fatalf("expected version transition subtitle, texts=%v", tt.Texts())
	}
	if !tt.HasText("Local package guide v2.") {
		t.Fatalf("expected v2 README in dialog, texts=%v", tt.Texts())
	}
	if !tt.HasText("Feature changes could not be verified.") {
		t.Fatal("missing warning for legacy manifest")
	}
	if cur := mgr.Plugin("org.beeplayer.test.localdialog"); cur.Manifest.Version != "1.0.0" {
		t.Fatalf("expected v1.0.0 still installed before clicking Update, got %s", cur.Manifest.Version)
	}
	if err := tt.Click("Update LocalDialog"); err != nil {
		t.Fatalf("click Update LocalDialog: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if p := mgr.Plugin("org.beeplayer.test.localdialog"); p != nil && p.Manifest.Version == "1.2.0" && w.PendingLocalPluginArchive() == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if cur := mgr.Plugin("org.beeplayer.test.localdialog"); cur == nil || !cur.Available() || cur.Manifest.Version != "1.2.0" {
		t.Fatalf("expected v1.2.0 enabled after Update, got %+v", cur)
	}

	// Opening the same version again offers Reinstall.
	if err := w.OpenLocalPluginPackage(v2); err != nil {
		t.Fatalf("reopen v2: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("Reinstall LocalDialog"); !ok {
		t.Fatalf("expected Reinstall LocalDialog button for same version, texts=%v", tt.Texts())
	}
	w.ClosePluginDialog()
	tt.Advance(200 * time.Millisecond)
}

func TestPluginDialogLayoutHierarchyAndCompactControls(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	store := &plugin.StoreClient{
		BundledEntries: []plugin.StoreEntry{
			{
				ID:          "org.beeplayer.test.charts",
				Name:        "Home Charts",
				Author:      "BeePlayer Community",
				Version:     "1.0.0",
				Category:    "source",
				URL:         "https://example.org/charts.beeplugin",
				Description: "Browse movie, TV and anime charts on Home.",
				SHA256:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Manifest: &plugin.Manifest{
					BeePlayerAPIVersion: 2,
					Identifier:          "org.beeplayer.test.charts",
					Name:                "Home Charts",
					Description:         "Browse movie, TV and anime charts on Home.",
					Version:             "1.0.0",
					Permissions:         []string{"beeplayer-source", "network-request", "ui-slots"},
					AllowedDomains:      []string{"m.douban.com", "*.doubanio.com", "itunes.apple.com", "api.bgm.tv"},
				},
			},
		},
	}

	w := New(SettingsDeps{
		Config:      cfg,
		PluginStore: store,
	})
	t.Cleanup(w.Close)
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 900, 760)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})
	tt.SetLocale(i18n.LangEnglish)
	tt.Frame()

	w.OpenPluginDialog("org.beeplayer.test.charts")
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	panel, ok := tt.Find("Plugin Dialog")
	if !ok {
		t.Fatal("Plugin Dialog not found")
	}
	descRect, ok := tt.Find("Browse movie, TV and anime charts on Home.")
	if !ok {
		t.Fatalf("missing description text, texts=%v", tt.Texts())
	}
	permRect, ok := tt.Find("Permissions")
	if !ok {
		t.Fatalf("missing Permissions heading, texts=%v", tt.Texts())
	}
	if descRect.Y >= permRect.Y {
		t.Fatalf("expected description above Permissions section: desc=%+v perm=%+v", descRect, permRect)
	}
	infoRect, ok := tt.Find("Information")
	if !ok {
		t.Fatalf("missing Information heading at bottom, texts=%v", tt.Texts())
	}
	if permRect.Y >= infoRect.Y {
		t.Fatalf("expected Permissions above Information section: perm=%+v info=%+v", permRect, infoRect)
	}

	// Domain tags should wrap horizontally on shared rows instead of stacking one per line.
	d1, ok1 := tt.Find("m.douban.com")
	d2, ok2 := tt.Find("*.doubanio.com")
	if !ok1 || !ok2 {
		t.Fatalf("missing domain chips: ok1=%v ok2=%v texts=%v", ok1, ok2, tt.Texts())
	}
	if d2.X <= d1.X || d2.Y != d1.Y {
		t.Fatalf("expected domain chips to sit side-by-side on the same row: d1=%+v d2=%+v", d1, d2)
	}

	// Advanced information disclosure trigger should be compact (not stretched across the full dialog width).
	advRect, ok := tt.Find("Advanced information")
	if !ok {
		t.Fatalf("missing Advanced information disclosure, texts=%v", tt.Texts())
	}
	if advRect.W > panel.W*0.55 {
		t.Fatalf("expected compact disclosure button, got width %.1f inside panel width %.1f", advRect.W, panel.W)
	}
}
