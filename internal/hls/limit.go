package hls

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"
)

// A short-lived diagnostic limit for one player only. All simultaneous
// response bodies share one clock. Never throttle cache hits or loopback IO.
type throttle struct {
	mu          sync.Mutex
	rate        int64
	until, next time.Time
	changed     chan struct{}
}

func (s *Session) LimitNetwork(bytesPerSecond int64) {
	t := &s.throttle
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.changed != nil {
		close(t.changed)
	}
	t.changed = make(chan struct{})
	t.rate = bytesPerSecond
	t.next = time.Time{}
	t.until = time.Now().Add(time.Minute)
}

func (s *Session) NetworkLimit() int64 {
	t := &s.throttle
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Now().Before(t.until) {
		return t.rate
	}
	return 0
}

func (t *throttle) pace(ctx context.Context, n int) error {
	t.mu.Lock()
	now := time.Now()
	if t.rate <= 0 || !now.Before(t.until) {
		t.mu.Unlock()
		return nil
	}
	if t.next.Before(now) {
		t.next = now
	}
	t.next = t.next.Add(time.Second * time.Duration(n) / time.Duration(t.rate))
	end, changed := t.next, t.changed
	if end.After(t.until) {
		end = t.until
	}
	t.mu.Unlock()
	timer := time.NewTimer(time.Until(end))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-changed:
		return nil
	case <-timer.C:
		return nil
	}
}

type shapedTransport struct {
	http.RoundTripper
	limit *throttle
}

func (s *Session) wrapNetwork() {
	s.client.Transport = shapedTransport{s.client.Transport, &s.throttle}
}
func (t shapedTransport) CloseIdleConnections() {
	if c, ok := t.RoundTripper.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
func (t shapedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(r)
	if err == nil && resp.Body != nil {
		resp.Body = &shapedBody{resp.Body, r.Context(), t.limit}
	}
	return resp, err
}

type shapedBody struct {
	io.ReadCloser
	ctx   context.Context
	limit *throttle
}

func (b *shapedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p[:min(len(p), 32<<10)])
	if n > 0 {
		if e := b.limit.pace(b.ctx, n); e != nil {
			return 0, e
		}
	}
	return n, err
}
