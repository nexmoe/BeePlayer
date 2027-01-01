package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

func (h *pluginHostsV2) player(c plugin.HostCall) *player.Core {
	label := c.Instance
	if label == "global" || label == "" {
		label = str(object(arg(c, 0))["playerLabel"])
		if label == "" {
			if core := h.a.Players.Active(); core != nil {
				return core
			}
			return h.a.Players.First()
		}
	}
	for _, core := range h.a.Players.All() {
		if core.Label() == label {
			return core
		}
	}
	return nil
}

func (h *pluginHostsV2) Stage(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	core := h.player(c)
	if core == nil {
		return result(nil, errors.New("no active player"))
	}
	h.mu.RLock()
	st := h.stages[core.Label()]
	h.mu.RUnlock()
	if st == nil {
		return result(nil, errors.New("player stage unavailable"))
	}
	id := c.PluginID
	group := cmp.Or(str(arg(c, 0)), "default")
	v := arg(c, 1)
	if str(arg(c, 0)) == "" {
		v = arg(c, 0)
	}
	// The documented JS API uses seconds without the Sec suffix.
	if items, ok := v.([]any); ok {
		for _, row := range items {
			m := object(row)
			for _, k := range []string{"time", "start", "end"} {
				if x, ok := m[k]; ok {
					m[k+"Sec"] = x
				}
			}
			if mode := str(m["mode"]); mode != "" {
				m["mode"] = map[string]pluginui.DanmakuMode{"top": pluginui.DanmakuTop, "bottom": pluginui.DanmakuBottom}[mode]
			}
		}
	}
	var apply func()
	switch c.Method {
	case "stage.setTimelineSegments", "stage.clearTimelineSegments":
		var segs []pluginui.TimelineSegment
		if c.Method == "stage.setTimelineSegments" {
			if err := decode(v, &segs); err != nil {
				return result(nil, err)
			}
		}
		apply = func() { st.SetTimelineSegments(id, group, segs) }
	case "stage.setTimelineMarkers", "stage.clearTimelineMarkers":
		var markers []pluginui.TimelineMarker
		if c.Method == "stage.setTimelineMarkers" {
			if err := decode(v, &markers); err != nil {
				return result(nil, err)
			}
		}
		apply = func() { st.SetTimelineMarkers(id, group, markers) }
	case "stage.setHUD", "stage.clearHUD":
		corner := pluginui.HUDCorner(group)
		switch corner {
		case pluginui.HUDTopLeft, pluginui.HUDTopRight, pluginui.HUDBottomLeft, pluginui.HUDBottomRight:
		default:
			return result(nil, errors.New("invalid HUD corner"))
		}
		key := str(arg(c, 1))
		if key != "" {
			v = arg(c, 2)
		}
		var node *pluginui.SDUINode
		if c.Method == "stage.setHUD" {
			if e := decode(v, &node); e != nil {
				return result(nil, e)
			}
			if e := pluginui.ValidateSDUITree(node, 2000); e != nil {
				return result(nil, fmt.Errorf("%s: %w", plugin.ERR_SDUI_SCHEMA, e))
			}
		}
		group += ":" + key
		apply = func() { st.SetHUD(corner, id, key, node) }
	case "danmaku.push":
		var comments []pluginui.DanmakuComment
		if e := decode(v, &comments); e != nil {
			return result(nil, e)
		}

		h.rememberComments(c, st, comments, object(arg(c, 1))["replace"] == true)
		return result(nil, nil)
	case "danmaku.setConfig", "danmaku.setVisible":
		cfg := st.Danmaku().Config()
		if c.Method == "danmaku.setVisible" {
			visible, ok := v.(bool)
			if !ok {
				return result(nil, fs.ErrInvalid)
			}
			cfg.Visible = visible
		} else if e := decode(v, &cfg); e != nil {
			return result(nil, e)
		}
		apply = func() { st.Danmaku().SetConfig(cfg) }
	default:
		return result(nil, fs.ErrInvalid)
	}
	key := strings.Replace(strings.Replace(c.Method, ".clear", ".set", 1), "setVisible", "setConfig", 1) + ":" + group
	h.rememberStage(c, st, key, apply)
	return result(nil, nil)
}

func playbackSnapshot(c *player.Core) map[string]any {
	// Only these five collections cross the plugin boundary. Keep them
	// detached without copying artwork or filter maps on every clock sample.
	s := c.PlaybackView()
	return map[string]any{"label": c.Label(), "state": s.State, "paused": s.State == model.StatePaused, "position": s.Position, "duration": s.Duration, "speed": s.Speed, "volume": s.Volume, "muted": s.Muted,
		"generation": s.PlaybackGeneration, "seriesId": s.SeriesID, "episodeId": s.EpisodeID, "skipSegments": s.AcceptsSkipSegments(),
		"title": s.DisplayTitle(false), "mediaTitle": s.MediaTitle, "url": s.CurrentURL, "mediaKey": s.WatchLaterHash, "videoWidth": s.VideoWidth, "videoHeight": s.VideoHeight, "videoHDR": s.VideoHDR, "hdrFormat": s.HDRFormat, "doviProfile": s.DoviProfile, "fps": s.FPS,
		"videoTracks": slices.Clone(s.VideoTracks), "audioTracks": slices.Clone(s.AudioTracks), "subTracks": slices.Clone(s.SubTracks), "chapters": slices.Clone(s.Chapters), "playlist": slices.Clone(s.Playlist)}
}

// Coalesce notifications from playback/worker threads. A slow JS listener
// cannot block the media engine or accumulate one goroutine per update.
func (h *pluginHostsV2) subscribe(c plugin.HostCall, listen func(func()) func(), read func() (any, bool)) (plugin.HostResult, error) {
	fn := callback(c, "0", "1", "0.onChange")
	if fn == nil {
		return result(nil, fs.ErrInvalid)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	wake := make(chan struct{}, 1)
	off := listen(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				if data, ok := read(); ok {
					_, _ = fn(ctx, data)
				}
			}
		}
	}()
	return plugin.HostResult{Release: func() { cancel(); off() }}, nil
}

func (h *pluginHostsV2) Playback(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	if c.Method == "player.cast" {
		return h.cast(ctx, c)
	}
	if c.Method == "player.list" || c.Method == "player.listPlayers" {
		var out []map[string]any
		for _, core := range h.a.Players.All() {
			out = append(out, playbackSnapshot(core))
		}
		return result(out, nil)
	}
	core := h.player(c)
	if core == nil {
		return result(nil, errors.New("no active player"))
	}
	v := arg(c, 0)
	method := strings.TrimPrefix(c.Method, "player.")
	if method == "control" {
		method = str(v)
		switch method {
		case "setSkipSegments":
			return setPluginSkipSegments(core, arg(c, 1))
		case "open", "play", "resume", "pause", "stop", "seek", "seekTo", "setSpeed":
		default:
			return result(nil, fs.ErrInvalid)
		}
		v = arg(c, 1)
	}
	switch method {
	case "snapshot", "getSnapshot":
		return result(playbackSnapshot(core), nil)
	case "subscribe", "onChange", "onSnapshot":
		return h.subscribe(c, core.Info.OnChange, func() (any, bool) { return playbackSnapshot(core), true })
	case "captureFrame":
		snap := core.Info.Published()
		if snap.CurrentURL == "" {
			return result(nil, errors.New("no video loaded"))
		}
		at := snap.Position
		if v != nil {
			if e := decode(v, &at); e != nil || at < 0 {
				return result(nil, fs.ErrInvalid)
			}
		}
		width := 640
		if x := object(arg(c, 1))["width"]; x != nil {
			if e := decode(x, &width); e != nil || width < 1 || width > 4096 {
				return result(nil, fs.ErrInvalid)
			}
		}
		frame, _, e := h.a.FFmpeg.ExtractPoster(ctx, snap.CurrentURL, width, at)
		if e != nil {
			return result(nil, e)
		}
		var out bytes.Buffer
		e = png.Encode(&out, &image.RGBA{Pix: frame.RGBA, Stride: frame.Width * 4, Rect: image.Rect(0, 0, frame.Width, frame.Height)})
		return result(map[string]any{"mimeType": "image/png", "data": out.Bytes(), "width": frame.Width, "height": frame.Height, "time": frame.RealTime}, e)
	case "open":
		return result(nil, core.Open(cmp.Or(str(v), str(object(v)["url"]))))
	case "play", "resume":
		return result(nil, core.Resume())
	case "pause":
		return result(nil, core.Pause())
	case "stop":
		return result(nil, core.Stop())
	case "seek", "seekTo", "setSpeed":
		var sec float64
		if e := decode(v, &sec); e != nil {
			return result(nil, e)
		}
		if method == "seek" {
			return result(nil, core.Seek(sec, true))
		}
		if method == "seekTo" {
			return result(nil, core.SeekTo(sec))
		}
		return result(nil, core.SetSpeed(sec))
	}
	return result(nil, fs.ErrInvalid)
}

func (h *pluginHostsV2) cues(ctx context.Context, core *player.Core) ([]subtitle.Cue, error) {
	snap := core.Info.Published()
	for n, t := range snap.SubTracks {
		if t.ID != snap.SID && !t.Selected {
			continue
		}
		if t.External && t.ExternalFilename != "" {
			return sidebar.LoadExternalTranscript(ctx, t.ExternalFilename, "auto")
		}
		sel := fmt.Sprintf("0:s:%d", n)
		if t.HasFFIndex {
			sel = fmt.Sprintf("0:%d", t.FFIndex)
		}
		data, e := h.a.FFmpeg.ExtractSubtitleWebVTT(ctx, snap.CurrentURL, sel)
		if e != nil {
			return nil, e
		}
		return subtitle.ParseTranscript(data, ".vtt", "utf-8")
	}
	return nil, nil
}

// Cue decorations are scoped to the plugin and player. Keep the original
// subtitle text intact for other readers.
func (h *pluginHostsV2) cueData(c plugin.HostCall, label string, cue *subtitle.Cue) map[string]any {
	if cue == nil {
		return nil
	}
	row := map[string]any{"id": cue.ID, "startMs": cue.StartMs, "endMs": cue.EndMs, "speaker": cue.Speaker, "text": cue.Text}
	for _, kind := range []string{"annotations", "translations"} {
		if b := h.find(c.PluginID, kind, label, c.Instance); b != nil {
			if value, ok := object(b.data)[cue.ID]; ok {
				row[kind] = value
			}
		}
	}
	return row
}

func (h *pluginHostsV2) Transcript(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	if c.Method == "transcript.registerProvider" {
		m := object(arg(c, 0))
		return h.bind(c, "transcript", str(m["id"]), callback(c, "0.getCues", "0.provide", "0.load"), m)
	}
	core := h.player(c)
	if core == nil {
		return result(nil, errors.New("no active player"))
	}
	switch c.Method {
	case "transcript.clearAnnotations":
		for _, b := range h.list(c.PluginID, "annotations") {
			if b.key == core.Label() {
				h.remove(b)
			}
		}
		return result(nil, nil)
	case "transcript.setAnnotations", "transcript.setTranslations":
		kind := "annotations"
		if c.Method == "transcript.setTranslations" {
			kind = "translations"
		}
		return plugin.HostResult{Release: h.register(&pluginBinding{kind: kind, key: core.Label(), call: c, data: arg(c, 0)}, nil)}, nil
	}
	var cues []subtitle.Cue
	var e error
	if provider := str(object(arg(c, 0))["providerId"]); provider != "" {
		b := h.find(c.PluginID, "transcript", provider, "global")
		if b == nil {
			return result(nil, fs.ErrNotExist)
		}
		if b.call.Instance == c.Instance {
			return result(nil, errors.New("cannot recursively invoke a transcript provider on its own JS loop"))
		}
		rows, err := b.invoke(ctx, map[string]any{"playerLabel": core.Label(), "traceId": c.TraceID})
		if err != nil {
			return result(nil, err)
		}
		e = decode(rows, &cues)
	} else {
		cues, e = h.cues(ctx, core)
	}
	if e != nil {
		return result(nil, e)
	}
	if c.Method == "transcript.getCues" {
		rows := make([]map[string]any, len(cues))
		for i := range cues {
			rows[i] = h.cueData(c, core.Label(), &cues[i])
		}
		return result(rows, nil)
	}
	current := func() *subtitle.Cue {
		ms := int64(core.Info.Published().Position * 1000)
		for i := range cues {
			if cues[i].StartMs <= ms && ms < cues[i].EndMs {
				return &cues[i]
			}
		}
		return nil
	}
	if c.Method == "transcript.getCurrentCue" {
		return result(h.cueData(c, core.Label(), current()), nil)
	}
	prev := current()
	return h.subscribe(c, core.Info.OnChange, func() (any, bool) {
		cur := current()
		changed := cur != prev
		prev = cur
		return h.cueData(c, core.Label(), cur), changed
	})
}

func (h *pluginHostsV2) Shader(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	spec := object(arg(c, 0))
	key := cmp.Or(str(arg(c, 0)), str(spec["id"]), str(spec["name"]), str(spec["path"]))
	if c.Method == "shaders.register" {
		path := cmp.Or(str(arg(c, 1)), str(spec["path"]), key)
		data, e := h.asset(c.PluginID, path)
		if e != nil {
			return result(nil, e)
		}
		// Copy through os.Root so a later symlink swap cannot redirect mpv.
		dir, e := os.MkdirTemp("", "beeplayer-shader-")
		if e != nil {
			return result(nil, e)
		}
		file := filepath.Join(dir, "plugin.glsl")
		if e = os.WriteFile(file, data, 0600); e != nil {
			_ = os.RemoveAll(dir)
			return result(nil, e)
		}
		b := &pluginBinding{kind: "shader", key: key, call: c, data: file}
		off := h.register(b, func() {
			for _, core := range h.a.Players.All() {
				_ = core.Command("change-list", []string{"glsl-shaders", "remove", file})
			}
			_ = os.RemoveAll(dir)
		})
		return plugin.HostResult{Value: key, Release: off}, nil
	}
	b := h.find(c.PluginID, "shader", key, c.Instance)
	if b == nil {
		return result(nil, fs.ErrNotExist)
	}
	if c.Method == "shaders.unregister" {
		h.remove(b)
		return result(nil, nil)
	}
	core := h.player(c)
	if core == nil {
		return result(nil, errors.New("no active player"))
	}
	op := "remove"
	if c.Method == "shaders.enable" || arg(c, 1) == true {
		op = "append"
	}
	return result(nil, core.Command("change-list", []string{"glsl-shaders", op, str(b.data)}))
}
