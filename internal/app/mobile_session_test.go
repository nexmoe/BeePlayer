package app

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestMobileSession(t *testing.T) {
	t.Run("user returns to downloads with current progress after background termination", func(t *testing.T) {
		// Given a previous history checkpoint for the same playback session.
		h, err := config.OpenHistoryStore(filepath.Join(t.TempDir(), "history.json"))
		if err != nil {
			t.Fatal(err)
		}
		entry := model.HistoryEntry{URL: "https://media.lan/movie.mkv", Date: time.Now().UTC(), Progress: 2 * time.Second, Duration: time.Minute}
		if err := h.Add(entry); err != nil {
			t.Fatal(err)
		}
		a := &Application{History: h, WelcomeWindow: welcome.New(welcome.WelcomeDeps{})}
		a.WelcomeWindow.SelectNav(welcome.NavDownloads)
		// When playback advances and the application is restored in a fresh window.
		entry.Progress = 10500 * time.Millisecond
		state := a.encodeMobileSession(entry)
		a.WelcomeWindow = welcome.New(welcome.WelcomeDeps{})
		a.restoreMobileSession(state)
		// Then the tab and position return without launching a player.
		if a.WelcomeWindow.CurrentNav() != welcome.NavDownloads || h.Entries()[0].Progress != entry.Progress {
			t.Fatalf("state=%s history=%v", state, h.Entries())
		}
		entry.Date = entry.Date.Add(time.Hour)
		entry.Progress = 7 * time.Second
		if err := h.Add(entry); err != nil {
			t.Fatal(err)
		}
		a.restoreMobileSession(state)
		if h.Entries()[0].Progress != entry.Progress {
			t.Fatal("stale restoration overwrote newer playback")
		}
	})
	t.Run("user can keep browsing after memory pressure", func(t *testing.T) {
		// Given a populated review poster cache and a live directory subscription.
		host := NewReviewCullHost(nil, nil)
		defer host.Close()
		key := reviewProbeKey{etag: "movie"}
		host.cachePosterLocked(key, new(ui.Bitmap))
		defer host.OnChange(func() {})()
		a := &Application{WelcomeWindow: welcome.New(welcome.WelcomeDeps{}), reviewHost: host}
		a.WelcomeWindow.SelectNav(welcome.NavAllMedia)
		// When warned twice, then transient posters are gone and navigation
		// and subscriptions survive.
		a.pruneMobileCaches()
		a.pruneMobileCaches()
		if host.cachedPoster(key) != nil || host.recency.Len() != 0 || len(host.listeners) != 1 || a.WelcomeWindow.CurrentNav() != welcome.NavAllMedia {
			t.Fatal("cleanup retained posters or reset the active view")
		}
	})
	t.Run("user private links and disabled history stay out of restoration data", func(t *testing.T) {
		// Given a credential-bearing URL or an ephemeral gateway link.
		h, err := config.OpenHistoryStore(filepath.Join(t.TempDir(), "history.json"))
		if err != nil {
			t.Fatal(err)
		}
		a := &Application{History: h, WelcomeWindow: welcome.New(welcome.WelcomeDeps{})}
		for _, s := range []string{"https://user:secret@example.com/v", "https://media.lan/film?token=secret", "http://127.0.0.1/secret", "beeplayer://open/secret", "http://[::1]/secret", "https://example.com/#secret", "/a\x00secret"} {
			data := a.encodeMobileSession(model.HistoryEntry{URL: s, Date: time.Now()})
			if bytes.Contains(data, []byte("secret")) {
				t.Errorf("leaked URL in %s", data)
			}
		}
		// When history is disabled or state is corrupt, then no link or action is restored.
		h.SetEnabled(false)
		if data := a.encodeMobileSession(model.HistoryEntry{URL: "/private.mkv", Date: time.Now()}); bytes.Contains(data, []byte("private")) {
			t.Fatalf("history disabled: %s", data)
		}
		a.WelcomeWindow.SelectNav(welcome.NavSources)
		for _, data := range [][]byte{nil, []byte("{"), []byte(`{"version":1,"nav":"plugin:foo"}`), []byte(`{"version":2,"nav":"downloads"}`), make([]byte, 32768)} {
			a.restoreMobileSession(data)
			if a.WelcomeWindow.CurrentNav() != welcome.NavSources {
				t.Fatalf("unexpected navigation on invalid state")
			}
		}
		new(Application).pruneMobileCaches()
	})
	t.Run("user cannot start a self-update on mobile", func(t *testing.T) {
		// Given a store installation, when checking manually, then no update client is started.
		a := new(Application)
		c := a.configureUpdaterForPlatform("1.0.0", true)
		c.CheckForUpdates()
		if _, err := c.CheckLatestGitHubRelease(t.Context()); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("update: %v", err)
		}
		if a.updatePrefOff != nil || c.RolledBackVersion() != "" {
			t.Fatal("registered updater on mobile")
		}
	})
}
