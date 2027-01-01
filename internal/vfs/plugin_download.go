package vfs

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

type downloadRouteKey struct{}

// DownloadRoute is the user's public route label, shared with the plugin
// playback resolver. A retry always resolves fresh credentials.
func DownloadRoute(ctx context.Context) string {
	route, _ := ctx.Value(downloadRouteKey{}).(string)
	return route
}

func ValidDownloadRoute(route string) bool {
	return route == "" || validLibraryLabel(route) && ValidCatalogID(route) && !strings.ContainsAny(route, "=%")
}

// OpenDownloadRange uses the same allowlist, headers and redirect policy as
// playback. Direct playback can be a single media object or a manifest.
func (s *PluginSource) OpenDownloadRange(ctx context.Context, name, route string, offset, length int64) (ReadSeekCloser, int64, error) {
	if !ValidDownloadRoute(route) || !ValidCatalogPath(name) {
		return nil, 0, fs.ErrInvalid
	}
	ctx = context.WithValue(ctx, downloadRouteKey{}, route)
	stream, err := s.ResolvePlaybackStream(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	if route != "" && stream.SourceLabel != "" && stream.SourceLabel != route {
		return nil, 0, fs.ErrNotExist
	}
	stream.Direct = false
	if stream.IsAdaptiveManifest() || stream.AdFilter != nil || len(stream.Variants) > 0 {
		return nil, 0, fs.ErrInvalid
	}
	r, size, err := s.openStreamRange(ctx, stream, offset, length, true)
	if err == nil && size <= 0 {
		r.Close()
		return nil, 0, fs.ErrInvalid
	}
	return r, size, err
}

type downloadBody struct {
	*bufio.Reader
	io.Closer
}

// Check the response itself, including redirects and endpoints with opaque
// filenames. Peek preserves the prefix for the transfer.
func checkDownloadBody(resp *http.Response, start int64) error {
	typ := strings.ToLower(resp.Header.Get("Content-Type"))
	switch strings.ToLower(path.Ext(resp.Request.URL.Path)) {
	case ".m3u", ".m3u8", ".mpd", ".strm", ".pls":
		return fs.ErrInvalid
	}
	if strings.HasPrefix(typ, "text/") || strings.Contains(typ, "json") || strings.Contains(typ, "xml") || strings.Contains(typ, "mpegurl") || strings.HasPrefix(typ, "image/") {
		return fs.ErrInvalid
	}
	if start != 0 {
		return nil
	}
	body := bufio.NewReader(resp.Body)
	prefix, err := body.Peek(512)
	if err != nil && err != io.EOF {
		return err
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(prefix, []byte{0xef, 0xbb, 0xbf}))
	if len(data) == 0 || bytes.HasPrefix(data, []byte("#EXTM3U")) || bytes.HasPrefix(data, []byte("<")) || bytes.HasPrefix(data, []byte("{")) || bytes.HasPrefix(data, []byte("[playlist]")) {
		return fs.ErrInvalid
	}
	resp.Body = downloadBody{body, resp.Body}
	return nil
}
