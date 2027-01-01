package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

func TestDesktopMCPSettingsFullSuite(t *testing.T) {
	dir := t.TempDir()
	a, err := NewApplication(dir)
	checkPluginE2E(t, err)
	a.Secrets = config.NewMemorySecretsStore()

	sock, err := os.MkdirTemp("", "bpm-set-")
	checkPluginE2E(t, err)
	defer func() { a.Shutdown(); os.RemoveAll(sock) }()
	endpoint := filepath.Join(sock, "a.sock")
	a.IPC, err = ipc.Listen(endpoint, func(_ context.Context, req ipc.OpenRequest, _ io.Reader) (ipc.Session, error) {
		return a.openRequest(req)
	})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.registerDevIPC())
	a.registerMCPHTTP(ipc.Client{Endpoint: endpoint})
	mcpURL, authHeader := a.mcpHTTPConnection()
	if mcpURL == "" || authHeader == "" {
		t.Fatal("MCP server did not start")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	type args = map[string]any
	callMCP := func(t *testing.T, name string, arguments args) map[string]any {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": arguments},
		})
		checkPluginE2E(t, err)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, bytes.NewReader(body))
		checkPluginE2E(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		checkPluginE2E(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		checkPluginE2E(t, err)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", name, resp.StatusCode, raw)
		}
		var env struct {
			Result struct {
				IsError           bool           `json:"isError"`
				StructuredContent map[string]any `json:"structuredContent"`
			} `json:"result"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		checkPluginE2E(t, json.Unmarshal(raw, &env))
		if env.Error != nil {
			t.Fatalf("%s RPC error %d: %s", name, env.Error.Code, env.Error.Message)
		}
		if env.Result.IsError {
			t.Fatalf("%s returned isError=true: %s", name, raw)
		}
		return env.Result.StructuredContent
	}
	callMCPExpectErr := func(t *testing.T, name string, arguments args, wantSubstr string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": arguments},
		})
		checkPluginE2E(t, err)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, bytes.NewReader(body))
		checkPluginE2E(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", authHeader)
		resp, err := http.DefaultClient.Do(req)
		checkPluginE2E(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		checkPluginE2E(t, err)
		if !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(string(raw), wantSubstr) {
			t.Fatalf("%s expected error containing %q, got: %s", name, wantSubstr, raw)
		}
	}

	status := callMCP(t, "settings_sync", args{"action": "status"})
	if status["enabled"] != false || status["encrypted"] != false {
		t.Fatalf("bad initial sync status: %v", status)
	}
	callMCPExpectErr(t, "settings_sync", args{"action": "export_backup", "path": "missing.beebackup"}, "exactly one")
	// 1. Settings pages, browse, search, get, set (with enum code resolution), security boundaries.
	pages := callMCP(t, "settings_pages", nil)
	if pages["totalKeys"].(float64) < 100 {
		t.Fatalf("expected >100 registered settings keys, got %v", pages["totalKeys"])
	}
	videoList := callMCP(t, "settings_list", args{"category": "video", "query": "renderMode"})
	if raw, _ := json.Marshal(videoList); !strings.Contains(string(raw), `"nativeUnderlay"`) {
		t.Fatalf("settings_list missing renderMode enum choices: %s", raw)
	}
	// Protected MCP/DevMode security keys must never be mutable over MCP.
	callMCPExpectErr(t, "settings_set", args{"values": args{"pluginDeveloperMode": true}}, plugin.ERR_PERMISSION_MISSING)
	callMCPExpectErr(t, "settings_set", args{"values": args{"mcpServerEnabled": false}}, plugin.ERR_PERMISSION_MISSING)
	callMCPExpectErr(t, "settings_set", args{"values": args{"mcpServerPort": 9999}}, plugin.ERR_PERMISSION_MISSING)
	// Invalid type and unknown key rejected atomically.
	callMCPExpectErr(t, "settings_set", args{"values": args{"softVolume": "loud"}}, "expects integer")
	callMCPExpectErr(t, "settings_set", args{"values": args{"doesNotExistKey": true}}, "unknown preference key")

	// Set multiple preferences using both friendly enum string codes and typed values.
	setRes := callMCP(t, "settings_set", args{
		"values": args{
			"themeMaterial": "light",
			"renderMode":    "nativeUnderlay",
			"softVolume":    85,
			"speedStep":     0.25,
			"pauseWhenOpen": true,
			"skipIntroMode": "auto",
			"appLanguage":   "zh-Hans",
		},
	})
	if setRes["ok"] != true {
		t.Fatalf("settings_set failed: %v", setRes)
	}
	got := callMCP(t, "settings_get", args{"keys": []string{"themeMaterial", "renderMode", "softVolume", "pauseWhenOpen", "skipIntroMode"}})
	vals := got["values"].(map[string]any)
	if vals["themeMaterial"] != float64(config.ThemeLight) || vals["renderMode"] != float64(config.RenderModeNativeUnderlay) || vals["softVolume"] != float64(85) || vals["pauseWhenOpen"] != true || vals["skipIntroMode"] != "auto" {
		t.Fatalf("unexpected settings_get values: %v", vals)
	}
	modOnly := callMCP(t, "settings_list", args{"modifiedOnly": true})
	if raw, _ := json.Marshal(modOnly); !strings.Contains(string(raw), `"softVolume"`) {
		t.Fatalf("modifiedOnly missing softVolume: %s", raw)
	}

	// Export -> Reset (by key, category, all) -> Import.
	exported := callMCP(t, "settings_export", nil)
	exportedVals := exported["values"].(map[string]any)
	if exportedVals["softVolume"] != float64(85) || exportedVals["mcpServerPort"] != nil {
		t.Fatalf("unexpected settings_export: %v", exported)
	}
	callMCP(t, "settings_reset", args{"keys": []string{"softVolume"}})
	if a.Config.Int(config.KeySoftVolume) != 100 {
		t.Fatalf("expected softVolume reset to 100, got %d", a.Config.Int(config.KeySoftVolume))
	}
	callMCP(t, "settings_reset", args{"category": "video"})
	if a.Config.Int(config.KeyRenderMode) != int(config.RenderModeAuto) {
		t.Fatalf("expected renderMode reset to auto, got %d", a.Config.Int(config.KeyRenderMode))
	}
	// Reset all must preserve protected MCP server port & enabled state!
	beforePort := a.Config.Int(config.KeyMCPServerPort)
	callMCP(t, "settings_reset", args{"all": true})
	if a.Config.Bool(config.KeyPauseWhenOpen) || a.Config.Int(config.KeyMCPServerPort) != beforePort || !a.Config.Bool(config.KeyMCPServerEnabled) {
		t.Fatalf("reset all did not preserve protected keys or clear overrides")
	}
	callMCP(t, "settings_import", args{"values": exportedVals, "resetFirst": true})
	if a.Config.Int(config.KeySoftVolume) != 85 || !a.Config.Bool(config.KeyPauseWhenOpen) {
		t.Fatalf("settings_import did not restore exported preferences")
	}

	// 2. Storage folders & cache clearing.
	customShots := filepath.Join(t.TempDir(), "shots")
	stSet := callMCP(t, "settings_storage_set", args{"kind": "screenshots", "path": customShots, "alongsideMedia": true})
	if stSet["effective"] != customShots || stSet["alongsideMedia"] != true {
		t.Fatalf("unexpected settings_storage_set: %v", stSet)
	}
	subCacheFile := filepath.Join(a.subtitleCacheDir(), "cached.srt")
	checkPluginE2E(t, os.MkdirAll(filepath.Dir(subCacheFile), 0700))
	checkPluginE2E(t, os.WriteFile(subCacheFile, []byte("1\n00:00:00,000 --> 00:00:01,000\nHi\n"), 0600))
	stGet := callMCP(t, "settings_storage_get", nil)
	if stGet["caches"].(map[string]any)["subtitlesBytes"].(float64) <= 0 {
		t.Fatalf("expected subtitle cache bytes > 0: %v", stGet["caches"])
	}
	cleared := callMCP(t, "settings_cache_clear", args{"target": "subtitles"})
	if cleared["reclaimedBytes"].(float64) <= 0 {
		t.Fatalf("expected reclaimed bytes > 0: %v", cleared)
	}
	callMCP(t, "settings_storage_set", args{"kind": "screenshots", "path": ""})

	// 3. Keybindings: list, get, duplicate, set_binding, select, export, remove_binding, delete.
	kbList := callMCP(t, "settings_keybinds_list", nil)
	if kbList["activeProfile"] != keybind.BeePlayerDefault {
		t.Fatalf("unexpected active keybind profile: %v", kbList)
	}
	kbGet := callMCP(t, "settings_keybinds_get", args{"query": "cycle pause"})
	if kbGet["total"].(float64) < 1 {
		t.Fatalf("expected pause binding in BeePlayer Default: %v", kbGet)
	}
	callMCPExpectErr(t, "settings_keybinds_manage", args{"action": "set_binding", "profile": keybind.BeePlayerDefault, "key": "x", "command": "cycle pause"}, "read-only")
	callMCP(t, "settings_keybinds_manage", args{"action": "duplicate", "source": keybind.BeePlayerDefault, "profile": "MCP Custom"})
	callMCP(t, "settings_keybinds_manage", args{"action": "set_binding", "profile": "MCP Custom", "key": "Alt+p", "command": "cycle pause", "comment": "MCP pause"})
	callMCP(t, "settings_keybinds_manage", args{"action": "set_binding", "profile": "MCP Custom", "key": "Alt+o", "command": "open-file", "appCommand": true})
	callMCP(t, "settings_keybinds_manage", args{"action": "set_binding", "profile": "MCP Custom", "key": "Alt+m", "command": "toggle-music-mode", "isI\x49NA": true})
	callMCP(t, "settings_keybinds_manage", args{"action": "select", "profile": "MCP Custom"})
	exportedConf := filepath.Join(t.TempDir(), "custom.conf")
	callMCP(t, "settings_keybinds_manage", args{"action": "export", "profile": "MCP Custom", "path": exportedConf})
	confData, err := os.ReadFile(exportedConf)
	checkPluginE2E(t, err)
	if !strings.Contains(string(confData), "Alt+p cycle pause") {
		t.Fatalf("exported conf missing custom binding: %s", confData)
	}
	if !strings.Contains(string(confData), keybind.AppCommandPrefix+" Alt+o open-file") ||
		!strings.Contains(string(confData), keybind.AppCommandPrefix+" Alt+m toggle-music-mode") {
		t.Fatalf("exported conf missing app command bindings: %s", confData)
	}
	callMCP(t, "settings_keybinds_manage", args{"action": "remove_binding", "profile": "MCP Custom", "key": "Alt+p"})
	delKB := callMCP(t, "settings_keybinds_manage", args{"action": "delete", "profile": "MCP Custom"})
	if delKB["activeProfile"] != keybind.BeePlayerDefault {
		t.Fatalf("expected active profile fallback to BeePlayer Default after deleting active custom profile: %v", delKB)
	}

	// 4. Saved Video & Audio Filters.
	flList := callMCP(t, "settings_filters_list", args{"kind": "all"})
	if raw, _ := json.Marshal(flList); !strings.Contains(string(raw), `"sharpen"`) {
		t.Fatalf("settings_filters_list missing sharpen preset: %s", raw)
	}
	callMCP(t, "settings_filters_manage", args{"kind": "video", "action": "add", "name": "Crisp", "preset": "sharpen", "params": args{"amount": "0.5"}})
	callMCP(t, "settings_filters_manage", args{"kind": "audio", "action": "add", "name": "LoudNorm", "filterString": "lavfi=[loudnorm]"})
	flAfter := callMCP(t, "settings_filters_list", args{"kind": "all"})
	if raw, _ := json.Marshal(flAfter); !strings.Contains(string(raw), "Crisp") || !strings.Contains(string(raw), "LoudNorm") {
		t.Fatalf("saved filters missing: %s", raw)
	}
	callMCP(t, "settings_filters_manage", args{"kind": "video", "action": "remove", "name": "Crisp"})
	callMCP(t, "settings_filters_manage", args{"kind": "audio", "action": "clear"})

	// 5. File Associations.
	assocAfter := callMCP(t, "settings_associations_set", args{
		"extensions":        []string{"mp4", "mkv"},
		"iconStyle":         "minimal",
		"folderContextMenu": true,
		"autoPlay":          args{"video": true},
	})
	if assocAfter["iconStyle"] != "minimal" || assocAfter["folderContextMenu"] != true {
		t.Fatalf("unexpected settings_associations_set: %v", assocAfter)
	}
	assocGet := callMCP(t, "settings_associations_get", nil)
	if assocGet["autoPlay"].(map[string]any)["video"] != true {
		t.Fatalf("unexpected settings_associations_get: %v", assocGet)
	}

	// 6. Service Credentials (zero secret leakage!).
	secSet := callMCP(t, "settings_secret_set", args{"service": "tmdb", "secret": "tmdb-super-secret-val"})
	if raw, _ := json.Marshal(secSet); strings.Contains(string(raw), "tmdb-super-secret-val") || secSet["configured"] != true {
		t.Fatalf("unexpected settings_secret_set: %s", raw)
	}
	secStatus := callMCP(t, "settings_secrets_status", nil)
	if raw, _ := json.Marshal(secStatus); strings.Contains(string(raw), "tmdb-super-secret-val") || secStatus["tmdb"].(map[string]any)["configured"] != true {
		t.Fatalf("unexpected settings_secrets_status: %s", raw)
	}
	callMCP(t, "settings_secret_set", args{"service": "tmdb", "secret": ""})

	// 7. AI Assistant Settings: Providers, External MCP Servers, Skills!
	aiProvList := callMCP(t, "settings_ai_providers_list", args{"includePresets": true})
	if raw, _ := json.Marshal(aiProvList); !strings.Contains(string(raw), `"openai"`) {
		t.Fatalf("settings_ai_providers_list missing presets: %s", raw)
	}
	savedProv := callMCP(t, "settings_ai_provider_manage", args{
		"action":   "save",
		"id":       "my-openai",
		"name":     "My OpenAI",
		"kind":     "byok",
		"presetId": "openai",
		"baseUrl":  "https://api.openai.com/v1",
		"modelId":  "gpt-5",
		"apiKey":   "sk-very-secret-openai-key",
		"enabled":  true,
	})
	if raw, _ := json.Marshal(savedProv); strings.Contains(string(raw), "sk-very-secret-openai-key") || !strings.Contains(string(raw), `"hasSecret":true`) {
		t.Fatalf("unexpected settings_ai_provider_manage save: %s", raw)
	}
	callMCP(t, "settings_ai_provider_manage", args{"action": "delete", "id": "my-openai"})

	callMCPExpectErr(t, "settings_mcp_server_manage", args{"action": "delete", "id": harness.BeePlayerMCPServerID}, "managed by BeePlayer")
	callMCPExpectErr(t, "settings_mcp_server_manage", args{
		"action":       "save",
		"id":           "bad-secret",
		"transport":    "http",
		"approvalMode": "ask",
		"serverConfig": args{"url": "https://example.org/mcp", "headers": args{"Authorization": "Bearer secret"}},
	}, "secret store")
	callMCP(t, "settings_mcp_server_manage", args{
		"action":       "save",
		"id":           "demo-ext",
		"name":         "Demo External",
		"transport":    "http",
		"approvalMode": "ask",
		"enabled":      true,
		"serverConfig": args{
			"url":     "https://example.org/mcp",
			"headers": args{"X-Workspace": "beeplayer"},
		},
	})
	mcpList := callMCP(t, "settings_mcp_servers_list", nil)
	if raw, _ := json.Marshal(mcpList); !strings.Contains(string(raw), `"demo-ext"`) || !strings.Contains(string(raw), `"X-Workspace"`) {
		t.Fatalf("unexpected settings_mcp_servers_list: %s", raw)
	}
	callMCP(t, "settings_mcp_server_manage", args{"action": "delete", "id": "demo-ext"})

	callMCP(t, "settings_ai_skill_manage", args{
		"action":  "save",
		"name":    "mcp-custom-skill",
		"content": "---\nname: mcp-custom-skill\ndescription: Created via MCP\n---\nAlways answer concisely.\n",
	})
	callMCP(t, "settings_ai_skill_manage", args{"action": "set_pref", "name": "mcp-custom-skill", "enabled": true, "showInSidebar": false})
	callMCP(t, "settings_ai_skill_manage", args{"action": "set_shared", "enabled": true})
	skillsList := callMCP(t, "settings_ai_skills_list", nil)
	if raw, _ := json.Marshal(skillsList); !strings.Contains(string(raw), `"mcp-custom-skill"`) || skillsList["sharedSkillsEnabled"] != true {
		t.Fatalf("unexpected settings_ai_skills_list: %s", raw)
	}
	callMCP(t, "settings_ai_skill_manage", args{"action": "delete", "name": "mcp-custom-skill"})
}

func TestMCPSettingsSync(t *testing.T) {
	backend := syncv2.NewMemoryCloudKitBackend()
	a := newSyncV2App(t, backend)
	b := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	ctx := t.Context()
	invoke := func(app *Application, action, path, key string) error {
		params, _ := json.Marshal(map[string]string{"action": action, "path": path, "recoveryKey": key})
		result, handled, err := app.desktopSettingsCall(ctx, ipc.DevRequest{Method: "settings_sync", MCP: true, Params: params})
		if !handled {
			t.Fatal("unregistered sync action")
		}
		raw, _ := json.Marshal(result)
		if key != "" && bytes.Contains(raw, []byte(key)) {
			t.Fatal("MCP echoed key material")
		}
		return err
	}
	checkPluginE2E(t, invoke(a, "status", "", ""))
	checkPluginE2E(t, a.Config.Set(config.KeyAudioLanguage, "fra"))
	checkPluginE2E(t, invoke(a, "sync", "", ""))
	status, _, err := a.desktopSettingsCall(ctx, ipc.DevRequest{Method: "settings_sync", MCP: true, Params: json.RawMessage(`{"action":"status"}`)})
	checkPluginE2E(t, err)
	row := status.(desktopRow)
	domains := row["domains"].(syncv2.DomainSet)
	if row["encrypted"] != true || len(domains) != 5 || !domains.Enabled(syncv2.DomainSecrets) {
		t.Fatalf("MCP did not report automatic encryption for all domains: %v", row)
	}
	key, err := a.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	path := filepath.Join(t.TempDir(), "transfer.beebackup")
	checkPluginE2E(t, invoke(a, "export_backup", path, key))
	checkPluginE2E(t, invoke(b, "import_backup", path, key))
	if b.Config.String(config.KeyAudioLanguage) != "fra" {
		t.Fatal("MCP backup failed to restore preference")
	}
	if err := invoke(b, "import_backup", path, "bad"); err == nil {
		t.Fatal("invalid recovery key accepted")
	}
}
