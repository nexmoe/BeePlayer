package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// The selected source belongs to this playback request. Never change shared
// plugin configuration or store resolved URLs/headers in the library.
type playbackSourceKey struct{}

func (a *Application) playIndexedURL(ctx context.Context, u *url.URL) error {
	if u.Scheme != "beeplayer-file" {
		return fs.ErrInvalid
	}
	file, err := a.LibraryDB.GetMediaFile(ctx, u.Opaque)
	if err != nil {
		return err
	}
	if choice := u.Query().Get("playbackSource"); choice != "" {
		ctx = context.WithValue(ctx, playbackSourceKey{}, choice)
	}
	return a.playMediaFile(ctx, file)
}

func (a *Application) playLibraryVersion(ctx context.Context, id, version string) error {
	detail, ok := (welcomeLibrary{welcomeBridge{app: a}}).GetDetail(id)
	if !ok {
		return fs.ErrNotExist
	}
	for _, v := range detail.Versions {
		if v.ID != version {
			continue
		}
		u, err := url.Parse(v.PlayURL)
		if err != nil {
			return err
		}
		return a.playIndexedURL(ctx, u)
	}
	return fmt.Errorf("unknown version for this item")
}

func filterValues(p *vfs.PluginClassification, id string) []string {
	for _, f := range p.Filters {
		if f.ID == id {
			return f.Values
		}
	}
	return nil
}

// Reuse the original file and progress key for a pinned route. Multiple scans
// may have discovered overlapping subsets of the same site's routes.
func (idx welcomeLibraryIndex) movieVersions(files []library.MediaFile, base []welcome.MediaVersion) []welcome.MediaVersion {
	var out []welcome.MediaVersion
	seen := map[string]bool{}
	auto := i18n.T("enum.seekOption.auto")
	for i, file := range files {
		v := base[i]
		item := idx.itemByID[file.ItemID]
		if item == nil || item.Kind != "movie" {
			return base
		}
		meta := library.DecodeMediaMetadata(item.MetadataJSON)
		p := meta.PluginLibrary
		if p == nil {
			return base
		}
		schema := idx.providers[p.Provider]
		sites := filterValues(p, schema.PlaybackSourceFilter)
		if !schema.GroupMoviesByTitleYear && len(sites) < 2 {
			return base
		}
		_, edition := library.PluginMovieTitle(firstNonempty(meta.PluginTitle, item.Title))
		lang := strings.Join(filterValues(p, "language"), "/")
		if strings.Contains(edition, "版") || strings.Contains(edition, "语") {
			lang = strings.TrimSuffix(edition, "版")
		}
		quality := firstNonempty(v.Resolution, strings.Join(filterValues(p, "quality"), "/"))
		if quality == "" && !strings.Contains(edition, "语") && !strings.Contains(edition, "版") {
			quality = edition
		}
		format := strings.Join(filterValues(p, "format"), "/")
		label := func(site string) string {
			var parts []string
			for _, part := range []string{lang, site, quality, format} {
				if part != "" && !slices.Contains(parts, part) {
					parts = append(parts, part)
				}
			}
			return firstNonempty(strings.Join(parts, " · "), edition, v.Label)
		}
		if len(sites) == 0 {
			v.Label = label("")
			out = append(out, v)
			continue
		}
		if (i == 0 && len(sites) > 1) || v.IsLocalCopy {
			v.Label = label(auto)
			out = append(out, v)
		}
		for _, site := range sites {
			name := label(site)
			if seen[name] {
				continue
			}
			seen[name] = true
			pick := v
			pick.Label = name
			// A single-site file can use its original automatic resolution.
			if len(sites) > 1 || v.IsLocalCopy {
				query := url.Values{"playbackSource": {site}}.Encode()
				pick.ID += "?" + query
				pick.PlayURL += "?" + query
				pick.IsLocalCopy = false
				// A pinned route need not serve the indexed or downloaded file.
				pick.Size = 0
			}
			out = append(out, pick)
		}
	}
	return out
}

// Use the same pinned-route validation as playback. An online detail may go
// stale while its menu is visible, and a retired route must not reach the JS
// resolver. Only indexed files are allowed to activate a dormant provider.
func (b welcomeLibrary) resolveVersionStream(ctx context.Context, v welcome.MediaVersion) (*vfs.PluginSource, vfs.PluginStream, error) {
	u, err := url.Parse(v.PlayURL)
	if err != nil || v.IsLocalCopy {
		return nil, vfs.PluginStream{}, fs.ErrInvalid
	}
	q := u.Query()
	var ps *vfs.PluginSource
	switch u.Scheme {
	case "beeplayer-file":
		p, _ := b.app.sourceProvider(ctx, v.SourceID)
		ps, _ = p.(*vfs.PluginSource)
		ctx = context.WithValue(ctx, playbackSourceKey{}, q.Get("playbackSource"))
	case "beeplayer-vfs":
		if q.Get("catalog") == "" || q.Get("source") != v.SourceID || q.Get("path") != v.Path {
			return nil, vfs.PluginStream{}, fs.ErrInvalid
		}
		ctx, err = b.app.catalogPlaybackContext(ctx, u)
		if err != nil {
			return nil, vfs.PluginStream{}, err
		}
		p, _, _ := b.app.activeCatalog(v.SourceID)
		ps, _ = p.(*vfs.PluginSource)
	}
	if ps == nil || ctx.Err() != nil {
		return nil, vfs.PluginStream{}, fs.ErrClosed
	}
	stream, err := ps.ResolvePlaybackStream(ctx, v.Path)
	return ps, stream, err
}

// PreviewSmartSource resolves the automatic choice with the same alternatives
// as playback, then reports its preferred source without opening a player.
func (b welcomeLibrary) PreviewSmartSource(view context.Context, version welcome.MediaVersion, report func(string)) {
	b.app.mediaBackground(func(parent context.Context) {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		stop := context.AfterFunc(view, cancel)
		defer stop()
		ps, stream, err := b.resolveVersionStream(context.WithValue(ctx, playbackAlternativesKey{}, true), version)
		var label string
		if err == nil && stream.Direct {
			label = ps.PreviewPlaybackSource(ctx, stream)
		}
		if view.Err() == nil && parent.Err() == nil {
			report(label)
		}
	})
}

// ProbeVersionSizes is requested by the open menu only. Resolve choices just
// like playback, but never start a player, fetch subtitles or change progress.
func (b welcomeLibrary) ProbeVersionSizes(view context.Context, versions []welcome.MediaVersion, report func(string, vfs.StreamSize)) {
	b.probeVersions(view, versions, false, func(id string, size vfs.StreamSize, _ vfs.StreamNetworkSample) {
		report(id, size)
	})
}

// ProbeVersionDetails shares the resolved stream and network slot for metadata
// and transfer samples. Neither request changes the active playback route.
func (b welcomeLibrary) ProbeVersionDetails(view context.Context, versions []welcome.MediaVersion, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	b.probeVersions(view, versions, true, report)
}

func (b welcomeLibrary) probeVersions(view context.Context, versions []welcome.MediaVersion, measureNetwork bool, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	b.app.mediaBackground(func(parent context.Context) {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		stop := context.AfterFunc(view, cancel)
		defer stop()
		probes := make([]streamProbe, 0, len(versions))
		for _, v := range versions {
			probes = append(probes, streamProbe{id: v.ID, resolve: func(ctx context.Context) (*vfs.PluginSource, vfs.PluginStream, error) {
				return b.resolveVersionStream(ctx, v)
			}})
		}
		probeStreams(ctx, probes, measureNetwork, func(id string, size vfs.StreamSize, network vfs.StreamNetworkSample) {
			if view.Err() == nil {
				report(id, size, network)
			}
		})
	})
}

type streamProbe struct {
	id      string
	resolve func(context.Context) (*vfs.PluginSource, vfs.PluginStream, error)
}

// Shared by the detail menu and active player. This never opens media,
// collects sidecars, or writes progress. The caller owns the worker.
func probeStreams(parent context.Context, probes []streamProbe, measureNetwork bool, report func(string, vfs.StreamSize, vfs.StreamNetworkSample)) {
	type result struct {
		size    vfs.StreamSize
		network vfs.StreamNetworkSample
	}
	budget := 20 * time.Second
	if measureNetwork {
		budget = 35 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()

	// Resolve serially through the plugin's JS loop. Probe at most two
	// streams at once and share identical automatic and pinned requests.
	limit := make(chan struct{}, 2)
	var work sync.WaitGroup
	defer work.Wait()
	type probeKey struct {
		source, url, headers, format string
		referer                      bool
	}
	type probeResult struct {
		mu      sync.Mutex
		waiting []string
		result  *result
	}
	pending := make(map[probeKey]*probeResult)
	publish := func(id string, r result) {
		if parent.Err() == nil {
			report(id, r.size, r.network)
		}
	}
	for _, v := range probes {
		if parent.Err() != nil {
			return
		}
		if ctx.Err() != nil {
			publish(v.id, result{})
			continue
		}
		resolve, done := context.WithTimeout(ctx, 6*time.Second)
		ps, stream, err := v.resolve(resolve)
		done()
		if err != nil {
			publish(v.id, result{})
			continue
		}
		key := probeKey{ps.ID(), stream.URL, fmt.Sprintf("%#v", stream.Headers), stream.Format, stream.PreserveReferer}
		if probe := pending[key]; probe != nil {
			// Duplicate choices wait for the same response without
			// occupying a second network slot.
			probe.mu.Lock()
			r := probe.result
			if r == nil {
				probe.waiting = append(probe.waiting, v.id)
			}
			probe.mu.Unlock()
			if r != nil {
				publish(v.id, *r)
			}
			continue
		}
		select {
		case limit <- struct{}{}:
		case <-ctx.Done():
			publish(v.id, result{})
			continue
		}
		probe := &probeResult{waiting: []string{v.id}}
		pending[key] = probe
		work.Go(func() {
			defer func() { <-limit }()
			timeout, done := context.WithTimeout(ctx, 8*time.Second)
			r := result{size: ps.ProbeStreamSize(timeout, stream)}
			done()
			if measureNetwork && ctx.Err() == nil {
				timeout, done := context.WithTimeout(ctx, 2500*time.Millisecond)
				r.network = ps.ProbeStreamNetwork(timeout, stream)
				done()
			}
			probe.mu.Lock()
			probe.result = &r
			waiting := probe.waiting
			probe.waiting = nil
			probe.mu.Unlock()
			for _, id := range waiting {
				publish(id, r)
			}
		})
	}
}
