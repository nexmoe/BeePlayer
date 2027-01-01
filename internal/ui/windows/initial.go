package windows

import (
	"context"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	recentPosterWidth      = 360
	recentPosterMaxMemory  = 120
	recentPosterConcurrent = 3
)

type posterCacheEntry struct {
	bmp    *ui.Bitmap
	failed bool
}

// InitialWindow implements BeePlayer's calm, minimal Welcome Window with a responsive Recent grid.
type InitialWindow struct {
	cfg     *config.Store
	history *config.HistoryStore
	actions beeui.AppActions
	version string

	OnOpenFiles  func(paths []string)
	OnOpenURL    func(url string)
	PosterLoader func(ctx context.Context, entry model.HistoryEntry) (model.Thumbnail, bool)

	mu  sync.Mutex
	win *mygo.Window

	thumbMu    sync.Mutex
	ff         *ffmpeg.Controller
	thumbCache *ffmpeg.ThumbnailCache
	posters    map[string]posterCacheEntry
	posterRefs components.BitmapRefs
	inFlight   map[string][]func(*ui.Bitmap)
	posterSem  chan struct{}

	recentEntries *ui.Signal[[]model.HistoryEntry]
	dragOver      *ui.Signal[bool]
	poster        uiPoster
}

// NewInitialWindow creates a Welcome window controller.
func NewInitialWindow(cfg *config.Store, history *config.HistoryStore, actions beeui.AppActions, version string) *InitialWindow {
	if version == "" {
		version = "1.0.0"
	}
	w := &InitialWindow{
		cfg:           cfg,
		history:       history,
		actions:       actions,
		version:       version,
		posters:       make(map[string]posterCacheEntry),
		inFlight:      make(map[string][]func(*ui.Bitmap)),
		posterSem:     make(chan struct{}, recentPosterConcurrent),
		recentEntries: ui.NewSignalFunc([]model.HistoryEntry(nil), nil),
		dragOver:      ui.NewSignal(false),
	}
	w.Refresh()
	return w
}

// SetThumbnailProvider configures FFmpeg and the shared disk thumbnail cache used to render Recent card previews.
func (w *InitialWindow) SetThumbnailProvider(ff *ffmpeg.Controller, cache *ffmpeg.ThumbnailCache) {
	w.thumbMu.Lock()
	w.ff = ff
	w.thumbCache = cache
	w.thumbMu.Unlock()
}

// Refresh reloads recent entries from the history store.
func (w *InitialWindow) Refresh() {
	w.poster.post(func() {
		w.recentEntries.Set(w.recent())
	})
}

func (w *InitialWindow) recent() []model.HistoryEntry {
	if w.history == nil {
		return nil
	}
	return w.history.Entries()
}

// LastPlayed returns the most recent playback history entry if available.
func (w *InitialWindow) LastPlayed() (model.HistoryEntry, bool) {
	if list := w.recent(); len(list) > 0 {
		return list[0], true
	}
	return model.HistoryEntry{}, false
}

// Show creates (if needed) and focuses the InitialWindow.
func (w *InitialWindow) Show() *mygo.Window {
	w.Refresh()
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	pref := readThemePref(w.cfg)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             i18n.T("win.initial.title"),
		Width:             760,
		Height:            480,
		MinWidth:          520,
		MinHeight:         340,
		TitleBarStyle:     mygo.TitleBarHiddenInset,
		HideWindowButtons: studio.UseCustomWindowControls(),
		StateKey:          "beeplayer.initial",
		Content:           ui.View(w.View),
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
	win.SetWindowButtonsTheme(windowButtonsTheme(pref))
	return win
}

// Close closes the welcome window.
func (w *InitialWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether the window is currently open.
func (w *InitialWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native Welcome window title to match the active locale.
func (w *InitialWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.initial.title"))
	}
}

func (w *InitialWindow) applyWindowTheme(pref config.Theme) {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetWindowButtonsTheme(windowButtonsTheme(pref))
	}
}

func (w *InitialWindow) openEntry(u string) {
	if u == "" {
		return
	}
	if w.OnOpenURL != nil {
		w.OnOpenURL(u)
	} else if w.OnOpenFiles != nil {
		w.OnOpenFiles([]string{u})
	}
}

func (w *InitialWindow) peekPoster(rawURL string) (*ui.Bitmap, bool) {
	w.thumbMu.Lock()
	defer w.thumbMu.Unlock()
	entry := w.posters[rawURL]
	if entry.bmp == nil {
		if visible := w.posterRefs.Get(rawURL); visible != nil {
			return visible, true
		}
	}
	return entry.bmp, entry.bmp != nil || entry.failed
}

func (w *InitialWindow) dropPoster(rawURL string) {
	w.thumbMu.Lock()
	delete(w.posters, rawURL)
	delete(w.posterRefs, rawURL)
	w.thumbMu.Unlock()
}

func (w *InitialWindow) clearPosters() {
	w.thumbMu.Lock()
	clear(w.posters)
	clear(w.posterRefs)
	w.thumbMu.Unlock()
}

func (w *InitialWindow) canLoadPoster(e model.HistoryEntry) bool {
	if w.PosterLoader != nil {
		return true
	}
	if e.IsNetwork {
		return false
	}
	if _, ok := localHistoryPath(e.URL); !ok {
		return false
	}
	w.thumbMu.Lock()
	hasProvider := w.ff != nil || w.thumbCache != nil
	w.thumbMu.Unlock()
	return hasProvider
}

func (w *InitialWindow) requestPoster(ctx context.Context, entry model.HistoryEntry, done func(*ui.Bitmap)) {
	key := entry.URL
	w.thumbMu.Lock()
	if cached, ok := w.posters[key]; ok {
		w.thumbMu.Unlock()
		if cached.bmp != nil {
			done(cached.bmp)
		}
		return
	}
	if waiters, pending := w.inFlight[key]; pending {
		w.inFlight[key] = append(waiters, done)
		w.thumbMu.Unlock()
		return
	}
	w.inFlight[key] = []func(*ui.Bitmap){done}
	w.thumbMu.Unlock()

	go func() {
		var bmp *ui.Bitmap
		cancelled := false

		select {
		case w.posterSem <- struct{}{}:
			defer func() { <-w.posterSem }()
			thumb, ok := w.loadPoster(ctx, entry)
			if ctx.Err() != nil {
				cancelled = true
			} else if ok {
				bmp = components.ThumbnailToBitmap(&thumb)
			}
		case <-ctx.Done():
			cancelled = true
		}

		w.thumbMu.Lock()
		waiters := w.inFlight[key]
		delete(w.inFlight, key)
		if !cancelled {
			if len(w.posters) >= recentPosterMaxMemory {
				w.prunePostersLocked()
			}
			w.posters[key] = posterCacheEntry{bmp: bmp, failed: bmp == nil}
			w.posterRefs.Remember(key, bmp)
		}
		w.thumbMu.Unlock()

		if !cancelled && bmp != nil {
			for _, cb := range waiters {
				cb(bmp)
			}
		}
	}()
}

func (w *InitialWindow) prunePostersLocked() {
	active := make(map[string]struct{})
	for _, e := range w.recent() {
		active[e.URL] = struct{}{}
	}
	for k := range w.posters {
		if _, ok := active[k]; !ok {
			delete(w.posters, k)
		}
	}
	if len(w.posters) >= recentPosterMaxMemory {
		clear(w.posters)
	}
}

func (w *InitialWindow) loadPoster(ctx context.Context, entry model.HistoryEntry) (model.Thumbnail, bool) {
	if w.PosterLoader != nil {
		return w.PosterLoader(ctx, entry)
	}
	if entry.IsNetwork {
		return model.Thumbnail{}, false
	}
	path, ok := localHistoryPath(entry.URL)
	if !ok {
		return model.Thumbnail{}, false
	}
	w.thumbMu.Lock()
	ff := w.ff
	cache := w.thumbCache
	w.thumbMu.Unlock()

	posterKey, err := ffmpeg.NewCacheKey(path, recentPosterWidth)
	if err != nil {
		return model.Thumbnail{}, false
	}
	if cache != nil {
		if thumb, hit, err := cache.LookupFrame(ctx, posterKey, 0); err == nil && hit {
			return thumb, true
		}
		if ctx.Err() != nil {
			return model.Thumbnail{}, false
		}
		if timelineKey, err := ffmpeg.NewCacheKey(path, ffmpeg.TimelineThumbnailPixelWidth); err == nil {
			if thumb, hit, err := cache.LookupFrame(ctx, timelineKey, entry.Progress.Seconds()); err == nil && hit {
				return thumb, true
			}
		}
		if ctx.Err() != nil {
			return model.Thumbnail{}, false
		}
	}
	if ff == nil {
		return model.Thumbnail{}, false
	}
	seekSec := posterSeekSeconds(entry)
	thumb, batch, err := ff.ExtractPoster(ctx, path, recentPosterWidth, seekSec)
	if err != nil {
		return model.Thumbnail{}, false
	}
	if cache != nil {
		_ = cache.StoreBatch(posterKey, batch)
	}
	return thumb, true
}

func posterSeekSeconds(entry model.HistoryEntry) float64 {
	if isAudioFilename(entry.URL) {
		return 0
	}
	dur := entry.Duration.Seconds()
	prog := entry.Progress.Seconds()
	if prog >= 1 && (dur <= 0 || prog < dur-1) {
		return prog
	}
	if dur >= 10 {
		return min(dur*0.15, 30)
	}
	if dur > 1 {
		return dur * 0.2
	}
	return 0
}

func localHistoryPath(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if !strings.Contains(raw, "://") {
		return raw, true
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", false
	}
	return filepath.FromSlash(p), true
}

func isAudioFilename(raw string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(raw)), ".")
	return ext != "" && slices.Contains(model.AudioExtensions, ext)
}

func recentPlaceholderIcon(entry model.HistoryEntry) string {
	if entry.IsNetwork {
		return "network"
	}
	if isAudioFilename(entry.Name) || isAudioFilename(entry.URL) {
		return "music"
	}
	return "video"
}

// welcomeColors mirrors the Settings window's Kubai Studio light & dark tokens
// so Welcome and Settings share a single cohesive light/dark surface language.
type welcomeColors struct {
	dark              bool
	canvas            s.Color
	sidebarBg         s.Color
	dragBg            s.Color
	dragRing          s.Color
	divider           s.Color
	markFg            s.Color
	actionBg          s.Color
	actionHoverBg     s.Color
	actionPressedBg   s.Color
	actionBorder      s.Color
	actionHoverBorder s.Color
	inputBg           s.Color
	inputHoverBg      s.Color
	inputFocusBg      s.Color
	inputBorder       s.Color
	inputHoverBorder  s.Color
	inputFocusBorder  s.Color
	rowHoverBg        s.Color
	rowPressedBg      s.Color
	thumbBg           s.Color
	thumbBorder       s.Color
	thumbHoverBorder  s.Color
	thumbIcon         s.Color
	badgeBg           s.Color
	badgeFg           s.Color
	removeBg          s.Color
	removeHoverBg     s.Color
	removeBorder      s.Color
	removeFg          s.Color
	removeHoverFg     s.Color
	textPrimary       s.Color
	textSecondary     s.Color
	textMuted         s.Color
	progTrack         s.Color
	progFill          s.Color
}

var (
	welcomeActionTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	welcomeCardTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 115 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors: true,
		Pose:   true,
	}
	welcomeDragTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
			Oklab:    true,
		},
		Colors:  true,
		Opacity: true,
	}

	welcomeLightColors = welcomeColors{
		dark:              false,
		canvas:            s.Hex("#FFFFFF"),
		sidebarBg:         s.Hex("#FAFAFA"),
		dragBg:            s.Hex("#F5F5F5"),
		dragRing:          s.Hex("#A1A1A1"),
		divider:           s.Hex("#E5E5E5"),
		markFg:            s.Hex("#0A0A0A"),
		actionBg:          s.Hex("#FFFFFF"),
		actionHoverBg:     s.Hex("#F5F5F5"),
		actionPressedBg:   s.Hex("#EBEBEB"),
		actionBorder:      s.Hex("#E5E5E5"),
		actionHoverBorder: s.Hex("#D7D7D7"),
		inputBg:           s.Hex("#F5F5F5"),
		inputHoverBg:      s.Hex("#F0F0F0"),
		inputFocusBg:      s.Hex("#FFFFFF"),
		inputBorder:       s.Hex("#E5E5E5"),
		inputHoverBorder:  s.Hex("#CCCCCC"),
		inputFocusBorder:  s.Hex("#A1A1A1"),
		rowHoverBg:        s.Hex("#F5F5F5"),
		rowPressedBg:      s.Hex("#EBEBEB"),
		thumbBg:           s.Hex("#F4F4F5"),
		thumbBorder:       s.Hex("#E5E5E5"),
		thumbHoverBorder:  s.Hex("#CCCCCC"),
		thumbIcon:         s.Hex("#A1A1A1"),
		badgeBg:           s.RGBA(0, 0, 0, 0.06),
		badgeFg:           s.Hex("#525252"),
		removeBg:          s.RGBA(255, 255, 255, 0.92),
		removeHoverBg:     s.Hex("#FFFFFF"),
		removeBorder:      s.Hex("#D7D7D7"),
		removeFg:          s.Hex("#525252"),
		removeHoverFg:     s.Hex("#0A0A0A"),
		textPrimary:       s.Hex("#0A0A0A"),
		textSecondary:     s.Hex("#737373"),
		textMuted:         s.Hex("#8E8E8E"),
		progTrack:         s.RGBA(0, 0, 0, 0.08),
		progFill:          s.Hex("#525252"),
	}

	welcomeDarkColors = welcomeColors{
		dark:              true,
		canvas:            s.Hex("#0A0A0A"),
		sidebarBg:         s.Hex("#121212"),
		dragBg:            s.Hex("#121212"),
		dragRing:          s.Hex("#737373"),
		divider:           s.RGBA(255, 255, 255, 0.09),
		markFg:            s.Hex("#FAFAFA"),
		actionBg:          s.Hex("#1A1A1A"),
		actionHoverBg:     s.Hex("#222222"),
		actionPressedBg:   s.Hex("#2C2C2C"),
		actionBorder:      s.RGBA(255, 255, 255, 0.10),
		actionHoverBorder: s.RGBA(255, 255, 255, 0.16),
		inputBg:           s.Hex("#111111"),
		inputHoverBg:      s.Hex("#181818"),
		inputFocusBg:      s.Hex("#1C1C1C"),
		inputBorder:       s.RGBA(255, 255, 255, 0.14),
		inputHoverBorder:  s.RGBA(255, 255, 255, 0.24),
		inputFocusBorder:  s.Hex("#737373"),
		rowHoverBg:        s.Hex("#171717"),
		rowPressedBg:      s.Hex("#222222"),
		thumbBg:           s.Hex("#171717"),
		thumbBorder:       s.RGBA(255, 255, 255, 0.10),
		thumbHoverBorder:  s.RGBA(255, 255, 255, 0.20),
		thumbIcon:         s.RGBA(255, 255, 255, 0.26),
		badgeBg:           s.RGBA(255, 255, 255, 0.09),
		badgeFg:           s.Hex("#A1A1A1"),
		removeBg:          s.RGBA(0, 0, 0, 0.56),
		removeHoverBg:     s.RGBA(0, 0, 0, 0.78),
		removeBorder:      s.RGBA(255, 255, 255, 0.14),
		removeFg:          s.RGBA(255, 255, 255, 0.90),
		removeHoverFg:     s.Hex("#FFFFFF"),
		textPrimary:       s.Hex("#FAFAFA"),
		textSecondary:     s.Hex("#A1A1A1"),
		textMuted:         s.Hex("#737373"),
		progTrack:         s.RGBA(255, 255, 255, 0.12),
		progFill:          s.RGBA(255, 255, 255, 0.62),
	}

	welcomeLightUITheme = &ui.Theme{
		Dark:            false,
		Background:      welcomeLightColors.canvas,
		Surface:         s.Hex("#FFFFFF"),
		SurfaceHover:    s.Hex("#F5F5F5"),
		SurfacePressed:  s.Hex("#EBEBEB"),
		Border:          s.Hex("#E5E5E5"),
		BorderStrong:    s.Hex("#D7D7D7"),
		Text:            welcomeLightColors.textPrimary,
		TextMuted:       welcomeLightColors.textSecondary,
		Accent:          theme.BrandBlue,
		AccentHover:     theme.BrandBlueDeep,
		AccentPressed:   theme.BrandBluePressed,
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#A1A1A1"),
		Danger:          s.Hex("#E40014"),
		Warning:         s.Hex("#D97706"),
		Success:         s.Hex("#00BB7F"),
		Selection:       theme.BrandBlue.Alpha(0.22),
		Focus:           welcomeLightColors.dragRing.Alpha(0.65),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(0, 0, 0, 0.20),
		ScrollbarWidth:  6,
		Inverse:         s.Hex("#171717"),
		InverseText:     s.Hex("#FAFAFA"),
		Radius:          8,
		FontSize:        13,
		Spacing:         4,
	}

	welcomeDarkUITheme = &ui.Theme{
		Dark:            true,
		Background:      welcomeDarkColors.canvas,
		Surface:         s.Hex("#1A1A1A"),
		SurfaceHover:    s.Hex("#222222"),
		SurfacePressed:  s.Hex("#2C2C2C"),
		Border:          s.RGBA(255, 255, 255, 0.10),
		BorderStrong:    s.RGBA(255, 255, 255, 0.18),
		Text:            welcomeDarkColors.textPrimary,
		TextMuted:       welcomeDarkColors.textSecondary,
		Accent:          theme.BrandBlue,
		AccentHover:     theme.BrandBlueLight,
		AccentPressed:   theme.BrandBlueDeep,
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#525252"),
		Danger:          s.Hex("#FF6568"),
		Warning:         s.Hex("#F59E0B"),
		Success:         s.Hex("#00BB7F"),
		Selection:       theme.BrandBlue.Alpha(0.32),
		Focus:           welcomeDarkColors.dragRing.Alpha(0.70),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(255, 255, 255, 0.22),
		ScrollbarWidth:  6,
		Inverse:         s.Hex("#EFEFEF"),
		InverseText:     s.Hex("#171717"),
		Radius:          8,
		FontSize:        13,
		Spacing:         4,
	}
)

func formatRecentHint(e model.HistoryEntry) string {
	if e.IsNetwork {
		if parsed, err := url.Parse(e.URL); err == nil && parsed.Host != "" {
			return parsed.Host
		}
		return e.URL
	}
	path := e.URL
	if local, ok := localHistoryPath(e.URL); ok {
		path = local
	}
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return ""
	}
	base := filepath.Base(dir)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return dir
	}
	return base
}

// View builds the native MyGo view for InitialWindow.
func (w *InitialWindow) View() {
	w.poster.bind()
	viewCtx, viewCancel := context.WithCancel(context.Background())
	ui.OnCleanup(viewCancel)
	if w.history != nil {
		ui.OnCleanup(w.history.Subscribe(func(bool) { w.Refresh() }))
		w.Refresh()
	}
	ctx := ui.Current()
	var titleBar ui.Reader[ui.TitleBar]
	var sysDark ui.Reader[bool]
	if ctx != nil {
		titleBar = ctx.TitleBar()
		// Track OS dark mode outside ui.Themed so ThemeSystem responds live to OS changes.
		sysDark = ui.NewMemo(func() bool { return ctx.Theme().Dark })
	}

	themePref := watchThemePref(w.cfg, &w.poster)
	isDark := ui.NewMemo(func() bool {
		osDark := true
		if sysDark != nil {
			osDark = sysDark.Get()
		}
		return resolveDarkMode(themePref.Get(), osDark)
	})
	uiTheme := ui.NewMemo(func() *ui.Theme {
		if isDark.Get() {
			return welcomeDarkUITheme
		}
		return welcomeLightUITheme
	})
	colors := func() welcomeColors {
		if isDark.Get() {
			return welcomeDarkColors
		}
		return welcomeLightColors
	}

	ui.Effect(func() {
		w.applyWindowTheme(themePref.Get())
	})

	ui.Shortcut(ui.Cmd, ui.KeyO, func() {
		if w.actions.OpenFileDialog != nil {
			w.actions.OpenFileDialog(false)
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() {
		if w.actions.OpenURLWindow != nil {
			w.actions.OpenURLWindow(false)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if w.actions.OpenSettingsWindow != nil {
			w.actions.OpenSettingsWindow("")
		}
	})

	searchQuery := ui.NewSignal("")
	filteredRecent := ui.NewMemoFunc(func() []model.HistoryEntry {
		all := w.recentEntries.Get()
		q := strings.TrimSpace(strings.ToLower(searchQuery.Get()))
		if q == "" {
			return all
		}
		out := make([]model.HistoryEntry, 0, len(all))
		for _, e := range all {
			if strings.Contains(strings.ToLower(e.Name), q) || strings.Contains(strings.ToLower(e.URL), q) {
				out = append(out, e)
			}
		}
		return out
	}, nil)

	// Wrap the entire Welcome window in ui.Themed so native controls (TextInput caret/
	// placeholder/selection, ScrollView scrollbar, tooltips, focus rings) follow the active theme.
	ui.Themed(uiTheme).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinHeight(0),
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				wc := colors()
				return s.Of(
					s.Background(wc.canvas),
					s.TextColor(wc.textPrimary),
				)
			}),
		).
		OnFileDragOver(func(over bool) { w.dragOver.Set(over) }).
		OnFileDrop(func(files []string) {
			w.dragOver.Set(false)
			if len(files) > 0 && w.OnOpenFiles != nil {
				w.OnOpenFiles(files)
			}
		}).
		Children(func() {
			// Left Column (208px): Full-height split sidebar rail matching Settings.
			ui.Column().
				DragWindow().
				Style(
					s.Width(208),
					s.Height(s.Fill),
					s.MinHeight(0),
					s.NoShrink(true),
					s.Align(s.Stretch),
					s.BorderWidth(0, 1, 0, 0),
					s.Dynamic(func() s.Attr {
						wc := colors()
						topPad := float32(20)
						if titleBar != nil {
							tb := titleBar.Get()
							if tb.Left > 0 {
								topPad = max(tb.Bottom+10, float32(36))
							} else if tb.Right == 0 {
								topPad = 36
							}
						}
						return s.Of(
							s.Padding(topPad, 18, 20, 18),
							s.Background(wc.sidebarBg),
							s.BorderColor(wc.divider),
						)
					}),
				).
				Children(func() {
					ui.Box().Style(s.Grow(1))

					// BeePlayer Liquid Glass mark + title
					ui.Column().Style(s.Align(s.Center), s.Gap(10), s.MarginBottom(22)).Children(func() {
						ui.Box().
							Style(s.Of(
								s.Width(48),
								s.Height(48),
								s.Radius(12),
								s.Overflow(s.Clip),
								s.Align(s.Center),
								s.Justify(s.Center),
							)).
							Children(func() {
								if bm := brandBeePlayerBitmap(); bm != nil {
									ui.Image(bm).Fit(ui.Contain).Style(s.Width(48), s.Height(48), s.Radius(12))
								} else {
									ui.Icon(theme.Icon("play")).Style(
										s.Width(17),
										s.Height(17),
										s.MarginLeft(1),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().markFg) }),
									)
								}
							})

						ui.Text("BeePlayer").Style(
							s.FontSize(15.5),
							s.FontWeight(s.Semibold),
							s.LetterSpacing(-0.2),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
						)
					})

					// Matching quiet action rows: Open… (⌘O), Open URL… (⇧⌘O), Settings… (⌘,)
					actionRow := func(displayTitle, ariaLabel, shortcut, iconName string, onClick func()) {
						ui.ButtonBase().
							Label(ariaLabel).
							OnClick(onClick).
							Style(
								s.Width(s.Fill),
								s.Height(34),
								s.Padding(0, 11),
								s.Radius(8),
								s.BorderWidth(1),
								s.Align(s.Center),
								s.Gap(8),
								s.Cursor(s.CursorPointer),
								ui.Animate(welcomeActionTransition),
								s.Dynamic(func() s.Attr {
									wc := colors()
									return s.Of(
										s.Background(wc.actionBg),
										s.BorderColor(wc.actionBorder),
										s.TextColor(wc.textPrimary),
										s.Hover(s.Background(wc.actionHoverBg), s.BorderColor(wc.actionHoverBorder)),
										s.Pressed(s.Scale(0.98), s.Background(wc.actionPressedBg)),
									)
								}),
							).
							Children(func() {
								ui.Icon(theme.Icon(iconName)).Style(
									s.Width(13),
									s.Height(13),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textSecondary) }),
								)
								ui.Text(displayTitle).Style(
									s.Grow(1),
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
								)
								ui.Text(shortcut).Style(
									s.FontSize(11),
									s.FontWeight(s.Regular),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							})
					}

					ui.Column().Style(s.Gap(8), s.Align(s.Stretch)).Children(func() {
						actionRow(i18n.T("win.initial.openBtn"), i18n.T("win.initial.openFileLabel"), studio.FormatShortcut(true, false, "O"), "folder", func() {
							if w.actions.OpenFileDialog != nil {
								w.actions.OpenFileDialog(false)
							}
						})
						actionRow(i18n.T("win.initial.openURL"), i18n.T("win.initial.openURL"), studio.FormatShortcut(true, true, "O"), "network", func() {
							if w.actions.OpenURLWindow != nil {
								w.actions.OpenURLWindow(false)
							}
						})
						actionRow(i18n.T("win.initial.settings"), i18n.T("win.initial.settings"), studio.FormatShortcut(true, false, ","), "cinema-settings", func() {
							if w.actions.OpenSettingsWindow != nil {
								w.actions.OpenSettingsWindow("")
							}
						})
					})

					ui.Box().Style(s.Grow(1.3))
				})

			// Right Column: Quiet "Recent" header + inline filter (>5 items) + open drop surface or responsive Recent grid.
			ui.Column().
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.MinHeight(0),
					s.Height(s.Fill),
					s.Gap(8),
					s.Align(s.Stretch),
					s.Dynamic(func() s.Attr {
						wc := colors()
						bg := wc.canvas
						if w.dragOver.Get() {
							bg = wc.dragBg
						}
						var tb ui.TitleBar
						if titleBar != nil {
							tb = titleBar.Get()
						}
						topPad, rightPad := studio.DesktopHeaderInsets(tb, 16, 12)
						return s.Of(
							s.Padding(topPad, rightPad, 10, 12),
							s.Background(bg),
						)
					}),
				).
				Children(func() {
					// Draggable minimal header with quiet Clear link when entries exist
					ui.Row().DragWindow().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(2, 6, 2, 6)).Children(func() {
						ui.Text(i18n.T("win.initial.recent")).Style(
							s.Grow(1),
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.LetterSpacing(0.2),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
						)
						ui.Show(func() bool { return len(w.recentEntries.Get()) > 0 }, func() {
							ui.ButtonBase().
								Label(i18n.T("win.initial.clearRecent")).
								Tooltip(i18n.T("win.initial.clearRecent")).
								OnClick(func() {
									searchQuery.Set("")
									w.clearPosters()
									if w.history != nil {
										_ = w.history.Clear()
									}
								}).
								Style(
									s.Padding(2, 5),
									s.Radius(5),
									s.Cursor(s.CursorPointer),
									ui.Animate(welcomeActionTransition),
									s.Dynamic(func() s.Attr {
										wc := colors()
										return s.Of(
											s.TextColor(wc.textMuted),
											s.Hover(s.Background(wc.rowHoverBg), s.TextColor(wc.textPrimary)),
											s.Pressed(s.Scale(0.97)),
										)
									}),
								).
								Children(func() {
									ui.Text(i18n.T("common.clear")).Style(s.FontSize(11.5), s.FontWeight(s.Regular))
								})
						})
						ui.Show(func() bool {
							var tb ui.TitleBar
							if titleBar != nil {
								tb = titleBar.Get()
							}
							return studio.ShowCustomWindowControls(runtime.GOOS, tb)
						}, func() {
							studio.WindowControls(studio.WindowControlsOptions{
								Window: func() *mygo.Window { w.mu.Lock(); defer w.mu.Unlock(); return w.win },
								Colors: func() studio.Colors {
									if isDark.Get() {
										return studio.DarkColors
									}
									return studio.LightColors
								},
								ButtonSize: 26,
								Radius:     13,
								IconSize:   11.5,
								Gap:        2,
								ForceShow:  true,
							})
						})
					})

					// Subtle minimal inline filter (only shown when > 5 history entries exist)
					ui.Show(func() bool { return len(w.recentEntries.Get()) > 5 }, func() {
						ui.Box().Style(s.Width(s.Fill), s.Padding(0, 6)).Children(func() {
							studio.PillSearchField(searchQuery, func() studio.Colors {
								if colors().dark {
									return studio.DarkColors
								}
								return studio.LightColors
							}, studio.PillSearchFieldOptions{
								Label:       i18n.T("win.initial.filterLabel"),
								Placeholder: i18n.T("win.initial.filterPlaceholder"),
								ClearLabel:  i18n.T("common.clear"),
								ExtraStyle:  s.Width(s.Fill),
							})
						})
					})

					// Clean empty drop surface vs responsive scrollable Recent grid
					ui.Show(func() bool { return len(w.recentEntries.Get()) == 0 }, func() {
						ui.Column().
							DragWindow().
							Label("Drop Media Zone").
							Style(s.Of(
								s.Grow(1),
								s.Width(s.Fill),
								s.Padding(0, 16, 20, 16),
								s.Align(s.Center),
								s.Justify(s.Center),
							)).
							Children(func() {
								ui.Text(i18n.T("win.initial.dropFiles")).Style(
									s.FontSize(12.5),
									s.FontWeight(s.Regular),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							})
					}, func() {
						ui.Show(func() bool { return len(filteredRecent.Get()) == 0 }, func() {
							ui.Column().
								Style(s.Of(
									s.Grow(1),
									s.Width(s.Fill),
									s.Padding(0, 16, 20, 16),
									s.Align(s.Center),
									s.Justify(s.Center),
								)).
								Children(func() {
									ui.Text(i18n.T("win.initial.noMatches")).Style(
										s.FontSize(12),
										s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
									)
								})
						}, func() {
							ui.ScrollView().
								Label("Recent").
								Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
								Children(func() {
									ui.Box().
										Label("Recent Grid").
										Style(s.Of(
											s.Width(s.Fill),
											s.Columns(s.RepeatAutoFill(s.Fr(1).Min(164))),
											s.GapX(2),
											s.GapY(6),
											s.Padding(0, 0, 8, 0),
											s.Align(s.Start),
										)).
										Children(func() {
											ui.For(filteredRecent, func(e model.HistoryEntry) string {
												return e.URL
											}, func(e model.HistoryEntry) {
												w.recentGridCard(viewCtx, e, colors)
											})
										})
								})
						})
					})
				})

			// Full-window drag-over frame highlight (PassThrough so pointer and file drops reach content).
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Insets(0),
					s.ZIndex(10),
					s.BorderWidth(1.5),
					ui.Animate(welcomeDragTransition),
					s.Dynamic(func() s.Attr {
						wc := colors()
						op := float32(0)
						if w.dragOver.Get() {
							op = 1
						}
						return s.Of(
							s.BorderColor(wc.dragRing),
							s.Opacity(op),
						)
					}),
				)
		})
}

func (w *InitialWindow) recentGridCard(viewCtx context.Context, entry model.HistoryEntry, colors func() welcomeColors) {
	hint := formatRecentHint(entry)
	var ratio float32
	if entry.Duration > 0 && entry.Progress > 0 {
		ratio = float32(entry.Progress) / float32(entry.Duration)
		if ratio > 1 {
			ratio = 1
		}
	}

	initialBmp, resolved := w.peekPoster(entry.URL)
	thumbSig := ui.NewSignal(initialBmp)
	if !resolved && w.canLoadPoster(entry) {
		disposed := false
		ui.OnCleanup(func() { disposed = true })
		w.requestPoster(viewCtx, entry, func(loaded *ui.Bitmap) {
			w.poster.post(func() {
				if !disposed && loaded != nil {
					thumbSig.Set(loaded)
				}
			})
		})
	}

	cardHovered := ui.NewSignal(false)
	ui.Box().
		OnHover(cardHovered.Set).
		Style(
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Radius(10),
			ui.Animate(welcomeCardTransition),
			s.Dynamic(func() s.Attr {
				wc := colors()
				bg := s.Transparent
				if cardHovered.Get() {
					bg = wc.rowHoverBg
				}
				return s.Background(bg)
			}),
		).
		Children(func() {
			// Flat frameless tile: rounded 16:9 thumbnail + clean typography directly on canvas (no shadow, no boxed card).
			ui.ButtonBase().
				Label(entry.Name).
				Tooltip(entry.URL).
				OnClick(func() { w.openEntry(entry.URL) }).
				Style(
					s.Direction(s.Vertical),
					s.Align(s.Stretch),
					s.Justify(s.Start),
					s.Width(s.Fill),
					s.MinWidth(0),
					s.Padding(6),
					s.Gap(6),
					s.Radius(10),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						return s.Pressed(s.Background(colors().rowPressedBg))
					}),
				).
				Children(func() {
					// 16:9 Thumbnail preview surface
					ui.Box().
						Style(
							s.Width(s.Fill),
							s.AspectRatio(16.0/9.0),
							s.Radius(7),
							s.BorderWidth(1),
							s.Overflow(s.Clip),
							s.Align(s.Center),
							s.Justify(s.Center),
							ui.Animate(welcomeCardTransition),
							s.Dynamic(func() s.Attr {
								wc := colors()
								border := wc.thumbBorder
								if cardHovered.Get() {
									border = wc.thumbHoverBorder
								}
								return s.Of(
									s.Background(wc.thumbBg),
									s.BorderColor(border),
								)
							}),
						).
						Children(func() {
							ui.Show(func() bool { return thumbSig.Get() != nil }, func() {
								ui.Image(func() ui.ImageSource { return thumbSig.Get() }).
									Fit(ui.Cover).
									Style(s.Width(s.Fill), s.Height(s.Fill))
							}, func() {
								ui.Icon(theme.Icon(recentPlaceholderIcon(entry))).Style(
									s.Width(20),
									s.Height(20),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().thumbIcon) }),
								)
							})

							// Bottom-right duration badge
							if entry.Duration > 0 {
								bottomInset := float32(5)
								if ratio > 0 {
									bottomInset = 7
								}
								ui.Box().
									PassThrough(true).
									Style(s.Dynamic(func() s.Attr {
										wc := colors()
										bg := wc.badgeBg
										if thumbSig.Get() != nil {
											bg = s.RGBA(0, 0, 0, 0.58)
										}
										return s.Of(
											s.Position(s.Absolute),
											s.Right(5),
											s.Bottom(bottomInset),
											s.Padding(1.5, 5),
											s.Radius(4),
											s.Background(bg),
										)
									})).
									Children(func() {
										ui.Text(model.FormatVideoTime(entry.Duration.Seconds(), false)).Style(
											s.FontSize(10),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.SingleLine(true),
											s.Dynamic(func() s.Attr {
												fg := colors().badgeFg
												if thumbSig.Get() != nil {
													fg = s.RGBA(255, 255, 255, 0.92)
												}
												return s.TextColor(fg)
											}),
										)
									})
							}

							// Bottom-edge playback progress hairline
							if ratio > 0 {
								pct := max(ratio*100, float32(3))
								ui.Box().
									PassThrough(true).
									Style(s.Dynamic(func() s.Attr {
										wc := colors()
										track := wc.progTrack
										if thumbSig.Get() != nil {
											track = s.RGBA(0, 0, 0, 0.36)
										}
										return s.Of(
											s.Position(s.Absolute),
											s.Left(0),
											s.Right(0),
											s.Bottom(0),
											s.Height(2.5),
											s.Background(track),
										)
									})).
									Children(func() {
										ui.Box().Style(s.Dynamic(func() s.Attr {
											wc := colors()
											fill := wc.progFill
											if thumbSig.Get() != nil {
												fill = s.RGBA(255, 255, 255, 0.90)
											}
											return s.Of(
												s.Width(s.Percent(pct)),
												s.Height(2.5),
												s.Background(fill),
											)
										}))
									})
							}
						})

					// Clean flat text below thumbnail
					ui.Column().
						Style(s.Of(
							s.Width(s.Fill),
							s.MinWidth(0),
							s.Padding(0, 1),
							s.Gap(2),
							s.Align(s.Stretch),
						)).
						Children(func() {
							ui.Text(entry.Name).Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.LineHeight(1.32),
								s.MaxLines(2),
								s.Ellipsis("…"),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().textPrimary) }),
							)
							if hint != "" {
								ui.Text(hint).Style(
									s.FontSize(10.5),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr { return s.TextColor(colors().textMuted) }),
								)
							}
						})
				})

			// Quiet remove (×) button revealed on card hover (sibling of primary button so click never opens media)
			ui.ButtonBase().
				Label(i18n.Tf("win.initial.removeEntry", map[string]any{"name": entry.Name})).
				Tooltip(i18n.T("win.initial.removeTooltip")).
				OnClick(func() {
					w.dropPoster(entry.URL)
					if w.history != nil {
						_ = w.history.Remove(entry.URL)
					}
				}).
				Style(
					s.Position(s.Absolute),
					s.Top(11),
					s.Right(11),
					s.ZIndex(2),
					s.Width(20),
					s.Height(20),
					s.Radius(10),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(welcomeActionTransition),
					s.Dynamic(func() s.Attr {
						wc := colors()
						op := float32(0)
						if cardHovered.Get() {
							op = 1
						}
						bg := wc.removeBg
						hoverBg := wc.removeHoverBg
						border := wc.removeBorder
						fg := wc.removeFg
						hoverFg := wc.removeHoverFg
						if thumbSig.Get() != nil {
							bg = s.RGBA(0, 0, 0, 0.56)
							hoverBg = s.RGBA(0, 0, 0, 0.78)
							border = s.RGBA(255, 255, 255, 0.14)
							fg = s.RGBA(255, 255, 255, 0.92)
							hoverFg = s.RGB(255, 255, 255)
						}
						return s.Of(
							s.Opacity(op),
							s.Background(bg),
							s.BorderColor(border),
							s.TextColor(fg),
							s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
							s.Pressed(s.Scale(0.92)),
						)
					}),
				).
				Children(func() {
					ui.Icon(theme.Icon("x")).Style(s.Width(11), s.Height(11))
				})
		})
}
