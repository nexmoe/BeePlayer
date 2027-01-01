package netutil

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestDirectIPv4Fallback(t *testing.T) {
	t.Run("user loads a direct resource when IPv6 resets", func(t *testing.T) {
		// Given a dual-stack local host that serves HTTP on IPv4 and resets IPv6 connections.
		ipv4, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ipv4.Close() })
		port := ipv4.Addr().(*net.TCPAddr).Port
		ipv6, err := net.ListenTCP("tcp6", &net.TCPAddr{IP: net.IPv6loopback, Port: port})
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		t.Cleanup(func() { _ = ipv6.Close() })
		addr := net.JoinHostPort("localhost", strconv.Itoa(port))
		endpoint := "http://" + addr + "/catalog"
		dial := net.Dialer{Timeout: time.Second}
		conn, err := dial.DialContext(t.Context(), "tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
		if conn.RemoteAddr().(*net.TCPAddr).IP.To4() != nil {
			t.Skip("dual-stack localhost prefers IPv4 on this host")
		}
		go func() {
			for {
				conn, err := ipv6.AcceptTCP()
				if err != nil {
					return
				}
				// Reset after a complete request arrives, so this tests the
				// interval after Happy Eyeballs has chosen a connection.
				_ = conn.SetReadDeadline(time.Now().Add(time.Second))
				if req, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
					_ = req.Body.Close()
				}
				_ = conn.SetLinger(0)
				_ = conn.Close()
			}
		}()
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/catalog" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, "catalog over IPv4")
		})}
		t.Cleanup(func() { _ = server.Close() })
		go func() { _ = server.Serve(ipv4) }()

		// When BeePlayer requests the resource without a proxy.
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var routes []Route
		ctx = WithRouteObserver(ctx, func(route Route) { routes = append(routes, route) })
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		client := NewClient(5 * time.Second)
		t.Cleanup(client.CloseIdleConnections)
		resp, err := client.Do(req)
		// Then it retries the failed IPv6 request on IPv4 and returns the response.
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || string(data) != "catalog over IPv4" || resp.StatusCode != http.StatusOK {
			t.Fatalf("unexpected response: %s %q, %v", resp.Status, data, err)
		}
		if len(routes) != 2 || routes[0] != (Route{ProxyMode: "direct"}) || routes[1] != (Route{ProxyMode: "direct", IPv4Fallback: true}) {
			t.Fatalf("unexpected routes: %+v", routes)
		}

		// A POST that may already have been sent must not be replayed on IPv4.
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err = client.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
			t.Fatal("POST was replayed on IPv4")
		}
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected the IPv6 reset for POST, got %v", err)
		}
		if len(routes) != 3 || routes[2] != (Route{ProxyMode: "direct"}) {
			t.Fatalf("unexpected routes after POST: %+v", routes)
		}
	})
}

func TestRoundTripRouteObserver(t *testing.T) {
	clearProxyEnvironment(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	address := strings.Replace(proxy.URL, "://", "://private-user:private-pass@", 1) + "/"
	target := "http://catalog.example/private?token=private-token"
	systemProxyCache.Lock()
	previous, expires := systemProxyCache.settings, systemProxyCache.expires
	systemProxyCache.settings, systemProxyCache.expires = proxySettings{http: address}, time.Now().Add(time.Minute)
	systemProxyCache.Unlock()
	t.Cleanup(func() {
		systemProxyCache.Lock()
		defer systemProxyCache.Unlock()
		systemProxyCache.settings, systemProxyCache.expires = previous, expires
	})
	client := NewClient(time.Second)
	t.Cleanup(client.CloseIdleConnections)

	for _, tc := range []struct {
		mode, preference, environment, target, proxy string
	}{
		{"direct", address, address, proxy.URL, ""},
		{"preference", address, "", target, proxy.URL},
		{"env", "", address, target, proxy.URL},
		{"system", "", "", target, proxy.URL},
		{"error", address + "?password=hidden", "", target, ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("HTTP_PROXY", tc.environment)
			defer BindProxyPreference(func() string { return tc.preference })()
			var routes []Route
			ctx := WithRouteObserver(t.Context(), func(route Route) { routes = append(routes, route) })
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if (err != nil) != (tc.mode == "error") {
				t.Fatalf("unexpected request error: %v", err)
			}
			if resp != nil {
				resp.Body.Close()
			}
			if len(routes) != 1 || routes[0] != (Route{ProxyMode: tc.mode, Proxy: tc.proxy}) {
				t.Fatalf("unexpected routes: %+v", routes)
			}
		})
	}
}

func TestLiveProxyChangeOnHTTP2(t *testing.T) {
	t.Run("user routes the next HTTPS request through their changed proxy", func(t *testing.T) {
		// Given BeePlayer has already made a direct HTTP/2 request and kept the connection.
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		server.EnableHTTP2 = true
		server.Config.Protocols = new(http.Protocols)
		server.Config.Protocols.SetHTTP2(true)
		server.StartTLS()
		defer server.Close()
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "", http.StatusProxyAuthRequired)
		}))
		defer proxy.Close()
		prefs, err := config.OpenStore(filepath.Join(t.TempDir(), "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(BindProxyPreference(func() string { return prefs.String(config.KeyHttpProxy) }))

		// Give the TLS fixture a public hostname while routing its direct
		// connection to loopback. LAN URLs now always ignore explicit proxies.
		clearProxyEnvironment(t)
		t.Setenv("NO_PROXY", "example.com")
		target := strings.Replace(server.URL, "127.0.0.1", "example.com", 1)
		wire := NewTransport().(*transport)
		wire.direct.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		wire.direct.TLSClientConfig.ServerName = "example.com"
		wire.direct.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return DirectDialer().DialContext(ctx, network, server.Listener.Addr().String())
		}
		wire.direct.TLSClientConfig.NextProtos = []string{"h2"}
		wire.direct.Protocols = new(http.Protocols)
		wire.direct.Protocols.SetHTTP2(true)
		client := &http.Client{Transport: wire, Timeout: 5 * time.Second}
		t.Cleanup(client.CloseIdleConnections)
		resp, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.ProtoMajor != 2 || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected HTTP/2 200 response, got %s %s", resp.Proto, resp.Status)
		}

		// When the user saves a proxy requiring authentication.
		if err := prefs.Set(config.KeyHttpProxy, proxy.URL); err != nil {
			t.Fatal(err)
		}
		resp, err = client.Get(target)
		// Then the proxy's authentication challenge is returned for the next request.
		if resp != nil {
			_ = resp.Body.Close()
			t.Fatalf("expected the proxy to reject CONNECT, got %s", resp.Status)
		}
		if err == nil || !strings.Contains(err.Error(), http.StatusText(http.StatusProxyAuthRequired)) {
			t.Fatalf("expected proxy authentication error, got %v", err)
		}
	})
}
