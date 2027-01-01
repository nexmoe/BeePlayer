package windows

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func assertDevToolReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	assertReactiveClean(t, tt)
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func installTestV2Plugin(t *testing.T, pluginsDir, folderName string, infoJSON string, entryJS string) string {
	t.Helper()
	root := filepath.Join(pluginsDir, folderName+".beeplugin")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir plugin %s: %v", root, err)
	}
	if err := os.WriteFile(filepath.Join(root, "Info.json"), []byte(infoJSON), 0o600); err != nil {
		t.Fatalf("write Info.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.js"), []byte(entryJS), 0o600); err != nil {
		t.Fatalf("write main.js: %v", err)
	}
	return root
}

func newTestPluginManagerWithDemo(t *testing.T) (*plugin.Manager, string, string) {
	t.Helper()
	pluginsDir := t.TempDir()
	const id = "com.example.devtool"
	info := `{
		"beeplayerApiVersion": 2,
		"name": "Demo Inspector Plugin",
		"identifier": "com.example.devtool",
		"version": "1.2.3",
		"author": {"name": "BeeTester"},
		"entry": "main.js",
		"permissions": ["ui-slots", "ui-modify", "network-request", "file-system", "storage-db"],
		"allowedDomains": ["api.example.com", "*.cdn.example.org"],
		"activationEvents": ["onStartup"],
		"preferenceDefaults": {"themeMode": "cinema", "autoSync": true}
	}`
	entry := `
		const st = beeplayer.state.createStore("feed", { count: 1, title: "hello" }, { persist: true });
		globalThis.demoPing = () => ({ ok: true, count: st.get("count") });
	`
	installTestV2Plugin(t, pluginsDir, "demo", info, entry)

	mgr, err := plugin.NewManager(pluginsDir, plugin.InstanceOptions{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.PrepareInstalled(id); err != nil {
		t.Fatalf("Enable(%s): %v", id, err)
	}
	return mgr, pluginsDir, id
}

func TestPluginDevToolAllTabsAndReactiveClean(t *testing.T) {
	mgr, _, id := newTestPluginManagerWithDemo(t)
	cfg := openMemConfig(t)
	win := NewPluginDevToolWindow(PluginDevToolDeps{
		Plugins:  mgr,
		Slots:    pluginui.NewSlotRegistry(),
		SDUI:     pluginui.NewSDUISurfaceStore(),
		Surfaces: pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{}),
		Config:   cfg,
	})
	t.Cleanup(win.Close)

	tt := ui.NewTesterWith(win.View, 860, 620, ui.TesterOptions{Dark: true})
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 36, Left: 72, Bottom: 28})
	tt.Frame()

	for _, want := range []string{"Demo Inspector Plugin", id, "v1.2.3", "Active", "Soft Reload", "Manifest Reload", "Clear Logs"} {
		if !tt.HasText(want) {
			t.Fatalf("header missing %q: %v", want, tt.Texts())
		}
	}

	tabNames := []string{
		"Console & Logs",
		"UI & Slots",
		"State & Storage",
		"Network & Permissions",
		"Performance & Lifecycle",
	}
	for idx, name := range tabNames {
		if err := tt.Click(name); err != nil {
			t.Fatalf("click tab %s: %v", name, err)
		}
		tt.Frame()
		if win.ActiveTab() != idx {
			t.Fatalf("ActiveTab() = %d, want %d", win.ActiveTab(), idx)
		}
		if !tt.Checked(name) {
			t.Fatalf("tab %q should be checked", name)
		}
	}
	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolLogsFilteringExpandAndClear(t *testing.T) {
	diag := plugin.NewDiagLog("")
	const id = "com.example.logs"

	diag.Record(plugin.DiagRecord{
		Level:    "info",
		PluginID: id,
		Instance: "global",
		Source:   "js.console",
		TraceID:  "tr_alpha_111",
		Msg:      "boot completed",
		Fields:   map[string]any{"step": "init", "ok": true},
	})
	diag.Record(plugin.DiagRecord{
		Level:      "warn",
		PluginID:   id,
		Instance:   "player-1",
		Source:     "permission",
		TraceID:    "tr_beta_222",
		Code:       plugin.ERR_PERMISSION_MISSING,
		Msg:        "missing secrets permission",
		File:       "main.js",
		Line:       14,
		Col:        8,
		DurationMs: 12.5,
		Hint:       "Declare secrets in Info.json",
		Stack:      "at init (main.js:14:8)",
	})
	diag.Record(plugin.DiagRecord{
		Level:    "error",
		PluginID: id,
		Instance: "webview:sidebar",
		Source:   "webview.error",
		TraceID:  "tr_gamma_333",
		Msg:      "uncaught render error",
	})

	win := NewPluginDevToolWindow(PluginDevToolDeps{
		PluginID: id,
		DiagLog:  diag,
		Config:   openMemConfig(t),
	})
	t.Cleanup(win.Close)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)

	// All 3 records visible initially.
	for _, msg := range []string{"boot completed", "missing secrets permission", "uncaught render error"} {
		if !tt.HasText(msg) {
			t.Fatalf("expected %q in logs: %v", msg, tt.Texts())
		}
	}

	// Filter by level: click "warn" -> hides info "boot completed", keeps warn & error.
	if err := tt.Click("warn"); err != nil {
		t.Fatalf("click warn level: %v", err)
	}
	tt.Frame()
	if tt.HasText("boot completed") {
		t.Fatalf("expected info log filtered out at warn level: %v", tt.Texts())
	}
	if !tt.HasText("missing secrets permission") || !tt.HasText("uncaught render error") {
		t.Fatalf("expected warn and error logs kept: %v", tt.Texts())
	}

	// Filter by level: click "error" -> keeps only error.
	if err := tt.Click("error"); err != nil {
		t.Fatalf("click error level: %v", err)
	}
	tt.Frame()
	if tt.HasText("missing secrets permission") || !tt.HasText("uncaught render error") {
		t.Fatalf("expected only error log at error level: %v", tt.Texts())
	}

	// Reset level back to trace.
	if err := tt.Click("trace"); err != nil {
		t.Fatalf("click trace level: %v", err)
	}
	tt.Frame()

	// Filter by source selector.
	if err := tt.Click("Source Filter"); err != nil {
		t.Fatalf("open Source Filter: %v", err)
	}
	tt.Frame()
	if err := tt.Click("permission"); err != nil {
		t.Fatalf("choose permission source: %v", err)
	}
	tt.Frame()
	if tt.HasText("boot completed") || !tt.HasText("missing secrets permission") {
		t.Fatalf("source filter failed: %v", tt.Texts())
	}
	win.logSource.Set("All")
	tt.Frame()

	// Filter by instance selector.
	if err := tt.Click("Instance Filter"); err != nil {
		t.Fatalf("open Instance Filter: %v", err)
	}
	tt.Frame()
	if err := tt.Click("webview:sidebar"); err != nil {
		t.Fatalf("choose webview:sidebar instance: %v", err)
	}
	tt.Frame()
	if tt.HasText("missing secrets permission") || !tt.HasText("uncaught render error") {
		t.Fatalf("instance filter failed: %v", tt.Texts())
	}
	win.logInstance.Set("All")
	tt.Frame()

	// Search by traceId (case-insensitive).
	if err := tt.Focus("Log Search"); err != nil {
		t.Fatalf("focus Log Search: %v", err)
	}
	tt.Type("TR_BETA_222")
	tt.Frame()
	if tt.HasText("boot completed") || tt.HasText("uncaught render error") || !tt.HasText("missing secrets permission") {
		t.Fatalf("traceId search filter failed: %v", tt.Texts())
	}

	// Expand log row to verify fields/hint/stack/location/durationMs.
	if err := tt.Click("missing secrets permission"); err != nil {
		t.Fatalf("expand log row: %v", err)
	}
	tt.Frame()
	for _, detail := range []string{"tr_beta_222", "12.50 ms", "main.js:14:8", "Declare secrets in Info.json", "at init (main.js:14:8)"} {
		if !tt.HasText(detail) {
			t.Fatalf("expanded log details missing %q: %v", detail, tt.Texts())
		}
	}

	// Clear search and test expanding fields JSON on first record.
	win.logSearch.Set("")
	tt.Frame()
	if err := tt.Click("boot completed"); err != nil {
		t.Fatalf("expand boot completed: %v", err)
	}
	tt.Frame()
	if !tt.HasText(`"step": "init"`) {
		t.Fatalf("expected formatted JSON fields on expanded log: %v", tt.Texts())
	}

	// Live append while mounted.
	diag.Record(plugin.DiagRecord{
		Level:    "info",
		PluginID: id,
		Instance: "global",
		Source:   "js.console",
		Msg:      "streamed live message",
	})
	tt.Frame()
	if !tt.HasText("streamed live message") {
		t.Fatalf("expected live streamed log message: %v", tt.Texts())
	}

	// Clear Logs watermark hides existing records, keeps subsequent new records.
	if err := tt.Click("Clear Logs"); err != nil {
		t.Fatalf("click Clear Logs: %v", err)
	}
	tt.Frame()
	if tt.HasText("streamed live message") || tt.HasText("boot completed") {
		t.Fatalf("expected logs cleared after clicking Clear Logs: %v", tt.Texts())
	}
	diag.Record(plugin.DiagRecord{
		Level:    "info",
		PluginID: id,
		Instance: "global",
		Source:   "js.console",
		Msg:      "post-clear record",
	})
	tt.Frame()
	if !tt.HasText("post-clear record") {
		t.Fatalf("expected post-clear record visible: %v", tt.Texts())
	}

	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolLiveREPL(t *testing.T) {
	mgr, _, _ := newTestPluginManagerWithDemo(t)
	win := NewPluginDevToolWindow(PluginDevToolDeps{
		Plugins: mgr,
		Config:  openMemConfig(t),
	})
	t.Cleanup(win.Close)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)

	if err := tt.Focus("REPL Input"); err != nil {
		t.Fatalf("focus REPL Input: %v", err)
	}
	tt.Type(`JSON.stringify(demoPing())`)
	if err := tt.Click("Run"); err != nil {
		t.Fatalf("click Run: %v", err)
	}
	tt.Frame()
	if !tt.HasText(`{"ok":true,"count":1}`) {
		t.Fatalf("expected REPL eval result in transcript: %v", tt.Texts())
	}

	// Evaluate a failing JS expression and verify error output.
	if err := tt.Focus("REPL Input"); err != nil {
		t.Fatalf("refocus REPL Input: %v", err)
	}
	tt.Type(`throw new Error("boom-repl")`)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("boom-repl") {
		t.Fatalf("expected REPL error message in transcript: %v", tt.Texts())
	}

	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolEvalFuncOverrideAndCustomStoragePaths(t *testing.T) {
	diag := plugin.NewDiagLog("")
	const id = "com.example.custom"
	diag.Record(plugin.DiagRecord{
		Level:    "info",
		PluginID: id,
		Instance: "player-1",
		Source:   "js.console",
		Msg:      "player ready",
	})

	dataDir := t.TempDir()
	tmpDir := t.TempDir()
	prefsPath := filepath.Join(t.TempDir(), "custom-prefs.json")
	if err := os.WriteFile(filepath.Join(dataDir, "state.json"), []byte(`{"customNs":{"flag":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "data.bin"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "scratch.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefsPath, []byte(`{"overridePref":"yes"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var gotInst, gotExpr string
	win := NewPluginDevToolWindow(PluginDevToolDeps{
		PluginID:        id,
		DiagLog:         diag,
		DataDir:         dataDir,
		TempDir:         tmpDir,
		PreferencesPath: prefsPath,
		Config:          openMemConfig(t),
		EvalFunc: func(pluginID, instance, expr string) (any, error) {
			gotInst = instance
			gotExpr = expr
			return map[string]any{"plugin": pluginID, "instance": instance}, nil
		},
	})
	t.Cleanup(win.Close)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)

	if err := tt.Click("REPL Target"); err != nil {
		t.Fatalf("open REPL Target: %v", err)
	}
	tt.Frame()
	if err := tt.Click("player-1"); err != nil {
		t.Fatalf("choose player-1 target: %v", err)
	}
	tt.Frame()
	if err := tt.Focus("REPL Input"); err != nil {
		t.Fatalf("focus REPL Input: %v", err)
	}
	tt.Type("playerPing()")
	if err := tt.Click("Run"); err != nil {
		t.Fatalf("click Run: %v", err)
	}
	tt.Frame()
	if gotInst != "player-1" || gotExpr != "playerPing()" {
		t.Fatalf("EvalFunc got (%q, %q), want (player-1, playerPing())", gotInst, gotExpr)
	}
	if !tt.HasText(`"instance": "player-1"`) {
		t.Fatalf("expected custom EvalFunc output in REPL: %v", tt.Texts())
	}

	// Switch to State & Storage tab and verify custom paths + Load Namespace.
	if err := tt.Click("State & Storage"); err != nil {
		t.Fatalf("click State & Storage: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"customNs", `"flag": true`, `"overridePref": "yes"`, "data.bin", "5 B", "scratch.txt", "3 B"} {
		if !tt.HasText(want) {
			t.Fatalf("custom storage tab missing %q: %v", want, tt.Texts())
		}
	}

	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolUIAndSlotsTab(t *testing.T) {
	const id = "com.example.ui"
	const rival = "com.example.rival"

	slots := pluginui.NewSlotRegistry()
	// Register a winning replacement from rival (priority 1) and losing one from id (priority 10) -> Conflict!
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:        "rival-osc",
		PluginID:  rival,
		SlotID:    pluginui.SlotMainOSCBar,
		Kind:      pluginui.MutationReplace,
		Placement: pluginui.Placement{Priority: 1},
	}); err != nil {
		t.Fatalf("register rival osc: %v", err)
	}
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:        "demo-osc",
		PluginID:  id,
		SlotID:    pluginui.SlotMainOSCBar,
		Kind:      pluginui.MutationReplace,
		Placement: pluginui.Placement{Priority: 10},
	}); err != nil {
		t.Fatalf("register demo osc: %v", err)
	}
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "demo-sidebar-tab",
		PluginID: id,
		SlotID:   pluginui.SlotMainSidebarTabs,
		Kind:     pluginui.MutationInsert,
		Surface:  pluginui.SurfaceSpec{Mode: pluginui.SurfaceModeSDUI, SurfaceID: "panel"},
	}); err != nil {
		t.Fatalf("register sidebar tab: %v", err)
	}

	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)
	if err := sdui.Render(id, "panel", &pluginui.SDUINode{
		Type: "column",
		Key:  "root-col",
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "title-node", Props: map[string]any{"text": "Hello SDUI"}},
			{Type: "button", Key: "btn-node", Props: map[string]any{"label": "Sync"}},
		},
	}); err != nil {
		t.Fatalf("sdui Render: %v", err)
	}
	if surf, ok := sdui.Get(id, "panel"); ok {
		surf.RecordError(os.ErrInvalid)
	}

	pool := pluginui.NewSurfacePool(pluginui.SurfacePoolConfig{})
	wvHost := pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
		PluginID:     id,
		SurfaceID:    "overlay-main",
		InitialRoute: "/overlay",
	})
	pool.Register(wvHost)
	t.Cleanup(func() { wvHost.Dispose() })

	var highlighted []bool
	var inspectedSurface string
	win := NewPluginDevToolWindow(PluginDevToolDeps{
		PluginID: id,
		Slots:    slots,
		SDUI:     sdui,
		Surfaces: pool,
		Config:   openMemConfig(t),
		OnHighlightSlots: func(enabled bool) {
			highlighted = append(highlighted, enabled)
		},
		OnOpenWebViewInspector: func(pluginID, surfaceID string) {
			inspectedSurface = pluginID + "/" + surfaceID
		},
	})
	t.Cleanup(win.Close)
	win.SetActiveTab(1)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)

	for _, want := range []string{
		"main.osc.bar", "Conflict",
		"main.sidebar.tabs", "Active",
		"panel", "3 nodes", "rev 1", "ms", os.ErrInvalid.Error(),
		"<column>", "#root-col", "<text>", "#title-node", `text="Hello SDUI"`, "<button>", "#btn-node",
		"overlay-main", "Open WebView Inspector",
	} {
		if !tt.HasText(want) {
			t.Fatalf("UI & Slots tab missing %q: %v", want, tt.Texts())
		}
	}

	// Collapse SDUI root-col node and verify child disappears, then expand again.
	if err := tt.Click("#root-col"); err != nil {
		t.Fatalf("collapse SDUI root-col: %v", err)
	}
	tt.Frame()
	if tt.HasText("#title-node") {
		t.Fatalf("expected child #title-node hidden when #root-col collapsed: %v", tt.Texts())
	}
	if err := tt.Click("#root-col"); err != nil {
		t.Fatalf("expand SDUI root-col: %v", err)
	}
	tt.Frame()
	if !tt.HasText("#title-node") {
		t.Fatalf("expected child #title-node visible again after expand: %v", tt.Texts())
	}

	// Toggle Highlight Slots twice.
	if err := tt.Click("Highlight Slots"); err != nil {
		t.Fatalf("click Highlight Slots (ON): %v", err)
	}
	if err := tt.Click("Highlight Slots"); err != nil {
		t.Fatalf("click Highlight Slots (OFF): %v", err)
	}
	if len(highlighted) != 2 || !highlighted[0] || highlighted[1] {
		t.Fatalf("OnHighlightSlots calls = %v, want [true false]", highlighted)
	}

	// Click Open WebView Inspector.
	if err := tt.Click("Open WebView Inspector"); err != nil {
		t.Fatalf("click Open WebView Inspector: %v", err)
	}
	if inspectedSurface != id+"/overlay-main" {
		t.Fatalf("inspectedSurface = %q, want %q", inspectedSurface, id+"/overlay-main")
	}

	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolStateAndStorageTab(t *testing.T) {
	mgr, pluginsDir, id := newTestPluginManagerWithDemo(t)

	// Populate preferences file, @data, @tmp, and SQLite store.sqlite.
	prefsDir := filepath.Join(pluginsDir, ".preferences")
	if err := os.MkdirAll(prefsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	prefsBytes, _ := json.Marshal(map[string]any{"userToken": "abc", "quality": "4k"})
	if err := os.WriteFile(filepath.Join(prefsDir, id+".json"), prefsBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	dataDir := filepath.Join(pluginsDir, ".data", id)
	tmpDir := filepath.Join(pluginsDir, ".tmp", id)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "cache.json"), []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "subtitle.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nhi\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := plugin.OpenPluginDB(context.Background(), filepath.Join(dataDir, "store.sqlite"), 0)
	if err != nil {
		t.Fatalf("OpenPluginDB: %v", err)
	}
	if _, err := db.Exec(context.Background(), `CREATE TABLE watch_items (id INTEGER PRIMARY KEY, title TEXT)`); err != nil {
		_ = db.Close()
		t.Fatalf("CREATE TABLE: %v", err)
	}
	_ = db.Close()

	win := NewPluginDevToolWindow(PluginDevToolDeps{
		Plugins: mgr,
		Config:  openMemConfig(t),
	})
	t.Cleanup(win.Close)
	win.SetActiveTab(2)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)

	for _, want := range []string{
		"feed", `"title": "hello"`,
		`"themeMode": "cinema"`, `"quality": "4k"`,
		"cache.json", "subtitle.srt",
		"store.sqlite", "watch_items",
	} {
		if !tt.HasText(want) {
			t.Fatalf("State & Storage tab missing %q: %v", want, tt.Texts())
		}
	}

	// Update a key-value pair via StateHub.Set UI controls.
	if err := tt.Focus("State Key Path"); err != nil {
		t.Fatalf("focus State Key Path: %v", err)
	}
	tt.Type("count")
	if err := tt.Focus("State Value"); err != nil {
		t.Fatalf("focus State Value: %v", err)
	}
	tt.Type("42")
	if err := tt.Click("Set Value"); err != nil {
		t.Fatalf("click Set Value: %v", err)
	}
	tt.Frame()

	if got := mgr.StateHub(id).Get("feed", "count"); got != float64(42) {
		t.Fatalf("StateHub.Get(feed, count) = %v (%T), want 42", got, got)
	}
	if !tt.HasText(`"count": 42`) {
		t.Fatalf("expected updated JSON with count: 42: %v", tt.Texts())
	}

	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolNetworkPermissionsAndPerformanceTabs(t *testing.T) {
	mgr, _, id := newTestPluginManagerWithDemo(t)

	// Record network denied, slow input handler, and lifecycle diagnostics.
	mgr.Record(plugin.DiagRecord{
		Level:    "error",
		PluginID: id,
		Instance: "global",
		Source:   "network",
		Code:     plugin.ERR_DOMAIN_NOT_ALLOWED,
		Msg:      "blocked request to https://evil.invalid/api",
	})
	mgr.Record(plugin.DiagRecord{
		Level:      "warn",
		PluginID:   id,
		Instance:   "player-1",
		Source:     "input",
		Code:       plugin.WARN_SLOW_INPUT_HANDLER,
		Msg:        "keydown handler took 84.5 ms",
		DurationMs: 84.5,
	})

	win := NewPluginDevToolWindow(PluginDevToolDeps{
		Plugins: mgr,
		Config:  openMemConfig(t),
	})
	t.Cleanup(win.Close)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)

	// Tab 4: Network & Permissions
	if err := tt.Click("Network & Permissions"); err != nil {
		t.Fatalf("click Network & Permissions: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"L1", "ui-slots",
		"L2", "ui-modify",
		"L4", "network-request",
		"api.example.com", "*.cdn.example.org",
		plugin.ERR_DOMAIN_NOT_ALLOWED, "blocked request to https://evil.invalid/api",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Network & Permissions tab missing %q: %v", want, tt.Texts())
		}
	}

	// Trigger Soft Reload from header bar and check Performance & Lifecycle tab.
	if err := tt.Click("Soft Reload"); err != nil {
		t.Fatalf("click Soft Reload: %v", err)
	}
	if err := tt.Click("Performance & Lifecycle"); err != nil {
		t.Fatalf("click Performance & Lifecycle: %v", err)
	}
	tt.Frame()

	for _, want := range []string{
		"Active", "onStartup",
		"64 MiB", "10s", "50 ms",
		plugin.WARN_SLOW_INPUT_HANDLER, "keydown handler took 84.5 ms",
		"Soft", "Success",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Performance & Lifecycle tab missing %q: %v", want, tt.Texts())
		}
	}

	// Also test Manifest Reload and verify second entry in reload history.
	if err := tt.Click("Manifest Reload"); err != nil {
		t.Fatalf("click Manifest Reload: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Manifest") {
		t.Fatalf("expected Manifest entry in reload history: %v", tt.Texts())
	}

	t.Run("user switches languages while viewing plugin performance", func(t *testing.T) {
		// Given the open performance tab with a loaded plugin.
		defer tt.SetLocale("")
		for _, tc := range []struct{ locale, tab, section string }{
			{"zh-Hans", "性能与生命周期", "运行时资源预算"},
			{"ja", "パフォーマンスとライフサイクル", "ランタイムのリソース制限"},
			{"ko", "성능 및 수명 주기", "런타임 리소스 제한"},
			{"en", "Performance & Lifecycle", "RUNTIME BUDGETS"},
		} {
			// When the user changes the application language.
			tt.SetLocale(tc.locale)
			tt.Frame()
			// Then both the tab and section heading follow the new language.
			if !tt.HasText(tc.tab) || !tt.HasText(tc.section) {
				t.Errorf("%s: expected %q and %q in %v", tc.locale, tc.tab, tc.section, tt.Texts())
			}
		}
	})
	tt.Frame()

	if win.IsOpen() || win.Window() != nil {
		t.Fatal("expected IsOpen() == false and Window() == nil in headless tester")
	}

	assertDevToolReactiveClean(t, tt)
}

func TestPluginDevToolSelectPluginAndErrorSlotStatus(t *testing.T) {
	slots := pluginui.NewSlotRegistry()
	// Register one overridden replacement for plugin A, and check SelectPlugin switches between A and B.
	if err := slots.RegisterMutation(pluginui.SlotMutation{
		ID:       "a-replace",
		PluginID: "com.example.a",
		SlotID:   pluginui.SlotMainOSCBar,
		Kind:     pluginui.MutationReplace,
	}); err != nil {
		t.Fatal(err)
	}
	slots.SetUserReplaceWinner(pluginui.SlotMainOSCBar, "builtin")

	diag := plugin.NewDiagLog("")
	diag.Record(plugin.DiagRecord{PluginID: "com.example.a", Level: "info", Instance: "global", Source: "js.console", Msg: "msg-from-a"})
	diag.Record(plugin.DiagRecord{PluginID: "com.example.b", Level: "info", Instance: "global", Source: "js.console", Msg: "msg-from-b"})

	win := NewPluginDevToolWindow(PluginDevToolDeps{
		PluginID: "com.example.a",
		Slots:    slots,
		DiagLog:  diag,
		Config:   openMemConfig(t),
	})
	t.Cleanup(win.Close)

	tt := ui.NewTester(win.View, 860, 620)
	t.Cleanup(tt.Close)
	if !tt.HasText("msg-from-a") || tt.HasText("msg-from-b") {
		t.Fatalf("expected only plugin A logs initially: %v", tt.Texts())
	}

	win.SelectPlugin("com.example.b")
	tt.Frame()
	if tt.HasText("msg-from-a") || !tt.HasText("msg-from-b") {
		t.Fatalf("expected plugin B logs after SelectPlugin: %v", tt.Texts())
	}

	win.SelectPlugin("com.example.a")
	win.SetActiveTab(1)
	tt.Frame()
	if !tt.HasText("Overridden") {
		t.Fatalf("expected Overridden status when builtin wins override: %v", tt.Texts())
	}

	// Verify classifySlotMutationStatus returns Error for invalid/protected slot.
	st, _ := classifySlotMutationStatus(pluginui.SlotMutation{
		ID:       "bad",
		PluginID: "com.example.a",
		SlotID:   "nonexistent.slot",
		Kind:     pluginui.MutationInsert,
	}, slots.Snapshot())
	if st != "Error" {
		t.Fatalf("classifySlotMutationStatus for unknown slot = %q, want Error", st)
	}
	if !strings.Contains(devtoolFormatFileSize(0), "0 B") {
		t.Fatalf("devtoolFormatFileSize(0) unexpected")
	}

	assertDevToolReactiveClean(t, tt)
}

// Surface: native inspector with a real plugin that never calls console.log.
func TestPluginDevToolSilentPlugin(t *testing.T) {
	t.Run("user sees successful activation and one log for every reload", func(t *testing.T) {
		// Given a silent active plugin.
		mgr, _, id := newTestPluginManagerWithDemo(t)
		win := NewPluginDevToolWindow(PluginDevToolDeps{PluginID: id, Plugins: mgr, Config: openMemConfig(t)})
		t.Cleanup(win.Close)
		tt := ui.NewTesterWith(win.View, 860, 620, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		tt.Frame()
		if !tt.HasText("Plugin activated") {
			t.Fatalf("missing activation: %v", tt.Texts())
		}
		// When reloading from inside the console.
		if err := tt.Click("Soft Reload"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then a refresh and a subscriber notification share one diagnostic row.
		if !tt.HasText("Plugin reloaded") || len(win.records.Peek()) != len(mgr.QueryDiag(plugin.DiagFilter{PluginID: id})) {
			t.Fatalf("console history differs from diagnostics: %v", tt.Texts())
		}
		assertDevToolReactiveClean(t, tt)
	})
}
