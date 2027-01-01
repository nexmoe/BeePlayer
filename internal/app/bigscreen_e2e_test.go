package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/tvcontrol"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// surface: desktop launch, View menu and single-window TV routes.
func TestBigScreenLaunch(t *testing.T) {
	for _, flag := range []string{"--tv", "--big-screen"} {
		t.Run("user launches a movie with "+flag, func(t *testing.T) {
			// Given a relative movie path and a separate raw mpv option.
			dir := t.TempDir()
			// When the user selects Big Screen at launch.
			req, err := parseArguments([]string{flag, "movie.mp4", "--", "--tv"}, dir, false)
			// Then only the movie and the explicit raw option reach playback.
			if err != nil || !req.BigScreen || len(req.Files) != 1 || req.Files[0] != filepath.Join(dir, "movie.mp4") || req.MPVOptions["tv"] != "yes" {
				t.Fatalf("request = %+v, error = %v", req, err)
			}
		})
	}
}

func TestBigScreenDesktop(t *testing.T) {
	// MyGo's simulated desktop is process-global. Isolate it as in TestStorageDesktop.
	const child = storageDesktopTest
	if os.Getenv(child) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestBigScreenDesktop$", "-test.v")
		home := t.TempDir()
		cmd.Env = append(os.Environ(), child+"=1", "APPDATA="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("desktop: %v\n%s", err, out)
		}
		return
	}
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.Secrets = config.NewMemorySecretsStore()
	setStoragePreference(t, a.Config, config.KeyDownloadDir, t.TempDir())
	t.Cleanup(func() { mygo.RunOnMain(func() { _ = a.Shutdown() }) })
	mygo.RunOnMain(func() { a.initializeWindows("test", "test") })
	t.Run("user switches to TV from View and returns to a windowed desktop", func(t *testing.T) {
		// Given the desktop shortcut before a movie has opened.
		item := a.Menu.BuildAppMenu().ItemByID("view.bigScreenMode")
		if item == nil || item.Label != i18n.T("menu.bigScreenMode") || item.Accelerator != "CmdOrCtrl+Shift+T" || item.Click == nil {
			t.Fatalf("missing View shortcut: %+v", item)
		}
		// When the user activates it.
		mygo.RunOnMain(func() { item.Click(item, nil) })
		// Then the library fills the only window until the user exits.
		w := a.WelcomeWindow.Window()
		if w == nil || !w.IsFullScreen() || len(apptest.Windows()) != 1 || !platform.IsBigScreen() || !platform.IsSingleWindow() || platform.DeviceForm(1280, 720) != platform.FormTV {
			t.Fatal("expected one fullscreen TV library")
		}
		item = a.Menu.CurrentMenu().ItemByID("view.bigScreenMode")
		if item.Label != i18n.T("menu.exitBigScreenMode") {
			t.Fatal(item.Label)
		}
		mygo.RunOnMain(func() { item.Click(item, nil) })
		if w.IsFullScreen() || platform.IsBigScreen() || platform.IsSingleWindow() || platform.DeviceForm(1280, 720) != platform.FormDesktop {
			t.Fatal("did not restore windowed desktop")
		}
	})
	t.Run("user opens every auxiliary tool without leaving the TV library", func(t *testing.T) {
		// Given a library that was already fullscreen before the user entered TV mode.
		w := a.WelcomeWindow
		setStoragePreference(t, a.Config, config.KeyTVLowEndNoGlass, true)
		mygo.RunOnMain(func() {
			w.Window().SetFullScreen(true)
			w.OnToggleBigScreen()
			a.SetBigScreenMode(true)
		})
		waitForTVUI(t, "reduced glass", w.ReducedGlass)
		for _, tool := range []struct {
			name       string
			open       func()
			standalone func() bool
		}{
			{"subtitles", func() { a.showSubtitleCandidates(nil, nil) }, func() bool { return a.SubChooseWindow.IsOpen() }},
			{"video filters", a.Actions.OpenVideoFilterWindow, func() bool { return a.VideoFilterWindow.IsOpen() }},
			{"audio filters", a.Actions.OpenAudioFilterWindow, func() bool { return a.AudioFilterWindow.IsOpen() }},
			{"inspector", a.Actions.OpenInspectorWindow, func() bool { return a.InspectorWindow.IsOpen() }},
			{"logs", a.Actions.OpenLogWindow, func() bool { return a.LogWindow.IsOpen() }},
			{"guide", a.Actions.OpenGuideWindow, func() bool { return a.GuideWindow.IsOpen() }},
		} {
			// When opening a tool and pressing Back.
			mygo.RunOnMain(tool.open)
			waitForTVUI(t, tool.name, w.HasAuxSheet)
			// Then only the sheet opens and Back returns to browsing.
			if tool.standalone() || len(apptest.Windows()) != 1 || a.Players.Active() != nil {
				t.Fatalf("%s created a window or empty player", tool.name)
			}
			a.handleMobileKey(mobilebridge.KeyEvent{Name: "KEYCODE_BUTTON_B", Down: true})
			a.handleMobileKey(mobilebridge.KeyEvent{Name: "KEYCODE_BUTTON_B"})
			waitForTVUI(t, "Back from "+tool.name, func() bool { return !w.HasAuxSheet() })
		}
		mygo.RunOnMain(a.SettingsWindow.OnExitBigScreen)
		waitForTVUI(t, "desktop glass", func() bool { return !w.ReducedGlass() })
		if platform.IsSingleWindow() || !w.Window().IsFullScreen() {
			t.Fatal("Settings lost the previous fullscreen state")
		}
	})
	t.Run("user keeps the same playing movie when switching windows", func(t *testing.T) {
		// Given an existing standalone desktop player.
		var s *PlayerSession
		mygo.RunOnMain(func() {
			s = a.session(a.Players.NewPlayerCore())
			s.Core.Info.Update(func(p *player.Snapshot) { p.State = model.StatePlaying; p.Position = 42 })
		})
		old := s.Main.Window()
		if old == nil || !old.IsVisible() {
			t.Fatal("no desktop player")
		}
		// When entering Big Screen and then toggling back.
		mygo.RunOnMain(func() { a.SetBigScreenMode(true) })
		waitForTVUI(t, "fullscreen embedded route", a.WelcomeWindow.IsPlayerFullScreen)
		if old.IsVisible() || s.Main.Window() != a.WelcomeWindow.Window() {
			t.Fatal("player did not move to Welcome")
		}
		mygo.RunOnMain(a.ToggleBigScreenMode)
		// Then the original surface and position are restored.
		waitForTVUI(t, "restored player", func() bool { return !s.Main.IsEmbedded() && !a.WelcomeWindow.HasActivePlayer() && old.IsVisible() })
		if s.Main.Window() != old || a.Players.Active() != s.Core || s.Core.Info.Snapshot().Position != 42 {
			t.Fatal("lost desktop session")
		}
		mygo.RunOnMain(a.Actions.OpenGuideWindow)
		if !a.GuideWindow.IsOpen() {
			t.Fatal("desktop guide did not open separately")
		}
	})
	t.Run("user keeps a movie started in Big Screen when a previous movie closes", func(t *testing.T) {
		// Given a desktop movie moved into Welcome and a new embedded movie.
		var previous, current *PlayerSession
		mygo.RunOnMain(func() {
			previous = a.session(a.Players.NewPlayerCore())
			previous.Core.Info.SetState(model.StatePlaying)
			a.SetBigScreenMode(true)
			current = a.session(a.Players.NewPlayerCore())
			current.Core.Info.SetState(model.StatePlaying)
			a.Players.Deps.OnPlaybackClose(previous.Core)
		})
		waitForTVUI(t, "second embedded movie", func() bool {
			return previous.Core.Info.State() == model.StateShutDown && a.WelcomeWindow.IsPlayerFullScreen() && a.activeSession() == current
		})
		// When the user returns to the desktop.
		mygo.RunOnMain(func() { a.SetBigScreenMode(false) })
		// Then a standalone window presents the same session for the first time.
		waitForTVUI(t, "first desktop window", func() bool {
			win := current.Main.Window()
			return !current.Main.IsEmbedded() && win != nil && win.IsVisible() && win != a.WelcomeWindow.Window()
		})
	})
}

func waitForTVUI(t *testing.T, state string, ready func() bool) {
	t.Helper()
	if !awaitPluginCondition(5*time.Second, func() bool {
		var ok bool
		mygo.RunOnMain(func() { ok = ready() })
		return ok
	}) {
		t.Fatalf("timed out waiting for %s", state)
	}
}

func TestBigScreenInput(t *testing.T) {
	t.Run("user browses with a gamepad and then controls the playing movie with a remote", func(t *testing.T) {
		// Given a TV launched without media and a gamepad.
		a := newV2App(t, t.TempDir())
		a.initializeHistoryWindows("test")
		req, err := parseArguments([]string{"--big-screen"}, t.TempDir(), false)
		checkPluginE2E(t, err)
		_, err = a.openRequest(req)
		checkPluginE2E(t, err)
		w := a.WelcomeWindow
		// When pressing the right shoulder button on a controller.
		m := a.gamepadManager
		tap := func() {
			for _, down := range []bool{true, false} {
				m.InjectEvent(gamepad.Event{Action: gamepad.ActionNextTab, Device: gamepad.DeviceXbox, Pressed: down})
			}
		}
		tap()
		// Then the next tab opens once and the glyphs follow the controller.
		if w.CurrentNav() != welcome.NavAllMedia || w.InputDevice() != gamepad.DeviceXbox {
			t.Fatalf("nav=%s glyphs=%v", w.CurrentNav(), w.InputDevice())
		}
		a.SetBigScreenMode(false)
		tap()
		if w.CurrentNav() != welcome.NavAllMedia {
			t.Fatal("controller still active after exit")
		}
		a.SetBigScreenMode(true)
		for _, down := range []bool{true, false} {
			a.handleMobileKey(mobilebridge.KeyEvent{Code: 103, Down: down})
		}
		if w.CurrentNav() != welcome.NavSources || w.InputDevice() != gamepad.DeviceGeneric {
			t.Fatalf("nav=%s device=%v", w.CurrentNav(), w.InputDevice())
		}
		s := a.session(a.Players.NewPlayerCore())
		s.Core.Info.SetState(model.StatePlaying)
		a.presentPlayer(s)
		a.handleMobileKey(mobilebridge.KeyEvent{Name: "KEYCODE_BACK", Down: true})
		if s.Main.InputDevice() != gamepad.DeviceRemote || w.InputDevice() != gamepad.DeviceRemote || s.Main.BackGuardToast() == "" || !w.IsPlayerFullScreen() {
			t.Fatal("remote did not reach the playing movie's Back guard")
		}
		a.handleMobileKey(mobilebridge.KeyEvent{Name: "KEYCODE_BACK"})
		checkPluginE2E(t, a.Config.Set(config.KeyTVBackDoublePressExit, false))
		a.handleMobileKey(mobilebridge.KeyEvent{Name: "KEYCODE_BACK", Down: true})
		if w.HasActivePlayer() {
			t.Fatal("single Back did not close the player")
		}
	})
	t.Run("user can use Android TV keys and gamepad buttons by name or code", func(t *testing.T) {
		// Given the remote and gamepad codes delivered by the Android plugin.
		for _, k := range []struct {
			name   string
			code   int
			action gamepad.Action
		}{
			{"MEDIA_PLAY_PAUSE", 85, gamepad.ActionPlayPause}, {"MEDIA_FAST_FORWARD", 90, gamepad.ActionSeekForward}, {"MEDIA_REWIND", 89, gamepad.ActionSeekBack},
			{"CAPTIONS", 175, gamepad.ActionSubtitle}, {"MENU", 82, gamepad.ActionMenu}, {"INFO", 165, gamepad.ActionMenu},
			{"BUTTON_A", 96, gamepad.ActionConfirm}, {"BUTTON_B", 97, gamepad.ActionBack}, {"BUTTON_X", 99, gamepad.ActionSubtitle}, {"BUTTON_Y", 100, gamepad.ActionAudio},
			{"BUTTON_L1", 102, gamepad.ActionPrevTab}, {"BUTTON_R1", 103, gamepad.ActionNextTab}, {"BUTTON_L2", 104, gamepad.ActionSeekBack}, {"BUTTON_R2", 105, gamepad.ActionSeekForward},
			{"BUTTON_START", 108, gamepad.ActionMenu}, {"DPAD_UP", 19, gamepad.ActionUp}, {"DPAD_DOWN", 20, gamepad.ActionDown}, {"DPAD_LEFT", 21, gamepad.ActionLeft}, {"DPAD_RIGHT", 22, gamepad.ActionRight}, {"DPAD_CENTER", 23, gamepad.ActionConfirm},
		} {
			// When the host sends a named press and a numeric release.
			press, ok := androidGamepadEvent(mobilebridge.KeyEvent{Name: "KEYCODE_" + k.name, DeviceID: 7, Down: true})
			release, up := androidGamepadEvent(mobilebridge.KeyEvent{Code: k.code, DeviceID: 7})
			// Then the manager receives matching edges for the expected action.
			if !ok || !up || !press.Pressed || release.Pressed || press.Action != k.action || release.Action != k.action || press.ControllerName != release.ControllerName {
				t.Fatalf("%s: %+v, %+v", k.name, press, release)
			}
		}
		if _, ok := androidGamepadEvent(mobilebridge.KeyEvent{Name: "KEYCODE_VOLUME_UP", Down: true}); ok {
			t.Fatal("claimed system volume")
		}
	})
}

func TestBigScreenPlayback(t *testing.T) {
	t.Run("user launches a 24 fps movie and playback waits for the TV", func(t *testing.T) {
		// Given ten seconds of planar 4:2:0 video and the real libmpv decoder.
		a := newV2App(t, t.TempDir())
		configureV2Player(t, a)
		dir := t.TempDir()
		header := []byte("YUV4MPEG2 W16 H16 F24:1 Ip A1:1 C420jpeg\n")
		frame := append([]byte("FRAME\n"), make([]byte, 16*16*3/2)...)
		checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "movie.y4m"), append(header, bytes.Repeat(frame, 240)...), 0600))
		checkPluginE2E(t, a.Config.Set(config.KeyHDMIHandshakeDelayMS, 1500))
		expire := make(chan func(), 1)
		a.bigScreen.playback.after = func(d time.Duration, fn func()) func() {
			if d != 1500*time.Millisecond {
				t.Errorf("delay = %s", d)
			}
			select {
			case expire <- fn:
			default:
				t.Error("unexpected second HDMI handshake")
			}
			return func() {}
		}
		// When opening the file through the TV launch path.
		req, err := parseArguments([]string{"--tv", "movie.y4m"}, dir, false)
		checkPluginE2E(t, err)
		_, err = a.openRequest(req)
		checkPluginE2E(t, err)
		c := a.Players.Active()
		// Then the source rate triggers a pause, and the clock releases it.
		waitForPlayback(t, c, func(s player.Snapshot) bool { return s.FPS == 24 && s.State == model.StatePaused })
		select {
		case resume := <-expire:
			resume()
		case <-time.After(time.Second):
			t.Fatal("no HDMI delay scheduled")
		}
		waitForPlayback(t, c, func(s player.Snapshot) bool { return s.State == model.StatePlaying && s.Position > 0 })
	})
	t.Run("user hears the opening after an HDMI change and interruptions respect manual pauses", func(t *testing.T) {
		// Given a player and a controlled clock for the HDMI switch.
		a := newV2App(t, t.TempDir())
		a.Players.Deps.NewMPV = newReviewDecoder
		c := a.Players.NewPlayerCore()
		checkPluginE2E(t, c.Start())
		checkPluginE2E(t, c.Play())
		a.SetBigScreenMode(true)
		if a.Config.Int(config.KeyHDMIHandshakeDelayMS) != 0 || !a.Config.Bool(config.KeyTVBackDoublePressExit) || a.Config.Bool(config.KeyTVLowEndNoGlass) {
			t.Fatal("unexpected TV defaults")
		}
		var delay time.Duration
		var expire func()
		a.bigScreen.playback.after = func(d time.Duration, fn func()) func() { delay, expire = d, fn; return func() { expire = nil } }
		wantPaused := func(paused bool) {
			t.Helper()
			got, err := c.MPV.GetFlag("pause")
			if err != nil || got != paused {
				t.Fatalf("paused=%t error=%v, want %t", got, err, paused)
			}
		}
		// When a video starts with a new frame rate.
		checkPluginE2E(t, a.Config.Set(config.KeyHDMIHandshakeDelayMS, 1800))
		c.Info.Update(func(p *player.Snapshot) { p.PlaybackGeneration++; p.State = model.StatePlaying; p.FPS = 24 })
		// Then the movie waits for HDMI. Repeated telemetry does not restart the pause.
		wantPaused(true)
		if delay != 1800*time.Millisecond || expire == nil {
			t.Fatalf("handshake duration %s", delay)
		}
		c.Info.SetState(model.StatePaused)
		expire()
		wantPaused(false)
		c.Info.SetState(model.StatePlaying)
		wantPaused(false)
		checkPluginE2E(t, a.Config.Set(config.KeyHDMIHandshakeDelayMS, 7200))
		c.Info.Update(func(p *player.Snapshot) { p.VideoHDR = true })
		wantPaused(true)
		if delay != 5*time.Second {
			t.Fatalf("unbounded HDMI wait: %v", delay)
		}
		c.Info.SetState(model.StatePaused)
		a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "interruption_began"})
		expire()
		wantPaused(true)
		a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "interruption_ended", MayResume: true})
		wantPaused(false)
		c.Info.SetState(model.StatePlaying)
		for _, reason := range []string{"interruption_began", "focusInterrupted", "interruptionBegan"} {
			a.handleMobileAudio(mobilebridge.AudioEvent{Reason: reason})
			wantPaused(true)
			c.Info.SetState(model.StatePaused)
			a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "focusGained", MayResume: true})
			wantPaused(false)
			c.Info.SetState(model.StatePlaying)
		}
		for _, reason := range []string{"becoming_noisy", "unplugged", "focus_loss", "focusLost"} {
			a.handleMobileAudio(mobilebridge.AudioEvent{Reason: reason})
			wantPaused(true)
			c.Info.SetState(model.StatePaused)
			a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "focusGained", MayResume: true})
			wantPaused(true)
			checkPluginE2E(t, c.Play())
			c.Info.SetState(model.StatePlaying)
		}
		checkPluginE2E(t, c.Pause())
		c.Info.SetState(model.StatePaused)
		a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "interruption_began"})
		a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "interruptionEnded", MayResume: true})
		wantPaused(true)
		checkPluginE2E(t, c.Play())
		c.Info.Update(func(p *player.Snapshot) { p.State = model.StatePlaying; p.FPS = 30 })
		wantPaused(true)
		stale := expire
		c.Info.Update(func(p *player.Snapshot) { p.PlaybackGeneration++; p.State = model.StatePaused })
		stale()
		wantPaused(true)
		// Exiting TV mode releases its own hold and cancels the pending timer.
		checkPluginE2E(t, c.Play())
		c.Info.Update(func(p *player.Snapshot) { p.State = model.StatePlaying; p.FPS = 60 })
		wantPaused(true)
		c.Info.SetState(model.StatePaused)
		stale = expire
		a.SetBigScreenMode(false)
		wantPaused(false)
		checkPluginE2E(t, c.Pause())
		stale()
		wantPaused(true)
		if expire != nil || a.bigScreen.stopInput != nil {
			t.Fatal("TV controls or timer survived exit")
		}
	})
}

func TestBigScreenPairing(t *testing.T) {
	t.Run("user adds sources from the phone without persisting credentials in library settings", func(t *testing.T) {
		// Given local provider endpoints and a fresh library.
		a := newV2App(t, t.TempDir())
		const secret = "phone-credential"
		mux := http.NewServeMux()
		mux.HandleFunc("POST /Users/AuthenticateByName", func(w http.ResponseWriter, r *http.Request) {
			var login struct{ Username, Pw string }
			if json.NewDecoder(r.Body).Decode(&login) != nil || login.Username != "viewer" || login.Pw != "sign-in" {
				http.Error(w, "invalid credentials", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"User": map[string]string{"Id": "viewer-id"}, "AccessToken": secret})
		})
		server := httptest.NewServer(mux)
		defer server.Close()
		for _, protocol := range []tvcontrol.SourceProtocol{tvcontrol.SourceSMB, tvcontrol.SourceS3, tvcontrol.SourceWebDAV, tvcontrol.SourcePlex, tvcontrol.SourceEmby, tvcontrol.SourceJellyfin} {
			src := tvcontrol.MediaSource{Protocol: protocol, URL: server.URL, Username: "viewer", Password: secret, Token: secret, Region: "us-east-1", Bucket: "movies"}
			switch protocol {
			case tvcontrol.SourceSMB:
				src.URL = "smb://127.0.0.1:1/movies/episodes"
			case tvcontrol.SourceJellyfin:
				src.Token, src.Password = "", "sign-in"
			}
			// When submitting the phone form to the app.
			checkPluginE2E(t, a.lanPairCallbacks().AddSource(t.Context(), src))
		}
		// Then all six sources are registered, with their secrets stored separately.
		rows, err := a.LibraryDB.ListSources(t.Context())
		checkPluginE2E(t, err)
		got := map[string]bool{}
		for _, row := range rows {
			if row.Name != "127.0.0.1" {
				continue
			}
			if strings.Contains(row.ConfigJSON, secret) || row.SecretRef == "" {
				t.Fatalf("unprotected %s credentials", row.Kind)
			}
			data, err := a.Secrets.Get(row.SecretRef)
			if err != nil || !bytes.Contains(data, []byte(secret)) {
				t.Fatalf("missing %s credential", row.Kind)
			}
			if row.Kind == "smb" {
				cfg, err := sourceSettings(row)
				if err != nil || cfg.Share != "movies" || cfg.ExportPath != "episodes" || cfg.Port != "1" {
					t.Fatalf("lost SMB share or path: %+v, %v", cfg, err)
				}
			}
			got[row.Kind] = true
		}
		if len(got) != 6 {
			t.Fatalf("registered protocols: %v", got)
		}
	})
	t.Run("user cannot open local files or store credentials in a source URL via pairing", func(t *testing.T) {
		// Given a phone paired with an idle player.
		a := newV2App(t, t.TempDir())
		cb := a.lanPairCallbacks()
		// When a link is local or asks the desktop to handle a deep link.
		for _, raw := range []string{"file:///tmp/movie.mkv", "beeplayer://open?url=file:///tmp/movie", "missing-host"} {
			if err := cb.Cast(t.Context(), raw); err == nil {
				t.Fatalf("accepted %s", raw)
			}
		}
		// Then no player opens and credentials cannot enter the source URL.
		err := cb.AddSource(t.Context(), tvcontrol.MediaSource{Protocol: tvcontrol.SourceWebDAV, URL: "https://viewer:pass@example.org/dav"})
		if err == nil || a.Players.Active() != nil {
			t.Fatal("invalid pairing request reached a player or the library")
		}
	})
	t.Run("user casts audio and downloads redacted diagnostics through the QR session", func(t *testing.T) {
		// Given a paired phone, a local audio stream and the real libmpv backend.
		a := newV2App(t, t.TempDir())
		configureV2Player(t, a)
		log := logger.Default()
		defer log.SetEnabled(log.Enabled())
		defer log.SetLevel(log.Level())
		checkPluginE2E(t, a.Config.Set(config.KeyEnableLogging, true))
		checkPluginE2E(t, a.Config.Set(config.KeyLogLevel, int(logger.LevelWarning)))
		a.initializeHistoryWindows("test")
		w := a.WelcomeWindow
		info, err := w.OpenLANPairModal()
		defer w.CloseLANPairModal()
		if err != nil {
			t.Skipf("LAN unavailable: %v", err)
		}
		u, err := url.Parse(info.URL)
		checkPluginE2E(t, err)
		u.Host = "127.0.0.1:" + u.Port()
		client := &http.Client{Timeout: 10 * time.Second}
		stream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "demo.wav", time.Time{}, bytes.NewReader(pluginE2EWave()))
		}))
		defer stream.Close()
		// When the phone adds a source, sends the playback URL and requests the log.
		post := func(endpoint string, form url.Values) {
			t.Helper()
			resp, err := client.PostForm(u.String()+endpoint, form)
			checkPluginE2E(t, err)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s: %s", endpoint, resp.Status)
			}
		}
		post("source", url.Values{"protocol": {"webdav"}, "name": {"TV library"}, "url": {stream.URL + "/dav"}})
		addr := stream.URL + "/demo.wav"
		post("cast", url.Values{"url": {addr}})
		// Then libmpv plays that stream and the paired download contains a redacted log.
		c := a.Players.Active()
		waitForPlayback(t, c, func(p player.Snapshot) bool { return p.CurrentURL == addr && p.Position > 0 })
		a.watchTVPlayback()
		a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "interruptionBegan", Pause: true})
		waitForPlayback(t, c, func(p player.Snapshot) bool { return p.State == model.StatePaused })
		a.handleMobileAudio(mobilebridge.AudioEvent{Reason: "interruptionEnded", MayResume: true})
		waitForPlayback(t, c, func(p player.Snapshot) bool { return p.State == model.StatePlaying })
		log.Log(logger.General, logger.LevelWarning, "pair-diagnostic token=secret-for-test")
		resp, err := client.Get(u.String() + "logs")
		checkPluginE2E(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		checkPluginE2E(t, err)
		if resp.StatusCode != http.StatusOK || !bytes.Contains(data, []byte("pair-diagnostic")) || bytes.Contains(data, []byte("secret-for-test")) {
			t.Fatalf("unexpected log download: %s", resp.Status)
		}
	})
}
