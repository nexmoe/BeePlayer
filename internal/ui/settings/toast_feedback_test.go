package settings

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestPluginFeedbackUsesFloatingToastWithoutLayoutShift(t *testing.T) {
	w := New(SettingsDeps{})
	w.SelectPage(PagePlugin)

	tt := ui.NewTester(w.View(), 980, 680)
	t.Cleanup(tt.Close)
	tt.Frame()

	searchLabel := i18n.T("settings.plugin.searchStore")
	beforeRect, ok := tt.Find(searchLabel)
	if !ok {
		t.Fatalf("expected plugin search input %q visible", searchLabel)
	}

	msg := i18n.Tf("settings.plugin.statusReloaded", map[string]any{"name": "ExamplePlugin"})
	w.Plugins().notifyStatus(msg)
	tt.Frame()

	if !tt.HasText(msg) {
		t.Fatalf("expected plugin reload toast %q visible, texts=%v", msg, tt.Texts())
	}
	toastRect, ok := tt.Find(msg)
	if !ok {
		t.Fatalf("expected accessible toast node for %q", msg)
	}
	if toastRect.Y > 80 {
		t.Fatalf("expected floating top-center toast near top edge, got rect=%+v", toastRect)
	}
	if mid := toastRect.X + toastRect.W/2; mid < 380 || mid > 600 {
		t.Fatalf("expected floating top-center toast horizontally centered, got rect=%+v", toastRect)
	}

	afterRect, ok := tt.Find(searchLabel)
	if !ok {
		t.Fatalf("expected plugin search input still visible")
	}
	if afterRect.Y != beforeRect.Y {
		t.Fatalf("expected zero layout shift on search toolbar: before Y=%.1f, after Y=%.1f", beforeRect.Y, afterRect.Y)
	}

	// Auto-dismisses after default success toast duration.
	tt.Advance(4 * time.Second)
	if tt.HasText(msg) {
		t.Fatalf("expected plugin reload toast to auto-dismiss after timeout")
	}
}
