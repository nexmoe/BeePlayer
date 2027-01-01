package plugin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const privateHTTPPath = "/private-playlist?token=secret123&key=abc"
const networkDiagID = "test.http-diag"

func newNetworkDiagInstance(t *testing.T) (*PluginInstance, string) {
	t.Helper()
	dir := t.TempDir()
	i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Diag: NewDiagLog(dir), Manifest: Manifest{
		Identifier: networkDiagID, BeePlayerAPIVersion: BeePlayerAPIVersionV2,
		Permissions: []string{PermissionNetwork}, AllowedDomains: []string{"127.0.0.1", "catalog.example"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i.Close() })
	return i, filepath.Join(dir, networkDiagID+".jsonl")
}

func assertNetworkDiag(t *testing.T, i *PluginInstance, file string, expected map[string]any, suffix string) DiagRecord {
	t.Helper()
	records := i.QueryDiag(DiagFilter{Source: "network", Contains: "GET "})
	if len(records) != 1 {
		t.Fatalf("network records: %+v", records)
	}
	row := records[0]
	for key, value := range expected {
		if row.Fields[key] != value {
			t.Errorf("field %s = %v, want %v (record: %+v)", key, row.Fields[key], value, row)
		}
	}
	if !strings.HasPrefix(row.Msg, "GET "+row.Fields["host"].(string)+" · ") || !strings.HasSuffix(row.Msg, suffix) {
		t.Errorf("unexpected message: %s", row.Msg)
	}
	jsonl, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"/private-playlist", "token=", "secret123", "key=abc", "proxyuser", "proxypass", "cookievalue", "server-secret"} {
		for _, output := range []string{row.Msg, fmt.Sprint(row.Fields), string(jsonl)} {
			if strings.Contains(output, value) {
				t.Errorf("private value %q in diagnostics: %s", value, output)
			}
		}
	}
	return row
}

func TestPluginHTTPDiagnostics(t *testing.T) {
	t.Run("TLS stall reports the connected IP and timeout before TLS finishes", func(t *testing.T) {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		release := make(chan struct{})
		defer close(release)
		go func() {
			if conn, err := listener.Accept(); err == nil {
				defer conn.Close()
				<-release
			}
		}()
		i, file := newNetworkDiagInstance(t)
		_, err = i.httpRequest("GET", "https://"+listener.Addr().String()+privateHTTPPath, map[string]any{
			"timeoutMs": int64(250), "headers": map[string]any{"Cookie": "session=cookievalue"},
		})
		if err == nil {
			t.Fatal("expected timeout")
		}
		row := assertNetworkDiag(t, i, file, map[string]any{
			"status": float64(0), "stage": "tls", "timeoutMs": float64(250), "proxyMode": "direct",
			"remoteIp": "127.0.0.1", "ipFamily": "ipv4", "errorKind": "timeout", "error": "TLS handshake timed out",
		}, "· 0 (timeout at tls)")
		for _, name := range []string{"connectMs", "tlsMs"} {
			if ms, ok := row.Fields[name].(float64); !ok || ms <= 0 {
				t.Errorf("missing %s: %+v", name, row.Fields)
			}
		}
		if _, ok := row.Fields["ttfbMs"]; ok {
			t.Error("unexpected first byte on stalled connection")
		}
	})

	t.Run("HTTP status uses a standard reason instead of the server's phrase", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			fmt.Fprint(buf, "HTTP/1.1 401 server-secret /private-playlist?token=secret123&key=abc\r\nContent-Length: 0\r\n\r\n")
			buf.Flush()
		}))
		defer server.Close()
		i, file := newNetworkDiagInstance(t)
		if _, err := i.httpRequest("GET", server.URL+privateHTTPPath, nil); err == nil {
			t.Fatal("expected status error")
		}
		row := assertNetworkDiag(t, i, file, map[string]any{
			"status": float64(401), "stage": "headers", "timeoutMs": float64(30000),
			"errorKind": "http_status", "error": "HTTP 401 Unauthorized",
		}, "· 401 (HTTP 401 Unauthorized)")
		if ms, ok := row.Fields["ttfbMs"].(float64); !ok || ms <= 0 {
			t.Errorf("missing ttfbMs: %+v", row.Fields)
		}
	})

	t.Run("proxy routing includes only the proxy origin", func(t *testing.T) {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if user, pass, ok := r.BasicAuth(); ok || user != "" || pass != "" {
				t.Error("received origin authentication")
			}
			if !strings.HasPrefix(r.Header.Get("Proxy-Authorization"), "Basic ") {
				t.Error("proxy credentials did not reach the configured proxy")
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer proxy.Close()
		t.Cleanup(netutil.BindProxyPreference(func() string {
			return strings.Replace(proxy.URL, "://", "://proxyuser:proxypass@", 1) + "/"
		}))
		i, file := newNetworkDiagInstance(t)
		if _, err := i.httpRequest("GET", "http://catalog.example"+privateHTTPPath, nil); err != nil {
			t.Fatal(err)
		}
		row := assertNetworkDiag(t, i, file, map[string]any{
			"status": float64(204), "stage": "done", "proxyMode": "preference",
			"proxy": proxy.URL, "remoteIp": "127.0.0.1", "ipFamily": "ipv4",
		}, "· 204")
		if row.Fields["errorKind"] != nil {
			t.Errorf("unexpected error classification: %+v", row.Fields)
		}
	})

	t.Run("body failure records the HTTP status and body phase", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "200")
			fmt.Fprint(w, "short")
		}))
		defer server.Close()
		i, file := newNetworkDiagInstance(t)
		if _, err := i.httpRequest("GET", server.URL+privateHTTPPath, nil); err == nil {
			t.Fatal("expected body error")
		}
		assertNetworkDiag(t, i, file, map[string]any{
			"status": float64(200), "bytes": float64(5), "stage": "body", "errorKind": "read",
			"error": "response body ended early",
		}, "· 200 (read at body)")
	})
}

func TestHTTPDiagnosticFakeIPBeforeTLS(t *testing.T) {
	for _, test := range []struct{ ip, family string }{{"2001:2::2b", "ipv6"}, {"198.18.0.1", "ipv4"}} {
		t.Run(test.family, func(t *testing.T) {
			d := httpDiagnostic{route: netutil.Route{ProxyMode: "direct"}}
			hooks := httptrace.ContextClientTrace(d.withContext(t.Context()))
			hooks.GetConn("catalog.example:443")
			hooks.DNSStart(httptrace.DNSStartInfo{Host: "catalog.example"})
			hooks.DNSDone(httptrace.DNSDoneInfo{Addrs: []net.IPAddr{{IP: net.ParseIP(test.ip)}}})
			addr := net.JoinHostPort(test.ip, "443")
			hooks.ConnectStart("tcp", addr)
			hooks.ConnectDone("tcp", addr, nil)
			hooks.TLSHandshakeStart()
			fields := map[string]any{}
			d.record(fields, "", 0, context.DeadlineExceeded)
			if fields["remoteIp"] != test.ip || fields["ipFamily"] != test.family || fields["stage"] != "tls" {
				t.Errorf("fake IP was lost before TLS: %+v", fields)
			}
		})
	}
}
