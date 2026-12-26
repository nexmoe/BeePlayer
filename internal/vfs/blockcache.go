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

const defaultCacheBytes = 32 << 20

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
	lru         list.List
	blocks      map[blockKey]*list.Element
	loads       map[blockKey]*blockLoad
	prefetch    chan struct{}
}

func newBlockCache(limit int) *blockCache {
	if limit <= 0 {
		limit = defaultCacheBytes
	}
	return &blockCache{limit: limit, blocks: make(map[blockKey]*list.Element), loads: make(map[blockKey]*blockLoad), prefetch: make(chan struct{}, 2)}
}

func blockSize(kind SourceKind) int64 {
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
	pending := &blockLoad{done: make(chan struct{})}
	c.loads[key] = pending
	go func() {
		if ahead {
			defer func() { <-c.prefetch }()
		}
		data, err := load()
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.loads, key)
		pending.data, pending.err = data, err
		if err == nil && len(data) <= c.limit && ctx.Err() == nil {
			c.blocks[key] = c.lru.PushFront(cachedBlock{key, data})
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
	c.used -= len(block.bytes)
	c.lru.Remove(el)
}

func (c *blockCache) forget(stream string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, el := range c.blocks {
		if key.stream == stream {
			c.remove(el)
		}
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

func (r blockReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, errors.New("negative block offset")
	}
	s := r.source
	written := 0
	for len(p) > 0 && offset < s.entry.Size {
		number := offset / s.blockSize
		data, err := s.cache.get(r.wait, s.ctx, blockKey{s.token, number}, func() ([]byte, error) { return s.load(number) })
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
		next := number + 1
		if next <= (s.entry.Size-1)/s.blockSize {
			s.cache.start(s.ctx, blockKey{s.token, next}, func() ([]byte, error) { return s.load(next) }, true)
		}
	}
	if len(p) > 0 {
		return written, io.EOF
	}
	return written, nil
}
