package studio

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestStudioSelectNamedPopoverFlow(t *testing.T) {
	selected := ui.NewSignal("added")
	opts := []string{"added", "year", "rating"}
	labels := map[string]string{
		"added":  "Recently Added",
		"year":   "Release Year",
		"rating": "Rating",
	}
	changes := 0

	view := func() {
		ui.Box().Children(func() {
			SelectNamed(selected, opts, func(v string) string { return labels[v] }, func() Colors { return DarkColors }).
				Label("Sort Order").
				OnChange(func() { changes++ })
		})
	}

	tt := ui.NewTester(view, 600, 400)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("Recently Added") {
		t.Fatalf("expected initial trigger label Recently Added, texts=%v", tt.Texts())
	}
	if err := tt.Click("Sort Order"); err != nil {
		t.Fatalf("open Sort Order popover: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Sort Order Menu"); !ok {
		t.Fatal("expected Sort Order Menu popover visible after click")
	}
	if err := tt.Click("Release Year"); err != nil {
		t.Fatalf("click Release Year option: %v", err)
	}
	tt.Frame()

	if got := selected.Peek(); got != "year" {
		t.Fatalf("selected = %q, want %q", got, "year")
	}
	if changes != 1 {
		t.Fatalf("changes = %d, want 1", changes)
	}
	if !tt.HasText("Release Year") {
		t.Fatalf("expected trigger to update to Release Year, texts=%v", tt.Texts())
	}
}

func TestStudioSelectDisabledAndDynamicOptions(t *testing.T) {
	selected := ui.NewSignal("a")
	dynOpts := ui.NewSignalFunc([]string{"a", "b"}, slices.Equal)
	disabled := ui.NewSignal(true)

	view := func() {
		ui.Box().Children(func() {
			Select(selected, dynOpts, nil).
				Label("Dynamic Picker").
				Disabled(disabled)
		})
	}

	tt := ui.NewTester(view, 600, 400)
	defer tt.Close()
	tt.Frame()

	// Disabled select must not open popover.
	_ = tt.Click("Dynamic Picker")
	tt.Frame()
	if _, ok := tt.Find("Dynamic Picker Menu"); ok {
		t.Fatal("disabled select should not open popover menu")
	}

	// Enable and update dynamic options.
	disabled.Set(false)
	dynOpts.Set([]string{"a", "b", "c"})
	tt.Frame()

	if err := tt.Click("Dynamic Picker"); err != nil {
		t.Fatalf("open Dynamic Picker: %v", err)
	}
	tt.Frame()
	if err := tt.Click("c"); err != nil {
		t.Fatalf("click dynamic option c: %v", err)
	}
	tt.Frame()
	if got := selected.Peek(); got != "c" {
		t.Fatalf("selected = %q, want c", got)
	}
}
