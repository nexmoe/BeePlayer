package plugin

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

// Trace callbacks can run concurrently and a dial can finish after Do returns.
type httpDiagnostic struct {
	mu sync.Mutex

	stage         string
	remote        netip.Addr
	route         netutil.Route
	fallbackFrom  netip.Addr
	fallbackStage string

	started, dnsAt, connectAt, tlsAt time.Time
	dns, connect, tls, ttfb          time.Duration
}

func (d *httpDiagnostic) withContext(ctx context.Context) context.Context {
	ctx = netutil.WithRouteObserver(ctx, func(route netutil.Route) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if route.IPv4Fallback {
			d.fallbackFrom = d.remote
			d.fallbackStage = d.stage
		}
		route.IPv4Fallback = route.IPv4Fallback || d.route.IPv4Fallback
		d.route = route
	})
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.started = time.Now()
			d.stage, d.remote = "connect", netip.Addr{}
			d.dnsAt, d.connectAt, d.tlsAt = time.Time{}, time.Time{}, time.Time{}
			d.dns, d.connect, d.tls, d.ttfb = 0, 0, 0, 0
		},
		DNSStart: func(httptrace.DNSStartInfo) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.stage == "connect" {
				d.stage, d.dnsAt = "dns", time.Now()
			}
		},
		DNSDone: func(info httptrace.DNSDoneInfo) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.stage != "dns" || d.dnsAt.IsZero() {
				return
			}
			d.dns, d.dnsAt = time.Since(d.dnsAt), time.Time{}
			if len(info.Addrs) > 0 {
				d.remote, _ = netip.AddrFromSlice(info.Addrs[0].IP)
			}
		},
		ConnectStart: func(_, address string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.stage == "dns" || d.stage == "connect" {
				d.stage = "connect"
				if d.connectAt.IsZero() {
					d.connectAt = time.Now()
				}
				if addr, err := netip.ParseAddrPort(address); err == nil {
					d.remote = addr.Addr()
				}
			}
		},
		ConnectDone: func(_, address string, err error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.stage != "connect" || d.connectAt.IsZero() {
				return
			}
			d.connect = time.Since(d.connectAt)
			if err == nil {
				d.connectAt = time.Time{}
				if addr, err := netip.ParseAddrPort(address); err == nil {
					d.remote = addr.Addr()
				}
			}
		},
		TLSHandshakeStart: func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.stage == "connect" {
				d.stage, d.tlsAt = "tls", time.Now()
			}
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.stage == "tls" && !d.tlsAt.IsZero() {
				d.tls += time.Since(d.tlsAt)
				d.tlsAt = time.Time{}
				if err == nil {
					// An HTTPS proxy can negotiate CONNECT and a second TLS handshake.
					d.stage = "connect"
				}
			}
		},
		GotConn: func(info httptrace.GotConnInfo) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.stage = "headers"
			if addr, ok := info.Conn.RemoteAddr().(*net.TCPAddr); ok {
				d.remote, _ = netip.AddrFromSlice(addr.IP)
			}
		},
		GotFirstResponseByte: func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.ttfb == 0 && !d.started.IsZero() {
				d.ttfb = time.Since(d.started)
			}
		},
	})
}

func (d *httpDiagnostic) record(fields map[string]any, stage string, status int, err error) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if stage == "" {
		stage = d.stage
	}
	fields["stage"], fields["proxyMode"] = stage, d.route.ProxyMode
	if d.route.Proxy != "" {
		fields["proxy"] = d.route.Proxy
	}
	if d.route.IPv4Fallback {
		fields["ipv4Fallback"] = true
		fields["ipv4FallbackFromStage"] = d.fallbackStage
		if d.fallbackFrom.IsValid() {
			fields["ipv4FallbackFrom"] = d.fallbackFrom.Unmap().WithZone("").String()
		}
	}
	if ip := d.remote.Unmap().WithZone(""); ip.IsValid() {
		family := "ipv6"
		if ip.Is4() {
			family = "ipv4"
		}
		fields["remoteIp"], fields["ipFamily"] = ip.String(), family
	}
	// A request deadline can expire before the active trace phase completes.
	dns, connect, handshake := d.dns, d.connect, d.tls
	switch {
	case stage == "dns" && !d.dnsAt.IsZero():
		dns = time.Since(d.dnsAt)
	case stage == "connect" && !d.connectAt.IsZero():
		connect = time.Since(d.connectAt)
	case stage == "tls" && !d.tlsAt.IsZero():
		handshake += time.Since(d.tlsAt)
	}
	for key, elapsed := range map[string]time.Duration{"dnsMs": dns, "connectMs": connect, "tlsMs": handshake, "ttfbMs": d.ttfb} {
		if ms := elapsed.Round(time.Microsecond).Microseconds(); ms > 0 {
			fields[key] = float64(ms) / 1000
		}
	}
	if err == nil {
		return ""
	}
	kind, reason := httpFailure(err, stage, d.route, status)
	fields["errorKind"], fields["error"] = kind, reason
	if kind == "http_status" {
		return reason
	}
	return kind + " at " + stage
}

type httpRedirectError struct{ error }

func (e httpRedirectError) Unwrap() error { return e.error }

var errHTTPResponseTooLarge = errors.New("response too large")

// Build error details from types, sentinels and known protocol phases. Transport
// errors and custom HTTP reason phrases can contain arbitrary private text.
func httpFailure(err error, stage string, route netutil.Route, status int) (string, string) {
	if status != 0 && stage == "headers" {
		reason := fmt.Sprintf("HTTP %d", status)
		if text := http.StatusText(status); text != "" {
			reason += " " + text
		}
		return "http_status", reason
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
		if strings.HasPrefix(err.Error(), "failed to parse Location header") {
			return "redirect", "redirect failed"
		}
	}
	// netutil joins the IPv6 and IPv4 errors. The stage is for the final
	// attempt, so classify that attempt's error and retain the first peer above.
	if joined, ok := err.(interface{ Unwrap() []error }); ok && route.IPv4Fallback {
		attempts := joined.Unwrap()
		if len(attempts) != 0 {
			err = attempts[len(attempts)-1]
		}
	}
	var redirect httpRedirectError
	var timeout net.Error
	var dns *net.DNSError
	var op *net.OpError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.As(err, &redirect):
		return "redirect", "redirect failed"
	case errors.Is(err, context.Canceled):
		return "canceled", "request canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		if stage == "tls" {
			return "timeout", "TLS handshake timed out"
		}
		return "timeout", "request deadline exceeded"
	case route.ProxyMode == "error":
		return "proxy", "proxy configuration rejected"
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return "dns", "DNS name not found"
		}
		return "dns", "DNS lookup failed"
	case stage == "dns":
		return "dns", "DNS lookup failed"
	case errors.As(err, &cert):
		return "tls", "TLS certificate verification failed"
	case stage == "tls":
		return "tls", "TLS handshake failed"
	case errors.As(err, &op) && (op.Op == "proxyconnect" || op.Op == "socks connect"), route.Proxy != "" && stage == "connect":
		return "proxy", "proxy connection failed"
	case stage == "body":
		if errors.Is(err, errHTTPResponseTooLarge) {
			return "read", "response too large"
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return "read", "response body ended early"
		}
		return "read", "response body read failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connect", "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connect", "connection reset"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "connect", "network or host unreachable"
	case stage == "connect":
		return "connect", "connection failed"
	default:
		return "other", "HTTP request failed"
	}
}
