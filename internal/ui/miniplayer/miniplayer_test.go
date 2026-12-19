package miniplayer

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func makeTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMiniPlayerStateAndPersistence(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{})
	mp := New(core, cfg, beeui.AppActions{})
	t.Cleanup(mp.Close)

	// Defaults: ShowAlbumArt=true, ShowPlaylist=false.
	if !mp.IsVideoVisible() || mp.IsPlaylistVisible() {
		t.Fatalf("unexpected defaults: video=%v playlist=%v", mp.IsVideoVisible(), mp.IsPlaylistVisible())
	}
	if h := mp.TargetHeight(); h != BaseHeight+VideoHeight {
		t.Fatalf("TargetHeight = %d, want %d", h, BaseHeight+VideoHeight)
	}

	mp.ToggleVideo()
	if mp.IsVideoVisible() {
		t.Fatal("expected video hidden after ToggleVideo")
	}
	if cfg.Bool(config.KeyMusicModeShowAlbumArt) {
		t.Fatal("expected preference KeyMusicModeShowAlbumArt=false")
	}
	if h := mp.TargetHeight(); h != BaseHeight {
		t.Fatalf("TargetHeight = %d, want %d", h, BaseHeight)
	}

	mp.TogglePlaylist()
	if !mp.IsPlaylistVisible() {
		t.Fatal("expected playlist visible after TogglePlaylist")
	}
	if !cfg.Bool(config.KeyMusicModeShowPlaylist) {
		t.Fatal("expected preference KeyMusicModeShowPlaylist=true")
	}
	if h := mp.TargetHeight(); h != BaseHeight+PlaylistHeight {
		t.Fatalf("TargetHeight = %d, want %d", h, BaseHeight+PlaylistHeight)
	}

	mp.ToggleAlwaysOnTop()
	if !mp.IsAlwaysOnTop() {
		t.Fatal("expected always-on-top enabled")
	}
	mp.ToggleRemainingTime()
	if !cfg.Bool(config.KeyShowRemainingTime) {
		t.Fatal("expected KeyShowRemainingTime persisted")
	}
}

func TestMiniPlayerRenderAndHoverControls(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.MediaTitle = "Moonlight Sonata"
		sn.Artist = "Beethoven"
		sn.Album = "Piano Works"
		sn.IsAudioOnly = model.MediaIsAudio
		sn.Artwork = makeTestPNG(t)
		sn.Duration = 300
		sn.Position = 45
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/music/01.flac", Title: "Moonlight Sonata", IsCurrent: true, IsPlaying: true, Duration: 300},
			{Filename: "/music/02.flac", Title: "Fur Elise", Duration: 180},
		}
	})

	returnedToMain := false
	// Given a player with media loaded, when the MiniPlayer is constructed
	// inside a view, then its initial media appears without reactive writes.
	var mp *MiniPlayerWindow
	tt := ui.NewTester(func() {
		if mp == nil {
			mp = New(core, cfg, beeui.AppActions{
				ToggleMusicMode: func(*player.Core) { returnedToMain = true },
			})
			core.Info.Update(func(sn *player.Snapshot) { sn.MediaTitle = "Moonlight Sonata (Live)" })
		}
		mp.View()
	}, 320, 560)
	t.Cleanup(mp.Close)
	t.Cleanup(tt.Close)

	// Default non-hovered state shows media info title + artist/album.
	if !tt.HasText("Moonlight Sonata (Live)") || !tt.HasText("Beethoven — Piano Works") {
		t.Fatalf("expected media info texts, got %v", tt.Texts())
	}

	core.Info.Update(func(sn *player.Snapshot) { sn.MediaTitle = "Piano Sonata" })
	tt.Frame()
	if !tt.HasText("Piano Sonata") {
		t.Fatalf("expected the mounted view to show the new title, got %v", tt.Texts())
	}

	// Hover reveals transport controls, playlist toggle, and return-to-main button.
	mp.SetHovered(true)
	tt.Frame()
	if _, ok := tt.Find("Play or Pause"); !ok {
		t.Fatal("expected Play or Pause button on hover")
	}
	if err := tt.Click("Toggle Playlist"); err != nil {
		t.Fatalf("Click Toggle Playlist: %v", err)
	}
	if !mp.IsPlaylistVisible() {
		t.Fatal("expected playlist drawer open")
	}
	if !tt.HasText("Fur Elise") {
		t.Fatalf("expected reused playlist drawer to display playlist items, got %v", tt.Texts())
	}

	// Click Return to Main Window.
	if err := tt.Click("Return to Main Window"); err != nil {
		t.Fatalf("Click Return to Main Window: %v", err)
	}
	if !returnedToMain {
		t.Fatal("expected ToggleMusicMode callback to fire")
	}

	// Verify reactive hygiene.
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}
