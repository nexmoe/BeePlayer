package plugin

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
)

const maxPluginIconBytes = 512 << 10
const maxPluginIconSize = 1024

func validPluginIconPath(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, ":\\") {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg":
		return true
	default:
		return false
	}
}

func decodePluginIcon(reader io.Reader) image.Image {
	data, err := io.ReadAll(io.LimitReader(reader, maxPluginIconBytes+1))
	if err != nil || len(data) > maxPluginIconBytes {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") ||
		cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPluginIconSize || cfg.Height > maxPluginIconSize {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

func embeddedPluginIcon(files fs.FS, name string) func() image.Image {
	if files == nil || !validPluginIconPath(name) {
		return nil
	}
	return sync.OnceValue(func() image.Image {
		file, err := files.Open(name)
		if err != nil {
			return nil
		}
		defer file.Close()
		return decodePluginIcon(file)
	})
}

func folderPluginIcon(root, name string) func() image.Image {
	if root == "" || !validPluginIconPath(name) {
		return nil
	}
	return sync.OnceValue(func() image.Image {
		dir, err := os.OpenRoot(root)
		if err != nil {
			return nil
		}
		defer dir.Close()
		stat, err := dir.Stat(name)
		if err != nil || !stat.Mode().IsRegular() {
			return nil
		}
		file, err := dir.Open(name)
		if err != nil {
			return nil
		}
		defer file.Close()
		return decodePluginIcon(file)
	})
}

// IconImage returns the decoded icon declared by an installed plugin.
func (p *ManagedPlugin) IconImage() image.Image {
	if p == nil || p.icon == nil {
		return nil
	}
	return p.icon()
}

// IconImage returns the icon published with a store plugin.
func (e StoreEntry) IconImage() image.Image {
	if e.icon != nil {
		return e.icon()
	}
	return entryDataIcon(e.IconData)
}

func entryDataIcon(value string) image.Image {
	prefix, encoded, ok := strings.Cut(value, ",")
	if !ok || (prefix != "data:image/png;base64" && prefix != "data:image/jpeg;base64") ||
		len(encoded) > base64.StdEncoding.EncodedLen(maxPluginIconBytes) {
		return nil
	}
	return decodePluginIcon(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
}

func bundledPluginIcon(packages fs.FS, entry StoreEntry) image.Image {
	data, err := fs.ReadFile(packages, entry.Bundle)
	if err != nil {
		return nil
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil
	}
	info, err := archive.Open("Info.json")
	if err != nil {
		return nil
	}
	manifest, err := ParseManifest(info)
	_ = info.Close()
	if err != nil || manifest.Identifier != entry.ID || manifest.Icon == "" {
		return nil
	}
	file, err := archive.Open(manifest.Icon)
	if err != nil {
		return nil
	}
	defer file.Close()
	return decodePluginIcon(file)
}

// InstalledIcon returns a local icon, with the published icon for older releases
// of the same packaged plugin during the upgrade from manifests without icons.
func (e StoreEntry) InstalledIcon(p *ManagedPlugin) image.Image {
	if img := p.IconImage(); img != nil {
		return img
	}
	if p != nil && !p.Development && !p.IsExternal && p.Manifest.Icon == "" && p.Manifest.Identifier == e.ID &&
		e.Bundle != "" && IsNewerVersion(e.Version, p.Manifest.Version) {
		return e.IconImage()
	}
	return nil
}

// StoreCatalog returns local listings with lazily decoded icons from their packages.
func (s StoreClient) StoreCatalog() []StoreEntry {
	if s.CatalogCache != nil {
		return s.CatalogCache()
	}
	return s.BuildStoreCatalog()
}

// BuildStoreCatalog reads bundled metadata and binds lazy icon decoders.
func (s StoreClient) BuildStoreCatalog() []StoreEntry {
	entries := make([]StoreEntry, 0, len(s.BundledEntries))
	for _, entry := range s.BundledEntries {
		if s.BundledPackages != nil && fs.ValidPath(entry.Bundle) && entry.Bundle != "." {
			if entry.Manifest == nil {
				entry = readBundleMetadata(s.BundledPackages, entry)
			}
			entry.bindBundlePresentation(s.BundledPackages)
			packageEntry := entry
			entry.icon = sync.OnceValue(func() image.Image {
				return bundledPluginIcon(s.BundledPackages, packageEntry)
			})
		}
		entries = append(entries, entry)
	}
	return entries
}
