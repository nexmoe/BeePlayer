package app

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Detail, player and playlist use different row IDs for the same site. Map
// them by the underlying edition, keeping the automatic row separate.
type sourceRows map[string]string

func (rows sourceRows) add(id, path, site string) bool {
	key := library.MediaFileID("", path) + strconv.Quote(site)
	if _, exists := rows[key]; exists || site == "" || path == "" {
		return false
	}
	rows[key] = id
	return true
}

type comparisonKey struct {
	provider    *vfs.PluginSource
	revision    uint64
	file, sites string
}

type sourceMeasurement struct {
	key    string
	size   model.StreamSize
	sample model.StreamNetworkSample
}

type sourceComparison struct {
	results  []sourceMeasurement
	changed  chan struct{}
	finished time.Time
	cancel   context.CancelFunc
	readers  int
}

type sourceComparisons struct {
	mu       sync.Mutex
	batches  map[comparisonKey]*sourceComparison
	starting map[string]*sourceStartup
}

type sourceStartup struct {
	done    chan struct{}
	players int
}

// Yield the next probe to playback. A running transfer stays in the shared
// slot until it publishes its result or is canceled.
func (cache *sourceComparisons) beginStartup(file string) func() {
	cache.mu.Lock()
	if cache.starting == nil {
		cache.starting = make(map[string]*sourceStartup)
	}
	start := cache.starting[file]
	if start == nil {
		start = &sourceStartup{done: make(chan struct{})}
		cache.starting[file] = start
	}
	start.players++
	// The display key contains only site names. A playback resolver may
	// return new signed requests for those same names. Rebuild completed
	// rows from validated VFS samples, keeping live comparisons attached.
	for key, batch := range cache.batches {
		if key.file == file && !batch.finished.IsZero() {
			delete(cache.batches, key)
		}
	}
	cache.mu.Unlock()
	return func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		start.players--
		if start.players == 0 {
			delete(cache.starting, file)
			close(start.done)
		}
	}
}

type backgroundComparisonKey struct{}
type backgroundComparison struct {
	cache *sourceComparisons
	file  string
}

func waitForStartup(ctx context.Context) {
	bg, ok := ctx.Value(backgroundComparisonKey{}).(backgroundComparison)
	if !ok {
		return
	}
	bg.cache.mu.Lock()
	start := bg.cache.starting[bg.file]
	bg.cache.mu.Unlock()
	if start != nil {
		select {
		case <-start.done:
		case <-ctx.Done():
		}
	}
}

// Share only display data. Playback still resolves and verifies the exact
// signed requests before it can reuse any evidence for route selection.
func (a *Application) compareSources(ctx context.Context, ps *vfs.PluginSource, path string, rows sourceRows,
	run func(context.Context, player.SourceReport), report player.SourceReport,
) {
	if ctx.Err() != nil {
		return
	}
	// The optional automatic row has no counterpart in the player.
	sites := slices.Sorted(maps.Keys(rows))
	caps, _ := ps.CatalogCapabilities()
	key := comparisonKey{ps, caps.Revision, library.MediaFileID(ps.ID(), path), strings.Join(sites, "")}
	cache := &a.media.comparisons
	cache.mu.Lock()
	if cache.batches == nil {
		cache.batches = make(map[comparisonKey]*sourceComparison)
	}
	for k, batch := range cache.batches {
		if !batch.finished.IsZero() && time.Since(batch.finished) >= vfs.MenuSampleLifetime {
			delete(cache.batches, k)
		}
	}
	b := cache.batches[key]
	if b == nil {
		parent, done, err := a.startMediaWork()
		if err != nil {
			cache.mu.Unlock()
			return
		}
		work, cancel := context.WithCancel(parent)
		b = &sourceComparison{changed: make(chan struct{}), cancel: cancel}
		cache.batches[key] = b
		go func() {
			defer done()
			defer cancel()
			work = context.WithValue(work, backgroundComparisonKey{}, backgroundComparison{cache, key.file})
			waitForStartup(work)
			byID := make(map[string]string, len(rows))
			for target, id := range rows {
				byID[id] = target
			}
			run(work, func(id string, size model.StreamSize, sample model.StreamNetworkSample) {
				cache.mu.Lock()
				defer cache.mu.Unlock()
				b.results = append(b.results, sourceMeasurement{byID[id], size, sample})
				close(b.changed)
				b.changed = make(chan struct{})
			})
			cache.mu.Lock()
			b.finished = time.Now()
			// Replaying an existing startup sample cannot renew its hour.
			for _, row := range b.results {
				if at := row.sample.MeasuredAt; !at.IsZero() && at.Before(b.finished) {
					b.finished = at
				}
			}
			close(b.changed)
			cache.mu.Unlock()
		}()
	}
	b.readers++
	cache.mu.Unlock()
	defer func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		b.readers--
		if b.readers == 0 && b.finished.IsZero() {
			// The detail can unmount before the new player has loaded.
			time.AfterFunc(2*vfs.PlaybackProbeBudget, func() {
				cache.mu.Lock()
				defer cache.mu.Unlock()
				if b.readers == 0 && b.finished.IsZero() && cache.batches[key] == b {
					delete(cache.batches, key)
					b.cancel()
				}
			})
		}
	}()

	// Replay the completed prefix first, then follow this same comparison.
	// Slow or closed views never block the network workers or other views.
	for next := 0; ctx.Err() == nil; {
		cache.mu.Lock()
		results, changed, finished := b.results[next:], b.changed, !b.finished.IsZero()
		cache.mu.Unlock()
		for _, result := range results {
			if id, ok := rows[result.key]; ok && ctx.Err() == nil {
				report(id, result.size, result.sample)
			}
		}
		if finished {
			return
		}
		next += len(results)
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}
