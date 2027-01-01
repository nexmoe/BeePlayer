// Surface: store Home charts.
package sourceplugin_test

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/plugin/testharness"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestHomeChartsBundle(t *testing.T) {
	t.Run("user gets the complete chart plugin from the store package", func(t *testing.T) {
		// Given the chart plugin packaged in the official store.
		store := sourceplugin.Store()
		catalog := store.StoreCatalog()
		idx := slices.IndexFunc(catalog, func(e plugin.StoreEntry) bool { return e.ID == "org.beeplayer.charts" })
		if idx < 0 || catalog[idx].Bundle != "charts.beeplugin" {
			t.Fatal("missing org.beeplayer.charts in store catalog")
		}
		raw, err := fs.ReadFile(store.BundledPackages, "charts.beeplugin")
		if err != nil {
			t.Fatal(err)
		}
		files, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		// When inspecting the shipped store package, all packaged locales
		// and adapters must be available, without shipping the test runner.
		for _, name := range []string{"Info.json", "main.js", "charts.js", "platforms.js", "locales/zh.json", "locales/en.json", "locales/ja.json", "locales/ko.json"} {
			if _, err := fs.Stat(files, name); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := fs.Stat(files, "tests"); err == nil {
			t.Fatal("store plugin package includes tests")
		}
		// Then the same source passes its language and customization scenarios.
		report, err := testharness.Run("bundles/charts", testharness.Options{})
		if err != nil || report.Failed != 0 || report.Passed == 0 {
			t.Fatalf("Home charts: %v, %+v", err, report)
		}
	})
}
