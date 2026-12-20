package logger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Level matches IINA's Logger.Level (0=verbose, 1=debug, 2=warning, 3=error).
type Level int

const (
	LevelVerbose Level = iota
	LevelDebug
	LevelWarning
	LevelError
)

func (l Level) String() string {
	switch l {
	case LevelVerbose:
		return "v"
	case LevelDebug:
		return "d"
	case LevelWarning:
		return "w"
	case LevelError:
		return "e"
	default:
		return "?"
	}
}

// Entry is a single structured log record displayed in LogWindow and written to disk.
type Entry struct {
	Time      time.Time
	Subsystem string
	Icon      string
	Level     Level
	Message   string
}

func (e Entry) Format() string {
	return fmt.Sprintf("%s [%s][%s] %s",
		e.Time.Format("15:04:05.000"),
		e.Subsystem,
		e.Level.String(),
		e.Message,
	)
}

// Subsystem tags log entries by component (e.g. "player0", "mpv0", "video0", "plugin").
type Subsystem struct {
	Name string
	Icon string
}

// MakeSubsystem creates a tagged logger subsystem.
func MakeSubsystem(name string, icon string) Subsystem {
	return Subsystem{Name: name, Icon: icon}
}

var General = MakeSubsystem("iina", "info.circle")

// Logger is a thread-safe structured logger with an in-memory ring buffer,
// optional file sink, and live subscribers for the LogWindow.
type Logger struct {
	mu          sync.RWMutex
	enabled     bool
	minLevel    Level
	entries     []Entry
	maxEntries  int
	file        *os.File
	writer      io.Writer
	subscribers map[uint64]func(Entry)
	nextSubID   uint64
}

var defaultLogger = New(4000)

// Default returns the process-wide singleton logger.
func Default() *Logger { return defaultLogger }

// New creates an isolated Logger instance (useful for tests).
func New(maxEntries int) *Logger {
	if maxEntries <= 0 {
		maxEntries = 2000
	}
	return &Logger{
		enabled:     true,
		minLevel:    LevelDebug,
		entries:     make([]Entry, 0, 256),
		maxEntries:  maxEntries,
		writer:      os.Stderr,
		subscribers: make(map[uint64]func(Entry)),
	}
}

// SetEnabled controls whether the logger accepts new entries.
func (l *Logger) SetEnabled(enabled bool) {
	l.mu.Lock()
	l.enabled = enabled
	l.mu.Unlock()
}

func (l *Logger) Enabled() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.enabled
}

func (l *Logger) SetLevel(level Level) {
	l.mu.Lock()
	l.minLevel = level
	l.mu.Unlock()
}

func (l *Logger) Level() Level {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.minLevel
}

// SetFile opens the given log file and tees all accepted logs to it.
func (l *Logger) SetFile(path string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil && l.file.Name() == path {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if l.file != nil {
		_ = l.file.Close()
	}
	l.file = f
	return nil
}

// SetWriter overrides the console output writer (nil disables stderr printing).
func (l *Logger) SetWriter(w io.Writer) {
	l.mu.Lock()
	l.writer = w
	l.mu.Unlock()
}

// Close closes any attached log file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}

// Subscribe registers a live listener invoked for every new log entry.
func (l *Logger) Subscribe(fn func(Entry)) func() {
	l.mu.Lock()
	id := l.nextSubID
	l.nextSubID++
	l.subscribers[id] = fn
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		delete(l.subscribers, id)
		l.mu.Unlock()
	}
}

// Entries returns a snapshot copy of buffered log entries.
func (l *Logger) Entries() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Entry, len(l.entries))
	copy(out, l.entries)
	return out
}

// Log records a message when logging is enabled and the message meets the level threshold.
func (l *Logger) Log(sub Subsystem, level Level, msg string) {
	l.mu.Lock()
	if !l.enabled || level < l.minLevel {
		l.mu.Unlock()
		return
	}
	entry := Entry{
		Time:      time.Now(),
		Subsystem: sub.Name,
		Icon:      sub.Icon,
		Level:     level,
		Message:   msg,
	}
	if len(l.entries) >= l.maxEntries {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = entry
	} else {
		l.entries = append(l.entries, entry)
	}
	line := entry.Format() + "\n"
	if l.file != nil {
		_, _ = io.WriteString(l.file, line)
	}
	if l.writer != nil {
		_, _ = io.WriteString(l.writer, line)
	}
	subs := make([]func(Entry), 0, len(l.subscribers))
	for _, fn := range l.subscribers {
		subs = append(subs, fn)
	}
	l.mu.Unlock()

	for _, fn := range subs {
		fn(entry)
	}
}

func (l *Logger) Logf(sub Subsystem, level Level, format string, args ...any) {
	l.mu.RLock()
	ok := l.enabled && level >= l.minLevel
	l.mu.RUnlock()
	if !ok {
		return
	}
	l.Log(sub, level, fmt.Sprintf(format, args...))
}

func Log(sub Subsystem, level Level, msg string) {
	defaultLogger.Log(sub, level, msg)
}

func Logf(sub Subsystem, level Level, format string, args ...any) {
	defaultLogger.Logf(sub, level, format, args...)
}
