// Surface: TV remote navigation through a connected source and nested folders.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVBrowserJourney(t *testing.T) {
	const (
		up    = gamepad.ActionUp
		down  = gamepad.ActionDown
		right = gamepad.ActionRight
		left  = gamepad.ActionLeft
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	keys := map[gamepad.Action]ui.Key{up: ui.KeyUp, down: ui.KeyDown, right: ui.KeyRight, left: ui.KeyLeft, ok: ui.KeyEnter, back: ui.KeyEscape}
	for _, device := range []struct {
		name  string
		width float32
		input gamepad.InputDeviceKind
	}{
		{"Switch", 1280, gamepad.DeviceSwitch},
		{"keyboard", 1920, gamepad.DeviceKeyboard},
		{"4K TV", 3840, gamepad.DeviceRemote},
	} {
		series := []string{"Series - Collection 01", "Complete Season One", "Specials and Features", "Extended Interviews", "Behind the Scenes", "Director Commentary"}
		start := func(t *testing.T) (*WelcomeWindow, *ui.Tester, *stubDownloads, func(gamepad.Action, string)) {
			t.Helper()
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			dirs := srcs.dirs["src-r2"]
			for i := 1; i <= 18; i++ {
				name := fmt.Sprintf("Folder %02d", i)
				dirs[""] = append(dirs[""], BrowserEntry{SourceID: "src-r2", Name: name, Path: name, IsDir: true})
			}
			dirs["Folder 18"] = []BrowserEntry{{Name: "Season", Path: "Folder 18/Season", IsDir: true}}
			dirs["Folder 18/Season"] = []BrowserEntry{{Name: "Episode.mkv", Path: "Folder 18/Season/Episode.mkv", Subtitle: "Original audio", MediaKind: MediaVideo}}
			parent := "Cinema/4K HDR"
			for _, name := range series {
				path := parent + "/" + name
				dirs[parent] = append(dirs[parent], BrowserEntry{Name: name, Path: path, IsDir: true})
				parent = path
			}
			dirs[parent] = []BrowserEntry{{Name: "Extras.mkv", Path: parent + "/Extras.mkv", MediaKind: MediaVideo}}
			w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), device.width, device.width*9/16)
			t.Cleanup(tt.Close)
			t.Cleanup(func() { assertReactiveClean(t, tt) })
			tt.Advance(time.Second)
			press := func(action gamepad.Action, want string) {
				t.Helper()
				if device.input == gamepad.DeviceKeyboard {
					tt.Key(0, keys[action])
				} else if !w.HandleGamepadAction(gamepad.Event{Action: action, Pressed: true, Device: device.input}) {
					t.Fatalf("unhandled action %v targeting %q", action, want)
				}
				tt.Advance(time.Second)
				for _, item := range tt.AccessAll() {
					if !item.Focused {
						continue
					}
					if item.Name != want {
						t.Fatalf("after %v in %q wanted %q, focused %q (%s)", action, w.browserPath.Peek(), want, item.Name, w.tvFocused(w.tvScope()).key)
					}
					r, full := item.Bounds, item.UnclippedBounds
					if item.Offscreen || r.Empty() || r.W+1 < full.W || r.H+1 < full.H {
						t.Fatalf("%q clipped: %v of %v", want, r, full)
					}
					if hints, found := tt.Find("Input Glyph Legend Bar"); found && !r.Intersect(hints).Empty() {
						t.Fatalf("%q overlaps hints: %v vs %v", want, r, hints)
					}
					return
				}
				t.Fatalf("no focus, wanted %q", want)
			}
			press(back, "Home")
			press(down, "Library")
			press(down, "Sources")
			press(ok, "Cloudflare R2")
			press(ok, "Cinema")
			return w, tt, dls, press
		}
		t.Run("user returns to an offscreen folder via Back and breadcrumbs on "+device.name, func(t *testing.T) {
			// Given a long remote directory where only the last folder contains a season.
			w, _, _, press := start(t)
			press(down, "Trailer.mkv")
			for i := 1; i <= 18; i++ {
				press(down, fmt.Sprintf("Folder %02d", i))
			}
			// When stepping in and out of empty and populated folders.
			press(right, "Folder 18")
			press(up, "Folder 17")
			press(ok, "Breadcrumb Folder 17")
			press(back, "Folder 17")
			press(down, "Folder 18")
			press(ok, "Season")
			press(ok, "Episode.mkv")
			press(back, "Season")
			press(back, "Folder 18")
			// Then jumping to the root also restores the original folder, not the first row.
			press(ok, "Season")
			press(ok, "Episode.mkv")
			press(up, "Breadcrumb Season")
			press(left, "Breadcrumb Folder 18")
			press(right, "Breadcrumb Season")
			press(left, "Breadcrumb Folder 18")
			press(left, "Breadcrumb Root Cloudflare R2")
			press(ok, "Folder 18")
			if w.browserPath.Peek() != "" {
				t.Fatalf("root opened %q", w.browserPath.Peek())
			}
			press(back, "Cloudflare R2")
			press(down, "Home NAS")
			press(ok, "Breadcrumb Root Home NAS")
			press(back, "Home NAS")
		})
		t.Run("user follows a scrolling path through a deep archive on "+device.name, func(t *testing.T) {
			// Given nested folders with a path wider than the available toolbar.
			_, _, _, press := start(t)
			press(ok, "4K HDR")
			press(ok, "Dune.mkv")
			press(down, series[0])
			for _, name := range series[1:] {
				press(ok, name)
			}
			press(ok, "Extras.mkv")
			// When moving from the file to the current breadcrumb and adjacent tools.
			crumb := "Breadcrumb " + series[len(series)-1]
			press(up, crumb)
			press(right, "Refresh Scan")
			press(left, crumb)
			for i := len(series) - 2; i >= 0; i-- {
				press(left, "Breadcrumb "+series[i])
			}
			// Then the selected ancestor opens with the next folder highlighted.
			press(ok, series[1])
			press(back, series[0])
			press(back, "4K HDR")
			press(back, "Cinema")
			press(back, "Cloudflare R2")
		})
		t.Run("user retries a scan and dismisses its result on "+device.name, func(t *testing.T) {
			// Given a source whose status changes while the first folder is focused.
			w, tt, _, press := start(t)
			srcs := w.deps.Sources.(*stubSources)
			update := func(i int, status SourceStatus) {
				srcs.mu.Lock()
				srcs.sources[i].Status = status
				srcs.sources[i].LastError = "connection refused"
				srcs.mu.Unlock()
				w.Refresh()
				tt.Advance(time.Second)
			}
			update(0, SourceError)
			// When reaching the transient banner between the listing and toolbar.
			press(up, "Retry Scan")
			press(up, "Breadcrumb Root Cloudflare R2")
			press(down, "Retry Scan")
			press(ok, "Cinema")
			if len(srcs.rescans) != 1 || srcs.rescans[0] != "src-r2" {
				t.Fatalf("retried %v", srcs.rescans)
			}
			update(0, SourceScanning)
			update(0, SourceOnline)
			press(up, "Dismiss")
			press(ok, "Cinema")
			if _, ok := tt.Find("Browser Scan Done Banner"); ok {
				t.Fatal("completion banner still present")
			}
			// Then a timed removal also restores focus, even without any files.
			press(back, "Cloudflare R2")
			press(down, "Home NAS")
			press(ok, "Breadcrumb Root Home NAS")
			update(1, SourceOnline)
			press(down, "Dismiss")
			w.dismissScanDone("src-nas")
			tt.Advance(time.Second)
			if !tt.Focused("Breadcrumb Root Home NAS") {
				t.Fatalf("focus lost after banner dismissal: %s", w.tvFocused(w.tvScope()).key)
			}
			press(back, "Home NAS")
		})
		t.Run("user downloads and plays a file with separate actions on "+device.name, func(t *testing.T) {
			// Given a remote video with a download action.
			w, _, dls, press := start(t)
			var played string
			w.OnOpenURL = func(raw string) { played = raw }
			press(down, "Trailer.mkv")
			// When moving to the adjacent Download action with the remote.
			press(right, "Download for Offline Trailer.mkv")
			press(right, "Download for Offline Trailer.mkv")
			press(ok, "Downloading Trailer.mkv")
			if len(dls.enqueued) != 1 || dls.enqueued[0] != "src-r2:Trailer.mkv" || played != "" {
				t.Fatalf("downloaded %v, played %q", dls.enqueued, played)
			}
			// Then returning to the file and confirming plays the remote URL once.
			press(left, "Trailer.mkv")
			press(ok, "Trailer.mkv")
			if played != "http://127.0.0.1:9999/trailer.mkv" {
				t.Fatalf("played %q", played)
			}
			press(back, "Cloudflare R2")
		})
	}
}
