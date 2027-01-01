package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/platform"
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
			globalThis.entry = beeplayer.menu.item("Before");
			entry.addSubMenuItem(beeplayer.menu.item("Old child"));
			beeplayer.menu.addItem(entry);
		`); err != nil {
			t.Fatal(err)
		}
		// When the plugin changes all public properties and refreshes the menu.
		if _, err := i.Eval(`
			entry.title = "After";
			entry.selected = true;
			entry.enabled = false;
			entry.keyBinding = "Meta+p";
			entry.items.splice(0, 1, beeplayer.menu.item("Replacement"));
			entry.addSubMenuItem(beeplayer.menu.item("Appended"));
			beeplayer.menu.forceUpdate();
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

// The developer tool normally remembers its position. Never restore a saved
// position or persist the offscreen preview in the user's window-state file.
type pluginPreviewState struct{}

func (pluginPreviewState) LoadWindowStates() (map[string]mygo.WindowState, error) { return nil, nil }
func (pluginPreviewState) SaveWindowStates(map[string]mygo.WindowState) error     { return nil }

func preparePluginPreview(tookFocus *atomic.Bool) {
	// MyGo reads and removes MYGO_DEV_BACKGROUND during package initialization.
	// Re-exec once so go test still owns the same PID, arguments and exit status.
	const marker = "BEEPLAYER_PLUGIN_PREVIEW_STARTED"
	if _, restarted := os.LookupEnv(marker); !restarted {
		exe, err := os.Executable()
		if err != nil {
			panic(err)
		}
		env := append(os.Environ(), marker+"=1", "MYGO_DEV_BACKGROUND=1")
		if err := syscall.Exec(exe, os.Args, env); err != nil {
			panic(err)
		}
	}
	os.Unsetenv(marker)
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnDidBecomeActive(func() { tookFocus.Store(true) })
	mygo.App.SetWindowStateStore(pluginPreviewState{})
	// OnWindowCreated runs before the first Show, including after a plugin reload.
	mygo.App.OnWindowCreated(func(win *mygo.Window) {
		win.OnFocus(func() { tookFocus.Store(true) })
		screen, left := platform.PreviewScreen(mygo.Screen.Displays())
		if screen.Bounds.Width > 0 {
			r := win.Bounds()
			p := platform.PreviewWindowPosition(screen, left, r.Width, r.Height)
			platform.ParkPreviewOnShow(win, p)
		}
	})
}

// Launch the real MyGo event loop on the process's main thread.
func TestMain(m *testing.M) {
	if os.Getenv(storageDesktopTest) == "1" {
		os.Exit(apptest.Run(m))
	}
	if os.Getenv(nativePluginTest) != "1" {
		os.Exit(m.Run())
	}
	var tookFocus atomic.Bool
	if runtime.GOOS == "darwin" {
		preparePluginPreview(&tookFocus)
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
	if tookFocus.Load() {
		fmt.Fprintln(os.Stderr, "native plugin tests took focus from the desktop")
		os.Exit(1)
	}
	os.Exit(<-code)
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
