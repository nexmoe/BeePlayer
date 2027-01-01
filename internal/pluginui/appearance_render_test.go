package pluginui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// Surface: native Studio and Cinema views backed by a live plugin theme.
func TestAppearanceNativeRendering(t *testing.T) {
	t.Run("user changes a skin and restores native and plugin controls without losing focus", func(t *testing.T) {
		// Given a plugin button and native controls on a live desktop surface.
		tm := NewThemeManager()
		rev := ui.NewSignal(0)
		defer tm.Subscribe(func() { rev.Update(func(i int) int { return i + 1 }) })()
		sc := func() studio.Colors {
			_ = rev.Get()
			return tm.ResolveStudioColors(config.ThemeDark, true)
		}
		pal := func() theme.Palette {
			_ = rev.Get()
			return tm.ResolveCinemaPalette(config.ThemeDark, true)
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Padding(24), s.Gap(12), s.Align(s.Start)).Children(func() {
				studio.Button("Play", studio.ButtonSecondary, sc, nil)
				studio.TextInput(nil, sc).Label("Query").Style(s.Width(240))
				RenderSDUINode("io.example.controls", "cinema", &SDUINode{
					Type: "button", Props: map[string]any{"label": "Cinema", "icon": "play"},
				}, RenderContext{VisualStyle: SurfaceStyleCinema, CinemaPalette: pal})
				RenderSDUINode("io.example.controls", "library", &SDUINode{
					Type: "posterCard", Props: map[string]any{"title": "Movie"},
				}, RenderContext{StudioColors: sc})
			})
		}, 500, 620)
		defer tt.Close()
		tt.Frame()
		rect := func(label string) ui.Rect {
			t.Helper()
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("missing %s", label)
			}
			return r
		}
		regular, input, cinema, poster := rect("Play"), rect("Query"), rect("Cinema"), rect("Movie")
		if err := tt.Focus("Query"); err != nil {
			t.Fatal(err)
		}
		// When the user picks a high-density skin with square controls and padded posters.
		_, err := tm.PatchTokens("io.example.skin", map[string]string{
			"density": "compact", "button.background": "#2468ac", "button.radius": "0", "button.padding": "24",
			"input.background": "#345678", "poster.background": "#11cc55", "poster.padding": "10", "motionScale": "0",
			"iconStyle": "filled", "iconScale": "1.1",
		})
		if err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		// Then both surfaces and the input resize, the movie has a green frame, and focus survives.
		if r := rect("Play"); r.H >= regular.H || r.W < regular.W+14 {
			t.Errorf("native control %v → %v", regular, r)
		}
		if r := rect("Query"); r.H >= input.H || !tt.Focused("Query") {
			t.Errorf("active input %v → %v, focused %t", input, r, tt.Focused("Query"))
		}
		if r := rect("Cinema"); r.H >= cinema.H || r.W <= cinema.W {
			t.Errorf("Cinema control %v → %v", cinema, r)
		}
		im := tt.Image()
		for _, name := range []string{"Play", "Cinema"} {
			r := rect(name)
			c := im.RGBAAt(int(r.X+3), int(r.Y+3))
			if c.R != 0x24 || c.G != 0x68 || c.B != 0xac {
				t.Errorf("%s square button color %v", name, c)
			}
		}
		r := rect("Movie")
		c := im.RGBAAt(int(r.X+r.W/2), int(r.Y+55))
		if r.H < poster.H+19 || c.G != 0xcc {
			t.Errorf("movie %v → %v, color %v", poster, r, c)
		}
		tm.UnregisterPlugin("io.example.skin")
		tt.Advance(time.Second)
		if rect("Play") != regular || rect("Cinema") != cinema || rect("Query") != input || rect("Movie") != poster || !tt.Focused("Query") {
			t.Fatal("unloading the skin must restore the original geometry without replacing the active input")
		}
	})
}
