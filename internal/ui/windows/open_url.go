package windows

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

type savedHTTPAuth struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// OpenURLWindow implements IINA's OpenURLWindowController with optional HTTP Basic Auth
// credential storage via config.SecretsStore.
type OpenURLWindow struct {
	cfg     *config.Store
	secrets *config.SecretsStore

	// OnOpenURL is invoked when the user clicks Open (enqueue=false) or Enqueue (enqueue=true).
	OnOpenURL func(resolvedURL string, enqueue bool)

	mu  sync.Mutex
	win *mygo.Window

	rawURL   *ui.Signal[string]
	username *ui.Signal[string]
	password *ui.Signal[string]
	remember *ui.Signal[bool]
	showAuth *ui.Signal[bool]
	errorMsg *ui.Signal[string]
	poster   uiPoster
}

// NewOpenURLWindow constructs an Open URL dialog window controller.
func NewOpenURLWindow(cfg *config.Store, secrets *config.SecretsStore) *OpenURLWindow {
	return &OpenURLWindow{
		cfg:      cfg,
		secrets:  secrets,
		rawURL:   ui.NewSignal(""),
		username: ui.NewSignal(""),
		password: ui.NewSignal(""),
		remember: ui.NewSignal(false),
		showAuth: ui.NewSignal(false),
		errorMsg: ui.NewSignal(""),
	}
}

// SetURL sets the URL input text and auto-populates remembered HTTP Basic Auth if found.
func (w *OpenURLWindow) SetURL(raw string) {
	w.rawURL.Set(raw)
	w.loadSavedCredentials(raw)
}

// SetCredentials sets the username, password, and remember flag.
func (w *OpenURLWindow) SetCredentials(user, pass string, remember bool) {
	w.username.Set(user)
	w.password.Set(pass)
	w.remember.Set(remember)
	if user != "" || pass != "" {
		w.showAuth.Set(true)
	}
}

func authSecretKey(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return "beeplayer:http-auth:" + strings.ToLower(u.Host)
}

func (w *OpenURLWindow) loadSavedCredentials(raw string) {
	if w.secrets == nil {
		return
	}
	key := authSecretKey(raw)
	if key == "" {
		return
	}
	data, err := w.secrets.Get(key)
	if err != nil || len(data) == 0 {
		return
	}
	var cred savedHTTPAuth
	if err := json.Unmarshal(data, &cred); err == nil && cred.Username != "" {
		w.username.Set(cred.Username)
		w.password.Set(cred.Password)
		w.remember.Set(true)
		w.showAuth.Set(true)
	}
}

// ResolveURL validates the entered URL, embeds HTTP Basic Auth if supplied,
// and persists credentials into SecretsStore when Remember is checked.
func (w *OpenURLWindow) ResolveURL() (string, error) {
	raw := strings.TrimSpace(w.rawURL.Peek())
	if raw == "" {
		return "", fmt.Errorf("%s", i18n.T("win.openURL.errEmpty"))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return "", fmt.Errorf("%s", i18n.Tf("win.openURL.errInvalid", map[string]any{"url": raw}))
	}

	user := strings.TrimSpace(w.username.Peek())
	pass := w.password.Peek()
	if user != "" {
		u.User = url.UserPassword(user, pass)
		if w.remember.Peek() && w.secrets != nil {
			if key := authSecretKey(raw); key != "" {
				if payload, err := json.Marshal(savedHTTPAuth{Username: user, Password: pass}); err == nil {
					_ = w.secrets.Set(key, payload)
				}
			}
		}
	}
	return u.String(), nil
}

// Submit resolves the URL and invokes OnOpenURL(resolved, enqueue).
func (w *OpenURLWindow) Submit(enqueue bool) error {
	resolved, err := w.ResolveURL()
	if err != nil {
		w.errorMsg.Set(err.Error())
		return err
	}
	w.errorMsg.Set("")
	if w.OnOpenURL != nil {
		w.OnOpenURL(resolved, enqueue)
	}
	w.Close()
	return nil
}

// Show creates (if needed) and focuses OpenURLWindow.
func (w *OpenURLWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     i18n.T("win.openURL.title"),
		Width:     480,
		Height:    260,
		MinWidth:  420,
		MinHeight: 220,
		StateKey:  "beeplayer.openurl",
		Content:   ui.View(w.View),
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

// Close closes the OpenURLWindow.
func (w *OpenURLWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether OpenURLWindow is currently open.
func (w *OpenURLWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native Open URL window title to match the active locale.
func (w *OpenURLWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.openURL.title"))
	}
}

// View builds the native MyGo Open URL form UI.
func (w *OpenURLWindow) View() {
	w.poster.bind()
	p := resolvePalette(w.cfg)

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(18), s.Gap(12))).
		Children(func() {
			ui.Text(i18n.T("win.openURL.heading")).Style(s.FontSize(14), s.FontWeight(s.Semibold))

			ui.TextInput(w.rawURL).
				Placeholder("https://example.com/video.mp4").
				Keyboard(ui.KeyboardURL).
				OnSubmit(func() { _ = w.Submit(false) }).
				Label("URL").
				Style(s.Width(s.Fill)).
				OnChange(func() {
					w.loadSavedCredentials(w.rawURL.Peek())
				})

			windowCheckbox(w.cfg, w.showAuth, i18n.T("win.openURL.httpAuth")).Label(i18n.T("win.openURL.httpAuth"))

			ui.Show(w.showAuth.Get, func() {
				ui.Column().Style(cardStyle(p)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(i18n.T("win.openURL.username")).Style(s.Width(76), s.FontSize(12))
						ui.TextInput(w.username).
							Placeholder(i18n.T("win.openURL.username")).
							Label(i18n.T("win.openURL.username")).
							Style(s.Grow(1))
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(i18n.T("win.openURL.password")).Style(s.Width(76), s.FontSize(12))
						ui.TextInput(w.password).
							Password(true).
							Placeholder(i18n.T("win.openURL.password")).
							OnSubmit(func() { _ = w.Submit(false) }).
							Label(i18n.T("win.openURL.password")).
							Style(s.Grow(1))
					})
					windowCheckbox(w.cfg, w.remember, i18n.T("win.openURL.remember")).Label(i18n.T("win.openURL.rememberLabel"))
				})
			})

			ui.Show(func() bool { return w.errorMsg.Get() != "" }, func() {
				ui.Text(w.errorMsg.Get).Style(s.FontSize(11.5), s.TextColor(p.Danger))
			})

			ui.Box().Style(s.Grow(1))

			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(i18n.T("common.cancel")).OnClick(w.Close)
				ui.Button(i18n.T("common.enqueue")).OnClick(func() { _ = w.Submit(true) })
				ui.PrimaryButton(i18n.T("common.open")).OnClick(func() { _ = w.Submit(false) })
			})
		})
}
