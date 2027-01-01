package sidebar

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func waitForCondition(t *testing.T, tt *ui.Tester, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if pred() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	if !pred() {
		t.Fatalf("condition not satisfied within %v; visible texts=%v", timeout, tt.Texts())
	}
}

func TestTranscriptPaneSpeakersSearchBilingualAndFollowResume(t *testing.T) {
	dir := t.TempDir()
	enVTT := filepath.Join(dir, "interview.en.vtt")
	zhSRT := filepath.Join(dir, "interview.zh.srt")

	vttBody := `WEBVTT

00:01.000 --> 00:09.000
<v Maya Chen>Before we talk about features, walk me through the last time your team reviewed a customer interview.</v>

00:12.000 --> 00:22.000
<v Alex Rivera>On Monday I had six recordings open, a notes document, and a spreadsheet of quotes.</v>

00:26.000 --> 00:35.000
<v Jordan Kim>When you finally find the right clip, what information has to stay attached to it?</v>

00:38.000 --> 00:49.000
<v Alex Rivera>The speaker name, the exact timestamp, and at least a few lines around the quote.</v>

00:52.000 --> 01:02.000
<v Samir Patel>Support sees the same problem. A short complaint can mean a billing issue or wording confusion.</v>

01:05.000 --> 01:14.000
<v Maya Chen>Tell me about a recent example where searching the spoken words changed the outcome.</v>

01:16.000 --> 01:28.000
<v Alex Rivera>We were reviewing pricing interviews and three people used the phrase hidden cost.</v>

01:31.000 --> 01:42.000
<v Jordan Kim>Having every quote linked to the exact moment in the video saved hours.</v>
`
	zhBody := `1
00:01,000 --> 00:09,000
在我们聊功能之前，先带我回顾一下你们团队上次复盘客户访谈的过程。

2
00:12,000 --> 00:22,000
周一我同时打开了六段录音、一份笔记文档和一张引言表格。

3
00:26,000 --> 00:35,000
当你终于找到合适的片段时，必须保留哪些上下文信息？
`
	if err := os.WriteFile(enVTT, []byte(vttBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zhSRT, []byte(zhBody), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = filepath.Join(dir, "interview.mp4")
		sn.Title = "Product Interview"
		sn.Duration = 337
		sn.Position = 14.0 // Inside Alex Rivera's 0:12 line
		sn.SID = 1
		sn.SubVisible = true
		sn.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "webvtt", External: true, ExternalFilename: enVTT, Selected: true},
			{ID: 2, Type: model.TrackSub, Title: "Chinese", Lang: "zh", Codec: "subrip", External: true, ExternalFilename: zhSRT},
		}
		sn.SecondSubTracks = sn.SubTracks
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 420)
	t.Cleanup(tt.Close)

	// 1. Primary transcript cues with speakers and timestamps load cleanly.
	waitForCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Maya Chen") && tt.HasText("Alex Rivera") && tt.HasText("0:01") && tt.HasText("0:12")
	})

	// 2. Bilingual toggle shows aligned Chinese secondary captions below primary text.
	if err := tt.Click("Bilingual Subtitles"); err != nil {
		t.Fatalf("Click Bilingual Subtitles: %v", err)
	}
	waitForCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("在我们聊功能之前，先带我回顾一下你们团队上次复盘客户访谈的过程。")
	})

	// Toggle bilingual off hides secondary captions cleanly.
	if err := tt.Click("Bilingual Subtitles"); err != nil {
		t.Fatalf("Click Bilingual Subtitles off: %v", err)
	}
	tt.Frame()
	if tt.HasText("在我们聊功能之前，先带我回顾一下你们团队上次复盘客户访谈的过程。") {
		t.Fatal("expected bilingual secondary caption hidden after toggling off")
	}

	// Open secondary subtitle dropdown and pick Chinese explicitly.
	if err := tt.Click("Secondary Subtitle"); err != nil {
		t.Fatalf("Click Secondary Subtitle dropdown: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Chinese") {
		t.Fatalf("expected Chinese track option in secondary subtitle popover, texts=%v", tt.Texts())
	}
	if err := tt.Click("Chinese"); err != nil {
		t.Fatalf("Click Chinese option: %v", err)
	}
	waitForCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("在我们聊功能之前，先带我回顾一下你们团队上次复盘客户访谈的过程。")
	})

	// 3. Search filters transcript lines, displays match counter, and prev/next buttons.
	if err := tt.Click("Search Transcript"); err != nil {
		t.Fatalf("Click Search Transcript: %v", err)
	}
	tt.Type("quote")
	tt.Frame()
	if !tt.HasText("1/3") {
		t.Fatalf("expected match counter 1/3 for 'quote', texts=%v", tt.Texts())
	}
	if err := tt.Click("Next Match"); err != nil {
		t.Fatalf("Click Next Match: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2/3") {
		t.Fatalf("expected match counter 2/3 after Next Match, texts=%v", tt.Texts())
	}
	if err := tt.Click("Clear Search"); err != nil {
		t.Fatalf("Click Clear Search: %v", err)
	}
	tt.Frame()

	// 4. Scrolling pauses auto-follow and reveals floating follow-resume button.
	listRect, ok := tt.Find("Transcript Captions")
	if !ok {
		t.Fatal("expected Transcript Captions list")
	}
	center := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
	tt.Scroll(center, 0, 260)
	tt.Frame()
	if _, ok := tt.Find("Return to playing position"); !ok {
		t.Fatalf("expected floating follow-resume button after scrolling away, texts=%v", tt.Texts())
	}
	if err := tt.Click("Return to playing position"); err != nil {
		t.Fatalf("Click Return to playing position: %v", err)
	}
	tt.Frame()
	if _, stillVisible := tt.Find("Return to playing position"); stillVisible {
		t.Fatal("expected follow-resume button hidden after resuming follow")
	}

	// Verify zero AI/unrelated tabs or buttons leaked from VidBee.
	for _, excluded := range []string{"Overview", "Bullet Points", "Generate AI Subtitles", "Translate", "New chat", "History"} {
		if tt.HasText(excluded) {
			t.Fatalf("did not expect excluded VidBee feature text %q", excluded)
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}

func TestTranscriptEmptyAndBitmapStates(t *testing.T) {
	t.Run("no subtitles empty state exposes Load Subtitle action", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "/movies/silent.mp4"
			sn.Title = "Silent Film"
		})
		loadCalled := false
		ctrl := New(core, cfg, nil, beeui.AppActions{
			LoadExternalSubDialog: func(*player.Core) { loadCalled = true },
		})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(s.Fill))
				ctrl.RenderTrailing()
			})
		}, 900, 560)
		t.Cleanup(tt.Close)

		if !tt.HasText("No transcript available") {
			t.Fatalf("expected empty state title, texts=%v", tt.Texts())
		}
		if _, found := tt.Find("Transcript Toolbar"); found {
			t.Fatal("expected transcript toolbar hidden in empty state")
		}
		if err := tt.Click("Load Subtitle…"); err != nil {
			t.Fatalf("Click Load Subtitle…: %v", err)
		}
		if !loadCalled {
			t.Fatal("expected LoadExternalSubDialog callback invoked")
		}
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})

	t.Run("bitmap subtitle track shows image-based subtitle notice", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "/movies/bluray.mkv"
			sn.SID = 1
			sn.SubTracks = []model.Track{
				{ID: 1, Type: model.TrackSub, Title: "English PGS", Lang: "en", Codec: "hdmv_pgs_subtitle", Selected: true},
			}
		})
		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(s.Fill))
				ctrl.RenderTrailing()
			})
		}, 900, 560)
		t.Cleanup(tt.Close)

		if !tt.HasText("Image-based subtitles") {
			t.Fatalf("expected bitmap subtitle notice, texts=%v", tt.Texts())
		}
		for _, text := range tt.Texts() {
			if strings.Contains(text, "Generate AI") {
				t.Fatalf("unexpected AI text in empty/bitmap state: %q", text)
			}
		}
	})
}

func TestTranscriptLoaderEmbeddedSelectorAndCache(t *testing.T) {
	tracks := []model.Track{
		{ID: 1, Type: model.TrackSub, External: true, ExternalFilename: "/tmp/ext.srt"},
		{ID: 2, Type: model.TrackSub, External: false, HasFFIndex: true, FFIndex: 4},
		{ID: 3, Type: model.TrackSub, External: false},
	}
	if got := embeddedSubtitleSelector(tracks[1], tracks); got != "0:4" {
		t.Fatalf("embeddedSubtitleSelector with FFIndex = %q, want 0:4", got)
	}
	if got := embeddedSubtitleSelector(tracks[2], tracks); got != "0:s:1" {
		t.Fatalf("embeddedSubtitleSelector fallback = %q, want 0:s:1", got)
	}

	calls := 0
	loader := newTranscriptLoader(nil)
	loader.customF = func(_ context.Context, _ string, _ model.Track, _ []model.Track, _ string, _ []string) ([]subtitle.Cue, error) {
		calls++
		return []subtitle.Cue{{ID: "cue-0", StartMs: 0, EndMs: 2000, Text: "Cached line"}}, nil
	}
	cues, err := loader.load(context.Background(), "/movies/a.mkv", tracks[1], tracks, "auto", nil, false)
	if err != nil || len(cues) != 1 {
		t.Fatalf("first load: cues=%+v err=%v", cues, err)
	}
	cues2, err := loader.load(context.Background(), "/movies/a.mkv", tracks[1], tracks, "auto", nil, false)
	if err != nil || len(cues2) != 1 || calls != 1 {
		t.Fatalf("second load expected cache hit: calls=%d cues=%+v err=%v", calls, cues2, err)
	}
}

func TestTranscriptCacheEvictsByBytes(t *testing.T) {
	loader := newTranscriptLoader(nil)
	loader.customF = func(_ context.Context, _ string, _ model.Track, _ []model.Track, _ string, _ []string) ([]subtitle.Cue, error) {
		return []subtitle.Cue{{Text: strings.Repeat("x", maxTranscriptCacheBytes/2)}}, nil
	}
	track := model.Track{ID: 1}
	for _, path := range []string{"/movies/a.mkv", "/movies/b.mkv"} {
		if cues, err := loader.load(t.Context(), path, track, nil, "auto", nil, false); err != nil || len(cues) != 1 {
			t.Fatalf("load %s: %d cues, %v", path, len(cues), err)
		}
	}
	if _, _, hit := loader.peekCache("/movies/a.mkv", track, "auto"); hit {
		t.Fatal("old track exceeded the byte budget")
	}
	if _, _, hit := loader.peekCache("/movies/b.mkv", track, "auto"); !hit {
		t.Fatal("latest track wasn't cached")
	}
}

func TestTranscriptReopenUsesCacheWithoutLoadingFlash(t *testing.T) {
	dir := t.TempDir()
	subPath := filepath.Join(dir, "clip.vtt")
	if err := os.WriteFile(subPath, []byte("WEBVTT\n\n00:01.000 --> 00:05.000\n<v Maya>Instant cached reopen line.</v>\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = filepath.Join(dir, "clip.mp4")
		sn.Duration = 60
		sn.Position = 2
		sn.SID = 1
		sn.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "webvtt", External: true, ExternalFilename: subPath, Selected: true},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 600)
	t.Cleanup(tt.Close)

	waitForCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Instant cached reopen line.")
	})

	// Close sidebar until fully unmounted.
	ctrl.HideAll()
	tt.Advance(500 * time.Millisecond)
	if _, mounted := tt.Find("Trailing Sidebar"); mounted {
		t.Fatal("expected Trailing Sidebar unmounted after close")
	}

	// Reopen sidebar: cached transcript must appear immediately on the first frame
	// with zero "Loading transcript..." flash.
	ctrl.Show(beeui.SidebarTranscript)
	tt.Frame()
	if tt.HasText("Loading transcript…") {
		t.Fatalf("unexpected loading flash on cached reopen: texts=%v", tt.Texts())
	}
	if !tt.HasText("Instant cached reopen line.") {
		t.Fatalf("expected cached transcript immediately on first frame after reopen, texts=%v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestSidebarVisualSnapshotDump(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_SIDEBAR_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_SIDEBAR_DIR to export visual verification PNGs")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	savePNG := func(name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	enVTT := filepath.Join(dir, "interview.en.vtt")
	zhSRT := filepath.Join(dir, "interview.zh.srt")
	plainSRT := filepath.Join(dir, "plain.srt")

	_ = os.WriteFile(enVTT, []byte(`WEBVTT

00:01.000 --> 00:09.000
<v Maya Chen>Before we talk about features, walk me through the last time your team reviewed a customer interview.</v>

00:12.000 --> 00:22.000
<v Alex Rivera>On Monday I had six recordings open, a notes document, and a spreadsheet of quotes. I knew the insight, but not which call it came from.</v>

00:26.000 --> 00:35.000
<v Jordan Kim>When you finally find the right clip, what information has to stay attached to it for the design team?</v>

00:38.000 --> 00:49.000
<v Alex Rivera>The speaker name, the exact timestamp, and at least a few lines around the quote. A sentence on its own is too easy to misread.</v>

00:52.000 --> 01:02.000
<v Samir Patel>Support sees the same problem. A short complaint can mean a billing issue, a setup issue, or just confusion about the wording.</v>

01:05.000 --> 01:14.000
<v Maya Chen>Tell me about a recent example where searching the spoken words would have changed the outcome.</v>

01:16.000 --> 01:28.000
<v Alex Rivera>We were reviewing pricing interviews. Three people used the phrase hidden cost, but I only found the third example after the decision meeting.</v>
`), 0o644)

	_ = os.WriteFile(zhSRT, []byte(`1
00:01,000 --> 00:09,000
在我们聊功能之前，先带我回顾一下你们团队上次复盘客户访谈的经历。

2
00:12,000 --> 00:22,000
周一我同时打开了六段录音、一份笔记文档和一张引言表格。我知道有这个洞察，但忘了出自哪段访谈。

3
00:26,000 --> 00:35,000
当你终于找到合适的片段时，给设计团队看的时候必须附带哪些信息？

4
00:38,000 --> 00:49,000
说话人姓名、精确的时间戳，以及至少前后几行上下文。单独一句话太容易断章取义了。
`), 0o644)

	_ = os.WriteFile(plainSRT, []byte(`1
00:01,000 --> 00:05,000
Welcome back to Northwind Studio.

2
00:06,000 --> 00:12,000
Today we are talking about cutting onboarding time without moving your archive to the cloud.

3
00:13,000 --> 00:20,000
The old process was a shared drive and a spreadsheet. New teammates spent two days just finding the right files.

4
00:21,000 --> 00:28,000
We keep every episode on the laptop first so search stays instant and offline.
`), 0o644)

	prevLoc := i18n.Locale()
	t.Cleanup(func() { i18n.ApplyLocale(prevLoc) })

	// 1. English dark mode: Transcript with speakers + active karaoke highlight (direct match with vidbee-transcript-dark.png).
	i18n.ApplyLocale("en")
	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = filepath.Join(dir, "interview.mp4")
		sn.Title = "Product Interview: Finding the Right Moment"
		sn.Duration = 337
		sn.Position = 15.8 // Inside Alex Rivera's 0:12 line ("recordings")
		sn.SID = 1
		sn.SubVisible = true
		sn.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "webvtt", External: true, ExternalFilename: enVTT, Selected: true},
			{ID: 2, Type: model.TrackSub, Title: "简体中文", Lang: "zh", Codec: "subrip", External: true, ExternalFilename: zhSRT},
		}
		sn.SecondSubTracks = sn.SubTracks
		sn.Playlist = []model.PlaylistItem{
			{Filename: "/movies/interview-01.mp4", Title: "Product Interview: Finding the Right Moment", Artist: "Northwind Studio", Duration: 337, IsCurrent: true, IsPlaying: true},
			{Filename: "/movies/interview-02.mp4", Title: "How We Cut Onboarding Time by 40%", Artist: "Northwind Studio", Duration: 612},
			{Filename: "/movies/interview-03.mp4", Title: "Design Systems at Scale", Artist: "Northwind Studio", Duration: 1245},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{
		LoadExternalSubDialog: func(*player.Core) {},
	})
	t.Cleanup(ctrl.Close)
	ctrl.SetTrailingWidth(420)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTesterWith(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0)), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.Hex("#141518")))
			ctrl.RenderTrailing()
		})
	}, 960, 680, ui.TesterOptions{Dark: true})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 38})

	waitForCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Maya Chen") && tt.HasText("Alex Rivera")
	})
	tt.Advance(300 * time.Millisecond)
	savePNG("01_transcript_speakers_en.png", tt)

	// 2. Bilingual enabled + Chinese secondary captions!
	_ = tt.Click("Bilingual Subtitles")
	waitForCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("说话人姓名、精确的时间戳，以及至少前后几行上下文。单独一句话太容易断章取义了。")
	})
	tt.Advance(250 * time.Millisecond)
	savePNG("02_transcript_bilingual.png", tt)

	// 3. Search active with match highlight + counter + prev/next chevrons.
	_ = tt.Click("Search Transcript")
	tt.Type("quote")
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	savePNG("03_transcript_search.png", tt)

	// 4. Playlist tab refactored to VidBee UI.
	_ = tt.Click("Playlist")
	tt.Advance(250 * time.Millisecond)
	savePNG("04_playlist_tab.png", tt)

	// 5. Chinese locale + Plain SRT without speakers + Plugins tab present!
	i18n.ApplyLocale("zh-Hans")
	plugDir := t.TempDir()
	bundleDir := filepath.Join(plugDir, "demo.beeplugin")
	_ = os.MkdirAll(bundleDir, 0o755)
	_ = os.WriteFile(filepath.Join(bundleDir, "Info.json"), []byte(`{"beeplayerApiVersion":1,"name":"Demo Panel","identifier":"com.bee.demo","version":"1.0.0","author":{"name":"Bee"},"entry":"index.js","sidebarTab":{"name":"Demo Tab"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(bundleDir, "index.js"), []byte(""), 0o644)
	pm, _ := plugin.NewManager(plugDir, plugin.InstanceOptions{})
	t.Cleanup(func() { _ = pm.Close() })
	_ = pm.PrepareInstalled("com.bee.demo")

	core2 := player.NewCore(2, player.CoreDeps{})
	core2.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = filepath.Join(dir, "plain.mp4")
		sn.Position = 8.2
		sn.SID = 1
		sn.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "subrip", External: true, ExternalFilename: plainSRT, Selected: true},
		}
	})
	ctrl2 := New(core2, cfg, pm, beeui.AppActions{LoadExternalSubDialog: func(*player.Core) {}})
	t.Cleanup(ctrl2.Close)
	ctrl2.SetTrailingWidth(400)
	ctrl2.Show(beeui.SidebarTranscript)

	tt2 := ui.NewTesterWith(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0)), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.Hex("#141518")))
			ctrl2.RenderTrailing()
		})
	}, 960, 560, ui.TesterOptions{Dark: true})
	t.Cleanup(tt2.Close)
	tt2.SetTitleBar(ui.TitleBar{Height: 38})
	tt2.SetLocale("zh-Hans")
	tt2.Frame()

	waitForCondition(t, tt2, 2*time.Second, func() bool {
		return tt2.HasText("Welcome back to Northwind Studio.")
	})
	tt2.Advance(300 * time.Millisecond)
	savePNG("05_transcript_plain_zh_with_plugins.png", tt2)

	// 6. Empty state (no subtitles) in Chinese.
	core3 := player.NewCore(3, player.CoreDeps{})
	core3.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = "/movies/no_subs.mp4"
	})
	ctrl3 := New(core3, cfg, nil, beeui.AppActions{LoadExternalSubDialog: func(*player.Core) {}})
	t.Cleanup(ctrl3.Close)
	ctrl3.SetTrailingWidth(380)
	ctrl3.Show(beeui.SidebarTranscript)

	tt3 := ui.NewTesterWith(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0)), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.Background(s.Hex("#141518")))
			ctrl3.RenderTrailing()
		})
	}, 960, 560, ui.TesterOptions{Dark: true})
	t.Cleanup(tt3.Close)
	tt3.SetTitleBar(ui.TitleBar{Height: 38})
	tt3.SetLocale("zh-Hans")
	tt3.Frame()
	tt3.Advance(300 * time.Millisecond)
	savePNG("06_transcript_empty_zh.png", tt3)
}

func TestTranscriptGatewayLoopbackBounds(t *testing.T) {
	const text = "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nLoopback caption\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/captions.vtt":
			io.WriteString(w, text)
		case "/redirect.vtt":
			http.Redirect(w, r, "/captions.vtt", http.StatusFound)
		case "/large.vtt":
			w.Header().Set("Content-Length", strconv.Itoa(maxTranscriptFileBytes+1))
		default:
			<-r.Context().Done()
		}
	}))
	defer server.Close()
	l := newTranscriptLoader(nil)
	track := model.Track{ID: 1, External: true, Codec: "webvtt", ExternalFilename: server.URL + "/captions.vtt"}
	got, err := l.load(t.Context(), "", track, nil, "utf-8", nil, false)
	if err != nil || len(got) != 1 || got[0].Text != "Loopback caption" {
		t.Fatalf("loopback transcript = %+v, %v", got, err)
	}
	blocked := []string{server.URL + "/redirect.vtt", server.URL + "/large.vtt", strings.Replace(server.URL, "127.0.0.1", "localhost", 1)}
	for _, address := range blocked {
		if _, err := LoadExternalTranscript(t.Context(), address, "utf-8"); err == nil {
			t.Errorf("accepted transcript URL %s", address)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := LoadExternalTranscript(ctx, server.URL+"/slow.vtt", "utf-8"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow transcript did not respect cancellation: %v", err)
	}
}

func TestTranscriptFollowScrollSmoothnessAndHeightStability(t *testing.T) {
	dir := t.TempDir()
	srtPath := filepath.Join(dir, "long_captions.srt")

	// Build 120 variable-height multi-sentence cues (including Chinese & English
	// sentence punctuation) so rows above anchor are unmeasured after seeking to mid-video.
	var sb strings.Builder
	cueLabels := make([]string, 120)
	for i := range 120 {
		startMs := i * 5000
		endMs := startMs + 4500
		// A short cue followed immediately by the next line retargets during a glide.
		if i == 62 {
			endMs = startMs + 112
		} else if i == 63 {
			startMs = 310112
		}
		var text string
		switch i % 3 {
		case 0:
			text = fmt.Sprintf("Line %03d short caption.", i)
		case 1:
			text = fmt.Sprintf("Line %03d first sentence!%sSecond sentence? Third sentence here.", i, strings.Repeat(" ", 48))
		default:
			text = fmt.Sprintf("Line %03d 第一句内容！第二句内容？第三句还有一段比较长的说明文字用来测试多行换行稳定性。", i)
		}
		fmt.Fprintf(&sb, "%d\n00:%02d:%02d,%03d --> 00:%02d:%02d,%03d\n%s\n\n",
			i+1,
			startMs/60000, startMs/1000%60, startMs%1000,
			endMs/60000, endMs/1000%60, endMs%1000,
			text,
		)
		cueLabels[i] = subtitle.FormatTranscriptClock(int64(startMs)) + " " + text
	}
	if err := os.WriteFile(srtPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := openTestConfig(t)
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = filepath.Join(dir, "long_video.mp4")
		sn.Duration = 700
		sn.Position = 301.0 // Inside cue 60 (300s..304.5s)
		sn.SID = 1
		sn.SubVisible = true
		sn.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "Mixed", Lang: "zh", Codec: "subrip", External: true, ExternalFilename: srtPath, Selected: true},
		}
	})

	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetTrailingWidth(460)
	ctrl.Show(beeui.SidebarTranscript)

	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			ctrl.RenderTrailing()
		})
	}, 960, 480)
	t.Cleanup(tt.Close)

	// Wait for initial load and verify cue 60 is centered immediately on load.
	waitForCondition(t, tt, 2*time.Second, func() bool {
		_, ok := tt.Find(cueLabels[60])
		return ok
	})
	tt.Advance(50 * time.Millisecond)

	listRect, ok := tt.Find("Transcript Captions")
	if !ok {
		t.Fatal("expected Transcript Captions list")
	}
	listCenterY := listRect.Y + (listRect.H+transcriptListTopPadding-transcriptListBottomPadding)/2

	row60Init, ok := tt.Find(cueLabels[60])
	if !ok {
		t.Fatal("expected cue 60 visible after initial load")
	}
	if diff := math.Abs(float64((row60Init.Y + row60Init.H/2) - listCenterY)); diff > 2.0 {
		t.Fatalf("expected cue 60 centered on initial load, got center diff %.2fpx", diff)
	}

	// Capture inactive height of multi-sentence cue 61 and cue 62 before activation.
	row61Before, ok := tt.Find(cueLabels[61])
	if !ok {
		t.Fatal("expected cue 61 visible below cue 60")
	}
	row62Before, ok := tt.Find(cueLabels[62])
	if !ok {
		t.Fatal("expected cue 62 visible below cue 61")
	}
	if row61Before.Y+row61Before.H/2 <= listCenterY+10 {
		t.Fatalf("expected cue 61 below viewport center initially, row61=%+v list=%+v", row61Before, listRect)
	}

	// Advance playback smoothly from cue 60 (304.4s) into cue 61 (305.1s), matching
	// normal continuous playback (< 800ms per update).
	core.Info.Update(func(sn *player.Snapshot) { sn.Position = 304.4 })
	tt.Frame()
	core.Info.Update(func(sn *player.Snapshot) { sn.Position = 305.1 })
	tt.Frame()

	// Sample cue 61 frame-by-frame at 60Hz while karaoke words also advance.
	prevCenterY := row61Before.Y + row61Before.H/2
	var maxFrameStep float64
	for step := range 36 {
		core.Info.Update(func(sn *player.Snapshot) { sn.Position = 305.1 + float64(step+1)*0.016 })
		tt.Frame()
		r61, found := tt.Find(cueLabels[61])
		if !found {
			t.Fatalf("cue 61 disappeared at step %d", step)
		}
		// Height must remain invariant when becoming active and while karaoke words advance.
		if dh := math.Abs(float64(r61.H - row61Before.H)); dh > 0.5 {
			t.Fatalf("step %d: cue 61 height jumped from %.2f to %.2f (delta %.2f)", step, row61Before.H, r61.H, dh)
		}
		curCenterY := r61.Y + r61.H/2
		// Moving up toward listCenterY: curCenterY must never jerk backward (> +0.5px).
		if curCenterY > prevCenterY+0.5 {
			t.Fatalf("step %d: backward scroll jerk detected (prevY=%.2f curY=%.2f)", step, prevCenterY, curCenterY)
		}
		if d := math.Abs(float64(curCenterY - prevCenterY)); d > maxFrameStep {
			maxFrameStep = d
		}
		prevCenterY = curCenterY
	}
	// Must settle smoothly near center without a large single-frame snap.
	if diff := math.Abs(float64(prevCenterY - listCenterY)); diff > 1.5 {
		t.Fatalf("expected cue 61 settled at viewport center (%.2f), got %.2f (diff %.2f)", listCenterY, prevCenterY, diff)
	}
	if maxFrameStep > 16.0 {
		t.Fatalf("expected smooth per-frame steps without snapping, got maxFrameStep=%.2f", maxFrameStep)
	}

	// Verify rapid mid-glide retargeting (cue 61 -> cue 62 -> cue 63 while mid-flight)
	// stays monotonic, preserves cue 62 height, and settles cleanly on cue 63.
	core.Info.Update(func(sn *player.Snapshot) { sn.Position = 309.4 })
	tt.Frame()
	r62Start, ok := tt.Find(cueLabels[62])
	if !ok {
		t.Fatal("expected cue 62 visible before its glide")
	}
	start62Y := r62Start.Y + r62Start.H/2
	for frame := range 7 {
		core.Info.Update(func(sn *player.Snapshot) { sn.Position = 310.0 + float64(frame)*0.016 })
		tt.Frame()
	}

	r62Active, ok := tt.Find(cueLabels[62])
	if !ok {
		t.Fatal("expected cue 62 visible during retarget test")
	}
	if dh := math.Abs(float64(r62Active.H - row62Before.H)); dh > 0.5 {
		t.Fatalf("multi-sentence CJK cue 62 height changed on activation: before=%.2f active=%.2f", row62Before.H, r62Active.H)
	}
	if y := r62Active.Y + r62Active.H/2; y <= listCenterY+5 || y >= start62Y-5 {
		t.Fatalf("expected cue 62 partway through its glide, center %.2f", y)
	}

	// Retarget mid-glide to cue 63.
	r63Start, ok := tt.Find(cueLabels[63])
	if !ok {
		t.Fatal("expected cue 63 visible before mid-glide retarget")
	}
	prev63Y := r63Start.Y + r63Start.H/2
	for step := range 40 {
		core.Info.Update(func(sn *player.Snapshot) { sn.Position = 310.112 + float64(step)*0.016 })
		tt.Frame()
		r63, found := tt.Find(cueLabels[63])
		if !found {
			t.Fatalf("cue 63 disappeared at retarget step %d", step)
		}
		curY := r63.Y + r63.H/2
		if curY > prev63Y+0.5 {
			t.Fatalf("retarget step %d: backward scroll jerk (prevY=%.2f curY=%.2f)", step, prev63Y, curY)
		}
		if stepY := prev63Y - curY; stepY > 16 || step == 0 && stepY < 2 {
			t.Fatalf("retarget step %d broke smooth motion (delta %.2f)", step, stepY)
		}
		prev63Y = curY
	}
	if diff := math.Abs(float64(prev63Y - listCenterY)); diff > 1.5 {
		t.Fatalf("expected cue 63 settled at viewport center (%.2f), got %.2f (diff %.2f)", listCenterY, prev63Y, diff)
	}

	// Verify user scroll mid-glide immediately cancels follow animation and yields to user.
	core.Info.Update(func(sn *player.Snapshot) { sn.Position = 319.4 })
	tt.Frame()
	core.Info.Update(func(sn *player.Snapshot) { sn.Position = 320.1 }) // cue 64
	tt.Frame()
	tt.Advance(48 * time.Millisecond)
	center := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
	tt.Scroll(center, 0, -180)
	tt.Frame()
	r64AfterUserScroll, ok := tt.Find(cueLabels[64])
	if !ok {
		t.Fatal("expected cue 64 visible after user scroll")
	}
	tt.Advance(250 * time.Millisecond)
	r64Later, ok := tt.Find(cueLabels[64])
	if !ok || math.Abs(float64(r64Later.Y-r64AfterUserScroll.Y)) > 1.0 {
		t.Fatalf("follow animation kept moving after user scroll: before=%.2f after=%.2f", r64AfterUserScroll.Y, r64Later.Y)
	}
	if _, ok := tt.Find("Return to playing position"); !ok {
		t.Fatal("expected Return to playing position button after user scroll")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
}
