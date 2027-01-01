package sidebar

import (
	"bytes"
	"container/list"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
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
	bytes  int
	failed bool
	lruEl  *list.Element
}

type playlistPosterWaiter struct {
	ctx  context.Context
	done func(*ui.Bitmap)
}

// PlaylistPosterLoaderFunc overrides playlist cover extraction in headless tests.
type PlaylistPosterLoaderFunc func(ctx context.Context, item model.PlaylistItem) (model.Thumbnail, bool)

// PlaylistArtworkLoaderFunc loads raw image bytes for a scraped library artwork key.
type PlaylistArtworkLoaderFunc func(ctx context.Context, key string) ([]byte, error)

// PlaylistPosterLoader caches and asynchronously loads playlist item covers.
type PlaylistPosterLoader = playlistPosterLoader

// NewPlaylistPosterLoader creates a poster loader backed by optional FFmpeg and disk thumbnail cache.
func NewPlaylistPosterLoader(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) *PlaylistPosterLoader {
	return newPlaylistPosterLoader(ff, cache)
}

// SetThumbnailProvider attaches or updates FFmpeg and the shared disk thumbnail cache.
func (l *playlistPosterLoader) SetThumbnailProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	if l != nil {
		l.setProvider(ff, cache)
	}
}

// SetArtworkLoader configures scraped library / remote artwork loading for playlist covers.
func (l *playlistPosterLoader) SetArtworkLoader(fn PlaylistArtworkLoaderFunc) {
	if l != nil {
		l.setArtworkLoader(fn)
	}
}

func decodeCoverBitmap(raw []byte) *ui.Bitmap {
	if len(raw) == 0 {
		return nil
	}
	if bmp, err := ui.DecodeBitmap(raw); err == nil && bmp != nil {
		return bmp
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

type playlistPosterLoader struct {
	mu          sync.Mutex
	ff          *ffmpeg.Controller
	cache       *ffmpeg.ThumbnailCache
	artwork     PlaylistArtworkLoaderFunc
	custom      PlaylistPosterLoaderFunc
	posters     map[string]playlistPosterEntry
	lru         *list.List
	inFlight    map[string][]playlistPosterWaiter
	sem         chan struct{}
	posterBytes int
}

func newPlaylistPosterLoader(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) *playlistPosterLoader {
	return &playlistPosterLoader{
		ff:       ff,
		cache:    cache,
		posters:  make(map[string]playlistPosterEntry),
		lru:      list.New(),
		inFlight: make(map[string][]playlistPosterWaiter),
		sem:      make(chan struct{}, playlistPosterConcurrent),
	}
}

func (l *playlistPosterLoader) deleteFailedLocked() {
	for k, v := range l.posters {
		if v.failed {
			if v.lruEl != nil && l.lru != nil {
				l.lru.Remove(v.lruEl)
			}
			delete(l.posters, k)
		}
	}
}

func (l *playlistPosterLoader) touchLocked(key string, entry playlistPosterEntry) {
	if l.lru == nil {
		l.lru = list.New()
	}
	if entry.lruEl != nil {
		l.lru.MoveToFront(entry.lruEl)
		return
	}
	entry.lruEl = l.lru.PushFront(key)
	l.posters[key] = entry
}

func (l *playlistPosterLoader) putLocked(key string, bmp *ui.Bitmap) {
	if l.lru == nil {
		l.lru = list.New()
	}
	budget := 32 << 20
	if platform.IsMobile() {
		budget = 12 << 20
	}
	size := 0
	if bmp != nil {
		w, h := bmp.Size()
		size = w * h * 4
	}
	if existing, ok := l.posters[key]; ok {
		l.posterBytes -= existing.bytes
		if existing.lruEl != nil {
			l.lru.Remove(existing.lruEl)
		}
		delete(l.posters, key)
	}
	if size > budget {
		return
	}
	for len(l.posters) >= playlistPosterMaxMemory || l.posterBytes+size > budget {
		evict := l.lru.Remove(l.lru.Back()).(string)
		l.posterBytes -= l.posters[evict].bytes
		delete(l.posters, evict)
	}
	l.posters[key] = playlistPosterEntry{bmp: bmp, bytes: size, failed: bmp == nil, lruEl: l.lru.PushFront(key)}
	l.posterBytes += size
}

func (l *playlistPosterLoader) setProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	l.mu.Lock()
	l.ff = ff
	if cache != nil {
		l.cache = cache
	}
	// Clear prior negative cache entries so items can load once a provider is attached.
	l.deleteFailedLocked()
	l.mu.Unlock()
}

func (l *playlistPosterLoader) setFFmpeg(ff *ffmpeg.Controller) {
	l.setProvider(ff, nil)
}

func (l *playlistPosterLoader) setCustom(fn PlaylistPosterLoaderFunc) {
	l.mu.Lock()
	l.custom = fn
	clear(l.posters)
	l.posterBytes = 0
	if l.lru != nil {
		l.lru.Init()
	}
	l.mu.Unlock()
}

func (l *playlistPosterLoader) setArtworkLoader(fn PlaylistArtworkLoaderFunc) {
	l.mu.Lock()
	l.artwork = fn
	l.deleteFailedLocked()
	l.mu.Unlock()
}

func playlistPosterCacheKey(item model.PlaylistItem) string {
	if item.ArtworkKey != "" {
		return "art:" + item.ArtworkKey
	}
	return item.Filename
}

func (l *playlistPosterLoader) peek(rawPath string) (*ui.Bitmap, bool) {
	return l.peekItem(model.PlaylistItem{Filename: rawPath})
}

func (l *playlistPosterLoader) peekItem(item model.PlaylistItem) (*ui.Bitmap, bool) {
	key := playlistPosterCacheKey(item)
	if l == nil || key == "" {
		return nil, false
	}
	l.mu.Lock()
	entry, ok := l.posters[key]
	if ok {
		l.touchLocked(key, entry)
	}
	l.mu.Unlock()
	if !ok {
		return nil, false
	}
	return entry.bmp, true
}

// PeekItem returns a cached poster bitmap for item if already decoded.
func (l *playlistPosterLoader) PeekItem(item model.PlaylistItem) (*ui.Bitmap, bool) {
	return l.peekItem(item)
}

// RequestItem asynchronously loads the poster bitmap for item if possible.
func (l *playlistPosterLoader) RequestItem(ctx context.Context, item model.PlaylistItem, currentArtwork []byte, done func(*ui.Bitmap)) {
	l.request(ctx, item, currentArtwork, done)
}

func (l *playlistPosterLoader) canLoad(item model.PlaylistItem, currentArtwork []byte) bool {
	if l == nil || (item.Filename == "" && item.ArtworkKey == "") {
		return false
	}
	l.mu.Lock()
	hasCustom := l.custom != nil
	hasArtwork := l.artwork != nil
	hasProvider := l.ff != nil || l.cache != nil
	l.mu.Unlock()
	if hasCustom {
		return true
	}
	if item.ArtworkKey != "" && hasArtwork {
		return true
	}
	if item.IsCurrent && len(currentArtwork) > 0 {
		return true
	}
	if item.IsNetwork {
		return false
	}
	path, ok := localPlaylistPath(item.Filename)
	if !ok {
		return false
	}
	if isAudioPlaylistFile(path) {
		return true
	}
	return hasProvider
}

func (l *playlistPosterLoader) request(ctx context.Context, item model.PlaylistItem, currentArtwork []byte, done func(*ui.Bitmap)) {
	key := playlistPosterCacheKey(item)
	if l == nil || key == "" || done == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	l.mu.Lock()
	if cached, ok := l.posters[key]; ok {
		l.touchLocked(key, cached)
		l.mu.Unlock()
		if cached.bmp != nil {
			done(cached.bmp)
		}
		return
	}
	waiter := playlistPosterWaiter{ctx: ctx, done: done}
	if waiters, pending := l.inFlight[key]; pending {
		l.inFlight[key] = append(waiters, waiter)
		l.mu.Unlock()
		return
	}
	l.inFlight[key] = []playlistPosterWaiter{waiter}
	l.mu.Unlock()

	var artCopy []byte
	if item.IsCurrent {
		artCopy = bytes.Clone(currentArtwork)
	}
	l.runLoad(ctx, key, item, artCopy)
}

func (l *playlistPosterLoader) runLoad(ctx context.Context, key string, item model.PlaylistItem, artCopy []byte) {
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
		if cancelled {
			var surviving []playlistPosterWaiter
			for _, wt := range waiters {
				if wt.ctx.Err() == nil {
					surviving = append(surviving, wt)
				}
			}
			if len(surviving) > 0 {
				l.inFlight[key] = surviving
				nextCtx := surviving[0].ctx
				l.mu.Unlock()
				l.runLoad(nextCtx, key, item, artCopy)
				return
			}
			delete(l.inFlight, key)
			l.mu.Unlock()
			return
		}
		delete(l.inFlight, key)
		// Don't poison the negative cache for an active item whose async artwork
		// (embedded metadata, yt-dlp thumbnail, or library key) may still arrive.
		if bmp != nil || (!item.IsCurrent && !item.IsPlaying) {
			l.putLocked(key, bmp)
		}
		l.mu.Unlock()

		if bmp != nil {
			for _, wt := range waiters {
				if wt.ctx.Err() == nil && wt.done != nil {
					wt.done(bmp)
				}
			}
		}
	}()
}

func (l *playlistPosterLoader) load(ctx context.Context, item model.PlaylistItem, currentArtwork []byte) (model.Thumbnail, bool) {
	l.mu.Lock()
	custom := l.custom
	artwork := l.artwork
	ff := l.ff
	cache := l.cache
	l.mu.Unlock()

	if custom != nil {
		return custom(ctx, item)
	}
	if item.ArtworkKey != "" && artwork != nil {
		if raw, err := artwork(ctx, item.ArtworkKey); err == nil && len(raw) > 0 {
			if thumb, ok := decodeCoverImageBytes(raw); ok {
				return thumb, true
			}
		}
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
	if isAudioPlaylistFile(path) {
		if ff != nil {
			if raw, _, err := ff.ReadArtwork(ctx, path); err == nil && len(raw) > 0 {
				if thumb, ok := decodeCoverImageBytes(raw); ok {
					return thumb, true
				}
			}
		}
		if raw := readPlaylistSidecarArtwork(path); len(raw) > 0 {
			return decodeCoverImageBytes(raw)
		}
		return model.Thumbnail{}, false
	}
	if ff == nil {
		return model.Thumbnail{}, false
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

func readPlaylistSidecarArtwork(mediaPath string) []byte {
	const maxBytes = 12 << 20
	dir := filepath.Dir(mediaPath)
	base := filepath.Base(mediaPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stems := []string{stem}
	if stripped := subtitle.StripDownloaderFormatSuffix(stem); stripped != "" && stripped != stem {
		stems = append(stems, stripped)
	}
	exts := []string{".jpg", ".jpeg", ".webp", ".png"}
	var candidates []string
	for _, st := range stems {
		for _, ext := range exts {
			candidates = append(candidates, filepath.Join(dir, st+ext))
		}
	}
	for _, name := range []string{"cover", "folder", "front", "album", "artwork"} {
		for _, ext := range exts {
			candidates = append(candidates, filepath.Join(dir, name+ext))
		}
	}
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
			continue
		}
		data, err := os.ReadFile(cand)
		if err == nil && len(data) > 0 {
			return data
		}
	}
	return nil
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
	raw = library.DownsampleArtworkJPEG(raw, playlistPosterWidth)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 32_000_000/cfg.Height {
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
	if max(w, h) > playlistPosterWidth {
		edge := max(w, h)
		w, h = max(1, w*playlistPosterWidth/edge), max(1, h*playlistPosterWidth/edge)
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	} else {
		draw.ApproxBiLinear.Scale(rgba, rgba.Bounds(), img, b, draw.Src, nil)
	}
	return model.Thumbnail{Width: w, Height: h, RGBA: rgba.Pix}, true
}

// localPlaylistPath resolves raw into a local filesystem path when possible.
// Remote URLs (http/https/rtsp/etc.) return ("", false).
func internalPlaylistKey(raw string) bool {
	return strings.HasPrefix(raw, "beeplayer-file:") || strings.HasPrefix(raw, "beeplayer-vfs:")
}

func localPlaylistPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || internalPlaylistKey(raw) {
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
	if internalPlaylistKey(strings.TrimSpace(item.Filename)) {
		return "video-frame"
	}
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
	if strings.TrimSpace(item.Subtitle) != "" {
		return strings.TrimSpace(item.Subtitle)
	}
	if internalPlaylistKey(strings.TrimSpace(item.Filename)) {
		return ""
	}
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
