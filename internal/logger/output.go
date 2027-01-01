package logger

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

type writeRequest struct {
	entry    Entry
	fileOnly bool
	ack      chan error // non-nil for errors and flush barriers
}

// Dropped reports routine sink writes shed under backpressure. History and
// subscribers always receive these messages.
func (l *Logger) Dropped() uint64 { return l.dropped.Load() }

func (l *Logger) startWriter() {
	l.queue = make(chan writeRequest, 2048)
	l.done = make(chan error, 1)
	go writeLogs(l.queue, l.done, l.file, l.writer)
}

func writeLogs(queue <-chan writeRequest, done chan<- error, file *logFile, console io.Writer) {
	var first error
	remember := func(err error) {
		if first == nil {
			first = err
		}
	}
	for req := range queue {
		if !req.entry.Time.IsZero() {
			line := Redact(req.entry.Format()) + "\n"
			if file != nil {
				remember(file.write(line))
			}
			if console != nil && !req.fileOnly {
				_, err := io.WriteString(console, line)
				remember(err)
			}
		}
		if req.ack != nil {
			if file != nil && file.f != nil {
				remember(file.f.Sync())
			}
			req.ack <- first
			if req.entry.Time.IsZero() {
				first = nil
			}
		}
	}
	done <- first
}

// Flush waits for prior output and syncs the active file. Concurrent routine
// producers can continue to enqueue while the barrier is pending.
func (l *Logger) Flush() error {
	l.outputs.RLock()
	defer l.outputs.RUnlock()
	l.mu.RLock()
	q := l.queue
	l.mu.RUnlock()
	if q == nil {
		return nil
	}
	ack := make(chan error, 1)
	q <- writeRequest{ack: ack}
	return <-ack
}

// drain runs exclusively with respect to producers, never under the ring lock.
func (l *Logger) drain() error {
	if l.queue == nil {
		return nil
	}
	close(l.queue)
	err := <-l.done
	l.queue, l.done = nil, nil
	return err
}

// SetWriter replaces the console after draining the previous output.
func (l *Logger) SetWriter(w io.Writer) {
	l.outputs.Lock()
	defer l.outputs.Unlock()
	_ = l.drain()
	l.writer = w
}

// Close drains the writer and closes the file. Subsequent console logging
// restarts the worker lazily, preserving the original Logger contract.
func (l *Logger) Close() error {
	l.outputs.Lock()
	defer l.outputs.Unlock()
	err := l.drain()
	if l.file != nil && l.file.f != nil {
		err = errors.Join(err, l.file.f.Close())
	}
	l.file = nil
	return err
}

func (l *Logger) HasFile() bool {
	l.outputs.RLock()
	defer l.outputs.RUnlock()
	return l.file != nil
}

// SetFile preserves rotation if preferences reselect the current session log.
func (l *Logger) SetFile(path string) error { return l.setFile(path, 0, 0) }

// SetRotatingFile keeps path plus path.1 through path.maxBackups.
func (l *Logger) SetRotatingFile(path string, maxBytes int64, maxBackups int) error {
	if maxBytes <= 0 || maxBackups < 0 {
		return fmt.Errorf("invalid log rotation limits %d/%d", maxBytes, maxBackups)
	}
	return l.setFile(path, maxBytes, maxBackups)
}

func (l *Logger) setFile(path string, limit int64, backups int) error {
	l.outputs.Lock()
	defer l.outputs.Unlock()
	if f := l.file; f != nil && f.path == path && (limit == 0 || (f.limit == limit && f.backups == backups)) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	_ = l.drain()
	next := &logFile{path: path, limit: limit, backups: backups}
	if err := next.open(); err != nil {
		return err
	}
	if l.file != nil && l.file.f != nil {
		_ = l.file.f.Close()
	}
	l.file = next
	return nil
}

type logFile struct {
	path        string
	f           *os.File
	size, limit int64
	backups     int
}

func (f *logFile) open() error {
	out, err := os.OpenFile(f.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := out.Stat()
	if err != nil {
		_ = out.Close()
		return err
	}
	f.f, f.size = out, info.Size()
	return nil
}

func (f *logFile) write(line string) error {
	if f.f == nil {
		if err := f.open(); err != nil {
			return err
		}
	}
	if f.limit > 0 {
		if int64(len(line)) > f.limit {
			line = line[:f.limit-1] + "\n"
		}
		if f.size+int64(len(line)) > f.limit {
			if err := f.rotate(); err != nil {
				return err
			}
		}
	}
	n, err := f.f.WriteString(line)
	f.size += int64(n)
	return err
}

func (f *logFile) rotate() error {
	if f.backups == 0 {
		if err := f.f.Truncate(0); err != nil {
			return err
		}
		f.size = 0
		return nil
	}
	err := f.f.Close()
	f.f = nil
	if err != nil {
		return err
	}
	for i := f.backups; i > 1; i-- {
		if err := os.Rename(f.path+"."+strconv.Itoa(i-1), f.path+"."+strconv.Itoa(i)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := os.Rename(f.path, f.path+".1"); err != nil {
		return err
	}
	return f.open()
}
