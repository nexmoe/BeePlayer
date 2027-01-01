package welcome

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// The session and pages are owned by the UI thread. Workers only receive a
// request snapshot and publish immutable results through the window's poster.
type catalogTarget struct {
	Source   string
	Revision uint64
	Request  vfs.CatalogQueryRequest
}
type catalogPageState struct {
	target     catalogTarget
	cursor     string
	seen       map[string]bool
	ids        map[string]bool
	busy, done bool
	err        error
	empty      int
	facets     vfs.CatalogFacets
}
type catalogWall struct {
	rev           *ui.Signal[uint64]
	key           string
	ctx           context.Context
	cancel        context.CancelFunc
	pages         []*catalogPageState
	items         []MediaCard
	filterOptions catalogFilterOptions
	origins       map[string][]MediaCard
	series        map[string][]catalogSeriesEntry
	requests      chan struct{}
	onPageLoaded  func([]MediaCard)
}

type catalogSelection struct {
	libraryMediaFilters
	scope   string
	order   LibrarySort
	private map[string]string
}

func (s catalogSelection) matchesSource(id string) bool {
	if s.scope != "" && s.scope != indexScope && s.scope != id {
		return false
	}
	for key := range s.private {
		if owner, _, ok := strings.Cut(key, "\x00"); ok && owner != id {
			return false
		}
	}
	return true
}

func (s catalogSelection) targets(bindings []catalogBinding, query string) []catalogTarget {
	if s.scope == indexScope || s.order == SortRecentlyAdded || s.filter == FilterOffline || s.filter == FilterUnwatched {
		return nil
	}
	var targets []catalogTarget
	for _, b := range bindings {
		src := b.source
		if !s.matchesSource(src.ID) || query != "" && !src.Search || query == "" && !src.Browse || src.Schema.Catalog == nil {
			continue
		}
		if b.tab.Category != "all" && !slices.Contains(src.Schema.Catalog.Categories, b.tab.Category) {
			continue
		}
		req := vfs.CatalogQueryRequest{Category: b.tab.Category, Query: query, Genre: s.genre, Region: s.region, Year: s.year, Limit: 30}
		for _, sort := range src.Schema.Catalog.Sorts {
			if sort.ID == string(s.order) {
				req.Sort = sort.ID
				break
			}
		}
		for _, field := range src.Schema.Filters {
			if val := s.private[privateControlKey(src.ID, field.ID)]; val != "" {
				if req.Filters == nil {
					req.Filters = map[string][]string{}
				}
				req.Filters[field.ID] = strings.Split(val, "\x00")
			}
		}
		targets = append(targets, catalogTarget{Source: src.ID, Revision: src.Revision, Request: req})
	}
	return targets
}

func (wall *catalogWall) suspend() {
	if wall.cancel != nil {
		wall.cancel()
		wall.cancel = nil
	}
}

func (wall *catalogWall) reset() {
	wall.suspend()
	*wall = catalogWall{rev: wall.rev}
}

func (w *WelcomeWindow) beginCatalog(targets []catalogTarget) {
	wall := &w.catalogWall
	wall.rev.Get()
	data, _ := json.Marshal(targets)
	key := i18n.Locale() + ":" + string(data)
	if key != wall.key {
		previous := wall.pages
		filterOptions := wall.filterOptions
		wall.reset()
		wall.key = key
		wall.filterOptions = filterOptions
		for _, t := range targets {
			p := &catalogPageState{target: t, seen: map[string]bool{}, ids: map[string]bool{}}
			// Keep choices visible while a new selection loads, including empty responses.
			for _, old := range previous {
				prev := old.target
				if prev.Source == t.Source && prev.Revision == t.Revision && prev.Request.Category == t.Request.Category && prev.Request.Query == t.Request.Query {
					p.facets = old.facets
					break
				}
			}
			wall.pages = append(wall.pages, p)
		}
	} else if wall.cancel != nil && wall.ctx.Err() == nil {
		return
	}
	wall.ctx, wall.cancel = w.catalogQueryContext()
	for _, p := range wall.pages {
		if p.busy || len(p.seen) == 0 && p.err == nil {
			p.busy = false
			w.loadCatalogPage(p, false)
		}
	}
}

func (w *WelcomeWindow) loadCatalogPage(p *catalogPageState, refresh bool) {
	w.catalogWall.loadPage(w, p, refresh)
}

// A home chart has an independent cursor and lifetime. Its pages must never
// advance the library grid or another chart using the same subscription.
func requestCatalogPage(ctx context.Context, lib CatalogLibrary, requests chan struct{}, source string, req vfs.CatalogQueryRequest, refresh bool) (CatalogPage, error) {
	if requests != nil {
		select {
		case requests <- struct{}{}:
			defer func() { <-requests }()
		case <-ctx.Done():
			return CatalogPage{}, ctx.Err()
		}
	}
	return lib.CatalogPage(ctx, source, req, refresh)
}

func (wall *catalogWall) loadPage(w *WelcomeWindow, p *catalogPageState, refresh bool) {
	ctx := wall.ctx
	if ctx == nil || ctx.Err() != nil || p.busy || p.done || !slices.Contains(wall.pages, p) {
		return
	}
	p.busy, p.err = true, nil
	req := p.target.Request
	req.Cursor = p.cursor
	delay := w.pluginSearchDebounce
	lib := w.deps.Library.(CatalogLibrary)
	requests := wall.requests
	go func() {
		if req.Query != "" && req.Cursor == "" && !refresh {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		page, err := requestCatalogPage(ctx, lib, requests, p.target.Source, req, refresh)
		if ctx.Err() != nil {
			return
		}
		w.poster.postIfBound(func() {
			if ctx.Err() != nil || wall.ctx != ctx || !slices.ContainsFunc(lib.CatalogSources(), func(src CatalogSource) bool {
				return src.ID == p.target.Source && src.Revision == p.target.Revision && (req.Query != "" || src.Browse)
			}) {
				return
			}
			p.busy = false
			p.err = err
			if err == nil {
				wall.appendPage(p, page)
				if wall.onPageLoaded != nil {
					wall.onPageLoaded(wall.items)
				}
				if p.err == nil && p.empty == 1 && !p.done {
					wall.loadPage(w, p, false)
				}
			} else if wall.onPageLoaded != nil && len(wall.items) == 0 {
				wall.onPageLoaded(nil)
			}
			wall.rev.Set(wall.rev.Peek() + 1)
		})
	}()
}

func appendChoices[T comparable](a, b []T) []T {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(a, v)
		}
	}
	return a
}

func (wall *catalogWall) appendPage(p *catalogPageState, page CatalogPage) {
	if page.NextCursor != "" && (p.cursor == page.NextCursor || p.seen[page.NextCursor]) {
		p.err = errors.New(i18n.T("welcome.catalog.repeatedPage"))
		return
	}
	p.seen[p.cursor] = true
	p.cursor = page.NextCursor
	p.done = p.cursor == ""
	p.empty++
	for _, c := range page.Items {
		if c.ID == "" || p.ids[c.ID] {
			continue
		}
		p.empty = 0
		p.ids[c.ID] = true
		wall.items = append(wall.items, c)
	}
	f := &p.facets
	f.Genres = appendChoices(f.Genres, page.Facets.Genres)
	f.Regions = appendChoices(f.Regions, page.Facets.Regions)
	f.Years = appendChoices(f.Years, page.Facets.Years)
	if f.Filters == nil {
		f.Filters = map[string][]string{}
	}
	for k, opts := range page.Facets.Filters {
		f.Filters[k] = appendChoices(f.Filters[k], opts)
	}
}

func (w *WelcomeWindow) loadMoreCatalog() {
	started := false
	for _, p := range w.catalogWall.pages {
		if p.err == nil && !p.busy && !p.done && p.empty < 2 {
			started = true
			w.loadCatalogPage(p, false)
		}
	}
	if started {
		w.catalogWall.rev.Set(w.catalogWall.rev.Peek() + 1)
	}
}

// Close can run before the native view owner is disposed. A shared lifetime
// cancels both details and listing requests without touching UI-thread state.
func (w *WelcomeWindow) catalogQueryContext() (context.Context, context.CancelFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.catalogCtx == nil {
		w.catalogCtx, w.catalogCancel = context.WithCancel(context.Background())
	}
	return context.WithCancel(w.catalogCtx)
}

func (w *WelcomeWindow) cancelCatalogQueries() {
	w.mu.Lock()
	cancel := w.catalogCancel
	w.catalogCtx, w.catalogCancel = nil, nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
