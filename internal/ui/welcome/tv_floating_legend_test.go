// Surface: Home and Library scroll behind the floating TV key legend.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVDetailFloatingLegend(t *testing.T) {
	t.Run("user reads the file information above the floating controls", func(t *testing.T) {
		// Given a series detail page with several sections below the fold.
		w, tt := tvTabWindow(t, "s-severance")
		view := findUnclipped(t, tt, "Media Detail View")
		assertDIPNear(t, "detail page bottom", view.Y+view.H, 720, 1)
		// When scrolling from the lower edge all the way to the end.
		tt.Scroll(ui.Point{X: 640, Y: 716}, 0, 10000)
		tt.Advance(time.Second)
		// Then the entire last section stays above the prompts.
		footer := findUnclipped(t, tt, "Detail File Footer")
		hints := findUnclipped(t, tt, "Input Glyph Legend Bar")
		if footer.Y < view.Y || footer.Y+footer.H >= hints.Y {
			t.Fatalf("file info %v not fully visible above %v", footer, hints)
		}
		w.SetReducedGlass(true)
		tt.Advance(time.Second)
		if got := findUnclipped(t, tt, "Input Glyph Legend Bar"); got != hints {
			t.Fatalf("reducing transparency moved the hints from %v to %v", hints, got)
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVPromptShoulders(t *testing.T) {
	t.Run("user sees equally sized shoulder keys after switching controllers", func(t *testing.T) {
		// Given a TV library with a keyboard legend.
		w, tt := tvTabWindow(t, NavAllMedia)
		// When switching to a PlayStation controller.
		w.SetInputDevice(gamepad.DevicePlayStation)
		tt.Advance(time.Second)
		// Then both shoulders have the same shape despite different letter widths.
		l := findUnclipped(t, tt, "Glyph Button L1")
		r := findUnclipped(t, tt, "Glyph Button R1")
		assertDIPNear(t, "shoulder key width", l.W, r.W, .1)
		assertReactiveClean(t, tt)
	})
}

func TestTVFloatingLegend(t *testing.T) {
	for _, screen := range []struct {
		name          string
		width, height float32
		device        gamepad.InputDeviceKind
	}{
		{"Switch", 1280, 720, gamepad.DeviceSwitch},
		{"16 by 10 handheld", 1280, 800, gamepad.DeviceXbox},
		{"4 by 3 projector", 1024, 768, gamepad.DeviceRemote},
		{"1080p keyboard", 1920, 1080, gamepad.DeviceKeyboard},
		{"4K remote", 3840, 2160, gamepad.DeviceRemote},
	} {
		t.Run("user browses the last row of Home and Library with floating prompts on "+screen.name, func(t *testing.T) {
			// Given a long library with five favorites on the final Home shelf.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, _, lib, _, _ := makeFullFixture(t)
			lib.cards = nil
			for i := range 20 {
				name := fmt.Sprintf("Film %02d", i)
				lib.cards = append(lib.cards, MediaCard{ID: name, Title: name, Kind: MediaMovie, AddedAt: time.Unix(200000-int64(i), 0), Favorite: i < 5})
			}
			w := New(WelcomeDeps{Config: cfg, Library: lib})
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), screen.width, screen.height)
			t.Cleanup(tt.Close)
			w.SetInputDevice(screen.device)
			tt.Advance(time.Second)
			bar := func() ui.Rect { return findUnclipped(t, tt, "Input Glyph Legend Bar") }
			viewport := func(label string) {
				t.Helper()
				feed := findUnclipped(t, tt, label)
				assertDIPNear(t, label+" bottom", feed.Y+feed.H, screen.height, 1)
			}
			check := func(want string) {
				t.Helper()
				checkTVHomeFocus(t, w, tt, want)
				hints := bar()
				for _, item := range tt.AccessAll() {
					if item.Focused && !item.Bounds.Intersect(hints).Empty() {
						t.Errorf("focus %s at %v obscured by prompts at %v", want, item.Bounds, hints)
					}
				}
			}
			press := func(a gamepad.Action, want string) {
				t.Helper()
				if screen.device == gamepad.DeviceKeyboard {
					tt.Key(0, tvDetailKeys[a])
				} else if !w.HandleGamepadAction(gamepad.Event{Action: a, Pressed: true, Device: screen.device}) {
					t.Fatalf("unhandled %v", a)
				}
				tt.Advance(time.Second)
				check(want)
			}
			bottom := func(first int, want string) {
				t.Helper()
				// Scroll through both the legend center and a keycap. Return to the
				// bottom from the strip previously excluded from the viewport.
				scroll := w.scrollFor(w.CurrentNav())
				confirm := gamepad.ButtonLabel(screen.device, gamepad.ActionConfirm, false)
				for _, label := range []string{"Input Glyph Legend Bar", "Glyph Button " + confirm} {
					r := findUnclipped(t, tt, label)
					before := scroll.Y()
					tt.Scroll(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, -screen.height*.1)
					tt.Advance(time.Second)
					if before <= 0 || scroll.Y() >= before {
						t.Errorf("scrolling over %s did not move %s at offset %.1f", label, w.CurrentNav(), scroll.Y())
					}
					tt.Scroll(ui.Point{X: screen.width * .25, Y: screen.height - 8}, 0, screen.height)
					tt.Advance(time.Second)
					assertDIPNear(t, "end of "+w.CurrentNav(), scroll.Y(), scroll.MaxY(), 1)
				}
				check(want)
				// Home repeats these titles on earlier shelves. Require a whole visible button for each.
				hints := bar()
				cards := make(map[string]bool)
				for _, item := range tt.AccessAll() {
					r := item.Bounds
					if item.Role != ui.RoleButton || item.Offscreen || r.Empty() {
						continue
					}
					full := item.UnclippedBounds
					if r.W+.5 >= full.W && r.H+.5 >= full.H && r.Y+r.H <= hints.Y+.5 {
						cards[item.Name] = true
					}
				}
				for i := first; i < first+5; i++ {
					name := fmt.Sprintf("Film %02d", i)
					if !cards[name] {
						t.Errorf("bottom row on %s does not show the whole %q above prompts %v", w.CurrentNav(), name, hints)
					}
				}
			}
			// When reaching the bottom-right favorite and scrolling all the way down.
			viewport("Welcome Home Feed")
			check("continue:c-1")
			pressTVHomeKey(t, w, tt, gamepad.ActionDown)
			if w.tvFocused(w.tvScope()).key == "poster:home:recent:Film 00" {
				press(gamepad.ActionRight, "poster:home:recent:Film 01")
			} else {
				check("poster:home:recent:Film 01")
			}
			press(gamepad.ActionDown, "poster:home:movies:Film 01")
			press(gamepad.ActionDown, "poster:home:favorites:Film 01")
			for i := 2; i <= 4; i++ {
				press(gamepad.ActionRight, fmt.Sprintf("poster:home:favorites:Film %02d", i))
			}
			bottom(0, "poster:home:favorites:Film 04")
			// Then Library can also use the full screen without losing a bottom-row title.
			press(gamepad.ActionBack, NavHome)
			press(gamepad.ActionDown, NavAllMedia)
			press(gamepad.ActionConfirm, "poster:library:Film 00")
			viewport("Library Poster Wall " + NavAllMedia)
			for i := 1; i <= 4; i++ {
				press(gamepad.ActionRight, fmt.Sprintf("poster:library:Film %02d", i))
			}
			for i := 9; i < 20; i += 5 {
				press(gamepad.ActionDown, fmt.Sprintf("poster:library:Film %02d", i))
			}
			bottom(15, "poster:library:Film 19")
			assertReactiveClean(t, tt)
		})
	}
}
