// Surface: Big Screen Home in the MyGo window, including live device changes.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVHomeAcrossDisplays(t *testing.T) {
	for _, tc := range []struct {
		display              string
		width, height, scale float32
		device               gamepad.InputDeviceKind
		confirm, back        string
	}{
		{"Switch handheld", 1280, 720, 1, gamepad.DeviceSwitch, "A", "B"},
		{"Switch docked", 1920, 1080, 1, gamepad.DeviceSwitch, "A", "B"},
		{"43 inch 4K TV", 3840, 2160, 1, gamepad.DeviceRemote, "OK", "BACK"},
		{"4K TV at 200 percent", 3840, 2160, 2, gamepad.DeviceXbox, "A", "B"},
		{"1080p at 150 percent", 1920, 1080, 1.5, gamepad.DevicePlayStation, "×", "○"},
		{"HD laptop", 1366, 768, 1, gamepad.DeviceXbox, "A", "B"},
		{"wide tablet", 1440, 900, 1, gamepad.DeviceRemote, "OK", "BACK"},
		{"1440p console", 2560, 1440, 1, gamepad.DeviceGeneric, "A", "B"},
		{"4 by 3 projector", 1024, 768, 1, gamepad.DeviceRemote, "OK", "BACK"},
		{"low resolution projector", 960, 540, 1, gamepad.DeviceKeyboard, gamepad.ButtonLabel(gamepad.DeviceKeyboard, gamepad.ActionConfirm, false), "Esc"},
		{"16 by 10 handheld", 1280, 800, 1, gamepad.DeviceXbox, "A", "B"},
	} {
		t.Run("user browses Home and opens the sidebar on a "+tc.display, func(t *testing.T) {
			// Given the same library shown on displays with different pixel densities.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, history, library, sources, downloads := makeFullFixture(t)
			w := New(WelcomeDeps{Config: cfg, History: history, Library: library, Sources: sources, Downloads: downloads})
			// MyGo takes window DIPs and reports its layout bounds in the same units.
			width, height := tc.width/tc.scale, tc.height/tc.scale
			var ctx *ui.Context
			view := w.View()
			tt := ui.NewTester(func() {
				ctx = ui.Current()
				view()
			}, width, height)
			t.Cleanup(tt.Close)
			tt.SetScale(tc.scale)
			w.SetInputDevice(tc.device)
			tt.Advance(time.Second)
			visible := func(name string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(name)
				if !ok || r.W <= 0 || r.H <= 0 || r.X < -1 || r.Y < -1 || r.X+r.W > width+1 || r.Y+r.H > height+1 {
					t.Fatalf("%q missing or outside the display: %+v", name, r)
				}
				return r
			}
			checkHints := func(rail ui.Rect) ui.Rect {
				t.Helper()
				bar := visible("Input Glyph Legend Bar")
				if bar.X < rail.X+rail.W || bar.X+bar.W < width*.9 || bar.Y+bar.H < height*.9 {
					t.Errorf("hints must stay at bottom right and clear of the sidebar: %+v sidebar %+v", bar, rail)
				}
				edge := bar.X
				for _, key := range []string{tc.confirm, tc.back} {
					r := visible("Glyph Button " + key)
					if r.H < width/50 || r.Y < bar.Y || r.Y+r.H > bar.Y+bar.H || r.X < edge || r.X+r.W > bar.X+bar.W {
						t.Errorf("key %s too small, clipped or overlapped: %+v in %+v", key, r, bar)
					}
					edge = r.X + r.W
				}
				return bar
			}
			// When Home opens, the header, focused artwork and prompts fit together.
			rail := visible("Welcome Sidebar Rail")
			brand, search, quick := visible("BeePlayer Brand Lettering"), visible("Search Welcome"), visible("Quick Open")
			if brand.X < rail.X+rail.W || brand.X+brand.W > search.X || search.X+search.W > quick.X {
				t.Errorf("header controls overlap: %+v %+v %+v", brand, search, quick)
			}
			if rail.W > width*.087 || rail.W < width*.08 {
				t.Errorf("collapsed sidebar consumes %.2f%% of the screen, want 8–8.7%%", 100*rail.W/width)
			}
			bar := checkHints(rail)
			hero := visible("Home Hero Spotlight")
			editorial := visible("Spotlight Editorial Box")
			wantTopPad := float32(128)
			if height/ctx.Zoom() < tvCompactHeroHeight {
				wantTopPad = 98
			}
			assertDIPNear(t, "Home spotlight top padding", (editorial.Y-hero.Y)/ctx.Zoom(), wantTopPad, 1)
			title := visible("Spotlight Title")
			heading := visible("Section Title Continue Watching")
			focus := visible("BigScreen Focus Ring Overlay")
			if title.Y < brand.Y+brand.H || heading.Y < title.Y+title.H || focus.Y < heading.Y+heading.H || focus.Y+focus.H > bar.Y || focus.X < rail.X+rail.W {
				t.Errorf("overlapping Home rows: brand %+v title %+v heading %+v focus %+v hints %+v", brand, title, heading, focus, bar)
			}
			feed := visible("Welcome Home Feed")
			if next, ok := tt.Find("Section Title Recently Added"); ok && next.Y < feed.Y+feed.H && next.Y+next.H > feed.Y+feed.H+1 {
				t.Errorf("second section heading is cut in half above the footer: %+v", next)
			}
			// Then Back opens a labeled drawer without moving the content behind it.
			w.NavigateBack()
			tt.Advance(time.Second)
			drawer := visible("Welcome Sidebar Rail")
			if drawer.W <= rail.W || !tt.Focused("Home") {
				t.Errorf("sidebar did not expand with Home focused: %+v", drawer)
			}
			bottom := drawer.Y
			for _, id := range []string{NavHome, NavAllMedia, NavSources, NavMe, "bigscreen", NavSettings} {
				icon, nav := visible("Sidebar Icon "+id), visible("TV Navigation "+id)
				if nav.X < icon.X+icon.W || nav.X+nav.W > drawer.X+drawer.W || nav.Y < bottom || nav.Y+nav.H > drawer.Y+drawer.H {
					t.Errorf("expanded navigation %q overlaps or clips: icon %+v, text %+v, drawer %+v", id, icon, nav, drawer)
				}
				bottom = nav.Y + nav.H
			}
			checkHints(drawer)
			assertDIPNear(t, "Home title behind drawer", visible("Spotlight Title").X, title.X, 1)
			// Opening Library should leave the built-in category names visible beside Search.
			w.NavigateGamepadFocus(gamepad.ActionDown)
			w.NavigateGamepadFocus(gamepad.ActionConfirm)
			tt.Advance(time.Second)
			previous := visible("BeePlayer Brand Lettering")
			scan := visible("Header Scan Progress Pill")
			librarySearch := visible("Library Search Bar")
			if scan.X+scan.W > librarySearch.X {
				t.Errorf("progress indicator %+v covers search %+v", scan, librarySearch)
			}
			for _, category := range []string{"All Media", "Movies", "TV Shows", "Videos"} {
				tab := visible(category)
				if tab.X < previous.X+previous.W || tab.X+tab.W > scan.X {
					t.Errorf("Library tab %q overlaps its neighbors: %+v after %+v", category, tab, previous)
				}
				previous = tab
			}
			poster := visible("Poster Thumb Dune: Part Two")
			if poster.W > width*.18 || poster.W < width*.145 || poster.Y+poster.H > checkHints(rail).Y {
				t.Errorf("Library poster is too small to read, oversized, or behind the footer: %+v", poster)
			}
			if _, ok := tt.Find("Library Category Tabs More"); ok {
				t.Error("built-in categories should fit without an overflow menu")
			}
			w.OpenDetail("s-severance")
			tt.Advance(time.Second)
			assertDIPNear(t, "Home and Detail title top alignment", visible("Detail Hero Title").Y, title.Y, 1)
			assertReactiveClean(t, tt)
		})
	}
}

func TestTVRestoresDesktopZoom(t *testing.T) {
	t.Run("user leaves TV mode after changing the desktop zoom and docking", func(t *testing.T) {
		// Given desktop content was enlarged before activating TV mode.
		resetBigScreenPlatform(t)
		w := New(WelcomeDeps{})
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.SetZoom(1.25)
		original := findUnclipped(t, tt, "Welcome Sidebar Rail")
		// When the display switches to a TV and then back to desktop mode.
		platform.SetBigScreenMode(true)
		tt.Frame()
		tt.Resize(1920, 1080)
		tt.Frame()
		if _, ok := tt.Find("Input Glyph Legend Bar"); !ok {
			t.Fatal("missing TV controls")
		}
		platform.SetBigScreenMode(false)
		tt.Frame()
		// Then the user's original desktop magnification is restored.
		assertDIPNear(t, "restored sidebar width", findUnclipped(t, tt, "Welcome Sidebar Rail").W, original.W, 1)
		assertReactiveClean(t, tt)
	})
}
