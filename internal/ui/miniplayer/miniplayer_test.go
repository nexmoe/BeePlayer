package miniplayer

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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

// Surface: Apple Music Mode transport controls on a live station.
func TestMiniLiveTransport(t *testing.T) {
	t.Run("user sees a live indicator instead of a seek slider on a station", func(t *testing.T) {
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		core := player.NewCore(1, player.CoreDeps{Config: cfg})
		core.Info.Update(func(s *player.Snapshot) {
			s.State = model.StatePlaying
			s.Live, s.IsNetworkResource, s.SeekDisabled = true, true, true
		})
		mp := New(core, cfg, beeui.AppActions{})
		defer mp.Close()
		tt := ui.NewTester(mp.View, 390, 720)
		defer tt.Close()
		if !tt.HasText(i18n.T("welcome.card.live")) || tt.HasText(i18n.T("mini.playbackProgress")) || !tt.HasText(i18n.T("osc.playOrPause")) {
			t.Fatal(tt.Texts())
		}
	})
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

	mp.ToggleVideo()
	if mp.IsVideoVisible() {
		t.Fatal("expected video hidden after ToggleVideo")
	}
	if cfg.Bool(config.KeyMusicModeShowAlbumArt) {
		t.Fatal("expected preference KeyMusicModeShowAlbumArt=false")
	}

	mp.TogglePlaylist()
	if !mp.IsPlaylistVisible() {
		t.Fatal("expected playlist visible after TogglePlaylist")
	}
	if !cfg.Bool(config.KeyMusicModeShowPlaylist) {
		t.Fatal("expected preference KeyMusicModeShowPlaylist=true")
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

func TestMiniPlayerRenderAndControls(t *testing.T) {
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
	var mp *MiniPlayerWindow
	tt := ui.NewTester(func() {
		if mp == nil {
			mp = New(core, cfg, beeui.AppActions{
				ToggleMusicMode: func(*player.Core) { returnedToMain = true },
			})
			core.Info.Update(func(sn *player.Snapshot) { sn.MediaTitle = "Moonlight Sonata (Live)" })
		}
		mp.View()
	}, 390, 720)
	t.Cleanup(mp.Close)
	t.Cleanup(tt.Close)

	if !tt.HasText("Moonlight Sonata (Live)") || !tt.HasText("Beethoven — Piano Works") {
		t.Fatalf("expected media info texts, got %v", tt.Texts())
	}

	core.Info.Update(func(sn *player.Snapshot) { sn.MediaTitle = "Piano Sonata" })
	tt.Frame()
	if !tt.HasText("Piano Sonata") {
		t.Fatalf("expected the mounted view to show the new title, got %v", tt.Texts())
	}

	if _, ok := tt.Find(i18n.T("osc.playOrPause")); !ok {
		t.Fatal("expected Play or Pause button")
	}
	if err := tt.Click(i18n.T("sidebar.playlist")); err != nil {
		t.Fatalf("Click Playlist: %v", err)
	}
	if !mp.IsPlaylistVisible() {
		t.Fatal("expected queue panel open")
	}
	if !tt.HasText("Fur Elise") {
		t.Fatalf("expected Apple Music queue to display playlist items, got %v", tt.Texts())
	}

	// Hover reveals header window action including Return to Main Window.
	mp.SetHovered(true)
	tt.Frame()
	if err := tt.Click(i18n.T("mini.returnToMain")); err != nil {
		t.Fatalf("Click Return to Main Window: %v", err)
	}
	if !returnedToMain {
		t.Fatal("expected ToggleMusicMode callback to fire")
	}

	// Verify small-window responsiveness doesn't panic or fail reactive hygiene (e.g. 360x240).
	tt.Resize(360, 240)
	if _, ok := tt.Find("MiniPlayer Control Deck"); !ok {
		t.Fatal("expected control deck in compact viewport size")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func makeGradientArtworkPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8(24 + (x*190)/max(1, w))
			g := uint8(42 + (y*130)/max(1, h))
			b := uint8(95 + ((x+y)*120)/max(1, w+h))
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMiniPlayerWebPArtworkAndPlaylistCoverDisplay(t *testing.T) {
	webpBytes, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoQABAAAgA0JaQAA3AA/vv9UAA=")
	if err != nil {
		t.Fatal(err)
	}
	if src := decodeArtwork(webpBytes); src == nil {
		t.Fatal("expected decodeArtwork to decode WebP image bytes")
	}

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.MediaTitle = "179: 蒸馏风暴：一场无人公开谈论的技术竞赛"
		sn.Artist = "小宇宙播客"
		sn.IsAudioOnly = model.MediaIsAudio
		sn.Duration = 2974
		sn.Position = 21
		sn.Playlist = []model.PlaylistItem{
			{
				Filename:  "/podcasts/ep179.m4a",
				Title:     "179: 蒸馏风暴：一场无人公开谈论的技术竞赛",
				Artist:    "小宇宙播客",
				Duration:  2974,
				Progress:  21,
				IsCurrent: true,
				IsPlaying: true,
			},
		}
	})

	mp := New(core, cfg, beeui.AppActions{})
	t.Cleanup(mp.Close)
	mp.SetPlaylistVisible(true)

	tt := ui.NewTester(mp.View, 390, 720)
	t.Cleanup(tt.Close)

	// Async artwork arrives AFTER mount.
	artPNG := makeGradientArtworkPNG(t, 128, 128)
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Artwork = artPNG
	})
	tt.Frame()

	thumbRect, ok := tt.Find(i18n.T("mini.albumArtwork"))
	if !ok {
		t.Fatal("header album artwork thumbnail not found")
	}
	coverRect, ok := tt.Find("Playlist Item Cover")
	if !ok {
		t.Fatal("playlist item cover not found")
	}
	img := tt.Image()
	thumbPx := img.RGBAAt(int(thumbRect.X+thumbRect.W*0.75), int(thumbRect.Y+thumbRect.H*0.75))
	if thumbPx.R < 60 && thumbPx.G < 60 && thumbPx.B < 60 {
		t.Fatalf("header album cover did not render artwork pixels: %+v", thumbPx)
	}
	rowPx := img.RGBAAt(int(coverRect.X+coverRect.W*0.75), int(coverRect.Y+coverRect.H*0.75))
	if rowPx.R < 60 && rowPx.G < 60 && rowPx.B < 60 {
		t.Fatalf("playlist row cover did not render async snapshot artwork pixels: %+v", rowPx)
	}

	if outDir := os.Getenv("BEEPLAYER_SAVE_MINI_PREVIEW"); outDir != "" {
		save := func(name string, tester *ui.Tester) {
			var b bytes.Buffer
			if err := png.Encode(&b, tester.Image()); err == nil {
				_ = os.WriteFile(filepath.Join(outDir, name), b.Bytes(), 0644)
			}
		}
		i18n.ApplyLocale("zh-Hans")
		tt.Frame()
		save("music-portrait-queue.png", tt)
		i18n.ApplyLocale("en")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
