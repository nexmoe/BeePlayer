package windows

import (
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// GuidePage describes one slide in the first-run / release highlights guide.
type GuidePage struct {
	Icon        string
	Title       string
	Description string
	Highlights  []string
}

// DefaultGuidePages defines BeePlayer's onboarding / release highlights slides.
var DefaultGuidePages = []GuidePage{
	{
		Icon:        "play",
		Title:       "Welcome to BeePlayer",
		Description: "A modern, fast, cross-platform media player faithful to IINA's design and powered by libmpv.",
		Highlights: []string{
			"Hardware-accelerated 4K HDR playback with zero-copy GPU rendering",
			"Consistent Liquid Glass UI across macOS, Windows, and Linux",
			"Full mpv keybindings and input.conf compatibility",
		},
	},
	{
		Icon:        "layout",
		Title:       "Dual Sidebars & Quick Settings",
		Description: "Dock Quick Settings, Playlist & Chapters, or Plugin panels on either edge of your player.",
		Highlights: []string{
			"Instant aspect ratio, crop, rotation, and 5-band Video Equalizer",
			"10-band Audio Equalizer with presets and live delay tuning",
			"Primary & secondary subtitles with online subtitle search",
		},
	},
	{
		Icon:        "music",
		Title:       "Zero-Interruption Music Mode",
		Description: "Switch seamlessly between the full player window and the compact MiniPlayer without pausing audio or video.",
		Highlights: []string{
			"Compact 300×72 frameless player with hover controls",
			"Toggleable album artwork or live video preview",
			"Expandable playlist drawer shared with the main sidebar",
		},
	},
	{
		Icon:        "plugins",
		Title:       "IINA-Compatible Plugin System",
		Description: "Extend BeePlayer with JavaScript plugins, custom sidebar panels, and online subtitle providers.",
		Highlights: []string{
			"Sandboxed pure-Go JS runtime with granular permissions",
			"Embedded plugin sidebar views and developer tools",
			"Built-in Inspector, Filters, History, and live Log Viewer",
		},
	},
}

func defaultGuidePages() []GuidePage {
	return []GuidePage{
		{
			Icon:        "play",
			Title:       i18n.T("win.guide.page1.title"),
			Description: i18n.T("win.guide.page1.desc"),
			Highlights: []string{
				i18n.T("win.guide.page1.h1"),
				i18n.T("win.guide.page1.h2"),
				i18n.T("win.guide.page1.h3"),
			},
		},
		{
			Icon:        "layout",
			Title:       i18n.T("win.guide.page2.title"),
			Description: i18n.T("win.guide.page2.desc"),
			Highlights: []string{
				i18n.T("win.guide.page2.h1"),
				i18n.T("win.guide.page2.h2"),
				i18n.T("win.guide.page2.h3"),
			},
		},
		{
			Icon:        "music",
			Title:       i18n.T("win.guide.page3.title"),
			Description: i18n.T("win.guide.page3.desc"),
			Highlights: []string{
				i18n.T("win.guide.page3.h1"),
				i18n.T("win.guide.page3.h2"),
				i18n.T("win.guide.page3.h3"),
			},
		},
		{
			Icon:        "plugins",
			Title:       i18n.T("win.guide.page4.title"),
			Description: i18n.T("win.guide.page4.desc"),
			Highlights: []string{
				i18n.T("win.guide.page4.h1"),
				i18n.T("win.guide.page4.h2"),
				i18n.T("win.guide.page4.h3"),
			},
		},
	}
}

// GuideWindow implements IINA's GuideWindowController first-run / release highlights guide.
type GuideWindow struct {
	cfg         *config.Store
	pages       []GuidePage
	customPages bool

	OnFinish func()

	mu  sync.Mutex
	win *mygo.Window

	pageIdx *ui.Signal[int]
}

// NewGuideWindow creates a multi-page onboarding / release highlights guide window.
func NewGuideWindow(cfg *config.Store, pages ...GuidePage) *GuideWindow {
	custom := len(pages) > 0
	if !custom {
		pages = DefaultGuidePages
	}
	return &GuideWindow{
		cfg:         cfg,
		pages:       pages,
		customPages: custom,
		pageIdx:     ui.NewSignal(0),
	}
}

// PageIndex returns the current 0-based page index.
func (w *GuideWindow) PageIndex() int { return w.pageIdx.Peek() }

// PageCount returns the total number of guide pages.
func (w *GuideWindow) PageCount() int { return len(w.pages) }

// Next advances to the next guide page if not already on the last page.
func (w *GuideWindow) Next() {
	if i := w.pageIdx.Peek(); i+1 < len(w.pages) {
		w.pageIdx.Set(i + 1)
	}
}

// Prev moves back to the previous guide page if not on the first page.
func (w *GuideWindow) Prev() {
	if i := w.pageIdx.Peek(); i > 0 {
		w.pageIdx.Set(i - 1)
	}
}

// Finish invokes OnFinish and closes the guide window.
func (w *GuideWindow) Finish() {
	if w.OnFinish != nil {
		w.OnFinish()
	}
	w.Close()
}

// Show creates (if needed) and focuses GuideWindow.
func (w *GuideWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         i18n.T("win.guide.title"),
		Width:         560,
		Height:        420,
		DisableResize: true,
		StateKey:      "beeplayer.guide",
		Content:       ui.View(w.View),
	})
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

// Close closes the guide window.
func (w *GuideWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether GuideWindow is currently open.
func (w *GuideWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native Guide window title to match the active locale.
func (w *GuideWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.guide.title"))
	}
}

// EmbeddedView returns a view closure suitable for mounting inside WelcomeWindow's
// single-window auxiliary sheet without creating a separate OS window.
func (w *GuideWindow) EmbeddedView(onClose func()) func() {
	return func() {
		w.renderView(onClose)
	}
}

// View builds the native MyGo multi-page guide UI.
func (w *GuideWindow) View() {
	w.renderView(nil)
}

func (w *GuideWindow) renderView(onClose func()) {
	p := resolvePalette(w.cfg)
	finishAction := w.Finish
	if onClose != nil {
		finishAction = func() {
			if w.OnFinish != nil {
				w.OnFinish()
			}
			onClose()
		}
	}

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(24), s.Gap(16))).
		Children(func() {
			ui.Dynamic(func() {
				pages := w.pages
				if !w.customPages {
					pages = defaultGuidePages()
				}
				idx := w.pageIdx.Get()
				if idx < 0 || idx >= len(pages) {
					return
				}
				page := pages[idx]
				ui.Column().Style(s.Grow(1), s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Box().
						Style(s.Of(
							s.Width(56),
							s.Height(56),
							s.Radius(14),
							s.Background(p.Accent.Alpha(0.18)),
							s.Align(s.Center),
							s.Justify(s.Center),
						)).
						Children(func() {
							ui.Icon(theme.Icon(page.Icon)).Style(s.Width(28), s.Height(28), s.TextColor(p.Accent))
						})

					ui.Text(page.Title).Style(s.FontSize(20), s.FontWeight(s.Bold))
					ui.Text(page.Description).Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.TextAlign(s.Center))

					ui.Column().Style(s.Of(cardStyle(p), s.Width(s.Fill), s.Gap(8))).Children(func() {
						for _, h := range page.Highlights {
							ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Text("•").Style(s.FontSize(14), s.TextColor(p.Accent))
								ui.Text(h).Style(s.Grow(1), s.FontSize(12.5))
							})
						}
					})
				})
			})

			// Page indicators + navigation buttons
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Button(i18n.T("common.back")).
					Disabled(func() bool { return w.pageIdx.Get() == 0 }).
					OnClick(w.Prev)

				// Page dots
				ui.Row().Style(s.Grow(1), s.Justify(s.Center), s.Align(s.Center), s.Gap(6)).Children(func() {
					for i := range w.pages {
						pageNum := i
						ui.ButtonBase().
							Label(i18n.Tf("win.guide.pageIndicator", map[string]any{"number": pageNum + 1})).
							Style(s.Dynamic(func() s.Attr {
								active := w.pageIdx.Get() == pageNum
								bg := p.BorderStrong
								wDot := float32(7)
								if active {
									bg = p.Accent
									wDot = 18
								}
								return s.Of(s.Width(wDot), s.Height(7), s.Radius(4), s.Background(bg))
							})).
							OnClick(func() { w.pageIdx.Set(pageNum) })
					}
				})

				ui.Show(func() bool { return w.pageIdx.Get()+1 < len(w.pages) }, func() {
					ui.PrimaryButton(i18n.T("common.next")).OnClick(w.Next)
				}, func() {
					ui.PrimaryButton(i18n.T("win.guide.getStarted")).OnClick(finishAction)
				})
			})
		})
}
