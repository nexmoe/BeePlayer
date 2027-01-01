package welcome

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Surface: the native welcome window with an actual plugin page and slot registry.
func pluginLayoutWindow(t *testing.T, themes *pluginui.ThemeManager, width float32, pages int) *ui.Tester {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	slots := pluginui.NewSlotRegistry()
	store := pluginui.NewSDUISurfaceStore()
	store.SetBatchInterval(0)
	for _, id := range []string{"films", "concerts"} {
		if err := slots.RegisterMutation(pluginui.SlotMutation{
			PluginID: "org.example.guide", ID: id, SlotID: pluginui.SlotWelcomeHomeSections,
			Kind: pluginui.MutationInsert, Placement: pluginui.Placement{Position: "first"},
			Surface: pluginui.SurfaceSpec{Title: id, Mode: pluginui.SurfaceModeSDUI, SurfaceID: id},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= pages; i++ {
		id := fmt.Sprintf("guide-%d", i)
		label := fmt.Sprintf("Guide %d", i)
		if err := slots.RegisterMutation(pluginui.SlotMutation{
			PluginID: "org.example.guide", ID: id, SlotID: pluginui.SlotWelcomeSidebarNav,
			Kind:    pluginui.MutationInsert,
			Surface: pluginui.SurfaceSpec{Title: label, Mode: pluginui.SurfaceModeSDUI, Route: id, SurfaceID: id},
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.Render("org.example.guide", id, &pluginui.SDUINode{
			Type: "text", Props: map[string]any{"text": label + " schedule"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	w := New(WelcomeDeps{Config: cfg, PluginThemes: themes, PluginSlots: slots, PluginSDUI: store})
	tt := ui.NewTester(w.View(), width, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt
}

func TestPluginLayoutNavigation(t *testing.T) {
	t.Run("user can change rail edge, page padding and shelf spacing live in one window", func(t *testing.T) {
		// Given two windows with independent plugin preferences.
		themes := pluginui.NewThemeManager()
		tt := pluginLayoutWindow(t, themes, 1080, 1)
		other := pluginLayoutWindow(t, pluginui.NewThemeManager(), 1080, 0)
		// When one user applies a custom desktop layout.
		if err := themes.SetLayout("org.example.guide", pluginui.Layout{
			Navigation: "right", RailWidth: 112, PagePadding: 36, ShelfGap: 14,
		}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		other.Frame()
		// Then the header and shelves align with the rail, and the other window stays unchanged.
		rail := findUnclipped(t, tt, "Welcome Sidebar Rail")
		assertDIPNear(t, "right rail starts", rail.X, 968, 1)
		assertDIPNear(t, "right rail width", rail.W, 112, 1)
		assertDIPNear(t, "header margin", findUnclipped(t, tt, "BeePlayer Brand Lettering").X, 36, 1)
		a := findUnclipped(t, tt, "Plugin Home Section films")
		b := findUnclipped(t, tt, "Plugin Home Section concerts")
		if a.Y > b.Y {
			a, b = b, a
		}
		assertDIPNear(t, "first shelf starts", a.X, 36, 1)
		assertDIPNear(t, "shelf right edge", a.X+a.W, 932, 1)
		assertDIPNear(t, "shelf gap", b.Y-a.Y-a.H, 14, 1)
		assertDIPNear(t, "second window rail starts", findUnclipped(t, other, "Welcome Sidebar Rail").X, 0, 1)
		if err := tt.Click("Guide 1"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		page := findUnclipped(t, tt, "Plugin Page guide-1")
		assertDIPNear(t, "page avoids rail", page.X+page.W, 968, 1)
		if err := themes.SetLayout("org.example.guide", pluginui.Layout{Navigation: "left", RailWidth: 64}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		assertDIPNear(t, "new left edge", findUnclipped(t, tt, "Plugin Page guide-1").X, 64, 1)
		themes.ClearLayout("org.example.guide")
		tt.Frame()
		assertDIPNear(t, "restored native margin", findUnclipped(t, tt, "Plugin Page guide-1").X, 80, 1)
		assertReactiveClean(t, tt)
	})

	t.Run("user can dock the desktop navigation below the page without switching to mobile controls", func(t *testing.T) {
		// Given a desktop plugin route and a layout that moves the navigation.
		themes := pluginui.NewThemeManager()
		tt := pluginLayoutWindow(t, themes, 1080, 1)
		// When the user selects the bottom navigation.
		if err := themes.SetLayout("org.example.guide", pluginui.Layout{
			Navigation: "bottom", RailWidth: 108, PagePadding: 40,
		}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the dock keeps the desktop actions and the page fills the space above it.
		if _, ok := tt.Find("Welcome Sidebar Rail"); ok {
			t.Fatal("unexpected sidebar behind bottom dock")
		}
		bar := findUnclipped(t, tt, "Welcome Bottom Nav")
		assertDIPNear(t, "dock lower edge", bar.Y+bar.H, 800, 1)
		assertDIPNear(t, "desktop header margin", findUnclipped(t, tt, "BeePlayer Brand Lettering").X, 40, 1)
		findUnclipped(t, tt, "Bottom Nav Icon bigscreen")
		if err := tt.Click("Guide 1"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		page := findUnclipped(t, tt, "Plugin Page guide-1")
		assertDIPNear(t, "page spans window", page.W, 1080, 1)
		assertDIPNear(t, "page bottom", page.Y+page.H, bar.Y, 1)
		themes.SetOverridesEnabled(false)
		tt.Frame()
		if !tt.HasText("Guide 1 schedule") {
			t.Fatal("disabling layout closed current plugin page")
		}
		assertDIPNear(t, "default left rail", findUnclipped(t, tt, "Welcome Sidebar Rail").X, 0, 1)
		assertReactiveClean(t, tt)
	})

	t.Run("user retains native navigation on small windows, foldable displays and TV", func(t *testing.T) {
		// Given a plugin requesting an extra narrow right rail on desktop.
		themes := pluginui.NewThemeManager()
		if err := themes.SetLayout("org.example.guide", pluginui.Layout{Navigation: "right", RailWidth: 64}); err != nil {
			t.Fatal(err)
		}
		// When the user opens a compact view, unfolds the display, then enters TV mode.
		tt := pluginLayoutWindow(t, themes, 360, 1)
		// Then each mode keeps its own safe placement and dimensions.
		findUnclipped(t, tt, "Welcome Bottom Nav")
		tt.Resize(951, 669)
		tt.SetReserved(ui.Reserved{VerticalBar: ui.SideLeft})
		tt.Frame()
		rail := findUnclipped(t, tt, "Welcome Sidebar Rail")
		assertDIPNear(t, "foldable left edge", rail.X, 0, 1)
		assertDIPNear(t, "foldable width", rail.W, 76, 1)
		tt.SetReserved(ui.Reserved{})
		tt.Resize(1920, 1080)
		wasTV := platform.IsBigScreen()
		t.Cleanup(func() { platform.SetBigScreenMode(wasTV) })
		platform.SetBigScreenMode(true)
		tt.Frame()
		rail = findUnclipped(t, tt, "Welcome Sidebar Rail")
		assertDIPNear(t, "TV left edge", rail.X, 0, 1)
		if rail.W < 100 {
			t.Fatalf("TV navigation unexpectedly shrank: %+v", rail)
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user can open excess plugin destinations without losing the settings shortcut", func(t *testing.T) {
		// Given a compact window with more destinations than fit the dock.
		tt := pluginLayoutWindow(t, pluginui.NewThemeManager(), 360, 11)
		// When the user opens the overflow menu and picks its last plugin.
		if err := tt.Click("More"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("Guide 11"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the selected route opens and the persistent settings button still fits.
		if !tt.HasText("Guide 11 schedule") {
			t.Fatal("overflow plugin route did not open")
		}
		button := findButtonUnclipped(t, tt, "Settings")
		if button.X+button.W > 360 || button.W < 44 {
			t.Fatalf("settings button outside dock or too small: %+v", button)
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user keeps their plugin page and access to settings when narrowing the window", func(t *testing.T) {
		// Given a player with a plugin page in the sidebar.
		tt := pluginLayoutWindow(t, pluginui.NewThemeManager(), 1080, 1)
		if _, ok := tt.Find("Guide 1"); !ok {
			t.Fatal("missing desktop plugin route")
		}
		// When the user shrinks the player to its minimum width.
		tt.Resize(360, 800)
		tt.Frame()
		// Then the plugin route and settings are both reachable from the dock.
		if err := tt.Click("Guide 1"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText("Guide 1 schedule") {
			t.Fatal("plugin page missing after resize")
		}
		if err := tt.Click("Settings"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.Find("Welcome Settings Page"); !ok {
			t.Fatal("cannot return to settings")
		}
		assertReactiveClean(t, tt)
	})
}

func TestPluginDesktopAppearance(t *testing.T) {
	t.Run("user sees live changes to sidebar color, icon size, heading size and library tab density", func(t *testing.T) {
		// Given an unskinned window.
		themes := pluginui.NewThemeManager()
		tt := pluginLayoutWindow(t, themes, 1080, 1)
		initial := findUnclipped(t, tt, "Section Title films")
		icon := findUnclipped(t, tt, "Sidebar Icon home")
		// When a plugin customizes navigation and text metrics.
		if _, err := themes.PatchTokens("org.example.look", map[string]string{
			"sidebar.background": "#132a53", "iconScale": "1.25", "fontSizeScale": "1.3",
			"spacingScale": "1.25", "motionScale": "0", "density": "comfortable", "sidebar.padding": "10",
		}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the native controls visibly change, and revert when the plugin unloads.
		assertDIPNear(t, "enlarged icon", findUnclipped(t, tt, "Sidebar Icon home").W, icon.W*1.25, 1)
		if h := findUnclipped(t, tt, "Section Title films").H; h <= initial.H*1.1 {
			t.Fatalf("header did not grow: %.1f -> %.1f", initial.H, h)
		}
		if c := tt.Image().RGBAAt(6, 320); c.R != 0x13 || c.G != 0x2a || c.B != 0x53 {
			t.Fatalf("unexpected sidebar color: %+v", c)
		}
		if err := tt.Click("Library"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tabs := findUnclipped(t, tt, "Library Category Tabs")
		themes.UnregisterPlugin("org.example.look")
		tt.Frame()
		assertDIPNear(t, "restored icon", findUnclipped(t, tt, "Sidebar Icon home").W, icon.W, 1)
		assertDIPNear(t, "comfortable tabs", tabs.H, findUnclipped(t, tt, "Library Category Tabs").H*1.15, 1)
		assertReactiveClean(t, tt)
	})

	t.Run("user sees custom poster padding and color on a native movie tile", func(t *testing.T) {
		// Given a poster component override.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		themes := pluginui.NewThemeManager()
		if _, err := themes.PatchTokens("org.example.look", map[string]string{
			"poster.padding": "8", "poster.background": "#324671", "poster.radius": "4",
		}); err != nil {
			t.Fatal(err)
		}
		w := New(WelcomeDeps{Config: cfg, PluginThemes: themes})
		colors := func() studio.Colors { return themes.ResolveStudioColors(config.ThemeDark, true) }
		// When a movie poster is displayed.
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(180)).Children(func() {
				w.posterCard(t.Context(), "home:movies", MediaCard{ID: "film", Title: "My Film", Kind: MediaMovie}, colors)
			})
		}, 400, 400)
		t.Cleanup(tt.Close)
		tt.Frame()
		// Then the poster is inset and the supplied frame is visible.
		card := findButtonUnclipped(t, tt, "My Film")
		assertDIPNear(t, "poster inset", findUnclipped(t, tt, "Poster Thumb My Film").X-card.X, 8, 1)
		if c := tt.Image().RGBAAt(int(card.X)+2, int(card.Y)+24); c.R != 0x32 || c.G != 0x46 || c.B != 0x71 {
			t.Fatalf("unexpected poster frame color: %+v", c)
		}
		assertReactiveClean(t, tt)
	})

	t.Run("sidebar rail stays transparent over immersive backdrop and scrolling shelves until a plugin sets a solid background", func(t *testing.T) {
		// Given an immersive stage with distinct underlying backdrop art at X < rail width.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		themes := pluginui.NewThemeManager()
		w := New(WelcomeDeps{Config: cfg, PluginThemes: themes})
		rev := ui.NewSignal(0)
		t.Cleanup(themes.Subscribe(func() { rev.Update(func(v int) int { return v + 1 }) }))
		colors := func() studio.Colors {
			_ = rev.Get()
			return themes.ResolveStudioColors(config.ThemeDark, true)
		}
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Position(s.Relative), s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#aa3355"))).Children(func() {
				w.renderWelcomeSidebarRail(nil, colors, func() bool { return true })
			})
		}, 800, 600)
		t.Cleanup(tt.Close)
		tt.Frame()
		// When no plugin overrides sidebar.background, the floating blur rail is active
		// and the underlying backdrop shows through instead of being occluded by opaque canvas.
		if _, ok := tt.Find("Welcome Sidebar Rail Blur"); !ok {
			t.Fatal("expected Welcome Sidebar Rail Blur on immersive backdrop")
		}
		if c := tt.Image().RGBAAt(6, 560); c.R <= c.G || c.R <= c.B {
			t.Fatalf("immersive sidebar rail occluded the red backdrop: %+v", c)
		}
		// When a plugin explicitly paints sidebar.background, it takes effect, then clears back to floating.
		if _, err := themes.PatchTokens("org.example.look", map[string]string{"sidebar.background": "#132a53"}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.Find("Welcome Sidebar Rail Blur"); ok {
			t.Fatal("unexpected blur layer when plugin sets explicit sidebar.background")
		}
		if c := tt.Image().RGBAAt(6, 560); c.R != 0x13 || c.G != 0x2a || c.B != 0x53 {
			t.Fatalf("explicit sidebar.background did not apply: %+v", c)
		}
		themes.UnregisterPlugin("org.example.look")
		tt.Frame()
		if _, ok := tt.Find("Welcome Sidebar Rail Blur"); !ok {
			t.Fatal("expected Welcome Sidebar Rail Blur to return after unregister")
		}
		if c := tt.Image().RGBAAt(6, 560); c.R <= c.G || c.R <= c.B {
			t.Fatalf("immersive sidebar rail did not restore translucency: %+v", c)
		}
		assertReactiveClean(t, tt)
	})
}

func TestPluginSourceActions(t *testing.T) {
	t.Run("user can invoke a source action without sharing paths or connection credentials", func(t *testing.T) {
		// Given a source with a private endpoint and a plugin toolbar action.
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		slots := pluginui.NewSlotRegistry()
		if err := slots.RegisterMutation(pluginui.SlotMutation{
			PluginID: "org.example.guide", ID: "guide-action", SlotID: pluginui.SlotWelcomeBrowserActions,
			Kind: pluginui.MutationInsert, Surface: pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeAction, Title: "Show guide", Action: "show"},
		}); err != nil {
			t.Fatal(err)
		}
		action := make(chan pluginui.ActionEvent, 1)
		w := New(WelcomeDeps{Config: cfg, PluginSlots: slots, OnPluginAction: func(e pluginui.ActionEvent) { action <- e }})
		tt := ui.NewTester(w.View(), 1080, 800)
		t.Cleanup(tt.Close)
		tt.Frame()
		w.sourceItems = []SourceItem{{ID: "src-1", Name: "Videos", Kind: SourceLocal, Endpoint: "smb://user:password@example/private"}}
		w.OpenSource("src-1")
		tt.Frame()
		// When the user chooses the action from the source menu.
		if err := tt.Click("Source Actions"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("Show guide"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then the public event carries only the opaque source identifier.
		select {
		case ev := <-action:
			if ev.PluginID != "org.example.guide" || ev.Action != "show" || len(ev.Payload) != 1 || ev.Payload["sourceId"] != "src-1" {
				t.Fatalf("unexpected action %+v", ev)
			}
		default:
			t.Fatal("source action never fired")
		}
		assertReactiveClean(t, tt)
	})
}
