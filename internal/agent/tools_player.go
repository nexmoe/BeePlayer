package agent

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/harness"
)

// These capabilities are optional for read-only detail views.
type PlaylistContext interface{ SelectPlaylistIndex(int) error }
type VideoDimensions interface{ Dimensions() (int, int) }
type PlaylistSummary interface{ PlaylistInfo() (current, count int) }

func (m *PlayerMediaContext) Dimensions() (int, int) {
	s := m.snapshot()
	return s.VideoWidth, s.VideoHeight
}
func (m *PlayerMediaContext) PlaylistInfo() (int, int) {
	s := m.snapshot()
	return s.CurrentPlaylistIndex, len(s.Playlist)
}
func (m *PlayerMediaContext) SelectPlaylistIndex(i int) error {
	if m.Core == nil || i < 0 || i >= len(m.snapshot().Playlist) {
		return errors.New("invalid playlist index")
	}
	return m.Core.PlayPlaylistIndex(i)
}

type mediaSession struct {
	MediaContext
	key      string
	mu       sync.Mutex
	selected string
}

func mediaPrompt(value any) string {
	m, ok := value.(*mediaSession)
	if !ok || m.MediaKey() != m.key {
		return ""
	}
	info := videoInfo(m)
	prompt := "Current video metadata: " + stringify(info)
	if tracks, ok := info["tracks"].([]object); ok && len(tracks) == 0 {
		prompt += "\nNote: No text subtitle or transcript tracks are available for this media. If the user asks to summarize, translate, extract quotes, generate an overview/FAQ/mind map, or analyze spoken content, do not fabricate transcript content—clearly inform the user that this video has no available text subtitles and suggest loading an external subtitle file."
	}
	return prompt
}
func safeURL(raw string) string {
	if !strings.Contains(raw, "://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	if u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1" {
		return ""
	}
	return u.String()
}
func videoInfo(m *mediaSession) object {
	var w, h, index, total int
	if d, ok := m.MediaContext.(VideoDimensions); ok {
		w, h = d.Dimensions()
	}
	if p, ok := m.MediaContext.(PlaylistSummary); ok {
		index, total = p.PlaylistInfo()
	}
	return object{"title": bounded(m.Title(), 512), "url": safeURL(m.MediaPath()), "mediaKey": m.key, "durationSec": m.DurationSec(), "currentTimeSec": m.CurrentTimeSec(), "hasVideo": m.HasVideo(), "width": w, "height": h,
		"chapters": chapters(m, 0, 32), "playlist": object{"index": index, "total": total}, "tracks": trackList(m)}
}
func chapters(m *mediaSession, offset, limit int) object {
	all := m.Chapters()
	first, last := page(len(all), offset, limit, 100)
	items := make([]object, 0, last-first)
	for i := first; i < last; i++ {
		c := all[i]
		end := m.DurationSec()
		if i+1 < len(all) {
			end = all[i+1].StartSec
		}
		items = append(items, object{"index": c.Index, "title": bounded(c.Title, 300), "startSec": c.StartSec, "endSec": end})
	}
	return paged("chapters", items, len(all), last)
}
func playerTools() []harness.Tool {
	return []harness.Tool{
		mediaTool("get_video_info", "Get video metadata, current player position, playlist, chapters and subtitle tracks.", nil, nil,
			func(_ context.Context, _ harness.ToolContext, m *mediaSession, _ videoArgs) (harness.ToolOutput, error) {
				return output(videoInfo(m))
			}),
		mediaTool("get_chapters", "List video chapters with start and end times in seconds.", pagination(), nil,
			func(_ context.Context, _ harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
				return output(chapters(m, a.Offset, a.Limit))
			}),
		mediaTool("seek_player", "Seek to an absolute timestamp in seconds.", object{"seconds": number}, []string{"seconds"},
			func(_ context.Context, _ harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
				if a.Seconds == nil || !validTime(m, *a.Seconds) {
					return invalid("invalid seek time")
				}
				if err := m.SeekTo(*a.Seconds); err != nil {
					return harness.ToolOutput{}, err
				}
				return output(object{"seconds": *a.Seconds})
			}),
		mediaTool("select_video", "Play another item in this window by zero-based playlist index.", object{"index": integer}, []string{"index"},
			func(_ context.Context, _ harness.ToolContext, m *mediaSession, a videoArgs) (harness.ToolOutput, error) {
				p, ok := m.MediaContext.(PlaylistContext)
				if !ok || a.Index == nil || *a.Index < 0 {
					return invalid("playlist selection unavailable")
				}
				if summary, ok := m.MediaContext.(PlaylistSummary); ok {
					if _, n := summary.PlaylistInfo(); *a.Index >= n {
						return invalid("playlist index outside range")
					}
				}
				if err := p.SelectPlaylistIndex(*a.Index); err != nil {
					return harness.ToolOutput{}, err
				}
				return output(object{"index": *a.Index})
			}),
	}
}
