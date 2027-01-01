package menu

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func BenchmarkMenuControllerPositionTicks(b *testing.B) {
	cfg, err := config.OpenStore("")
	if err != nil {
		b.Fatal(err)
	}
	mgr := player.NewManager(player.ManagerDeps{Config: cfg})
	core := mgr.NewPlayerCore()
	defer core.Shutdown()

	artwork := make([]byte, 512<<10)
	playlist := make([]model.PlaylistItem, 100)
	for i := range playlist {
		playlist[i] = model.PlaylistItem{Filename: "/media/ep.mkv", Title: "Episode", Duration: 3600}
	}
	chapters := make([]model.Chapter, 20)
	for i := range chapters {
		chapters[i] = model.Chapter{Index: i, Title: "Chapter", Time: float64(i * 180)}
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/media/movie.mkv"
		s.Duration = 3600
		s.Artwork = artwork
		s.Playlist = playlist
		s.Chapters = chapters
		s.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio}, {ID: 2, Type: model.TrackAudio}}
		s.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub}, {ID: 2, Type: model.TrackSub}}
	})

	mc := New(MenuDeps{Manager: mgr, Config: cfg})
	unbind := mc.BindLifecycle()
	defer unbind()

	// Seed the first OnChange so the watcher captures initialMenuRev.
	core.Info.SetState(model.StatePaused)
	core.Info.SetState(model.StatePlaying)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		core.Info.EmitOSD(model.OSDMessage{Type: model.OSDVolume, Text: "50%"})
	}
}
