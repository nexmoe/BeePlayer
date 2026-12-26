package download

import (
	"context"
	"math"
	"sync"
	"time"
)

// A bounded bucket allows a short burst and charges only bytes received.
// Waiters never reserve bandwidth, so cancellation leaves no reservation.
type tokenBucket struct {
	mu        sync.Mutex
	last      time.Time
	available float64
	perSecond float64
	burst     int
}

func newLimiter(bytesPerSecond int64) *tokenBucket {
	if bytesPerSecond <= 0 {
		return nil
	}
	burst := int(min(32<<10, max(1, bytesPerSecond/4)))
	return &tokenBucket{last: time.Now(), available: float64(burst), perSecond: float64(bytesPerSecond), burst: burst}
}

// take requires n <= burst. Workers size their read buffers to the smallest
// active bucket so even rates below one buffer per second remain usable.
func (b *tokenBucket) take(ctx context.Context, n int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.mu.Lock()
		now := time.Now()
		b.available = min(float64(b.burst), b.available+now.Sub(b.last).Seconds()*b.perSecond)
		b.last = now
		missing := float64(n) - b.available
		if missing <= 0 {
			b.available -= float64(n)
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration(math.Ceil(missing / b.perSecond * float64(time.Second)))
		b.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
