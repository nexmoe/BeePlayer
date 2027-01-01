package diagnostics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

func TestUserUIStalls(t *testing.T) {
	t.Run("user can inspect a frozen UI before it recovers and see the final duration", func(t *testing.T) {
		// Given a UI event queue whose consumer is blocked, with controlled time.
		dir := t.TempDir()
		log := logger.Default()
		log.SetWriter(nil)
		defer log.SetWriter(os.Stderr)
		before := len(log.Entries())
		synctest.Test(t, func(t *testing.T) {
			queue := make(chan func(), 1)
			w := &Watchdog{LogsDir: dir, Ping: func(ack func()) { queue <- ack }, StateProvider: func() map[string]any { return map[string]any{"playing": true, "password": "hidden"} }}
			w.Start()
			w.Start()
			defer w.Stop()
			ack := <-queue
			// When a queued message remains unanswered for three virtual seconds.
			time.Sleep(3 * time.Second)
			synctest.Wait()
			// Then the hang file and event exist before the UI processes the message.
			names, _ := filepath.Glob(filepath.Join(dir, "hang-*.log"))
			if len(names) != 1 {
				t.Fatalf("hang files %v", names)
			}
			data, err := os.ReadFile(names[0])
			if err != nil || !strings.Contains(string(data), "goroutine ") || !strings.Contains(string(data), "playing") || strings.Contains(string(data), "hidden") {
				t.Fatalf("%v %s", err, data)
			}
			if entries := log.Entries()[before:]; len(entries) != 1 || !strings.Contains(entries[0].Message, "event=ui.hang") || entries[0].Level != logger.LevelError {
				t.Fatal(entries)
			}
			ack()
			synctest.Wait()
			entries := log.Entries()[before:]
			if len(entries) != 2 || !strings.Contains(entries[1].Message, "event=ui.stall duration_ms=3000") {
				t.Fatal(entries)
			}
			w.Stop()
			w.Start()
			<-queue
			w.Stop()
		})
	})
}

func TestUserWatchdogBoundaries(t *testing.T) {
	t.Run("user gets no hang warning after system suspension", func(t *testing.T) {
		// Given the watchdog itself cannot run during system suspension.
		dir := t.TempDir()
		log := logger.Default()
		log.SetWriter(nil)
		defer log.SetWriter(os.Stderr)
		before := len(log.Entries())
		synctest.Test(t, func(t *testing.T) {
			resumed := make(chan struct{})
			firstPing := true
			w := Watchdog{LogsDir: dir, Ping: func(ack func()) {
				if !firstPing {
					ack()
					return
				}
				firstPing = false
				// When both the scheduler and the UI resume after a long virtual gap.
				time.Sleep(time.Minute)
				ack()
				close(resumed)
			}}
			w.Start()
			<-resumed
			synctest.Wait()
			w.Stop()
		})
		// Then there is no hang dump or spurious stall.
		files, _ := os.ReadDir(dir)
		if len(files) != 0 || len(log.Entries()) != before {
			t.Fatal(files, log.Entries()[before:])
		}
	})
	t.Run("user gets bounded repeated dumps only after the configured cooldown", func(t *testing.T) {
		// Given an unresponsive event queue and older unrelated data.
		dir := t.TempDir()
		unrelated := filepath.Join(dir, "hang-manual.log")
		if err := os.WriteFile(unrelated, []byte("notes"), 0600); err != nil {
			t.Fatal(err)
		}
		log := logger.Default()
		log.SetWriter(nil)
		defer log.SetWriter(os.Stderr)
		before := len(log.Entries())
		synctest.Test(t, func(t *testing.T) {
			queue := make(chan func(), 1)
			w := Watchdog{LogsDir: dir, Ping: func(ack func()) { queue <- ack }, Interval: 100 * time.Millisecond, HangThreshold: time.Second, DumpCooldown: 2 * time.Second}
			w.Start()
			<-queue
			// When the UI remains unresponsive for 22 virtual seconds.
			time.Sleep(22 * time.Second)
			synctest.Wait()
			w.Stop()
		})
		// Then eleven events were emitted, ten dumps remain and user notes are safe.
		r := BuildReport("v1", "abc", dir, nil, nil)
		files, _ := os.ReadDir(dir)
		if len(log.Entries())-before != 11 || len(r.Hangs) != 10 || len(files) != 11 {
			t.Fatal(len(log.Entries())-before, files, r.Hangs)
		}
		if data, err := os.ReadFile(unrelated); err != nil || string(data) != "notes" {
			t.Fatal(err)
		}
	})
}
