package render

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// asyncSurface keeps GPU work off the caller and coalesces mpv update callbacks.
type asyncSurface struct {
	thread               *renderThreadSurface
	mu                   sync.Mutex
	width, height        int
	renderedW, renderedH int
	force                bool
	picture              ui.VideoPicture
	generation           uint64
	have                 bool
	err                  error
	signal               chan struct{}
	stop                 chan struct{}
	done                 chan struct{}
	first                chan struct{}
	firstOnce            sync.Once
	wake                 func()
}

func newAsyncSurface(lib *mpv.Library, handle uintptr, wake func()) (FrameSurface, error) {
	s := &asyncSurface{signal: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), first: make(chan struct{}), wake: wake}
	t, err := newThreadSurface(func() (FrameSurface, error) { return newPlatformSurface(lib, handle, s.request) })
	if err != nil {
		return nil, err
	}
	s.thread = t.(*renderThreadSurface)
	go s.run()
	return s, nil
}
func (s *asyncSurface) request() {
	select {
	case s.signal <- struct{}{}:
	default:
	}
}
func (s *asyncSurface) run() {
	defer close(s.done)
	var lastSlowLog time.Time
	for {
		select {
		case <-s.signal:
			s.mu.Lock()
			w, h := s.width, s.height
			s.mu.Unlock()
			flags := s.thread.Update()
			if w <= 0 || h <= 0 {
				continue
			}
			// A resize or the initial request requires a redraw even without a new frame.
			s.mu.Lock()
			force := s.force || !s.have || w != s.renderedW || h != s.renderedH
			s.force = false
			s.mu.Unlock()
			if flags&1 == 0 && !force {
				continue
			}
			started := time.Now()
			pic, err := s.thread.Render(w, h)
			elapsed := time.Since(started)
			if elapsed > 33*time.Millisecond && time.Since(lastSlowLog) >= 5*time.Second {
				logger.Logf(logger.General, logger.LevelWarning, "slow video render: %s (%dx%d)", elapsed.Round(time.Millisecond), w, h)
				lastSlowLog = time.Now()
			}
			s.mu.Lock()
			s.err = err
			alreadyHad := s.have
			if err == nil {
				s.picture = pic
				s.generation++
				s.have = true
				s.renderedW = w
				s.renderedH = h
			}
			s.mu.Unlock()
			s.firstOnce.Do(func() { close(s.first) })
			if alreadyHad && s.wake != nil {
				s.wake()
			}
		case <-s.stop:
			s.thread.Close()
			return
		}
	}
}
func (s *asyncSurface) forceRedraw() {
	s.mu.Lock()
	s.force = true
	s.mu.Unlock()
	s.request()
}
func (s *asyncSurface) Update() uint64 { return 0 }
func (s *asyncSurface) Render(w, h int) (ui.VideoPicture, error) {
	pic, _, err := s.renderFrame(w, h)
	return pic, err
}
func (s *asyncSurface) renderFrame(w, h int) (ui.VideoPicture, uint64, error) {
	s.mu.Lock()
	changed := s.width != w || s.height != h
	s.width, s.height = w, h
	have := s.have
	s.mu.Unlock()
	if changed || !have {
		s.request()
	}
	if !have {
		<-s.first
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.picture, s.generation, s.err
}
func (s *asyncSurface) Close() { close(s.stop); <-s.done }
