package miniplayer

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func makeRichArtworkPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			r := uint8(35 + 140*fx*(1-fy) + 40*(1-fx)*fy)
			g := uint8(24 + 80*fx*fy + 90*(1-fx)*(1-fy))
			b := uint8(75 + 150*fy + 30*fx)
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMusicModeAudioArtwork(t *testing.T) {
	t.Run("user opens audio with a large cover even when video is hidden", func(t *testing.T) {
		// Given a saved hidden-video preference and audio with embedded artwork.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyMusicModeShowAlbumArt, false); err != nil {
			t.Fatal(err)
		}
		core := player.NewCore(1, player.CoreDeps{Config: cfg})
		m := New(core, cfg, beeui.AppActions{})
		t.Cleanup(m.Close)
		artwork := makeTestPNG(t)
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State, sn.IsAudioOnly = model.StatePlaying, model.MediaIsAudio
			sn.CurrentURL = "/podcasts/episode.m4a"
			sn.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo, AlbumArt: true}}
			sn.Artwork = artwork
		})

		// When the user opens Music Mode and resizes it to a portrait window.
		tester := ui.NewTester(m.View, 1024, 700)
		t.Cleanup(tester.Close)
		toggle := i18n.T("mini.toggleVideoOrArtwork")
		coverLabel := i18n.T("mini.albumArtwork")
		more := i18n.T("mini.moreActions")
		textSources := i18n.T("mini.textSources")

		// Then both layouts show a large cover and group options under More.
		for _, size := range [][2]float32{{1024, 700}, {390, 720}} {
			tester.Resize(size[0], size[1])
			cover, ok := tester.Find(coverLabel)
			if !ok || cover.W < 240 {
				t.Fatalf("expected large audio cover at %v, got %v", size, cover)
			}
			if tester.HasText(toggle) || tester.HasText(textSources) {
				t.Fatalf("expected no separate video or text-source controls at %v", size)
			}
			if err := tester.Click(more); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"mini.autoText", "mini.openTextFile", "mini.showTranslation", "mini.filterCredits"} {
				if !tester.HasText(i18n.T(key)) {
					t.Fatalf("missing item %q from the more menu at %v", key, size)
				}
			}
			if tester.HasText(toggle) {
				t.Fatalf("video toggle visible for audio at %v", size)
			}
			tester.Key(0, ui.KeyEscape)
		}

		// When playback moves to a video, the toggle appears only under More.
		core.Info.Update(func(sn *player.Snapshot) {
			sn.IsAudioOnly = model.MediaNotAudio
			sn.VideoTracks = []model.Track{{ID: 1, Type: model.TrackVideo}}
			sn.Artwork = nil
		})
		tester.Frame()
		tester.Resize(1024, 700)
		if tester.HasText(toggle) {
			t.Fatal("video toggle visible outside the more menu")
		}
		if err := tester.Click(more); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click(toggle); err != nil {
			t.Fatal(err)
		}
		if !cfg.Bool(config.KeyMusicModeShowAlbumArt) {
			t.Fatal("video toggle did not restore and save video visibility")
		}
	})
}

func TestMusicModeResponsiveLyricsAndQueue(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	media := filepath.Join(t.TempDir(), "demo.flac")
	if err := os.WriteFile(filepath.Join(filepath.Dir(media), "demo.lrc"), []byte(
		"[00:00.00]First rehearsal line\n[00:03.00]Second rehearsal line\n[00:06.00]Final rehearsal line"), 0600); err != nil {
		t.Fatal(err)
	}
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL, sn.MediaTitle = media, "Layout fixture"
		sn.Artist, sn.Album = "Test Artist", "Test Album"
		sn.AudioCodec, sn.SampleRate, sn.Channels = "flac", 96000, "stereo"
		sn.State, sn.IsAudioOnly = model.StatePlaying, model.MediaIsAudio
		sn.Artwork = makeTestPNG(t)
		sn.Duration, sn.Position = 10, 3
		sn.Playlist = []model.PlaylistItem{{Filename: media, Title: "Layout fixture", IsCurrent: true},
			{Filename: "/tmp/next.flac", Title: "Next fixture"}}
	})
	m := New(core, cfg, beeui.AppActions{})
	t.Cleanup(m.Close)
	tester := ui.NewTester(m.View, 1024, 700)
	t.Cleanup(tester.Close)

	if err := tester.Click(i18n.T("mini.lyrics")); err != nil {
		t.Fatal(err)
	}
	waitForMusicText(t, tester, "Second rehearsal line")
	cover, ok := tester.Find(i18n.T("mini.albumArtwork"))
	line, found := tester.Find("Second rehearsal line")
	if !ok || !found || cover.W < 280 || line.X <= cover.X+cover.W {
		t.Fatalf("wide cover %v and lyric %v, texts %v", cover, line, tester.Texts())
	}
	tester.Scroll(ui.Point{X: line.X + line.W/2, Y: line.Y + line.H/2}, 0, -45)
	if !tester.HasText(i18n.T("mini.resumeLyrics")) {
		t.Fatalf("manual scrolling did not suspend follow: %v", tester.Texts())
	}
	if err := tester.Click(i18n.T("mini.resumeLyrics")); err != nil {
		t.Fatal(err)
	}
	if tester.HasText(i18n.T("mini.resumeLyrics")) {
		t.Fatal("follow remained suspended after resuming")
	}

	tester.Resize(360, 660)
	tester.Frame()
	cover, ok = tester.Find(i18n.T("mini.albumArtwork"))
	line, found = tester.Find("Second rehearsal line")
	if !ok || !found || cover.W >= 240 || line.Y <= cover.Y+cover.H || line.X+line.W > 360 {
		t.Fatalf("narrow cover %v and lyric %v, texts %v", cover, line, tester.Texts())
	}
	queue, ok := tester.Find(i18n.T("sidebar.playlist"))
	if !ok || queue.Y+queue.H > 660 {
		t.Fatalf("playlist control outside the resized window: %v", queue)
	}
	if err := tester.Click(i18n.T("sidebar.playlist")); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find("MiniPlayer Playlist Drawer"); !ok {
		t.Fatalf("queue did not open: %v", tester.Texts())
	}
	if err := tester.Click(i18n.T("mini.lyrics")); err != nil {
		t.Fatal(err)
	}
	waitForMusicText(t, tester, "Second rehearsal line")

	// Clicking the compact header thumbnail in Portrait returns to the Artwork Page.
	if err := tester.Click(i18n.T("mini.albumArtwork")); err != nil {
		t.Fatal(err)
	}
	var bigCover ui.Rect
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		tester.Frame()
		bigCover, ok = tester.Find(i18n.T("mini.albumArtwork"))
		if ok && bigCover.W >= 240 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !ok || bigCover.W < 240 {
		t.Fatalf("expected large artwork on portrait artwork page, got %v", bigCover)
	}
	if err := tester.Click(i18n.T("mini.lyrics")); err != nil {
		t.Fatal(err)
	}
	waitForMusicText(t, tester, "Second rehearsal line")

	short := filepath.Join(filepath.Dir(media), "spoken.srt")
	if err := os.WriteFile(short, []byte("1\n00:00:01,000 --> 00:00:06,000\nA caption from a separate file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.setTextOverride(media, musicTextOverride{path: short})
	waitForMusicText(t, tester, "A caption from a separate file")
	if tester.HasText("Second rehearsal line") {
		t.Fatal("previous lyrics remained mounted after opening captions")
	}
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL, sn.EmbeddedLyrics = "/tmp/other-fixture.flac", "Untimed embedded words"
		sn.PlaybackGeneration++
	})
	waitForMusicText(t, tester, "Untimed embedded words")

	if u := tester.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMusicModeAppleMusicPreviewAndHygiene(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	media := filepath.Join(t.TempDir(), "song.flac")
	lrc := "[00:00.00]作词：磁带君\n[00:01.00]作曲：磁带君\n" +
		"[00:08.00]<00:08.00>在<00:08.30>没有<00:08.80>阳光<00:09.40>照射的<00:10.20>世界\n" +
		"[00:08.00]In a world untouched by sunlight\n" +
		"[00:12.00]<00:12.00>沉沦了<00:12.80>下去\n" +
		"[00:12.00]Sinking deeper down\n" +
		"[00:16.00]不停息 永不靠近\n" +
		"[00:16.00]Never resting, never drawing near\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(media), "song.lrc"), []byte(lrc), 0600); err != nil {
		t.Fatal(err)
	}
	core.Info.Update(func(sn *player.Snapshot) {
		sn.CurrentURL, sn.MediaTitle = media, "Neptune"
		sn.Artist, sn.Album = "46", "月光入侵计划"
		sn.AudioCodec, sn.SampleRate, sn.AudioBitrate, sn.Channels = "flac", 48000, 1411000, "stereo"
		sn.State, sn.IsAudioOnly = model.StatePlaying, model.MediaIsAudio
		sn.Artwork = makeRichArtworkPNG(t, 128, 128)
		sn.Duration, sn.Position, sn.Volume = 246, 9.1, 68
		sn.Playlist = []model.PlaylistItem{
			{Filename: media, Title: "Neptune", Artist: "46", Duration: 246, IsCurrent: true, IsPlaying: true},
			{Filename: "/music/02.flac", Title: "玉化", Artist: "磁带君 / 洛天依", Duration: 185},
			{Filename: "/music/03.flac", Title: "ゲンフウケイ", Artist: "幸祐", Duration: 328},
		}
	})
	m := New(core, cfg, beeui.AppActions{})
	t.Cleanup(m.Close)
	tester := ui.NewTester(m.View, 1200, 760)
	t.Cleanup(tester.Close)

	if err := tester.Click(i18n.T("mini.lyrics")); err != nil {
		t.Fatal(err)
	}
	waitForMusicText(t, tester, "在没有阳光照射的世界")
	// Credit lines should be filtered out by default.
	if tester.HasText("作词：磁带君") {
		t.Fatalf("expected credit line to be filtered: %v", tester.Texts())
	}
	// Audio quality pill should show Lossless.
	if !tester.HasText(i18n.T("mini.qualityLossless")) {
		t.Fatalf("expected Lossless badge in %v", tester.Texts())
	}

	if outDir := os.Getenv("BEEPLAYER_SAVE_MUSIC_PREVIEW"); outDir != "" {
		save := func(name string) {
			for range 24 {
				tester.Frame()
				time.Sleep(25 * time.Millisecond)
			}
			var b bytes.Buffer
			if err := png.Encode(&b, tester.Image()); err == nil {
				_ = os.WriteFile(filepath.Join(outDir, name), b.Bytes(), 0644)
			}
		}
		save("wide-lyrics.png")

		m.TogglePlaylist()
		save("wide-queue.png")

		m.showArtworkPage()
		save("wide-artwork.png")

		tester.Resize(390, 844)
		save("portrait-artwork.png")

		m.toggleLyricsPage()
		waitForMusicText(t, tester, "在没有阳光照射的世界")
		save("portrait-lyrics.png")

		m.TogglePlaylist()
		save("portrait-queue.png")
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func waitForMusicText(t *testing.T, tester *ui.Tester, expected string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		tester.Frame()
		if tester.HasText(expected) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %q in %v", expected, tester.Texts())
}

func TestMusicTextLRCWordTimingsAndGaps(t *testing.T) {
	doc := parseLRC("[ar:Fixture]\n[offset:-100]\n[00:10.00][00:20.00]<00:10.00>Open <00:10.50>road<00:11.00>\n" +
		"[00:10.00]A translation\n[00:12.00]\n[00:22.00]Done")
	if !doc.timed || len(doc.rows) != 3 {
		t.Fatalf("unexpected document %+v", doc)
	}
	first, repeated := doc.rows[0], doc.rows[1]
	if first.text != "Open road" || first.translation != "A translation" || first.start != 9900 || first.end != 11900 || len(first.words) != 2 {
		t.Fatalf("unexpected first line %+v", first)
	}
	if word := repeated.words[1]; word.Text != "road" || word.StartMs != 20400 || word.EndMs != 20900 {
		t.Fatalf("repeated line did not move word timestamps: %+v", word)
	}
}

func TestMusicTextYRCAndStackedTranslationsAndCreditFilter(t *testing.T) {
	yrc := "[0,1500]作词：测试\n" +
		"[8000,2000](8000,500,0)Hello (8500,1500,0)World\n" +
		"[11000,1500](11000,1500,0)Again\n" +
		"[00:08.00]你好世界\n[00:11.00]再来一次"
	doc := parseLRC(yrc)
	if !doc.timed || len(doc.rows) != 3 {
		t.Fatalf("unexpected YRC/stacked doc %+v", doc)
	}
	if doc.rows[1].text != "Hello World" || doc.rows[1].translation != "你好世界" || len(doc.rows[1].words) != 2 {
		t.Fatalf("unexpected YRC row %+v", doc.rows[1])
	}
	laid := applyMusicDisplayLayout(doc, true)
	// Credit line removed -> intro > 4s (0..8000) becomes interlude row + 2 sung rows = 3 rows.
	if len(laid.rows) != 3 || !laid.rows[0].interlude || laid.rows[0].end != 8000 || laid.rows[1].text != "Hello World" {
		t.Fatalf("unexpected laid out doc %+v", laid)
	}
}

func TestMusicTextTTMLTimedSpansAndHeadTranslations(t *testing.T) {
	doc, err := parseTTML(`<tt xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
	<head><metadata><iTunesMetadata><translations><translation type="subtitle" xml:lang="zh-Hans"><text for="L1">抬头看</text></translation></translations></iTunesMetadata></metadata></head>
	<body><div>
	<p begin="00:00:02.500" end="4s" itunes:key="L1"><span begin="2500ms" end="3s">Look </span><span begin="3s" end="4s">up</span><span ttm:role="x-bg">(ooh)</span></p>
	</div></body></tt>`)
	if err != nil || len(doc.rows) != 1 {
		t.Fatalf("document: %+v, error: %v", doc, err)
	}
	row := doc.rows[0]
	if row.text != "Look up" || row.translation != "抬头看" || row.start != 2500 || row.end != 4000 || len(row.words) != 2 {
		t.Fatalf("unexpected TTML line %+v", row)
	}
}

func TestMusicTextBilingualSubtitles(t *testing.T) {
	primary := []subtitle.Cue{{ID: "1", StartMs: 1000, EndMs: 4000, Speaker: "Alice", Text: "Good morning"}}
	secondary := []subtitle.Cue{{ID: "s1", StartMs: 1100, EndMs: 3900, Text: "早上好"}}
	doc := musicTextFromCues(primary, secondary)
	if !doc.timed || !doc.captions || len(doc.rows) != 1 {
		t.Fatalf("unexpected cue doc %+v", doc)
	}
	if doc.rows[0].speaker != "Alice" || doc.rows[0].text != "Good morning" || doc.rows[0].translation != "早上好" {
		t.Fatalf("unexpected cue row %+v", doc.rows[0])
	}

	bilingualSingle := musicTextFromCues([]subtitle.Cue{{ID: "2", StartMs: 5000, EndMs: 8000, Text: "See you tomorrow\n明天见"}}, nil)
	if len(bilingualSingle.rows) != 1 || bilingualSingle.rows[0].text != "See you tomorrow" || bilingualSingle.rows[0].translation != "明天见" {
		t.Fatalf("expected script-based bilingual split, got %+v", bilingualSingle.rows)
	}
}

func TestMusicPaletteAndAudioQuality(t *testing.T) {
	pal := paletteForArtwork(makeRichArtworkPNG(t, 96, 96))
	if len(pal.sources) == 0 {
		t.Fatal("expected OKLab clusters extracted")
	}
	q := resolveMusicAudioQuality(player.Snapshot{AudioCodec: "flac", SampleRate: 96000, AudioBitrate: 3200000, Channels: "stereo"})
	if q.kind != qualityHiRes || q.detail == "" {
		t.Fatalf("expected Hi-Res quality, got %+v", q)
	}
}

func TestExplicitBitmapTrackDoesNotReplaceLyricsWithEmptyText(t *testing.T) {
	doc, err := loadMusicText(context.Background(), musicTextRequest{
		media: "/tmp/demo.mkv", explicitTrack: true, track: model.Track{ID: 1, Codec: "hdmv_pgs_subtitle"},
	})
	if err != nil || doc.err == nil || len(doc.rows) != 0 {
		t.Fatalf("expected a bitmap subtitle notice, got %+v and %v", doc, err)
	}
}

func TestMusicQueueKeepsCoverDuringArtworkOnlyUpdate(t *testing.T) {
	m := New(nil, nil, beeui.AppActions{})
	t.Cleanup(m.Close)
	update := func(key string) {
		m.snap.Set(player.Snapshot{Playlist: []model.PlaylistItem{{Filename: "/music/track.m4a", Title: "Track", ArtworkKey: key}}})
	}
	solidPNG := func(value color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				img.SetRGBA(x, y, value)
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	old := solidPNG(color.RGBA{20, 220, 40, 255})
	next := solidPNG(color.RGBA{20, 40, 220, 255})
	started, release := make(chan struct{}, 1), make(chan struct{})
	m.SetPlaylistArtworkLoader(func(ctx context.Context, key string) ([]byte, error) {
		if key == "old" {
			return old, nil
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return next, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	update("old")
	tt := ui.NewTester(func() { m.renderMusicQueue(false) }, 400, 500)
	t.Cleanup(tt.Close)
	sample := func() color.RGBA {
		if r, ok := tt.Find("Playlist Item Cover"); ok {
			return tt.Image().RGBAAt(int(r.X+r.W/3), int(r.Y+r.H/3))
		}
		return color.RGBA{}
	}
	wait := func(name string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if ready() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", name)
	}

	wait("initial cover", func() bool { return sample().G > 160 })
	update("new")
	wait("replacement request", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	if got := sample(); got.G < 160 {
		t.Errorf("cover changed before the new image decoded: %v", got)
	}
	close(release)
	wait("replacement cover", func() bool { return sample().B > 160 })
}
