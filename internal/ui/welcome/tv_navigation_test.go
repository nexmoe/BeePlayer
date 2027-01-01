// Surface: Big Screen, MyGo window with local playback history.
package welcome

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func tvHistoryWindow(t *testing.T) (*WelcomeWindow, *ui.Tester) {
	t.Helper()
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	history, err := config.OpenHistoryStore(filepath.Join(t.TempDir(), "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Orbit", "Harbor", "Summit"} {
		if err := history.Add(model.HistoryEntry{URL: "/" + name + ".mp4", Name: name, Date: time.Now().Add(-time.Duration(i) * time.Hour), Progress: 8 * time.Minute, Duration: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	w := New(WelcomeDeps{History: history})
	tt := ui.NewTester(w.View(), 1280, 720)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	return w, tt
}

func TestTVNavigation(t *testing.T) {
	t.Run("user returns to the same card after exploring the sidebar", func(t *testing.T) {
		// Given the second item in Continue Watching has focus.
		w, tt := tvHistoryWindow(t)
		if err := tt.Focus("Continue Harbor"); err != nil {
			t.Fatalf("%v %v", err, tt.Texts())
		}
		// When Back opens the sidebar and Down highlights the next destination.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Device: gamepad.DeviceXbox, Pressed: true})
		tt.Frame()
		if !tt.Focused("Home") {
			t.Fatal("Back did not focus Home")
		}
		w.NavigateGamepadFocus(gamepad.ActionDown)
		tt.Frame()
		// Then moving alone does not change pages. Returning to Home and going right restores Harbor.
		if !tt.Focused("Library") || w.CurrentNav() != NavHome {
			t.Fatal("sidebar selection changed the route or lost focus")
		}
		w.NavigateGamepadFocus(gamepad.ActionUp)
		w.NavigateGamepadFocus(gamepad.ActionRight)
		tt.Advance(time.Second)
		if !tt.Focused("Continue Harbor") {
			t.Fatal("did not restore Harbor")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user navigates a card menu and cancels without opening the card", func(t *testing.T) {
		// Given a remote is focused on a history entry.
		w, tt := tvHistoryWindow(t)
		if err := tt.Focus("Continue Orbit"); err != nil {
			t.Fatal(err)
		}
		// When OK is held, moving down from Remove highlights Cancel.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Device: gamepad.DeviceRemote, Pressed: true, LongPress: true})
		tt.Advance(time.Second)
		w.NavigateGamepadFocus(gamepad.ActionDown)
		tt.Frame()
		// Then OK only dismisses the menu and returns focus to Orbit.
		if !tt.Focused("Cancel") {
			t.Fatal("menu did not take directional input")
		}
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Advance(time.Second)
		if w.HasCardContextMenu() || !tt.Focused("Continue Orbit") {
			t.Fatal("lost the selected card on cancel")
		}
	})
	t.Run("user sees large device hints and can switch back to keyboard", func(t *testing.T) {
		// Given an Xbox controller is active on TV.
		w, tt := tvHistoryWindow(t)
		w.SetInputDevice(gamepad.DeviceXbox)
		tt.Frame()
		// When the user resizes the window, a key stays legible from the couch.
		for _, width := range []float32{1280, 1920, 3840} {
			tt.Resize(width, width*9/16)
			tt.Frame()
			r, ok := tt.Find("Glyph Button A")
			if !ok || r.H < width/50 {
				t.Errorf("at %.0f, A key bounds = %v", width, r)
			}
		}
		// Then a keyboard arrow replaces controller glyphs with keyboard keys.
		tt.Key(0, ui.KeyRight)
		tt.Frame()
		kbConfirm := gamepad.ButtonLabel(gamepad.DeviceKeyboard, gamepad.ActionConfirm, false)
		if _, ok := tt.Find("Glyph Button " + kbConfirm); !ok {
			t.Fatalf("missing %s prompt", kbConfirm)
		}
		assertReactiveClean(t, tt)
	})
	t.Run("keyboard shortcuts adapt cleanly across macOS and Windows", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			goos     string
			ev       ui.KeyEvent
			inDetail bool
			want     gamepad.Action
			wantBack bool
			wantOK   bool
		}{
			{"macOS bracket prev tab", "darwin", ui.KeyEvent{Key: ui.KeyBracketLeft}, false, gamepad.ActionPrevTab, false, true},
			{"macOS bracket next tab", "darwin", ui.KeyEvent{Key: ui.KeyBracketRight}, false, gamepad.ActionNextTab, false, true},
			{"macOS M more menu", "darwin", ui.KeyEvent{Key: ui.KeyM}, false, gamepad.ActionMenu, false, true},
			{"macOS Ctrl+Return context menu", "darwin", ui.KeyEvent{Mods: ui.Ctrl, Key: ui.KeyEnter}, false, gamepad.ActionMenu, false, true},
			{"macOS Cmd+Shift+[ prev tab", "darwin", ui.KeyEvent{Mods: ui.Cmd | ui.Shift, Key: ui.KeyBracketLeft}, false, gamepad.ActionPrevTab, false, true},
			{"macOS Cmd+Shift+] next tab", "darwin", ui.KeyEvent{Mods: ui.Cmd | ui.Shift, Key: ui.KeyBracketRight}, false, gamepad.ActionNextTab, false, true},
			{"macOS Ctrl+Tab next tab", "darwin", ui.KeyEvent{Mods: ui.Ctrl, Key: ui.KeyTab}, false, gamepad.ActionNextTab, false, true},
			{"windows PgUp prev tab", "windows", ui.KeyEvent{Key: ui.KeyPageUp}, false, gamepad.ActionPrevTab, false, true},
			{"windows PgDn next tab", "windows", ui.KeyEvent{Key: ui.KeyPageDown}, false, gamepad.ActionNextTab, false, true},
			{"windows Shift+F10 context menu", "windows", ui.KeyEvent{Mods: ui.Shift, Key: ui.KeyF10}, false, gamepad.ActionMenu, false, true},
			{"windows Alt+Left back", "windows", ui.KeyEvent{Mods: ui.Alt, Key: ui.KeyLeft}, false, 0, true, true},
			{"windows Ctrl+PgDn next tab", "windows", ui.KeyEvent{Mods: ui.Ctrl, Key: ui.KeyPageDown}, false, gamepad.ActionNextTab, false, true},
			{"windows M more menu", "windows", ui.KeyEvent{Key: ui.KeyM}, false, gamepad.ActionMenu, false, true},
			{"detail F favorite", "darwin", ui.KeyEvent{Key: ui.KeyF}, true, gamepad.ActionSubtitle, false, true},
		} {
			got, back, ok := tvKeyboardActionForOS(tc.goos, tc.ev, tc.inDetail)
			if got != tc.want || back != tc.wantBack || ok != tc.wantOK {
				t.Errorf("%s: got (%v, back=%v, ok=%v), want (%v, back=%v, ok=%v)", tc.name, got, back, ok, tc.want, tc.wantBack, tc.wantOK)
			}
		}
	})
	t.Run("user can leave a shelf only from its leading edge with Left", func(t *testing.T) {
		// Given the first of several entries is focused.
		_, tt := tvHistoryWindow(t)
		if err := tt.Focus("Continue Orbit"); err != nil {
			t.Fatal(err)
		}
		// When moving right then left twice.
		tt.Key(0, ui.KeyRight)
		tt.Advance(time.Second)
		if !tt.Focused("Continue Harbor") {
			t.Fatal("Right skipped the adjacent card")
		}
		tt.Key(0, ui.KeyLeft)
		tt.Advance(time.Second)
		if !tt.Focused("Continue Orbit") {
			t.Fatal("Left exited too early")
		}
		tt.Key(0, ui.KeyLeft)
		tt.Frame()
		// Then the current destination is highlighted, without changing pages.
		if !tt.Focused("Home") {
			t.Fatal("Left at the edge did not land on Home")
		}
	})
}

func TestTVSettingsControls(t *testing.T) {
	t.Run("user changes controller preferences and returns through both sidebars", func(t *testing.T) {
		// Given Video is selected in the embedded Settings page.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w, sw, _ := newEmbeddedSettingsFixture(t)
		tt := ui.NewTester(w.View(), 1280, 720)
		defer tt.Close()
		w.OpenSettings(settings.PageVideo)
		tt.Advance(time.Second)
		w.enterTVContent()
		if !tt.Focused("Video") {
			t.Fatal("did not enter the selected settings category")
		}
		// When the user enters the right pane and changes the gamepad layout.
		press := func(a gamepad.Action) {
			if !w.HandleGamepadAction(gamepad.Event{Action: a, Device: gamepad.DeviceSwitch, Pressed: true}) {
				w.NavigateGamepadFocus(a)
			}
			tt.Advance(300 * time.Millisecond)
		}
		press(gamepad.ActionRight)
		label := i18n.T("settings.tv.swapConfirmBack")
		for i := 0; i < 35 && !tt.Focused(label); i++ {
			press(gamepad.ActionDown)
		}
		if !tt.Focused(label) || sw.SelectedPage() != settings.PageVideo {
			t.Fatalf("could not reach %q by D-pad", label)
		}
		press(gamepad.ActionConfirm)
		// Then the actual preference and prompts change together, Back returns one level.
		if !w.deps.Config.Bool(config.KeyTVSwapConfirmBack) {
			t.Fatal("controller preference was not saved")
		}
		a, okA := tt.Find("Glyph Button A")
		b, okB := tt.Find("Glyph Button B")
		if !okA || !okB || b.X >= a.X {
			t.Fatalf("expected B before A after swap, A=%v B=%v", a, b)
		}
		press(gamepad.ActionBack)
		if !tt.Focused("Video") {
			t.Fatal("Back skipped the category sidebar")
		}
		press(gamepad.ActionBack)
		if w.tvRail.Peek() != NavSettings {
			t.Fatal("Back did not reach the main sidebar")
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVMovieActions(t *testing.T) {
	t.Run("user chooses an edition and closes More before leaving the movie", func(t *testing.T) {
		// Given the movie and version selector are on screen.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, h, l, s, d := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: h, Library: l, Sources: s, Downloads: d})
		tt := ui.NewTester(w.View(), 1920, 1080)
		defer tt.Close()
		w.SelectNav(NavAllMedia)
		w.restoreRememberedFocus()
		tt.Advance(time.Second)
		card := w.tvFocused(w.tvScope())
		if !card.Valid() || w.tvCard.Peek().MediaID != "m-dune" {
			t.Fatalf("missing movie focus %v", card.key)
		}
		press := func(a gamepad.Action) {
			if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DevicePlayStation, Pressed: true, Action: a}) {
				w.NavigateGamepadFocus(a)
			}
			tt.Advance(500 * time.Millisecond)
		}
		press(gamepad.ActionConfirm)
		// When the user opens Version and picks the second row with the D-pad.
		press(gamepad.ActionRight)
		if !tt.Focused("Version") {
			t.Fatal("Right skipped the version selector")
		}
		press(gamepad.ActionConfirm)
		if _, ok := tt.Find("Version Menu"); !ok {
			t.Fatal("version menu did not open")
		}
		press(gamepad.ActionDown)
		press(gamepad.ActionConfirm)
		if w.detailVersion.Peek() == "" {
			t.Fatal("edition not selected")
		}
		press(gamepad.ActionRight)
		if !tt.Focused("Favorite") {
			t.Fatal("Favorite is unreachable")
		}
		press(gamepad.ActionRight)
		press(gamepad.ActionConfirm)
		if _, ok := tt.Find("Detail More Actions Menu"); !ok {
			t.Fatal("More is unreachable")
		}
		// Then one Back dismisses only the popup, another returns to the original card.
		press(gamepad.ActionBack)
		if !tt.Focused("More Actions") || w.detailID.Peek() != "m-dune" {
			t.Fatal("menu Back escaped movie or lost trigger focus")
		}
		press(gamepad.ActionBack)
		if w.tvFocused(w.tvScope()).key != card.key {
			t.Fatal("lost original movie focus")
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVLibraryPosition(t *testing.T) {
	t.Run("user goes back to the same movie and scroll position several screens down", func(t *testing.T) {
		// Given a library with enough rows to scroll far beyond the first screen.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, lib, _, _ := makeFullFixture(t)
		lib.cards = nil
		for i := range 55 {
			d := *lib.details["m-dune"]
			d.ID = fmt.Sprintf("film-%02d", i)
			d.Title = d.ID
			d.AddedAt = time.Unix(200000-int64(i), 0)
			lib.cards = append(lib.cards, d.MediaCard)
			lib.details[d.ID] = &d
		}
		w := New(WelcomeDeps{Config: cfg, Library: lib})
		tt := ui.NewTester(w.View(), 1280, 720)
		defer tt.Close()
		w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: gamepad.ActionNextTab, Pressed: true})
		tt.Advance(time.Second)
		move := func(a gamepad.Action) { w.NavigateGamepadFocus(a); tt.Advance(time.Second) }
		// When the user moves to a distant row and opens its right-hand movie.
		for range 4 {
			move(gamepad.ActionRight)
		}
		for range 7 {
			move(gamepad.ActionDown)
		}
		target := w.tvCard.Peek()
		scroll := w.scrollFor(NavAllMedia)
		before := scroll.Y()
		if before < 720 || target.MediaID == "" {
			t.Fatalf("grid did not scroll, target=%v scroll=%v", target, before)
		}
		move(gamepad.ActionConfirm)
		if w.detailID.Peek() != target.MediaID {
			t.Fatalf("opened %q, wanted %q", w.detailID.Peek(), target.MediaID)
		}
		w.NavigateBack()
		tt.Advance(time.Second)
		// Then Back restores both identity and exact scroll position, with the card visible.
		if w.tvCard.Peek().MediaID != target.MediaID || w.tvFocused(w.tvScope()).Shown().Empty() {
			t.Fatalf("lost %v, now %v", target, w.tvCard.Peek())
		}
		assertDIPNear(t, "restored scroll position", scroll.Y(), before, 1)
		assertReactiveClean(t, tt)
	})
}

func TestTVHomeBackDoesNotExitBigScreen(t *testing.T) {
	t.Run("pressing Back twice on Home toggles sidebar without exiting Big Screen", func(t *testing.T) {
		w, tt := tvHistoryWindow(t)
		exited := 0
		w.OnToggleBigScreen = func() {
			exited++
			platform.SetBigScreenMode(!platform.IsBigScreen())
		}
		if err := tt.Focus("Continue Orbit"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)

		// First Back opens the sidebar drawer and focuses Home.
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Device: gamepad.DeviceXbox, Pressed: true}) {
			t.Fatal("first Back was not handled")
		}
		tt.Advance(time.Second)
		if !tt.Focused("Home") || w.tvRail.Peek() != NavHome {
			t.Fatalf("first Back did not focus Home in sidebar, tvRail=%q", w.tvRail.Peek())
		}
		if _, ok := tt.Find("TV Sidebar Drawer Surface"); !ok {
			t.Fatal("expected TV Sidebar Drawer Surface while sidebar is expanded")
		}
		if _, ok := tt.Find("TV Sidebar Drawer Scrim"); !ok {
			t.Fatal("expected TV Sidebar Drawer Scrim while sidebar is expanded")
		}

		// Second Back on Home sidebar dismisses the sidebar back into Home content,
		// never exiting Big Screen mode.
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Device: gamepad.DeviceXbox, Pressed: true}) {
			t.Fatal("second Back was not handled")
		}
		tt.Advance(time.Second)
		if exited != 0 || !platform.IsBigScreen() {
			t.Fatalf("Home Back exited Big Screen mode: exited=%d bigScreen=%v", exited, platform.IsBigScreen())
		}
		if w.tvRail.Peek() != "" || !tt.Focused("Continue Orbit") {
			t.Fatalf("second Back did not return focus to Home content, tvRail=%q", w.tvRail.Peek())
		}
		if _, ok := tt.Find("TV Sidebar Drawer Surface"); ok {
			t.Fatal("expected TV Sidebar Drawer Surface to unmount after collapsing")
		}

		// Explicit Exit Big Screen button in sidebar still exits when confirmed.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Device: gamepad.DeviceXbox, Pressed: true})
		tt.Advance(time.Second)
		for i := 0; i < 8 && w.tvRail.Peek() != "bigscreen"; i++ {
			w.NavigateGamepadFocus(gamepad.ActionDown)
			tt.Frame()
		}
		if w.tvRail.Peek() != "bigscreen" {
			t.Fatalf("could not focus Exit Big Screen in sidebar, got %q", w.tvRail.Peek())
		}
		w.NavigateGamepadFocus(gamepad.ActionConfirm)
		tt.Advance(time.Second)
		if exited != 1 || platform.IsBigScreen() {
			t.Fatalf("Exit Big Screen rail item did not exit: exited=%d bigScreen=%v", exited, platform.IsBigScreen())
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVRightStickScroll(t *testing.T) {
	t.Run("right stick scrolls Library, Detail, and Settings and re-anchors D-pad focus", func(t *testing.T) {
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		w, _, _ := newEmbeddedSettingsFixture(t)
		lib := w.deps.Library.(*stubLibrary)
		lib.cards = nil
		for i := range 55 {
			d := *lib.details["m-dune"]
			d.ID = fmt.Sprintf("film-%02d", i)
			d.Title = d.ID
			d.AddedAt = time.Unix(200000-int64(i), 0)
			lib.cards = append(lib.cards, d.MediaCard)
			lib.details[d.ID] = &d
		}
		tt := ui.NewTester(w.View(), 1280, 720)
		defer tt.Close()
		w.SelectNav(NavAllMedia)
		w.restoreRememberedFocus()
		tt.Advance(time.Second)

		scroll := w.scrollFor(NavAllMedia)
		if scroll.Y() != 0 {
			t.Fatalf("initial library scroll = %v, want 0", scroll.Y())
		}

		// Right-stick scroll down moves the poster wall smoothly like a mouse wheel.
		for range 3 {
			if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionScroll, Pressed: true, ScrollY: 320, Device: gamepad.DeviceXbox}) {
				t.Fatal("expected right-stick ScrollY down to be handled on Library")
			}
		}
		tt.Advance(time.Second)
		scrolledY := scroll.Y()
		if scrolledY < 700 {
			t.Fatalf("library scroll after right-stick down = %v, want >= 700", scrolledY)
		}
		if w.InputDevice() != gamepad.DeviceXbox {
			t.Fatalf("InputDevice() = %v, want DeviceXbox", w.InputDevice())
		}

		// Pressing D-pad Down after scrolling the focused card off-screen anchors
		// focus to an on-screen card instead of yanking scroll back to row 0.
		w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionDown, Pressed: true, Device: gamepad.DeviceXbox})
		tt.Advance(time.Second)
		if cur := w.tvFocused(w.tvScope()); !cur.Valid() || cur.Shown().Empty() {
			t.Fatalf("expected visible card focused after right-stick scroll, got %q", cur.key)
		}
		if scroll.Y() < scrolledY-120 {
			t.Fatalf("D-pad after right-stick scroll yanked page back: before=%v after=%v", scrolledY, scroll.Y())
		}

		// Right-stick scroll up returns toward the top.
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionScroll, Pressed: true, ScrollY: -400, Device: gamepad.DeviceXbox}) {
			t.Fatal("expected right-stick ScrollY up to be handled on Library")
		}
		tt.Advance(time.Second)
		if scroll.Y() >= scrolledY-100 {
			t.Fatalf("library did not scroll back up: before=%v after=%v", scrolledY, scroll.Y())
		}

		// Right-stick scrolls Detail view as well.
		w.OpenDetail("film-00")
		tt.Advance(time.Second)
		detScroll := w.scrollFor("detail")
		if detScroll.MaxY() > 0 {
			if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionScroll, Pressed: true, ScrollY: 260, Device: gamepad.DevicePlayStation}) {
				t.Fatal("expected right-stick ScrollY to scroll Detail view")
			}
			tt.Advance(time.Second)
			if detScroll.Y() <= 0 {
				t.Fatalf("detail scroll stayed at %v", detScroll.Y())
			}
		}
		w.NavigateBack()
		tt.Advance(time.Second)

		// Right-stick scrolls embedded Settings page.
		w.OpenSettings(settings.PageVideo)
		tt.Advance(time.Second)
		if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionScroll, Pressed: true, ScrollY: 280, Device: gamepad.DeviceXbox}) {
			t.Fatal("expected right-stick ScrollY to scroll Settings page")
		}
		tt.Advance(time.Second)
		assertReactiveClean(t, tt)
	})
}
