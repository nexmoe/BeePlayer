package library

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	artworkMemoryLimit     = 32 << 20
	maxArtworkBytes        = 24 << 20
	maxArtworkPixels       = 32_000_000
	doubanArtworkReferer   = "https://movie.douban.com/"
	doubanArtworkUserAgent = "Mozilla/5.0"
)

type ArtworkLevel string

const (
	ArtworkOriginal ArtworkLevel = "original"
	ArtworkCard     ArtworkLevel = "card"
	ArtworkPreview  ArtworkLevel = "preview"
)

type ArtworkOptions struct {
	Directory      string
	QuotaBytes     int64
	Sources        *vfs.Registry
	Client         *http.Client
	PluginLoader   ArtworkLoader
	EmbeddedLoader ArtworkLoader
	FrameLoader    ArtworkLoader
}

type ArtworkLoader func(ctx context.Context, sourceID, name string) ([]byte, error)

type artworkRefKey struct {
	level ArtworkLevel
	ref   string
}

type ArtworkCache struct {
	dir                                       string
	quota                                     int64
	sources                                   *vfs.Registry
	client                                    *http.Client
	embeddedLoader, frameLoader, pluginLoader ArtworkLoader

	// Disk readers can run concurrently. Writers and Clear take diskMu
	// exclusively. When both locks are needed, always take diskMu first.
	diskMu                  sync.RWMutex
	mu                      sync.Mutex
	flights                 map[string]*artworkFlight
	entries                 map[string]*artworkEntry
	memByRef                map[artworkRefKey]*artworkEntry
	memory, disk            list.List // most recently used at the front
	memoryBytes, totalBytes int64
	indexed                 bool
}

type artworkEntry struct {
	path         string
	refKey       artworkRefKey
	size         int64
	touched      time.Time
	memory, disk *list.Element
	data         []byte // immutable while shared with readers or a flight
}

type artworkFlight struct {
	done chan struct{}
	data []byte
	err  error
}

func OpenArtworkCache(opts ArtworkOptions) (*ArtworkCache, error) {
	if opts.Directory == "" || opts.QuotaBytes < 0 {
		return nil, fs.ErrInvalid
	}
	if opts.QuotaBytes == 0 {
		opts.QuotaBytes = 256 << 20
	}
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkCard, ArtworkPreview} {
		if err := os.MkdirAll(filepath.Join(opts.Directory, string(level)), 0700); err != nil {
			return nil, err
		}
	}
	client := opts.Client
	if client == nil {
		client = netutil.NewClient(30 * time.Second)
	}
	copy := *client
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		from := via[0].URL
		bilibiliCDN := isBilibiliArtwork(from) && isBilibiliArtwork(req.URL)
		if len(via) >= 10 || req.URL.User != nil ||
			!bilibiliCDN && (req.URL.Scheme != from.Scheme || !strings.EqualFold(req.URL.Host, from.Host)) {
			return fs.ErrPermission
		}
		req.Header.Del("Referer")
		if bilibiliCDN {
			setBilibiliArtworkHeaders(req)
		}
		if isDoubanArtwork(req.URL) {
			req.Header.Set("Referer", doubanArtworkReferer)
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	cache := &ArtworkCache{dir: opts.Directory, quota: opts.QuotaBytes, sources: opts.Sources, client: &copy,
		pluginLoader: opts.PluginLoader, embeddedLoader: opts.EmbeddedLoader, frameLoader: opts.FrameLoader, flights: make(map[string]*artworkFlight),
		entries: make(map[string]*artworkEntry), memByRef: make(map[artworkRefKey]*artworkEntry)}
	return cache, nil
}

// Directory returns the on-disk cache root directory.
func (c *ArtworkCache) Directory() string {
	if c == nil {
		return ""
	}
	return c.dir
}

// SizeBytes returns the total bytes occupied by cached original and preview artwork.
func (c *ArtworkCache) SizeBytes() (int64, error) {
	if c == nil {
		return 0, nil
	}
	// Settings reports actual disk use, including unrecognized files.
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	var total int64
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkCard, ArtworkPreview} {
		dir := filepath.Join(c.dir, string(level))
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return 0, err
			}
			total += info.Size()
		}
	}
	return total, nil
}

// ClearMemoryCache releases encoded poster bytes and preserves offline artwork.
func (c *ArtworkCache) ClearMemoryCache() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.memory.Len() > 0 {
		c.dropMemory(c.memory.Back().Value.(*artworkEntry))
	}
}

// Clear removes all cached original and preview artwork files while keeping the cache directories intact.
func (c *ArtworkCache) Clear() error {
	if c == nil {
		return nil
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	c.mu.Lock()
	clear(c.flights) // pre-clear fetches may finish but cannot repopulate the cache
	clear(c.entries)
	clear(c.memByRef)
	c.memory.Init()
	c.disk.Init()
	c.memoryBytes, c.totalBytes, c.indexed = 0, 0, false
	c.mu.Unlock()
	var failures error
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkCard, ArtworkPreview} {
		dir := filepath.Join(c.dir, string(level))
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		for _, entry := range entries {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failures = errors.Join(failures, err)
			}
		}
	}
	return failures
}

// Get returns caller-owned encoded image bytes. Card images have a maximum
// edge of 960 pixels (Retina 2x cards); Preview images have a maximum edge of
// 480 pixels. All levels share a disk quota.
func (c *ArtworkCache) Get(ctx context.Context, reference string, level ArtworkLevel) ([]byte, error) {
	if level == ArtworkOriginal || level == ArtworkCard {
		if large := largeDoubanArtworkURL(reference); large != reference {
			// Cache the large and thumbnail variants separately so existing
			// thumbnail entries can still serve as the fallback.
			if data, err := c.get(ctx, large, level); err == nil {
				return data, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
	}
	return c.get(ctx, reference, level)
}

// Cached returns caller-owned bytes without starting or waiting for a fetch.
// A card can be decoded directly from a saved original. Never substitute a
// JPEG card for an original, since title artwork needs its alpha channel.
func (c *ArtworkCache) Cached(reference string, level ArtworkLevel) ([]byte, bool) {
	if reference == "" || (level != ArtworkCard && level != ArtworkOriginal) {
		return nil, false
	}
	lookup := func(ref string, level ArtworkLevel) ([]byte, bool) {
		key := artworkRefKey{level: level, ref: ref}
		if data := c.memoryHit(key); data != nil {
			return data, true
		}
		data, err := c.readDisk(c.filename(key), key)
		return bytes.Clone(data), err == nil
	}
	artwork := func(ref string) ([]byte, bool) {
		data, ok := lookup(ref, level)
		if !ok && level == ArtworkCard {
			return lookup(ref, ArtworkOriginal)
		}
		return data, ok
	}
	if large := largeDoubanArtworkURL(reference); large != reference {
		if data, ok := artwork(large); ok {
			return data, true
		}
	}
	return artwork(reference)
}

var doubanPhotoFilename = regexp.MustCompile(`^p[0-9]+\.(?:jpg|jpeg|png|webp)$`)

func largeDoubanArtworkURL(reference string) string {
	u, err := url.Parse(reference)
	if err != nil || !isDoubanArtwork(u) || u.User != nil || u.Fragment != "" {
		return reference
	}
	const prefix = "/view/photo/"
	path, ok := strings.CutPrefix(u.EscapedPath(), prefix)
	if !ok {
		return reference
	}
	size, photo, _ := strings.Cut(path, "/")
	filename, ok := strings.CutPrefix(photo, "public/")
	if !ok || size == "" {
		return reference
	}
	if strings.EqualFold(u.Hostname(), "qnmob3-sign.doubanio.com") {
		if !doubanPhotoFilename.MatchString(filename) {
			return reference
		}
		// The signed CDN query limits the response to thumbnail dimensions.
		u.Host = "img9.doubanio.com"
		u.Path = prefix + "l/" + photo
		u.RawPath = ""
		u.RawQuery = ""
		u.ForceQuery = false
		return u.String()
	}
	switch size {
	case "s_ratio_poster", "m_ratio_poster", "s", "m":
		u.RawPath = prefix + "l/" + photo
		u.Path = strings.Replace(u.Path, prefix+size+"/", prefix+"l/", 1)
		return u.String()
	default:
		return reference
	}
}

func (c *ArtworkCache) memoryHit(rk artworkRefKey) []byte {
	c.mu.Lock()
	if entry := c.memByRef[rk]; entry != nil && entry.memory != nil {
		c.memory.MoveToFront(entry.memory)
		c.disk.MoveToFront(entry.disk)
		data := entry.data
		c.mu.Unlock()
		return bytes.Clone(data)
	}
	c.mu.Unlock()
	return nil
}

func (c *ArtworkCache) filename(rk artworkRefKey) string {
	sum := sha256.Sum256([]byte(rk.ref))
	var encoded [sha256.Size * 2]byte
	hex.Encode(encoded[:], sum[:])
	return filepath.Join(c.dir, string(rk.level), string(encoded[:]))
}

func (c *ArtworkCache) get(ctx context.Context, reference string, level ArtworkLevel) ([]byte, error) {
	if reference == "" || (level != ArtworkOriginal && level != ArtworkCard && level != ArtworkPreview) {
		return nil, fs.ErrInvalid
	}
	rk := artworkRefKey{level: level, ref: reference}
	if data := c.memoryHit(rk); data != nil {
		return data, nil
	}
	filename := c.filename(rk)
	c.mu.Lock()
	if entry := c.entries[filename]; entry != nil && entry.memory != nil {
		if entry.refKey.ref == "" {
			entry.refKey = rk
			c.memByRef[rk] = entry
		}
		c.memory.MoveToFront(entry.memory)
		c.disk.MoveToFront(entry.disk)
		data := entry.data
		c.mu.Unlock()
		return bytes.Clone(data), nil
	}
	if flight := c.flights[filename]; flight != nil {
		c.mu.Unlock()
		select {
		case <-flight.done:
			if errors.Is(flight.err, context.Canceled) || errors.Is(flight.err, context.DeadlineExceeded) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return c.get(ctx, reference, level)
			}
			return bytes.Clone(flight.data), flight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &artworkFlight{done: make(chan struct{})}
	c.flights[filename] = flight
	c.mu.Unlock()

	data, err := c.load(ctx, reference, level, filename, rk, flight)
	c.mu.Lock()
	flight.data, flight.err = data, err
	if c.flights[filename] == flight {
		delete(c.flights, filename)
	}
	close(flight.done)
	c.mu.Unlock()
	return bytes.Clone(data), err
}

func (c *ArtworkCache) readDisk(filename string, rk artworkRefKey) ([]byte, error) {
	c.diskMu.RLock()
	data, err := os.ReadFile(filename)
	if err == nil {
		now := time.Now()
		c.mu.Lock()
		entry := c.rememberWithRef(filename, rk, data)
		touch := now.Sub(entry.touched) >= time.Minute
		if touch {
			entry.touched = now
		}
		c.mu.Unlock()
		if touch {
			_ = os.Chtimes(filename, now, now)
		}
	}
	c.diskMu.RUnlock()
	return data, err
}

func (c *ArtworkCache) load(ctx context.Context, reference string, level ArtworkLevel, filename string, rk artworkRefKey, flight *artworkFlight) ([]byte, error) {
	data, err := c.readDisk(filename, rk)
	if err == nil {
		return data, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if level == ArtworkOriginal {
		data, err = c.fetch(ctx, reference)
		if err == nil {
			_, err = artworkDimensions(data)
		}
	} else {
		data, err = c.get(ctx, reference, ArtworkOriginal)
		if err == nil {
			if level == ArtworkCard {
				original := data
				data, err = resizeArtworkForCache(data, 960, 90, c.quota)
				// Portraits and stills often already fit. The original is
				// durable, so a second identical file would only evict other art.
				if err == nil && bytes.Equal(data, original) {
					return data, ctx.Err()
				}
			} else {
				data, err = resizeArtworkForCache(data, 480, 84, c.quota)
			}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil || int64(len(data)) > c.quota {
		return data, err
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	c.mu.Lock()
	current := c.flights[filename] == flight
	c.mu.Unlock()
	if !current {
		return data, nil
	}
	if err := c.indexDisk(); err != nil {
		return data, err
	}
	if err := cacheArtworkFile(filename, data); err != nil {
		return data, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rememberWithRef(filename, rk, data).touched = time.Now()
	return data, c.evict(filename)
}

func (c *ArtworkCache) fetch(ctx context.Context, reference string) ([]byte, error) {
	scheme, ref, _ := strings.Cut(reference, ":")
	switch scheme {
	case "vfs", "embedded", "frame", "plugin-art":
		ref, _, _ = strings.Cut(ref, "?")
		id, filename, found := strings.Cut(ref, "/")
		sourceID, idErr := url.PathUnescape(id)
		name, pathErr := url.PathUnescape(filename)
		clean, cleanErr := vfs.CleanPath(name)
		if !found || idErr != nil || pathErr != nil || sourceID == "" || cleanErr != nil || clean == "" || clean != name {
			return nil, fs.ErrInvalid
		}
		if scheme != "vfs" {
			loader := c.embeddedLoader
			if scheme == "plugin-art" {
				loader = c.pluginLoader
			} else if scheme == "frame" {
				loader = c.frameLoader
			}
			if loader == nil {
				return nil, fs.ErrNotExist
			}
			data, err := loader(ctx, sourceID, name)
			if len(data) > maxArtworkBytes {
				return nil, errors.New("artwork exceeds size limit")
			}
			// A custom loader may retain or reuse its buffer.
			return bytes.Clone(data), err
		}
		if c.sources == nil {
			return nil, fs.ErrInvalid
		}
		source, ok := c.sources.Get(sourceID)
		if !ok {
			return nil, fs.ErrNotExist
		}
		reader, _, err := source.OpenRange(ctx, name, 0, -1)
		if err != nil {
			return nil, err
		}
		return readArtwork(reader)
	default:
		return c.fetchRemote(ctx, reference)
	}
}

func isBilibiliArtwork(u *url.URL) bool {
	return u.Scheme == "https" && (u.Port() == "" || u.Port() == "443") &&
		onDomain(strings.ToLower(u.Hostname()), "hdslb.com")
}

func setBilibiliArtworkHeaders(req *http.Request) {
	req.Header.Set("Referer", bilibiliReferer)
	req.Header.Set("User-Agent", bilibiliUserAgent)
}

func isDoubanArtwork(u *url.URL) bool {
	return u.Scheme == "https" && (u.Port() == "" || u.Port() == "443") &&
		onDomain(strings.ToLower(u.Hostname()), "doubanio.com")
}

// ArtworkHTTPStatus identifies an image server failure without exposing the URL.
type ArtworkHTTPStatus int

func (status ArtworkHTTPStatus) Error() string {
	return fmt.Sprintf("artwork HTTP status %d", status)
}

func (c *ArtworkCache) fetchRemote(ctx context.Context, reference string) ([]byte, error) {
	u, err := url.Parse(reference)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fs.ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fs.ErrInvalid
	}
	if isBilibiliArtwork(u) {
		setBilibiliArtworkHeaders(req)
	}
	douban := isDoubanArtwork(u)
	if douban {
		req.Header.Set("Referer", doubanArtworkReferer)
	}
	resp, err := c.client.Do(req)
	if err == nil && douban && resp.StatusCode == http.StatusForbidden {
		// Some Douban nodes reject Go's default User-Agent. Others return
		// HTML to browser clients, so keep the image request as the first try.
		resp.Body.Close()
		retry := req.Clone(ctx)
		retry.Header.Set("User-Agent", doubanArtworkUserAgent)
		resp, err = c.client.Do(retry)
	}
	if err != nil {
		var remote *url.Error
		if errors.As(err, &remote) {
			return nil, remote.Err
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, ArtworkHTTPStatus(resp.StatusCode)
	}
	return readArtwork(resp.Body)
}

func readArtwork(reader io.ReadCloser) ([]byte, error) {
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxArtworkBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxArtworkBytes {
		return nil, errors.New("artwork exceeds size limit")
	}
	return data, nil
}

func artworkDimensions(data []byte) (image.Config, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return config, err
	}
	if config.Width < 1 || config.Height < 1 || config.Width > maxArtworkPixels/config.Height {
		return config, errors.New("artwork exceeds pixel limit")
	}
	return config, nil
}

// DownsampleArtworkJPEG lets ImageIO subsample large JPEGs during decoding.
// Keep other formats on their usual path, including transparent title logos.
func DownsampleArtworkJPEG(data []byte, maxSide int) []byte {
	if !bytes.HasPrefix(data, []byte("\xff\xd8")) || maxSide <= 0 {
		return data
	}
	size, err := artworkDimensions(data)
	if err == nil && max(size.Width, size.Height) > maxSide {
		if resized, ok := resizeArtworkNative(data, maxSide, 92); ok {
			return resized
		}
	}
	return data
}

func resizeArtworkTo(data []byte, edge, quality int) ([]byte, error) {
	return resizeArtworkForCache(data, edge, quality, 0)
}

func resizeArtworkForCache(data []byte, edge, quality int, quota int64) ([]byte, error) {
	config, err := artworkDimensions(data)
	if err != nil {
		return nil, err
	}
	long := max(config.Width, config.Height)
	if long <= edge {
		return data, nil
	}
	if resized, ok := resizeArtworkNative(data, edge, quality); ok {
		// A highly compressible PNG can yield a larger JPEG in ImageIO.
		// Only try the portable encoder if it could save the cached original.
		if int64(len(data)) < quota && int64(len(data)+len(resized)) > quota && bytes.HasPrefix(data, []byte("\x89PNG")) {
			if smaller, err := resizeArtworkGo(data, config, edge, quality); err == nil && len(smaller) < len(resized) {
				return smaller, nil
			}
		}
		return resized, nil
	}
	return resizeArtworkGo(data, config, edge, quality)
}

func resizeArtworkGo(data []byte, config image.Config, edge, quality int) ([]byte, error) {
	long := max(config.Width, config.Height)
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, config.Width*edge/long), max(1, config.Height*edge/long)))
	// Bound the final filtering pass for large posters. Sampling at twice
	// the target resolution keeps fine edges smoother than a single pass.
	if long > 2*edge {
		mid := image.NewRGBA(image.Rect(0, 0, dst.Rect.Dx()*2, dst.Rect.Dy()*2))
		draw.ApproxBiLinear.Scale(mid, mid.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = mid
	}
	draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var result bytes.Buffer
	if err := jpeg.Encode(&result, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}

func cacheArtworkFile(filename string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(filename), ".artwork-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filename)
}

// remember records a successful disk hit or write. Caller holds mu.
func (c *ArtworkCache) remember(filename string, data []byte) *artworkEntry {
	return c.rememberWithRef(filename, artworkRefKey{}, data)
}

func (c *ArtworkCache) rememberWithRef(filename string, rk artworkRefKey, data []byte) *artworkEntry {
	entry := c.entries[filename]
	if entry == nil {
		entry = &artworkEntry{path: filename}
		entry.disk = c.disk.PushFront(entry)
		c.entries[filename] = entry
	} else {
		c.disk.MoveToFront(entry.disk)
		c.dropMemory(entry)
	}
	c.totalBytes += int64(len(data)) - entry.size
	entry.size = int64(len(data))
	budget := artworkMemoryLimit
	if platform.IsMobile() {
		budget = 8 << 20
	}
	if len(data) > 0 && cap(data) <= budget {
		entry.data = data
		entry.refKey = rk
		entry.memory = c.memory.PushFront(entry)
		if rk.ref != "" {
			c.memByRef[rk] = entry
		}
		c.memoryBytes += int64(cap(data))
		for c.memoryBytes > int64(budget) {
			c.dropMemory(c.memory.Back().Value.(*artworkEntry))
		}
	}
	return entry
}

func (c *ArtworkCache) dropMemory(entry *artworkEntry) {
	if entry.memory != nil {
		c.memory.Remove(entry.memory)
		c.memoryBytes -= int64(cap(entry.data))
		if entry.refKey.ref != "" {
			if c.memByRef[entry.refKey] == entry {
				delete(c.memByRef, entry.refKey)
			}
			entry.refKey = artworkRefKey{}
		}
		entry.data, entry.memory = nil, nil
	}
}

// indexDisk runs once on the first write, under the exclusive disk lock.
// Files already read this session are newer than the untouched entries.
func (c *ArtworkCache) indexDisk() error {
	if c.indexed {
		return nil
	}
	var files []*artworkEntry
	var hash [sha256.Size]byte
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkCard, ArtworkPreview} {
		dir := filepath.Join(c.dir, string(level))
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if len(entry.Name()) != 2*sha256.Size || !entry.Type().IsRegular() {
				continue
			}
			if _, err := hex.Decode(hash[:], []byte(entry.Name())); err != nil {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			files = append(files, &artworkEntry{path: filepath.Join(dir, entry.Name()), touched: info.ModTime(), size: info.Size()})
		}
	}
	slices.SortFunc(files, func(a, b *artworkEntry) int {
		if cmp := b.touched.Compare(a.touched); cmp != 0 {
			return cmp
		}
		return strings.Compare(b.path, a.path)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range files {
		if c.entries[entry.path] == nil {
			entry.disk = c.disk.PushBack(entry)
			c.entries[entry.path] = entry
			c.totalBytes += entry.size
		}
	}
	c.indexed = true
	return nil
}

// The just-written file is at the front and fits the quota on its own.
// Removing a victim from both LRUs takes constant time.
func (c *ArtworkCache) evict(keep string) error {
	for c.totalBytes > c.quota {
		entry := c.disk.Back().Value.(*artworkEntry)
		if entry.path == keep {
			break
		}
		if err := os.Remove(entry.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		c.dropMemory(entry)
		c.totalBytes -= entry.size
		c.disk.Remove(entry.disk)
		delete(c.entries, entry.path)
	}
	return nil
}
