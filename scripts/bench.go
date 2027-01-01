// Run from the BeePlayer repository root with go run ./scripts/bench.go.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	modulePath       = "github.com/nexmoe/BeePlayer"
	videoBenchmark   = "BenchmarkRealMPV"
	playbackPattern  = "^Benchmark(Playback|ThumbnailCache|DecodePixels|StreamThumbnails|SeekCoalesce|ControllerEventDispatch|Frame|Logger|StageDanmakuPlayback|StageDanmakuFrameInto|MainWindow|MenuController|BlockCache|GatewayServeRange|FilterPlaylist|FillOpaqueAlpha)"
	baselineVersion  = 1
	regressionBudget = 25.0 // Percent relative to the baseline median.
	mib              = 1 << 20
)

var playbackPackages = []string{
	"./internal/app", "./internal/diagnostics", "./internal/ffmpeg", "./internal/hls", "./internal/logger", "./internal/mpv",
	"./internal/player", "./internal/pluginui", "./internal/render", "./internal/ui/mainwin", "./internal/ui/menu", "./internal/vfs",
}

var benchmarkPackages = slices.Concat(playbackPackages, []string{
	"./internal/ipc", "./internal/library", "./internal/plugin", "./internal/subtitle", "./internal/ui/welcome",
})

var binaryTargets = []struct {
	name, pkg string
	macBudget int64
}{
	{"BeePlayer", "./cmd/beeplayer", 64 * mib},
	{"beeplayer-cli", "./cmd/beeplayer-cli", 6 * mib},
}

var zeroAllocBenchmarks = []benchmarkKey{
	{modulePath + "/internal/diagnostics", "BenchmarkFramePacerRecord"},
	{modulePath + "/internal/ui/welcome", "BenchmarkWelcomeLibraryMemoizedQuery"},
}

type benchmarkKey struct {
	Package string `json:"package"`
	Name    string `json:"name"`
}

type benchmarkSample struct {
	benchmarkKey
	Iterations int                `json:"iterations"`
	Metrics    map[string]float64 `json:"metrics"`
}

type benchmarkRun struct {
	Version   int                 `json:"version"`
	Suite     string              `json:"suite,omitempty"`
	Benchtime string              `json:"benchtime,omitempty"`
	Count     int                 `json:"count,omitempty"`
	Procs     int                 `json:"gomaxprocs,omitempty"`
	GOOS      string              `json:"goos"`
	GOARCH    string              `json:"goarch"`
	GoVersion string              `json:"go_version"`
	CPU       string              `json:"cpu,omitempty"`
	Samples   []benchmarkSample   `json:"samples"`
	Video     []map[string]string `json:"video_playback,omitempty"`
	Sizes     map[string]int64    `json:"binary_bytes,omitempty"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := runBenchmarks(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runBenchmarks(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("bench", flag.ContinueOnError)
	flags.SetOutput(stderr)
	count := flags.Int("count", 1, "samples per benchmark")
	video := flags.Bool("e2e-video", false, "run only the real libmpv playback benchmarks (macOS, requires ffmpeg)")
	playback := flags.Bool("playback", false, "measure the playback pipeline, including preview cache, UI and rendering")
	benchtime := ""
	flags.Func("benchtime", "Go duration or iteration count (default 1s, or 3x with -e2e-video)", func(s string) error {
		if s == "" {
			return errors.New("expected a nonempty -benchtime")
		}
		benchtime = s
		return nil
	})
	save := flags.String("save", "", "write benchmark samples and measured sizes to this JSON file")
	compare := flags.String("compare", "", "compare against a saved JSON baseline")
	check := flags.Bool("check-budgets", false, "fail on a budget violation")
	size := flags.Bool("size", false, "measure stripped desktop and standalone CLI executables")
	filter := flags.String("pkg", "", "run only packages whose paths contain this string")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *count < 1 || flags.NArg() != 0 {
		return errors.New("expected -count >= 1 and no positional arguments")
	}
	if *playback && *video {
		return errors.New("choose either -playback or -e2e-video")
	}
	packages := make(map[string]bool)
	goArgs := []string{"test", "-mod=readonly", "-p=1", "-run=^$", "-benchmem", "-count=" + strconv.Itoa(*count)}
	suite, selected := "default", benchmarkPackages
	if *video {
		suite, selected = "e2e-video", []string{"./internal/player"}
		goArgs = append(goArgs, "-v", "-bench=^"+videoBenchmark)
		benchtime = cmp.Or(benchtime, "3x")
	} else {
		pattern := "."
		if *playback {
			suite, selected, pattern = "playback", playbackPackages, playbackPattern
		}
		goArgs = append(goArgs, "-bench="+pattern, "-skip=^"+videoBenchmark)
		benchtime = cmp.Or(benchtime, "1s")
	}
	goArgs = append(goArgs, "-benchtime="+benchtime)
	for _, pkg := range selected {
		if strings.Contains(pkg, *filter) {
			goArgs = append(goArgs, pkg)
			packages[modulePath+strings.TrimPrefix(pkg, ".")] = true
		}
	}
	if len(packages) == 0 {
		return fmt.Errorf("no benchmark packages match -pkg %q", *filter)
	}

	var baseline benchmarkRun
	if *compare != "" {
		data, err := os.ReadFile(*compare)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &baseline); err != nil {
			return fmt.Errorf("read benchmark baseline: %w", err)
		}
		if baseline.Version != baselineVersion || len(baseline.Samples) == 0 {
			return errors.New("baseline has an unsupported version or no benchmark samples")
		}
		if baseline.GOOS != runtime.GOOS || baseline.GOARCH != runtime.GOARCH {
			return fmt.Errorf("baseline is for %s/%s, running on %s/%s", baseline.GOOS, baseline.GOARCH, runtime.GOOS, runtime.GOARCH)
		}
		if baseline.Suite != "" && baseline.Suite != suite {
			return fmt.Errorf("baseline suite %q differs from %q", baseline.Suite, suite)
		}
		if baseline.Benchtime != "" && baseline.Benchtime != benchtime {
			return fmt.Errorf("baseline uses -benchtime=%s, running with %s", baseline.Benchtime, benchtime)
		}
	}

	var raw bytes.Buffer
	cmd := exec.CommandContext(ctx, "go", goArgs...)
	cmd.Stdout, cmd.Stderr = io.MultiWriter(stdout, &raw), stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run Go benchmarks: %w", err)
	}
	skippedVideo := runtime.GOOS != "darwin" || bytes.Contains(raw.Bytes(), []byte("--- SKIP: "+videoBenchmark))
	current, err := parseBenchmarks(&raw)
	if err != nil {
		return err
	}
	if len(current.Samples) == 0 {
		if *video && skippedVideo && *save == "" && *compare == "" {
			fmt.Fprintln(stdout, "Skipped real libmpv benchmarks (requires macOS, bundled libmpv and ffmpeg)")
			return nil
		}
		return errors.New("Go produced no benchmark samples")
	}
	current.Version, current.GoVersion = baselineVersion, runtime.Version()
	current.Suite, current.Benchtime, current.Count, current.Procs = suite, benchtime, *count, runtime.GOMAXPROCS(0)
	if *size {
		current.Sizes, err = measureBinaries(ctx, stdout, stderr)
		if err != nil {
			return err
		}
	}
	if *save != "" {
		data, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*save, append(data, '\n'), 0644); err != nil {
			return err
		}
	}

	violations := budgetViolations(current, packages)
	if *compare != "" {
		if baseline.CPU != "" && current.CPU != "" && baseline.CPU != current.CPU {
			violations = append(violations, fmt.Sprintf("baseline CPU %q differs from current CPU %q", baseline.CPU, current.CPU))
		}
		compared, regressions := compareRuns(baseline, current, packages)
		fmt.Fprintf(stdout, "Compared %d benchmark metrics and binary sizes against %s\n", compared, *compare)
		violations = append(violations, regressions...)
	}
	slices.Sort(violations)
	for _, violation := range violations {
		fmt.Fprintln(stderr, "WARNING:", violation)
	}
	if *check && len(violations) > 0 {
		return fmt.Errorf("%d budget violations", len(violations))
	}
	return nil
}

func parseBenchmarks(r io.Reader) (benchmarkRun, error) {
	var run benchmarkRun
	var pkg string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		// Native backend names are textual, so the pacing benchmark logs
		// one key=value line per sample alongside its numeric ReportMetrics.
		if _, details, ok := strings.Cut(line, ": video playback: "); ok {
			video := make(map[string]string)
			for _, field := range strings.Fields(details) {
				if name, value, ok := strings.Cut(field, "="); ok {
					video[name] = value
				}
			}
			run.Video = append(run.Video, video)
			continue
		}
		if config, value, ok := strings.Cut(line, ": "); ok {
			switch config {
			case "pkg":
				pkg = value
			case "goos":
				run.GOOS = value
			case "goarch":
				run.GOARCH = value
			case "cpu":
				run.CPU = value
			}
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "Benchmark") {
			continue
		}
		iterations, err := strconv.Atoi(fields[1])
		if err != nil || iterations < 1 || len(fields) < 4 || len(fields)%2 != 0 || pkg == "" {
			return benchmarkRun{}, fmt.Errorf("invalid benchmark line %q", line)
		}
		sample := benchmarkSample{benchmarkKey{pkg, fields[0]}, iterations, make(map[string]float64)}
		video := strings.HasPrefix(sample.Name, videoBenchmark)
		for i := 2; i < len(fields); i += 2 {
			unit := fields[i+1]
			if !video && unit != "ns/op" && unit != "B/op" && unit != "allocs/op" && unit != "MB/s" && unit != "cpu-us/op" {
				continue
			}
			value, err := strconv.ParseFloat(fields[i], 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
				return benchmarkRun{}, fmt.Errorf("invalid %s metric in %q", unit, line)
			}
			sample.Metrics[unit] = value
		}
		run.Samples = append(run.Samples, sample)
	}
	return run, scanner.Err()
}

func medianMetrics(run benchmarkRun) map[benchmarkKey]map[string]float64 {
	groups := make(map[benchmarkKey]map[string][]float64)
	for _, sample := range run.Samples {
		if groups[sample.benchmarkKey] == nil {
			groups[sample.benchmarkKey] = make(map[string][]float64)
		}
		for unit, value := range sample.Metrics {
			metrics := groups[sample.benchmarkKey]
			metrics[unit] = append(metrics[unit], value)
		}
	}
	medians := make(map[benchmarkKey]map[string]float64, len(groups))
	for key, group := range groups {
		medians[key] = make(map[string]float64, len(group))
		for unit, values := range group {
			slices.Sort(values)
			middle := len(values) / 2
			mid := values[middle]
			if len(values)%2 == 0 {
				mid = values[middle-1] + (mid-values[middle-1])/2
			}
			medians[key][unit] = mid
		}
	}
	return medians
}

// A positive delta always means a regression. Throughput improves as it grows.
func regressionPercent(before, after float64, unit string) float64 {
	if before == after {
		return 0
	}
	delta := (after - before) / before * 100
	if unit == "MB/s" || unit == "vf-fps" || unit == "delivered-fps" {
		return -delta
	}
	return delta
}

func compareRuns(baseline, current benchmarkRun, packages map[string]bool) (int, []string) {
	var violations []string
	compared, benchmarkMetrics := 0, 0
	checkDelta := func(name, unit string, before, after float64) {
		compared++
		if delta := regressionPercent(before, after, unit); delta > regressionBudget {
			violations = append(violations, fmt.Sprintf("%s %s regressed %+.1f%% (%g to %g, budget %.0f%%)",
				name, unit, delta, before, after, regressionBudget))
		}
	}
	currentMetrics := medianMetrics(current)
	for key, metrics := range medianMetrics(baseline) {
		if !packages[key.Package] {
			continue
		}
		name := key.Package + " " + key.Name
		results, ok := currentMetrics[key]
		if !ok {
			violations = append(violations, name+" is missing from the current run")
			continue
		}
		for unit, before := range metrics {
			after, ok := results[unit]
			if !ok {
				violations = append(violations, name+" is missing "+unit)
				continue
			}
			if unit == "rendered-frames" || unit == "frame-calls" {
				continue // Sample sizes depend on -benchtime.
			}
			checkDelta(name, unit, before, after)
			benchmarkMetrics++
		}
	}
	if benchmarkMetrics == 0 {
		violations = append(violations, "no matching benchmark metrics in the baseline")
	}
	for name, after := range current.Sizes {
		if before, ok := baseline.Sizes[name]; ok {
			checkDelta(name, "bytes", float64(before), float64(after))
		}
	}
	return compared, violations
}

var cpuSuffix = regexp.MustCompile(`-[0-9]+$`)

func budgetViolations(run benchmarkRun, packages map[string]bool) []string {
	var violations []string
	for _, invariant := range zeroAllocBenchmarks {
		if !packages[invariant.Package] {
			continue
		}
		seen := false
		for _, sample := range run.Samples {
			if sample.Package != invariant.Package || cpuSuffix.ReplaceAllString(sample.Name, "") != invariant.Name {
				continue
			}
			seen = true
			if allocs, ok := sample.Metrics["allocs/op"]; !ok || allocs != 0 {
				violations = append(violations, invariant.Name+" must report 0 allocs/op in every sample")
				break
			}
		}
		if !seen {
			violations = append(violations, invariant.Name+" is missing from the current run")
		}
	}
	if run.GOOS == "darwin" && run.GOARCH == "arm64" {
		for _, target := range binaryTargets {
			if size := run.Sizes[target.name]; size > target.macBudget {
				violations = append(violations, fmt.Sprintf("%s is %d bytes (budget %d bytes)", target.name, size, target.macBudget))
			}
		}
	}
	return violations
}

func measureBinaries(ctx context.Context, stdout, stderr io.Writer) (map[string]int64, error) {
	dir, err := os.MkdirTemp("", "beeplayer-bench-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	sizes := make(map[string]int64, len(binaryTargets))
	for _, target := range binaryTargets {
		path := filepath.Join(dir, target.name)
		if runtime.GOOS == "windows" {
			path += ".exe"
		}
		cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath", "-ldflags=-s -w", "-o", path, target.pkg)
		cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("build stripped %s: %w", target.name, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		sizes[target.name] = info.Size()
		fmt.Fprintf(stdout, "Size %s: %d bytes (%.2f MiB)\n", target.name, info.Size(), float64(info.Size())/mib)
	}
	return sizes, nil
}
