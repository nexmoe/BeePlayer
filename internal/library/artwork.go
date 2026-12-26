package library

import (
	"bytes"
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
	"slices"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	maxArtworkBytes  = 24 << 20
	maxArtworkPixels = 32_000_000
)

type ArtworkLevel string

const (
	ArtworkOriginal ArtworkLevel = "original"
	ArtworkPreview  ArtworkLevel = "preview"
)

type ArtworkOptions struct {
	Directory      string
	QuotaBytes     int64
	Sources        *vfs.Registry
	Client         *http.Client
	EmbeddedLoader ArtworkLoader
	FrameLoader    ArtworkLoader
}

type ArtworkLoader func(ctx context.Context, sourceID, name string) ([]byte, error)

type ArtworkCache struct {
	dir                         string
	quota                       int64
	sources                     *vfs.Registry
	client                      *http.Client
	embeddedLoader, frameLoader ArtworkLoader
	mu                          sync.Mutex
	flights                     map[string]*artworkFlight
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
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkPreview} {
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
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	cache := &ArtworkCache{dir: opts.Directory, quota: opts.QuotaBytes, sources: opts.Sources, client: &copy,
		embeddedLoader: opts.EmbeddedLoader, frameLoader: opts.FrameLoader, flights: make(map[string]*artworkFlight)}
	if err := cache.evict(""); err != nil {
		return nil, err
	}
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
	c.mu.Lock()
	defer c.mu.Unlock()
	var total int64
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkPreview} {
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

// Clear removes all cached original and preview artwork files while keeping the cache directories intact.
func (c *ArtworkCache) Clear() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var failures error
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkPreview} {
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

// Get returns caller-owned encoded image bytes. Preview images have a maximum
// edge of 480 pixels. Original and preview share a disk quota.
func (c *ArtworkCache) Get(ctx context.Context, reference string, level ArtworkLevel) ([]byte, error) {
	if reference == "" || level != ArtworkOriginal && level != ArtworkPreview {
		return nil, fs.ErrInvalid
	}
	sum := sha256.Sum256([]byte(reference))
	filename := filepath.Join(c.dir, string(level), hex.EncodeToString(sum[:]))
	c.mu.Lock()
	// Hold the cache lock through the hit read and timestamp update so eviction
	// sees the current LRU order.
	data, err := os.ReadFile(filename)
	switch {
	case err == nil:
		now := time.Now()
		_ = os.Chtimes(filename, now, now)
		c.mu.Unlock()
		return data, nil
	case !errors.Is(err, fs.ErrNotExist):
		c.mu.Unlock()
		return nil, err
	}
	if flight := c.flights[filename]; flight != nil {
		c.mu.Unlock()
		select {
		case <-flight.done:
			if errors.Is(flight.err, context.Canceled) || errors.Is(flight.err, context.DeadlineExceeded) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return c.Get(ctx, reference, level)
			}
			return bytes.Clone(flight.data), flight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &artworkFlight{done: make(chan struct{})}
	c.flights[filename] = flight
	c.mu.Unlock()

	if level == ArtworkOriginal {
		data, err = c.fetch(ctx, reference)
		if err == nil {
			_, err = artworkDimensions(data)
		}
	} else {
		data, err = c.Get(ctx, reference, ArtworkOriginal)
		if err == nil {
			data, err = resizeArtwork(data)
		}
	}
	c.mu.Lock()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && int64(len(data)) <= c.quota {
		err = cacheArtworkFile(filename, data)
		if err == nil {
			err = c.evict(filename)
		}
	}
	flight.data, flight.err = data, err
	delete(c.flights, filename)
	close(flight.done)
	c.mu.Unlock()
	return bytes.Clone(data), err
}

func (c *ArtworkCache) fetch(ctx context.Context, reference string) ([]byte, error) {
	scheme, ref, _ := strings.Cut(reference, ":")
	switch scheme {
	case "vfs", "embedded", "frame":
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
			if scheme == "frame" {
				loader = c.frameLoader
			}
			if loader == nil {
				return nil, fs.ErrNotExist
			}
			data, err := loader(ctx, sourceID, name)
			if len(data) > maxArtworkBytes {
				return nil, errors.New("artwork exceeds size limit")
			}
			return data, err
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
	resp, err := c.client.Do(req)
	if err != nil {
		var remote *url.Error
		if errors.As(err, &remote) {
			return nil, remote.Err
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("artwork HTTP status %d", resp.StatusCode)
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

func resizeArtwork(data []byte) ([]byte, error) {
	config, err := artworkDimensions(data)
	if err != nil {
		return nil, err
	}
	const edge = 480
	long := max(config.Width, config.Height)
	if long <= edge {
		return data, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, config.Width*edge/long), max(1, config.Height*edge/long)))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var result bytes.Buffer
	if err := jpeg.Encode(&result, dst, &jpeg.Options{Quality: 84}); err != nil {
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

func (c *ArtworkCache) evict(keep string) error {
	type cached struct {
		path     string
		modified time.Time
		size     int64
	}
	var files []cached
	var total int64
	for _, level := range []ArtworkLevel{ArtworkOriginal, ArtworkPreview} {
		dir := filepath.Join(c.dir, string(level))
		list, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range list {
			if len(entry.Name()) != 64 || !entry.Type().IsRegular() {
				continue
			}
			if _, err := hex.DecodeString(entry.Name()); err != nil {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			total += info.Size()
			filename := filepath.Join(dir, entry.Name())
			if filename != keep {
				files = append(files, cached{filename, info.ModTime(), info.Size()})
			}
		}
	}
	if total <= c.quota {
		return nil
	}
	slices.SortFunc(files, func(a, b cached) int {
		if cmp := a.modified.Compare(b.modified); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.path, b.path)
	})
	for _, file := range files {
		if err := os.Remove(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		total -= file.size
		if total <= c.quota {
			break
		}
	}
	return nil
}
