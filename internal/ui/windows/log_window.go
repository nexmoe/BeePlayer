package windows

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

// LogWindow presents live application logs.
type LogWindow struct {
	log *logger.Logger
	cfg *config.Store

	mu       sync.Mutex
	win      *mygo.Window
	unsub    func()
	buf      []logger.Entry
	onUpdate func([]logger.Entry)

	subsystem  *ui.Signal[string]
	minLevel   *ui.Signal[int]
	search     *ui.Signal[string]
	autoScroll *ui.Signal[bool]
	statusMsg  *ui.Signal[string]
	poster     uiPoster
}

// NewLogWindow creates a live log viewer subscribed to log (defaults to logger.Default()).
func NewLogWindow(log *logger.Logger, cfg *config.Store) *LogWindow {
	if log == nil {
		log = logger.Default()
	}
	w := &LogWindow{
		log:        log,
		cfg:        cfg,
		buf:        log.Entries(),
		subsystem:  ui.NewSignal("All"),
		minLevel:   ui.NewSignal(int(logger.LevelVerbose)),
		search:     ui.NewSignal(""),
		autoScroll: ui.NewSignal(true),
		statusMsg:  ui.NewSignal(""),
	}
	w.unsub = log.Subscribe(func(entry logger.Entry) {
		w.mu.Lock()
		w.buf = append(w.buf, entry)
		if len(w.buf) > 4000 {
			w.buf = append([]logger.Entry(nil), w.buf[len(w.buf)-4000:]...)
		}
		cb := w.onUpdate
		var snap []logger.Entry
		if cb != nil {
			snap = make([]logger.Entry, len(w.buf))
			copy(snap, w.buf)
		}
		w.mu.Unlock()
		if cb != nil {
			w.poster.post(func() { cb(snap) })
		}
	})
	return w
}

func (w *LogWindow) snapshotEntries() []logger.Entry {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]logger.Entry, len(w.buf))
	copy(out, w.buf)
	return out
}

// SetSubsystemFilter filters displayed log lines to a specific subsystem ("All" disables filtering).
func (w *LogWindow) SetSubsystemFilter(sub string) {
	if sub == "" {
		sub = "All"
	}
	w.subsystem.Set(sub)
}

// SetMinLevel filters displayed log lines to entries with Level >= minLevel.
func (w *LogWindow) SetMinLevel(level logger.Level) { w.minLevel.Set(int(level)) }

// SetSearch sets the case-insensitive search substring.
func (w *LogWindow) SetSearch(q string) { w.search.Set(q) }

// FilteredEntries returns all buffered entries matching current subsystem, level, and search filters.
func (w *LogWindow) FilteredEntries() []logger.Entry {
	return filterLogEntries(w.snapshotEntries(), w.subsystem.Peek(), logger.Level(w.minLevel.Peek()), w.search.Peek())
}

func filterLogEntries(all []logger.Entry, sub string, minLevel logger.Level, query string) []logger.Entry {
	q := strings.TrimSpace(strings.ToLower(query))
	out := make([]logger.Entry, 0, len(all))
	for _, e := range all {
		if e.Level < minLevel {
			continue
		}
		if sub != "" && sub != "All" && e.Subsystem != sub {
			continue
		}
		if q != "" {
			hay := strings.ToLower(e.Subsystem + " " + e.Message)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func collectSubsystems(all []logger.Entry) []string {
	seen := map[string]struct{}{}
	for _, e := range all {
		if e.Subsystem != "" {
			seen[e.Subsystem] = struct{}{}
		}
	}
	subs := make([]string, 0, len(seen)+1)
	for k := range seen {
		subs = append(subs, k)
	}
	sort.Strings(subs)
	return append([]string{"All"}, subs...)
}

// FormatFilteredText joins all currently filtered log lines into a single newline-delimited string.
func (w *LogWindow) FormatFilteredText() string {
	filtered := w.FilteredEntries()
	var b strings.Builder
	for _, e := range filtered {
		b.WriteString(e.Format())
		b.WriteByte('\n')
	}
	return b.String()
}

// ExportToFile writes the currently filtered log entries to path.
func (w *LogWindow) ExportToFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("export path is empty")
	}
	if err := os.WriteFile(path, []byte(w.FormatFilteredText()), 0o644); err != nil {
		w.statusMsg.Set(i18n.Tf("win.log.exportFailed", map[string]any{"err": err.Error()}))
		return err
	}
	w.statusMsg.Set(i18n.Tf("win.log.exportedTo", map[string]any{"path": path}))
	return nil
}

// Show creates (if needed) and focuses LogWindow.
func (w *LogWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     i18n.T("win.log.title"),
		Width:     760,
		Height:    480,
		MinWidth:  560,
		MinHeight: 340,
		StateKey:  "beeplayer.log",
		Content:   ui.View(w.View),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	return win
}

// Close closes the log window and unsubscribes from the logger.
func (w *LogWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	unsub := w.unsub
	w.unsub = nil
	w.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether LogWindow is currently open.
func (w *LogWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native Log Viewer window title to match the active locale.
func (w *LogWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.log.title"))
	}
}

type indexedLogEntry struct {
	ID    int
	Entry logger.Entry
}

// EmbeddedView returns a view closure suitable for mounting inside WelcomeWindow's
// single-window auxiliary sheet without creating a separate OS window.
func (w *LogWindow) EmbeddedView(onClose func()) func() {
	return func() {
		w.renderView(onClose)
	}
}

// View builds the native MyGo live log viewer UI.
func (w *LogWindow) View() {
	w.renderView(nil)
}

func (w *LogWindow) renderView(_ func()) {
	w.poster.bind()
	p := resolvePalette(w.cfg)

	entries := ui.NewSignalFunc(w.snapshotEntries(), nil)
	w.mu.Lock()
	w.onUpdate = entries.Set
	w.mu.Unlock()
	ui.OnCleanup(func() {
		w.mu.Lock()
		w.onUpdate = nil
		w.mu.Unlock()
	})

	subsystems := ui.NewMemoFunc(func() []string {
		return collectSubsystems(entries.Get())
	}, nil)

	filtered := ui.NewMemoFunc(func() []indexedLogEntry {
		raw := filterLogEntries(entries.Get(), w.subsystem.Get(), logger.Level(w.minLevel.Get()), w.search.Get())
		out := make([]indexedLogEntry, len(raw))
		for i, e := range raw {
			out[i] = indexedLogEntry{ID: i, Entry: e}
		}
		return out
	}, nil)

	levelColor := func(lvl logger.Level) s.Color {
		switch lvl {
		case logger.LevelError:
			return p.Danger
		case logger.LevelWarning:
			return s.RGB(255, 180, 40)
		case logger.LevelDebug:
			return p.Accent
		default:
			return p.TextMuted
		}
	}

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(12), s.Gap(10))).
		Children(func() {
			// Filter toolbar
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				windowSelectNamed(w.cfg, w.subsystem, subsystems, func(sub string) string {
					if sub == "All" {
						return i18n.T("common.all")
					}
					return sub
				}).Label(i18n.T("win.log.subsystemFilter")).Style(s.Width(138))
				windowSegmented(
					w.cfg,
					w.minLevel,
					i18n.T("enum.logLevel.verbose"),
					i18n.T("enum.logLevel.debug"),
					i18n.T("enum.logLevel.warning"),
					i18n.T("enum.logLevel.error"),
				).Label(i18n.T("win.log.levelFilter"))
				windowSearchInput(w.cfg, w.search).Placeholder(i18n.T("win.log.searchPlaceholder")).Label(i18n.T("win.log.searchLabel")).Style(s.Grow(1))
			})

			// Live log list
			list := ui.List(filtered, func(item indexedLogEntry) string {
				return fmt.Sprintf("%d:%d", item.ID, item.Entry.Time.UnixNano())
			}, func(item indexedLogEntry, _ ui.ListRow) {
				e := item.Entry
				ui.Row().
					Style(s.Of(s.Width(s.Fill), s.Padding(3, 8), s.Gap(8), s.Align(s.Center))).
					Children(func() {
						ui.Text(e.Time.Format("15:04:05.000")).
							Style(s.Width(82), s.FontSize(11), s.TextColor(p.TextMuted))
						ui.Text("["+e.Subsystem+"]").
							Style(s.Width(74), s.FontSize(11), s.FontWeight(s.Medium), s.SingleLine(true))
						ui.Text(strings.ToUpper(e.Level.String())).
							Style(s.Width(20), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(levelColor(e.Level)))
						ui.Text(e.Message).
							Style(s.Grow(1), s.FontSize(11.5), s.SingleLine(true))
					})
			}).
				RowHeight(22).
				Label("Log Entries").
				Style(s.Of(
					s.Grow(1),
					s.Width(s.Fill),
					s.Radius(8),
					s.Background(p.SurfaceBg),
					s.BorderWidth(1),
					s.BorderColor(p.BorderSubtle),
				))

			ui.Watch(func() int {
				n := len(filtered.Get())
				if !w.autoScroll.Get() {
					return -1
				}
				return n
			}, func(n, _ int) {
				if n > 0 {
					list.ScrollToEnd()
				}
			})

			// Bottom action bar
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				windowCheckbox(w.cfg, w.autoScroll, i18n.T("win.log.autoScroll")).Label(i18n.T("win.log.autoScroll"))
				ui.Text(w.statusMsg.Get).Style(s.Grow(1), s.FontSize(11.5), s.TextColor(p.TextMuted), s.SingleLine(true))
				ui.Button(i18n.T("common.copy")).OnClick(func() {
					if ctx := ui.Current(); ctx != nil {
						ctx.WriteClipboard(w.FormatFilteredText())
						w.statusMsg.Set(i18n.T("win.log.copiedStatus"))
					}
				})
				ui.Button(i18n.T("common.export")).OnClick(func() {
					go func() {
						dest, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
							Title:       i18n.T("win.log.exportTitle"),
							DefaultPath: "beeplayer.log",
							Filters:     []mygo.FileFilter{{Name: i18n.T("win.log.exportFilter"), Extensions: []string{"log", "txt"}}},
						})
						if err == nil && dest != "" {
							_ = w.ExportToFile(dest)
						}
					}()
				})
			})
		})
}
