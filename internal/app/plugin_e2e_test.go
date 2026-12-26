package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Surface: plugin package, player and UI host integration.
func TestPluginMenuLive(t *testing.T) {
	t.Run("user refreshes a registered plugin menu", func(t *testing.T) {
		// Given a real application menu registry and a plugin with an existing submenu.
		a, err := NewApplication(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Shutdown() })
		root := t.TempDir()
		const key = "org.example.live:player-1"
		_, _, _, host := a.makePluginHosts(plugin.Manifest{Identifier: "org.example.live"}, root, "player-1")
		i, err := plugin.NewInstance(plugin.InstanceOptions{Root: root, Menu: host})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = i.Close() })
		if _, err := i.Eval(`
			globalThis.entry = iina.menu.item("Before");
			entry.addSubMenuItem(iina.menu.item("Old child"));
			iina.menu.addItem(entry);
		`); err != nil {
			t.Fatal(err)
		}
		// When the plugin changes all public properties and refreshes the menu.
		if _, err := i.Eval(`
			entry.title = "After";
			entry.selected = true;
			entry.enabled = false;
			entry.keyBinding = "Meta+p";
			entry.items.splice(0, 1, iina.menu.item("Replacement"));
			entry.addSubMenuItem(iina.menu.item("Appended"));
			iina.menu.forceUpdate();
		`); err != nil {
			t.Fatal(err)
		}
		// Then the registry exposes one updated tree with no stale children.
		items := a.PluginMenus.ItemsFor(key)
		if len(items) != 1 || items[0].Title != "After" || !items[0].Checked || items[0].Enabled || items[0].KeyBinding != "Meta+p" ||
			len(items[0].Children) != 2 || items[0].Children[0].Title != "Replacement" ||
			items[0].Children[1].Title != "Appended" {
			t.Fatalf("live menu = %+v", items)
		}
	})
}

const nativePluginTest = "BEEPLAYER_NATIVE_PLUGIN_E2E"

// Launch the real MyGo event loop on the process's main thread.
func TestMain(m *testing.M) {
	if os.Getenv(storageDesktopTest) == "1" {
		os.Exit(apptest.Run(m))
	}
	if os.Getenv(nativePluginTest) != "1" {
		os.Exit(m.Run())
	}
	if err := registerSurfacePages(); err != nil {
		panic(err)
	}
	if err := registerPluginPages(); err != nil {
		panic(err)
	}
	code := make(chan int, 1)
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		go func() {
			code <- m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(<-code)
}

func TestCommunityPluginE2E(t *testing.T) {
	const iina = "/Applications/IINA.app/Contents"
	const ytdl = "io.iina.ytdl"
	const opensub = "io.iina.opensub"
	const companion = "org.beeplayer.plugin-integration"
	useBundledLibMPV(t)
	ytdlPackage := iina + "/Resources/plugins/iina-plugin-ytdl-0.9.10.iinaplgz"
	subPackage := iina + "/Resources/plugins/iina-plugin-opensub-0.9.6.iinaplgz"
	for _, path := range []string{ytdlPackage, subPackage, iina + "/MacOS/youtube-dl"} {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skipf("IINA integration dependency unavailable: %s", path)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv(nativePluginTest) != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCommunityPluginE2E$", "-test.v", "-test.timeout=75s")
		cmd.Env = append(os.Environ(), nativePluginTest+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("native plugin integration: %v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}

	t.Run("user plays online media and downloads subtitles with IINA plugins", func(t *testing.T) {
		// Given official IINA packages, libmpv and a local media/subtitle service.
		t.Setenv("PATH", iina+"/MacOS"+string(os.PathListSeparator)+os.Getenv("PATH"))
		lib, err := mpv.LoadLibrary()
		checkPluginE2E(t, err)
		a, err := NewApplication(t.TempDir())
		checkPluginE2E(t, err)
		t.Cleanup(func() { _ = a.Shutdown() })
		a.Players.Deps.NewMPV = func() *mpv.Controller { return mpv.NewNativeController(lib) }
		a.Players.Deps.Hardware = nil
		a.Players.Deps.YTDLP = nil
		checkPluginE2E(t, a.Config.Set(config.KeyYtdlEnabled, false))
		a.Actions.RenderPluginOverlay = a.renderPluginOverlays
		a.uiReady = true
		core := a.Players.NewPlayerCoreWithOptions(map[string]string{"ao": "null", "pause": "yes"})
		var session *PlayerSession
		mygo.RunOnMain(func() {
			session = a.session(core)
			session.Main.Open()
		})
		main := session.Main
		defer session.Sidebar.Close()
		defer main.Window().Close()
		baseline := runtime.NumGoroutine()
		checkPluginE2E(t, core.Start())
		a.Menu = menu.New(menu.MenuDeps{Manager: a.Players, Config: a.Config, Plugins: a.Plugins, PluginMenus: a.PluginMenus})

		const subtitleText = "1\n00:00:00,000 --> 00:00:01,000\nHello from BeePlayer!\n"
		const mediaTitle = "BeePlayer integration tone"
		started := make(chan struct{}, 8)
		canceled := make(chan struct{}, 8)
		mux := http.NewServeMux()
		mux.HandleFunc("GET /media", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, "<title>%s</title><audio controls src='/tone.wav'></audio>", mediaTitle)
		})
		mux.HandleFunc("GET /tone.wav", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/wav")
			http.ServeContent(w, r, "tone.wav", time.Time{}, bytes.NewReader(pluginE2EWave()))
		})
		mux.HandleFunc("GET /api/v1/subtitles", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("query") != mediaTitle || r.URL.Query().Get("languages") != "en" {
				http.Error(w, "unexpected search parameters", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"attributes":{"files":[{"file_id":42,"file_name":"tone.en.srt"}]}}]}`)
		})
		mux.HandleFunc("POST /api/v1/download", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				ID int `json:"file_id"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.ID != 42 {
				http.Error(w, "unknown subtitle", http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"link": "http://" + r.Host + "/tone.en.srt"})
		})
		mux.HandleFunc("GET /tone.en.srt", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, subtitleText)
		})
		mux.HandleFunc("GET /pending", func(w http.ResponseWriter, r *http.Request) {
			started <- struct{}{}
			<-r.Context().Done()
			canceled <- struct{}{}
		})
		server := httptest.NewServer(mux)
		defer server.Close()

		archive := packPluginE2E(t, companion, server.URL)
		for id, pkg := range map[string]string{ytdl: ytdlPackage, opensub: subPackage, companion: archive} {
			p, err := a.Plugins.InstallPackage(pkg)
			checkPluginE2E(t, err)
			if p.Manifest.Identifier != id || p.Enabled {
				t.Fatalf("installed plugin = %+v", p)
			}
			checkPluginE2E(t, a.Plugins.Enable(id))
			checkPluginE2E(t, core.AttachPlugin(id))
		}
		instanceFor := func(id string) *plugin.Instance {
			t.Helper()
			for _, instance := range a.Plugins.InstancesForPlayer(core.Label()) {
				if got, _ := instance.Eval(`globalThis.fixtureID`); got == id {
					return instance
				}
			}
			t.Fatalf("plugin %s missing for %s", id, core.Label())
			return nil
		}
		fixture := instanceFor(companion)
		if len(a.Plugins.InstancesForPlayer(core.Label())) != 3 || len(a.Plugins.InstancesForPlayer("another-player")) != 0 {
			t.Fatal("plugin instances are incorrectly scoped")
		}

		// When the user opens a URL that only the Online Media plugin can resolve.
		loaded := make(chan struct{}, 1)
		unsubscribe := core.Subscribe(func(name string, _ ...any) {
			if name == "mpv.file-loaded" {
				select {
				case loaded <- struct{}{}:
				default:
				}
			}
		})
		defer unsubscribe()
		checkPluginE2E(t, core.MPV.LoadFile("ytdl://"+server.URL+"/media"))
		select {
		case <-loaded:
		case <-time.After(20 * time.Second):
			for _, inst := range a.Plugins.InstancesForPlayer(core.Label()) {
				t.Logf("plugin logs: %+v", inst.Logs())
			}
			t.Fatal("official Online Media plugin did not open the resolved stream")
		}
		// Then libmpv has decoded the served WAV after the plugin's executable and hook ran.
		rewroteStream := false
		for _, inst := range a.Plugins.InstancesForPlayer(core.Label()) {
			for _, entry := range inst.Logs() {
				rewroteStream = rewroteStream || entry.Message == "streamurl: "+server.URL+"/tone.wav"
			}
		}
		if !rewroteStream {
			t.Fatal("official plugin did not report rewriting the stream URL")
		}
		if duration, err := core.GetNumber("duration"); err != nil || duration != 2 {
			t.Fatalf("rewritten stream duration = %v, %v", duration, err)
		}

		official, ok := a.Subtitles.Get("plugin:" + opensub + ":open-sub")
		if !ok {
			t.Fatal("official OpenSubtitles provider was not registered")
		}
		// OpenSubtitles delegates its search UI to the sidebar; the companion exercises
		// the HTTP API and candidate return path against a local service.
		items, err := official.Search(context.Background(), subtitle.SearchRequest{Query: mediaTitle})
		checkPluginE2E(t, err)
		if len(items) != 0 {
			t.Fatalf("custom OpenSubtitles sidebar unexpectedly returned candidates: %+v", items)
		}
		waitForPlugin(t, "local subtitle provider registration", func() bool {
			_, ok := a.Subtitles.Get("plugin:" + companion + ":local-opensub")
			return ok
		})
		provider, ok := a.Subtitles.Get("plugin:" + companion + ":local-opensub")
		if !ok {
			t.Fatal("local subtitle provider was not registered")
		}
		candidates, err := provider.Search(context.Background(), subtitle.SearchRequest{Query: mediaTitle, Languages: []string{"en"}})
		checkPluginE2E(t, err)
		if len(candidates) != 1 || candidates[0].Name != "tone.en.srt" {
			t.Fatalf("subtitle search = %+v", candidates)
		}
		files, err := provider.Download(context.Background(), candidates[0])
		checkPluginE2E(t, err)
		if len(files) != 1 || files[0].Name != "tone.en.srt" || string(files[0].Data) != subtitleText {
			t.Fatalf("subtitle download = %+v", files)
		}

		// Keyboard dispatch uses the normal Core entry point. Mouse and wheel use the
		// same manager ordering through the typed player bridge.
		var handled bool
		mygo.RunOnMain(func() { handled = core.HandleKeyEvent("F8") })
		if !handled || !core.DispatchPluginInput(plugin.InputEvent{Type: "mouseDown", Key: "*mouse"}) {
			t.Fatal("plugin failed to intercept player input")
		}
		assertPluginEval(t, fixture, `trace.join(",")`, "key-first,key-stop,mouse")
		itemsFor := func() []plugin.MenuItem { return a.PluginMenus.ItemsFor(companion + ":" + core.Label()) }
		menu := itemsFor()
		if len(menu) != 1 || menu[0].Title != "Input intercepted" || !menu[0].Checked ||
			menu[0].KeyBinding != "Meta+p" || len(menu[0].Children) != 1 || menu[0].Children[0].Title != "Current input" {
			t.Fatalf("changed plugin menu = %+v", menu)
		}

		// Each real WebView replies to a plugin message and persists the reply.
		assertPluginEval(t, fixture, `openViews(); true`, true)
		waitForPlugin(t, "all three WebViews to reply", func() bool {
			v, _ := fixture.Eval(`Object.keys(replies).sort().map(key => replies[key]).join(",")`)
			return v == "overlay:7,sidebar:7,window:7"
		})
		assertPluginEval(t, fixture, `iina.preferences.get("lastReply")`, "overlay:7,sidebar:7,window:7")

		// Reload with timers, an active socket, a pending request and an mpv hook.
		for cycle := 0; cycle < 3; cycle++ {
			fixture = instanceFor(companion)
			assertPluginEval(t, fixture, `startWork(); true`, true)
			waitForPluginSignal(t, "pending HTTP request", started)
			// Hold a real mpv load inside the plugin until this instance is torn down.
			checkPluginE2E(t, core.MPV.LoadFile(server.URL+"/tone.wav"))
			waitForPlugin(t, "the mpv hook to suspend loading", func() bool {
				v, _ := fixture.Eval(`globalThis.loadSuspended`)
				return v == true
			})
			address, err := fixture.WebSocketAddr()
			checkPluginE2E(t, err)
			socket := openPluginE2ESocket(t, address)
			if cycle == 2 {
				checkPluginE2E(t, a.Plugins.Disable(companion))
			} else {
				checkPluginE2E(t, a.Plugins.Reload(companion))
				assertPluginEval(t, instanceFor(companion), `iina.preferences.get("lastReply")`, "overlay:7,sidebar:7,window:7")
			}
			waitForPluginSignal(t, "canceled HTTP request", canceled)
			waitForPluginSignal(t, "mpv load to resume after unloading its hook", loaded)
			_, err = socket.Read(make([]byte, 1))
			_ = socket.Close()
			if err != io.EOF {
				t.Fatalf("WebSocket client did not close after unload: %v", err)
			}
		}
		if len(itemsFor()) != 0 {
			t.Fatal("plugin menu survived unload")
		}
		if _, ok := a.Subtitles.Get("plugin:" + companion + ":local-opensub"); ok {
			t.Fatal("plugin subtitle provider survived unload")
		}
		checkPluginE2E(t, a.Shutdown())
		main.Window().Close()
		server.Close()
		if !awaitPluginCondition(8*time.Second, func() bool { return runtime.NumGoroutine() <= baseline }) {
			var stacks bytes.Buffer
			_ = pprof.Lookup("goroutine").WriteTo(&stacks, 2)
			t.Fatalf("goroutines after unload = %d, baseline = %d\n%s", runtime.NumGoroutine(), baseline, &stacks)
		}
	})
}

func checkPluginE2E(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertPluginEval(t *testing.T, i *plugin.Instance, js string, want any) {
	t.Helper()
	got, err := i.Eval(js)
	if err != nil || got != want {
		t.Fatalf("%s = %v, %v; want %v", js, got, err, want)
	}
}

func awaitPluginCondition(timeout time.Duration, ready func() bool) bool {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for !ready() {
		select {
		case <-tick.C:
		case <-deadline.C:
			return false
		}
	}
	return true
}

func waitForPlugin(t *testing.T, reason string, ready func() bool) {
	t.Helper()
	if !awaitPluginCondition(10*time.Second, ready) {
		t.Fatalf("timed out waiting for %s", reason)
	}
}

func waitForPluginSignal(t *testing.T, reason string, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", reason)
	}
}

func pluginE2EWave() []byte {
	const samples = 16000
	data := make([]byte, 44+samples*2)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 8000)
	binary.LittleEndian.PutUint32(data[28:], 16000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], samples*2)
	return data
}

func openPluginE2ESocket(t *testing.T, address string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, 2*time.Second)
	checkPluginE2E(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	checkPluginE2E(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	_, err = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", address)
	checkPluginE2E(t, err)
	var header strings.Builder
	octet := make([]byte, 1)
	for !strings.HasSuffix(header.String(), "\r\n\r\n") && header.Len() < 4096 {
		_, err := io.ReadFull(conn, octet)
		checkPluginE2E(t, err)
		header.WriteByte(octet[0])
	}
	if !strings.HasPrefix(header.String(), "HTTP/1.1 101 ") {
		t.Fatalf("WebSocket upgrade: %s", header.String())
	}
	return conn
}

func packPluginE2E(t *testing.T, id, base string) string {
	t.Helper()
	files := map[string]string{
		"Info.json": fmt.Sprintf(`{"name":"Local subtitle and UI integration","identifier":%q,"version":"1","author":{"name":"BeePlayer"},"entry":"main.js","permissions":["file-system","network-request","video-overlay"],"allowedDomains":["127.0.0.1"],"sidebarTab":{"name":"Integration"},"preferencesPage":"preferences.html","subtitleProviders":[{"id":"local-opensub","name":"Local OpenSubtitles"}]}`, id),
		"provider.mjs": `
			export function register(base) {
				iina.subtitle.registerProvider("local-opensub", {
					async search({query, languages}) {
						const res = await iina.http.get(base + "/api/v1/subtitles", {params: {query, languages: languages.join(",")}});
						return res.data.data.map(({attributes}) => {
							const file = attributes.files[0];
							return iina.subtitle.item(file, {name: file.file_name});
						});
					},
					async download({data}) {
						const {data: {link}} = await iina.http.post(base + "/api/v1/download", {data: {file_id: data.file_id}});
						const path = "@tmp/" + data.file_name;
						await iina.http.download(link, path);
						return [path];
					}
				});
			}
		`,
		"endpoint.js": fmt.Sprintf(`module.exports = %q;`, base),
		"main.js": fmt.Sprintf(`
			const base = require("./endpoint.js");
			globalThis.fixtureID = %q;
			import("./provider.mjs").then(module => module.register(base));
			globalThis.trace = [];
			const entry = iina.menu.item("Before");
			iina.menu.addItem(entry);
			iina.input.onKeyDown("F8", () => trace.push("key-low"), iina.input.PRIORITY_LOW);
			iina.input.onKeyDown("F8", () => { trace.push("key-first"); }, {priority: 210});
			iina.input.onKeyDown("F8", () => {
				trace.push("key-stop");
				entry.title = "Input intercepted";
				entry.selected = true;
				entry.keyBinding = "Meta+p";
				entry.items = [iina.menu.item("Current input")];
				iina.menu.forceUpdate();
				return true;
			}, iina.input.PRIORITY_HIGH);
			iina.input.onMouseDown(iina.input.MOUSE, () => { trace.push("mouse"); return true; });
			globalThis.replies = {};
			globalThis.openViews = () => {
				for (const [name, view] of Object.entries({overlay:iina.overlay,sidebar:iina.sidebar,window:iina.standaloneWindow})) {
					view.onMessage("ready", () => view.postMessage("ping", {value:7}));
					view.onMessage("pong", data => {
						replies[name] = data;
						if (Object.keys(replies).length === 3) {
							iina.preferences.set("lastReply", Object.values(replies).sort().join(","));
							iina.preferences.sync();
						}
					});
					view.loadFile(name + ".html");
					if (name === "window") view.open(); else view.show();
				}
			};
			let suspendLoad = false;
			iina.mpv.addHook("on_load", 80, async next => {
				if (!suspendLoad) {
					next();
					return;
				}
				globalThis.loadSuspended = true;
				await new Promise(() => {});
			});
			globalThis.startWork = () => {
				suspendLoad = true;
				setInterval(() => {}, 60000);
				setTimeout(() => {}, 60000);
				iina.ws.createServer({port:0, host:"127.0.0.1"});
				iina.ws.startServer();
				iina.http.get(base + "/pending").catch(() => {});
			};
		`, id),
		"preferences.html": `<!doctype html><label>Language <input name="languages"></label>`,
	}
	for _, name := range []string{"overlay", "sidebar", "window"} {
		files[name+".html"] = fmt.Sprintf(`<!doctype html><title>%s</title><script>
			iina.onMessage("ping", ({value}) => iina.postMessage("pong", %q + ":" + value));
			iina.postMessage("ready");
		</script>`, name, name)
	}
	root := t.TempDir()
	for name, data := range files {
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, name), []byte(data), 0600))
	}
	pkg := filepath.Join(t.TempDir(), "integration.iinaplgz")
	checkPluginE2E(t, plugin.PackPlugin(root, pkg))
	return pkg
}

func TestPluginV2Native(t *testing.T) {
	if os.Getenv(nativePluginTest) != "1" {
		t.Skip("requires the native MyGo event loop")
	}
	t.Run("user inspects a live WebView and captures its window over local IPC", func(t *testing.T) {
		// Given a linked WebView plugin with a separate JS asset and a real native window.
		const id = "org.example.native"
		dir := t.TempDir()
		root := installV2(t, dir, id, true, map[string]any{"permissions": []string{"ui-windows", "ui-slots"}}, `
 beeplayer.windows.create({id:"demo",title:"BeePlayer native integration",width:480,height:320,surface:{mode:"webview",entry:"demo.html"}})`)
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "demo.html"), []byte(`<!doctype html><h1>BeePlayer</h1><script src="demo.js"></script>`), 0600))
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "demo.js"), []byte(`console.error("native webview message")
            Promise.reject(new Error("rejected promise"))
            setTimeout(()=>{throw new Error("uncaught failure")},0)`), 0600))
		a := v2App(t, dir, id)
		socketDir, err := os.MkdirTemp("", "bp-")
		checkPluginE2E(t, err)
		defer func() { mygo.RunOnMain(func() { _ = a.Shutdown() }); _ = os.RemoveAll(socketDir) }()
		endpoint := filepath.Join(socketDir, "dev.sock")
		a.IPC, err = ipc.Listen(endpoint, func(_ context.Context, req ipc.OpenRequest, _ io.Reader) (ipc.Session, error) {
			return a.openRequest(req)
		})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.registerDevIPC())
		mygo.RunOnMain(func() { a.uiReady = true; a.pluginHosts.enableNative() })
		client := ipc.Client{Endpoint: endpoint}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		// When the page reports an error and the developer opens the dedicated tool.
		waitForPlugin(t, "native WebView console", func() bool {
			return len(a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: "webview.console", Contains: "native webview message"})) > 0
		})
		for _, msg := range []string{"rejected promise", "uncaught failure"} {
			waitForPlugin(t, msg, func() bool {
				return len(a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: "webview.error", Contains: msg})) > 0
			})
		}
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "demo.js"), []byte(`console.info("updated webview")`), 0600))
		_, err = client.DevCall(ctx, ipc.DevRequest{Method: "reload", PluginID: id, Params: json.RawMessage(`{"mode":"soft"}`)})
		checkPluginE2E(t, err)
		waitForPlugin(t, "reloaded WebView", func() bool {
			return len(a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: "webview.console", Contains: "updated webview"})) > 0
		})
		_, err = client.DevCall(ctx, ipc.DevRequest{Method: "open", PluginID: id, Params: json.RawMessage(`{"target":"devtool:org.example.native"}`)})
		checkPluginE2E(t, err)
		// Then the screenshot is an actual window PNG, not an empty placeholder.
		for _, name := range []string{"plugin:" + id + ":demo", "devtool:" + id} {
			path := filepath.Join(dir, "shot.png")
			params, _ := json.Marshal(ipc.DevScreenshotParams{Window: name, Out: path})
			_, err = client.DevCall(ctx, ipc.DevRequest{Method: "screenshot", PluginID: id, Params: params})
			checkPluginE2E(t, err)
			data, err := os.ReadFile(path)
			checkPluginE2E(t, err)
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			checkPluginE2E(t, err)
			if cfg.Width < 400 || cfg.Height < 300 {
				t.Fatalf("window dimensions %dx%d", cfg.Width, cfg.Height)
			}
		}
	})
}
