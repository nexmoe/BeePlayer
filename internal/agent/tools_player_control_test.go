package agent

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
)

type playbackControlBackend struct {
	mpv.Backend
	mu     sync.Mutex
	writes map[string]any
}

func (*playbackControlBackend) Start() error { return nil }
func (*playbackControlBackend) Poll(time.Duration) (mpv.Event, error) {
	return mpv.Event{}, errors.New("no events")
}
func (*playbackControlBackend) Wake()                  {}
func (*playbackControlBackend) Close()                 {}
func (*playbackControlBackend) Unobserve(uint64) error { return nil }
func (b *playbackControlBackend) Set(name string, _ mpv.Format, value any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.writes[name] = value
	return nil
}

func TestPlayerAgentMediaControls(t *testing.T) {
	const path = "/movies/agent.mp4"
	backend := &playbackControlBackend{writes: make(map[string]any)}
	controller := mpv.NewController(backend)
	noError(t, controller.Start())
	t.Cleanup(controller.Shutdown)
	core := player.NewCore(1, player.CoreDeps{MPV: controller})
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL, s.State, s.Duration = path, model.StatePlaying, 90
		s.AudioTracks = []model.Track{{ID: 3, Type: model.TrackAudio, Lang: "ja"}}
	})
	c := agentFor(t, Config{})
	thread, err := c.CreateThread(t.Context(), MediaKeyForURL(path), "")
	noError(t, err)
	script(t, c, []action{
		{"control_playback", `{"action":"pause"}`},
		{"control_playback", `{"action":"volume","value":25}`},
		{"control_playback", `{"action":"speed","value":1.25}`},
		{"control_player_tracks", `{"action":"select","kind":"audio","trackId":12}`},
		{"control_player_tracks", `{"action":"select","kind":"audio","trackId":3}`},
		{"control_player_tracks", `{"action":"delay","kind":"secondary_subtitle","value":-0.5}`},
		{"control_player_av", `{"action":"rotate","value":90}`},
		{"control_player_capture", `{"action":"start_recording","kind":"video"}`},
	}, nil)
	approvalShown := false
	run := complete(t, c, SendRequest{ThreadID: thread.ID, MediaContext: NewPlayerMediaContext(core, nil), Text: "Pause and adjust the playback."}, func(e harness.Event) {
		if e.Type != "approval.requested" || e.Approval == nil {
			return
		}
		approvalShown = true
		noError(t, c.ResolveApproval(e.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalDeny}))
	})
	if !approvalShown || len(run.Tools) != 8 || run.Tools[3].Status != harness.ToolError || run.Tools[7].Status != harness.ToolDenied {
		t.Fatalf("expected the unknown track rejected and recording denied: %+v", run.Tools)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	want := map[string]any{"pause": true, "volume": float64(25), "speed": 1.25, "aid": "3",
		"secondary-sub-delay": -0.5, "video-rotate": int64(90)}
	if !reflect.DeepEqual(backend.writes, want) {
		t.Fatalf("unexpected player commands: got %v, want %v", backend.writes, want)
	}
}
