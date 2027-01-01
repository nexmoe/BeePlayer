// Surface: TV sidebar selection and keyboard focus.
package welcome

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestTVSidebarSelection(t *testing.T) {
	for name, sc := range map[string]studio.Colors{"light": studio.LightColors, "dark": studio.DarkColors} {
		t.Run("user sees the same selected page while moving focus in "+name+" mode", func(t *testing.T) {
			// Given the same background in both layouts, compare the rendered
			// selection away from the lettering, glyph and rounded corners.
			resetBigScreenPlatform(t)
			render := func(tv bool) *ui.Tester {
				platform.SetBigScreenMode(tv)
				w := New(WelcomeDeps{})
				t.Cleanup(w.Close)
				tt := ui.NewTester(func() {
					tk := studio.ResolveLayoutTokens(tv, 1280)
					ui.Column().OnKey(w.tvKey).Style(s.Background(sc.Canvas), s.Height(s.Fill), s.Dynamic(func() s.Attr {
						if w.tvRail.Get() != "" {
							return s.Width(tvDrawerWidth)
						}
						return s.Width(tk.Rail.Width)
					})).Children(func() {
						items := w.buildPrimaryRailEntries(func() studio.Colors { return sc })
						w.renderRailNavGroup("primary", items, func() railPalette { return resolveRailPalette(sc) }, tk, tk.Rail.Width)
					})
				}, 400, 500)
				t.Cleanup(tt.Close)
				tt.Advance(time.Second)
				return tt
			}
			sample := func(tt *ui.Tester, label string, inset int) color.RGBA {
				t.Helper()
				r := findUnclipped(t, tt, label)
				return tt.Image().RGBAAt(int(r.X)+inset, int(r.Y+r.H/2))
			}
			const selected = "Home"
			want := sample(render(false), selected, 8)
			tv := render(true)
			if got := sample(tv, selected, 8); got != want {
				t.Fatalf("TV selection %v differs from desktop %v", got, want)
			}

			// When the user enters the drawer, the active page has a focus ring.
			tv.Key(0, ui.KeyTab)
			tv.Advance(time.Second)
			if !tv.Focused("Home") {
				t.Fatal("expected focus on the active Home page")
			}
			if got := sample(tv, selected, 8); got != want {
				t.Fatalf("focusing Home changed its selection fill from %v to %v", want, got)
			}
			if sample(tv, selected, 1) == want {
				t.Fatal("the focused Home selection has no visible rim")
			}
			// Then moving focus to Library leaves Home visibly selected.
			tv.Key(0, ui.KeyDown)
			tv.Advance(time.Second)
			if !tv.Focused("Library") {
				t.Fatal("expected Down to focus Library")
			}
			if got := sample(tv, selected, 8); got != want {
				t.Fatalf("moving focus changed the active page fill from %v to %v", want, got)
			}
			if sample(tv, "Library", 1) == sample(tv, "Library", 8) || sample(tv, selected, 1) != want {
				t.Fatal("the focus ring did not follow focus from Home to Library")
			}
			assertReactiveClean(t, tv)
		})
	}
}
