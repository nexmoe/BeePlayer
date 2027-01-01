package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"strings"
)

// Both the reference and the eventual read are rooted at the active plugin's
// artwork directory. No filesystem path or plugin ID comes from a media item.
func (a *Application) openPluginArtwork(id, name string) (*os.File, error) {
	rel, ok := strings.CutPrefix(name, "artwork/")
	if !ok || !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\:?#") || a.Plugins == nil {
		return nil, fs.ErrInvalid
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".jpg", ".jpeg", ".webp", ".png", ".gif":
	default:
		return nil, fs.ErrInvalid
	}
	for _, p := range a.Plugins.Plugins() {
		if p.Manifest.Identifier != id || !p.Available() {
			continue
		}
		// OpenRoot keeps a symlink in the development checkout inside its root.
		root, err := os.OpenRoot(p.Root)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		assets, err := root.OpenRoot("artwork")
		if err != nil {
			return nil, err
		}
		defer assets.Close()
		f, err := assets.Open(rel)
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
			f.Close()
			return nil, fs.ErrInvalid
		}
		return f, nil
	}
	return nil, fs.ErrNotExist
}

func (a *Application) pluginArtworkKey(id, name string) string {
	f, err := a.openPluginArtwork(id, name)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	// Refresh development images on rescan even without a manifest version bump.
	version := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d", f.Name(), info.Size(), info.ModTime().UnixNano())))
	return fmt.Sprintf("plugin-art:%s/%s?v=%x", url.PathEscape(id), url.PathEscape(name), version[:12])
}

func (a *Application) loadPluginArtwork(ctx context.Context, id, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := a.openPluginArtwork(id, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 8<<20))
}
