package ffmpeg

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
)

const (
	cacheMagic            = "BEETHMB\x02"
	cacheVersion          = "v2-hd"
	cacheSuffix           = ".beethumb"
	cacheHeaderSize       = len(cacheMagic) + 4
	frameHeaderSize       = 20
	maxMemoryCache        = 64 << 20
	thumbnailCacheLimitMB = 500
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
	return fmt.Sprintf("%x%s", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s", cacheVersion, key.Width, key.FileHash))), cacheSuffix), nil
}

// ThumbnailCache stores validated entries on disk and keeps a bounded subset
// in memory. Share one manager per cache directory within a process.
type ThumbnailCache struct {
	cfg        *config.Store
	dir        string
	limit      int64
	mu         sync.Mutex
	memory     map[string]memoryEntry
	memorySize int64
	lastAccess time.Time
	lastName   string
	// The directory fingerprint detects additions, removals and renames between writes.
	dirInfo   os.FileInfo
	diskSize  int64
	diskSizes map[string]int64
}

type memoryEntry struct {
	frames []thumbnailFrame
	info   os.FileInfo
}

// ThumbnailBatch holds the original compressed timeline previews for caching.
type ThumbnailBatch struct {
	width  int
	frames []thumbnailFrame
}

type thumbnailFrame struct {
	timestamp float64
	data      []byte
	// Dimensions are carried separately for losslessly compressed RGBA.
	width, height int
}

func (f thumbnailFrame) decode(ctx context.Context, target int) (model.Thumbnail, error) {
	if f.width != 0 || f.height != 0 {
		return f.decodeRGBA(target)
	}
	rgba, w, h, err := decodePixels(ctx, bytes.NewReader(f.data), target)
	return model.Thumbnail{RealTime: f.timestamp, Width: w, Height: h, RGBA: rgba}, err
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

// NewConfiguredThumbnailCache shares one cache across consumers and resolves
// the selected temporary folder again before each disk operation.
func NewConfiguredThumbnailCache(cfg *config.Store) (*ThumbnailCache, error) {
	cache, err := NewThumbnailCache(thumbnailStorageDir(cfg), thumbnailCacheLimitMB)
	if err == nil {
		cache.cfg = cfg
	}
	return cache, err
}

func thumbnailStorageDir(cfg *config.Store) string {
	return filepath.Join(config.ConfiguredStorageFolder(cfg, config.StorageTemp), "thumbnails")
}

func (c *ThumbnailCache) resolveDirLocked() error {
	if c.cfg == nil {
		return nil
	}
	dir, err := filepath.Abs(thumbnailStorageDir(c.cfg))
	if err != nil {
		return err
	}
	if dir == c.dir {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	c.dir = dir
	clear(c.memory)
	c.memorySize = 0
	c.lastAccess = time.Time{}
	c.lastName = ""
	return c.evict(0, "")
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

// SetLimitMB applies a new limit to a standalone cache and its future writes.
// The shared application cache keeps its fixed limit.
func (c *ThumbnailCache) SetLimitMB(maxMB int) error {
	if c.cfg != nil {
		return nil
	}
	if maxMB < 0 || uint64(maxMB) > math.MaxInt64>>20 {
		return errors.New("invalid thumbnail cache size")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limit = int64(maxMB) << 20
	if err := c.resolveDirLocked(); err != nil {
		return err
	}
	clear(c.memory)
	c.memorySize = 0
	return c.evict(0, "")
}

// SizeBytes reports the persisted size, including each entry's binary header.
func (c *ThumbnailCache) SizeBytes() (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.resolveDirLocked(); err != nil {
		return 0, err
	}
	_, size, err := c.entries()
	return size, err
}

func (c *ThumbnailCache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.resolveDirLocked(); err != nil {
		return err
	}
	clear(c.memory)
	c.memorySize = 0
	entries, _, err := c.entries()
	if err != nil {
		return err
	}
	c.dirInfo = nil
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
	return c.LookupContext(context.Background(), key)
}

// LookupContext stops decoding cached pixels when playback moves on.
func (c *ThumbnailCache) LookupContext(ctx context.Context, key CacheKey) ([]model.Thumbnail, bool, error) {
	name, err := key.name()
	if err != nil {
		return nil, false, err
	}
	entry, err := c.loadFrames(ctx, name)
	if err != nil || len(entry.frames) == 0 {
		return nil, false, err
	}
	thumbs := make([]model.Thumbnail, len(entry.frames))
	ok := decodeTimeline(ctx, entry.frames, key.Width, thumbs)
	if hit, err := c.finishLookup(ctx, name, entry, ok); !hit {
		return nil, false, err
	}
	return thumbs, true, nil
}

// Each worker owns its output slots. Stop assigning work on cancellation or
// corruption and join all workers before returning to the caller.
func decodeTimeline(ctx context.Context, frames []thumbnailFrame, width int, thumbs []model.Thumbnail) bool {
	workers := min(len(frames), runtime.NumCPU())
	if workers == 1 {
		for i, frame := range frames {
			if ctx.Err() != nil {
				return false
			}
			thumb, err := frame.decode(ctx, width)
			if err != nil {
				return false
			}
			thumbs[i] = thumb
		}
		return true
	}
	var next atomic.Int64
	var failed atomic.Bool
	var wg sync.WaitGroup
	work := func() {
		for ctx.Err() == nil && !failed.Load() {
			i := int(next.Add(1) - 1)
			if i >= len(frames) {
				return
			}
			thumb, err := frames[i].decode(ctx, width)
			if err != nil {
				failed.Store(true)
				return
			}
			thumbs[i] = thumb
		}
	}
	for i := 1; i < workers; i++ {
		wg.Go(work)
	}
	work()
	wg.Wait()
	return !failed.Load()
}

// LookupFrame decodes a single representative frame from a cached thumbnail
// entry, picking the frame nearest targetSec (or ~20% into the clip when
// targetSec <= 0) without decoding the remaining timeline frames.
func (c *ThumbnailCache) LookupFrame(ctx context.Context, key CacheKey, targetSec float64) (model.Thumbnail, bool, error) {
	name, err := key.name()
	if err != nil {
		return model.Thumbnail{}, false, err
	}
	entry, err := c.loadFrames(ctx, name)
	if err != nil || len(entry.frames) == 0 {
		return model.Thumbnail{}, false, err
	}
	thumb, decodeErr := selectCacheFrame(entry.frames, targetSec).decode(ctx, key.Width)
	if hit, err := c.finishLookup(ctx, name, entry, decodeErr == nil); !hit {
		return model.Thumbnail{}, false, err
	}
	return thumb, true, nil
}

// Compressed frames are immutable, even when removed from the memory tier.
func (c *ThumbnailCache) loadFrames(ctx context.Context, name string) (memoryEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.resolveDirLocked(); err != nil {
		return memoryEntry{}, err
	}
	if err := ctx.Err(); err != nil {
		return memoryEntry{}, err
	}
	path := filepath.Join(c.dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		c.dropMemory(name)
		return memoryEntry{}, nil
	}
	if err != nil {
		return memoryEntry{}, err
	}
	if !info.Mode().IsRegular() {
		return memoryEntry{}, fmt.Errorf("invalid cache entry: %s", path)
	}
	if info.Size() != c.diskSizes[name] {
		c.dirInfo = nil // An in-place edit need not change the directory timestamp.
	}
	if entry, ok := c.memory[name]; ok && sameRevision(info, entry.info) {
		return entry, nil
	}
	frames, err := readCache(path, info.Size(), c.limit)
	if err != nil {
		c.dropMemory(name)
		if errors.Is(err, errInvalidCache) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return memoryEntry{}, c.discardCorruptLocked(name, path)
		}
		return memoryEntry{}, err
	}
	return memoryEntry{frames, info}, nil
}

func sameRevision(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

func (c *ThumbnailCache) finishLookup(ctx context.Context, name string, entry memoryEntry, decoded bool) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	path := filepath.Join(c.dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && !sameRevision(info, entry.info) {
		// A clear, overwrite or another hit won the race. The decoded snapshot
		// remains valid, but must never touch or discard the newer revision.
		return decoded, nil
	}
	if err != nil {
		return false, err
	}
	if !decoded {
		return false, c.discardCorruptLocked(name, path)
	}
	// Only skip consecutive hits on the newest entry, so even rapid A/B/A
	// accesses preserve the on-disk eviction order.
	if c.lastName != name || !info.ModTime().Equal(c.lastAccess) || time.Since(c.lastAccess) >= time.Second {
		info, err = c.touch(path)
		if err != nil {
			return false, err
		}
		c.lastName = name
	}
	c.keepMemory(name, entry.frames, info)
	return true, nil
}

func (c *ThumbnailCache) discardCorruptLocked(name, path string) error {
	c.dropMemory(name)
	c.dirInfo = nil
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func selectCacheFrame(frames []thumbnailFrame, targetSec float64) thumbnailFrame {
	if len(frames) == 1 {
		return frames[0]
	}
	if targetSec > 0 && !math.IsNaN(targetSec) && !math.IsInf(targetSec, 0) {
		best := frames[0]
		bestDiff := math.Abs(best.timestamp - targetSec)
		for _, f := range frames[1:] {
			if diff := math.Abs(f.timestamp - targetSec); diff < bestDiff {
				best = f
				bestDiff = diff
			}
		}
		return best
	}
	idx := len(frames) / 5
	if idx == 0 {
		idx = 1
	}
	return frames[idx]
}

var thumbnailWriters = sync.Pool{New: func() any {
	w, _ := zlib.NewWriterLevel(io.Discard, zlib.BestSpeed)
	return w
}}

// Store caches caller-supplied RGBA previews losslessly. For previews from
// FFmpeg, StoreBatch keeps its original JPEGs without a second encode.
func (c *ThumbnailCache) Store(key CacheKey, thumbs []model.Thumbnail) error {
	if _, err := key.name(); err != nil {
		return err
	}
	if len(thumbs) == 0 || uint64(len(thumbs)) > math.MaxUint32 {
		return errors.New("invalid thumbnail count")
	}
	for _, thumb := range thumbs {
		if !validThumb(thumb, key.Width) {
			return errors.New("invalid thumbnail dimensions, pixels or time")
		}
	}
	c.mu.Lock()
	disabled := c.limit == 0
	c.mu.Unlock()
	if disabled {
		return nil
	}
	batch := ThumbnailBatch{width: key.Width, frames: make([]thumbnailFrame, 0, len(thumbs))}
	w := thumbnailWriters.Get().(*zlib.Writer)
	defer func() {
		w.Reset(io.Discard)
		thumbnailWriters.Put(w)
	}()
	for _, thumb := range thumbs {
		var data bytes.Buffer
		w.Reset(&data)
		_, err := w.Write(thumb.RGBA)
		if err := errors.Join(err, w.Close()); err != nil {
			return err
		}
		batch.frames = append(batch.frames, thumbnailFrame{
			timestamp: thumb.RealTime, data: data.Bytes(), width: thumb.Width, height: thumb.Height,
		})
	}
	return c.StoreBatch(key, batch)
}

// StoreBatch persists a completed extraction under its exact target width.
func (c *ThumbnailCache) StoreBatch(key CacheKey, batch ThumbnailBatch) error {
	name, err := key.name()
	if err != nil {
		return err
	}
	frames := batch.frames
	if batch.width != key.Width {
		return errors.New("cache key does not match thumbnail target width")
	}
	if len(frames) == 0 || uint64(len(frames)) > math.MaxUint32 {
		return errors.New("invalid thumbnail count")
	}
	size := int64(cacheHeaderSize)
	for _, frame := range frames {
		if len(frame.data) == 0 || uint64(len(frame.data)) > math.MaxUint32 {
			return errors.New("invalid compressed thumbnail size")
		}
		size += int64(frameHeaderSize) + int64(len(frame.data))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.resolveDirLocked(); err != nil {
		return err
	}
	if size > c.limit {
		return nil // Cache disabled or this entry cannot fit.
	}
	// Check before creating our own temporary file changes the directory.
	dirInfo, err := os.Stat(c.dir)
	if err != nil {
		return err
	}
	rescan := c.dirInfo == nil || !sameRevision(dirInfo, c.dirInfo) || c.diskSize-c.diskSizes[name] > c.limit-size
	f, err := os.CreateTemp(c.dir, ".beethumb-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writer := bufio.NewWriter(f)
	err = writeCache(writer, frames)
	if err == nil {
		err = writer.Flush()
	}
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	if rescan {
		if err := c.evict(size, name); err != nil {
			return err
		}
	}
	// Timestamp before publication, so an error updating recency leaves the
	// previous entry intact.
	info, err := c.touch(f.Name())
	if err != nil {
		return err
	}
	path := filepath.Join(c.dir, name)
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	c.lastName = name
	c.diskSize += size - c.diskSizes[name]
	c.diskSizes[name] = size
	c.dirInfo, _ = os.Stat(c.dir)
	c.keepMemory(name, frames, info)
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
	c.diskSizes = make(map[string]int64, len(entries))
	for _, entry := range entries {
		c.diskSizes[entry.Name()] = entry.Size()
	}
	c.diskSize = size
	c.dirInfo, _ = os.Stat(c.dir)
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
	if total <= c.limit-size {
		return nil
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
		c.diskSize -= entry.Size()
		delete(c.diskSizes, entry.Name())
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

func (c *ThumbnailCache) keepMemory(name string, frames []thumbnailFrame, info os.FileInfo) {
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
	c.memory[name] = memoryEntry{frames, info}
	c.memorySize += info.Size()
}

func validThumb(thumb model.Thumbnail, width int) bool {
	n, ok := pixelBytes(thumb.Width, thumb.Height)
	return ok && thumb.Width == width && len(thumb.RGBA) == n && validTimestamp(thumb.RealTime)
}

func validTimestamp(timestamp float64) bool {
	return timestamp >= 0 && !math.IsInf(timestamp, 0)
}

func (f thumbnailFrame) decodeRGBA(target int) (model.Thumbnail, error) {
	n, ok := pixelBytes(f.width, f.height)
	if !ok || f.width != target {
		return model.Thumbnail{}, errInvalidCache
	}
	r, err := zlib.NewReader(bytes.NewReader(f.data))
	if err != nil {
		return model.Thumbnail{}, err
	}
	defer r.Close()
	rgba := make([]byte, n)
	if _, err := io.ReadFull(r, rgba); err != nil {
		return model.Thumbnail{}, err
	}
	var extra [1]byte
	if n, err := io.ReadFull(r, extra[:]); n != 0 || err != io.EOF {
		return model.Thumbnail{}, errInvalidCache
	}
	return model.Thumbnail{RealTime: f.timestamp, Width: f.width, Height: f.height, RGBA: rgba}, nil
}

func writeCache(w *bufio.Writer, frames []thumbnailFrame) error {
	var header [cacheHeaderSize]byte
	copy(header[:], cacheMagic)
	binary.LittleEndian.PutUint32(header[len(cacheMagic):], uint32(len(frames)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	var frame [frameHeaderSize]byte
	for _, thumb := range frames {
		binary.LittleEndian.PutUint64(frame[:], math.Float64bits(thumb.timestamp))
		binary.LittleEndian.PutUint32(frame[8:], uint32(len(thumb.data)))
		binary.LittleEndian.PutUint32(frame[12:], uint32(thumb.width))
		binary.LittleEndian.PutUint32(frame[16:], uint32(thumb.height))
		if _, err := w.Write(frame[:]); err != nil {
			return err
		}
		if _, err := w.Write(thumb.data); err != nil {
			return err
		}
	}
	return nil
}

var errInvalidCache = errors.New("invalid thumbnail cache file")

func readCache(path string, size, limit int64) ([]thumbnailFrame, error) {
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
	if string(header[:len(cacheMagic)]) != cacheMagic || count == 0 || count > remaining/(frameHeaderSize+1) {
		return nil, errInvalidCache
	}
	var frames []thumbnailFrame
	var frame [frameHeaderSize]byte
	for i := int64(0); i < count; i++ {
		if _, err := io.ReadFull(r, frame[:]); err != nil {
			return nil, err
		}
		remaining -= frameHeaderSize
		timestamp := math.Float64frombits(binary.LittleEndian.Uint64(frame[:]))
		n := int64(binary.LittleEndian.Uint32(frame[8:]))
		if n == 0 || n > remaining || !validTimestamp(timestamp) {
			return nil, errInvalidCache
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		remaining -= n
		frames = append(frames, thumbnailFrame{
			timestamp: timestamp, data: data,
			width: int(binary.LittleEndian.Uint32(frame[12:])), height: int(binary.LittleEndian.Uint32(frame[16:])),
		})
	}
	if remaining != 0 {
		return nil, errInvalidCache
	}
	return frames, nil
}
