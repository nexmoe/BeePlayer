package model

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// System drag adapters can decode file URLs before delivery. Exercise both
// representations here, including non-local URLs the OS will not offer as files.
func TestLocalPluginPackages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "示例 %20 #1.BEEPLUGIN")
	uri := filepath.ToSlash(path)
	if !strings.HasPrefix(uri, "/") {
		uri = "/" + uri
	}
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"user opens a local archive with literal percent signs", path, path},
		{"user opens an escaped local file URL", (&url.URL{Scheme: "file", Path: uri}).String(), path},
		{"user opens a localhost file URL", (&url.URL{Scheme: "file", Host: "localhost", Path: uri}).String(), path},
		{"user opens a relative package", " demo.beeplugin ", "demo.beeplugin"},
		{"user drops a remote URL without entering the local installer", "https://example.org/demo.beeplugin", ""},
		{"user drops a remote file URL without entering the local installer", "file://remote/share/demo.beeplugin", ""},
		{"user drops a URL with a single-letter scheme", "x://host/demo.beeplugin", ""},
		{"user drops a malformed file URL", "file:///%zz/demo.beeplugin", ""},
		{"user drops an empty item", " ", ""},
		{"user opens a development link", "demo.beeplugin-dev", ""},
		{"user opens a media file inside a similarly named directory", "demo.beeplugin/trailer.mp4", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a path or URL offered by the operating system.
			// When BeePlayer decides whether to offer installation.
			got, ok := PluginPackagePath(tc.raw)
			// Then only a local archive is selected and its name is preserved exactly.
			if ok != (tc.want != "") || got != tc.want {
				t.Fatalf("package for %q = %q, %v, want %q", tc.raw, got, ok, tc.want)
			}
		})
	}
}
