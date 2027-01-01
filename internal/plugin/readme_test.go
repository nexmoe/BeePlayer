package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginReadmeUsesBundleRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "README.md")
	if err := os.WriteFile(outside, []byte("outside the plugin"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "README.md")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "readme.txt"), []byte("Plugin help"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := (&ManagedPlugin{Root: root}).Readme(); got != "Plugin help" {
		t.Fatalf("Readme() = %q, want the plugin's readme.txt", got)
	}
}

func TestPluginReadmeLocalized(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "locales"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"README.md":             "# English default",
		"README.zh-Hans.md":     "# 简体中文说明",
		"README_ja.md":          "# 日本語ガイド",
		"locales/README.ko.md":  "# 한국어 안내",
		"Info.json":             `{"beeplayerApiVersion":2,"identifier":"org.test.i18n","name":"Test","version":"1.0.0","author":{"name":"BeePlayer"},"entry":"main.js","i18n":{"defaultLocale":"en","dir":"locales"}}`,
		"main.js":               "// noop\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	plug := &ManagedPlugin{
		Root: root,
		Manifest: Manifest{
			I18n: I18n{DefaultLocale: "en", Dir: "locales"},
		},
	}

	cases := []struct {
		locale string
		want   string
	}{
		{"", "# English default"},
		{"en", "# English default"},
		{"en-US", "# English default"},
		{"zh-Hans", "# 简体中文说明"},
		{"zh-CN", "# 简体中文说明"},
		{"zh_CN", "# 简体中文说明"},
		{"ja", "# 日本語ガイド"},
		{"ja-JP", "# 日本語ガイド"},
		{"ko", "# 한국어 안내"},
		{"ko-KR", "# 한국어 안내"},
		{"fr", "# English default"},
	}
	for _, tc := range cases {
		if got := plug.ReadmeIn(tc.locale); got != tc.want {
			t.Errorf("ReadmeIn(%q) = %q, want %q", tc.locale, got, tc.want)
		}
	}

	// Verify BundledReadmeIn against a packed .beeplugin archive.
	archiveDir := t.TempDir()
	archivePath := filepath.Join(archiveDir, "i18n.beeplugin")
	if err := PackPlugin(root, archivePath); err != nil {
		t.Fatal(err)
	}
	store := StoreClient{BundledPackages: os.DirFS(archiveDir)}
	entry := StoreEntry{ID: "org.test.i18n", Bundle: "i18n.beeplugin"}
	for _, tc := range cases {
		if got := store.BundledReadmeIn(entry, tc.locale); got != tc.want {
			t.Errorf("BundledReadmeIn(%q) = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestPluginReadmeExplicitEnglishOverridesDefault(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# 默认中文"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.en.md"), []byte("# English Guide"), 0o600); err != nil {
		t.Fatal(err)
	}
	plug := &ManagedPlugin{Root: root}
	if got := plug.ReadmeIn("en-US"); got != "# English Guide" {
		t.Fatalf("ReadmeIn(en-US) = %q, want # English Guide", got)
	}
	if got := plug.ReadmeIn("zh-Hans"); got != "# 默认中文" {
		t.Fatalf("ReadmeIn(zh-Hans) = %q, want # 默认中文", got)
	}
}

func TestStoreFetchReadme(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/test/plugin/readme":
			if r.Header.Get("Accept") != "application/vnd.github.raw+json" {
				t.Error("expected GitHub raw Markdown media type")
			}
			_, _ = w.Write([]byte("# Plugin help\n"))
		case "/repos/test/plugin/contents":
			_, _ = w.Write([]byte(`[
				{"name":"README.md","path":"README.md","type":"file"},
				{"name":"README_zh-CN.md","path":"README_zh-CN.md","type":"file"},
				{"name":"README.ja.md","path":"README.ja.md","type":"file"}
			]`))
		case "/repos/test/plugin/contents/README_zh-CN.md":
			if r.Header.Get("Accept") != "application/vnd.github.raw+json" {
				t.Error("expected GitHub raw Markdown media type for localized README")
			}
			_, _ = w.Write([]byte("# 插件帮助\n"))
		case "/repos/test/plugin/contents/README.ja.md":
			_, _ = w.Write([]byte("# プラグインヘルプ\n"))
		case "/repos/test/large/readme":
			_, _ = w.Write([]byte(strings.Repeat("x", maxPluginReadmeBytes+1)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store := StoreClient{GitHubAPIBase: server.URL, Client: server.Client()}
	ctx := context.Background()
	if got, err := store.FetchReadme(ctx, "https://github.com/test/plugin"); got != "# Plugin help" || err != nil {
		t.Fatalf("FetchReadme() = %q, %v", got, err)
	}
	if got, err := store.FetchReadmeIn(ctx, "https://github.com/test/plugin", "zh-Hans"); got != "# 插件帮助" || err != nil {
		t.Fatalf("FetchReadmeIn(zh-Hans) = %q, %v", got, err)
	}
	if got, err := store.FetchReadmeIn(ctx, "https://github.com/test/plugin", "ja-JP"); got != "# プラグインヘルプ" || err != nil {
		t.Fatalf("FetchReadmeIn(ja-JP) = %q, %v", got, err)
	}
	if got, err := store.FetchReadmeIn(ctx, "https://github.com/test/plugin", "ko"); got != "# Plugin help" || err != nil {
		t.Fatalf("FetchReadmeIn(ko fallback) = %q, %v", got, err)
	}
	if got, err := store.FetchReadme(ctx, "test/missing"); got != "" || err != nil {
		t.Fatalf("missing README = %q, %v", got, err)
	}
	if got, err := store.FetchReadme(ctx, "test/large"); got != "" || err == nil {
		t.Fatalf("oversized README returned %d bytes, err = %v", len(got), err)
	}
}
