package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness"
)

type object = map[string]any

var (
	number  = object{"type": "number", "minimum": 0}
	integer = object{"type": "integer", "minimum": 0}
	str     = object{"type": "string"}
)

func stringify(x any) string { b, _ := json.Marshal(x); return string(b) }
func bounded(text string, n int) string {
	for i := range text {
		if n == 0 {
			return text[:i] + "…"
		}
		n--
	}
	return text
}
func output(v any) (harness.ToolOutput, error) { return harness.ToolOutput{JSON: v}, nil }
func invalid(reason string) (harness.ToolOutput, error) {
	return harness.ToolOutput{}, errors.New(reason)
}
func pagination() object { return object{"offset": integer, "limit": integer} }
func page(total, offset, limit, cap int) (int, int) {
	start := min(total, max(offset, 0))
	if limit <= 0 {
		limit = cap
	}
	return start, min(total, start+min(limit, cap))
}
func paged(key string, v any, total, next int) object {
	return object{key: v, "total": total, "hasMore": next < total, "nextOffset": next}
}
func definition(name, desc string, props object, required []string) harness.ToolDef {
	if props == nil {
		props = object{}
	}
	schema := object{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return harness.ToolDef{Name: name, Description: desc, Parameters: json.RawMessage(stringify(schema))}
}

type videoArgs struct {
	Offset, Limit, Width      int
	Index                     *int
	ID, Key, Query, Title     string
	StartSec, EndSec, Seconds *float64
	Timestamps                []float64
	Structured                bool `json:"-"`
}
type videoHandler func(context.Context, harness.ToolContext, *mediaSession, videoArgs) (harness.ToolOutput, error)

func mediaTool(name, desc string, props object, required []string, fn videoHandler) harness.Tool {
	return harness.Tool{ToolDef: definition(name, desc, props, required), RequiresMedia: true,
		Execute: func(ctx context.Context, tc harness.ToolContext, raw json.RawMessage) (harness.ToolOutput, error) {
			m, ok := tc.MediaContext.(*mediaSession)
			if !ok || !m.matchesCurrentMedia() {
				return invalid("video unavailable or changed")
			}
			var a videoArgs
			if err := json.Unmarshal(raw, &a); err != nil || a.Offset < 0 || a.Limit < 0 {
				return invalid("invalid video tool arguments")
			}
			if name == "search_transcript" && strings.TrimSpace(a.Query) == "" {
				return invalid("query is required")
			}
			return fn(ctx, tc, m, a)
		}}
}

func NativeTools() []harness.Tool {
	clip := mediaTool("create_clip", "Export an approved video range to a new MP4 artifact.", object{"startSec": number, "endSec": number, "title": str}, []string{"startSec", "endSec"}, exportClip)
	clip.RequiresApproval = harness.AlwaysAsk("create_clip", "Export this video clip to disk?")
	readArgs := pagination()
	readArgs["startSec"], readArgs["endSec"] = number, number
	tools := []harness.Tool{
		mediaTool("list_transcripts", "List subtitle tracks, keys, languages and active selection.", nil, nil,
			func(_ context.Context, _ harness.ToolContext, m *mediaSession, _ videoArgs) (harness.ToolOutput, error) {
				return output(object{"tracks": trackList(m)})
			}),
		mediaTool("select_transcript", "Select a track for this run by its id, key, or zero-based index.", object{"id": str, "key": str, "index": integer}, nil, selectTranscript),
		mediaTool("read_transcript", "Read timestamped subtitle cues. Filter by seconds or page with nextOffset (up to 100 cues).", readArgs, nil, readTranscript),
		mediaTool("search_transcript", "Find literal, case-insensitive matches with surrounding subtitle cues.", object{"query": str, "offset": integer, "limit": integer}, []string{"query"}, readTranscript),
		mediaTool("capture_frames", "Capture one to six PNG frames at timestamps in seconds.", object{"timestamps": object{"type": "array", "items": number, "minItems": 1, "maxItems": 6}, "width": integer}, []string{"timestamps"}, captureFrames),
		clip,
	}
	tools = append(tools, playerTools()...)
	tools = append(tools, playerControlTools()...)
	tools = append(tools, onlineSubtitleTools()...)
	tools = append(tools, memoryTools()...)
	return append(tools, longMemoryTools()...)
}

// DesktopMediaRead exposes the same chapter and subtitle projections to the
// authenticated desktop MCP client, without creating an assistant thread.
func DesktopMediaRead(ctx context.Context, media MediaContext, method string, raw json.RawMessage) (any, error) {
	m := &mediaSession{MediaContext: media, key: media.MediaKey()}
	var args videoArgs
	if err := json.Unmarshal(raw, &args); err != nil || args.Offset < 0 || args.Limit < 0 {
		return nil, errors.New("invalid media arguments")
	}
	switch method {
	case "player_chapters":
		return chapters(m, args.Offset, args.Limit), nil
	case "player_transcripts":
		return object{"tracks": trackList(m)}, nil
	case "player_transcript":
		if args.Key != "" {
			if _, err := selectTranscript(ctx, harness.ToolContext{}, m, videoArgs{ID: args.Key}); err != nil {
				return nil, err
			}
		}
		if m.active(m.ListSubtitles()) == "" {
			return nil, errors.New("ERR_NO_TRANSCRIPT: no text subtitle track is available")
		}
		args.Structured = true
		out, err := readTranscript(ctx, harness.ToolContext{}, m, args)
		if media.MediaKey() != m.key {
			return nil, errors.New("ERR_MEDIA_CHANGED: active media changed")
		}
		return out.JSON, err
	}
	return nil, errors.New("unsupported desktop media read")
}
func (m *mediaSession) active(tracks []SubtitleSource) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.selected != "" {
		return m.selected
	}
	for _, track := range tracks {
		if track.Selected {
			return track.Key
		}
	}
	if len(tracks) > 0 {
		return tracks[0].Key
	}
	return ""
}
func trackList(m *mediaSession) []object {
	tracks := m.ListSubtitles()
	selected := m.active(tracks)
	out := []object{}
	for i, t := range tracks[:min(100, len(tracks))] {
		kind := "embedded"
		if t.External {
			kind = "external"
		}
		out = append(out, object{"id": t.Key, "key": t.Key, "trackId": t.TrackID, "index": i, "title": bounded(t.Title, 160), "language": t.Language, "active": selected == t.Key, "kind": kind})
	}
	return out
}
func selectTranscript(_ context.Context, _ harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
	if a.ID == "" {
		a.ID = a.Key
	}
	for i, t := range m.ListSubtitles() {
		if a.ID != "" && t.Key == a.ID || a.ID == "" && a.Index != nil && *a.Index == i {
			m.mu.Lock()
			m.selected = t.Key
			m.mu.Unlock()
			return output(object{"key": t.Key, "index": i})
		}
	}
	return invalid("unknown transcript")
}
func cueLine(c TranscriptCue) string {
	sec := c.StartMs / 1000
	return fmt.Sprintf("[%02d:%02d] %s", sec/60, sec%60, bounded(c.Text, 1000))
}
func readTranscript(ctx context.Context, _ harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
	key := m.active(m.ListSubtitles())
	if key == "" {
		return invalid("no transcript available")
	}
	if a.StartSec != nil && *a.StartSec < 0 || a.EndSec != nil && (*a.EndSec < 0 || a.StartSec != nil && *a.EndSec <= *a.StartSec) {
		return invalid("invalid transcript interval")
	}
	cues, err := m.LoadTranscript(ctx, key)
	if err != nil {
		return harness.ToolOutput{}, err
	}
	query := strings.ToLower(strings.TrimSpace(a.Query))
	if len(query) > 512 {
		return invalid("query too long")
	}
	_, limit := page(100, 0, a.Limit, 100)
	lines := []string{}
	matches := []object{}
	total, size := 0, 0
	for i, c := range cues {
		if a.StartSec != nil && float64(c.EndMs) <= *a.StartSec*1000 || a.EndSec != nil && float64(c.StartMs) >= *a.EndSec*1000 {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(c.Text), query) {
			continue
		}
		total++
		if total <= a.Offset || len(lines) >= limit || size >= 16000 {
			continue
		}
		line := cueLine(c)
		if query != "" {
			if i > 0 {
				line = cueLine(cues[i-1]) + " " + line
			}
			if i+1 < len(cues) {
				line += " " + cueLine(cues[i+1])
			}
		}
		lines = append(lines, line)
		if a.Structured {
			matches = append(matches, object{"startSec": float64(c.StartMs) / 1000, "endSec": float64(c.EndMs) / 1000, "text": bounded(c.Text, 1000)})
		}
		size += len(line)
	}
	result := paged("lines", lines, total, min(a.Offset, total)+len(lines))
	result["key"] = key
	if a.Structured {
		result["cues"] = matches
	}
	return output(result)
}

func validTime(m MediaContext, v float64) bool {
	return finiteNonnegative(v) && (m.DurationSec() <= 0 || v <= m.DurationSec())
}
func captureFrames(ctx context.Context, tc harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
	if !m.HasVideo() || len(a.Timestamps) < 1 || len(a.Timestamps) > 6 {
		return invalid("expected 1 to 6 video timestamps")
	}
	for _, sec := range a.Timestamps {
		if !validTime(m, sec) {
			return invalid("invalid frame timestamp")
		}
	}
	if a.Width == 0 {
		a.Width = 960
	}
	a.Width = max(128, min(a.Width, 1920))
	var out harness.ToolOutput
	var frames []object
	var saved []harness.Artifact
	rollback := func(cause error) (harness.ToolOutput, error) {
		for _, art := range saved {
			if err := tc.Service.Store.DeleteArtifact(context.WithoutCancel(ctx), art.ID); err != nil {
				cause = errors.Join(cause, err)
				continue
			}
			cause = errors.Join(cause, os.Remove(art.FilePath))
		}
		return harness.ToolOutput{}, cause
	}
	for _, sec := range a.Timestamps {
		data, w, h, err := m.CaptureFrame(ctx, sec, a.Width)
		if err != nil {
			return rollback(err)
		}
		art, err := tc.Service.SaveFrame(ctx, tc.ThreadID, tc.RunID, sec, data)
		if err != nil {
			return rollback(err)
		}
		saved = append(saved, art)
		frames = append(frames, object{"url": "artifact://" + art.ID, "seconds": sec, "width": w, "height": h})
		out.ArtifactIDs = append(out.ArtifactIDs, art.ID)
		out.Images = append(out.Images, harness.ToolImage{MediaType: "image/png", Data: data})
	}
	out.JSON = object{"frames": frames}
	return out, nil
}
func exportClip(ctx context.Context, tc harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
	if a.StartSec == nil || a.EndSec == nil || !validTime(m, *a.StartSec) || !validTime(m, *a.EndSec) || *a.EndSec <= *a.StartSec {
		return invalid("invalid clip range")
	}
	dir := filepath.Join(tc.Service.ArtifactsDir, tc.ThreadID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return harness.ToolOutput{}, err
	}
	id := rand.Text()
	path := filepath.Join(dir, id+".mp4")
	if err := m.ExportClip(ctx, *a.StartSec, *a.EndSec, path); err != nil {
		os.Remove(path)
		return harness.ToolOutput{}, err
	}
	if a.Title == "" {
		a.Title = "Clip"
	}
	art := harness.Artifact{ID: id, ThreadID: tc.ThreadID, RunID: tc.RunID, Kind: "video", Name: bounded(a.Title, 160), FilePath: path, MediaType: "video/mp4", StartSec: *a.StartSec, EndSec: *a.EndSec, CreatedAt: time.Now().UTC()}
	if png, w, h, err := m.CaptureFrame(ctx, art.StartSec, 640); err == nil {
		poster := filepath.Join(dir, id+".png")
		if os.WriteFile(poster, png, 0600) == nil {
			art.PosterPath, art.Width, art.Height = poster, w, h
		}
	}
	if err := tc.Service.Store.PutArtifact(ctx, art); err != nil {
		os.Remove(path)
		os.Remove(art.PosterPath)
		return harness.ToolOutput{}, err
	}
	return harness.ToolOutput{ArtifactIDs: []string{id}, JSON: object{"url": "artifact://" + id, "title": art.Name, "startSec": art.StartSec, "endSec": art.EndSec}}, nil
}
