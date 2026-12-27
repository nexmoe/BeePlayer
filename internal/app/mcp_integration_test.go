package app

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: real MCP stdio process, authenticated desktop IPC, SQLite and JS.
func TestDesktopMCP(t *testing.T) {
	t.Run("user can inspect, load, test and detach a checkout without replacing the installed plugin", func(t *testing.T) {
		// Given an installed plugin, a separate checkout and an isolated BeePlayer instance.
		const id = "org.example.catalog"
		dir := t.TempDir()
		original := installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `globalThis.original = "installed"`)
		checkout := installV2(t, t.TempDir(), id, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, `beeplayer.vfs.registerProvider({id:"tv",name:"TV",scan:false,scrape:false,multiInstance:true,
 search:q=>[{name:q,path:"station",mediaKind:"video",live:true}],
 list:(path,ctx)=>ctx.preview && ctx.config?.onlyPreview==="yes"?[{name:"First",path:"first",isDir:true},{name:"Next",path:"second",isDir:true}]:[{name:"Station",path:"station",mediaKind:"video",artworkUrl:"https://example.org/logo.png?secret=abc",live:true}],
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
		bin := filepath.Join(t.TempDir(), "beeplayer-plugin")
		if out, e := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/beeplayer-plugin").CombinedOutput(); e != nil {
			t.Fatalf("build MCP: %v %s", e, out)
		}
		cmd := exec.CommandContext(ctx, bin, "mcp", "--endpoint="+endpoint)
		input, err := cmd.StdinPipe()
		checkPluginE2E(t, err)
		output, err := cmd.StdoutPipe()
		checkPluginE2E(t, err)
		cmd.Stderr = os.Stderr
		checkPluginE2E(t, cmd.Start())
		defer func() {
			input.Close()
			if err := cmd.Wait(); err != nil {
				t.Error(err)
			}
		}()
		lines := bufio.NewScanner(output)
		rpc := func(t *testing.T, method string, params any) string {
			t.Helper()
			checkPluginE2E(t, json.NewEncoder(input).Encode(map[string]any{"jsonrpc": "2.0", "method": method, "id": 1, "params": params}))
			if !lines.Scan() || !json.Valid(lines.Bytes()) {
				t.Fatalf("invalid MCP output %s %v", lines.Text(), lines.Err())
			}
			return lines.Text()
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
		rpc(t, "initialize", args{"protocolVersion": "2025-06-18"})
		call(t, "beeplayer_status", nil, `"devMode":false`)
		call(t, "plugin_load_dev", args{"dir": checkout}, plugin.ERR_PERMISSION_MISSING)
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
		// Then only explicit opt-in permits loading and library access. No signed URLs leak.
		call(t, "plugin_load_dev", args{"dir": checkout}, id)
		call(t, "plugin_list", nil, `"development":true`)
		call(t, "plugin_sources", args{"pluginId": id}, `"providerId":"tv"`)
		call(t, "plugin_source_preview", args{"pluginId": id}, `"name":"Station"`)
		call(t, "plugin_source_preview", args{"pluginId": id, "config": args{"onlyPreview": "yes"}, "limit": 1}, `"nextOffset":1`)
		call(t, "plugin_source_preview", args{"pluginId": id, "config": args{"onlyPreview": "yes"}, "limit": 1, "offset": 1}, `"name":"Next"`)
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
		call(t, "library_search", args{"query": "Station"}, `"hasArtwork":true`)
		file, err := a.LibraryDB.FindMediaFile(ctx, src.ID, "station")
		checkPluginE2E(t, err)
		call(t, "library_get", args{"itemId": file.ItemID}, `"live":true`)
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
			call(t, "player_control", args{"action": "stop"}, `"ok":true`)
		})
		call(t, "plugin_logs", args{"pluginId": id, "source": "vfs", "limit": 1}, "vfs")
		call(t, "plugin_logs", args{"pluginId": id, "instance": "host", "source": "lifecycle", "limit": 1}, "Development folder loaded")
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, false))
		call(t, "source_list", nil, plugin.ERR_PERMISSION_MISSING)
		call(t, "plugin_unload_dev", args{"pluginId": id}, plugin.ERR_PERMISSION_MISSING)
		checkPluginE2E(t, a.Config.Set(pluginDeveloperMode, true))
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
