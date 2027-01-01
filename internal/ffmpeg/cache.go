package ffmpeg

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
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
	var inBuf [160]byte
	b := append(inBuf[:0], cacheVersion...)
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(key.Width), 10)
	b = append(b, ':')
	b = append(b, key.FileHash...)
	sum := sha256.Sum256(b)
	var out [sha256.Size*2 + len(cacheSuffix)]byte
	hex.Encode(out[:], sum[:])
	copy(out[sha256.Size*2:], cacheSuffix)
	return string(out[:]), nil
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
	invalidate func(context.Context)
	width      int
	frames     []thumbnailFrame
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
	dir, err := filepath.Abs(thumbnailStorageDir(cfg))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &ThumbnailCache{
		cfg:    cfg,
		dir:    dir,
		limit:  int64(thumbnailCacheLimitMB) << 20,
		memory: make(map[string]memoryEntry),
	}, nil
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

// ClearMemoryCache releases previews without removing their disk entries.
func (c *ThumbnailCache) ClearMemoryCache() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.memory)
	c.memorySize = 0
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
	entry, err := c.loadFrames(ctx, name, nil)
	if err != nil || len(entry.frames) == 0 {
		return nil, false, err
	}
	thumbs := make([]model.Thumbnail, len(entry.frames))
	// Preallocate one contiguous pixel slab for lossless RGBA frames to replace
	// N large per-frame heap allocations with a single allocation.
	var rgbaSlab []byte
	var slabOffsets []int
	totalRGBABytes := 0
	for i := range entry.frames {
		f := entry.frames[i]
		if f.width != 0 || f.height != 0 {
			if n, ok := pixelBytes(f.width, f.height); ok && f.width == key.Width {
				totalRGBABytes += n
			}
		}
	}
	if totalRGBABytes > 0 {
		rgbaSlab = make([]byte, totalRGBABytes)
		slabOffsets = make([]int, len(entry.frames))
		off := 0
		for i := range entry.frames {
			f := entry.frames[i]
			if f.width != 0 || f.height != 0 {
				if n, ok := pixelBytes(f.width, f.height); ok && f.width == key.Width {
					slabOffsets[i] = off
					off += n
				}
			}
		}
	}
	workers := 1
	if len(entry.frames) > 1 {
		workers = min(runtime.NumCPU(), 8)
	}
	decodeErr := processFrames(len(entry.frames), workers, func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := entry.frames[i]
		if rgbaSlab != nil && (f.width != 0 || f.height != 0) {
			if n, ok := pixelBytes(f.width, f.height); ok && f.width == key.Width {
				off := slabOffsets[i]
				thumb, err := f.decodeRGBAInto(key.Width, rgbaSlab[off:off+n:off+n])
				thumbs[i] = thumb
				return err
			}
		}
		thumb, err := f.decode(ctx, key.Width)
		thumbs[i] = thumb
		return err
	})
	if hit, err := c.finishLookup(ctx, name, &entry, decodeErr == nil, true); !hit {
		return nil, false, err
	}
	return thumbs, true, nil
}

// Each worker owns its output slots. Stop assigning work after the first
// failure and always join outstanding workers before publishing results.
func processFrames(count, workers int, fn func(int) error) error {
	workers = min(count, workers)
	if workers <= 1 {
		for i := range count {
			if err := fn(i); err != nil {
				return err
			}
		}
		return nil
	}
	var next atomic.Int64
	var first error
	var once sync.Once
	var wg sync.WaitGroup
	work := func() {
		for {
			i := int(next.Add(1) - 1)
			if i >= count {
				return
			}
			if err := fn(i); err != nil {
				next.Store(int64(count))
				once.Do(func() { first = err })
				return
			}
		}
	}
	for i := 1; i < workers; i++ {
		wg.Go(work)
	}
	work()
	wg.Wait()
	return first
}

// LookupFrame decodes a single representative frame from a cached thumbnail
// entry, picking the frame nearest targetSec (or ~20% into the clip when
// targetSec <= 0) without decoding the remaining timeline frames.
func (c *ThumbnailCache) LookupFrame(ctx context.Context, key CacheKey, targetSec float64) (model.Thumbnail, bool, error) {
	name, err := key.name()
	if err != nil {
		return model.Thumbnail{}, false, err
	}
	entry, err := c.loadFrames(ctx, name, &targetSec)
	if err != nil || len(entry.frames) == 0 {
		return model.Thumbnail{}, false, err
	}
	thumb, decodeErr := selectCacheFrame(entry.frames, targetSec).decode(ctx, key.Width)
	if hit, err := c.finishLookup(ctx, name, &entry, decodeErr == nil, false); !hit {
		return model.Thumbnail{}, false, err
	}
	return thumb, true, nil
}

// Compressed frames are immutable, even when removed from the memory tier.
func (c *ThumbnailCache) loadFrames(ctx context.Context, name string, targetSec *float64) (memoryEntry, error) {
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
		if c.diskSizes[name] > 0 {
			c.dirInfo = nil
		}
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
	frames, err := readCache(ctx, path, info.Size(), c.limit, targetSec)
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

func (c *ThumbnailCache) finishLookup(ctx context.Context, name string, entry *memoryEntry, decoded, keepFrames bool) (bool, error) {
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
	// Consecutive reads of this revision need no writes. A/B/A still
	// updates the disk LRU even when the requests land within a second.
	if c.lastName != name || !info.ModTime().Equal(c.lastAccess) || time.Since(c.lastAccess) >= time.Second {
		info, err = c.touch(path)
		if err != nil {
			return false, err
		}
		c.lastName = name
	}
	if keepFrames {
		entry.info = info
		c.keepMemory(name, entry.frames, info)
	} else if current, ok := c.memory[name]; ok && sameRevision(current.info, entry.info) {
		current.info = info
		c.memory[name] = current
	}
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
	if !hasFrameTarget(targetSec) {
		return frames[representativeFrameIndex(len(frames))]
	}
	best := frames[0]
	for _, f := range frames[1:] {
		if math.Abs(f.timestamp-targetSec) < math.Abs(best.timestamp-targetSec) {
			best = f
		}
	}
	return best
}

func hasFrameTarget(targetSec float64) bool {
	return targetSec > 0 && !math.IsInf(targetSec, 0)
}

func representativeFrameIndex(count int) int {
	if count == 1 {
		return 0
	}
	return max(1, count/5)
}

const (
	thumbCodecRawRGB24      byte = 0x01
	thumbCodecLZ4DeltaRGB24 byte = 0x02
	thumbCodecRawRGBA32     byte = 0x03
	thumbCodecLZ4RGBA32     byte = 0x04
)

type thumbScratch struct {
	packed []byte
	comp   []byte
	table  [4096]uint32
}

var thumbScratchPool = sync.Pool{New: func() any { return new(thumbScratch) }}

// packOpaqueDeltaRGB24 checks if every pixel has alpha=255 and writes
// horizontal-delta RGB24 (R,G,B minus previous pixel's R,G,B) into dst.
func packOpaqueDeltaRGB24(dst, rgba []byte) ([]byte, bool) {
	n := len(rgba)
	if n == 0 || n%4 != 0 {
		return nil, false
	}
	rgbLen := (n / 4) * 3
	if cap(dst) < rgbLen {
		dst = make([]byte, rgbLen)
	} else {
		dst = dst[:rgbLen]
	}
	_ = rgba[n-1]
	_ = dst[rgbLen-1]
	var pr, pg, pb byte
	j := 0
	for i := 0; i < n; i += 4 {
		if rgba[i+3] != 255 {
			return nil, false
		}
		r, g, b := rgba[i], rgba[i+1], rgba[i+2]
		dst[j] = r - pr
		dst[j+1] = g - pg
		dst[j+2] = b - pb
		pr, pg, pb = r, g, b
		j += 3
	}
	return dst, true
}

func unpackOpaqueDeltaRGB24(rgba, delta []byte) {
	n := len(rgba)
	if n == 0 {
		return
	}
	rgbLen := (n / 4) * 3
	_ = rgba[n-1]
	_ = delta[rgbLen-1]
	var pr, pg, pb byte
	j := 0
	for i := 0; i < n; i += 4 {
		pr += delta[j]
		pg += delta[j+1]
		pb += delta[j+2]
		rgba[i] = pr
		rgba[i+1] = pg
		rgba[i+2] = pb
		rgba[i+3] = 255
		j += 3
	}
}

func packOpaqueRawRGB24(dst, rgba []byte) {
	j := 0
	for i := 0; i < len(rgba); i += 4 {
		dst[j] = rgba[i]
		dst[j+1] = rgba[i+1]
		dst[j+2] = rgba[i+2]
		j += 3
	}
}

func unpackOpaqueRGB24(rgba, rgb []byte) {
	j := 0
	for i := 0; i < len(rgba); i += 4 {
		rgba[i] = rgb[j]
		rgba[i+1] = rgb[j+1]
		rgba[i+2] = rgb[j+2]
		rgba[i+3] = 255
		j += 3
	}
}

// lz4CompressBlock writes an LZ4-format block into dst[1:], returning false if
// compressed output is not smaller than src.
func lz4CompressBlock(dst, src []byte, table *[4096]uint32) ([]byte, bool) {
	n := len(src)
	if n < 32 {
		return nil, false
	}
	maxOut := n - 1
	if cap(dst) < maxOut+1 {
		dst = make([]byte, maxOut+1)
	} else {
		dst = dst[:maxOut+1]
	}
	clear(table[:])

	s := 0
	anchor := 0
	d := 1
	limit := n - 12
	mflimit := n - 5

	for s < limit {
		v := binary.LittleEndian.Uint32(src[s:])
		h := (v * 2654435761) >> (32 - 12)
		ref := int(table[h]) - 1
		table[h] = uint32(s + 1)

		if ref < 0 || s-ref > 65535 || binary.LittleEndian.Uint32(src[ref:]) != v {
			s += 1 + ((s - anchor) >> 6)
			continue
		}

		// Emit literals [anchor:s]
		litLen := s - anchor
		matchOff := s - ref

		// Extend match forward.
		s += 4
		ref += 4
		for s < mflimit && src[s] == src[ref] {
			s++
			ref++
		}
		matchLen := (s - anchor - litLen) - 4

		// Ensure space for token + literal len + literals + offset + match len.
		need := 1 + litLen/255 + 1 + litLen + 2 + matchLen/255 + 1
		if d+need > maxOut {
			return nil, false
		}
		tokPos := d
		d++
		var tok byte
		if litLen >= 15 {
			tok = 0xF0
			rem := litLen - 15
			for rem >= 255 {
				dst[d] = 255
				d++
				rem -= 255
			}
			dst[d] = byte(rem)
			d++
		} else {
			tok = byte(litLen << 4)
		}
		copy(dst[d:], src[anchor:anchor+litLen])
		d += litLen

		binary.LittleEndian.PutUint16(dst[d:], uint16(matchOff))
		d += 2

		if matchLen >= 15 {
			tok |= 0x0F
			rem := matchLen - 15
			for rem >= 255 {
				dst[d] = 255
				d++
				rem -= 255
			}
			dst[d] = byte(rem)
			d++
		} else {
			tok |= byte(matchLen)
		}
		dst[tokPos] = tok
		anchor = s
	}

	// Trailing literals.
	litLen := n - anchor
	need := 1 + litLen/255 + 1 + litLen
	if d+need > maxOut {
		return nil, false
	}
	if litLen >= 15 {
		dst[d] = 0xF0
		d++
		rem := litLen - 15
		for rem >= 255 {
			dst[d] = 255
			d++
			rem -= 255
		}
		dst[d] = byte(rem)
		d++
	} else {
		dst[d] = byte(litLen << 4)
		d++
	}
	copy(dst[d:], src[anchor:])
	d += litLen
	return dst[:d], true
}

func lz4DecompressBlock(dst, src []byte) bool {
	si, di := 0, 0
	sn, dn := len(src), len(dst)
	for si < sn {
		tok := src[si]
		si++
		litLen := int(tok >> 4)
		if litLen == 15 {
			for {
				if si >= sn {
					return false
				}
				b := int(src[si])
				si++
				litLen += b
				if b != 255 {
					break
				}
				if litLen > dn-di {
					return false
				}
			}
		}
		if si+litLen > sn || di+litLen > dn {
			return false
		}
		copy(dst[di:], src[si:si+litLen])
		si += litLen
		di += litLen
		if si == sn {
			return di == dn
		}
		if si+2 > sn {
			return false
		}
		off := int(binary.LittleEndian.Uint16(src[si:]))
		si += 2
		if off == 0 || off > di {
			return false
		}
		matchLen := int(tok&0x0F) + 4
		if matchLen == 19 {
			for {
				if si >= sn {
					return false
				}
				b := int(src[si])
				si++
				matchLen += b
				if b != 255 {
					break
				}
				if matchLen > dn-di {
					return false
				}
			}
		}
		if di+matchLen > dn {
			return false
		}
		ref := di - off
		if off >= matchLen {
			copy(dst[di:di+matchLen], dst[ref:ref+matchLen])
			di += matchLen
		} else if off == 3 {
			b0, b1, b2 := dst[ref], dst[ref+1], dst[ref+2]
			end := di + matchLen
			for ; di+3 <= end; di += 3 {
				dst[di] = b0
				dst[di+1] = b1
				dst[di+2] = b2
			}
			for k := 0; di < end; di, k = di+1, k+1 {
				dst[di] = dst[ref+k]
			}
		} else if off == 1 {
			b0 := dst[ref]
			end := di + matchLen
			for ; di < end; di++ {
				dst[di] = b0
			}
		} else {
			// Double copy length exponentially once copied prefix grows.
			copied := off
			copy(dst[di:di+off], dst[ref:ref+off])
			for copied < matchLen {
				step := min(copied, matchLen-copied)
				copy(dst[di+copied:di+copied+step], dst[di:di+step])
				copied += step
			}
			di += matchLen
		}
	}
	return di == dn
}

func encodeThumbnail(t model.Thumbnail) (thumbnailFrame, error) {
	s := thumbScratchPool.Get().(*thumbScratch)
	var data []byte
	if deltaRGB, opaque := packOpaqueDeltaRGB24(s.packed, t.RGBA); opaque {
		s.packed = deltaRGB
		if comp, ok := lz4CompressBlock(s.comp, deltaRGB, &s.table); ok {
			s.comp = comp
			comp[0] = thumbCodecLZ4DeltaRGB24
			data = bytes.Clone(comp)
		} else {
			data = make([]byte, 1+len(deltaRGB))
			data[0] = thumbCodecRawRGB24
			packOpaqueRawRGB24(data[1:], t.RGBA)
		}
	} else {
		if comp, ok := lz4CompressBlock(s.comp, t.RGBA, &s.table); ok {
			s.comp = comp
			comp[0] = thumbCodecLZ4RGBA32
			data = bytes.Clone(comp)
		} else {
			data = make([]byte, 1+len(t.RGBA))
			data[0] = thumbCodecRawRGBA32
			copy(data[1:], t.RGBA)
		}
	}
	if cap(s.packed) > 1<<20 {
		s.packed = nil
	}
	if cap(s.comp) > 1<<20 {
		s.comp = nil
	}
	thumbScratchPool.Put(s)
	return thumbnailFrame{timestamp: t.RealTime, data: data, width: t.Width, height: t.Height}, nil
}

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
	batch := ThumbnailBatch{width: key.Width, frames: make([]thumbnailFrame, len(thumbs))}
	// Deflate workspaces are much larger than readers. Limit the number
	// of simultaneous encoders and avoid spawning workers for tiny frames.
	workers := 1
	if len(thumbs[0].RGBA) >= 32<<10 {
		workers = min(runtime.NumCPU(), 8)
	}
	if err := processFrames(len(thumbs), workers, func(i int) error {
		frame, err := encodeThumbnail(thumbs[i])
		batch.frames[i] = frame
		return err
	}); err != nil {
		return err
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
	writer := bufio.NewWriterSize(f, 64<<10)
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
	if platform.IsMobile() {
		budget = min(budget, 8<<20)
	}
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

type thumbnailDecoder struct {
	src    bytes.Reader
	reader io.ReadCloser
}

var thumbnailReaders = sync.Pool{New: func() any { return new(thumbnailDecoder) }}

func (f thumbnailFrame) decodeRGBA(target int) (model.Thumbnail, error) {
	return f.decodeRGBAInto(target, nil)
}

func (f thumbnailFrame) decodeRGBAInto(target int, dst []byte) (model.Thumbnail, error) {
	n, ok := pixelBytes(f.width, f.height)
	if !ok || f.width != target || len(f.data) == 0 {
		return model.Thumbnail{}, errInvalidCache
	}
	allocRGBA := func() []byte {
		if len(dst) == n {
			return dst
		}
		return make([]byte, n)
	}
	switch f.data[0] {
	case thumbCodecRawRGB24:
		rgbLen := (n / 4) * 3
		if len(f.data) != 1+rgbLen {
			return model.Thumbnail{}, errInvalidCache
		}
		rgba := allocRGBA()
		unpackOpaqueRGB24(rgba, f.data[1:])
		return model.Thumbnail{RealTime: f.timestamp, Width: f.width, Height: f.height, RGBA: rgba}, nil
	case thumbCodecLZ4DeltaRGB24:
		rgbLen := (n / 4) * 3
		s := thumbScratchPool.Get().(*thumbScratch)
		if cap(s.packed) < rgbLen {
			s.packed = make([]byte, rgbLen)
		}
		rgb := s.packed[:rgbLen]
		ok := lz4DecompressBlock(rgb, f.data[1:])
		if !ok {
			if cap(s.packed) > 1<<20 {
				s.packed = nil
			}
			thumbScratchPool.Put(s)
			return model.Thumbnail{}, errInvalidCache
		}
		rgba := allocRGBA()
		unpackOpaqueDeltaRGB24(rgba, rgb)
		if cap(s.packed) > 1<<20 {
			s.packed = nil
		}
		thumbScratchPool.Put(s)
		return model.Thumbnail{RealTime: f.timestamp, Width: f.width, Height: f.height, RGBA: rgba}, nil
	case thumbCodecRawRGBA32:
		if len(f.data) != 1+n {
			return model.Thumbnail{}, errInvalidCache
		}
		rgba := allocRGBA()
		copy(rgba, f.data[1:])
		return model.Thumbnail{RealTime: f.timestamp, Width: f.width, Height: f.height, RGBA: rgba}, nil
	case thumbCodecLZ4RGBA32:
		rgba := allocRGBA()
		if !lz4DecompressBlock(rgba, f.data[1:]) {
			return model.Thumbnail{}, errInvalidCache
		}
		return model.Thumbnail{RealTime: f.timestamp, Width: f.width, Height: f.height, RGBA: rgba}, nil
	}

	// Backward-compatible fallback for existing zlib-encoded BEETHMB v2 entries.
	d := thumbnailReaders.Get().(*thumbnailDecoder)
	d.src.Reset(f.data)
	var err error
	if d.reader == nil {
		d.reader, err = zlib.NewReader(&d.src)
	} else {
		err = d.reader.(zlib.Resetter).Reset(&d.src, nil)
	}
	if err != nil {
		return model.Thumbnail{}, err
	}
	r := d.reader
	defer func() {
		r.Close()
		d.src.Reset(nil)
		thumbnailReaders.Put(d)
	}()
	rgba := allocRGBA()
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

func readCache(ctx context.Context, path string, size, limit int64, targetSec *float64) ([]thumbnailFrame, error) {
	if size < int64(cacheHeaderSize) || size > limit {
		return nil, errInvalidCache
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var header [cacheHeaderSize]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return nil, err
	}
	count := int(binary.LittleEndian.Uint32(header[len(cacheMagic):]))
	offset := int64(cacheHeaderSize)
	if string(header[:len(cacheMagic)]) != cacheMagic || count <= 0 || int64(count) > (size-offset)/(frameHeaderSize+1) {
		return nil, errInvalidCache
	}
	var frames []thumbnailFrame
	var selected thumbnailFrame
	var selectedOffset, selectedSize int64
	var frame [frameHeaderSize]byte
	for i := range count {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if size-offset < frameHeaderSize {
			return nil, errInvalidCache
		}
		if _, err := f.ReadAt(frame[:], offset); err != nil {
			return nil, err
		}
		offset += frameHeaderSize
		timestamp := math.Float64frombits(binary.LittleEndian.Uint64(frame[:]))
		n := int64(binary.LittleEndian.Uint32(frame[8:]))
		if n == 0 || n > size-offset || !validTimestamp(timestamp) {
			return nil, errInvalidCache
		}
		thumb := thumbnailFrame{
			timestamp: timestamp,
			width:     int(binary.LittleEndian.Uint32(frame[12:])), height: int(binary.LittleEndian.Uint32(frame[16:])),
		}
		if targetSec == nil {
			thumb.data = make([]byte, n)
			if _, err := f.ReadAt(thumb.data, offset); err != nil {
				return nil, err
			}
			frames = append(frames, thumb)
		} else if hasFrameTarget(*targetSec) {
			if i == 0 || math.Abs(timestamp-*targetSec) < math.Abs(selected.timestamp-*targetSec) {
				selected, selectedOffset, selectedSize = thumb, offset, n
			}
		} else if i == representativeFrameIndex(count) {
			selected, selectedOffset, selectedSize = thumb, offset, n
		}
		offset += n
	}
	if offset != size {
		return nil, errInvalidCache
	}
	if targetSec == nil {
		return frames, nil
	}
	selected.data = make([]byte, selectedSize)
	if _, err := f.ReadAt(selected.data, selectedOffset); err != nil {
		return nil, err
	}
	return []thumbnailFrame{selected}, nil
}
