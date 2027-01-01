package plugin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerLifecycle(t *testing.T) {
	t.Run("user enables reloads and disables a discovered plugin", func(t *testing.T) {
		// Given an installed plugin with a global entry.
		dir := t.TempDir()
		root := filepath.Join(dir, "demo.iinaplugin")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "Info.json"), []byte(`{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.demo","version":"1","author":{"name":"A"},"entry":"main.js","globalEntry":"global.js"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "global.js"), []byte(`globalThis.loaded=7`), 0600); err != nil {
			t.Fatal(err)
		}
		// When the manager discovers, enables and reloads it.
		m, err := NewManager(dir, InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		if err = m.Enable("org.example.demo"); err != nil {
			t.Fatal(err)
		}
		if err = m.Reload("org.example.demo"); err != nil {
			t.Fatal(err)
		}
		// Then its global entry has run and disabling closes its instance.
		instance := m.GlobalInstance("org.example.demo")
		if instance == nil {
			t.Fatal("global instance missing")
		}
		v, err := instance.Eval(`loaded`)
		if err != nil || v != int64(7) {
			t.Fatalf("entry result %v %v", v, err)
		}
		if err = m.Disable("org.example.demo"); err != nil {
			t.Fatal(err)
		}
		if _, err = instance.Eval(`1`); err == nil {
			t.Fatal("disabled runtime still running")
		}
	})
}

type managerGlobalHost struct {
	manager *Manager
	player  PlayerHost
}

func (h *managerGlobalHost) CreatePlayerInstance(map[string]any) (string, error) {
	return h.player.Label(), h.manager.AddPlayer("org.example.reentrant", h.player)
}
func (h *managerGlobalHost) ListPlayerLabels() []string { return []string{h.player.Label()} }
func TestManagerReentrantPlayerCreation(t *testing.T) {
	t.Run("user global plugin creates a player during startup", func(t *testing.T) {
		// Given a global plugin whose host creates a player during its entry script.
		dir := t.TempDir()
		root := filepath.Join(dir, "demo.iinaplugin")
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		for name, content := range map[string]string{"Info.json": `{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.reentrant","version":"1","author":{"name":"A"},"entry":"main.js","globalEntry":"global.js"}`, "main.js": `globalThis.started=true`, "global.js": `globalThis.label=beeplayer.global.createPlayerInstance({})`} {
			if e := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); e != nil {
				t.Fatal(e)
			}
		}
		p := &hookTestPlayer{hooks: map[string]func(func()){}}
		host := &managerGlobalHost{player: p}
		m, e := NewManager(dir, InstanceOptions{Global: host})
		if e != nil {
			t.Fatal(e)
		}
		host.manager = m
		// When enabling the plugin, then player creation completes without deadlock.
		done := make(chan error, 1)
		go func() { done <- m.Enable("org.example.reentrant") }()
		select {
		case e = <-done:
			if e != nil {
				t.Fatal(e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("manager deadlocked during player creation")
		}
		defer m.Close()
		v, e := m.GlobalInstance("org.example.reentrant").Eval(`label`)
		if e != nil || v != "p1" {
			t.Fatalf("created player %v %v", v, e)
		}
	})
}

type managerSignalHost struct{ started chan struct{} }

func (h *managerSignalHost) CreatePlayerInstance(map[string]any) (string, error) {
	close(h.started)
	return "p", nil
}
func (h *managerSignalHost) ListPlayerLabels() []string { return nil }
func TestManagerCloseDuringStartup(t *testing.T) {
	t.Run("user closes a manager while its plugin is starting", func(t *testing.T) {
		// Given a global plugin that signals startup and then runs indefinitely.
		dir := t.TempDir()
		root := filepath.Join(dir, "demo.iinaplugin")
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		for name, content := range map[string]string{"Info.json": `{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.stop","version":"1","author":{"name":"A"},"entry":"main.js","globalEntry":"global.js"}`, "global.js": `beeplayer.global.createPlayerInstance({});while(true){}`} {
			if e := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); e != nil {
				t.Fatal(e)
			}
		}
		host := &managerSignalHost{started: make(chan struct{})}
		m, e := NewManager(dir, InstanceOptions{Global: host})
		if e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 1)
		go func() { done <- m.Enable("org.example.stop") }()
		select {
		case <-host.started:
		case <-time.After(5 * time.Second):
			t.Fatal("startup did not begin")
		}
		// When the manager closes, then the running script and startup call stop.
		if e = m.Close(); e != nil {
			t.Fatal(e)
		}
		select {
		case e = <-done:
			if e == nil {
				t.Fatal("interrupted startup succeeded")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("startup did not stop")
		}
	})
}
