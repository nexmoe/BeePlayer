//go:build chaos

package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
)

// The default suite also runs the malformed permission, dependency cycle,
// timeout, redaction, traversal, oversized tree and flood regressions.
func TestPluginChaos(t *testing.T) {
	t.Run("user can still see the next distinct message after a JS log flood", func(t *testing.T) {
		// Given a hostile plugin using the real JS console.
		i, e := NewInstance(InstanceOptions{Root: goldenRoot("hostile-chaos"), LogsDir: t.TempDir(), Manifest: Manifest{Identifier: "test.flood", BeePlayerAPIVersion: 2}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		if e = i.RunEntry("main.js"); e != nil {
			t.Fatal(e)
		}
		// When the plugin logs two thousand matching messages followed by a new event.
		mustEval(t, i, `attacks.flood();console.info("recovered")`)
		// Then the diagnostic and legacy readers remain usable.
		records := i.QueryDiag(DiagFilter{})
		if len(records) != 602 || records[600].Code != LOG_RATE_LIMITED || records[601].Msg != "recovered" || len(i.Logs()) != 602 {
			t.Fatal(len(records))
		}
	})
	t.Run("user can keep using other plugins after one exhausts its heap", func(t *testing.T) {
		// Given an isolated hostile script and a normal instance.
		opts := InstanceOptions{Root: goldenRoot("hostile-chaos"), MemoryLimit: 8 << 20, TaskTimeout: 2 * time.Second}
		i, e := NewInstance(opts)
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		peer, e := NewInstance(opts)
		if e != nil {
			t.Fatal(e)
		}
		defer peer.Close()
		if e = i.RunEntry("main.js"); e != nil {
			t.Fatal(e)
		}
		// When the hostile script exceeds its memory budget.
		_, e = i.Eval("attacks.memory()")
		// Then only that plugin fails and the peer keeps responding.
		if !errors.Is(e, moejs.ErrMemoryLimit) {
			t.Fatalf("expected memory limit, got %v", e)
		}
		if mustEval(t, peer, "40+2") != int64(42) {
			t.Fatal("peer stopped")
		}
	})
	t.Run("user can cycle plugin lifecycle fifty times without leaving workers behind", func(t *testing.T) {
		// Given a lazy plugin with timers, a subscription and a private database.
		dir := t.TempDir()
		const id = "test.chaos"
		root := installV2(t, t.TempDir(), id, `,"activationEvents":["onPlayerOpen"],"permissions":["storage-db"]`, `const s=beeplayer.state.createStore("x",{});s.subscribe("",()=>{});setInterval(()=>s.set("n",1),1000);beeplayer.db.query("select 1")`)
		archive := filepath.Join(t.TempDir(), id+PackageExtension)
		if err := PackPlugin(root, archive); err != nil {
			t.Fatal(err)
		}
		m := testManager(t, dir, InstanceOptions{})
		baseline := runtime.NumGoroutine()
		// When installed, activated, reloaded and uninstalled 50 times.
		for range 50 {
			if _, e := m.InstallPackage(archive); e != nil {
				t.Fatal(e)
			}
			if e := m.TriggerActivation("onPlayerOpen"); e != nil {
				t.Fatal(e)
			}
			if e := m.HotReload(id, ReloadSoft); e != nil {
				t.Fatal(e)
			}
			if e := m.Uninstall(id); e != nil {
				t.Fatal(e)
			}
		}
		// Then no plugin workers remain after shutdown.
		if e := m.Close(); e != nil {
			t.Fatal(e)
		}
		deadline := time.Now().Add(3 * time.Second)
		for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
			runtime.Gosched()
		}
		if n := runtime.NumGoroutine(); n > baseline {
			pprof.Lookup("goroutine").WriteTo(os.Stderr, 1)
			t.Fatalf("goroutines %d -> %d", baseline, n)
		}
	})
}
