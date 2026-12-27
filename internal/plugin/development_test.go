package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// Surface: on-disk plugin manager, persistent enablement and real JS instances.
func TestDevelopmentDirectory(t *testing.T) {
	const id = "test.checkout"
	const global = `,"globalEntry":"main.js"`
	t.Run("user can keep using an installed plugin after a broken checkout fails to start", func(t *testing.T) {
		// Given an active install and a checkout that fails during JS evaluation.
		dir := t.TempDir()
		installed := installV2(t, dir, id, global, `globalThis.build = "installed"`)
		checkout := installV2(t, t.TempDir(), id, global, `throw new Error("broken checkout")`)
		m := testManager(t, dir, InstanceOptions{})
		if err := m.Enable(id); err != nil {
			t.Fatal(err)
		}
		// When the user tries the checkout.
		if _, err := m.LoadDevelopment(checkout); err == nil {
			t.Fatal("unexpectedly activated broken checkout")
		}
		// Then no part of the failed generation replaces the working plugin.
		p := m.Plugins()[0]
		if p.Root != installed || p.Development || p.State != StateActive || mustEval(t, m.GlobalInstance(id), "build") != "installed" {
			t.Fatalf("lost original plugin: %v, %v", p.Root, p.State)
		}
	})
	t.Run("user can detach a checkout and restart without changing installed enablement", func(t *testing.T) {
		// Given a disabled install and a working checkout.
		dir := t.TempDir()
		installV2(t, dir, id, global, `globalThis.build = "installed"`)
		checkout := installV2(t, t.TempDir(), id, global, `globalThis.build = "dev"`)
		m := testManager(t, dir, InstanceOptions{})
		if err := m.Disable(id); err != nil {
			t.Fatal(err)
		}
		if _, err := m.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		// When detaching, the disabled installation and the checkout survive.
		if restored, err := m.UnloadDevelopment(id); !restored || err != nil || m.State(id) != StateDisabled {
			t.Fatal(restored, err, m.State(id))
		}
		if _, err := os.Stat(filepath.Join(checkout, "main.js")); err != nil {
			t.Fatal(err)
		}
		// Then even a later save during development preserves the original state.
		if _, err := m.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		if err := m.Enable(id); err != nil {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, InstanceOptions{})
		if after.Plugins()[0].Enabled || after.Plugins()[0].Development {
			t.Fatal("temporary registration persisted")
		}
	})
	t.Run("user can remove a standalone checkout and safe mode never starts it", func(t *testing.T) {
		// Given a checkout without an installation.
		checkout := installV2(t, t.TempDir(), id, global, `globalThis.build = "dev"`)
		m := testManager(t, t.TempDir(), InstanceOptions{})
		// When loading and unloading a directory.
		if _, err := m.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		if restored, err := m.UnloadDevelopment(id); restored || err != nil || len(m.Plugins()) != 0 {
			t.Fatal(restored, err)
		}
		// Then only an explicit load outside safe mode can activate it again.
		safe := testManager(t, t.TempDir(), InstanceOptions{SafeMode: true})
		if _, err := safe.LoadDevelopment(checkout); err == nil || len(safe.Plugins()) != 0 {
			t.Fatal("safe mode allowed a development plugin")
		}
	})
}
