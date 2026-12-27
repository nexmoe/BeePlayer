package player

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
)

func TestReviewScopes(t *testing.T) {
	t.Run("user can select each scope and retain the correct HDR input", func(t *testing.T) {
		// Given a BT.2020 HLG source.
		video := map[string]any{"gamma": "hlg", "primaries": "bt.2020"}
		// When selecting a scope by its stored name.
		for mode, name := range []string{"luminance", "false-color", "gamut", "waveform", "parade", "vectorscope", "histogram"} {
			opts := hdrScopesOptions(name, video)
			// Then its ABI mode and color tags reach the renderer.
			if int(opts.Mode) != mode || opts.Transfer != extman.HDRTransferHLG || opts.Primaries != extman.HDRPrimariesBT2020 {
				t.Errorf("%s: %+v", name, opts)
			}
		}
	})
}

func nativeReviewCore(t *testing.T) *Core {
	t.Helper()
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	c := NewCore(1, CoreDeps{Config: preferenceTestStore(t), MPV: mpv.NewNativeController(lib), PreInitOptions: map[string]string{"vo": "null", "ao": "null"}})
	t.Cleanup(c.Shutdown)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	return c
}

func requireReview(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func reviewStack(t *testing.T, c *Core) []string {
	t.Helper()
	paths, err := c.MPV.ShaderStack()
	requireReview(t, err)
	return paths
}

func TestReviewNativeScopes(t *testing.T) {
	t.Run("user changes scopes on a custom shader stack and closes playback", func(t *testing.T) {
		// Given an existing custom shader and enabled scopes.
		c := nativeReviewCore(t)
		cfg := c.deps.Config
		const custom = "my:grade,look.glsl"
		requireReview(t, c.MPV.SetGLSLShaders([]string{custom}))
		setTestPreference(t, cfg, config.KeyHdrScopesEnabled, true)
		before := reviewStack(t, c)
		// When selecting multiple scopes and changing display options live.
		setTestPreference(t, cfg, config.KeyReviewScopesComposite, []string{"histogram", "waveform", "histogram"})
		setTestPreference(t, cfg, config.KeyReviewScopesLayout, "canvas")
		setTestPreference(t, cfg, config.KeyReviewScopesScale, "ire")
		setTestPreference(t, cfg, config.KeyReviewScopesTap, "post-lut")
		after := reviewStack(t, c)
		// Then the player retains the custom path and replaces only its own hook.
		if len(after) != 2 || after[0] != custom || slices.Equal(before, after) {
			t.Fatal(before, after)
		}
		data, err := os.ReadFile(after[1])
		requireReview(t, err)
		for _, part := range []string{"//!HOOK OUTPUT", "#define BEE_IRE 1", "#define BEE_CANVAS 1", "int[BEE_COUNT](6, 3)"} {
			if !strings.Contains(string(data), part) {
				t.Error("missing", part)
			}
		}
		c.Shutdown()
		for _, p := range []string{before[1], after[1]} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("hook left behind: %s", p)
			}
		}
	})
}

func TestReviewWorkspace(t *testing.T) {
	t.Run("user gets a suggestion without changing Cinema settings", func(t *testing.T) {
		// Given one player requested concurrently by several controls.
		cfg := preferenceTestStore(t)
		c := NewCore(1, CoreDeps{Config: cfg})
		t.Cleanup(c.Shutdown)
		var wg sync.WaitGroup
		controllers := make([]*ReviewController, 16)
		for i := range controllers {
			wg.Go(func() { controllers[i] = c.Review() })
		}
		wg.Wait()
		r := controllers[0]
		for _, v := range controllers {
			if v != r {
				t.Fatal("multiple sessions for one player")
			}
		}
		// When opening professional footage, then suggestions respect the preference.
		probe := &ffmpeg.ReviewProbeResult{CodecName: "prores"}
		if yes, why := r.CheckAutoSuggestStudio(probe, "take.mov"); !yes || why != "ProRes" || r.Snapshot().WorkspaceMode != review.ModeCinema {
			t.Fatal(yes, why, r.Snapshot())
		}
		setTestPreference(t, cfg, config.KeyReviewAutoSuggestStudio, false)
		if yes, _ := r.CheckAutoSuggestStudio(nil, "take.mxf"); yes {
			t.Fatal("suggestions disabled")
		}
		n := 0
		off := r.OnChange(func() { n++; _ = r.Snapshot() })
		requireReview(t, r.SetWorkspaceMode(review.ModeStudio))
		if cfg.ReviewMode() != review.ModeCinema {
			t.Fatalf("per-window Studio toggle mutated global KeyReviewMode to %q", cfg.ReviewMode())
		}
		off()
		off()
		requireReview(t, r.SetWorkspaceMode(review.ModeCinema))
		if n != 1 || cfg.ReviewMode() != review.ModeCinema {
			t.Fatalf("changes %d, mode %q", n, cfg.ReviewMode())
		}
		c.Shutdown()
		if err := r.SetWorkspaceMode(review.ModeStudio); err == nil {
			t.Fatal("closed player reactivated")
		}
	})

	t.Run("user marks a single drop-frame picture and changes clips", func(t *testing.T) {
		// Given a camera clip starting just before a dropped label.
		c := NewCore(1, CoreDeps{Config: preferenceTestStore(t)})
		t.Cleanup(c.Shutdown)
		r := c.Review()
		probe := &ffmpeg.ReviewProbeResult{Timecode: "00:00:59;29", ReelName: "A01", FPSNum: 30000, FPSDen: 1001, DropFrame: true, ColorTransfer: "slog3"}
		requireReview(t, r.SetSource(probe, "a.mov"))
		// When marking the next frame, then the stored range is media relative and end exclusive.
		c.Info.Update(func(s *Snapshot) { s.Position = 1001.0 / 30000 })
		r.MarkIn()
		r.MarkOut()
		s := r.Snapshot()
		sub, ok := s.PendingSubclip()
		if s.Timecode.String() != "00:01:00;02" || s.FrameNum != 1 || s.AbsoluteFrame != 1800 || s.SourceTC.ReelName != "A01" ||
			s.SourceColor.DetectedLog != lut.SLog3 || !ok || sub.InFrame != 1 || sub.OutFrame != 2 || sub.OutSec != 2*sub.InSec {
			t.Fatalf("unexpected source %+v, subclip %+v", s, sub)
		}
		if err := r.SeekTimecode("00:01:00;00"); err == nil {
			t.Fatal("accepted skipped label")
		}
		for _, want := range []config.TimecodeDisplay{config.TimecodeElapsed, config.TimecodeFrames, config.TimecodeSource} {
			requireReview(t, r.CycleTimecodeDisplay())
			if r.Snapshot().TimecodeDisplay != want || c.deps.Config.ReviewTimecodeDisplay() != want {
				t.Fatal(want)
			}
		}
		requireReview(t, r.SetSource(nil, "b.mov"))
		if s := r.Snapshot(); s.HasIn || s.HasOut || s.SourceTC.HasTimecode || s.SourceTC.ReelName != "b" {
			t.Fatal(s)
		}
	})
}

func TestReviewNativePlayback(t *testing.T) {
	t.Run("user grades two LUTs while keeping custom shaders and exits Studio", func(t *testing.T) {
		// Given Cinema with a user shader and a camera-specific technical LUT.
		c := nativeReviewCore(t)
		const user = "user:custom,look.glsl"
		requireReview(t, c.MPV.SetGLSLShaders([]string{user}))
		dir := t.TempDir()
		tech, look := filepath.Join(dir, "camera.cube"), filepath.Join(dir, "look.cube")
		for _, path := range []string{tech, look} {
			requireReview(t, os.WriteFile(path, []byte("LUT_1D_SIZE 2\n0 0 0\n1 1 1\n"), 0600))
		}
		cfg := c.deps.Config
		setTestPreference(t, cfg, config.KeyReviewAutoMatchRules, map[lut.LogProfile]string{lut.SLog3: tech})
		r := c.Review()
		p := &ffmpeg.ReviewProbeResult{ColorTransfer: "s-log3", FPSNum: 24, FPSDen: 1}
		requireReview(t, r.SetSource(p, "a.mov"))
		if got := reviewStack(t, c); !slices.Equal(got, []string{user}) {
			t.Fatal(got)
		}
		// When applying both slots and partial strength.
		requireReview(t, r.SetWorkspaceMode(review.ModeStudio))
		if v, err := c.MPV.GetString("options/image-lut"); err != nil || v != tech {
			t.Fatal("technical LUT", v, err)
		}
		requireReview(t, r.SetColorPreset(color.PresetAppleQuickTime196))
		requireReview(t, r.SetColorRange(color.RangeLimited))
		requireReview(t, r.SetCreativeLUT(look))
		requireReview(t, r.SetGrading(1, -.2, .3, .6, compare.R))
		setTestPreference(t, cfg, config.KeyHdrScopesEnabled, true)
		// Then both transforms are present exactly once and failed edits preserve the last grade.
		paths := reviewStack(t, c)
		if len(paths) != 3 || paths[0] != user || cfg.ReviewColorRange() != color.RangeLimited || cfg.ReviewColorPreset() != color.PresetAppleQuickTime196 {
			t.Fatal(paths)
		}
		if v, _ := c.MPV.GetString("options/image-lut"); v != "" {
			t.Fatal("double LUT", v)
		}
		data, err := os.ReadFile(paths[2])
		requireReview(t, err)
		if strings.Count(string(data), "//!TEXTURE") != 2 || !strings.Contains(string(data), "//!HOOK OUTPUT") {
			t.Fatal("missing color pass")
		}
		if err := r.SetCreativeLUT(filepath.Join(dir, "missing.cube")); err == nil || r.Snapshot().CreativeLUTPath != look || !slices.Equal(paths, reviewStack(t, c)) {
			t.Fatal("lost previous grade")
		}
		requireReview(t, r.ToggleLUTBypass())
		if _, err := os.Stat(paths[2]); !os.IsNotExist(err) {
			t.Fatal("old hook still present")
		}
		requireReview(t, r.ToggleLUTBypass())
		requireReview(t, r.SetWorkspaceMode(review.ModeCinema))
		if got := reviewStack(t, c); !slices.Equal(got, paths[:2]) {
			t.Fatal(got)
		}
		requireReview(t, r.SetWorkspaceMode(review.ModeStudio))
		final := reviewStack(t, c)
		c.Shutdown()
		for _, path := range final[1:] {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("shutdown left", path)
			}
		}
	})

	t.Run("user shuttles, pans and monitors one camera channel", func(t *testing.T) {
		// Given four-channel camera audio and an existing filter.
		c := nativeReviewCore(t)
		requireReview(t, c.MPV.Command("af", "add", "@user:lavfi=[volume=0.5]"))
		r := c.Review()
		requireReview(t, r.SetSource(&ffmpeg.ReviewProbeResult{AudioStreams: []ffmpeg.ReviewAudioStream{{Channels: 4}}}, "recording.mov"))
		// When accelerating in either direction and zooming.
		for _, want := range []float64{1, 2, 4, 8, 8, -1, -2, -4, -4, 0} {
			switch {
			case want > 0:
				requireReview(t, r.ShuttleForward())
			case want < 0:
				requireReview(t, r.ShuttleReverse())
			default:
				requireReview(t, r.ShuttleStop())
			}
			if s := r.Snapshot(); s.ShuttleSpeed != want {
				t.Fatal(s.ShuttleSpeed, want)
			}
		}
		requireReview(t, r.SetZoom(4))
		requireReview(t, r.SetPan(.25, -1))
		if z, _ := c.MPV.GetDouble("video-zoom"); z != 2 || r.Snapshot().PanY != -.5 {
			t.Fatal(z, r.Snapshot())
		}
		if r.SetZoom(math.NaN()) == nil {
			t.Fatal("accepted NaN")
		}
		requireReview(t, r.ResetZoom())
		// Then solo follows the original channel index and raw input meters remain independent.
		requireReview(t, r.ToggleAudioSolo(2))
		requireReview(t, r.SetAudioMeterEnabled(true))
		requireReview(t, r.ToggleAudioMute(1))
		r.UpdateAudioMeter(map[string]any{"lavfi.astats.3.Peak_level": "-5"}, map[string]any{"lavfi.r128.M": -14.0})
		s := r.Snapshot()
		if s.AudioSoloMask != 4 || s.AudioMuteMask != 2 || len(s.AudioMeterFrame.Channels) != 4 || s.AudioMeterFrame.Channels[2].PeakDBFS != -5 || s.AudioMeterFrame.MomentaryLUFS != -14 {
			t.Fatal(s)
		}
		s.AudioMeterFrame.Channels[2].PeakDBFS = 0
		if r.Snapshot().AudioMeterFrame.Channels[2].PeakDBFS != -5 || r.ToggleAudioSolo(4) == nil {
			t.Fatal("unprotected meter channels")
		}
		node, err := c.MPV.GetNode("af")
		requireReview(t, err)
		filters, err := mpv.DecodeFilters(node)
		requireReview(t, err)
		if len(filters) != 3 || filters[1].Label != "bee-ameter" || filters[2].Label != "bee-chsolo" {
			t.Fatal(filters)
		}
		requireReview(t, r.ClearAudioSolo())
		requireReview(t, r.SetAudioMeterEnabled(false))
		node, err = c.MPV.GetNode("af")
		requireReview(t, err)
		filters, err = mpv.DecodeFilters(node)
		requireReview(t, err)
		if len(filters) != 1 || filters[0].Label != "user" {
			t.Fatal(filters)
		}
	})
}

func TestReviewCompare(t *testing.T) {
	t.Run("user aligns two clips, adjusts a wipe and returns to the same playlist item", func(t *testing.T) {
		// Given two paused camera clips with one frame of source offset.
		c := nativeReviewCore(t)
		setTestPreference(t, c.deps.Config, config.KeyPauseWhenOpen, true)
		dir := t.TempDir()
		a := behaviorTestClip(t, filepath.Join(dir, "A.mov"), "-f", "lavfi", "-i", "color=red:s=160x90:r=24:d=4", "-c:v", "mpeg4", "-timecode", "01:00:00:01")
		b := behaviorTestClip(t, filepath.Join(dir, "B.mov"), "-f", "lavfi", "-i", "color=blue:s=160x90:r=24:d=4", "-c:v", "mpeg4", "-timecode", "01:00:00:00")
		requireReview(t, c.MPV.Command("loadfile", a))
		waitBehavior(t, c, func(s Snapshot) bool { return s.PlaybackGeneration == 1 && s.VideoWidth == 160 })
		r := c.Review()
		p := ffmpeg.ReviewProbeResult{Timecode: "01:00:00:01", FPSNum: 24, FPSDen: 1}
		requireReview(t, r.SetSource(&p, a))
		const opts = "options/glsl-shader-opts"
		requireReview(t, c.MPV.SetNode(opts, map[string]any{"custom": "1"}))
		// When seeking to a source label and starting comparison.
		requireReview(t, r.SeekTimecode("01000101"))
		waitBehavior(t, c, func(s Snapshot) bool { return s.Position == 1 })
		p.Timecode = "01:00:00:00"
		requireReview(t, r.StartCompare(b, &p))
		waitBehavior(t, c, func(s Snapshot) bool { return s.PlaybackGeneration == 2 && len(s.VideoTracks) >= 2 })
		if s := r.Snapshot(); !s.CompareActive || s.CompareSession.FrameOffset != 1 || s.CompareSession.Alignment != compare.AlignTimecode {
			t.Fatal(s)
		}
		// Then the wipe updates a uniform, keeping the graph, user options and shader file.
		paths := reviewStack(t, c)
		if len(paths) != 1 {
			t.Fatal(paths)
		}
		requireReview(t, r.SetCompareSplit(.75))
		node, err := c.MPV.GetNode(opts)
		requireReview(t, err)
		values := node.(map[string]any)
		if values["bee_split"] != "0.75" || values["custom"] != "1" || !slices.Equal(paths, reviewStack(t, c)) {
			t.Fatal(node)
		}
		requireReview(t, r.SetCompareOrientation(compare.Horizontal))
		requireReview(t, r.SetCompareMode(compare.ModeDifference))
		requireReview(t, r.SetCompareDiffGain(16))
		if r.SetCompareDiffGain(5) == nil || r.SetCompareSplit(math.NaN()) == nil {
			t.Fatal("invalid compare controls")
		}
		requireReview(t, r.SetCompareMode(compare.ModeToggle))
		requireReview(t, r.ToggleCompareAB())
		requireReview(t, r.NudgeCompareOffset(-2))
		if s := r.Snapshot(); !s.CompareSession.ShowB || s.CompareSession.FrameOffset != -1 {
			t.Fatal(s)
		}
		requireReview(t, r.StopCompare())
		waitBehavior(t, c, func(s Snapshot) bool { return s.PlaybackGeneration == 3 && len(s.VideoTracks) == 1 })
		node, err = c.MPV.GetNode(opts)
		requireReview(t, err)
		if v := node.(map[string]any); len(v) != 1 || v["custom"] != "1" || len(reviewStack(t, c)) != 0 || r.Snapshot().CompareActive {
			t.Fatal(v, r.Snapshot())
		}
	})
}

func TestReviewColorRestore(t *testing.T) {
	t.Run("user keeps the Studio color target after a surface change and gets Cinema settings back", func(t *testing.T) {
		// Given automatic ICC selection in Cinema.
		c := nativeReviewCore(t)
		setTestPreference(t, c.deps.Config, config.KeyLoadIccProfile, true)
		r := c.Review()
		// When the display changes while previewing HLG in Studio.
		requireReview(t, r.SetSource(&ffmpeg.ReviewProbeResult{ColorTransfer: "arib-std-b67"}, "hlg.mov"))
		requireReview(t, r.SetWorkspaceMode(review.ModeStudio))
		requireReview(t, r.SetColorPreset(color.PresetNativeHDR))
		c.syncMPVRenderPreference("options/icc-profile-auto")
		// Then explicit targets remain in effect until the workspace changes.
		if icc, _ := c.MPV.GetString("options/icc-profile-auto"); icc != "no" {
			t.Errorf("ICC selection overrode Studio: %s", icc)
		}
		if trc, _ := c.MPV.GetString("options/target-trc"); trc != "hlg" {
			t.Errorf("HLG mapping: %s", trc)
		}
		requireReview(t, r.SetWorkspaceMode(review.ModeCinema))
		c.syncMPVRenderPreference("options/icc-profile-auto")
		if icc, _ := c.MPV.GetString("options/icc-profile-auto"); icc != "yes" {
			t.Errorf("Cinema lost ICC selection: %s", icc)
		}
	})
}

func TestReviewFrameStep(t *testing.T) {
	t.Run("user steps one frame across midnight and jumps relative to that picture", func(t *testing.T) {
		// Given a 25 fps camera clip with a source label and paused playback.
		c := nativeReviewCore(t)
		setTestPreference(t, c.deps.Config, config.KeyPauseWhenOpen, true)
		clip := behaviorTestClip(t, filepath.Join(t.TempDir(), "take.mov"), "-f", "lavfi", "-i", "color=red:s=160x90:r=25:d=4", "-c:v", "mpeg4", "-timecode", "23:59:59:24")
		r := c.Review()
		requireReview(t, c.MPV.Command("loadfile", clip))
		waitBehavior(t, c, func(s Snapshot) bool { return s.PlaybackGeneration == 1 && s.VideoWidth == 160 })
		requireReview(t, r.SetSource(&ffmpeg.ReviewProbeResult{FPSNum: 25, FPSDen: 1, Timecode: "23:59:59:24"}, clip))
		events := make(chan struct{}, 1)
		defer r.OnChange(func() {
			select {
			case events <- struct{}{}:
			default:
			}
		})()
		waitFrame := func(n int64) {
			t.Helper()
			deadline := time.NewTimer(3 * time.Second)
			defer deadline.Stop()
			for r.Snapshot().FrameNum != n {
				select {
				case <-events:
				case <-deadline.C:
					t.Fatalf("expected frame %d, got %+v", n, r.Snapshot())
				}
			}
		}
		// When stepping less than the normal progress display interval.
		requireReview(t, r.ShuttleSlowStep(1))
		waitFrame(1)
		// Then marks and jumps refer to the actual picture across the day boundary.
		if tc := r.Snapshot().Timecode.String(); tc != "00:00:00:00" {
			t.Fatal(tc)
		}
		r.MarkIn()
		requireReview(t, r.SeekTimecode("+25"))
		waitFrame(26)
		r.MarkOut()
		if sub, ok := r.Snapshot().PendingSubclip(); !ok || sub.InFrame != 1 || sub.OutFrame != 27 {
			t.Fatal(sub)
		}
		requireReview(t, r.SeekTimecode("00000200"))
		waitFrame(51)
		r.ClearInOut()
		if _, ok := r.Snapshot().PendingSubclip(); ok {
			t.Fatal("empty marks produced subclip")
		}
		if r.SeekTimecode("-100") == nil || r.SeekTimecode("00001000") == nil {
			t.Fatal("out of bounds jump")
		}
	})
}

func TestReviewChangeClips(t *testing.T) {
	t.Run("user moves from four channels to stereo when an automatic LUT is missing", func(t *testing.T) {
		// Given a soloed fourth channel and a saved LUT on an offline volume.
		c := nativeReviewCore(t)
		cfg := c.deps.Config
		r := c.Review()
		requireReview(t, r.SetWorkspaceMode(review.ModeStudio))
		requireReview(t, r.SetSource(&ffmpeg.ReviewProbeResult{AudioStreams: []ffmpeg.ReviewAudioStream{{Channels: 4}}}, "A.mov"))
		requireReview(t, r.SetAudioMeterEnabled(true))
		requireReview(t, r.ToggleAudioSolo(3))
		r.MarkIn()
		setTestPreference(t, cfg, config.KeyReviewAutoMatchRules, map[lut.LogProfile]string{lut.SLog3: filepath.Join(t.TempDir(), "offline.cube")})
		// When selecting an S-Log3 clip from the next card.
		requireReview(t, r.SetSource(&ffmpeg.ReviewProbeResult{ColorTransfer: "s-log3", AudioStreams: []ffmpeg.ReviewAudioStream{{Channels: 2}}}, "B.mov"))
		// Then the clip is still reviewable without a stale grade, marks or a silent downmix.
		s := r.Snapshot()
		if s.Path != "B.mov" || s.TechLUTPath != "" || s.AudioSoloMask != 0 || len(s.AudioMeterFrame.Channels) != 2 || s.HasIn {
			t.Fatal(s)
		}
		node, err := c.MPV.GetNode("af")
		requireReview(t, err)
		filters, err := mpv.DecodeFilters(node)
		requireReview(t, err)
		if len(filters) != 1 || filters[0].Label != "bee-ameter" {
			t.Fatal(filters)
		}
		requireReview(t, r.SetWorkspaceMode(review.ModeCinema))
		if r.Snapshot().AudioMeterEnabled {
			t.Fatal("studio meters still enabled")
		}
	})
}

func TestReviewLiveMeter(t *testing.T) {
	t.Run("user sees levels from a playing audio track without a UI timer", func(t *testing.T) {
		// Given a local tone and metering enabled before playback.
		c := nativeReviewCore(t)
		setTestPreference(t, c.deps.Config, config.KeyPauseWhenOpen, false)
		clip := behaviorTestClip(t, filepath.Join(t.TempDir(), "tone.wav"), "-f", "lavfi", "-i", "sine=frequency=440:d=3")
		r := c.Review()
		requireReview(t, r.SetAudioMeterEnabled(true))
		signal := make(chan struct{}, 1)
		defer r.OnChange(func() {
			f := r.Snapshot().AudioMeterFrame
			if len(f.Channels) > 0 && f.Channels[0].PeakDBFS > -30 && f.Channels[0].PeakDBFS < -10 {
				select {
				case signal <- struct{}{}:
				default:
				}
			}
		})()
		// When the player decodes a full measurement window.
		requireReview(t, c.MPV.Command("loadfile", clip))
		// Then the original channel level is available directly from the controller.
		select {
		case <-signal:
		case <-time.After(4 * time.Second):
			node, err := c.MPV.GetNode("af-metadata/bee-ameter")
			t.Fatalf("missing tone level: %+v, %v, %v", r.Snapshot().AudioMeterFrame, node, err)
		}
	})
}
