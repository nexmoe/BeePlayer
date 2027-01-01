package plugin_test

import (
	"encoding/binary"
	"fmt"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/app"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func evalEquals(t *testing.T, i *plugin.Instance, source string, want any) {
	t.Helper()
	got, err := i.Eval(source)
	if err != nil || got != want {
		t.Fatalf("%s = %v, %v; want %v", source, got, err, want)
	}
}

func packIntegrationPlugin(t *testing.T, id, main string) string {
	t.Helper()
	dir := t.TempDir()
	info := fmt.Sprintf(`{"beeplayerApiVersion":1,"name":%q,"identifier":%q,"version":"1","author":{"name":"BeePlayer"},"entry":"main.js","sidebarTab":{"name":"Test Plugin"},"permissions":["file-system","video-overlay","show-alert"]}`, id, id)
	for name, contents := range map[string]string{"Info.json": info, "main.js": main, "page.html": "<!doctype html><p>Plugin</p>"} {
		requireNoError(t, os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600))
	}
	f := filepath.Join(t.TempDir(), id+".beeplugin")
	requireNoError(t, plugin.PackPlugin(dir, f))
	return f
}

func TestPlayerPluginContracts(t *testing.T) {
	t.Run("user switches player-scoped plugin listeners and menus", func(t *testing.T) {
		// Given two installed plugins for one player and a competing binding on another.
		a, err := app.NewApplication(t.TempDir())
		requireNoError(t, err)
		t.Cleanup(func() { _ = a.Shutdown() })
		first := player.NewCore(1, player.CoreDeps{})
		second := player.NewCore(2, player.CoreDeps{})
		const high = "org.example.zhigh"
		const low = "org.example.alow"
		packages := map[string]string{
			low: packIntegrationPlugin(t, low, `
				globalThis.keys = [];
				beeplayer.input.onKeyUp("F4", () => { keys.push("low"); return true; }, beeplayer.input.PRIORITY_LOW);
				beeplayer.input.onMouseUp(beeplayer.input.MOUSE, () => { keys.push("up"); return true; });
			`),
			high: packIntegrationPlugin(t, high, `
				globalThis.keys = [];
				const {input, menu, overlay, sidebar, standaloneWindow:win} = beeplayer;
				input.onKeyUp("F4", () => { keys.push("high"); return true; }, input.PRIORITY_HIGH);
				input.onMouseDrag(input.RIGHT_MOUSE, () => { keys.push("drag"); return true; }, input.PRIORITY_NORMAL);
				const item = menu.item("Play", self => {self.title = "Playing"; menu.forceUpdate();},
					{selected:true, enabled:true, keyBinding:"Meta+p"});
				menu.addItem(item);
				menu.addItem(menu.separator());
				beeplayer.event.on("mpv.file-loaded", name => beeplayer.console.log("Loaded", name));
				overlay.loadFile("page.html");
				overlay.simpleMode();
				overlay.setStyle("p{color:white}");
				overlay.setContent("<p>Hello</p>");
				overlay.setOpacity(0.5); overlay.setClickable(true); overlay.show();
				sidebar.loadFile("page.html"); sidebar.show();
				win.loadFile("page.html"); win.setFrame(10,20,640,360);
				win.setProperty({title:"Inspector",resizable:true}); win.open();
				win.onMessage("request", () => win.postMessage("response", {title:"Inspector"}));
			`),
		}
		for id, path := range packages {
			p, err := a.Plugins.InstallPackage(path)
			requireNoError(t, err)
			if p.Manifest.Identifier != id || !p.Available() {
				t.Fatalf("package state: %+v", p)
			}
			if _, err := a.Plugins.InstallPackage(path); err == nil {
				t.Fatal("duplicate package replaced installed plugin")
			}
			requireNoError(t, a.Plugins.PrepareInstalled(id))
			requireNoError(t, a.Plugins.AddPlayer(id, first))
		}
		requireNoError(t, a.Plugins.AddPlayer(low, second))
		if tabs := a.Plugins.SidebarTabPlugins(); len(tabs) != 2 {
			t.Fatalf("sidebar plugins = %d", len(tabs))
		}
		instances := a.Plugins.InstancesForPlayer(first.Label())
		if len(instances) != 2 {
			t.Fatalf("player plugins = %d", len(instances))
		}
		lowInstance, highInstance := instances[0], instances[1]

		// When the same key is released on each player, then the highest local listener wins.
		key := plugin.InputEvent{Type: "keyUp", Key: "f4"}
		if !a.Plugins.DispatchInput(first.Label(), key) || !a.Plugins.DispatchInput(second.Label(), key) ||
			a.Plugins.DispatchInput("missing", key) {
			t.Fatal("unexpected player input propagation")
		}
		evalEquals(t, highInstance, `keys.join(",")`, "high")
		evalEquals(t, lowInstance, `keys.join(",")`, "")
		evalEquals(t, a.Plugins.InstancesForPlayer(second.Label())[0], `keys.join(",")`, "low")
		for _, ev := range []plugin.InputEvent{{Type: "mouseUp", Key: "*mouse"}, {Type: "mouseDrag", Key: "*rightMouse"}} {
			if !a.Plugins.DispatchInput(first.Label(), ev) {
				t.Fatalf("%+v was not handled", ev)
			}
		}
		evalEquals(t, highInstance, `keys.join(",")`, "high,drag")
		evalEquals(t, lowInstance, `keys.join(",")`, "up")

		// The menu action can update the currently published entry and remove its separator.
		menuKey := high + ":" + first.Label()
		menu := a.PluginMenus.ItemsFor(menuKey)
		if len(menu) != 2 || menu[0].Title != "Play" || !menu[1].Separator || menu[0].Action == nil {
			t.Fatalf("initial menu = %+v", menu)
		}
		menu[0].Action()
		evalEquals(t, highInstance, `beeplayer.menu.items()[0].title`, "Playing")
		evalEquals(t, highInstance, `beeplayer.menu.removeAt(9)`, false)
		evalEquals(t, highInstance, `beeplayer.menu.removeAt(1)`, true)
		if menu = a.PluginMenus.ItemsFor(menuKey); len(menu) != 1 || menu[0].Title != "Playing" {
			t.Fatalf("updated menu = %+v", menu)
		}
		evalEquals(t, highInstance, `(() => {
			const item = beeplayer.menu.items()[0];
			item.items.push(item);
			try { beeplayer.menu.forceUpdate(); } catch (e) { return e.message; }
		})()`, "recursive menu")
		if menu = a.PluginMenus.ItemsFor(menuKey); len(menu) != 1 || menu[0].Title != "Playing" {
			t.Fatalf("invalid edit changed published menu: %+v", menu)
		}
		evalEquals(t, highInstance, `beeplayer.menu.removeAllItems(); beeplayer.menu.items().length`, int64(0))

		// The devtool observes the player's file event and can detach its subscription.
		lines := make(chan plugin.LogEntry, 1)
		unsubscribe, err := a.Plugins.SubscribeLogs(high, first.Label(), func(line plugin.LogEntry) { lines <- line })
		requireNoError(t, err)
		highInstance.EmitEvent("mpv.file-loaded", "movie")
		evalEquals(t, highInstance, `beeplayer.overlay.hide(); beeplayer.sidebar.hide(); beeplayer.standaloneWindow.close(); beeplayer.standaloneWindow.isOpen()`, false)
		unsubscribe()
		select {
		case line := <-lines:
			if line.Message != "Loaded movie" {
				t.Fatalf("devtool message = %+v", line)
			}
		default:
			t.Fatal("file-loaded event missing from devtool")
		}
		requireNoError(t, a.Plugins.RemovePlayer(high, first.Label()))
		if !a.Plugins.DispatchInput(first.Label(), key) {
			t.Fatal("remaining plugin lost its key binding")
		}
		evalEquals(t, lowInstance, `keys.join(",")`, "up,low")
	})
}

func TestPluginControlsNativeMPV(t *testing.T) {
	t.Run("user controls playback and exposes a playlist command through a plugin", func(t *testing.T) {
		// Given the native player, local audio, and a script using the public APIs.
		const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skip("BeePlayer libmpv unavailable")
		} else {
			requireNoError(t, err)
		}
		lib, err := mpv.LoadLibrary(path)
		requireNoError(t, err)
		pm, err := plugin.NewManager(t.TempDir(), plugin.InstanceOptions{})
		requireNoError(t, err)
		t.Cleanup(func() { _ = pm.Close() })
		manager := player.NewManager(player.ManagerDeps{Plugins: pm, NewMPV: func() *mpv.Controller {
			return mpv.NewNativeController(lib)
		}})
		core := manager.NewPlayerCoreWithOptions(map[string]string{"ao": "null", "pause": "yes"})
		t.Cleanup(core.Shutdown)
		requireNoError(t, core.Start())
		const id = "org.example.playback"
		p, err := pm.InstallPackage(packIntegrationPlugin(t, id, `
			beeplayer.playlist.registerMenuItemBuilder(index => ({title: "Play item " + (index+1)}));
			beeplayer.event.on("mpv.file-loaded", () => {globalThis.loaded = true});
		`))
		requireNoError(t, err)
		requireNoError(t, pm.PrepareInstalled(p.Manifest.Identifier))
		requireNoError(t, core.AttachPlugin(id))
		i := pm.PlayerInstances(core.Label())[0]
		if plugins := pm.Plugins(); len(plugins) != 1 || plugins[0].Manifest.Identifier != id {
			t.Fatalf("discovered plugins = %+v", plugins)
		}

		wav := make([]byte, 44+32000)
		copy(wav, "RIFF")
		binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
		copy(wav[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(wav[16:], 16)
		binary.LittleEndian.PutUint16(wav[20:], 1)
		binary.LittleEndian.PutUint16(wav[22:], 1)
		binary.LittleEndian.PutUint32(wav[24:], 8000)
		binary.LittleEndian.PutUint32(wav[28:], 16000)
		binary.LittleEndian.PutUint16(wav[32:], 2)
		binary.LittleEndian.PutUint16(wav[34:], 16)
		copy(wav[36:], "data")
		binary.LittleEndian.PutUint32(wav[40:], 32000)
		file := filepath.ToSlash(filepath.Join(t.TempDir(), "audio.wav"))
		requireNoError(t, os.WriteFile(file, wav, 0600))
		loaded := make(chan struct{}, 1)
		off := core.Subscribe(func(name string, _ ...any) {
			if name == "mpv.file-loaded" {
				select {
				case loaded <- struct{}{}:
				default:
				}
			}
		})
		defer off()

		// When the plugin opens the file and sends playback commands, then both the
		// returned data and libmpv's real playback properties reflect the actions.
		_, err = i.Eval(fmt.Sprintf(`beeplayer.core.open(%q)`, file))
		requireNoError(t, err)
		select {
		case <-loaded:
		case <-time.After(5 * time.Second):
			t.Fatal("mpv did not load the plugin's file")
		}
		evalEquals(t, i, `beeplayer.mpv.getNumber("duration")`, int64(2))
		evalEquals(t, i, `beeplayer.mpv.getFlag("pause")`, true)
		evalEquals(t, i, `beeplayer.mpv.getString("path").endsWith("/audio.wav")`, true)
		evalEquals(t, i, `beeplayer.mpv.getString("unknown-property") === null && beeplayer.mpv.getNative("unknown-property") === null`, true)
		evalEquals(t, i, `beeplayer.mpv.getNumber("unknown-property") + Number(beeplayer.mpv.getFlag("unknown-property"))`, int64(0))
		evalEquals(t, i, `beeplayer.core.getVersion().mpv.startsWith("mpv")`, true)
		evalEquals(t, i, `beeplayer.core.setSpeed(1.5); beeplayer.mpv.getNumber("speed")`, 1.5)
		evalEquals(t, i, `beeplayer.core.seekTo(0.5); beeplayer.core.seek(0.25, false); beeplayer.core.getChapters().length`, int64(0))
		evalEquals(t, i, `beeplayer.core.resume(); beeplayer.core.pause(); beeplayer.mpv.getFlag("pause")`, true)
		evalEquals(t, i, fmt.Sprintf(`beeplayer.playlist.add([%q, %q], 0); beeplayer.mpv.getNative("playlist").length`, file, file), int64(3))
		waitPluginEval(t, i, `beeplayer.playlist.count()`, int64(3))
		evalEquals(t, i, `beeplayer.playlist.move(1,0)`, true)
		evalEquals(t, i, `beeplayer.playlist.remove([1,2])`, true)
		waitPluginEval(t, i, `beeplayer.playlist.count()`, int64(1))
		evalEquals(t, i, `beeplayer.mpv.command("set", ["speed","1.25"]); beeplayer.mpv.getNumber("speed")`, 1.25)
		evalEquals(t, i, `beeplayer.core.getHistory().length`, int64(0))
		entry, err := i.BuildPlaylistMenu(2)
		requireNoError(t, err)
		if item, ok := entry.(map[string]any); !ok || item["title"] != "Play item 3" {
			t.Fatalf("playlist integration menu = %+v", entry)
		}
		evalEquals(t, i, `beeplayer.core.stop(); true`, true)

		untrusted, err := plugin.NewInstance(plugin.InstanceOptions{Root: t.TempDir(), Player: core})
		requireNoError(t, err)
		t.Cleanup(func() { _ = untrusted.Close() })
		evalEquals(t, untrusted, `(() => {
			try { beeplayer.mpv.set("stream-open-filename", "other"); } catch(e) { return e.message; }
		})()`, "mpv option requires file-system permission")
		evalEquals(t, untrusted, `(() => {
			try { beeplayer.mpv.command("loadfile", ["other"]); } catch(e) { return e.message; }
		})()`, "mpv command requires file-system permission")
		evalEquals(t, i, `(() => {
			try { beeplayer.mpv.command("set", ["speed", 2]); } catch(e) { return e.message; }
		})()`, "command arguments must be strings")
	})
}

func waitPluginEval(t *testing.T, i *plugin.Instance, script string, want any) {
	t.Helper()
	until := time.NewTimer(5 * time.Second)
	defer until.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		got, err := i.Eval(script)
		requireNoError(t, err)
		if got == want {
			return
		}
		select {
		case <-tick.C:
		case <-until.C:
			t.Fatalf("%s = %v; want %v", script, got, want)
		}
	}
}

func TestPluginStartupRecovery(t *testing.T) {
	t.Run("user can retry a plugin whose entry aborted", func(t *testing.T) {
		// Given a plugin installed through the manager and an entry whose startup fails.
		a, err := app.NewApplication(t.TempDir())
		requireNoError(t, err)
		t.Cleanup(func() { _ = a.Shutdown() })
		core := player.NewCore(1, player.CoreDeps{})
		const id = "org.example.recover"
		p, err := a.Plugins.InstallPackage(packIntegrationPlugin(t, id, `
			beeplayer.menu.addItem(beeplayer.menu.item("Starting"));
			throw new Error("initialization failed");
		`))
		requireNoError(t, err)
		requireNoError(t, a.Plugins.PrepareInstalled(id))
		// When startup fails, then the player and registry do not expose its partial state.
		if err := a.Plugins.AddPlayer(id, core); err == nil {
			t.Fatal("invalid startup succeeded")
		}
		if len(a.Plugins.InstancesForPlayer(core.Label())) != 0 ||
			len(a.PluginMenus.ItemsFor(id+":"+core.Label())) != 0 {
			t.Fatal("partially started plugin survived")
		}
		if _, err := a.Plugins.SubscribeLogs(id, core.Label(), func(plugin.LogEntry) {}); err == nil {
			t.Fatal("failed instance can still be subscribed to")
		}
		requireNoError(t, os.WriteFile(filepath.Join(p.Root, "main.js"), []byte(`beeplayer.menu.addItem(beeplayer.menu.item("Ready"));`), 0600))
		requireNoError(t, a.Plugins.AddPlayer(id, core))
		if err := a.Plugins.AddPlayer(id, core); err == nil {
			t.Fatal("duplicate player attachment succeeded")
		}
		items := a.PluginMenus.ItemsFor(id + ":" + core.Label())
		if len(items) != 1 || items[0].Title != "Ready" {
			t.Fatalf("recovered menu = %+v", items)
		}
		requireNoError(t, a.Plugins.Close())
		if _, err := a.Plugins.InstallPackage(p.Root); err == nil {
			t.Fatal("closed manager accepted a package")
		}
	})
}
