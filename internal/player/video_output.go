package player

import (
	"context"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/playback"
	"github.com/nexmoe/BeePlayer/internal/review"
)

type videoRuntime struct {
	mu          sync.Mutex
	wake        chan struct{}
	cancel      context.CancelFunc
	unsubscribe func()
}

// Coalesce notifications. Never wait for the UI, the renderer or a platform
// probe from the ordered mpv event dispatcher.
func (c *Core) videoSignalChanged() {
	v := &c.video
	v.mu.Lock()
	defer v.mu.Unlock()
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (c *Core) bindVideoPlayback() {
	ctx, cancel := context.WithCancel(context.Background())
	v := &c.video
	wake := make(chan struct{}, 1)
	v.mu.Lock()
	v.cancel, v.wake = cancel, wake
	v.mu.Unlock()
	if cfg := c.deps.Config; cfg != nil {
		v.unsubscribe = cfg.Subscribe(config.KeyEnableHdrSupport, func(config.Key, any) { c.videoSignalChanged() })
	}
	c.MPV.AddHook("video-output", "on_preloaded", 10, func(done func()) {
		defer done()
		sig := c.preloadedVideoSignal()
		if ctx.Err() != nil {
			return
		}
		block := sig.DVProfile == 5
		if sig.TrackID == 0 {
			// Auto-selection may be ambiguous before FILE_LOADED. Do not expose
			// the first frame of an unprocessed P5 angle during that gap.
			raw, _ := c.MPV.GetNode("track-list")
			for _, track := range videoTracksFromNode(raw) {
				block = block || track.dv.Profile == 5
			}
		}
		c.Engine.SetVideoSuppressed(block)
		if runtime.GOOS == "android" && sig.TrackID > 0 {
			c.prepareVideoDecoder(ctx, sig)
		}
	})
	go c.watchVideo(ctx, wake)
}

func (c *Core) stopVideoPlayback() {
	v := &c.video
	v.mu.Lock()
	if v.cancel != nil {
		v.cancel()
	}
	v.wake = nil
	v.mu.Unlock()
	if v.unsubscribe != nil {
		v.unsubscribe()
	}
}

func automaticDecoder(mode string) bool {
	switch mode {
	case "auto", "auto-safe", "auto-copy", "auto-copy-safe":
		return true
	}
	return false
}

// The mobile decoder query can reject a particular profile/size even when
// the codec appears in hwdec-codecs. A missing answer keeps mpv's defaults.
func (c *Core) prepareVideoDecoder(parent context.Context, s playback.Signal) {
	mode, _ := c.MPV.GetString("options/hwdec")
	if !automaticDecoder(mode) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 500*time.Millisecond)
	defer cancel()
	caps := platform.ProbeVideo(ctx, s)
	if ctx.Err() != nil || s != c.preloadedVideoSignal() {
		return
	}
	c.preloadFrameRate(parent, s, caps)
	if caps.Hardware != playback.No || parent.Err() != nil || s != c.preloadedVideoSignal() {
		return
	}
	if err := c.MPV.SetString("file-local-options/hwdec", "no"); err != nil {
		logger.Logf(logger.General, logger.LevelDebug, "video player=%d reason=decoder_override_rejected", c.ID)
	}
}

func sameVideo(s, current *Snapshot) bool {
	return (current.State == model.StatePlaying || current.State == model.StatePaused) &&
		!current.ExternalPlayback && current.VID > 0 && current.VID == s.VideoSignal.TrackID &&
		s.PlaybackGeneration == current.PlaybackGeneration && s.VideoSignal.RoutingKey() == current.VideoSignal.RoutingKey()
}

func (c *Core) videoStillSelected(ctx context.Context, s *Snapshot) bool {
	if ctx.Err() != nil || !sameVideo(s, c.Info.published()) {
		return false
	}
	id, err := c.MPV.GetInt("vid")
	return err == nil && int(id) == s.VideoSignal.TrackID && ctx.Err() == nil && sameVideo(s, c.Info.published())
}

type videoMonitor struct {
	cadence              playback.Cadence
	blockedNotice        bool
	generation, revision uint64
	recovery             playback.Recovery
	lastProbe            time.Time
	caps                 playback.Capabilities
	signal               playback.Signal
	blockedSince         time.Time
	recoveryReason       string
}

func (c *Core) watchVideo(ctx context.Context, wake <-chan struct{}) {
	var m videoMonitor
	// Idle and audio-only cores wait on the event channel with no timer.
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	var poll <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-poll:
		}
		if ctx.Err() != nil {
			return
		}
		s := c.Info.published()
		if !sameVideo(s, s) {
			c.Engine.SetVideoPlaneSource(playback.Signal{}, playback.Capabilities{}, false)
			c.Engine.SetHDRPeak(0)
			if s.State == model.StateIdle || s.State == model.StateStopping {
				c.Engine.SetVideoSuppressed(false)
			}
			if timer != nil {
				timer.Stop()
				poll = nil
			}
			continue
		}
		if s.PlaybackGeneration != m.generation || s.VideoSignal.Revision != m.revision {
			recovery := m.recovery
			if m.generation != s.PlaybackGeneration {
				recovery = playback.Recovery{}
			} else {
				recovery.ChangeTrack()
			}
			m = videoMonitor{generation: s.PlaybackGeneration, revision: s.VideoSignal.Revision, recovery: recovery}
		}
		c.refreshVideo(ctx, s, &m)
		interval := 2 * time.Second
		if !m.blockedSince.IsZero() && !m.blockedNotice {
			interval = 200 * time.Millisecond
		}
		if timer == nil {
			timer = time.NewTimer(interval)
		} else {
			timer.Reset(interval)
		}
		poll = timer.C
	}
}

func (c *Core) refreshVideo(ctx context.Context, s *Snapshot, m *videoMonitor) {
	sig := s.VideoSignal.RoutingKey()
	if sig.DVProfile == 5 && s.VideoOutput.Range == "" {
		c.Engine.SetVideoSuppressed(true)
	}
	if sig != m.signal || time.Since(m.lastProbe) >= 2*time.Second {
		probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		caps := platform.ProbeVideo(probe, sig)
		err := probe.Err()
		cancel()
		if err == nil || sig != m.signal {
			m.caps = caps
		}
		m.signal, m.lastProbe = sig, time.Now()
	}
	if ctx.Err() != nil || !sameVideo(s, c.Info.published()) {
		return
	}
	caps := m.caps
	hw, _ := c.MPV.GetString("hwdec-current")
	vo, _ := c.MPV.GetString("current-vo")
	mode, _ := c.MPV.GetString("options/hwdec")
	hdr := c.deps.Config == nil || c.deps.Config.Bool(config.KeyEnableHdrSupport)
	studio := false
	if r, ok := reviewControllers.Load(c); ok {
		studio = r.(*ReviewController).Snapshot().WorkspaceMode == review.ModeStudio
	}
	stage := !studio && !s.InMiniPlayer && s.PIPStatus == platform.PIPNotInPIP
	if !stage || vo == "null" || vo == "image" {
		caps.SurfaceHDR = playback.No
	}
	if vo == "libmpv" && c.deps.Config != nil && config.RenderMode(c.deps.Config.Int(config.KeyRenderMode)) == config.RenderModeSharedTexture && !c.Engine.HDRSurfaceAvailable() {
		caps.SurfaceHDR = playback.No
	}
	enablePlane := hdr && stage && (mode == "auto" || mode == "auto-safe" || mode == "mediacodec")
	if !c.videoStillSelected(ctx, s) {
		return
	}
	if runtime.GOOS == "android" {
		c.Engine.SetVideoPlaneSource(sig, caps, enablePlane)
	}
	plane := enablePlane && c.Engine.VideoPlaneActive() && vo == "mediacodec" && hw == "mediacodec"
	convert := plane && c.Engine.VideoPlaneConversion()
	// gpu-next must actually receive a Dolby Vision color representation.
	// A PQ tag on P5 does not establish that its RPU reached the shader.
	reshape := vo == "gpu-next" && (sig.Matrix == "dolbyvision" || sig.Matrix == "dolby-vision")
	nativeApple := vo == "avfoundation" && hw == "videotoolbox"
	opts := playback.Options{HDR: hdr, Decoder: mode, NativeDV: plane && !convert, ConvertP7: convert, Reshape: reshape, DisplayMapping: plane || nativeApple}
	plan := playback.Decide(sig, caps, opts)
	estimated := 0.0
	if platform.IsTVOrBigScreen() {
		estimated, _ = c.MPV.GetDouble("estimated-vf-fps")
	}
	fps := m.cadence.Observe(time.Now(), s.FPS, estimated, s.State == model.StatePlaying && !s.Seeking && !s.Buffering && !s.PausedForCache && s.Speed == 1)
	if plan.Range == "blocked" {
		fps = 0
	}
	out := playback.Output{RequestedFPS: fps, Plan: plan, Hardware: hw, VO: vo, DisplayID: caps.DisplayID, RefreshHz: caps.RefreshHz, ConfirmedRange: caps.ConfirmedRange}
	if ctx.Err() != nil || !sameVideo(s, c.Info.published()) {
		return
	}
	c.Engine.SetVideoSuppressed(plan.Range == "blocked")
	if plan.Range == "blocked" {
		// Keep the unprocessed image hidden during asynchronous underlay
		// attachment. Never automatically resume a pause made by the user.
		if m.blockedSince.IsZero() {
			m.blockedSince = time.Now()
		}
		if !m.blockedNotice && (vo == "null" || time.Since(m.blockedSince) >= 3*time.Second) && c.videoStillSelected(ctx, s) {
			m.blockedNotice = true
			_ = c.MPV.SetFlag("pause", true)
			c.osd(model.OSDCustom, i18n.T("player.video.p5Unavailable"))
		}
	} else {
		m.blockedSince = time.Time{}
		m.blockedNotice = false
		c.recoverVideo(ctx, s, m, out)
	}
	out.Recovery = m.recoveryReason
	if ctx.Err() != nil || out == s.VideoOutput || !sameVideo(s, c.Info.published()) {
		return
	}
	c.Engine.SetHDRPeak(out.PeakNits)
	committed := false
	c.Info.updateScalars(false, func(next *Snapshot) {
		if sameVideo(s, next) {
			next.VideoOutput = out
			committed = true
		}
	})
	if !committed || !sameVideo(s, c.Info.published()) {
		return
	}
	logger.Logf(logger.General, logger.LevelDebug, "video player=%d generation=%d revision=%d track=%d dv=%d hwdec=%s vo=%s target=%s mapping=%s peak=%d display=%q confirmed=%q reason=%s recovery=%s", c.ID, m.generation, m.revision, s.VID, sig.DVProfile, hw, vo, out.Range, out.Mapping, out.PeakNits, out.DisplayID, out.ConfirmedRange, out.Reason, out.Recovery)
}

func (c *Core) recoverVideo(ctx context.Context, s *Snapshot, m *videoMonitor, out playback.Output) {
	// A native VO bypasses the shared surface. A missing serial there says
	// nothing about progress. Similarly, keep paused/buffering frames intact.
	running := s.State == model.StatePlaying && !s.Seeking && !s.Buffering && !s.PausedForCache && !s.Live && !s.SeekDisabled &&
		s.FPS >= 5 && out.Hardware != "" && out.Hardware != "no" && out.VO == "libmpv" && automaticDecoder(out.Decode)
	sample := playback.Sample{At: time.Now(), Speed: s.Speed, Running: running}
	if running {
		audio, err := c.MPV.GetDouble("audio-pts")
		sample.Position = audio
		sample.Frame = c.Engine.FrameSerial()
		sample.Running = err == nil && !math.IsNaN(audio) && !math.IsInf(audio, 0)
	}
	action := m.recovery.Observe(sample)
	if action == playback.Continue || !sameVideo(s, c.Info.published()) {
		return
	}
	if paused, err := c.MPV.GetFlag("pause"); err != nil || paused {
		return
	}
	if !c.videoStillSelected(ctx, s) {
		return
	}
	now := c.Info.published()
	if now.State != model.StatePlaying || now.Seeking || now.Buffering || now.PausedForCache {
		return
	}
	if action == playback.Retry {
		// Re-prime only the existing demuxer/decoder. Do not reopen the media or
		// disturb track IDs, speed, subtitle selection or the user's pause flag.
		if err := c.MPV.Command("seek", "0", "relative+exact"); err == nil {
			m.recoveryReason = "decoder_resync"
			return
		}
	}
	// Scope overrides to this file so that the next playlist item retries HW.
	if !c.videoStillSelected(ctx, s) {
		return
	}
	m.recoveryReason = "decoder_retry_exhausted"
	if err := c.MPV.SetString("file-local-options/hwdec", "no"); err != nil {
		m.recoveryReason = "decoder_fallback_failed"
		c.osd(model.OSDCustom, i18n.T("player.video.retryFailed"))
	}
}

// WantsHDR is the requested surface range. Until an actual selected track is
// available, only legacy snapshots without track identity use the old flag.
func (s Snapshot) WantsHDR() bool {
	if s.VideoOutput.Range != "" {
		return s.VideoOutput.HDR()
	}
	return s.VideoSignal.TrackID == 0 && s.VideoHDR
}

func (s Snapshot) outputFormat() string {
	if s.VideoOutput.Range == "" && s.VideoSignal.TrackID == 0 {
		return s.HDRFormat
	}
	if s.VideoOutput.Range == "dv" {
		return "Dolby Vision"
	}
	if s.WantsHDR() {
		return strings.ToUpper(s.VideoOutput.Range)
	}
	return ""
}
