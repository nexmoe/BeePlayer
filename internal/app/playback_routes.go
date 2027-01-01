package app

import (
	"context"
	"io/fs"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Opt in only when starting a player. Indexing, size estimates, downloads
// and explicitly pinned versions never fan out into media probes.
type playbackAlternativesKey struct{}
type playbackRetryKey struct{}
type playbackRetry struct {
	source   *vfs.PluginSource
	routes   []vfs.PlaybackRoute
	switches int64
}

type resolvedPlaybackStream struct {
	vfs.PluginStream
	sites []string // Display candidates while a cached episode's site list is loading.
}

func (a *Application) playbackStream(ctx context.Context, file library.MediaFile, name, choice string, ps *vfs.PluginSource, resume float64) (resolvedPlaybackStream, *player.SourceRoutes, error) {
	var resolved resolvedPlaybackStream
	var routes []vfs.PlaybackRoute
	var switches int64
	pinned := sourceChoiceFromContext(ctx).pinned
	if retry, ok := ctx.Value(playbackRetryKey{}).(playbackRetry); ok {
		if retry.source != ps || len(retry.routes) == 0 || !ps.AllowsStreamURL(retry.routes[0].Stream.URL) {
			return resolved, nil, fs.ErrPermission
		}
		routes, switches = retry.routes, retry.switches
	} else {
		if !pinned {
			finish := a.media.comparisons.beginStartup(library.MediaFileID(ps.ID(), name))
			defer finish()
		}
		stream, err := ps.ResolvePlaybackStream(context.WithValue(ctx, playbackAlternativesKey{}, !pinned), name)
		if err != nil || !stream.Direct {
			return resolvedPlaybackStream{PluginStream: stream}, nil, err
		}
		if pinned {
			stream.Alternatives = nil
			if choice != "" {
				if stream.SourceLabel != "" && stream.SourceLabel != choice {
					return resolved, nil, fs.ErrNotExist
				}
				stream.SourceLabel = choice
			}
		} else {
			stream = a.enrichPlaybackAlternatives(ctx, ps, name, stream)
			if play, _ := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback); play != nil && len(play.Episode.Sources) == 0 {
				resolved.sites = ps.PlaybackSiteLabels(stream)
			}
		}
		if ctx.Value(manualSourceKey{}) != nil {
			resume = 0
		}
		routes = ps.RankPlaybackRoutesAt(ctx, stream, resume)
	}
	route := routes[0]
	resolved.PluginStream = route.Stream
	status := player.SourceStatus{Label: route.Stream.SourceLabel, Alternatives: int64(len(routes) - 1), Switches: switches, TTFBMillis: route.TTFBMillis}
	if len(routes) == 1 {
		return resolved, player.NewSourceRoutes(status, nil).WithPinnedSource(pinned), nil
	}
	catalog, _ := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
	session, _ := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	indexedSelection, _ := ctx.Value(indexedSourceSelectionKey{}).(*playbackSelection)
	plan := player.NewSourceRoutes(status, func(ctx context.Context, position, duration float64) (player.TrackedMedia, error) {
		candidates := routes
		for _, backup := range routes[1:] {
			if !backup.Stream.Expired() {
				continue
			}
			// Refresh the whole route, including credentials and filter
			// policy. Never put a new signature on an old edit decision.
			fresh, err := ps.ResolvePlaybackStream(context.WithValue(ctx, playbackAlternativesKey{}, true), name)
			if err == nil {
				candidates = []vfs.PlaybackRoute{route}
				for _, candidate := range append([]vfs.PluginStream{fresh}, fresh.Alternatives...) {
					if candidate.Direct && candidate.SourceGroup == route.Stream.SourceGroup && candidate.Language == route.Stream.Language &&
						(candidate.SourceLabel == "" || candidate.SourceLabel != route.Stream.SourceLabel) {
						candidates = append(candidates, vfs.PlaybackRoute{Stream: candidate})
					}
				}
			}
			break
		}
		next := ps.RecoverPlaybackRoutes(ctx, candidates, position, duration)
		if len(next) == 0 {
			return player.TrackedMedia{}, fs.ErrNotExist
		}
		if session != nil && catalog != nil {
			ctx = session.withEpisode(ctx, catalog.Episode, "")
		} else if catalog != nil {
			ctx = context.WithValue(ctx, catalogPlaybackKey{}, catalog)
		}
		ctx = context.WithValue(ctx, indexedSourceSelectionKey{}, indexedSelection)
		return a.buildTrackedMedia(context.WithValue(ctx, playbackRetryKey{}, playbackRetry{ps, next, switches + 1}), file)
	})
	plan.ExpectedTimeline = route.TimelineID
	return resolved, plan, nil
}

// enrichPlaybackAlternatives fills in declared catalog episode sites that the
// plugin's single-call alternatives response omitted (for example when a plugin
// caps alternatives at 5 or drops direct MP4 sites), up to 12 total candidates.
func (a *Application) enrichPlaybackAlternatives(ctx context.Context, ps *vfs.PluginSource, name string, stream vfs.PluginStream) vfs.PluginStream {
	catalog, ok := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
	if !ok || catalog == nil || len(catalog.Episode.Sources) <= 1 || ps == nil || stream.SourceGroup == "" {
		return stream
	}
	const maxCandidates = 12
	room := maxCandidates - 1 - len(stream.Alternatives)
	if room <= 0 {
		return stream
	}
	haveLabel := make(map[string]bool, len(stream.Alternatives)+1)
	haveURL := make(map[string]bool, len(stream.Alternatives)+1)
	if stream.SourceLabel != "" {
		haveLabel[stream.SourceLabel] = true
	}
	if stream.URL != "" {
		haveURL[stream.URL] = true
	}
	for _, alt := range stream.Alternatives {
		if alt.SourceLabel != "" {
			haveLabel[alt.SourceLabel] = true
		}
		if alt.URL != "" {
			haveURL[alt.URL] = true
		}
	}
	var missing []string
	for _, site := range catalog.Episode.Sources {
		if site == "" || haveLabel[site] {
			continue
		}
		missing = append(missing, site)
		if len(missing) >= room {
			break
		}
	}
	if len(missing) == 0 {
		return stream
	}
	subCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	for _, label := range missing {
		if subCtx.Err() != nil {
			break
		}
		reqCtx := context.WithValue(subCtx, playbackSourceKey{}, label)
		reqCtx = context.WithValue(reqCtx, playbackAlternativesKey{}, false)
		alt, err := ps.ResolvePlaybackStream(reqCtx, name)
		if err != nil || alt.Expired() || alt.URL == "" || haveURL[alt.URL] ||
			(!alt.Direct && !alt.IsAdaptiveManifest()) || !ps.AllowsStreamURL(alt.URL) ||
			!samePlaybackEdition(stream, alt) || alt.SourceLabel != "" && alt.SourceLabel != label {
			continue
		}
		alt.SourceLabel = label
		alt.Direct = true
		alt.Alternatives = nil
		alt.Variants = nil
		haveURL[alt.URL] = true
		stream.Alternatives = append(stream.Alternatives, alt)
		if len(stream.Alternatives) >= maxCandidates-1 {
			break
		}
	}
	return stream
}

func samePlaybackEdition(primary, alt vfs.PluginStream) bool {
	return primary.SourceGroup != "" && primary.SourceGroup == alt.SourceGroup &&
		(primary.Language == "" || alt.Language == "" || primary.Language == alt.Language)
}

// An explicitly resolved site can arrive after the bounded alternatives
// lookup. Apply the same edition, capacity and duplicate checks as startup.
func latePlaybackAlternative(primary, alt vfs.PluginStream, site string) bool {
	if !primary.Direct || !alt.Direct || alt.Expired() || site == "" || alt.SourceLabel != "" && alt.SourceLabel != site ||
		len(primary.Alternatives) >= 11 || !samePlaybackEdition(primary, alt) || alt.URL == primary.URL {
		return false
	}
	for _, other := range primary.Alternatives {
		if other.URL == alt.URL {
			return false
		}
	}
	return true
}
