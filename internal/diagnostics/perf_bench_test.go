package diagnostics_test

import (
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/diagnostics"
	"github.com/nexmoe/BeePlayer/internal/render"
)

func BenchmarkFramePacerRecord(b *testing.B) {
	p := diagnostics.NewFramePacer()
	b.ReportAllocs()
	for b.Loop() {
		p.Record(8 * time.Millisecond)
	}
}

func BenchmarkFramePacerSnapshot(b *testing.B) {
	p := diagnostics.NewFramePacer()
	for i := range 256 {
		p.Record(time.Duration(i%16) * time.Millisecond)
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = p.Snapshot()
	}
}

func BenchmarkFrameHandoff(b *testing.B) {
	e := render.NewMPVRenderEngine()
	defer e.Close()
	b.ReportAllocs()
	for b.Loop() {
		e.Frame(time.Time{})
	}
}

func BenchmarkPlaybackHealth(b *testing.B) {
	h := diagnostics.NewPlaybackHealthTracker(1)
	s := diagnostics.PlaybackSample{HWDec: "auto", HWDecCurrent: "videotoolbox", VideoCodec: "hevc", Resolution: "3840x2160", ContainerFPS: 60, EstimatedFPS: 59.94}
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		h.Observe(now, s)
		now = now.Add(time.Second)
	}
}

func TestUserFrameInstrumentation(t *testing.T) {
	t.Run("user can poll an idle video surface without per-frame allocations", func(t *testing.T) {
		// Given a renderer with no new video available.
		e := render.NewMPVRenderEngine()
		defer e.Close()
		// When requesting the current picture, including the measurement warm-up.
		allocs := testing.AllocsPerRun(500, func() { e.Frame(time.Time{}) })
		// Then every poll is counted without allocating a new object.
		if s := e.FrameStats(); allocs != 0 || s.TotalFrames != 501 {
			t.Fatalf("allocs=%v frames=%d", allocs, s.TotalFrames)
		}
	})
}
