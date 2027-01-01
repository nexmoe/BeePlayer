package app

import (
	"context"
	"io/fs"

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

func (a *Application) playbackStream(ctx context.Context, file library.MediaFile, name, choice string, ps *vfs.PluginSource) (vfs.PluginStream, *player.SourceRoutes, error) {
	var routes []vfs.PlaybackRoute
	var switches int64
	if retry, ok := ctx.Value(playbackRetryKey{}).(playbackRetry); ok {
		if retry.source != ps || len(retry.routes) == 0 || !ps.AllowsStreamURL(retry.routes[0].Stream.URL) {
			return vfs.PluginStream{}, nil, fs.ErrPermission
		}
		routes, switches = retry.routes, retry.switches
	} else {
		stream, err := ps.ResolvePlaybackStream(context.WithValue(ctx, playbackAlternativesKey{}, choice == ""), name)
		if err != nil || !stream.Direct {
			return stream, nil, err
		}
		if choice != "" {
			stream.Alternatives = nil
			stream.SourceLabel = choice
		}
		routes = ps.RankPlaybackRoutes(ctx, stream)
	}
	route := routes[0]
	status := player.SourceStatus{Label: route.Stream.SourceLabel, Alternatives: int64(len(routes) - 1), Switches: switches, TTFBMillis: route.TTFBMillis}
	if len(routes) == 1 {
		return route.Stream, player.NewSourceRoutes(status, nil), nil
	}
	catalog, _ := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
	session, _ := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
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
		return a.buildTrackedMedia(context.WithValue(ctx, playbackRetryKey{}, playbackRetry{ps, next, switches + 1}), file)
	})
	plan.ExpectedTimeline = route.TimelineID
	return route.Stream, plan, nil
}
