package welcome

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func newAgentSetupBrowser(t *testing.T, goos string) (*WelcomeWindow, *settings.SettingsWindow, *agent.Service) {
	t.Helper()
	w, sw, _ := newEmbeddedSettingsFixture(t)
	svc, err := agent.NewService(agent.Config{
		DataDir: t.TempDir(), Secrets: &harness.MemorySecrets{},
		Host: acpcli.Host{
			GOOS: goos, Home: t.TempDir(),
			Getenv:   func(string) string { return "" },
			LookPath: func(string, string) (string, error) { return "", os.ErrNotExist },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	t.Cleanup(w.Close)
	w.deps.EnsureAgent = func() (*agent.Service, error) { return svc, nil }
	sw.SetAgentService(svc)
	return w, sw, svc
}

func TestMobileAgentSetupIgnoresSavedLocalCLI(t *testing.T) {
	resetBigScreenPlatform(t)
	w, sw, svc := newAgentSetupBrowser(t, "ios")
	w.goos = "ios"
	if err := svc.SaveProvider(t.Context(), harness.ProviderConfig{
		ID: "cli-codex", Name: "Codex CLI", Kind: harness.ProviderACPCLI, Enabled: true,
	}, ""); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(w.viewForNativeTab(nativeTabHome, NavHome), 360, 780)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	if err := tt.Click(i18n.T("settings.ai.title")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText(i18n.T("sidebar.agent.chatSetupDesc")) {
		t.Fatalf("missing API provider setup, texts=%v", tt.Texts())
	}
	for _, label := range []string{"Scan Local CLIs", "Agent Auto Discovering CLIs", "Codex CLI"} {
		if _, ok := tt.Find(label); ok || tt.HasText(label) {
			t.Fatalf("unexpected local CLI control or model %q", label)
		}
	}
	if err := tt.Click(i18n.T("sidebar.agent.openAISettings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if sw.SelectedPage() != settings.PageAI || w.homeAgentOpen() {
		t.Fatalf("settings page=%q, agent open=%v", sw.SelectedPage(), w.homeAgentOpen())
	}
	assertReactiveClean(t, tt)
}

func TestTVAgentProviderSetupWithRemote(t *testing.T) {
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	w, sw, svc := newAgentSetupBrowser(t, "linux")
	tt := ui.NewTester(w.View(), 1280, 720)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	press := func(actions ...gamepad.Action) {
		t.Helper()
		for _, action := range actions {
			if !w.HandleGamepadAction(gamepad.Event{Action: action, Pressed: true, Device: gamepad.DeviceRemote}) {
				t.Fatalf("unhandled remote action %v", action)
			}
			tt.Advance(400 * time.Millisecond)
		}
	}
	const up, down, right, confirm, back = gamepad.ActionUp, gamepad.ActionDown, gamepad.ActionRight, gamepad.ActionConfirm, gamepad.ActionBack
	press(back)
	for steps := 0; w.tvRail.Peek() != "agent" && steps < 8; steps++ {
		press(down)
	}
	if w.tvRail.Peek() != "agent" {
		t.Fatalf("focused rail item=%q", w.tvRail.Peek())
	}
	press(confirm)
	setup := i18n.T("sidebar.agent.openAISettings")
	waitForCondition(t, tt, setup, func() bool { return tt.Focused(setup) })
	press(confirm)
	if sw.SelectedPage() != settings.PageAI || w.homeAgentOpen() {
		t.Fatalf("settings page=%q, agent open=%v", sw.SelectedPage(), w.homeAgentOpen())
	}
	add := i18n.T("settings.ai.providers.addBtn")
	requireTVEpisodeFocus(t, tt, add)
	press(confirm, down)
	preset := i18n.T("settings.ai.providers.presetLabel")
	requireTVEpisodeFocus(t, tt, preset)
	press(confirm, down, confirm)
	requireTVEpisodeFocus(t, tt, preset)
	press(down, down, down)
	keyField := i18n.T("settings.ai.providers.apiKeyLabel")
	requireTVEpisodeFocus(t, tt, keyField)
	press(confirm)
	requireTVEpisodeFocus(t, tt, "TV Key q")
	tt.SetClipboard("tv-fixture-api-key")
	press(up)
	requireTVEpisodeFocus(t, tt, "TV Key Paste")
	press(confirm, down, down, down, down, right, right, right, right, right, right)
	requireTVEpisodeFocus(t, tt, "TV Key Done")
	press(confirm)
	requireTVEpisodeFocus(t, tt, keyField)
	press(down, down)
	requireTVEpisodeFocus(t, tt, i18n.T("settings.ai.providers.showCaps"))
	press(down)
	for moves := 0; moves < 2 && !tt.Focused(i18n.T("settings.ai.providers.saveBtn")); moves++ {
		press(right)
	}
	requireTVEpisodeFocus(t, tt, i18n.T("settings.ai.providers.saveBtn"))
	press(gamepad.ActionLeft)
	requireTVEpisodeFocus(t, tt, i18n.T("settings.ai.providers.testBtn"))
	press(right)
	press(confirm)
	requireTVEpisodeFocus(t, tt, add)
	providers, err := svc.ListProviders(t.Context())
	if err != nil || len(providers) != 1 || !providers[0].Enabled || providers[0].PresetID != "openai-chat" || providers[0].SecretRef == "" {
		t.Fatalf("saved providers=%+v, err=%v", providers, err)
	}
	press(back)
	requireTVEpisodeFocus(t, tt, i18n.T("settings.ai.title"))
	press(back)
	if w.tvRail.Peek() != NavSettings {
		t.Fatalf("expected focus restored to settings rail item, got %q", w.tvRail.Peek())
	}
	assertReactiveClean(t, tt)
}
