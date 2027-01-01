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
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func startDesktopMCP(t *testing.T, a *Application) ipc.Client {
	t.Helper()
	sock, err := os.MkdirTemp("", "bpm-")
	checkPluginE2E(t, err)
	t.Cleanup(func() { a.Shutdown(); os.RemoveAll(sock) })
	endpoint := filepath.Join(sock, "a.sock")
	a.IPC, err = ipc.Listen(endpoint, func(_ context.Context, req ipc.OpenRequest, _ io.Reader) (ipc.Session, error) {
		return a.openRequest(req)
	})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.registerDevIPC())
	client := ipc.Client{Endpoint: endpoint}
	a.registerMCPHTTP(client)
	return client
}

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
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		client := startDesktopMCP(t, a)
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
		if result := rpc(t, "tools/list", nil); !strings.Contains(result, `"name":"media_links"`) {
			t.Fatal("media_links is missing from the MCP catalog")
		}
		file, err := a.LibraryDB.FindMediaFile(ctx, src.ID, "station")
		checkPluginE2E(t, err)
		item, err := a.LibraryDB.GetMediaItem(ctx, file.ItemID)
		checkPluginE2E(t, err)
		item.OriginalTitle = "City & News"
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))
		response := rpc(t, "tools/call", args{"name": "media_links", "arguments": args{"queries": []string{"Station", "人生切割术", "Sta", "City & News"}}})
		var links struct {
			Result struct {
				IsError           bool
				StructuredContent struct {
					Results []struct {
						Query, SearchURL string
						Matches          []struct{ DetailURL string }
					}
				}
			}
		}
		checkPluginE2E(t, json.Unmarshal([]byte(response), &links))
		results := links.Result.StructuredContent.Results
		wantDetail := (model.MediaLink{ItemID: file.ItemID}).URL()
		if links.Result.IsError || len(results) != 4 ||
			results[0].SearchURL != "beeplayer://search?q=Station" || len(results[0].Matches) != 1 || results[0].Matches[0].DetailURL != wantDetail ||
			results[1].Query != "人生切割术" || results[1].SearchURL != "beeplayer://search?q=%E4%BA%BA%E7%94%9F%E5%88%87%E5%89%B2%E6%9C%AF" || len(results[1].Matches) != 0 ||
			results[2].Query != "Sta" || len(results[2].Matches) != 0 ||
			results[3].SearchURL != "beeplayer://search?q=City+%26+News" || len(results[3].Matches) != 1 || results[3].Matches[0].DetailURL != wantDetail {
			t.Fatalf("unexpected batch of media links: %s", response)
		}
		call(t, "library_get", args{"itemId": file.ItemID}, `"live":true`)
		call(t, "library_get", args{"itemId": file.ItemID}, `"runtimeSec":123`)
		call(t, "library_get", args{"itemId": file.ItemID}, `"values":["News"]`)
		call(t, "media_search", args{"titles": []args{{"title": "城市新闻", "aliases": []string{"City & News"}}}, "sourceIds": []string{src.ID}}, `"match":"exact"`)
		for range 2 {
			call(t, "library_set_state", args{"itemId": file.ItemID, "favorite": true}, `"favorite":true`)
		}
		call(t, "library_list", args{"favorite": true, "kind": "video", "genre": "daily", "maxRuntimeMin": 5}, `"title":"Station"`)

		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: "series", Kind: "series", Title: "Alpha Series"}))
		for _, episode := range []library.Episode{
			{ID: "pilot", SeriesID: "series", SeasonNum: 1, EpisodeNum: 1, Title: "Pilot"},
			{ID: "finale", SeriesID: "series", SeasonNum: 2, EpisodeNum: 3, Title: "Finale"},
		} {
			checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, episode))
			checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{
				ID: "file-" + episode.ID, ItemID: "series", EpisodeID: episode.ID,
				SourceID: src.ID, Path: episode.ID, DurationSec: 120,
			}))
		}
		call(t, "library_get", args{"itemId": "series", "season": 2, "limit": 1}, `"title":"Finale"`)
		call(t, "library_set_state", args{"itemId": "series", "season": 2, "watched": true}, `"episodeIds":["finale"]`)
		call(t, "library_get", args{"itemId": "series", "season": 2}, `"watched":true`)
		if response := rpc(t, "tools/call", args{"name": "library_play", "arguments": args{"itemId": file.ItemID, "episodeId": "finale"}}); !strings.Contains(response, "episode does not belong") || !strings.Contains(response, `"isError":true`) {
			t.Fatalf("accepted an episode from another series: %s", response)
		}
		call(t, "cast_status", nil, `"state":"stopped"`)
		started := rpc(t, "tools/call", args{"name": "source_scan_start", "arguments": args{"sourceId": src.ID, "path": "movies"}})
		var scan struct {
			Result struct {
				StructuredContent struct{ ScanID string }
			}
		}
		checkPluginE2E(t, json.Unmarshal([]byte(started), &scan))
		if scan.Result.StructuredContent.ScanID == "" {
			t.Fatalf("scan did not return an ID: %s", started)
		}
		waitForPlugin(t, "background source scan", func() bool {
			response := rpc(t, "tools/call", args{"name": "source_scan_status", "arguments": args{"scanId": scan.Result.StructuredContent.ScanID}})
			return strings.Contains(response, `"state":"completed"`)
		})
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
			call(t, "get_player_state", args{"player": c.Label()}, `"subtitleDelaySec":`)
			call(t, "control_player_tracks", args{"player": c.Label(), "action": "delay", "kind": "subtitle", "value": -0.25}, `"ok":true`)
			waitForPlayback(t, c, func(s player.Snapshot) bool { return s.SubDelay == -0.25 })
			// Then state and speed are readable from the running player.
			call(t, "player_control", args{"action": "speed", "value": 1.5}, `"ok":true`)
			waitForPlayback(t, c, func(s player.Snapshot) bool { return s.Speed == 1.5 })
			call(t, "player_control", args{"action": "volume", "value": 35}, `"ok":true`)
			call(t, "player_tracks", nil, `"audio":[{`)
			call(t, "player_playlist_edit", args{"action": "append", "itemIds": []string{file.ItemID}}, `"added":1`)
			waitForPlayback(t, c, func(s player.Snapshot) bool { return len(s.Playlist) == 2 })
			call(t, "player_playlist", nil, `"title":"Station"`)
			call(t, "player_playlist_edit", args{"action": "remove", "index": 1}, `"ok":true`)
			call(t, "player_list", nil, `"speed":1.5`)
			call(t, "player_network", args{"player": c.Label()}, `"network":false`)
			call(t, "player_network", nil, `"stalls":0`)
			call(t, "player_control", args{"action": "stop"}, `"ok":true`)
		})
		t.Run("user searches and loads a subtitle, reads dialogue and exports a clip over MCP", func(t *testing.T) {
			ffmpeg, err := exec.LookPath("ffmpeg")
			if err != nil {
				t.Skip("FFmpeg unavailable")
			}
			folder := t.TempDir()
			useBundledLibMPV(t)
			configureV2Player(t, a)
			clip := filepath.Join(folder, "Source.2024.mp4")
			cmd := exec.CommandContext(ctx, ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=160x96:rate=24:duration=6", "-c:v", "libx264", "-pix_fmt", "yuv420p", clip)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			checkPluginE2E(t, a.Config.Set(config.KeyRecordVideoFolder, folder))
			fixture := subtitle.PluginProvider{PluginID: "test", ProviderID: "captions", DisplayName: "Fixture captions",
				OnSearch: func(_ context.Context, req subtitle.SearchRequest) ([]subtitle.Candidate, error) {
					if req.Title != "Source" || req.Year != 2024 {
						return nil, errors.New("expected inferred title and year")
					}
					return []subtitle.Candidate{{ID: "provider-secret-id", Name: "Source.2024.en.srt", Title: "Source", Year: 2024, Language: "en"}}, nil
				},
				OnDownload: func(_ context.Context, candidate subtitle.Candidate) ([]subtitle.DownloadedFile, error) {
					if candidate.ID != "provider-secret-id" {
						return nil, errors.New("unknown fixture candidate")
					}
					return []subtitle.DownloadedFile{{Name: candidate.Name, Data: []byte("1\n00:00:00,000 --> 00:00:03,000\nThe blue key.\n")}}, nil
				},
			}
			checkPluginE2E(t, a.Subtitles.RegisterPluginProvider(fixture))
			t.Cleanup(func() { a.Subtitles.UnregisterPluginProvider(fixture.ID()) })
			checkPluginE2E(t, a.Config.Set(config.KeyOnlineSubProviders, []string{fixture.ID()}))
			checkPluginE2E(t, a.Config.Set(config.KeyAutoSearchOnlineSub, false))
			call(t, "player_open", args{"path": clip}, `"ok":true`)
			core := a.Players.Active()
			waitForPlayback(t, core, func(s player.Snapshot) bool { return s.State == model.StatePlaying && s.Duration > 5 })
			response := rpc(t, "tools/call", args{"name": "player_subtitle_search", "arguments": args{"languages": []string{"en"}}})
			var search struct {
				Result struct {
					StructuredContent struct {
						Player     string
						Candidates []struct{ ID string }
					}
				}
			}
			checkPluginE2E(t, json.Unmarshal([]byte(response), &search))
			found := search.Result.StructuredContent
			if found.Player != core.Label() || len(found.Candidates) != 1 || found.Candidates[0].ID == "" ||
				strings.Contains(response, "provider-secret-id") || strings.Contains(response, folder) || len(core.Info.Snapshot().SubTracks) != 0 {
				t.Fatalf("unexpected subtitle search output or playback change: %s", response)
			}
			call(t, "player_subtitle_apply", args{"player": found.Player, "candidateId": found.Candidates[0].ID}, `"slot":"primary"`)
			waitForPlayback(t, core, func(s player.Snapshot) bool { return s.SID > 0 })
			call(t, "player_transcripts", nil, `"key":"sub:`)
			call(t, "player_transcript", args{"query": "blue key"}, "The blue key.")
			call(t, "player_capture", args{"seconds": 1, "width": 160}, `"mimeType":"image/png"`)
			call(t, "player_clip", args{"startSec": 1, "endSec": 3}, `"path":`)
			matches, err := filepath.Glob(filepath.Join(folder, "BeePlayer-Clip-*", "clip.mp4"))
			checkPluginE2E(t, err)
			if len(matches) != 1 {
				t.Fatalf("expected one exported clip, got %v", matches)
			}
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
		// A background settings commit may already be draining notifications.
		waitForPlugin(t, "agent to disconnect from disabled MCP", func() bool { return !agentHasMCPTool() })
		if current, _ := a.mcpHTTPConnection(); current != "" {
			t.Fatal("MCP connection is still available after disabling")
		}
		if _, _, err := send(t, http.MethodGet, nil, headers); err == nil {
			t.Fatal("MCP listener still accepts connections after disabling")
		}
		_, err = client.DevCall(ctx, ipc.DevRequest{Method: "ps"})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Config.Set(config.KeyMCPServerEnabled, true))
		waitForPlugin(t, "agent to reconnect to enabled MCP", agentHasMCPTool)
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
