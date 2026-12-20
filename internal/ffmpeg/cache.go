package ffmpeg

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

const (
	cacheMagic      = "BEETHMB\x01"
	cacheSuffix     = ".beethumb"
	cacheHeaderSize = len(cacheMagic) + 4
	frameHeaderSize = 16
	maxMemoryCache  = 32 << 20
)

type CacheKey struct {
	FileHash string
	Width    int
}

// NewCacheKey identifies a local file revision by its canonical path, size and
// modification time. Replacing a file invalidates previous thumbnails in normal use.
func NewCacheKey(path string, width int) (CacheKey, error) {
	if width <= 0 {
		return CacheKey{}, errors.New("invalid thumbnail width")
	}
	absolute, err := localPath(path)
	if err != nil {
		return CacheKey{}, err
	}
	absolute, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return CacheKey{}, err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return CacheKey{}, err
	}
	if !info.Mode().IsRegular() {
		return CacheKey{}, errors.New("thumbnail cache key needs a regular media file")
	}
	id := fmt.Sprintf("%s\x00%d\x00%d", absolute, info.Size(), info.ModTime().UnixNano())
	return CacheKey{fmt.Sprintf("%x", sha256.Sum256([]byte(id))), width}, nil
}

func (key CacheKey) name() (string, error) {
	if key.FileHash == "" || key.Width <= 0 || uint64(key.Width) > math.MaxUint32 {
		return "", errors.New("invalid thumbnail cache key")
	}
	return fmt.Sprintf("%x%s", sha256.Sum256([]byte(fmt.Sprintf("%d:%s", key.Width, key.FileHash))), cacheSuffix), nil
}

// ThumbnailCache stores validated entries on disk and keeps a bounded subset
// in memory. Share one manager per cache directory within a process.
type ThumbnailCache struct {
	dir        string
	limit      int64
	mu         sync.Mutex
	memory     map[string]memoryEntry
	memorySize int64
	lastAccess time.Time
}

type memoryEntry struct {
	thumbs []model.Thumbnail
	info   os.FileInfo
}

func NewThumbnailCache(dir string, maxMB int) (*ThumbnailCache, error) {
	if dir == "" || maxMB < 0 || uint64(maxMB) > math.MaxInt64>>20 {
		return nil, errors.New("invalid thumbnail cache directory or size")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	c := &ThumbnailCache{dir: dir, limit: int64(maxMB) << 20, memory: make(map[string]memoryEntry)}
	if err := c.evict(0, ""); err != nil {
		return nil, err
	}
	return c, nil
}

// CacheManager manages usage and eviction for a thumbnail cache.
type CacheManager struct{ cache *ThumbnailCache }

func NewCacheManager(dir string, maxMB int) (*CacheManager, error) {
	cache, err := NewThumbnailCache(dir, maxMB)
	if err != nil {
		return nil, err
	}
	return cache.Manager(), nil
}

func (c *ThumbnailCache) Manager() *CacheManager  { return &CacheManager{cache: c} }
func (m *CacheManager) Cache() *ThumbnailCache    { return m.cache }
func (m *CacheManager) SizeBytes() (int64, error) { return m.cache.SizeBytes() }
func (m *CacheManager) Clear() error              { return m.cache.Clear() }

// SetLimitMB applies a new limit to both the existing cache and future writes.
func (c *ThumbnailCache) SetLimitMB(maxMB int) error {
	if maxMB < 0 || uint64(maxMB) > math.MaxInt64>>20 {
		return errors.New("invalid thumbnail cache size")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limit = int64(maxMB) << 20
	clear(c.memory)
	c.memorySize = 0
	return c.evict(0, "")
}

// SizeBytes reports the persisted size, including each entry's binary header.
func (c *ThumbnailCache) SizeBytes() (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, size, err := c.entries()
	return size, err
}

func (c *ThumbnailCache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.memory)
	c.memorySize = 0
	entries, _, err := c.entries()
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(c.dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Lookup returns an independent copy. A corrupt disk entry is discarded and
// treated as a miss so callers can regenerate it.
func (c *ThumbnailCache) Lookup(key CacheKey) ([]model.Thumbnail, bool, error) {
	name, err := key.name()
	if err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	path := filepath.Join(c.dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		c.dropMemory(name)
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("invalid cache entry: %s", path)
	}
	entry, ok := c.memory[name]
	thumbs := entry.thumbs
	if !ok || !os.SameFile(info, entry.info) || info.ModTime() != entry.info.ModTime() || info.Size() != entry.info.Size() {
		thumbs, err = readCache(path, key.Width, info.Size(), c.limit)
		if err != nil {
			c.dropMemory(name)
			if errors.Is(err, errInvalidCache) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
				err = os.Remove(path)
				if err == nil || errors.Is(err, os.ErrNotExist) {
					return nil, false, nil
				}
			}
			return nil, false, err
		}
	}
	info, err = c.touch(path)
	if err != nil {
		return nil, false, err
	}
	c.keepMemory(name, thumbs, info)
	if _, cached := c.memory[name]; cached {
		thumbs = copyThumbs(thumbs)
	}
	return thumbs, true, nil
}

func (c *ThumbnailCache) Store(key CacheKey, thumbs []model.Thumbnail) error {
	name, err := key.name()
	if err != nil {
		return err
	}
	size := int64(cacheHeaderSize)
	if len(thumbs) == 0 || uint64(len(thumbs)) > math.MaxUint32 {
		return errors.New("invalid thumbnail count")
	}
	for _, thumb := range thumbs {
		if !validThumb(thumb, key.Width) {
			return errors.New("invalid thumbnail dimensions, pixels or time")
		}
		size += int64(frameHeaderSize + len(thumb.RGBA))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > c.limit {
		return nil // Cache disabled or this entry cannot fit.
	}
	f, err := os.CreateTemp(c.dir, ".beethumb-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writer := bufio.NewWriter(f)
	err = writeCache(writer, thumbs)
	if err == nil {
		err = writer.Flush()
	}
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	if err := c.evict(size, name); err != nil {
		return err
	}
	// Timestamp before publication, so an error updating recency leaves the
	// previous entry intact.
	if _, err := c.touch(f.Name()); err != nil {
		return err
	}
	path := filepath.Join(c.dir, name)
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	c.dropMemory(name)
	if size <= maxMemoryCache {
		// The persisted entry remains usable if the memory tier cannot load
		// file metadata after the rename.
		if info, err := os.Stat(path); err == nil {
			c.keepMemory(name, copyThumbs(thumbs), info)
		}
	}
	return nil
}

func (c *ThumbnailCache) touch(path string) (os.FileInfo, error) {
	now := time.Now()
	if !now.After(c.lastAccess) {
		now = c.lastAccess.Add(time.Millisecond)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err == nil {
		c.lastAccess = info.ModTime()
	}
	return info, err
}

func (c *ThumbnailCache) entries() ([]os.FileInfo, int64, error) {
	files, err := os.ReadDir(c.dir)
	if err != nil {
		return nil, 0, err
	}
	var entries []os.FileInfo
	var size int64
	for _, file := range files {
		if len(file.Name()) != 64+len(cacheSuffix) || !strings.HasSuffix(file.Name(), cacheSuffix) ||
			strings.Trim(file.Name()[:64], "0123456789abcdef") != "" || !file.Type().IsRegular() {
			continue
		}
		info, err := file.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		entries = append(entries, info)
		size += info.Size()
	}
	return entries, size, nil
}

func (c *ThumbnailCache) evict(size int64, replace string) error {
	entries, total, err := c.entries()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.ModTime().After(c.lastAccess) {
			c.lastAccess = entry.ModTime()
		}
		if entry.Name() == replace {
			total -= entry.Size()
		}
	}
	slices.SortStableFunc(entries, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, entry := range entries {
		if total <= c.limit-size {
			break
		}
		if entry.Name() == replace {
			continue
		}
		if err := os.Remove(filepath.Join(c.dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		total -= entry.Size()
		c.dropMemory(entry.Name())
	}
	return nil
}

func (c *ThumbnailCache) dropMemory(name string) {
	if entry, ok := c.memory[name]; ok {
		c.memorySize -= entry.info.Size()
		delete(c.memory, name)
	}
}

func (c *ThumbnailCache) keepMemory(name string, thumbs []model.Thumbnail, info os.FileInfo) {
	c.dropMemory(name)
	budget := min(c.limit, maxMemoryCache)
	if info.Size() > budget {
		return
	}
	for c.memorySize > budget-info.Size() {
		var oldest string
		for key, entry := range c.memory {
			if oldest == "" || entry.info.ModTime().Before(c.memory[oldest].info.ModTime()) {
				oldest = key
			}
		}
		c.dropMemory(oldest)
	}
	c.memory[name] = memoryEntry{thumbs, info}
	c.memorySize += info.Size()
}

func copyThumbs(thumbs []model.Thumbnail) []model.Thumbnail {
	out := slices.Clone(thumbs)
	for i := range out {
		out[i].RGBA = slices.Clone(out[i].RGBA)
	}
	return out
}

func validThumb(thumb model.Thumbnail, width int) bool {
	n, ok := pixelBytes(thumb.Width, thumb.Height)
	return ok && width == thumb.Width && len(thumb.RGBA) == n && thumb.RealTime >= 0 && !math.IsInf(thumb.RealTime, 0)
}

func writeCache(w *bufio.Writer, thumbs []model.Thumbnail) error {
	var header [cacheHeaderSize]byte
	copy(header[:], cacheMagic)
	binary.LittleEndian.PutUint32(header[len(cacheMagic):], uint32(len(thumbs)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	var frame [frameHeaderSize]byte
	for _, thumb := range thumbs {
		binary.LittleEndian.PutUint32(frame[0:], uint32(thumb.Width))
		binary.LittleEndian.PutUint32(frame[4:], uint32(thumb.Height))
		binary.LittleEndian.PutUint64(frame[8:], math.Float64bits(thumb.RealTime))
		if _, err := w.Write(frame[:]); err != nil {
			return err
		}
		if _, err := w.Write(thumb.RGBA); err != nil {
			return err
		}
	}
	return nil
}

var errInvalidCache = errors.New("invalid thumbnail cache file")

func readCache(path string, width int, size, limit int64) ([]model.Thumbnail, error) {
	if size < int64(cacheHeaderSize) || size > limit {
		return nil, errInvalidCache
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var header [cacheHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	count := int64(binary.LittleEndian.Uint32(header[len(cacheMagic):]))
	remaining := size - int64(cacheHeaderSize)
	if string(header[:len(cacheMagic)]) != cacheMagic || count == 0 || count > remaining/(frameHeaderSize+4) {
		return nil, errInvalidCache
	}
	var thumbs []model.Thumbnail
	var frame [frameHeaderSize]byte
	for i := int64(0); i < count; i++ {
		if _, err := io.ReadFull(r, frame[:]); err != nil {
			return nil, err
		}
		remaining -= frameHeaderSize
		w := int(binary.LittleEndian.Uint32(frame[0:]))
		h := int(binary.LittleEndian.Uint32(frame[4:]))
		n, ok := pixelBytes(w, h)
		timestamp := math.Float64frombits(binary.LittleEndian.Uint64(frame[8:]))
		if !ok || w != width || int64(n) > remaining || timestamp < 0 || math.IsInf(timestamp, 0) || math.IsNaN(timestamp) {
			return nil, errInvalidCache
		}
		pixels := make([]byte, n)
		if _, err := io.ReadFull(r, pixels); err != nil {
			return nil, err
		}
		remaining -= int64(n)
		thumbs = append(thumbs, model.Thumbnail{RealTime: timestamp, Width: w, Height: h, RGBA: pixels})
	}
	if remaining != 0 {
		return nil, errInvalidCache
	}
	return thumbs, nil
}
