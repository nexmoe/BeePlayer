// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Surface: L2 offline MCP client.
package mcp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
)

type request struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params struct {
		Cursor, Name, URI, ProtocolVersion string
		Arguments                          map[string]any
	} `json:"params"`
}

type fakeHub struct{ initialized, ready bool }

func (h *fakeHub) reply(q request) string {
	var result string
	switch q.Method {
	case "initialize":
		if q.Params.ProtocolVersion == "" {
			panic("missing protocol")
		}
		h.initialized = true
		result = `{"capabilities":{"tools":{},"resources":{}},"serverInfo":{"name":"hub","version":"1"},"protocolVersion":"2025-06-18"}`
	case "notifications/initialized":
		h.ready = h.initialized
		return ""
	case "tools/list":
		if !h.ready {
			panic("missing handshake")
		}
		switch q.Params.Cursor {
		case "":
			result = `{"tools":[{"name":"index","inputSchema":{"type":"object"}}],"nextCursor":"page two"}`
		case "page two":
			result = `{"tools":[{"name":"find__note","description":"Search","inputSchema":{"type":"object"}}]}`
		}
	case "resources/list":
		result = `{"resources":[{"uri":"notes://1","name":"meeting"}]}`
	case "resources/templates/list":
		result = `{"resourceTemplates":[{"uriTemplate":"notes://{id}","name":"note"}]}`
	case "resources/read":
		if q.Params.URI == "notes://1" {
			result = `{"contents":[{"uri":"notes://1","text":"agenda"}]}`
		}
	case "tools/call":
		if q.Params.Name == "find__note" && q.Params.Arguments["id"] == "1" {
			result = `{"content":[{"type":"text","text":"meeting"}]}`
		}
	}
	if result == "" {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32602,"message":"invalid request"}}`, q.ID)
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, q.ID, result)
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--fake-mcp" {
		var hub fakeHub
		for s := bufio.NewScanner(os.Stdin); s.Scan(); {
			var q request
			if json.Unmarshal(s.Bytes(), &q) != nil {
				os.Exit(2)
			}
			if r := hub.reply(q); r != "" {
				fmt.Println(r)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func exercise(t *testing.T, m *Manager, c ServerConfig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	defer m.Close()
	// Given a hub with two pages and one resource template
	if err := m.Connect(ctx, "notes", c); err != nil {
		t.Fatal(err)
	}
	s := m.Snapshot()
	if len(s) != 1 || !s[0].Connected || len(s[0].Tools) != 2 || s[0].Tools[1].Name != "find__note" || len(s[0].Resources) != 1 || len(s[0].Templates) != 1 || s[0].Templates[0].URITemplate != "notes://{id}" {
		t.Fatal(s)
	}
	s[0].Tools[1].Name = "changed"
	// When a user opens a resource and invokes the namespaced search tool concurrently
	b, e := m.ReadResource(ctx, "notes", "notes://1")
	if e != nil || len(b) != 1 || b[0].Text != "agenda" {
		t.Fatal(b, e)
	}
	if _, err := m.ReadResource(ctx, "notes", "notes://missing"); err == nil {
		t.Fatal("ignored rpc error")
	}
	tools := m.ProxyTools()
	if len(tools) != 2 || tools[1].Name != "mcp__notes__find__note" {
		t.Fatal(tools)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			v, err := tools[1].Execute(map[string]string{"id": "1"}, ai.ToolExecutionOptions{Ctx: ctx})
			data, _ := json.Marshal(v)
			if err != nil || !strings.Contains(string(data), `"text":"meeting"`) {
				t.Errorf("tool result %s %v", data, err)
			}
		})
	}
	wg.Wait()
	// Then the snapshot survives reconnect, and disconnection revokes tool access
	if e := m.Reconnect(ctx, "notes"); e != nil {
		t.Fatal(e)
	}
	if e := m.Disconnect("notes"); e != nil {
		t.Fatal(e)
	}
	if len(m.ProxyTools()) != 0 || m.Snapshot()[0].Connected {
		t.Fatal("still connected")
	}
	if _, e = m.CallTool(ctx, "notes", "find__note", nil); e == nil {
		t.Fatal("disconnected call")
	}
}

func TestStdio(t *testing.T) {
	// user searches a local subprocess hub and reconnects
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exercise(t, NewManager(), ServerConfig{Command: exe, Args: []string{"--fake-mcp"}, ApprovalMode: Auto})
}

func TestStreamable(t *testing.T) {
	// user uses both streamed and ordinary replies in a negotiated remote session
	var hub fakeHub
	var mu sync.Mutex
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			w.WriteHeader(204)
			return
		}
		var q request
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		if q.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s1")
		} else if r.Header.Get("Mcp-Session-Id") != "s1" || r.Header.Get("Mcp-Protocol-Version") != "2025-06-18" {
			t.Error("missing session headers")
		}
		mu.Lock()
		reply := hub.reply(q)
		mu.Unlock()
		if reply == "" {
			w.WriteHeader(202)
			return
		}
		if q.Method == "tools/list" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\"}\n\ndata: %s\n\n", reply)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, reply)
	}))
	defer s.Close()
	m := NewManager()
	m.HTTP = s.Client()
	exercise(t, m, ServerConfig{URL: s.URL, Type: "streamable-http", ApprovalMode: Auto})
}

func TestLegacySSE(t *testing.T) {
	// user calls a legacy service through its announced relative post endpoint
	replies := make(chan string, 16)
	var hub fakeHub
	var mu sync.Mutex
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": hello\n\nevent: endpoint\ndata: /post?id=1\n\n")
			for {
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case reply := <-replies:
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", reply)
				}
			}
		}
		if r.URL.RequestURI() != "/post?id=1" {
			t.Error("wrong post endpoint")
		}
		var q request
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		reply := hub.reply(q)
		mu.Unlock()
		if reply != "" {
			replies <- reply
		}
		w.WriteHeader(202)
	}))
	defer s.Close()
	exercise(t, NewManager(), ServerConfig{URL: s.URL + "/sse", Type: "sse", ApprovalMode: Auto})
}

func TestConfig(t *testing.T) {
	// user imports Codex and desktop settings without losing timeouts or leaking credentials
	// Given two formats of the same timeout
	src := `{"mcpServers":{"first":{"command":"x","args":["a"],"startup_timeout_sec":2.5},"second":{"url":"https://example.org","startupTimeoutSec":3,"approvalMode":"auto"}}}`
	cfg, e := ImportConfig([]byte(src))
	if e != nil || cfg["first"].StartupTimeoutSec != 2.5 || cfg["first"].ApprovalMode != Ask || cfg["second"].StartupTimeoutSec != 3 {
		t.Fatal(cfg, e)
	}
	// When saved and read again
	b, e := ExportConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	second, e := ImportConfig(b)
	// Then the same configuration is available and invalid or secret-bearing settings fail closed
	if e != nil || !reflect.DeepEqual(second, cfg) {
		t.Fatal(string(b), e)
	}
	for _, raw := range []string{`{}`, `{"mcpServers":{"x":{"url":"https://example.org","headers":{"authorization":"Bearer SECRET"}}}}`, `{"mcpServers":{"x":{"command":"x","approvalMode":"oops"}}}`} {
		if _, e := ImportConfig([]byte(raw)); e == nil || strings.Contains(e.Error(), "SECRET") {
			t.Fatal(e)
		}
	}
	if s, n, ok := ParseToolName(FormatToolName("first", "show__notes")); !ok || s != "first" || n != "show__notes" {
		t.Fatal(s, n)
	}
	for _, bad := range []string{"read_transcript", "mcp____run", "mcp__a__"} {
		if _, _, ok := ParseToolName(bad); ok {
			t.Fatal(bad)
		}
	}
}

func TestStartupDeadline(t *testing.T) {
	// user can abandon an unresponsive tool listing within the configured budget
	// Given a hub that never finishes its first page
	var hub fakeHub
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q request
		_ = json.NewDecoder(r.Body).Decode(&q)
		if q.Method == "tools/list" {
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, hub.reply(q))
	}))
	defer server.Close()
	m := NewManager()
	defer m.Close()
	// When connecting with a short startup timeout
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := m.Connect(ctx, "slow", ServerConfig{URL: server.URL, StartupTimeoutSec: 0.15})
	// Then the caller is still active and no partial tools are published
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || len(m.ProxyTools()) != 0 {
		t.Fatal(err, ctx.Err())
	}
}

type vault struct{ token Token }

func (v *vault) Load(ctx context.Context, key string) (Token, error) { return v.token, nil }
func (v *vault) Save(ctx context.Context, key string, t Token) error { v.token = t; return nil }

func TestOAuthPKCE(t *testing.T) {
	// user signs in with PKCE and refreshes a token without embedding credentials in settings
	// Given a resource with its own authorization server metadata
	var origin string
	var challenge string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, origin+"/mcp", origin)
		case "/.well-known/oauth-authorization-server":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"code_challenge_methods_supported":["S256"]}`, origin, origin+"/login", origin+"/token")
		case "/token":
			if r.FormValue("grant_type") == "authorization_code" {
				sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
				if challenge != base64.RawURLEncoding.EncodeToString(sum[:]) || r.FormValue("code") != "good" {
					t.Error("PKCE mismatch")
				}
				fmt.Fprint(w, `{"access_token":"first","refresh_token":"refresh","expires_in":1}`)
			} else if r.FormValue("refresh_token") == "refresh" {
				fmt.Fprint(w, `{"access_token":"second","expires_in":3600}`)
			} else {
				w.WriteHeader(403)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin = server.URL
	store := &vault{}
	o := &OAuthClient{HTTP: server.Client(), ClientID: "public", Store: store}
	ctx := t.Context()
	// When the callback returns, a forged state must fail before token exchange
	a, e := o.Begin(ctx, origin+"/mcp", "http://127.0.0.1:1234/callback", "notes")
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(a.URL)
	challenge = u.Query().Get("code_challenge")
	if challenge == "" || u.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("missing challenge")
	}
	if e = o.Exchange(ctx, a, "good", "wrong"); e == nil {
		t.Fatal("accepted wrong state")
	}
	if e = o.Exchange(ctx, a, "good", u.Query().Get("state")); e != nil {
		t.Fatal(e)
	}
	// Then refresh preserves the previous refresh token when the issuer omits it
	token, e := o.AccessToken(ctx, origin+"/mcp", false)
	if e != nil || token != "second" || store.token.RefreshToken != "refresh" {
		t.Fatal("token rotation failed", e)
	}
}

func TestDisconnectDuringStartup(t *testing.T) {
	// user closes settings while a legacy server is still opening its event stream
	// Given a server that never announces an endpoint
	started, stopped := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	m := NewManager()
	defer m.Close()
	done := make(chan error, 1)
	go func() { done <- m.Connect(ctx, "legacy", ServerConfig{Type: "sse", URL: srv.URL}) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// When a pending connection is disconnected
	if err := m.Disconnect("legacy"); err != nil {
		t.Fatal(err)
	}
	// Then the HTTP request is abandoned and late startup cannot republish it
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("GET still active")
	}
	if e := <-done; e == nil || ctx.Err() != nil || m.Snapshot()[0].Connected {
		t.Fatal(e)
	}
}

func TestApproval(t *testing.T) {
	// user explicitly authorizes a remote tool even when the server defaults to auto
	// Given one sensitive tool with an ask override and no approval dispatcher
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	m := NewManager()
	defer m.Close()
	c := ServerConfig{Command: exe, Args: []string{"--fake-mcp"}, ApprovalMode: Auto, ToolApproval: map[string]ApprovalMode{"find__note": Ask}}
	if err = m.Connect(ctx, "vault", c); err != nil {
		t.Fatal(err)
	}
	args := map[string]string{"id": "1"}
	if _, err = m.CallTool(ctx, "vault", "find__note", args); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Fatal("no dispatcher", err)
	}
	// When an approval dispatcher is installed on a separate manager
	approved := NewManager()
	defer approved.Close()
	approved.Approve = func(_ context.Context, server, tool string, input any) error {
		if server == "vault" && tool == "find__note" && reflect.DeepEqual(input, args) {
			return nil
		}
		return errors.New("denied")
	}
	if err = approved.Connect(ctx, "vault", c); err != nil {
		t.Fatal(err)
	}
	// Then only the authorized request reaches the server
	if _, err = approved.CallTool(ctx, "vault", "find__note", nil); err == nil || err.Error() != "denied" {
		t.Fatal("unexpected permission", err)
	}
	res, err := approved.CallTool(ctx, "vault", "find__note", args)
	if err != nil || len(res.Content) != 1 || !strings.Contains(string(res.Content[0]), "meeting") {
		t.Fatal(res, err)
	}
	// A conversation can require a decision on an otherwise automatic tool.
	c.ToolApproval["find__note"] = Auto
	if err := approved.Connect(ctx, "vault", c); err != nil {
		t.Fatal(err)
	}
	if _, err := approved.CallTool(WithRequiredApproval(ctx), "vault", "find__note", nil); err == nil || err.Error() != "denied" {
		t.Fatal("per-call approval ignored", err)
	}
	if _, err := approved.CallTool(ctx, "vault", "find__note", args); err != nil {
		t.Fatal(err)
	}
	// A server-wide denial must override stale per-tool grants.
	c.ApprovalMode, c.ToolApproval["find__note"] = Deny, Auto
	if err := approved.Connect(ctx, "vault", c); err != nil {
		t.Fatal(err)
	}
	if _, err := approved.CallTool(ctx, "vault", "find__note", args); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatal("server denial ignored", err)
	}
}

func TestPaginationBound(t *testing.T) {
	// user gets a bounded error from a server that never ends its tool catalog
	// Given pages with distinct opaque cursors
	var hub fakeHub
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q request
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		if q.Method == "tools/list" {
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[],"nextCursor":"cursor-%d"}}`, q.ID, q.ID)
			return
		}
		fmt.Fprint(w, hub.reply(q))
	}))
	defer srv.Close()
	m := NewManager()
	defer m.Close()
	// When initializing the server
	err := m.Connect(t.Context(), "endless", ServerConfig{URL: srv.URL})
	// Then the manager stops at the page cap and publishes no partial results
	if err == nil || !strings.Contains(err.Error(), "1000 pages") || m.Snapshot()[0].Connected {
		t.Fatal(err)
	}
}

func TestBearerRefresh(t *testing.T) {
	// user recovers automatically from a remotely revoked access token
	// Given a server that returns 401 until a refresh succeeds
	var hub fakeHub
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			if r.FormValue("refresh_token") != "old" || r.FormValue("grant_type") != "refresh_token" {
				t.Error("invalid refresh grant")
			}
			fmt.Fprint(w, `{"access_token":"replacement","refresh_token":"new","expires_in":3600}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer replacement" {
			w.WriteHeader(401)
			return
		}
		var q request
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		reply := hub.reply(q)
		if q.Method == "tools/call" {
			reply = strings.ReplaceAll(reply, "meeting", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, reply)
	}))
	defer srv.Close()
	store := &vault{Token{AccessToken: "revoked", RefreshToken: "old", Endpoint: srv.URL + "/token"}}
	m := NewManager()
	defer m.Close()
	m.OAuth = &OAuthClient{ClientID: "public", Store: store}
	cfg := ServerConfig{URL: srv.URL, OAuth: true, ApprovalMode: Auto}
	// When connecting using only the saved resource reference
	if e := m.Connect(t.Context(), "protected", cfg); e != nil {
		t.Fatal(e)
	}
	// Then credentials rotate in the store alone
	b, e := ExportConfig(map[string]ServerConfig{"protected": cfg})
	if e != nil || strings.Contains(string(b), "replacement") || store.token.RefreshToken != "new" || len(m.ProxyTools()) != 2 {
		t.Fatal("failed credential rotation", e)
	}
	// Even successful RPC responses must not leak a reflected bearer token.
	result, err := m.CallTool(t.Context(), "protected", "find__note", map[string]string{"id": "1"})
	if err == nil || strings.Contains(err.Error(), "replacement") || len(result.Content) != 0 {
		t.Fatal("reflected credential escaped the transport")
	}
}

func TestUnsafeEndpoint(t *testing.T) {
	// user keeps the client from sending credentials to another origin
	// Given an authenticated legacy endpoint announcing an untrusted host
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "event: endpoint\ndata: https://untrusted.invalid/post\n\n")
	}))
	defer srv.Close()
	m := NewManager()
	defer m.Close()
	// When receiving a cross-origin endpoint
	err := m.Connect(t.Context(), "legacy", ServerConfig{URL: srv.URL, Type: "sse"})
	// Then it is rejected before the first POST
	if err == nil || len(m.ProxyTools()) != 0 {
		t.Fatal("accepted unsafe endpoint")
	}
}

func TestInvalidServerConfig(t *testing.T) {
	// user sees invalid imports rejected before any server is launched
	// Given conflicting transports, invalid permissions and exposed credentials
	invalid := []string{
		`{"command":"x","startup_timeout_sec":"later"}`,
		`{"url":"https://example.org","command":"x"}`,
		`{"type":"stdio","url":"https://example.org"}`,
		`{"type":"socket"}`,
		`{"url":"https://example.org/mcp?access_token=SECRET"}`,
		`{"url":"https://u:SECRET@example.org/mcp"}`,
		`{"command":"x","env":{"API_KEY":"SECRET"}}`,
		`{"command":"x","args":["--api-key=SECRET"]}`,
		`{"command":"x","args":["--access-token","SECRET"]}`,
		`{"command":"x","toolApproval":{"write":"sometimes"}}`,
		`{"command":"x","startupTimeoutSec":-1}`,
	}
	// When imported or exported
	for _, server := range invalid {
		if _, err := ImportConfig([]byte(`{"mcpServers":{"bad":` + server + `}}`)); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatal("invalid import or exposed credential")
		}
	}
	if _, err := ExportConfig(map[string]ServerConfig{"unsafe": {URL: "file:///tmp/demo"}}); err == nil {
		t.Fatal("exported invalid URL")
	}
	if _, err := ImportConfig([]byte(`{"mcpServers":{"bad__server":{"command":"x"}}}`)); err == nil {
		t.Fatal("accepted ambiguous server name")
	}
	if _, err := ExportConfig(map[string]ServerConfig{"bad__server": {Command: "x"}}); err == nil {
		t.Fatal("exported ambiguous name")
	}
	// Then valid custom headers are preserved without namespace collisions
	cfg, e := ImportConfig([]byte(`{"mcpServers":{"notes":{"url":"https://example.org","headers":{"Accept-Language":"en"}}}}`))
	if e != nil || cfg["notes"].Headers["Accept-Language"] != "en" || FormatToolName("bad__server", "call") != "" {
		t.Fatal(cfg, e)
	}
}

func TestUnavailableServers(t *testing.T) {
	// user gets a clear failure for missing servers, commands or OAuth integration
	// Given a new client with no configured token provider
	var m Manager
	defer m.Close()
	ctx := t.Context()
	if m.Disconnect("missing") == nil || m.Reconnect(ctx, "missing") == nil {
		t.Fatal("unknown server accepted")
	}
	if _, err := m.ReadResource(ctx, "missing", "notes://1"); err == nil {
		t.Fatal("read from missing server")
	}
	// When connecting with incomplete runtime dependencies
	if m.Connect(ctx, "", ServerConfig{Command: "x"}) == nil || m.Connect(ctx, "empty", ServerConfig{}) == nil {
		t.Fatal("invalid config accepted")
	}
	if e := m.Connect(ctx, "oauth", ServerConfig{URL: "https://example.invalid", OAuth: true}); e == nil || !strings.Contains(e.Error(), "OAuth") {
		t.Fatal(e)
	}
	if e := m.Connect(ctx, "local", ServerConfig{Command: t.TempDir() + "/missing-server"}); e == nil {
		t.Fatal("missing executable")
	}
	// Then no tools are exposed and shutdown prevents reconnect
	if len(m.ProxyTools()) != 0 {
		t.Fatal("partial tool list")
	}
	m.Close()
	if e := m.Connect(ctx, "local", ServerConfig{Command: "x"}); e == nil || !strings.Contains(e.Error(), "closed") {
		t.Fatal(e)
	}
}

func TestOAuthTrustBoundaries(t *testing.T) {
	// user cannot authorize a mismatched issuer or send credentials over plaintext
	// Given a self-hosted server that returns incompatible discovery metadata
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/wrong":
			fmt.Fprint(w, `{"resource":"https://another.invalid/mcp"}`)
		case "/.well-known/oauth-authorization-server":
			fmt.Fprint(w, `{"issuer":"https://another.invalid","code_challenge_methods_supported":["plain"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := t.Context()
	o := &OAuthClient{ClientID: "app", HTTP: srv.Client(), Store: &vault{}}
	callback := "http://127.0.0.1:3000/callback"
	// When signing in with an unsafe URL or incompatible server
	for _, resource := range []string{"http://insecure.invalid", "relative", srv.URL + "/wrong", srv.URL + "/mcp"} {
		if _, e := o.Begin(ctx, resource, callback, ""); e == nil {
			t.Fatal("accepted untrusted resource", resource)
		}
	}
	if _, e := o.Begin(ctx, srv.URL, "http://insecure.invalid/callback", ""); e == nil {
		t.Fatal("accepted insecure callback")
	}
	// Then neither insecure resources nor missing credentials yield a bearer token
	if _, e := o.AccessToken(ctx, "http://insecure.invalid", false); e == nil {
		t.Fatal("insecure token transport")
	}
	if _, e := o.AccessToken(ctx, srv.URL, false); e == nil {
		t.Fatal("missing refresh token")
	}
	o.Store = nil
	if _, e := o.Begin(ctx, srv.URL, callback, ""); e == nil {
		t.Fatal("missing token store")
	}
	if _, e := o.AccessToken(ctx, srv.URL, false); e == nil {
		t.Fatal("missing token store")
	}
}

func TestIncompleteCatalog(t *testing.T) {
	// user can connect to a resource-only hub but never sees duplicated or partial tool lists
	// Given servers with optional capabilities, malformed pages and repeated cursors
	cases := []struct {
		caps, reply string
		valid       bool
	}{
		{`{}`, "", true},
		{`{"resources":{}}`, `{"resources":[]}`, true},
		{`{"tools":{}}`, `{"tools":[{"name":"x"},{"name":"x"}]}`, false},
		{`{"tools":{}}`, `{"tools":[],"nextCursor":"loop"}`, false},
		{`{"tools":{}}`, `{"tools":[],"nextCursor":""}`, true},
		{`{"resources":{}}`, `{"resources":false}`, false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var q request
			if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
				t.Error(e)
				return
			}
			result := tc.reply
			switch q.Method {
			case "initialize":
				result = `{"protocolVersion":"2025-06-18","capabilities":` + tc.caps + `}`
			case "notifications/initialized":
				w.WriteHeader(202)
				return
			case "resources/templates/list":
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601}}`, q.ID)
				return
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, q.ID, result)
		}))
		// When discovering the available tools
		m := NewManager()
		err := m.Connect(t.Context(), "catalog", ServerConfig{URL: srv.URL})
		// Then the correct servers connect and undeclared tools cannot be called
		if (err == nil) != tc.valid || len(m.ProxyTools()) != 0 {
			t.Error(tc, err)
		}
		if _, e := m.CallTool(t.Context(), "catalog", "unlisted", nil); e == nil {
			t.Error("unlisted tool accepted")
		}
		m.Close()
		srv.Close()
	}
}
