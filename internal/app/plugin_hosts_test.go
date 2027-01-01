package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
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

// Surface: JS provider registration, native source form, library and menu.
func TestPluginV2Hosts(t *testing.T) {
	t.Run("user signs into a source and browses media using plugin commands", func(t *testing.T) {
		// Given a JS provider which requires the source form before listing files.
		dir := t.TempDir()
		const id = "org.example.provider"
		root := installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source", "library-read", "library-write", "downloads", "commands", "ui-slots"}}, `
		let signedIn = false
		beeplayer.vfs.registerProvider({id:"studio",name:"Studio",configSchema:{fields:[{key:"key",type:"secret"}]},
		    login:config=>{signedIn=!!config.key},
		    list:()=>signedIn?[{path:"show.mkv"}]:[], stat:path=>({path}), resolveStream:()=>({url:""})})
		beeplayer.commands.register("sync",()=>true)
		beeplayer.library.registerCollection({id:"favorites",title:"Favorites"})
		`)
		a := v2App(t, dir, id)
		if schemas := a.pluginSourceSchemas(); len(schemas) != 1 || schemas[0].Label != "Studio" {
			t.Fatal(schemas)
		}
		// When a user fills out the plugin source form.
		source, e := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, PluginFields: map[string]string{"key": "credential"}})
		checkPluginE2E(t, e)
		p, e := a.sourceProvider(t.Context(), source.ID)
		checkPluginE2E(t, e)
		files, e := p.List(t.Context(), "")
		if e != nil || len(files) != 1 || files[0].Name != "show.mkv" {
			t.Fatal(files, e)
		}
		if secret, e := a.Secrets.Get("plugin:" + id + ":source:key"); e != nil || string(secret) != "credential" {
			t.Fatal("missing scoped secret", e)
		}
		// Then library queries work, and commands can be reloaded and removed.
		i := a.Plugins.GlobalInstance(id)
		v, e := i.Eval(`beeplayer.library.query();beeplayer.downloads.list();beeplayer.library.listCollections()[0].title`)
		if e != nil || v != "Favorites" {
			t.Fatal(v, e)
		}
		checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		if len(a.PluginSlots.Snapshot().Mutations) != 1 {
			t.Error("lost menu after reload")
		}
		i = a.Plugins.GlobalInstance(id)
		_, e = i.Eval(`beeplayer.commands.unregister("sync")`)
		checkPluginE2E(t, e)
		if len(a.PluginSlots.Snapshot().Mutations) != 0 {
			t.Error("stale menu after unregister")
		}
		if _, e = i.Eval(`beeplayer.ui.mount({slot:"main.osc.bar",id:"fake",Kind:"replace"})`); e == nil {
			t.Error("modified slot without permission")
		}
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(`beeplayer.commands.register("ghost",()=>true);throw new Error("cancel")`), 0600))
		if e := a.Plugins.HotReload(id, plugin.ReloadSoft); e == nil || a.Plugins.GlobalInstance(id) != i || len(a.PluginSlots.Snapshot().Mutations) != 0 {
			t.Fatal("failed reload did not roll back", e)
		}
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		if _, ok := a.VFSRegistry.Get("studio"); ok || len(a.pluginSourceSchemas()) != 0 {
			t.Fatal("disabled source still available")
		}
	})
}

func TestPluginV2Playback(t *testing.T) {
	t.Run("user inspects the active subtitle and registers a bundled shader", func(t *testing.T) {
		// Given a playback snapshot with a selected external track.
		const id = "org.example.playback"
		dir := t.TempDir()
		root := installV2(t, dir, id, false, map[string]any{"permissions": []string{"playback-read", "transcript-read", "transcript-write", "mpv-shaders", "ui-slots"}}, "")
		checkPluginE2E(t, os.Mkdir(filepath.Join(root, "shaders"), 0700))
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "shaders", "test.glsl"), []byte("//!HOOK MAIN\n//!BIND HOOKED\nvec4 hook(){return HOOKED_tex(HOOKED_pos);}\n"), 0600))
		sub := filepath.Join(dir, "sub.srt")
		checkPluginE2E(t, os.WriteFile(sub, []byte("1\n00:00:01,000 --> 00:00:03,000\nInside BeePlayer\n"), 0600))
		a := v2App(t, dir, id)
		core := a.Players.NewPlayerCore()
		core.Info.Update(func(s *player.Snapshot) {
			s.Title = "Preview"
			s.SID = 1
			s.Position = 2
			s.SubTracks = []model.Track{{ID: 1, External: true, ExternalFilename: sub}}
		})
		// When the JS plugin reads the snapshot and current cue.
		i := a.Plugins.GlobalInstance(id)
		for js, want := range map[string]string{
			`beeplayer.player.snapshot().title`:                                     "Preview",
			`beeplayer.transcript.getCues()[0].text`:                                "Inside BeePlayer",
			`beeplayer.transcript.getCurrentCue().text`:                             "Inside BeePlayer",
			`beeplayer.mpv.shaders.register("preview","@plugin/shaders/test.glsl")`: "preview",
		} {
			got, e := i.Eval(js)
			if e != nil || got != want {
				t.Fatal(js, got, e)
			}
		}
		// Then only bundled assets are accepted, and unload removes their copies.
		if _, e := i.Eval(`beeplayer.mpv.shaders.register("other","../other.glsl")`); e == nil {
			t.Fatal("accepted external shader")
		}
		_, e := i.Eval(`beeplayer.transcript.registerProvider({id:"notes",getCues:()=>[{id:"1",startMs:0,endMs:3000,text:"ASR"}]})
             beeplayer.transcript.setTranslations({"1":"Translation"})`)
		checkPluginE2E(t, e)
		checkPluginE2E(t, core.AttachPluginHost(id))
		if v, e := a.evalPlugin(id, core.Label(), `beeplayer.transcript.getCurrentCue({providerId:"notes"}).translations`); e != nil || v != "Translation" {
			t.Fatal(v, e)
		}
		shader := a.pluginHosts.find(id, "shader", "preview", "global")
		if shader == nil {
			t.Fatal("missing shader")
		}
		file := str(shader.data)
		if _, e := os.Stat(file); e != nil {
			t.Fatal(e)
		}
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		if _, e := os.Stat(file); !os.IsNotExist(e) {
			t.Fatal("temporary shader left behind", e)
		}
	})
}
