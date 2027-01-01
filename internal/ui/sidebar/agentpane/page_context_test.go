package agentpane

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestPlayerPageContext(t *testing.T) {
	t.Run("user asks from a paused chapter and retries after changing media", func(t *testing.T) {
		// Given a paused chapter and a subtitle selection.
		state := ui.NewSignalFunc(player.Snapshot{
			Title: "First film", CurrentURL: "/private/first.mkv", State: model.StatePaused, Position: 53, Duration: 2450,
			Chapters: []model.Chapter{{Title: "Arrival"}}, SID: 3, SubVisible: true,
		}, nil)
		a := New(Host{Snapshot: func() ui.Reader[player.Snapshot] { return state }})
		first := a.turnRequest("first").PageContext
		for _, want := range []string{`"page":"player"`, `"activity":"paused"`, "First film", `"positionSec":53`, `"chapter":"Arrival"`, `"subtitleTrack":3`} {
			if !strings.Contains(first, want) || strings.Contains(first, "/private/") {
				t.Fatalf("unexpected player context %s", first)
			}
		}
		// When the player switches to a live stream with unknown duration.
		state.Set(player.Snapshot{Title: "Live news", CurrentURL: "https://example.org/news?token=private", Live: true, Duration: math.Inf(1), Buffering: true})
		second := a.turnRequest("second").PageContext
		// Then the old media, chapter and private stream address disappear.
		if !strings.Contains(second, "Live news") || !strings.Contains(second, "buffering") || strings.Contains(second, "Arrival") || strings.Contains(second, "private") || strings.Contains(second, "durationSec") {
			t.Fatal(second)
		}
	})

	t.Run("history from another video does not target the current video", func(t *testing.T) {
		snapshot := ui.NewSignalFunc(player.Snapshot{MediaKey: "current", Title: "Current film"}, nil)
		var sought float64
		a := New(Host{
			Snapshot: func() ui.Reader[player.Snapshot] { return snapshot },
			SeekForMedia: func(mediaKey string, sec float64) error {
				if mediaKey != agent.MediaKeyForSnapshot(snapshot.Peek()) {
					return errors.New("different video")
				}
				sought = sec
				return nil
			},
		})
		a.cacheThread(harness.Thread{ID: "older-chat", MediaKey: "previous", FreeChat: true}, nil, nil)
		a.activeThreadID.Set("older-chat")
		a.seekSeconds(45)
		if sought != 0 || a.turnRequest("older-chat").PageContext != "" {
			t.Fatal("the older chat used the current video's context")
		}
		a.cacheThread(harness.Thread{ID: "current-chat", MediaKey: a.mediaKey.Peek(), FreeChat: true}, nil, nil)
		a.activeThreadID.Set("current-chat")
		a.seekSeconds(45)
		if sought != 45 || !strings.Contains(a.turnRequest("current-chat").PageContext, "Current film") {
			t.Fatal("the current chat lost the player's context")
		}
	})

	t.Run("a reply timestamp uses its own video during a window update", func(t *testing.T) {
		old := player.Snapshot{CurrentURL: "/movies/first.mp4"}
		current := player.Snapshot{CurrentURL: "/movies/second.mp4"}
		snapshot := ui.NewSignalFunc(old, nil)
		var sought float64
		a := New(Host{
			Snapshot:          func() ui.Reader[player.Snapshot] { return snapshot },
			DisableAnimations: ui.NewSignal(true),
			SeekForMedia: func(mediaKey string, sec float64) error {
				if mediaKey != agent.MediaKeyForSnapshot(snapshot.Peek()) {
					return errors.New("different video")
				}
				sought = sec
				return nil
			},
		})
		a.cacheThread(harness.Thread{ID: "old", MediaKey: agent.MediaKeyForSnapshot(old), FreeChat: true}, nil, nil)
		a.cacheThread(harness.Thread{ID: "reply", MediaKey: agent.MediaKeyForSnapshot(current), FreeChat: true}, nil, nil)
		a.activeThreadID.Set("old")
		reply := a.buildReplyOptions(ui.NewSignal(float32(400)), "reply")
		snapshot.Set(current)
		reply.OnSeek(104)
		if sought != 104 {
			t.Fatalf("the reply's link did not use its own video: sought %v", sought)
		}
		a.mediaKey.Set(agent.MediaKeyForSnapshot(current))
		a.activeThreadID.Set("reply")
		snapshot.Set(old)
		reply.OnSeek(137)
		if sought != 104 || a.composerError.Peek() != "different video" {
			t.Fatalf("an old reply did not handle the video change: sought %v, error %q", sought, a.composerError.Peek())
		}
	})

	t.Run("a new chat captures playback before the sidebar snapshot catches up", func(t *testing.T) {
		snapshot := ui.NewSignalFunc(player.Snapshot{}, nil)
		actual := player.Snapshot{CurrentURL: "/movies/episode.mp4", MediaKey: "episode-3", Title: "Episode 3"}
		a := New(Host{
			Snapshot:         func() ui.Reader[player.Snapshot] { return snapshot },
			PlaybackSnapshot: func() player.Snapshot { return actual },
			Show:             func() {},
		})
		svc := sidebartest.NewService(t, false)
		a.svc = svc
		a.NewChat()
		thread, err := svc.GetThread(t.Context(), a.activeThreadID.Peek())
		if err != nil {
			t.Fatal(err)
		}
		if thread.MediaKey != actual.MediaKey || thread.Origin.Title != actual.Title {
			t.Fatalf("new conversation lost playback identity: media=%q, origin=%+v", thread.MediaKey, thread.Origin)
		}
	})

	t.Run("a legacy timestamp rejects a different cut with the same title", func(t *testing.T) {
		thread := harness.Thread{
			Origin: harness.ThreadOrigin{Page: "player", Title: "Episode 3"},
			LeafID: "reply",
			Messages: []harness.Message{{ID: "reply", Parts: []harness.Part{
				{Type: harness.PartToolResult, MCPServer: harness.BeePlayerMCPServerID, MCPTool: "player_list",
					Output: map[string]any{"structuredContent": map[string]any{"players": []map[string]any{
						{"title": "Episode 3", "duration": 3570.25},
					}}}},
			}}},
		}
		actual := player.Snapshot{CurrentURL: "/movies/episode.mp4", MediaKey: "other-cut", Title: "Episode 3", Duration: 3480}
		if key := legacyReplyPlaybackKey(thread, actual); key != "" {
			t.Fatalf("legacy reply targeted a different cut: %q", key)
		}
	})

	t.Run("user asks about untrusted multilingual listing text", func(t *testing.T) {
		// Given a page with paths and access links embedded in titles.
		title := "电影 🎥 /Users/name/video.mkv https://user:key@example.org/?secret=1 C:\\private\\movie.mkv"
		// When collecting a bounded display string.
		got := ContextText(title, 40)
		// Then links and paths are absent and truncation preserves runes.
		if got != "电影 🎥" || ContextText("电影 🎥", 2) != "电影…" {
			t.Fatal(got)
		}
	})
}
