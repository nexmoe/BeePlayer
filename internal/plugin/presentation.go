package plugin

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
)

const (
	MaxScreenshots      = 8
	maxScreenshotBytes  = 4 << 20
	maxScreenshotSide   = 4096
	maxScreenshotPixels = 4096 * 2160
)

// Presentation describes one release. Images are decoded on demand, never
// when opening the store, searching the list, or starting the plugin.
type Presentation struct {
	Description, Changelog, Version, PublishedAt string
	ScreenshotCount                              int
	load                                         func(int) image.Image
}

func (p Presentation) Screenshot(index int) image.Image {
	if index < 0 || index >= p.ScreenshotCount || p.load == nil {
		return nil
	}
	return p.load(index)
}

func validateScreenshotPaths(names []string) error {
	if len(names) > MaxScreenshots {
		return fmt.Errorf("screenshots: expected at most %d images", MaxScreenshots)
	}
	for i, name := range names {
		if !validPluginIconPath(name) || strings.ContainsRune(name, 0) || slices.Contains(names[:i], name) {
			return fmt.Errorf("screenshots[%d]: expected a unique PNG or JPEG path inside the plugin, got %q", i, name)
		}
	}
	return nil
}

// CheckScreenshot checks the file contents as well as the declaration. A
// broken optional preview on an already distributed package is non-fatal.
func CheckScreenshot(files fs.FS, name string) error {
	if fileScreenshot(files, name) == nil {
		return fmt.Errorf("invalid screenshot %q: expected an in-bundle PNG or JPEG up to 4 MiB, 4096 pixels per side and %d pixels total", name, maxScreenshotPixels)
	}
	return nil
}

func fileScreenshot(files fs.FS, name string) image.Image {
	if files == nil || !validPluginIconPath(name) {
		return nil
	}
	info, err := fs.Stat(files, name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScreenshotBytes {
		return nil
	}
	f, err := files.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	return decodeScreenshot(f)
}

func decodeScreenshot(r io.Reader) image.Image {
	data, err := io.ReadAll(io.LimitReader(r, maxScreenshotBytes+1))
	if err != nil || len(data) > maxScreenshotBytes {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxScreenshotSide || cfg.Height > maxScreenshotSide || cfg.Width*cfg.Height > maxScreenshotPixels {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

func catalogScreenshot(data string) image.Image {
	prefix, body, ok := strings.Cut(data, ",")
	if !ok || (prefix != "data:image/png;base64" && prefix != "data:image/jpeg;base64") || len(body) > base64.StdEncoding.EncodedLen(maxScreenshotBytes) {
		return nil
	}
	return decodeScreenshot(base64.NewDecoder(base64.StdEncoding, strings.NewReader(body)))
}

func plainLabel(s string) string {
	if strings.HasPrefix(s, "$t:") {
		return ""
	}
	return strings.TrimSpace(s)
}

func packagePresentation(m Manifest, locale string, resolve func(string, string) string, load func(string) image.Image) Presentation {
	label := func(s string) string {
		v := resolve(locale, s)
		if key, ok := strings.CutPrefix(s, "$t:"); ok && key == v {
			return ""
		}
		return strings.TrimSpace(v)
	}
	return Presentation{Version: m.Version, Description: label(m.Description), Changelog: label(m.Changelog),
		ScreenshotCount: min(len(m.Screenshots), MaxScreenshots), load: func(i int) image.Image { return load(m.Screenshots[i]) }}
}

func (p *ManagedPlugin) Presentation(locale string) Presentation {
	return packagePresentation(p.Manifest, locale, p.Text, func(name string) image.Image {
		if p.Builtin {
			return fileScreenshot(p.assets, name)
		}
		root, err := os.OpenRoot(p.Root)
		if err != nil {
			return nil
		}
		defer root.Close()
		return fileScreenshot(root.FS(), name)
	})
}

func (p *PackagePreview) Presentation(locale string) Presentation {
	return packagePresentation(p.Manifest, locale, p.Text, func(name string) image.Image {
		if !validPluginIconPath(name) {
			return nil
		}
		z, err := zip.OpenReader(p.ArchivePath)
		if err != nil {
			return nil
		}
		defer z.Close()
		return fileScreenshot(&z.Reader, path.Join(p.contentDir, name))
	})
}

func (p *InstallPlan) Presentation(locale string) Presentation {
	if p.preview == nil {
		return Presentation{}
	}
	view := p.preview.Presentation(locale)
	listing := p.entry.Presentation(locale)
	view.PublishedAt = listing.PublishedAt
	view.Description = cmp.Or(view.Description, listing.Description)
	view.Changelog = cmp.Or(view.Changelog, listing.Changelog)
	if view.ScreenshotCount == 0 {
		view.ScreenshotCount, view.load = listing.ScreenshotCount, listing.load
	}
	return view
}

func (e *StoreEntry) bindBundlePresentation(files fs.FS) {
	if e.Manifest == nil || e.ID != e.Manifest.Identifier {
		return
	}
	e.bundleFiles = files
	config, bundle := e.Manifest.I18n, e.Bundle
	e.bundleText = NewLocalizer(config, func(name string) ([]byte, error) {
		z := openBundleFiles(files, bundle)
		if z == nil {
			return nil, os.ErrInvalid
		}
		f, err := z.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, 1<<20))
	})
}

func openBundleFiles(files fs.FS, bundle string) fs.FS {
	data, err := fs.ReadFile(files, bundle)
	if err != nil {
		return nil
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil
	}
	return z
}

// Catalog text belongs to the host locale. A package's $t: references
// are resolved only against its own locale files, never the host catalog.
func (e StoreEntry) Presentation(locale string) Presentation {
	label := func(s string) string {
		if key, ok := strings.CutPrefix(s, "$t:"); ok {
			return i18n.In(locale, key)
		}
		return strings.TrimSpace(s)
	}
	view := Presentation{Description: label(e.Description), Changelog: label(e.Notes), Version: e.Version, PublishedAt: e.PublishedAt}
	if m := e.Manifest; m != nil && m.Identifier == e.ID && (m.Version == e.Version || e.Version == "") {
		if view.Version == "" {
			view.Version = m.Version
		}
		if e.bundleFiles != nil {
			pkg := packagePresentation(*m, locale, e.bundleText.Text, func(name string) image.Image { return fileScreenshot(openBundleFiles(e.bundleFiles, e.Bundle), name) })
			view.Description = cmp.Or(view.Description, pkg.Description)
			view.Changelog = cmp.Or(view.Changelog, pkg.Changelog)
			view.ScreenshotCount, view.load = pkg.ScreenshotCount, pkg.load
		} else {
			view.Description = cmp.Or(view.Description, plainLabel(m.Description))
			view.Changelog = cmp.Or(view.Changelog, plainLabel(m.Changelog))
		}
	}
	if len(e.Screenshots) > 0 {
		view.ScreenshotCount = min(len(e.Screenshots), MaxScreenshots)
		view.load = func(i int) image.Image { return catalogScreenshot(e.Screenshots[i]) }
	}
	return view
}
