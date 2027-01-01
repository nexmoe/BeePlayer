package logger

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Level is the message severity (0=verbose, 1=debug, 2=warning, 3=error).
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

var General = MakeSubsystem("beeplayer", "info.circle")

// Logger is a thread-safe structured logger with an in-memory ring buffer,
// optional file sink, and live subscribers for the LogWindow.
type Logger struct {
	mu            sync.RWMutex
	enabled       bool
	minLevel      Level
	entries       []Entry
	head, count   int
	historyBytes  int
	sessionEvents bool
	// outputs is shared by producers and exclusive only during sink changes.
	// Take it before mu. The writer goroutine never takes either lock.
	outputs     sync.RWMutex
	file        *logFile
	writer      io.Writer
	queue       chan writeRequest
	done        chan error
	dropped     atomic.Uint64
	subscribers map[uint64]func(Entry)
	nextSubID   uint64
}

const (
	maxLogMessageBytes = 16 << 10
	maxLogHistoryBytes = 4 << 20
)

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
		entries:     make([]Entry, maxEntries),
		writer:      os.Stderr,
		subscribers: make(map[uint64]func(Entry)),
	}
}

// SetEnabled controls whether the logger accepts new entries.
func (l *Logger) SetEnabled(enabled bool) {
	l.mu.Lock()
	drain := l.enabled && !enabled
	l.enabled = enabled
	l.mu.Unlock()
	if drain {
		_ = l.Flush()
	}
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

// SetSessionEvents keeps explicitly structured diagnostics in the session
// log when the player preference disables ordinary verbose logging.
func (l *Logger) SetSessionEvents(enabled bool) {
	l.mu.Lock()
	l.sessionEvents = enabled
	l.mu.Unlock()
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
	out := make([]Entry, l.count)
	n := copy(out, l.entries[l.head:])
	copy(out[n:], l.entries[:l.count-n])
	return out
}

// Log records a message when logging is enabled and the message meets the level threshold.
func (l *Logger) Log(sub Subsystem, level Level, msg string) {
	l.record(sub, level, msg, false)
}

func (l *Logger) record(sub Subsystem, level Level, msg string, event bool) {
	l.outputs.RLock()
	l.mu.Lock()
	ordinary := l.enabled && level >= l.minLevel
	if !ordinary && !(event && l.sessionEvents) {
		l.mu.Unlock()
		l.outputs.RUnlock()
		return
	}
	if len(msg) > maxLogMessageBytes {
		end := maxLogMessageBytes - len("…")
		for !utf8.RuneStart(msg[end]) && end > maxLogMessageBytes-utf8.UTFMax-len("…") {
			end--
		}
		msg = msg[:end] + "…"
	}
	entry := Entry{Time: time.Now(), Subsystem: sub.Name, Icon: sub.Icon, Level: level, Message: msg}
	for l.count == len(l.entries) || (l.count > 0 && l.historyBytes+len(msg) > maxLogHistoryBytes) {
		l.historyBytes -= len(l.entries[l.head].Message)
		l.entries[l.head] = Entry{}
		l.head = (l.head + 1) % len(l.entries)
		l.count--
	}
	l.entries[(l.head+l.count)%len(l.entries)] = entry
	l.count++
	l.historyBytes += len(msg)

	var subs []func(Entry)
	if len(l.subscribers) != 0 {
		subs = make([]func(Entry), 0, len(l.subscribers))
		for _, fn := range l.subscribers {
			subs = append(subs, fn)
		}
	}
	var pending writeRequest
	if l.file != nil || (ordinary && l.writer != nil) {
		if l.queue == nil {
			l.startWriter()
		}
		req := writeRequest{entry: entry, fileOnly: !ordinary}
		if level >= LevelError {
			req.ack = make(chan error, 1)
		}
		select {
		case l.queue <- req:
			pending.ack = req.ack
		default:
			if req.ack != nil {
				pending = req
			} else {
				l.dropped.Add(1)
			}
		}
	}
	l.mu.Unlock()
	if pending.ack != nil {
		// A saturated queue can block an error producer, never the history lock.
		if pending.entry.Level >= LevelError {
			l.queue <- pending
		}
		<-pending.ack
	}
	l.outputs.RUnlock()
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
