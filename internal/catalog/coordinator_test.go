package catalog

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type fakeSource struct {
	read func(context.Context, vfs.CatalogQueryRequest) (vfs.CatalogPage, error)
}

func (fakeSource) CatalogCapabilities() (vfs.CatalogCapabilities, bool) {
	return vfs.CatalogCapabilities{Browse: true, Search: true, Schema: vfs.PluginLibrarySchema{Catalog: &vfs.CatalogSchema{Version: 1}}}, true
}
func (p fakeSource) QueryCatalog(ctx context.Context, r vfs.CatalogQueryRequest) (vfs.CatalogPage, error) {
	return p.read(ctx, r)
}
func (p fakeSource) SearchCatalog(ctx context.Context, r vfs.CatalogSearchRequest) (vfs.CatalogPage, error) {
	return p.read(ctx, r)
}
func (fakeSource) GetCatalogDetail(ctx context.Context, r vfs.CatalogDetailRequest) (vfs.CatalogDetail, error) {
	return vfs.CatalogDetail{}, nil
}

func TestBoundedCatalog(t *testing.T) {
	var count atomic.Int32
	p := fakeSource{func(ctx context.Context, r vfs.CatalogQueryRequest) (vfs.CatalogPage, error) {
		count.Add(1)
		if r.Limit != 30 {
			t.Errorf("default page size %d", r.Limit)
		}
		return vfs.CatalogPage{Items: []vfs.CatalogCard{{ID: r.Cursor}}}, nil
	}}
	var c Coordinator
	s := Source{ID: "a"}
	for i := range 100 {
		page, err := c.Page(t.Context(), s, p, vfs.CatalogQueryRequest{Cursor: fmt.Sprint(i)}, false)
		if err != nil || page.Items[0].ID != fmt.Sprint(i) {
			t.Fatal(page, err)
		}
		page.Items[0].ID = "mutated"
	}
	if len(c.pages) != MaxPages || c.size > MaxBytes {
		t.Fatalf("cached %d pages, %d bytes", len(c.pages), c.size)
	}
	r := vfs.CatalogQueryRequest{Cursor: "99"}
	got, err := c.Page(t.Context(), s, p, r, false)
	if err != nil || got.Items[0].ID != "99" || count.Load() != 100 {
		t.Fatal(got, err, count.Load())
	}
	_, _ = c.Page(t.Context(), s, p, r, true)
	_, _ = c.Page(t.Context(), Source{ID: "b"}, p, r, false)
	if count.Load() != 102 {
		t.Fatal("cache scope or refresh")
	}
	c.Invalidate(func(src Source) bool { return src.ID == s.ID })
	if len(c.pages) != 1 {
		t.Fatal("invalidated another subscription")
	}
}

func TestCatalogCoalescing(t *testing.T) {
	var c Coordinator
	var calls atomic.Int32
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	p := fakeSource{func(ctx context.Context, r vfs.CatalogQueryRequest) (vfs.CatalogPage, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return vfs.CatalogPage{}, ctx.Err()
		}
		return vfs.CatalogPage{}, nil
	}}
	read := func(ctx context.Context) error {
		_, err := c.Page(ctx, Source{ID: "one"}, p, vfs.CatalogQueryRequest{}, false)
		return err
	}
	first, cancel := context.WithCancel(t.Context())
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- read(first) }()
	<-started
	go func() { secondDone <- read(t.Context()) }()
	deadline := time.Now().Add(time.Second)
	for {
		readers := 0
		c.mu.Lock()
		for _, f := range c.requests {
			readers += f.readers
		}
		c.mu.Unlock()
		if readers == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second caller did not subscribe")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if !errors.Is(<-firstDone, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	close(release)
	if err := <-secondDone; err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
}

func TestCatalogConcurrencyAndRetirement(t *testing.T) {
	var c Coordinator
	var wg sync.WaitGroup
	started := make(chan bool, 12)
	p := fakeSource{func(ctx context.Context, r vfs.CatalogQueryRequest) (vfs.CatalogPage, error) {
		started <- true
		<-ctx.Done()
		// Ignore cancellation as an uncooperative plugin might do.
		return vfs.CatalogPage{}, nil
	}}
	for i := range 12 {
		wg.Go(func() {
			_, err := c.Page(t.Context(), Source{ID: fmt.Sprint(i)}, p, vfs.CatalogQueryRequest{}, false)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("late publish: %v", err)
			}
		})
	}
	for range 4 {
		<-started
	}
	for {
		c.mu.Lock()
		n := len(c.requests)
		c.mu.Unlock()
		if n == 12 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(started) != 0 {
		t.Fatal("more than four providers running")
	}
	c.Invalidate(func(Source) bool { return true })
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.requests)+len(c.pages) != 0 {
		t.Fatal("stale cache after invalidation")
	}
}
