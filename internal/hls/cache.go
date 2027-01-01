package hls

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DiskCache is shared by all open player windows using this storage directory.
// Only complete, public, finite VOD segments go here. URLs, headers, playlists
// and authorization data are never serialized. The mpv packet cache is separate.
type DiskCache struct {
	dir          string
	space        func(string) bool
	mu           sync.Mutex
	write        sync.Mutex
	generation   uint64
	budget, used int64
	entries      map[string]*list.Element
	lru          list.List
}

type diskEntry struct {
	key, name     string
	expires, size int64
	touched       time.Time
}

var segmentStores sync.Map // absolute directory -> *DiskCache

// SharedDiskCache applies a shared byte budget, including metadata. A nil
// space callback is useful on systems without a free-space constraint.
func SharedDiskCache(dir string, budget int64, space func(string) bool) *DiskCache {
	if dir == "" {
		return nil
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	v, _ := segmentStores.LoadOrStore(dir, &DiskCache{dir: dir, space: space})
	c := v.(*DiskCache)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.index()
	}
	c.budget = max(0, budget)
	c.trim(0)
	return c
}

func (c *DiskCache) index() {
	c.entries = make(map[string]*list.Element)
	files, _ := os.ReadDir(c.dir)
	var entries []diskEntry
	now := time.Now().Unix()
	for _, file := range files {
		name := file.Name()
		if file.Type().IsRegular() && strings.HasPrefix(name, ".bp-segment-") {
			// Interrupted writes never become valid segments.
			if info, err := file.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(c.dir, name))
			}
			continue
		}
		if !file.Type().IsRegular() || len(name) != 64+1+16+4 || name[64] != '-' || !strings.HasSuffix(name, ".seg") {
			continue
		}
		if _, err := hex.DecodeString(name[:64]); err != nil {
			continue
		}
		expiry, err := strconv.ParseInt(name[65:81], 16, 64)
		if err != nil {
			continue
		}
		info, err := file.Info()
		if err != nil {
			continue
		}
		if expiry <= now || info.Size() <= sha256.Size || info.Size() > maxSegment+sha256.Size {
			_ = os.Remove(filepath.Join(c.dir, name))
			continue
		}
		entries = append(entries, diskEntry{name[:64], name, expiry, info.Size(), info.ModTime()})
	}
	slices.SortFunc(entries, func(a, b diskEntry) int { return a.touched.Compare(b.touched) })
	for _, e := range entries {
		if old := c.entries[e.key]; old != nil {
			_ = c.remove(old)
		}
		c.add(e)
	}
}

func (c *DiskCache) add(e diskEntry) {
	c.entries[e.key] = c.lru.PushBack(e)
	c.used += e.size
}

func (c *DiskCache) remove(el *list.Element) error {
	e := el.Value.(diskEntry)
	if err := os.Remove(filepath.Join(c.dir, e.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(c.entries, e.key)
	c.lru.Remove(el)
	c.used -= e.size
	return nil
}

func (c *DiskCache) trim(extra int64) bool {
	// Bound metadata even for playlists made up of unusually small segments.
	for c.used+extra > c.budget || c.lru.Len() > 16384 || (extra > 0 && c.lru.Len() == 16384) {
		if c.lru.Front() == nil || c.remove(c.lru.Front()) != nil {
			return false
		}
	}
	return true
}

func (c *DiskCache) Bytes() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used
}

func (c *DiskCache) Clear() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	var err error
	for _, el := range c.entries {
		if e := c.remove(el); e != nil {
			err = errors.Join(err, e)
		}
	}
	return err
}

func (c *DiskCache) open(key string) *segmentBody {
	c.mu.Lock()
	el := c.entries[key]
	if el == nil {
		c.mu.Unlock()
		return nil
	}
	e := el.Value.(diskEntry)
	path := filepath.Join(c.dir, e.name)
	now := time.Now()
	if e.expires <= now.Unix() {
		_ = c.remove(el)
		c.mu.Unlock()
		return nil
	}
	c.lru.MoveToBack(el)
	_ = os.Chtimes(path, now, now)
	c.mu.Unlock()

	// Read outside the index lock. A concurrent eviction simply means a miss.
	f, err := openCachedSegment(path)
	if err == nil {
		var checksum [sha256.Size]byte
		body := &segmentBody{file: f, offset: sha256.Size, size: e.size - sha256.Size}
		hash := sha256.New()
		if _, err := io.ReadFull(f, checksum[:]); err == nil {
			if n, err := io.Copy(hash, body.reader()); err == nil && n == body.size && bytes.Equal(checksum[:], hash.Sum(nil)) {
				return body
			}
		}
		body.close()
	}
	c.mu.Lock()
	if c.entries[key] == el {
		_ = c.remove(el)
	}
	c.mu.Unlock()
	return nil
}

func (c *DiskCache) put(key string, body *segmentBody, expiry int64) {
	size := body.size + sha256.Size
	c.mu.Lock()
	generation := c.generation
	c.mu.Unlock()

	// Only one pending file can exceed the permanent budget. Keep the
	// index free for foreground hits while writing a speculative segment.
	c.write.Lock()
	defer c.write.Unlock()
	c.mu.Lock()
	if size > c.budget || body.size == 0 || body.size > maxSegment || c.entries[key] != nil {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	if os.MkdirAll(c.dir, 0700) != nil || c.space != nil && !c.space(c.dir) {
		return
	}
	tmp, err := os.CreateTemp(c.dir, ".bp-segment-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	var checksum [sha256.Size]byte
	hash := sha256.New()
	if _, err = tmp.Write(checksum[:]); err == nil {
		n, copyErr := io.Copy(io.MultiWriter(tmp, hash), body.reader())
		err = copyErr
		if err == nil && n != body.size {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			_, err = tmp.WriteAt(hash.Sum(checksum[:0]), 0)
		}
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return
	}
	name := fmt.Sprintf("%s-%016x.seg", key, expiry)
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.generation || size > c.budget || !c.trim(size) || os.Rename(tmp.Name(), filepath.Join(c.dir, name)) != nil {
		return
	}
	c.add(diskEntry{key, name, expiry, size, time.Now()})
}

func publicURL(u *url.URL) bool {
	if u == nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return false
	}
	// Some delivery services put expiring credentials in the path.
	for part := range strings.SplitSeq(strings.ToLower(u.Path), "/") {
		if len(part) > 64 || strings.ContainsAny(part, "=;~") || strings.HasPrefix(part, "token") || strings.HasPrefix(part, "sign") || strings.HasPrefix(part, "auth") {
			return false
		}
	}
	return true
}

func anonymousHeaders(h http.Header) bool {
	for key := range h {
		if !strings.EqualFold(key, "User-Agent") {
			return false
		}
	}
	return true
}

func cacheIdentity(text string, base *url.URL) string {
	if !publicURL(base) || strings.Contains(text, "#EXT-X-KEY:") {
		return ""
	}
	sum := sha256.Sum256([]byte(base.String() + "\n" + text))
	return string(sum[:])
}

// Never let a cached response outlive a server-specified freshness boundary.
func freshness(resp *http.Response) int64 {
	h := resp.Header
	if h.Get("Set-Cookie") != "" || h.Get("Content-Range") != "" || h.Get("Pragma") != "" {
		return 0
	}
	if vary := strings.Join(h.Values("Vary"), ","); vary != "" && !strings.EqualFold(vary, "Accept-Encoding") {
		return 0
	}
	now := time.Now().Unix()
	expiry := now + 6*3600
	age, _ := strconv.ParseInt(h.Get("Age"), 10, 64)
	for part := range strings.SplitSeq(strings.Join(h.Values("Cache-Control"), ","), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(strings.ToLower(part)), "=")
		switch strings.TrimSpace(k) {
		case "no-cache", "no-store", "private":
			return 0
		case "max-age", "s-maxage":
			life, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(v), "\""), 10, 32)
			if err != nil || life <= 0 || age < 0 || age >= life {
				return 0
			}
			expiry = min(expiry, now+life-age)
		}
	}
	if value := h.Get("Expires"); value != "" {
		expires, err := http.ParseTime(value)
		if err != nil {
			return 0
		}
		expiry = min(expiry, expires.Unix())
	}
	if expiry <= now {
		return 0
	}
	return expiry
}

func (s *Session) checkManifestCache(u *url.URL, resp *http.Response) {
	if s.opts.Cache == nil {
		return
	}
	if !publicURL(u) || resp.Request.Response != nil || freshness(resp) == 0 {
		s.cacheDisabled.Store(true)
	}
}

func (s *Session) cacheKey(p *playlist, u *url.URL) string {
	if s.opts.Cache == nil || s.cacheDisabled.Load() || p.cacheIdentity == "" || len(p.keys) > 0 || !publicURL(s.origin) || !publicURL(u) || !s.allowed(u, s.origin) {
		return ""
	}
	if !anonymousHeaders(s.opts.Headers) {
		return ""
	}
	sum := sha256.Sum256([]byte(p.cacheIdentity + "\n" + s.origin.String() + "\n" + s.opts.Headers.Get("User-Agent") + "\n" + u.String()))
	return hex.EncodeToString(sum[:])
}

func (s *Session) cached(p *playlist, u *url.URL) *segmentBody {
	if key := s.cacheKey(p, u); key != "" {
		return s.opts.Cache.open(key)
	}
	return nil
}

func (s *Session) cacheTarget(p *playlist, u *url.URL, resp *http.Response) (string, int64) {
	if resp.StatusCode != http.StatusOK || resp.Request.Response != nil || resp.Request.URL.String() != u.String() {
		return "", 0
	}
	if key := s.cacheKey(p, u); key != "" {
		return key, freshness(resp)
	}
	return "", 0
}

func (s *Session) storeCached(p *playlist, u *url.URL, resp *http.Response, body *segmentBody) {
	if resp.ContentLength >= 0 && body.size != resp.ContentLength {
		return
	}
	if key, expires := s.cacheTarget(p, u, resp); expires > 0 {
		s.opts.Cache.put(key, body, expires)
	}
}
