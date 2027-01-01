package app

import (
	"context"
	"io/fs"
	"slices"
	"strconv"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Even a switch back to automatic must resolve a new direct stream. A failed
// resolver must not replace the current file with a generic VFS fallback.
type manualSourceKey struct{}
type indexedSourceSelectionKey struct{}

type playbackTarget struct {
	ep   vfs.CatalogEpisode
	site string
}

// Manual choices come from the episode's declared sites, not just the small
// subset of same-language streams that passed automatic failover checks.
func (a *Application) bindPlaybackChoices(ctx context.Context, ps *vfs.PluginSource, file library.MediaFile, choice string, routes *player.SourceRoutes, startupSites []string) *player.SourceRoutes {
	session, _ := ctx.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	selectionForIndexed, _ := ctx.Value(indexedSourceSelectionKey{}).(*playbackSelection)
	play, _ := ctx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
	var current vfs.CatalogEpisode
	var versions []vfs.CatalogEpisode
	if session != nil && play != nil {
		if play.Record.Card.Live {
			return routes
		}
		current = session.withLiveSites(a, play.Episode, false)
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
		sites := ep.Sources
		if ep.Path == current.Path {
			ep, sites = current, current.Sources
			if len(sites) == 0 {
				sites = startupSites
			}
		}
		for _, site := range sites {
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
	rows := make(sourceRows, len(options))
	for id, target := range targets {
		rows.add(id, target.ep.Path, target.site)
	}
	measure := func(ctx context.Context, report player.SourceReport) {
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
		// The active site remains visible as playback status. Recommend only
		// after the current menu's measurements finish, even in automatic mode.
		var eligible map[string]vfs.PluginStream
		var primary vfs.PluginStream
		if valid() {
			preview, done := context.WithTimeout(context.WithValue(ctx, playbackAlternativesKey{}, true), 10*time.Second)
			if session != nil {
				preview = session.withEpisode(preview, current, "")
			}
			if stream, err := ps.ResolvePlaybackStream(preview, current.Path); err == nil && stream.Direct {
				primary = a.enrichPlaybackAlternatives(preview, ps, current.Path, stream)
				eligible = automaticStreams(primary)
			}
			done()
		}
		probes := make([]streamProbe, 0, len(options))
		for _, option := range options {
			target := targets[option.ID]
			probes = append(probes, streamProbe{id: option.ID, eligible: func(_ *vfs.PluginSource, stream vfs.PluginStream) bool {
				_, known := eligible[target.site]
				return target.ep.Path == current.Path && (known || session != nil && latePlaybackAlternative(primary, stream, target.site))
			}, resolve: func(ctx context.Context) (*vfs.PluginSource, vfs.PluginStream, error) {
				if !valid() {
					return nil, vfs.PluginStream{}, fs.ErrClosed
				}
				if stream, ok := eligible[target.site]; ok && target.ep.Path == current.Path && !stream.Expired() {
					return ps, stream, nil
				}
				if len(target.ep.Sources) == 0 {
					return nil, vfs.PluginStream{}, fs.ErrNotExist
				}
				stream, err := ps.ResolvePlaybackStream(context.WithValue(ctx, playbackSourceKey{}, target.site), target.ep.Path)
				return ps, stream, err
			}})
		}
		probeStreams(ctx, probes, true, func(id string, size model.StreamSize, network model.StreamNetworkSample) {
			target := targets[id]
			if target.site == primary.SourceLabel && target.ep.Path == current.Path {
				report("", size, network)
			}
			report(id, size, network)
		})
	}
	routes.WithProbe(func(ctx context.Context, report player.SourceReport, recommend func(string, string)) {
		measured := make(map[string]model.StreamRank)
		a.compareSources(ctx, ps, current.Path, rows, measure, func(id string, size model.StreamSize, network model.StreamNetworkSample) {
			if !network.ManualOnly && network.BytesPerSecond > 0 {
				measured[id] = network.RankWithSize(size)
			}
			report(id, size, network)
		})
		var eligible []string
		for _, option := range options {
			if _, ok := measured[option.ID]; ok {
				eligible = append(eligible, option.ID)
			}
		}
		model.SortStreamRanks(eligible, func(id string) model.StreamRank { return measured[id] })
		var best string
		if len(eligible) != 0 {
			best = eligible[0]
		}
		if ctx.Err() == nil {
			recommend(best, targets[best].site)
		}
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
		choice := sourceChoice{site: target.site, pinned: id != "", sourceID: file.SourceID, episode: target.ep}
		selection := selectionForIndexed
		var next player.TrackedMedia
		var err error
		if session == nil {
			// The worker request has its own context. Carry forward the
			// selection shared by this indexed playback's queue.
			ctx = context.WithValue(choice.playbackContext(ctx), indexedSourceSelectionKey{}, selectionForIndexed)
			next, err = a.buildTrackedMedia(ctx, file)
		} else {
			choice.view = &session.view
			selection = session.selection
			next, err = session.resolve(ctx, a, target.ep, target.site)
		}
		if err == nil && next.Routes != nil {
			next.Routes.OnSelected(func() { selection.set(choice) })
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
