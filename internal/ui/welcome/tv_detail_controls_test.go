// Surface: Big Screen movie, gallery, edition picker, seasons and paged episode grids.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVDetailControls(t *testing.T) {
	for _, width := range []float32{1280, 3840} {
		for _, device := range []gamepad.InputDeviceKind{gamepad.DeviceKeyboard, gamepad.DeviceRemote, gamepad.DeviceXbox} {
			input := "remote"
			if device == gamepad.DeviceKeyboard {
				input = "keyboard"
			} else if device == gamepad.DeviceXbox {
				input = "controller"
			}
			suffix := fmt.Sprintf(" using %s at %.0fp", input, width*9/16)
			fixture := func(t *testing.T, route string, episodeCount ...int) (*ui.Tester, func(...gamepad.Action)) {
				t.Helper()
				resetBigScreenPlatform(t)
				platform.SetBigScreenMode(true)
				cfg, history, library, sources, downloads := makeFullFixture(t)
				if len(episodeCount) > 0 {
					library.details["s-conan"] = makeLargeSeriesFixture(episodeCount[0], true)
				}
				w := New(WelcomeDeps{Config: cfg, History: history, Library: library, Sources: sources, Downloads: downloads})
				tt := ui.NewTester(w.View(), width, width*9/16)
				t.Cleanup(tt.Close)
				if route == NavAllMedia {
					w.SelectNav(route)
					w.restoreRememberedFocus()
				} else {
					w.OpenDetail(route)
				}
				tt.Advance(time.Second)
				pad := gamepad.NewManager()
				t.Cleanup(pad.Subscribe(func(ev gamepad.Event) { w.HandleGamepadAction(ev) }))
				return tt, func(actions ...gamepad.Action) {
					for _, a := range actions {
						if device == gamepad.DeviceKeyboard {
							tt.Key(0, tvDetailKeys[a])
						} else {
							pad.InjectEvent(gamepad.Event{Device: device, Action: a, Pressed: true})
							pad.InjectEvent(gamepad.Event{Device: device, Action: a})
						}
						tt.Advance(400 * time.Millisecond)
					}
				}
			}
			t.Run("user browses stills and returns to the original thumbnail with one Back"+suffix, func(t *testing.T) {
				// Given the user opens the second still from the movie detail.
				tt, press := fixture(t, "m-dune")
				press(gamepad.ActionDown, gamepad.ActionRight, gamepad.ActionConfirm)
				if !tt.HasExactText("2 / 2") {
					t.Fatal("second still did not open")
				}
				// When moving both ways, the preview follows the direction keys.
				for _, action := range []gamepad.Action{gamepad.ActionLeft, gamepad.ActionRight, gamepad.ActionLeft} {
					press(action)
					want := "1 / 2"
					if action == gamepad.ActionRight {
						want = "2 / 2"
					}
					if !tt.HasExactText(want) {
						t.Fatalf("expected still %s", want)
					}
				}
				// Then one Back closes the preview and restores its opener, even after the tooltip appears.
				press(gamepad.ActionBack)
				if tt.HasExactText("1 / 2") || !tt.Focused("Still 2") {
					t.Fatal("Back did not return to the original thumbnail")
				}
				assertReactiveClean(t, tt)
			})
			t.Run("user opens the offline edition menu and returns to the same movie"+suffix, func(t *testing.T) {
				// Given the user opens a movie with two editions from the library.
				tt, press := fixture(t, NavAllMedia)
				press(gamepad.ActionConfirm, gamepad.ActionRight, gamepad.ActionConfirm)
				if _, ok := tt.Find("Version Menu"); !ok {
					t.Fatal("edition picker did not open")
				}
				// When selecting the offline edition and opening More Actions.
				press(gamepad.ActionDown, gamepad.ActionDown, gamepad.ActionConfirm)
				if !tt.Focused("Version") {
					t.Fatal("edition picker did not restore its opener")
				}
				press(gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionConfirm)
				if !tt.Focused("View Offline Copy") {
					t.Fatal("the offline action should have immediate focus")
				}
				// Then the first Down reaches the second action, and Back leaves one layer at a time.
				press(gamepad.ActionDown)
				if !tt.Focused("Rematch") {
					t.Fatal("first Down did not reach Rematch")
				}
				press(gamepad.ActionBack)
				if !tt.Focused("More Actions") {
					t.Fatal("lost movie actions on Back")
				}
				press(gamepad.ActionBack)
				if !tt.Focused("Dune: Part Two") {
					t.Fatal("lost the original library position")
				}
				assertReactiveClean(t, tt)
			})
			t.Run("user browses seasons and returns from an episode"+suffix, func(t *testing.T) {
				// Given focus starts on the series play button.
				tt, press := fixture(t, "s-severance")
				// When choosing the next season and entering the episode row.
				press(gamepad.ActionDown, gamepad.ActionRight, gamepad.ActionConfirm, gamepad.ActionDown)
				if !tt.Focused("S02E01 Hello, Ms. Cobel") {
					t.Fatal("could not enter the second season")
				}
				// Then returning to season one restores access to both episodes.
				press(gamepad.ActionUp, gamepad.ActionLeft, gamepad.ActionConfirm, gamepad.ActionDown, gamepad.ActionRight)
				if !tt.Focused("S01E02 Half Loop") {
					t.Fatal("could not reach the next episode after changing seasons")
				}
				assertReactiveClean(t, tt)
			})
			t.Run("user searches, clears and changes episode presentation"+suffix, func(t *testing.T) {
				// Given a series with 120 episodes and one episode in progress.
				tt, press := fixture(t, "s-conan", 120)
				enterTVEpisodeToolbar(t, tt, press)
				// When typing an episode number, only matching results remain.
				tt.Type("115")
				tt.Advance(time.Second)
				if _, ok := tt.Find("Episode Tile S01E115"); !ok {
					t.Fatal("search did not find episode 115")
				}
				if _, ok := tt.Find("Episode Tile S01E58"); ok {
					t.Fatal("the current episode remained in filtered results")
				}
				if device == gamepad.DeviceKeyboard {
					press(gamepad.ActionLeft)
					requireTVEpisodeFocus(t, tt, "Detail Episode Search")
					press(gamepad.ActionBack)
				} else {
					press(gamepad.ActionRight)
					requireTVEpisodeFocus(t, tt, "Clear Episode Search")
					press(gamepad.ActionConfirm)
				}
				// Then the query clears, restoring focus and the current range.
				requireTVEpisodeFocus(t, tt, "Detail Episode Search")
				if _, ok := tt.Find("Episode Tile S01E58"); !ok {
					t.Fatal("clear did not restore the resume range")
				}
				press(gamepad.ActionRight)
				requireTVEpisodeFocus(t, tt, "Detail Episode Sort Order")
				press(gamepad.ActionConfirm)
				if _, ok := tt.Find("Episode Tile S01E120"); !ok {
					t.Fatal("reverse order did not show the final episode")
				}
				for _, mode := range []struct{ button, result string }{
					{"Episode View Number Grid", "Detail Episodes Number Grid"},
					{"Episode View Compact List", "Detail Episodes Compact List"},
					{"Episode View Cards", "Detail Episodes Card Grid"},
				} {
					press(gamepad.ActionRight)
					requireTVEpisodeFocus(t, tt, mode.button)
					press(gamepad.ActionConfirm)
					if _, ok := tt.Find(mode.result); !ok {
						t.Fatalf("view did not switch to %s", mode.result)
					}
				}
				assertReactiveClean(t, tt)
			})
			t.Run("user clears an empty episode search from the results"+suffix, func(t *testing.T) {
				// Given the search does not match any episodes.
				tt, press := fixture(t, "s-conan", 120)
				enterTVEpisodeToolbar(t, tt, press)
				tt.Type("999")
				tt.Advance(time.Second)
				// When the user clears the search from the empty state.
				press(gamepad.ActionDown)
				requireTVEpisodeFocus(t, tt, "Clear Episode Search Empty")
				press(gamepad.ActionConfirm)
				// Then the search field and previously watched range return.
				requireTVEpisodeFocus(t, tt, "Detail Episode Search")
				if _, ok := tt.Find("Episode Tile S01E58"); !ok {
					t.Fatal("missing the current range after clearing the empty state")
				}
				assertReactiveClean(t, tt)
			})
			t.Run("user closes and chooses a range in a long season"+suffix, func(t *testing.T) {
				// Given a season with 26 ranges and episode 58 in progress.
				tt, press := fixture(t, "s-conan", 1286)
				enterTVEpisodeToolbar(t, tt, press)
				press(gamepad.ActionDown)
				requireTVEpisodeFocus(t, tt, "Episode Range 51–100")
				for first := 101; first <= 1286; first += 50 {
					press(gamepad.ActionRight)
					requireTVEpisodeFocus(t, tt, fmt.Sprintf("Episode Range %d–%d", first, min(first+49, 1286)))
				}
				press(gamepad.ActionRight)
				requireTVEpisodeFocus(t, tt, "Detail Episode Range Select")
				// When backing out of the picker, the active range is preserved.
				press(gamepad.ActionConfirm)
				requireTVEpisodeFocus(t, tt, "51–100")
				press(gamepad.ActionBack)
				requireTVEpisodeFocus(t, tt, "Detail Episode Range Select")
				// Then selecting a different range restores the picker and changes the grid.
				press(gamepad.ActionConfirm, gamepad.ActionDown, gamepad.ActionConfirm)
				requireTVEpisodeFocus(t, tt, "Detail Episode Range Select")
				if _, ok := tt.Find("Episode Tile S01E101"); !ok {
					t.Fatal("selecting the next range did not show episode 101")
				}
				assertReactiveClean(t, tt)
			})
			t.Run("user locates the resume episode from another range"+suffix, func(t *testing.T) {
				// Given the user moves from the resume range to the last page.
				tt, press := fixture(t, "s-conan", 120)
				enterTVEpisodeToolbar(t, tt, press)
				press(gamepad.ActionDown, gamepad.ActionRight, gamepad.ActionConfirm)
				requireTVEpisodeFocus(t, tt, "Episode Range 101–120")
				// When locating the current episode, the disappearing button must hand off focus.
				press(gamepad.ActionRight)
				requireTVEpisodeFocus(t, tt, "Locate Current Episode")
				press(gamepad.ActionConfirm)
				// Then the resume episode is immediately playable.
				requireTVEpisodeFocus(t, tt, "S01E58 第58集")
				press(gamepad.ActionUp)
				requireTVEpisodeFocus(t, tt, "Episode Range 51–100")
				// Returning from the first range must keep the same resume target.
				press(gamepad.ActionLeft, gamepad.ActionConfirm)
				requireTVEpisodeFocus(t, tt, "Episode Range 1–50")
				press(gamepad.ActionRight, gamepad.ActionRight, gamepad.ActionRight)
				requireTVEpisodeFocus(t, tt, "Locate Current Episode")
				press(gamepad.ActionConfirm)
				requireTVEpisodeFocus(t, tt, "S01E58 第58集")
				assertReactiveClean(t, tt)
			})
			t.Run("user enters the final episode range at its first episode"+suffix, func(t *testing.T) {
				// Given the resume episode is in the middle range of a 120-episode season.
				tt, press := fixture(t, "s-conan", 120)
				enterTVEpisodeToolbar(t, tt, press)
				press(gamepad.ActionDown)
				if !tt.Focused("Episode Range 51–100") {
					t.Fatal("did not reach the selected episode range")
				}
				// When choosing the last range and stepping into its grid.
				press(gamepad.ActionRight, gamepad.ActionConfirm, gamepad.ActionDown)
				// Then focus starts on 101, independent of the horizontal position of the range tab.
				if !tt.Focused("S01E101 第101集") {
					t.Fatal("Down skipped the first episode of the range")
				}
				press(gamepad.ActionRight, gamepad.ActionUp)
				if !tt.Focused("Episode Range 101–120") {
					t.Fatal("Up lost the selected episode range")
				}
				assertReactiveClean(t, tt)
			})
		}
	}
}

var tvDetailKeys = map[gamepad.Action]ui.Key{
	gamepad.ActionLeft: ui.KeyLeft, gamepad.ActionRight: ui.KeyRight,
	gamepad.ActionUp: ui.KeyUp, gamepad.ActionDown: ui.KeyDown,
	gamepad.ActionConfirm: ui.KeyEnter, gamepad.ActionBack: ui.KeyEscape,
}

func enterTVEpisodeToolbar(t *testing.T, tt *ui.Tester, press func(...gamepad.Action)) {
	t.Helper()
	press(gamepad.ActionDown)
	requireTVEpisodeFocus(t, tt, "第 1 季")
	press(gamepad.ActionDown)
	requireTVEpisodeFocus(t, tt, "Detail Episode Search")
}

func requireTVEpisodeFocus(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	for _, el := range tt.AccessAll() {
		if el.Focused {
			if el.Name != want || el.Bounds.W <= 0 || el.Bounds.H <= 0 || el.Bounds.H+1 < el.UnclippedBounds.H || el.Bounds.W+1 < el.UnclippedBounds.W {
				t.Fatalf("want visible focus on %q, got %q at %+v of %+v", want, el.Name, el.Bounds, el.UnclippedBounds)
			}
			if hints, ok := tt.Find("Input Glyph Legend Bar"); ok && !el.Bounds.Intersect(hints).Empty() {
				t.Fatalf("%q at %v is behind the controller hints at %v", want, el.Bounds, hints)
			}
			return
		}
	}
	t.Fatalf("lost focus before %q", want)
}
