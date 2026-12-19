package windows

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// AboutWindow implements IINA's AboutWindowController with app version, credits,
// GPLv3 license notice, and Check for Updates action.
type AboutWindow struct {
	cfg     *config.Store
	version string
	build   string

	OnCheckForUpdates func()

	mu  sync.Mutex
	win *mygo.Window

	updateStatus *ui.Signal[string]
}

// NewAboutWindow creates an About BeePlayer window controller.
func NewAboutWindow(cfg *config.Store, version, build string) *AboutWindow {
	if version == "" {
		version = "1.0.0"
	}
	if build == "" {
		build = "Go + MyGo Cross-Platform"
	}
	return &AboutWindow{
		cfg:          cfg,
		version:      version,
		build:        build,
		updateStatus: ui.NewSignal(""),
	}
}

// Version returns the displayed application version string.
func (w *AboutWindow) Version() string { return w.version }

// Show opens or focuses the AboutWindow.
func (w *AboutWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         "About BeePlayer",
		Width:         440,
		Height:        400,
		DisableResize: true,
		StateKey:      "beeplayer.about",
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

// Close closes the AboutWindow.
func (w *AboutWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether AboutWindow is currently open.
func (w *AboutWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// View builds the native MyGo About window UI.
func (w *AboutWindow) View() {
	p := resolvePalette(w.cfg)

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(24), s.Gap(14), s.Align(s.Center))).
		Children(func() {
			// App icon badge
			ui.Box().
				Style(s.Of(
					s.Width(68),
					s.Height(68),
					s.Radius(16),
					s.Background(p.Accent),
					s.Align(s.Center),
					s.Justify(s.Center),
				)).
				Children(func() {
					ui.Icon(theme.Icon("play")).Style(s.Width(32), s.Height(32), s.TextColor(p.AccentText))
				})

			ui.Text("BeePlayer").Style(s.FontSize(22), s.FontWeight(s.Bold))
			ui.Text(fmt.Sprintf("Version %s (%s)", w.version, w.build)).
				Style(s.FontSize(12), s.TextColor(p.TextMuted))

			// Credits & GPLv3 notice card
			ui.Column().Style(s.Of(cardStyle(p), s.Width(s.Fill))).Children(func() {
				ui.Text("Credits").Style(s.FontSize(12.5), s.FontWeight(s.Semibold))
				ui.Text("Inspired by IINA — built in Go with libmpv, FFmpeg, MyGo, and moejs.").
					Style(s.FontSize(11.5), s.TextColor(p.TextSecondary))
				ui.Text("License").Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.Padding(6, 0, 0, 0))
				ui.Text("BeePlayer is free software licensed under the GNU General Public License v3.0 (GPLv3).").
					Style(s.FontSize(11.5), s.TextColor(p.TextSecondary))
			})

			ui.Show(func() bool { return w.updateStatus.Get() != "" }, func() {
				ui.Text(w.updateStatus.Get).Style(s.FontSize(11.5), s.TextColor(p.Accent))
			})

			ui.Row().Style(s.Gap(8), s.Justify(s.Center)).Children(func() {
				ui.PrimaryButton("Check for Updates").OnClick(func() {
					if w.OnCheckForUpdates != nil {
						w.OnCheckForUpdates()
						w.updateStatus.Set("Checking for updates…")
					} else {
						w.updateStatus.Set("You're up to date (" + w.version + ")")
					}
				})
				ui.Button("Close").OnClick(w.Close)
			})
		})
}
