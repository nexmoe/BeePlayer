package download

import (
	"context"
	"io/fs"
	"path"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// CheckMedia probes a single media selection without creating a task or progress record.
// Native providers already represent files. Plugin playback can return an
// adaptive or live stream even when Stat reports a regular file.
func CheckMedia(ctx context.Context, p vfs.Provider, name, route string) error {
	e, err := p.Stat(ctx, name)
	if err != nil {
		return err
	}
	if e.IsDir {
		return fs.ErrInvalid
	}
	e.Path = name
	return checkEntry(ctx, p, &e, route)
}

func checkEntry(ctx context.Context, p vfs.Provider, e *vfs.Entry, route string) error {
	if e.Live {
		return fs.ErrInvalid
	}
	switch strings.ToLower(path.Ext(e.Path)) {
	case ".m3u8", ".m3u", ".mpd", ".strm", ".pls":
		return fs.ErrInvalid
	}
	ps, plugin := p.(*vfs.PluginSource)
	if !plugin {
		if route != "" {
			return fs.ErrInvalid
		}
		return nil
	}
	stream, size, err := ps.OpenDownloadRange(ctx, e.Path, route, 0, 512)
	if err != nil {
		return err
	}
	pluginObject(e, route, size)
	return stream.Close()
}

// An opaque playback route has no stable entity tag. Keep the existing
// resume behavior for ordinary plugin files with a strong HTTP validator.
func pluginObject(e *vfs.Entry, route string, size int64) {
	if route != "" || e.Size <= 0 || len(e.ETag) < 2 || e.ETag[0] != '"' || e.ETag[len(e.ETag)-1] != '"' || strings.ContainsAny(e.ETag, "?&#=\r\n") {
		e.ETag = ""
		e.Size = size
	}
	if e.Size <= 0 {
		e.Size = -1
	}
}
