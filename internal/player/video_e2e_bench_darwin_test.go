//go:build darwin

package player

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// Surface: macOS offscreen video, selected by -bench=BenchmarkRealMPV.
const videoDylib = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"

var loadVideoLibrary = sync.OnceValues(func() (*mpv.Library, error) {
	return mpv.LoadLibrary(videoDylib)
})

type videoFixture struct {
	lib   *mpv.Library
	path  string
	scale float64
}

// Generate one file per top-level benchmark. Both sub-benchmarks share it,
// and B.Loop keeps calibration from re-running the encoder.
func makeVideoFixture(b *testing.B, uhd bool) videoFixture {
	b.Helper()
	if _, err := os.Stat(videoDylib); os.IsNotExist(err) {
		b.Skip(err)
	} else if err != nil {
		b.Fatal(err)
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		b.Skip(err)
	}
	lib, err := loadVideoLibrary()
	if err != nil {
		b.Fatal(err)
	}
	f := videoFixture{lib: lib, path: filepath.Join(b.TempDir(), "clip.mp4"), scale: 1}
	size, bitrate := "1920x1080", "12M"
	encoders := []string{"h264_videotoolbox", "libx264"}
	if uhd {
		size, bitrate, f.scale = "3840x2160", "36M", 2
		encoders = []string{"hevc_videotoolbox", "h264_videotoolbox", "libx264"}
	}
	for _, encoder := range encoders {
		args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i",
			"testsrc2=size=" + size + ":rate=60:duration=6", "-c:v", encoder, "-b:v", bitrate}
		if encoder == "libx264" {
			args = append(args, "-preset", "ultrafast", "-sc_threshold", "0")
		} else {
			args = append(args, "-realtime", "1")
		}
		args = append(args, "-g", "60", "-force_key_frames", "expr:gte(n,n_forced*60)", "-movflags", "+faststart", "-y", f.path)
		ctx, cancel := context.WithTimeout(b.Context(), time.Minute)
		start := time.Now()
		out, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput()
		cancel()
		if err == nil {
			b.Logf("fixture %s 60 fps, encoder=%s, encoded in %v", size, encoder, time.Since(start))
			return f
		}
		b.Logf("%s: %v: %s", encoder, err, out)
	}
	b.Fatal("no usable ffmpeg video encoder")
	return videoFixture{}
}

type videoSession struct {
	*Core
	wake  chan struct{}
	seeks atomic.Uint64
}

func (f videoFixture) attach(b *testing.B) *videoSession {
	b.Helper()
	c := NewCore(1, CoreDeps{
		MPV:            mpv.NewNativeController(f.lib),
		PreInitOptions: map[string]string{"ao": "null", "hwdec": "auto", "pause": "no", "loop-file": "inf"},
	})
	if err := c.AttachRender(); err != nil {
		c.Shutdown()
		b.Fatal(err)
	}
	p := &videoSession{Core: c, wake: make(chan struct{}, 1)}
	c.Subscribe(func(event string, _ ...any) {
		if event == "mpv.seek" {
			p.seeks.Add(1)
		}
	})
	c.Engine.SetWake(func() {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	})
	c.Engine.SetViewportSize(1920, 1080, f.scale)
	return p
}

// SetWake also signals state changes and empty viewport redraws. Count only
// newly published pictures and keep draining wakes until the deadline.
func (p *videoSession) nextFrame(b *testing.B, deadline <-chan time.Time) time.Time {
	for {
		select {
		case <-p.wake:
			if _, changed, ok := p.Engine.Frame(time.Now()); changed && ok {
				return time.Now()
			}
			if _, err := p.Engine.State(); err != nil {
				b.Fatal(err)
			}
		case <-deadline:
			s := p.Info.Snapshot()
			b.Fatalf("timed out waiting for video: state=%v position=%.3f seeking=%v", s.State, s.Position, s.Seeking)
		}
	}
}

func (p *videoSession) open(b *testing.B, path string) {
	b.Helper()
	// A warm reopen can still publish pictures from the previous file.
	// PlaybackGeneration increments only when Core handles file-loaded.
	before := p.Info.Snapshot().PlaybackGeneration
	if p.OpenURLs([]string{path}) != 1 {
		b.Fatal("open video")
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		p.nextFrame(b, timer.C)
		s := p.Info.Snapshot()
		if s.PlaybackGeneration <= before || s.Duration <= 0 {
			continue
		}
		if pos, err := p.MPV.GetDouble("time-pos"); err == nil && pos >= 0 {
			return
		}
	}
}

// SeekAbsolute queues work and updates the UI optimistically. Check the
// native seek event, clock and seeking state against a fresh picture.
func (p *videoSession) seek(b *testing.B, target float64, exact bool) {
	b.Helper()
	before := p.seeks.Load()
	if err := p.SeekAbsolute(target, exact); err != nil {
		b.Fatal(err)
	}
	want := target
	if !exact {
		want = math.Floor(target)
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		p.nextFrame(b, timer.C)
		if p.seeks.Load() == before {
			continue
		}
		seeking, err := p.MPV.GetFlag("seeking")
		if err != nil || seeking {
			continue
		}
		pos, err := p.MPV.GetDouble("time-pos")
		if err != nil {
			continue
		}
		if math.Abs(pos-want) > 1.0/60+1e-6 {
			b.Fatalf("seek to %.3fs landed at %.5fs, expected %.5fs", target, pos, want)
		}
		return
	}
}

func BenchmarkRealMPVOpenTTFF_1080p(b *testing.B) { benchmarkVideoOpen(b, makeVideoFixture(b, false)) }
func BenchmarkRealMPVOpenTTFF_4K(b *testing.B)    { benchmarkVideoOpen(b, makeVideoFixture(b, true)) }

func benchmarkVideoOpen(b *testing.B, f videoFixture) {
	// Given a user opening the same local MP4 with a warm or new player.
	b.Run("WarmReopen", func(b *testing.B) {
		p := f.attach(b)
		defer p.Shutdown()
		p.open(b, f.path)
		// When the user reopens it, time through the first new video frame.
		for b.Loop() {
			p.open(b, f.path)
		}
		b.ReportMetric(b.Elapsed().Seconds()*1000/float64(b.N), "ms/ttff")
	})
	b.Run("ColdCore", func(b *testing.B) {
		// Then the cold measurement also includes core and renderer startup.
		for b.Loop() {
			func() {
				p := f.attach(b)
				defer p.Shutdown()
				p.open(b, f.path)
				b.StopTimer()
			}()
			b.StartTimer()
		}
		b.ReportMetric(b.Elapsed().Seconds()*1000/float64(b.N), "ms/ttff")
	})
}

func BenchmarkRealMPVSeekLatency_1080p(b *testing.B) {
	benchmarkVideoSeek(b, makeVideoFixture(b, false))
}
func BenchmarkRealMPVSeekLatency_4K(b *testing.B) { benchmarkVideoSeek(b, makeVideoFixture(b, true)) }

func benchmarkVideoSeek(b *testing.B, f videoFixture) {
	for _, mode := range []struct {
		name  string
		exact bool
	}{{"FastKeyframe", false}, {"ExactFrame", true}} {
		b.Run(mode.name, func(b *testing.B) {
			// Given a user playing a video with a keyframe each second.
			p := f.attach(b)
			defer p.Shutdown()
			p.open(b, f.path)
			// Freeze the clock after playback starts. Otherwise time-pos can
			// advance several frames while the renderer completes its GPU fence.
			if err := p.Pause(); err != nil {
				b.Fatal(err)
			}
			targets := [...]float64{1.37, 3.83, 0.62, 4.71}
			i := 0
			for b.Loop() {
				// When the user jumps between non-keyframe positions.
				target := targets[i%len(targets)]
				i++
				// Then the target or preceding keyframe must be rendered.
				p.seek(b, target, mode.exact)
			}
			b.ReportMetric(b.Elapsed().Seconds()*1000/float64(b.N), "ms/seek")
		})
	}
}

func (p *videoSession) dropCounts(b *testing.B) [3]int64 {
	b.Helper()
	var counts [3]int64
	for i, name := range []string{"frame-drop-count", "decoder-frame-drop-count", "vo-delayed-frame-count"} {
		n, err := p.MPV.GetInt(name)
		if err != nil {
			b.Fatalf("read %s: %v", name, err)
		}
		counts[i] = n
	}
	return counts
}

// The Darwin renderer logs both the selected backend and any fallback.
func (p *videoSession) reportBackend(b *testing.B, since time.Time, scale float64) {
	b.Helper()
	surface := "unknown"
	for _, entry := range logger.Default().Entries() {
		if entry.Time.Before(since) {
			continue
		}
		if name, ok := strings.CutPrefix(entry.Message, "video render backend: "); ok {
			surface = name
		} else if strings.Contains(entry.Message, "using software rendering") || strings.Contains(entry.Message, "switching to BGRA") {
			surface = "software"
		}
	}
	hw, err := p.MPV.GetString("hwdec-current")
	if err != nil {
		b.Fatal(err)
	}
	codec, err := p.MPV.GetString("video-format")
	if err != nil {
		b.Fatal(err)
	}
	version, _ := p.MPV.GetString("mpv-version")
	b.Logf("video playback: name=%s mpv-version=%s codec=%s hwdec-current=%s surface=%s viewport=1920x1080@%gx",
		b.Name(), strings.TrimPrefix(version, "mpv "), codec, hw, surface, scale)
	caps, err := platform.NewHardwareProbe().Probe(b.Context())
	if err != nil {
		b.Logf("VideoToolbox capability probe: %v", err)
	}
	for _, capability := range caps {
		if capability.Codec == codec && capability.Supported && !strings.HasPrefix(hw, "videotoolbox") {
			b.Errorf("VideoToolbox supports %s but hwdec-current=%q", codec, hw)
		}
	}
}

func BenchmarkRealMPVPlayback4K60_RenderPacing(b *testing.B) {
	benchmarkPlaybackPacing(b, makeVideoFixture(b, true))
}

func BenchmarkRealMPVPlayback1080p60_RenderPacing(b *testing.B) {
	benchmarkPlaybackPacing(b, makeVideoFixture(b, false))
}

func benchmarkPlaybackPacing(b *testing.B, f videoFixture) {
	// Given a user watching a 60 Hz clip at native resolution.
	since := time.Now()
	p := f.attach(b)
	defer p.Shutdown()
	p.open(b, f.path)
	width, _ := p.MPV.GetInt("width")
	height, _ := p.MPV.GetInt("height")
	rate, _ := p.MPV.GetDouble("container-fps")
	if width != int64(1920*f.scale) || height != int64(1080*f.scale) || rate != 60 {
		b.Fatalf("expected native 60 fps video, got %dx%d at %g fps", width, height, rate)
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	last := p.nextFrame(b, timer.C)
	start := last
	baseline := p.Engine.FrameStats()
	before := p.dropCounts(b)
	var drops [3]int64
	var fps float64
	intervals := make([]time.Duration, 0, 360)
	var loopFrames []int
	seeks := p.seeks.Load()
	cpuStart, _ := playbackUsage(b)
	// When playback continues across two-second windows, count only fresh
	// pictures. Sample libmpv once per second to survive file-loop resets.
	for b.Loop() {
		timer.Reset(10 * time.Second)
		for range 2 {
			for range 60 {
				now := p.nextFrame(b, timer.C)
				intervals = append(intervals, now.Sub(last))
				if current := p.seeks.Load(); current != seeks {
					loopFrames = append(loopFrames, len(intervals))
					seeks = current
				}
				last = now
			}
			after := p.dropCounts(b)
			for i, count := range after {
				if count < before[i] {
					before[i] = 0
				}
				drops[i] += count - before[i]
			}
			before = after
			if v, err := p.MPV.GetDouble("estimated-vf-fps"); err == nil && v > 0 {
				fps = v
			} else {
				b.Logf("estimated-vf-fps after %d frames: %v %v", len(intervals), v, err)
			}
		}
	}
	// Then report both the engine's Frame call cost and the independently
	// measured time between completed pictures, including scheduling gaps.
	cpuEnd, peakRSS := playbackUsage(b)
	// Darwin reports ru_maxrss in bytes. It is a process-lifetime high water
	// mark, including previous sub-benchmarks, never a per-frame allocation.
	b.ReportMetric((cpuEnd-cpuStart).Seconds()*1000/b.Elapsed().Seconds(), "cpu-ms/s")
	b.ReportMetric(float64(peakRSS)/(1<<20), "process-peak-MiB")
	stats := p.Engine.FrameStats()
	b.ReportMetric(float64(stats.P50)/1e3, "render-p50-us")
	b.ReportMetric(float64(stats.P95)/1e3, "render-p95-us")
	b.ReportMetric(float64(stats.P99)/1e3, "render-p99-us")
	b.ReportMetric(float64(stats.Max)/1e3, "render-max-us")
	b.ReportMetric(float64(stats.TotalFrames-baseline.TotalFrames), "frame-calls")
	b.ReportMetric(float64(stats.JankFrames-baseline.JankFrames), "jank-frames")
	b.ReportMetric(float64(drops[0]), "dropped-frames")
	b.ReportMetric(float64(drops[1]), "dec-dropped-frames")
	b.ReportMetric(float64(drops[2]), "vo-delayed-frames")
	if fps == 0 {
		b.Fatal("estimated-vf-fps unavailable throughout playback")
	}
	b.ReportMetric(fps, "vf-fps")
	n := len(intervals)
	b.ReportMetric(float64(n), "rendered-frames")
	b.ReportMetric(float64(n)/last.Sub(start).Seconds(), "delivered-fps")
	for _, i := range loopFrames {
		b.Logf("loop seek at frame %d, interval=%v", i, intervals[i-1])
	}
	slices.Sort(intervals)
	b.ReportMetric(float64(intervals[(n*50-1)/100])/1e3, "interval-p50-us")
	b.ReportMetric(float64(intervals[(n*95-1)/100])/1e3, "interval-p95-us")
	b.ReportMetric(float64(intervals[(n*99-1)/100])/1e3, "interval-p99-us")
	b.ReportMetric(float64(intervals[n-1])/1e3, "interval-max-us")
	if stats.Max == baseline.Max {
		b.Logf("engine lifetime max %v was also observed during startup", stats.Max)
	}
	p.reportBackend(b, since, f.scale)
}
