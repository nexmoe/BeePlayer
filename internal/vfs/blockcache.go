package vfs

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	defaultCacheBytes = 32 << 20
	maxPrefetch       = 4
)

type blockKey struct {
	stream string
	number int64
}

type cachedBlock struct {
	key   blockKey
	bytes []byte
}

type blockLoad struct {
	done chan struct{}
	data []byte
	err  error
}

type blockCache struct {
	mu          sync.Mutex
	limit, used int
	generation  uint64
	lru         list.List
	blocks      map[blockKey]*list.Element
	streamKeys  map[string]map[int64]struct{}
	loads       map[blockKey]*blockLoad
	prefetch    chan struct{}
	foreground  chan struct{}
}

func newBlockCache(limit int) *blockCache {
	if limit <= 0 {
		limit = defaultCacheBytes
	}
	return &blockCache{
		limit:      limit,
		blocks:     make(map[blockKey]*list.Element),
		streamKeys: make(map[string]map[int64]struct{}),
		loads:      make(map[blockKey]*blockLoad),
		prefetch:   make(chan struct{}, maxPrefetch),
		foreground: make(chan struct{}, min(8, max(1, limit/(4<<20)))),
	}
}

func blockSize(kind SourceKind) int64 {
	if kind.IsWebDAVDrive() {
		kind = SourceWebDAV
	} else if kind.IsNASShare() {
		kind = SourceSMB
	}
	switch kind {
	case SourceS3:
		return 2 << 20
	case SourceWebDAV:
		return 1 << 20
	case SourceSMB, SourceNFS:
		return 512 << 10
	default:
		return 256 << 10
	}
}

func (c *blockCache) start(ctx context.Context, key blockKey, load func() ([]byte, error), ahead bool) (*blockLoad, []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startLocked(ctx, key, load, ahead)
}

func (c *blockCache) startLocked(ctx context.Context, key blockKey, load func() ([]byte, error), ahead bool) (*blockLoad, []byte) {
	if ctx.Err() != nil {
		return nil, nil
	}
	if el := c.blocks[key]; el != nil {
		c.lru.MoveToFront(el)
		return nil, el.Value.(cachedBlock).bytes
	}
	if pending := c.loads[key]; pending != nil {
		return pending, nil
	}
	if ahead {
		select {
		case c.prefetch <- struct{}{}:
		default:
			return nil, nil
		}
	}
	generation := c.generation
	pending := &blockLoad{done: make(chan struct{})}
	c.loads[key] = pending
	go func() {
		var data []byte
		err := ctx.Err()
		if err == nil && !ahead {
			select {
			case c.foreground <- struct{}{}:
				defer func() { <-c.foreground }()
				err = ctx.Err()
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		if err == nil {
			data, err = load()
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if ahead {
			<-c.prefetch
		}
		delete(c.loads, key)
		pending.data, pending.err = data, err
		if generation == c.generation && err == nil && len(data) <= c.limit && ctx.Err() == nil {
			c.blocks[key] = c.lru.PushFront(cachedBlock{key, data})
			keys := c.streamKeys[key.stream]
			if keys == nil {
				keys = make(map[int64]struct{})
				c.streamKeys[key.stream] = keys
			}
			keys[key.number] = struct{}{}
			c.used += len(data)
			for c.used > c.limit {
				c.remove(c.lru.Back())
			}
		}
		close(pending.done)
	}()
	return pending, nil
}

func (c *blockCache) get(wait, life context.Context, key blockKey, load func() ([]byte, error)) ([]byte, error) {
	if err := wait.Err(); err != nil {
		return nil, err
	}
	pending, data := c.start(life, key, load, false)
	if data != nil {
		return data, nil
	}
	return pending.await(wait, life)
}

func (pending *blockLoad) await(wait, life context.Context) ([]byte, error) {
	if pending == nil {
		return nil, life.Err()
	}
	select {
	case <-wait.Done():
		return nil, wait.Err()
	case <-life.Done():
		return nil, life.Err()
	case <-pending.done:
		return pending.data, pending.err
	}
}

func (c *blockCache) remove(el *list.Element) {
	block := el.Value.(cachedBlock)
	delete(c.blocks, block.key)
	keys := c.streamKeys[block.key.stream]
	delete(keys, block.key.number)
	if len(keys) == 0 {
		delete(c.streamKeys, block.key.stream)
	}
	c.used -= len(block.bytes)
	c.lru.Remove(el)
}

// ClearMemoryCache drops buffered blocks without interrupting active streams.
// Outstanding reads still satisfy their callers but cannot refill the cache.
func (g *Gateway) ClearMemoryCache() {
	c := g.cache
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.used = 0
	c.lru.Init()
	clear(c.blocks)
	clear(c.streamKeys)
}

func (c *blockCache) forget(stream string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for number := range c.streamKeys[stream] {
		c.remove(c.blocks[blockKey{stream, number}])
	}
}

type blockSource struct {
	ctx       context.Context
	token     string
	provider  Provider
	entry     Entry
	path      string
	blockSize int64
	cache     *blockCache
	// Shared by all HTTP ranges of this stream, protected by cache.mu.
	lastNumber, window int64
}

func (s *blockSource) load(number int64) ([]byte, error) {
	offset := number * s.blockSize
	data := make([]byte, min(s.blockSize, s.entry.Size-offset))
	ctx, cancel := context.WithTimeout(WithExpectedETag(s.ctx, s.entry.ETag), 45*time.Second)
	defer cancel()
	var err error
	written := 0
	for attempt := 0; attempt < 3 && written < len(data); attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt > 0 && s.entry.ETag != "" {
			info, statErr := s.provider.Stat(ctx, s.path)
			if statErr != nil {
				err = statErr
				continue
			}
			if info.ETag != s.entry.ETag || info.Size != s.entry.Size {
				return nil, errors.New("remote media changed during playback")
			}
		}
		var stream ReadSeekCloser
		var size int64
		stream, size, err = s.provider.OpenRange(ctx, s.path, offset+int64(written), int64(len(data)-written))
		if err != nil {
			continue
		}
		if size >= 0 && size != s.entry.Size {
			stream.Close()
			return nil, errors.New("remote media size changed during playback")
		}
		var n int
		n, err = io.ReadFull(stream, data[written:])
		closeErr := stream.Close()
		written += n
		if err == nil {
			if closeErr != nil {
				return nil, closeErr
			}
			return data, nil
		}
	}
	return nil, fmt.Errorf("read remote media block: %w", err)
}

type blockReader struct {
	wait   context.Context
	source *blockSource
}

func (r blockReader) block(number int64) ([]byte, error) {
	s := r.source
	c := s.cache
	key := blockKey{s.token, number}
	if err := r.wait.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if err := s.ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	var data []byte
	if el := c.blocks[key]; el != nil {
		// Avoid allocating a load closure for every small read into a hot block.
		c.lru.MoveToFront(el)
		data = el.Value.(cachedBlock).bytes
	} else {
		pending, _ := c.startLocked(s.ctx, key, func() ([]byte, error) { return s.load(number) }, false)
		c.mu.Unlock()
		var err error
		data, err = pending.await(r.wait, s.ctx)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
	}
	if s.window == 0 || number != s.lastNumber {
		if s.window > 0 && number == s.lastNumber+1 {
			s.window = min(s.window+1, maxPrefetch)
		} else {
			s.window = 1
		}
		s.lastNumber = number
		// Reserve room for the current block, even in a small user cache.
		ahead := min(s.window, int64(c.limit)/s.blockSize-1, (s.entry.Size-1)/s.blockSize-number)
		for i := int64(1); i <= ahead && len(c.prefetch) < cap(c.prefetch); i++ {
			next := number + i
			k := blockKey{s.token, next}
			if c.blocks[k] == nil && c.loads[k] == nil {
				c.startLocked(s.ctx, k, func() ([]byte, error) { return s.load(next) }, true)
			}
		}
	}
	c.mu.Unlock()
	return data, nil
}

func (r blockReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, errors.New("negative block offset")
	}
	s := r.source
	written := 0
	for len(p) > 0 && offset < s.entry.Size {
		number := offset / s.blockSize
		data, err := r.block(number)
		if err != nil {
			return written, err
		}
		n := copy(p, data[offset%s.blockSize:])
		if n == 0 {
			return written, io.ErrUnexpectedEOF
		}
		written += n
		offset += int64(n)
		p = p[n:]
	}
	if len(p) > 0 {
		return written, io.EOF
	}
	return written, nil
}
