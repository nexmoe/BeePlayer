package player

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/render"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

// CoreDeps supplies the external resources for one playback session.
type CoreDeps struct {
	MPV            *mpv.Controller
	Config         *config.Store
	Render         *render.MPVRenderEngine
	PreInitOptions map[string]string
}

// Core owns one mpv instance and its view-independent playback state.
type Core struct {
	ID           int
	manager      *Manager
	Info         *PlaybackInfo
	MPV          *mpv.Controller
	Engine       *render.MPVRenderEngine
	deps         CoreDeps
	viewMu       sync.Mutex
	view         *ui.VideoPlayer
	renderOnce   sync.Once
	renderErr    error
	shutdown     sync.Once
	start        sync.Once
	startErr     error
	lifecycleMu  sync.Mutex
	shutting     bool
	eventMu      sync.Mutex
	eventNext    uint64
	events       map[uint64]func(string, ...any)
	hookNext     uint64
	hookOwners   map[string]struct{}
	pluginMu     sync.Mutex
	pluginIDs    map[string]struct{}
	ytdlOff      func()
	UIVisibility func(bool) error
	Input        InputHandlers
	workers      workerState
	history      playbackHistory

	seekMu      sync.Mutex
	seekWake    chan struct{}
	seekPending []seekRequest
	seekClosed  bool

	playbackStarted atomic.Bool
}

func NewCore(id int, deps CoreDeps) *Core {
	engine := deps.Render
	if engine == nil {
		engine = render.NewMPVRenderEngine()
	}
	c := &Core{ID: id, Info: NewPlaybackInfo(), MPV: deps.MPV, Engine: engine, deps: deps}
	engine.SetSeekHandler(func(d time.Duration) { _ = c.SeekAbsolute(d.Seconds(), true) })
	c.Info.OnChange(func() {
		s := c.Info.Snapshot()
		state := ui.VideoLoading
		if s.State == model.StatePlaying || s.State == model.StatePaused {
			state = ui.VideoReady
		}
		if s.State == model.StateShutDown {
			state = ui.VideoEnded
		}
		w, h := s.VideoDisplaySize()
		c.Engine.UpdatePlaybackMetrics(state, time.Duration(s.Position*float64(time.Second)), time.Duration(s.Duration*float64(time.Second)), w, h, nil)
	})
	return c
}
func (c *Core) VideoPlayer() *ui.VideoPlayer {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	if c.view == nil {
		_ = c.AttachRender()
		c.view = ui.NewEngineVideoPlayer(c.Engine)
	}
	return c.view
}

// AttachRender binds the native mpv renderer once; the error is available to the UI.
func (c *Core) AttachRender() error {
	c.renderOnce.Do(func() {
		if err := c.Start(); err != nil {
			c.renderErr = err
			return
		}
		c.renderErr = c.Engine.AttachMPV(c.MPV)
	})
	return c.renderErr
}
func (c *Core) Start() error {
	c.start.Do(func() {
		c.lifecycleMu.Lock()
		defer c.lifecycleMu.Unlock()
		if c.shutting {
			c.startErr = errors.New("player is shutting down")
			return
		}
		if c.MPV == nil {
			c.startErr = errors.New("player: nil mpv controller")
			return
		}
		c.MPV.SetEventCallback(c.handleEvent)
		options := subtitleTextOptions(c.deps.Config)
		var pairs [][]string
		if c.deps.Config != nil {
			var decoder config.HardwareDecoderOption
			if err := c.deps.Config.JSON(config.KeyHardwareDecoder, &decoder); err != nil {
				c.startErr = err
				return
			}
			options["hwdec"] = decoder.String()
			cfg := c.deps.Config
			options["vd-lavc-threads"] = strconv.Itoa(cfg.Int(config.KeyVideoThreads))
			options["ad-lavc-threads"] = strconv.Itoa(cfg.Int(config.KeyAudioThreads))
			options["cache"] = mpvFlag(cfg.Bool(config.KeyEnableCache))
			options["cache-pause-initial"] = mpvFlag(cfg.Bool(config.KeyCachePauseInitial))
			options["cache-pause-wait"] = strconv.FormatFloat(cfg.Float(config.KeyCachePauseWait), 'f', -1, 64)
			if size := cfg.Int(config.KeyDefaultCacheSize); size > 0 {
				options["demuxer-max-bytes"] = strconv.Itoa(size) + "KiB"
			}
			options["cache-secs"] = strconv.Itoa(cfg.Int(config.KeySecPrefech))
			if err := cfg.JSON(config.KeyUserOptions, &pairs); err != nil {
				c.startErr = err
				return
			}
		}
		if c.manager != nil && c.manager.Deps.Hardware != nil {
			caps, err := c.manager.Deps.Hardware.Probe(context.Background())
			if err == nil {
				if codecs := platform.HWDecCodecs(caps); codecs != "" {
					options["hwdec-codecs"] = codecs
				} else {
					options["hwdec"] = "no"
				}
			}
		}
		for _, pair := range pairs {
			if len(pair) >= 2 && pair[0] != "" {
				options[pair[0]] = pair[1]
			}
		}
		maps.Copy(options, c.deps.PreInitOptions)
		applySubtitleFontProviders(options)
		if err := c.MPV.SetPreInitOptions(options); err != nil {
			c.startErr = err
			return
		}
		if err := c.MPV.Start(); err != nil {
			c.startErr = err
			return
		}
		if c.manager != nil && c.manager.Deps.Config != nil {
			c.syncYTDL()
			c.ytdlOff = c.manager.Deps.Config.Subscribe(config.KeyYtdlEnabled, func(config.Key, any) { c.syncYTDL() })
		}
		if err := c.MPV.ObserveProperties(); err != nil {
			c.MPV.Shutdown()
			c.startErr = err
		}
	})
	return c.startErr
}
func mpvFlag(on bool) string {
	if on {
		return "yes"
	}
	return "no"
}

func (c *Core) OpenURLs(urls []string) int {
	if len(urls) == 0 || c.Start() != nil {
		return 0
	}
	// mpv uses vo=libmpv and needs a render context before video loads.
	_ = c.AttachRender()
	n := 0
	for _, u := range urls {
		if u == "" {
			continue
		}
		mode := "append"
		if n == 0 {
			mode = "replace"
		}
		previous := c.Info.Snapshot()
		if n == 0 {
			c.cancelWorkers(false)
			c.Info.SetThumbnails(nil, 0)
			c.Info.Update(func(s *Snapshot) {
				s.CurrentURL = u
				s.State = model.StateLoading
				s.IsNetworkResource = localPath(u) == ""
				s.Title = filepath.Base(u)
			})
		}
		if err := c.MPV.Command("loadfile", u, mode); err != nil {
			if n == 0 {
				if previous.State == model.StateIdle {
					c.Info.SetState(model.StateStopping)
					c.Info.SetState(model.StateIdle)
				} else {
					c.Info.SetState(previous.State)
				}
				c.Info.Update(func(s *Snapshot) {
					s.CurrentURL = previous.CurrentURL
					s.Title = previous.Title
					s.IsNetworkResource = previous.IsNetworkResource
				})
			}
			continue
		}
		n++
	}
	return n
}
func (c *Core) OpenURLString(raw string) { c.OpenURLs([]string{raw}) }
func (c *Core) Stop() error {
	if c.MPV == nil {
		return errors.New("player: nil mpv controller")
	}
	if err := c.MPV.Command("stop"); err != nil {
		return err
	}
	c.Info.SetState(model.StateStopping)
	return nil
}
func (c *Core) Shutdown() {
	c.shutdown.Do(func() {
		c.lifecycleMu.Lock()
		c.shutting = true
		c.lifecycleMu.Unlock()
		c.finishHistoryFile(true)
		c.stopSeekWorker()
		c.Info.clearPendingSeek()
		c.Info.SetState(model.StateShuttingDown)
		c.Engine.Uninit()
		c.unloadPlugins()
		c.RemoveHooks()
		if c.ytdlOff != nil {
			c.ytdlOff()
		}
		if c.MPV != nil {
			c.MPV.Shutdown()
		}
		c.cancelWorkers(true)
		c.Info.SetState(model.StateShutDown)
	})
}
func (c *Core) handleEvent(e mpv.Event) {
	c.emitEvent(e)
	switch e.Type {
	case mpv.EventShutdown:
		go c.Shutdown()
	case mpv.EventStartFile:
		c.finishHistoryFile(false)
		c.Info.clearPendingSeek()
		c.playbackStarted.Store(false)
		c.cancelWorkers(false)
		c.Info.SetThumbnails(nil, 0)
		c.Info.Update(func(s *Snapshot) {
			s.State = model.StateLoading
			s.VideoWidth, s.VideoHeight, s.DisplayWidth, s.DisplayHeight = 0, 0, 0, 0
			s.VideoHDR = false
			s.VideoRotation, s.DisplayRotation, s.VideoAspect = 0, 0, 0
			s.outputVideoWidth, s.outputVideoHeight, s.outputPixelAspect = 0, 0, 0
			s.IsAudioOnly = model.MediaAudioUnknown
		})
	case mpv.EventFileLoaded:
		for _, name := range []string{"video-params", "video-out-params"} {
			if value, err := c.MPV.GetNode(name); err == nil {
				c.propertyChanged(name, value)
			}
		}
		path, _ := c.MPV.GetString("path")
		paused, _ := c.MPV.GetFlag("pause")
		if path != "" {
			c.recordLoadedFile(path, paused)
			c.Info.Update(func(s *Snapshot) {
				s.CurrentURL = path
				s.IsNetworkResource = localPath(path) == ""
			})
		}
		if paused {
			c.Info.SetState(model.StatePaused)
		} else {
			c.Info.SetState(model.StatePlaying)
		}
		c.Info.SetThumbnails(nil, 0)
		c.beginWorkers()
	case mpv.EventPlaybackRestart:
		c.playbackStarted.Store(true)
	case mpv.EventEndFile:
		c.finishHistoryFile(false)
		c.playbackStarted.Store(false)
		state := c.Info.Snapshot().State
		if state != model.StateShuttingDown && state != model.StateShutDown {
			c.cancelWorkers(false)
			if state != model.StateStopping {
				c.Info.SetState(model.StateStopping)
			}
			c.Info.SetState(model.StateIdle)
		}
	case mpv.EventPropertyChange:
		c.recordHistoryProperty(e.Name, e.Value)
		c.propertyChanged(e.Name, e.Value)
		if e.Name == "playlist" {
			c.schedulePlaylistProbe()
		}
	}
}
func (c *Core) propertyChanged(name string, value any) {
	if name == "time-pos" {
		if pos, ok := value.(float64); ok {
			c.Info.updatePosition(pos, time.Now())
		}
		return
	}

	// mpv delivers collection invalidations without a value; fetch the current node.
	if value == nil && c.MPV != nil {
		switch name {
		case "playlist", "track-list", "chapter-list", "audio-device-list", "vf", "af":
			value, _ = c.MPV.GetNode(name)
		}
	}
	c.Info.Update(func(s *Snapshot) {
		switch name {
		case "pause":
			if b, ok := value.(bool); ok && (s.State == model.StatePlaying || s.State == model.StatePaused) {
				if b {
					s.State = model.StatePaused
				} else {
					s.State = model.StatePlaying
				}
			}
		case "deinterlace":
			s.Deinterlace, _ = value.(bool)
		case "hwdec":
			s.HWDec, _ = value.(string)
		case "video-rotate":
			if v, ok := value.(int64); ok {
				s.Rotation = int(v)
			}
		case "fullscreen":
			s.IsFullScreen, _ = value.(bool)
		case "ontop":
			s.IsOnTop, _ = value.(bool)
		case "audio-delay":
			s.AudioDelay, _ = value.(float64)
		case "sub-delay":
			s.SubDelay, _ = value.(float64)
		case "sub-pos":
			s.SubPos, _ = value.(float64)
		case "sub-scale":
			s.SubScale, _ = value.(float64)
		case "sub-visibility":
			s.SubVisible, _ = value.(bool)
		case "secondary-sub-delay":
			s.SecondSubDelay, _ = value.(float64)
		case "secondary-sub-pos":
			s.SecondSubPos, _ = value.(float64)
		case "secondary-sub-scale":
			s.SecondSubScale, _ = value.(float64)
		case "secondary-sub-visibility":
			s.SecondSubVisible, _ = value.(bool)
		case "loop-file":
			if v, ok := value.(string); ok {
				s.FileLoop = v != "no" && v != "0"
			}
		case "loop-playlist":
			if v, ok := value.(string); ok {
				s.PlaylistLoop = v != "no" && v != "0"
			}
		case "chapter":
			if v, ok := value.(int64); ok {
				s.CurrentChapterIndex = int(v)
			}
		case "contrast":
			if v, ok := value.(int64); ok {
				s.VideoEQ.Contrast = int(v)
			}
		case "brightness":
			if v, ok := value.(int64); ok {
				s.VideoEQ.Brightness = int(v)
			}
		case "saturation":
			if v, ok := value.(int64); ok {
				s.VideoEQ.Saturation = int(v)
			}
		case "gamma":
			if v, ok := value.(int64); ok {
				s.VideoEQ.Gamma = int(v)
			}
		case "hue":
			if v, ok := value.(int64); ok {
				s.VideoEQ.Hue = int(v)
			}
		case "time-pos":
			s.Position, _ = value.(float64)
		case "duration":
			s.Duration, _ = value.(float64)
		case "volume":
			s.Volume, _ = value.(float64)
		case "speed":
			s.Speed, _ = value.(float64)
		case "mute":
			s.Muted, _ = value.(bool)
		case "media-title":
			s.MediaTitle, _ = value.(string)
		case "video-params":
			params, _ := value.(map[string]any)
			s.VideoWidth, s.VideoHeight = videoParamInt(params, "w"), videoParamInt(params, "h")
			s.VideoRotation = videoParamInt(params, "rotate")
			s.VideoAspect, _ = params["aspect"].(float64)
			gamma, _ := params["gamma"].(string)
			s.VideoHDR = gamma == "pq" || gamma == "hlg"
		case "video-out-params":
			params, _ := value.(map[string]any)
			s.DisplayWidth, s.DisplayHeight = videoParamInt(params, "dw"), videoParamInt(params, "dh")
			s.DisplayRotation = videoParamInt(params, "rotate")
			s.outputVideoWidth, s.outputVideoHeight = videoParamInt(params, "w"), videoParamInt(params, "h")
			s.outputPixelAspect, _ = params["par"].(float64)
		case "video-crop":
			s.Crop, _ = value.(string)
		case "vid":
			if n, ok := value.(int64); ok {
				s.VID = int(n)
			}
		case "aid":
			if n, ok := value.(int64); ok {
				s.AID = int(n)
			}
		case "sid":
			if n, ok := value.(int64); ok {
				s.SID = int(n)
			}
		case "secondary-sid":
			if n, ok := value.(int64); ok {
				s.SecondSID = int(n)
			}
		case "playlist":
			if v, err := mpv.DecodePlaylist(value); err == nil {
				s.Playlist = v
			}
		case "chapter-list":
			if v, err := mpv.DecodeChapters(value); err == nil {
				s.Chapters = v
			}
		case "audio-device-list":
			if v, err := mpv.DecodeAudioDevices(value); err == nil {
				s.AudioDevices = v
			}
		case "vf":
			if v, err := mpv.DecodeFilters(value); err == nil {
				s.VideoFilters = v
			}
		case "af":
			if v, err := mpv.DecodeFilters(value); err == nil {
				s.AudioFilters = v
			}
		case "track-list":
			if v, err := mpv.DecodeTracks(value); err == nil {
				s.VideoTracks = nil
				s.AudioTracks = nil
				s.SubTracks = nil
				s.SecondSubTracks = nil
				hasVideo, hasAudio := false, false
				for _, t := range v {
					if t.Type == model.TrackVideo && !t.AlbumArt {
						hasVideo = true
					}
					if t.Type == model.TrackAudio {
						hasAudio = true
					}
					switch t.Type {
					case model.TrackVideo:
						s.VideoTracks = append(s.VideoTracks, t)
					case model.TrackAudio:
						s.AudioTracks = append(s.AudioTracks, t)
					case model.TrackSub:
						s.SubTracks = append(s.SubTracks, t)
						s.SecondSubTracks = append(s.SecondSubTracks, t)
					}
				}
				if hasVideo {
					s.IsAudioOnly = model.MediaNotAudio
				} else if hasAudio {
					s.IsAudioOnly = model.MediaIsAudio
				} else {
					s.IsAudioOnly = model.MediaAudioUnknown
				}
			}
		}
	})
}
func (c *Core) osd(t model.OSDType, text string) {
	c.Info.EmitOSD(model.OSDMessage{Type: t, Text: text})
}
func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
func (c *Core) requireMPV() error {
	if c.MPV == nil {
		return fmt.Errorf("player: nil mpv controller")
	}
	return nil
}

func (c *Core) syncYTDL() {
	if c.manager == nil || c.MPV == nil {
		return
	}
	d := c.manager.Deps
	managed := d.YTDLP != nil && d.YTDLP.ManagedByPlugin
	for _, id := range d.PluginIDs {
		if id == subtitle.YTDLPPluginID {
			managed = true
			break
		}
	}
	_ = c.MPV.SetFlag("ytdl", subtitle.ShouldUseBuiltinYTDL(d.Config.Bool(config.KeyYtdlEnabled), managed))
}
