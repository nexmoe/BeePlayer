package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testManager(t testing.TB, dir string, opts InstanceOptions) *Manager {
	t.Helper()
	m, e := NewManager(dir, opts)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := m.Close(); e != nil {
			t.Error(e)
		}
	})
	return m
}

func TestLazyManager(t *testing.T) {
	t.Run("user restores navigation without starting scripts and shares state across players", func(t *testing.T) {
		// Given an installed plugin with a navigation entry and distinct player script.
		dir := t.TempDir()
		const id = "test.reactive"
		root := installV2(t, dir, id, `,"permissions":["ui-slots"],"contributes":{"welcomeNav":[{"id":"feed","route":"/feed"}]},"globalEntry":"global.js","activationEvents":["onRoute:/feed/*"],"settingsSchema":{"page":{"id":"demo"},"sections":[{"items":[{"key":"sound","type":"toggle"}]}]}`, `globalThis.watch=beeplayer.state.use("feed");watch.subscribe("page",v=>globalThis.page=v);beeplayer.preferences.onChange("sound",v=>globalThis.sound=v)`)
		if e := os.WriteFile(filepath.Join(root, "global.js"), []byte(`globalThis.feed=beeplayer.state.createStore("feed",{page:1})`), 0600); e != nil {
			t.Fatal(e)
		}
		m := testManager(t, dir, InstanceOptions{})
		if e := m.PrepareInstalled(id); e != nil {
			t.Fatal(e)
		}
		m.Close()
		safe := testManager(t, dir, InstanceOptions{SafeMode: true})
		if safe.State(id) != StateSuspended || safe.GlobalInstance(id) != nil {
			t.Fatal("safe mode restored a plugin")
		}
		safe.Close()
		// When restored normally, matching the route should start the global and pending players.
		m = testManager(t, dir, InstanceOptions{})
		if c, s, ok := m.StaticContributions(id); !ok || s.Page.ID != "demo" || c.WelcomeNav[0].ID != "feed" {
			t.Fatal(c, s)
		}
		if e := m.AddPlayer(id, &hookTestPlayer{}); e != nil {
			t.Fatal(e)
		}
		if e := m.TriggerActivation("onRoute:/feeds/1"); e != nil || len(m.PlayerInstances("p1")) != 0 || m.GlobalInstance(id) != nil {
			t.Fatal("premature activation", e)
		}
		if e := m.TriggerActivation("onRoute:/feed/1"); e != nil {
			t.Fatal(e)
		}
		i := m.GlobalInstance(id)
		mustEval(t, i, `feed.set("page",3);beeplayer.preferences.set("sound",true)`)
		if _, e := i.Eval(`beeplayer.preferences.set("sound","bad")`); e == nil {
			t.Fatal("invalid toggle")
		}
		player := m.PlayerInstances("p1")[0]
		if got := mustEval(t, player, `JSON.stringify([page,sound,watch.get("page")])`); got != "[3,true,3]" {
			t.Fatal(got)
		}
		// Then soft reload keeps both state and unsynced preferences.
		if e := m.HotReload(id, ReloadSoft); e != nil {
			t.Fatal(e)
		}
		if got := mustEval(t, m.GlobalInstance(id), `JSON.stringify([feed.get("page"),beeplayer.preferences.get("sound")])`); got != "[3,true]" {
			t.Fatal(got)
		}
		if _, e := player.Eval("1"); e == nil {
			t.Fatal("stale player remained active")
		}
		if e := m.TriggerActivation("onRoute:/feed/2"); e != nil || len(m.PlayerInstances("p1")) != 1 {
			t.Fatal(e)
		}
	})
	t.Run("user gets working services in dependency order and isolated arguments", func(t *testing.T) {
		// Given a lazy service consumed by a startup plugin.
		dir := t.TempDir()
		installV2(t, dir, "test.provider", `,"activationEvents":["onSource:films"]`, `beeplayer.extensions.exportAPI("1.1.0",{async add(obj,n){obj.value+=n;return obj}})`)
		installV2(t, dir, "test.client", `,"dependencies":{"test.provider":"^1.0.0"},"activationEvents":["onStartup"]`, `const svc=beeplayer.extensions.requireAPI("test.provider","^1.0.0"); const item={value:1};svc.add(item,4).then(result=>console.info(item.value+":"+result.value))`)
		m, err := DiscoverManager(dir, InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.Close() })
		result := make(chan string, 1)
		off := m.SubscribeDiag(func(r DiagRecord) {
			if r.Source == "js.console" {
				result <- r.Msg
			}
		})
		defer off()
		// When the client activates, then its API resolves after the provider is ready.
		if e := m.PrepareInstalled("test.client"); e != nil {
			t.Fatal(e)
		}
		select {
		case got := <-result:
			if got != "1:5" {
				t.Fatal(got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal(m.QueryDiag(DiagFilter{}))
		}
		if _, e := m.GlobalInstance("test.client").Eval(`beeplayer.extensions.requireAPI("test.provider","^2.0.0")`); e == nil {
			t.Fatal("incompatible API")
		}
	})
	t.Run("user sees the dependency cycle before any script runs", func(t *testing.T) {
		// Given two plugins with a cycle.
		dir := t.TempDir()
		installV2(t, dir, "test.first", `,"dependencies":{"test.second":"*"}`, "throw Error()")
		installV2(t, dir, "test.second", `,"dependencies":{"test.first":"*"}`, "throw Error()")
		m := testManager(t, dir, InstanceOptions{})
		// When enabled, then the manager reports an invalid manifest.
		if e := m.PrepareInstalled("test.first"); e == nil || !strings.Contains(e.Error(), ERR_MANIFEST_INVALID) || m.GlobalInstance("test.second") != nil {
			t.Fatal(e)
		}
		if m.State("test.first") != StateFaulted {
			t.Fatal(m.State("test.first"))
		}
	})
	t.Run("user recovers from bad manifest and script edits without losing the last working instance", func(t *testing.T) {
		// Given a running extension.
		dir := t.TempDir()
		const id = "test.reload"
		root := installV2(t, dir, id, "", "globalThis.version=1")
		m := testManager(t, dir, InstanceOptions{})
		if e := m.PrepareInstalled(id); e != nil {
			t.Fatal(e)
		}
		original := m.GlobalInstance(id)
		mustEval(t, original, `beeplayer.state.createStore("reload",{val:10});beeplayer.preferences.set("stable",true)`)
		// When edited manifests and scripts fail validation or startup.
		replace := func(name, src string) {
			t.Helper()
			if e := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); e != nil {
				t.Fatal(e)
			}
		}
		replace("Info.json", "{")
		if e := m.HotReload(id, ReloadManifest); e == nil || len(m.QueryDiag(DiagFilter{Code: ERR_MANIFEST_INVALID})) != 1 {
			t.Fatal(e)
		}
		installV2(t, dir, id, `,"permissions":["exec"]`, "globalThis.version=2")
		if e := m.HotReload(id, ReloadManifest); e == nil {
			t.Fatal("high risk upgrade without review")
		}
		installV2(t, dir, id, "", `beeplayer.state.use("reload").set("val",99);beeplayer.preferences.set("stable",false);beeplayer.preferences.sync();throw Error("bad update")`)
		if e := m.HotReload(id, ReloadManifest); e == nil || m.GlobalInstance(id) != original || mustEval(t, original, "version") != int64(1) {
			t.Fatal(e)
		}
		if got := mustEval(t, original, `JSON.stringify([beeplayer.state.use("reload").get("val"),beeplayer.preferences.get("stable")])`); got != "[10,true]" {
			t.Fatal("rollback leaked state", got)
		}
		// Then an accepted edit replaces the old instance.
		replace("main.js", "globalThis.version=2")
		if e := m.HotReload(id, ReloadManifest); e != nil {
			t.Fatal(e)
		}
		if got := mustEval(t, m.GlobalInstance(id), "version"); got != int64(2) {
			t.Fatal(got)
		}
		if _, e := original.Eval("1"); e == nil {
			t.Fatal("old runtime survived")
		}
	})
}
