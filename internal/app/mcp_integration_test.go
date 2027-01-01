package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: Streamable HTTP, authenticated desktop IPC, SQLite and JS.
func TestDesktopMCP(t *testing.T) {
	t.Run("user can inspect, load, test and detach a checkout without replacing the installed plugin", func(t *testing.T) {
		// Given an installed plugin, a separate checkout and an isolated BeePlayer instance.
		const id = "org.example.catalog"
		dir := t.TempDir()
		original := installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `globalThis.original = "installed"`)
		checkout := installV2(t, t.TempDir(), id, false, map[string]any{
			"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"},
			"activationEvents": []string{"onSource:" + id},
		}, `beeplayer.vfs.registerProvider({id:"tv",name:"TV",scan:false,scrape:false,multiInstance:true,
 library:{categories:[{id:"live",label:"Channels"}],filters:[{id:"group",label:"Group"}]},
 getMetadata:()=>({genres:["Daily"],runtimeSec:123}),
 search:q=>[{name:q,path:"station",mediaKind:"video",live:true}],
 listForScan(path,ctx) { return path==="movies" ? [{path:"movies/feature",name:"Feature",mediaKind:"movie"}] : this.list(path,ctx) },
 list:(path,ctx)=>ctx.preview && ctx.config?.onlyPreview==="yes"?[{name:"First",path:"first",isDir:true},{name:"Next",path:"second",isDir:true}]:[{name:"Station",path:"station",categories:["live"],filters:{group:["News"]},mediaKind:"video",artworkUrl:"https://example.org/logo.png?secret=abc",live:true}],
 stat:path=>({path}),resolveStream:()=>({direct:true,url:"https://example.org/private/stream?secret=abc",headers:{"Authorization":"sensitive"}})});`)
		a := v2App(t, dir, id)
		sock, err := os.MkdirTemp("", "bpm-")
		checkPluginE2E(t, err)
		defer func() { a.Shutdown(); os.RemoveAll(sock) }()
		endpoint := filepath.Join(sock, "a.sock")
		a.IPC, err = ipc.Listen(endpoint, func(_ context.Context, req ipc.OpenRequest, _ io.Reader) (ipc.Session, error) {
			return a.openRequest(req)
		})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.registerDevIPC())
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		a.registerMCPHTTP(ipc.Client{Endpoint: endpoint})
		url, authorization := a.mcpHTTPConnection()
		if url == "" || authorization == "" {
			t.Fatal("MCP should listen by default")
		}
		if a.Agent() != nil {
			t.Fatal("MCP startup eagerly initialized the agent")
		}
		agent, err := a.EnsureAgent()
		checkPluginE2E(t, err)
		agentHasMCPTool := func() bool {
			for _, tool := range agent.MCP.ProxyTools() {
				if tool.Name == "mcp__"+harness.BeePlayerMCPServerID+"__player_list" {
					return true
				}
			}
			return false
		}
		if !agentHasMCPTool() {
			t.Fatal("built-in agent did not discover BeePlayer MCP tools")
		}
		if _, err := agent.MCP.CallTool(ctx, harness.BeePlayerMCPServerID, "player_list", nil); !errors.Is(err, harness.ErrDenied) {
			t.Fatalf("built-in MCP must use agent approval, got %v", err)
		}
		if resources, err := agent.MCP.ReadResource(ctx, harness.BeePlayerMCPServerID, "beeplayer://docs/api"); err != nil || len(resources) != 1 {
			t.Fatalf("built-in agent could not read BeePlayer MCP resources: %v", err)
		}
		if servers, err := agent.ListMCPServers(ctx); err != nil || len(servers) != 0 {
			t.Fatalf("built-in MCP should not require a saved external configuration: %v", err)
		}
		send := func(t *testing.T, method string, body []byte, headers map[string]string) (int, []byte, error) {
			t.Helper()
			req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
			checkPluginE2E(t, err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2025-11-25")
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return 0, nil, err
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			return resp.StatusCode, data, err
		}
		headers := map[string]string{"Authorization": authorization}
		status, _, err := send(t, http.MethodGet, nil, nil)
		checkPluginE2E(t, err)
		if status != http.StatusUnauthorized {
			t.Fatalf("missing authentication: got HTTP %d", status)
		}
		status, _, err = send(t, http.MethodGet, nil, map[string]string{"Authorization": authorization, "Origin": "https://example.org"})
		checkPluginE2E(t, err)
		if status != http.StatusForbidden {
			t.Fatalf("unexpected origin: got HTTP %d", status)
		}
		status, _, err = send(t, http.MethodGet, nil, headers)
		checkPluginE2E(t, err)
		if status != http.StatusMethodNotAllowed {
			t.Fatalf("optional GET stream: got HTTP %d", status)
		}
		rpc := func(t *testing.T, method string, params any) string {
			t.Helper()
			request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "id": 1, "params": params})
			checkPluginE2E(t, err)
			status, result, err := send(t, http.MethodPost, request, headers)
			if err != nil || status != http.StatusOK || !json.Valid(result) {
				t.Fatalf("invalid MCP output: HTTP %d, %s, %v", status, result, err)
			}
			return string(result)
		}
		type args = map[string]any
		call := func(t *testing.T, name string, arguments args, want string) {
			t.Helper()
			response := rpc(t, "tools/call", args{"name": name, "arguments": arguments})
			if !strings.Contains(response, want) || strings.Contains(response, "sensitive") || strings.Contains(response, "secret=abc") || strings.Contains(response, "/private/") || strings.Contains(response, `"isError":true`) && want != plugin.ERR_PERMISSION_MISSING {
				t.Fatalf("%s: %s", name, response)
			}
		}
		// When the agent connects and tries to load a checkout without Developer Mode.
		if result := rpc(t, "initialize", args{"protocolVersion": "2025-11-25"}); !strings.Contains(result, `"protocolVersion":"2025-11-25"`) {
			t.Fatal(result)
		}
		status, body, err := send(t, http.MethodPost, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), headers)
		checkPluginE2E(t, err)
		if status != http.StatusAccepted || len(body) != 0 {
			t.Fatalf("notification: HTTP %d, %s", status, body)
		}
		call(t, "beeplayer_status", nil, `"devMode":false`)
		call(t, "beeplayer_status", nil, `"mcpEnabled":true`)
		call(t, "plugin_load_dev", args{"dir": checkout}, plugin.ERR_PERMISSION_MISSING)
		call(t, "player_network_limit", args{"value": 128}, plugin.ERR_PERMISSION_MISSING)
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
		// Developer Mode grants access to checkout loading and preview.
		call(t, "plugin_load_dev", args{"dir": checkout}, id)
		call(t, "plugin_list", nil, `"development":true`)
		call(t, "plugin_sources", args{"pluginId": id}, `"providerId":"tv"`)
		call(t, "plugin_source_preview", args{"pluginId": id}, `"name":"Station"`)
		call(t, "plugin_sources", args{"pluginId": id}, `"label":"Channels"`)
		call(t, "plugin_source_preview", args{"pluginId": id}, `"values":["News"]`)
		call(t, "plugin_source_preview", args{"pluginId": id, "config": args{"onlyPreview": "yes"}, "limit": 1}, `"nextOffset":1`)
		call(t, "plugin_source_preview", args{"pluginId": id, "config": args{"onlyPreview": "yes"}, "limit": 1, "offset": 1}, `"name":"Next"`)
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, false))
		// The built-in offline downloads directory remains the only saved source.
		call(t, "source_list", nil, `"total":1`)
		call(t, "source_list", nil, "beeplayer.offline")
		src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "TV", PluginID: id})
		checkPluginE2E(t, err)
		call(t, "source_list", nil, src.ID)
		call(t, "source_browse", args{"sourceId": src.ID}, "Station")
		call(t, "source_search", args{"sourceId": src.ID, "query": "Station"}, `"live":true`)
		call(t, "source_resolve", args{"sourceId": src.ID, "path": "station"}, "example.org")
		call(t, "source_scan", args{"sourceId": src.ID}, `"visited":1`)
		call(t, "source_scan", args{"sourceId": src.ID, "path": "movies"}, `"visited":1`)
		call(t, "library_search", args{"query": "Feature"}, `"kind":"movie"`)
		call(t, "library_search", args{"query": "Station"}, `"hasArtwork":true`)
		file, err := a.LibraryDB.FindMediaFile(ctx, src.ID, "station")
		checkPluginE2E(t, err)
		call(t, "library_get", args{"itemId": file.ItemID}, `"live":true`)
		call(t, "library_get", args{"itemId": file.ItemID}, `"runtimeSec":123`)
		call(t, "library_get", args{"itemId": file.ItemID}, `"values":["News"]`)
		call(t, "player_list", nil, `"players":[]`)
		call(t, "downloads_list", nil, `"downloads":[]`)
		t.Run("user opens a local WAV and the agent controls the active player", func(t *testing.T) {
			// Given an isolated libmpv player with null audio and video output.
			useBundledLibMPV(t)
			configureV2Player(t, a)
			clip := filepath.Join(dir, "agent.wav")
			checkPluginE2E(t, os.WriteFile(clip, pluginE2EWave(), 0600))
			// When starting playback through the same MCP session.
			call(t, "player_open", args{"path": clip}, `"ok":true`)
			c := a.Players.Active()
			waitForPlayback(t, c, func(s player.Snapshot) bool { return s.State == model.StatePlaying })
			call(t, "player_control", args{"action": "pause", "player": c.Label()}, `"ok":true`)
			waitForPlayback(t, c, func(s player.Snapshot) bool { return s.State == model.StatePaused })
			// Then state and speed are readable from the running player.
			call(t, "player_control", args{"action": "speed", "value": 1.5}, `"ok":true`)
			waitForPlayback(t, c, func(s player.Snapshot) bool { return s.Speed == 1.5 })
			call(t, "player_list", nil, `"speed":1.5`)
			call(t, "player_network", args{"player": c.Label()}, `"network":false`)
			call(t, "player_network", nil, `"stalls":0`)
			call(t, "player_control", args{"action": "stop"}, `"ok":true`)
		})
		t.Run("user limits one active HLS stream through MCP without exposing the signed URL", func(t *testing.T) {
			// Given a playing, isolated HLS movie with generated video and no external network dependency.
			ffmpeg, err := exec.LookPath("ffmpeg")
			if err != nil {
				t.Skip("FFmpeg unavailable")
			}
			folder := t.TempDir()
			cmd := exec.CommandContext(ctx, ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=45", "-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-hls_time", "2", "-hls_playlist_type", "vod", "stream.m3u8")
			cmd.Dir = folder
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			srv := httptest.NewServer(http.FileServer(http.Dir(folder)))
			defer srv.Close()
			call(t, "player_open", args{"path": srv.URL + "/stream.m3u8?secret=abc"}, `"ok":true`)
			c := a.Players.Active()
			waitForPlayback(t, c, func(s player.Snapshot) bool { return s.IsNetworkResource && s.Position > 0 && s.Quality.Target > 0 })
			// When the agent simulates a slow path in this session.
			checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
			defer func() { checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, false)) }()
			call(t, "player_network_limit", args{"player": c.Label(), "value": 128}, `"testLimitBytesPerSecond":131072`)
			call(t, "player_network", args{"player": c.Label()}, `"testLimitBytesPerSecond":131072`)
			// Then the limit can be removed and measurements remain available.
			call(t, "player_network_limit", args{"value": 0}, `"testLimitBytesPerSecond":0`)
			call(t, "player_network", nil, `"network":true`)
			call(t, "player_control", args{"action": "stop"}, `"ok":true`)
		})
		call(t, "plugin_logs", args{"pluginId": id, "source": "vfs", "limit": 1}, "vfs")
		call(t, "plugin_logs", args{"pluginId": id, "instance": "host", "source": "lifecycle", "limit": 1}, "Development folder loaded")
		call(t, "plugin_unload_dev", args{"pluginId": id}, plugin.ERR_PERMISSION_MISSING)
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
		checkPluginE2E(t, a.Config.Set(config.KeyMCPServerEnabled, false))
		if agentHasMCPTool() {
			t.Fatal("agent retained tools from the disabled MCP server")
		}
		if current, _ := a.mcpHTTPConnection(); current != "" {
			t.Fatal("MCP connection is still available after disabling")
		}
		if _, _, err := send(t, http.MethodGet, nil, headers); err == nil {
			t.Fatal("MCP listener still accepts connections after disabling")
		}
		_, err = (ipc.Client{Endpoint: endpoint}).DevCall(ctx, ipc.DevRequest{Method: "ps"})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Config.Set(config.KeyMCPServerEnabled, true))
		if !agentHasMCPTool() {
			t.Fatal("agent did not reconnect to the enabled MCP server")
		}
		if current, auth := a.mcpHTTPConnection(); current != url || auth != authorization {
			t.Fatal("re-enabling should preserve the MCP URL and credentials")
		}
		call(t, "plugin_unload_dev", args{"pluginId": id}, `"restored":true`)
		if got, err := a.Plugins.GlobalInstance(id).Eval("original"); err != nil || got != "installed" {
			t.Fatalf("package not restored %v %v", got, err)
		}
		for _, path := range []string{original, checkout} {
			if _, err := os.Stat(filepath.Join(path, "main.js")); err != nil {
				t.Error(err)
			}
		}
	})
}
