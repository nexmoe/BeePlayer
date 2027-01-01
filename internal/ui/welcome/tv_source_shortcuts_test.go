// Surface: contextual TV prompts and source-specific controller shortcuts.
package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestTVSourceShortcuts(t *testing.T) {
	t.Run("user opens the current source menu from a folder with the remote", func(t *testing.T) {
		// Given a source selected with a controller.
		w, tt := tvTabWindow(t, NavSources)
		w.enterTVContent()
		press := func(a gamepad.Action) {
			t.Helper()
			if !w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: a, Pressed: true}) {
				t.Fatalf("action %v unhandled on %q", a, w.tvFocused(w.tvScope()).key)
			}
			tt.Advance(time.Second)
		}
		press(gamepad.ActionUp)
		press(gamepad.ActionDown)
		hold := i18n.T("tv.hold") + " · " + i18n.T("tv.more")
		if !tt.Focused("Cloudflare R2") || !tt.HasExactText(hold) {
			t.Fatal("the connected source should show the remote's long-press shortcut")
		}
		// When Menu is pressed while browsing a folder it operates on this source.
		press(gamepad.ActionConfirm)
		if !tt.Focused("Cinema") {
			t.Fatal("did not enter the source")
		}
		press(gamepad.ActionMenu)
		if !tt.Focused("Edit") || w.activeTVMenu() == nil {
			t.Fatal("expected source actions")
		}
		// Then Back dismisses the menu without leaving the source or triggering an edit.
		press(gamepad.ActionBack)
		if !tt.Focused("Source Actions") || w.CurrentNav() != SourceNavID("src-r2") {
			t.Fatal("did not return to source tools")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if !tt.Focused("Cloudflare R2") {
			t.Fatal("Back lost the original source")
		}
		assertReactiveClean(t, tt)
	})
}
