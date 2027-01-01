// Surface: TV library toolbar with more categories than fit on screen.
package welcome

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestTVOverflowTabs(t *testing.T) {
	t.Run("user can reach the last category, open all categories and return to search with the D-pad", func(t *testing.T) {
		// Given an indexed catalog with categories extending beyond the toolbar.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, h, lib, srcs, dls := makeFullFixture(t)
		p := &vfs.PluginClassification{Provider: "plugin/source", Name: "Catalog"}
		extra := []string{"Animation", "Entertainment", "Television", "Features", "Documentaries", "Online cinema", "Music videos", "Live concerts"}
		for i, label := range extra {
			p.Categories = append(p.Categories, vfs.PluginLibraryField{ID: strings.ReplaceAll(label, " ", "-"), Label: label, Order: i})
		}
		lib.cards = append(lib.cards, MediaCard{ID: "plugin-card", Kind: MediaSeries, Title: "Concert", PluginLibrary: p})
		w := New(WelcomeDeps{Config: cfg, History: h, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 1280, 720)
		defer tt.Close()
		tt.Advance(time.Second)
		press := func(a gamepad.Action, want string) {
			t.Helper()
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: a, Pressed: true})
			tt.Advance(time.Second)
			if want == "" {
				return
			}
			focused := w.tvFocused(w.tvScope())
			if !tt.Focused(want) || !focused.Valid() || focused.Shown().W+1 < focused.LayoutBounds().W {
				t.Fatalf("expected %q fully visible, focused %q, visible %v bounds %v", want, focused.key, focused.Shown(), focused.Bounds())
			}
		}
		// When moving along the tab strip, each tab scrolls into view without switching.
		press(gamepad.ActionNextTab, "")
		press(gamepad.ActionUp, "Library Filter")
		press(gamepad.ActionUp, "All Media")
		for _, name := range append([]string{"Movies", "TV Shows", "Videos"}, extra...) {
			press(gamepad.ActionRight, name)
		}
		if w.libraryCategory.Peek() != CategoryAll {
			t.Fatal("arrow changed the filter")
		}
		// Then More and the adjacent search field must both be reachable.
		press(gamepad.ActionRight, "Library Category Tabs More")
		press(gamepad.ActionConfirm, "All Media")
		press(gamepad.ActionDown, "Movies")
		press(gamepad.ActionConfirm, "Library Category Tabs More")
		if w.libraryCategory.Peek() != CategoryMovies {
			t.Fatal("category menu did not select Movies")
		}
		press(gamepad.ActionRight, "Search Welcome")
		assertReactiveClean(t, tt)
	})
}
