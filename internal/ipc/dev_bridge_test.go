package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDevIPCAndLegacyOpenShareEndpoint(t *testing.T) {
	endpoint := testEndpoint(t)
	srv, err := Listen(endpoint, func(_ context.Context, req OpenRequest, stdin io.Reader) (Session, error) {
		if !req.Stdin || !req.KeepRunning || !reflect.DeepEqual(req.Files, []string{"-"}) {
			return Session{}, errors.New("unexpected legacy request")
		}
		data, err := io.ReadAll(stdin)
		if err != nil || string(data) != "legacy stdin" {
			return Session{}, errors.New("unexpected legacy stdin")
		}
		return Session{ID: "legacy"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if err := srv.SetDevHandler(successfulDevHandler); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := Client{Endpoint: endpoint}
	if response, err := client.DevCall(ctx, DevRequest{Method: "ps"}); err != nil || !response.OK {
		t.Fatalf("DevCall = %+v, %v", response, err)
	}

	conn, token, err := dial(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	request := fmt.Appendf(nil, `{"token":%q,"request":{"files":["-"],"stdin":true,"keepRunning":true}}`, token)
	if err := writeFrame(conn, request, maxMessage); err != nil {
		t.Fatal(err)
	}
	if readErr, writeErr := sendInput(conn, strings.NewReader("legacy stdin")); readErr != nil || writeErr != nil {
		t.Fatal(errors.Join(readErr, writeErr))
	}
	for i := range 2 {
		frame, err := readFrame(conn, maxMessage)
		if err != nil || string(frame) != `{"ok":true,"sessionId":"legacy"}` {
			t.Fatalf("legacy response %d = %s, %v", i+1, frame, err)
		}
	}
}

func TestDevIPCRequiresToken(t *testing.T) {
	var calls atomic.Int32
	srv, client := startDevTestServer(t, func(ctx context.Context, req DevRequest) (DevResponse, DevStreamHandler) {
		calls.Add(1)
		return successfulDevHandler(ctx, req)
	})
	for _, name := range []string{"missing", "invalid"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			conn, _, err := dial(ctx, client.Endpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			deadline, _ := ctx.Deadline()
			conn.SetDeadline(deadline)
			msg := envelope{Kind: devKind, DevRequest: &DevRequest{Method: "ps"}}
			if name == "invalid" {
				// Corrupt the token without changing its length.
				msg.Token = "!" + srv.devToken[1:]
			}
			if err := writeMessage(conn, msg); err != nil {
				t.Fatal(err)
			}
			var response DevResponse
			if err := readMessage(conn, &response); err != nil {
				t.Fatal(err)
			}
			if response.OK || response.Code != "ERR_INVALID_TOKEN" || response.Error != "invalid IPC token" {
				t.Fatalf("rejection = %+v", response)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("unauthenticated request reached the development handler")
	}
	if _, err := client.DevCall(t.Context(), DevRequest{Method: "ps"}); err != nil || calls.Load() != 1 {
		t.Fatalf("valid DevCall = %v, calls = %d", err, calls.Load())
	}
}

func TestDevIPCUnixTokenLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses the existing IPC registration token")
	}
	srv, client := startDevTestServer(t, successfulDevHandler)
	path := devTokenPath(client.Endpoint)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0600 {
		t.Fatalf("token mode = %o", mode)
	}
	token, err := readDevToken(client.Endpoint)
	if err != nil || token != srv.devToken || token == "" {
		t.Fatal("published token does not match the session token")
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token remains after Close: %v", err)
	}
}

func TestDevCallMethods(t *testing.T) {
	srv, client := startDevTestServer(t, func(_ context.Context, req DevRequest) (DevResponse, DevStreamHandler) {
		if req.PluginID == "missing" {
			return DevResponse{Code: "ERR_PLUGIN_UNKNOWN", Error: "plugin not found", Hint: "Run beeplayer-plugin ps."}, nil
		}
		data, err := json.Marshal(req)
		if err != nil {
			return DevResponse{Error: err.Error()}, nil
		}
		return DevResponse{OK: true, Data: data}, nil
	})
	srv.SetDevAuthPolicy(DevAuthPolicy{DevModeEnabled: true})
	for _, tc := range []struct {
		method string
		params any
	}{
		{method: "ps"},
		{method: "logs", params: DevLogsParams{Level: "warn", Source: "webview", TraceID: "trace-1", Since: "5m"}},
		{method: "reload", params: DevReloadParams{Mode: "soft"}},
		{method: "eval", params: DevEvalParams{Expr: "1 + 1", Instance: "global"}},
		{method: "slots", params: DevSlotsParams{Window: "welcome"}},
		{method: "ui_inspect", params: DevUIInspectParams{SurfaceID: "welcome.page:discover", Tree: true, State: true}},
		{method: "dispatch", params: DevDispatchParams{SurfaceID: "welcome.page:discover", Action: "refresh", Payload: json.RawMessage(`{"limit":5}`)}},
		{method: "open", params: DevOpenParams{Target: "welcome:/anime/discover"}},
		{method: "screenshot", params: DevScreenshotParams{Window: "welcome", Out: ".tmp/discover.png"}},
		{method: "dev_status"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			req := DevRequest{Method: tc.method, PluginID: "example"}
			if tc.params != nil {
				req.Params = testDevJSON(t, tc.params)
			}
			response, err := client.DevCall(t.Context(), req)
			if err != nil || !response.OK || response.Stream {
				t.Fatalf("DevCall = %+v, %v", response, err)
			}
			var got DevRequest
			if err := json.Unmarshal(response.Data, &got); err != nil || !reflect.DeepEqual(got, req) {
				t.Fatalf("request roundtrip = %+v, %v, want %+v", got, err, req)
			}
		})
	}
	response, err := client.DevCall(t.Context(), DevRequest{Method: "logs", PluginID: "missing"})
	var devErr *DevError
	if !errors.As(err, &devErr) || response.OK || response.Code != "ERR_PLUGIN_UNKNOWN" ||
		response.Error != "plugin not found" || response.Hint != "Run beeplayer-plugin ps." ||
		!reflect.DeepEqual(response, devErr.Response) {
		t.Fatalf("DevCall rejection = %+v, %v", response, err)
	}
	err = client.DevStream(t.Context(), DevRequest{Method: "logs", PluginID: "missing"}, func(event DevEvent) error {
		t.Errorf("unexpected event on rejected stream: %+v", event)
		return nil
	})
	if !errors.As(err, &devErr) || !reflect.DeepEqual(response, devErr.Response) {
		t.Fatalf("DevStream rejection = %v", err)
	}
}

func TestDevAuthPolicy(t *testing.T) {
	srv, client := startDevTestServer(t, successfulDevHandler)
	policy := DevAuthPolicy{
		IsDevLinkedPlugin: func(id string) bool { return id == "linked" },
		AllowReadOnly:     func(req DevRequest) bool { return req.PluginID != "restricted" },
	}
	for _, method := range []string{"eval", "reload", "dispatch", "screenshot", "open"} {
		t.Run(method, func(t *testing.T) {
			srv.SetDevAuthPolicy(policy)
			req := DevRequest{Method: method, PluginID: "production"}
			if method == "screenshot" {
				req.Params = testDevJSON(t, DevScreenshotParams{Window: "welcome", Out: "output.png"})
			}
			response, err := client.DevCall(t.Context(), req)
			if err == nil || response.OK || response.Code != "ERR_PERMISSION_MISSING" || response.Hint == "" {
				t.Fatalf("production response = %+v, %v", response, err)
			}
			req.PluginID = "linked"
			if response, err := client.DevCall(t.Context(), req); err != nil || !response.OK {
				t.Fatalf("dev-linked response = %+v, %v", response, err)
			}
			srv.SetDevAuthPolicy(DevAuthPolicy{DevModeEnabled: true})
			req.PluginID = "production"
			if response, err := client.DevCall(t.Context(), req); err != nil || !response.OK {
				t.Fatalf("Developer Mode response = %+v, %v", response, err)
			}
		})
	}
	srv.SetDevAuthPolicy(DevAuthPolicy{})
	if response, err := client.DevCall(t.Context(), DevRequest{Method: "eval"}); err == nil || response.Code != "ERR_PERMISSION_MISSING" {
		t.Fatalf("default eval policy = %+v, %v", response, err)
	}
	srv.SetDevAuthPolicy(policy)
	for _, method := range []string{"ps", "slots", "logs", "ui_inspect", "dev_status"} {
		req := DevRequest{Method: method, PluginID: "restricted"}
		if response, err := client.DevCall(t.Context(), req); err == nil || response.Code != "ERR_PERMISSION_MISSING" {
			t.Fatalf("restricted %s = %+v, %v", method, response, err)
		}
		req.PluginID = "production"
		if response, err := client.DevCall(t.Context(), req); err != nil || !response.OK {
			t.Fatalf("read-only %s = %+v, %v", method, response, err)
		}
	}
}

func TestDevIPCRejectsInvalidRequests(t *testing.T) {
	seen := make(chan DevRequest, 4)
	srv, client := startDevTestServer(t, func(_ context.Context, req DevRequest) (DevResponse, DevStreamHandler) {
		seen <- req
		return DevResponse{OK: true}, nil
	})
	srv.SetDevAuthPolicy(DevAuthPolicy{DevModeEnabled: true})
	for _, params := range []json.RawMessage{nil, json.RawMessage(`{"out":"  "}`), json.RawMessage(`{"out":12}`)} {
		response, err := client.DevCall(t.Context(), DevRequest{Method: "screenshot", Params: params})
		if err == nil || response.OK || response.Code != "ERR_INVALID_REQUEST" || response.Hint == "" {
			t.Fatalf("screenshot params %s = %+v, %v", params, response, err)
		}
	}
	if response, err := client.DevCall(t.Context(), DevRequest{Method: "unknown"}); err == nil || response.Code != "ERR_UNKNOWN_METHOD" {
		t.Fatalf("unknown method = %+v, %v", response, err)
	}
	select {
	case req := <-seen:
		t.Fatalf("invalid request reached the handler: %+v", req)
	default:
	}
}

func TestDevIPCFrameLimits(t *testing.T) {
	overhead := len(testDevJSON(t, DevResponse{OK: true, Data: json.RawMessage(`""`)}))
	_, client := startDevTestServer(t, func(_ context.Context, req DevRequest) (DevResponse, DevStreamHandler) {
		size := maxDevMessage - overhead
		if req.PluginID == "oversized" {
			size++
		}
		return DevResponse{OK: true, Data: json.RawMessage(`"` + strings.Repeat("x", size) + `"`)}, nil
	})
	response, err := client.DevCall(t.Context(), DevRequest{Method: "ui_inspect"})
	if err != nil || !response.OK || len(response.Data) != maxDevMessage-overhead+2 {
		t.Fatalf("large UI response has %d bytes, OK = %v, err = %v", len(response.Data), response.OK, err)
	}
	response, err = client.DevCall(t.Context(), DevRequest{Method: "ui_inspect", PluginID: "oversized"})
	if err == nil || response.OK || response.Code != "ERR_FRAME_TOO_LARGE" {
		t.Fatalf("oversized response = %+v, %v", response, err)
	}
	if _, err := client.Open(t.Context(), OpenRequest{Files: []string{strings.Repeat("x", maxMessage)}}, nil); err == nil ||
		!strings.Contains(err.Error(), "IPC frame exceeds 1048576 bytes") {
		t.Fatalf("oversized legacy request = %v", err)
	}
}

func TestDevStreamLifecycle(t *testing.T) {
	producerFailure := errors.New("log subscription failed")
	callbackFailure := errors.New("consumer stopped")
	for _, tc := range []struct {
		name                  string
		err                   error
		end                   bool
		returnedProducerError bool
	}{
		{name: "producer EOF", end: true},
		{name: "producer error", err: producerFailure, end: true, returnedProducerError: true},
		{name: "cancel client", err: context.Canceled},
		{name: "close server"},
		{name: "callback error", err: callbackFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exited := make(chan struct{})
			srv, client := startDevTestServer(t, func(_ context.Context, req DevRequest) (DevResponse, DevStreamHandler) {
				if req.Method != "logs" || !req.Follow {
					return DevResponse{Error: "expected logs --follow"}, nil
				}
				return DevResponse{OK: true}, func(ctx context.Context, stream *DevStreamWriter) error {
					defer close(exited)
					for i := 1; i <= 2; i++ {
						if err := stream.Send(DevEvent{Type: "log", Data: fmt.Appendf(nil, `{"seq":%d}`, i)}); err != nil {
							return err
						}
					}
					if tc.returnedProducerError {
						return producerFailure
					}
					if tc.end {
						return nil
					}
					<-ctx.Done()
					return ctx.Err()
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var events []DevEvent
			err := client.DevStream(ctx, DevRequest{Method: "logs"}, func(event DevEvent) error {
				events = append(events, event)
				if len(events) == 2 {
					switch tc.name {
					case "cancel client":
						cancel()
					case "close server":
						return srv.Close()
					case "callback error":
						return callbackFailure
					}
				}
				return nil
			})
			if tc.returnedProducerError {
				if err == nil || err.Error() != tc.err.Error() {
					t.Fatalf("stream error = %v, want %v", err, tc.err)
				}
			} else if !errors.Is(err, tc.err) {
				t.Fatalf("stream error = %v, want %v", err, tc.err)
			}
			want := []DevEvent{
				{Type: "log", Data: json.RawMessage(`{"seq":1}`)},
				{Type: "log", Data: json.RawMessage(`{"seq":2}`)},
			}
			if tc.end {
				eof := DevEvent{EOF: true}
				if tc.returnedProducerError {
					eof.Error = producerFailure.Error()
				}
				want = append(want, eof)
			}
			if !reflect.DeepEqual(events, want) {
				t.Fatalf("events = %+v, want %+v", events, want)
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Fatal("stream producer did not stop")
			}
			waitForDevConnectionsToClose(t, srv)
		})
	}
}

func TestDevStreamRejectsTruncatedFrame(t *testing.T) {
	in := strings.NewReader("\x00\x00\x00\x01")
	err := readDevEvents(t.Context(), in, func(event DevEvent) error {
		t.Errorf("unexpected event: %+v", event)
		return nil
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated stream error = %v", err)
	}
}

func TestPluginMCPAuthPolicy(t *testing.T) {
	mcpPolicy := DevAuthPolicy{
		DevModeEnabled:   false,
		MCPServerEnabled: func() bool { return true },
	}
	for _, method := range []string{
		"plugin_store_list", "plugin_store_get", "plugin_install",
		"plugin_get", "plugin_enable", "plugin_disable", "plugin_activate", "plugin_uninstall",
		"plugin_settings_get", "plugin_settings_set",
		"plugin_commands", "plugin_command_run", "plugin_surface_action",
		"plugin_tools_list", "plugin_tool_call", "plugin_skills_list", "plugin_skill_read", "plugin_search",
		"plugin_sources", "plugin_source_add", "plugin_source_update", "plugin_source_delete",
		"catalog_list", "catalog_browse", "catalog_detail", "catalog_play",
		"plugin_themes_list", "plugin_theme_select", "plugin_slot_override",
		"plugin_windows_list", "plugin_window_control",
		"plugin_shaders_list", "plugin_shader_control",
		"plugin_providers_list", "plugin_scraper_search", "plugin_danmaku_query",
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
	} {
		if !IsDesktopMethod(method) {
			t.Errorf("expected IsDesktopMethod(%q) == true", method)
		}
		if res := mcpPolicy.authorize(DevRequest{Method: method, MCP: true}); !res.OK {
			t.Errorf("expected MCP authorization for %q, got %+v", method, res)
		}
	}
	for _, method := range []string{"plugin_load_dev", "plugin_unload_dev", "plugin_source_preview", "plugin_pack", "plugin_scaffold"} {
		if res := mcpPolicy.authorize(DevRequest{Method: method, MCP: true}); res.OK || res.Code != "ERR_PERMISSION_MISSING" {
			t.Errorf("expected dev-only rejection for %q without DevMode, got %+v", method, res)
		}
		devPolicy := DevAuthPolicy{DevModeEnabled: true, MCPServerEnabled: func() bool { return true }}
		if res := devPolicy.authorize(DevRequest{Method: method, MCP: true}); !res.OK {
			t.Errorf("expected dev-mode authorization for %q, got %+v", method, res)
		}
	}
}

func successfulDevHandler(context.Context, DevRequest) (DevResponse, DevStreamHandler) {
	return DevResponse{OK: true}, nil
}

func startDevTestServer(t *testing.T, handler DevHandler) (*Server, Client) {
	t.Helper()
	endpoint := testEndpoint(t)
	srv, err := Listen(endpoint, func(context.Context, OpenRequest, io.Reader) (Session, error) {
		return Session{ID: "legacy"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	if err := srv.SetDevHandler(handler); err != nil {
		t.Fatal(err)
	}
	return srv, Client{Endpoint: endpoint}
}

func testDevJSON(t *testing.T, data any) json.RawMessage {
	t.Helper()
	result, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func waitForDevConnectionsToClose(t *testing.T, srv *Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		srv.mu.Lock()
		active := len(srv.conns)
		srv.mu.Unlock()
		if active == 0 {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("%d Dev IPC connections never finished cleanup", active)
		}
	}
}
