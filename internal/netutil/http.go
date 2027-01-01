// Package netutil provides HTTP clients that honor BeePlayer, environment and
// operating system proxy settings.
package netutil

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

var proxyPreference atomic.Pointer[func() string]

// BindProxyPreference sets the live preference reader for the application.
// The returned function detaches it if it is still the current reader.
func BindProxyPreference(read func() string) func() {
	proxyPreference.Store(&read)
	return func() { proxyPreference.CompareAndSwap(&read, nil) }
}

func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: NewTransport(), Timeout: timeout}
}

type transport struct {
	direct *http.Transport
	ipv4   *http.Transport

	mu      sync.Mutex
	proxies map[string]proxyTransport
}

type proxyTransport struct {
	address string
	client  *http.Transport
}

// Route describes the selected transport without exposing proxy credentials.
type Route struct {
	ProxyMode    string
	Proxy        string
	IPv4Fallback bool
}

type routeObserverKey struct{}

// WithRouteObserver reports the route before each RoundTrip dials or reuses a
// connection, and again immediately before an IPv4 fallback.
func WithRouteObserver(ctx context.Context, observe func(Route)) context.Context {
	return context.WithValue(ctx, routeObserverKey{}, observe)
}

var defaultTransport = http.DefaultTransport.(*http.Transport)

// DirectTransport creates an HTTP transport that bypasses proxy settings.
func DirectTransport() *http.Transport {
	base := defaultTransport.Clone()
	base.Proxy = nil
	return base
}

func NewTransport() http.RoundTripper {
	base := DirectTransport()
	ipv4 := base.Clone()
	ipv4.Proxy = nil
	dialer := DirectDialer()
	ipv4.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	return &transport{direct: base, ipv4: ipv4, proxies: make(map[string]proxyTransport, 2)}
}

func (t *transport) CloseIdleConnections() {
	t.direct.CloseIdleConnections()
	t.ipv4.CloseIdleConnections()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, proxy := range t.proxies {
		proxy.client.CloseIdleConnections()
	}
}

func (t *transport) forProxy(scheme string, proxy *url.URL) *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	address := proxy.String()
	if cached, ok := t.proxies[scheme]; ok {
		if cached.address == address {
			return cached.client
		}
		cached.client.CloseIdleConnections()
	}
	// HTTP/2 can reuse a connection before consulting Transport.Proxy.
	// Separate transports ensure requests follow the current proxy settings.
	client := defaultTransport.Clone()
	client.Proxy = http.ProxyURL(proxy)
	t.proxies[scheme] = proxyTransport{address: address, client: client}
	return client
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, mode, err := proxyRoute(req.URL)
	observe, _ := req.Context().Value(routeObserverKey{}).(func(Route))
	if observe != nil {
		route := Route{ProxyMode: mode}
		if err != nil {
			route.ProxyMode = "error"
		} else if proxy != nil {
			route.Proxy = proxy.Scheme + "://" + proxy.Host
		}
		observe(route)
	}
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	if proxy != nil {
		return t.forProxy(req.URL.Scheme, proxy).RoundTrip(req)
	}
	if (req.Method != http.MethodGet && req.Method != http.MethodHead && req.Method != "") ||
		(req.Body != nil && req.Body != http.NoBody) {
		return t.direct.RoundTrip(req)
	}

	// The standard dialer races IPv6 and IPv4 while connecting. A connection
	// can still reset after dialing, during TLS or before the response headers.
	var connectedIPv6 atomic.Bool
	trace := &httptrace.ClientTrace{
		ConnectDone: func(_, address string, err error) {
			if addr, parseErr := netip.ParseAddrPort(address); err == nil && parseErr == nil && addr.Addr().Unmap().Is6() {
				connectedIPv6.Store(true)
			}
		},
		GotConn: func(info httptrace.GotConnInfo) {
			if addr, ok := info.Conn.RemoteAddr().(*net.TCPAddr); ok {
				connectedIPv6.Store(addr.IP.To4() == nil)
			}
		},
	}
	resp, err := t.direct.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err == nil || !connectedIPv6.Load() || req.Context().Err() != nil {
		return resp, err
	}
	var networkErr net.Error
	if !errors.As(err, &networkErr) && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return resp, err
	}
	if observe != nil {
		observe(Route{ProxyMode: mode, IPv4Fallback: true})
	}
	retry, retryErr := t.ipv4.RoundTrip(req)
	if retryErr != nil {
		return nil, errors.Join(err, retryErr)
	}
	return retry, nil
}
