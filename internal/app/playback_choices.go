package app

import (
	"context"
	"io/fs"
	"slices"
	"strconv"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Even a switch back to automatic must resolve a new direct stream. A failed
// resolver must not replace the current file with a generic VFS fallback.
type manualSourceKey struct{}

type playbackTarget struct {
	ep   vfs.CatalogEpisode
	site string
}

// Manual choices come from the episode's declared sites, not just the small
// subset of same-language streams that passed automatic failover checks.
func (a *Application) bindPlaybackChoices(ctx context.Context, ps *vfs.PluginSource, file library.MediaFile, choice string, routes *player.SourceRoutes) *player.SourceRoutes {
	session, _ := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	play, _ := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
	var current vfs.CatalogEpisode
	var versions []vfs.CatalogEpisode
	if session != nil && play != nil {
		if play.Record.Card.Live {
			return routes
		}
		current = play.Episode
		versions = []vfs.CatalogEpisode{current}
		// A movie can have several editions, each with its own set of sites.
		// Never offer a different episode of a series as a route.
		if play.Record.Card.MediaKind == "movie" && len(session.view.episodes) > 1 {
			versions = session.view.episodes
		}
	} else {
		current = vfs.CatalogEpisode{Path: file.Path, Sources: a.indexedPlaybackSites(ctx, file)}
		versions = []vfs.CatalogEpisode{current}
	}
	var options []player.SourceChoice
	var selected string
	targets := make(map[string]playbackTarget)
	for i, ep := range versions {
		for _, site := range ep.Sources {
			id, label := site, site
			if len(versions) > 1 {
				id = strconv.Itoa(i) + "/" + site
				if ep.Name != "" {
					label += " · " + ep.Name
				}
			}
			if _, exists := targets[id]; exists || site == "" {
				continue
			}
			options = append(options, player.SourceChoice{ID: id, Label: label})
			targets[id] = playbackTarget{ep, site}
			if ep.Path == current.Path && choice == site {
				selected = id
			}
		}
	}
	if len(options) < 2 {
		return routes
	}
	// Keep probing independent of switching. Resolve only this playing file's
	// declared targets, even if the welcome page has evicted the series.
	routes.WithProbe(func(ctx context.Context, report player.SourceReport, recommend func(string, string)) {
		valid := func() bool {
			if p, ok := a.VFSRegistry.Get(file.SourceID); !ok || p != ps {
				return false
			}
			if session != nil {
				_, src, ok := a.activeCatalog(file.SourceID)
				return ok && sourceVersion(src) == session.view.source
			}
			return true
		}
		// A smart stream is already playing. When pinned, preview the
		// provider's automatic selection without changing playback or history.
		label := routes.Status().Label
		if selected != "" || label == "" {
			label = ""
			if valid() {
				preview, done := context.WithTimeout(context.WithValue(ctx, playbackAlternativesKey{}, true), 10*time.Second)
				if stream, err := ps.ResolvePlaybackStream(preview, current.Path); err == nil && stream.Direct {
					label = ps.PreviewPlaybackSource(preview, stream)
				}
				done()
			}
		}
		preferred := ""
		probes := make([]streamProbe, 0, len(options))
		for _, option := range options {
			target := targets[option.ID]
			if target.ep.Path == current.Path && target.site == label {
				preferred = option.ID
			}
			probes = append(probes, streamProbe{id: option.ID, resolve: func(ctx context.Context) (*vfs.PluginSource, vfs.PluginStream, error) {
				if !valid() {
					return nil, vfs.PluginStream{}, fs.ErrClosed
				}
				stream, err := ps.ResolvePlaybackStream(context.WithValue(ctx, playbackSourceKey{}, target.site), target.ep.Path)
				return ps, stream, err
			}})
			if option.ID == preferred {
				i := len(probes) - 1
				probes[0], probes[i] = probes[i], probes[0]
			}
		}
		recommend(preferred, label)
		probeStreams(ctx, probes, true, report)
	})
	return routes.WithChoices(options, selected, func(ctx context.Context, id string) (player.TrackedMedia, error) {
		if p, ok := a.VFSRegistry.Get(file.SourceID); !ok || p != ps {
			return player.TrackedMedia{}, fs.ErrClosed
		}
		target, ok := targets[id]
		if id == "" {
			target = playbackTarget{ep: current}
		} else if !ok {
			return player.TrackedMedia{}, fs.ErrInvalid
		}
		ctx = context.WithValue(ctx, manualSourceKey{}, true)
		if session == nil {
			return a.buildTrackedMedia(context.WithValue(ctx, playbackSourceKey{}, target.site), file)
		}
		next, err := session.resolve(ctx, a, target.ep, target.site)
		if err == nil && next.Routes != nil {
			next.Routes.OnSelected(func() { session.selectSource(target.site) })
		}
		return next, err
	})
}

func (a *Application) indexedPlaybackSites(ctx context.Context, file library.MediaFile) []string {
	if a.LibraryDB == nil {
		return nil
	}
	id := file.ItemID
	if id == "" && file.EpisodeID != "" {
		if ep, err := a.LibraryDB.GetEpisode(ctx, file.EpisodeID); err == nil {
			id = ep.SeriesID
		}
	}
	if id == "" {
		return nil
	}
	item, err := a.LibraryDB.GetMediaItem(ctx, id)
	if err != nil {
		return nil
	}
	meta := library.DecodeMediaMetadata(item.MetadataJSON)
	p := meta.PluginLibrary
	if p == nil || meta.Live {
		return nil
	}
	key := a.libraryProviders()[p.Provider].PlaybackSourceFilter
	if key == "" {
		return nil
	}
	return slices.Clone(filterValues(p, key))
}
