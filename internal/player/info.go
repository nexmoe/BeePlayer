// Package player coordinates playback and presents state to user interfaces.
package player

import (
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// Snapshot is an immutable-in-practice copy of a player's observable state.
type Snapshot struct {
	Quality                                                 StreamQuality
	RecordingKind                                           RecordKind
	PlaybackGeneration                                      uint64
	SourceRevision                                          uint64 // current file's available routes or switching state changed
	State                                                   model.PlayerState
	PlaybackFailure                                         *PlaybackFailure
	CurrentURL, MediaKey, Title, MediaTitle, Artist, Album  string
	SeriesID, EpisodeID                                     string
	catalogTitle, catalogShow                               string
	Artwork                                                 []byte
	Position, Duration, Remaining, CacheUsed, CacheDuration float64
	CacheForwardBytes                                       int64
	Buffering, PausedForCache, Seeking                      bool
	Volume                                                  float64
	Muted                                                   bool
	Speed                                                   float64
	VideoWidth, VideoHeight, DisplayWidth, DisplayHeight    int
	VideoHDR                                                bool
	DoviProfile                                             int
	DoviEL, HDRFormat                                       string
	outputVideoWidth, outputVideoHeight                     int
	outputPixelAspect                                       float64
	VideoAspect                                             float64
	VideoRotation, DisplayRotation                          int
	FPS                                                     float64
	Rotation                                                int
	Aspect, Crop                                            string
	Deinterlace                                             bool
	HWDec                                                   string
	VideoEQ                                                 model.VideoEQ
	AudioEQ                                                 model.AudioEQ
	LoopStatus                                              model.LoopStatus
	ABLoopA, ABLoopB                                        float64
	FileLoop, PlaylistLoop, Shuffle                         bool
	AudioDelay, SubDelay, SubScale, SubPos                  float64
	SubVisible                                              bool
	SecondSubDelay, SecondSubPos, SecondSubScale            float64
	SecondSubVisible                                        bool
	VideoTracks, AudioTracks, SubTracks, SecondSubTracks    []model.Track
	VID, AID, SID, SecondSID                                int
	Playlist                                                []model.PlaylistItem
	CurrentPlaylistIndex                                    int
	Chapters                                                []model.Chapter
	Segments                                                []model.MediaSegment
	ActiveSegment                                           *model.MediaSegment
	CurrentChapterIndex                                     int
	AudioDevices                                            []model.AudioDevice
	CurrentAudioDevice                                      string
	VideoFilters, AudioFilters                              []model.Filter
	ThumbnailCount                                          int
	ThumbnailsProgress                                      float64
	ThumbnailsFailed                                        bool
	IsNetworkResource                                       bool
	Live, SeekDisabled                                      bool
	IsAudioOnly                                             model.MediaAudioStatus
	InMiniPlayer, IsFullScreen, IsOnTop                     bool
	PIPStatus                                               platform.PIPStatus
	LastOSD                                                 model.OSDMessage
	VideoCodec, AudioCodec, HWDecCurrent                    string
	EstimatedFPS, AVSync                                    float64
	DroppedFrames                                           int64
	DemuxCacheDuration                                      float64
	CacheSpeed                                              int64
	CacheBufferingState                                     int
	FileFormat                                              string
	FileSize, VideoBitrate, AudioBitrate                    int64
	SampleRate                                              int
	Channels, WatchLaterHash                                string
	explicitSegments                                        bool
	segmentsPending                                         bool
	handledSegments                                         []segmentKey
}

// CanSeek distinguishes a real timeline (including a seekable live window)
// from an unknown or growing duration reported by a network demuxer.
func (s Snapshot) CanSeek() bool {
	return !s.SeekDisabled && (!s.IsNetworkResource || s.Duration > 0 && !math.IsInf(s.Duration, 0))
}

// PlaybackInfo serializes updates and delivers callbacks without holding its lock.
type PlaybackInfo struct {
	onStateChange  func() // bound before a core is published
	mu             sync.RWMutex
	pub            atomic.Pointer[Snapshot]
	state          Snapshot
	pendingSeek    *optimisticSeek
	thumbnails     []model.Thumbnail
	thumbnailEpoch uint64
	next           uint64
	listeners      map[uint64]func()
	osdListeners   map[uint64]func(model.OSDMessage)
}

type optimisticSeek struct {
	target   float64
	deadline time.Time
	timer    *time.Timer
}

// beginSeek updates the observable position while the seek is enqueued.
// Notifications run after the caller releases its queue lock.
func (p *PlaybackInfo) beginSeek(target float64, playback *segmentPlayback) func() {
	if math.IsNaN(target) || math.IsInf(target, 0) {
		return func() {}
	}
	p.mu.Lock()
	if playback != nil && !playback.matches(&p.state) {
		p.mu.Unlock()
		return nil
	}
	target = math.Max(0, target)
	if p.state.Duration > 0 {
		target = math.Min(target, p.state.Duration)
	}
	if p.pendingSeek != nil && p.pendingSeek.timer != nil {
		p.pendingSeek.timer.Stop()
	}
	pending := &optimisticSeek{target: target, deadline: time.Now().Add(750 * time.Millisecond)}
	p.pendingSeek = pending
	pending.timer = time.AfterFunc(750*time.Millisecond, func() {
		p.mu.Lock()
		if p.pendingSeek == pending {
			p.pendingSeek = nil
		}
		p.mu.Unlock()
	})
	p.state.Position = target
	p.state.Remaining = math.Max(0, p.state.Duration-target)
	if active := p.state.ActiveSegment; active != nil && !segmentContains(*active, target) {
		p.state.ActiveSegment = nil
	}
	pubSnap := p.state
	p.pub.Store(&pubSnap)
	callbacks := make([]func(), 0, len(p.listeners))
	for _, f := range p.listeners {
		callbacks = append(callbacks, f)
	}
	p.mu.Unlock()
	return func() {
		for _, f := range callbacks {
			f()
		}
	}
}

func (p *PlaybackInfo) clearPendingSeek() {
	p.mu.Lock()
	if p.pendingSeek != nil && p.pendingSeek.timer != nil {
		p.pendingSeek.timer.Stop()
	}
	p.pendingSeek = nil
	p.mu.Unlock()
}

func (p *PlaybackInfo) updatePosition(pos float64, now time.Time) {
	p.updatePositionAndSegments(pos, now, nil)
}

func (p *PlaybackInfo) updatePositionAndSegments(pos float64, now time.Time, segments func(*Snapshot)) {
	if math.IsNaN(pos) || math.IsInf(pos, 0) {
		return
	}
	p.mu.Lock()
	if pending := p.pendingSeek; pending != nil {
		if now.Before(pending.deadline) && (pos < pending.target || pos-pending.target > 0.25) {
			p.mu.Unlock()
			return
		}
		if pending.timer != nil {
			pending.timer.Stop()
		}
		p.pendingSeek = nil
	}
	previous := p.state.Position
	moved := math.Abs(pos-previous) >= 0.1
	if moved || segments != nil {
		p.state.Position = pos
	}
	active := p.state.ActiveSegment
	if segments != nil {
		// Copy handledSegments before mutating so any concurrently published
		// Snapshot in p.pub cannot race with an append or write.
		p.state.handledSegments = slices.Clone(p.state.handledSegments)
		segments(&p.state)
		if p.state.ActiveSegment != nil && p.state.ActiveSegment != active {
			seg := *p.state.ActiveSegment
			p.state.ActiveSegment = &seg
		}
	}
	if !moved && active == p.state.ActiveSegment {
		p.state.Position = previous
		p.mu.Unlock()
		return
	}
	p.state.Remaining = math.Max(0, p.state.Duration-pos)
	pubSnap := p.state
	p.pub.Store(&pubSnap)
	var callbacks []func()
	if len(p.listeners) > 0 {
		callbacks = make([]func(), 0, len(p.listeners))
		for _, f := range p.listeners {
			callbacks = append(callbacks, f)
		}
	}
	p.mu.Unlock()
	for _, f := range callbacks {
		f()
	}
}

func NewPlaybackInfo() *PlaybackInfo {
	p := &PlaybackInfo{state: Snapshot{Speed: 1, Volume: 100, SubScale: 1, SecondSubScale: 1, SubVisible: true, SecondSubVisible: true, CurrentPlaylistIndex: -1, CurrentChapterIndex: -1}}
	initSnap := p.state
	p.pub.Store(&initSnap)
	return p
}
func cloneFilters(in []model.Filter) []model.Filter {
	out := slices.Clone(in)
	for i := range out {
		if in[i].Params != nil {
			out[i].Params = make(map[string]string, len(in[i].Params))
			for k, v := range in[i].Params {
				out[i].Params[k] = v
			}
		}
	}
	return out
}
func cloneOSD(m model.OSDMessage) model.OSDMessage {
	m.ScreenshotRGBA = slices.Clone(m.ScreenshotRGBA)
	return m
}
func cloneSnapshot(s Snapshot) Snapshot {
	s.Artwork = slices.Clone(s.Artwork)
	s.VideoTracks = slices.Clone(s.VideoTracks)
	s.AudioTracks = slices.Clone(s.AudioTracks)
	s.SubTracks = slices.Clone(s.SubTracks)
	s.SecondSubTracks = slices.Clone(s.SecondSubTracks)
	s.Playlist = slices.Clone(s.Playlist)
	s.Chapters = slices.Clone(s.Chapters)
	s.Segments = slices.Clone(s.Segments)
	s.handledSegments = slices.Clone(s.handledSegments)
	if s.ActiveSegment != nil {
		segment := *s.ActiveSegment
		s.ActiveSegment = &segment
	}
	s.AudioDevices = slices.Clone(s.AudioDevices)
	s.VideoFilters = cloneFilters(s.VideoFilters)
	s.AudioFilters = cloneFilters(s.AudioFilters)
	// Bitmap payloads are transient OSD events, not snapshot state.
	s.LastOSD.ScreenshotRGBA = nil
	return s
}
func (p *PlaybackInfo) published() *Snapshot {
	if s := p.pub.Load(); s != nil {
		return s
	}
	p.mu.RLock()
	snap := p.state
	p.mu.RUnlock()
	return &snap
}

func (p *PlaybackInfo) Snapshot() Snapshot {
	return cloneSnapshot(*p.published())
}

func (p *PlaybackInfo) State() model.PlayerState {
	return p.published().State
}

// OutputState provides a consistent view for audio focus and display matching
// without cloning the playlist and tracks on every position update.
type OutputState struct {
	State              model.PlayerState
	PlaybackGeneration uint64
	IsAudioOnly        model.MediaAudioStatus
	FPS                float64
	VideoHDR           bool
	HDRFormat          string
}

func (p *PlaybackInfo) OutputState() OutputState {
	s := p.published()
	return OutputState{s.State, s.PlaybackGeneration, s.IsAudioOnly, s.FPS, s.VideoHDR, s.HDRFormat}
}

func (p *PlaybackInfo) canSeek() bool {
	return p.published().CanSeek()
}

func (p *PlaybackInfo) currentMediaMetrics() (url string, dur float64) {
	s := p.published()
	return s.CurrentURL, s.Duration
}

// SetThumbnails replaces the timeline previews. Pixel buffers are copied only
// when entering the store, and never as part of a playback snapshot.
func (p *PlaybackInfo) SetThumbnails(thumbs []model.Thumbnail, progress float64) {
	p.updateThumbnails(thumbs, progress, false, 0, false, false)
}

func (p *PlaybackInfo) currentThumbnailEpoch() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.thumbnailEpoch
}

func (p *PlaybackInfo) updateThumbnails(thumbs []model.Thumbnail, progress float64, appendBatch bool, epoch uint64, checkEpoch, failed bool) {
	batch := slices.Clone(thumbs)
	for i := range batch {
		batch[i].RGBA = slices.Clone(batch[i].RGBA)
	}
	p.mu.Lock()
	if checkEpoch && epoch != p.thumbnailEpoch {
		p.mu.Unlock()
		return
	}
	if !checkEpoch && !appendBatch {
		p.thumbnailEpoch++
	}
	if appendBatch {
		p.thumbnails = append(p.thumbnails, batch...)
	} else {
		p.thumbnails = batch
	}
	p.state.ThumbnailCount = len(p.thumbnails)
	p.state.ThumbnailsProgress = math.Max(0, math.Min(1, progress))
	p.state.ThumbnailsFailed = failed
	pubSnap := p.state
	p.pub.Store(&pubSnap)
	var callbacks []func()
	if len(p.listeners) > 0 {
		callbacks = make([]func(), 0, len(p.listeners))
		for _, f := range p.listeners {
			callbacks = append(callbacks, f)
		}
	}
	p.mu.Unlock()
	for _, f := range callbacks {
		f()
	}
}

// Update applies an atomic mutation. State changes must satisfy the model's transition guard.
func (p *PlaybackInfo) Update(fn func(*Snapshot)) bool {
	notify := p.update(fn)
	if notify == nil {
		return false
	}
	notify()
	return true
}

func detachReplacedSlices(next, prev *Snapshot) {
	if unsafe.SliceData(next.Artwork) != unsafe.SliceData(prev.Artwork) {
		next.Artwork = slices.Clone(next.Artwork)
	}
	if unsafe.SliceData(next.VideoTracks) != unsafe.SliceData(prev.VideoTracks) {
		next.VideoTracks = slices.Clone(next.VideoTracks)
	}
	if unsafe.SliceData(next.AudioTracks) != unsafe.SliceData(prev.AudioTracks) {
		next.AudioTracks = slices.Clone(next.AudioTracks)
	}
	if unsafe.SliceData(next.SubTracks) != unsafe.SliceData(prev.SubTracks) {
		next.SubTracks = slices.Clone(next.SubTracks)
	}
	if unsafe.SliceData(next.SecondSubTracks) != unsafe.SliceData(prev.SecondSubTracks) {
		next.SecondSubTracks = slices.Clone(next.SecondSubTracks)
	}
	if unsafe.SliceData(next.Playlist) != unsafe.SliceData(prev.Playlist) {
		next.Playlist = slices.Clone(next.Playlist)
	}
	if unsafe.SliceData(next.Chapters) != unsafe.SliceData(prev.Chapters) {
		next.Chapters = slices.Clone(next.Chapters)
	}
	if unsafe.SliceData(next.Segments) != unsafe.SliceData(prev.Segments) {
		next.Segments = slices.Clone(next.Segments)
	}
	if unsafe.SliceData(next.handledSegments) != unsafe.SliceData(prev.handledSegments) {
		next.handledSegments = slices.Clone(next.handledSegments)
	}
	if next.ActiveSegment != nil && next.ActiveSegment != prev.ActiveSegment {
		seg := *next.ActiveSegment
		next.ActiveSegment = &seg
	}
	if unsafe.SliceData(next.AudioDevices) != unsafe.SliceData(prev.AudioDevices) {
		next.AudioDevices = slices.Clone(next.AudioDevices)
	}
	if unsafe.SliceData(next.VideoFilters) != unsafe.SliceData(prev.VideoFilters) {
		next.VideoFilters = cloneFilters(next.VideoFilters)
	}
	if unsafe.SliceData(next.AudioFilters) != unsafe.SliceData(prev.AudioFilters) {
		next.AudioFilters = cloneFilters(next.AudioFilters)
	}
	next.LastOSD.ScreenshotRGBA = nil
}

var noopNotify = func() {}

// update commits state and returns the notification to invoke outside caller locks.
func (p *PlaybackInfo) update(fn func(*Snapshot)) func() {
	if fn == nil {
		return nil
	}
	p.mu.Lock()
	next := cloneSnapshot(p.state)
	before := next
	fn(&next)
	if !p.state.State.CanTransitionTo(next.State) {
		p.mu.Unlock()
		return nil
	}
	next.Remaining = math.Max(0, next.Duration-next.Position)
	next.ThumbnailsProgress = math.Max(0, math.Min(1, next.ThumbnailsProgress))
	changed := p.state.State != next.State || p.state.MediaKey != next.MediaKey
	detachReplacedSlices(&next, &before)
	p.state = next
	pubSnap := next
	p.pub.Store(&pubSnap)
	hasStateHook := changed && p.onStateChange != nil
	if len(p.listeners) == 0 && !hasStateHook {
		p.mu.Unlock()
		return noopNotify
	}
	callbacks := make([]func(), 0, len(p.listeners))
	for _, f := range p.listeners {
		callbacks = append(callbacks, f)
	}
	p.mu.Unlock()
	return func() {
		if hasStateHook {
			p.onStateChange()
		}
		for _, f := range callbacks {
			f()
		}
	}
}
func (p *PlaybackInfo) SetState(s model.PlayerState) bool {
	return p.Update(func(v *Snapshot) { v.State = s })
}
func (p *PlaybackInfo) OnChange(f func()) func() {
	if f == nil {
		return func() {}
	}
	p.mu.Lock()
	if p.listeners == nil {
		p.listeners = map[uint64]func(){}
	}
	p.next++
	id := p.next
	p.listeners[id] = f
	p.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { p.mu.Lock(); delete(p.listeners, id); p.mu.Unlock() }) }
}
func (p *PlaybackInfo) OnOSD(f func(model.OSDMessage)) func() {
	if f == nil {
		return func() {}
	}
	p.mu.Lock()
	if p.osdListeners == nil {
		p.osdListeners = map[uint64]func(model.OSDMessage){}
	}
	p.next++
	id := p.next
	p.osdListeners[id] = f
	p.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { p.mu.Lock(); delete(p.osdListeners, id); p.mu.Unlock() }) }
}
func (p *PlaybackInfo) EmitOSD(m model.OSDMessage) {
	// Screenshot pixels belong to the transient OSD event, not the frequently
	// cloned playback snapshot. Subscribers still receive detached pixels.
	metadata := m
	metadata.ScreenshotRGBA = nil
	p.Update(func(s *Snapshot) { s.LastOSD = metadata })
	p.mu.RLock()
	fs := make([]func(model.OSDMessage), 0, len(p.osdListeners))
	for _, f := range p.osdListeners {
		fs = append(fs, f)
	}
	p.mu.RUnlock()
	for _, f := range fs {
		f(cloneOSD(m))
	}
}
func (p *PlaybackInfo) ThumbnailAt(sec float64) *model.Thumbnail {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.thumbnails) == 0 || math.IsNaN(sec) {
		return nil
	}
	best := 0
	for i := 1; i < len(p.thumbnails); i++ {
		if math.Abs(p.thumbnails[i].RealTime-sec) < math.Abs(p.thumbnails[best].RealTime-sec) {
			best = i
		}
	}
	thumb := p.thumbnails[best]
	thumb.RGBA = slices.Clone(thumb.RGBA)
	return &thumb
}

// A new stream must not inherit telemetry from the preceding playlist item.
func (s *Snapshot) resetNetworkStats() {
	s.Quality = StreamQuality{}
	s.CacheUsed, s.CacheSpeed, s.CacheBufferingState = 0, 0, 0
	s.CacheForwardBytes = 0
	s.CacheDuration, s.DemuxCacheDuration = 0, 0
	s.PausedForCache, s.Buffering = false, false
	s.AudioBitrate, s.VideoBitrate, s.FileFormat = 0, 0, ""
}
