package pluginui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

type mockNativeSurfaceHandle struct {
	mu        sync.Mutex
	page      *mygo.Page
	loadedURL string
	evals     []string
	destroyed bool
}

func (m *mockNativeSurfaceHandle) Page() *mygo.Page       { return m.page }
func (m *mockNativeSurfaceHandle) WebView() *mygo.WebView { return nil }
func (m *mockNativeSurfaceHandle) Eval(js string) {
	m.mu.Lock()
	m.evals = append(m.evals, js)
	m.mu.Unlock()
}
func (m *mockNativeSurfaceHandle) LoadURL(rawURL string) {
	m.mu.Lock()
	m.loadedURL = rawURL
	m.mu.Unlock()
}
func (m *mockNativeSurfaceHandle) Close() error {
	m.mu.Lock()
	m.destroyed = true
	m.mu.Unlock()
	return nil
}
func (m *mockNativeSurfaceHandle) IsDestroyed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.destroyed
}

func TestBuildCSPAndThemeTokensAndPreload(t *testing.T) {
	// Without network permission, allowedDomains must NOT leak into CSP.
	cspNoNet := BuildCSP([]string{"cdn.example.com", "evil.com; script-src *"}, false)
	if strings.Contains(cspNoNet, "cdn.example.com") {
		t.Fatalf("CSP leaked domain when networkGranted=false: %s", cspNoNet)
	}
	if !strings.Contains(cspNoNet, "script-src 'self'") {
		t.Fatalf("CSP missing script-src 'self': %s", cspNoNet)
	}

	// With network permission, sanitized domains appear ONLY in img-src, media-src, font-src.
	cspNet := BuildCSP([]string{"cdn.example.com", "*.bgm.tv", "bad;inject.com", "*"}, true)
	if !strings.Contains(cspNet, "img-src 'self' data: blob: https://cdn.example.com https://*.bgm.tv") {
		t.Fatalf("expected sanitized allowed domains in img-src, got: %s", cspNet)
	}
	if strings.Contains(cspNet, "bad;inject.com") {
		t.Fatalf("CSP failed to reject directive injection: %s", cspNet)
	}
	if !strings.Contains(cspNet, "script-src 'self';") {
		t.Fatalf("script-src must remain strictly 'self': %s", cspNet)
	}

	// CSS Design Tokens for Studio & Cinema.
	studioSnap := CSSDesignTokens(SurfaceStyleStudio, studio.DarkColors, theme.Dark, "zh-Hans")
	for _, key := range []string{
		"--bp-canvas", "--bp-sidebar-bg", "--bp-card-bg", "--bp-card-border",
		"--bp-hairline", "--bp-hover-bg", "--bp-muted-bg",
		"--bp-text-primary", "--bp-text-secondary", "--bp-text-muted",
		"--bp-brand", "--bp-positive", "--bp-warning", "--bp-danger", "--bp-radius",
	} {
		if studioSnap.Tokens[key] == "" {
			t.Errorf("missing CSS design token %s", key)
		}
	}
	if studioSnap.Theme != "dark" || studioSnap.Surface != "studio" || studioSnap.Locale != "zh-Hans" {
		t.Fatalf("unexpected Studio ThemeSnapshot metadata: %+v", studioSnap)
	}

	cinemaSnap := CSSDesignTokens(SurfaceStyleCinema, studio.DarkColors, theme.Dark, "en")
	if cinemaSnap.Surface != "cinema" || cinemaSnap.Tokens["--bp-brand"] != "#5393ff" {
		t.Fatalf("unexpected Cinema ThemeSnapshot: %+v", cinemaSnap)
	}

	// Unified preload exposes BOTH window.iina (with preferences) AND window.beeplayer + log batcher.
	preload := BuildPreloadScript(PreloadOptions{
		SurfaceID:             "welcome.page:discover",
		PluginID:              "io.test.anime",
		InitialTheme:          studioSnap,
		EnableIINAPreferences: true,
	})
	for _, needle := range []string{
		"window.iina",
		"iinaBridge.preferences",
		"window.beeplayer",
		"/.beeplayer-rpc",
		"/.beeplayer-log",
		"/.beeplayer-surface",
		"setAutoHeight",
		"setClickable",
		"setHitRegions",
		"unhandledrejection",
		"setTimeout(flushLogs, 50)",
	} {
		if !strings.Contains(preload, needle) {
			t.Errorf("preload script missing expected API/hook %q", needle)
		}
	}
}

func TestWebViewSurfaceProtocolSecurityAndEndpoints(t *testing.T) {
	pluginDir := t.TempDir()
	outsideDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(pluginDir, "index.html"), []byte(`<html><head></head><body>Hello Plugin</body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink escape attempt inside plugin directory.
	if err := os.Symlink(secretPath, filepath.Join(pluginDir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	var gotMsgName string
	var gotMsgData any
	var gotLogs []WebViewLogEntry
	var gotAutoHeight float32
	var gotNavRoute string
	closed := false

	host := NewWebViewSurfaceHost(SurfaceHostOptions{
		PluginID:       "io.test.web",
		SurfaceID:      "welcome.detail:card",
		RootDir:        pluginDir,
		VisualStyle:    SurfaceStyleStudio,
		Clickable:      false,
		NetworkGranted: true,
		AllowedDomains: []string{"api.bgm.tv"},
		InitialTheme:   CSSDesignTokens(SurfaceStyleStudio, studio.DarkColors, theme.Dark, "en"),
		OnMessage: func(name string, data any) {
			gotMsgName = name
			gotMsgData = data
		},
		OnInvoke: func(req WebViewRPCRequest) (any, error) {
			return map[string]any{"echo": req.Method, "trace": req.TraceID}, nil
		},
		OnWebViewLog: func(entry WebViewLogEntry) {
			gotLogs = append(gotLogs, entry)
		},
		OnAutoHeight: func(px float32) { gotAutoHeight = px },
		OnNavigate:   func(route string) { gotNavRoute = route },
		OnClose:      func() { closed = true },
	})
	defer host.Dispose()

	if err := host.LoadFile("index.html"); err != nil {
		t.Fatalf("LoadFile(index.html) failed: %v", err)
	}
	// Symlink escape must be rejected by os.OpenRoot.
	if err := host.LoadFile("escape.txt"); err == nil {
		t.Fatal("expected symlink escape to be rejected by os.OpenRoot")
	}

	// Same-origin navigation check.
	origin := host.Origin()
	if !IsAllowedNavigation("beeplayer-plugin://"+origin+"/index.html", origin) {
		t.Fatal("same-origin navigation should be allowed")
	}
	if IsAllowedNavigation("https://evil.example.com/", origin) {
		t.Fatal("external navigation must be blocked")
	}
	if IsAllowedNavigation("beeplayer-plugin://surface-999999/index.html", origin) {
		t.Fatal("cross-surface navigation must be blocked")
	}

	// CallerPage enforcement test.
	fakeOwner := new(mygo.Page)
	fakeIntruder := new(mygo.Page)
	host.mu.Lock()
	host.boundPage = fakeOwner
	host.callerPageFn = func(ctx context.Context) *mygo.Page {
		if p, ok := ctx.Value("page").(*mygo.Page); ok {
			return p
		}
		return nil
	}
	host.mu.Unlock()

	// Intruder CallerPage gets 404.
	reqBad := httptest.NewRequest(http.MethodGet, "/index.html", nil).WithContext(context.WithValue(context.Background(), "page", fakeIntruder))
	recBad := httptest.NewRecorder()
	host.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusNotFound {
		t.Fatalf("intruder CallerPage status = %d, want 404", recBad.Code)
	}

	// Owner CallerPage gets 200 with strict CSP header.
	ownerCtx := context.WithValue(context.Background(), "page", fakeOwner)
	reqOK := httptest.NewRequest(http.MethodGet, "/index.html", nil).WithContext(ownerCtx)
	recOK := httptest.NewRecorder()
	host.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK || !strings.Contains(recOK.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("owner asset fetch failed: status=%d csp=%q", recOK.Code, recOK.Header().Get("Content-Security-Policy"))
	}

	// Symlink escape via HTTP GET also returns 404.
	reqEsc := httptest.NewRequest(http.MethodGet, "/escape.txt", nil).WithContext(ownerCtx)
	recEsc := httptest.NewRecorder()
	host.ServeHTTP(recEsc, reqEsc)
	if recEsc.Code != http.StatusNotFound {
		t.Fatalf("symlink escape HTTP status = %d, want 404", recEsc.Code)
	}

	// POST /.beeplayer-message
	reqMsg := httptest.NewRequest(http.MethodPost, "/.beeplayer-message", bytes.NewBufferString(`{"name":"ping","data":{"n":7}}`)).WithContext(ownerCtx)
	recMsg := httptest.NewRecorder()
	host.ServeHTTP(recMsg, reqMsg)
	if recMsg.Code != http.StatusNoContent || gotMsgName != "ping" || gotMsgData == nil {
		t.Fatalf("message endpoint failed: code=%d name=%q data=%v", recMsg.Code, gotMsgName, gotMsgData)
	}

	// POST /.beeplayer-rpc
	reqRPC := httptest.NewRequest(http.MethodPost, "/.beeplayer-rpc", bytes.NewBufferString(`{"method":"getItem","params":{"id":1},"traceId":"tr_test_1"}`)).WithContext(ownerCtx)
	recRPC := httptest.NewRecorder()
	host.ServeHTTP(recRPC, reqRPC)
	if recRPC.Code != http.StatusOK {
		t.Fatalf("rpc endpoint status = %d, want 200", recRPC.Code)
	}
	var rpcResp map[string]any
	if err := json.Unmarshal(recRPC.Body.Bytes(), &rpcResp); err != nil || rpcResp["traceId"] != "tr_test_1" {
		t.Fatalf("unexpected rpc response: %s", recRPC.Body.String())
	}

	// POST /.beeplayer-log
	reqLog := httptest.NewRequest(http.MethodPost, "/.beeplayer-log", bytes.NewBufferString(`{"entries":[{"level":"error","source":"webview.error","message":"boom","line":42}]}`)).WithContext(ownerCtx)
	recLog := httptest.NewRecorder()
	host.ServeHTTP(recLog, reqLog)
	if recLog.Code != http.StatusNoContent || len(gotLogs) != 1 || gotLogs[0].Message != "boom" || gotLogs[0].PluginID != "io.test.web" {
		t.Fatalf("log endpoint failed: code=%d logs=%+v", recLog.Code, gotLogs)
	}

	// POST /.beeplayer-surface: autoHeight clamping [48, 2400], hitRegions, navigate, close.
	for _, body := range []string{
		`{"action":"setAutoHeight","payload":{"height":9999}}`,
		`{"action":"setHitRegions","payload":{"rects":[{"x":10,"y":20,"w":100,"h":40}]}}`,
		`{"action":"navigate","payload":{"route":"/anime/detail/42"}}`,
		`{"action":"close","payload":{}}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/.beeplayer-surface", bytes.NewBufferString(body)).WithContext(ownerCtx)
		rec := httptest.NewRecorder()
		host.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("surface control %s status = %d", body, rec.Code)
		}
	}
	if gotAutoHeight != MaxAutoHeight {
		t.Fatalf("autoHeight = %v, want clamped %v", gotAutoHeight, MaxAutoHeight)
	}
	if gotNavRoute != "/anime/detail/42" || !closed {
		t.Fatalf("surface navigate/close mismatch: route=%q closed=%v", gotNavRoute, closed)
	}

	// Hit-region evaluation (click-through outside hit rect, interactive inside).
	if !host.ContainsInteractivePoint(50, 35) {
		t.Fatal("point inside hit region should be interactive")
	}
	if host.ContainsInteractivePoint(5, 5) {
		t.Fatal("point outside hit region should pass through")
	}
}

func TestSurfacePoolLRUSuspensionAndIdleSweep(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	var suspendedIDs []string

	pool := NewSurfacePool(SurfacePoolConfig{
		MaxActive:   2,
		IdleTimeout: 60 * time.Second,
		Now:         func() time.Time { return now },
		MountFn: func(h *WebViewSurfaceHost) (NativeSurfaceHandle, error) {
			return &mockNativeSurfaceHandle{}, nil
		},
	})

	makeHost := func(id string, exempt bool) *WebViewSurfaceHost {
		h := NewWebViewSurfaceHost(SurfaceHostOptions{
			PluginID:          "io.test.pool",
			SurfaceID:         id,
			ExemptFromSuspend: exempt,
			InitialRoute:      "/route/" + id,
			OnWillSuspend: func(sid string) {
				suspendedIDs = append(suspendedIDs, sid)
			},
		})
		h.SetState("cursor", id+"-state")
		pool.Register(h)
		return h
	}

	h1 := makeHost("s1", false)
	h2 := makeHost("s2", false)
	h3 := makeHost("s3", false)
	hExempt := makeHost("overlay", true)
	defer pool.UnregisterPlugin("io.test.pool")

	// Lazy mount: 0 active before MarkVisible.
	if pool.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d before MarkVisible, want 0", pool.ActiveCount())
	}

	// Mount s1, hide it at t=0; mount s2, hide it at t=10s; mount s3 at t=20s -> should evict LRU s1!
	if err := pool.MarkVisible("io.test.pool", "s1"); err != nil {
		t.Fatal(err)
	}
	pool.MarkHidden("io.test.pool", "s1")

	now = now.Add(10 * time.Second)
	if err := pool.MarkVisible("io.test.pool", "s2"); err != nil {
		t.Fatal(err)
	}
	pool.MarkHidden("io.test.pool", "s2")

	now = now.Add(10 * time.Second)
	if err := pool.MarkVisible("io.test.pool", "s3"); err != nil {
		t.Fatal(err)
	}

	if pool.ActiveCount() != 2 {
		t.Fatalf("ActiveCount = %d after LRU eviction, want 2", pool.ActiveCount())
	}
	if !h1.State().Suspended || len(suspendedIDs) != 1 || suspendedIDs[0] != "s1" {
		t.Fatalf("expected LRU s1 to suspend, state=%+v suspendedIDs=%v", h1.State(), suspendedIDs)
	}
	// Retained route & state preserved while suspended.
	if h1.State().Route != "/route/s1" || h1.StateSnapshot()["cursor"] != "s1-state" {
		t.Fatalf("suspended surface lost retained metadata: state=%+v data=%+v", h1.State(), h1.StateSnapshot())
	}

	// Restoring s1 increments RestoreCount and evicts s2.
	now = now.Add(5 * time.Second)
	if err := pool.MarkVisible("io.test.pool", "s1"); err != nil {
		t.Fatal(err)
	}
	if h1.State().Suspended || h1.State().RestoreCount != 1 {
		t.Fatalf("expected s1 restored with RestoreCount=1, got %+v", h1.State())
	}
	if !h2.State().Suspended {
		t.Fatalf("expected s2 evicted when s1 restored, got %+v", h2.State())
	}

	// Mount exempt overlay, hide everything, advance clock past IdleTimeout -> s1 & s3 suspend, overlay stays mounted.
	if err := pool.MarkVisible("io.test.pool", "overlay"); err != nil {
		t.Fatal(err)
	}
	pool.MarkHidden("io.test.pool", "s1")
	pool.MarkHidden("io.test.pool", "s3")
	pool.MarkHidden("io.test.pool", "overlay")

	now = now.Add(90 * time.Second)
	swept := pool.SweepIdle()
	if swept != 2 {
		t.Fatalf("SweepIdle suspended %d surfaces, want 2 (s1, s3)", swept)
	}
	if !hExempt.State().Mounted || hExempt.State().Suspended {
		t.Fatalf("exempt overlay should never be suspended, got %+v", hExempt.State())
	}
	if !h3.State().Suspended {
		t.Fatalf("s3 should be suspended after idle TTL, got %+v", h3.State())
	}

	// UnregisterPlugin cleans up everything.
	pool.UnregisterPlugin("io.test.pool")
	if len(pool.Snapshot()) != 0 {
		t.Fatalf("expected 0 surfaces after UnregisterPlugin, got %d", len(pool.Snapshot()))
	}
}
