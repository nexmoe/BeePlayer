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
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// The selected source belongs to this playback request. Never change shared
// plugin configuration or store resolved URLs/headers in the library.
type playbackSourceKey struct{}
type pinnedPlaybackKey struct{}

func (a *Application) playIndexedURL(ctx context.Context, u *url.URL) error {
	if u.Scheme != "beeplayer-file" {
		return fs.ErrInvalid
	}
	if model.PlaybackSourcePinned(u) {
		ctx = context.WithValue(ctx, pinnedPlaybackKey{}, true)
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
	return a.playLibraryEpisodeVersion(ctx, id, "", version)
}

func (a *Application) playLibraryEpisodeVersion(ctx context.Context, id, episode, version string) error {
	detail, ok := (welcomeLibrary{welcomeBridge{app: a}}).GetDetail(id)
	if !ok {
		return fs.ErrNotExist
	}
	versions := detail.Versions
	if episode != "" {
		versions = nil
		for _, season := range detail.Seasons {
			for _, ep := range season.Episodes {
				if ep.ID == episode {
					versions = ep.Versions
					break
				}
			}
		}
	}
	for _, v := range versions {
		if v.ID != version {
			continue
		}
		u, err := url.Parse(v.PlayURL)
		if err != nil {
			return err
		}
		if u.Scheme == "beeplayer-file" {
			return a.playIndexedURL(ctx, u)
		}
		if u.Scheme == "beeplayer-vfs" {
			ctx, err = a.catalogPlaybackContext(ctx, u)
			if err != nil {
				return err
			}
			return a.PlayVFS(ctx, u.Query().Get("source"), u.Query().Get("path"))
		}
		break
	}
	return fmt.Errorf("ERR_NOT_FOUND: unknown version for this item or episode")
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
		if file.IsLocalCopy {
			out = append(out, v)
			continue
		}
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
			smart := v
			smart.Label, smart.Automatic = label(auto), true
			out = append(out, smart)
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
	if err != nil || !v.CanProbeStream() {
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
	if err == nil && stream.Direct && ctx.Value(playbackAlternativesKey{}) == true {
		stream = b.app.enrichPlaybackAlternatives(ctx, ps, v.Path, stream)
	}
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
		publish := func(id string, size vfs.StreamSize, network vfs.StreamNetworkSample) {
			if view.Err() == nil && ctx.Err() == nil {
				report(id, size, network)
			}
		}
		if measureNetwork && len(versions) > 1 && versions[0].Automatic && versions[0].CanProbeStream() {
			auto := versions[0]
			rows := sourceRows{"": auto.ID}
			for _, v := range versions[1:] {
				if v.SourceID != auto.SourceID || !v.CanProbeStream() || !rows.add(v.ID, v.Path, versionSite(v)) {
					rows = nil
					break
				}
			}
			if rows != nil {
				provider, _ := b.app.VFSRegistry.Get(auto.SourceID)
				if ps, ok := provider.(*vfs.PluginSource); ok {
					b.app.compareSources(ctx, ps, auto.Path, rows, func(ctx context.Context, report player.SourceReport) {
						b.measureVersions(ctx, versions, true, report)
					}, publish)
					return
				}
			}
		}
		b.measureVersions(ctx, versions, measureNetwork, publish)
	})
}

func versionSite(v welcome.MediaVersion) string {
	u, err := url.Parse(v.PlayURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	if u.Scheme == "beeplayer-vfs" && q.Get("source") == v.SourceID && q.Get("path") == v.Path && q.Get("catalog") != "" {
		return q.Get("route")
	}
	if u.Scheme == "beeplayer-file" {
		return q.Get("playbackSource")
	}
	return ""
}

func (b welcomeLibrary) measureVersions(ctx context.Context, versions []welcome.MediaVersion, measureNetwork bool, report player.SourceReport) {
	// Resolve the automatic route once. Explicit menu entries for the same
	// episode can use those exact streams, including their headers and policy.
	var auto welcome.MediaVersion
	var ps *vfs.PluginSource
	var eligible map[string]vfs.PluginStream
	var primary vfs.PluginStream
	if measureNetwork && len(versions) > 1 && versions[0].Automatic && versions[0].CanProbeStream() {
		auto = versions[0]
		resolve, done := context.WithTimeout(context.WithValue(ctx, playbackAlternativesKey{}, true), 10*time.Second)
		var err error
		ps, primary, err = b.resolveVersionStream(resolve, auto)
		done()
		if err == nil && primary.Direct {
			eligible = automaticStreams(primary)
		}
	}
	probes := make([]streamProbe, 0, len(versions))
	for _, v := range versions {
		if !v.CanProbeStream() {
			report(v.ID, vfs.StreamSize{Resolution: v.Resolution, Bytes: v.Size}, vfs.StreamNetworkSample{})
			continue
		}
		var resolved vfs.PluginStream
		sameFile := v.SourceID == auto.SourceID && v.Path == auto.Path
		site := versionSite(v)
		if eligible != nil {
			if v.ID == auto.ID {
				resolved = primary
			} else if sameFile {
				resolved = eligible[site]
			}
		}
		probes = append(probes, streamProbe{id: v.ID, eligible: func(source *vfs.PluginSource, stream vfs.PluginStream) bool {
			return auto.ID == "" || resolved.URL != "" || sameFile && ps == source &&
				strings.HasPrefix(v.PlayURL, "beeplayer-vfs:") && latePlaybackAlternative(primary, stream, site)
		}, resolve: func(ctx context.Context) (*vfs.PluginSource, vfs.PluginStream, error) {
			if resolved.URL != "" && !resolved.Expired() {
				return ps, resolved, nil
			}
			return b.resolveVersionStream(ctx, v)
		}})
	}
	probeStreams(ctx, probes, measureNetwork, report)
}

// Only routes accepted by automatic playback may receive its recommendation.
// A provider can also expose manual versions in a different language or cut.
func automaticStreams(stream vfs.PluginStream) map[string]vfs.PluginStream {
	sites := make(map[string]vfs.PluginStream)
	for _, item := range append([]vfs.PluginStream{stream}, stream.Alternatives...) {
		if item.SourceLabel != "" {
			item.Alternatives = nil
			sites[item.SourceLabel] = item
		}
	}
	return sites
}

type streamProbe struct {
	id       string
	eligible func(*vfs.PluginSource, vfs.PluginStream) bool
	resolve  func(context.Context) (*vfs.PluginSource, vfs.PluginStream, error)
}

// Shared by the detail menu and active player. This never opens media,
// collects sidecars, or writes progress. The caller owns the worker.
func probeStreams(parent context.Context, probes []streamProbe, measureNetwork bool, report player.SourceReport) {
	if !measureNetwork {
		probeSizes(parent, probes, report)
		return
	}
	// Resolve just before probing so a queued signed URL cannot go stale.
	// Startup and all other windows use the same VFS slot and sample store.
	for _, v := range probes {
		waitForStartup(parent)
		if parent.Err() != nil {
			return
		}
		resolve, done := context.WithTimeout(parent, 6*time.Second)
		ps, stream, err := v.resolve(resolve)
		done()
		if err != nil {
			report(v.id, vfs.StreamSize{}, vfs.StreamNetworkSample{})
			continue
		}
		waitForStartup(parent)
		size, sample := ps.ProbeStreamDetails(parent, stream)
		if sample.BytesPerSecond > 0 {
			sample.ManualOnly = v.eligible != nil && !v.eligible(ps, stream)
		}
		if parent.Err() == nil {
			report(v.id, size, sample)
		}
	}
}

// The metadata-only API has no transfer tests or Smart ranking. Coalesce
// aliases while allowing an independent file's size to finish.
func probeSizes(parent context.Context, probes []streamProbe, report player.SourceReport) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	type sizeRequest struct {
		ps                   *vfs.PluginSource
		url, headers, format string
		referer              bool
	}
	type lookup struct {
		done chan struct{}
		size vfs.StreamSize
	}
	pending := make(map[sizeRequest]*lookup)
	limit := make(chan struct{}, 2)
	var work sync.WaitGroup
	defer work.Wait()
	for _, v := range probes {
		if parent.Err() != nil {
			return
		}
		resolve, done := context.WithTimeout(ctx, 6*time.Second)
		ps, stream, err := v.resolve(resolve)
		done()
		if err != nil {
			report(v.id, vfs.StreamSize{}, vfs.StreamNetworkSample{})
			continue
		}
		key := sizeRequest{ps, stream.URL, fmt.Sprintf("%#v", stream.Headers), stream.Format, stream.PreserveReferer}
		item := pending[key]
		if item == nil {
			item = &lookup{done: make(chan struct{})}
			pending[key] = item
			work.Go(func() {
				defer close(item.done)
				select {
				case limit <- struct{}{}:
					defer func() { <-limit }()
				case <-ctx.Done():
					return
				}
				timeout, done := context.WithTimeout(ctx, 8*time.Second)
				defer done()
				item.size = ps.ProbeStreamSize(timeout, stream)
			})
		}
		work.Go(func() {
			<-item.done
			if parent.Err() == nil {
				report(v.id, item.size, vfs.StreamNetworkSample{})
			}
		})
	}
}
