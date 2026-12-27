package mpv

import (
	"bytes"
	"sync"
	"testing"
)

func BenchmarkControllerEventDispatch(b *testing.B) {
	c := &Controller{}
	c.dispatchCond = sync.NewCond(&c.dispatchMu)
	done := make(chan struct{})
	go func() { c.dispatchEvents(); close(done) }()
	const burst = 256
	drained := make(chan struct{}, 1)
	n := 0
	cb := func(e Event) {
		if e.ReplyUserdata != uint64(n) {
			b.Errorf("event %d at index %d", e.ReplyUserdata, n)
		}
		n++
		if n%burst == 0 {
			drained <- struct{}{}
		}
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		c.dispatchMu.Lock()
		c.dispatchQueue = append(c.dispatchQueue, queuedEvent{cb, Event{Type: EventSeek, ReplyUserdata: uint64(i)}})
		c.dispatchCond.Signal()
		c.dispatchMu.Unlock()
		if (i+1)%burst == 0 {
			<-drained
		}
	}
	c.dispatchMu.Lock()
	c.dispatchStopped = true
	c.dispatchCond.Signal()
	c.dispatchMu.Unlock()
	<-done
	if n != b.N {
		b.Fatalf("received %d events, want %d", n, b.N)
	}
}

func TestDoviStreaming(t *testing.T) {
	t.Run("user opens a movie with an early Dolby Vision header without reading the rest", func(t *testing.T) {
		// Given an RPU that can straddle a read boundary followed by more media.
		for _, offset := range []int{0, (64 << 10) - 6, (64 << 10) - 32, (128 << 10) - 6} {
			data := append(make([]byte, offset), syntheticRPU(7, true)...)
			data = append(data, make([]byte, 1<<20)...)
			r := bytes.NewReader(data)
			// When the player identifies the enhancement layer.
			got, err := ScanDovi(r, int64(len(data)))
			// Then the complete profile is known before the scan budget is exhausted.
			if err != nil || got != (DoviInfo{Profile: 7, EL: "FEL"}) || r.Len() == 0 {
				t.Fatalf("offset=%d got=%+v remaining=%d err=%v", offset, got, r.Len(), err)
			}
		}
	})
}
