package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestVideoBenchmarks(t *testing.T) {
	t.Run("user can run the ordinary player benchmarks without ffmpeg", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("real video benchmarks are Darwin-only")
		}
		// Given a macOS toolchain without Homebrew or other media utilities.
		t.Chdir("..")
		t.Setenv("PATH", filepath.Join(runtime.GOROOT(), "bin")+":/usr/bin:/bin")
		var out, stderr bytes.Buffer
		// When the user runs the ordinary player suite, only fast benchmarks run.
		err := runBenchmarks(t.Context(), []string{"-pkg=internal/player", "-benchtime=1x"}, &out, &stderr)
		if err != nil || !strings.Contains(out.String(), "BenchmarkSeekCoalesceStorm") || strings.Contains(out.String(), "BenchmarkRealMPV") {
			t.Fatalf("ordinary run: %v\n%s%s", err, &out, &stderr)
		}
		// Then opting in explicitly reports the skips and omits ordinary benchmarks.
		out.Reset()
		err = runBenchmarks(t.Context(), []string{"-e2e-video"}, &out, &stderr)
		if err != nil || strings.Count(out.String(), "--- SKIP: BenchmarkRealMPV") != 6 || strings.Contains(out.String(), "BenchmarkSeekCoalesceStorm") {
			t.Fatalf("video run: %v\n%s%s", err, &out, &stderr)
		}
	})
	t.Run("user selects real playback without running other packages", func(t *testing.T) {
		// Given a package filter that only matches the ordinary suite.
		var out, stderr bytes.Buffer
		// When the user requests just real video playback.
		err := runBenchmarks(t.Context(), []string{"-e2e-video", "-pkg=internal/ipc"}, &out, &stderr)
		// Then the runner explains the conflict before starting any benchmarks.
		if err == nil || !strings.Contains(err.Error(), "no benchmark packages match") || out.Len() != 0 {
			t.Fatalf("err=%v stdout=%q stderr=%q", err, &out, &stderr)
		}
	})
	t.Run("user retains video measurements in benchmark samples", func(t *testing.T) {
		// Given verbose Go benchmark output with native playback and timing metrics.
		const output = `pkg: github.com/nexmoe/BeePlayer/internal/player
BenchmarkRealMPVOpenTTFF_4K/WarmReopen
BenchmarkRealMPVOpenTTFF_4K/WarmReopen-18   3   32000000 ns/op   32 ms/ttff
BenchmarkRealMPVSeekLatency_4K/ExactFrame-18   3   42000000 ns/op   42 ms/seek
    video_e2e_bench_darwin_test.go:300: video playback: codec=hevc hwdec-current=videotoolbox surface=CGL/IOSurface viewport=1920x1080@2x
BenchmarkRealMPVPlayback4K60_RenderPacing-18   3   2e9 ns/op   0.5 render-p50-us   1 render-p95-us   1.5 render-p99-us   3 render-max-us   0 jank-frames   1 dropped-frames   2 dec-dropped-frames   3 vo-delayed-frames   60 vf-fps   16666 interval-p50-us   360 rendered-frames   12 B/op   1 allocs/op
`
		// When the user captures these results for a later comparison.
		run, err := parseBenchmarks(strings.NewReader(output))
		if err != nil {
			t.Fatal(err)
		}
		// Then the latency, frame timings and counters survive with their original units.
		want := map[string]float64{
			"ns/op": 2e9, "render-p50-us": 0.5, "render-p95-us": 1, "render-p99-us": 1.5,
			"render-max-us": 3, "jank-frames": 0, "dropped-frames": 1, "dec-dropped-frames": 2,
			"vo-delayed-frames": 3, "vf-fps": 60, "interval-p50-us": 16666, "rendered-frames": 360,
			"B/op": 12, "allocs/op": 1,
		}
		if len(run.Samples) != 3 || run.Samples[0].Metrics["ms/ttff"] != 32 ||
			run.Samples[1].Metrics["ms/seek"] != 42 || !reflect.DeepEqual(run.Samples[2].Metrics, want) {
			t.Fatalf("video samples = %+v", run.Samples)
		}
		if len(run.Video) != 1 || run.Video[0]["hwdec-current"] != "videotoolbox" || run.Video[0]["surface"] != "CGL/IOSurface" {
			t.Fatalf("video details = %+v", run.Video)
		}
	})
}

func TestParseBenchmarks(t *testing.T) {
	const output = `goos: darwin
goarch: arm64
pkg: github.com/nexmoe/BeePlayer/internal/ipc
cpu: Apple M5 Pro
BenchmarkIPCOpenRoundtrip
BenchmarkIPCOpenRoundtrip/Parallel-18      1200    2.5e4 ns/op    40.5 MB/s    40000 opens/s    256 B/op    5 allocs/op
BenchmarkIPCOpenRoundtrip/Parallel-18      1500    24000 ns/op    42.0 MB/s    251 B/op    5 allocs/op
PASS
ok  	github.com/nexmoe/BeePlayer/internal/ipc	0.4s
pkg: github.com/nexmoe/BeePlayer/internal/diagnostics
BenchmarkFramePacerRecord-18               200    4.25 ns/op    0 B/op    0 allocs/op
PASS
`
	run, err := parseBenchmarks(strings.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	if run.GOOS != "darwin" || run.GOARCH != "arm64" || run.CPU != "Apple M5 Pro" {
		t.Fatalf("incorrect platform metadata: %+v", run)
	}
	ipc := benchmarkKey{modulePath + "/internal/ipc", "BenchmarkIPCOpenRoundtrip/Parallel-18"}
	pacer := benchmarkKey{modulePath + "/internal/diagnostics", "BenchmarkFramePacerRecord-18"}
	want := []benchmarkSample{
		{ipc, 1200, map[string]float64{"ns/op": 25000, "MB/s": 40.5, "B/op": 256, "allocs/op": 5}},
		{ipc, 1500, map[string]float64{"ns/op": 24000, "MB/s": 42, "B/op": 251, "allocs/op": 5}},
		{pacer, 200, map[string]float64{"ns/op": 4.25, "B/op": 0, "allocs/op": 0}},
	}
	if !reflect.DeepEqual(run.Samples, want) {
		t.Fatalf("samples = %+v, want %+v", run.Samples, want)
	}
}

func TestParseBenchmarksRejectsInvalidRows(t *testing.T) {
	for _, row := range []string{
		"BenchmarkTask-8 0 1 ns/op",
		"BenchmarkTask-8 99 1",
		"BenchmarkTask-8 99 NaN ns/op",
		"BenchmarkTask-8 99 +Inf B/op",
		"BenchmarkTask-8 99 -1 allocs/op",
		"BenchmarkRealMPVSeekLatency_4K/ExactFrame-18 3 NaN ms/seek",
	} {
		t.Run(row, func(t *testing.T) {
			if _, err := parseBenchmarks(strings.NewReader("pkg: example.com/demo\n" + row)); err == nil {
				t.Fatal("accepted invalid benchmark row")
			}
		})
	}
}

func TestRegressionPercent(t *testing.T) {
	for _, tc := range []struct {
		unit                string
		before, after, want float64
	}{
		{"ns/op", 100, 125, 25},
		{"B/op", 100, 80, -20},
		{"allocs/op", 0, 0, 0},
		{"allocs/op", 0, 1, math.Inf(1)},
		{"MB/s", 100, 70, 30},
		{"MB/s", 100, 200, -100},
		{"MB/s", 0, 1, math.Inf(-1)},
		{"vf-fps", 60, 45, 25},
		{"delivered-fps", 60, 30, 50},
	} {
		if got := regressionPercent(tc.before, tc.after, tc.unit); got != tc.want {
			t.Errorf("%s: %g to %g = %g%%, want %g%%", tc.unit, tc.before, tc.after, got, tc.want)
		}
	}
}

func TestCompareRunsUsesMediansAndFlagsRegressions(t *testing.T) {
	key := benchmarkKey{"example.com/main", "BenchmarkTask-8"}
	other := benchmarkKey{"example.com/other", "BenchmarkTask-8"}
	removed := benchmarkKey{key.Package, "BenchmarkRemoved-8"}
	baseline := benchmarkRun{
		Samples: []benchmarkSample{
			{key, 100, map[string]float64{"ns/op": 100, "B/op": 20, "allocs/op": 0, "MB/s": 80}},
			{key, 200, map[string]float64{"ns/op": 100, "B/op": 20, "allocs/op": 0, "MB/s": 80}},
			{key, 300, map[string]float64{"ns/op": 999, "B/op": 20, "allocs/op": 0, "MB/s": 80}},
			{other, 100, map[string]float64{"ns/op": 200}},
			{removed, 100, map[string]float64{"ns/op": 200}},
		},
		Sizes: map[string]int64{"BeePlayer": 100},
	}
	current := benchmarkRun{
		Samples: []benchmarkSample{
			{key, 100, map[string]float64{"ns/op": 100, "B/op": 30, "allocs/op": 1, "MB/s": 50}},
			{key, 200, map[string]float64{"ns/op": 150, "B/op": 30, "allocs/op": 1, "MB/s": 50}},
		},
		Sizes: map[string]int64{"BeePlayer": 126},
	}
	compared, violations := compareRuns(baseline, current, map[string]bool{key.Package: true})
	if compared != 5 || len(violations) != 5 {
		t.Fatalf("compared %d metrics, violations = %v", compared, violations)
	}
	for _, want := range []string{"B/op regressed +50.0%", "allocs/op regressed +Inf%", "MB/s regressed +37.5%", "bytes regressed +26.0%", "BenchmarkRemoved-8 is missing"} {
		if !strings.Contains(strings.Join(violations, "\n"), want) {
			t.Errorf("expected %q in %v", want, violations)
		}
	}
}

func TestBudgetViolationsCheckEachSampleAndBinary(t *testing.T) {
	pacer := benchmarkKey{modulePath + "/internal/diagnostics", "BenchmarkFramePacerRecord-18"}
	welcome := benchmarkKey{modulePath + "/internal/ui/welcome", "BenchmarkWelcomeLibraryMemoizedQuery"}
	packages := map[string]bool{pacer.Package: true, welcome.Package: true}
	run := benchmarkRun{
		GOOS: "darwin", GOARCH: "arm64",
		Samples: []benchmarkSample{
			{pacer, 100, map[string]float64{"allocs/op": 0}},
			{pacer, 100, map[string]float64{"allocs/op": 0}},
			{pacer, 100, map[string]float64{"allocs/op": 1}},
		},
		Sizes: map[string]int64{"BeePlayer": binaryTargets[0].macBudget + 1, "beeplayer-cli": binaryTargets[1].macBudget},
	}
	if violations := budgetViolations(run, packages); len(violations) != 3 {
		t.Fatalf("expected pacer, missing memoized query and desktop size violations, got %v", violations)
	}
	run.Samples[2].Metrics["allocs/op"] = 0
	run.Samples = append(run.Samples, benchmarkSample{welcome, 100, map[string]float64{"allocs/op": 0}})
	run.Sizes["BeePlayer"]--
	if violations := budgetViolations(run, packages); len(violations) != 0 {
		t.Fatalf("unexpected violations: %v", violations)
	}
	delete(run.Samples[3].Metrics, "allocs/op")
	if violations := budgetViolations(run, packages); len(violations) != 1 {
		t.Fatalf("expected missing allocation metric violation, got %v", violations)
	}
}

func TestPlaybackSuite(t *testing.T) {
	t.Run("user saves playback-only samples with their workload and compares them to the same benchmark", func(t *testing.T) {
		// Given an isolated location for a short measurement.
		t.Chdir("..")
		path := filepath.Join(t.TempDir(), "playback.json")
		var out, stderr bytes.Buffer
		// When the user captures just renderer throughput.
		err := runBenchmarks(t.Context(), []string{"-playback", "-pkg=internal/render", "-benchtime=1x", "-save=" + path}, &out, &stderr)
		if err != nil {
			t.Fatalf("run: %v %s", err, &stderr)
		}
		// Then the log identifies the suite, duration and both rendering resolutions.
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			Suite, Benchtime string
			Samples          []benchmarkSample
		}
		if err = json.Unmarshal(data, &saved); err != nil || saved.Suite != "playback" || saved.Benchtime != "1x" || len(saved.Samples) < 2 {
			t.Fatalf("invalid playback log: %s (%v)", data, err)
		}
		for _, sample := range saved.Samples {
			if sample.Package != modulePath+"/internal/render" || sample.Iterations != 1 || sample.Metrics["ns/op"] <= 0 {
				t.Fatalf("wrong sample %+v", sample)
			}
		}
	})
	t.Run("user cannot compare incompatible playback and real video suites", func(t *testing.T) {
		// Given two different workload selectors.
		var out, stderr bytes.Buffer
		// When a single run requests both.
		err := runBenchmarks(t.Context(), []string{"-playback", "-e2e-video"}, &out, &stderr)
		// Then the runner explains which selectors conflict before taking samples.
		if err == nil || !strings.Contains(err.Error(), "choose either -playback or -e2e-video") || out.Len() != 0 {
			t.Fatalf("conflicting selectors: %v %s", err, &out)
		}
	})
}
