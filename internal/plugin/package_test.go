package plugin

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPackage(t *testing.T) {
	t.Run("user packs and installs a plugin", func(t *testing.T) {
		// Given a plugin folder with a plugin manifest and entry point.
		base := t.TempDir()
		src := filepath.Join(base, "source")
		if err := os.Mkdir(src, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(`{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.demo","version":"1","author":{"name":"A"},"entry":"main.js"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte("42"), 0600); err != nil {
			t.Fatal(err)
		}
		// When the user packs and installs the plugin.
		archive := filepath.Join(base, "demo.beeplugin")
		if err := PackPlugin(src, archive); err != nil {
			t.Fatal(err)
		}
		dest, err := InstallPlugin(archive, filepath.Join(base, "plugins"))
		if err != nil {
			t.Fatal(err)
		}
		// Then the installed entry point matches the original.
		b, err := os.ReadFile(filepath.Join(dest, "main.js"))
		if err != nil || string(b) != "42" {
			t.Fatalf("entry: %q %v", b, err)
		}
	})
	t.Run("user is protected from archive traversal", func(t *testing.T) {
		// Given a package containing a path outside the destination.
		base := t.TempDir()
		f, err := os.Create(filepath.Join(base, "evil.zip"))
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		w, err := z.Create("../escaped")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("bad"))
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		// When it is installed, then installation fails without writing outside the root.
		if _, err = InstallPlugin(f.Name(), filepath.Join(base, "plugins")); err == nil {
			t.Fatal("unsafe archive accepted")
		}
		if _, err = os.Stat(filepath.Join(base, "escaped")); !os.IsNotExist(err) {
			t.Fatalf("unexpected file: %v", err)
		}
	})
}

func TestInstallOrUpgradePackage(t *testing.T) {
	pack := func(version, script string) string {
		src := t.TempDir()
		manifest := `{"beeplayerApiVersion":2,"identifier":"org.example.upgrade","name":"UpgradeTest","version":"` + version + `","author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","activationEvents":["onStartup"],"permissions":["console"]}`
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "upgrade-"+version+".beeplugin")
		if err := PackPlugin(src, out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	dir := filepath.Join(t.TempDir(), "plugins")
	m, err := NewManager(dir, InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	// Fresh install.
	p1, upgraded, err := m.InstallOrUpgradePackage(pack("1.0.0", `globalThis.v = "1.0.0";`))
	if err != nil || upgraded || !p1.Available() || p1.Manifest.Version != "1.0.0" {
		t.Fatalf("fresh install: p=%+v upgraded=%v err=%v", p1, upgraded, err)
	}

	// Upgrade in-place to 2.0.0.
	p2, upgraded, err := m.InstallOrUpgradePackage(pack("2.0.0", `globalThis.v = "2.0.0";`))
	if err != nil || !upgraded || !p2.Available() || p2.Manifest.Version != "2.0.0" {
		t.Fatalf("upgrade: p=%+v upgraded=%v err=%v", p2, upgraded, err)
	}

	// Broken upgrade rolls back cleanly to 2.0.0.
	if _, _, err := m.InstallOrUpgradePackage(pack("3.0.0", `throw new Error("boom");`)); err == nil {
		t.Fatal("expected broken upgrade to fail")
	}
	got := m.Plugins()
	if len(got) != 1 || got[0].Manifest.Version != "2.0.0" || !got[0].Available() {
		t.Fatalf("expected rollback to 2.0.0 enabled, got %+v", got)
	}
}

func TestInspectPackage(t *testing.T) {
	t.Run("reads manifest, icon, localization, and localized README without installing", func(t *testing.T) {
		src := t.TempDir()
		if err := os.MkdirAll(filepath.Join(src, "locales"), 0700); err != nil {
			t.Fatal(err)
		}
		manifest := `{
			"beeplayerApiVersion": 2,
			"identifier": "org.example.preview",
			"name": "$t:name",
			"description": "$t:desc",
			"version": "1.2.3",
			"author": {"name": "Preview Author"},
			"icon": "icon.png",
			"entry": "main.js",
			"permissions": ["console", "network-request"],
			"allowedDomains": ["example.com"],
			"i18n": {"defaultLocale": "en", "dir": "locales"}
		}`
		if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "main.js"), []byte(`console.log("ok");`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "locales", "en.json"), []byte(`{"name":"Preview EN","desc":"English description"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "locales", "zh-Hans.json"), []byte(`{"name":"预览插件","desc":"中文简介"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("# Preview EN\n\nEnglish guide."), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "README.zh-Hans.md"), []byte("# 预览插件\n\n中文使用说明。"), 0600); err != nil {
			t.Fatal(err)
		}
		var iconBuf bytes.Buffer
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		img.Set(0, 0, color.NRGBA{R: 255, G: 120, B: 40, A: 255})
		if err := png.Encode(&iconBuf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "icon.png"), iconBuf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}

		archive := filepath.Join(t.TempDir(), "preview-1.2.3.beeplugin")
		if err := PackPlugin(src, archive); err != nil {
			t.Fatal(err)
		}
		preview, err := InspectPackage(archive)
		if err != nil {
			t.Fatalf("InspectPackage: %v", err)
		}
		if preview.Manifest.Identifier != "org.example.preview" || preview.Manifest.Version != "1.2.3" {
			t.Fatalf("unexpected manifest: %+v", preview.Manifest)
		}
		if preview.ArchivePath != archive {
			t.Fatalf("ArchivePath = %q, want %q", preview.ArchivePath, archive)
		}
		if preview.IconImage() == nil {
			t.Fatal("expected decoded icon image")
		}
		if got := preview.Text("zh-Hans", preview.Manifest.Name); got != "预览插件" {
			t.Fatalf("zh-Hans name = %q, want 预览插件", got)
		}
		if got := preview.Text("en", preview.Manifest.Description); got != "English description" {
			t.Fatalf("en desc = %q, want English description", got)
		}
		if got := preview.ReadmeIn("zh-Hans"); got != "# 预览插件\n\n中文使用说明。" {
			t.Fatalf("zh-Hans README = %q", got)
		}
		if got := preview.ReadmeIn("en"); got != "# Preview EN\n\nEnglish guide." {
			t.Fatalf("en README = %q", got)
		}
	})

	t.Run("supports single wrapper directory archives", func(t *testing.T) {
		archive := filepath.Join(t.TempDir(), "wrapped.beeplugin")
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		add := func(name, body string) {
			t.Helper()
			w, err := z.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		add("repo-main/Info.json", `{"beeplayerApiVersion":2,"identifier":"org.example.wrapped","name":"Wrapped","version":"1.0.0","author":{"name":"A"},"entry":"main.js"}`)
		add("repo-main/main.js", `globalThis.ok = true;`)
		add("repo-main/README.md", "Wrapped guide")
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		preview, err := InspectPackage(archive)
		if err != nil {
			t.Fatalf("InspectPackage wrapped: %v", err)
		}
		if preview.Manifest.Identifier != "org.example.wrapped" {
			t.Fatalf("identifier = %q", preview.Manifest.Identifier)
		}
		if got := preview.ReadmeIn("en"); got != "Wrapped guide" {
			t.Fatalf("wrapped README = %q", got)
		}
	})

	t.Run("rejects unsafe traversal and missing entry", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "bad.beeplugin")
		if err := os.WriteFile(bad, []byte("not a zip"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectPackage(bad); err == nil {
			t.Fatal("expected error for non-zip")
		}

		missingEntry := filepath.Join(t.TempDir(), "missing-entry.beeplugin")
		f, err := os.Create(missingEntry)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		w, err := z.Create("Info.json")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"beeplayerApiVersion":2,"identifier":"org.example.missing","name":"Missing","version":"1.0.0","author":{"name":"A"},"entry":"main.js"}`))
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectPackage(missingEntry); err == nil {
			t.Fatal("expected error when entry script is missing")
		}
	})
}
