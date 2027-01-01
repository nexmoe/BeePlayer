package mainwin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

// surface: big-screen playback
func TestTVOnlineSubtitleSidebar(t *testing.T) {
	t.Run("user opens subtitle search with the remote and returns to playback controls", func(t *testing.T) {
		// Given a playing video with no useful title and the transport controls.
		enableBigScreenForTest(t)
		w, core, _, _ := newRealSidebarTestMainWindow(t)
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.CurrentURL = "https://example.test/master.m3u8"
			snapshot.Title, snapshot.MediaTitle = "", ""
		})
		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		tt.Frame()
		press := func(action gamepad.Action) {
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: action, Pressed: true})
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: action})
			tt.Advance(200 * time.Millisecond)
		}
		move := func(action gamepad.Action, label string) {
			t.Helper()
			for i := 0; i < 10 && !tt.Focused(label); i++ {
				press(action)
			}
			if !tt.Focused(label) {
				t.Fatalf("could not reach %q: %v", label, tt.Texts())
			}
		}

		// When the user navigates from Settings to primary subtitles and search.
		press(gamepad.ActionDown)
		move(gamepad.ActionRight, i18n.T("osc.quickSettings"))
		press(gamepad.ActionConfirm)
		move(gamepad.ActionDown, i18n.T("osc.quick.primarySub"))
		press(gamepad.ActionConfirm)
		move(gamepad.ActionDown, i18n.T("osc.quick.searchOnlineSub"))
		press(gamepad.ActionConfirm)

		// Then the right sidebar prompts for the title and Back restores controls.
		if _, ok := tt.Find(i18n.T("sidebar.onlineSubtitles.titleInput")); !ok {
			t.Fatalf("search did not open in the sidebar: %v", tt.Texts())
		}
		if w.settingsPopoverOpen.Peek() {
			t.Fatal("quick settings stayed open over the search")
		}
		press(gamepad.ActionBack)
		if _, ok := tt.Find(i18n.T("sidebar.onlineSubtitles.titleInput")); ok {
			t.Fatal("search remained visible after Back")
		}
		if !tt.Focused(i18n.T("osc.playOrPause")) {
			t.Fatalf("playback controls did not recover focus: %v", tt.Texts())
		}
		press(gamepad.ActionRight)
		if tt.Focused(i18n.T("osc.playOrPause")) {
			t.Fatal("the first direction press after Back did not move focus")
		}
	})

	t.Run("progressive search keeps remote focus stable and supports primary/secondary target switching", func(t *testing.T) {
		enableBigScreenForTest(t)
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/sub/search":
				fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"native_name":"Sample Show S02E03 fast","lang":{"desc":"English"}}]}}`)
			case "/subtitles":
				select {
				case <-release:
					fmt.Fprint(w, `{"data":[{"attributes":{"language":"en","matched_by":"moviehash","release":"Sample.Show.S02E03.WEB-DL","download_count":1200,"files":[{"file_id":51,"file_name":"Sample.Show.S02E03.slow.srt"}]}}]}`)
				case <-r.Context().Done():
				}
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyOnlineSubProviders, []string{subtitle.AssrtID, subtitle.OpenSubID}); err != nil {
			t.Fatal(err)
		}
		manager := player.NewManager(player.ManagerDeps{
			Config: cfg,
			Subtitles: subtitle.NewRegistry(
				subtitle.NewAssrtProvider(server.URL, "token", server.Client()),
				subtitle.NewOpenSubProvider(server.URL, "app-key", "BeePlayer test", server.Client()),
			),
		})
		core := manager.NewPlayerCore()
		core.Info.Update(func(snap *player.Snapshot) {
			snap.State = model.StatePlaying
			snap.CurrentURL = "https://example.test/Sample.Show.S02E03.WEB-DL.mkv"
			snap.Title = "Sample.Show.S02E03.WEB-DL.mkv"
			snap.PlaybackGeneration = 9
			snap.VideoWidth = 1920
			snap.VideoHeight = 1080
		})
		ctrl := sidebar.New(core, cfg, nil, appuib.AppActions{})
		t.Cleanup(ctrl.Close)
		w := New(core, cfg, ctrl, appuib.AppActions{})
		t.Cleanup(w.Close)

		tt := ui.NewTester(w.View, 1280, 720)
		defer tt.Close()
		tt.Frame()

		press := func(action gamepad.Action) {
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: action, Pressed: true})
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: action})
			tt.Advance(200 * time.Millisecond)
		}
		move := func(action gamepad.Action, label string) {
			t.Helper()
			for i := 0; i < 12 && !tt.Focused(label); i++ {
				press(action)
			}
			if !tt.Focused(label) {
				t.Fatalf("could not reach %q: %v", label, tt.Texts())
			}
		}

		ctrl.ShowOnlineSubtitles()
		fastName, slowName := "Sample Show S02E03 fast", "Sample.Show.S02E03.slow.srt"
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasExactText(fastName) {
				break
			}
			runtime.Gosched()
		}
		if !tt.HasExactText(fastName) {
			t.Fatalf("fast candidate missing: %v", tt.Texts())
		}

		// Navigate remote focus onto the fast candidate, then release the slow higher-ranked result.
		move(gamepad.ActionDown, fastName)
		close(release)
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasExactText(slowName) {
				break
			}
			runtime.Gosched()
		}
		if !tt.HasExactText(slowName) {
			t.Fatalf("slow candidate missing: %v", tt.Texts())
		}
		// Let the rearranged rows finish their layout before checking the next
		// remote action. The visible candidate can arrive one frame earlier.
		tt.Advance(200 * time.Millisecond)
		if !tt.Focused(fastName) {
			t.Fatalf("TV remote focus jumped away from %q after progressive result arrived (candidate focused: %t, sidebar control focused: %t): %v",
				fastName, tt.Focused(slowName), w.bigScreen.onlineSubtitles.focused().Valid(), tt.Texts())
		}

		// Up enters the switcher at the nearer tab. Its two slots are reached
		// horizontally once focus is within that row.
		primary, secondary := i18n.T("sidebar.onlineSubtitles.targetPrimary"), i18n.T("sidebar.onlineSubtitles.targetSecondary")
		for i := 0; i < 12 && !tt.Focused(primary) && !tt.Focused(secondary); i++ {
			press(gamepad.ActionUp)
		}
		if tt.Focused(secondary) {
			press(gamepad.ActionLeft)
		}
		if !tt.Focused(primary) {
			t.Fatalf("could not enter the subtitle target switcher: %v", tt.Texts())
		}
		press(gamepad.ActionRight)
		if !tt.Focused(secondary) {
			t.Fatalf("Right did not move to Secondary target tab: %v", tt.Texts())
		}
		press(gamepad.ActionConfirm)
		if !tt.Focused(secondary) || !tt.HasExactText(secondary) {
			t.Fatalf("confirming Secondary did not preserve Secondary target state: %v", tt.Texts())
		}
		// Moving back down to the first candidate and confirming should target TrackSecondSub.
		move(gamepad.ActionDown, slowName)
		if !tt.Focused(slowName) {
			t.Fatalf("Down from Secondary target did not reach candidate %q: %v", slowName, tt.Texts())
		}

		press(gamepad.ActionBack)
		if w.onlineSubtitlePageShowing() {
			t.Fatal("online subtitle page remained open after Back")
		}
	})
}
