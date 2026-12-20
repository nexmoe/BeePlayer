package player

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func behaviorTestManager(t *testing.T) *Manager {
	t.Helper()
	lib, err := mpv.LoadLibrary("../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib")
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	m := NewManager(ManagerDeps{
		NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) },
	})
	t.Cleanup(func() { m.ShutdownAll(10 * time.Second) })
	return m
}

func behaviorTestClip(t *testing.T, path string, args ...string) string {
	t.Helper()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegPath, append(append([]string{"-v", "error", "-nostdin"}, args...), path)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v (%s)", err, out)
	}
	return path
}

func setBehaviorPref(t *testing.T, m *Manager, key config.Key, value any) {
	t.Helper()
	if err := m.Deps.Config.Set(key, value); err != nil {
		t.Fatal(err)
	}
}

func waitBehavior(t *testing.T, c *Core, ready func(Snapshot) bool) {
	t.Helper()
	events := make(chan struct{}, 1)
	defer c.Info.OnChange(func() {
		select {
		case events <- struct{}{}:
		default:
		}
	})()
	timeout := time.NewTimer(8 * time.Second)
	defer timeout.Stop()
	for {
		if ready(c.Info.Snapshot()) {
			return
		}
		select {
		case <-events:
		case <-timeout.C:
			snap := c.Info.Snapshot()
			t.Fatalf("playback condition not met: state %v, path %q, playlist %+v, OSD %+v", snap.State, snap.CurrentURL, snap.Playlist, snap.LastOSD)
		}
	}
}

func TestUserOpensAudioWithFolderAndMusicPreferences(t *testing.T) {
	t.Run("user opens an album track with automatic queue and music mode enabled", func(t *testing.T) {
		// Given a middle track, naturally numbered audio siblings and subtitles disabled.
		dir := t.TempDir()
		m := behaviorTestManager(t)
		m.Deps.History, _ = config.OpenHistoryStore("")
		setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
		setBehaviorPref(t, m, config.KeyAutoSwitchToMusicMode, true)
		setBehaviorPref(t, m, config.KeySubAutoLoadIINA, config.IINAAutoLoadActionDisabled)
		switched := make(chan string, 4)
		m.Deps.OnAudioLoaded = func(_ *Core, path string) { switched <- path }
		first := behaviorTestClip(t, filepath.Join(dir, "Track 1.wav"), "-f", "lavfi", "-i", "sine=d=0.3")
		middle := filepath.Join(dir, "Track 2.wav")
		last := filepath.Join(dir, "Track 10.wav")
		data, err := os.ReadFile(first)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{middle, last, filepath.Join(dir, "Cover.txt")} {
			if err := os.WriteFile(p, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		c := m.NewPlayerCoreWithOptions(map[string]string{"ao": "null", "vo": "null"})
		// When the user opens the middle track.
		if c.OpenURLs([]string{middle}) != 1 {
			t.Fatal("open middle track")
		}
		// Then playback is paused, Music Mode is requested, and the queue is sorted.
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && len(s.Playlist) == 3 })
		snap := c.Info.Snapshot()
		want := []string{first, middle, last}
		for i, item := range snap.Playlist {
			if item.Filename != want[i] || item.IsCurrent != (i == 1) {
				t.Fatalf("playlist = %+v", snap.Playlist)
			}
		}
		select {
		case got := <-switched:
			if got != middle {
				t.Fatalf("music mode requested for %q", got)
			}
		case <-time.After(time.Second):
			t.Fatal("audio did not request Music Mode")
		}
		if err := c.PlayPlaylistIndex(2); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.CurrentURL == last && s.State == model.StatePaused })
		history := m.Deps.History.Entries()
		if len(history) != 2 || history[0].URL != last || !history[0].AutomaticPlaylistItem || history[1].AutomaticPlaylistItem {
			t.Fatalf("history = %+v", history)
		}

		// Turning off both options affects the next explicitly opened track.
		select {
		case <-switched:
		case <-time.After(time.Second):
			t.Fatal("the next audio track did not request Music Mode")
		}
		setBehaviorPref(t, m, config.KeyPlaylistAutoAdd, false)
		setBehaviorPref(t, m, config.KeyAutoSwitchToMusicMode, false)
		if c.OpenURLs([]string{first}) != 1 {
			t.Fatal("open first track")
		}
		waitBehavior(t, c, func(s Snapshot) bool {
			return s.CurrentURL == first && s.State == model.StatePaused && len(s.Playlist) == 1 && s.LastOSD.Text == "Track 1.wav"
		})
		select {
		case got := <-switched:
			t.Fatalf("Music Mode requested with the option disabled: %q", got)
		default:
		}
	})
}

func TestUserControlsEndOfItemAndSystemSleep(t *testing.T) {
	t.Run("user holds the current item at EOF and pauses on sleep only when enabled", func(t *testing.T) {
		// Given two real audio items and autoplay-next disabled.
		m := behaviorTestManager(t)
		setBehaviorPref(t, m, config.KeyPlaylistAutoPlayNext, false)
		first := behaviorTestClip(t, filepath.Join(t.TempDir(), "first.wav"), "-f", "lavfi", "-i", "sine=d=0.4")
		second := behaviorTestClip(t, filepath.Join(t.TempDir(), "second.wav"), "-f", "lavfi", "-i", "sine=d=6")
		c := m.NewPlayerCoreWithOptions(map[string]string{"ao": "null", "vo": "null"})
		// When playback reaches the end of the first file.
		if c.OpenURLs([]string{first, second}) != 2 {
			t.Fatal("open playlist")
		}
		waitBehavior(t, c, func(s Snapshot) bool {
			eof, _ := c.MPV.GetFlag("eof-reached")
			return s.CurrentURL == first && eof
		})
		// Then the first item remains selected. Live changes enable advance.
		setBehaviorPref(t, m, config.KeyPlaylistAutoPlayNext, true)
		setBehaviorPref(t, m, config.KeyKeepOpenOnFileEnd, false)
		if got, _ := c.MPV.GetString("keep-open"); got != "no" {
			t.Fatalf("keep-open = %q", got)
		}
		if c.OpenURLs([]string{first, second}) != 2 {
			t.Fatal("reopen playlist")
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.CurrentURL == second && s.State == model.StatePlaying })

		sync := &SystemSync{manager: m}
		setBehaviorPref(t, m, config.KeyPauseWhenGoesToSleep, false)
		sync.suspend()
		if paused, err := c.MPV.GetFlag("pause"); paused || err != nil {
			t.Fatalf("sleep with preference disabled: pause=%t, error=%v", paused, err)
		}
		setBehaviorPref(t, m, config.KeyPauseWhenGoesToSleep, true)
		sync.suspend()
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused })
	})
}

func TestUserCapturesScreenshotsWithIndependentDestinations(t *testing.T) {
	t.Run("user saves uniquely named screenshots or copies PNG without showing a preview", func(t *testing.T) {
		// Given an offscreen player and a time-coded screenshot template.
		m := behaviorTestManager(t)
		clip := behaviorTestClip(t, filepath.Join(t.TempDir(), "Clip.mp4"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=2:d=2", "-c:v", "mpeg4")
		dir := t.TempDir()
		setBehaviorPref(t, m, config.KeyScreenshotFolder, dir)
		setBehaviorPref(t, m, config.KeyScreenshotTemplate, "%F-%f-%n-%P")
		setBehaviorPref(t, m, config.KeyScreenshotShowPreview, false)
		setBehaviorPref(t, m, config.KeyScreenshotCopyToClipboard, true)
		var clipboard []byte
		m.Deps.CopyScreenshot = func(data []byte) error {
			clipboard = slices.Clone(data)
			return nil
		}
		c := m.NewPlayerCoreWithOptions(map[string]string{"pause": "yes", "hwdec": "no", "ao": "null"})
		restart := make(chan struct{}, 1)
		defer c.Subscribe(func(event string, _ ...any) {
			if event != "mpv.playback-restart" {
				return
			}
			select {
			case restart <- struct{}{}:
			default:
			}
		})()
		if c.OpenURLs([]string{clip}) != 1 {
			t.Fatal("open clip")
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && s.VideoWidth == 64 })
		select {
		case <-restart:
		case <-time.After(5 * time.Second):
			t.Fatal("no frame rendered")
		}
		// When the user captures twice, and later selects clipboard-only.
		for range 2 {
			if err := c.Screenshot(false); err != nil {
				t.Fatal(err)
			}
		}
		setBehaviorPref(t, m, config.KeyScreenshotSaveToFile, false)
		if err := c.Screenshot(false); err != nil {
			t.Fatal(err)
		}
		// Then two named files exist, clipboard data is PNG, and preview stayed quiet.
		var names []string
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			names = append(names, file.Name())
		}
		if !slices.Equal(names, []string{"Clip-Clip.mp4-0001-00-00-00.png", "Clip-Clip.mp4-0002-00-00-00.png"}) {
			t.Fatalf("screenshots = %v", names)
		}
		img, err := png.Decode(bytes.NewReader(clipboard))
		if err != nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 36 {
			t.Fatalf("clipboard screenshot invalid: %v", err)
		}
		if got := c.Info.Snapshot().LastOSD.Type; got == model.OSDScreenshot {
			t.Fatal("screenshot preview emitted when disabled")
		}
		setBehaviorPref(t, m, config.KeyScreenshotShowPreview, true)
		if err := c.Screenshot(false); err != nil {
			t.Fatal(err)
		}
		if got := c.Info.Snapshot().LastOSD; got.Type != model.OSDScreenshot || got.ScreenshotPath != "" {
			t.Fatalf("clipboard-only preview = %+v", got)
		}
	})
}

func TestThumbnailGenerationAndSubtitleSearchForRemoteVideo(t *testing.T) {
	t.Run("user opens remote video with legacy previews disabled", func(t *testing.T) {
		// Given a seekable HTTP video, an Assrt-compatible search endpoint and a one-minute threshold.
		m := behaviorTestManager(t)
		clip := behaviorTestClip(t, filepath.Join(t.TempDir(), "Feature.mp4"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=1:d=60", "-c:v", "mpeg4")
		mux := http.NewServeMux()
		mux.HandleFunc("/Feature.mp4", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, clip) })
		mux.HandleFunc("/sub/search", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.PostFormValue("q") != "Feature" || r.Header.Get("Authorization") != "Bearer test-token" {
				http.Error(w, "invalid title", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"status":0,"sub":{"subs":[{"id":42,"native_name":"Feature subtitles"}]}}`))
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()
		m.Deps.FFmpeg = ffmpeg.NewController()
		m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewAssrtProvider(srv.URL, "test-token", srv.Client()))
		setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, true)
		setBehaviorPref(t, m, config.KeyAutoSearchThreshold, 1)
		setBehaviorPref(t, m, config.KeyOnlineSubProvider, subtitle.AssrtID)
		setBehaviorPref(t, m, config.KeyDisableOSDFileStartMsg, true)
		setBehaviorPref(t, m, config.KeyEnableThumbnailPreview, false)
		setBehaviorPref(t, m, config.KeyEnableThumbnailForRemoteFiles, false)
		setBehaviorPref(t, m, config.KeyThumbnailWidth, 120)
		results := make(chan []subtitle.Candidate, 2)
		m.Deps.OnAutomaticSubtitles = func(_ context.Context, _ *Core, _ string, matches []subtitle.Candidate) {
			results <- matches
		}
		c := m.NewPlayerCoreWithOptions(map[string]string{"pause": "yes", "hwdec": "no", "ao": "null", "vo": "null", "force-window": "no"})
		location := srv.URL + "/Feature.mp4"
		// When the clip loads, then search and decoder results arrive independently.
		if c.OpenURLs([]string{location}) != 1 {
			t.Fatal("open remote clip")
		}
		select {
		case got := <-results:
			if len(got) != 1 || got[0].ID != "42" {
				t.Fatalf("subtitle results = %+v", got)
			}
		case <-time.After(8 * time.Second):
			t.Fatalf("subtitle search did not complete: eligible=%t", c.CanAutoSearchSubtitles(location))
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.ThumbnailsProgress == 1 && s.ThumbnailCount > 0 })
		if c.Info.Snapshot().LastOSD.Type == model.OSDFileStart {
			t.Fatal("file banner emitted when disabled")
		}

		setBehaviorPref(t, m, config.KeyAutoSearchThreshold, 2)
		if c.CanAutoSearchSubtitles(location) {
			t.Fatal("video under the new threshold was eligible")
		}
		setBehaviorPref(t, m, config.KeyAutoSearchThreshold, 1)
		subPath := filepath.Join(t.TempDir(), "Feature.srt")
		if err := os.WriteFile(subPath, []byte("1\n00:00:00,000 --> 00:00:02,000\nHello\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := c.LoadExternalSubtitle(subPath); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.SID > 0 && len(s.SubTracks) > 0 })
		if c.CanAutoSearchSubtitles(location) {
			t.Fatal("video with an existing subtitle was eligible")
		}
		setBehaviorPref(t, m, config.KeyAutoSearchThreshold, 2)
		if c.OpenURLs([]string{location}) != 1 {
			t.Fatal("reopen remote clip")
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.ThumbnailsProgress == 1 && s.ThumbnailCount > 0 })
	})
}

func TestUserChoosesSliderSeekAndScreenshotTimeFormat(t *testing.T) {
	t.Run("user follows the global exact seek preference only when selected", func(t *testing.T) {
		// Given keyframe scrubbing, When the user links it to Exact, Then scrubbing uses exact seek.
		cfg, _ := config.OpenStore("")
		if err := cfg.Set(config.KeyUseExactSeek, config.SeekOptionExact); err != nil {
			t.Fatal(err)
		}
		if sliderUsesExactSeek(cfg) {
			t.Fatal("unlinked slider used exact seek")
		}
		if err := cfg.Set(config.KeyFollowGlobalSeekTypeWhenAdjustSlider, true); err != nil {
			t.Fatal(err)
		}
		if !sliderUsesExactSeek(cfg) {
			t.Fatal("linked slider ignored exact seek")
		}
		if err := cfg.Set(config.KeyUseExactSeek, config.SeekOptionRelative); err != nil {
			t.Fatal(err)
		}
		if sliderUsesExactSeek(cfg) {
			t.Fatal("linked slider ignored keyframe seek")
		}
	})
	t.Run("user includes playback time, capture time and a literal percent in the filename", func(t *testing.T) {
		// Given a fixed capture time, When the user expands a filename, Then the tokens and unsafe separators are handled.
		now := time.Date(2026, 12, 20, 1, 2, 3, 0, time.UTC)
		if got := screenshotName("", "Clip.mp4", 3663, 1, now); got != "beeplayer.org-Clip-0001" {
			t.Fatalf("default screenshot name = %q", got)
		}
		if got := screenshotName("...", "Clip.mp4", 3663, 1, now); got != "beeplayer.org-screenshot" {
			t.Fatalf("fallback screenshot name = %q", got)
		}
		if got := screenshotName("../%F-%P-%t-%%", "Clip.mp4", 3663, 1, now); got != "_Clip-01-01-03-2026-12-20_01-02-03-%" {
			t.Fatalf("screenshot name = %q", got)
		}
	})
}

func TestUserSkipsVideoWhileOnlineSubtitleSearchIsRunning(t *testing.T) {
	t.Run("user opens another file before the first search finishes", func(t *testing.T) {
		// Given an eligible video and a provider with an in-flight HTTP search.
		m := behaviorTestManager(t)
		clip := behaviorTestClip(t, filepath.Join(t.TempDir(), "Long.mp4"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=1:d=3", "-c:v", "mpeg4")
		next := behaviorTestClip(t, filepath.Join(t.TempDir(), "Audio.wav"), "-f", "lavfi", "-i", "sine=d=2")
		searching := make(chan struct{})
		canceled := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.PostFormValue("q") != "Long" {
				http.Error(w, "unexpected subtitle query", http.StatusBadRequest)
				return
			}
			// Fully consume the body so the HTTP server observes a disconnected client.
			close(searching)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(12 * time.Second):
			}
		}))
		defer srv.Close()
		m.Deps.Subtitles = subtitle.NewRegistry(subtitle.NewAssrtProvider(srv.URL, "test-token", srv.Client()))
		m.Deps.OnAutomaticSubtitles = func(context.Context, *Core, string, []subtitle.Candidate) {
			t.Error("the canceled search presented results")
		}
		setBehaviorPref(t, m, config.KeyAutoSearchOnlineSub, true)
		setBehaviorPref(t, m, config.KeyAutoSearchThreshold, 0)
		setBehaviorPref(t, m, config.KeyOnlineSubProvider, subtitle.AssrtID)
		c := m.NewPlayerCoreWithOptions(map[string]string{"pause": "yes", "ao": "null", "hwdec": "no"})
		if c.OpenURLs([]string{clip}) != 1 {
			t.Fatal("open first clip")
		}
		select {
		case <-searching:
		case <-time.After(8 * time.Second):
			t.Fatal("first subtitle search did not begin")
		}
		// When the user opens an audio file, then the old provider request is canceled.
		if c.OpenURLs([]string{next}) != 1 {
			t.Fatal("open next clip")
		}
		select {
		case <-canceled:
		case <-time.After(8 * time.Second):
			t.Fatal("subtitle search leaked past the file switch")
		}
	})
}

func TestUserEntersMusicModeForAudioWithCoverArt(t *testing.T) {
	t.Run("user opens an audio track containing attached cover art", func(t *testing.T) {
		// Given a tagged MP3 with an embedded image and a normal video.
		m := behaviorTestManager(t)
		dir := t.TempDir()
		cover := behaviorTestClip(t, filepath.Join(dir, "cover.png"), "-f", "lavfi", "-i", "color=blue:s=64x64", "-frames:v", "1")
		audio := behaviorTestClip(t, filepath.Join(dir, "Audio.mp3"), "-f", "lavfi", "-i", "sine=d=2", "-i", cover,
			"-map", "0:a", "-map", "1:v", "-c:a", "libmp3lame", "-c:v", "copy", "-disposition:v", "attached_pic")
		if err := os.Remove(cover); err != nil {
			t.Fatal(err)
		}
		video := behaviorTestClip(t, filepath.Join(dir, "Video.mp4"), "-f", "lavfi", "-i", "testsrc2=s=64x36:r=2:d=2", "-c:v", "mpeg4")
		setBehaviorPref(t, m, config.KeyAutoSwitchToMusicMode, true)
		setBehaviorPref(t, m, config.KeyPlaylistAutoAdd, false)
		requested := make(chan string, 2)
		m.Deps.OnAudioLoaded = func(_ *Core, location string) { requested <- location }
		c := m.NewPlayerCoreWithOptions(map[string]string{"pause": "yes", "ao": "null", "hwdec": "no"})
		// When playing the audio file, then the cover art does not prevent Music Mode.
		if c.OpenURLs([]string{audio}) != 1 {
			t.Fatal("open audio with cover")
		}
		select {
		case got := <-requested:
			snap := c.Info.Snapshot()
			if got != audio || len(snap.VideoTracks) != 1 || !snap.VideoTracks[0].AlbumArt {
				t.Fatalf("music request = %q, tracks = %+v", got, snap.VideoTracks)
			}
		case <-time.After(8 * time.Second):
			t.Fatalf("cover art prevented the Music Mode request: %+v", c.Info.Snapshot().VideoTracks)
		}
		// Then a real video loads as video and does not request Music Mode.
		if c.OpenURLs([]string{video}) != 1 {
			t.Fatal("open video")
		}
		waitBehavior(t, c, func(s Snapshot) bool { return s.CurrentURL == video && s.LastOSD.Text == "Video.mp4" })
		if c.Info.Snapshot().IsAudioOnly != model.MediaNotAudio {
			t.Fatal("video was classified as audio")
		}
		select {
		case got := <-requested:
			t.Fatalf("video requested Music Mode: %q", got)
		default:
		}
	})
}
