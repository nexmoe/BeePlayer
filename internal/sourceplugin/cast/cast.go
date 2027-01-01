// Package cast implements the network companion of the official Cast plugin.
// The host supplies the current media. JavaScript selects only a receiver index.
package cast

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

const ID = "io.beeplayer.cast"

var errAirPlayPlayback = errors.New("AirPlay playback failed")

type Media struct {
	URL, Title, MIME   string
	Position, Duration int
	// AirPlayAnchor resolves the originating window and point on the UI thread.
	AirPlayAnchor func() (window uintptr, x, y float64)
}

type Status struct {
	State    string `json:"state"`
	Position int    `json:"position"`
	Duration int    `json:"duration"`
}

type Renderer interface {
	Name() string
	Addr() netip.Addr
	Load(context.Context, Media) error
	Control(ctx context.Context, action string, seconds int) (Status, error)
}

type View struct {
	Status
	Devices  []string `json:"devices,omitempty"`
	Selected string   `json:"selected,omitempty"`
	Error    string   `json:"error,omitempty"`
}

type Session struct {
	mu            sync.Mutex
	ctx           context.Context
	devices       []Renderer
	active        Renderer
	cleanup       func()
	status        Status
	lease         *time.Timer
	failures      int
	airPlayFailed bool
}

func New(ctx context.Context) *Session {
	return &Session{ctx: ctx, status: Status{State: "stopped"}}
}

func (s *Session) view(code string) View {
	v := View{Status: s.status, Error: code}
	for _, d := range s.devices {
		v.Devices = append(v.Devices, d.Name())
	}
	if s.active != nil {
		v.Selected = s.active.Name()
	}
	return v
}

// A crashed or unresponsive UI cannot leave a local file server open.
// Check timer identity under the lock so an old callback cannot end a new cast.
func (s *Session) renewLease() {
	if s.lease != nil {
		s.lease.Stop()
	}
	var next *time.Timer
	next = time.AfterFunc(90*time.Second, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lease == next {
			s.release()
		}
	})
	s.lease = next
}

func (s *Session) release() {
	if s.lease != nil {
		s.lease.Stop()
		s.lease = nil
	}
	s.failures = 0
	if s.cleanup != nil {
		s.cleanup()
		s.cleanup = nil
	}
	if c, ok := s.active.(io.Closer); ok {
		_ = c.Close()
	}
	s.active = nil
	s.status = Status{State: "stopped"}
}

func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil {
		// Revoke the file URL immediately even if the receiver is unreachable.
		if s.cleanup != nil {
			s.cleanup()
			s.cleanup = nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = s.active.Control(ctx, "stop", 0)
	}
	s.release()
}

// Do serializes device operations, including a status poll while the user stops.
// No URI or network diagnostic is ever returned to the script.
func (s *Session) Do(action string, n int, media Media) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return s.view("failed")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	if action != "status" {
		s.airPlayFailed = false
	}
	switch action {
	case "discover":
		if s.active != nil {
			return s.view("failed")
		}
		found := make(chan []Renderer, 2)
		search, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		go func() { found <- discoverDLNA(search) }()
		go func() { found <- discoverCast(search) }()
		s.devices = append(<-found, (<-found)...)
		slices.SortFunc(s.devices, func(a, b Renderer) int { return strings.Compare(a.Name(), b.Name()) })
		if len(s.devices) == 0 {
			return s.view("empty")
		}
	case "start":
		if s.active != nil || n < 0 || n >= len(s.devices) {
			return s.view("failed")
		}
		if media.URL == "" {
			return s.view("noMedia")
		}
		d := s.devices[n]
		m, cleanup, err := prepare(media, d.Addr())
		if err != nil {
			return s.view("unsupported")
		}
		s.active = d
		s.cleanup = cleanup
		if err := d.Load(ctx, m); err != nil {
			s.release()
			return s.view("failed")
		}
		s.status = Status{State: "playing", Position: m.Position, Duration: m.Duration}
		s.renewLease()
	case "airplay":
		if s.active != nil || !SystemAirPlayAvailable() {
			return s.view("failed")
		}
		if media.URL == "" {
			return s.view("noMedia")
		}
		d := newSystemAirPlay()
		if err := d.Load(ctx, media); err != nil {
			if errors.Is(err, fs.ErrInvalid) {
				return s.view("unsupported")
			}
			return s.view("airPlayFailed")
		}
		s.active = d
		s.status = Status{State: "connecting", Position: media.Position, Duration: media.Duration}
		s.renewLease()
	case "pause", "resume", "stop", "seek", "status":
		if s.active == nil {
			if s.airPlayFailed {
				return s.view("airPlayFailed")
			}
			return s.view("")
		}
		if s.status.State == "connecting" && action != "stop" && action != "status" {
			return s.view("failed")
		}
		if action == "seek" && (n < 0 || n > 7*24*3600 || s.status.Duration > 0 && n > s.status.Duration) {
			return s.view("failed")
		}
		status, err := s.active.Control(ctx, action, n)
		if errors.Is(err, errAirPlayPlayback) {
			s.release()
			s.airPlayFailed = true
			return s.view("airPlayFailed")
		}
		if action == "stop" || err == nil && status.State == "stopped" {
			s.release()
		} else if err == nil {
			if action == "status" {
				s.renewLease()
				s.failures = 0
				if status.Position < 0 {
					status.Position = s.status.Position
				}
				if status.Duration <= 0 {
					status.Duration = s.status.Duration
				}
				s.status = status
			}
			if action == "seek" {
				s.status.Position = n
			}
			if action == "pause" {
				s.status.State = "paused"
			}
			if action == "resume" {
				s.status.State = "playing"
			}
		}
		if err != nil {
			if action == "status" {
				s.failures++
				if s.failures >= 3 {
					s.release()
				}
			}
			return s.view("failed")
		}
	default:
		return s.view("failed")
	}
	return s.view("")
}
