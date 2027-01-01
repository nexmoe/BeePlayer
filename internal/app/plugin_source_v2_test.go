package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestPluginSourceV2MultiInstanceLifecycleSearchAndRestore(t *testing.T) {
	dir := t.TempDir()
	const id = "org.example.clouddrive"
	installV2(t, dir, id, false, map[string]any{
		"permissions":    []string{"beeplayer-source", "network-request"},
		"allowedDomains": []string{"cdn.example.com"},
	}, `
	globalThis.deletedIDs = [];
	beeplayer.vfs.registerProvider({
		id: "clouddrive",
		name: "Cloud Drive",
		multiInstance: true,
		scan: false,
		configSchema: {
			fields: [
				{ key: "folder", label: "Folder", type: "text" },
				{ key: "token", label: "Token", type: "secret" }
			]
		},
		onConfigure: (fields, ctx) => {
			if (!fields.token) throw new Error("token required");
		},
		onDelete: (ctx) => {
			globalThis.deletedIDs.push(ctx.sourceId);
		},
		list: (path, ctx) => {
			const folder = (ctx && ctx.config && ctx.config.folder) || "default";
			return [{ path: folder + "-movie.mkv", name: folder + "-movie.mkv", size: 1024 }];
		},
		stat: (path) => ({ path, size: 1024 }),
		resolveStream: (path) => ({
			url: "https://cdn.example.com/" + path + ".m3u8",
			headers: { "Referer": "https://cdn.example.com/" }
		}),
		search: (query, ctx) => {
			const folder = (ctx && ctx.config && ctx.config.folder) || "default";
			return [{ path: folder + "-" + query + ".mkv", name: folder + "-" + query + ".mkv", mediaKind: "video" }];
		}
	});
	`)

	a := v2App(t, dir, id)

	// 1. Create two independent instances for the same plugin.
	srcA, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{
		Kind:         welcome.SourcePlugin,
		Name:         "Drive A",
		PluginID:     id,
		PluginFields: map[string]string{"folder": "alpha", "token": "secret-a"},
	})
	checkPluginE2E(t, err)
	srcB, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{
		Kind:         welcome.SourcePlugin,
		Name:         "Drive B",
		PluginID:     id,
		PluginFields: map[string]string{"folder": "beta", "token": "secret-b"},
	})
	checkPluginE2E(t, err)
	if srcA.ID == srcB.ID {
		t.Fatalf("expected unique instance IDs, both got %q", srcA.ID)
	}

	// Each instance receives its own ctx.config and lists its own files.
	pA, err := a.sourceProvider(t.Context(), srcA.ID)
	checkPluginE2E(t, err)
	pB, err := a.sourceProvider(t.Context(), srcB.ID)
	checkPluginE2E(t, err)
	filesA, err := pA.List(t.Context(), "")
	checkPluginE2E(t, err)
	filesB, err := pB.List(t.Context(), "")
	checkPluginE2E(t, err)
	if len(filesA) != 1 || filesA[0].Name != "alpha-movie.mkv" {
		t.Fatalf("Drive A files = %+v, want alpha-movie.mkv", filesA)
	}
	if len(filesB) != 1 || filesB[0].Name != "beta-movie.mkv" {
		t.Fatalf("Drive B files = %+v, want beta-movie.mkv", filesB)
	}

	// 2. Edit Drive A with blank secret input -> preserves saved token secret.
	updatedA, err := a.UpdateVFSSource(t.Context(), srcA.ID, welcome.SourceConfig{
		Kind:         welcome.SourcePlugin,
		Name:         "Drive A Renamed",
		PluginID:     id,
		PluginFields: map[string]string{"folder": "alpha2", "token": ""},
	})
	checkPluginE2E(t, err)
	if updatedA.Name != "Drive A Renamed" {
		t.Fatalf("updated name = %q, want Drive A Renamed", updatedA.Name)
	}
	pA2, err := a.sourceProvider(t.Context(), srcA.ID)
	checkPluginE2E(t, err)
	filesA2, err := pA2.List(t.Context(), "")
	checkPluginE2E(t, err)
	if len(filesA2) != 1 || filesA2[0].Name != "alpha2-movie.mkv" {
		t.Fatalf("Drive A updated files = %+v, want alpha2-movie.mkv", filesA2)
	}

	// 3. Global Welcome file search queries plugin's search(query, ctx) callback.
	ws := welcomeSources{app: a}
	hits := ws.SearchFiles("dune")
	var hitNames []string
	for _, h := range hits {
		hitNames = append(hitNames, h.Name)
	}
	if !slices.Contains(hitNames, "alpha2-dune.mkv") || !slices.Contains(hitNames, "beta-dune.mkv") {
		t.Fatalf("expected search hits from both instances, got %v", hitNames)
	}

	// 4. Simulate restart: drop from live VFSRegistry and restore from LibraryDB + Secrets.
	a.VFSRegistry.Remove(srcA.ID)
	restored, err := a.sourceProvider(t.Context(), srcA.ID)
	checkPluginE2E(t, err)
	restoredFiles, err := restored.List(t.Context(), "")
	checkPluginE2E(t, err)
	if len(restoredFiles) != 1 || restoredFiles[0].Name != "alpha2-movie.mkv" {
		t.Fatalf("restored Drive A files = %+v, want alpha2-movie.mkv", restoredFiles)
	}

	// 5. Delete Drive B -> invokes onDelete(ctx) and removes from DB & VFSRegistry.
	checkPluginE2E(t, a.DeleteVFSSource(t.Context(), srcB.ID))
	if _, ok := a.VFSRegistry.Get(srcB.ID); ok {
		t.Fatalf("expected deleted source %s removed from VFSRegistry", srcB.ID)
	}
	gi := a.Plugins.GlobalInstance(id)
	delVal, err := gi.Eval(`globalThis.deletedIDs.join(",")`)
	checkPluginE2E(t, err)
	if delVal != srcB.ID {
		t.Fatalf("onDelete received %v, want %q", delVal, srcB.ID)
	}
}

func TestSourcePluginCardFollowsLiveRegistration(t *testing.T) {
	const id = "org.example.dynamic-source"
	dir := t.TempDir()
	installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source"}}, `
	globalThis.addSource = () => {
		globalThis.removeSource = beeplayer.vfs.registerProvider({
			id: "dynamic",
			name: "Dynamic Source",
			multiInstance: true,
			scan: false,
			configSchema: { fields: [] },
			list: () => [],
			stat: path => ({ path }),
			resolveStream: () => ({})
		});
	};
	`)
	a := v2App(t, dir, id)
	w := a.newWelcomeWindow("test")
	a.WelcomeWindow = w
	w.SelectNav(welcome.NavSources)
	view := ui.NewTester(w.View(), 1160, 900)
	defer view.Close()
	cardVisible := func() bool {
		view.Frame()
		_, ok := view.Find("Plugin Source Provider " + id)
		return ok
	}
	if cardVisible() {
		t.Fatal("an enabled plugin with no registration showed a source card")
	}
	instance := a.Plugins.GlobalInstance(id)
	_, err := instance.Eval("addSource()")
	checkPluginE2E(t, err)
	waitForPlugin(t, "new source registration shown", cardVisible)
	_, err = instance.Eval("removeSource()")
	checkPluginE2E(t, err)
	waitForPlugin(t, "removed source registration hidden", func() bool { return !cardVisible() })
}
