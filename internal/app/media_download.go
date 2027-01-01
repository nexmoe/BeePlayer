package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var _ welcome.MediaDownloadProvider = welcomeDownloads{}

// Resolve exactly the entry shown by the selected version. Do not silently
// fall back to the card's primary source or a different route on stale input.
func (b welcomeDownloads) mediaTarget(ctx context.Context, raw, source, name string) (library.MediaFile, download.EnqueueOptions, error) {
	file := library.MediaFile{SourceID: source, Path: name}
	var opts download.EnqueueOptions
	if raw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return file, opts, fs.ErrInvalid
		}
		q := u.Query()
		switch u.Scheme {
		case "beeplayer-file":
			file, err = b.app.LibraryDB.GetMediaFile(ctx, u.Opaque)
			if err != nil {
				return file, opts, err
			}
			opts.Route = q.Get("playbackSource")
			if file.IsLocalCopy || q.Get("route") != "" {
				return file, opts, fs.ErrInvalid
			}
			if opts.Route != "" {
				// The displayed snapshot may predate a rescan or a provider
				// update. Recheck the recorded file and current filter together.
				item, err := b.app.LibraryDB.GetMediaItem(ctx, file.ItemID)
				if err != nil {
					return file, opts, err
				}
				p := library.DecodeMediaMetadata(item.MetadataJSON).PluginLibrary
				if p == nil || !slices.Contains(filterValues(p, b.app.libraryProviders()[p.Provider].PlaybackSourceFilter), opts.Route) {
					return file, opts, fs.ErrInvalid
				}
			}
		case "beeplayer-vfs":
			file.SourceID, file.Path = q.Get("source"), q.Get("path")
			opts.Route = q.Get("route")
			if source != "" && source != file.SourceID || name != "" && name != file.Path || q.Get("playbackSource") != "" || opts.Route != "" && q.Get("catalog") == "" {
				return file, opts, fs.ErrInvalid
			}
			if q.Get("catalog") != "" {
				playCtx, err := b.app.catalogPlaybackContext(ctx, u)
				if err != nil {
					return file, opts, err
				}
				opts.Catalog, _ = playCtx.Value(catalogPlaybackKey{}).(*library.CatalogPlayback)
				if opts.Catalog == nil || opts.Catalog.Record.Card.Live {
					return file, opts, fs.ErrInvalid
				}
			}
		default:
			return file, opts, fs.ErrInvalid
		}
	}
	clean, err := vfs.CleanPath(file.Path)
	if err != nil || clean == "" || clean != file.Path || file.SourceID == "" || file.SourceID == "beeplayer.offline" ||
		source != "" && source != file.SourceID || name != "" && name != file.Path || !vfs.ValidDownloadRoute(opts.Route) {
		return file, opts, fs.ErrInvalid
	}
	return file, opts, nil
}

func (b welcomeDownloads) CanDownload(ctx context.Context, raw, source, name string) bool {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return false
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	file, opts, err := b.mediaTarget(ctx, raw, source, name)
	if err != nil {
		return false
	}
	p, err := b.app.sourceProviderForUse(ctx, file.SourceID)
	return err == nil && download.CheckMedia(ctx, p, file.Path, opts.Route) == nil
}

func (b welcomeDownloads) EnqueueMedia(ctx context.Context, raw, source, name, _ string) error {
	ctx, done, err := b.app.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	file, opts, err := b.mediaTarget(ctx, raw, source, name)
	if err != nil {
		return err
	}
	_, err = b.app.enqueueDownload(ctx, file.SourceID, file.Path, opts)
	return err
}

func (idx *welcomeLibraryIndex) enrichDownload(item *welcome.DownloadTaskView, row library.Download) {
	play, ok := row.CatalogPlayback()
	if !ok {
		if row.Route != "" && row.OriginFileID != "" && item.State == welcome.DownloadCompleted {
			item.PlayURL = filePlayURL(library.MediaFile{ID: row.OriginFileID}) + "?" + url.Values{"playbackSource": {row.Route}}.Encode()
		}
		return
	}
	play = idx.displayCatalogPlayback(play)
	card, ep := play.Record.Card, play.Episode
	item.MediaID = library.CatalogItemID(row.SourceID, card.ID)
	item.MediaKind = welcome.MediaKind(card.MediaKind)
	item.Title, item.PosterKey = card.Title, firstNonempty(card.ArtworkURL, item.PosterKey)
	item.BackdropKey = firstNonempty(ep.ArtworkURL, card.BackdropURL, item.BackdropKey, item.PosterKey)
	if card.MediaKind == "series" {
		item.Subtitle = fmt.Sprintf("S%d E%d · %s", ep.Season, ep.Episode, ep.Name)
	} else if card.Year > 0 {
		item.Subtitle = fmt.Sprint(card.Year)
	}
	if item.State == welcome.DownloadCompleted {
		item.PlayURL = catalogPlayURL(item.MediaID, row.SourceID, row.RemotePath, row.Route)
	}
}

// Reopen a downloaded catalog selection even after the in-memory view and
// detail cache expire. A verified local copy is the only authority here.
func (a *Application) offlineCatalogContext(ctx context.Context, id, source, name, route string) (context.Context, bool) {
	if a.DownloadResolver == nil || !vfs.ValidCatalogPath(name) {
		return ctx, false
	}
	local, err := a.DownloadResolver.ResolveRoute(ctx, source, name, library.MediaFileID(source, name), route)
	if err != nil || local.Catalog == nil || library.CatalogItemID(source, local.Catalog.Record.Card.ID) != id {
		return ctx, false
	}
	play := local.Catalog
	_, src, _ := a.activeCatalog(source)
	view := catalogView{record: play.Record, source: sourceVersion(src), episodes: []vfs.CatalogEpisode{play.Episode}, opened: true}
	view.source.ID = source
	if current, ok := a.media.catalog.lookup(id, a.scrapeLanguage()); ok && current.source == view.source && slices.ContainsFunc(current.episodes, func(ep vfs.CatalogEpisode) bool { return ep.Path == name }) {
		view = current
	}
	choice := sourceChoiceFromContext(ctx)
	choice.site = route
	session := &catalogPlaybackSession{view: view, selection: &playbackSelection{choice: choice}}
	return session.withEpisode(ctx, play.Episode, route), true
}
