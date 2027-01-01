package player

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/render"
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
	ID                 int
	manager            *Manager
	Info               *PlaybackInfo
	remote             atomic.Pointer[RemotePlayback]
	MPV                *mpv.Controller
	Engine             *render.MPVRenderEngine
	deps               CoreDeps
	viewMu             sync.Mutex
	view               *ui.VideoPlayer
	renderOnce         sync.Once
	renderErr          error
	shutdown           sync.Once
	start              sync.Once
	startErr           error
	lifecycleMu        sync.Mutex
	shutting           bool
	eventMu            sync.Mutex
	eventNext          uint64
	events             map[uint64]func(string, ...any)
	eventsSlice        []func(string, ...any)
	eventsCount        atomic.Int32
	inspectStaticDirty atomic.Bool
	hookNext           uint64
	hookOwners         map[string]struct{}
	pluginMu           sync.Mutex
	pluginIDs          map[string]struct{}
	mpvPrefs           *playerMPVPreferences
	resolvedMetadata   atomic.Pointer[mediaMetadata]
	memory             playbackMemory
	UIVisibility       func(bool) error
	Input              InputHandlers
	workers            workerState
	video              videoRuntime
	history            playbackHistory
	pendingMediaMu     sync.Mutex
	pendingMedia       *TrackedMedia // guarded by pendingMediaMu
	trackedPlaylist    trackedPlaylistState
	hls                hlsPlayback
	preload            episodePreload
	openedAt           time.Time // only on the serialized mpv event path
	startupMillis      atomic.Int64
	quickStart         atomic.Bool
	subMemory          subtitleMemoryState
	onlineSubtitles    onlineSubtitleState
	behavior           behaviorState
	playlistMeta       playlistState

	subtitleMu         sync.Mutex        // serializes subtitle selection and external loads
	convertedSubtitles map[string]string // temporary directory to source path, guarded by lifecycleMu

	recordingMu   sync.Mutex
	recordingPath string

	seekMu      sync.Mutex
	seekWake    chan struct{}
	seekPending []seekRequest
	seekClosed  bool

	playbackStarted atomic.Bool
	manualRotation  atomic.Bool
	eofReached      atomic.Bool

	loadedMediaMu     sync.Mutex
	loadedMedia       loadedMedia
	endFileHook       atomic.Uint64
	endFileContinue   chan func()
	playbackHooksDone chan struct{}
}

func NewCore(id int, deps CoreDeps) *Core {
	engine := deps.Render
	if engine == nil {
		engine = render.NewMPVRenderEngine()
	}
	c := &Core{ID: id, Info: NewPlaybackInfo(), MPV: deps.MPV, Engine: engine, deps: deps,
		endFileContinue: make(chan func()), playbackHooksDone: make(chan struct{})}
	volume, muted, speed := rememberedPlayback(deps.Config)
	c.Info.Update(func(s *Snapshot) {
		s.Volume, s.Muted, s.Speed = initialPlaybackVolume(deps.Config, volume), muted, speed
	})
	engine.SetSeekHandler(func(d time.Duration) { _ = c.SeekFromSlider(d.Seconds()) })
	c.Info.OnChange(func() {
		s := c.Info.published()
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
		if cfg := c.deps.Config; cfg != nil {
			c.playbackBehaviorOptions(cfg, options)
			c.playbackMemoryOptions(options)
		}
		optional := make(map[string]string)
		if err := c.prepareMPVPreferences(options, optional); err != nil {
			c.startErr = err
			return
		}
		maps.Copy(options, c.deps.PreInitOptions)
		applyMobileOptions(options, optional, platform.IsMobile())
		applySubtitleFontProviders(options)
		if err := c.MPV.SetPreInitOptionsWithOptional(options, optional); err != nil {
			c.startErr = err
			return
		}
		if err := c.MPV.Start(); err != nil {
			c.startErr = err
			return
		}
		c.initializePlaybackMemory()
		if err := c.MPV.ObserveProperties(); err != nil {
			c.closePlaybackMemory()
			c.MPV.Shutdown()
			c.startErr = err
			return
		}
		c.startMPVPreferences()
		c.bindTrackedPlaylist()
		c.bindStreamResolver()
		c.bindSubtitleVisibility()
		c.bindPlaybackBehavior()
		c.bindPlaybackEnd()
		c.bindVideoPlayback()
		// Clear the global output option before mpv can open the next playlist entry.
		c.MPV.AddHook("recording", "on_unload", 0, func(done func()) {
			defer done()
			_, _ = c.StopRecording()
		})
	})
	return c.startErr
}

// Some LGPL builds omit Lua entirely and do not recognize ytdl.
func applyMobileOptions(options, optional map[string]string, mobile bool) {
	if mobile {
		delete(options, "ytdl")
		optional["ytdl"] = "no"
		if _, exists := options["demuxer-max-bytes"]; !exists {
			options["demuxer-max-bytes"] = demuxerForwardPreference(0, true)
		}
		if _, exists := options["demuxer-max-back-bytes"]; !exists {
			options["demuxer-max-back-bytes"] = strconv.Itoa(mobileDemuxBackMiB) + "MiB"
		}
	}
}

func mpvFlag(on bool) string {
	if on {
		return "yes"
	}
	return "no"
}

func (c *Core) OpenURLs(urls []string) int { return c.openURLs(urls, nil) }

func (c *Core) openURLs(urls []string, tracked *TrackedMedia) int {
	if len(urls) == 0 || c.Start() != nil {
		return 0
	}
	// mpv uses vo=libmpv and needs a render context before video loads.
	_ = c.AttachRender()
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	if tracked == nil {
		c.clearTrackedPlaylist()
	}
	previousManual, previousAutoAdd := c.behavior.manual, c.behavior.autoAddPath
	c.openBehavior(urls)
	if tracked != nil {
		c.behavior.autoAddPath = ""
	}
	n := 0
	for _, u := range urls {
		if u == "" {
			continue
		}
		mode := "append"
		if n == 0 {
			mode = "replace"
		}
		previous := c.Info.published()
		if n == 0 {
			c.cancelWorkers(false)
			c.Info.SetThumbnails(nil, 0)
			c.Info.updateScalars(true, func(s *Snapshot) {
				s.CurrentURL = u
				s.MediaKey = tracked.stableMediaKey()
				s.SeriesID, s.EpisodeID = "", ""
				if tracked != nil {
					s.SeriesID, s.EpisodeID = tracked.SeriesID, tracked.EpisodeID
				}
				s.State = model.StateLoading
				s.PlaybackFailure = nil
				s.ActiveSegment = nil
				s.resetNetworkStats()
				s.IsNetworkResource = localPath(u) == ""
				s.setPlaybackTitle(u, tracked)
				s.MediaTitle = ""
				s.EmbeddedLyrics = ""
			})
		}
		command := []string{"loadfile", u, mode}
		if opts := buildTrackedLoadfileOptions(tracked); opts != "" {
			command = append(command, "-1", opts)
		}
		if err := c.MPV.Command(command...); err != nil {
			if n == 0 {
				if previous.State == model.StateIdle {
					c.Info.SetState(model.StateStopping)
					c.Info.SetState(model.StateIdle)
				} else {
					c.Info.SetState(previous.State)
				}
				c.Info.updateScalars(true, func(s *Snapshot) {
					s.CurrentURL = previous.CurrentURL
					s.MediaKey = previous.MediaKey
					s.SeriesID, s.EpisodeID = previous.SeriesID, previous.EpisodeID
					s.PlaybackFailure = previous.PlaybackFailure
					s.Title, s.catalogTitle, s.catalogShow = previous.Title, previous.catalogTitle, previous.catalogShow
					s.MediaTitle = previous.MediaTitle
					s.EmbeddedLyrics = previous.EmbeddedLyrics
					s.IsNetworkResource = previous.IsNetworkResource
					s.ActiveSegment = previous.ActiveSegment
				})
			}
			continue
		}
		if n == 0 {
			c.setPendingMedia(tracked)
			c.behavior.shuffleMu.Lock()
			c.behavior.shuffleCount = 0
			c.Info.updateScalars(true, func(s *Snapshot) { s.Shuffle = false })
			c.behavior.shuffleMu.Unlock()
		}
		n++
	}
	if n == 0 {
		c.behavior.manual, c.behavior.autoAddPath = previousManual, previousAutoAdd
	}
	return n
}
func (c *Core) OpenURLString(raw string) { c.OpenURLs([]string{raw}) }
func (c *Core) Stop() error {
	c.cancelEpisodePreload()
	if c.MPV == nil {
		return errors.New("player: nil mpv controller")
	}
	generation := c.Info.published().PlaybackGeneration
	c.saveResumePosition()
	if err := c.MPV.Command("stop"); err != nil {
		return err
	}
	c.Info.updateScalars(true, func(s *Snapshot) {
		if s.PlaybackGeneration == generation {
			s.PlaybackFailure = nil
			if s.State != model.StateIdle {
				s.State = model.StateStopping
				resetSegments(s)
			}
		}
	})
	return nil
}
func (c *Core) Shutdown() {
	c.shutdown.Do(func() {
		c.lifecycleMu.Lock()
		c.shutting = true
		close(c.playbackHooksDone)
		convertedSubtitles := c.convertedSubtitles
		c.convertedSubtitles = nil
		c.lifecycleMu.Unlock()
		c.closePlaybackMemory()
		c.cancelEpisodePreload()
		c.closeTrackedPlaylist()
		c.saveResumePosition()
		c.flushCurrentPlaylistProgress(false)
		c.finishHistoryFile(true)
		c.setPendingMedia(nil)
		c.unbindPlaylistHistorySubscription()
		c.stopSeekWorker()
		c.Info.clearPendingSeek()
		c.Info.updateScalars(true, func(s *Snapshot) {
			s.State = model.StateShuttingDown
			resetSegments(s)
		})
		c.recordingMu.Lock()
		_, _ = c.stopRecording()
		c.recordingPath = ""
		c.recordingMu.Unlock()
		c.stopVideoPlayback()
		c.Engine.Uninit()
		c.unloadPlugins()
		c.RemoveHooks()
		c.stopMPVPreferences()
		if c.behavior.unsubscribe != nil {
			c.behavior.unsubscribe()
		}
		if c.MPV != nil {
			c.MPV.Shutdown()
		}
		c.cancelWorkers(true)
		// Managers keep closed cores for their labels. Release media payloads
		// after all producers have stopped, even if mpv never sent end-file.
		if c.Info.published().ThumbnailCount != 0 {
			c.Info.SetThumbnails(nil, 0)
		}
		for dir := range convertedSubtitles {
			_ = os.RemoveAll(dir)
		}
		c.Info.updateScalars(true, func(s *Snapshot) {
			s.State = model.StateShutDown
			s.Artwork = nil
			s.RecordingKind = ""
		})
	})
}

// mpv can report the current demuxer buffer as "duration" on a rolling
// manifest. A finished HLS movie uses the same format but supports seeks.
func (c *Core) streamCapabilities(path string, tracked *TrackedMedia) (live, seekDisabled bool) {
	if tracked != nil {
		live = tracked.Live
		path = tracked.URL
	}
	if path == "" || localPath(path) != "" {
		return false, false
	}
	seekable, err := c.MPV.GetFlag("seekable")
	if err != nil {
		return live, live
	}
	if seekable || live {
		return live, !seekable
	}
	format, _ := c.MPV.GetString("file-format")
	switch format {
	case "hls", "dash", "rtsp", "mpegts":
		return true, true
	}
	duration, _ := c.MPV.GetDouble("duration")
	return duration <= 0, true
}

func (c *Core) handleEvent(e mpv.Event) {
	c.emitEvent(e)
	switch e.Type {
	case mpv.EventShutdown:
		go c.Shutdown()
	case mpv.EventStartFile:
		c.openedAt = time.Now()
		c.startupMillis.Store(0)
		c.eofReached.Store(false)
		c.flushCurrentPlaylistProgress(false)
		c.Info.clearPendingSeek()
		c.playbackStarted.Store(false)
		c.cancelWorkers(false)
		c.Info.SetThumbnails(nil, 0)
		c.Info.updateScalars(true, func(s *Snapshot) {
			s.State = model.StateLoading
			s.PlaybackFailure = nil
			s.SourceRevision++
			s.fileVersion = ""
			s.playingPath = ""
			resetSegments(s)
			s.Position, s.Duration = 0, 0
			s.Live, s.SeekDisabled = false, false
			s.Chapters, s.CurrentChapterIndex = nil, -1
			s.MediaTitle = ""
			s.Artist, s.Album = "", ""
			s.EmbeddedLyrics = ""
			s.Artwork = nil
			s.resetVideoSignal()
			s.IsAudioOnly = model.MediaAudioUnknown
			s.VideoTracks, s.AudioTracks, s.SubTracks, s.SecondSubTracks = nil, nil, nil, nil
			s.VID, s.AID, s.SID, s.SecondSID = 0, 0, 0, 0
			s.Seeking, s.Buffering, s.PausedForCache = false, false, false
		})
		c.videoSignalChanged()
		c.finishHistoryFile(false)
	case mpv.EventFileLoaded:
		c.propertyChanged("track-list", nil)
		c.syncTrackSelection()
		if value, err := c.MPV.GetNode("video-out-params"); err == nil {
			c.propertyChanged("video-out-params", value)
		}
		path, _ := c.MPV.GetString("path")
		// A resolver may have replaced a playlist key, local URL or HLS
		// source. Only inspect the actual local resource mpv opened.
		playingPath, _ := c.MPV.GetString("stream-open-filename")
		if playingPath == "" {
			playingPath = path
		}
		playingPath = localPath(playingPath)
		if trackedKey := c.currentTrackedPlaylistKey(); trackedKey != "" {
			path = trackedKey
		}
		paused, _ := c.MPV.GetFlag("pause")
		var tracked *TrackedMedia
		if path != "" {
			tracked = c.beginLoadedFile(path, &paused)
		}
		c.propertyChanged("chapter-list", nil)
		if duration, err := c.MPV.GetDouble("duration"); err == nil {
			c.propertyChanged("duration", duration)
		}
		if position, err := c.MPV.GetDouble("time-pos"); err == nil {
			c.updatePosition(position)
		}
		displayURL, fileVersion := path, ""
		if tracked != nil {
			if tracked.URL != "" {
				displayURL = tracked.URL
			}
			fileVersion = tracked.FileVersion
		}
		nextGeneration := c.Info.published().PlaybackGeneration + 1
		c.setActiveSubtitleScope(nextGeneration, displayURL, tracked)
		if tracked != nil {
			if tracked.PlaylistKey == "" && tracked.routePaused != nil && tracked.Routes != nil && tracked.Routes.onSelected != nil {
				tracked.Routes.onSelected()
			}
			c.attachTrackedMedia(tracked, nextGeneration)
		} else {
			c.applyRememberedSubtitles(nextGeneration)
		}
		c.restoreCachedOnlineSubtitles(onlineSubtitleMedia{
			generation: nextGeneration, url: displayURL, key: tracked.stableMediaKey(), version: fileVersion,
		}, path, c.Info.published())
		// Refresh tracks and live selection after attaching tracked/remembered subtitles
		// so the published EventFileLoaded snapshot never flashes stale default tracks.
		c.propertyChanged("track-list", nil)
		c.syncTrackSelection()
		// An explicit OpenURLs/OpenTrackedPlaylist call may still be appending or
		// prepending the rest of the playlist.
		c.behavior.openMu.Lock()
		c.syncPlaybackShuffle()
		playlistPos, playlistPosErr := c.MPV.GetInt("playlist-pos")
		c.behavior.openMu.Unlock()
		var playback segmentPlayback
		var skip *seekRequest
		fileFormat, _ := c.MPV.GetString("file-format")
		ticket := c.prepareWorkers()
		c.Info.Update(func(s *Snapshot) {
			if playlistPosErr == nil {
				s.CurrentPlaylistIndex = int(playlistPos)
			}
			if displayURL != "" {
				s.CurrentURL = displayURL
				s.MediaKey = tracked.stableMediaKey()
				s.fileVersion = fileVersion
				s.SeriesID, s.EpisodeID = "", ""
				if tracked != nil {
					s.SeriesID, s.EpisodeID = tracked.SeriesID, tracked.EpisodeID
				}
				s.resetNetworkStats()
				s.FileFormat = fileFormat
				s.IsNetworkResource = localPath(displayURL) == ""
				s.setPlaybackTitle(displayURL, tracked)
			}
			s.playingPath = playingPath
			s.PlaybackGeneration = nextGeneration
			s.SourceRevision++
			resetSegments(s)
			if paused {
				s.State = model.StatePaused
			} else {
				s.State = model.StatePlaying
			}
			if tracked != nil {
				segments := normalizePlaybackSegments(tracked.Segments)
				if len(segments) == 0 && tracked.LoadSegments != nil {
					s.segmentsPending = true
				} else {
					setSegments(s, segments)
				}
			} else {
				deriveChapterSegments(s)
			}
			playback = segmentPlayback{generation: s.PlaybackGeneration, url: s.CurrentURL}
			skip = c.refreshActiveSegment(s)
		})
		c.videoSignalChanged()
		c.queueAutomaticSegmentSkip(skip)
		c.loadMediaSegments(tracked, playback)
		c.Info.SetThumbnails(nil, 0)
		if c.deps.Config != nil && c.deps.Config.Bool(config.KeyHdrScopesEnabled) {
			c.syncHDRScopes()
		}
		c.fileLoadedBehavior(displayURL)
		c.startWorkers(ticket)
		if tracked != nil && tracked.Routes.HasChoices() && !tracked.Routes.pinned {
			// Fill missing metadata once the file has loaded. The selector can
			// subscribe to this comparison at any point during playback.
			c.ProbePlaybackSources(context.Background(), c.Info.published().SourceRevision,
				func(string, model.StreamSize, model.StreamNetworkSample) {}, nil)
		}
	case mpv.EventPlaybackRestart:
		if !c.playbackStarted.Swap(true) && !c.openedAt.IsZero() {
			c.startupMillis.Store(time.Since(c.openedAt).Milliseconds())
			c.endQuickStart()
			s := c.Info.published()
			logger.Event(logger.General, logger.LevelVerbose, "playback.ready",
				logger.Field{Key: "player", Value: c.ID}, logger.Field{Key: "generation", Value: s.PlaybackGeneration},
				logger.Field{Key: "startup_ms", Value: c.startupMillis.Load()},
				logger.Field{Key: "network", Value: s.IsNetworkResource})
		}
		c.propertyChanged("video-params", nil)
		c.videoSignalChanged()
	case mpv.EventEndFile:
		c.eofReached.Store(false)
		completedEOF := e.Reason == endFileEOF
		c.flushCurrentPlaylistProgress(completedEOF)
		c.playbackStarted.Store(false)
		state := c.Info.published().State
		ending := state != model.StateShuttingDown && state != model.StateShutDown
		if ending && state != model.StateStopping {
			c.Info.Update(func(s *Snapshot) {
				s.State = model.StateStopping
				resetSegments(s)
			})
		}
		var failure PlaybackFailure
		if ending && e.Reason == endFileError {
			failure = c.capturePlaybackFailure(e.PlaylistEntryID)
		}
		offline := c.finishHistoryFileWithReason(false, completedEOF)
		if ending {
			c.cancelWorkers(false)
			_, _ = c.StopRecording()
			c.Info.Update(func(s *Snapshot) {
				s.State = model.StateIdle
				s.SourceRevision++
				s.playingPath = ""
				s.resetVideoSignal()
				resetSegments(s)
			})
			c.videoSignalChanged()
			c.handlePlaybackEnd(e, offline, failure)
		}
	case mpv.EventHook:
		if id := c.endFileHook.Load(); id != 0 && e.ReplyUserdata == id {
			select {
			case done := <-c.endFileContinue:
				done()
			case <-c.playbackHooksDone:
			}
		}
	case mpv.EventPropertyChange:
		c.syncMPVRenderPreference(e.Name)
		if e.Name == "video-params" || e.Name == "video-out-params" {
			c.syncMPVCropPreference()
		}
		c.recordHistoryProperty(e.Name, e.Value)
		wasPlaying := e.Name == "pause" && c.Info.published().State == model.StatePlaying
		switch e.Name {
		case "track-list", "vid", "aid", "audio-device-list", "playlist", "media-title", "hwdec":
			c.inspectStaticDirty.Store(true)
		}
		c.propertyChanged(e.Name, c.observePlaybackProperty(e.Name, e.Value))
		switch e.Name {
		case "eof-reached":
			reached, _ := e.Value.(bool)
			c.eofReached.Store(reached)
		case "pause":
			if paused, ok := e.Value.(bool); ok && paused && wasPlaying && c.eofReached.Load() {
				c.handlePausedAtEOF()
			}
		}
		if e.Name == "video-params" && c.deps.Config != nil && c.deps.Config.Bool(config.KeyHdrScopesEnabled) {
			c.syncHDRScopes()
		}
		if e.Name == "playlist" {
			c.schedulePlaylistProbe()
		}
	}
}

func (c *Core) syncTrackSelection() {
	// GetInt returns zero when the property is unavailable or set to "no".
	c.propertyChanged("vid", nil)
	aid, _ := c.MPV.GetInt("aid")
	sid, _ := c.MPV.GetInt("sid")
	secondSID, _ := c.MPV.GetInt("secondary-sid")
	visible, visErr := c.MPV.GetFlag("sub-visibility")
	secondVisible, secondVisErr := c.MPV.GetFlag("secondary-sub-visibility")
	c.Info.updateScalars(true, func(s *Snapshot) {
		s.AID, s.SID, s.SecondSID = int(aid), int(sid), int(secondSID)
		if visErr == nil {
			s.SubVisible = visible
		}
		if secondVisErr == nil {
			s.SecondSubVisible = secondVisible
		}
	})
	if c.mpvPrefs != nil && c.deps.Config != nil && c.deps.Config.Bool(config.KeyProtectBitmapSubPos) {
		c.mpvPrefs.sync(config.KeyProtectBitmapSubPos)
	}
}

func decodeTrackID(value any) (int, bool) {
	switch v := value.(type) {
	case int64:
		return int(v), true
	case nil:
		return 0, true
	case bool:
		return 0, !v
	case string:
		return 0, v == "no"
	default:
		return 0, false
	}
}

func (c *Core) propertyChanged(name string, value any) {
	if name == "time-pos" {
		if pos, ok := value.(float64); ok {
			c.updatePosition(pos)
			if pos > 0 {
				if curURL, curDur := c.Info.currentMediaMetrics(); curURL != "" {
					c.history.mu.Lock()
					playlistKey := c.history.playlistKey
					live := c.history.live
					c.history.mu.Unlock()
					if live {
						return
					}
					if playlistKey != "" {
						c.recordPlaylistProgress(playlistKey, pos, curDur, false)
					} else {
						c.recordPlaylistProgress(curURL, pos, curDur, false)
					}
				}
			}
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
	if name == "playlist" {
		if v, err := mpv.DecodePlaylist(value); err == nil {
			enriched := c.enrichPlaylist(v, c.Info.published().Playlist)
			c.Info.updateScalars(true, func(s *Snapshot) {
				s.Playlist = enriched
			})
		}
		return
	}
	var sample *videoObservation
	switch name {
	case "track-list", "video-params", "vid":
		sample = c.observeVideo(name, value)
	}
	var signalChanged, trackChanged bool
	var skip *seekRequest
	// Collection decoders return newly owned slices. Only the duration
	// update edits existing items, so copy the queue on its first write.
	c.Info.updateScalars(true, func(s *Snapshot) {
		switch name {
		case "seeking":
			s.Seeking, _ = value.(bool)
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
			if b, ok := value.(bool); ok {
				s.SubVisible = b
			}
		case "secondary-sub-delay":
			s.SecondSubDelay, _ = value.(float64)
		case "secondary-sub-pos":
			s.SecondSubPos, _ = value.(float64)
		case "secondary-sub-scale":
			s.SecondSubScale, _ = value.(float64)
		case "secondary-sub-visibility":
			if b, ok := value.(bool); ok {
				s.SecondSubVisible = b
			}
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
			if s.Live && s.SeekDisabled {
				return
			}
			if dur, ok := value.(float64); ok {
				s.Duration = dur
				if dur > 0 && !s.Live {
					copied := false
					for i := range s.Playlist {
						if (s.Playlist[i].IsCurrent || s.Playlist[i].IsPlaying) && s.Playlist[i].Duration <= 0 {
							if !copied {
								s.Playlist = slices.Clone(s.Playlist)
								copied = true
							}
							s.Playlist[i].Duration = dur
						}
					}
				}
			}
		case "volume":
			if v, ok := value.(float64); ok {
				s.Volume = v
			}
		case "speed":
			if v, ok := value.(float64); ok && v > 0 {
				s.Speed = v
			}
		case "mute":
			if v, ok := value.(bool); ok {
				s.Muted = v
			}
		case "media-title":
			s.MediaTitle, _ = value.(string)
		case "video-out-params":
			params, _ := value.(map[string]any)
			s.DisplayWidth, s.DisplayHeight = videoParamInt(params, "dw"), videoParamInt(params, "dh")
			s.DisplayRotation = videoParamInt(params, "rotate")
			s.outputVideoWidth, s.outputVideoHeight = videoParamInt(params, "w"), videoParamInt(params, "h")
			s.outputPixelAspect, _ = params["par"].(float64)
		case "video-crop":
			s.Crop, _ = value.(string)
		case "aid":
			if id, ok := decodeTrackID(value); ok {
				s.AID = id
			}
		case "sid":
			if c.MPV != nil {
				live, _ := c.MPV.GetInt("sid")
				s.SID = int(live)
			} else if id, ok := decodeTrackID(value); ok {
				s.SID = id
			}
		case "secondary-sid":
			if c.MPV != nil {
				live, _ := c.MPV.GetInt("secondary-sid")
				s.SecondSID = int(live)
			} else if id, ok := decodeTrackID(value); ok {
				s.SecondSID = id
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
				s.IsAudioOnly = mediaAudioStatus(v)
				for _, t := range v {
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
			}
		}
		if sample != nil {
			previous := s.VideoSignal
			sample.apply(s)
			signalChanged = previous.RoutingKey() != s.VideoSignal.RoutingKey()
			trackChanged = previous.Revision != s.VideoSignal.Revision
		}
		if name == "duration" || name == "chapter-list" {
			deriveChapterSegments(s)
			skip = c.refreshActiveSegment(s)
		}
	})
	if signalChanged {
		if trackChanged && c.Engine != nil {
			if current := c.Info.published(); current.VideoSignal.TrackID > 0 {
				c.Engine.SetVideoSuppressed(current.VideoSignal.DVProfile == 5)
			}
		}
		c.videoSignalChanged()
	}
	if trackChanged {
		c.startTrackProbe()
	}
	c.queueAutomaticSegmentSkip(skip)
	if (name == "sid" || name == "track-list") && c.mpvPrefs != nil && c.deps.Config != nil && c.deps.Config.Bool(config.KeyProtectBitmapSubPos) {
		c.mpvPrefs.sync(config.KeyProtectBitmapSubPos)
	}
}
func (c *Core) osd(t model.OSDType, text string) {
	c.emitPlaybackOSD(t, text)
}
func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
func (c *Core) requireMPV() error {
	if c.MPV == nil {
		return fmt.Errorf("player: nil mpv controller")
	}
	return nil
}

// mpvQuoteOption uses mpv's length-prefixed string syntax (%N%value) so commas,
// quotes, or special characters in HTTP headers can never inject extra options.
func mpvQuoteOption(val string) string {
	return fmt.Sprintf("%%%d%%%s", len(val), val)
}

func buildTrackedLoadfileOptions(tracked *TrackedMedia) string {
	if tracked == nil {
		return ""
	}
	var opts []string
	if tracked.Live {
		opts = append(opts, "resume-playback=no")
	}
	ytdlDisabled := false
	if tracked.Loopback {
		opts = append(opts, "http-proxy=", "ytdl=no")
		ytdlDisabled = true
	}
	if tracked.DirectStream {
		if !ytdlDisabled {
			opts = append(opts, "ytdl=no")
			ytdlDisabled = true
		}
		opts = append(opts, "network-timeout=15")
	}
	if len(tracked.HTTPHeaders) > 0 {
		if !ytdlDisabled {
			opts = append(opts, "ytdl=no")
			ytdlDisabled = true
		}
		fields := trackedHeaderFields(tracked.HTTPHeaders, func(key, value string) {
			opts = append(opts, key+"="+mpvQuoteOption(value))
		})
		if len(fields) > 0 {
			var quoted []string
			for _, f := range fields {
				quoted = append(quoted, mpvQuoteOption(f))
			}
			opts = append(opts, "http-header-fields="+strings.Join(quoted, ","))
		}
	}
	return strings.Join(opts, ",")
}

// Direct loadfile options and lazy playlist redirects must agree on which
// headers use mpv's dedicated options and which go in its string list.
func trackedHeaderFields(headers http.Header, set func(string, string)) []string {
	keys := slices.Sorted(maps.Keys(headers))
	var fields []string
	for _, k := range keys {
		if strings.ContainsAny(k, "\r\n:") {
			continue
		}
		for _, v := range headers[k] {
			if strings.ContainsAny(v, "\r\n") {
				continue
			}
			switch strings.ToLower(k) {
			case "user-agent":
				set("user-agent", v)
			case "referer":
				set("referrer", v)
			default:
				fields = append(fields, k+": "+v)
			}
		}
	}
	return fields
}
