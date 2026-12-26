package plugin

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
)

// The headless surface boundary owns live registrations and their rendered
// trees. It exercises the JSON contract without importing a window toolkit.
type surfaceCatalog struct {
	surfaces map[string]HostCallback
	trees    map[string]any
	comments []any
	static   map[string]Manifest
}

func newCatalog() *surfaceCatalog {
	return &surfaceCatalog{surfaces: map[string]HostCallback{}, trees: map[string]any{}, static: map[string]Manifest{}}
}

func (c *surfaceCatalog) RegisterStatic(v Manifest) (func(), error) {
	c.static[v.Identifier] = v
	return func() { delete(c.static, v.Identifier) }, nil
}

func (c *surfaceCatalog) UI(_ context.Context, r HostCall) (HostResult, error) {
	id := r.Args[0].(string)
	switch r.Method {
	case "ui.registerSurface":
		c.surfaces[id] = r.Callbacks["1"]
		return HostResult{Release: func() { delete(c.surfaces, id); delete(c.trees, id) }}, nil
	case "ui.render":
		c.trees[id] = r.Args[1]
	default:
		return HostResult{}, fmt.Errorf("unknown operation %s", r.Method)
	}
	return HostResult{}, nil
}

func (c *surfaceCatalog) Stage(_ context.Context, r HostCall) (HostResult, error) {
	if r.Method == "danmaku.push" {
		c.comments = append(c.comments, r.Args[0].([]any)...)
	} else {
		c.trees[r.Method] = r.Args[0]
	}
	return HostResult{Release: func() { delete(c.trees, r.Method); c.comments = nil }}, nil
}

func mustEval(t testing.TB, i *PluginInstance, src string) any {
	t.Helper()
	if i == nil {
		t.Fatal("missing instance")
	}
	got, e := i.Eval(src)
	if e != nil {
		t.Fatalf("%s: %v", src, e)
	}
	return got
}

func goldenRoot(name string) string { return filepath.Join("testdata", "golden", "fixture-"+name) }

type goldenPlayer struct{ *hookTestPlayer }

func (*goldenPlayer) GetString(key string) (string, error) {
	if key == "mpv-version" {
		return "mpv 0.40", nil
	}
	return "", fmt.Errorf("unknown property %s", key)
}

func TestGoldenPackages(t *testing.T) {
	for _, tc := range []struct{ name, result, event string }{
		{"iina-legacy", "legacy", ""}, {"dual-target", "enhanced", ""}, {"sdui-fullwindow", "sdui", "onWelcomeOpen"}, {"webview-bridge", "bridge", "onRoute:/bridge"}, {"stage-danmaku", "stage", "onPlayerOpen"}, {"hostile-chaos", "hostile", ""},
	} {
		t.Run("user installs and runs "+tc.name, func(t *testing.T) {
			// Given an archive and a fresh plugin registry.
			dir := t.TempDir()
			archive := filepath.Join(dir, tc.name+".beeplugin")
			if e := PackPlugin(goldenRoot(tc.name), archive); e != nil {
				t.Fatal(e)
			}
			c := newCatalog()
			m, e := NewManager(filepath.Join(dir, "plugins"), InstanceOptions{UI: c, Stage: c, Static: c, Secrets: config.NewMemorySecretsStore()})
			if e != nil {
				t.Fatal(e)
			}
			defer m.Close()
			p, e := m.InstallPackage(archive)
			if e != nil {
				t.Fatal(e)
			}
			id := p.Manifest.Identifier
			if m.State(id) != StateDiscovered {
				t.Fatal(m.State(id))
			}
			// When the user enables the plugin and opens its target window.
			if e = m.Enable(id); e != nil {
				t.Fatal(e)
			}
			if tc.event != "" {
				if m.GlobalInstance(id) != nil || m.State(id) != StateReadyLazy || c.static[id].Identifier != id {
					t.Fatal("expected static registration without JS")
				}
				if e = m.TriggerActivation(tc.event); e != nil {
					t.Fatal(e)
				}
			}
			if m.State(id) != StateActive {
				t.Fatal(m.State(id))
			}
			inst := m.GlobalInstance(id)
			if tc.name == "iina-legacy" {
				if e = m.AddPlayer(id, &goldenPlayer{&hookTestPlayer{hooks: map[string]func(func()){}}}); e != nil {
					t.Fatal(e)
				}
				inst = m.PlayerInstances("p1")[0]
			}
			// Then the actual entry has run and produced the expected result.
			if result := mustEval(t, inst, "golden"); result != tc.result {
				t.Fatalf("got %v", result)
			}
			switch tc.name {
			case "iina-legacy":
				if result := mustEval(t, inst, `typeof beeplayer==="undefined" && iina.core.getVersion().apiVersion===2`); result != true {
					t.Fatal(result)
				}
				menu, e := inst.BuildPlaylistMenu(4)
				if e != nil || !strings.Contains(fmt.Sprint(menu), "Track 4") {
					t.Fatal(menu, e)
				}
			case "dual-target":
				legacy, e := NewInstance(InstanceOptions{Root: p.Root})
				if e != nil {
					t.Fatal(e)
				}
				defer legacy.Close()
				if e = legacy.RunEntry("main.js"); e != nil {
					t.Fatal(e)
				}
				if mustEval(t, legacy, "golden") != "legacy" {
					t.Fatal("IINA fallback failed")
				}
				if tree := c.trees["main.osc.right"].(map[string]any); tree["type"] != "row" {
					t.Fatal(tree)
				}
			case "sdui-fullwindow":
				const surface = "welcome.page:discover"
				start := c.surfaces[surface]
				if start == nil {
					t.Fatal("missing surface")
				}
				if _, e = start(t.Context(), map[string]any{}); e != nil {
					t.Fatal(e)
				}
				if root := c.trees[surface].(map[string]any); root["type"] != "column" || len(root["children"].([]any)) != 2 {
					t.Fatal(root)
				}
				if _, e = start(t.Context(), map[string]any{"traceId": "test-trace", "action": "refresh"}); e != nil {
					t.Fatal(e)
				}
				if got := m.QueryDiag(DiagFilter{TraceID: "test-trace"}); len(got) != 1 || got[0].Msg != "refreshed" {
					t.Fatal(got)
				}
				if n := mustEval(t, inst, `beeplayer.state.use("discover").get("count")`); n != int64(1) {
					t.Fatal(n)
				}
			case "webview-bridge":
				if m.StateHub(id).Get("bridge", "visits") != float64(1) {
					t.Fatal("missing webview state")
				}
			case "stage-danmaku":
				if len(c.comments) != 1000 || c.trees["stage.setTimelineSegments"] != "intro" || c.trees["danmaku.setVisible"] != true {
					t.Fatal("invalid stage state")
				}
			case "hostile-chaos":
				for _, name := range []string{"permission", "protected", "escape", "budget"} {
					if _, e = inst.Eval("attacks." + name + "()"); e == nil {
						t.Fatal("allowed", name)
					}
				}
				for _, code := range []string{ERR_PERMISSION_MISSING, ERR_SLOT_PROTECTED, ERR_SDUI_SCHEMA} {
					if len(m.QueryDiag(DiagFilter{Code: code})) == 0 {
						t.Fatal("missing", code)
					}
				}
				mustEval(t, inst, "attacks.secret()")
				if got := inst.Logs(); len(got) != 1 || got[0].Message != redacted {
					t.Fatal(got)
				}
			}
			if e = m.Disable(id); e != nil {
				t.Fatal(e)
			}
			if m.State(id) != StateDisabled || len(c.static)+len(c.surfaces)+len(c.comments) != 0 {
				t.Fatal("plugin registrations survived disable")
			}
		})
	}
}

func TestRuntimeBudget(t *testing.T) {
	t.Run("user receives a timeout diagnosis for an unresponsive script", func(t *testing.T) {
		// Given a short task budget.
		i, e := NewInstance(InstanceOptions{Root: goldenRoot("hostile-chaos"), TaskTimeout: 50 * time.Millisecond})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		if e = i.RunEntry("main.js"); e != nil {
			t.Fatal(e)
		}
		// When a plugin spins, then execution is interrupted and diagnosed.
		if _, e = i.Eval("attacks.spin()"); e == nil {
			t.Fatal("no timeout")
		}
		if len(i.QueryDiag(DiagFilter{Code: ERR_RUNTIME_TIMEOUT})) != 1 {
			t.Fatal(e, i.QueryDiag(DiagFilter{}))
		}
	})
}
