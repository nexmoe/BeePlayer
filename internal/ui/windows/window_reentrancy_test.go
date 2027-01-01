package windows

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/nexmoe/BeePlayer/internal/config"
)

const reentrantWindowTest = "BEEPLAYER_REENTRANT_WINDOW_TEST"

func TestMain(m *testing.M) {
	if os.Getenv(reentrantWindowTest) == "1" {
		os.Exit(apptest.Run(m))
	}
	os.Exit(m.Run())
}

func TestWindowShowAllowsSynchronousReentry(t *testing.T) {
	if os.Getenv(reentrantWindowTest) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWindowShowAllowsSynchronousReentry$", "-test.v")
		home := t.TempDir()
		cmd.Env = append(os.Environ(), reentrantWindowTest+"=1", "HOME="+home, "APPDATA="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fake desktop: %v\n%s", err, out)
		}
		return
	}

	devtool := NewPluginDevToolWindow(PluginDevToolDeps{})
	inspector := NewInspectorWindow(nil, nil)
	about := NewAboutWindow(nil, "test", "test")
	filter := NewFilterWindow(config.VideoFilters, nil, nil, nil)
	guide := NewGuideWindow(nil)
	history := NewHistoryWindow(nil, nil)
	log := NewLogWindow(nil, nil)
	t.Cleanup(log.Close)
	openURL := NewOpenURLWindow(nil, nil)
	subChooser := NewSubChooseWindow(nil, nil, nil, "")
	for _, tc := range []struct {
		name       string
		mu         *sync.Mutex
		win        **mygo.Window
		show       func() *mygo.Window
		eagerMount bool
	}{
		{"Plugin DevTools", &devtool.mu, &devtool.win, devtool.Show, true},
		{"Inspector", &inspector.mu, &inspector.win, inspector.Show, true},
		{"About", &about.mu, &about.win, about.Show, false},
		{"Filter", &filter.mu, &filter.win, filter.Show, false},
		{"Guide", &guide.mu, &guide.win, guide.Show, false},
		{"History", &history.mu, &history.win, history.Show, false},
		{"Log", &log.mu, &log.win, log.Show, false},
		{"Open URL", &openURL.mu, &openURL.win, openURL.Show, false},
		{"Sub Chooser", &subChooser.mu, &subChooser.win, subChooser.Show, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mygo.RunOnMain(func() {
				var created, shown int
				off := mygo.App.OnWindowCreated(func(win *mygo.Window) {
					created++
					if tc.mu.TryLock() {
						tc.mu.Unlock()
					} else {
						t.Error("NewWindow called with the window mutex held")
					}
					win.OnShow(func() {
						shown++
						// Windows queries the controls synchronously during the first show.
						// TryLock reports the self-deadlock without wedging the UI loop.
						if !tc.mu.TryLock() {
							t.Error("initial show called with the window mutex held")
							return
						}
						published := *tc.win
						tc.mu.Unlock()
						if published != win {
							t.Error("window was not published before the first show")
						}
					})
				})
				defer off()
				win := tc.show()
				if tc.eagerMount && shown != 1 {
					t.Errorf("initial show callbacks = %d, want 1", shown)
				}
				if !win.IsVisible() || shown != 1 {
					t.Errorf("window should be visible after the first native query (show callbacks = %d)", shown)
				}
				if got := tc.show(); got != win || created != 1 {
					t.Errorf("second Show created another window (created %d)", created)
				}
				win.Close()
				if *tc.win != nil {
					t.Error("OnClosed did not clear the window")
				}
			})
		})
	}
}
