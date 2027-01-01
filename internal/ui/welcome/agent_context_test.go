// Surface: mounted MyGo browser, native tab roots, library detail and mini player.
package welcome

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func newAgentBrowser(t *testing.T) *WelcomeWindow {
	t.Helper()
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	svc, err := agent.NewService(agent.Config{DataDir: t.TempDir(), Secrets: &harness.MemorySecrets{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close() })
	if err := svc.SaveProvider(t.Context(), harness.ProviderConfig{ID: "local", Name: "Local", PresetID: "openai", ModelID: "gpt-4.1", Enabled: true}, "test-key"); err != nil {
		t.Fatal(err)
	}
	return New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls, EnsureAgent: func() (*agent.Service, error) { return svc, nil }})
}

func TestBrowserAgentContext(t *testing.T) {
	t.Run("user keeps an unsent question when switching native tabs", func(t *testing.T) {
		// Given a draft in the Home tab and a separately mounted Library tree.
		w := newAgentBrowser(t)
		w.goos = "ios"
		home := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 402, 874)
		t.Cleanup(home.Close)
		lib := ui.NewTester(w.viewForNativeTab(nativeTabLibrary, NavAllMedia), 402, 874)
		t.Cleanup(lib.Close)
		frame := func() { home.Advance(time.Second); lib.Advance(time.Second) }
		frame()
		if err := home.Click("AI Assistant"); err != nil {
			t.Fatal(err)
		}
		frame()
		if err := home.Focus("Message Agent"); err != nil {
			t.Fatal(err)
		}
		home.Type("Recommend something")
		frame()
		if err := home.Click("Minimize"); err != nil {
			t.Fatal(err)
		}
		frame()
		// When the user goes to the library and restores the panel.
		w.SelectNav(NavMovies)
		frame()
		if err := lib.Click("Restore"); err != nil {
			t.Fatal(err)
		}
		frame()
		// Then the draft survives and the new context belongs to the Library.
		if input, ok := lib.AccessNamed("Message Agent"); !ok || input.Value != "Recommend something" {
			t.Fatalf("lost draft: %+v", input)
		}
		if page := w.agentPageContext(); page.Page != "library" || page.Details["category"] != "movies" || page.Details["mediaCount"] == nil {
			t.Fatalf("wrong native tab: %+v", page)
		}
	})

	t.Run("user can ask about a specific season and browse with the mini player", func(t *testing.T) {
		// Given a series with two seasons.
		w := newAgentBrowser(t)
		tt := ui.NewTester(w.View(), 1360, 940)
		t.Cleanup(tt.Close)
		check := func(want ...string) {
			t.Helper()
			tt.Advance(time.Second)
			if _, ok := tt.Find("AI Assistant"); !ok {
				t.Fatal("missing assistant")
			}
			raw, err := json.Marshal(w.agentPageContext())
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range want {
				if !strings.Contains(string(raw), value) {
					t.Fatalf("missing %q: %s", value, raw)
				}
			}
			for _, private := range []string{"127.0.0.1", "192.168.1.10", "cloudflarestorage.com", "S01E02.mkv", "token="} {
				if strings.Contains(string(raw), private) {
					t.Fatalf("private data in context: %s", raw)
				}
			}
		}
		w.OpenDetail("s-severance")
		check(`"page":"detail"`, `"season":1`, "Half Loop")
		// When selecting a different season and returning to browse behind a mini player.
		if err := tt.Click("Season 2"); err != nil {
			t.Fatal(err)
		}
		check(`"season":2`, "Hello, Ms. Cobel")
		w.OpenPlayer(&stubPlayerRouteHost{snap: PlayerRouteSnapshot{Title: "Ambient music", Playing: true, Position: 36, Duration: 148, AudioOnly: true}})
		tt.Advance(time.Second)
		if _, ok := tt.Find("AI Assistant"); ok {
			t.Fatal("floating assistant covered the player")
		}
		w.MinimizePlayer()
		w.SelectNav(NavSources)
		// Then source status and background playback are distinct from detail data.
		check(`"page":"sources"`, "Home NAS", "scanning", `"miniPlayer"`, "Ambient music", `"positionSec":36`)
		w.SelectNav(NavFavorites)
		check(`"tab":"favorites"`, `"firstTitles"`)
		w.SelectNav(NavRecents)
		check(`"tab":"recents"`, `"firstTitles"`)
		w.SelectNav(NavDownloads)
		check(`"tab":"downloads"`, `"firstTasks"`)
		w.OpenSource("src-r2")
		check(`"page":"source-browser"`, "Cloudflare R2")
	})
}

func TestAgentVisibleLibrary(t *testing.T) {
	t.Run("user asks which films are on screen after scrolling the library", func(t *testing.T) {
		// Given a grid several screens tall.
		w := newAgentBrowser(t)
		lib := w.deps.Library.(*stubLibrary)
		lib.cards = nil
		for i := range 60 {
			name := fmt.Sprintf("Movie %02d", i)
			lib.cards = append(lib.cards, MediaCard{ID: name, Title: name, Kind: MediaMovie})
		}
		w.SelectNav(NavMovies)
		tt := ui.NewTester(w.View(), 1120, 800)
		t.Cleanup(tt.Close)
		read := func() []string {
			t.Helper()
			tt.Advance(time.Second)
			var titles []string
			w.poster.post(func() {
				titles, _ = w.agentPageContext().Details["cardsInView"].([]string)
			})
			tt.Frame()
			if len(titles) == 0 || len(titles) > 12 {
				t.Fatalf("bad screen sample %v", titles)
			}
			return titles
		}
		first := read()
		// When scrolling to the end without changing the route or filters.
		tt.Scroll(ui.Point{X: 720, Y: 544}, 0, 10000)
		last := read()
		// Then the current cards no longer include the first movie.
		if slices.Contains(last, first[0]) {
			t.Fatalf("stale listing: %v -> %v", first, last)
		}
	})
}
