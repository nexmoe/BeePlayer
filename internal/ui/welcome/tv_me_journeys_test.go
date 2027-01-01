// Surface: MyGo library search, Recents, Favorites and Downloads in Big Screen mode.
package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func tvJourney(t *testing.T, w *WelcomeWindow, tt *ui.Tester) func(ui.Key, string) {
	t.Helper()
	return func(key ui.Key, want string) {
		t.Helper()
		tt.Key(0, key)
		tt.Advance(300 * time.Millisecond)
		if want != "" && !tt.Focused(want) {
			t.Fatalf("after %v wanted %q, focused %q, texts %v", key, want, w.tvFocused(w.tvScope()).key, tt.Texts())
		}
	}
}

func TestTVMeJourneys(t *testing.T) {
	for _, width := range []float32{1280, 3840} {
		t.Run(fmt.Sprintf("user filters recents, opens favorites and returns to a download at %.0fp", width*9/16), func(t *testing.T) {
			// Given the user starts on Recents with local files and one stream.
			w, tt := tvTabWindow(t, NavMe)
			tt.Resize(width, width*9/16)
			tt.Advance(time.Second)
			if err := tt.Focus("Recents"); err != nil {
				t.Fatal(err)
			}
			press := tvJourney(t, w, tt)
			// When the header selector is opened and switched to Network.
			press(ui.KeyRight, "Favorites")
			press(ui.KeyRight, "Downloads")
			press(ui.KeyRight, "Recents Filter")
			press(ui.KeyEnter, "All")
			press(ui.KeyDown, "Local")
			press(ui.KeyDown, "Network")
			press(ui.KeyEnter, "Recents Filter")
			if tt.HasExactText("LocalClip.mp4") {
				t.Fatal("network filter included local history")
			}
			press(ui.KeyDown, "Demo Live Stream")
			press(ui.KeyUp, "Recents")
			press(ui.KeyRight, "Favorites")
			press(ui.KeyEnter, "Favorites")
			press(ui.KeyDown, "Severance")
			press(ui.KeyEnter, "")
			if w.detailID.Peek() != "s-severance" {
				t.Fatal("favorite did not open its detail")
			}
			press(ui.KeyEscape, "Severance")
			press(ui.KeyUp, "Favorites")
			press(ui.KeyRight, "Downloads")
			press(ui.KeyEnter, "Downloads")
			press(ui.KeyDown, "Dune: Part Two")
			press(ui.KeyDown, "Play Severance S01E01")
			press(ui.KeyDown, "Broken Stream")
			// Then switching away and returning takes the user back to the same task.
			press(ui.KeyPageUp, "Favorites")
			press(ui.KeyDown, "Severance")
			press(ui.KeyPageDown, "Downloads")
			press(ui.KeyDown, "Broken Stream")
			e := w.tvFocused(w.tvScope())
			if r := e.Shown(); r.H < 40 || r.H < e.Bounds().H*.95 {
				t.Fatalf("task clipped or missing: %+v", r)
			}
			assertReactiveClean(t, tt)
		})
		t.Run(fmt.Sprintf("user can cancel clearing recents and confirm only once at %.0fp", width*9/16), func(t *testing.T) {
			// Given a populated history page.
			w, tt := tvTabWindow(t, NavMe)
			tt.Resize(width, width*9/16)
			tt.Advance(time.Second)
			if err := tt.Focus("Recents Filter"); err != nil {
				t.Fatal(err)
			}
			press := tvJourney(t, w, tt)
			// When opening the destructive action and cancelling.
			press(ui.KeyRight, "Clear History")
			press(ui.KeyEnter, "Cancel")
			press(ui.KeyEscape, "Clear History")
			if !tt.HasExactText("LocalClip.mp4") {
				t.Fatal("cancelling removed history")
			}
			// Then deliberately choosing Clear restores a usable tab.
			press(ui.KeyEnter, "Cancel")
			press(ui.KeyDown, "Clear History")
			press(ui.KeyEnter, "Recents")
			if tt.HasExactText("LocalClip.mp4") {
				t.Fatal("clearing did not remove history")
			}
			press(ui.KeyRight, "Favorites")
			assertReactiveClean(t, tt)
		})
		t.Run(fmt.Sprintf("user can pause a task from the card menu and remove failed downloads at %.0fp", width*9/16), func(t *testing.T) {
			// Given the Downloads page with a running, finished and failed task.
			w, tt := tvTabWindow(t, NavMe)
			tt.Resize(width, width*9/16)
			tt.Advance(time.Second)
			if err := tt.Focus("Downloads"); err != nil {
				t.Fatal(err)
			}
			press := tvJourney(t, w, tt)
			press(ui.KeyEnter, "Downloads")
			press(ui.KeyDown, "Dune: Part Two")
			// When the user pauses the running task with the controller.
			pad := func(action gamepad.Action, want string) {
				t.Helper()
				if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceSwitch, Action: action, Pressed: true}) {
					t.Fatalf("unhandled controller action %v", action)
				}
				tt.Advance(300 * time.Millisecond)
				if !tt.Focused(want) {
					t.Fatalf("wanted %q, focused %q, texts %v", want, w.tvFocused(w.tvScope()).key, tt.Texts())
				}
			}
			pad(gamepad.ActionRight, "More Actions Dune: Part Two")
			pad(gamepad.ActionConfirm, "Pause")
			w.RefreshProgress()
			tt.Advance(300 * time.Millisecond)
			if !tt.Focused("Pause") {
				t.Fatal("progress refresh closed the task menu")
			}
			pad(gamepad.ActionConfirm, "More Actions Dune: Part Two")
			if w.deps.Downloads.ListTasks()[0].State != DownloadPaused {
				t.Fatal("task not paused")
			}
			pad(gamepad.ActionMenu, "Resume")
			pad(gamepad.ActionBack, "More Actions Dune: Part Two")
			// Then the toolbar can remove only failed tasks, preserving the others.
			press(ui.KeyUp, "Downloads")
			press(ui.KeyRight, "Downloads Storage Summary")
			press(ui.KeyRight, "Clear Failed")
			press(ui.KeyEnter, "Cancel")
			press(ui.KeyDown, "Clear Failed")
			press(ui.KeyEnter, "Downloads")
			if len(w.deps.Downloads.ListTasks()) != 2 || tt.HasExactText("Broken Stream") {
				t.Fatal("failed download was not cleared in isolation")
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestTVLibrarySearchJourney(t *testing.T) {
	for _, width := range []float32{1280, 3840} {
		t.Run(fmt.Sprintf("user clears an empty rating filter and keeps the local query at %.0fp", width*9/16), func(t *testing.T) {
			// Given a matching movie from the local library.
			w, tt := tvTabWindow(t, NavAllMedia)
			tt.Resize(width, width*9/16)
			tt.Advance(time.Second)
			if err := tt.Focus("Search Welcome"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Type("Dune")
			tt.Advance(time.Second)
			if !tt.HasExactText("Dune: Part Two") || tt.HasExactText("Severance") {
				t.Fatalf("unexpected results %v", tt.Texts())
			}
			press := tvJourney(t, w, tt)
			press(ui.KeyDown, "Library Filter")
			// When a high score excludes all titles, Back closes just the filters.
			press(ui.KeyEnter, "Decade All")
			press(ui.KeyDown, "Year All")
			press(ui.KeyDown, "Rating All")
			press(ui.KeyRight, "9+")
			press(ui.KeyEnter, "9+")
			if !tt.HasExactText("No titles match this filter") {
				t.Fatalf("missing empty filter state: %v", tt.Texts())
			}
			press(ui.KeyEscape, "Library Filter")
			press(ui.KeyRight, "Reset Filter")
			press(ui.KeyEnter, "Library Filter")
			// Then Reset restores matching media, and sorting leaves focus on its trigger.
			if w.searchQuery.Peek() != "Dune" || !tt.HasExactText("Dune: Part Two") {
				t.Fatal("reset lost the search")
			}
			press(ui.KeyRight, "Sort Library")
			press(ui.KeyEnter, "Relevance")
			press(ui.KeyDown, "Recently Added")
			press(ui.KeyEnter, "Sort Library")
			press(ui.KeyDown, "Dune: Part Two")
			press(ui.KeyUp, "Library Filter")
			assertReactiveClean(t, tt)
		})
	}
}

func TestTVMeDuplicateTitles(t *testing.T) {
	t.Run("user moves between two downloads with the same title", func(t *testing.T) {
		// Given two distinct tasks with identical movie titles.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		_, _, _, _, dl := makeFullFixture(t)
		dl.tasks = []DownloadTaskView{{ID: "one", Title: "Duplicate", State: DownloadActive}, {ID: "two", Title: "Duplicate", State: DownloadActive}}
		w := New(WelcomeDeps{Downloads: dl})
		t.Cleanup(w.Close)
		w.SelectNav(NavDownloads)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		if err := tt.Focus("Downloads"); err != nil {
			t.Fatal(err)
		}
		// When pressing down into the first card and activating it.
		press := tvJourney(t, w, tt)
		press(ui.KeyDown, "Duplicate")
		press(ui.KeyEnter, "Duplicate")
		// Then the first alone is paused, and both cards remain addressable.
		if tasks := dl.ListTasks(); tasks[0].State != DownloadPaused || tasks[1].State != DownloadActive {
			t.Fatalf("paused wrong task: %v", tasks)
		}
		press(ui.KeyRight, "More Actions Duplicate")
		press(ui.KeyRight, "Duplicate")
		press(ui.KeyEnter, "Duplicate")
		if dl.ListTasks()[1].State != DownloadPaused {
			t.Fatal("second task was unreachable")
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVMeCardActions(t *testing.T) {
	t.Run("user can remove a last favorite with a long press then navigate the empty tab", func(t *testing.T) {
		// Given one favorite is focused.
		w, tt := tvTabWindow(t, NavMe)
		if err := tt.Focus("Favorites"); err != nil {
			t.Fatal(err)
		}
		press := tvJourney(t, w, tt)
		press(ui.KeyEnter, "Favorites")
		press(ui.KeyDown, "Severance")
		// When a long press opens its menu without entering the details.
		if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: gamepad.ActionConfirm, Pressed: true, LongPress: true}) {
			t.Fatal("remote long OK was ignored")
		}
		tt.Advance(time.Second)
		if !tt.Focused("Cancel") || w.detailID.Peek() != "" {
			t.Fatal("long press opened details or preselected removal")
		}
		press(ui.KeyDown, "Remove from favorites")
		press(ui.KeyEnter, "Favorites")
		// Then clearing the last item leaves the selected tab reachable.
		if _, ok := tt.Find("Me Favorites Empty Card"); !ok {
			t.Fatal("removed favorite still visible")
		}
		press(ui.KeyRight, "Downloads")
		assertReactiveClean(t, tt)
	})
	t.Run("user can switch between controller actions and the original desktop shortcuts in place", func(t *testing.T) {
		// Given a card in the desktop recents grid.
		resetBigScreenPlatform(t)
		cfg, hist, lib, _, dl := makeFullFixture(t)
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Downloads: dl})
		t.Cleanup(w.Close)
		w.SelectNav(NavMe)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		// When changing the layout twice without reopening the page.
		for _, tv := range []bool{false, true, false} {
			platform.SetBigScreenMode(tv)
			tt.Advance(time.Second)
			_, more := tt.Find("More Actions LocalClip.mp4")
			_, reveal := tt.Find("Reveal in File Manager LocalClip.mp4")
			// Then the action menu replaces the desktop hover actions only in TV mode.
			if more != tv || reveal == tv {
				t.Fatalf("wrong action set in TV=%v: more=%v reveal=%v", tv, more, reveal)
			}
			if tv {
				if err := tt.Focus("Clear History"); err != nil {
					t.Fatal(err)
				}
				press := tvJourney(t, w, tt)
				press(ui.KeyEnter, "Cancel")
				press(ui.KeyEscape, "Clear History")
			}
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVLocalSearch(t *testing.T) {
	t.Run("user can reach a local history match with the remote", func(t *testing.T) {
		// Given a history item with no matching library poster.
		w, tt := tvTabWindow(t, NavAllMedia)
		if err := tt.Focus("Search Welcome"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Type("LocalClip")
		tt.Advance(time.Second)
		// When moving directly from the search field into results and back.
		press := tvJourney(t, w, tt)
		press(ui.KeyDown, "LocalClip.mp4")
		press(ui.KeyRight, "More Actions LocalClip.mp4")
		press(ui.KeyEnter, "Reveal in File Manager")
		press(ui.KeyEscape, "More Actions LocalClip.mp4")
		press(ui.KeyUp, "All Media")
		// Then the query is retained until Back.
		if w.searchQuery.Peek() != "LocalClip" {
			t.Fatal("query lost")
		}
		press(ui.KeyEscape, "All Media")
		if w.searchQuery.Peek() != "" {
			t.Fatal("Back did not clear search")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user can reset a filter from the empty result then switch categories", func(t *testing.T) {
		// Given a score that excludes every media item.
		w, tt := tvTabWindow(t, NavAllMedia)
		if err := tt.Focus("Library Filter"); err != nil {
			t.Fatal(err)
		}
		press := tvJourney(t, w, tt)
		press(ui.KeyEnter, "Decade All")
		press(ui.KeyDown, "Year All")
		press(ui.KeyDown, "Rating All")
		press(ui.KeyRight, "9+")
		press(ui.KeyEnter, "9+")
		if !tt.HasExactText("No titles match this filter") {
			t.Fatal("missing empty message")
		}
		// When using the empty panel's action.
		press(ui.KeyDown, "Reset Filter")
		press(ui.KeyEnter, "Library Filter")
		if !tt.HasExactText("Dune: Part Two") {
			t.Fatal("reset did not restore titles")
		}
		// Then selecting another category collapses filters and Back still works.
		press(ui.KeyEnter, "Decade All")
		press(ui.KeyPageDown, "Movies")
		if _, ok := tt.Find("Library Filter Panel"); ok {
			t.Fatal("open filter state leaked to Movies")
		}
		press(ui.KeyPageUp, "All Media")
		press(ui.KeyDown, "Library Filter")
		assertReactiveClean(t, tt)
	})
}
