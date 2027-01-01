package miniplayer

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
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

// Surface: mini player transport controls.
func TestMiniLiveTransport(t *testing.T) {
	t.Run("user sees a live indicator instead of a seek slider on a station", func(t *testing.T) {
		// Given a live broadcast with no seekable window.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		core := player.NewCore(1, player.CoreDeps{Config: cfg})
		core.Info.Update(func(s *player.Snapshot) {
			s.State = model.StatePlaying
			s.Live, s.IsNetworkResource, s.SeekDisabled = true, true, true
		})
		// When revealing mini player controls.
		mp := New(core, cfg, beeui.AppActions{})
		defer mp.Close()
		tt := ui.NewTester(mp.View, 320, 560)
		defer tt.Close()
		mp.SetHovered(true)
		tt.Frame()
		// Then pause remains available but progress cannot be dragged.
		if !tt.HasText(i18n.T("welcome.card.live")) || tt.HasText(i18n.T("mini.playbackProgress")) || !tt.HasText("Play or Pause") {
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
	// Valid 16x16 WebP artwork (previously failed under ui.DecodeBitmap alone).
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
	mp.SetVideoVisible(false)
	mp.SetPlaylistVisible(true)

	tt := ui.NewTester(mp.View, 380, float32(BaseHeight+PlaylistHeight))
	t.Cleanup(tt.Close)

	// Async artwork arrives AFTER mount (simulating loadMediaMetadata / yt-dlp cover fetch).
	artPNG := makeGradientArtworkPNG(t, 128, 128)
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Artwork = artPNG
	})
	tt.Frame()

	// Both the collapsed compact cover thumbnail and the playlist row cover must render colorful pixels.
	thumbRect, ok := tt.Find(i18n.T("mini.albumArtwork"))
	if !ok {
		t.Fatal("collapsed compact cover thumbnail not found")
	}
	coverRect, ok := tt.Find("Playlist Item Cover")
	if !ok {
		t.Fatal("playlist item cover not found")
	}
	img := tt.Image()
	thumbPx := img.RGBAAt(int(thumbRect.X+thumbRect.W*0.75), int(thumbRect.Y+thumbRect.H*0.75))
	if thumbPx.R < 60 && thumbPx.G < 60 && thumbPx.B < 60 {
		t.Fatalf("collapsed album cover did not render artwork pixels: %+v", thumbPx)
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
		save("mini-collapsed-playlist-art.png", tt)

		// Also render expanded cover stage + deck + multi-item playlist.
		core.Info.Update(func(sn *player.Snapshot) {
			sn.Playlist = append(sn.Playlist, model.PlaylistItem{
				Filename: "/podcasts/ep178.m4a",
				Title:    "178: 开源模型的下一站",
				Artist:   "小宇宙播客",
				Duration: 3120,
			})
		})
		mp.SetVideoVisible(true)
		mp.SetHovered(true)
		tt.Resize(380, float32(VideoHeight+BaseHeight+PlaylistHeight))
		save("mini-expanded-playlist-art.png", tt)

		// Also render collapsed single-item without cover art to check clean fallback.
		core.Info.Update(func(sn *player.Snapshot) {
			sn.Artwork = nil
			sn.Playlist = sn.Playlist[:1]
		})
		mp.SetVideoVisible(false)
		mp.SetHovered(false)
		tt.Resize(380, float32(BaseHeight+PlaylistHeight))
		save("mini-collapsed-no-art.png", tt)

		i18n.ApplyLocale("en")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
