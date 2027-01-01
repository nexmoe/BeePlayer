// Surface: Home and Library TV search on a headless Welcome view.
package welcome

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestTVSearchMedia(t *testing.T) {
	t.Run("user opens a unique movie from live Home results without submitting a library query", func(t *testing.T) {
		// Given a movie present in two library rows.
		device := tvKeyboardDevice{"720p Switch", 1280, gamepad.DeviceSwitch}
		w, tt, press := device.start(t, NavHome)
		lib := w.deps.Library.(*stubLibrary)
		lib.cards = append(lib.cards, lib.cards[0])
		// When typing on the search screen.
		press(gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "")
		tt.Type("dune")
		tt.Advance(time.Second)
		// Then one live result opens the correct movie directly.
		count := 0
		for _, item := range tt.AccessAll() {
			if item.Name == "TV Search Result Dune.mkv" {
				t.Fatal("indexed file duplicates the library playback URL")
			}
			if item.Name == "TV Search Result Dune: Part Two" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected one live Dune result, got %d", count)
		}
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		if _, shown := tt.Find("Detail Hero Actions"); !shown || !tt.HasExactText("Dune: Part Two") {
			t.Fatal("selected movie detail did not open")
		}
		press(gamepad.ActionBack)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "dune")
		requireTVEpisodeFocus(t, tt, "TV Search Result Dune: Part Two")
	})
}

func TestTVSearchMediaMixedWall(t *testing.T) {
	t.Run("user keeps the selected recording as online results join the same poster row", func(t *testing.T) {
		// Given a local movie, a recent recording, an indexed file and a delayed provider.
		device := tvKeyboardDevice{"1080p PlayStation", 1920, gamepad.DevicePlayStation}
		w, tt, press := device.start(t, NavHome)
		if err := w.deps.History.Add(model.HistoryEntry{URL: "/movies/Dub.mp4", Name: "Dub.mp4"}); err != nil {
			t.Fatal(err)
		}
		sources := w.deps.Sources.(*stubSources)
		sources.mu.Lock()
		sources.files = append(sources.files, BrowserEntry{SourceID: "src-r2", Name: "Dune teaser.mkv", Path: "Cinema/Dune teaser.mkv"})
		sources.mu.Unlock()
		w.pluginSearchDebounce = time.Millisecond
		online := make(chan struct{})
		w.deps.PluginSearchProvidersCtx = func(ctx context.Context, q string) []PluginSearchGroup {
			if q != "du" {
				return nil
			}
			select {
			case <-ctx.Done():
				return nil
			case <-online:
				return []PluginSearchGroup{{PluginID: "provider", Items: []PluginSearchItem{{ID: "dub", Title: "Dubbed Severance", MediaID: "s-severance"}}}}
			}
		}
		// When the user moves onto the recent recording before the provider responds.
		press(gamepad.ActionConfirm)
		tt.Type("du")
		tt.Advance(time.Second)
		press(gamepad.ActionNextTab, gamepad.ActionRight)
		const recording = "TV Search Result Dub.mp4"
		const plugin = "TV Search Result Dubbed Severance"
		requireTVEpisodeFocus(t, tt, recording)
		before := findButtonUnclipped(t, tt, recording)
		close(online)
		waitUntilWelcome(t, tt, func() bool { _, ok := tt.AccessNamed(plugin); return ok }, "provider result")
		// Then the selected recording stays put, and two Rights reach the new poster.
		requireTVEpisodeFocus(t, tt, recording)
		after := findButtonUnclipped(t, tt, recording)
		assertDIPNear(t, "recording X after refresh", after.X, before.X, 1)
		assertDIPNear(t, "recording Y after refresh", after.Y, before.Y, 1)
		press(gamepad.ActionRight)
		requireTVEpisodeFocus(t, tt, "TV Search Result Dune teaser.mkv")
		press(gamepad.ActionRight)
		requireTVEpisodeFocus(t, tt, plugin)
		press(gamepad.ActionConfirm)
		if _, shown := tt.Find("Detail Hero Actions"); !shown || !tt.HasExactText("Severance") {
			t.Fatal("online result did not open the selected series")
		}
		press(gamepad.ActionBack)
		waitUntilWelcome(t, tt, func() bool { el, ok := tt.AccessNamed(plugin); return ok && el.Focused }, "restored online selection")
		requireTVEpisodeFocus(t, tt, plugin)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "du")
	})
}

func TestTVSearchMediaPlayback(t *testing.T) {
	for _, tc := range []struct{ name, nav, query, title, url string }{
		{"recent with no query", NavHome, "", "LocalClip.mp4", "/Users/demo/Movies/LocalClip.mp4"},
		{"indexed file", NavAllMedia, "dune.mkv", "Dune.mkv", "http://127.0.0.1:9999/dune.mkv"},
		{"recent matching the draft", NavHome, "localclip", "LocalClip.mp4", "/Users/demo/Movies/LocalClip.mp4"},
	} {
		t.Run("user plays "+tc.name+" without leaving a committed search", func(t *testing.T) {
			// Given a local fixture with an intercepted player.
			device := tvKeyboardDevice{"4K remote", 3840, gamepad.DeviceRemote}
			w, tt, press := device.start(t, tc.nav)
			var played []string
			w.OnOpenURL = func(url string) { played = append(played, url) }
			// When opening a preview with an empty or partial query.
			press(gamepad.ActionConfirm)
			requireTVSearchValue(t, tt, "TV Keyboard Input", "")
			if tc.query != "" {
				tt.Type(tc.query)
				tt.Advance(time.Second)
			}
			tt.Key(0, ui.KeyDown)
			tt.Advance(time.Second)
			requireTVEpisodeFocus(t, tt, "TV Search Result "+tc.title)
			press(gamepad.ActionConfirm)
			// Then the selected result plays exactly once, without submitting the query.
			if len(played) != 1 || played[0] != tc.url {
				t.Fatalf("expected playback of %q, got %v", tc.url, played)
			}
			requireTVSearchValue(t, tt, "Search Welcome", "")
		})
	}
}

func TestTVSearchMediaAsync(t *testing.T) {
	t.Run("user edits a draft while a slow provider is running and opens only the latest item", func(t *testing.T) {
		// Given an online provider that returns an item even after cancellation.
		device := tvKeyboardDevice{"720p Switch", 1280, gamepad.DeviceSwitch}
		w, tt, press := device.start(t, NavHome)
		w.pluginSearchDebounce = time.Millisecond
		first := make(chan struct{})
		canceled := make(chan struct{})
		var chosen []string
		w.deps.PluginSearchProvidersCtx = func(ctx context.Context, q string) []PluginSearchGroup {
			if q == "du" {
				close(first)
				<-ctx.Done()
				close(canceled)
			}
			return []PluginSearchGroup{{PluginID: "provider", Items: []PluginSearchItem{{ID: "item", Title: "Provider " + q, OnClick: func() { chosen = append(chosen, q) }}}}}
		}
		press(gamepad.ActionConfirm)
		tt.Type("du")
		tt.Advance(time.Second)
		if _, ok := tt.AccessNamed("TV Search Result Dune: Part Two"); !ok {
			t.Fatal("local results blocked by the provider")
		}
		select {
		case <-first:
		case <-time.After(2 * time.Second):
			t.Fatal("provider did not receive the first request")
		}
		// When extending the query to one matching only the provider.
		tt.Type("z")
		tt.Advance(time.Second)
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("previous request was not canceled")
		}
		waitUntilWelcome(t, tt, func() bool { _, ok := tt.AccessNamed("TV Search Result Provider duz"); return ok }, "new provider item")
		for _, label := range []string{"TV Search Result Dune: Part Two", "TV Search Result Provider du"} {
			if _, ok := tt.AccessNamed(label); ok {
				t.Fatalf("stale result remained: %q", label)
			}
		}
		// Then confirming the result invokes the current callback exactly once.
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		press(gamepad.ActionConfirm)
		if len(chosen) != 1 || chosen[0] != "duz" {
			t.Fatalf("provider callback for %q", chosen)
		}
		requireTVSearchValue(t, tt, "Search Welcome", "")
	})
}

func TestTVSearchMediaCancel(t *testing.T) {
	t.Run("user cancels an online search without canceling the library page query", func(t *testing.T) {
		// Given a library page still waiting for its plugin results.
		device := tvKeyboardDevice{"720p Switch", 1280, gamepad.DeviceSwitch}
		w, tt, press := device.start(t, NavAllMedia)
		type request struct {
			query string
			ctx   context.Context
		}
		pending := make(chan request, 4)
		w.pluginSearchDebounce = time.Millisecond
		w.deps.PluginSearchProvidersCtx = func(ctx context.Context, q string) []PluginSearchGroup {
			pending <- request{q, ctx}
			<-ctx.Done()
			return nil
		}
		receive := func(query string) context.Context {
			t.Helper()
			select {
			case r := <-pending:
				if r.query != query {
					t.Fatalf("expected plugin query %q, got %q", query, r.query)
				}
				return r.ctx
			case <-time.After(2 * time.Second):
				t.Fatalf("no provider request for %q", query)
				return nil
			}
		}
		tt.Type("du")
		tt.Advance(time.Second)
		page := receive("du")
		// When editing the same text and then dismissing the keyboard.
		press(gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "du")
		draft := receive("du")
		press(gamepad.ActionBack)
		// Then only the draft request is canceled and the original page survives.
		requireTVSearchValue(t, tt, "Search Welcome", "du")
		if draft.Err() == nil || page.Err() != nil {
			t.Fatalf("draft cancellation %v, page cancellation %v", draft.Err(), page.Err())
		}
		// Reopening the same query starts a fresh draft, even while the
		// page is still waiting for its original provider request.
		press(gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "du")
		next := receive("du")
		if next.Err() != nil {
			t.Fatal("new keyboard inherited a canceled request")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		requireTVSearchValue(t, tt, "Search Welcome", "du")
		if next.Err() == nil || page.Err() != nil {
			t.Fatalf("Escape canceled draft %v and page %v", next.Err(), page.Err())
		}

	})
}

func TestTVSearchMediaCategory(t *testing.T) {
	t.Run("user searches only the active TV Shows tab", func(t *testing.T) {
		// Given the user selects TV Shows before editing the Library query.
		device := tvKeyboardDevice{"720p Switch", 1280, gamepad.DeviceSwitch}
		_, tt, press := device.start(t, NavAllMedia)
		press(gamepad.ActionLeft, gamepad.ActionLeft)
		requireTVEpisodeFocus(t, tt, "TV Shows")
		press(gamepad.ActionConfirm, gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "")
		// When entering a letter shared by Severance and Dune.
		tt.Type("e")
		tt.Advance(time.Second)
		// Then the movie, indexed file and unrelated history remain excluded.
		if _, ok := tt.AccessNamed("TV Search Result Severance"); !ok {
			t.Fatal("missing series")
		}
		for _, name := range []string{"Dune: Part Two", "Dune.mkv", "Demo Live Stream"} {
			if _, ok := tt.AccessNamed("TV Search Result " + name); ok {
				t.Fatalf("TV Shows included %q", name)
			}
		}
	})
}
