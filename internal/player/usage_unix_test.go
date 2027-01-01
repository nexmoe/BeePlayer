//go:build darwin || linux

package player

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Process CPU includes all threads. It excludes the fixture encoder and
// external FFmpeg subprocesses. Only Darwin uses Maxrss (in bytes).
func playbackUsage(b *testing.B) (time.Duration, int64) {
	b.Helper()
	var usage unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
		b.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano()), usage.Maxrss
}

func init() {
	benchmarkCPU = func(b *testing.B) time.Duration {
		cpu, _ := playbackUsage(b)
		return cpu
	}
}
