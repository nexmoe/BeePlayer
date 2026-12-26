package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func TestHDRSubtitlePreferencesAreOptional(t *testing.T) {
	cfg := preferenceTestStore(t)
	setTestPreference(t, cfg, config.KeySubHdrPeak, 180.0)
	setTestPreference(t, cfg, config.KeyImageSubsHdrPeak, 220.0)
	core := NewCore(1, CoreDeps{Config: cfg})
	options, optional := map[string]string{}, map[string]string{}
	if err := core.prepareMPVPreferences(options, optional); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"sub-hdr-peak": "180", "image-subs-hdr-peak": "220"} {
		if got := optional[name]; got != want {
			t.Errorf("optional %s = %q, want %q", name, got, want)
		}
		if _, ok := options[name]; ok {
			t.Errorf("%s must not be required by older libmpv builds", name)
		}
	}
}

func TestBitmapSubtitlePositionProtection(t *testing.T) {
	cfg := preferenceTestStore(t)
	setTestPreference(t, cfg, config.KeySubPos, 75.0)
	setTestPreference(t, cfg, config.KeyProtectBitmapSubPos, true)
	c := NewCore(1, CoreDeps{Config: cfg})
	p := &playerMPVPreferences{core: c, cfg: cfg}
	c.Info.Update(func(s *Snapshot) {
		s.SID = 1
		s.SubTracks = []model.Track{{ID: 1, Codec: "hdmv_pgs_subtitle"}, {ID: 2, Codec: "ass"}}
	})
	if got := p.values()["sub-pos"]; got != "100" {
		t.Fatalf("bitmap position = %q", got)
	}
	c.Info.Update(func(s *Snapshot) { s.SID = 2 })
	if got := p.values()["sub-pos"]; got != "75" {
		t.Fatalf("text position = %q", got)
	}
	setTestPreference(t, cfg, config.KeyProtectBitmapSubPos, false)
	c.Info.Update(func(s *Snapshot) { s.SID = 1 })
	if got := p.values()["sub-pos"]; got != "75" {
		t.Fatalf("unprotected position = %q", got)
	}
}

func TestDefaultMPVPreferencesRenderLocalVideoOffscreen(t *testing.T) {
	lib, err := mpv.LoadLibrary()
	if err != nil {
		if os.Getenv("BEEPLAYER_MPV_LIB") != "" {
			t.Fatal(err)
		}
		t.Skipf("libmpv unavailable: %v", err)
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	clip := filepath.Join(t.TempDir(), "colors.mp4")
	const colors = "color=c=red:s=160x90:r=30:d=3,drawbox=y=45:w=160:h=45:color=blue:t=fill"
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", colors, "-c:v", "libx264", "-pix_fmt", "yuv420p", clip)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("encode H.264 fixture: %v: %s", err, out)
	}

	core := NewCore(1, CoreDeps{
		MPV: mpv.NewNativeController(lib), Config: preferenceTestStore(t),
		PreInitOptions: map[string]string{"ao": "null", "force-window": "no"},
	})
	t.Cleanup(core.Shutdown)
	if err := core.AttachRender(); err != nil {
		t.Fatal(err)
	}
	view := core.VideoPlayer()
	t.Cleanup(view.Close)
	tester := ui.NewTester(func() {
		ui.Video(view).Fit(ui.FillBox).Style(style.Width(160), style.Height(90))
	}, 160, 90)
	t.Cleanup(tester.Close)
	if core.OpenURLs([]string{clip}) != 1 {
		t.Fatal("could not open local video")
	}

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		tester.Frame()
		img := tester.Image()
		top, bottom := img.RGBAAt(80, 20), img.RGBAAt(80, 70)
		s := core.Info.Snapshot()
		if s.Duration >= 2.9 && s.Position > 0.1 && top.R > 200 && top.B < 30 && bottom.B > 200 && bottom.R < 30 {
			version, _ := core.MPV.GetString("mpv-version")
			hwdec, _ := core.MPV.GetString("hwdec-current")
			t.Logf("%s decoded and rendered H.264 MP4: hwdec=%s, position=%.2fs, duration=%.2fs, red=%v, blue=%v",
				version, hwdec, s.Position, s.Duration, top, bottom)
			return
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatalf("video did not play with the expected pixels: position=%.2fs, duration=%.2fs, top=%v, bottom=%v",
				s.Position, s.Duration, top, bottom)
		}
	}
}

func TestMPVPreferencesOffscreen(t *testing.T) {
	t.Run("user starts playback with saved mpv preferences and edits them live", func(t *testing.T) {
		// Given a real libmpv instance with null video and audio outputs and a saved mpv.conf.
		lib, err := mpv.LoadLibrary()
		if err != nil {
			t.Skipf("libmpv unavailable: %v", err)
		}
		cfg := preferenceTestStore(t)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "mpv.conf"), []byte("brightness=17\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		log := logger.Default()
		level, enabled := log.Level(), log.Enabled()
		t.Cleanup(func() {
			if err := log.Close(); err != nil {
				t.Error(err)
			}
			log.SetLevel(level)
			log.SetEnabled(enabled)
		})

		settings := map[config.Key]any{
			config.KeyEnableAdvancedSettings:              true,
			config.KeyUseUserDefinedConfDir:               true,
			config.KeyUserDefinedConfDir:                  dir,
			config.KeyUseMpvOsd:                           true,
			config.KeyUserOptions:                         [][]string{{"gamma", "9"}},
			config.KeyEnableLogging:                       true,
			config.KeyLogLevel:                            logger.LevelWarning,
			config.KeyAudioLanguage:                       "jpn,eng",
			config.KeySpdifAC3:                            true,
			config.KeySpdifDTS:                            true,
			config.KeySpdifDTSHD:                          true,
			config.KeySpdifEAC3:                           true,
			config.KeySpdifTRUEHD:                         true,
			config.KeyReplayGain:                          config.ReplayGainOptionAlbum,
			config.KeyGaplessAudio:                        config.GaplessAudioOptionStrong,
			config.KeyPlaylistAutoPlayNext:                false,
			config.KeyHttpProxy:                           "http://localhost:4711",
			config.KeyUserAgent:                           "BeePlayer test",
			config.KeyTransportRTSPThrough:                config.RTSPTransportationUdp,
			config.KeySubAlignX:                           config.SubAlignXRight,
			config.KeySubAlignY:                           config.SubAlignYTop,
			config.KeySubBold:                             true,
			config.KeyDisplayInLetterBox:                  false,
			config.KeySubScaleWithWindow:                  false,
			config.KeySubMarginX:                          30.0,
			config.KeySubMarginY:                          12.0,
			config.KeySubPos:                              76.0,
			config.KeySubBorderStyle:                      config.SubBorderStyleOpaqueBox,
			config.KeySubShadowColorString:                "0/1/0/1",
			config.KeySecondarySubOverrideLevel:           config.SubOverrideLevelNo,
			config.KeyReplayGainClip:                      true,
			config.KeyReplayGainFallback:                  -6,
			config.KeyReplayGainPreamp:                    4,
			config.KeyUsePhysicalResolution:               false,
			config.KeySubItalic:                           true,
			config.KeySubBlur:                             1.25,
			config.KeySubSpacing:                          2.5,
			config.KeySubBorderColorString:                "1/0/0/1",
			config.KeySubShadowSize:                       2.5,
			config.KeyIgnoreAssStyles:                     true,
			config.KeyLoadIccProfile:                      false,
			config.KeyToneMappingAlgorithm:                config.ToneMappingAlgorithmOptionHable,
			config.KeyEnableToneMappingTargetPeakOverride: true,
			config.KeyToneMappingTargetPeakOverride:       500,
			config.KeyEnableToneMappingParamOverride:      true,
			config.KeyToneMappingParamOverride:            0.7,
			config.KeyEnableInitialVolume:                 true,
			config.KeyInitialVolume:                       37,
			config.KeyAutoRepeat:                          true,
			config.KeyDefaultRepeatMode:                   config.DefaultRepeatModeFile,
		}
		for key, value := range settings {
			setTestPreference(t, cfg, key, value)
		}
		dataDir := t.TempDir()
		manager := NewManager(ManagerDeps{
			Config: cfg, YTDLP: &subtitle.YTDLPManager{DataDir: dataDir},
			NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) },
		})
		core := manager.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "force-window": "no"})
		t.Cleanup(core.Shutdown)

		// When the user starts a player.
		if err := core.Start(); err != nil {
			t.Fatal(err)
		}

		// Then mpv exposes the preferences and the custom file takes effect.
		want := map[string]string{
			"config": "yes", "config-dir": dir, "brightness": "17", "gamma": "9", "sub-border-color": "#FFFF0000", "audio-spdif": "ac3,dts,dts-hd,eac3,truehd",
			"alang": "jpn,eng", "replaygain": "album", "gapless-audio": "yes", "keep-open": "always",
			"http-proxy": "http://localhost:4711", "user-agent": "BeePlayer test", "rtsp-transport": "udp",
			"sub-align-x": "right", "sub-align-y": "top", "sub-bold": "yes", "sub-italic": "yes",
			"sub-blur": "1.250", "sub-spacing": "2.500", "sub-shadow-offset": "2.500",
			"sub-ass-override": "strip", "icc-profile-auto": "no", "tone-mapping": "hable",
			"target-peak": "500", "tone-mapping-param": "0.700", "volume": "37.000",
			"loop-file": "inf", "loop-playlist": "no", "osd-level": "1", "hidpi-window-scale": "yes",
			"sub-use-margins": "no", "sub-ass-force-margins": "no", "sub-scale-by-window": "no",
			"sub-margin-x": "30", "sub-margin-y": "12", "sub-pos": "76",
			"sub-border-style": "opaque-box", "sub-back-color": "#FF00FF00", "secondary-sub-ass-override": "no",
			"replaygain-clip": "yes", "replaygain-fallback": "-6", "replaygain-preamp": "4",
		}
		expectMPVPreferences(t, core, want)
		if log.Level() != logger.LevelWarning || !log.Enabled() {
			t.Errorf("startup logging = %v, level %v", log.Enabled(), log.Level())
		}

		log.Log(logger.General, logger.LevelDebug, "below the saved threshold")
		log.Log(logger.General, logger.LevelWarning, "recorded at the saved threshold")

		// When the user edits saved settings while the player is running.
		setTestPreference(t, cfg, config.KeyAudioLanguage, "fra")
		setTestPreference(t, cfg, config.KeyIgnoreAssStyles, false)
		setTestPreference(t, cfg, config.KeySubOverrideLevel, "force")
		setTestPreference(t, cfg, config.KeyInitialVolume, 41)
		setTestPreference(t, cfg, config.KeyLogLevel, logger.LevelError)
		setTestPreference(t, cfg, config.KeyEnableAdvancedSettings, false)
		setTestPreference(t, cfg, config.KeyEnableToneMapping, false)
		setTestPreference(t, cfg, config.KeyDefaultRepeatMode, config.DefaultRepeatModePlaylist)
		setTestPreference(t, cfg, config.KeyUsePhysicalResolution, true)
		setTestPreference(t, cfg, config.KeyAudioDevice, "unavailable/device")
		setTestPreference(t, cfg, config.KeyAudioDeviceDesc, "Unavailable device label")

		// Then the existing handle exposes the changed values as soon as Set returns.
		expectMPVPreferences(t, core, map[string]string{
			"alang": "fra", "sub-ass-override": "force", "volume": "41", "osd-level": "0", "gamma": "0",
			"loop-file": "no", "loop-playlist": "inf", "tone-mapping": "auto", "target-peak": "auto",
			"tone-mapping-param": "1", "audio-device": "auto", "hidpi-window-scale": "no",
		})
		if log.Level() != logger.LevelError || log.Enabled() {
			t.Errorf("live logging = %v, level %v", log.Enabled(), log.Level())
		}
		log.Log(logger.General, logger.LevelError, "suppressed after the live toggle")
		contents, err := os.ReadFile(filepath.Join(dataDir, "logs", "beeplayer.log"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(contents), "recorded at the saved threshold") ||
			strings.Contains(string(contents), "below the saved threshold") ||
			strings.Contains(string(contents), "suppressed after the live toggle") {
			t.Errorf("log output did not follow the saved level and live toggle: %s", contents)
		}
	})

	t.Run("user pauses the next open without changing the current transport", func(t *testing.T) {
		// Given a real player with null outputs and a running transport.
		core, cfg := offscreenPreferenceCore(t)
		setTestPreference(t, cfg, config.KeyPauseWhenOpen, true)
		if paused, err := core.MPV.GetFlag("pause"); err != nil || paused {
			t.Fatalf("preference changed the current transport: pause=%v, %v", paused, err)
		}

		// When the user opens a file, then libmpv starts the file paused.
		expectNextOpenPause(t, core, "av://lavfi:sine=frequency=440", true)

		// When the user switches off pause-on-open, the next file starts playing.
		setTestPreference(t, cfg, config.KeyPauseWhenOpen, false)
		expectNextOpenPause(t, core, "av://lavfi:sine=frequency=660", false)
	})

	t.Run("user keeps color preferences when the renderer switches HDR output", func(t *testing.T) {
		// Given the user's color preferences on a libmpv handle with null outputs.
		core, cfg := offscreenPreferenceCore(t)
		defaultParam, err := core.MPV.GetString("option-info/tone-mapping-param/default-value")
		if err != nil {
			t.Fatal(err)
		}
		setTestPreference(t, cfg, config.KeyToneMappingAlgorithm, config.ToneMappingAlgorithmOptionHable)
		setTestPreference(t, cfg, config.KeyEnableToneMappingTargetPeakOverride, true)
		setTestPreference(t, cfg, config.KeyToneMappingTargetPeakOverride, 500)
		changed := make(chan struct{}, 1)
		defer core.Subscribe(func(event string, _ ...any) {
			if event == "mpv.property-change" {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		})()

		// When the renderer switches the handle to floating-point HDR output.
		restore, err := core.MPV.ConfigureHDROutput()
		if err != nil {
			t.Fatal(err)
		}

		// Then the choices survive enabling HDR, a live edit, and restoring SDR.
		expectColor := func(peak, param string) {
			t.Helper()
			want := map[string]string{
				"icc-profile-auto": "yes", "tone-mapping": "hable", "target-peak": peak,
				"tone-mapping-param": param,
			}
			timeout := time.NewTimer(5 * time.Second)
			defer timeout.Stop()
			for {
				matches := true
				for name, expected := range want {
					got, err := core.MPV.GetString("options/" + name)
					matches = matches && err == nil && got == expected
				}
				if matches {
					return
				}
				select {
				case <-changed:
				case <-timeout.C:
					expectMPVPreferences(t, core, want)
					return
				}
			}
		}
		expectColor("500", defaultParam)
		setTestPreference(t, cfg, config.KeyToneMappingTargetPeakOverride, 600)
		setTestPreference(t, cfg, config.KeyToneMappingParamOverride, 0.7)
		setTestPreference(t, cfg, config.KeyEnableToneMappingParamOverride, true)
		param, err := core.MPV.GetString("options/tone-mapping-param")
		if err != nil {
			t.Fatal(err)
		}
		expectMPVPreferences(t, core, map[string]string{"tone-mapping-param": "0.7"})
		if err := restore(); err != nil {
			t.Fatal(err)
		}
		expectColor("600", param)
		setTestPreference(t, cfg, config.KeyToneMappingAlgorithm, config.ToneMappingAlgorithmOptionMobius)
		setTestPreference(t, cfg, config.KeyEnableToneMappingParamOverride, false)
		expectMPVPreferences(t, core, map[string]string{"tone-mapping-param": "0.3"})
		setTestPreference(t, cfg, config.KeyToneMappingAlgorithm, config.ToneMappingAlgorithmOptionGamma)
		expectMPVPreferences(t, core, map[string]string{"tone-mapping-param": "1.8"})
	})

	t.Run("user changes raw options and the yt-dlp search path while mpv runs", func(t *testing.T) {
		// Given an offscreen player and an existing executable in a custom search path.
		cfg := preferenceTestStore(t)
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}

		setTestPreference(t, cfg, config.KeyYtdlSearchPath, executable)
		setTestPreference(t, cfg, config.KeyYtdlRawOptions, "format=best")
		core := startOffscreenPreferenceCore(t, cfg, nil)
		setTestPreference(t, cfg, config.KeyUserOptions, [][]string{{"contrast", "8"}})
		expectMPVPreferences(t, core, map[string]string{"contrast": "0"})
		setTestPreference(t, cfg, config.KeyEnableAdvancedSettings, true)
		expectMPVPreferences(t, core, map[string]string{"contrast": "8"})
		setTestPreference(t, cfg, config.KeyYtdlRawOptions, "format=worst")
		setTestPreference(t, cfg, config.KeyYtdlEnabled, false)
		setTestPreference(t, cfg, config.KeyYtdlSearchPath, "")
		setTestPreference(t, cfg, config.KeyYtdlSearchPath, executable)
		if _, err := core.MPV.GetString("option-info/ytdl/type"); err == nil {
			expectMPVPreferences(t, core, map[string]string{"ytdl": "no", "ytdl-raw-options": "format=worst"})
		}
		var raw [][]string
		if _, err := core.MPV.GetString("option-info/script-opts/type"); err == nil {
			raw = [][]string{{"script-opts", "test-option=keep"}}
		}
		setTestPreference(t, cfg, config.KeyUserOptions, raw)
		expectMPVPreferences(t, core, map[string]string{"contrast": "0"})
		if len(raw) > 0 {
			node, err := core.MPV.GetNode("options/script-opts")
			options, _ := node.(map[string]any)
			path, _ := options["ytdl_hook-ytdl_path"].(string)
			if err != nil || !strings.HasPrefix(path, executable+string(os.PathListSeparator)) || options["test-option"] != "keep" {
				t.Fatalf("yt-dlp path or existing script options lost: %v (%v)", node, err)
			}
		}
	})

}

func TestGlobalMediaPreferencesOffscreen(t *testing.T) {
	settings := []struct {
		key         config.Key
		name        string
		saved, live any
		startup     string
		updated     string
	}{
		{config.KeyVideoAspect, "video-aspect-override", " 2.35 : 1 ", "4:3", "2.35", "1.333333"},
		{config.KeyVideoCrop, "video-crop", "800x600+20+10", "None", "800x600+20+10", ""},
		{config.KeyVideoRotate, "video-rotate", 180, -90, "180", "270"},
		{config.KeyVideoDeinterlace, "deinterlace", true, false, "yes", "no"},
		{config.KeyVideoContrast, "contrast", 42, -101, "42", "-100"},
		{config.KeyVideoBrightness, "brightness", -24, 101, "-24", "100"},
		{config.KeyVideoSaturation, "saturation", 63, -37, "63", "-37"},
		{config.KeyVideoGamma, "gamma", -81, 36, "-81", "36"},
		{config.KeyVideoHue, "hue", 16, -27, "16", "-27"},
		{config.KeyAudioDelay, "audio-delay", -0.25, 14.0, "-0.25", "12"},
		{config.KeySubVisible, "sub-visibility", false, true, "no", "yes"},
		{config.KeySecondSubVisible, "secondary-sub-visibility", false, true, "no", "yes"},
		{config.KeySubScale, "sub-scale", 2.5, 10.0, "2.5", "4"},
		{config.KeySubDelay, "sub-delay", 1.25, -13.0, "1.25", "-12"},
	}
	cfg := preferenceTestStore(t)
	startup, updated := make(map[string]string), make(map[string]string)
	for _, pref := range settings {
		setTestPreference(t, cfg, pref.key, pref.saved)
		startup[pref.name], updated[pref.name] = pref.startup, pref.updated
	}
	players := []*Core{startOffscreenPreferenceCore(t, cfg, nil), startOffscreenPreferenceCore(t, cfg, nil)}
	for _, core := range players {
		expectMPVPreferences(t, core, startup)
	}
	for _, pref := range settings {
		setTestPreference(t, cfg, pref.key, pref.live)
	}
	for _, core := range players {
		expectMPVPreferences(t, core, updated)
	}

	for _, aspect := range []string{"Default", "-1", "", "2:0", "NaN", "100:1"} {
		setTestPreference(t, cfg, config.KeyVideoAspect, "2.35")
		setTestPreference(t, cfg, config.KeyVideoAspect, aspect)
		expectMPVPreferences(t, players[0], map[string]string{"video-aspect-override": "-1"})
	}
	setTestPreference(t, cfg, config.KeySubScale, 0.1)
	expectMPVPreferences(t, players[0], map[string]string{"sub-scale": "0.25"})
	setTestPreference(t, cfg, config.KeySubScale, -1)
	expectMPVPreferences(t, players[0], map[string]string{"sub-scale": "1"})
}

func TestGlobalCropPresetTracksVideoSizeOffscreen(t *testing.T) {
	cfg := preferenceTestStore(t)
	setTestPreference(t, cfg, config.KeyPauseWhenOpen, true)
	setTestPreference(t, cfg, config.KeyVideoCrop, "4:3")
	core := startOffscreenPreferenceCore(t, cfg, nil)
	expectMPVPreferences(t, core, map[string]string{"video-crop": ""})

	expectNextOpenPause(t, core, "av://lavfi:color=c=red:s=160x90:r=24", true)
	waitBehavior(t, core, func(s Snapshot) bool { return s.Crop == "120x90+20+0" })
	setTestPreference(t, cfg, config.KeyVideoCrop, "5:4")
	expectMPVPreferences(t, core, map[string]string{"video-crop": "113x90+23+0"})
	expectNextOpenPause(t, core, "av://lavfi:color=c=red:s=320x160:r=24", true)
	waitBehavior(t, core, func(s Snapshot) bool { return s.Crop == "200x160+60+0" })
	setTestPreference(t, cfg, config.KeyVideoCrop, "")
	expectMPVPreferences(t, core, map[string]string{"video-crop": ""})
}

func TestGlobalMediaFiltersOffscreen(t *testing.T) {
	cfg := preferenceTestStore(t)
	setTestPreference(t, cfg, config.KeyVideoFlipHorizontal, true)
	setTestPreference(t, cfg, config.KeyVideoFlipVertical, true)
	eq := model.AudioEQ{Preset: "Rock", Gains: config.AudioEQPresets[1].Gains}
	if err := config.WriteAudioEQ(cfg, eq.Preset, eq.Gains); err != nil {
		t.Fatal(err)
	}
	core := startOffscreenPreferenceCore(t, cfg, map[string]string{
		"vf": "hflip,@user-vflip:vflip,@beeplayer-hflip:hflip",
		"af": "@user-volume:volume=0.5",
	})
	checkEQ := func(want model.AudioEQ) {
		t.Helper()
		if got := core.Info.Snapshot().AudioEQ; got != want {
			t.Errorf("AudioEQ = %+v, want %+v", got, want)
		}
	}
	startupVF := requireMPVFilters(t, core, "vf", "hflip", "@user-vflip", "@beeplayer-hflip", "@beeplayer-vflip")
	startupAF := requireMPVFilters(t, core, "af", "@user-volume", "@beeplayer-eq")
	graph := startupAF[1].Params["graph"]
	if strings.Count(graph, "equalizer=") != 10 || !strings.Contains(graph, "f=31.25:t=o:w=1:g=5") {
		t.Fatalf("startup EQ graph = %q", graph)
	}
	checkEQ(eq)

	for _, flip := range []struct {
		key config.Key
		set func(bool) error
	}{
		{config.KeyVideoFlipHorizontal, core.SetFlipHorizontal},
		{config.KeyVideoFlipVertical, core.SetFlipVertical},
	} {
		if err := flip.set(true); err != nil {
			t.Fatal(err)
		}
	}
	if got := requireMPVFilters(t, core, "vf", "hflip", "@user-vflip", "@beeplayer-hflip", "@beeplayer-vflip"); !reflect.DeepEqual(got, startupVF) {
		t.Errorf("idempotent enable changed vf: %v", got)
	}
	setTestPreference(t, cfg, config.KeyVideoFlipHorizontal, false)
	requireMPVFilters(t, core, "vf", "hflip", "@user-vflip", "@beeplayer-vflip")
	if err := core.SetFlipHorizontal(false); err != nil {
		t.Fatal(err)
	}
	setTestPreference(t, cfg, config.KeyVideoFlipVertical, false)
	if err := core.SetFlipVertical(false); err != nil {
		t.Fatal(err)
	}
	if got := requireMPVFilters(t, core, "vf", "hflip", "@user-vflip"); !reflect.DeepEqual(got, startupVF[:2]) {
		t.Errorf("disabling flips changed user filters: %v", got)
	}
	setTestPreference(t, cfg, config.KeyVideoFlipVertical, true)
	requireMPVFilters(t, core, "vf", "hflip", "@user-vflip", "@beeplayer-vflip")
	setTestPreference(t, cfg, config.KeyVideoFlipHorizontal, true)
	requireMPVFilters(t, core, "vf", "hflip", "@user-vflip", "@beeplayer-vflip", "@beeplayer-hflip")

	eq.Preset = "Custom"
	setTestPreference(t, cfg, config.KeyAudioEQPreset, eq.Preset)
	checkEQ(eq)
	if got := requireMPVFilters(t, core, "af", "@user-volume", "@beeplayer-eq"); !reflect.DeepEqual(got, startupAF) {
		t.Errorf("renaming the preset changed af: %v", got)
	}

	eq.Gains[9] = -6.25
	setTestPreference(t, cfg, config.KeyAudioEQGains, eq.Gains)
	checkEQ(eq)
	liveAF := requireMPVFilters(t, core, "af", "@user-volume", "@beeplayer-eq")
	if !strings.Contains(liveAF[1].Params["graph"], "f=16000:t=o:w=1:g=-6.25") {
		t.Errorf("live EQ graph = %q", liveAF[1].Params["graph"])
	}
	if err := config.WriteAudioEQ(cfg, "Flat", [10]float64{}); err != nil {
		t.Fatal(err)
	}
	checkEQ(model.AudioEQ{Preset: "Flat"})
	if err := core.ResetAudioEQ(); err != nil {
		t.Fatal(err)
	}
	if got := requireMPVFilters(t, core, "af", "@user-volume"); !reflect.DeepEqual(got, startupAF[:1]) {
		t.Errorf("resetting EQ changed user filters: %v", got)
	}
}

func requireMPVFilters(t *testing.T, core *Core, property string, want ...string) []model.Filter {
	t.Helper()
	raw, err := core.MPV.GetNode(property)
	if err != nil {
		t.Fatal(err)
	}
	filters, err := mpv.DecodeFilters(raw)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, filter := range filters {
		name := filter.Name
		if filter.Label != "" {
			name = "@" + filter.Label
		}
		names = append(names, name)
	}
	if !slices.Equal(names, want) {
		t.Fatalf("%s = %v, want %v", property, names, want)
	}
	return filters
}

func offscreenPreferenceCore(t *testing.T) (*Core, *config.Store) {
	t.Helper()
	cfg := preferenceTestStore(t)
	return startOffscreenPreferenceCore(t, cfg, nil), cfg
}

func startOffscreenPreferenceCore(t *testing.T, cfg *config.Store, extraOptions map[string]string) *Core {
	t.Helper()
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	level, enabled := logger.Default().Level(), logger.Default().Enabled()
	t.Cleanup(func() { logger.Default().SetLevel(level); logger.Default().SetEnabled(enabled) })
	options := map[string]string{"vo": "null", "ao": "null", "force-window": "no"}
	for key, value := range extraOptions {
		options[key] = value
	}
	core := NewCore(1, CoreDeps{
		Config: cfg, MPV: mpv.NewNativeController(lib),
		PreInitOptions: options,
	})
	t.Cleanup(core.Shutdown)
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	return core
}

func expectNextOpenPause(t *testing.T, core *Core, uri string, want bool) {
	t.Helper()
	loaded := make(chan struct{}, 1)
	off := core.Subscribe(func(event string, _ ...any) {
		if event == "mpv.file-loaded" {
			select {
			case loaded <- struct{}{}:
			default:
			}
		}
	})
	defer off()
	// Exercise mpv's normal load path without initializing a render surface.
	if err := core.MPV.LoadFile(uri); err != nil {
		t.Fatal(err)
	}
	select {
	case <-loaded:
	case <-time.After(5 * time.Second):
		t.Fatal("file failed to load")
	}
	if paused, err := core.MPV.GetFlag("pause"); err != nil || paused != want {
		t.Fatalf("next open pause=%v, want %v (%v)", paused, want, err)
	}
}

func preferenceTestStore(t *testing.T) *config.Store {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func setTestPreference(t *testing.T, cfg *config.Store, key config.Key, value any) {
	t.Helper()
	if err := cfg.Set(key, value); err != nil {
		t.Fatal(err)
	}
}

func expectMPVPreferences(t *testing.T, core *Core, want map[string]string) {
	t.Helper()
	for name, expected := range want {
		got, err := core.MPV.GetString("options/" + name)
		actualNumber, actualErr := strconv.ParseFloat(got, 64)
		expectedNumber, expectedErr := strconv.ParseFloat(expected, 64)
		sameNumber := actualErr == nil && expectedErr == nil && actualNumber == expectedNumber
		if err != nil || (got != expected && !sameNumber) {
			t.Errorf("%s = %q, want %q (%v)", name, got, expected, err)
		}
	}
}

func TestMPVPreferenceMappings(t *testing.T) {
	t.Run("user changes how the playlist ends and repeats", func(t *testing.T) {
		// Given the default playlist playback preferences.
		cfg := preferenceTestStore(t)
		prefs := &playerMPVPreferences{cfg: cfg, core: &Core{}}

		// When the user chooses different end and repeat behavior.
		for _, tc := range []struct {
			name       string
			keep, next bool
			repeat     bool
			mode       any
			wantKeep   string
			wantFile   string
			wantList   string
		}{
			{"user closes playback at the end of the playlist", false, true, false, 0, "no", "no", "no"},
			{"user keeps playback open at the end of the playlist", true, true, false, 0, "yes", "no", "no"},
			{"user holds each playlist entry", true, false, false, 0, "always", "no", "no"},
			{"user closes at the end of the current entry", false, false, false, 0, "no", "no", "no"},
			{"user repeats the file", true, true, true, "file", "yes", "inf", "no"},
			{"user repeats the playlist", true, true, true, 0, "yes", "no", "inf"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Given a playlist with the selected keep-open and next behavior.
				setTestPreference(t, cfg, config.KeyKeepOpenOnFileEnd, tc.keep)
				setTestPreference(t, cfg, config.KeyPlaylistAutoPlayNext, tc.next)
				// When the user selects whether to repeat playback.
				setTestPreference(t, cfg, config.KeyAutoRepeat, tc.repeat)
				setTestPreference(t, cfg, config.KeyDefaultRepeatMode, tc.mode)
				// Then the keep-open and loop settings represent that combination.
				options := prefs.values()
				if options["keep-open"] != tc.wantKeep || options["loop-file"] != tc.wantFile || options["loop-playlist"] != tc.wantList {
					t.Errorf("keep-open=%s loop-file=%s loop-playlist=%s", options["keep-open"], options["loop-file"], options["loop-playlist"])
				}
			})
		}
	})

	t.Run("user imports named preferences and turns off passthrough and tone overrides", func(t *testing.T) {
		// Given named enum values from a previously saved preferences file.
		cfg := preferenceTestStore(t)
		prefs := &playerMPVPreferences{cfg: cfg, core: &Core{}}
		setTestPreference(t, cfg, config.KeyGaplessAudio, "strong")
		setTestPreference(t, cfg, config.KeyTransportRTSPThrough, "HTTP")
		setTestPreference(t, cfg, config.KeySubOverrideLevel, "force")
		setTestPreference(t, cfg, config.KeyToneMappingAlgorithm, "BT.2390")
		setTestPreference(t, cfg, config.KeySpdifDTSHD, true)
		setTestPreference(t, cfg, config.KeySpdifEAC3, true)
		setTestPreference(t, cfg, config.KeyToneMappingTargetPeakOverride, 600)
		setTestPreference(t, cfg, config.KeyToneMappingParamOverride, 0.5)

		// When the user enables only the tone mapping overrides and strips ASS styles.
		setTestPreference(t, cfg, config.KeyEnableToneMappingTargetPeakOverride, true)
		setTestPreference(t, cfg, config.KeyEnableToneMappingParamOverride, true)
		setTestPreference(t, cfg, config.KeyIgnoreAssStyles, true)

		// Then the options use the normalized mpv values, and resets use mpv defaults.
		want := map[string]string{
			"gapless-audio": "yes", "rtsp-transport": "http", "sub-ass-override": "strip",
			"tone-mapping": "bt.2390", "target-peak": "600", "tone-mapping-param": "0.5",
			"audio-spdif": "dts-hd,eac3",
		}
		check := func() {
			t.Helper()
			options := prefs.values()
			for name, expected := range want {
				if options[name] != expected {
					t.Errorf("%s = %q, want %q", name, options[name], expected)
				}
			}
		}
		check()
		setTestPreference(t, cfg, config.KeyIgnoreAssStyles, false)
		setTestPreference(t, cfg, config.KeyEnableToneMappingTargetPeakOverride, false)
		setTestPreference(t, cfg, config.KeyEnableToneMappingParamOverride, false)
		setTestPreference(t, cfg, config.KeySpdifDTSHD, false)
		setTestPreference(t, cfg, config.KeySpdifEAC3, false)
		want["sub-ass-override"], want["target-peak"], want["audio-spdif"] = "force", "auto", ""
		delete(want, "tone-mapping-param")
		check()
		if _, exists := prefs.values()["tone-mapping-param"]; exists {
			t.Error("disabled override should leave mpv's startup default in place")
		}
	})

	t.Run("user starts a player with advanced settings disabled or enabled", func(t *testing.T) {
		// Given saved startup-only preferences and a raw option.
		cfg := preferenceTestStore(t)
		cfgDir := t.TempDir()
		setTestPreference(t, cfg, config.KeyUserDefinedConfDir, cfgDir)
		setTestPreference(t, cfg, config.KeyUseUserDefinedConfDir, true)
		setTestPreference(t, cfg, config.KeyUseMpvOsd, true)
		setTestPreference(t, cfg, config.KeyUserOptions, [][]string{{"speed", "1.5"}})

		// When the user starts players with advanced settings toggled.
		for _, advanced := range []bool{false, true} {
			setTestPreference(t, cfg, config.KeyEnableAdvancedSettings, advanced)
			core := NewCore(1, CoreDeps{Config: cfg})
			options := make(map[string]string)
			if err := core.prepareMPVPreferences(options, make(map[string]string)); err != nil {
				t.Fatal(err)
			}
			// Then the startup options follow the master switch.
			if !advanced {
				if options["config-dir"] != "" || options["speed"] != "" || options["osd-level"] != "0" {
					t.Fatalf("advanced options applied while disabled: %v", options)
				}
			} else if options["config"] != "yes" || options["config-dir"] != cfgDir || options["speed"] != "1.5" || options["osd-level"] != "1" {
				t.Fatalf("saved startup options missing: %v", options)
			}
		}
	})
}

func TestHDRScopesTracksPreferencesAndPreservesShaderStack(t *testing.T) {
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	cfg := preferenceTestStore(t)
	core := NewCore(1, CoreDeps{Config: cfg, MPV: mpv.NewNativeController(lib), PreInitOptions: map[string]string{"ao": "null", "vo": "null"}})
	t.Cleanup(core.Shutdown)
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	const custom = "custom:shader.glsl"
	if err := core.MPV.SetGLSLShaders([]string{custom}); err != nil {
		t.Fatal(err)
	}
	setTestPreference(t, cfg, config.KeyHdrScopesEnabled, true)
	first, err := core.MPV.ShaderStack()
	if err != nil || len(first) != 2 || first[0] != custom {
		t.Fatalf("shader stack after enabling scopes = %v, %v", first, err)
	}
	setTestPreference(t, cfg, config.KeyHdrScopesMode, "gamut")
	gamut, err := core.MPV.ShaderStack()
	if err != nil || len(gamut) != 2 || gamut[0] != custom || gamut[1] == first[1] {
		t.Fatalf("shader stack after changing mode = %v, %v", gamut, err)
	}
	data, err := os.ReadFile(gamut[1])
	if err != nil || !strings.Contains(string(data), "#define BEE_MODE 2") {
		t.Fatalf("gamut shader did not apply: %v", err)
	}
	if _, err := os.Stat(first[1]); !os.IsNotExist(err) {
		t.Fatalf("replaced shader still exists: %v", err)
	}
	setTestPreference(t, cfg, config.KeyHdrScopesEnabled, false)
	got, err := core.MPV.ShaderStack()
	if err != nil || !slices.Equal(got, []string{custom}) {
		t.Fatalf("shader stack after disabling scopes = %v, %v", got, err)
	}
	if _, err := os.Stat(gamut[1]); !os.IsNotExist(err) {
		t.Fatalf("disabled shader still exists: %v", err)
	}
}
