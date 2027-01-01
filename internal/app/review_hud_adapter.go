package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

// PlayerReviewSession belongs to one player window. Construct and use its
// actions on the UI thread. Player notifications are dispatched there too.
type PlayerReviewSession struct {
	HUD               *ui.Signal[uireview.HUDState]
	AudioMeter        *ui.Signal[mpv.AudioMeterFrame]
	Loupe             *ui.Signal[uireview.LoupeSample]
	Clip              *ui.Signal[*store.Clip]
	Markers           *ui.Signal[[]store.Marker]
	Subclips          *ui.Signal[[]store.Subclip]
	Draw              *uireview.DrawController
	StudioSuggestion  *ui.Signal[string]
	LastError         *ui.Signal[string]
	ChooseExportPath  ReviewExportPathFunc
	ChooseComparePath func() (string, error)
	ChooseLUTPath     func() (string, error)
	onSuggestion      func(string)
	onWorkspace       func(bool)
	onMarkersPane     func(bool)
	afterLoad         []func()

	core          *player.Core
	controller    *player.ReviewController
	service       *ReviewService
	ctx           context.Context
	cancel        context.CancelFunc
	closeOnce     sync.Once
	off           []func()
	queued        atomic.Bool
	reviewChanged atomic.Bool
	postToView    func(func()) bool
	scopes        *uireview.ScopesWindow

	path         string
	codecProfile string
	markerTicks  []uireview.TimelineMarkerTick
	generation   uint64
	loadStarted  bool
	suggestion   [4]string
	autoSuggest  bool
	cancelLoad   context.CancelFunc
	catalog      []lut.Entry
	guides       uireview.GuideConfig
	scopeOptions extman.HDRScopesOptions
	scopesActive bool
	fit          bool
}

func NewPlayerReviewSession(core *player.Core, service *ReviewService) *PlayerReviewSession {
	return newPlayerReviewSession(core, service, nil)
}

func newPlayerReviewSession(core *player.Core, service *ReviewService, postToView func(func()) bool) *PlayerReviewSession {
	ctx, cancel := context.WithCancel(context.Background())
	s := &PlayerReviewSession{
		postToView: postToView,
		core:       core, controller: core.Review(), fit: true, service: service, ctx: ctx, cancel: cancel,
		HUD: ui.NewSignalFunc(uireview.HUDState{}, nil), AudioMeter: ui.NewSignalFunc(mpv.AudioMeterFrame{}, nil),
		Loupe: ui.NewSignal(uireview.LoupeSample{}), Clip: ui.NewSignal[*store.Clip](nil),
		Markers: ui.NewSignalFunc[[]store.Marker](nil, nil), Subclips: ui.NewSignalFunc[[]store.Subclip](nil, nil),
		Draw: uireview.NewDrawController(), StudioSuggestion: ui.NewSignal(""), LastError: ui.NewSignal(""),
		ChooseExportPath: chooseReviewExportPath, ChooseComparePath: chooseReviewComparePath, ChooseLUTPath: chooseReviewLUTPath,
	}
	s.readPreferences()
	s.off = []func(){s.controller.OnChange(func() { s.changed(true) }), core.Info.OnChange(func() { s.changed(false) })}
	if cfg := service.cfg; cfg != nil {
		for _, key := range []config.Key{
			config.KeyReviewGuideAspect, config.KeyReviewGuideDimming, config.KeyReviewGuideSafeAction, config.KeyReviewGuideSafeTitle,
			config.KeyReviewGuideThirds, config.KeyReviewGuideCrosshair, config.KeyHdrScopesEnabled, config.KeyHdrScopesMode,
			config.KeyReviewScopesLayout, config.KeyReviewScopesScale, config.KeyReviewScopesTap, config.KeyReviewScopesComposite,
			config.KeyReviewLUTDirs, config.KeyReviewFavoriteLUTs, config.KeyReviewAutoSuggestStudio,
		} {
			s.off = append(s.off, cfg.Subscribe(key, func(k config.Key, _ any) {
				s.dispatch(func() {
					s.readPreferences()
					if k == config.KeyReviewLUTDirs || k == config.KeyReviewFavoriteLUTs {
						s.catalog = nil
					}
					s.refresh()
				})
			}))
		}
	}
	s.refresh()
	return s
}

func (s *PlayerReviewSession) Close() {
	var scopes *uireview.ScopesWindow
	s.closeOnce.Do(func() {
		s.cancel()
		s.afterLoad = nil
		for _, off := range s.off {
			off()
		}
		scopes = s.scopes
	})
	if scopes != nil {
		scopes.Hide()
	}
}

func (s *PlayerReviewSession) dispatch(fn func()) {
	run := func() {
		if s.ctx.Err() == nil {
			fn()
		}
	}
	if mygo.App.IsReady() {
		mygo.App.WhenReady(run)
	} else {
		run()
	}
}

func (s *PlayerReviewSession) changed(controller bool) {
	if controller {
		s.reviewChanged.Store(true)
	}
	if !s.queued.Swap(true) {
		// Both the clock and the review controller can notify from mpv's
		// event goroutine. Headless views also own a reactive graph.
		refresh := func() {
			s.queued.Store(false)
			if s.ctx.Err() == nil {
				s.refreshSnapshot(s.reviewChanged.Swap(false))
			}
		}
		if s.postToView != nil && !mygo.App.IsReady() && s.postToView(refresh) {
			return
		}
		s.dispatch(refresh)
	}
}

func (s *PlayerReviewSession) report(err error) {
	if err != nil && s.ctx.Err() == nil {
		s.LastError.Set(err.Error())
		mediaWarning("player review", err)
	}
}

func (s *PlayerReviewSession) refresh() { s.refreshSnapshot(true) }

func (s *PlayerReviewSession) refreshSnapshot(controllerReady bool) {
	p, r := *s.core.Info.Published(), s.controller.Snapshot()
	if p.State == model.StateShuttingDown || p.State == model.StateShutDown {
		s.Close()
		return
	}
	// PlaybackInfo listeners run in unspecified order. Let the controller
	// install its new source first so its default clock cannot overwrite
	// the rich probe we are about to attach, including on a same-URL reload.
	if p.PlaybackGeneration != s.generation && (!controllerReady || p.CurrentURL != "" && p.CurrentURL != r.Path) {
		return
	}
	path := firstNonempty(p.CurrentURL, r.Path)
	if path != s.path || s.generation != p.PlaybackGeneration {
		if s.cancelLoad != nil {
			s.cancelLoad()
		}
		// The initial file-loaded event advances the generation after
		// openURLs has already exposed the path in StateLoading.
		if path != s.path || s.loadStarted {
			s.afterLoad = nil
		}
		s.suggestion = [4]string{}
		s.path, s.generation, s.loadStarted = path, p.PlaybackGeneration, false
		s.codecProfile = ""
		s.Clip.Set(nil)
		s.setMarkers(nil)
		s.Subclips.Set(nil)
		s.Loupe.Set(uireview.LoupeSample{})
		_ = s.Draw.LoadJSON("")
		s.LastError.Set("")
	}
	if s.onWorkspace != nil && r.WorkspaceMode != s.HUD.Peek().WorkspaceMode {
		s.onWorkspace(r.WorkspaceMode == review.ModeStudio)
	}
	if r.WorkspaceMode == review.ModeStudio {
		s.setSuggestion("")
		s.suggestion = [4]string{}
		if s.catalog == nil {
			s.catalog = append([]lut.Entry{}, s.service.catalog()...)
		}
		if path != "" && p.State != model.StateLoading && s.Clip.Peek() == nil && !s.loadStarted {
			s.loadStarted = true
			s.beginLoad(p, path)
			r = s.controller.Snapshot()
		}
	} else {
		s.afterLoad = nil
		if s.cancelLoad != nil {
			s.cancelLoad()
			s.cancelLoad = nil
			s.loadStarted = false
		}
		// Re-evaluate when mpv fills in the tags, never on every clock tick.
		// Cinema needs neither the review database nor a catalog scan.
		transfer := firstNonempty(string(r.SourceColor.DetectedLog), r.SourceColor.Transfer)
		key := [4]string{path, p.VideoCodec, p.FileFormat, transfer}
		if !s.autoSuggest || path == "" {
			s.suggestion = [4]string{}
			s.setSuggestion("")
		} else if key != s.suggestion {
			s.suggestion = key
			_, why := review.ShouldSuggestStudioMode(review.AutoDetectInput{Path: path, Codec: p.VideoCodec, Container: p.FileFormat, ColorTransfer: transfer})
			s.setSuggestion(why)
		}
	}
	s.publishHUD(p, r)
}

func (s *PlayerReviewSession) beginLoad(p player.Snapshot, playback string) {
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancelLoad = cancel
	id, name := s.service.playbackIdentity(playback)
	load := func(worker context.Context) {
		probeCtx, stop := context.WithTimeout(worker, 30*time.Second)
		clip, probe, err := s.service.ProbeClip(probeCtx, id, name)
		stop()
		s.dispatch(func() {
			now := s.core.Info.Snapshot()
			if ctx.Err() != nil || now.PlaybackGeneration != p.PlaybackGeneration || now.CurrentURL != p.CurrentURL {
				return
			}
			if err != nil {
				s.report(err)
			}
			pending := s.afterLoad
			s.afterLoad = nil
			if clip == nil {
				return
			}
			s.report(s.attach(clip, probe, playback, now))
			if s.Clip.Peek() != nil {
				for _, run := range pending {
					run()
				}
			}
		})
	}
	// Headless clients have no main loop. Complete the transition inline.
	if mygo.App.IsReady() {
		s.service.runBrowse(ctx, load)
	} else {
		load(ctx)
	}
}

func (s *ReviewService) playbackIdentity(playback string) (string, string) {
	s.mu.Lock()
	origin, ok := s.origins[playback]
	s.mu.Unlock()
	if ok {
		return origin.sourceID, origin.remotePath
	}
	if u, err := url.Parse(playback); err == nil && u.Scheme == "file" {
		playback = filepath.FromSlash(u.Path)
	}
	return "local", playback
}

func (s *PlayerReviewSession) attach(clip *store.Clip, probe *ffmpeg.ReviewProbeResult, playback string, p player.Snapshot) error {
	if probe != nil {
		s.codecProfile = probe.Profile
	}
	if probe == nil && clip.FPSNum > 0 {
		m := clip.TechMeta
		probe = &ffmpeg.ReviewProbeResult{Timecode: clip.StartTC, ReelName: clip.ReelName, FPSNum: int(clip.FPSNum), FPSDen: int(clip.FPSDen),
			DropFrame: clip.DropFrame, CodecName: m.Codec, BitDepth: m.BitDepth, ChromaSubsampling: m.ChromaSubsampling,
			ColorPrimaries: m.ColorPrimaries, ColorTransfer: m.ColorTransfer, ColorRange: m.ColorRange}
	}
	r := s.controller.Snapshot()
	if probe != nil || r.Path != playback {
		if err := s.controller.SetSource(probe, playback); err != nil {
			return err
		}
		r = s.controller.Snapshot()
	}
	if (clip.TechMeta.DurationSec <= 0 && p.Duration > 0) || clip.FPSNum == 0 || (clip.StartTC == "" && r.SourceTC.HasTimecode) {
		err := s.service.update(s.ctx, []string{clip.ID}, func(db *store.Store) error {
			c, err := db.GetClip(s.ctx, clip.ID)
			if err != nil {
				return err
			}
			if c.TechMeta.DurationSec <= 0 {
				c.TechMeta.DurationSec = max(0, p.Duration)
			}
			if c.TechMeta.Width == 0 {
				c.TechMeta.Width, c.TechMeta.Height = p.VideoWidth, p.VideoHeight
			}
			if c.TechMeta.Codec == "" {
				c.TechMeta.Codec = p.VideoCodec
			}
			if c.FPSNum == 0 {
				c.FPSNum, c.FPSDen, c.DropFrame = int64(r.Rate.Num), int64(r.Rate.Den), r.Rate.DropFrame
			}
			if c.StartTC == "" && r.SourceTC.HasTimecode {
				c.StartTC, c.ReelName = r.SourceTC.Timecode.String(), r.SourceTC.ReelName
			}
			return db.UpsertClip(s.ctx, c)
		})
		s.report(err)
	}
	if err := s.reload(clip.ID); err != nil {
		return err
	}
	clip = s.Clip.Peek()
	if r.WorkspaceMode != review.ModeStudio {
		return nil
	}
	path := clip.AssignedLUT
	if path == "" && r.TechLUTPath == "" && s.service.cfg.Bool(config.KeyReviewAutoMatchLUT) {
		m := clip.TechMeta
		input := lut.Clip{Path: clip.Path, Camera: m.CameraVendor + " " + m.CameraModel, Transfer: m.ColorTransfer}
		if probe != nil {
			input.Tags = probe.CameraMetadata
		}
		path = s.service.Matcher().Match(input, s.catalog)
	}
	if path != "" && path != r.TechLUTPath {
		return s.controller.SetTechnicalLUT(path)
	}
	return nil
}

func reviewBase(path string) string {
	if path == "" {
		return ""
	}
	if strings.Contains(path, "://") {
		if u, err := url.Parse(path); err == nil {
			path = u.Path
		}
	}
	return filepath.Base(path)
}

// Keep the stored ffprobe codec name intact for exact database filters.
func reviewCodecLabel(codec, profile string) string {
	switch strings.ToLower(codec) {
	case "h264", "avc":
		return "H.264"
	case "hevc", "h265":
		return "HEVC"
	case "prores":
		switch strings.ToLower(profile) {
		case "proxy":
			return "ProRes 422 Proxy"
		case "lt":
			return "ProRes 422 LT"
		case "standard", "422":
			return "ProRes 422"
		case "hq":
			return "ProRes 422 HQ"
		case "4444":
			return "ProRes 4444"
		case "xq", "4444 xq":
			return "ProRes 4444 XQ"
		}
		return "ProRes"
	}
	return codec
}

func (s *PlayerReviewSession) publishHUD(p player.Snapshot, r player.ReviewSnapshot) {
	h := s.HUD.Peek()
	h.WorkspaceMode = r.WorkspaceMode
	h.ClipName = firstNonempty(reviewBase(s.path), p.Title)
	h.Timecode, h.ElapsedSec, h.DurationSec, h.FrameNum = r.Timecode.String(), r.ElapsedSec, p.Duration, r.FrameNum
	h.Rate, h.SourceTC = r.Rate, r.SourceTC
	h.DisplayMode = uireview.TCDisplaySource
	switch r.TimecodeDisplay {
	case config.TimecodeFrames:
		h.DisplayMode = uireview.TCDisplayFrames
	case config.TimecodeElapsed:
		h.DisplayMode = uireview.TCDisplayElapsed
	}
	h.Playing, h.ShuttleSpeed = p.State == model.StatePlaying, r.ShuttleSpeed
	h.VideoWidth, h.VideoHeight = p.VideoWidth, p.VideoHeight
	h.CodecLabel = p.VideoCodec
	if clip := s.Clip.Peek(); clip != nil {
		h.ClipName = reviewBase(clip.Path)
		h.CodecLabel = firstNonempty(clip.TechMeta.Codec, h.CodecLabel)
		if h.VideoWidth == 0 {
			h.VideoWidth, h.VideoHeight = clip.TechMeta.Width, clip.TechMeta.Height
		}
		if h.DurationSec == 0 {
			h.DurationSec = clip.TechMeta.DurationSec
		}
	}
	h.ClipTitle, h.ClipCodec = h.ClipName, reviewCodecLabel(h.CodecLabel, s.codecProfile)
	h.ClipWidth, h.ClipHeight = h.VideoWidth, h.VideoHeight
	h.FPSLabel = strconv.Itoa(r.Rate.Num)
	if r.Rate.Den > 1 {
		h.FPSLabel = fmt.Sprintf("%.3f", float64(r.Rate.Num)/float64(r.Rate.Den))
	}
	h.HasIn, h.HasOut, h.InFrame, h.OutFrame = r.HasIn, r.HasOut, r.InFrame, r.OutFrame
	h.InSec, _ = r.Rate.FramesToSeconds(r.InFrame)
	h.OutSec, _ = r.Rate.FramesToSeconds(r.OutFrame)
	h.ColorPreset, h.RangeOverride, h.SourceColor = r.ColorPreset, r.RangeOverride, r.SourceColor
	h.TechLUTPath, h.TechLUTName = r.TechLUTPath, reviewBase(r.TechLUTPath)
	h.CreativeLUTPath, h.CreativeLUTName = r.CreativeLUTPath, reviewBase(r.CreativeLUTPath)
	h.LUTBypass, h.LUTStrength, h.LUTLibrary = r.LUTBypass, r.LUTStrength, s.catalog
	h.ExposureEV, h.Temperature, h.Tint, h.ChannelSolo = r.ExposureEV, r.Temperature, r.Tint, r.ChannelSolo
	h.ZoomLevel, h.PanX, h.PanY = r.ZoomLevel, r.PanX, r.PanY
	if s.fit && h.ZoomLevel == 1 {
		h.ZoomLevel = 0
	}
	h.Guides = s.guides
	h.CompareActive, h.CompareSession = r.CompareActive, r.CompareSession
	h.CompareNameA, h.CompareNameB = h.ClipName, reviewBase(r.ComparePath)
	h.ScopesActive, h.ScopesOptions = s.scopesActive, s.scopeOptions
	h.ScopesModes = uireview.EffectiveScopeModes(h.ScopesOptions, nil)
	prim, trc := r.SourceColor.Primaries, r.SourceColor.Transfer
	if h.ScopesOptions.Tap == extman.ScopeTapPostLUT {
		if pipe, err := r.ColorPreset.Pipeline(r.SourceColor, r.RangeOverride); err == nil {
			prim, trc = pipe.TargetPrim, pipe.TargetTRC
		}
	}
	switch strings.ToLower(prim) {
	case "bt.2020", "bt2020", "bt.2100":
		h.ScopesOptions.Primaries = extman.HDRPrimariesBT2020
	case "display-p3", "dci-p3", "p3-d65", "display p3":
		h.ScopesOptions.Primaries = extman.HDRPrimariesP3D65
	}
	switch strings.ToLower(trc) {
	case "pq":
		h.ScopesOptions.Transfer = extman.HDRTransferPQ
	case "hlg":
		h.ScopesOptions.Transfer = extman.HDRTransferHLG
	}
	h.AudioMeterEnabled, h.AudioMeterFrame = r.AudioMeterEnabled, r.AudioMeterFrame
	h.AudioSoloMask, h.AudioMuteMask = r.AudioSoloMask, r.AudioMuteMask
	h.DrawActive, h.Loupe = s.Draw.State.Peek().Active, s.Loupe.Peek()
	h.MarkerCount, h.TimelineMarkers = len(s.markerTicks), s.markerTicks
	s.AudioMeter.Set(r.AudioMeterFrame)
	s.HUD.Set(h)
}

var reviewScopeNames = []string{"luminance", "false-color", "gamut", "waveform", "parade", "vectorscope", "histogram"}

func (s *PlayerReviewSession) readPreferences() {
	cfg := s.service.cfg
	s.autoSuggest = cfg.Bool(config.KeyReviewAutoSuggestStudio)
	g := cfg.ReviewGuides()
	s.guides = uireview.GuideConfig{Aspect: uireview.GuideAspect(g.Aspect), DimOpacity: float32(g.Dimming), ActionSafe: g.SafeAction, TitleSafe: g.SafeTitle, Thirds: g.Thirds, Crosshair: g.Crosshair}
	sc := cfg.ReviewScopes()
	s.scopesActive = cfg.Bool(config.KeyHdrScopesEnabled)
	opts := extman.HDRScopesOptions{Transfer: extman.HDRTransferSDR, Primaries: extman.HDRPrimariesBT709}
	if sc.Layout == "canvas" {
		opts.Layout = extman.ScopeLayoutFullCanvas
	}
	if sc.Tap == "post-lut" {
		opts.Tap = extman.ScopeTapPostLUT
	}
	if sc.Scale == "ire" {
		opts.FalseColorScale = extman.FalseColorIRE
	}
	if i := slices.Index(reviewScopeNames, cfg.String(config.KeyHdrScopesMode)); i >= 0 {
		opts.Mode = extman.HDRScopeMode(i)
	}
	for _, name := range sc.Composite {
		if i := slices.Index(reviewScopeNames, name); i >= 0 && !slices.Contains(opts.Scopes, extman.HDRScopeMode(i)) {
			opts.Scopes = append(opts.Scopes, extman.HDRScopeMode(i))
		}
	}
	s.scopeOptions = opts
}

func (s *PlayerReviewSession) set(key config.Key, value any) {
	if s.service.cfg == nil {
		s.report(fs.ErrInvalid)
		return
	}
	s.report(s.service.cfg.Set(key, value))
}

func (s *PlayerReviewSession) updateGuides(g uireview.GuideConfig) {
	s.set(config.KeyReviewGuideAspect, g.Aspect)
	s.set(config.KeyReviewGuideDimming, g.DimOpacity)
	s.set(config.KeyReviewGuideSafeAction, g.ActionSafe)
	s.set(config.KeyReviewGuideSafeTitle, g.TitleSafe)
	s.set(config.KeyReviewGuideThirds, g.Thirds)
	s.set(config.KeyReviewGuideCrosshair, g.Crosshair)
}

func (s *PlayerReviewSession) updateScopes(o extman.HDRScopesOptions, modes []extman.HDRScopeMode) {
	var names []string
	for _, mode := range uireview.EffectiveScopeModes(o, modes) {
		if mode < 0 || int(mode) >= len(reviewScopeNames) {
			s.report(fs.ErrInvalid)
			return
		}
		names = append(names, reviewScopeNames[mode])
	}
	layout, tap, scale := "corner", "pre-lut", "nits"
	if o.Layout == extman.ScopeLayoutFullCanvas {
		layout = "canvas"
	}
	if o.Tap == extman.ScopeTapPostLUT {
		tap = "post-lut"
	}
	if o.FalseColorScale == extman.FalseColorIRE {
		scale = "ire"
	}
	s.set(config.KeyHdrScopesMode, names[0])
	s.set(config.KeyReviewScopesComposite, names)
	s.set(config.KeyReviewScopesLayout, layout)
	s.set(config.KeyReviewScopesTap, tap)
	s.set(config.KeyReviewScopesScale, scale)
}

func (s *PlayerReviewSession) SetLoupeSample(sample uireview.LoupeSample) {
	s.Loupe.Set(sample)
	h := s.HUD.Peek()
	h.Loupe = sample
	s.HUD.Set(h)
}

// Build a detached slice only when the marker list changes. Playback updates
// can reuse it without copying drawings or mutating previous HUD snapshots.
func (s *PlayerReviewSession) setMarkers(markers []store.Marker) {
	rate := s.controller.Snapshot().Rate
	ticks := make([]uireview.TimelineMarkerTick, len(markers))
	for i, m := range markers {
		sec := m.TimeSec
		if sec == 0 && m.FrameNum > 0 {
			sec, _ = rate.FramesToSeconds(m.FrameNum)
		}
		ticks[i] = uireview.TimelineMarkerTick{
			ID: m.ID, FrameNum: m.FrameNum, TimeSec: sec,
			ColorLabel: m.ColorLabel, Category: m.Category, Body: m.Body,
		}
	}
	s.markerTicks = ticks
	s.Markers.Set(markers)
}

func (s *PlayerReviewSession) reload(id string) error {
	db, err := s.service.Store()
	if err != nil {
		return err
	}
	clip, err := db.GetClip(s.ctx, id)
	if err != nil {
		return err
	}
	markers, err := db.ListMarkers(s.ctx, id)
	if err != nil {
		return err
	}
	subs, err := db.ListSubclips(s.ctx, id)
	if err != nil {
		return err
	}
	s.Clip.Set(&clip)
	s.setMarkers(markers)
	s.Subclips.Set(subs)
	s.publishHUD(*s.core.Info.Published(), s.controller.Snapshot())
	return nil
}

func (s *PlayerReviewSession) current() (*store.Clip, error) {
	if s.ctx.Err() != nil {
		return nil, fs.ErrClosed
	}
	c := s.Clip.Peek()
	if c == nil {
		return nil, errors.New("no active review clip")
	}
	p := s.core.Info.Snapshot()
	if p.PlaybackGeneration != s.generation || p.CurrentURL != "" && p.CurrentURL != s.path {
		return nil, errors.New("review clip changed")
	}
	return c, nil
}

func (s *PlayerReviewSession) edit(fn func(*store.Store, string) error) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	err = s.service.update(s.ctx, []string{c.ID}, func(db *store.Store) error { return fn(db, c.ID) })
	// An optional sidecar may be read-only even though SQLite committed.
	return errors.Join(err, s.reload(c.ID))
}
func (s *PlayerReviewSession) SetRating(n int) error {
	return s.edit(func(db *store.Store, id string) error { return db.SetRating(s.ctx, id, n) })
}
func (s *PlayerReviewSession) SetColorLabel(label string) error {
	return s.edit(func(db *store.Store, id string) error { return db.SetColorLabel(s.ctx, id, label) })
}
func (s *PlayerReviewSession) ToggleRejected() error {
	c, err := s.current()
	if err != nil {
		return err
	}
	return errors.Join(s.service.toggleRejected(s.ctx, c.ID), s.reload(c.ID))
}

func (s *PlayerReviewSession) saveSubclip(sub store.Subclip) error {
	return s.edit(func(db *store.Store, id string) error {
		sub.ClipID = id
		_, err := db.CreateSubclip(s.ctx, sub)
		return err
	})
}
func (s *PlayerReviewSession) CreateSubclip() error {
	sub, ok := s.controller.Snapshot().PendingSubclip()
	if !ok {
		return errors.New("set both review marks before saving a selection")
	}
	return s.saveSubclip(sub)
}
func (s *PlayerReviewSession) CreateSubclipFromTranscript(startSec, endSec float64, text string) error {
	rate := s.controller.Snapshot().Rate
	in, err := rate.SecondsToFrames(startSec)
	if err != nil {
		return err
	}
	out, err := rate.SecondsToFrames(endSec)
	if err != nil {
		return err
	}
	if startSec < 0 || endSec <= startSec || in >= out {
		return fmt.Errorf("invalid transcript selection: %w", fs.ErrInvalid)
	}
	return s.saveSubclip(store.Subclip{InSec: startSec, OutSec: endSec, InFrame: in, OutFrame: out, Notes: text})
}

func (s *PlayerReviewSession) createMarker(m store.Marker) error {
	return s.edit(func(db *store.Store, id string) error {
		m.ClipID = id
		_, err := db.CreateMarker(s.ctx, m)
		return err
	})
}

func (s *PlayerReviewSession) QuickMarker() error {
	raw, err := s.Draw.ExportJSON()
	if err != nil {
		return err
	}
	return s.quickMarker(raw)
}

func (s *PlayerReviewSession) quickMarker(raw string) error {
	r := s.controller.Snapshot()
	err := s.createMarker(store.Marker{FrameNum: r.FrameNum, TimeSec: r.ElapsedSec, DrawingJSON: raw})
	if err == nil && raw != "" {
		err = s.Draw.LoadJSON("")
	}
	return err
}

func (s *PlayerReviewSession) ExportClip(ctx context.Context, format uireview.ExportFormat, destPath string, remap map[string]string) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	return s.service.ExportBundle(ctx, format, reviewBase(c.Path), []store.Clip{*c}, destPath, remap)
}

func (s *PlayerReviewSession) MarkersPaneActions() uireview.MarkersPaneActions {
	return uireview.MarkersPaneActions{
		OnSeekToFrame: func(frame int64, sec float64) {
			if frame > 0 {
				sec, _ = s.controller.Snapshot().Rate.FramesToSeconds(frame)
			}
			s.report(s.core.SeekAbsolute(sec, true))
		},
		OnCreateMarker: func(m store.Marker) { s.report(s.createMarker(m)) },
		OnToggleResolved: func(id string, resolved bool) {
			s.report(s.edit(func(db *store.Store, clipID string) error {
				if !s.ownsMarker(id, clipID) {
					return fs.ErrNotExist
				}
				return db.SetMarkerResolved(s.ctx, id, resolved)
			}))
		},
		OnDeleteMarker: func(id string) {
			s.report(s.edit(func(db *store.Store, clipID string) error {
				if !s.ownsMarker(id, clipID) {
					return fs.ErrNotExist
				}
				return db.DeleteMarker(s.ctx, id)
			}))
		},
		OnDeleteSubclip: func(id string) {
			s.report(s.edit(func(db *store.Store, clipID string) error {
				if !slices.ContainsFunc(s.Subclips.Peek(), func(sub store.Subclip) bool { return sub.ID == id && sub.ClipID == clipID }) {
					return fs.ErrNotExist
				}
				return db.DeleteSubclip(s.ctx, id)
			}))
		},
		OnExport: func(format uireview.ExportFormat) {
			dest, err := s.ChooseExportPath(format, s.HUD.Peek().ClipName)
			if err == nil && dest != "" {
				err = s.ExportClip(s.ctx, format, dest, nil)
			}
			s.report(err)
		},
	}
}

func (s *PlayerReviewSession) ownsMarker(id, clipID string) bool {
	return slices.ContainsFunc(s.Markers.Peek(), func(m store.Marker) bool { return m.ID == id && m.ClipID == clipID })
}

func chooseReviewComparePath() (string, error) {
	if !mygo.App.IsReady() {
		return "", errors.New("select a comparison clip")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: i18n.T("review.compare.open")})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (s *PlayerReviewSession) toggleCompare() error {
	if s.controller.Snapshot().CompareActive {
		return s.controller.StopCompare()
	}
	return s.openCompareFile()
}

func (s *PlayerReviewSession) openCompareFile() error {
	path, err := s.ChooseComparePath()
	if err != nil || path == "" {
		return err
	}
	s.compareFile(path)
	return nil
}

func (s *PlayerReviewSession) compareFile(path string) {
	if path != "" && s.enterStudio() {
		s.withClip(func() { s.report(s.startCompare(path)) })
	}
}

func (s *PlayerReviewSession) startCompare(path string) error {
	_, probe, err := s.service.ProbeClip(s.ctx, "local", path)
	if err != nil {
		return err
	}
	if s.controller.Snapshot().CompareActive {
		if err := s.controller.StopCompare(); err != nil {
			return err
		}
	}
	return s.controller.StartCompare(path, probe)
}

func (s *PlayerReviewSession) updateCompare(next compare.Session) {
	c := s.controller
	prev := c.Snapshot().CompareSession
	if next.Mode != prev.Mode {
		s.report(c.SetCompareMode(next.Mode))
	}
	if next.Orientation != prev.Orientation {
		s.report(c.SetCompareOrientation(next.Orientation))
	}
	if next.SplitPos != prev.SplitPos {
		s.report(c.SetCompareSplit(next.SplitPos))
	}
	if next.DiffGain != prev.DiffGain {
		s.report(c.SetCompareDiffGain(next.DiffGain))
	}
	if next.ShowB != prev.ShowB {
		s.report(c.ToggleCompareAB())
	}
	if next.FrameOffset != prev.FrameOffset {
		s.report(c.NudgeCompareOffset(next.FrameOffset - prev.FrameOffset))
	}
}

func (s *PlayerReviewSession) HUDActions() uireview.HUDActions {
	c := s.controller
	run := func(fn func() error) func() {
		return func() {
			if s.ctx.Err() == nil {
				s.report(fn())
			}
		}
	}
	// Pan and zoom are direct UI gestures. A headless host can query
	// the resulting viewport before it pumps the next playback update.
	viewport := func(err error) {
		s.report(err)
		if err == nil && !mygo.App.IsReady() && s.queued.Load() && s.ctx.Err() == nil {
			s.refresh()
		}
	}
	zoom := func(scale float64) {
		s.fit = scale == 0
		if s.fit {
			viewport(c.ResetZoom())
		} else {
			viewport(c.SetZoom(scale))
		}
	}
	grade := func(edit func(*player.ReviewSnapshot)) {
		v := c.Snapshot()
		edit(&v)
		s.report(c.SetGrading(v.ExposureEV, v.Temperature, v.Tint, v.LUTStrength, v.ChannelSolo))
	}
	return uireview.HUDActions{
		OnSwitchMode:           func(mode review.WorkspaceMode) { s.report(c.SetWorkspaceMode(mode)) },
		OnCycleTimecodeDisplay: run(c.CycleTimecodeDisplay),
		OnSeekSeconds: func(sec float64) {
			if s.ctx.Err() != nil || math.IsNaN(sec) || math.IsInf(sec, 0) {
				return
			}
			if duration := s.HUD.Peek().DurationSec; duration > 0 {
				sec = min(sec, duration)
			}
			s.report(s.core.SeekAbsolute(max(0, sec), true))
		},
		OnUpdateClipNotes: func(notes string) {
			s.withClip(func() {
				s.report(s.edit(func(db *store.Store, id string) error { return db.UpdateNotes(s.ctx, id, notes) }))
			})
		},
		OnJumpTimecode: func(j timecode.Jump) {
			input := j.Timecode.String()
			if j.Relative {
				input = fmt.Sprintf("%+d", j.Offset)
			}
			s.report(c.SeekTimecode(input))
		},
		OnShuttleReverse: run(c.ShuttleReverse), OnShuttleStop: run(c.ShuttleStop), OnShuttleForward: run(c.ShuttleForward),
		OnStepFrame: func(delta int) { s.report(c.StepFrame(delta)) },
		OnMarkIn:    c.MarkIn, OnMarkOut: c.MarkOut, OnClearInOut: c.ClearInOut,
		OnSaveSubclip: run(s.CreateSubclip), OnQuickMarker: run(s.QuickMarker),
		OnSelectColorPreset:   func(p color.Preset) { s.report(c.SetColorPreset(p)) },
		OnSelectRangeOverride: func(levels color.RangeOverride) { s.report(c.SetColorRange(levels)) },
		OnSelectTechLUT: func(path string) {
			if err := c.SetTechnicalLUT(path); err != nil {
				s.report(err)
				return
			}
			if s.Clip.Peek() != nil {
				s.report(s.edit(func(db *store.Store, id string) error { return db.SetAssignedLUT(s.ctx, id, path) }))
			}
		},
		OnSelectCreativeLUT: func(path string) { s.report(c.SetCreativeLUT(path)) },
		OnToggleLUTBypass:   run(c.ToggleLUTBypass),
		OnToggleLUTFavorite: func(path string, fav bool) {
			lib := s.service.LUTLibrary()
			lib.SetFavorite(path, fav)
			s.set(config.KeyReviewFavoriteLUTs, lib.Favorites)
		},
		OnSetExposureEV:  func(ev float64) { grade(func(v *player.ReviewSnapshot) { v.ExposureEV = ev }) },
		OnSetTemperature: func(temp float64) { grade(func(v *player.ReviewSnapshot) { v.Temperature = temp }) },
		OnSetTint:        func(tint float64) { grade(func(v *player.ReviewSnapshot) { v.Tint = tint }) },
		OnSetLUTStrength: func(strength float64) { grade(func(v *player.ReviewSnapshot) { v.LUTStrength = strength }) },
		OnSetChannelSolo: func(channel compare.Channel) { grade(func(v *player.ReviewSnapshot) { v.ChannelSolo = channel }) },
		OnSetZoom:        zoom,
		OnSetPan:         func(x, y float64) { viewport(c.SetPan(x, y)) },
		OnResetZoom:      func() { zoom(0) },
		OnUpdateGuides:   s.updateGuides,
		OnToggleCompare:  run(s.toggleCompare), OnUpdateCompare: s.updateCompare, OnCloseCompare: run(c.StopCompare),
		OnToggleScopes: func() { s.set(config.KeyHdrScopesEnabled, !s.scopesActive) }, OnUpdateScopes: s.updateScopes,
		OnPopOutScopes: func() {
			if !mygo.App.IsReady() {
				return
			}
			if s.scopes == nil {
				s.scopes = uireview.NewScopesWindow(s.HUD, s.HUDActions())
			}
			s.scopes.Show()
		},
		OnToggleAudioMeter:  func() { s.report(c.SetAudioMeterEnabled(!c.Snapshot().AudioMeterEnabled)) },
		OnToggleChannelSolo: func(ch int) { s.report(c.ToggleAudioSolo(ch)) },
		OnToggleChannelMute: func(ch int) { s.report(c.ToggleAudioMute(ch)) },
		OnToggleDraw:        func() { s.Draw.SetActive(!s.Draw.State.Peek().Active); s.refresh() },
		OnToggleLoupe: func() {
			h := s.HUD.Peek()
			h.LoupeActive = !h.LoupeActive
			if !h.LoupeActive {
				h.Loupe = uireview.LoupeSample{}
				s.Loupe.Set(h.Loupe)
			}
			s.HUD.Set(h)
		},
		OnToggleMarkersPane: func() {
			h := s.HUD.Peek()
			h.MarkersPaneOpen = !h.MarkersPaneOpen
			s.HUD.Set(h)
			if s.onMarkersPane != nil {
				s.onMarkersPane(h.MarkersPaneOpen)
			}
		},
	}
}
