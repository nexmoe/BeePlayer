package miniplayer

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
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

func TestMiniPlayerAlwaysDarkCinemaInLightAndDarkOSMode(t *testing.T) {
	for _, tc := range []struct {
		name      string
		osDark    bool
		themePref config.Theme
	}{
		{name: "macOS_LightMode_ThemeLight", osDark: false, themePref: config.ThemeLight},
		{name: "macOS_LightMode_ThemeSystem", osDark: false, themePref: config.ThemeSystem},
		{name: "macOS_DarkMode_ThemeDark", osDark: true, themePref: config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			_ = cfg.Set(config.KeyThemeMaterial, int(tc.themePref))

			core := player.NewCore(1, player.CoreDeps{})
			core.Info.Update(func(sn *player.Snapshot) {
				sn.State = model.StatePaused
				sn.MediaTitle = "Nocturne Op. 9 No. 2"
				sn.Artist = "Chopin"
				sn.IsAudioOnly = model.MediaIsAudio
				sn.Artwork = makeTestPNG(t)
				sn.Duration = 240
				sn.Position = 85
				sn.Volume = 72
			})

			var mp *MiniPlayerWindow
			tt := ui.NewTesterWith(func() {
				if mp == nil {
					mp = New(core, cfg, beeui.AppActions{})
				}
				mp.View()
			}, float32(DefaultWidth), float32(VideoHeight+BaseHeight), ui.TesterOptions{Dark: tc.osDark})
			t.Cleanup(mp.Close)
			t.Cleanup(tt.Close)

			img := tt.Image()
			// Control deck background must ALWAYS be sleek dark cinema (#141416), NEVER blinding white!
			deckPx := img.RGBAAt(12, VideoHeight+10)
			if deckPx.R > 36 || deckPx.G > 36 || deckPx.B > 40 {
				t.Fatalf("%s: expected dark cinema control deck (~#141416), got %+v", tc.name, deckPx)
			}

			// Play/Pause button must be calm frosted neutral, NEVER a garish solid-blue blob!
			playRect, ok := tt.Find("Play or Pause")
			if !ok {
				t.Fatalf("%s: Play or Pause button not found", tc.name)
			}
			// Sample inner edge of Play button circle (avoiding the white icon stroke in the center).
			playBgPx := img.RGBAAt(int(playRect.X+4), int(playRect.Y+playRect.H/2))
			if int(playBgPx.B)-int(playBgPx.R) > 30 {
				t.Fatalf("%s: Play/Pause button should be monochrome frosted glass, not solid blue: %+v", tc.name, playBgPx)
			}

			// Active Video toggle button must NOT be a solid-blue square!
			videoRect, ok := tt.Find("Toggle Video or Artwork")
			if !ok {
				t.Fatalf("%s: Toggle Video or Artwork button not found", tc.name)
			}
			videoBgPx := img.RGBAAt(int(videoRect.X+3), int(videoRect.Y+5))
			if int(videoBgPx.B)-int(videoBgPx.R) > 30 {
				t.Fatalf("%s: active Toggle Video button should be subtle neutral wash, not solid blue square: %+v", tc.name, videoBgPx)
			}

			// Collapsed audio-bar mode still exposes Return to Main Window and Pin cleanly inside BaseHeight.
			mp.ToggleVideo()
			tt.Resize(float32(DefaultWidth), float32(BaseHeight))
			if _, ok := tt.Find("Return to Main Window"); !ok {
				t.Fatalf("%s: expected Return to Main Window in collapsed audio-bar header", tc.name)
			}
			if _, ok := tt.Find("Toggle Always on Top"); !ok {
				t.Fatalf("%s: expected Toggle Always on Top in collapsed audio-bar header", tc.name)
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("owned writes: %v", ow)
			}
		})
	}
}

func TestMiniPlayerZeroBottomVoidLayout(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.MediaTitle = "Wide Cinema Demo"
		sn.VideoWidth = 1920
		sn.VideoHeight = 1080
		sn.Duration = 600
		sn.Position = 120
		sn.Volume = 80
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/video/01.mp4", Title: "Wide Cinema Demo", IsCurrent: true, IsPlaying: true, Duration: 600},
			{Filename: "/video/02.mp4", Title: "Next Episode", Duration: 420},
		}
	})

	var mp *MiniPlayerWindow
	tt := ui.NewTester(func() {
		if mp == nil {
			mp = New(core, cfg, beeui.AppActions{})
		}
		mp.View()
	}, 480, 520)
	t.Cleanup(mp.Close)
	t.Cleanup(tt.Close)

	// 1. Video visible, playlist hidden at tall 480x520 window:
	// Control deck bottom edge must sit flush against 520 (ZERO bottom empty void),
	// and video stage must expand to fill all space above the control deck.
	deck, ok := tt.Find("MiniPlayer Control Deck")
	if !ok {
		t.Fatal("MiniPlayer Control Deck not found")
	}
	if diff := math.Abs(float64(deck.Y+deck.H) - 520); diff > 1.0 {
		t.Fatalf("control deck bottom = %.2f, want 520 (diff %.2f > 1.0): bottom empty void regression", deck.Y+deck.H, diff)
	}

	videoStage, ok := tt.Find("MiniPlayer Media Stage")
	if !ok {
		t.Fatal("MiniPlayer Media Stage not found")
	}
	if videoStage.H < 400 {
		t.Fatalf("video stage height = %.2f, want >= 400 to fill space above control deck", videoStage.H)
	}

	// 2. Toggle volume strip ON at 480x520: volume strip sits flush at bottom (520) and TargetHeight includes it.
	if err := tt.Click("Volume"); err != nil {
		t.Fatalf("Click Volume: %v", err)
	}
	volStrip, ok := tt.Find("MiniPlayer Volume Strip")
	if !ok {
		t.Fatal("MiniPlayer Volume Strip not found after toggling volume")
	}
	if diff := math.Abs(float64(volStrip.Y+volStrip.H) - 520); diff > 1.0 {
		t.Fatalf("volume strip bottom = %.2f, want 520 (diff %.2f > 1.0)", volStrip.Y+volStrip.H, diff)
	}
	if got, want := mp.TargetHeight(), BaseHeight+VideoHeight+VolumeStripHeight; got != want {
		t.Fatalf("TargetHeight with volume bar = %d, want %d", got, want)
	}
	// Close volume strip again.
	if err := tt.Click("Volume"); err != nil {
		t.Fatalf("Click Volume off: %v", err)
	}

	// 3. Toggle playlist ON at 480x600: playlist drawer bottom edge sits flush against 600.
	mp.SetPlaylistVisible(true)
	tt.Resize(480, 600)
	playlistDrawer, ok := tt.Find("MiniPlayer Playlist Drawer")
	if !ok {
		t.Fatal("MiniPlayer Playlist Drawer not found")
	}
	if diff := math.Abs(float64(playlistDrawer.Y+playlistDrawer.H) - 600); diff > 1.0 {
		t.Fatalf("playlist drawer bottom = %.2f, want 600 (diff %.2f > 1.0)", playlistDrawer.Y+playlistDrawer.H, diff)
	}

	// 4. Aspect-matched targetHeightForWidth checks (video only vs compact audio bar).
	mp.SetPlaylistVisible(false)
	// 480 / (16/9) = 270 -> 270 + BaseHeight(92) = 362
	if got, want := mp.targetHeightForWidth(480), 270+BaseHeight; got != want {
		t.Fatalf("targetHeightForWidth(480) for 16:9 video = %d, want %d", got, want)
	}
	mp.SetVideoVisible(false)
	if got, want := mp.targetHeightForWidth(480), BaseHeight; got != want {
		t.Fatalf("targetHeightForWidth(480) in compact mode = %d, want %d", got, want)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
