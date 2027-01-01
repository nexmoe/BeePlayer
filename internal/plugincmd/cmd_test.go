package plugincmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	t.Run("user receives precise permission, slot and source diagnostics", func(t *testing.T) {
		// Given a mixture of guarded calls, inert strings and unsafe literals.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo", "--template=v2-basic")
		entry := filepath.Join(dir, "demo/src/index.js")
		write(t, entry, `// beeplayer.downloads.list()
const enabled=typeof beeplayer!=="undefined" && beeplayer.apiVersion>=2;
if (enabled) { beeplayer.state.use("ok"); }
beeplayer.ui.mount("main.osc.rigth","x",()=>{});
beeplayer.ui.modifySlot("settings.page.plugin", {kind:"hide"});
beeplayer.ui.render("page", {type:"heading",props:{level:7}});
beeplayer.http.get("https://not-allowed.invalid");
const label="beeplayer.app.getVersion()";`)
		// When check inspects the plugin.
		var r checkResult
		data := command(t, dir, 2, "check", "demo", "--json")
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		// Then the invalid calls generate diagnostics and the slot typo has a fix.
		seen := map[string]int{}
		for _, d := range r.Diagnostics {
			if d.File != "src/index.js" || d.Line < 4 || d.Line > 7 || d.Hint == "" || d.Severity != "error" {
				t.Errorf("unexpected %+v", d)
			}
			if d.Code == plugin.ERR_SLOT_UNKNOWN && !strings.Contains(d.Hint, "main.osc.right") {
				t.Error(d.Hint)
			}
			seen[d.Code]++
		}
		if r.OK || seen[plugin.ERR_SLOT_UNKNOWN] != 1 || seen[plugin.ERR_SLOT_PROTECTED] != 1 || seen[plugin.ERR_PERMISSION_MISSING] != 4 || seen[plugin.ERR_DOMAIN_NOT_ALLOWED] != 1 || seen[plugin.ERR_SDUI_SCHEMA] != 1 {
			t.Fatalf("diagnostics %s", data)
		}
	})
	t.Run("user sees missing assets and misspelled anchors", func(t *testing.T) {
		// Given a manifest with a bad anchor and help path.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo")
		write(t, filepath.Join(dir, "demo/Info.json"), `{"name":"Demo","author":{"name":"A"},"identifier":"org.demo","entry":"src/index.js","version":"1","beeplayerApiVersion":2,"helpPage":"missing.html","permissions":["ui-slots"],"contributes":{"oscControls":[{"id":"demo","anchor":"before:builtin:main.osc.subtitls"}]}}`)
		// When the developer checks the bundle, then both remedies are visible.
		out := string(command(t, dir, 2, "check", "demo", "--json"))
		if !strings.Contains(out, "missing.html") || !strings.Contains(out, "builtin:main.osc.subtitles") {
			t.Fatal(out)
		}
	})
}

func TestRPC(t *testing.T) {
	t.Run("user checks and tests a plugin and reads references over stdio", func(t *testing.T) {
		// Given a client sending one message per line, including a notification.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo", "--template=v2-welcome-page")
		input := `{"jsonrpc":"2.0","id":"hi","method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"plugin_check","arguments":{"dir":"demo"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"plugin_test","arguments":{"dir":"demo"}}}
{"jsonrpc":"2.0","id":5,"method":"resources/list"}
{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"beeplayer://docs/slots"}}
{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"plugin_eval","arguments":{}}}
{"jsonrpc":"2.0","id":8,"method":"resources/read","params":{"uri":"file:///secret"}}
{bad}
{"jsonrpc":"2.0","id":10,"method":"ping"}
`
		// When the server processes the full conversation.
		var out bytes.Buffer
		c := cli{out: &out, cwd: dir}
		if e := c.serve(t.Context(), strings.NewReader(input)); e != nil {
			t.Fatal(e)
		}
		// Then response IDs, result structures, resources and error recovery agree.
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 10 {
			t.Fatal(out.String())
		}
		for i, line := range lines {
			var r struct {
				ID     any
				Result struct {
					ProtocolVersion   string
					Tools, Resources  []object
					StructuredContent object
					Contents          []struct{ Text string }
				}
				Error struct{ Code int }
			}
			if e := json.Unmarshal([]byte(line), &r); e != nil {
				t.Fatal(e)
			}
			v := r.Result
			if i != 0 && i != 8 && r.ID != float64(i+1) {
				t.Fatal(line)
			}
			switch i {
			case 0:
				if r.ID != "hi" || v.ProtocolVersion != "2025-06-18" {
					t.Fatal(line)
				}
			case 1:
				names := map[any]bool{}
				for _, tool := range v.Tools {
					if names[tool["name"]] {
						t.Fatalf("duplicate MCP tool %v", tool["name"])
					}
					names[tool["name"]] = true
				}
				for _, name := range strings.Fields("plugin_check plugin_test plugin_eval plugin_logs plugin_reload plugin_ui_inspect plugin_slots plugin_dispatch plugin_navigate_and_capture beeplayer_status player_list source_scan library_search plugin_load_dev") {
					if !names[name] {
						t.Errorf("missing MCP tool %s", name)
					}
				}
			case 2:
				if v.StructuredContent["ok"] != true {
					t.Fatal(line)
				}
			case 3:
				if v.StructuredContent["passed"] != float64(1) {
					t.Fatal(line)
				}
			case 4:
				if len(v.Resources) != 4 {
					t.Fatal(line)
				}
			case 5:
				if len(v.Contents) != 1 || !strings.Contains(v.Contents[0].Text, "main.osc.right") {
					t.Fatal(line)
				}
			case 6, 7, 8:
				if r.Error.Code != []int{-32602, -32002, -32700}[i-6] {
					t.Fatal(line)
				}
			case 9:
				if r.Error.Code != 0 {
					t.Fatal(line)
				}
			}
		}
	})
}

func server(t *testing.T, h ipc.DevHandler) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("LOCALAPPDATA", dir)
	s, err := ipc.Listen("", func(context.Context, ipc.OpenRequest, io.Reader) (ipc.Session, error) { return ipc.Session{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.SetDevAuthPolicy(ipc.DevAuthPolicy{IsDevLinkedPlugin: func(id string) bool { return id == "dev.beeplayer.demo" }})
	if err = s.SetDevHandler(h); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInspect(t *testing.T) {
	t.Run("user inspects a development link through authenticated IPC", func(t *testing.T) {
		// Given the real IPC service with only a single development link authorized.
		dir := server(t, func(_ context.Context, r ipc.DevRequest) (ipc.DevResponse, ipc.DevStreamHandler) {
			data := json.RawMessage(`{"ok":true}`)
			switch r.Method {
			case "dev_status":
				data = json.RawMessage(`{"hostProfile":{"version":"1.3.18","apis":[1,2],"capabilities":[],"plugins":{}},"mcpEnabled":true}`)
			case "logs":
				if r.Follow {
					return ipc.DevResponse{OK: true}, func(_ context.Context, w *ipc.DevStreamWriter) error {
						return w.Send(ipc.DevEvent{Type: "log", Data: json.RawMessage(`{"msg":"followed"}`)})
					}
				}
			case "screenshot":
				var p ipc.DevScreenshotParams
				if err := json.Unmarshal(r.Params, &p); err != nil || p.Window != "welcome" {
					return ipc.DevResponse{Error: "invalid window"}, nil
				}
				if err := os.WriteFile(p.Out, []byte("\x89PNG\r\n\x1a\n"), 0600); err != nil {
					return ipc.DevResponse{Error: err.Error()}, nil
				}
			case "dispatch":
				var p ipc.DevDispatchParams
				if json.Unmarshal(r.Params, &p) != nil || p.Action != "refresh" || string(p.Payload) != `{"page":2}` {
					return ipc.DevResponse{Error: "bad action"}, nil
				}
				data = json.RawMessage(`{"traceId":"tr_42"}`)
			}
			return ipc.DevResponse{OK: true, Data: data}, nil
		})
		// When each inspector connects, then methods and parameters pass policy.
		snapshot := command(t, dir, 0, "host", "--json")
		if !bytes.Contains(snapshot, []byte(`"version":"1.3.18"`)) || bytes.Contains(snapshot, []byte("mcpEnabled")) {
			t.Fatal(string(snapshot))
		}
		const id = "dev.beeplayer.demo"
		for _, args := range [][]string{{"ps"}, {"logs", id}, {"slots", "--window=welcome", "--plugin=" + id}, {"ui", id, "page", "--tree", "--state"}, {"eval", id, "1+1", "--instance=player-1"}, {"reload", id, "--mode=soft"}, {"open", "devtool:" + id}, {"screenshot", "--plugin=" + id, "--window=welcome", "--out=cap.png"}} {
			if out := command(t, dir, 0, append(args, "--json")...); !json.Valid(out) {
				t.Fatalf("%v %s", args, out)
			}
		}
		if out := command(t, dir, 0, "dispatch", id, "page", "--action=refresh", `--payload={"page":2}`, "--json"); !bytes.Contains(out, []byte("tr_42")) {
			t.Fatal(string(out))
		}
		if out := command(t, dir, 0, "logs", id, "--follow", "--json"); !bytes.Contains(out, []byte("followed")) {
			t.Fatal(string(out))
		}
		if out := command(t, dir, 1, "eval", "org.production", "1", "--json"); !bytes.Contains(out, []byte("ERR_PERMISSION_MISSING")) {
			t.Fatal(string(out))
		}
		c := cli{cwd: dir}
		data, failed, e := c.callTool(t.Context(), "plugin_navigate_and_capture", object{"target": "welcome:/discover", "window": "welcome", "pluginId": id})
		if e != nil || failed || len(data.([]byte)) != 8 {
			t.Fatal(data, failed, e)
		}
	})
	t.Run("user reads offline logs and gets exit 3 for live commands", func(t *testing.T) {
		// Given a closed app with persisted diagnostic records.
		dir, err := os.MkdirTemp("", "bp-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		t.Setenv("XDG_RUNTIME_DIR", dir)
		t.Setenv("LOCALAPPDATA", dir)
		d := plugin.NewDiagLog(filepath.Join(dir, "logs/plugins"))
		for _, lvl := range []string{"warn", "info", "error"} {
			d.Record(plugin.DiagRecord{PluginID: "org.demo", Level: lvl, Source: "network", TraceID: "tr", Msg: lvl})
		}
		if err := d.Err(); err != nil {
			t.Fatal(err)
		}
		// When the user applies a minimum level, then only matching records remain.
		out := command(t, dir, 0, "logs", "org.demo", "--level=warn", "--source=network", "--trace=tr", "--since=5m", "--json")
		var rows []plugin.DiagRecord
		if json.Unmarshal(out, &rows) != nil || len(rows) != 2 || rows[0].Msg != "warn" || rows[1].Msg != "error" {
			t.Fatal(string(out))
		}
		out = command(t, dir, 0, "logs", "org.demo", "--limit=1", "--json")
		if json.Unmarshal(out, &rows) != nil || len(rows) != 1 || rows[0].Msg != "error" {
			t.Fatal(string(out))
		}
		command(t, dir, 3, "ps", "--json")
		command(t, dir, 1, "logs", "../secret", "--json")
	})
}

func TestWatch(t *testing.T) {
	t.Run("user edits script and manifest and sees soft then cold reload", func(t *testing.T) {
		// Given a linked plugin, a live stream and a cancellable watcher.
		ready := make(chan struct{})
		modes := make(chan string, 4)
		dir := server(t, func(ctx context.Context, r ipc.DevRequest) (ipc.DevResponse, ipc.DevStreamHandler) {
			if r.Follow {
				return ipc.DevResponse{OK: true}, func(ctx context.Context, w *ipc.DevStreamWriter) error { close(ready); <-ctx.Done(); return nil }
			}
			var p ipc.DevReloadParams
			if r.Method == "reload" && json.Unmarshal(r.Params, &p) == nil {
				modes <- p.Mode
			}
			return ipc.DevResponse{OK: true}, nil
		})
		command(t, dir, 0, "new", "demo", "--template=v2-basic")
		c := cli{cwd: dir, plugins: filepath.Join(dir, "plugins"), out: io.Discard}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- c.dev(ctx, []string{"demo"}, flags{"build": "echo ok"}) }()
		select {
		case <-ready:
		case err := <-done:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// When each file changes, then the matching reload mode arrives through IPC.
		for _, tc := range []struct{ file, mode string }{{"src/index.js", "soft"}, {"Info.json", "cold"}} {
			path := filepath.Join(dir, "demo", tc.file)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			write(t, path, string(b)+"\n")
			select {
			case mode := <-modes:
				if mode != tc.mode {
					t.Fatal(mode)
				}
			case e := <-done:
				t.Fatal(e)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		cancel()
		<-done
		if !samePath(filepath.Join(dir, "demo"), filepath.Join(dir, "plugins", "demo"+devSuffix)) {
			t.Fatal("missing development link")
		}
	})
}

func TestSkills(t *testing.T) {
	t.Run("user installs and repairs skills without losing local additions", func(t *testing.T) {
		// Given isolated agent directories, install all three guides.
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		t.Setenv("USERPROFILE", dir)
		t.Setenv("CODEX_HOME", filepath.Join(dir, ".codex"))
		for _, op := range []string{"status", "install", "status"} {
			out := command(t, dir, 0, "skill", op, "--target=all", "--json")
			var rows []skillStatus
			if json.Unmarshal(out, &rows) != nil || len(rows) != 9 {
				t.Fatal(string(out))
			}
		}
		// When one guide drifts, then status and update detect and repair just that file.
		path := filepath.Join(dir, ".agents/skills/beeplayer-plugin-dev")
		write(t, filepath.Join(path, "SKILL.md"), "changed")
		write(t, filepath.Join(path, "local.md"), "keep")
		if out := command(t, dir, 0, "skill", "status", "--json"); !bytes.Contains(out, []byte("outdated")) {
			t.Fatal(string(out))
		}
		command(t, dir, 0, "skill", "update")
		if data, e := os.ReadFile(filepath.Join(path, "local.md")); e != nil || string(data) != "keep" {
			t.Fatal(e)
		}
		if out := command(t, dir, 0, "skill", "status", "--json"); bytes.Count(out, []byte(`"current"`)) != 3 {
			t.Fatal(fmt.Sprint(string(out)))
		}
	})
}

func TestStaticAnalysis(t *testing.T) {
	t.Run("user checks aliased imports, guard scope and literal UI budgets", func(t *testing.T) {
		// Given a valid feature check followed by an unguarded call and invalid trees.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo", "--template=v2-basic")
		write(t, filepath.Join(dir, "demo/src/index.js"), `function enabled() {
 if (typeof beeplayer === "undefined") return;
 const {button: btn} = require("beeplayer/ui");
 beeplayer.ui.render("slot",btn("Test",{variant:"wrong"}));
}
beeplayer.ui.render("slot",Array.from({length: 2300},()=>({type:"text"})));
beeplayer.ui.render("slot",{props:{text:"Missing type"}});`)
		// When check analyzes syntax without executing the script.
		var r checkResult
		out := command(t, dir, 2, "check", "demo", "--json")
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatal(err)
		}
		// Then the guarded branch is portable and all three UI issues are located.
		seen := map[string][]int{}
		for _, d := range r.Diagnostics {
			seen[d.Code] = append(seen[d.Code], d.Line)
		}
		if fmt.Sprint(seen[plugin.ERR_SDUI_SCHEMA]) != "[4 6 7]" {
			t.Fatal(string(out))
		}
	})
}

func TestMCPPluginToolSchemas(t *testing.T) {
	byName := map[string]tool{}
	for _, tl := range tools {
		if _, dup := byName[tl.name]; dup {
			t.Fatalf("duplicate MCP tool %q", tl.name)
		}
		byName[tl.name] = tl
	}
	requiredTools := []string{
		"plugin_store_list", "plugin_store_get", "plugin_install",
		"plugin_list", "plugin_get", "plugin_activate", "plugin_uninstall",
		"plugin_settings_get", "plugin_settings_set",
		"plugin_commands", "plugin_command_run", "plugin_surface_action",
		"plugin_tools_list", "plugin_tool_call", "plugin_skills_list", "plugin_skill_read", "plugin_search",
		"plugin_sources", "plugin_source_add", "plugin_source_update", "plugin_source_delete",
		"catalog_list", "catalog_browse", "catalog_detail", "catalog_play",
		"plugin_themes_list", "plugin_theme_select", "plugin_slot_override",
		"plugin_windows_list", "plugin_window_control",
		"plugin_shaders_list", "plugin_shader_control",
		"plugin_providers_list", "plugin_scraper_search", "plugin_danmaku_query",
		"get_player_state", "control_playback", "control_player_playlist", "control_player_tracks",
		"control_player_av", "control_player_capture", "control_player_window", "seek_player", "select_video",
		"plugin_scaffold", "plugin_pack",
		"settings_pages", "settings_list", "settings_get", "settings_set", "settings_reset",
		"settings_export", "settings_import",
		"settings_storage_get", "settings_storage_set", "settings_cache_clear",
		"settings_keybinds_list", "settings_keybinds_get", "settings_keybinds_manage",
		"settings_filters_list", "settings_filters_manage",
		"settings_associations_get", "settings_associations_set",
		"settings_secrets_status", "settings_secret_set", "settings_secret_test", "settings_sync",
		"settings_ai_providers_list", "settings_ai_provider_manage",
		"settings_mcp_servers_list", "settings_mcp_server_manage",
		"settings_ai_skills_list", "settings_ai_skill_manage",
	}
	for _, name := range requiredTools {
		if _, ok := byName[name]; !ok {
			t.Errorf("missing MCP tool %q", name)
		}
	}
	for _, action := range []string{"status", "sync", "export_backup", "import_backup"} {
		if err := byName["settings_sync"].validate(object{"action": action, "path": "state.beebackup", "passphrase": "fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := byName["settings_sync"].validate(object{"action": "reset_vault"}); err == nil {
		t.Fatal("unexpected destructive MCP action")
	}
	if err := byName["settings_get"].validate(object{"keys": []any{"themeMaterial", "softVolume"}}); err != nil {
		t.Errorf("settings_get array validation failed: %v", err)
	}
	if err := byName["settings_get"].validate(object{"keys": []any{float64(123)}}); err == nil {
		t.Error("expected non-string keys element to fail validation")
	}
	if err := byName["settings_list"].validate(object{"category": "video", "modifiedOnly": true}); err != nil {
		t.Errorf("settings_list validation failed: %v", err)
	}
	if err := byName["settings_list"].validate(object{"category": "nonexistent"}); err == nil {
		t.Error("expected invalid settings category to fail validation")
	}
	if err := byName["settings_secret_set"].validate(object{"service": "tmdb", "secret": ""}); err != nil {
		t.Errorf("settings_secret_set clear should pass validation: %v", err)
	}
	// Reset actions allow empty string / omitted optional parameters.
	if err := byName["plugin_theme_select"].validate(object{"themeId": ""}); err != nil {
		t.Errorf("plugin_theme_select reset failed validation: %v", err)
	}
	if err := byName["plugin_slot_override"].validate(object{"slotId": "main.osc.bar", "winner": ""}); err != nil {
		t.Errorf("plugin_slot_override reset failed validation: %v", err)
	}
	// Catalog browse accepts arbitrary category/sort strings, while store list enforces enums.
	if err := byName["catalog_browse"].validate(object{"sourceId": "s1", "category": "custom-anime", "sort": "trending", "filters": object{"region": "JP"}}); err != nil {
		t.Errorf("catalog_browse failed validation: %v", err)
	}
	for _, tool := range []string{"plugin_store_list", "plugin_list"} {
		for _, cat := range []string{"media-server", "nas", "cloud", "online", "scraper", "subtitle", "playback", "source"} {
			if err := byName[tool].validate(object{"category": cat}); err != nil {
				t.Errorf("%s rejected %q: %v", tool, cat, err)
			}
		}
	}
	if err := byName["plugin_store_list"].validate(object{"category": "invalid"}); err == nil {
		t.Error("expected plugin_store_list invalid category to fail validation")
	}
	if err := byName["plugin_settings_set"].validate(object{"pluginId": "org.demo", "values": object{"enabled": true, "count": float64(3)}, "secrets": object{"token": "abc"}}); err != nil {
		t.Errorf("plugin_settings_set failed validation: %v", err)
	}
	if err := byName["plugin_settings_set"].validate(object{"pluginId": "org.demo", "secrets": object{"token": float64(123)}}); err == nil {
		t.Error("expected non-string secret value to fail validation")
	}
}
