package diagnostics

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

type RuntimeStats struct {
	Goroutines   int    `json:"goroutines"`
	HeapAlloc    uint64 `json:"heap_bytes"`
	HeapInUse    uint64 `json:"heap_in_use_bytes"`
	NumGC        uint32 `json:"gc_cycles"`
	PauseTotalNS uint64 `json:"gc_pause_total_ns"`
	LastPauseNS  uint64 `json:"gc_last_pause_ns"`
}

func runtimeStats() RuntimeStats {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return RuntimeStats{Goroutines: runtime.NumGoroutine(), HeapAlloc: m.HeapAlloc, HeapInUse: m.HeapInuse, NumGC: m.NumGC, PauseTotalNS: m.PauseTotalNs, LastPauseNS: m.PauseNs[(m.NumGC+255)%256]}
}

type PlayerSnapshot struct {
	ID       int                    `json:"id"`
	State    string                 `json:"state"`
	Active   bool                   `json:"active"`
	Playback PlaybackHealthSnapshot `json:"playback"`
	Render   FramePacerSnapshot     `json:"render"`
}

type DiagnosticReport struct {
	Time             time.Time        `json:"time"`
	Version          string           `json:"version"`
	Commit           string           `json:"commit"`
	OS               string           `json:"os"`
	Arch             string           `json:"arch"`
	CPUs             int              `json:"cpus"`
	Runtime          RuntimeStats     `json:"runtime"`
	Crashes          []string         `json:"crashes"`
	Hangs            []string         `json:"hangs"`
	Players          []PlayerSnapshot `json:"players"`
	RecentLogs       []logger.Entry   `json:"recent_logs"`
	DroppedLogWrites uint64           `json:"dropped_log_writes"`
}

func BuildReport(version, commit, logsDir string, players []PlayerSnapshot, entries []logger.Entry) DiagnosticReport {
	if len(entries) > 200 {
		entries = entries[len(entries)-200:]
	}
	r := DiagnosticReport{Time: time.Now(), Version: version, Commit: commit, OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), Runtime: runtimeStats(),
		Crashes: recentDumps(logsDir, "crash"), Hangs: recentDumps(logsDir, "hang"),
		Players: slices.Clone(players), RecentLogs: slices.Clone(entries), DroppedLogWrites: logger.Default().Dropped()}
	for i := range r.Players {
		p := &r.Players[i]
		p.State = Redact(p.State)
		p.Playback.PlaybackSample = p.Playback.PlaybackSample.clean()
	}
	for i := range r.RecentLogs {
		e := &r.RecentLogs[i]
		e.Message = Redact(e.Message)
		e.Subsystem = Redact(e.Subsystem)
		e.Icon = Redact(e.Icon)
	}
	return r
}

func (r DiagnosticReport) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "BeePlayer %s (%s) %s/%s, %d CPUs, %d goroutines, heap %.1f MiB, %d GCs, %d crashes, %d hangs",
		r.Version, r.Commit, r.OS, r.Arch, r.CPUs, r.Runtime.Goroutines, float64(r.Runtime.HeapAlloc)/(1<<20), r.Runtime.NumGC, len(r.Crashes), len(r.Hangs))
	for _, p := range r.Players {
		fmt.Fprintf(&b, "\nPlayer %d %s %s %s, drops %d/%d, VO delayed %d, A/V %.0f ms, jank %d/%d, p95 %s",
			p.ID, p.State, p.Playback.VideoCodec, p.Playback.Resolution, p.Playback.DroppedFrames, p.Playback.DecoderDroppedFrames, p.Playback.VODelayedFrames, p.Playback.AVSync*1000, p.Render.JankFrames, p.Render.TotalFrames, p.Render.P95)
	}
	return b.String()
}

var dumpName = regexp.MustCompile(`^(crash|hang)-[0-9]{8}-[0-9]{6}(-[0-9]+)?\.log$`)

// Restrict deletion to our own dated regular files. Ignore unrelated user
// files and the live crash.log even if they share the same prefix.
func dumpNames(dir, kind string) []string {
	files, _ := os.ReadDir(dir)
	var names []string
	for _, entry := range files {
		name := entry.Name()
		if strings.HasPrefix(name, kind+"-") && entry.Type().IsRegular() && dumpName.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		return strings.Compare(strings.TrimSuffix(b, ".log"), strings.TrimSuffix(a, ".log"))
	})
	return names
}

func recentDumps(dir, kind string) []string {
	names := dumpNames(dir, kind)
	return names[:min(len(names), 10)]
}

func pruneDumps(dir, kind string) {
	names := dumpNames(dir, kind)
	for _, name := range names[min(len(names), 10):] {
		_ = os.Remove(filepath.Join(dir, name))
	}
}
