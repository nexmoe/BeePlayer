// Package player coordinates playback and presents state to user interfaces.
package player

import (
	"math"
	"slices"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// Snapshot is an immutable-in-practice copy of a player's observable state.
type Snapshot struct {
	State                                                   model.PlayerState
	CurrentURL, Title, MediaTitle, Artist, Album            string
	Artwork                                                 []byte
	Position, Duration, Remaining, CacheUsed, CacheDuration float64
	Buffering, PausedForCache                               bool
	Volume                                                  float64
	Muted                                                   bool
	Speed                                                   float64
	VideoWidth, VideoHeight, DisplayWidth, DisplayHeight    int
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
	CurrentChapterIndex                                     int
	AudioDevices                                            []model.AudioDevice
	CurrentAudioDevice                                      string
	VideoFilters, AudioFilters                              []model.Filter
	Thumbnails                                              []model.Thumbnail
	ThumbnailsProgress                                      float64
	IsNetworkResource                                       bool
	IsAudioOnly                                             model.MediaAudioStatus
	InMiniPlayer, IsFullScreen, IsOnTop                     bool
	PIPStatus                                               platform.PIPStatus
	LastOSD                                                 model.OSDMessage
	VideoCodec, AudioCodec, HWDecCurrent                    string
	EstimatedFPS, AVSync                                    float64
	DroppedFrames                                           int64
	DemuxCacheDuration                                      float64
	FileFormat                                              string
	FileSize, VideoBitrate, AudioBitrate                    int64
	SampleRate                                              int
	Channels, WatchLaterHash                                string
}

// PlaybackInfo serializes updates and delivers callbacks without holding its lock.
type PlaybackInfo struct {
	mu           sync.RWMutex
	state        Snapshot
	next         uint64
	listeners    map[uint64]func()
	osdListeners map[uint64]func(model.OSDMessage)
}

func NewPlaybackInfo() *PlaybackInfo {
	return &PlaybackInfo{state: Snapshot{Speed: 1, Volume: 100, SubScale: 1, SecondSubScale: 1, SubVisible: true, SecondSubVisible: true, CurrentPlaylistIndex: -1, CurrentChapterIndex: -1}}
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
	s.AudioDevices = slices.Clone(s.AudioDevices)
	s.VideoFilters = cloneFilters(s.VideoFilters)
	s.AudioFilters = cloneFilters(s.AudioFilters)
	s.Thumbnails = slices.Clone(s.Thumbnails)
	for i := range s.Thumbnails {
		s.Thumbnails[i].RGBA = slices.Clone(s.Thumbnails[i].RGBA)
	}
	s.LastOSD = cloneOSD(s.LastOSD)
	return s
}
func (p *PlaybackInfo) Snapshot() Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneSnapshot(p.state)
}

// Update applies an atomic mutation. State changes must satisfy the model's transition guard.
func (p *PlaybackInfo) Update(fn func(*Snapshot)) bool {
	if fn == nil {
		return false
	}
	p.mu.Lock()
	next := cloneSnapshot(p.state)
	fn(&next)
	if !p.state.State.CanTransitionTo(next.State) {
		p.mu.Unlock()
		return false
	}
	next.Remaining = math.Max(0, next.Duration-next.Position)
	next.ThumbnailsProgress = math.Max(0, math.Min(1, next.ThumbnailsProgress))
	p.state = cloneSnapshot(next)
	callbacks := make([]func(), 0, len(p.listeners))
	for _, f := range p.listeners {
		callbacks = append(callbacks, f)
	}
	p.mu.Unlock()
	for _, f := range callbacks {
		f()
	}
	return true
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
	p.Update(func(s *Snapshot) { s.LastOSD = cloneOSD(m) })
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
	s := p.Snapshot()
	if len(s.Thumbnails) == 0 || math.IsNaN(sec) {
		return nil
	}
	best := 0
	for i := 1; i < len(s.Thumbnails); i++ {
		if math.Abs(s.Thumbnails[i].RealTime-sec) < math.Abs(s.Thumbnails[best].RealTime-sec) {
			best = i
		}
	}
	return &s.Thumbnails[best]
}
