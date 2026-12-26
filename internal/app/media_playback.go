package app

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mediaOrigin struct {
	source, name, key string
	server            vfs.MediaServerProvider
	serverItem        string
}

func (a *Application) PlayMediaItem(ctx context.Context, itemID, episodeID string) error {
	if err := a.ensureMediaPlatform(); err != nil {
		return err
	}
	files, err := a.LibraryDB.ListAllMediaFiles(ctx)
	if err != nil {
		return err
	}
	if episodeID == "" {
		episodes, err := a.LibraryDB.ListEpisodes(ctx, itemID)
		if err != nil {
			return err
		}
		for _, episode := range episodes {
			for _, file := range files {
				if file.EpisodeID == episode.ID && !file.IsLocalCopy {
					return a.playMediaFile(ctx, file)
				}
			}
		}
	}
	for _, file := range files {
		if !file.IsLocalCopy && (episodeID != "" && file.EpisodeID == episodeID || episodeID == "" && file.ItemID == itemID) {
			return a.playMediaFile(ctx, file)
		}
	}
	return fs.ErrNotExist
}

func (a *Application) PlayVFS(ctx context.Context, sourceID, name string) error {
	return a.playMediaFile(ctx, library.MediaFile{SourceID: sourceID, Path: name})
}

func (a *Application) playMediaFile(ctx context.Context, file library.MediaFile) error {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return err
	}
	defer done()
	media, origin, err := a.resolveVFSPlayback(ctx, file)
	if err != nil {
		return err
	}
	closeStreams := media.Release
	write, closeProgress, err := a.trackMediaProgress(origin)
	if err != nil {
		media.Close()
		return err
	}
	media.Progress = write
	media.Release = func() {
		closeStreams()
		closeProgress()
	}
	if provider, ok := origin.server.(vfs.SegmentProvider); ok {
		a.prepareMediaSegments(&media, provider, origin.serverItem)
	}
	open := func() {
		if err = ctx.Err(); err != nil {
			return
		}
		if a.closing.Load() {
			err = fs.ErrClosed
			return
		}
		core := a.Players.ActiveOrNewForMenuAction(a.Config.Bool(config.KeyAlwaysOpenInNewWindow))
		err = core.OpenTrackedMedia(media)
		if err == nil && a.uiReady {
			if session := a.Sessions[core.ID]; session != nil && !core.Info.Snapshot().InMiniPlayer {
				session.Main.Show()
			}
		}
	}
	if a.uiReady {
		result := make(chan error, 1)
		mygo.App.WhenReady(func() {
			open()
			result <- err
		})
		select {
		case openErr := <-result:
			if openErr != nil {
				media.Close()
			}
			return openErr
		case <-ctx.Done():
			media.Close()
			return ctx.Err()
		}
	} else {
		open()
	}
	if err != nil {
		media.Close()
	}
	return err
}

func (a *Application) resolveVFSPlayback(ctx context.Context, file library.MediaFile) (player.TrackedMedia, mediaOrigin, error) {
	var media player.TrackedMedia
	var origin mediaOrigin
	if file.IsLocalCopy {
		var err error
		file, err = a.LibraryDB.GetMediaFile(ctx, file.OriginFileID)
		if err != nil {
			return media, origin, err
		}
	}
	name, err := vfs.CleanPath(file.Path)
	if err != nil || name == "" {
		return media, origin, fs.ErrInvalid
	}
	out, err := a.DownloadResolver.Resolve(ctx, file.SourceID, name, file.ID)
	if err != nil {
		return media, origin, err
	}
	var providerErr error
	p, _ := a.VFSRegistry.Get(file.SourceID)
	if out.LocalPath == "" || p == nil && a.isMediaServer(ctx, file.SourceID) {
		p, providerErr = a.sourceProvider(ctx, file.SourceID)
	}
	origin = mediaOrigin{source: file.SourceID, name: name, key: out.OriginFileID}
	if server, ok := p.(vfs.MediaServerProvider); ok {
		origin.server = server
		origin.serverItem, _, _ = strings.Cut(name, "/")
		if strings.HasPrefix(name, origin.serverItem+"/version/") {
			origin.serverItem = name
		}
	}
	if origin.key == "" {
		origin.key = library.MediaFileID(file.SourceID, name)
		if p != nil {
			if err := a.ensureProviderRow(ctx, p); err != nil {
				return media, origin, err
			}
			if err := a.LibraryDB.RememberMediaFile(ctx, library.MediaFile{ID: origin.key, SourceID: file.SourceID, Path: name}); err != nil {
				return media, origin, err
			}
		}
	}
	var streams []*vfs.StreamSession
	media.Release = func() {
		for _, s := range streams {
			s.Close()
		}
	}
	switch {
	case out.LocalPath != "":
		media.URL, media.OfflineCopy = out.LocalPath, true
		media.Subtitles = localSidecars(ctx, media.URL)
	case providerErr != nil:
		return media, origin, providerErr
	default:
		if local, ok := p.(*vfs.Local); ok {
			media.URL, err = local.PlaybackPath(ctx, name)
			if err != nil {
				return media, origin, err
			}
			media.Subtitles = localSidecars(ctx, media.URL)
			break
		}
		gw, err := a.gateway()
		if err != nil {
			return media, origin, err
		}
		stream, err := gw.Open(ctx, p, name)
		if err != nil {
			return media, origin, err
		}
		streams = append(streams, stream)
		media.URL, media.Loopback = stream.URL, true
		subCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		subs, err := gw.OpenSidecars(subCtx, p, name)
		cancel()
		if err != nil {
			mediaWarning("discover remote subtitles", err)
		}
		for _, sub := range subs {
			streams = append(streams, sub.StreamSession)
			media.Subtitles = append(media.Subtitles, player.TrackedSubtitle{URL: sub.URL, Title: sub.Entry.Name,
				Language: sub.Language, Default: sub.Default || sub.Forced})
		}
	}
	if progress, err := a.LibraryDB.GetWatchProgress(ctx, origin.key); err == nil && !progress.Watched {
		media.Resume = progress.PositionSec
	}
	return media, origin, nil
}

func (a *Application) prepareMediaSegments(media *player.TrackedMedia, provider vfs.SegmentProvider, itemID string) {
	life, done, err := a.startMediaWork()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(life, 3*time.Second)
	release := media.Release
	media.Release = func() {
		cancel()
		release()
	}
	result := make(chan []model.MediaSegment, 1)
	media.LoadSegments = func() []model.MediaSegment {
		select {
		case segments := <-result:
			return segments
		case <-ctx.Done():
			select {
			case segments := <-result:
				return segments
			default:
				return nil
			}
		}
	}
	go func() {
		defer done()
		defer close(result)
		defer cancel()
		remote, err := provider.GetMediaSegments(ctx, itemID)
		if err != nil || ctx.Err() != nil {
			return
		}
		segments := make([]model.MediaSegment, 0, len(remote))
		for _, segment := range remote {
			segments = append(segments, model.MediaSegment{
				Kind: model.SegmentKind(segment.Kind), Start: segment.StartSec, End: segment.EndSec, Label: segment.Label,
			})
		}
		result <- segments
	}()
}

func (a *Application) isMediaServer(ctx context.Context, id string) bool {
	row, err := a.LibraryDB.GetSource(ctx, id)
	if err != nil {
		return false
	}
	switch vfs.SourceKind(row.Kind) {
	case vfs.SourceJellyfin, vfs.SourceEmby, vfs.SourcePlex:
		return true
	}
	return false
}

func localSidecars(ctx context.Context, filename string) []player.TrackedSubtitle {
	dir := filepath.Dir(filename)
	p, err := vfs.NewLocal("playback", dir)
	if err != nil {
		return nil
	}
	defer p.Close()
	found, err := vfs.FindSidecars(ctx, p, filepath.Base(filename))
	if err != nil {
		return nil
	}
	var out []player.TrackedSubtitle
	for _, sub := range found {
		local, err := p.PlaybackPath(ctx, sub.Entry.Path)
		if err == nil {
			out = append(out, player.TrackedSubtitle{URL: local, Title: sub.Entry.Name, Language: sub.Language, Default: sub.Forced})
		}
	}
	return out
}

// The player's callbacks only publish the latest checkpoint. The worker writes
// it in order and drains the final checkpoint before releasing its lease.
func (a *Application) trackMediaProgress(origin mediaOrigin) (func(player.TrackedProgress), func(), error) {
	life, done, err := a.startMediaWork()
	if err != nil {
		return nil, nil, err
	}
	var mu sync.Mutex
	var pending []player.TrackedProgress
	closed := false
	wake := make(chan struct{}, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	write := func(p player.TrackedProgress) {
		mu.Lock()
		if !closed {
			if n := len(pending); n != 0 && !pending[n-1].Final {
				p.Watched = p.Watched || pending[n-1].Watched
				pending[n-1] = p
			} else {
				pending = append(pending, p)
			}
		}
		mu.Unlock()
		signal()
	}
	closeProgress := func() {
		mu.Lock()
		closed = true
		mu.Unlock()
		signal()
	}
	go func() {
		defer done()
		for {
			select {
			case <-wake:
			case <-life.Done():
				closeProgress()
			}
			mu.Lock()
			batch, finished := slices.Clone(pending), closed
			pending = pending[:0]
			mu.Unlock()
			for _, p := range batch {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				mediaWarning("write playback progress", a.writeMediaProgress(ctx, origin, p))
				cancel()
			}
			if finished {
				return
			}
		}
	}()
	return write, closeProgress, nil
}

func (a *Application) writeMediaProgress(ctx context.Context, origin mediaOrigin, p player.TrackedProgress) error {
	now := time.Now()
	previous, err := a.LibraryDB.GetWatchProgress(ctx, origin.key)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{MediaKey: origin.key, PositionSec: p.Position,
		DurationSec: p.Duration, Watched: p.Watched || previous.Watched, LastPlayedAt: now, UpdatedAt: now}); err != nil {
		return err
	}
	a.media.changes.notify()
	if h := a.pluginHosts; h != nil {
		event := map[string]any{"mediaKey": origin.key, "position": p.Position, "duration": p.Duration, "watched": p.Watched}
		h.emit("library.onProgress", event)
		if p.Watched && !previous.Watched {
			h.emit("library.onWatched", event)
		}
	}
	if p.Watched && p.Final && a.Config.Bool(config.KeyDownloadDeleteOnWatched) {
		err = a.Downloads.DeleteWatched(ctx, origin.source, origin.name, origin.key)
	} else {
		err = nil
	}
	if origin.server != nil {
		err = errors.Join(err, origin.server.ReportProgress(ctx, origin.serverItem, p.Position, p.Duration, p.Paused))
		if p.Watched && !previous.Watched {
			err = errors.Join(err, origin.server.MarkWatched(ctx, origin.serverItem, true))
		}
	}
	return err
}
