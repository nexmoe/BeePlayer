// Surface: AI settings with a local Agent database.
package settings

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestAgentMemorySettings(t *testing.T) {
	t.Run("user manages remembered preferences even when use in chat is turned off", func(t *testing.T) {
		// Given the AI page connected to a fresh local database.
		svc, _, _ := newTestAgentService(t, acpcli.Host{})
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		window := func() *SettingsWindow {
			w := New(SettingsDeps{Config: cfg, Agent: svc, Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()}})
			t.Cleanup(w.AI().Close)
			return w
		}
		open := func(w *SettingsWindow, width float32) *ui.Tester {
			t.Helper()
			for _, p := range w.Pages() {
				if p.ID != PageAI {
					continue
				}
				for _, sec := range p.Sections {
					if sec.Title != i18n.T("settings.ai.sec.memory") {
						continue
					}
					tt := ui.NewTester(func() {
						w.renderSectionWithMode(sec, func() kubaiColors { return kubaiDarkColors }, func() bool { return width < 500 }, false)
					}, width, 950)
					t.Cleanup(tt.Close)
					tt.Frame()
					return tt
				}
			}
			t.Fatal("Memory missing from AI settings")
			return nil
		}
		tt := open(window(), 720)
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		edit := func(field, text string) {
			t.Helper()
			if err := tt.Click(i18n.T("settings.ai.memory." + field)); err != nil {
				t.Fatal(err)
			}
			tt.KeyPress(0, ui.KeyEnd)
			tt.Type(text)
			tt.Frame()
		}
		// When a preference is saved, edited, and its use in chat is paused.
		click(i18n.T("settings.ai.memory.manage"))
		click(i18n.T("settings.ai.memory.add"))
		click(i18n.T("common.save"))
		if !tt.HasText(i18n.T("settings.ai.memory.invalid")) {
			t.Fatal("missing input did not show an error")
		}
		edit("key", "genres")
		edit("content", "I prefer sci-fi")
		click(i18n.T("common.save"))
		if !tt.HasText("I prefer sci-fi") {
			t.Fatalf("preference missing: %v", tt.Texts())
		}
		click(i18n.T("settings.ai.memory.add"))
		edit("key", "GENRES")
		edit("content", "Overwrite this preference")
		click(i18n.T("common.save"))
		if !tt.HasText(i18n.T("settings.ai.memory.duplicate")) {
			t.Fatalf("duplicate topic did not warn: %v", tt.Texts())
		}
		click(i18n.T("common.cancel"))
		click(i18n.T("common.edit"))
		edit("content", " films")
		click(i18n.T("common.save"))
		click(i18n.T("settings.ai.memory.enabled"))
		assertReactiveClean(t, tt)
		// Then a narrow settings window still lets the user find and remove the saved preference.
		tt = open(window(), 360)
		sw, ok := tt.AccessByRole(ui.RoleSwitch, i18n.T("settings.ai.memory.enabled"))
		if !ok || sw.Checked {
			t.Errorf("memory did not stay disabled: %+v", sw)
		}
		click(i18n.T("settings.ai.memory.manage"))
		if !tt.HasText("I prefer sci-fi films") {
			t.Fatalf("edited preference missing: %v", tt.Texts())
		}
		edit("search", "horror")
		if tt.HasText("I prefer sci-fi films") || !tt.HasText(i18n.T("settings.ai.memory.noMatch")) {
			t.Fatalf("unexpected search results: %v", tt.Texts())
		}
		click(i18n.T("common.clear"))
		click(i18n.T("common.delete"))
		click(i18n.T("common.cancel"))
		if !tt.HasText("I prefer sci-fi films") {
			t.Error("cancelling removed a memory")
		}
		click(i18n.T("common.delete"))
		click(i18n.T("settings.ai.memory.confirm"))
		assertReactiveClean(t, tt)
		tt = open(window(), 720)
		click(i18n.T("settings.ai.memory.manage"))
		if !tt.HasText(i18n.T("settings.ai.memory.empty")) || tt.HasText("I prefer sci-fi films") {
			t.Error("removed preference returned")
		}
	})

	t.Run("user finds older saved preferences and can hide them when leaving settings", func(t *testing.T) {
		// Given more than one page of preferences.
		svc, _, _ := newTestAgentService(t, acpcli.Host{})
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 13; n++ {
			_, err := svc.SaveMemory(t.Context(), harness.Memory{Key: fmt.Sprint(n), Category: "interaction", Content: fmt.Sprintf("Preference %02d", n)})
			if err != nil {
				t.Fatal(err)
			}
		}
		w := New(SettingsDeps{Config: cfg, Agent: svc, Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()}})
		t.Cleanup(w.AI().Close)
		tt := ui.NewTester(w.View(), 1040, 3200)
		t.Cleanup(tt.Close)
		w.SelectPage(PageAI)
		tt.Frame()
		click := func(key string) {
			t.Helper()
			if err := tt.Click(i18n.T(key)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		// When the user loads an older page in the actual settings window.
		click("settings.ai.memory.manage")
		if !tt.HasText("Preference 12") || tt.HasText("Preference 00") {
			t.Fatal("list should start with the most recent page")
		}
		click("settings.ai.memory.more")
		if !tt.HasText("Preference 00") {
			t.Fatal("older preference missing")
		}
		// Then a preference saved in chat appears without reopening settings, and close hides the personal contents.
		_, err = svc.SaveMemory(t.Context(), harness.Memory{Key: "spoilers", Category: "viewing", Content: "Avoid spoilers"})
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && !tt.HasText("Avoid spoilers"); {
			tt.Frame()
		}
		if !tt.HasText("Avoid spoilers") {
			t.Fatal("new preference missing")
		}
		click("common.close")
		if tt.HasText("Preference 00") || tt.HasText("Avoid spoilers") {
			t.Fatal("memory list did not close")
		}
		assertReactiveClean(t, tt)
	})
}
