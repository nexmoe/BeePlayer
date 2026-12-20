package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestUserPluginAssetsRemainInPluginRoot(t *testing.T) {
	// Given a plugin with a file and an outside symlink, when assets are opened,
	// then its own file is readable and traversal and symlink escapes are rejected.
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(filepath.Join(root, "page.html"), []byte("plugin page"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	host := &pluginWebHost{root: root}
	f, err := host.openAsset("page.html")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(data) != "plugin page" {
		t.Fatalf("data=%q err=%v", data, err)
	}
	for _, path := range []string{"../private.txt", "/etc/passwd", "escape"} {
		if f, err := host.openAsset(path); err == nil {
			f.Close()
			t.Fatalf("accepted %q", path)
		}
	}
}

func TestPluginWebHostLifecycleAndMessages(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "overlay.html"), []byte("<h1>Hi</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown()

	ov, sb, sw, mh := a.makePluginHosts(plugin.Manifest{Identifier: "org.test.p", Name: "Test"}, root, "player-1")
	if ov == nil || sb == nil || sw == nil || mh == nil {
		t.Fatalf("expected all 4 hosts non-nil")
	}

	if err := ov.LoadFile("overlay.html"); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if err := ov.Show(); err != nil || !ov.IsOpen() {
		t.Fatalf("Show/IsOpen failed: err=%v open=%v", err, ov.IsOpen())
	}
	if err := ov.SetOpacity(0.6); err != nil {
		t.Fatalf("SetOpacity: %v", err)
	}
	if err := ov.SetClickable(true); err != nil {
		t.Fatalf("SetClickable: %v", err)
	}
	if err := ov.SimpleMode(); err != nil {
		t.Fatalf("SimpleMode: %v", err)
	}
	if err := ov.SetStyle("body{color:red}"); err != nil {
		t.Fatalf("SetStyle: %v", err)
	}
	if err := ov.SetContent("<div>Hello</div>"); err != nil {
		t.Fatalf("SetContent: %v", err)
	}
	doc, _ := ov.(*pluginWebHost).renderedHTML()
	if !strings.Contains(doc, "body{color:red}") || !strings.Contains(doc, "<div>Hello</div>") {
		t.Fatalf("unexpected simpleMode html: %s", doc)
	}

	var gotName string
	var gotPayload any
	off := ov.OnMessage(func(name string, payload any) {
		gotName = name
		gotPayload = payload
	})
	ov.(*pluginWebHost).EmitFromPage("ping", map[string]any{"n": 42})
	off()
	if gotName != "ping" || gotPayload == nil {
		t.Fatalf("message listener not invoked: %q %#v", gotName, gotPayload)
	}

	if err := sw.Open(map[string]any{"title": "Custom"}); err != nil || !sw.IsOpen() {
		t.Fatalf("Standalone Open failed: %v", err)
	}
	if err := sw.SetFrame(10, 20, 640, 480); err != nil {
		t.Fatalf("SetFrame: %v", err)
	}
	if err := sw.SetProperty("title", "Updated"); err != nil {
		t.Fatalf("SetProperty: %v", err)
	}
	if err := sw.Close(); err != nil || sw.IsOpen() {
		t.Fatalf("Close failed: err=%v open=%v", err, sw.IsOpen())
	}
	if err := ov.Close(); err != nil {
		t.Fatalf("overlay Close: %v", err)
	}
}

func TestPluginUtilityHostAndCommands(t *testing.T) {
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown()
	// Use the supported process-local store: native Keychain may prompt and
	// block unattended test runs.
	a.Secrets = config.NewMemorySecretsStore()

	u := &pluginUtilityHost{app: a}
	if locs := u.PreferredLocalizations(); len(locs) == 0 {
		t.Fatal("expected at least one preferred localization")
	}
	if err := u.KeychainWrite("test-key", "secret-val"); err != nil {
		t.Fatalf("KeychainWrite: %v", err)
	}
	if v, err := u.KeychainRead("test-key"); err != nil || v != "secret-val" {
		t.Fatalf("KeychainRead=%q err=%v", v, err)
	}

	var called []string
	a.Actions.ToggleMusicMode = func(*player.Core) { called = append(called, "music") }
	a.Actions.ToggleSidebar = func(_ *player.Core, tab beeui.SidebarTab) { called = append(called, string(tab)) }
	a.Actions.OpenSettingsWindow = func(string) { called = append(called, "settings") }
	a.Actions.OpenInspectorWindow = func() { called = append(called, "inspector") }
	a.Actions.ToggleFullScreen = func(*player.Core) { called = append(called, "fullscreen") }

	core := player.NewCore(1, player.CoreDeps{})
	for _, cmd := range []string{"toggle-music-mode", "video-panel", "audio-panel", "sub-panel", "playlist-panel", "chapter-panel", "plugin-panel", "open-settings", "show-inspector", "toggle-fullscreen"} {
		if !a.handleCommand(core, cmd) {
			t.Fatalf("handleCommand(%q) returned false", cmd)
		}
	}
	if len(called) != 10 {
		t.Fatalf("expected 10 dispatched actions, got %d: %v", len(called), called)
	}
}
