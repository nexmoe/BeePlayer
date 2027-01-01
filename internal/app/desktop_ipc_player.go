package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

var errDesktopPlayer = errors.New("ERR_NO_PLAYER: no matching player")

func (a *Application) desktopPlaybackWindowTool(ctx context.Context, req ipc.DevRequest, label string) (any, error) {
	core := a.pluginHosts.player(plugin.HostCall{Instance: label})
	if core == nil {
		return nil, errDesktopPlayer
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(req.Params, &args); err != nil {
		return nil, fs.ErrInvalid
	}
	delete(args, "player")
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	media := agent.NewPlayerMediaContext(core, a.FFmpeg)
	if req.Method == "get_player_state" || req.Method == "control_player_window" {
		ready := make(chan agent.WindowControl, 1)
		a.pluginHosts.onUI(func() {
			if session := a.Sessions[core.ID]; session != nil && session.Main != nil {
				ready <- session.Main.ControlAgentWindow
				return
			}
			ready <- nil
		})
		select {
		case media.ControlWindow = <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return agent.DesktopPlaybackWindowTool(ctx, media, req.Method, raw)
}

func (a *Application) desktopPlayerTool(ctx context.Context, req ipc.DevRequest, p ipc.DesktopParams) (any, error) {
	core := a.pluginHosts.player(plugin.HostCall{Instance: p.Player})
	if req.Method == "player_playlist_edit" {
		return a.desktopPlaylistEdit(ctx, req.Params, p, core)
	}
	if core == nil {
		return nil, errDesktopPlayer
	}
	snap := core.Info.Snapshot()
	switch req.Method {
	case "player_tracks":
		return desktopRow{
			"player": core.Label(), "video": desktopTrackRows(snap.VideoTracks, snap.VID),
			"audio": desktopTrackRows(snap.AudioTracks, snap.AID), "subtitles": desktopTrackRows(snap.SubTracks, snap.SID),
		}, nil
	case "player_playlist":
		rows := make([]desktopRow, 0, len(snap.Playlist))
		for i, e := range snap.Playlist {
			rows = append(rows, desktopRow{"index": i, "title": desktopPlaylistTitle(e), "durationSec": e.Duration,
				"positionSec": e.Progress, "watched": e.Watched, "current": e.IsCurrent, "playing": e.IsPlaying})
		}
		out := desktopPage(rows, p, "items", func(row desktopRow) desktopRow { return row })
		out["player"], out["currentIndex"] = core.Label(), snap.CurrentPlaylistIndex
		return out, nil
	}
	media := agent.NewPlayerMediaContext(core, a.FFmpeg)
	if snap.CurrentURL == "" || snap.State == model.StateIdle {
		return nil, errors.New("ERR_NO_MEDIA: the player has no active media")
	}
	switch req.Method {
	case "player_chapters", "player_transcripts", "player_transcript":
		return agent.DesktopMediaRead(ctx, media, req.Method, req.Params)
	case "player_subtitle_search", "player_subtitle_apply":
		return agent.DesktopOnlineSubtitleTool(ctx, media, req.Method, req.Params)
	case "player_capture", "player_clip":
		return a.desktopVideoExport(ctx, req, media)
	}
	return nil, fs.ErrInvalid
}

func desktopTrackRows(tracks []model.Track, selected int) []desktopRow {
	out := make([]desktopRow, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, desktopRow{"id": t.ID, "title": t.ReadableTitle(), "language": t.Lang,
			"codec": t.Codec, "selected": t.ID == selected, "external": t.External})
	}
	return out
}

func desktopPlaylistTitle(e model.PlaylistItem) string {
	if e.Title != "" && !strings.Contains(e.Title, "://") && !filepath.IsAbs(e.Title) {
		return e.Title
	}
	if !e.IsNetwork && filepath.IsAbs(e.Filename) {
		return filepath.Base(e.Filename)
	}
	return ""
}

func (a *Application) desktopPlaylistEdit(ctx context.Context, raw json.RawMessage, p ipc.DesktopParams, core *player.Core) (any, error) {
	a.desktopQueueMu.Lock()
	defer a.desktopQueueMu.Unlock()
	if p.Player == "" {
		core = a.pluginHosts.player(plugin.HostCall{})
	}
	var edit struct {
		ItemIDs        []string
		Index, ToIndex *int
	}
	if err := json.Unmarshal(raw, &edit); err != nil {
		return nil, fs.ErrInvalid
	}
	if p.Action == "append" {
		if len(edit.ItemIDs) == 0 || len(edit.ItemIDs) > ipc.MaxMediaLinkQueries {
			return nil, errors.New("ERR_INVALID_REQUEST: append accepts 1 to 20 indexed item IDs")
		}
		if core == nil && p.Player != "" {
			return nil, errDesktopPlayer
		}
		return a.desktopAppendPlaylist(ctx, core, edit.ItemIDs)
	}
	if core == nil {
		return nil, errDesktopPlayer
	}
	return actionResult(a.commitPlayback(ctx, func() error {
		if core.MPV == nil {
			return errDesktopPlayer
		}
		n, err := core.MPV.GetInt("playlist-count")
		if err != nil {
			return err
		}
		if edit.Index == nil || *edit.Index < 0 || int64(*edit.Index) >= n {
			return fmt.Errorf("ERR_INVALID_REQUEST: index must be within the current %d queue entries", n)
		}
		switch p.Action {
		case "select":
			return core.PlayPlaylistIndex(*edit.Index)
		case "remove":
			return core.RemovePlaylistItem(*edit.Index)
		case "move":
			if edit.ToIndex == nil || *edit.ToIndex < 0 || int64(*edit.ToIndex) >= n {
				return fs.ErrInvalid
			}
			return core.MovePlaylistItem(*edit.Index, *edit.ToIndex)
		}
		return fs.ErrInvalid
	}))
}

func (a *Application) desktopAppendPlaylist(ctx context.Context, core *player.Core, ids []string) (any, error) {
	ctx, done, err := a.mediaContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	files, err := a.LibraryDB.ListAllMediaFiles(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]player.TrackedPlaylistItem, 0, len(ids))
	for _, id := range ids {
		file, err := a.libraryPlaybackFile(ctx, files, id, "")
		if err != nil {
			return nil, fmt.Errorf("cannot queue library item %q: %w", id, err)
		}
		record, err := a.LibraryDB.GetMediaItem(ctx, id)
		if err != nil {
			return nil, err
		}
		items = append(items, player.TrackedPlaylistItem{
			PlaylistKey: filePlayURL(file), Title: record.Title, EpisodeID: file.EpisodeID,
			Resolve: func(ctx context.Context) (player.TrackedMedia, error) {
				if err := a.prepareExistingSource(ctx, file.SourceID); err != nil {
					return player.TrackedMedia{}, err
				}
				return a.buildTrackedMedia(ctx, file)
			},
		})
	}
	start := core == nil || core.MPV == nil
	if !start {
		n, err := core.MPV.GetInt("playlist-count")
		if err != nil {
			return nil, err
		}
		start = n == 0
	}
	var initial player.TrackedMedia
	if start {
		initial, err = items[0].Resolve(ctx)
		if err != nil {
			return nil, err
		}
	}
	var added int
	err = a.commitPlayback(ctx, func() error {
		if core == nil {
			core = a.coreForOpen(false)
		}
		if start {
			if err := core.OpenTrackedPlaylist(items[:1], 0, initial); err != nil {
				return err
			}
			added++
			if a.uiReady {
				a.presentOpenSession(core)
			}
			items = items[1:]
		}
		n, err := core.AppendTrackedPlaylist(items)
		added += n
		return err
	})
	if err != nil && added == 0 {
		initial.Close()
		return nil, err
	}
	row := desktopRow{"player": core.Label(), "added": added, "itemIds": ids[:added], "ok": err == nil}
	if err != nil {
		row["status"], row["hint"] = "partial", "Re-read the queue before retrying the remaining items."
	}
	return row, nil
}

func (a *Application) desktopVideoExport(ctx context.Context, req ipc.DevRequest, media *agent.PlayerMediaContext) (any, error) {
	var p struct {
		Seconds, StartSec, EndSec *float64
		Width                     int
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Width < 0 {
		return nil, fs.ErrInvalid
	}
	key := media.MediaKey()
	if !media.HasVideo() || key == "" {
		return nil, errors.New("ERR_NO_MEDIA: current media has no video")
	}
	valid := func(t *float64) bool {
		return t != nil && *t >= 0 && (media.DurationSec() <= 0 || *t <= media.DurationSec())
	}
	if req.Method == "player_capture" {
		if !valid(p.Seconds) {
			return nil, fs.ErrInvalid
		}
		width := p.Width
		if width == 0 {
			width = 960
		}
		for width = max(128, min(width, 1920)); width >= 128; width /= 2 {
			data, _, _, err := media.CaptureFrame(ctx, *p.Seconds, width)
			if err != nil {
				return nil, err
			}
			if media.MediaKey() != key {
				return nil, errors.New("ERR_MEDIA_CHANGED: active media changed")
			}
			// Dev IPC responses have a 4 MiB frame limit including base64 and JSON.
			if len(data) <= 2500*1024 {
				return desktopRow{"png": data}, nil
			}
		}
		return nil, errors.New("ERR_UNSUPPORTED: frame exceeds the response size limit")
	}
	if !valid(p.StartSec) || !valid(p.EndSec) || *p.EndSec <= *p.StartSec {
		return nil, fs.ErrInvalid
	}
	folder := config.ResolveCaptureFolder(a.Config, config.StorageRecordVideo, media.MediaPath())
	if err := os.MkdirAll(folder, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(folder, "BeePlayer-Clip-")
	if err != nil {
		return nil, err
	}
	target := filepath.Join(dir, "clip.mp4")
	if err := media.ExportClip(ctx, *p.StartSec, *p.EndSec, target); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if media.MediaKey() != key {
		_ = os.RemoveAll(dir)
		return nil, errors.New("ERR_MEDIA_CHANGED: active media changed")
	}
	return desktopRow{"path": target, "startSec": *p.StartSec, "endSec": *p.EndSec}, nil
}

func desktopTrackChoice(core *player.Core, typ model.TrackType, tracks []model.Track, value *float64) error {
	if value == nil || *value < 0 || *value > math.MaxInt32 || math.Trunc(*value) != *value {
		return fs.ErrInvalid
	}
	id := int(*value)
	if id != 0 && !slices.ContainsFunc(tracks, func(t model.Track) bool { return t.ID == id }) {
		return errors.New("ERR_NOT_FOUND: track is not available on this player")
	}
	return core.SetTrack(typ, id)
}
