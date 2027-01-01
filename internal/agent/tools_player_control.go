package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// WindowControl runs a named operation on the specific window hosting a player.
type WindowControl func(context.Context, WindowCommand) (map[string]any, error)

type WindowCommand struct {
	Action, Panel      string
	Enabled            *bool
	Value              *float64
	Geometry           *WindowGeometry
	MediaKey           string
	PlaybackGeneration uint64
}

// WindowGeometry specifies the coordinates or dimensions to change, in DIPs.
type WindowGeometry struct {
	X      *int `json:"x"`
	Y      *int `json:"y"`
	Width  *int `json:"width"`
	Height *int `json:"height"`
}

type playerControlArgs struct {
	Action   string          `json:"action"`
	Value    *float64        `json:"value"`
	Enabled  *bool           `json:"enabled"`
	Index    *int            `json:"index"`
	ToIndex  *int            `json:"toIndex"`
	TrackID  *int            `json:"trackId"`
	ID       *string         `json:"id"`
	Kind     string          `json:"kind"`
	Text     string          `json:"text"`
	Path     string          `json:"path"`
	StartSec *float64        `json:"startSec"`
	EndSec   *float64        `json:"endSec"`
	Gains    []float64       `json:"gains"`
	Geometry *WindowGeometry `json:"geometry"`
}

type playerControlHandler func(context.Context, *mediaSession, *PlayerMediaContext, playerControlArgs) (harness.ToolOutput, error)

func playerControlTool(name, description string, actions []string, properties object, handler playerControlHandler) harness.Tool {
	properties["action"] = object{"type": "string", "enum": actions}
	return harness.Tool{
		ToolDef:       definition(name, description, properties, []string{"action"}),
		RequiresMedia: true,
		Execute: func(ctx context.Context, tc harness.ToolContext, raw json.RawMessage) (harness.ToolOutput, error) {
			m, ok := tc.MediaContext.(*mediaSession)
			if !ok || !m.matchesCurrentMedia() {
				return invalid("the current playback item changed or the window is unavailable")
			}
			p, ok := m.MediaContext.(*PlayerMediaContext)
			if !ok || p.Core == nil || p.Core.Info == nil || p.snapshot().State >= model.StateShuttingDown {
				return invalid("there is no usable playback window")
			}
			var a playerControlArgs
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&a); err != nil || !slices.Contains(actions, a.Action) {
				return invalid("invalid player action or arguments")
			}
			if err := ctx.Err(); err != nil {
				return harness.ToolOutput{}, err
			}
			return handler(ctx, m, p, a)
		},
	}
}

func approvePlayerActions(tool harness.Tool, reasons map[string]string) harness.Tool {
	tool.RequiresApproval = func(_ harness.ToolContext, raw json.RawMessage) (bool, string, string) {
		var a playerControlArgs
		_ = json.Unmarshal(raw, &a)
		reason := reasons[a.Action]
		if reason != "" && a.Path != "" {
			reason += " " + bounded(filepath.Base(safeURL(a.Path)), 140)
		}
		return reason != "", tool.Name + ":" + a.Action, reason
	}
	return tool
}

func playerControlTools() []harness.Tool {
	handlers := map[string]playerControlHandler{
		"control_playback": controlPlayback, "control_player_playlist": controlPlaylist,
		"control_player_tracks": controlTracks, "control_player_av": controlAV,
		"control_player_capture": controlCapture, "control_player_window": controlWindow,
	}
	approval := map[string]map[string]string{
		"control_player_playlist": {"open": "Open this media in the playback window?", "append": "Add this media to the playback queue?", "clear": "Clear this player's queue?"},
		"control_player_tracks":   {"load_external": "Load this external track into the playback window?"},
		"control_player_capture":  {"screenshot": "Save a screenshot from this playback window?", "start_recording": "Start recording in this playback window?"},
		"control_player_window":   {"close": "Close this playback window?"},
	}
	var tools []harness.Tool
	for _, def := range ipc.PlaybackWindowTools() {
		if def.Name == "get_player_state" {
			tools = append(tools, mediaTool(def.Name, def.Description, def.Properties, nil, readPlayerState))
			continue
		}
		handler, ok := handlers[def.Name]
		if !ok {
			continue
		}
		tool := playerControlTool(def.Name, def.Description, def.Actions, def.Properties, handler)
		if reasons := approval[def.Name]; reasons != nil {
			tool = approvePlayerActions(tool, reasons)
		}
		tools = append(tools, tool)
	}
	return tools
}

// DesktopPlaybackWindowTool runs the same command handler as the scoped Agent.
func DesktopPlaybackWindowTool(ctx context.Context, media *PlayerMediaContext, name string, raw json.RawMessage) (any, error) {
	if !ipc.IsPlaybackWindowTool(name) {
		return nil, errors.New("unknown playback window tool")
	}
	snapshot := media.snapshot()
	session := &mediaSession{MediaContext: media, key: media.mediaKeyForSnapshot(snapshot), generation: snapshot.PlaybackGeneration}
	for _, tool := range append(playerControlTools(), playerTools()...) {
		if tool.Name == name {
			result, err := tool.Execute(ctx, harness.ToolContext{MediaContext: session}, raw)
			return result.JSON, err
		}
	}
	return nil, errors.New("unknown playback window tool")
}

func readPlayerState(_ context.Context, _ harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
	p, ok := m.MediaContext.(*PlayerMediaContext)
	if !ok || p.Core == nil || p.Core.Info == nil {
		return invalid("player state is unavailable")
	}
	s := p.Core.PlaybackSnapshot()
	choices, selected, active, switching := p.Core.PlaybackSources()
	sources := make([]object, 0, len(choices))
	for _, choice := range choices {
		sources = append(sources, object{"id": choice.ID, "label": bounded(choice.Label, 180)})
	}
	_, secondSubs := playerTracks(s, "secondary_subtitle")
	return output(object{
		"player": p.Core.Label(), "title": bounded(p.Title(), 240), "state": s.State.String(),
		"positionSec": safePlayerNumber(s.Position), "durationSec": safePlayerNumber(s.Duration),
		"canSeek": s.CanSeek(), "live": s.Live, "buffering": s.Buffering, "speed": s.Speed,
		"volume": s.Volume, "maxVolume": p.Core.MaxVolume(), "muted": s.Muted, "audioDelaySec": s.AudioDelay,
		"audioDevices": s.AudioDevices, "audioDevice": s.CurrentAudioDevice, "audioEQ": s.AudioEQ,
		"subtitleDelaySec": s.SubDelay, "subtitleScale": s.SubScale, "subtitlePosition": s.SubPos, "subtitleVisible": s.SubVisible,
		"secondarySubtitleDelaySec": s.SecondSubDelay, "secondarySubtitleScale": s.SecondSubScale,
		"secondarySubtitlePosition": s.SecondSubPos, "secondarySubtitleVisible": s.SecondSubVisible,
		"rotation": s.Rotation, "aspect": s.Aspect, "crop": s.Crop, "videoEQ": s.VideoEQ, "hardwareDecoding": s.HWDec, "deinterlace": s.Deinterlace,
		"videoFilters": playerFilterRows(s.VideoFilters), "audioFilters": playerFilterRows(s.AudioFilters),
		"tracks": object{"video": playerTrackRows(s.VideoTracks, s.VID), "audio": playerTrackRows(s.AudioTracks, s.AID),
			"subtitle": playerTrackRows(s.SubTracks, s.SID), "secondarySubtitle": playerTrackRows(secondSubs, s.SecondSID)},
		"currentChapter": s.CurrentChapterIndex, "chapters": chapters(m, 0, 50),
		"playlist": playerPlaylistRows(s, a.Offset, a.Limit), "shuffle": s.Shuffle, "loopFile": s.FileLoop, "loopPlaylist": s.PlaylistLoop,
		"abLoop": object{"startSec": s.ABLoopA, "endSec": s.ABLoopB}, "sources": sources,
		"selectedSource": selected, "activeSource": active, "switchingSource": switching,
		"recording": s.RecordingKind, "windowControlsAvailable": p.ControlWindow != nil,
	})
}

func completeControl(action string, err error) (harness.ToolOutput, error) {
	if err != nil {
		return harness.ToolOutput{}, err
	}
	return output(object{"ok": true, "action": action})
}

func playerNumber(value *float64, low, high float64) (float64, error) {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) || *value < low || *value > high {
		return 0, fmt.Errorf("value must be between %g and %g", low, high)
	}
	return *value, nil
}

func playerSetFlag(value *bool, toggle func() error, current bool) error {
	if value == nil {
		return errors.New("enabled is required")
	}
	if *value != current {
		return toggle()
	}
	return nil
}

func currentIndex(index *int, count int) (int, error) {
	if index == nil || *index < 0 || *index >= count {
		return 0, fmt.Errorf("index outside the current list of %d entries", count)
	}
	return *index, nil
}

func controlPlayback(_ context.Context, _ *mediaSession, p *PlayerMediaContext, a playerControlArgs) (harness.ToolOutput, error) {
	c := p.Core
	var err error
	switch a.Action {
	case "resume":
		err = c.Resume()
	case "pause":
		err = c.Pause()
	case "stop":
		err = c.Stop()
	case "seek_relative":
		var seconds float64
		if seconds, err = playerNumber(a.Value, -math.MaxFloat64, math.MaxFloat64); err == nil {
			err = c.SeekBy(seconds)
		}
	case "frame_forward":
		err = c.FrameStep()
	case "frame_backward":
		err = c.FrameBackStep()
	case "speed":
		var speed float64
		if speed, err = playerNumber(a.Value, .01, 100); err == nil {
			err = c.SetSpeed(speed)
		}
	case "volume":
		var volume float64
		if volume, err = playerNumber(a.Value, 0, c.MaxVolume()); err == nil {
			err = c.SetVolume(volume)
		}
	case "mute":
		if a.Enabled == nil {
			return invalid("enabled is required")
		}
		err = c.SetMuted(*a.Enabled)
	case "chapter":
		var i int
		if i, err = currentIndex(a.Index, len(p.snapshot().Chapters)); err == nil {
			err = c.PlayChapter(i)
		}
	case "skip_segment":
		if !c.SkipActiveSegment() {
			return invalid("there is no skippable segment at the current position")
		}
	case "dismiss_segment":
		if p.snapshot().ActiveSegment == nil {
			return invalid("there is no active segment to dismiss")
		}
		c.DismissActiveSegment()
	}
	return completeControl(a.Action, err)
}

func validMediaLocation(path string, allowURL bool) bool {
	if filepath.IsAbs(path) {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular()
	}
	if !allowURL {
		return false
	}
	u, err := url.Parse(path)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func controlPlaylist(_ context.Context, m *mediaSession, p *PlayerMediaContext, a playerControlArgs) (harness.ToolOutput, error) {
	c, state := p.Core, p.snapshot()
	var err error
	switch a.Action {
	case "open", "append":
		if !validMediaLocation(a.Path, true) {
			return invalid("use an absolute path to an existing media file or an HTTP(S) media URL")
		}
		if a.Action == "append" {
			err = c.AppendToPlaylist(a.Path)
		} else if c.OpenURLs([]string{a.Path}) != 1 {
			err = errors.New("could not open this media")
		}
	case "next":
		err = c.PlaylistNext()
	case "previous":
		err = c.PlaylistPrev()
	case "remove", "move":
		i, err := currentIndex(a.Index, len(state.Playlist))
		if err != nil {
			return harness.ToolOutput{}, err
		}
		if a.Action == "remove" {
			return completeControl(a.Action, c.RemovePlaylistItem(i))
		}
		to, err := currentIndex(a.ToIndex, len(state.Playlist))
		if err != nil {
			return harness.ToolOutput{}, err
		}
		return completeControl(a.Action, c.MovePlaylistItem(i, to))
	case "clear":
		err = c.ClearPlaylist()
	case "shuffle":
		err = playerSetFlag(a.Enabled, c.ToggleShuffle, state.Shuffle)
	case "loop_file":
		err = playerSetFlag(a.Enabled, c.ToggleFileLoop, state.FileLoop)
	case "loop_playlist":
		err = playerSetFlag(a.Enabled, c.TogglePlaylistLoop, state.PlaylistLoop)
	case "ab_loop":
		if a.StartSec == nil || a.EndSec == nil || *a.StartSec >= *a.EndSec || !validTime(m, *a.StartSec) || !validTime(m, *a.EndSec) {
			return invalid("A/B loop requires a valid startSec before endSec")
		}
		err = c.SetABLoop(*a.StartSec, *a.EndSec)
	case "clear_ab_loop":
		err = c.ClearABLoop()
	case "switch_source":
		if a.ID == nil {
			return invalid("id is required; use an empty id for automatic selection")
		}
		err = c.SwitchPlaybackSource(*a.ID)
	}
	return completeControl(a.Action, err)
}

func controlTracks(_ context.Context, _ *mediaSession, p *PlayerMediaContext, a playerControlArgs) (harness.ToolOutput, error) {
	c, state := p.Core, p.snapshot()
	var err error
	switch a.Action {
	case "select":
		kind, tracks := playerTracks(state, a.Kind)
		if kind == "" || a.TrackID == nil || *a.TrackID < 0 ||
			(*a.TrackID != 0 && !slices.ContainsFunc(tracks, func(track model.Track) bool { return track.ID == *a.TrackID })) {
			return invalid("trackId must identify an available track of the requested kind, or be 0 to disable")
		}
		err = c.SetTrack(kind, *a.TrackID)
	case "visibility":
		if a.Enabled == nil {
			return invalid("enabled is required")
		}
		switch a.Kind {
		case "subtitle":
			err = c.SetSubVisible(*a.Enabled)
		case "secondary_subtitle":
			err = c.SetSecondSubVisible(*a.Enabled)
		default:
			return invalid("visibility applies to subtitle or secondary_subtitle")
		}
	case "delay", "scale", "position":
		err = adjustTrack(c, a)
	case "audio_device":
		if a.ID == nil || !slices.ContainsFunc(state.AudioDevices, func(device model.AudioDevice) bool { return device.Name == *a.ID }) {
			return invalid("id must identify an available audio device")
		}
		err = c.SetAudioDevice(*a.ID)
	case "load_external":
		if !validMediaLocation(a.Path, false) {
			return invalid("use an absolute path to an existing local track file")
		}
		switch a.Kind {
		case "audio":
			err = c.LoadExternalAudio(a.Path)
		case "subtitle":
			err = c.LoadExternalSubtitle(a.Path)
		default:
			return invalid("load_external applies to audio or subtitle")
		}
	}
	return completeControl(a.Action, err)
}

func adjustTrack(c *player.Core, a playerControlArgs) error {
	switch a.Action {
	case "delay":
		value, err := playerNumber(a.Value, -100, 100)
		if err != nil {
			return err
		}
		switch a.Kind {
		case "audio":
			return c.SetAudioDelay(value)
		case "subtitle":
			return c.SetSubDelay(value)
		case "secondary_subtitle":
			return c.SetSecondSubDelay(value)
		}
	case "scale", "position":
		if a.Kind != "subtitle" && a.Kind != "secondary_subtitle" {
			break
		}
		if a.Action == "scale" {
			value, err := playerNumber(a.Value, .25, 4)
			if err != nil {
				return err
			}
			if a.Kind == "secondary_subtitle" {
				return c.SetSecondSubScale(value)
			}
			return c.SetSubScale(value)
		}
		value, err := playerNumber(a.Value, 0, 150)
		if err != nil {
			return err
		}
		if a.Kind == "secondary_subtitle" {
			return c.SetSecondSubPos(value)
		}
		return c.SetSubPos(value)
	}
	return errors.New("this adjustment is unavailable for the requested track kind")
}

func playerTracks(s player.Snapshot, kind string) (model.TrackType, []model.Track) {
	switch kind {
	case "video":
		return model.TrackVideo, s.VideoTracks
	case "audio":
		return model.TrackAudio, s.AudioTracks
	case "subtitle":
		return model.TrackSub, s.SubTracks
	case "secondary_subtitle":
		if len(s.SecondSubTracks) != 0 {
			return model.TrackSecondSub, s.SecondSubTracks
		}
		return model.TrackSecondSub, s.SubTracks
	}
	return "", nil
}

func controlAV(_ context.Context, _ *mediaSession, p *PlayerMediaContext, a playerControlArgs) (harness.ToolOutput, error) {
	c, state := p.Core, p.snapshot()
	var err error
	switch a.Action {
	case "aspect", "crop":
		for _, ch := range a.Text {
			if !strings.ContainsRune("0123456789.:-x+", ch) {
				return invalid("use a numeric ratio or crop geometry; use empty text to reset")
			}
		}
		if a.Action == "aspect" {
			aspect := a.Text
			if aspect == "" {
				aspect = "-1"
			}
			err = c.SetAspect(aspect)
		} else {
			err = c.SetCrop(a.Text)
		}
	case "rotate":
		rotation, err := playerNumber(a.Value, 0, 359)
		if err != nil || rotation != math.Trunc(rotation) {
			return invalid("rotation must be an integer number of degrees from 0 to 359")
		}
		return completeControl(a.Action, c.SetRotation(int(rotation)))
	case "mirror", "flip":
		if a.Enabled == nil {
			return invalid("enabled is required")
		}
		if a.Action == "mirror" {
			err = c.SetFlipHorizontal(*a.Enabled)
		} else {
			err = c.SetFlipVertical(*a.Enabled)
		}
	case "hardware_decoding":
		if a.Enabled == nil {
			return invalid("enabled is required")
		}
		err = c.SetHardwareDecoding(*a.Enabled)
	case "deinterlace":
		err = playerSetFlag(a.Enabled, c.ToggleDeinterlace, state.Deinterlace)
	case "video_eq":
		err = adjustVideoEQ(c, state.VideoEQ, a)
	case "reset_video_eq":
		err = c.ResetVideoEQ()
	case "audio_eq":
		if len(a.Gains) != len(model.AudioEQFreqs) || slices.ContainsFunc(a.Gains, func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) || v < -12 || v > 12 }) {
			return invalid("provide ten audio equalizer bands within -12 to 12 dB")
		}
		var eq model.AudioEQ
		copy(eq.Gains[:], a.Gains)
		err = c.SetAudioEQ(eq)
	case "reset_audio_eq":
		err = c.ResetAudioEQ()
	case "toggle_filter", "remove_filter", "move_filter":
		err = controlFilter(c, state, a)
	}
	return completeControl(a.Action, err)
}

func adjustVideoEQ(c *player.Core, eq model.VideoEQ, a playerControlArgs) error {
	value, err := playerNumber(a.Value, -100, 100)
	if err != nil || math.Trunc(value) != value {
		return errors.New("the video equalizer requires an integer from -100 to 100")
	}
	fields := map[string]*int{"brightness": &eq.Brightness, "contrast": &eq.Contrast, "gamma": &eq.Gamma, "saturation": &eq.Saturation, "hue": &eq.Hue}
	field := fields[a.Kind]
	if field == nil {
		return errors.New("unknown video equalizer channel")
	}
	*field = int(value)
	return c.SetVideoEQ(eq)
}

func controlFilter(c *player.Core, state player.Snapshot, a playerControlArgs) error {
	filters := state.VideoFilters
	video := a.Kind == "video"
	if !video {
		if a.Kind != "audio" {
			return errors.New("filter kind must be audio or video")
		}
		filters = state.AudioFilters
	}
	i, err := currentIndex(a.Index, len(filters))
	if err != nil {
		return err
	}
	switch a.Action {
	case "toggle_filter":
		return c.ToggleFilter(video, i)
	case "remove_filter":
		return c.RemoveFilter(video, i)
	default:
		to, err := currentIndex(a.ToIndex, len(filters))
		if err != nil {
			return err
		}
		return c.MoveFilter(video, i, to)
	}
}

func controlCapture(_ context.Context, _ *mediaSession, p *PlayerMediaContext, a playerControlArgs) (harness.ToolOutput, error) {
	c := p.Core
	switch a.Action {
	case "screenshot":
		return completeControl(a.Action, c.Screenshot(a.Enabled == nil || *a.Enabled))
	case "start_recording":
		kind := player.RecordKind(a.Kind)
		switch kind {
		case player.RecordVideo, player.RecordAudio, player.RecordStream, player.RecordLive:
			path, err := c.StartRecording(kind)
			if err != nil {
				return harness.ToolOutput{}, err
			}
			return output(object{"recording": kind, "file": filepath.Base(path)})
		default:
			return invalid("recording kind must be video, audio, stream or live")
		}
	default:
		path, err := c.StopRecording()
		if err != nil {
			return harness.ToolOutput{}, err
		}
		result := object{"recording": false}
		if path != "" {
			result["file"] = filepath.Base(path)
		}
		return output(result)
	}
}

func controlWindow(ctx context.Context, m *mediaSession, p *PlayerMediaContext, a playerControlArgs) (harness.ToolOutput, error) {
	if p.ControlWindow == nil {
		return invalid("window controls are unavailable on this surface")
	}
	result, err := p.ControlWindow(ctx, WindowCommand{Action: a.Action, Panel: a.Kind, Enabled: a.Enabled,
		Value: a.Value, Geometry: a.Geometry, MediaKey: m.key, PlaybackGeneration: m.generation})
	if err != nil {
		return harness.ToolOutput{}, err
	}
	return output(result)
}

func playerTrackRows(tracks []model.Track, selected int) []object {
	rows := make([]object, 0, len(tracks))
	for _, track := range tracks {
		rows = append(rows, object{"id": track.ID, "title": bounded(track.ReadableTitle(), 180), "language": track.Lang,
			"codec": track.Codec, "selected": track.ID == selected, "external": track.External})
	}
	return rows
}

func playerFilterRows(filters []model.Filter) []object {
	rows := make([]object, 0, len(filters))
	for i, f := range filters {
		rows = append(rows, object{"index": i, "name": f.Name, "label": f.Label, "enabled": f.Enabled})
	}
	return rows
}

func safePlayerNumber(v float64) any {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return v
}

func playerPlaylistRows(state player.Snapshot, offset, limit int) object {
	first, last := page(len(state.Playlist), offset, limit, 50)
	rows := make([]object, 0, last-first)
	for i := first; i < last; i++ {
		item := state.Playlist[i]
		name := item.Title
		if name == "" || strings.Contains(name, "://") || filepath.IsAbs(name) {
			name = filepath.Base(safeURL(item.Filename))
			if name == "." || name == "/" {
				name = "Item " + strconv.Itoa(i+1)
			}
		}
		rows = append(rows, object{"index": i, "title": bounded(name, 240), "current": i == state.CurrentPlaylistIndex, "playing": item.IsPlaying})
	}
	out := paged("items", rows, len(state.Playlist), last)
	out["index"] = state.CurrentPlaylistIndex
	return out
}
