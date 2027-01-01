package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleasePresentation(t *testing.T) {
	t.Run("user can read localized notes and preview the bundled HDR panel without installing the plugin", func(t *testing.T) {
		// Given the actual package distributed with the desktop store.
		const id = "beeplayer.ext.hdr-scopes"
		dir := filepath.Join("..", "sourceplugin", "store")
		client := StoreClient{BundledPackages: os.DirFS(dir), BundledEntries: []StoreEntry{{ID: id, Bundle: "hdr-scopes.beeplugin"}}}
		// When the user previews it in a region that inherits its parent language.
		entry := client.StoreCatalog()[0]
		zh := entry.Presentation("zh-Hans-CN")
		en := entry.Presentation("en-US")
		// Then the notes and introduction are translated and the artwork matches the original file.
		if zh.Version == "" || zh.Description == en.Description || zh.Changelog == en.Changelog || !strings.Contains(en.Changelog, "scopes") || !strings.Contains(zh.Description, "HDR") || zh.ScreenshotCount != 1 {
			t.Fatalf("English %q, Chinese %q", en.Changelog, zh.Changelog)
		}
		img := zh.Screenshot(0)
		if img == nil || img.Bounds().Dx() < 300 || img.Bounds().Dy() < 300 {
			t.Fatal("missing HDR panel")
		}
		preview, err := InspectPackage(filepath.Join(dir, entry.Bundle))
		if err != nil {
			t.Fatal(err)
		}
		local := preview.Presentation("zh-Hans")
		if local.Description != zh.Description || local.Changelog != zh.Changelog || local.Screenshot(0) == nil {
			t.Fatal("preview differs from package")
		}
	})
	t.Run("user does not load external URLs or malformed catalog media", func(t *testing.T) {
		// Given a single-version listing with unavailable artwork.
		var entry StoreEntry
		if err := json.Unmarshal([]byte(`{"id":"org.example.video","name":"Demo","version":"1.0","desc":"Works offline","notes":"Adds filters","screenshots":["https://example.org/tracker.jpg","data:image/png;base64,!!!","data:image/svg+xml;base64,PHN2Zy8+"]}`), &entry); err != nil {
			t.Fatal(err)
		}
		// When the listing is opened without installing the package.
		v := entry.Presentation("en")
		// Then none of these references become images and the plain text remains useful.
		if v.ScreenshotCount != 3 || v.Description != "Works offline" || v.Changelog != "Adds filters" {
			t.Fatal("listing missing")
		}
		for i := 0; i < v.ScreenshotCount; i++ {
			if v.Screenshot(i) != nil {
				t.Fatal("unsafe catalog image", i)
			}
		}
	})
	t.Run("user sees the selected release in the store and the verified package at confirmation", func(t *testing.T) {
		// Given a real catalog with different artwork for two releases and a localizable manifest.
		const id = "org.example.cinema"
		src := installV2(t, t.TempDir(), id, `,"description":"Browse","changelog":"New layout","screenshots":["home.png"]`, "// no-op")
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 64, 34))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "home.png"), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		d := t.TempDir()
		file := filepath.Join(d, "cinema.beeplugin")
		if err := PackPlugin(src, file); err != nil {
			t.Fatal(err)
		}
		archive, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewTLSServer(http.FileServer(http.Dir(d)))
		defer server.Close()
		m, err := InspectPackage(file)
		if err != nil {
			t.Fatal(err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(archive))
		raw := fmt.Sprintf(`[{"id":%q,"name":"Cinema","desc":"All releases","notes":"stale","screenshots":["https://example.org/old.png"],"releases":[{"version":"1.2.3","url":%q,"sha256":%q,"screenshots":["data:image/png;base64,%s"],"notes":"Catalog notes","publishedAt":"2026-04-02","manifest":%s},{"version":"1.0.0","notes":"First release"}]}]`, id, server.URL+"/cinema.beeplugin", digest, base64.StdEncoding.EncodeToString(buf.Bytes()), mustEncodeManifest(t, m.Manifest))
		if err = os.WriteFile(filepath.Join(d, "store.json"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		store := StoreClient{URL: server.URL + "/store.json", Client: server.Client()}
		mgr := testManager(t, t.TempDir(), InstanceOptions{BeePlayerVersion: CapabilityHostVersion})
		// When the user compares the suggested release to a historical one and previews the actual download.
		ctx := context.Background()
		entries, err := store.Fetch(ctx)
		if err != nil || len(entries) != 1 {
			t.Fatal(err, len(entries))
		}
		entry, _ := store.Recommend(entries[0], mgr)
		view := entry.Presentation("en")
		old := entry.Release(entry.Releases[1]).Presentation("en")
		plan, err := store.Prepare(ctx, entry, mgr)
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Close()
		checked := plan.Presentation("en")
		// Then only the correct image and release notes are shown at each step without installation.
		if view.Description != "Browse" || view.Changelog != "Catalog notes" || view.PublishedAt != "2026-04-02" || old.Description != "All releases" || old.Changelog != "First release" || old.ScreenshotCount != 0 || checked.Changelog != "New layout" || mgr.Plugin(id) != nil {
			t.Fatal("mixed versions or sources", view.Changelog, old.Changelog, checked.Changelog)
		}
		for _, p := range []Presentation{view, checked} {
			if shot := p.Screenshot(0); shot == nil || shot.Bounds() != image.Rect(0, 0, 64, 34) || p.Screenshot(-1) != nil || p.Screenshot(1) != nil {
				t.Fatal("invalid screenshot bounds")
			}
		}
	})
	t.Run("user can read release notes despite a damaged or inaccessible image", func(t *testing.T) {
		// Given a plugin with missing, invalid, oversized, and valid local media.
		dir := t.TempDir()
		const id = "org.example.offline"
		root := installV2(t, dir, id, `,"changelog":"Works offline","screenshots":["missing.png","bad.jpg","huge.png","outside.png","ok.png"]`, "// no-op")
		if err := os.WriteFile(filepath.Join(root, "bad.jpg"), []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		for _, width := range []int{4097, 48} {
			b.Reset()
			if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 2))); err != nil {
				t.Fatal(err)
			}
			name := "ok.png"
			if width > 4096 {
				name = "huge.png"
			}
			if err := os.WriteFile(filepath.Join(root, name), b.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
		outside := filepath.Join(t.TempDir(), "personal.png")
		if err := os.WriteFile(outside, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "outside.png")); err != nil {
			t.Log("symlink unavailable", err)
		}
		// When the user opens the installed plugin and pages through its screenshots.
		m := testManager(t, dir, InstanceOptions{})
		view := m.Plugin(id).Presentation("en")
		// Then unsafe images are not read and the remaining metadata still works.
		if view.Changelog != "Works offline" || view.ScreenshotCount != 5 || view.Screenshot(4) == nil {
			t.Fatal("missing content")
		}
		for i := 0; i < 4; i++ {
			if view.Screenshot(i) != nil {
				t.Fatalf("unsafe screenshot %d", i)
			}
		}
		if err := PackPlugin(root, filepath.Join(t.TempDir(), "invalid.beeplugin")); err == nil || !strings.Contains(err.Error(), "missing.png") {
			t.Fatalf("unexpected packaging result: %v", err)
		}
	})
	t.Run("user can keep legacy plugins but cannot publish unsafe screenshot paths", func(t *testing.T) {
		// Given a v1 plugin with private fields and v2 manifests with unsafe declarations.
		const header = `{"name":"Gallery","identifier":"org.example.gallery","author":{"name":"A"},"entry":"main.js","version":"1.0.0",`
		// When the user imports a legacy package.
		old, err := ParseManifest(strings.NewReader(header + `"beeplayerApiVersion":1,"screenshots":{"unrelated":true},"changelog":["custom"]}`))
		// Then the private data has no effect, and v2 author errors identify the problematic field.
		if err != nil || len(old.Screenshots) != 0 || old.Changelog != "" {
			t.Fatal(err, old.Screenshots)
		}
		for _, list := range []string{`["../picture.png"]`, `["/picture.png"]`, `["https://example.org/a.png"]`, `["a.svg"]`, `["a.png","a.png"]`, `["1.png","2.png","3.png","4.png","5.png","6.png","7.png","8.png","9.png"]`} {
			if _, err := ParseManifest(strings.NewReader(header + `"beeplayerApiVersion":2,"screenshots":` + list + "}")); err == nil || !strings.Contains(err.Error(), "screenshots") {
				t.Fatal(list, err)
			}
		}
	})
}
func mustEncodeManifest(t *testing.T, m Manifest) string {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
