package settings

import (
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func presentationPackage(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for name, contents := range map[string]string{
		"Info.json":       `{"identifier":"org.example.gallery","name":"Gallery","version":"1.1.0","author":{"name":"Example"},"entry":"main.js","beeplayerApiVersion":2,"description":"$t:summary","changelog":"$t:changes","screenshots":["first.png","second.png"]}`,
		"main.js":         "// no-op",
		"locales/en.json": `{"summary":"Explore your collection.","changes":"Filter by year."}`,
		"locales/zh.json": `{"summary":"浏览收藏。","changes":"支持按年份筛选。"}`,
	} {
		p := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]color.RGBA{"first.png": {220, 48, 40, 255}, "second.png": {20, 44, 218, 255}} {
		img := image.NewRGBA(image.Rect(0, 0, 160, 90))
		draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
		f, err := os.Create(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err = png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(t.TempDir(), "gallery.beeplugin")
	if err := plugin.PackPlugin(src, file); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestPluginPresentation(t *testing.T) {
	t.Run("user can read the bundled HDR release in the active language without installing it", func(t *testing.T) {
		// Given the actual plugin package shipped with the store.
		_, _, tt, _, open, _ := pluginCompatibilityFixture(t)
		archive := filepath.Join("..", "..", "sourceplugin", "store", "hdr-scopes.beeplugin")
		// When the user opens it in each supported language.
		for _, lang := range []struct{ locale, heading, action, change string }{
			{"en", "What's new", "Enlarge screenshot", "Preview the scopes panel"},
			{"zh-Hans", "更新日志", "放大截图", "安装前即可预览"},
			{"ja", "更新履歴", "スクリーンショットを拡大", "インストール前に"},
			{"ko", "업데이트 내역", "스크린샷 확대", "설치 전에"},
		} {
			tt.SetLocale(lang.locale)
			open(archive)
			// Then both native controls and package text use that language.
			if !tt.HasText(lang.heading) || !tt.HasText(lang.action) || !tt.HasText(lang.change) {
				t.Errorf("%s: missing localized preview %q, %q or %q", lang.locale, lang.heading, lang.action, lang.change)
			}
		}
	})
	t.Run("user can inspect localized screenshots and release notes before installation and reopen them offline", func(t *testing.T) {
		// Given a local package with two screenshots and a localized introduction and changelog.
		w, mgr, tt, _, open, click := pluginCompatibilityFixture(t)
		file := presentationPackage(t)
		// When the user opens the package on a narrow screen and enlarges the second image.
		tt.Resize(360, 800)
		open(file)
		if !tt.HasText("Filter by year.") || !tt.HasText("Explore your collection.") || !tt.HasText("1.1.0") {
			t.Fatal(tt.Texts())
		}
		if tt.HasText("v1.1.0 · Example · Playback") || !tt.HasText("v1.1.0 · Example") {
			t.Fatal("narrow header should keep only version and author")
		}
		click("Next screenshot")
		click("Enlarge screenshot")
		tt.Advance(250 * time.Millisecond)
		// Then the gallery fits the viewport, displays the selected image, and can close without installing.
		waitForPluginText(t, tt, "Screenshot 2 of 2")
		rect, ok := tt.Find("Screenshot 2 of 2")
		if !ok || rect.X < 0 || rect.X+rect.W > 360 || rect.W < 200 || rect.H < 100 || rect.Y+rect.H > 800 {
			t.Fatalf("preview %v %v, texts %v", rect, ok, tt.Texts())
		}
		r, _, b, _ := tt.Image().At(int(rect.X+rect.W/2), int(rect.Y+rect.H/2)).RGBA()
		if b < 40000 || r > 18000 {
			t.Fatalf("expected blue second screenshot, got red %d blue %d", r, b)
		}
		click("Previous screenshot")
		waitForPluginText(t, tt, "Screenshot 1 of 2")
		click("Close preview")
		tt.Advance(250 * time.Millisecond)
		if mgr.Plugin("org.example.gallery") != nil || w.PendingLocalPluginArchive() != file {
			t.Fatal("review was lost or package installed by preview")
		}
		click("Install Gallery")
		waitForPluginText(t, tt, "Uninstall")
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		w.ClosePluginDialog()
		tt.Advance(250 * time.Millisecond)
		tt.SetLocale(i18n.LangChineseSimplified)
		w.OpenPluginDialog("org.example.gallery")
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		if !tt.HasText("浏览收藏。") || !tt.HasText("支持按年份筛选。") || !tt.HasText("截图") {
			t.Fatal(tt.Texts())
		}
	})
	t.Run("user sees a bundled plugin overview before installing and only sees notes for the selected release", func(t *testing.T) {
		// Given an offline store and a listing with an incompatible latest version.
		pkg := presentationPackage(t)
		var remote plugin.StoreEntry
		raw := strings.ReplaceAll(`{"id":"org.example.remote","name":"Remote","version":"2.0.0","desc":"Remote overview","releases":[{"version":"2.0.0","url":"https://example.org/2","sha256":"DIGEST","notes":"Requires next host","manifest":{"name":"Remote","entry":"main.js","author":{"name":"Example"},"identifier":"org.example.remote","version":"2.0.0","beeplayerApiVersion":2,"minBeePlayerVersion":"99.0.0"}},{"version":"1.0.0","url":"https://example.org/1","sha256":"DIGEST","notes":"Works offline","publishedAt":"2026-02-03","manifest":{"name":"Remote","entry":"main.js","author":{"name":"Example"},"identifier":"org.example.remote","version":"1.0.0","beeplayerApiVersion":2}}]}`, "DIGEST", strings.Repeat("a", 64))
		if err := json.Unmarshal([]byte(raw), &remote); err != nil {
			t.Fatal(err)
		}
		mgr, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{BeePlayerVersion: plugin.CapabilityHostVersion})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		store := &plugin.StoreClient{
			BundledPackages: os.DirFS(filepath.Dir(pkg)),
			BundledEntries: []plugin.StoreEntry{
				{ID: "org.example.gallery", Bundle: filepath.Base(pkg), Name: "Gallery", Version: "1.1.0"},
				remote,
				{ID: "org.example.bad", Name: "Broken preview", Notes: "Still readable", Screenshots: []string{"data:image/png;base64,invalid"}},
				{ID: "org.example.old", Name: "Legacy", Description: "Original introduction"},
			},
		}
		w := New(SettingsDeps{Config: cfg, Plugins: mgr, PluginStore: store})
		defer w.Close()
		w.SelectPage(PagePlugin)
		tt := ui.NewTester(w.View(), 900, 760)
		defer tt.Close()
		tt.SetLocale(i18n.LangEnglish)
		defer tt.SetLocale("")
		// When the user visits the bundled plugin and then the recommended version of another plugin.
		w.OpenPluginDialog("org.example.gallery")
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		if !tt.HasText("Explore your collection.") || !tt.HasText("Filter by year.") || !tt.HasText("Screenshots") {
			t.Fatal(tt.Texts())
		}
		w.OpenPluginDialog(remote.ID)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		// Then the preview follows the recommended release without the other listing's media or an Other versions picker.
		if !tt.HasText("Works offline") || !tt.HasText("2026-02-03") || !tt.HasText("Remote overview") || tt.HasText("Requires next host") || tt.HasText("Screenshots") || tt.HasText("Other versions") {
			t.Fatal(tt.Texts())
		}
		w.OpenPluginDialog("org.example.bad")
		waitForPluginText(t, tt, "Screenshot unavailable")
		if !tt.HasText("Still readable") || tt.HasText("Next screenshot") {
			t.Fatal("bad image blocked the notes or single image showed controls")
		}
		w.OpenPluginDialog("org.example.old")
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		if !tt.HasText("Original introduction") || tt.HasText("Screenshots") || tt.HasText("What's new") {
			t.Fatal("legacy package displayed empty sections")
		}
	})
	t.Run("user sees the store Studio Review and bundled Bilibili PGC screenshots in the plugin dialog", func(t *testing.T) {
		mgr, err := plugin.DiscoverManager(t.TempDir(), plugin.InstanceOptions{
			BeePlayerVersion: plugin.CapabilityHostVersion,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, Plugins: mgr, PluginStore: sourceplugin.Store()})
		defer w.Close()
		w.SelectPage(PagePlugin)
		tt := ui.NewTester(w.View(), 900, 760)
		defer tt.Close()
		tt.SetLocale(i18n.LangEnglish)
		defer tt.SetLocale("")

		w.OpenPluginDialog(plugin.StudioID)
		waitForPluginText(t, tt, "Enlarge screenshot")
		if tt.HasText("Screenshot unavailable") {
			t.Fatalf("Studio screenshot failed to load: %v", tt.Texts())
		}
		if err := tt.Click("Enlarge screenshot"); err != nil {
			t.Fatalf("click Enlarge screenshot: %v", err)
		}
		waitForPluginText(t, tt, "Screenshot 1 of 1")
		if err := tt.Click("Close preview"); err != nil {
			t.Fatalf("click Close preview: %v", err)
		}
		tt.Advance(200 * time.Millisecond)

		tt.SetLocale(i18n.LangChineseSimplified)
		w.OpenPluginDialog("io.beeplayer.scraper.bilibili-pgc")
		waitForPluginText(t, tt, "放大截图")
		if tt.HasText("截图暂不可用") {
			t.Fatalf("Bilibili PGC screenshot failed to load: %v", tt.Texts())
		}
	})
}
