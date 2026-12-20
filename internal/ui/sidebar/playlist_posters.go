package sidebar

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	_ "golang.org/x/image/webp"
)

const (
	// Match InitialWindow's recentPosterWidth so Welcome cards and the Playlist
	// sidebar share identical ffmpeg.ThumbnailCache keys with instant disk hits.
	playlistPosterWidth      = 360
	playlistPosterMaxMemory  = 128
	playlistPosterConcurrent = 3
)

type playlistPosterEntry struct {
	bmp    *ui.Bitmap
	failed bool
}

// PlaylistPosterLoaderFunc overrides playlist cover extraction in headless tests.
type PlaylistPosterLoaderFunc func(ctx context.Context, item model.PlaylistItem) (model.Thumbnail, bool)

type playlistPosterLoader struct {
	mu       sync.Mutex
	ff       *ffmpeg.Controller
	cache    *ffmpeg.ThumbnailCache
	custom   PlaylistPosterLoaderFunc
	posters  map[string]playlistPosterEntry
	order    []string
	inFlight map[string][]func(*ui.Bitmap)
	sem      chan struct{}
}

func newPlaylistPosterLoader(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) *playlistPosterLoader {
	return &playlistPosterLoader{
		ff:       ff,
		cache:    cache,
		posters:  make(map[string]playlistPosterEntry),
		inFlight: make(map[string][]func(*ui.Bitmap)),
		sem:      make(chan struct{}, playlistPosterConcurrent),
	}
}

func (l *playlistPosterLoader) setProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	l.mu.Lock()
	l.ff = ff
	if cache != nil {
		l.cache = cache
	}
	// Clear prior negative cache entries so items can load once a provider is attached.
	for k, v := range l.posters {
		if v.failed {
			delete(l.posters, k)
		}
	}
	l.mu.Unlock()
}

func (l *playlistPosterLoader) setFFmpeg(ff *ffmpeg.Controller) {
	l.setProvider(ff, nil)
}

func (l *playlistPosterLoader) setCustom(fn PlaylistPosterLoaderFunc) {
	l.mu.Lock()
	l.custom = fn
	clear(l.posters)
	l.order = nil
	l.mu.Unlock()
}

func (l *playlistPosterLoader) peek(rawPath string) (*ui.Bitmap, bool) {
	if l == nil || rawPath == "" {
		return nil, false
	}
	l.mu.Lock()
	entry, ok := l.posters[rawPath]
	l.mu.Unlock()
	if !ok {
		return nil, false
	}
	return entry.bmp, true
}

func (l *playlistPosterLoader) canLoad(item model.PlaylistItem, currentArtwork []byte) bool {
	if l == nil || item.Filename == "" {
		return false
	}
	l.mu.Lock()
	hasCustom := l.custom != nil
	hasProvider := l.ff != nil || l.cache != nil
	l.mu.Unlock()
	if hasCustom {
		return true
	}
	if item.IsCurrent && len(currentArtwork) > 0 {
		return true
	}
	if item.IsNetwork {
		return false
	}
	if _, ok := localPlaylistPath(item.Filename); !ok {
		return false
	}
	return hasProvider
}

func (l *playlistPosterLoader) request(ctx context.Context, item model.PlaylistItem, currentArtwork []byte, done func(*ui.Bitmap)) {
	if l == nil || item.Filename == "" || done == nil {
		return
	}
	key := item.Filename
	l.mu.Lock()
	if cached, ok := l.posters[key]; ok {
		l.mu.Unlock()
		if cached.bmp != nil {
			done(cached.bmp)
		}
		return
	}
	if waiters, pending := l.inFlight[key]; pending {
		l.inFlight[key] = append(waiters, done)
		l.mu.Unlock()
		return
	}
	l.inFlight[key] = []func(*ui.Bitmap){done}
	l.mu.Unlock()

	artCopy := bytes.Clone(currentArtwork)
	go func() {
		var bmp *ui.Bitmap
		cancelled := false

		select {
		case l.sem <- struct{}{}:
			defer func() { <-l.sem }()
			thumb, ok := l.load(ctx, item, artCopy)
			if ctx.Err() != nil {
				cancelled = true
			} else if ok {
				bmp = components.ThumbnailToBitmap(&thumb)
			}
		case <-ctx.Done():
			cancelled = true
		}

		l.mu.Lock()
		waiters := l.inFlight[key]
		delete(l.inFlight, key)
		if !cancelled {
			if _, exists := l.posters[key]; !exists {
				if len(l.order) >= playlistPosterMaxMemory {
					evict := l.order[0]
					l.order = l.order[1:]
					delete(l.posters, evict)
				}
				l.order = append(l.order, key)
			}
			l.posters[key] = playlistPosterEntry{bmp: bmp, failed: bmp == nil}
		}
		l.mu.Unlock()

		if !cancelled && bmp != nil {
			for _, cb := range waiters {
				cb(bmp)
			}
		}
	}()
}

func (l *playlistPosterLoader) load(ctx context.Context, item model.PlaylistItem, currentArtwork []byte) (model.Thumbnail, bool) {
	l.mu.Lock()
	custom := l.custom
	ff := l.ff
	cache := l.cache
	l.mu.Unlock()

	if custom != nil {
		return custom(ctx, item)
	}
	if item.IsCurrent && len(currentArtwork) > 0 {
		if thumb, ok := decodeCoverImageBytes(currentArtwork); ok {
			return thumb, true
		}
	}
	if item.IsNetwork {
		return model.Thumbnail{}, false
	}
	path, ok := localPlaylistPath(item.Filename)
	if !ok {
		return model.Thumbnail{}, false
	}

	posterKey, keyErr := ffmpeg.NewCacheKey(path, playlistPosterWidth)
	if cache != nil && keyErr == nil {
		if thumb, hit, err := cache.LookupFrame(ctx, posterKey, 0); err == nil && hit {
			return thumb, true
		}
		if ctx.Err() != nil {
			return model.Thumbnail{}, false
		}
		if timelineKey, err := ffmpeg.NewCacheKey(path, ffmpeg.TimelineThumbnailPixelWidth); err == nil {
			if thumb, hit, err := cache.LookupFrame(ctx, timelineKey, 0); err == nil && hit {
				return thumb, true
			}
		}
		if ctx.Err() != nil {
			return model.Thumbnail{}, false
		}
	}
	if ff == nil {
		return model.Thumbnail{}, false
	}
	if isAudioPlaylistFile(path) {
		raw, _, err := ff.ReadArtwork(ctx, path)
		if err != nil || len(raw) == 0 {
			return model.Thumbnail{}, false
		}
		return decodeCoverImageBytes(raw)
	}
	seekSec := playlistPosterSeekSeconds(item.Duration)
	thumb, batch, err := ff.ExtractPoster(ctx, path, playlistPosterWidth, seekSec)
	if err != nil {
		return model.Thumbnail{}, false
	}
	if cache != nil && keyErr == nil {
		_ = cache.StoreBatch(posterKey, batch)
	}
	return thumb, true
}

func playlistPosterSeekSeconds(dur float64) float64 {
	if dur >= 10 {
		return min(dur*0.15, 15)
	}
	if dur > 1 {
		return dur * 0.2
	}
	return 3
}

func decodeCoverImageBytes(raw []byte) (model.Thumbnail, bool) {
	if len(raw) == 0 {
		return model.Thumbnail{}, false
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return model.Thumbnail{}, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return model.Thumbnail{}, false
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return model.Thumbnail{Width: w, Height: h, RGBA: rgba.Pix}, true
}

// localPlaylistPath resolves raw into a local filesystem path when possible.
// Remote URLs (http/https/rtsp/etc.) return ("", false).
func localPlaylistPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if !strings.Contains(raw, "://") {
		return raw, true
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", false
	}
	return filepath.FromSlash(p), true
}

func isAudioPlaylistFile(raw string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(raw)), ".")
	return ext != "" && slices.Contains(model.AudioExtensions, ext)
}

func playlistPlaceholderIcon(item model.PlaylistItem) string {
	if item.IsNetwork {
		return "globe"
	}
	if _, local := localPlaylistPath(item.Filename); !local {
		return "globe"
	}
	if isAudioPlaylistFile(item.Filename) || isAudioPlaylistFile(item.Title) {
		return "music"
	}
	return "video-frame"
}

func playlistLocationLabel(item model.PlaylistItem) string {
	if path, ok := localPlaylistPath(item.Filename); ok {
		dir := filepath.Base(filepath.Dir(path))
		if dir != "" && dir != "." && dir != string(filepath.Separator) {
			return dir
		}
		return ""
	}
	if u, err := url.Parse(strings.TrimSpace(item.Filename)); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return ""
}
