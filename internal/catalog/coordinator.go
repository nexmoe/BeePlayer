// Package catalog coordinates on-demand reads. A request belongs to exactly
// one subscription and one generation of its provider and credentials.
package catalog

import (
	"container/list"
	"context"
	"encoding/json"
	"io/fs"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const (
	// Reserve another 8 MiB in the app for the card and detail views.
	MaxPages = 32
	MaxBytes = 24 << 20
	MaxAge   = 5 * time.Minute
)

type Source struct {
	ID, Provider string
	Revision     uint64
}

type key struct {
	Source
	detail bool
	params string
}
type entry struct {
	key     key
	data    []byte
	expires time.Time
}
type flight struct {
	done    chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	readers int
	data    []byte
	err     error
}

type Coordinator struct {
	mu       sync.Mutex
	slots    chan struct{}
	requests map[key]*flight
	pages    map[key]*list.Element
	lru      list.List
	size     int
}

func (c *Coordinator) forget(el *list.Element) {
	p := el.Value.(entry)
	delete(c.pages, p.key)
	c.size -= len(p.data) + len(p.key.params)
	c.lru.Remove(el)
}
func (c *Coordinator) save(k key, data []byte) {
	if el := c.pages[k]; el != nil {
		c.forget(el)
	}
	size := len(data) + len(k.params)
	if size > MaxBytes {
		return
	}
	n := 0
	now := time.Now()
	for el := c.lru.Front(); el != nil; {
		next := el.Next()
		e := el.Value.(entry)
		if !now.Before(e.expires) || e.key.Source == k.Source && n >= MaxPages-1 {
			c.forget(el)
		} else if e.key.Source == k.Source {
			n++
		}
		el = next
	}
	for c.size+size > MaxBytes {
		c.forget(c.lru.Back())
	}
	c.size += size
	c.pages[k] = c.lru.PushFront(entry{k, data, now.Add(MaxAge)})
}

// Invalidate also interrupts waiters. A provider that ignores cancellation
// cannot publish a stale response into a subsequent request for the same key.
func (c *Coordinator) Invalidate(matches func(Source) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, el := range c.pages {
		if matches(k.Source) {
			c.forget(el)
		}
	}
	for k, f := range c.requests {
		if matches(k.Source) {
			delete(c.requests, k)
			f.cancel()
		}
	}
}

func (c *Coordinator) run(k key, f *flight, load func(context.Context) (any, error)) {
	var data []byte
	var err error
	select {
	case c.slots <- struct{}{}:
		if err = f.ctx.Err(); err == nil {
			var v any
			v, err = load(f.ctx)
			if err == nil {
				data, err = json.Marshal(v)
			}
		}
		<-c.slots
	case <-f.ctx.Done():
		err = f.ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if f.ctx.Err() != nil {
		err = f.ctx.Err()
	}
	if c.requests[k] == f {
		delete(c.requests, k)
		if err == nil {
			c.save(k, data)
		}
	} else {
		err = context.Canceled
	}
	f.data, f.err = data, err
	close(f.done)
	f.cancel()
}

func (c *Coordinator) get(ctx context.Context, s Source, detail, refresh bool, r, out any, load func(context.Context) (any, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	params, err := json.Marshal(r)
	if err != nil {
		return err
	}
	k := key{s, detail, string(params)}
	c.mu.Lock()
	if c.slots == nil {
		c.slots = make(chan struct{}, 4)
		c.requests = make(map[key]*flight)
		c.pages = make(map[key]*list.Element)
	}
	if el := c.pages[k]; el != nil {
		e := el.Value.(entry)
		if !refresh && time.Now().Before(e.expires) {
			c.lru.MoveToFront(el)
			c.mu.Unlock()
			return json.Unmarshal(e.data, out)
		}
		c.forget(el)
	}
	f := c.requests[k]
	if f == nil || f.ctx.Err() != nil {
		timeout := 4 * time.Second
		if detail {
			timeout = 7 * time.Second
		}
		// Subscribers have independent cancellation, including the first one.
		run, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		f = &flight{ctx: run, cancel: cancel, done: make(chan struct{})}
		c.requests[k] = f
		go c.run(k, f, load)
	}
	f.readers++
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		c.mu.Lock()
		f.readers--
		if f.readers == 0 && c.requests[k] == f {
			delete(c.requests, k)
			f.cancel()
		}
		c.mu.Unlock()
		return ctx.Err()
	case <-f.ctx.Done():
		select {
		case <-f.done:
		default:
			return f.ctx.Err()
		}
	case <-f.done:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal(f.data, out)
}

func (c *Coordinator) Page(ctx context.Context, s Source, p vfs.CatalogProvider, r vfs.CatalogQueryRequest, refresh bool) (vfs.CatalogPage, error) {
	var out vfs.CatalogPage
	if r.Limit == 0 {
		r.Limit = 30
	}
	if r.Category == "" {
		r.Category = "all"
	}
	caps, ok := p.CatalogCapabilities()
	if !ok || caps.Revision != s.Revision || caps.Provider != s.Provider || caps.ValidateQuery(r) != nil {
		return out, fs.ErrInvalid
	}
	err := c.get(ctx, s, false, refresh, r, &out, func(ctx context.Context) (any, error) {
		if r.Query != "" {
			return p.SearchCatalog(ctx, r)
		}
		return p.QueryCatalog(ctx, r)
	})
	return out, err
}
func (c *Coordinator) Detail(ctx context.Context, s Source, p vfs.CatalogProvider, r vfs.CatalogDetailRequest, refresh bool) (vfs.CatalogDetail, error) {
	var out vfs.CatalogDetail
	if r.Limit == 0 {
		r.Limit = 200
	}
	caps, ok := p.CatalogCapabilities()
	if !ok || caps.Revision != s.Revision || caps.Provider != s.Provider || r.Season < 0 || r.Season > 9999 || r.Limit < 1 || r.Limit > 200 || !vfs.ValidCatalogID(r.ID) || r.AnchorPath != "" && !vfs.ValidCatalogPath(r.AnchorPath) {
		return out, fs.ErrInvalid
	}
	err := c.get(ctx, s, true, refresh, r, &out, func(ctx context.Context) (any, error) { return p.GetCatalogDetail(ctx, r) })
	return out, err
}
