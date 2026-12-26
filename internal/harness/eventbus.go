package harness

import (
	"sync"
	"time"
)

const patchInterval = 35 * time.Millisecond

// EventBus queues immutable snapshots in order for each subscriber. A slow
// subscriber never holds the publisher or another subscriber up.
type EventBus struct {
	mu      sync.Mutex
	subs    map[*subscriber]bool
	pending map[string]*time.Timer
	closed  bool
}

type subscriber struct {
	mu    sync.Mutex
	wake  chan struct{}
	queue []Event
	done  bool
}

func (b *EventBus) Subscribe(fn func(Event)) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || fn == nil {
		return func() {}
	}
	if b.subs == nil {
		b.subs = make(map[*subscriber]bool)
	}
	sub := &subscriber{wake: make(chan struct{}, 1)}
	b.subs[sub] = true
	go sub.deliver(fn)
	return func() {
		b.mu.Lock()
		delete(b.subs, sub)
		b.mu.Unlock()
		sub.stop(false)
	}
}
func (s *subscriber) stop(drain bool) {
	s.mu.Lock()
	s.done = true
	if !drain {
		s.queue = nil
	}
	s.mu.Unlock()
	s.signal()
}
func (s *subscriber) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *subscriber) deliver(fn func(Event)) {
	for range s.wake {
		for {
			s.mu.Lock()
			if len(s.queue) == 0 {
				done := s.done
				s.mu.Unlock()
				if done {
					return
				}
				break
			}
			e := s.queue[0]
			s.queue[0] = Event{}
			s.queue = s.queue[1:]
			s.mu.Unlock()
			func() { defer func() { _ = recover() }(); fn(e) }()
		}
	}
}
func (b *EventBus) publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		s.mu.Lock()
		s.queue = append(s.queue, e)
		s.mu.Unlock()
		s.signal()
	}
}

// Schedule the snapshot itself, so intermediate tokens require no message
// copies, serialization, or database writes. Transitions call flush directly.
func (b *EventBus) schedule(id string, flush func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.pending[id] != nil {
		return
	}
	if b.pending == nil {
		b.pending = make(map[string]*time.Timer)
	}
	var timer *time.Timer
	timer = time.AfterFunc(patchInterval, func() {
		b.mu.Lock()
		if b.pending[id] != timer {
			b.mu.Unlock()
			return
		}
		delete(b.pending, id)
		b.mu.Unlock()
		flush()
	})
	b.pending[id] = timer
}
func (b *EventBus) discard(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if timer := b.pending[id]; timer != nil {
		timer.Stop()
		delete(b.pending, id)
	}
}
func (b *EventBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for _, timer := range b.pending {
		timer.Stop()
	}
	b.pending = nil
	for s := range b.subs {
		s.stop(true)
	}
	b.subs = nil
}
