package sourceplugin_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestStudioAssetsPresentation(t *testing.T) {
	archive := filepath.Join("store", "studio.beeplugin")
	preview, err := plugin.InspectPackage(archive)
	if err != nil {
		t.Fatalf("InspectPackage(%s): %v", archive, err)
	}
	for _, locale := range []string{"en", "zh-Hans", "ja", "ko"} {
		view := preview.Presentation(locale)
		if view.Description == "" {
			t.Errorf("%s: missing Studio description", locale)
		}
		if view.ScreenshotCount != 1 {
			t.Fatalf("%s: ScreenshotCount = %d, want 1", locale, view.ScreenshotCount)
		}
		img := view.Screenshot(0)
		if img == nil {
			t.Fatalf("%s: Screenshot(0) returned nil", locale)
		}
		if w, h := img.Bounds().Dx(), img.Bounds().Dy(); w < 900 || w > 1150 || h <= 0 {
			t.Errorf("%s: unexpected Studio screenshot dimensions %dx%d", locale, w, h)
		}
	}

	catalog := sourceplugin.Store().StoreCatalog()
	idx := slices.IndexFunc(catalog, func(e plugin.StoreEntry) bool {
		return e.ID == plugin.StudioID
	})
	if idx < 0 {
		t.Fatalf("missing %s in StoreCatalog", plugin.StudioID)
	}
	for _, locale := range []string{"en", "zh-Hans", "ja", "ko"} {
		storeView := catalog[idx].Presentation(locale)
		if storeView.Description == "" || storeView.ScreenshotCount != 1 || storeView.Screenshot(0) == nil {
			t.Fatalf("%s: StoreCatalog studio presentation missing: %+v", locale, storeView)
		}
	}
}

func TestBilibiliPGCPackageScreenshot(t *testing.T) {
	archive := filepath.Join("store", "bilibili-pgc.beeplugin")
	preview, err := plugin.InspectPackage(archive)
	if err != nil {
		t.Fatalf("InspectPackage(%s): %v", archive, err)
	}
	view := preview.Presentation("zh-Hans")
	if view.ScreenshotCount != 1 {
		t.Fatalf("InspectPackage Presentation(zh-Hans).ScreenshotCount = %d, want 1", view.ScreenshotCount)
	}
	img := view.Screenshot(0)
	if img == nil {
		t.Fatal("InspectPackage Presentation(zh-Hans).Screenshot(0) returned nil")
	}
	if w, h := img.Bounds().Dx(), img.Bounds().Dy(); w < 900 || w > 1150 || h <= 0 {
		t.Errorf("unexpected bilibili-pgc screenshot dimensions %dx%d", w, h)
	}

	catalog := sourceplugin.Store().StoreCatalog()
	idx := slices.IndexFunc(catalog, func(e plugin.StoreEntry) bool {
		return e.ID == "io.beeplayer.scraper.bilibili-pgc"
	})
	if idx < 0 {
		t.Fatal("missing io.beeplayer.scraper.bilibili-pgc in StoreCatalog")
	}
	storeView := catalog[idx].Presentation("zh-Hans")
	if storeView.ScreenshotCount != 1 || storeView.Screenshot(0) == nil {
		t.Fatalf("StoreCatalog bilibili-pgc screenshot missing: count=%d", storeView.ScreenshotCount)
	}
}
