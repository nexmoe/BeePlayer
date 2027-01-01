package logger

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestUserLogHistory(t *testing.T) {
	t.Run("user can review the last records and unsubscribe during delivery", func(t *testing.T) {
		// Given a small history with a live reader.
		l := New(3)
		l.SetWriter(nil)
		var off func()
		var seen []Entry
		off = l.Subscribe(func(e Entry) { seen = l.Entries(); off() })
		// When the history wraps several times.
		for i := 0; i < 11; i++ {
			l.Logf(General, LevelDebug, "%d", i)
		}
		// Then the live and final snapshots are independent and ordered.
		entries := l.Entries()
		if len(seen) != 1 || seen[0].Message != "0" || len(entries) != 3 || entries[0].Message != "8" || entries[1].Message != "9" || entries[2].Message != "10" {
			t.Fatalf("%v %v", seen, entries)
		}
	})
	t.Run("user can still inspect and record activity while the console is blocked", func(t *testing.T) {
		// Given an unread pipe with no space for the next line.
		l := New(3)
		r, w := io.Pipe()
		l.SetWriter(w)
		defer l.Close()
		defer r.Close()
		// When a burst exceeds the pending write capacity.
		done := make(chan struct{})
		go func() {
			for range 5000 {
				l.Log(General, LevelDebug, "progress")
			}
			close(done)
		}()
		// Then producers and the history reader stay responsive.
		select {
		case <-done:
			if len(l.Entries()) != 3 {
				t.Fatal("missing recent activity")
			}
		case <-time.After(time.Second):
			t.Fatal("blocked behind console")
		}
	})
}

func TestUserPersistentLogs(t *testing.T) {
	t.Run("user retains only bounded backups and the latest error after a burst", func(t *testing.T) {
		// Given a session file also selected by the player preferences.
		l := New(4)
		defer l.Close()
		l.SetWriter(nil)
		path := filepath.Join(t.TempDir(), "session.log")
		if err := l.SetRotatingFile(path, 100, 2); err != nil {
			t.Fatal(err)
		}
		if err := l.SetFile(path); err != nil {
			t.Fatal(err)
		}
		// When a stream of regular messages ends with a fatal error.
		for range 20 {
			l.Log(General, LevelDebug, strings.Repeat("x", 36))
		}
		l.Log(General, LevelError, "last failure")
		// Then the error is already on disk and only two backups remain.
		files, _ := filepath.Glob(path + "*")
		if len(files) != 3 {
			t.Fatal(files)
		}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil || len(data) > 100 || (f == path && !bytes.Contains(data, []byte("last failure"))) {
				t.Fatalf("%s %q %v", f, data, err)
			}
		}
	})
	t.Run("user can export a structured event without sharing credentials", func(t *testing.T) {
		// Given structured fields containing credentials and whitespace.
		l := New(10)
		var buf bytes.Buffer
		l.SetWriter(&buf)
		defer l.Close()
		// When exporting to both history and the console.
		l.LogEvent(General, LevelWarning, "file.open", Field{"player", 2}, Field{"title", "a b"}, Field{"api_key", "sensitive"}, Field{"url", "https://me:pwd@host/a?token=hidden&b=3"})
		if err := l.Flush(); err != nil {
			t.Fatal(err)
		}
		// Then field boundaries and non-sensitive context survive.
		msg := l.Entries()[0].Message
		if !strings.HasPrefix(msg, `event=file.open player=2 title="a b"`) || !strings.Contains(msg, "host/a?") || !strings.Contains(msg, "&b=3") || !strings.Contains(buf.String(), msg) {
			t.Fatal(msg, buf.String())
		}
		for _, s := range []string{"me:pwd", "sensitive", "hidden"} {
			if strings.Contains(msg, s) {
				t.Fatal(msg)
			}
		}
	})
	t.Run("user can replace or close outputs during concurrent playback", func(t *testing.T) {
		// Given several producers and a console.
		l := New(32)
		var buf bytes.Buffer
		l.SetWriter(&buf)
		path := filepath.Join(t.TempDir(), "concurrent.log")
		// When output and subscriptions change during logging.
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 100 {
					off := l.Subscribe(func(Entry) { _ = l.Entries() })
					l.Log(General, LevelWarning, "play")
					off()
				}
			})
		}
		for range 5 {
			if err := l.SetFile(path); err != nil {
				t.Fatal(err)
			}
			l.SetWriter(&buf)
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
		}
		wg.Wait()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		// Then all lines reach the selected console exactly once.
		if bytes.Count(buf.Bytes(), []byte("play\n")) != 400 {
			t.Fatal(buf.String())
		}
	})
}

func BenchmarkLoggerRingBuffer(b *testing.B) {
	l := New(4000)
	l.SetWriter(nil)
	b.ReportAllocs()
	for b.Loop() {
		l.Log(General, LevelDebug, "frame ready")
	}
}

func TestUserSessionOutput(t *testing.T) {
	t.Run("user keeps scoped diagnostic events after disabling regular playback logging", func(t *testing.T) {
		// Given a session with optional playback logging switched off.
		l := New(0)
		path := filepath.Join(t.TempDir(), "beeplayer.log")
		if err := l.SetRotatingFile(path, 1024, 0); err != nil {
			t.Fatal(err)
		}
		l.SetSessionEvents(true)
		l.SetWriter(nil)
		l.SetLevel(LevelError)
		l.SetEnabled(false)
		// When a warning and unrelated playback details arrive.
		l.Logf(General, LevelError, "private %s", "title")
		l.LogEvent(General, LevelWarning, "ui.stall", Field{"duration_ms", 700})
		l.SetSessionEvents(false)
		l.LogEvent(General, LevelError, "other.error")
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		// Then only the selected diagnostic is retained.
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "event=ui.stall duration_ms=700") || bytes.Count(data, []byte("\n")) != 1 || l.HasFile() || l.Enabled() || l.Level() != LevelError {
			t.Fatal(string(data), err)
		}
	})
	t.Run("user retains the original file if a destination is invalid", func(t *testing.T) {
		// Given a working file without backups.
		l := New(4)
		l.SetWriter(nil)
		path := filepath.Join(t.TempDir(), "active")
		if err := l.SetRotatingFile(path, 90, 0); err != nil {
			t.Fatal(err)
		}
		// When selecting invalid limits and an unwritable path.
		if l.SetRotatingFile(path, -1, 2) == nil || l.SetFile(filepath.Join(path, "invalid")) == nil {
			t.Fatal("accepted invalid destination")
		}
		l.Log(General, LevelDebug, strings.Repeat("x", 200))
		l.Log(General, LevelError, "retained")
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		// Then the latest line is intact and the oversized line has been evicted.
		data, err := os.ReadFile(path)
		if err != nil || len(data) > 90 || !strings.HasSuffix(string(data), "retained\n") {
			t.Fatal(string(data), err)
		}
	})
	t.Run("user gets an error record even when normal writes saturate the queue", func(t *testing.T) {
		// Given a stalled consumer with real pipe backpressure.
		l := New(5)
		r, w := io.Pipe()
		defer r.Close()
		defer w.Close()
		l.SetWriter(w)
		for range 4096 {
			l.Log(General, LevelDebug, "noise")
		}
		if l.Dropped() == 0 {
			t.Fatal("missing overload count")
		}
		// When output resumes while the final error is being delivered.
		var buf bytes.Buffer
		done := make(chan error, 1)
		go func() { _, err := io.Copy(&buf, r); done <- err }()
		l.Log(General, LevelError, "fatal")
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		// Then the final error arrives once and every shed message was accounted for.
		if err := <-done; err != nil || bytes.Count(buf.Bytes(), []byte("fatal\n")) != 1 || uint64(bytes.Count(buf.Bytes(), []byte("noise\n")))+l.Dropped() != 4096 {
			t.Fatal(err, l.Dropped())
		}
	})
}
