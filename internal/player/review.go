package player

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

// ReviewSnapshot is detached from playback and can be retained by the HUD.
// FrameNum and marks are media relative. AbsoluteFrame includes source TC.
type ReviewSnapshot struct {
	WorkspaceMode           review.WorkspaceMode
	Path                    string
	SourceTC                timecode.Source
	Rate                    timecode.Rate
	Timecode                timecode.Timecode
	TimecodeDisplay         config.TimecodeDisplay
	ElapsedSec              float64
	FrameNum, AbsoluteFrame int64
	HasIn, HasOut           bool
	InFrame, OutFrame       int64

	SourceColor                                color.ColorInfo
	ColorPreset                                color.Preset
	RangeOverride                              color.RangeOverride
	TechLUTPath, CreativeLUTPath               string
	LUTBypass                                  bool
	ExposureEV, Temperature, Tint, LUTStrength float64
	ChannelSolo                                compare.Channel

	ShuttleSpeed          float64
	ZoomLevel, PanX, PanY float64
	CompareActive         bool
	ComparePath           string
	CompareSession        compare.Session

	AudioMeterEnabled            bool
	AudioChannels                int
	AudioMeterFrame              mpv.AudioMeterFrame
	AudioSoloMask, AudioMuteMask uint32
}

// ReviewController serializes commands with their state changes. Listeners
// and Store subscribers always run outside the lock.
type ReviewController struct {
	core               *Core
	mu                 sync.Mutex
	state              ReviewSnapshot
	closed             bool
	next               uint64
	listeners          map[uint64]func()
	offInfo, offEvents func()
	position           float64
	generation         uint64
	localHooks         hdrScopesState // for clients without mpv preferences
	restoreColor       func() error
	autoLUT            bool
	comparison         compareInput
	resume             *compareResume
	lastMeter          time.Time
}

// Core's shutdown state transition is synchronous and precedes mpv teardown.
// Only cores that actually request review acquire an entry or listeners.
var reviewControllers sync.Map // *Core -> *ReviewController

// Review lazily attaches the controller for this playback session. Like
// mpv's color controls, rendering commands belong on a client goroutine.
func (c *Core) Review() *ReviewController {
	if existing, ok := reviewControllers.Load(c); ok {
		return existing.(*ReviewController)
	}
	c.lifecycleMu.Lock()
	if existing, ok := reviewControllers.Load(c); ok {
		c.lifecycleMu.Unlock()
		return existing.(*ReviewController)
	}
	cfg := c.deps.Config
	r := &ReviewController{core: c, closed: c.shutting, listeners: make(map[uint64]func())}
	r.state = ReviewSnapshot{
		WorkspaceMode:   cfg.ReviewMode(),
		ColorPreset:     cfg.ReviewColorPreset(),
		RangeOverride:   cfg.ReviewColorRange(),
		TimecodeDisplay: cfg.ReviewTimecodeDisplay(),
		ChannelSolo:     compare.RGB,
		LUTStrength:     1,
		ZoomLevel:       1,
		CompareSession:  compare.NewSession(),
		AudioChannels:   2,
	}
	if c.shutting {
		c.lifecycleMu.Unlock()
		return r
	}
	r.mu.Lock()
	r.offInfo = c.Info.OnChange(r.playbackChanged)
	r.offEvents = c.Subscribe(r.playbackEvent)
	p := c.Info.Snapshot()
	r.generation, r.position = p.PlaybackGeneration, p.Position
	reviewControllers.Store(c, r)
	c.lifecycleMu.Unlock()
	err := r.setSource(&r.state, nil, p.CurrentURL, p)
	r.mu.Unlock()
	logReviewError(err)
	return r
}

// DetachReview restores Cinema playback and removes the Studio listeners.
func (c *Core) DetachReview() error {
	existing, ok := reviewControllers.Load(c)
	if !ok {
		return nil
	}
	r := existing.(*ReviewController)
	var err error
	if r.Snapshot().WorkspaceMode == review.ModeStudio {
		err = r.SetWorkspaceMode(review.ModeCinema)
	}
	r.close()
	return err
}

func logReviewError(err error) {
	if err != nil {
		logger.Logf(logger.General, logger.LevelWarning, "review: %v", err)
	}
}

func (r *ReviewController) Snapshot() ReviewSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state
	s.AudioMeterFrame.Channels = slices.Clone(s.AudioMeterFrame.Channels)
	return s
}

func (r *ReviewController) OnChange(fn func()) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fn == nil || r.closed {
		return func() {}
	}
	r.next++
	id := r.next
	r.listeners[id] = fn
	return func() { r.mu.Lock(); delete(r.listeners, id); r.mu.Unlock() }
}

var errReviewUnchanged = errors.New("review unchanged")

func (r *ReviewController) change(fn func(*ReviewSnapshot) error) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return errors.New("player is shutting down")
	}
	prev := r.state
	next := prev
	if err := fn(&next); err != nil {
		r.mu.Unlock()
		if err == errReviewUnchanged {
			return nil
		}
		return err
	}
	r.state = next
	listeners := make([]func(), 0, len(r.listeners))
	for _, fn := range r.listeners {
		listeners = append(listeners, fn)
	}
	r.mu.Unlock()
	var err error
	if cfg := r.core.deps.Config; cfg != nil {
		// WorkspaceMode is per-window session state and must not overwrite the
		// global KeyReviewMode default, so reviewing one ProRes/Log clip never
		// forces subsequent ordinary videos into Studio mode.
		switch {
		case next.TimecodeDisplay != prev.TimecodeDisplay:
			err = cfg.Set(config.KeyReviewTimecodeDisplay, next.TimecodeDisplay)
		case next.ColorPreset != prev.ColorPreset:
			err = cfg.Set(config.KeyReviewColorPreset, next.ColorPreset)
		case next.RangeOverride != prev.RangeOverride:
			err = cfg.Set(config.KeyReviewColorRange, next.RangeOverride)
		}
	}
	for _, fn := range listeners {
		fn()
	}
	return err
}

func (r *ReviewController) playbackChanged() {
	// Read only the clock and file identity, avoiding a playlist clone per tick.
	info := r.core.Info
	info.mu.RLock()
	state, gen, pos := info.state.State, info.state.PlaybackGeneration, info.state.Position
	info.mu.RUnlock()
	if state == model.StateShuttingDown || state == model.StateShutDown {
		r.close()
		return
	}
	logReviewError(r.change(func(s *ReviewSnapshot) error {
		if gen != r.generation {
			r.generation = gen
			p := info.Snapshot()
			r.position = p.Position
			if resume := r.resume; resume != nil {
				r.resume = nil
				if resume.path == p.CurrentURL {
					m := r.core.MPV
					if err := m.Command("seek", number(resume.seconds), "absolute+exact"); err != nil {
						return err
					}
					if err := m.SetFlag("pause", resume.paused); err != nil {
						return err
					}
					return s.setPosition(resume.seconds)
				}
			}
			return r.setSource(s, nil, p.CurrentURL, p)
		}
		if pos == r.position {
			return errReviewUnchanged
		}
		r.position = pos
		if pos == s.ElapsedSec {
			return errReviewUnchanged
		}
		return s.setPosition(pos)
	}))
}

// PlaybackInfo deliberately debounces sub-100 ms changes for the Cinema OSC.
// Listen to the same mpv observation directly for single-frame movement.
func (r *ReviewController) playbackEvent(event string, args ...any) {
	if event != "mpv.property-change" || len(args) < 2 || args[0] != "time-pos" {
		return
	}
	if pos, ok := args[1].(float64); ok {
		logReviewError(r.change(func(s *ReviewSnapshot) error {
			if pos == s.ElapsedSec {
				return errReviewUnchanged
			}
			// The combined ebur128/astats filter emits one window every
			// 100 ms. Sample it only as playback advances, without a worker.
			if s.AudioMeterEnabled && time.Since(r.lastMeter) >= 100*time.Millisecond {
				r.lastMeter = time.Now()
				node, _ := r.core.MPV.GetNode("af-metadata/bee-ameter")
				if tags, ok := node.(map[string]any); ok {
					s.AudioMeterFrame = mpv.ParseAudioMeterFrame(s.AudioChannels, tags, nil)
				}
			}
			return s.setPosition(pos)
		}))
	}
}

func (r *ReviewController) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	r.offInfo()
	r.offEvents()
	r.listeners = nil
	reviewControllers.Delete(r.core)
	if r.core.MPV != nil {
		r.cleanupHooks()
	}
}

// CheckAutoSuggestStudio is a read-only check. Use SetSource to attach
// metadata after the caller chooses a clip.
func (r *ReviewController) CheckAutoSuggestStudio(probe *ffmpeg.ReviewProbeResult, path string) (bool, string) {
	if !r.core.deps.Config.Bool(config.KeyReviewAutoSuggestStudio) || r.Snapshot().WorkspaceMode == review.ModeStudio {
		return false, ""
	}
	in := review.AutoDetectInput{Path: path}
	if probe != nil {
		in.Codec, in.ColorTransfer, in.Tags = probe.CodecName, probe.ColorTransfer, probe.CameraMetadata
	} else {
		p := r.core.Info.Snapshot()
		if path == p.CurrentURL {
			in.Codec, in.Container = p.VideoCodec, p.FileFormat
		}
	}
	return review.ShouldSuggestStudioMode(in)
}

func (r *ReviewController) SetWorkspaceMode(mode review.WorkspaceMode) error {
	return r.change(func(s *ReviewSnapshot) error {
		switch mode {
		case review.ModeCinema, review.ModeStudio:
		default:
			return fmt.Errorf("invalid workspace %q", mode)
		}
		s.WorkspaceMode = mode
		if mode == review.ModeStudio {
			r.matchLUT(s)
			return r.applyColor(s)
		}
		return r.leaveStudio(s)
	})
}

// SetSource installs a probe result for A. Nil uses metadata from the current
// mpv file without starting ffprobe or retaining caller-owned maps.
func (r *ReviewController) SetSource(probe *ffmpeg.ReviewProbeResult, path string) error {
	return r.change(func(s *ReviewSnapshot) error {
		return r.setSource(s, probe, path, r.core.Info.Snapshot())
	})
}

func reviewSource(probe *ffmpeg.ReviewProbeResult, path string, fps float64, tags map[string]string) timecode.Source {
	primary := map[string]string{}
	if probe != nil {
		if probe.FPSNum > 0 && probe.FPSDen > 0 {
			fps = float64(probe.FPSNum) / float64(probe.FPSDen)
		}
		primary["timecode"] = probe.Timecode
		if primary["timecode"] == "" {
			primary["timecode"] = probe.ContainerTimecode
		}
		primary["reel_name"] = probe.ReelName
		if primary["reel_name"] == "" {
			primary["reel_name"] = probe.ContainerReelName
		}
		if tc := primary["timecode"]; probe.DropFrame && len(tc) == 11 && tc[8] == ':' {
			primary["timecode"] = tc[:8] + ";" + tc[9:]
		}
	}
	rate, err := timecode.RateFromFPS(fps, false)
	if err != nil {
		rate = timecode.Rate{Num: 24, Den: 1}
	}
	if probe != nil && probe.DropFrame && (rate.Num == 30000 || rate.Num == 60000) {
		rate.DropFrame = true
	}
	return timecode.Extract(rate, path, primary, tags)
}

func (r *ReviewController) setSource(s *ReviewSnapshot, probe *ffmpeg.ReviewProbeResult, path string, p Snapshot) error {
	if path == "" {
		path = p.CurrentURL
	}
	changed := path != s.Path
	if changed {
		if s.CompareActive {
			// A new playlist item must never inherit the old B file or wipe.
			if err := r.detachCompare(s); err != nil {
				return err
			}
		}
		s.clearMarks()
		s.TechLUTPath, s.CreativeLUTPath, s.LUTBypass = "", "", false
		r.autoLUT = false
		s.AudioMeterFrame = mpv.AudioMeterFrame{}
	}
	s.Path = path
	tags := map[string]string{}
	fps, channels := p.FPS, 0
	if m := r.core.MPV; m != nil && path != "" && path == p.CurrentURL {
		for _, name := range []string{"metadata", "video-params"} {
			node, _ := m.GetNode(name)
			fields, _ := node.(map[string]any)
			for k, v := range fields {
				tags[k] = fmt.Sprint(v)
			}
		}
		if hz, err := m.GetDouble("container-fps"); err == nil && hz > 0 {
			fps = hz
		}
		n, _ := m.GetInt("audio-params/channel-count")
		channels = int(n)
	}
	if fps <= 0 {
		fps = p.EstimatedFPS
	}
	s.SourceTC = reviewSource(probe, path, fps, tags)
	s.Rate = s.SourceTC.Timecode.Rate
	if probe != nil {
		for k, v := range probe.CameraMetadata {
			tags[k] = v
		}
		for k, v := range map[string]string{
			"color_transfer":     probe.ColorTransfer,
			"color_range":        probe.ColorRange,
			"color_space":        probe.ColorSpace,
			"color_primaries":    probe.ColorPrimaries,
			"pix_fmt":            probe.PixFmt,
			"chroma_subsampling": probe.ChromaSubsampling,
		} {
			if v != "" {
				tags[k] = v
			}
		}
		if probe.BitDepth > 0 {
			tags["bit_depth"] = strconv.Itoa(probe.BitDepth)
		}
		if len(probe.AudioStreams) > 0 && channels == 0 {
			channels = probe.AudioStreams[0].Channels
		}
	}
	if channels < 1 {
		channels = 2
	}
	channels = min(channels, 32)
	if changed || s.AudioChannels != channels {
		if err := r.clearChannels(s); err != nil {
			return err
		}
		s.AudioChannels = channels
		if s.AudioMeterEnabled {
			s.AudioMeterFrame = mpv.ParseAudioMeterFrame(channels, nil, nil)
		}
	}
	s.SourceColor = color.Probe(tags)
	if s.SourceColor.DetectedLog == "" {
		s.SourceColor.DetectedLog = lut.DetectLog(lut.Clip{Path: path})
		s.SourceColor.IsLog = s.SourceColor.IsLog || s.SourceColor.DetectedLog != ""
	}
	if err := s.setPosition(p.Position); err != nil {
		return err
	}
	if s.WorkspaceMode == review.ModeStudio {
		r.matchLUT(s)
		return r.applyColor(s)
	}
	return nil
}

func (r *ReviewController) matchLUT(s *ReviewSnapshot) {
	cfg := r.core.deps.Config
	if s.TechLUTPath != "" && !r.autoLUT {
		return
	}
	s.TechLUTPath = ""
	if profile := s.SourceColor.DetectedLog; profile != "" && cfg.Bool(config.KeyReviewAutoMatchLUT) {
		s.TechLUTPath = cfg.ReviewAutoMatchRules()[profile]
	}
	r.autoLUT = s.TechLUTPath != ""
}

func (s *ReviewSnapshot) setPosition(pos float64) error {
	frame, err := s.Rate.SecondsToFrames(max(0, pos))
	if err != nil {
		return err
	}
	start, err := s.SourceTC.Timecode.FrameNumber()
	if err != nil {
		return err
	}
	s.ElapsedSec, s.FrameNum, s.AbsoluteFrame = max(0, pos), frame, start+frame
	s.Timecode, err = timecode.FromFrames(s.AbsoluteFrame, s.Rate)
	return err
}

func (r *ReviewController) CycleTimecodeDisplay() error {
	return r.change(func(s *ReviewSnapshot) error {
		switch s.TimecodeDisplay {
		case config.TimecodeSource:
			s.TimecodeDisplay = config.TimecodeElapsed
		case config.TimecodeElapsed:
			s.TimecodeDisplay = config.TimecodeFrames
		default:
			s.TimecodeDisplay = config.TimecodeSource
		}
		return nil
	})
}

func (r *ReviewController) SeekTimecode(input string) error {
	s := r.Snapshot()
	jump, err := timecode.ParseJump(input, s.Rate)
	if err != nil {
		return err
	}
	frame := s.FrameNum + jump.Offset
	if !jump.Relative {
		target, _ := jump.Timecode.FrameNumber()
		start, _ := s.SourceTC.Timecode.FrameNumber()
		frame = target - start
		if frame < 0 {
			// A label after a midnight rollover can still be in this clip.
			last, _ := timecode.FromFrames(-1, s.Rate)
			end, _ := last.FrameNumber()
			frame += end + 1
			if _, dur := r.core.Info.currentMediaMetrics(); dur <= 0 {
				return errors.New("timecode precedes source")
			}
		}
	}
	seconds, err := s.Rate.FramesToSeconds(frame)
	if err != nil {
		return err
	}
	if _, dur := r.core.Info.currentMediaMetrics(); frame < 0 || dur > 0 && seconds >= dur {
		return errors.New("timecode outside source")
	}
	return r.core.SeekAbsolute(seconds, true)
}

func (s *ReviewSnapshot) clearMarks() {
	s.HasIn, s.HasOut = false, false
	s.InFrame, s.OutFrame = 0, 0
}

func (r *ReviewController) MarkIn() {
	_ = r.change(func(s *ReviewSnapshot) error {
		s.InFrame, s.HasIn = s.FrameNum, true
		if s.HasOut && s.OutFrame <= s.InFrame {
			s.OutFrame, s.HasOut = 0, false
		}
		return nil
	})
}

// MarkOut includes the current picture by storing the next frame boundary.
func (r *ReviewController) MarkOut() {
	_ = r.change(func(s *ReviewSnapshot) error {
		s.OutFrame, s.HasOut = s.FrameNum+1, true
		if s.HasIn && s.InFrame >= s.OutFrame {
			s.InFrame, s.HasIn = 0, false
		}
		return nil
	})
}

func (r *ReviewController) ClearInOut() {
	_ = r.change(func(s *ReviewSnapshot) error { s.clearMarks(); return nil })
}

// PendingSubclip returns a valid half-open range for store.CreateSubclip.
// The caller supplies the clip ID and optional descriptive fields.
func (s ReviewSnapshot) PendingSubclip() (store.Subclip, bool) {
	if !s.HasIn || !s.HasOut || s.InFrame < 0 || s.InFrame >= s.OutFrame || s.Rate.Validate() != nil {
		return store.Subclip{}, false
	}
	in, _ := s.Rate.FramesToSeconds(s.InFrame)
	out, _ := s.Rate.FramesToSeconds(s.OutFrame)
	return store.Subclip{InFrame: s.InFrame, OutFrame: s.OutFrame, InSec: in, OutSec: out}, true
}

// withHooks coordinates Studio and the existing standalone scopes preference.
// A headless client can supply an already running mpv without Core.Start.
func (r *ReviewController) withHooks(f func(*hdrScopesState) error) error {
	c := r.core
	c.lifecycleMu.Lock()
	p := c.mpvPrefs
	c.lifecycleMu.Unlock()
	if p == nil {
		return f(&r.localHooks)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("player preferences closed")
	}
	return f(&p.hdrScopes)
}

func (r *ReviewController) cleanupHooks() {
	m := r.core.MPV
	logReviewError(r.withHooks(func(h *hdrScopesState) error {
		for _, slot := range []*string{&h.comparison, &h.grade} {
			if *slot != "" {
				old := *slot
				if err := h.replaceHook(m, slot, "", nil); err != nil {
					// mpv may already have terminated.
					_ = os.Remove(old)
					*slot = ""
				}
			}
		}
		return nil
	}))
}

func (r *ReviewController) SetColorPreset(preset color.Preset) error {
	return r.change(func(s *ReviewSnapshot) error {
		if preset == "" {
			preset = color.PresetRec709Gamma24
		}
		s.ColorPreset = preset
		return r.applyColor(s)
	})
}

func (r *ReviewController) SetColorRange(levels color.RangeOverride) error {
	return r.change(func(s *ReviewSnapshot) error {
		if levels == "" {
			levels = color.RangeAuto
		}
		s.RangeOverride = levels
		return r.applyColor(s)
	})
}

func (r *ReviewController) applyColor(s *ReviewSnapshot) error {
	pipeline, err := s.ColorPreset.Pipeline(s.SourceColor, s.RangeOverride)
	if err != nil {
		return err
	}
	m := r.core.MPV
	if m == nil || s.WorkspaceMode != review.ModeStudio {
		return nil
	}
	native, data, err := s.grade()
	if err != nil && r.autoLUT && s.TechLUTPath != "" {
		// A library entry may point to removable storage. Keep the new
		// clip and its timecode usable even if that LUT disappeared.
		if _, loadErr := lut.ParseFile(s.TechLUTPath); loadErr != nil {
			logReviewError(loadErr)
			s.TechLUTPath, r.autoLUT = "", false
			native, data, err = s.grade()
		}
	}
	if err != nil {
		return err
	}
	err = r.withHooks(func(h *hdrScopesState) error {
		icc, err := m.GetString("options/icc-profile-auto")
		if err != nil {
			return err
		}
		levels, err := m.GetString("options/video-output-levels")
		if err != nil {
			return err
		}
		image, err := m.GetString("options/image-lut")
		if err != nil {
			return err
		}
		undo, err := m.ConfigureColorPipeline(mpv.ColorPipeline{
			TargetPrimaries: pipeline.TargetPrim, TargetTransfer: pipeline.TargetTRC, ToneMapping: pipeline.ToneMapping,
		})
		if err != nil {
			return err
		}
		restore := func() error {
			err := errors.Join(undo(), m.SetString("options/icc-profile-auto", icc),
				m.SetString("options/video-output-levels", levels), m.SetImageLUT(image))
			r.trackColorOptions()
			return err
		}
		if err = m.SetString("options/icc-profile-auto", mpvFlag(pipeline.ICCAuto)); err == nil {
			err = m.SetVideoRange(string(pipeline.RangeOverride))
		}
		if err == nil {
			err = h.installGrade(m, image, native, data)
		}
		if err != nil {
			return errors.Join(err, restore())
		}
		if r.restoreColor == nil {
			r.restoreColor = restore
		}
		r.trackColorOptions()
		h.outputPrimaries, h.outputTransfer = pipeline.TargetPrim, pipeline.TargetTRC
		return nil
	})
	if err == nil && r.core.deps.Config.Bool(config.KeyHdrScopesEnabled) {
		r.core.syncHDRScopes()
	}
	return err
}

// Called with the preference lock held. The render surface can change
// these options on a format switch. Its observer must restore the current
// workspace's values, including when returning to Cinema.
func (r *ReviewController) trackColorOptions() {
	if p := r.core.mpvPrefs; p != nil {
		for _, name := range []string{"icc-profile-auto", "tone-mapping"} {
			if _, tracked := p.colorOptions[name]; tracked {
				if v, err := r.core.MPV.GetString("options/" + name); err == nil {
					p.colorOptions[name] = v
				}
			}
		}
	}
}

func (r *ReviewController) SetTechnicalLUT(path string) error {
	return r.change(func(s *ReviewSnapshot) error {
		s.TechLUTPath = path
		if err := r.applyGrade(s); err != nil {
			return err
		}
		r.autoLUT = false
		return nil
	})
}

func (r *ReviewController) SetCreativeLUT(path string) error {
	return r.change(func(s *ReviewSnapshot) error {
		s.CreativeLUTPath = path
		return r.applyGrade(s)
	})
}

func (r *ReviewController) ToggleLUTBypass() error {
	return r.change(func(s *ReviewSnapshot) error { s.LUTBypass = !s.LUTBypass; return r.applyGrade(s) })
}

func (r *ReviewController) SetGrading(exposureEV, temp, tint, lutStrength float64, channelSolo compare.Channel) error {
	return r.change(func(s *ReviewSnapshot) error {
		s.ExposureEV, s.Temperature, s.Tint, s.LUTStrength, s.ChannelSolo = exposureEV, temp, tint, lutStrength, channelSolo
		return r.applyGrade(s)
	})
}

// Native image-lut handles one full-strength cube. An embedded MAIN pass
// keeps input and transformed samples available for mixing and .3dl grids.
// A LUT must never be mounted through both mechanisms.
func (s ReviewSnapshot) grade() (string, []byte, error) {
	g := compare.Grade{ExposureEV: s.ExposureEV, Temperature: s.Temperature, Tint: s.Tint, Strength: s.LUTStrength, Channel: s.ChannelSolo}
	var paths []string
	if !s.LUTBypass && s.LUTStrength != 0 {
		for _, path := range []string{s.TechLUTPath, s.CreativeLUTPath} {
			if path != "" {
				paths = append(paths, path)
			}
		}
	}
	var native string
	var data []byte
	neutral := s.ExposureEV == 0 && s.Temperature == 0 && s.Tint == 0 && (s.ChannelSolo == compare.RGB || s.ChannelSolo == "")
	if len(paths) == 1 && neutral && s.LUTStrength == 1 && strings.EqualFold(filepath.Ext(paths[0]), ".cube") {
		if _, err := lut.ParseFile(paths[0]); err != nil {
			return "", nil, err
		}
		native, paths = paths[0], nil
	}
	if len(paths) == 0 && (!neutral || !(s.LUTStrength >= 0 && s.LUTStrength <= 1)) {
		var err error
		if data, err = compare.GradeShader(g); err != nil {
			return "", nil, err
		}
	}
	for i, path := range paths {
		table, err := lut.ParseFile(path)
		if err != nil {
			return "", nil, err
		}
		g.LUT = &table
		g.Channel = s.ChannelSolo
		if i+1 < len(paths) {
			g.Channel = compare.RGB
		}
		pass, err := compare.GradeShader(g)
		if err != nil {
			return "", nil, err
		}
		if i > 0 {
			pass = bytes.ReplaceAll(pass, []byte("BEE_LUT"), []byte("BEE_LOOK"))
		}
		if i == 0 {
			data = pass
		} else {
			data = append(data, pass...)
		}
		g.ExposureEV, g.Temperature, g.Tint = 0, 0, 0
	}
	pipeline, err := s.ColorPreset.Pipeline(s.SourceColor, s.RangeOverride)
	if err != nil {
		return "", nil, err
	}
	if pipeline.GammaAdjust != 1 {
		data = fmt.Appendf(data, `//!HOOK OUTPUT
//!BIND HOOKED
//!DESC BeePlayer QuickTime preview

vec4 hook() {
    vec4 c = HOOKED_tex(HOOKED_pos);
    c.rgb = pow(max(c.rgb, vec3(0.0)), vec3(%.9f));
    return c;
}
`, pipeline.GammaAdjust)
	}
	return native, data, nil
}

func (r *ReviewController) applyGrade(s *ReviewSnapshot) error {
	native, data, err := s.grade()
	if err != nil {
		return err
	}
	m := r.core.MPV
	if m == nil || s.WorkspaceMode != review.ModeStudio {
		return nil
	}
	return r.withHooks(func(h *hdrScopesState) error {
		old, err := m.GetString("options/image-lut")
		if err != nil {
			return err
		}
		return h.installGrade(m, old, native, data)
	})
}

func (h *hdrScopesState) installGrade(m *mpv.Controller, old, native string, data []byte) error {
	if old != native {
		if err := m.SetImageLUT(native); err != nil {
			return err
		}
	}
	err := h.replaceHook(m, &h.grade, "grade", data)
	if err != nil && old != native {
		return errors.Join(err, m.SetImageLUT(old))
	}
	return err
}

func (r *ReviewController) leaveStudio(s *ReviewSnapshot) error {
	m := r.core.MPV
	if m == nil {
		return nil
	}
	if s.CompareActive {
		if err := r.stopCompare(s); err != nil {
			return err
		}
	}
	if err := r.clearMonitor(s); err != nil {
		return err
	}
	if s.ZoomLevel != 1 || s.PanX != 0 || s.PanY != 0 {
		if err := m.ResetPixelZoom(); err != nil {
			return err
		}
		s.ZoomLevel, s.PanX, s.PanY = 1, 0, 0
	}
	if s.ShuttleSpeed != 0 {
		if err := r.transport(s, 0); err != nil {
			return err
		}
	}
	if r.restoreColor == nil {
		return nil
	}
	err := r.withHooks(func(h *hdrScopesState) error {
		if err := h.replaceHook(m, &h.grade, "grade", nil); err != nil {
			return err
		}
		if err := r.restoreColor(); err != nil {
			return err
		}
		h.outputPrimaries, h.outputTransfer = "", ""
		r.restoreColor = nil
		return nil
	})
	if err == nil && r.core.deps.Config.Bool(config.KeyHdrScopesEnabled) {
		r.core.syncHDRScopes()
	}
	return err
}

func (r *ReviewController) ShuttleForward() error {
	return r.change(func(s *ReviewSnapshot) error { return r.transport(s, min(8, max(1, s.ShuttleSpeed*2))) })
}
func (r *ReviewController) ShuttleReverse() error {
	return r.change(func(s *ReviewSnapshot) error { return r.transport(s, max(-4, min(-1, s.ShuttleSpeed*2))) })
}
func (r *ReviewController) ShuttleStop() error {
	return r.change(func(s *ReviewSnapshot) error { return r.transport(s, 0) })
}

func (r *ReviewController) transport(s *ReviewSnapshot, speed float64) error {
	if err := r.core.requireMPV(); err != nil {
		return err
	}
	m := r.core.MPV
	if speed == 0 {
		if err := m.SetFlag("pause", true); err != nil {
			return err
		}
	}
	direction := "forward"
	if speed < 0 {
		direction = "backward"
	}
	if err := m.SetString("play-direction", direction); err != nil {
		return err
	}
	if err := m.SetDouble("speed", max(1, math.Abs(speed))); err != nil {
		return err
	}
	if speed != 0 {
		if err := m.SetFlag("pause", false); err != nil {
			return err
		}
	}
	s.ShuttleSpeed = speed
	return nil
}

// ShuttleSlowStep advances one picture per K+J/K+L key repeat.
func (r *ReviewController) ShuttleSlowStep(dir int) error {
	return r.StepFrame(min(1, max(-1, dir)))
}
func (r *ReviewController) StepFrame(delta int) error {
	if delta == 0 {
		return nil
	}
	if delta < -math.MaxInt32 || delta > math.MaxInt32 {
		return errors.New("frame step out of range")
	}
	return r.change(func(s *ReviewSnapshot) error {
		if err := r.transport(s, 0); err != nil {
			return err
		}
		return r.core.MPV.StepFrame(delta)
	})
}

// SetZoom uses mpv's linear scale relative to the fitted image (1 = fit).
func (r *ReviewController) SetZoom(scale float64) error {
	return r.change(func(s *ReviewSnapshot) error { s.ZoomLevel = scale; return r.zoom(s) })
}
func (r *ReviewController) SetPan(x, y float64) error {
	return r.change(func(s *ReviewSnapshot) error { s.PanX, s.PanY = x, y; return r.zoom(s) })
}
func (r *ReviewController) ResetZoom() error {
	return r.change(func(s *ReviewSnapshot) error { s.ZoomLevel, s.PanX, s.PanY = 1, 0, 0; return r.zoom(s) })
}
func (r *ReviewController) zoom(s *ReviewSnapshot) error {
	if err := r.core.requireMPV(); err != nil {
		return err
	}
	if err := r.core.MPV.SetPixelZoom(s.ZoomLevel, s.PanX, s.PanY); err != nil {
		return err
	}
	s.ZoomLevel = min(32, max(1.0/32, s.ZoomLevel))
	s.PanX, s.PanY = min(.5, max(-.5, s.PanX)), min(.5, max(-.5, s.PanY))
	return nil
}

func (r *ReviewController) SetAudioMeterEnabled(enabled bool) error {
	return r.change(func(s *ReviewSnapshot) error {
		if s.AudioMeterEnabled == enabled {
			return errReviewUnchanged
		}
		if err := r.core.requireMPV(); err != nil {
			return err
		}
		m := r.core.MPV
		if enabled {
			if err := m.Command("af", "add", mpv.BuildAudioMeterFilter(s.AudioChannels)); err != nil {
				return err
			}
			// mpv replaces matching labels in place. Move an existing
			// downmix behind the meter to retain all input channels.
			if s.AudioSoloMask|s.AudioMuteMask != 0 {
				if err := m.ClearChannelSolo(); err != nil {
					_ = m.Command("af", "remove", "@bee-ameter")
					return err
				}
				if err := m.SetChannelSolo(s.AudioChannels, s.AudioSoloMask, s.AudioMuteMask); err != nil {
					_ = m.Command("af", "remove", "@bee-ameter")
					return err
				}
			}
			s.AudioMeterFrame = mpv.ParseAudioMeterFrame(s.AudioChannels, nil, nil)
		} else {
			if err := m.Command("af", "remove", "@bee-ameter"); err != nil {
				return err
			}
			s.AudioMeterFrame = mpv.AudioMeterFrame{}
		}
		s.AudioMeterEnabled = enabled
		return nil
	})
}

// UpdateAudioMeter accepts the combined af-metadata/bee-ameter node as
// astats with a nil ebur128 map, or separately observed metadata nodes.
func (r *ReviewController) UpdateAudioMeter(astats, ebur128 map[string]any) {
	_ = r.change(func(s *ReviewSnapshot) error {
		if !s.AudioMeterEnabled {
			return errReviewUnchanged
		}
		s.AudioMeterFrame = mpv.ParseAudioMeterFrame(s.AudioChannels, astats, ebur128)
		return nil
	})
}

// Channel indices are zero-based and refer to the original input.
func (r *ReviewController) ToggleAudioSolo(ch int) error { return r.toggleChannel(ch, true) }
func (r *ReviewController) ToggleAudioMute(ch int) error { return r.toggleChannel(ch, false) }
func (r *ReviewController) toggleChannel(ch int, solo bool) error {
	return r.change(func(s *ReviewSnapshot) error {
		if ch < 0 || ch >= s.AudioChannels {
			return fmt.Errorf("invalid channel index %d", ch)
		}
		if err := r.core.requireMPV(); err != nil {
			return err
		}
		if solo {
			s.AudioSoloMask ^= 1 << ch
		} else {
			s.AudioMuteMask ^= 1 << ch
		}
		return r.core.MPV.SetChannelSolo(s.AudioChannels, s.AudioSoloMask, s.AudioMuteMask)
	})
}

// ClearAudioSolo restores the original mix, including any muted channels.
func (r *ReviewController) ClearAudioSolo() error {
	return r.change(r.clearChannels)
}

func (r *ReviewController) clearChannels(s *ReviewSnapshot) error {
	if s.AudioSoloMask|s.AudioMuteMask == 0 {
		return nil
	}
	if err := r.core.MPV.ClearChannelSolo(); err != nil {
		return err
	}
	s.AudioSoloMask, s.AudioMuteMask = 0, 0
	return nil
}

func (r *ReviewController) clearMonitor(s *ReviewSnapshot) error {
	if err := r.clearChannels(s); err != nil {
		return err
	}
	if s.AudioMeterEnabled {
		if err := r.core.MPV.Command("af", "remove", "@bee-ameter"); err != nil {
			return err
		}
		s.AudioMeterEnabled = false
		s.AudioMeterFrame = mpv.AudioMeterFrame{}
	}
	return nil
}

// Keep the reference geometry and track IDs from A. Once the packed
// graph is live, video-params describes the combined texture instead.
type compareInput struct {
	a, b, width, height int
	rate                timecode.Rate
	split, showB        any
}

type compareResume struct {
	path    string
	seconds float64
	paused  bool
}

func (r *ReviewController) StartCompare(pathB string, probeB *ffmpeg.ReviewProbeResult) error {
	return r.change(func(s *ReviewSnapshot) error {
		if err := r.core.requireMPV(); err != nil {
			return err
		}
		if s.CompareActive {
			return errors.New("stop the current comparison before selecting another clip")
		}
		if s.Path == "" || strings.TrimSpace(pathB) == "" {
			return errors.New("comparison requires two sources")
		}
		p := r.core.Info.Snapshot()
		ref := compareInput{a: max(1, p.VID), rate: s.Rate}
		ref.width, ref.height = p.VideoDisplaySize()
		ref.b = ref.a + 1
		for _, track := range p.VideoTracks {
			if !track.External {
				ref.b = max(ref.b, track.ID+1)
			}
		}
		srcB := reviewSource(probeB, pathB, float64(s.Rate.Num)/float64(s.Rate.Den), nil)
		if err := s.CompareSession.AlignSources(s.SourceTC, srcB); err != nil {
			return err
		}
		graph, err := s.CompareSession.LavfiComplex(ref.a, ref.b, ref.width, ref.height, ref.rate)
		if err != nil {
			return err
		}
		m := r.core.MPV
		node, err := m.GetNode("options/glsl-shader-opts")
		if err != nil {
			return err
		}
		opts, _ := node.(map[string]any)
		ref.split, ref.showB = opts["bee_split"], opts["bee_show_b"]
		r.comparison = ref
		if err = m.SetExternalCompareFile(pathB, graph); err != nil {
			return err
		}
		s.CompareActive, s.ComparePath = true, pathB
		if err = r.compareHook(s); err == nil {
			err = r.reloadCompare(s)
		}
		if err != nil {
			s.CompareActive = false
			return errors.Join(err, m.ClearExternalCompareFile(), r.compareHook(s))
		}
		return nil
	})
}

// external-files takes effect at load time. Re-open only the current
// playlist entry and restore its exact playhead after file-loaded.
func (r *ReviewController) reloadCompare(s *ReviewSnapshot) error {
	m := r.core.MPV
	index, err := m.GetInt("playlist-pos")
	if err != nil || index < 0 {
		return errors.New("no active playlist entry for comparison")
	}
	paused, err := m.GetFlag("pause")
	if err != nil {
		return err
	}
	if err = m.Command("playlist-play-index", strconv.FormatInt(index, 10)); err != nil {
		return err
	}
	r.resume = &compareResume{path: s.Path, seconds: s.ElapsedSec, paused: paused}
	return nil
}

func (r *ReviewController) StopCompare() error { return r.change(r.stopCompare) }

func (r *ReviewController) stopCompare(s *ReviewSnapshot) error {
	if !s.CompareActive {
		return nil
	}
	if err := r.detachCompare(s); err != nil {
		return err
	}
	return r.reloadCompare(s)
}

func (r *ReviewController) detachCompare(s *ReviewSnapshot) error {
	if err := r.core.MPV.ClearExternalCompareFile(); err != nil {
		return err
	}
	s.CompareActive, s.ComparePath = false, ""
	return r.compareHook(s)
}

// Only change our two uniforms. Keep other shaders' runtime parameters
// and put any pre-existing values back when leaving comparison.
func (r *ReviewController) compareParams(s *ReviewSnapshot) error {
	const name = "options/glsl-shader-opts"
	m := r.core.MPV
	node, err := m.GetNode(name)
	if err != nil {
		return err
	}
	opts, ok := node.(map[string]any)
	if !ok {
		return errors.New("invalid mpv shader parameters")
	}
	for k, v := range map[string]any{"bee_split": r.comparison.split, "bee_show_b": r.comparison.showB} {
		if v == nil {
			delete(opts, k)
		} else {
			opts[k] = v
		}
	}
	if s.CompareActive {
		switch s.CompareSession.Mode {
		case compare.ModeWipe:
			opts["bee_split"] = number(s.CompareSession.SplitPos)
		case compare.ModeToggle:
			opts["bee_show_b"] = "0"
			if s.CompareSession.ShowB {
				opts["bee_show_b"] = "1"
			}
		}
	}
	return m.SetNode(name, opts)
}

func (r *ReviewController) compareHook(s *ReviewSnapshot) error {
	var data []byte
	var err error
	if s.CompareActive {
		if data, err = s.CompareSession.Shader(); err != nil {
			return err
		}
	}
	if err = r.compareParams(s); err != nil {
		return err
	}
	err = r.withHooks(func(h *hdrScopesState) error {
		return h.replaceHook(r.core.MPV, &h.comparison, "compare", data)
	})
	if err != nil {
		return errors.Join(err, r.compareParams(&r.state))
	}
	return nil
}

func (r *ReviewController) adjustCompare(edit func(*compare.Session)) error {
	return r.change(func(s *ReviewSnapshot) error {
		before := s.CompareSession
		edit(&s.CompareSession)
		after := s.CompareSession
		if before == after {
			return errReviewUnchanged
		}
		if !s.CompareActive {
			_, err := after.Shader()
			return err
		}
		if before.SplitPos != after.SplitPos || before.ShowB != after.ShowB {
			if !(after.SplitPos >= 0 && after.SplitPos <= 1) {
				return errors.New("invalid comparison split")
			}
			return r.compareParams(s)
		}
		return r.compareHook(s)
	})
}

func (r *ReviewController) SetCompareMode(mode compare.Mode) error {
	return r.adjustCompare(func(s *compare.Session) { s.Mode = mode })
}
func (r *ReviewController) SetCompareOrientation(orientation compare.Orientation) error {
	return r.adjustCompare(func(s *compare.Session) { s.Orientation = orientation })
}
func (r *ReviewController) SetCompareSplit(pos float64) error {
	return r.adjustCompare(func(s *compare.Session) { s.SplitPos = pos })
}
func (r *ReviewController) SetCompareDiffGain(gain int) error {
	return r.adjustCompare(func(s *compare.Session) { s.DiffGain = gain })
}
func (r *ReviewController) ToggleCompareAB() error {
	return r.adjustCompare(func(s *compare.Session) { s.ShowB = !s.ShowB })
}

func (r *ReviewController) NudgeCompareOffset(deltaFrames int64) error {
	return r.change(func(s *ReviewSnapshot) error {
		if !s.CompareActive {
			return errors.New("comparison inactive")
		}
		s.CompareSession.FrameOffset += deltaFrames
		ref := r.comparison
		graph, err := s.CompareSession.LavfiComplex(ref.a, ref.b, ref.width, ref.height, ref.rate)
		if err != nil {
			return err
		}
		return r.core.MPV.SetExternalCompareFile(s.ComparePath, graph)
	})
}
