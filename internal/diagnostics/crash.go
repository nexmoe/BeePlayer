// Package diagnostics collects local, bounded reliability diagnostics.
package diagnostics

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

type CrashStatus struct {
	PreviousCrashPath    string
	PreviousCrashPreview string
	generation           uint64
}

// The runtime has a single crash descriptor. A stale status must not close
// a newer installation, including when a test reinstalls in another folder.
var capture struct {
	sync.Mutex
	generation uint64
}

func (s CrashStatus) Close() error {
	capture.Lock()
	defer capture.Unlock()
	if s.generation == 0 || capture.generation != s.generation {
		return nil
	}
	capture.generation++
	return debug.SetCrashOutput(nil, debug.CrashOptions{})
}

// InstallCrashCapture duplicates the descriptor into the runtime. Only fatal
// signals routed through the Go runtime can be captured this way.
func InstallCrashCapture(logsDir string) (status CrashStatus, err error) {
	capture.Lock()
	defer func() {
		capture.Unlock()
		if status.PreviousCrashPath != "" {
			logger.Event(logger.General, logger.LevelError, "crash.previous_detected",
				logger.Field{Key: "path", Value: status.PreviousCrashPath}, logger.Field{Key: "preview", Value: status.PreviousCrashPreview})
		}
	}()
	if err = os.MkdirAll(logsDir, 0700); err != nil {
		return status, err
	}
	path := filepath.Join(logsDir, "crash.log")
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return status, err
	}
	if info != nil && !info.Mode().IsRegular() {
		return status, fmt.Errorf("invalid crash output %s", path)
	}
	if info != nil && info.Size() > 0 {
		archive, e := dumpPath(logsDir, "crash")
		if e != nil {
			return status, e
		}
		if err = os.Rename(path, archive); err != nil {
			return status, err
		}
		status.PreviousCrashPath = archive
		if prev, e := os.Open(archive); e == nil {
			data, _ := io.ReadAll(io.LimitReader(prev, 4096))
			_ = prev.Close()
			status.PreviousCrashPreview = Redact(string(data))
		}
		pruneDumps(logsDir, "crash")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return status, err
	}
	defer f.Close()
	if err = debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		return status, err
	}
	capture.generation++
	status.generation = capture.generation
	return status, nil
}

// dumpPath avoids overwriting evidence during rapid restarts or repeated hangs.
func dumpPath(dir, kind string) (string, error) {
	stem := filepath.Join(dir, kind+"-"+time.Now().Format("20060102-150405"))
	path := stem + ".log"
	i := 0
	if recent := recentDumps(dir, kind); len(recent) > 0 && strings.HasPrefix(recent[0], filepath.Base(stem)) {
		suffix := strings.TrimPrefix(strings.TrimSuffix(recent[0], ".log"), filepath.Base(stem)+"-")
		i, _ = strconv.Atoi(suffix)
		i++
		path = fmt.Sprintf("%s-%03d.log", stem, i)
	}
	for i++; ; i++ {
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		path = fmt.Sprintf("%s-%03d.log", stem, i)
	}
}

// RecoverAndLog must be deferred directly by a worker with an explicit
// recovery boundary. Do not use it to hide application-wide failures.
func RecoverAndLog(sub logger.Subsystem, op string) {
	if value := recover(); value != nil {
		logger.Event(sub, logger.LevelError, "worker.panic", logger.Field{Key: "op", Value: op},
			logger.Field{Key: "panic", Value: value}, logger.Field{Key: "stack", Value: string(debug.Stack())})
	}
}
