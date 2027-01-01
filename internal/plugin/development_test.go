package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// Surface: on-disk plugin manager, persisted development folders and real JS instances.
func TestDevelopmentDirectory(t *testing.T) {
	const id = "test.checkout"
	const global = `,"globalEntry":"main.js"`
	t.Run("user can keep using an installed plugin after a broken checkout fails to start", func(t *testing.T) {
		// Given an active install and a checkout that fails during JS evaluation.
		dir := t.TempDir()
		installed := installV2(t, dir, id, global, `globalThis.build = "installed"`)
		checkout := installV2(t, t.TempDir(), id, global, `throw new Error("broken checkout")`)
		m := testManager(t, dir, InstanceOptions{})
		if err := m.PrepareInstalled(id); err != nil {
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
		if _, err := os.Stat(filepath.Join(dir, developmentFile)); !os.IsNotExist(err) {
			t.Fatalf("a failed checkout left a persisted registration: %v", err)
		}
	})
	t.Run("user can detach a checkout and restart and get the installed copy back", func(t *testing.T) {
		// Given an installed bundle and a working checkout.
		dir := t.TempDir()
		installV2(t, dir, id, global, `globalThis.build = "installed"`)
		checkout := installV2(t, t.TempDir(), id, global, `globalThis.build = "dev"`)
		m := testManager(t, dir, InstanceOptions{})
		if _, err := m.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		// When detaching, the installation and the checkout survive.
		if restored, err := m.UnloadDevelopment(id); !restored || err != nil || m.State(id) != StateActive {
			t.Fatal(restored, err, m.State(id))
		}
		if _, err := os.Stat(filepath.Join(checkout, "main.js")); err != nil {
			t.Fatal(err)
		}
		// A subsequent load survives a restart, with the original still installed.
		if _, err := m.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		if err := m.PrepareInstalled(id); err != nil {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, InstanceOptions{})
		resolved, err := filepath.EvalSymlinks(checkout)
		if err != nil {
			t.Fatal(err)
		}
		if p := after.Plugin(id); p == nil || !p.Available() || !p.Development || p.Root != resolved {
			t.Fatalf("checkout was not restored: %+v", p)
		}
		if got := mustEval(t, after.GlobalInstance(id), "build"); got != "dev" {
			t.Fatalf("restored checkout executed %v", got)
		}
		if restored, err := after.UnloadDevelopment(id); !restored || err != nil || after.State(id) != StateActive {
			t.Fatal(restored, err, after.State(id))
		}
		if err := after.Close(); err != nil {
			t.Fatal(err)
		}
		again := testManager(t, dir, InstanceOptions{})
		if p := again.Plugin(id); p == nil || !p.Available() || p.Development {
			t.Fatalf("unload did not preserve the original install: %+v", p)
		}
	})
	t.Run("explicit load starts an event-only checkout immediately", func(t *testing.T) {
		dir := t.TempDir()
		events := global + `,"activationEvents":["onSource:test.checkout"]`
		installV2(t, dir, id, events, `globalThis.build = "installed"`)
		checkout := installV2(t, t.TempDir(), id, events, `globalThis.build = "dev"`)
		m := testManager(t, dir, InstanceOptions{})
		if err := m.PrepareInstalled(id); err != nil || m.State(id) != StateReadyLazy {
			t.Fatal(err, m.State(id))
		}
		p, err := m.LoadDevelopment(checkout)
		if err != nil || p.State != StateActive || mustEval(t, m.GlobalInstance(id), "build") != "dev" {
			t.Fatalf("loaded state: %+v, %v", p, err)
		}
		// An older profile may still have a disabled flag on the linked folder.
		if err := writeJSON(filepath.Join(dir, developmentFile), map[string]any{
			id: map[string]any{"root": p.Root, "enabled": false, "reviewed": true},
		}); err != nil {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, InstanceOptions{})
		if p := after.Plugin(id); p == nil || !p.Development || p.State != StateActive {
			t.Fatalf("installed checkout did not resume: %+v", p)
		}
		if restored, err := after.UnloadDevelopment(id); !restored || err != nil || after.State(id) != StateReadyLazy {
			t.Fatal(restored, err, after.State(id))
		}
	})

	t.Run("missing checkout and safe mode leave installed plugins available", func(t *testing.T) {
		dir := t.TempDir()
		installed := installV2(t, dir, id, global, `globalThis.build = "installed"`)
		checkout := installV2(t, t.TempDir(), id, global, `globalThis.build = "dev"`)
		m := testManager(t, dir, InstanceOptions{})
		if err := m.PrepareInstalled(id); err != nil {
			t.Fatal(err)
		}
		if _, err := m.LoadDevelopment(checkout); err != nil {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		safe := testManager(t, dir, InstanceOptions{SafeMode: true})
		if p := safe.Plugin(id); p == nil || p.Available() || p.Development || p.Root != installed {
			t.Fatalf("safe mode loaded a checkout: %+v", p)
		}
		moved := checkout + ".moved"
		if err := os.Rename(checkout, moved); err != nil {
			t.Fatal(err)
		}
		fallback := testManager(t, dir, InstanceOptions{})
		if p := fallback.Plugin(id); p == nil || !p.Available() || p.Development || p.Root != installed {
			t.Fatalf("installed plugin was not restored: %+v", p)
		}
		if err := fallback.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(moved, checkout); err != nil {
			t.Fatal(err)
		}
		restored := testManager(t, dir, InstanceOptions{})
		resolved, err := filepath.EvalSymlinks(checkout)
		if err != nil {
			t.Fatal(err)
		}
		if p := restored.Plugin(id); p == nil || !p.Available() || !p.Development || p.Root != resolved {
			t.Fatalf("checkout association disappeared: %+v", p)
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
