package studio

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestToastLifecycleAndAutoDismiss(t *testing.T) {
	closed := false
	tt := ui.NewTester(func() {
		ToastViewport(func() Colors { return LightColors }, ToastViewportOptions{
			DismissLabel: func() string { return "Dismiss toast" },
		})
		ui.Button("Reload").OnClick(func() {
			ShowToast(ui.Current(), ToastOptions{
				Tone:    ToastSuccess,
				Title:   "Reloaded ExamplePlugin",
				OnClose: func() { closed = true },
			})
		})
	}, 720, 480)

	if err := tt.Click("Reload"); err != nil {
		t.Fatalf("click Reload: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Reloaded ExamplePlugin") {
		t.Fatalf("expected toast text visible, got %v", tt.Texts())
	}
	rect, ok := tt.Find("Reloaded ExamplePlugin")
	if !ok {
		t.Fatal("expected toast element with accessible label")
	}
	// Top-center placement should sit near the top edge and horizontally centered.
	if rect.Y > 80 {
		t.Fatalf("expected top-center toast near top edge, got rect=%+v", rect)
	}
	if rect.X+rect.W/2 < 260 || rect.X+rect.W/2 > 460 {
		t.Fatalf("expected top-center toast horizontally centered, got rect=%+v", rect)
	}

	// Still visible before default 3.5s timeout elapses.
	tt.Advance(2 * time.Second)
	if !tt.HasText("Reloaded ExamplePlugin") {
		t.Fatal("toast dismissed too early")
	}

	// Auto-dismisses after 3.5s timeout.
	tt.Advance(2 * time.Second)
	if tt.HasText("Reloaded ExamplePlugin") {
		t.Fatal("expected toast to auto-dismiss after timeout")
	}
	if !closed {
		t.Fatal("expected OnClose callback to fire on auto-dismiss")
	}
}

func TestToastActionAndManualDismiss(t *testing.T) {
	actionRan := false
	tt := ui.NewTester(func() {
		ToastViewport(func() Colors { return DarkColors }, ToastViewportOptions{
			DismissLabel: func() string { return "Close Notice" },
		})
		ui.Button("Show Action").OnClick(func() {
			ShowToast(ui.Current(), ToastOptions{
				Tone:        ToastInfo,
				Title:       "Registered 4 formats",
				ActionLabel: "Open Settings",
				OnAction:    func() { actionRan = true },
			})
		})
		ui.Button("Show Error").OnClick(func() {
			ShowErrorToast(ui.Current(), "Failed to load plugin")
		})
	}, 720, 480)

	if err := tt.Click("Show Action"); err != nil {
		t.Fatalf("click Show Action: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Registered 4 formats") || !tt.HasText("Open Settings") {
		t.Fatalf("expected action toast and button, got %v", tt.Texts())
	}
	if err := tt.Click("Open Settings"); err != nil {
		t.Fatalf("click Open Settings: %v", err)
	}
	tt.Frame()
	if !actionRan {
		t.Fatal("expected OnAction to run when clicking action button")
	}
	if tt.HasText("Registered 4 formats") {
		t.Fatal("expected toast to dismiss after clicking action button")
	}

	if err := tt.Click("Show Error"); err != nil {
		t.Fatalf("click Show Error: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Failed to load plugin") {
		t.Fatalf("expected error toast visible, got %v", tt.Texts())
	}
	if err := tt.Click("Close Notice"); err != nil {
		t.Fatalf("click Close Notice: %v", err)
	}
	tt.Frame()
	if tt.HasText("Failed to load plugin") {
		t.Fatal("expected error toast dismissed after clicking close button")
	}
}

func TestToastEnsureViewportDoesNotOverrideHost(t *testing.T) {
	tt := ui.NewTester(func() {
		// Host mounts bottom-right viewport.
		ToastViewport(func() Colors { return LightColors }, ToastViewportOptions{
			Placement: ToastBottomRight,
		})
		// Embedded child calls EnsureToastViewport with default top-center.
		EnsureToastViewport(func() Colors { return DarkColors })
		ui.Button("Notify").OnClick(func() {
			ShowSuccessToast(ui.Current(), "Saved")
		})
	}, 720, 480)

	if err := tt.Click("Notify"); err != nil {
		t.Fatalf("click Notify: %v", err)
	}
	tt.Frame()
	rect, ok := tt.Find("Saved")
	if !ok {
		t.Fatal("expected Saved toast")
	}
	// Host's BottomRight placement must still be active.
	if rect.Y < 350 {
		t.Fatalf("expected host BottomRight placement preserved, got rect=%+v", rect)
	}
}

func TestToastNilContextSafe(t *testing.T) {
	if id := ShowSuccessToast(nil, "ignored"); id != "" {
		t.Fatalf("expected empty id without UI context, got %q", id)
	}
	if id := ShowToast(nil, ToastOptions{Title: "   "}); id != "" {
		t.Fatalf("expected empty id for whitespace title, got %q", id)
	}
	DismissToast(nil, "")
}
