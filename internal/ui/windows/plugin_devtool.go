package windows

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/sqlite"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const devtoolTabCount = 5

var devtoolCanonicalSources = []string{
	"js.console",
	"js.exception",
	"webview.console",
	"webview.error",
	"host.rpc",
	"ui.slot",
	"ui.patch",
	"permission",
	"network",
	"vfs",
	"lifecycle",
}

var devtoolLevelSeverity = map[string]int{
	"trace": 0,
	"debug": 1,
	"info":  2,
	"warn":  3,
	"error": 4,
}

var devtoolProbeNamespaces = []string{
	"default",
	"main",
	"app",
	"state",
	"store",
	"feed",
	"ui",
	"cache",
	"session",
	"settings",
	"player",
	"bridge",
	"reload",
}

// PluginDevToolDeps configures a native 5-tab PluginDevToolWindow.
type PluginDevToolDeps struct {
	PluginID               string
	Plugins                *plugin.Manager
	Slots                  *pluginui.SlotRegistry
	SDUI                   *pluginui.SDUISurfaceStore
	Surfaces               *pluginui.SurfacePool
	DiagLog                *plugin.DiagLog
	Config                 *config.Store
	DataDir                string
	TempDir                string
	PreferencesPath        string
	EvalFunc               func(pluginID, instance, expr string) (any, error)
	OnHighlightSlots       func(enabled bool)
	OnOpenWebViewInspector func(pluginID, surfaceID string)
}

type devtoolREPLItem struct {
	ID       uint64
	Instance string
	Expr     string
	Output   string
	IsError  bool
}

type devtoolSlotRow struct {
	Mutation pluginui.SlotMutation
	Status   string // Active | Overridden | Conflict | Error
	Detail   string
}

type devtoolSDUITreeRow struct {
	RowKey   string
	NodeKey  string
	Type     string
	Summary  string
	Depth    int
	HasKids  bool
	KidCount int
}

type devtoolFileItem struct {
	RelPath string
	Size    int64
}

type devtoolSQLiteInfo struct {
	Exists bool
	Path   string
	Size   int64
	Tables []string
	Err    string
}

type devtoolReloadEntry struct {
	ID        uint64
	Timestamp time.Time
	Mode      string // Soft | Manifest
	Success   bool
	Err       string
}

type devtoolPermItem struct {
	Name        string
	Level       plugin.PermissionLevel
	Known       bool
	Description string
}

// PluginDevToolWindow implements BeePlayer's 5-tab Dark Cinema HUD Plugin Developer Tools window.
// Tabs: Console & Logs, UI & Slots, State & Storage, Network & Permissions, Performance & Lifecycle.
type PluginDevToolWindow struct {
	deps   PluginDevToolDeps
	diag   *plugin.DiagLog
	poster uiPoster

	mu  sync.Mutex
	win *mygo.Window

	nextREPLID   atomic.Uint64
	nextReloadID atomic.Uint64

	activeTab      *ui.Signal[int]
	pluginID       *ui.Signal[string]
	pluginsSnap    *ui.Signal[[]*plugin.ManagedPlugin]
	records        *ui.Signal[[]plugin.DiagRecord]
	minSeq         *ui.Signal[uint64]
	logInstance    *ui.Signal[string]
	logMinLevel    *ui.Signal[string]
	logSource      *ui.Signal[string]
	logSearch      *ui.Signal[string]
	expandedLogs   *ui.Signal[map[uint64]bool]
	replInstance   *ui.Signal[string]
	replExpr       *ui.Signal[string]
	replHistory    *ui.Signal[[]devtoolREPLItem]
	highlightSlots *ui.Signal[bool]
	slotsRev       *ui.Signal[uint64]
	sduiRev        *ui.Signal[uint64]
	surfacesRev    *ui.Signal[uint64]
	sduiCollapsed  *ui.Signal[map[string]bool]

	stateNamespace  *ui.Signal[string]
	stateCustomNS   *ui.Signal[string]
	stateKnownNS    *ui.Signal[[]string]
	stateJSON       *ui.Signal[string]
	stateKeyPath    *ui.Signal[string]
	stateValueInput *ui.Signal[string]
	stateFeedback   *ui.Signal[string]
	prefsJSON       *ui.Signal[string]
	prefsPathText   *ui.Signal[string]
	dataFiles       *ui.Signal[[]devtoolFileItem]
	tmpFiles        *ui.Signal[[]devtoolFileItem]
	sqliteSummary   *ui.Signal[devtoolSQLiteInfo]

	reloadHistory *ui.Signal[[]devtoolReloadEntry]
	statusMsg     *ui.Signal[string]

	customNamespaces []string
}

// NewPluginDevToolWindow constructs a PluginDevToolWindow controller.
func NewPluginDevToolWindow(deps PluginDevToolDeps) *PluginDevToolWindow {
	diag := deps.DiagLog
	if diag == nil && deps.Plugins != nil {
		diag = deps.Plugins.DiagLog
	}

	var initialPlugins []*plugin.ManagedPlugin
	if deps.Plugins != nil {
		initialPlugins = sortedPlugins(deps.Plugins.Plugins())
	}
	initialID := strings.TrimSpace(deps.PluginID)
	if initialID == "" && len(initialPlugins) > 0 {
		initialID = initialPlugins[0].Manifest.Identifier
	}

	var slotsRev uint64
	if deps.Slots != nil {
		slotsRev = deps.Slots.Revision()
	}

	w := &PluginDevToolWindow{
		deps:            deps,
		diag:            diag,
		activeTab:       ui.NewSignal(0),
		pluginID:        ui.NewSignal(initialID),
		pluginsSnap:     ui.NewSignalFunc(initialPlugins, nil),
		records:         ui.NewSignalFunc([]plugin.DiagRecord(nil), nil),
		minSeq:          ui.NewSignal[uint64](0),
		logInstance:     ui.NewSignal("All"),
		logMinLevel:     ui.NewSignal("trace"),
		logSource:       ui.NewSignal("All"),
		logSearch:       ui.NewSignal(""),
		expandedLogs:    ui.NewSignalFunc(map[uint64]bool{}, nil),
		replInstance:    ui.NewSignal("global"),
		replExpr:        ui.NewSignal(""),
		replHistory:     ui.NewSignalFunc([]devtoolREPLItem(nil), nil),
		highlightSlots:  ui.NewSignal(false),
		slotsRev:        ui.NewSignal(slotsRev),
		sduiRev:         ui.NewSignal[uint64](0),
		surfacesRev:     ui.NewSignal[uint64](0),
		sduiCollapsed:   ui.NewSignalFunc(map[string]bool{}, nil),
		stateNamespace:  ui.NewSignal(""),
		stateCustomNS:   ui.NewSignal(""),
		stateKnownNS:    ui.NewSignalFunc([]string(nil), slices.Equal),
		stateJSON:       ui.NewSignal("{}"),
		stateKeyPath:    ui.NewSignal(""),
		stateValueInput: ui.NewSignal(""),
		stateFeedback:   ui.NewSignal(""),
		prefsJSON:       ui.NewSignal("{}"),
		prefsPathText:   ui.NewSignal(""),
		dataFiles:       ui.NewSignalFunc([]devtoolFileItem(nil), nil),
		tmpFiles:        ui.NewSignalFunc([]devtoolFileItem(nil), nil),
		sqliteSummary:   ui.NewSignalFunc(devtoolSQLiteInfo{}, nil),
		reloadHistory:   ui.NewSignalFunc([]devtoolReloadEntry(nil), nil),
		statusMsg:       ui.NewSignal(""),
	}

	w.refreshLogs()
	w.refreshStorage()
	return w
}

func sortedPlugins(in []*plugin.ManagedPlugin) []*plugin.ManagedPlugin {
	out := append([]*plugin.ManagedPlugin(nil), in...)
	slices.SortFunc(out, func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(a.Manifest.Identifier, b.Manifest.Identifier)
	})
	return out
}

// ActiveTab returns the active tab index (0..4).
func (w *PluginDevToolWindow) ActiveTab() int { return w.activeTab.Peek() }

// SetActiveTab switches the active DevTool tab.
func (w *PluginDevToolWindow) SetActiveTab(idx int) {
	if idx < 0 {
		idx = 0
	} else if idx >= devtoolTabCount {
		idx = devtoolTabCount - 1
	}
	w.activeTab.Set(idx)
	if idx == 1 {
		w.surfacesRev.Set(w.surfacesRev.Peek() + 1)
	} else if idx == 2 {
		w.refreshStorage()
	}
}

// SelectPlugin switches the inspected plugin ID and reloads logs and storage views.
func (w *PluginDevToolWindow) SelectPlugin(id string) {
	id = strings.TrimSpace(id)
	if id == "" || id == w.pluginID.Peek() {
		return
	}
	w.pluginID.Set(id)
	w.minSeq.Set(0)
	w.logInstance.Set("All")
	w.expandedLogs.Set(map[uint64]bool{})
	w.stateNamespace.Set("")
	w.stateFeedback.Set("")
	w.statusMsg.Set("")
	w.refreshPlugins()
	w.refreshLogs()
	w.refreshStorage()
}

// Window returns the underlying native mygo.Window if currently created.
func (w *PluginDevToolWindow) Window() *mygo.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win
}

// IsOpen reports whether the DevTool window is currently open.
func (w *PluginDevToolWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// Show creates (if needed) and focuses the PluginDevToolWindow.
func (w *PluginDevToolWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             i18n.T("plugin.devtool.title"),
		Width:             860,
		Height:            620,
		MinWidth:          680,
		MinHeight:         460,
		TitleBarStyle:     mygo.TitleBarHiddenInset,
		TitleBarHeight:    36,
		HideWindowButtons: studio.UseCustomWindowControls(),
		Vibrancy:          mygo.VibrancyGlass,
		VibrancyTint:      "rgba(14, 14, 18, 0.72)",
		StateKey:          "beeplayer.pluginDevTool",
		Content:           ui.View(w.View),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	// The first show can synchronously mount the view and query the window controls.
	win.SetWindowButtonsTheme(mygo.ThemeDark)
	return win
}

// Close closes the DevTool window if open.
func (w *PluginDevToolWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

func (w *PluginDevToolWindow) refreshPlugins() {
	if w.deps.Plugins == nil {
		return
	}
	list := sortedPlugins(w.deps.Plugins.Plugins())
	w.pluginsSnap.Set(list)
	if w.pluginID.Peek() == "" && len(list) > 0 {
		w.pluginID.Set(list[0].Manifest.Identifier)
	}
}

func (w *PluginDevToolWindow) currentPluginSnapshot() *plugin.ManagedPlugin {
	id := w.pluginID.Get()
	for _, p := range w.pluginsSnap.Get() {
		if p != nil && p.Manifest.Identifier == id {
			return p
		}
	}
	return nil
}

func (w *PluginDevToolWindow) currentPluginSnapshotPeek() *plugin.ManagedPlugin {
	id := w.pluginID.Peek()
	for _, p := range w.pluginsSnap.Peek() {
		if p != nil && p.Manifest.Identifier == id {
			return p
		}
	}
	return nil
}

func (w *PluginDevToolWindow) currentStateColor(st plugin.PluginState) (string, s.Color, s.Color) {
	switch st {
	case plugin.StateActive:
		return i18n.T("plugin.devtool.active"), inspectorOKBg, inspectorOKText
	case plugin.StateReadyLazy:
		return i18n.T("plugin.devtool.ready"), inspectorAccentBg, inspectorAccentText
	case plugin.StateFaulted:
		return i18n.T("plugin.devtool.faulted"), inspectorDangerBg, inspectorDangerText
	case plugin.StateSuspended:
		return i18n.T("plugin.devtool.suspended"), inspectorControlBg, inspectorTextKey
	case plugin.StateReloading:
		return i18n.T("plugin.devtool.reloading"), inspectorWarnBg, inspectorWarnText
	case plugin.StateActivating:
		return i18n.T("plugin.devtool.activating"), inspectorWarnBg, inspectorWarnText
	case plugin.StateDiscovered:
		return i18n.T("plugin.devtool.discovered"), inspectorControlBg, inspectorTextSubtle
	default:
		return i18n.T("common.unknown"), inspectorControlBg, inspectorTextKey
	}
}

func (w *PluginDevToolWindow) refreshLogs() {
	if w.diag == nil {
		w.records.Set(nil)
		return
	}
	id := w.pluginID.Peek()
	if id == "" {
		w.records.Set(nil)
		return
	}
	recs := w.diag.QueryDiag(plugin.DiagFilter{PluginID: id})
	w.records.Set(recs)
}

func (w *PluginDevToolWindow) clearLogs() {
	var maxSeq uint64
	for _, r := range w.records.Peek() {
		if r.Seq > maxSeq {
			maxSeq = r.Seq
		}
	}
	if w.diag != nil {
		for _, r := range w.diag.QueryDiag(plugin.DiagFilter{}) {
			if r.Seq > maxSeq {
				maxSeq = r.Seq
			}
		}
	}
	w.minSeq.Set(maxSeq)
	w.expandedLogs.Set(map[uint64]bool{})
	w.statusMsg.Set(i18n.T("plugin.devtool.cleared"))
}

func (w *PluginDevToolWindow) performReload(mode plugin.ReloadMode) {
	id := w.pluginID.Peek()
	modeLabel := i18n.T("plugin.devtool.soft")
	if mode == plugin.ReloadManifest {
		modeLabel = i18n.T("plugin.devtool.manifest")
	}
	if w.deps.Plugins == nil || id == "" {
		entry := devtoolReloadEntry{
			ID:        w.nextReloadID.Add(1),
			Timestamp: time.Now(),
			Mode:      modeLabel,
			Success:   false,
			Err:       "plugin manager unavailable",
		}
		w.appendReloadHistory(entry)
		w.statusMsg.Set(entry.Err)
		return
	}
	err := w.deps.Plugins.HotReload(id, mode)
	entry := devtoolReloadEntry{
		ID:        w.nextReloadID.Add(1),
		Timestamp: time.Now(),
		Mode:      modeLabel,
		Success:   err == nil,
	}
	if err != nil {
		entry.Err = err.Error()
		w.statusMsg.Set(i18n.Tf("plugin.devtool.reloadFailed", map[string]any{"mode": modeLabel, "error": err.Error()}))
	} else {
		w.statusMsg.Set(i18n.Tf("plugin.devtool.reloadOK", map[string]any{"mode": modeLabel}))
	}
	w.appendReloadHistory(entry)
	w.refreshPlugins()
	w.refreshLogs()
	w.refreshStorage()
	w.slotsRev.Set(w.slotsRev.Peek() + 1)
	w.sduiRev.Set(w.sduiRev.Peek() + 1)
	w.surfacesRev.Set(w.surfacesRev.Peek() + 1)
}

func (w *PluginDevToolWindow) appendReloadHistory(entry devtoolReloadEntry) {
	prev := w.reloadHistory.Peek()
	next := make([]devtoolReloadEntry, 0, len(prev)+1)
	next = append(next, entry)
	next = append(next, prev...)
	if len(next) > 50 {
		next = next[:50]
	}
	w.reloadHistory.Set(next)
}

func (w *PluginDevToolWindow) resolveEvalInstance(pluginID, instanceName string) (*plugin.PluginInstance, error) {
	if w.deps.Plugins == nil {
		return nil, fmt.Errorf("plugin manager unavailable")
	}
	if instanceName == "" || instanceName == "global" {
		inst := w.deps.Plugins.GlobalInstance(pluginID)
		if inst == nil {
			return nil, fmt.Errorf("global instance not running for %s", pluginID)
		}
		return inst, nil
	}
	candidates := w.deps.Plugins.PlayerInstances(instanceName)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("instance %q not found", instanceName)
	}
	hub := w.deps.Plugins.StateHub(pluginID)
	if hub != nil {
		for _, c := range candidates {
			if c != nil && c.StateHub() == hub {
				return c, nil
			}
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return nil, fmt.Errorf("instance %q does not match plugin %s", instanceName, pluginID)
}

func (w *PluginDevToolWindow) evalREPL() {
	expr := strings.TrimSpace(w.replExpr.Peek())
	if expr == "" {
		return
	}
	pluginID := w.pluginID.Peek()
	instName := strings.TrimSpace(w.replInstance.Peek())
	if instName == "" {
		instName = "global"
	}

	var (
		val any
		err error
	)
	if w.deps.EvalFunc != nil {
		val, err = w.deps.EvalFunc(pluginID, instName, expr)
	} else {
		var inst *plugin.PluginInstance
		inst, err = w.resolveEvalInstance(pluginID, instName)
		if err == nil {
			val, err = inst.Eval(expr)
		}
	}

	item := devtoolREPLItem{
		ID:       w.nextREPLID.Add(1),
		Instance: instName,
		Expr:     expr,
	}
	if err != nil {
		item.IsError = true
		item.Output = err.Error()
	} else {
		item.Output = formatREPLValue(val)
	}
	prev := w.replHistory.Peek()
	next := append(slices.Clone(prev), item)
	if len(next) > 200 {
		next = next[len(next)-200:]
	}
	w.replHistory.Set(next)
	w.replExpr.Set("")
}

func formatREPLValue(v any) string {
	if v == nil {
		return "undefined"
	}
	switch x := v.(type) {
	case string:
		return x
	case bool, int, int64, float64:
		return fmt.Sprint(x)
	default:
		b, err := json.MarshalIndent(x, "", "  ")
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
}

func (w *PluginDevToolWindow) resolvePluginPaths(id string, p *plugin.ManagedPlugin) (dataDir, tmpDir, prefsPath string) {
	var pluginsDir string
	if p != nil && !p.IsExternal && p.Root != "" {
		pluginsDir = filepath.Dir(p.Root)
	}

	resolveDirOverride := func(override string) string {
		if override == "" {
			return ""
		}
		if id != "" {
			sub := filepath.Join(override, id)
			if st, err := os.Stat(sub); err == nil && st.IsDir() {
				return sub
			}
		}
		return override
	}

	dataDir = resolveDirOverride(w.deps.DataDir)
	if dataDir == "" && pluginsDir != "" && id != "" {
		cand1 := filepath.Join(pluginsDir, ".data", id)
		cand2 := filepath.Join(filepath.Dir(pluginsDir), "plugin-data", id)
		if _, err := os.Stat(cand1); err == nil {
			dataDir = cand1
		} else if _, err := os.Stat(cand2); err == nil {
			dataDir = cand2
		} else {
			dataDir = cand1
		}
	}

	tmpDir = resolveDirOverride(w.deps.TempDir)
	if tmpDir == "" && pluginsDir != "" && id != "" {
		cand1 := filepath.Join(pluginsDir, ".tmp", id)
		cand2 := filepath.Join(filepath.Dir(pluginsDir), "plugin-tmp", id)
		if _, err := os.Stat(cand1); err == nil {
			tmpDir = cand1
		} else if _, err := os.Stat(cand2); err == nil {
			tmpDir = cand2
		} else {
			tmpDir = cand1
		}
	}

	if w.deps.PreferencesPath != "" {
		if st, err := os.Stat(w.deps.PreferencesPath); err == nil && st.IsDir() && id != "" {
			prefsPath = filepath.Join(w.deps.PreferencesPath, id+".json")
		} else {
			prefsPath = w.deps.PreferencesPath
		}
	} else if pluginsDir != "" && id != "" {
		prefsPath = filepath.Join(pluginsDir, ".preferences", id+".json")
	}
	return dataDir, tmpDir, prefsPath
}

func (w *PluginDevToolWindow) refreshStorage() {
	id := w.pluginID.Peek()
	p := w.currentPluginSnapshotPeek()
	dataDir, tmpDir, prefsPath := w.resolvePluginPaths(id, p)

	// 1. Auto-detect BeePlayer state namespaces
	var hub *plugin.StateHub
	if w.deps.Plugins != nil && id != "" {
		hub = w.deps.Plugins.StateHub(id)
	}
	seenNS := map[string]bool{}
	var namespaces []string
	addNS := func(ns string) {
		ns = strings.TrimSpace(ns)
		if ns == "" || seenNS[ns] {
			return
		}
		seenNS[ns] = true
		namespaces = append(namespaces, ns)
	}

	var diskStores map[string]any
	if dataDir != "" {
		if raw, err := os.ReadFile(filepath.Join(dataDir, "state.json")); err == nil {
			if json.Unmarshal(raw, &diskStores) == nil {
				for ns := range diskStores {
					addNS(ns)
				}
			}
		}
	}

	if hub != nil {
		candidates := make([]string, 0, 24)
		if id != "" {
			candidates = append(candidates, id)
			if dot := strings.LastIndex(id, "."); dot >= 0 && dot+1 < len(id) {
				candidates = append(candidates, id[dot+1:])
			}
		}
		if p != nil {
			for _, nav := range p.Manifest.Contributes.WelcomeNav {
				candidates = append(candidates, nav.ID, strings.TrimPrefix(nav.Route, "/"))
			}
			for _, tab := range p.Manifest.Contributes.MainSidebarTabs {
				candidates = append(candidates, tab.ID)
			}
			for _, pg := range p.Manifest.Contributes.SettingsPages {
				candidates = append(candidates, pg.ID)
			}
			for _, mut := range p.Manifest.Contributes.SlotMutations {
				candidates = append(candidates, mut.ID)
			}
		}
		candidates = append(candidates, devtoolProbeNamespaces...)
		candidates = append(candidates, w.customNamespaces...)
		for _, ns := range candidates {
			if ns != "" && hub.Get(ns, "") != nil {
				addNS(ns)
			}
		}
	}
	for _, ns := range w.customNamespaces {
		if ns != "" {
			addNS(ns)
		}
	}
	slices.Sort(namespaces)
	w.stateKnownNS.Set(namespaces)

	selectedNS := strings.TrimSpace(w.stateNamespace.Peek())
	if selectedNS == "" && len(namespaces) > 0 {
		selectedNS = namespaces[0]
		w.stateNamespace.Set(selectedNS)
	} else if selectedNS != "" && !seenNS[selectedNS] && len(namespaces) > 0 {
		selectedNS = namespaces[0]
		w.stateNamespace.Set(selectedNS)
	}
	w.updateStateJSON(selectedNS, hub, diskStores)

	// 2. Preferences JSON (Manifest.PreferenceDefaults + .preferences/<id>.json)
	mergedPrefs := map[string]any{}
	if p != nil && len(p.Manifest.PreferenceDefaults) > 0 {
		maps.Copy(mergedPrefs, p.Manifest.PreferenceDefaults)
	}
	if prefsPath != "" {
		if raw, err := os.ReadFile(prefsPath); err == nil {
			var onDisk map[string]any
			if json.Unmarshal(raw, &onDisk) == nil {
				maps.Copy(mergedPrefs, onDisk)
			}
		}
	}
	w.prefsPathText.Set(prefsPath)
	if len(mergedPrefs) == 0 {
		w.prefsJSON.Set("{}")
	} else if b, err := json.MarshalIndent(mergedPrefs, "", "  "); err == nil {
		w.prefsJSON.Set(string(b))
	}

	// 3. @data & @tmp sandbox files
	w.dataFiles.Set(listSandboxFiles(dataDir))
	w.tmpFiles.Set(listSandboxFiles(tmpDir))

	// 4. SQLite store.sqlite summary
	w.sqliteSummary.Set(readSQLiteSummary(dataDir))
}

func (w *PluginDevToolWindow) updateStateJSON(ns string, hub *plugin.StateHub, diskStores map[string]any) {
	if ns == "" {
		w.stateJSON.Set("{}")
		return
	}
	var val any
	if hub != nil {
		val = hub.Get(ns, "")
	}
	if val == nil && diskStores != nil {
		val = diskStores[ns]
	}
	if val == nil {
		w.stateJSON.Set("null")
		return
	}
	b, err := json.MarshalIndent(val, "", "  ")
	if err != nil {
		w.stateJSON.Set(fmt.Sprint(val))
		return
	}
	w.stateJSON.Set(string(b))
}

func (w *PluginDevToolWindow) selectStateNamespace(ns string) {
	ns = strings.TrimSpace(ns)
	if ns == "" {
		return
	}
	if !slices.Contains(w.customNamespaces, ns) {
		w.customNamespaces = append(w.customNamespaces, ns)
	}
	w.stateNamespace.Set(ns)
	w.stateFeedback.Set("")
	w.refreshStorage()
}

func (w *PluginDevToolWindow) applyStateSet() {
	id := w.pluginID.Peek()
	ns := strings.TrimSpace(w.stateNamespace.Peek())
	if ns == "" {
		ns = strings.TrimSpace(w.stateCustomNS.Peek())
	}
	path := strings.TrimSpace(w.stateKeyPath.Peek())
	rawVal := strings.TrimSpace(w.stateValueInput.Peek())
	if ns == "" {
		w.stateFeedback.Set(i18n.T("plugin.devtool.selectNamespace"))
		return
	}
	if path == "" {
		w.stateFeedback.Set(i18n.T("plugin.devtool.enterKey"))
		return
	}
	if w.deps.Plugins == nil {
		w.stateFeedback.Set(i18n.T("plugin.devtool.noManager"))
		return
	}
	hub := w.deps.Plugins.StateHub(id)
	if hub == nil {
		w.stateFeedback.Set(i18n.T("plugin.devtool.noHub"))
		return
	}
	var parsed any
	if rawVal == "" {
		parsed = ""
	} else if err := json.Unmarshal([]byte(rawVal), &parsed); err != nil {
		parsed = rawVal
	}
	if err := hub.Set(ns, path, parsed); err != nil {
		w.stateFeedback.Set(err.Error())
		return
	}
	w.stateFeedback.Set(fmt.Sprintf("%s.%s = %s", ns, path, formatREPLValue(parsed)))
	w.refreshStorage()
}

func listSandboxFiles(dir string) []devtoolFileItem {
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	var items []devtoolFileItem
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			rel = d.Name()
		}
		var size int64
		if fi, err := d.Info(); err == nil {
			size = fi.Size()
		}
		items = append(items, devtoolFileItem{
			RelPath: filepath.ToSlash(rel),
			Size:    size,
		})
		return nil
	})
	slices.SortFunc(items, func(a, b devtoolFileItem) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return items
}

func readSQLiteSummary(dataDir string) devtoolSQLiteInfo {
	if dataDir == "" {
		return devtoolSQLiteInfo{}
	}
	dbPath := filepath.Join(dataDir, "store.sqlite")
	st, err := os.Stat(dbPath)
	if err != nil || !st.Mode().IsRegular() {
		return devtoolSQLiteInfo{Path: dbPath}
	}
	info := devtoolSQLiteInfo{
		Exists: true,
		Path:   dbPath,
		Size:   st.Size(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true, BusyTimeout: time.Second})
	if err != nil {
		info.Err = err.Error()
		return info
	}
	defer db.Close()
	rows, err := db.Query(ctx, `SELECT name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		info.Err = err.Error()
		return info
	}
	for _, r := range rows.Values {
		if len(r) > 0 {
			if name, ok := r[0].(string); ok && name != "" {
				info.Tables = append(info.Tables, name)
			}
		}
	}
	return info
}

func devtoolFormatFileSize(size int64) string {
	if size == 0 {
		return "0 B"
	}
	return formatBytes(size)
}

// View builds the 5-tab Dark Cinema HUD PluginDevToolWindow UI.
func (w *PluginDevToolWindow) View() {
	w.poster.bind()
	ctx := ui.Current()
	var vibrant ui.Reader[bool]
	var titleBar ui.Reader[ui.TitleBar]
	if ctx != nil {
		vibrant = ctx.Vibrancy()
		titleBar = ctx.TitleBar()
		ctx.Root().Style(s.Dynamic(func() s.Attr {
			if vibrant.Get() {
				return s.Background(s.Transparent)
			}
			return s.Background(inspectorFallbackBg)
		}))
	}

	if w.diag != nil {
		unsubDiag := w.diag.SubscribeDiag(func(r plugin.DiagRecord) {
			w.poster.post(func() {
				if r.PluginID != w.pluginID.Peek() {
					return
				}
				prev := w.records.Peek()
				// A refresh can already include a queued subscriber notification.
				at, found := slices.BinarySearchFunc(prev, r.Seq, func(row plugin.DiagRecord, seq uint64) int {
					return cmp.Compare(row.Seq, seq)
				})
				if found {
					return
				}
				next := slices.Insert(slices.Clone(prev), at, r)
				if len(next) > 2000 {
					next = next[len(next)-2000:]
				}
				w.records.Set(next)
			})
		})
		ui.OnCleanup(unsubDiag)
	}
	if w.deps.Slots != nil {
		unsubSlots := w.deps.Slots.Subscribe(func() {
			w.poster.post(func() {
				w.slotsRev.Set(w.deps.Slots.Revision())
			})
		})
		ui.OnCleanup(unsubSlots)
	}
	if w.deps.SDUI != nil {
		unsubSDUI := w.deps.SDUI.Subscribe(func(pluginID, _ string) {
			w.poster.post(func() {
				if pluginID == w.pluginID.Peek() {
					w.sduiRev.Set(w.sduiRev.Peek() + 1)
				}
			})
		})
		ui.OnCleanup(unsubSDUI)
	}

	var stateUnsubMu sync.Mutex
	var stateUnsub func()
	ui.Watch(func() string {
		return w.pluginID.Get() + "\x00" + w.stateNamespace.Get()
	}, func(pair, _ string) {
		stateUnsubMu.Lock()
		if stateUnsub != nil {
			stateUnsub()
			stateUnsub = nil
		}
		stateUnsubMu.Unlock()
		pid, ns, _ := strings.Cut(pair, "\x00")
		if w.deps.Plugins == nil || pid == "" || ns == "" {
			return
		}
		hub := w.deps.Plugins.StateHub(pid)
		if hub == nil {
			return
		}
		unsub := hub.Subscribe(ns, "", func(any) {
			w.poster.post(func() { w.refreshStorage() })
		})
		stateUnsubMu.Lock()
		stateUnsub = unsub
		stateUnsubMu.Unlock()
	})
	ui.OnCleanup(func() {
		stateUnsubMu.Lock()
		if stateUnsub != nil {
			stateUnsub()
			stateUnsub = nil
		}
		stateUnsubMu.Unlock()
	})

	shellStyle := []s.Attr{
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.TextColor(inspectorTextPrimary),
		s.Align(s.Stretch),
		s.Overflow(s.Clip),
	}
	if vibrant != nil {
		shellStyle = append(shellStyle, s.Dynamic(func() s.Attr {
			if vibrant.Get() {
				return s.Background(inspectorVibrantWash)
			}
			return s.Background(inspectorFallbackBg)
		}))
	} else {
		shellStyle = append(shellStyle, s.Background(inspectorFallbackBg))
	}

	ui.Themed(inspectorDarkTheme).
		Style(shellStyle...).
		Children(func() {
			ui.Column().
				Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Align(s.Stretch)).
				Children(func() {
					w.renderHeaderBar(titleBar)
					w.renderSegmentedTabs()
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(inspectorSectionRule))
					ui.TabPanels(w.activeTab,
						w.renderConsoleTab,
						w.renderUIAndSlotsTab,
						w.renderStateStorageTab,
						w.renderNetworkPermissionsTab,
						w.renderPerformanceLifecycleTab,
					).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				})
		})
}

func (w *PluginDevToolWindow) renderHeaderBar(titleBar ui.Reader[ui.TitleBar]) {
	pluginIDs := ui.NewMemoFunc(func() []string {
		list := w.pluginsSnap.Get()
		out := make([]string, 0, len(list))
		for _, p := range list {
			if p != nil {
				out = append(out, p.Manifest.Identifier)
			}
		}
		if cur := w.pluginID.Get(); cur != "" && !slices.Contains(out, cur) {
			out = append([]string{cur}, out...)
		}
		return out
	}, slices.Equal)

	ui.Column().
		Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Stretch)).
		Children(func() {
			// Draggable window header strip clearing macOS traffic lights or hosting
			// BeePlayer's custom Windows caption buttons.
			ui.Row().
				DragWindow().
				Style(s.Dynamic(func() s.Attr {
					var tb ui.TitleBar
					if titleBar != nil {
						tb = titleBar.Get()
					}
					h := max(tb.Height, inspectorHeaderMinH)
					if studio.ShowCustomWindowControls(runtime.GOOS, tb) {
						return s.Of(
							s.Width(s.Fill),
							s.Height(h),
							s.NoShrink(true),
							s.Padding(0, 8, 0, 14),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(8),
						)
					}
					side := max(tb.Left, tb.Right)
					if side < 72 {
						side = 72
					}
					return s.Of(
						s.Width(s.Fill),
						s.Height(h),
						s.NoShrink(true),
						s.Padding(0, side),
						s.Align(s.Center),
						s.Justify(s.Center),
					)
				})).
				Children(func() {
					ui.Text(func() string {
						return i18n.T("plugin.devtool.title")
					}).Style(
						s.FontSize(12),
						s.FontWeight(s.Semibold),
						s.LetterSpacing(-0.1),
						s.SingleLine(true),
						s.TextColor(inspectorTextTitle),
					)
					ui.Show(func() bool {
						var tb ui.TitleBar
						if titleBar != nil {
							tb = titleBar.Get()
						}
						return studio.ShowCustomWindowControls(runtime.GOOS, tb)
					}, func() {
						studio.WindowControls(studio.WindowControlsOptions{
							Window:     w.Window,
							Variant:    studio.WindowControlsCinema,
							ButtonSize: 26,
							Radius:     6,
							IconSize:   11.5,
							Gap:        3,
							ForceShow:  true,
						})
					})
				})

			// Plugin identity + lifecycle pill + action buttons.
			ui.Row().
				Style(s.Width(s.Fill), s.Padding(2, 14, 8, 14), s.Gap(8), s.Align(s.Center), s.Wrap(true)).
				Children(func() {
					// Plugin name & identifier
					ui.Column().Style(s.Grow(1), s.MinWidth(180), s.Gap(1)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(func() string {
								if p := w.currentPluginSnapshot(); p != nil && p.Manifest.Name != "" {
									return p.Manifest.Name
								}
								if id := w.pluginID.Get(); id != "" {
									return id
								}
								return i18n.T("plugin.devtool.noSelection")
							}).Style(
								s.FontSize(13),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.TextColor(inspectorTextStrong),
							)

							// Lifecycle status pill
							ui.Dynamic(func() {
								var st plugin.PluginState
								if p := w.currentPluginSnapshot(); p != nil {
									st = p.State
								}
								label, bg, fg := w.currentStateColor(st)
								inspectorSoftPill(label, bg, fg)
							})
						})

						ui.Text(func() string {
							id := w.pluginID.Get()
							if id == "" {
								return "—"
							}
							if p := w.currentPluginSnapshot(); p != nil && p.Manifest.Version != "" {
								return fmt.Sprintf("%s · v%s", id, p.Manifest.Version)
							}
							return id
						}).Style(
							s.Font("monospace"),
							s.FontSize(10.5),
							s.SingleLine(true),
							s.TextColor(inspectorTextKey),
						)
					})

					// Optional plugin switcher when multiple plugins are discovered
					ui.Show(func() bool { return len(pluginIDs.Get()) > 1 }, func() {
						sel := windowSelectNamed(w.deps.Config, w.pluginID, pluginIDs, func(id string) string {
							for _, p := range w.pluginsSnap.Get() {
								if p != nil && p.Manifest.Identifier == id {
									return p.Manifest.Name + " (" + id + ")"
								}
							}
							return id
						})
						sel.Label("Select Plugin").
							OnChange(func() {
								w.minSeq.Set(0)
								w.logInstance.Set("All")
								w.expandedLogs.Set(map[uint64]bool{})
								w.stateNamespace.Set("")
								w.refreshLogs()
								w.refreshStorage()
							}).
							Style(s.Width(176), s.Height(32), s.MinHeight(32), s.Radius(16))
					})

					// Status message feedback
					ui.Show(func() bool { return w.statusMsg.Get() != "" }, func() {
						ui.Text(w.statusMsg.Get).Style(
							s.FontSize(10.5),
							s.SingleLine(true),
							s.TextColor(inspectorTextKey),
						)
					})

					devtoolActionButton(
						func() string { return i18n.T("plugin.devtool.softReload") },
						"Soft Reload",
						func() { w.performReload(plugin.ReloadSoft) },
					)
					devtoolActionButton(
						func() string { return i18n.T("plugin.devtool.manifestReload") },
						"Manifest Reload",
						func() { w.performReload(plugin.ReloadManifest) },
					)
					devtoolActionButton(
						func() string { return i18n.T("plugin.devtool.clear") },
						"Clear Logs",
						w.clearLogs,
					)
				})
		})
}

func (w *PluginDevToolWindow) renderSegmentedTabs() {
	tabs := []func() string{
		func() string { return i18n.T("plugin.devtool.console") },
		func() string { return i18n.T("plugin.devtool.slots") },
		func() string { return i18n.T("plugin.devtool.state") },
		func() string { return i18n.T("plugin.devtool.network") },
		func() string { return i18n.T("plugin.devtool.performance") },
	}
	ui.Box().
		Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 14, 8, 14)).
		Children(func() {
			ui.Row().
				Role(ui.RoleTabList).
				Label("DevTool Tabs").
				Material(glass.Glass{
					Interactive: true,
					Native:      true,
					Style:       glass.Regular,
					Tint:        inspectorSegTrackTint,
					Clarity:     0.30,
				}).
				Style(
					s.Width(s.Fill),
					s.Height(inspectorTabBarH),
					s.Background(inspectorSegTrackTint),
					s.Radius(999),
					s.Padding(2),
					s.Gap(2),
					s.Align(s.Center),
				).
				Children(func() {
					for idx, titleFn := range tabs {
						tabIdx := idx
						fn := titleFn
						ui.ButtonBase().
							Role(ui.RoleTab).
							Label(fn).
							Checked(func() bool { return w.activeTab.Get() == tabIdx }).
							OnClick(func() { w.SetActiveTab(tabIdx) }).
							Style(s.Dynamic(func() s.Attr {
								active := w.activeTab.Get() == tabIdx
								base := s.Of(
									s.Grow(1),
									s.MinWidth(0),
									s.Height(inspectorTabBarH-4),
									s.Padding(0, 6),
									s.Radius(999),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(inspectorTabTransition),
								)
								if active {
									return s.Of(base, s.Background(inspectorSegActiveBg), s.TextColor(inspectorTextStrong))
								}
								return s.Of(
									base,
									s.Background(s.Transparent),
									s.TextColor(inspectorSegInactiveTxt),
									s.Hover(s.Background(inspectorSegHoverBg), s.TextColor(inspectorTextPrimary)),
									s.Pressed(s.Scale(0.985), s.Background(inspectorSegPressedBg)),
								)
							})).
							Children(func() {
								ui.Text(fn).Style(
									s.FontSize(11),
									s.SingleLine(true),
									s.Dynamic(func() s.Attr {
										if w.activeTab.Get() == tabIdx {
											return s.FontWeight(s.Semibold)
										}
										return s.FontWeight(s.Medium)
									}),
								)
							})
					}
				})
		})
}

// ======================== Tab 1: Console & Logs + Live REPL ========================

func (w *PluginDevToolWindow) renderConsoleTab() {
	instanceOptions := ui.NewMemoFunc(func() []string {
		seen := map[string]bool{"All": true, "global": true, "host": true}
		var extras []string
		for _, r := range w.records.Get() {
			if r.Instance != "" && !seen[r.Instance] {
				seen[r.Instance] = true
				extras = append(extras, r.Instance)
			}
		}
		if w.deps.Surfaces != nil {
			pid := w.pluginID.Get()
			for _, sf := range w.deps.Surfaces.Snapshot() {
				if sf.PluginID == pid && sf.SurfaceID != "" {
					name := "webview:" + sf.SurfaceID
					if !seen[name] {
						seen[name] = true
						extras = append(extras, name)
					}
				}
			}
		}
		if w.deps.SDUI != nil {
			pid := w.pluginID.Get()
			for _, sf := range w.deps.SDUI.Snapshot() {
				if sf.PluginID == pid && sf.SurfaceID != "" {
					name := "sdui:" + sf.SurfaceID
					if !seen[name] {
						seen[name] = true
						extras = append(extras, name)
					}
				}
			}
		}
		sort.Strings(extras)
		out := []string{"All", "global", "host"}
		return append(out, extras...)
	}, slices.Equal)

	sourceOptions := ui.NewMemoFunc(func() []string {
		seen := map[string]bool{"All": true}
		out := []string{"All"}
		for _, src := range devtoolCanonicalSources {
			seen[src] = true
			out = append(out, src)
		}
		var extras []string
		for _, r := range w.records.Get() {
			if r.Source != "" && !seen[r.Source] {
				seen[r.Source] = true
				extras = append(extras, r.Source)
			}
		}
		sort.Strings(extras)
		return append(out, extras...)
	}, slices.Equal)

	replTargets := ui.NewMemoFunc(func() []string {
		seen := map[string]bool{"global": true}
		out := []string{"global"}
		var extras []string
		for _, r := range w.records.Get() {
			if strings.HasPrefix(r.Instance, "player-") && !seen[r.Instance] {
				seen[r.Instance] = true
				extras = append(extras, r.Instance)
			}
		}
		sort.Strings(extras)
		return append(out, extras...)
	}, slices.Equal)

	filteredLogs := ui.NewMemoFunc(func() []plugin.DiagRecord {
		recs := w.records.Get()
		minSeq := w.minSeq.Get()
		inst := w.logInstance.Get()
		minLvl := devtoolLevelSeverity[w.logMinLevel.Get()]
		src := w.logSource.Get()
		q := strings.ToLower(strings.TrimSpace(w.logSearch.Get()))

		out := make([]plugin.DiagRecord, 0, len(recs))
		for _, r := range recs {
			if r.Seq <= minSeq {
				continue
			}
			if devtoolLevelSeverity[r.Level] < minLvl {
				continue
			}
			if inst != "" && inst != "All" && r.Instance != inst {
				continue
			}
			if src != "" && src != "All" && r.Source != src {
				continue
			}
			if q != "" {
				hay := strings.ToLower(r.Msg + " " + r.Code + " " + r.TraceID)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			out = append(out, r)
		}
		return out
	}, nil)

	ui.Column().
		Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(10, 14, 12, 14), s.Gap(8), s.Align(s.Stretch)).
		Children(func() {
			// Filter toolbar
			ui.Row().
				Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(6), s.Align(s.Center), s.Wrap(true)).
				Children(func() {
					windowSelectNamed(w.deps.Config, w.logInstance, instanceOptions, func(v string) string {
						if v == "All" {
							return i18n.T("common.all")
						}
						return v
					}).Label("Instance Filter").Style(s.Width(128), s.Height(32), s.MinHeight(32), s.Radius(16))

					// Level capsule pills: trace | debug | info | warn | error
					ui.Row().
						Style(s.Gap(3), s.Padding(2), s.Radius(7), s.Background(inspectorSegTrackTint), s.NoShrink(true)).
						Children(func() {
							for _, lvl := range []string{"trace", "debug", "info", "warn", "error"} {
								levelName := lvl
								ui.ButtonBase().
									Label(levelName).
									Checked(func() bool { return w.logMinLevel.Get() == levelName }).
									OnClick(func() { w.logMinLevel.Set(levelName) }).
									Style(s.Dynamic(func() s.Attr {
										active := w.logMinLevel.Get() == levelName
										base := s.Of(
											s.Height(22),
											s.Padding(0, 7),
											s.Radius(5),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
										)
										if active {
											return s.Of(base, s.Background(inspectorSegActiveBg), s.TextColor(inspectorTextStrong))
										}
										return s.Of(base, s.Background(s.Transparent), s.TextColor(inspectorSegInactiveTxt), s.Hover(s.Background(inspectorSegHoverBg)))
									})).
									Children(func() {
										ui.Text(levelName).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.SingleLine(true))
									})
							}
						})

					windowSelectNamed(w.deps.Config, w.logSource, sourceOptions, func(v string) string {
						if v == "All" {
							return i18n.T("common.all")
						}
						return v
					}).Label("Source Filter").Style(s.Width(138), s.Height(32), s.MinHeight(32), s.Radius(16))

					windowSearchInput(w.deps.Config, w.logSearch).
						Placeholder(func() string {
							return i18n.T("plugin.devtool.search")
						}).
						Label("Log Search").
						Style(s.Grow(1), s.MinWidth(140), s.Height(32), s.MinHeight(32), s.Radius(16))
				})

			// Log well
			ui.Box().
				Style(
					s.Grow(1),
					s.MinHeight(0),
					s.Width(s.Fill),
					s.Radius(8),
					s.Background(inspectorCodeWellBg),
					s.BorderWidth(1),
					s.BorderColor(inspectorSectionRule),
					s.Overflow(s.Clip),
				).
				Children(func() {
					ui.Show(func() bool { return len(filteredLogs.Get()) == 0 }, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(16)).Children(func() {
							ui.Text(func() string {
								return i18n.T("plugin.devtool.noLogs")
							}).Style(s.FontSize(11.5), s.TextColor(inspectorTextMuted))
						})
					})
					ui.Show(func() bool { return len(filteredLogs.Get()) > 0 }, func() {
						ui.ScrollView().
							Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(2), s.Align(s.Stretch)).Children(func() {
									ui.For(filteredLogs, func(r plugin.DiagRecord) uint64 { return r.Seq }, func(r plugin.DiagRecord) {
										w.renderLogRow(r)
									})
								})
							})
					})
				})

			// REPL transcript + input bar
			ui.Column().
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Gap(6),
					s.Padding(8),
					s.Radius(8),
					s.Background(inspectorControlBg),
					s.BorderWidth(1),
					s.BorderColor(inspectorSectionRule),
					s.Align(s.Stretch),
				).
				Children(func() {
					ui.Show(func() bool { return len(w.replHistory.Get()) > 0 }, func() {
						ui.ScrollView().
							Style(s.Width(s.Fill), s.MaxHeight(104)).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Padding(2, 4), s.Align(s.Stretch)).Children(func() {
									ui.For(w.replHistory, func(it devtoolREPLItem) uint64 { return it.ID }, func(it devtoolREPLItem) {
										ui.Column().Style(s.Width(s.Fill), s.Gap(1), s.Padding(2, 0)).Children(func() {
											ui.Text(fmt.Sprintf("[%s] > %s", it.Instance, it.Expr)).Selectable().Style(
												s.Font("monospace"),
												s.FontSize(10.5),
												s.TextColor(inspectorTextKey),
											)
											outColor := inspectorOKText
											prefix := "← "
											if it.IsError {
												outColor = inspectorDangerText
												prefix = "! "
											}
											ui.Text(prefix+it.Output).Selectable().Style(
												s.Font("monospace"),
												s.FontSize(11),
												s.TextColor(outColor),
											)
										})
									})
								})
							})
					})

					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						windowSelectNamed(w.deps.Config, w.replInstance, replTargets, func(v string) string { return v }).
							Label("REPL Target").
							Style(s.Width(116), s.Height(32), s.MinHeight(32), s.Radius(16))

						ui.TextInput(w.replExpr).
							Placeholder(func() string {
								return i18n.T("plugin.devtool.evaluate")
							}).
							OnSubmit(w.evalREPL).
							Label("REPL Input").
							Style(inspectorTextInputStyle())

						devtoolActionButton(
							func() string { return i18n.T("plugin.devtool.run") },
							"Run REPL",
							w.evalREPL,
						)
						devtoolActionButton(
							func() string { return i18n.T("plugin.devtool.clearREPL") },
							"Clear REPL",
							func() { w.replHistory.Set(nil) },
						)
					})
				})
		})
}

func (w *PluginDevToolWindow) renderLogRow(r plugin.DiagRecord) {
	isExpanded := func() bool {
		return w.expandedLogs.Get()[r.Seq]
	}
	toggle := func() {
		cur := w.expandedLogs.Peek()
		next := maps.Clone(cur)
		if next == nil {
			next = map[uint64]bool{}
		}
		if next[r.Seq] {
			delete(next, r.Seq)
		} else {
			next[r.Seq] = true
		}
		w.expandedLogs.Set(next)
	}

	lvlBg, lvlFg := devtoolLogLevelColors(r.Level)

	ui.Column().
		Style(
			s.Width(s.Fill),
			s.Radius(6),
			s.Padding(4, 6),
			s.Gap(4),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				if isExpanded() {
					return s.Background(inspectorRowSelectedBg)
				}
				return s.Background(s.Transparent)
			}),
		).
		Children(func() {
			ui.ButtonBase().
				Label(fmt.Sprintf("Log %d %s", r.Seq, r.Msg)).
				OnClick(toggle).
				Style(
					s.Width(s.Fill),
					s.Gap(6),
					s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					s.Radius(4),
					s.Padding(2, 4),
					s.Hover(s.Background(inspectorRowHoverBg)),
				).
				Children(func() {
					ui.Text(func() string {
						if isExpanded() {
							return "▾"
						}
						return "▸"
					}).Style(s.FontSize(10), s.Width(10), s.NoShrink(true), s.TextColor(inspectorTextMuted))

					ui.Text(r.TS.Format("15:04:05.000")).Style(
						s.Font("monospace"),
						s.FontSize(10.5),
						s.FontFeatures("tnum"),
						s.NoShrink(true),
						s.TextColor(inspectorTextMuted),
					)

					inspectorSoftPill(strings.ToUpper(r.Level), lvlBg, lvlFg)

					if r.Instance != "" {
						inspectorSoftPill(r.Instance, inspectorControlBg, inspectorTextSubtle)
					}
					if r.Source != "" {
						ui.Text(r.Source).Style(
							s.Font("monospace"),
							s.FontSize(10.5),
							s.NoShrink(true),
							s.TextColor(inspectorAccentText),
						)
					}
					if r.Code != "" {
						inspectorSoftPill(r.Code, inspectorDangerBg, inspectorDangerText)
					}
					ui.Text(r.Msg).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(11.5),
						s.SingleLine(true),
						s.TextColor(inspectorTextPrimary),
					)
				})

			ui.Show(isExpanded, func() {
				w.renderDiagRecordDetails(r)
			})
		})
}

func (w *PluginDevToolWindow) renderDiagRecordDetails(r plugin.DiagRecord) {
	ui.Column().
		Style(
			s.Width(s.Fill),
			s.Margin(0, 0, 0, 16),
			s.Padding(8),
			s.Gap(4),
			s.Radius(6),
			s.Background(inspectorFallbackBg),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
			s.Align(s.Stretch),
		).
		Children(func() {
			ui.Text(r.Msg).Selectable().Style(s.FontSize(11.5), s.TextColor(inspectorTextStrong))

			if r.TraceID != "" {
				devtoolMonoDetailRow("traceId", r.TraceID)
			}
			if r.DurationMs > 0 {
				devtoolMonoDetailRow("durationMs", fmt.Sprintf("%.2f ms", r.DurationMs))
			}
			if r.File != "" || r.Line > 0 {
				loc := r.File
				if r.Line > 0 {
					loc = fmt.Sprintf("%s:%d:%d", r.File, r.Line, r.Col)
				}
				devtoolMonoDetailRow("location", loc)
			}
			if r.Hint != "" {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
					ui.Text(i18n.T("plugin.devtool.hint")).Style(s.Width(76), s.NoShrink(true), s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorWarnText))
					ui.Text(r.Hint).Selectable().Style(s.Grow(1), s.FontSize(11), s.TextColor(inspectorWarnText))
				})
			}
			if len(r.Fields) > 0 {
				b, err := json.MarshalIndent(r.Fields, "", "  ")
				fieldsStr := string(b)
				if err != nil {
					fieldsStr = fmt.Sprint(r.Fields)
				}
				devtoolMonoDetailRow("fields", fieldsStr)
			}
			if r.Stack != "" {
				devtoolMonoDetailRow("stack", r.Stack)
			}
		})
}

func devtoolMonoDetailRow(label, value string) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
		ui.Text(label).Style(s.Width(76), s.NoShrink(true), s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorTextKey))
		ui.Text(value).Selectable().Style(s.Grow(1), s.MinWidth(0), s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextSubtle))
	})
}

func devtoolLogLevelColors(level string) (s.Color, s.Color) {
	switch strings.ToLower(level) {
	case "error":
		return inspectorDangerBg, inspectorDangerText
	case "warn":
		return inspectorWarnBg, inspectorWarnText
	case "debug":
		return inspectorAccentBg, inspectorAccentText
	case "trace":
		return inspectorControlBg, inspectorTextMuted
	default:
		return inspectorControlBg, inspectorTextSubtle
	}
}

// ======================== Tab 2: UI & Slots Inspector ========================

func (w *PluginDevToolWindow) renderUIAndSlotsTab() {
	slotRows := ui.NewMemoFunc(func() []devtoolSlotRow {
		_ = w.slotsRev.Get()
		pid := w.pluginID.Get()
		if w.deps.Slots == nil || pid == "" {
			return nil
		}
		snap := w.deps.Slots.Snapshot()
		var out []devtoolSlotRow
		for _, m := range snap.Mutations {
			if m.PluginID != pid {
				continue
			}
			status, detail := classifySlotMutationStatus(m, snap)
			out = append(out, devtoolSlotRow{Mutation: m, Status: status, Detail: detail})
		}
		return out
	}, nil)

	sduiSurfaces := ui.NewMemoFunc(func() []pluginui.SDUISurfaceSnapshot {
		_ = w.sduiRev.Get()
		pid := w.pluginID.Get()
		if w.deps.SDUI == nil || pid == "" {
			return nil
		}
		var out []pluginui.SDUISurfaceSnapshot
		for _, sf := range w.deps.SDUI.Snapshot() {
			if sf.PluginID == pid {
				out = append(out, sf)
			}
		}
		return out
	}, nil)

	webviewSurfaces := ui.NewMemoFunc(func() []pluginui.WebViewSurfaceState {
		_ = w.surfacesRev.Get()
		pid := w.pluginID.Get()
		if w.deps.Surfaces == nil || pid == "" {
			return nil
		}
		var out []pluginui.WebViewSurfaceState
		for _, sf := range w.deps.Surfaces.Snapshot() {
			if sf.PluginID == pid {
				out = append(out, sf)
			}
		}
		return out
	}, nil)

	devtoolScrollBody(func() {
		// Top bar: Highlight Slots toggle
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.ButtonBase().
				Label("Highlight Slots").
				Checked(w.highlightSlots.Get).
				OnClick(func() {
					next := !w.highlightSlots.Peek()
					w.highlightSlots.Set(next)
					if w.deps.OnHighlightSlots != nil {
						w.deps.OnHighlightSlots(next)
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					on := w.highlightSlots.Get()
					base := s.Of(
						s.Height(26),
						s.Padding(0, 12),
						s.Radius(999),
						s.Gap(6),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.BorderWidth(1),
					)
					if on {
						return s.Of(base, s.Background(inspectorAccentBg), s.BorderColor(inspectorAccentText), s.TextColor(inspectorAccentText))
					}
					return s.Of(base, s.Background(inspectorControlBg), s.BorderColor(inspectorSectionRule), s.TextColor(inspectorTextPrimary), s.Hover(s.Background(inspectorControlHoverBg)))
				})).
				Children(func() {
					ui.Text(func() string {
						if w.highlightSlots.Get() {
							return i18n.T("plugin.devtool.highlightOn")
						}
						return i18n.T("plugin.devtool.highlight")
					}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
				})

			ui.Box().Style(s.Grow(1))
			devtoolActionButton(
				func() string { return i18n.T("plugin.devtool.refreshUI") },
				"Refresh UI",
				func() {
					if w.deps.Slots != nil {
						w.slotsRev.Set(w.deps.Slots.Revision())
					}
					w.sduiRev.Set(w.sduiRev.Peek() + 1)
					w.surfacesRev.Set(w.surfacesRev.Peek() + 1)
				},
			)
		})

		// Slot Mutations Section
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.mutations") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(slotRows.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(slotRows.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string {
						return i18n.T("plugin.devtool.noMutations")
					})
				})
				ui.Show(func() bool { return len(slotRows.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Stretch)).Children(func() {
						ui.For(slotRows, func(row devtoolSlotRow) string {
							return row.Mutation.PluginID + "::" + row.Mutation.SlotID + "::" + row.Mutation.ID
						}, func(row devtoolSlotRow) {
							w.renderSlotMutationCard(row)
						})
					})
				})
			},
		)

		inspectorSectionDivider()

		// SDUI Surfaces Section
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.sdui") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(sduiSurfaces.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(sduiSurfaces.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string { return i18n.T("plugin.devtool.noSDUI") })
				})
				ui.Show(func() bool { return len(sduiSurfaces.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Stretch)).Children(func() {
						ui.For(sduiSurfaces, func(sf pluginui.SDUISurfaceSnapshot) string {
							return sf.PluginID + "::" + sf.SurfaceID
						}, func(sf pluginui.SDUISurfaceSnapshot) {
							w.renderSDUISurfaceCard(sf)
						})
					})
				})
			},
		)

		inspectorSectionDivider()

		// WebView Surfaces Section
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.webview") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(webviewSurfaces.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(webviewSurfaces.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string {
						return i18n.T("plugin.devtool.noWebview")
					})
				})
				ui.Show(func() bool { return len(webviewSurfaces.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Stretch)).Children(func() {
						ui.For(webviewSurfaces, func(sf pluginui.WebViewSurfaceState) string {
							return sf.PluginID + "::" + sf.SurfaceID
						}, func(sf pluginui.WebViewSurfaceState) {
							w.renderWebViewSurfaceCard(sf)
						})
					})
				})
			},
		)
	})
}

func classifySlotMutationStatus(m pluginui.SlotMutation, snap pluginui.RegistrySnapshot) (string, string) {
	spec, ok := pluginui.LookupSlotSpec(m.SlotID)
	if !ok {
		return "Error", i18n.T("plugin.devtool.unknownSlot")
	}
	if spec.Protected {
		return "Error", i18n.T("plugin.devtool.protectedSlot")
	}
	if !spec.AllowsKind(m.Kind) {
		return "Error", i18n.Tf("plugin.devtool.badKind", map[string]any{"kind": fmt.Sprintf("%q", m.Kind)})
	}
	if m.Kind == pluginui.MutationReplace {
		if c, hasConflict := snap.Conflicts[m.SlotID]; hasConflict {
			if c.WinnerPluginID == m.PluginID && (c.WinnerMutID == "" || c.WinnerMutID == m.ID) {
				return "Active", i18n.Tf("plugin.devtool.conflictWinner", map[string]any{"count": len(c.Contenders)})
			}
			if c.UserSelected {
				return "Overridden", i18n.Tf("plugin.devtool.overriddenBy", map[string]any{"name": c.WinnerPluginID})
			}
			return "Conflict", i18n.Tf("plugin.devtool.lostTo", map[string]any{"name": c.WinnerPluginID})
		}
		if override, hasOverride := snap.Overrides[m.SlotID]; hasOverride && override != m.PluginID {
			if override == "" || override == "builtin" {
				return "Overridden", i18n.T("plugin.devtool.overriddenBuiltin")
			}
			return "Overridden", i18n.Tf("plugin.devtool.overriddenBy", map[string]any{"name": override})
		}
	}
	return "Active", ""
}

func (w *PluginDevToolWindow) renderSlotMutationCard(row devtoolSlotRow) {
	m := row.Mutation
	bg, fg := inspectorOKBg, inspectorOKText
	label := i18n.T("plugin.devtool.active")
	switch row.Status {
	case "Overridden":
		label = i18n.T("settings.plugin.overridden")
		bg, fg = inspectorControlBg, inspectorTextKey
	case "Conflict":
		label = i18n.T("settings.plugin.conflict")
		bg, fg = inspectorWarnBg, inspectorWarnText
	case "Error":
		label = i18n.T("plugin.devtool.error")
		bg, fg = inspectorDangerBg, inspectorDangerText
	}

	ui.Column().
		Style(
			s.Width(s.Fill),
			s.Padding(8, 10),
			s.Gap(4),
			s.Radius(8),
			s.Background(inspectorCodeWellBg),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
			s.Align(s.Stretch),
		).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				inspectorSoftPill(label, bg, fg)
				inspectorSoftPill(string(m.Kind), inspectorAccentBg, inspectorAccentText)
				ui.Text(m.SlotID).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(inspectorTextStrong))
				ui.Box().Style(s.Grow(1))
				ui.Text(m.ID).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorTextKey))
			})
			meta := fmt.Sprintf("mode=%s  pos=%s", nonEmptyOr(string(m.Surface.Mode), "—"), nonEmptyOr(m.Placement.Position, "last"))
			if m.Placement.Anchor != "" {
				meta += "  anchor=" + m.Placement.Anchor
			}
			if m.When != "" {
				meta += "  when=" + m.When
			}
			if row.Detail != "" {
				meta += "  (" + row.Detail + ")"
			}
			ui.Text(meta).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorTextSubtle))
		})
}

func (w *PluginDevToolWindow) renderSDUISurfaceCard(sf pluginui.SDUISurfaceSnapshot) {
	latencyText := formatDurationMs(sf.LastPatchDur)
	visibleRows := ui.NewMemoFunc(func() []devtoolSDUITreeRow {
		collapsed := w.sduiCollapsed.Get()
		return flattenSDUITree(sf.SurfaceID, sf.Tree, collapsed)
	}, nil)

	ui.Column().
		Style(
			s.Width(s.Fill),
			s.Padding(8, 10),
			s.Gap(6),
			s.Radius(8),
			s.Background(inspectorCodeWellBg),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
			s.Align(s.Stretch),
		).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(sf.SurfaceID).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(inspectorTextStrong))
				inspectorSoftPill(i18n.Tf("plugin.devtool.nodes", map[string]any{"count": sf.NodeCount}), inspectorAccentBg, inspectorAccentText)
				inspectorSoftPill(fmt.Sprintf("rev %d", sf.Revision), inspectorControlBg, inspectorTextSubtle)
				ui.Text(latencyText).Style(s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorOKText))
			})

			if sf.LastError != "" {
				ui.Box().
					Style(s.Width(s.Fill), s.Padding(6, 8), s.Radius(6), s.Background(inspectorDangerBg), s.BorderWidth(1), s.BorderColor(inspectorDangerText)).
					Children(func() {
						ui.Text(sf.LastError).Selectable().Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorDangerText))
					})
			}

			ui.Show(func() bool { return len(visibleRows.Get()) > 0 }, func() {
				ui.Column().
					Style(s.Width(s.Fill), s.Gap(2), s.Padding(4), s.Radius(6), s.Background(inspectorFallbackBg), s.Align(s.Stretch)).
					Children(func() {
						ui.For(visibleRows, func(r devtoolSDUITreeRow) string { return r.RowKey }, func(r devtoolSDUITreeRow) {
							w.renderSDUITreeRow(r)
						})
					})
			})
		})
}

func (w *PluginDevToolWindow) renderSDUITreeRow(r devtoolSDUITreeRow) {
	isCollapsed := func() bool {
		return w.sduiCollapsed.Get()[r.RowKey]
	}
	toggle := func() {
		if !r.HasKids {
			return
		}
		next := maps.Clone(w.sduiCollapsed.Peek())
		if next == nil {
			next = map[string]bool{}
		}
		if next[r.RowKey] {
			delete(next, r.RowKey)
		} else {
			next[r.RowKey] = true
		}
		w.sduiCollapsed.Set(next)
	}

	ui.ButtonBase().
		Label("SDUI Node "+r.Type+" "+r.NodeKey).
		OnClick(toggle).
		Style(
			s.Width(s.Fill),
			s.Padding(2, 6, 2, float32(6+r.Depth*14)),
			s.Gap(5),
			s.Align(s.Center),
			s.Radius(4),
			s.Hover(s.Background(inspectorRowHoverBg)),
		).
		Children(func() {
			ui.Text(func() string {
				if !r.HasKids {
					return "·"
				}
				if isCollapsed() {
					return "▸"
				}
				return "▾"
			}).Style(s.FontSize(10), s.Width(10), s.NoShrink(true), s.TextColor(inspectorTextMuted))

			ui.Text("<"+r.Type+">").Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(inspectorAccentText))
			if r.NodeKey != "" {
				ui.Text("#"+r.NodeKey).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorWarnText))
			}
			if r.Summary != "" {
				ui.Text(r.Summary).Style(s.Grow(1), s.MinWidth(0), s.Font("monospace"), s.FontSize(10.5), s.SingleLine(true), s.TextColor(inspectorTextSubtle))
			} else {
				ui.Box().Style(s.Grow(1))
			}
			if r.HasKids {
				ui.Text(fmt.Sprintf("(%d)", r.KidCount)).Style(s.Font("monospace"), s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(inspectorTextMuted))
			}
		})
}

func flattenSDUITree(surfaceID string, root *pluginui.SDUINode, collapsed map[string]bool) []devtoolSDUITreeRow {
	if root == nil {
		return nil
	}
	var out []devtoolSDUITreeRow
	var walk func(n *pluginui.SDUINode, path string, depth int)
	walk = func(n *pluginui.SDUINode, path string, depth int) {
		if n == nil {
			return
		}
		rowKey := surfaceID + "::" + path
		out = append(out, devtoolSDUITreeRow{
			RowKey:   rowKey,
			NodeKey:  n.Key,
			Type:     n.Type,
			Summary:  summarizeSDUIProps(n.Props),
			Depth:    depth,
			HasKids:  len(n.Children) > 0,
			KidCount: len(n.Children),
		})
		if collapsed[rowKey] {
			return
		}
		for i, ch := range n.Children {
			walk(ch, fmt.Sprintf("%s.%d", path, i), depth+1)
		}
	}
	walk(root, "0", 0)
	return out
}

func summarizeSDUIProps(props map[string]any) string {
	if len(props) == 0 {
		return ""
	}
	for _, key := range []string{"text", "label", "title", "value", "subtitle"} {
		if v, ok := props[key]; ok && v != nil {
			return fmt.Sprintf(`%s=%q`, key, fmt.Sprint(v))
		}
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		if !strings.HasPrefix(k, "__") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return fmt.Sprintf("%s=%v", keys[0], props[keys[0]])
}

func (w *PluginDevToolWindow) renderWebViewSurfaceCard(sf pluginui.WebViewSurfaceState) {
	stateLabel := i18n.T("plugin.devtool.idle")
	bg, fg := inspectorControlBg, inspectorTextKey
	if sf.Mounted {
		stateLabel = i18n.T("plugin.devtool.mounted")
		bg, fg = inspectorOKBg, inspectorOKText
	} else if sf.Suspended {
		stateLabel = i18n.T("plugin.devtool.suspended")
		bg, fg = inspectorWarnBg, inspectorWarnText
	}

	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Padding(8, 10),
			s.Gap(8),
			s.Radius(8),
			s.Background(inspectorCodeWellBg),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
			s.Align(s.Center),
			s.Wrap(true),
		).
		Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(180), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(sf.SurfaceID).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(inspectorTextStrong))
					inspectorSoftPill(stateLabel, bg, fg)
					if sf.Visible {
						inspectorSoftPill(i18n.T("plugin.devtool.visible"), inspectorAccentBg, inspectorAccentText)
					}
				})
				meta := fmt.Sprintf("origin=%s  suspend=%d  restore=%d", sf.Origin, sf.SuspendCount, sf.RestoreCount)
				if sf.Route != "" {
					meta += "  route=" + sf.Route
				}
				if sf.Asset != "" {
					meta += "  asset=" + sf.Asset
				}
				ui.Text(meta).Style(s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextSubtle))
			})

			devtoolActionButton(
				func() string { return i18n.T("plugin.devtool.inspectWebview") },
				"Open WebView Inspector",
				func() {
					if w.deps.OnOpenWebViewInspector != nil {
						w.deps.OnOpenWebViewInspector(sf.PluginID, sf.SurfaceID)
					}
				},
			)
		})
}

func formatDurationMs(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	return fmt.Sprintf("%.2f ms", ms)
}

// ======================== Tab 3: State & Storage ========================

func (w *PluginDevToolWindow) renderStateStorageTab() {
	devtoolScrollBody(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Grow(1))
			devtoolActionButton(
				func() string { return i18n.T("plugin.devtool.refreshStorage") },
				"Refresh Storage",
				w.refreshStorage,
			)
		})

		// beeplayer.state inspector
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.stateStorage") },
			nil,
			func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Stretch)).Children(func() {
					// Namespace selection + custom namespace load
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Show(func() bool { return len(w.stateKnownNS.Get()) > 0 }, func() {
							windowSelectNamed(w.deps.Config, w.stateNamespace, w.stateKnownNS, func(ns string) string { return ns }).
								Label("Namespace Select").
								OnChange(w.refreshStorage).
								Style(s.Width(164), s.Height(32), s.MinHeight(32), s.Radius(16))
						})
						ui.TextInput(w.stateCustomNS).
							Placeholder(func() string { return i18n.T("plugin.devtool.namespace") }).
							OnSubmit(func() { w.selectStateNamespace(w.stateCustomNS.Peek()) }).
							Label("State Namespace").
							Style(inspectorTextInputStyle())
						devtoolActionButton(
							func() string { return i18n.T("plugin.devtool.load") },
							"Load Namespace",
							func() { w.selectStateNamespace(w.stateCustomNS.Peek()) },
						)
					})

					// Live JSON view
					devtoolCodeWell(w.stateJSON.Get)

					// Set key-value editor
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.TextInput(w.stateKeyPath).
							Placeholder(func() string { return i18n.T("plugin.devtool.keyPath") }).
							Label("State Key Path").
							Style(inspectorTextInputStyle())
						ui.TextInput(w.stateValueInput).
							Placeholder(func() string { return i18n.T("plugin.devtool.value") }).
							OnSubmit(w.applyStateSet).
							Label("State Value").
							Style(inspectorTextInputStyle())
						devtoolActionButton(
							func() string { return i18n.T("plugin.devtool.set") },
							"Set Value",
							w.applyStateSet,
						)
					})

					ui.Show(func() bool { return w.stateFeedback.Get() != "" }, func() {
						ui.Text(w.stateFeedback.Get).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorAccentText))
					})
				})
			},
		)

		inspectorSectionDivider()

		// Preferences JSON
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.preferences") },
			func() {
				ui.Text(func() string {
					if p := w.prefsPathText.Get(); p != "" {
						return filepath.Base(p)
					}
					return ""
				}).Style(s.Font("monospace"), s.FontSize(10), s.TextColor(inspectorTextMuted))
			},
			func() {
				devtoolCodeWell(w.prefsJSON.Get)
			},
		)

		inspectorSectionDivider()

		// @data & @tmp sandbox files
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.sandbox") },
			nil,
			func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start), s.Wrap(true)).Children(func() {
					w.renderSandboxFileGroup("@data", w.dataFiles)
					w.renderSandboxFileGroup("@tmp", w.tmpFiles)
				})
			},
		)

		inspectorSectionDivider()

		// SQLite DB summary
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.sqlite") },
			nil,
			func() {
				ui.Dynamic(func() {
					info := w.sqliteSummary.Get()
					if !info.Exists {
						devtoolEmptyHint(func() string {
							return i18n.T("plugin.devtool.noSQLite")
						})
						return
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Stretch)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text("store.sqlite").Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(inspectorTextStrong))
							inspectorSoftPill(devtoolFormatFileSize(info.Size), inspectorAccentBg, inspectorAccentText)
							inspectorSoftPill(i18n.Tf("plugin.devtool.tables", map[string]any{"count": len(info.Tables)}), inspectorControlBg, inspectorTextSubtle)
						})
						if info.Err != "" {
							ui.Text(info.Err).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorDangerText))
						} else if len(info.Tables) > 0 {
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
								for _, tbl := range info.Tables {
									inspectorSoftPill(tbl, inspectorControlBg, inspectorTextPrimary)
								}
							})
						}
					})
				})
			},
		)
	})
}

func (w *PluginDevToolWindow) renderSandboxFileGroup(title string, files *ui.Signal[[]devtoolFileItem]) {
	ui.Column().
		Style(
			s.Grow(1),
			s.MinWidth(240),
			s.Padding(8, 10),
			s.Gap(4),
			s.Radius(8),
			s.Background(inspectorCodeWellBg),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
			s.Align(s.Stretch),
		).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(title).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(inspectorAccentText), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(files.Get()))
				}).Style(s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextMuted))
			})
			ui.Show(func() bool { return len(files.Get()) == 0 }, func() {
				ui.Text("—").Style(s.FontSize(11), s.TextColor(inspectorTextMuted))
			})
			ui.Show(func() bool { return len(files.Get()) > 0 }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Align(s.Stretch)).Children(func() {
					ui.For(files, func(f devtoolFileItem) string { return f.RelPath }, func(f devtoolFileItem) {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(f.RelPath).Style(s.Grow(1), s.MinWidth(0), s.Font("monospace"), s.FontSize(10.5), s.SingleLine(true), s.TextColor(inspectorTextPrimary))
							ui.Text(devtoolFormatFileSize(f.Size)).Style(s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.NoShrink(true), s.TextColor(inspectorTextKey))
						})
					})
				})
			})
		})
}

// ======================== Tab 4: Network & Permissions ========================

func (w *PluginDevToolWindow) renderNetworkPermissionsTab() {
	perms := ui.NewMemoFunc(func() []devtoolPermItem {
		p := w.currentPluginSnapshot()
		if p == nil {
			return nil
		}
		out := make([]devtoolPermItem, 0, len(p.Manifest.Permissions))
		for _, name := range p.Manifest.Permissions {
			spec, ok := plugin.LookupPermission(name)
			desc := i18n.T("settings.plugin.permission." + name)
			if desc == "settings.plugin.permission."+name {
				desc = spec.Description
			}
			if !ok {
				desc = i18n.T("plugin.devtool.unknownPermission")
			}
			out = append(out, devtoolPermItem{
				Name:        name,
				Level:       spec.Level,
				Known:       ok,
				Description: desc,
			})
		}
		return out
	}, nil)

	domains := ui.NewMemoFunc(func() []string {
		p := w.currentPluginSnapshot()
		if p == nil {
			return nil
		}
		return append([]string(nil), p.Manifest.AllowedDomains...)
	}, slices.Equal)

	netLogs := ui.NewMemoFunc(func() []plugin.DiagRecord {
		recs := w.records.Get()
		minSeq := w.minSeq.Get()
		var out []plugin.DiagRecord
		for _, r := range recs {
			if r.Seq <= minSeq {
				continue
			}
			if r.Source == "network" || r.Code == plugin.ERR_DOMAIN_NOT_ALLOWED {
				out = append(out, r)
			}
		}
		return out
	}, nil)

	devtoolScrollBody(func() {
		// Declared Permissions with L0-L4 badges
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.permissions") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(perms.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(perms.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string {
						return i18n.T("plugin.devtool.noPermissions")
					})
				})
				ui.Show(func() bool { return len(perms.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
						ui.For(perms, func(it devtoolPermItem) string { return it.Name }, func(it devtoolPermItem) {
							bg, fg := devtoolPermissionColors(it.Level, it.Known)
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Padding(6, 10),
									s.Gap(8),
									s.Radius(7),
									s.Background(inspectorCodeWellBg),
									s.BorderWidth(1),
									s.BorderColor(inspectorSectionRule),
									s.Align(s.Center),
								).
								Children(func() {
									inspectorSoftPill(fmt.Sprintf("L%d", it.Level), bg, fg)
									ui.Text(it.Name).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(inspectorTextStrong))
									ui.Text(it.Description).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.SingleLine(true), s.TextColor(inspectorTextKey))
								})
						})
					})
				})
			},
		)

		inspectorSectionDivider()

		// Allowed Domains
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.domains") },
			nil,
			func() {
				ui.Show(func() bool { return len(domains.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string { return i18n.T("plugin.devtool.noDomains") })
				})
				ui.Show(func() bool { return len(domains.Get()) > 0 }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
						ui.For(domains, func(d string) string { return d }, func(d string) {
							inspectorSoftPill(d, inspectorAccentBg, inspectorAccentText)
						})
					})
				})
			},
		)

		inspectorSectionDivider()

		// Network Log
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.networkLog") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(netLogs.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(netLogs.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string { return i18n.T("plugin.devtool.noNetworkLog") })
				})
				ui.Show(func() bool { return len(netLogs.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
						ui.For(netLogs, func(r plugin.DiagRecord) uint64 { return r.Seq }, func(r plugin.DiagRecord) {
							w.renderLogRow(r)
						})
					})
				})
			},
		)
	})
}

func devtoolPermissionColors(lvl plugin.PermissionLevel, known bool) (s.Color, s.Color) {
	if !known {
		return inspectorDangerBg, inspectorDangerText
	}
	switch lvl {
	case plugin.L0:
		return inspectorControlBg, inspectorTextKey
	case plugin.L1:
		return inspectorAccentBg, inspectorAccentText
	case plugin.L2, plugin.L3:
		return inspectorWarnBg, inspectorWarnText
	case plugin.L4:
		return inspectorDangerBg, inspectorDangerText
	default:
		return inspectorControlBg, inspectorTextKey
	}
}

// ======================== Tab 5: Performance & Lifecycle ========================

func (w *PluginDevToolWindow) renderPerformanceLifecycleTab() {
	activationEvents := ui.NewMemoFunc(func() []string {
		p := w.currentPluginSnapshot()
		if p == nil {
			return nil
		}
		return append([]string(nil), p.Manifest.ActivationEvents...)
	}, slices.Equal)

	slowWarnings := ui.NewMemoFunc(func() []plugin.DiagRecord {
		recs := w.records.Get()
		minSeq := w.minSeq.Get()
		var out []plugin.DiagRecord
		for _, r := range recs {
			if r.Seq <= minSeq {
				continue
			}
			if r.Code == plugin.WARN_SLOW_INPUT_HANDLER || (r.Source == "input" && r.DurationMs > 50) {
				out = append(out, r)
			}
		}
		return out
	}, nil)

	lifecycleTrace := ui.NewMemoFunc(func() []plugin.DiagRecord {
		recs := w.records.Get()
		minSeq := w.minSeq.Get()
		var out []plugin.DiagRecord
		for _, r := range recs {
			if r.Seq <= minSeq {
				continue
			}
			if r.Source == "lifecycle" {
				out = append(out, r)
			}
		}
		return out
	}, nil)

	devtoolScrollBody(func() {
		// Lifecycle State & Activation Events
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.lifecycle") },
			nil,
			func() {
				inspectorKVGroup(func() {
					ui.Row().Style(s.Width(s.Fill), s.MinHeight(20), s.Gap(10), s.Align(s.Center)).Children(func() {
						inspectorRowLabel(i18n.T("plugin.devtool.stateLabel"))
						ui.Dynamic(func() {
							var st plugin.PluginState
							if p := w.currentPluginSnapshot(); p != nil {
								st = p.State
							}
							label, bg, fg := w.currentStateColor(st)
							inspectorSoftPill(label, bg, fg)
						})
					})
					inspectorKVRow(i18n.T("plugin.devtool.api"), true, func() string {
						p := w.currentPluginSnapshot()
						if p == nil {
							return "—"
						}
						if p.Manifest.BeePlayerAPIVersion == plugin.BeePlayerAPIVersionV2 {
							return "v2"
						}
						if p.Manifest.BeePlayerAPIVersion == plugin.BeePlayerAPIVersion {
							return "v1"
						}
						return "Plugin API v1"
					})
					inspectorKVRow(i18n.T("plugin.devtool.activation"), false, func() string {
						ev := activationEvents.Get()
						if len(ev) == 0 {
							return "onStartup (eager)"
						}
						return strings.Join(ev, ", ")
					})
				})
			},
		)

		inspectorSectionDivider()

		// Runtime Budgets
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.budgets") },
			nil,
			func() {
				inspectorKVGroup(func() {
					inspectorKVRow(i18n.T("plugin.devtool.heap"), true, func() string { return "64 MiB" })
					inspectorKVRow(i18n.T("plugin.devtool.timeout"), true, func() string { return "10s" })
					inspectorKVRow(i18n.T("plugin.devtool.input"), true, func() string { return "50 ms" })
					inspectorKVRow(i18n.T("plugin.devtool.sduiLimit"), true, func() string { return i18n.T("plugin.devtool.sduiBudget") })
					inspectorKVRow(i18n.T("plugin.devtool.webPool"), true, func() string { return i18n.T("plugin.devtool.webBudget") })
				})
			},
		)

		inspectorSectionDivider()

		// Slow-Callback Warnings
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.slow") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(slowWarnings.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(slowWarnings.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string {
						return i18n.T("plugin.devtool.noSlow")
					})
				})
				ui.Show(func() bool { return len(slowWarnings.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
						ui.For(slowWarnings, func(r plugin.DiagRecord) uint64 { return r.Seq }, func(r plugin.DiagRecord) {
							w.renderLogRow(r)
						})
					})
				})
			},
		)

		inspectorSectionDivider()

		// Reload History
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.reloads") },
			func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", len(w.reloadHistory.Get()))
				}).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextKey))
			},
			func() {
				ui.Show(func() bool { return len(w.reloadHistory.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string {
						return i18n.T("plugin.devtool.noReloads")
					})
				})
				ui.Show(func() bool { return len(w.reloadHistory.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
						ui.For(w.reloadHistory, func(e devtoolReloadEntry) uint64 { return e.ID }, func(e devtoolReloadEntry) {
							statusText := i18n.T("plugin.devtool.success")
							bg, fg := inspectorOKBg, inspectorOKText
							if !e.Success {
								statusText = i18n.T("plugin.devtool.error")
								bg, fg = inspectorDangerBg, inspectorDangerText
							}
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Padding(6, 10),
									s.Gap(8),
									s.Radius(7),
									s.Background(inspectorCodeWellBg),
									s.BorderWidth(1),
									s.BorderColor(inspectorSectionRule),
									s.Align(s.Center),
								).
								Children(func() {
									ui.Text(e.Timestamp.Format("15:04:05")).Style(s.Font("monospace"), s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(inspectorTextMuted))
									inspectorSoftPill(e.Mode, inspectorAccentBg, inspectorAccentText)
									inspectorSoftPill(statusText, bg, fg)
									if e.Err != "" {
										ui.Text(e.Err).Selectable().Style(s.Grow(1), s.MinWidth(0), s.Font("monospace"), s.FontSize(10.5), s.TextColor(inspectorDangerText))
									}
								})
						})
					})
				})
			},
		)

		inspectorSectionDivider()

		// Lifecycle Diagnostic Trace
		devtoolSection(
			func() string { return i18n.T("plugin.devtool.trace") },
			nil,
			func() {
				ui.Show(func() bool { return len(lifecycleTrace.Get()) == 0 }, func() {
					devtoolEmptyHint(func() string {
						return i18n.T("plugin.devtool.noTrace")
					})
				})
				ui.Show(func() bool { return len(lifecycleTrace.Get()) > 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
						ui.For(lifecycleTrace, func(r plugin.DiagRecord) uint64 { return r.Seq }, func(r plugin.DiagRecord) {
							w.renderLogRow(r)
						})
					})
				})
			},
		)
	})
}

// ======================== Shared DevTool UI Helpers ========================

func devtoolScrollBody(children func()) {
	ui.ScrollView().
		Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).
		Children(func() {
			ui.Column().
				Style(s.Width(s.Fill), s.Padding(12, 16, 16, 16), s.Gap(12), s.Align(s.Stretch)).
				Children(children)
		})
}

func devtoolSection(title func() string, trailing func(), content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 4, 0), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(title).Style(
				s.Grow(1),
				s.FontSize(10),
				s.FontWeight(s.Semibold),
				s.LetterSpacing(0.65),
				s.SingleLine(true),
				s.TextColor(inspectorTextSection),
			)
			if trailing != nil {
				trailing()
			}
		})
		content()
	})
}

func devtoolActionButton(text func() string, ariaLabel string, onClick func()) {
	ui.ButtonBase().
		Label(ariaLabel).
		OnClick(onClick).
		Material(glass.Glass{
			Native:      true,
			Style:       glass.Regular,
			Tint:        inspectorGlassBtnTint,
			Interactive: true,
		}).
		Style(
			s.Height(25),
			s.Padding(0, 10),
			s.Radius(999),
			s.NoShrink(true),
			s.Background(inspectorGlassBtnTint),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
			s.TextColor(inspectorTextPrimary),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(inspectorControlTransition),
			s.Hover(s.Background(inspectorControlHoverBg)),
			s.Pressed(s.Scale(0.96), s.Background(inspectorControlPressBg)),
		).
		Children(func() {
			ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Medium), s.SingleLine(true))
		})
}

func devtoolCodeWell(text func() string) {
	ui.Box().
		Style(
			s.Width(s.Fill),
			s.Padding(8, 10),
			s.Radius(8),
			s.Background(inspectorCodeWellBg),
			s.BorderWidth(1),
			s.BorderColor(inspectorSectionRule),
		).
		Children(func() {
			ui.Text(text).Selectable().Style(
				s.Width(s.Fill),
				s.Font("monospace"),
				s.FontSize(11),
				s.TextColor(inspectorTextPrimary),
			)
		})
}

func devtoolEmptyHint(text func() string) {
	ui.Text(text).Style(s.FontSize(11.5), s.TextColor(inspectorTextMuted))
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}
