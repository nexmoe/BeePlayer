package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
)

func TestUserPluginMenusAreScopedToPlayer(t *testing.T) {
	// Given a real plugin that installs a menu item in its global and player scripts,
	// when it is enabled for two players, then each instance owns a separate menu.
	dir := t.TempDir()
	root := filepath.Join(dir, "demo.beeplugin")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"Info.json": `{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.demo","version":"1","author":{"name":"A"},"entry":"main.js","globalEntry":"global.js"}`, "main.js": `beeplayer.menu.addItem(beeplayer.menu.item('Player',()=>{}));`, "global.js": `beeplayer.menu.addItem(beeplayer.menu.item('Global',()=>{}));`}
	for name, value := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	registry := menu.NewPluginMenuRegistry(nil)
	opts := plugin.InstanceOptions{HostFactory: func(m plugin.Manifest, path, label string) (plugin.OverlayHost, plugin.SidebarHost, plugin.StandaloneWindowHost, plugin.MenuHost) {
		return nil, nil, nil, registry.HostFor(m.Identifier + ":" + label)
	}}
	manager, err := plugin.NewManager(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := manager.PrepareInstalled("org.example.demo"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		if err := manager.AddPlayer("org.example.demo", player.NewCore(id, player.CoreDeps{})); err != nil {
			t.Fatal(err)
		}
	}
	for key, want := range map[string]string{"org.example.demo:": "Global", "org.example.demo:player-1": "Player", "org.example.demo:player-2": "Player"} {
		items := registry.ItemsFor(key)
		if len(items) != 1 || items[0].Title != want {
			t.Fatalf("%s: %#v", key, items)
		}
	}
}
