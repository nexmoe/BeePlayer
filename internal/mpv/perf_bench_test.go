package mpv

import (
	"bytes"
	"io"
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
		c.enqueueEvent(cb, Event{Type: EventSeek, ReplyUserdata: uint64(i)})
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

func TestDoviStreamBoundaries(t *testing.T) {
	t.Run("user opens a video with a configuration box split across disk reads", func(t *testing.T) {
		// Given a Dolby Vision version 1 configuration with profile 8 and RPU data.
		box := make([]byte, 32)
		copy(box, []byte{0, 0, 0, 32, 'd', 'v', 'v', 'C', 1, 0, 16, 0x35})
		data := append(make([]byte, (64<<10)-10), box...)
		data = append(data, make([]byte, 256<<10)...)
		r := bytes.NewReader(data)
		// When opening this file and a truncated variant.
		got, err := ScanDovi(r, int64(len(data)))
		// Then only the complete box identifies the profile and further reads are unnecessary.
		if err != nil || got.Profile != 8 || r.Len() == 0 {
			t.Fatalf("info=%+v remaining=%d err=%v", got, r.Len(), err)
		}
		if got, err := ScanDovi(bytes.NewReader(box), 31); err != nil || got.Profile != 0 {
			t.Fatalf("truncated box %+v: %v", got, err)
		}
	})
	t.Run("user plays fragmented M2TS with a split enhancement layer", func(t *testing.T) {
		// Given a long transport stream and an RPU spanning two packets and a chunk boundary.
		rpu := syntheticRPU(7, true)
		var data []byte
		for i := 0; i < 344; i++ {
			packet := make([]byte, 192)
			packet[4], packet[5], packet[6], packet[7] = 0x47, 0, 42, 0x30|byte(i%16)
			var payload []byte
			switch i {
			case 340:
				payload = rpu[:len(rpu)/2]
			case 341:
				payload = rpu[len(rpu)/2:]
			default:
				payload = []byte{0xff}
			}
			packet[8] = byte(183 - len(payload))
			copy(packet[len(packet)-len(payload):], payload)
			data = append(data, packet...)
		}
		// When the first read ends before the first sync byte.
		r := io.MultiReader(bytes.NewReader(data[:3]), bytes.NewReader(data[3:]))
		got, err := ScanDovi(r, int64(len(data)))
		// Then the packet headers are stripped before interpreting the enhancement layer.
		if err != nil || got != (DoviInfo{Profile: 7, EL: "FEL"}) {
			t.Fatalf("info=%+v err=%v", got, err)
		}
	})
}
