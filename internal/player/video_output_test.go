package player

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

func TestUserDisablesHDROutput(t *testing.T) {
	// Given a PQ video loaded into the real paused player.
	path := behaviorTestClip(t, filepath.Join(t.TempDir(), "pq.mp4"), "-f", "lavfi", "-i", "color=c=black:r=24:s=128x128:d=1,format=yuv420p10le", "-c:v", "libx265", "-x265-params", "log-level=error:pools=none:frame-threads=1:transfer=smpte2084:colorprim=bt2020:colormatrix=bt2020nc", "-bsf:v", "hevc_metadata=colour_primaries=9:transfer_characteristics=16:matrix_coefficients=9", "-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc")
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
	setBehaviorPref(t, m, config.KeyEnableHdrSupport, false)
	c := m.NewPlayerCoreWithOptions(map[string]string{"config": "no", "ao": "null", "vo": "null", "hwdec": "no", "force-window": "no"})
	if c.OpenURLs([]string{path}) != 1 {
		t.Fatal("open PQ video")
	}
	// When the user disables HDR output, then source labels survive and display confirmation is unknown.
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && s.VideoOutput.Reason == "hdr_disabled" })
	s := c.Info.Snapshot()
	if !s.VideoHDR || s.HDRFormat != "PQ" || s.VideoOutput.ConfirmedRange != "" || c.Info.OutputState().VideoHDR {
		t.Fatalf("source %s output %+v", s.HDRFormat, s.VideoOutput)
	}
	// When re-enabled during pause, re-evaluate without resuming or inventing a display.
	setBehaviorPref(t, m, config.KeyEnableHdrSupport, true)
	waitBehavior(t, c, func(s Snapshot) bool {
		return s.State == model.StatePaused && s.VideoOutput.Reason != "hdr_disabled" && s.VideoOutput.Range != ""
	})
}

func TestUserChangesVideoDuringDisplayProbe(t *testing.T) {
	// Given a pending callback from a previous track.
	current := Snapshot{State: model.StatePlaying, PlaybackGeneration: 5, VID: 1, VideoSignal: playback.Signal{TrackID: 1, Revision: 7}}
	// When the track, session or evidence changes, then it cannot publish.
	for _, change := range []func(*Snapshot){
		func(s *Snapshot) { s.VideoSignal.Revision += 2 }, func(s *Snapshot) { s.PlaybackGeneration++ },
		func(s *Snapshot) { s.State = model.StateLoading }, func(s *Snapshot) { s.VideoSignal.DVProfile = 8 },
	} {
		old := current
		change(&current)
		if sameVideo(&old, &current) {
			t.Fatal("stale display callback accepted")
		}
		current = old
	}
}

func TestUserLeavesSoftwareFallback(t *testing.T) {
	// Given a temporary recovery override on the actual libmpv player.
	path := behaviorTestClip(t, filepath.Join(t.TempDir(), "fallback.mp4"), "-f", "lavfi", "-i", "color=c=black:r=24:s=128x128:d=1", "-c:v", "mpeg4")
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
	c := m.NewPlayerCoreWithOptions(map[string]string{"config": "no", "ao": "null", "vo": "null", "hwdec": "auto", "force-window": "no"})
	if c.OpenURLs([]string{path}) != 1 {
		t.Fatal("open video")
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.State == model.StatePaused && s.VID > 0 })
	before := c.Info.Snapshot()
	if err := c.MPV.SetString("file-local-options/hwdec", "no"); err != nil {
		t.Fatal(err)
	}
	if got, err := c.MPV.GetString("options/hwdec"); err != nil || got != "no" {
		t.Fatalf("temporary hwdec=%q err=%v", got, err)
	}
	// When reopening, the user's automatic hardware preference and pause intent survive.
	if c.OpenURLs([]string{path}) != 1 {
		t.Fatal("reopen video")
	}
	waitBehavior(t, c, func(s Snapshot) bool {
		return s.State == model.StatePaused && s.PlaybackGeneration > before.PlaybackGeneration
	})
	if got, err := c.MPV.GetString("options/hwdec"); err != nil || got != "auto" {
		t.Fatalf("leaked hwdec=%q err=%v", got, err)
	}
}

func TestUserLeavesUnsupportedP5ForSDR(t *testing.T) {
	// Given only a P5 configuration record and no renderer capable of reshaping.
	path := dualAngleClip(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("dvvC"))
	if i < 0 {
		t.Fatal("missing DV configuration")
	}
	data[i+6], data[i+8] = 10, 0
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	m := behaviorTestManager(t)
	setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
	c := m.NewPlayerCoreWithOptions(map[string]string{"config": "no", "ao": "null", "vo": "null", "hwdec": "no", "force-window": "no"})
	if c.OpenURLs([]string{path}) != 1 {
		t.Fatal("open P5 test")
	}
	waitBehavior(t, c, func(s Snapshot) bool { return s.VideoSignal.TrackID == 2 && s.VideoOutput.Range == "sdr" })
	// When explicitly switching to P5, do not advertise the misleading PQ base.
	if err := c.SetTrack(model.TrackVideo, 1); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, c, func(s Snapshot) bool {
		return s.VideoSignal.DVProfile == 5 && s.VideoOutput.Reason == "p5_reshape_required"
	})
	if c.Info.OutputState().VideoHDR || c.Info.OutputState().FPS != 0 {
		t.Fatal("requested HDMI mode for blocked P5")
	}
	// Then the user can select the ordinary angle again without forced playback.
	if err := c.SetTrack(model.TrackVideo, 2); err != nil {
		t.Fatal(err)
	}
	waitBehavior(t, c, func(s Snapshot) bool {
		return s.VideoOutput.Range == "sdr" && s.VideoSignal.TrackID == 2 && s.State == model.StatePaused
	})
}

func TestUserWatchesChangingSceneMetadata(t *testing.T) {
	// Given a display probe, changing HDR10+ scene luminance must not invalidate
	// the decision before it can be applied to the same stream.
	before := Snapshot{State: model.StatePlaying, PlaybackGeneration: 1, VID: 1, VideoSignal: playback.Signal{Revision: 2, TrackID: 1, Transfer: "pq", HDR10Plus: true}}
	after := before
	after.VideoSignal.MaxCLL = 500
	if !sameVideo(&before, &after) {
		t.Fatal("luminance change invalidated the display query")
	}
	after.VideoSignal.Transfer = "hlg"
	if sameVideo(&before, &after) {
		t.Fatal("different transfer accepted")
	}
}
