package render

import (
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

type outputController interface {
	GetString(string) (string, error)
	SetString(string, string) error
}

// mobileOutput borrows a native surface, never the stream. Surface callbacks
// and Close serialize through the same lock, including the synchronous mpv
// calls. Neither path may wait on a MyGo/UI operation while holding it.
type mobileOutput struct {
	mu                      sync.Mutex
	plane                   *androidPlane
	ctrl                    outputController
	publish                 func(bool)
	options                 []videoOutputOption
	android                 bool
	previous                []videoOutputOption
	track                   string
	surface                 mobilebridge.SurfaceEvent
	inactive, bound, closed bool
}

// Publish while still holding mu so a callback racing Close cannot change
// the render mode of a newer underlay after this one has released the engine.
func (m *mobileOutput) setBound(bound bool) {
	if m.bound == bound {
		return
	}
	m.bound = bound
	if m.publish != nil {
		m.publish(bound)
	}
}

func (m *mobileOutput) event(e mobilebridge.SurfaceEvent) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, nil
	}
	switch e.Kind {
	case mobilebridge.OSDCreated, mobilebridge.OSDChanged, mobilebridge.OSDDestroyed:
		if m.plane != nil {
			m.plane.surface(e)
		}
		return m.bound, nil
	case mobilebridge.WillResignActive, mobilebridge.DidEnterBackground:
		m.inactive = true
		return false, m.suspend()
	case mobilebridge.WillEnterForeground:
		// UIKit can still be inactive. Wait for didBecomeActive before Metal.
		return m.bound, nil
	case mobilebridge.DidBecomeActive:
		m.inactive = false
	case mobilebridge.SurfaceDestroyed:
		if m.surface.Handle != e.Handle {
			return m.bound, nil
		}
		m.surface = mobilebridge.SurfaceEvent{}
		return false, m.suspend()
	case mobilebridge.SurfaceCreated:
		if e.Handle == 0 {
			return m.bound, ErrUnderlayUnavailable
		}
		if m.bound && m.surface.Handle != e.Handle {
			if err := m.suspend(); err != nil {
				return false, err
			}
		}
		m.surface = e
	case mobilebridge.SurfaceChanged:
		if m.surface.Handle != e.Handle {
			return m.bound, nil
		}
		m.surface = e
		if m.android && m.bound && e.Width > 0 && e.Height > 0 {
			return true, m.ctrl.SetString("options/android-surface-size", m.size())
		}
	}
	if m.inactive || m.bound || m.surface.Handle == 0 ||
		(m.android && (m.surface.Width <= 0 || m.surface.Height <= 0)) {
		return m.bound, nil
	}
	err := m.bind()
	return m.bound, err
}

func (m *mobileOutput) size() string {
	return fmt.Sprintf("%dx%d", m.surface.Width, m.surface.Height)
}

func (m *mobileOutput) bind() error {
	opts := []videoOutputOption{{"wid", strconv.FormatUint(uint64(m.surface.Handle), 10)}}
	if m.android {
		opts = append(opts, videoOutputOption{"android-surface-size", m.size()})
	}
	opts = append(opts, m.options...)
	if m.previous == nil {
		previous := make([]videoOutputOption, 0, len(opts))
		for _, opt := range opts {
			value, err := m.ctrl.GetString("options/" + opt.name)
			if err != nil {
				return err
			}
			previous = append(previous, videoOutputOption{opt.name, value})
		}
		track, err := m.ctrl.GetString("vid")
		if err != nil {
			return err
		}
		if track == "no" || track == "" {
			return ErrUnderlayUnavailable
		}
		if err := m.ctrl.SetString("vid", "no"); err != nil {
			return err
		}
		m.track, m.previous = track, previous
	}
	for _, opt := range opts {
		if err := m.ctrl.SetString("options/"+opt.name, opt.value); err != nil {
			return errors.Join(err, m.restore())
		}
	}
	if err := m.ctrl.SetString("vid", m.track); err != nil {
		return errors.Join(err, m.restore())
	}
	m.setBound(true)
	return nil
}

// Never pause audio, stop, seek, or reload. Deselecting video makes mpv
// tear down its VO. Attempt every guard even if a previous property failed.
func (m *mobileOutput) suspend() error {
	if m.plane != nil {
		m.plane.detach()
	}
	if m.previous == nil {
		return nil
	}
	if m.bound {
		if track, err := m.ctrl.GetString("vid"); err == nil && track != "" {
			m.track = track
		}
	}
	m.setBound(false)
	return errors.Join(
		m.ctrl.SetString("vid", "no"),
		m.ctrl.SetString("options/vo", "null"),
		m.ctrl.SetString("options/wid", "0"),
	)
}

func (m *mobileOutput) restore() error {
	if m.previous == nil {
		return nil
	}
	err := m.suspend()
	for _, old := range m.previous {
		err = errors.Join(err, m.ctrl.SetString("options/"+old.name, old.value))
	}
	m.previous = nil
	return errors.Join(err, m.ctrl.SetString("vid", m.track))
}

func (m *mobileOutput) close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.surface = mobilebridge.SurfaceEvent{}
	return m.restore()
}
