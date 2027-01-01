package studio

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
)

// Surface: user-visible desktop shell, dialog, and popup rendering.
func TestAppearanceShell(t *testing.T) {
	t.Run("user sees one skin in the sidebar, card, and dialog while destructive confirmations remain legible", func(t *testing.T) {
		// Given a desktop with native navigation and a plugin skin that would hide destructive controls.
		sc := DarkColors
		a, err := appearance.Parse(map[string]string{
			"sidebar.background": "#215a6b", "sidebar.padding": "16", "card.background": "#35afcb", "card.padding": "19", "card.radius": "0",
			"dialog.background": "#001122", "dialog.padding": "28", "dialog.radius": "0", "dialog.foreground": "#efefef", "motionScale": "0",
			"button.background": "#001122", "button.foreground": "#001122", "density": "comfortable", "fontSizeScale": "1.1", "fontWeight": "medium",
		})
		if err != nil {
			t.Fatal(err)
		}
		sc.Appearance = a
		colors := func() Colors { return sc }
		open := ui.NewSignal(false)
		remove := ui.NewSignal(false)
		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				SidebarContainer(nil, colors, SidebarOptions{Label: "Navigation"}, func() {
					SidebarNavRow(NavRowOptions{Title: "Movies"}, colors)
				})
				StudioCard("Library", colors, s.Padding(6), func() {
					ui.Text("Recently Added")
				})
			})
			ModalDialog(open, colors, DialogOptions{Label: "Track Details", Title: "Audio", Body: func() { ui.Text("German") }})
			ConfirmDialog(remove, colors, ConfirmDialogOptions{Label: "Delete", Title: "Remove from Library", Danger: true, ConfirmLabel: "Remove"})
		}, 960, 640)
		defer tt.Close()
		tt.Frame()
		rect := func(name string) ui.Rect {
			r, ok := tt.Find(name)
			if !ok {
				t.Fatalf("missing %q", name)
			}
			return r
		}
		// When the user browses the library and opens its details.
		if r := rect("Movies"); r.H <= 33 {
			t.Errorf("comfortable navigation row height = %g", r.H)
		}
		if c := tt.Image().RGBAAt(10, 380); c.G != 0x5a {
			t.Errorf("navigation paint %v", c)
		}
		r := rect("Library")
		if c := tt.Image().RGBAAt(int(r.X+3), int(r.Y+3)); c.G != 0xaf || rect("Recently Added").X-r.X < 19 {
			t.Errorf("square card and inset: card=%v, text=%v, corner=%v", r, rect("Recently Added"), c)
		}
		open.Set(true)
		tt.Advance(time.Second)
		// Then colors, spacing, rounding and dismissal respond to the skin.
		r = rect("Track Details")
		if c := tt.Image().RGBAAt(int(r.X+3), int(r.Y+3)); c.R != 0 || c.G != 17 || c.B != 34 || rect("German").X-r.X != 28 {
			t.Errorf("dialog=%v, body=%v, paint=%v", r, rect("German"), c)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if _, ok := tt.Find("Track Details"); ok {
			t.Fatal("details should close on Escape")
		}
		remove.Set(true)
		tt.Advance(time.Second)
		r = rect("Delete")
		if c := tt.Image().RGBAAt(int(r.X+r.W/2), int(r.Y+8)); c.R != 28 || c.G != 28 || c.B != 30 {
			t.Errorf("unsafe skin on destructive confirmation: %v", c)
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if _, ok := tt.Find("Remove"); ok {
			t.Fatal("destructive dialog stayed visible")
		}
	})
}
