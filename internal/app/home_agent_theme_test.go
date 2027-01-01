// Surface: Light and dark theme rendering of the floating Home Agent window.
package app

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func seedHomeThemeConversation(t *testing.T, a *Application) {
	t.Helper()
	svc := configuredHomeAgent(t, a)
	chat, err := svc.CreateThread(t.Context(), "beeplayer:home", "新对话")
	if err != nil {
		t.Fatal(err)
	}
	userMsg := harness.Message{
		ID:        "theme-user-1",
		ThreadID:  chat.ID,
		Role:      "user",
		Text:      "beeplayer 的 mcp 你能用吗",
		CreatedAt: time.Now(),
	}
	if err := svc.Store.PutMessage(t.Context(), userMsg); err != nil {
		t.Fatal(err)
	}
	replyMsg := harness.Message{
		ID:        "theme-assistant-1",
		ParentID:  userMsg.ID,
		ThreadID:  chat.ID,
		Role:      "assistant",
		Text:      "我检查一下当前会话暴露的 MCP 服务和工具。\n\n**目前可用**：你可以直接让我在本地媒体库中搜索影片、查看播放状态或整理片单。",
		CreatedAt: time.Now(),
	}
	if err := svc.Store.PutMessage(t.Context(), replyMsg); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.SetLeafID(t.Context(), chat.ID, replyMsg.ID); err != nil {
		t.Fatal(err)
	}
}

func dumpAgentSnapshotIfRequested(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("BEEPLAYER_DUMP_AGENT_SNAPSHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir snapshot dir: %v", err)
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create snapshot %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode snapshot %s: %v", path, err)
	}
}

func countDarkInkPixels(img *image.RGBA, rect ui.Rect) int {
	b := img.Bounds()
	x0 := max(b.Min.X, int(rect.X))
	x1 := min(b.Max.X, int(rect.X+rect.W))
	y0 := max(b.Min.Y, int(rect.Y))
	y1 := min(b.Max.Y, int(rect.Y+rect.H))
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R < 90 && c.G < 90 && c.B < 90 {
				n++
			}
		}
	}
	return n
}

func TestHomeAgentLightAndDarkTheme(t *testing.T) {
	t.Run("user can reduce glass while a menu is open without losing the active submenu", func(t *testing.T) {
		// Given the permission choices in a compact floating conversation.
		a := v2App(t, t.TempDir())
		checkPluginE2E(t, a.Config.Set(config.KeyThemeMaterial, config.ThemeDark))
		seedHomeThemeConversation(t, a)
		tt := homeAgentView(t, a, 600, 640)
		homeAgentClick(t, tt, "AI Assistant")
		checkSurface := func(label string) {
			t.Helper()
			// When glass is reduced and restored while the menu is visible.
			glass := homeSurfaceColor(t, tt, label)
			a.WelcomeWindow.SetReducedGlass(true)
			tt.Advance(time.Second)
			solid := homeSurfaceColor(t, tt, label)
			a.WelcomeWindow.SetReducedGlass(false)
			tt.Advance(time.Second)
			restored := homeSurfaceColor(t, tt, label)
			if glass == solid || restored == solid {
				t.Errorf("%s did not switch surfaces: %v -> %v -> %v", label, glass, solid, restored)
			}
		}
		homeAgentClick(t, tt, "Add to message")
		checkSurface("Agent Composer Plus Menu")
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(250 * time.Millisecond)

		homeAgentClick(t, tt, "Agent Model Selector")
		homeAgentClick(t, tt, "Permission mode")
		dumpAgentSnapshotIfRequested(t, tt, "agent_dark_permissions")

		checkSurface("Agent Model Select Popover")

		// Then the choices still work, and the history menu follows the same preference.
		homeAgentClick(t, tt, "Ask every time")
		homeAgentClick(t, tt, "History")
		checkSurface("Agent Chat History")
	})

	t.Run("light mode renders crisp neutral window, header, history, messages, and composer", func(t *testing.T) {
		a := v2App(t, t.TempDir())
		if err := a.Config.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
			t.Fatal(err)
		}
		seedHomeThemeConversation(t, a)
		tt := homeAgentView(t, a, 1080, 720)
		homeAgentClick(t, tt, "AI Assistant")
		dumpAgentSnapshotIfRequested(t, tt, "agent_light")

		panel := homeSurfaceColor(t, tt, "Agent Workspace Pane")
		bubble := homeSurfaceColor(t, tt, "Agent User Bubble")
		composer := homeSurfaceColor(t, tt, "Agent Composer Capsule")

		for name, c := range map[string]color.RGBA{"panel": panel, "bubble": bubble, "composer": composer} {
			if max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 2 {
				t.Errorf("light %s has a color cast: %v", name, c)
			}
		}
		if panel.R < 245 {
			t.Errorf("expected bright white light-mode window surface, got %v", panel)
		}
		if bubble.R >= panel.R || bubble.R < 220 {
			t.Errorf("expected subtle light-gray user bubble distinct from white panel: panel=%v bubble=%v", panel, bubble)
		}
		if composer.R < 225 {
			t.Errorf("expected bright neutral light Liquid Glass composer: panel=%v composer=%v", panel, composer)
		}

		replyRect, ok := tt.Find("Agent Assistant Reply")
		if !ok {
			t.Fatalf("missing assistant reply: %v", tt.Texts())
		}
		if darkPixels := countDarkInkPixels(tt.Image(), replyRect); darkPixels < 80 {
			t.Errorf("expected readable dark prose text in light mode, got only %d dark pixels", darkPixels)
		}

		homeAgentClick(t, tt, "Agent Model Selector")
		dumpAgentSnapshotIfRequested(t, tt, "agent_light_model_menu")
		menu := homeSurfaceColor(t, tt, "Agent Model Select Popover")
		// Glass picks up the artwork underneath. Check contrast on glass and
		// exact neutrality on the solid background with glass reduced.
		if min(menu.R, menu.G, menu.B) < 225 {
			t.Errorf("expected a light glass model picker over artwork, got %v", menu)
		}
		a.WelcomeWindow.SetReducedGlass(true)
		tt.Advance(time.Second)
		menu = homeSurfaceColor(t, tt, "Agent Model Select Popover")
		a.WelcomeWindow.SetReducedGlass(false)
		tt.Advance(time.Second)
		if menu.R < 245 || max(menu.R, menu.G, menu.B)-min(menu.R, menu.G, menu.B) > 2 {
			t.Errorf("expected crisp light model selector popover, got %v", menu)
		}
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(250 * time.Millisecond)

		homeAgentClick(t, tt, "Add to message")
		dumpAgentSnapshotIfRequested(t, tt, "agent_light_plus_menu")
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(250 * time.Millisecond)

		homeAgentClick(t, tt, "History")
		dumpAgentSnapshotIfRequested(t, tt, "agent_light_history")
		// Sample the heading, clear of the highlighted conversation row.
		historyMenu := homeSurfaceColor(t, tt, "Chat history")
		if historyMenu.R < 245 || max(historyMenu.R, historyMenu.G, historyMenu.B)-min(historyMenu.R, historyMenu.G, historyMenu.B) > 2 {
			t.Errorf("expected crisp light history popover, got %v", historyMenu)
		}
	})

	t.Run("dark mode elevates floating window cleanly above the dark canvas", func(t *testing.T) {
		a := v2App(t, t.TempDir())
		if err := a.Config.Set(config.KeyThemeMaterial, config.ThemeDark); err != nil {
			t.Fatal(err)
		}
		seedHomeThemeConversation(t, a)
		tt := homeAgentView(t, a, 1080, 720)
		homeAgentClick(t, tt, "AI Assistant")
		dumpAgentSnapshotIfRequested(t, tt, "agent_dark")

		panel := homeSurfaceColor(t, tt, "Agent Workspace Pane")
		bubble := homeSurfaceColor(t, tt, "Agent User Bubble")
		composer := homeSurfaceColor(t, tt, "Agent Composer Capsule")
		homeAgentClick(t, tt, "Add to message")
		dumpAgentSnapshotIfRequested(t, tt, "agent_dark_plus_menu")
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(250 * time.Millisecond)

		homeAgentClick(t, tt, "Agent Model Selector")
		dumpAgentSnapshotIfRequested(t, tt, "agent_dark_model_menu")
		glassMenu := homeSurfaceColor(t, tt, "Agent Model Select Popover")
		if max(glassMenu.R, glassMenu.G, glassMenu.B) > 110 || max(glassMenu.R, glassMenu.G, glassMenu.B) <= panel.R {
			t.Errorf("expected readable raised dark glass over artwork: panel=%v menu=%v", panel, glassMenu)
		}
		// Check for a color cast on the solid fallback, independent of the artwork.
		a.WelcomeWindow.SetReducedGlass(true)
		tt.Advance(time.Second)
		menu := homeSurfaceColor(t, tt, "Agent Model Select Popover")
		for name, c := range map[string]color.RGBA{"panel": panel, "bubble": bubble, "composer": composer, "menu": menu} {
			if max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 1 {
				t.Errorf("dark %s has a color cast: %v", name, c)
			}
		}
		if panel.R <= 10 || panel.R > 60 {
			t.Errorf("expected elevated neutral dark glass window surface above #0A0A0A canvas, got %v", panel)
		}
		if panel.R >= min(bubble.R, composer.R, menu.R) {
			t.Errorf("expected dark raised surfaces lighter than panel: panel=%v bubble=%v composer=%v menu=%v", panel, bubble, composer, menu)
		}
	})

	t.Run("switching between light and dark mode updates the open window live without losing draft", func(t *testing.T) {
		a := v2App(t, t.TempDir())
		if err := a.Config.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
			t.Fatal(err)
		}
		seedHomeThemeConversation(t, a)
		tt := homeAgentView(t, a, 1080, 720)
		homeAgentClick(t, tt, "AI Assistant")
		if err := tt.Focus("Message Agent"); err != nil {
			t.Fatal(err)
		}
		tt.Type("Keep my draft")
		tt.Frame()

		lightPanel := homeSurfaceColor(t, tt, "Agent Workspace Pane")
		if lightPanel.R < 245 {
			t.Fatalf("expected light surface initially, got %v", lightPanel)
		}

		if err := a.Config.Set(config.KeyThemeMaterial, config.ThemeDark); err != nil {
			t.Fatal(err)
		}
		tt.Advance(400 * time.Millisecond)

		darkPanel := homeSurfaceColor(t, tt, "Agent Workspace Pane")
		if darkPanel.R > 60 {
			t.Fatalf("expected dark glass surface after live switch, got %v", darkPanel)
		}
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Value != "Keep my draft" {
			t.Fatalf("switching theme lost composer draft: %+v", input)
		}

		if err := a.Config.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
			t.Fatal(err)
		}
		tt.Advance(400 * time.Millisecond)

		backLight := homeSurfaceColor(t, tt, "Agent Workspace Pane")
		if backLight.R < 245 {
			t.Fatalf("expected light surface after switching back, got %v", backLight)
		}
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Value != "Keep my draft" {
			t.Fatalf("switching back to light mode lost composer draft: %+v", input)
		}
	})
}
