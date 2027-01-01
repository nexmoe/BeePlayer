package diagnostics

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

func TestUserCrashCapture(t *testing.T) {
	if dir := os.Getenv("BEEPLAYER_TEST_PANIC_DIR"); dir != "" {
		if _, err := InstallCrashCapture(dir); err != nil {
			t.Fatal(err)
		}
		panic("test crash token=do-not-display")
	}
	t.Run("user finds the previous panic on next launch without sharing a secret", func(t *testing.T) {
		// Given a separate process using real runtime crash output.
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestUserCrashCapture$")
		cmd.Env = append(os.Environ(), "BEEPLAYER_TEST_PANIC_DIR="+dir)
		if err := cmd.Run(); err == nil {
			t.Fatal("expected a panic exit")
		}
		// When a fresh session installs crash capture.
		status, err := InstallCrashCapture(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer status.Close()
		// Then the archive contains the original stack and the preview is safe.
		data, err := os.ReadFile(status.PreviousCrashPath)
		if err != nil || !strings.Contains(string(data), "TestUserCrashCapture") || !strings.Contains(status.PreviousCrashPreview, "test crash") || strings.Contains(status.PreviousCrashPreview, "do-not-display") {
			t.Fatalf("%s %+v %v", data, status, err)
		}
		fresh, err := os.Stat(filepath.Join(dir, "crash.log"))
		if err != nil || fresh.Size() != 0 {
			t.Fatal(fresh, err)
		}
		entries := logger.Default().Entries()
		if e := entries[len(entries)-1]; e.Level != logger.LevelError || !strings.Contains(e.Message, "crash.previous_detected") {
			t.Fatal(e)
		}
	})
	t.Run("user keeps at most ten previous crashes even in a restart loop", func(t *testing.T) {
		// Given more crashes than the retention limit.
		dir := t.TempDir()
		// When they are archived within the same second.
		for i := 0; i < 13; i++ {
			if err := os.WriteFile(filepath.Join(dir, "crash.log"), []byte("panic"), 0600); err != nil {
				t.Fatal(err)
			}
			status, err := InstallCrashCapture(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err = status.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(status.PreviousCrashPath); err != nil {
				t.Fatal(err)
			}
		}
		// Then no recent file was overwritten or lost.
		names, _ := filepath.Glob(filepath.Join(dir, "crash-*.log"))
		if len(names) != 10 {
			t.Fatal(names)
		}
	})
}

func TestUserWorkerDiagnostics(t *testing.T) {
	t.Run("user can find a slow operation and a recovered worker stack", func(t *testing.T) {
		// Given a worker with an explicit recovery boundary.
		start := len(logger.Default().Entries())
		// When a slow operation panics.
		func() {
			defer RecoverAndLog(logger.General, "scan")
			defer SlowOp(logger.General, "scan", 0)()
			panic("password=confidential")
		}()
		// Then timing and stack context remain available without the password.
		records := logger.Default().Entries()[start:]
		if len(records) != 2 || !strings.Contains(records[0].Message, "event=op.slow op=scan") || records[1].Level != logger.LevelError || !strings.Contains(records[1].Message, "TestUserWorkerDiagnostics") || strings.Contains(records[1].Message, "confidential") {
			t.Fatal(records)
		}
	})
}
