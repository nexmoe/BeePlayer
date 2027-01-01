package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Surface: real application, plugin runtime, windows and authenticated local IPC.
func installV2(t *testing.T, dir, id string, dev bool, manifest map[string]any, script string) string {
	t.Helper()
	root := filepath.Join(dir, "plugins", id+plugin.PackageExtension)
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	if dev {
		link := filepath.Join(dir, "plugins", id+plugin.DevelopmentLinkSuffix)
		root = t.TempDir()
		if err := os.Symlink(root, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	manifest["name"] = id
	manifest["identifier"] = id
	manifest["entry"] = "main.js"
	manifest["author"] = map[string]string{"name": "Tester"}
	manifest["version"] = "1.0.0"
	manifest["beeplayerApiVersion"] = 2
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Info.json": string(data), "main.js": script} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func v2App(t *testing.T, dir string, ids ...string) *Application {
	t.Helper()
	if len(ids) > 0 {
		enabled := map[string]bool{}
		for _, id := range ids {
			enabled[id] = true
		}
		data, _ := json.Marshal(enabled)
		if err := os.WriteFile(filepath.Join(dir, "plugins", ".enabled.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := NewApplication(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.Secrets = config.NewMemorySecretsStore()
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return a
}

func TestPluginV2Startup(t *testing.T) {
	const id = "org.example.callback"
	t.Run("user completes OAuth without opening a player", func(t *testing.T) {
		// Given a lazy plugin awaiting its own callback.
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{"activationEvents": []string{"onDeepLink:oauth"}, "permissions": []string{"oauth-callback"}}, `beeplayer.routes.registerDeepLink("oauth", e=>{globalThis.received=e.params.code})`)
		a := v2App(t, dir, id)
		if a.Plugins.State(id) != plugin.StateReadyLazy {
			t.Fatal(a.Plugins.State(id))
		}
		for _, suffix := range []string{"../oauth", "oauth?code=1&code=2", "oauth%2fhidden", "oauth?code=%ZZ"} {
			if err := a.HandleURL("beeplayer://plugin/" + id + "/" + suffix); err == nil || a.Plugins.State(id) != plugin.StateReadyLazy {
				t.Fatalf("accepted invalid route %q", suffix)
			}
		}
		// When the browser returns to BeePlayer.
		if err := a.HandleURL("beeplayer://plugin/" + id + "/oauth?code=123"); err != nil {
			t.Fatal(err)
		}
		// Then only the plugin gets the decoded code.
		inst := a.Plugins.GlobalInstance(id)
		if inst == nil {
			t.Fatal("plugin did not activate")
		}
		if v, err := inst.Eval("received"); err != nil || v != "123" || len(a.Players.ListPlayerLabels()) != 0 {
			t.Fatalf("received %v, %v", v, err)
		}
	})
	t.Run("user recovers from a damaged plugin installation", func(t *testing.T) {
		// Given a manifest that cannot be parsed on normal startup.
		dir := t.TempDir()
		root := installV2(t, dir, id, false, map[string]any{}, "throw new Error()")
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "Info.json"), []byte("{"), 0600))
		// When the user requests a recovery launch.
		a, e := newApplication(dir, safeModeRequested([]string{"--safe-mode"}))
		checkPluginE2E(t, e)
		defer a.Shutdown()
		// Then no script or static contribution executes.
		if !a.Plugins.SafeMode || len(a.PluginSlots.Snapshot().Mutations) > 0 {
			t.Fatal("unsafe recovery launch")
		}
	})
	t.Run("user starts in safe mode and retains enabled preferences", func(t *testing.T) {
		// Given a plugin enabled on every startup.
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{}, `globalThis.started=true`)
		// When starting with the flag or environment switch.
		t.Setenv("BEEPLAYER_SAFE_MODE", "0")
		if !safeModeRequested([]string{"--safe-mode"}) || safeModeRequested([]string{"--", "--safe-mode"}) {
			t.Fatal("incorrect launch option handling")
		}
		if r, err := parseArguments([]string{"--safe-mode"}, "", false); err != nil || len(r.Files) != 0 {
			t.Fatalf("safe mode %v %v", r, err)
		}
		t.Setenv("BEEPLAYER_SAFE_MODE", "1")
		a := v2App(t, dir, id)
		// Then the script is skipped until a normal restart.
		if !a.Plugins.SafeMode || a.Plugins.GlobalInstance(id) != nil {
			t.Fatal("safe mode ran a plugin")
		}
		if err := a.Shutdown(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("BEEPLAYER_SAFE_MODE", "0")
		if v2App(t, dir).Plugins.GlobalInstance(id) == nil {
			t.Fatal("lost enabled preference")
		}
	})
}

func TestPluginV2Lazy(t *testing.T) {
	t.Run("user sees static contributions before opening each matching feature", func(t *testing.T) {
		// Given ten enabled entries including navigation, commands and OSC controls.
		dir := t.TempDir()
		var ids []string
		events := []string{"onWelcomeOpen", "onRoute:/discover", "onSlot:main.osc.right", "onCommand:bonus", "onPlayerOpen", "onScraperNeeded", "onSource:demo", "onSettingsOpen", "onDeepLink:oauth", "onRoute:/other"}
		for i, event := range events {
			id := fmt.Sprintf("org.example.lazy%d", i)
			ids = append(ids, id)
			contributions := map[string]any{}
			switch i {
			case 1:
				contributions["welcomeNav"] = []any{map[string]any{"id": "discover", "title": "$t:discover", "route": "/discover"}}
			case 2:
				contributions["oscControls"] = []any{map[string]any{"id": "spark", "title": "Show spark", "command": "spark"}}
			case 3:
				contributions["commands"] = []any{map[string]any{"id": "bonus", "title": "Bonus"}}
			}
			root := installV2(t, dir, id, false, map[string]any{"permissions": []string{"commands", "ui-slots"}, "activationEvents": []string{event}, "contributes": contributions}, `
 beeplayer.commands.register("spark",e=>e.action)
 beeplayer.commands.register("bonus",e=>e.action)
 `)
			if i == 1 {
				checkPluginE2E(t, os.Mkdir(filepath.Join(root, "locales"), 0700))
				checkPluginE2E(t, os.WriteFile(filepath.Join(root, "locales", "en.json"), []byte(`{"discover":"Custom Discover"}`), 0600))
				checkPluginE2E(t, os.WriteFile(filepath.Join(root, "locales", "ja.json"), []byte(`{"discover":"見つける"}`), 0600))
			}
		}
		a := v2App(t, dir, ids...)
		check := func(n int) {
			t.Helper()
			for i, id := range ids {
				if (a.Plugins.GlobalInstance(id) != nil) != (i < n) {
					t.Fatalf("after %d events %s is %s", n, id, a.Plugins.State(id))
				}
			}
		}
		if v := a.pluginHosts.pluginText(ids[1], "$t:discover", "ja"); v != "見つける" {
			t.Fatal(v)
		}
		if v := a.pluginHosts.pluginText(ids[1], "$t:discover", "ko"); v != "Custom Discover" {
			t.Fatal(v)
		}
		check(0)
		if muts := a.PluginSlots.Snapshot().Mutations; len(muts) != 3 {
			t.Fatalf("static slots %v", muts)
		}
		// When opening Welcome, a custom route, an OSC action, and a menu command.
		a.showWelcome()
		check(1)
		a.WelcomeWindow = a.newWelcomeWindow("test")
		a.WelcomeWindow.NavigatePluginRoute("/discover")
		check(2)
		for n, key := range []string{"spark", "bonus"} {
			got, err := a.pluginHosts.dispatch(t.Context(), pluginui.ActionEvent{PluginID: ids[n+2], Action: key, SurfaceID: key, TraceID: plugin.NewTraceID()}, "global")
			if err != nil || got != key {
				t.Fatalf("dispatch %s = %v, %v", key, got, err)
			}
			check(n + 3)
		}
		// Then opening the player and requesting services starts only their owners.
		s := a.session(a.Players.NewPlayerCore())
		defer s.Sidebar.Close()
		check(5)
		_ = a.HasScrapers()
		check(6)
		_, _ = a.sourceProvider(t.Context(), "demo")
		check(7)
		a.showSettings("general")
		check(8)
	})
}

func TestPluginV2Windows(t *testing.T) {
	t.Run("user sees a patched Welcome page, OSC, timeline, settings and devtool", func(t *testing.T) {
		// Given a real JS entry and schema-backed preferences.
		const id = "org.example.stage"
		dir := t.TempDir()
		manifest := map[string]any{}
		checkPluginE2E(t, json.Unmarshal([]byte(`{
 "permissions":["ui-slots","ui-modify","beeplayer-danmaku","theme-override","ui-windows","beeplayer-library","playback-read"],
 "activationEvents":["onPlayerOpen"],
 "settingsSchema":{"page":{"id":"example","title":"Example settings"},"sections":[{"id":"Display","title":"Display","items":[{"key":"border","type":"toggle","title":"Cobalt outline","default":true}]}]},
 "contributes":{"welcomeNav":[{"id":"discover","title":"Discover studio","route":"/discover","surface":{"mode":"sdui","id":"feed"}}],
 "oscControls":[{"id":"studio","title":"Studio OSC","command":"studio"}],
 "mainSidebarTabs":[{"id":"track","title":"Live chat","topLevel":true}],
 "themes":[{"id":"cobalt","label":"Cobalt","base":"dark"}],
 "slotMutations":[{"id":"custom","slot":"main.osc.bar","kind":"replace","surface":{"id":"bar","mode":"sdui"}}]}
 }`), &manifest))
		installV2(t, dir, id, false, manifest, `
 beeplayer.ui.render("feed",{type:"text",key:"headline",props:{text:"Starting"}})
 beeplayer.ui.patch("feed",[{op:"setProps",targetKey:"headline",props:{text:"Live studio"}}])
 beeplayer.stage.setTimelineSegments("intro",[{start:2,end:8,label:"Opening",color:"#00ff00"}])
 beeplayer.stage.setTimelineMarkers("notes",[{time:4,tooltip:"Cue"}])
 beeplayer.stage.setHUD("top-left","status",{type:"text",props:{text:"Online"}})
 beeplayer.danmaku.setVisible(true)
 beeplayer.danmaku.push([{time:3,text:"Live chat",mode:"top"}])
 beeplayer.library.registerDetailSection({id:"extra",title:"Details",surface:{mode:"sdui",id:"feed"}})
 beeplayer.library.registerDetailSection({id:"web",title:"Web",surface:{mode:"webview",entry:"details.html"}})
 beeplayer.windows.create({id:"notes",title:"Notes",surfaceId:"feed"})
 `)
		const rival = "org.example.rival"
		installV2(t, dir, rival, false, map[string]any{"permissions": []string{"ui-modify"}, "contributes": map[string]any{"slotMutations": []any{map[string]any{"slot": "main.osc.bar", "id": "alternate", "kind": "replace"}}}}, "")
		a := v2App(t, dir, id, rival)
		a.PluginSDUI.SetBatchInterval(0)
		if _, ok := a.PluginSlots.Snapshot().Conflicts["main.osc.bar"]; !ok {
			t.Fatal("missing replacement conflict")
		}
		a.PluginSlots.SetUserReplaceWinner("main.osc.bar", id)
		if m := a.PluginSlots.ResolveSlot("main.osc.bar", nil, nil).ReplacedBy; m == nil || m.PluginID != id {
			t.Fatalf("override %v", m)
		}
		a.PluginSlots.ResetSlotOverride("main.osc.bar")
		a.showSettings("example")
		if hits := a.SettingsWindow.Search("Cobalt outline"); len(hits) != 1 || hits[0].PageID != "example" {
			t.Fatalf("settings search %v", hits)
		}
		// When opening a player and the custom page.
		core := a.Players.NewPlayerCore()
		core.Info.Update(func(s *player.Snapshot) {
			s.Title = "Sample"
			s.Duration = 120
			s.Position = 3
			s.VideoWidth = 1920
			s.VideoHeight = 1080
		})
		s := a.session(core)
		defer s.Sidebar.Close()
		if a.Plugins.State(id) != plugin.StateActive {
			t.Fatalf("activation: %+v", a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id}))
		}
		if got := s.Stage.SegmentsAt(4); len(got) != 1 || got[0].Label != "Opening" {
			t.Fatalf("segments %v", got)
		}
		if mark, ok := s.Stage.MarkerNear(4, 0.1); !ok || mark.Tooltip != "Cue" {
			t.Fatalf("marker %v", mark)
		}
		if got := s.Stage.HUDItems(pluginui.HUDTopLeft); len(got) != 1 {
			t.Fatalf("HUD %v", got)
		}
		if frame := s.Stage.Danmaku().Frame(3.1, 960, 540); len(frame) == 0 || frame[0].Comment.Text != "Live chat" {
			t.Fatalf("frame %+v", frame)
		}
		if w := a.PluginWindows.WindowsByPlugin(id); len(w) != 1 || w[0].Spec.SurfaceID != "feed" {
			t.Fatalf("window %v", w)
		}
		if sections := a.welcomeDetailSections(nil); len(sections) != 2 || sections[0].SurfaceID != "feed" || sections[1].Entry != "details.html" {
			t.Fatalf("sections %v", sections)
		}
		// Then the integrated views expose the new controls and updated page content.
		a.WelcomeWindow = a.newWelcomeWindow("test")
		a.WelcomeWindow.NavigatePluginRoute("/discover")
		view := ui.NewTester(a.WelcomeWindow.View(), 1080, 760)
		view.Frame()
		if !view.HasText("Live studio") {
			t.Errorf("welcome %v", view.Texts())
		}
		view.Close()
		main := ui.NewTester(s.Main.View, 1280, 720)
		main.Frame()
		if _, ok := main.Find("Studio OSC"); !ok {
			t.Errorf("OSC %v", main.Texts())
		}
		main.Close()
		a.openPluginDevTool(id)
		w := a.PluginDevTools[id]
		dev := ui.NewTester(w.View, 860, 620)
		dev.Frame()
		if !dev.HasText(id) {
			t.Errorf("devtool %v", dev.Texts())
		}
		dev.Close()
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		if len(a.PluginWindows.WindowsByPlugin(id)) != 0 || len(s.Stage.AllSegments()) != 0 || len(s.Stage.HUDItems(pluginui.HUDTopLeft)) != 0 || len(a.PluginThemes.Presets()) != 0 || len(a.PluginSDUI.Snapshot()) != 0 {
			t.Fatalf("disabled plugin still rendering: windows=%d segments=%d hud=%d themes=%v sdui=%v",
				len(a.PluginWindows.WindowsByPlugin(id)), len(s.Stage.AllSegments()), len(s.Stage.HUDItems(pluginui.HUDTopLeft)), a.PluginThemes.Presets(), a.PluginSDUI.Snapshot())
		}
	})
}

func TestPluginV2DevIPC(t *testing.T) {
	t.Run("user debugs a linked plugin without gaining access to another plugin", func(t *testing.T) {
		// Given an authenticated local socket, a linked plugin and a regular install.
		const dev = "org.example.dev"
		const prod = "org.example.production"
		dir := t.TempDir()
		script := `beeplayer.state.createStore("preferencesPanel",{status:"configured"},{persist:true})
 beeplayer.ui.mount("welcome.home.sections","demo",(s)=>{
 s.render({type:"text",key:"result",props:{text:"Before"}})
 s.onAction(e=>{s.patch([{op:"setProps",targetKey:"result",props:{text:e.payload.text}}]);console.info("action received");return e.traceId})
 })
 console.info("ready to inspect")`
		root := installV2(t, dir, dev, true, map[string]any{"permissions": []string{"ui-slots"}}, script)
		installV2(t, dir, prod, false, map[string]any{}, `globalThis.privateValue=7`)
		a := v2App(t, dir, dev, prod)
		socketDir, e := os.MkdirTemp("", "bp-")
		checkPluginE2E(t, e)
		defer func() { _ = a.Shutdown(); _ = os.RemoveAll(socketDir) }()
		endpoint := filepath.Join(socketDir, "dev.sock")
		a.IPC, e = ipc.Listen(endpoint, func(_ context.Context, req ipc.OpenRequest, _ io.Reader) (ipc.Session, error) {
			return a.openRequest(req)
		})
		checkPluginE2E(t, e)
		checkPluginE2E(t, a.registerDevIPC())
		client := ipc.Client{Endpoint: endpoint}
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		call := func(method, params string) string {
			t.Helper()
			res, e := client.DevCall(ctx, ipc.DevRequest{Method: method, PluginID: dev, Params: json.RawMessage(params)})
			if e != nil {
				t.Fatalf("%s %s: %v (%s)", method, params, e, res.Code)
			}
			return string(res.Data)
		}
		// When inspecting and driving the real JS surface.
		if v := call("dev_status", ""); !strings.Contains(v, `"devMode":false`) {
			t.Fatal(v)
		}
		if v := call("ps", ""); !strings.Contains(v, dev) || strings.Contains(v, prod) {
			t.Fatal(v)
		}
		if v := call("slots", `{"window":"welcome"}`); !strings.Contains(v, "demo") || strings.Contains(v, "main.osc") {
			t.Fatal(v)
		}
		if v := call("eval", `{"expr":"6*7","instance":"global"}`); v != "42" {
			t.Fatal(v)
		}
		if v := call("logs", `{"level":"info"}`); !strings.Contains(v, "ready to inspect") {
			t.Fatal(v)
		}
		ready := make(chan struct{}, 1)
		stream := make(chan error, 1)
		sentinel := errors.New("stream received action")
		go func() {
			stream <- client.DevStream(ctx, ipc.DevRequest{Method: "logs", PluginID: dev}, func(event ipc.DevEvent) error {
				var row plugin.DiagRecord
				if err := json.Unmarshal(event.Data, &row); err != nil {
					return err
				}
				if row.PluginID != dev {
					return fmt.Errorf("log from %s", row.PluginID)
				}
				if strings.Contains(row.Msg, "ready to inspect") {
					ready <- struct{}{}
				}
				if strings.Contains(row.Msg, "action received") {
					return sentinel
				}
				return nil
			})
		}()
		select {
		case <-ready:
		case err := <-stream:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		dispatch := call("dispatch", `{"surfaceId":"demo","action":"press","payload":{"text":"After"}}`)
		var out struct {
			TraceID string
			Result  string
			Logs    []plugin.DiagRecord
		}
		checkPluginE2E(t, json.Unmarshal([]byte(dispatch), &out))
		if !strings.HasPrefix(out.TraceID, "tr_") || out.Result != out.TraceID || len(out.Logs) < 2 {
			t.Fatalf("trace %v", dispatch)
		}
		if e := <-stream; !errors.Is(e, sentinel) {
			t.Fatal(e)
		}
		if v := call("ui_inspect", `{"surfaceId":"demo","tree":true,"state":true}`); !strings.Contains(v, "After") || !strings.Contains(v, "configured") {
			t.Fatal(v)
		}
		call("open", `{"target":"welcome:/demo"}`)
		if stack := a.WelcomeWindow.PluginRouteStack(); len(stack) != 1 || stack[0] != "/demo" {
			t.Fatal("welcome plugin routing failed")
		}
		call("open", `{"target":"settings:general"}`)
		if a.SettingsWindow == nil || a.SettingsWindow.SelectedPage() != "general" {
			t.Fatal("inline settings routing failed")
		}
		call("open", fmt.Sprintf(`{"target":%q}`, "devtool:"+dev))
		if a.PluginDevTools[dev] == nil {
			t.Fatal("devtool routing failed")
		}
		if v := call("reload", `{"mode":"soft"}`); !strings.Contains(v, "soft") {
			t.Fatal(v)
		}
		file := filepath.Join(root, "Info.json")
		data, e := os.ReadFile(file)
		checkPluginE2E(t, e)
		checkPluginE2E(t, os.WriteFile(file, []byte(strings.Replace(string(data), "1.0.0", "1.0.1", 1)), 0600))
		if v := call("reload", ""); !strings.Contains(v, "cold") {
			t.Fatal(v)
		}
		if v := call("ps", ""); !strings.Contains(v, "1.0.1") {
			t.Fatal(v)
		}
		// Then requests cannot use a linked plugin as a confused deputy.
		core := a.Players.NewPlayerCore()
		checkPluginE2E(t, core.AttachPluginHost(prod))
		params := fmt.Sprintf(`{"expr":"40+2","instance":%q}`, core.Label())
		if _, e := client.DevCall(ctx, ipc.DevRequest{Method: "eval", PluginID: dev, Params: json.RawMessage(params)}); e == nil {
			t.Fatal("player eval fell back to another plugin")
		}
		checkPluginE2E(t, core.AttachPluginHost(dev))
		if v := call("eval", params); v != "42" {
			t.Fatal(v)
		}
		for _, method := range []string{"eval", "reload", "dispatch", "open", "screenshot"} {
			res, err := client.DevCall(ctx, ipc.DevRequest{Method: method, PluginID: prod})
			if err == nil || res.Code != plugin.ERR_PERMISSION_MISSING {
				t.Fatalf("%s %v %v", method, res, err)
			}
		}
		for params, code := range map[string]string{`{"window":"devtool:org.example.production","out":"forbidden.png"}`: plugin.ERR_PERMISSION_MISSING, `{"target":"devtool:org.example.production"}`: plugin.ERR_PERMISSION_MISSING, `{"window":"main","out":"absent.png"}`: "ERR_WINDOW_CLOSED"} {
			method := "open"
			if strings.Contains(params, "window") {
				method = "screenshot"
			}
			res, e := client.DevCall(ctx, ipc.DevRequest{Method: method, PluginID: dev, Params: json.RawMessage(params)})
			if e == nil || res.Code != code {
				t.Fatal(res, e)
			}
		}
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
		res, err := client.DevCall(ctx, ipc.DevRequest{Method: "eval", PluginID: prod, Params: json.RawMessage(`{"expr":"privateValue"}`)})
		if err != nil || string(res.Data) != "7" {
			t.Fatal(res, err)
		}
	})
}

func TestPluginV2Cleanup(t *testing.T) {
	t.Run("user disables an active plugin and releases its views, tools and callbacks", func(t *testing.T) {
		// Given a plugin with a WebView, scoped credential, theme, OAuth and agent tools.
		dir := t.TempDir()
		const id = "org.example.tools"
		root := installV2(t, dir, id, false, map[string]any{"permissions": []string{"agent-extend", "oauth-callback", "ui-slots", "ui-modify", "secrets", "theme-override"},
			"contributes": map[string]any{"agentSkills": []any{map[string]any{"name": "summary", "path": "SKILL.md"}}}}, `
 beeplayer.agent.registerTool({name:"read",readOnly:true,execute:x=>x.key})
 beeplayer.agent.registerTool({name:"write",execute:x=>42})
 beeplayer.routes.register("oauth",e=>e.params.code)
 beeplayer.ui.mount("main.osc.right","debug",{title:"Debug"})
 beeplayer.ui.render("debug",{type:"text",props:{text:"Debug"}})
 beeplayer.theme.register({id:"ocean",base:"dark",tokens:{brand:"#00ccff"}})
 `)
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("Summarize this video"), 0600))
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "test.html"), []byte("<p>Demo</p>"), 0600))
		a := v2App(t, dir)
		count := func() int {
			var dump strings.Builder
			_ = pprof.Lookup("goroutine").WriteTo(&dump, 2)
			return strings.Count(dump.String(), "moejs/eventloop.")
		}
		before := count()
		checkPluginE2E(t, a.Plugins.PrepareInstalled(id))
		inst := a.Plugins.GlobalInstance(id)
		_, e := inst.Eval(`beeplayer.secrets.set("token","private-secret-123");console.info(beeplayer.secrets.get("token"))`)
		checkPluginE2E(t, e)
		if b, e := a.Secrets.Get("plugin:" + id + ":token"); e != nil || string(b) != "private-secret-123" {
			t.Fatal("unscoped credential", e)
		}
		if v, e := a.ReadPluginSkill(id, "summary"); e != nil || v != "Summarize this video" {
			t.Fatal(v, e)
		}
		tools := a.PluginAgentTools()
		v, e := tools.Get("plugin__org_example_tools__read").Execute(map[string]any{"key": "sample"}, ai.ToolExecutionOptions{Ctx: t.Context()})
		if e != nil || v != "sample" {
			t.Fatalf("read tool %v %v", v, e)
		}
		if _, e := tools.Get("plugin__org_example_tools__write").Execute(nil, ai.ToolExecutionOptions{Ctx: t.Context()}); e == nil {
			t.Fatal("write tool ran without approval")
		}
		host := a.mountPluginWebView(id, "web", "test.html")
		if host == nil {
			t.Fatal("missing surface")
		}
		req := httptest.NewRequest("POST", "beeplayer-plugin://"+host.Origin()+"/.beeplayer-log", strings.NewReader(`{"entries":[{"level":"error","source":"webview.error","message":"private-secret-123","pluginId":"forged"}]}`))
		start := time.Now()
		host.ServeHTTP(httptest.NewRecorder(), req)
		rows := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: "webview.error"})
		if len(rows) != 1 || strings.Contains(rows[0].Msg, "private-secret-123") || time.Since(start) >= 100*time.Millisecond {
			t.Fatalf("web log %v", rows)
		}
		data, e := os.ReadFile(filepath.Join(dir, "logs", "plugins", id+".jsonl"))
		if e != nil || strings.Contains(string(data), "private-secret-123") || !strings.Contains(string(data), "webview.error") {
			t.Fatal("disk redaction", e)
		}
		for _, test := range []struct{ js, code string }{
			{`beeplayer.ui.modifySlot({id:"bad",slot:"unknown"})`, plugin.ERR_SLOT_UNKNOWN},
			{`beeplayer.ui.modifySlot({id:"bad",slot:"settings.page.plugin",kind:"hide"})`, plugin.ERR_SLOT_PROTECTED},
			{`beeplayer.ui.render("bad",{type:"invalid"})`, plugin.ERR_SDUI_SCHEMA},
		} {
			_, _ = inst.Eval("try{" + test.js + "}catch(e){}")
			rows := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Code: test.code})
			if len(rows) == 0 || rows[0].Hint == "" {
				t.Fatalf("missing hint %s", test.code)
			}
		}
		// When reloading and disabling the plugin.
		for range 3 {
			checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		}
		if len(a.PluginSurfaces.Snapshot()) != 0 {
			t.Error("stale WebView survived soft reload")
		}
		if a.PluginAgentTools().Len() != 2 || len(a.PluginSlots.Snapshot().Mutations) != 1 {
			t.Fatal("replacement registration lost")
		}
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		// Then no JS workers or registered surfaces remain.
		if a.PluginAgentTools().Len() != 0 || len(a.PluginAgentSkills()) != 0 || len(a.PluginSlots.Snapshot().Mutations) != 0 || len(a.PluginSDUI.Snapshot()) != 0 || len(a.PluginSurfaces.Snapshot()) != 0 || len(a.PluginThemes.Presets()) != 0 || a.HandleURL("beeplayer://plugin/"+id+"/oauth?code=1") == nil {
			t.Fatal("stale plugin resources")
		}
		for deadline := time.Now().Add(2 * time.Second); count() > before; runtime.Gosched() {
			if time.Now().After(deadline) {
				t.Fatalf("leaked JS workers: %d", count()-before)
			}
		}
	})
}
