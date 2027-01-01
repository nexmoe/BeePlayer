// Surface: TV Home and Library rail and header controls at different display scales.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVHeaderAlignment(t *testing.T) {
	mac := ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20}
	windows := ui.TitleBar{Height: 32, Right: 138, Bottom: 32}
	for _, tc := range []struct {
		name                 string
		width, height, scale float32
		bar                  ui.TitleBar
		goos                 string
	}{
		{"720p handheld", 1280, 720, 1, ui.TitleBar{}, "darwin"},
		{"1080p TV", 1920, 1080, 1, ui.TitleBar{}, "darwin"},
		{"4K TV", 3840, 2160, 1, ui.TitleBar{}, "darwin"},
		{"4K at 200 percent with left window controls", 3840, 2160, 2, mac, "darwin"},
		{"1080p at 150 percent with right window controls", 1920, 1080, 1.5, windows, "darwin"},
		{"1080p with custom Windows controls", 1920, 1080, 1, ui.TitleBar{}, "windows"},
	} {
		t.Run("user sees aligned Home and header controls while changing focus on "+tc.name, func(t *testing.T) {
			// Given a TV Home view with the default Continue Watching card focused.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, history, library, _, _ := makeFullFixture(t)
			w := New(WelcomeDeps{Config: cfg, History: history, Library: library})
			w.goos = tc.goos
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), tc.width/tc.scale, tc.height/tc.scale)
			t.Cleanup(tt.Close)
			tt.SetScale(tc.scale)
			tt.SetTitleBar(tc.bar)
			check := func(focus string) float32 {
				t.Helper()
				tt.Advance(time.Second)
				if !tt.Focused(focus) {
					t.Fatalf("expected focus on %s, got %q", focus, w.tvFocused(w.tvScope()).key)
				}
				center := func(role ui.AccessRole, name string) float32 {
					t.Helper()
					item, ok := tt.AccessByRole(role, name)
					r, full := item.Bounds, item.UnclippedBounds
					if !ok || item.Offscreen || r.Empty() || r.H+.5 < full.H || r.W+.5 < full.W {
						t.Fatalf("%q missing or clipped: %v of %v", name, r, full)
					}
					return r.Y + r.H/2
				}
				home := center(ui.RoleButton, "Home")
				search := center(ui.RoleTextField, "Search Welcome")
				assertDIPNear(t, focus+" Home vs Search center Y", home, search, .5)
				if w.CurrentNav() == NavHome {
					assertDIPNear(t, focus+" Quick Open center Y", center(ui.RoleMenuButton, "Quick Open"), home, .5)
				} else {
					assertDIPNear(t, focus+" Add Source center Y", center(ui.RoleButton, "Add Source"), home, .5)
				}
				labels := []string{"Sidebar Icon " + NavHome, "BeePlayer Brand Lettering"}
				if tc.goos == "windows" {
					labels = append(labels, "Minimize Window", "Maximize Window", "Close Window")
				}
				for _, label := range labels {
					r := findUnclipped(t, tt, label)
					assertDIPNear(t, focus+" "+label+" center Y", r.Y+r.H/2, home, .5)
				}
				return home
			}
			// When moving through the header and expanding the sidebar.
			homeY := check("Continue Severance")
			tt.Key(0, ui.KeyUp)
			tt.Key(0, ui.KeyUp)
			check("Search Welcome")
			tt.Key(0, ui.KeyRight)
			check("Quick Open")
			tt.Key(0, ui.KeyEscape)
			check("Home")
			// Then both the expanded rail and the collapsed rail retain the same alignment.
			tt.Key(0, ui.KeyRight)
			check("Quick Open")
			if tc.bar.Height > 0 {
				// Entering fullscreen drops the window controls without remounting Home.
				tt.SetTitleBar(ui.TitleBar{})
				check("Quick Open")
				tt.SetTitleBar(tc.bar)
			}
			// The same centerline persists when switching to Library via the rail.
			tt.Key(0, ui.KeyEscape)
			tt.Advance(300 * time.Millisecond)
			tt.Key(0, ui.KeyDown)
			check("Library")
			tt.Key(0, ui.KeyEnter)
			libraryY := check("Dune: Part Two")
			assertDIPNear(t, "Library vs Home header center Y", libraryY, homeY, .5)
			if w.CurrentNav() != NavAllMedia {
				t.Fatalf("expected Library, got %q", w.CurrentNav())
			}
			assertReactiveClean(t, tt)
		})
	}
}
