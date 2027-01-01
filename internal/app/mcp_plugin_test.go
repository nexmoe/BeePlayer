package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestDesktopMCPPluginFullSuite(t *testing.T) {
	dir := t.TempDir()

	// Build a rich v2 plugin package to serve from a mock Plugin Store & GitHub server.
	const storePluginID = "org.example.superplugin"
	srcDir := t.TempDir()
	pkgSrc := filepath.Join(srcDir, "superplugin")
	checkPluginE2E(t, os.MkdirAll(filepath.Join(pkgSrc, "skills"), 0700))
	checkPluginE2E(t, os.MkdirAll(filepath.Join(pkgSrc, "themes"), 0700))
	checkPluginE2E(t, os.MkdirAll(filepath.Join(pkgSrc, "shaders"), 0700))
	checkPluginE2E(t, os.WriteFile(filepath.Join(pkgSrc, "skills", "guide.md"), []byte("# Super Skill\nUse this plugin wisely."), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(pkgSrc, "themes", "midnight.json"), []byte(`{"tokens":{"brand":"#7c5cff"}}`), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(pkgSrc, "shaders", "vivid.glsl"), []byte("//!HOOK MAIN\nvec4 hook() { return HOOKED_tex(HOOKED_pos); }\n"), 0600))
	manifestObj := map[string]any{
		"beeplayerApiVersion": 2,
		"name":                "Super Plugin",
		"identifier":          storePluginID,
		"category":            "source",
		"version":             "1.2.0",
		"description":         "All-in-one test plugin",
		"author":              map[string]any{"name": "BeeTester"},
		"entry":               "main.js",
		"ghRepo":              "beetester/superplugin",
		"permissions": []string{
			plugin.PermissionUISlots,
			plugin.PermissionUIModify,
			plugin.PermissionUIWindows,
			plugin.PermissionThemeOverride,
			plugin.PermissionCommands,
			plugin.PermissionSecrets,
			plugin.PermissionAgentExtend,
			plugin.PermissionBeePlayerSource,
			plugin.PermissionBeePlayerScraper,
			plugin.PermissionBeePlayerDanmaku,
			plugin.PermissionLibraryWrite,
			plugin.PermissionMPVShaders,
			plugin.PermissionNetwork,
		},
		"allowedDomains": []string{"example.org"},
		"settingsSchema": map[string]any{
			"page": map[string]any{"id": "super", "title": "Super Settings"},
			"sections": []any{
				map[string]any{
					"id":    "general",
					"title": "General",
					"items": []any{
						map[string]any{"key": "quality", "type": "select", "title": "Quality", "default": "1080p", "options": []any{"720p", "1080p", "4k"}},
						map[string]any{"key": "autoplay", "type": "toggle", "title": "Autoplay", "default": true},
						map[string]any{"key": "apiKey", "type": "secret", "title": "API Key"},
					},
				},
			},
		},
		"contributes": map[string]any{
			"commands":    []any{map[string]any{"id": "ping", "title": "Ping Plugin"}},
			"themes":      []any{map[string]any{"id": "midnight", "label": "Midnight", "base": "dark", "file": "themes/midnight.json"}},
			"agentSkills": []any{map[string]any{"id": "guide", "name": "guide", "title": "Super Guide", "path": "skills/guide.md"}},
		},
	}
	mb, err := json.Marshal(manifestObj)
	checkPluginE2E(t, err)
	checkPluginE2E(t, os.WriteFile(filepath.Join(pkgSrc, "Info.json"), mb, 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(pkgSrc, "main.js"), []byte(`
globalThis.prefChanges = [];
beeplayer.preferences.onChange("quality", v => globalThis.prefChanges.push(v));

beeplayer.commands.register("ping", ev => ({ pong: true, note: ev?.payload?.note || "default" }));

beeplayer.ui.mount("welcome.home.sections", "super-card", surface => {
  surface.render({ type: "text", props: { text: "Hello Super" } });
  surface.onAction(ev => ({ handledAction: ev.action, count: ev?.payload?.count || 0 }));
});

beeplayer.ui.mount("welcome.search.providers", {
  id: "super-search",
  title: "Super Search",
  search: req => [{ id: "hit-1", title: "Hit for " + req.query, subtitle: "Super" }],
});

beeplayer.agent.registerTool({
  name: "super_echo",
  description: "Echo input with prefix",
  parameters: { type: "object", properties: { text: { type: "string" } } },
  readOnly: true,
  execute: input => ({ echoed: "super:" + (input?.text || "") }),
});

beeplayer.mpv.shaders.register("vivid", "@plugin/shaders/vivid.glsl");
beeplayer.library.registerCollection({ id: "featured", title: "Featured" });

beeplayer.scraper.registerProvider({
  id: "super-scraper",
  name: "Super Scraper",
  kinds: ["movie", "series"],
  search: q => [{ externalId: "ext-42", title: q.title + " Matched", year: 2025, overview: "Matched by super scraper" }],
  getDetail: req => ({ externalId: req.externalId, title: "Matched Movie" }),
  getSeason: () => [],
});

beeplayer.danmaku.registerProvider({
  id: "super-danmaku",
  name: "Super Danmaku",
  match: q => ({ matchedId: "dm-1", title: q.title || "none" }),
  fetch: m => ([{ time: 1.5, text: "Nice!", cid: m.matchedId || "dm-1" }]),
});

beeplayer.vfs.registerProvider({
  id: "supercat",
  name: "Super Catalog",
  multiInstance: true,
  scan: false,
  scrape: false,
  configSchema: {
    fields: [
      { key: "region", label: "Region", type: "text" },
      { key: "token", label: "Token", type: "secret" },
    ],
  },
  library: {
    playbackSourceFilter: "route",
    categories: [{ id: "anime", label: "Anime" }],
    filters: [{ id: "region", label: "Region" }, { id: "route", label: "Route" }],
    catalog: {
      version: 1,
      categories: ["movies", "category:anime"],
      sorts: ["year", { id: "sort:hot", label: "Popular" }],
    },
  },
  list: (path, ctx) => path ? [] : [{ path: "item-1", name: "Item One (" + (ctx.config?.region || "global") + ")", mediaKind: "movie" }],
  stat: path => ({ path, name: "Item One", mediaKind: "movie" }),
  resolveStream: () => ({ direct: true, url: "https://example.org/video.mp4", format: "mp4" }),
  queryCatalog: req => ({
    items: [{
      id: "cat-1",
      title: "Catalog Film " + (req.category || "all"),
      mediaKind: "movie",
      year: 2025,
      categories: ["anime"],
      filters: { region: [req.filters?.region?.[0] || "US"] },
    }],
    facets: { genres: ["Sci-Fi"], regions: ["US", "JP"] },
  }),
  searchCatalog: req => ({
    items: [{
      id: "cat-search-1",
      title: "Found " + req.query,
      mediaKind: "series",
      year: 2024,
    }],
  }),
  getCatalogDetail: req => ({
    card: {
      id: req.id,
      title: "Detail " + req.id,
      mediaKind: "series",
      year: 2025,
      overview: "Detailed catalog synopsis",
    },
    episodes: [
      { path: req.season === 2 ? "season-2/ep/1" : "ep/1", name: "Episode 1", season: req.season || 1, episode: 1, sources: ["Primary", "Backup"] },
    ],
  }),
});
`), 0600))

	archivePath := filepath.Join(srcDir, "superplugin.beeplugin")
	checkPluginE2E(t, plugin.PackPlugin(pkgSrc, archivePath))
	archiveBytes, err := os.ReadFile(archivePath)
	checkPluginE2E(t, err)

	// Mock remote Plugin Store + GitHub metadata API.
	var mockStoreSrv *httptest.Server
	mockStoreSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":           storePluginID,
					"name":         "Super Plugin",
					"url":          mockStoreSrv.URL + "/superplugin.beeplugin",
					"desc":         "All-in-one community plugin",
					"category":     "source",
					"author":       "BeeTester",
					"version":      "1.2.0",
					"capabilities": []string{"catalog", "scraper", "danmaku"},
				},
				{
					"id":       "org.example.githubplug",
					"name":     "GitHub Star Plugin",
					"url":      "https://github.com/beetester/starplug",
					"desc":     "Popular GitHub plugin",
					"category": "playback",
					"version":  "2.0.0",
				},
			})
		case "/superplugin.beeplugin":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(archiveBytes)
		case "/search/repositories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"full_name":        "beetester/starplug",
						"stargazers_count": 321,
						"forks_count":      42,
						"pushed_at":        "2026-05-01T10:00:00Z",
						"owner":            map[string]any{"login": "beetester"},
						"license":          map[string]any{"spdx_id": "MIT"},
					},
				},
			})
		case "/repos/beetester/starplug/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"tag_name":     "v2.1.0",
					"published_at": "2026-05-02T10:00:00Z",
					"assets":       []map[string]any{{"download_count": 9001}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockStoreSrv.Close()

	// Spin up an isolated Application with mock PluginStore + MCP HTTP server.
	a, err := NewApplication(dir)
	checkPluginE2E(t, err)
	a.Secrets = config.NewMemorySecretsStore()
	storeClient := sourceplugin.Store()
	storeClient.URL = mockStoreSrv.URL + "/catalog.json"
	storeClient.GitHubAPIBase = mockStoreSrv.URL
	storeClient.Client = mockStoreSrv.Client()
	a.PluginStore = storeClient

	sock, err := os.MkdirTemp("", "bpm-plug-")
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

	status := callMCP(t, "beeplayer_status", args{})
	profile, ok := status["hostProfile"].(map[string]any)
	if !ok || profile["version"] == "" || profile["capabilities"] == nil || profile["plugins"] == nil {
		t.Fatalf("missing device profile %v", status)
	}
	// 1. Browse, search, filter, sort Plugin Store (with live GitHub stats & bundled sources).
	storeAll := callMCP(t, "plugin_store_list", args{"includeStats": true, "includeBundledSources": true, "sort": "stars", "limit": 100})
	rawStore, _ := json.Marshal(storeAll)
	for _, want := range []string{storePluginID, "org.example.githubplug", "io.beeplayer.scraper.bilibili-pgc", "org.beeplayer.iptv", `"stars":321`, `"downloads":9001`} {
		if !strings.Contains(string(rawStore), want) {
			t.Fatalf("plugin_store_list missing %q: %s", want, rawStore)
		}
	}
	storeSearch := callMCP(t, "plugin_store_list", args{"query": "Super", "category": "source", "official": false, "installed": false})
	if storeSearch["total"] != float64(1) {
		t.Fatalf("expected 1 filtered store match, got %v", storeSearch)
	}
	storeEntry := callMCP(t, "plugin_store_get", args{"pluginId": "org.example.githubplug", "includeStats": true})
	if storeEntry["stars"] != float64(321) || storeEntry["latestVersion"] != "v2.1.0" {
		t.Fatalf("unexpected plugin_store_get: %v", storeEntry)
	}

	t.Run("user can review the bundled release notes and screenshot count without downloading images over MCP", func(t *testing.T) {
		// Given the real bundled HDR plugin in an isolated application.
		// When the user inspects its store listing before installing it.
		hdr := callMCP(t, "plugin_store_get", args{"pluginId": "beeplayer.ext.hdr-scopes", "includeStats": false})
		// Then the selected release is described without returning encoded images.
		if hdr["screenshotCount"] != float64(1) || hdr["changelog"] == nil || hdr["changelog"] == "" || hdr["description"] == "" || hdr["screenshots"] != nil {
			t.Fatalf("incomplete plugin overview: %v", hdr)
		}
	})

	// 2. Install from Store (remote catalog URL -> .beeplugin) AND bundled store package!
	// Preview must never install code, and the permission review is tied to this digest.
	installReviewed := func(source args) map[string]any {
		t.Helper()
		source["preview"] = true
		report := callMCP(t, "plugin_install", source)
		if report["sha256"] == nil || a.Plugins.Plugin(report["pluginId"].(string)) != nil {
			t.Fatalf("invalid installation preview %v", report)
		}
		delete(source, "preview")
		if report["needsApproval"] == true {
			callMCPExpectErr(t, "plugin_install", source, plugin.ERR_PERMISSION_MISSING)
		}
		source["sha256"] = "changed"
		callMCPExpectErr(t, "plugin_install", source, "does not match")
		source["sha256"] = report["sha256"]
		return callMCP(t, "plugin_install", source)
	}
	installed := installReviewed(args{"pluginId": storePluginID})
	if installed["pluginId"] != storePluginID || installed["installed"] != true || installed["upgraded"] != false {
		t.Fatalf("unexpected plugin_install result: %v", installed)
	}
	// Bilibili PGC is now preinstalled. Use the optional HDR package to
	// continue exercising the full signed-off installation flow.
	bundledInstalled := installReviewed(args{"pluginId": "beeplayer.ext.hdr-scopes"})
	if bundledInstalled["pluginId"] != "beeplayer.ext.hdr-scopes" || bundledInstalled["installed"] != true {
		t.Fatalf("unexpected bundled plugin_install result: %v", bundledInstalled)
	}

	// 3. Activate lazy plugin, list & deep-inspect installed plugin.
	if installed["state"] == string(plugin.StateReadyLazy) {
		act := callMCP(t, "plugin_activate", args{"pluginId": storePluginID})
		if act["state"] != string(plugin.StateActive) {
			t.Fatalf("expected active after plugin_activate, got %v", act)
		}
	}
	listed := callMCP(t, "plugin_list", args{"category": "source", "query": "Super", "includeBuiltin": false})
	rawList, _ := json.Marshal(listed)
	if !strings.Contains(string(rawList), storePluginID) {
		t.Fatalf("plugin_list missing installed plugin: %s", rawList)
	}
	detail := callMCP(t, "plugin_get", args{"pluginId": storePluginID})
	rawDetail, _ := json.Marshal(detail)
	for _, want := range []string{`super_echo`, `"midnight"`, `"vivid"`, `"supercat"`, `"guide"`, `"permissionDetails"`} {
		if !strings.Contains(string(rawDetail), want) {
			t.Fatalf("plugin_get missing %q: %s", want, rawDetail)
		}
	}

	// 4. Settings read & write (schema validated + secret stored without echoing plaintext).
	settingsBefore := callMCP(t, "plugin_settings_get", args{"pluginId": storePluginID})
	if vals := settingsBefore["values"].(map[string]any); vals["quality"] != "1080p" {
		t.Fatalf("expected default quality=1080p, got %v", settingsBefore)
	}
	settingsAfter := callMCP(t, "plugin_settings_set", args{
		"pluginId": storePluginID,
		"values":   args{"quality": "4k", "autoplay": false},
		"secrets":  args{"apiKey": "top-secret-key-999"},
	})
	rawSettingsAfter, _ := json.Marshal(settingsAfter)
	if strings.Contains(string(rawSettingsAfter), "top-secret-key-999") {
		t.Fatalf("secret leaked in plugin_settings_set response: %s", rawSettingsAfter)
	}
	settingsCheck := callMCP(t, "plugin_settings_get", args{"pluginId": storePluginID})
	if vals := settingsCheck["values"].(map[string]any); vals["quality"] != "4k" || vals["autoplay"] != false {
		t.Fatalf("settings not updated: %v", settingsCheck)
	}
	if secKeys := settingsCheck["secretKeys"].(map[string]any); secKeys["apiKey"] != true {
		t.Fatalf("expected apiKey secret presence true, got %v", settingsCheck)
	}
	callMCPExpectErr(t, "plugin_settings_set", args{"pluginId": storePluginID, "values": args{"quality": "invalid-res"}}, "invalid")

	// 5. Commands, Surface Actions, Agent Tools, Skills & Search Providers!
	cmds := callMCP(t, "plugin_commands", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(cmds); !strings.Contains(string(raw), `"commandId":"ping"`) {
		t.Fatalf("plugin_commands missing ping: %s", raw)
	}
	cmdRun := callMCP(t, "plugin_command_run", args{"pluginId": storePluginID, "commandId": "ping", "payload": args{"note": "hello"}})
	if res := cmdRun["result"].(map[string]any); res["pong"] != true || res["note"] != "hello" {
		t.Fatalf("unexpected plugin_command_run: %v", cmdRun)
	}
	surfAct := callMCP(t, "plugin_surface_action", args{"pluginId": storePluginID, "surfaceId": "super-card", "action": "refresh", "payload": args{"count": 7}})
	if res := surfAct["result"].(map[string]any); res["handledAction"] != "refresh" || res["count"] != float64(7) {
		t.Fatalf("unexpected plugin_surface_action: %v", surfAct)
	}
	toolsList := callMCP(t, "plugin_tools_list", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(toolsList); !strings.Contains(string(raw), `"shortName":"super_echo"`) {
		t.Fatalf("plugin_tools_list missing super_echo: %s", raw)
	}
	toolRes := callMCP(t, "plugin_tool_call", args{"toolName": "super_echo", "arguments": args{"text": "mcp"}})
	if res := toolRes["result"].(map[string]any); res["echoed"] != "super:mcp" {
		t.Fatalf("unexpected plugin_tool_call: %v", toolRes)
	}
	toolResFull := callMCP(t, "plugin_tool_call", args{"toolName": "plugin__org_example_superplugin__super_echo", "arguments": args{"text": "full"}})
	if res := toolResFull["result"].(map[string]any); res["echoed"] != "super:full" {
		t.Fatalf("unexpected full-name plugin_tool_call: %v", toolResFull)
	}
	skillsList := callMCP(t, "plugin_skills_list", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(skillsList); !strings.Contains(string(raw), `"name":"guide"`) {
		t.Fatalf("plugin_skills_list missing guide: %s", raw)
	}
	skillBody := callMCP(t, "plugin_skill_read", args{"pluginId": storePluginID, "name": "guide"})
	if !strings.Contains(skillBody["content"].(string), "Super Skill") {
		t.Fatalf("unexpected plugin_skill_read: %v", skillBody)
	}
	searchRes := callMCP(t, "plugin_search", args{"query": "matrix", "pluginId": storePluginID})
	if raw, _ := json.Marshal(searchRes); !strings.Contains(string(raw), "Hit for matrix") {
		t.Fatalf("unexpected plugin_search: %s", raw)
	}

	// 6. Plugin Sources (without DevMode!) + Source Add/Update/Delete + Online Catalog!
	sourcesMeta := callMCP(t, "plugin_sources", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(sourcesMeta); !strings.Contains(string(raw), `"catalogBrowse":true`) {
		t.Fatalf("plugin_sources missing catalogBrowse: %s", raw)
	}
	addedSrc := callMCP(t, "plugin_source_add", args{
		"pluginId":   storePluginID,
		"providerId": "supercat",
		"name":       "My Super Catalog",
		"config":     args{"region": "JP", "token": "secret-source-token"},
	})
	rawAdded, _ := json.Marshal(addedSrc)
	if strings.Contains(string(rawAdded), "secret-source-token") {
		t.Fatalf("source secret leaked: %s", rawAdded)
	}
	sourceID := addedSrc["sourceId"].(string)
	updatedSrc := callMCP(t, "plugin_source_update", args{"sourceId": sourceID, "name": "My Updated Catalog", "config": args{"region": "EU"}})
	if updatedSrc["name"] != "My Updated Catalog" {
		t.Fatalf("unexpected plugin_source_update: %v", updatedSrc)
	}

	catalogs := callMCP(t, "catalog_list", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(catalogs); !strings.Contains(string(raw), sourceID) {
		t.Fatalf("catalog_list missing source %s: %s", sourceID, raw)
	}
	browsed := callMCP(t, "catalog_browse", args{"sourceId": sourceID, "category": "movies", "filters": args{"region": "JP"}})
	rawBrowsed, _ := json.Marshal(browsed)
	if !strings.Contains(string(rawBrowsed), "Catalog Film movies") {
		t.Fatalf("unexpected catalog_browse: %s", rawBrowsed)
	}
	searched := callMCP(t, "catalog_browse", args{"sourceId": sourceID, "query": "star"})
	if raw, _ := json.Marshal(searched); !strings.Contains(string(raw), "Found star") {
		t.Fatalf("unexpected catalog_browse search: %s", raw)
	}
	items := browsed["items"].([]any)
	catalogID := items[0].(map[string]any)["catalogId"].(string)
	catDetail := callMCP(t, "catalog_detail", args{"catalogId": catalogID})
	rawCatDetail, _ := json.Marshal(catDetail)
	for _, want := range []string{"Detailed catalog synopsis", `"path":"ep/1"`, `"Primary"`, `"Backup"`} {
		if !strings.Contains(string(rawCatDetail), want) {
			t.Fatalf("catalog_detail missing %q: %s", want, rawCatDetail)
		}
	}
	secondSeason := callMCP(t, "catalog_detail", args{"catalogId": catalogID, "season": 2})
	if raw, _ := json.Marshal(secondSeason); !strings.Contains(string(raw), `"path":"season-2/ep/1"`) {
		t.Fatalf("catalog_detail did not forward season: %s", raw)
	}
	matching := callMCP(t, "media_search", args{"titles": []args{{"title": "Found star", "aliases": []string{"star"}, "kind": "series", "year": 2024}}, "sourceIds": []string{sourceID, "missing"}})
	if raw, _ := json.Marshal(matching); !strings.Contains(string(raw), `"availability":"catalog"`) ||
		!strings.Contains(string(raw), `"status":"unavailable"`) || !strings.Contains(string(raw), "beeplayer://detail?") {
		t.Fatalf("unexpected search source results: %s", raw)
	}
	delSrc := callMCP(t, "plugin_source_delete", args{"sourceId": sourceID})
	if delSrc["deleted"] != true {
		t.Fatalf("unexpected plugin_source_delete: %v", delSrc)
	}

	// 7. Themes, Slot Overrides, Windows, Shaders & Extension Providers (Scrapers & Danmaku)!
	themes := callMCP(t, "plugin_themes_list", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(themes); !strings.Contains(string(raw), `"themeId":"midnight"`) {
		t.Fatalf("plugin_themes_list missing midnight: %s", raw)
	}
	selectedTheme := callMCP(t, "plugin_theme_select", args{"themeId": "midnight"})
	if selectedTheme["activeThemeId"] != "midnight" {
		t.Fatalf("unexpected plugin_theme_select: %v", selectedTheme)
	}
	resetTheme := callMCP(t, "plugin_theme_select", args{"themeId": ""})
	if resetTheme["activeThemeId"] != "" {
		t.Fatalf("theme reset failed: %v", resetTheme)
	}

	slotOver := callMCP(t, "plugin_slot_override", args{"slotId": pluginui.SlotMainOSCBar, "winner": storePluginID})
	if slotOver["winner"] != storePluginID {
		t.Fatalf("unexpected plugin_slot_override: %v", slotOver)
	}
	slotReset := callMCP(t, "plugin_slot_override", args{"slotId": pluginui.SlotMainOSCBar, "winner": ""})
	if slotReset["winner"] != "" {
		t.Fatalf("slot override reset failed: %v", slotReset)
	}

	wins := callMCP(t, "plugin_windows_list", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(wins); !strings.Contains(string(raw), `"surfaceId":"super-card"`) {
		t.Fatalf("plugin_windows_list missing super-card: %s", raw)
	}
	shaders := callMCP(t, "plugin_shaders_list", args{"pluginId": storePluginID})
	if raw, _ := json.Marshal(shaders); !strings.Contains(string(raw), `"shaderId":"vivid"`) {
		t.Fatalf("plugin_shaders_list missing vivid: %s", raw)
	}
	providers := callMCP(t, "plugin_providers_list", args{"kind": "all"})
	rawProviders, _ := json.Marshal(providers)
	for _, want := range []string{`"super-scraper"`, `"super-danmaku"`, `"featured"`} {
		if !strings.Contains(string(rawProviders), want) {
			t.Fatalf("plugin_providers_list missing %q: %s", want, rawProviders)
		}
	}
	scraped := callMCP(t, "plugin_scraper_search", args{"providerId": "super-scraper", "query": "Dune", "kind": "movie"})
	if raw, _ := json.Marshal(scraped); !strings.Contains(string(raw), "Dune Matched") {
		t.Fatalf("unexpected plugin_scraper_search: %s", raw)
	}
	dmMatch := callMCP(t, "plugin_danmaku_query", args{"providerId": "super-danmaku", "action": "match", "payload": args{"title": "Anime"}})
	if raw, _ := json.Marshal(dmMatch); !strings.Contains(string(raw), `"matchedId":"dm-1"`) {
		t.Fatalf("unexpected plugin_danmaku_query match: %s", raw)
	}
	dmFetch := callMCP(t, "plugin_danmaku_query", args{"providerId": "super-danmaku", "action": "fetch", "payload": args{"matchedId": "dm-1"}})
	if raw, _ := json.Marshal(dmFetch); !strings.Contains(string(raw), `"Nice!"`) {
		t.Fatalf("unexpected plugin_danmaku_query fetch: %s", raw)
	}

	// An installed plugin can be activated and uninstalled. Native sources stay installed.
	activated := callMCP(t, "plugin_activate", args{"pluginId": storePluginID})
	if activated["state"] != string(plugin.StateActive) {
		t.Fatalf("expected active after activation, got %v", activated)
	}
	uninstalled := callMCP(t, "plugin_uninstall", args{"pluginId": storePluginID})
	if uninstalled["uninstalled"] != true {
		t.Fatalf("unexpected plugin_uninstall: %v", uninstalled)
	}
	callMCPExpectErr(t, "plugin_uninstall", args{"pluginId": "io.beeplayer.source.local"}, plugin.ERR_PERMISSION_MISSING)

	// 9. Dev Mode gated scaffold -> check -> test -> pack -> local install!
	scaffoldDir := filepath.Join(t.TempDir(), "fresh-plugin")
	packedOut := filepath.Join(t.TempDir(), "fresh-plugin.beeplugin")
	callMCPExpectErr(t, "plugin_scaffold", args{"dir": scaffoldDir, "name": "Fresh Plugin"}, plugin.ERR_PERMISSION_MISSING)
	callMCPExpectErr(t, "plugin_pack", args{"dir": pkgSrc, "out": packedOut}, plugin.ERR_PERMISSION_MISSING)

	checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
	scaf := callMCP(t, "plugin_scaffold", args{"dir": scaffoldDir, "name": "Fresh Plugin", "template": "v2-basic"})
	if scaf["pluginId"] != "dev.beeplayer.fresh-plugin" {
		t.Fatalf("unexpected plugin_scaffold: %v", scaf)
	}
	chk := callMCP(t, "plugin_check", args{"dir": scaffoldDir})
	if chk["ok"] != true {
		t.Fatalf("scaffolded plugin failed check: %v", chk)
	}
	tst := callMCP(t, "plugin_test", args{"dir": scaffoldDir})
	if tst["passed"] != float64(1) {
		t.Fatalf("scaffolded plugin failed test: %v", tst)
	}
	packed := callMCP(t, "plugin_pack", args{"dir": scaffoldDir, "out": packedOut})
	if packed["ok"] != true || packed["bytes"].(float64) <= 0 {
		t.Fatalf("unexpected plugin_pack: %v", packed)
	}
	localInst := installReviewed(args{"path": packedOut})
	if localInst["pluginId"] != "dev.beeplayer.fresh-plugin" || localInst["installed"] != true {
		t.Fatalf("unexpected local plugin_install: %v", localInst)
	}
}

func TestPluginStoreCategoryFilters(t *testing.T) {
	a := newV2App(t, t.TempDir())
	// Store queries show a single primary category per entry. Existing clients
	// asking for source should still receive all four kinds of connectors.
	for cat, want := range map[string]int{"media-server": 4, "nas": 9, "cloud": 8, "online": 5, "scraper": 9, "subtitle": 7, "playback": 6, "source": 26} {
		params, err := json.Marshal(map[string]string{"category": cat})
		checkPluginE2E(t, err)
		got, err := a.mcpPluginStoreList(t.Context(), ipc.DevRequest{Params: params})
		checkPluginE2E(t, err)
		rows := got.(desktopRow)["entries"].([]desktopRow)
		if len(rows) != want {
			t.Errorf("%s lists %d plugins, want %d", cat, len(rows), want)
		}
		for _, row := range rows {
			if cat != "source" && row["category"] != cat {
				t.Errorf("%s returned %s", cat, row["category"])
			}
		}
	}

	// An existing installed NAS package is visible in both old and new APIs.
	const id = "io.beeplayer.source.ugreen"
	_, err := sourceplugin.Store().InstallBundled(t.Context(), id, a.Plugins)
	checkPluginE2E(t, err)
	for cat, want := range map[string]int{"source": 1, "nas": 1, "media-server": 0, "cloud": 0} {
		params, err := json.Marshal(map[string]string{"category": cat})
		checkPluginE2E(t, err)
		got, err := a.devCall(t.Context(), ipc.DevRequest{Method: "ps", PluginID: id, Params: params})
		checkPluginE2E(t, err)
		rows := got.([]desktopRow)
		if len(rows) != want || (want == 1 && rows[0]["category"] != "nas") {
			t.Errorf("installed %s filter returned %+v", cat, rows)
		}
	}
}
