package netutil

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

type proxySettings struct {
	http, https, socks, all string
	bypass                  []string
}

var systemProxyCache struct {
	sync.Mutex
	settings proxySettings
	expires  time.Time
}

func systemProxy() proxySettings {
	systemProxyCache.Lock()
	defer systemProxyCache.Unlock()
	if time.Now().After(systemProxyCache.expires) {
		systemProxyCache.settings = readSystemProxy()
		systemProxyCache.expires = time.Now().Add(5 * time.Second)
	}
	return systemProxyCache.settings
}

func proxyForURL(target *url.URL) (*url.URL, error) {
	proxy, _, err := proxyRoute(target)
	return proxy, err
}

func proxyRoute(target *url.URL) (*url.URL, string, error) {
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, "direct", nil
	}
	if directHost(target.Hostname()) {
		return nil, "direct", nil
	}
	if read := proxyPreference.Load(); read != nil {
		if override := strings.TrimSpace((*read)()); override != "" {
			proxy, err := parseProxy(override)
			return proxy, "preference", err
		}
	}
	env := proxySettings{
		http: environment("HTTP_PROXY"), https: environment("HTTPS_PROXY"), all: environment("ALL_PROXY"),
		bypass: strings.Split(environment("NO_PROXY"), ","),
	}
	if bypassProxy(target, env.bypass) {
		return nil, "direct", nil
	}
	if raw := env.forScheme(target.Scheme); raw != "" {
		if target.Scheme == "http" && env.http != "" && os.Getenv("REQUEST_METHOD") != "" {
			return nil, "error", fmt.Errorf("refusing HTTP_PROXY in a CGI environment")
		}
		proxy, err := parseProxy(raw)
		return proxy, "env", err
	}
	system := systemProxy()
	if bypassProxy(target, system.bypass) {
		return nil, "direct", nil
	}
	if raw := system.forScheme(target.Scheme); raw != "" {
		proxy, err := parseProxy(raw)
		return proxy, "system", err
	}
	return nil, "direct", nil
}

// ProxyFunc honors live proxy preferences with a mandatory LAN bypass.
func ProxyFunc(req *http.Request) (*url.URL, error) {
	return proxyForURL(req.URL)
}

// DirectDialer is used by protocols that cannot use an HTTP proxy.
func DirectDialer() *net.Dialer {
	return &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
}

func directHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return host != "" && (strings.HasSuffix(host, ".local") || !strings.Contains(host, "."))
}

func environment(key string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return strings.TrimSpace(os.Getenv(strings.ToLower(key)))
}

func (s proxySettings) forScheme(scheme string) string {
	if scheme == "http" && s.http != "" {
		return s.http
	}
	if scheme == "https" && s.https != "" {
		return s.https
	}
	if s.socks != "" {
		return s.socks
	}
	return s.all
}

func parseProxy(raw string) (*url.URL, error) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid proxy address")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme")
	}
}

func bypassProxy(target *url.URL, patterns []string) bool {
	host := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	ip, _ := netip.ParseAddr(host)
	ip = ip.Unmap().WithZone("")
	port := target.Port()
	if port == "" {
		port = "80"
		if target.Scheme == "https" {
			port = "443"
		}
	}
	for _, pattern := range patterns {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		switch pattern {
		case "":
			continue
		case "*":
			return true
		case "<local>":
			if !ip.IsValid() && !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if prefix, err := netip.ParsePrefix(pattern); err == nil {
			if prefix.Contains(ip) {
				return true
			}
			continue
		}
		if name, matchPort, err := net.SplitHostPort(pattern); err == nil {
			if matchPort != port {
				continue
			}
			pattern = name
		}
		pattern = strings.TrimSuffix(pattern, ".")
		if excluded, err := netip.ParseAddr(strings.Trim(pattern, "[]")); err == nil {
			if excluded.Unmap().WithZone("") == ip {
				return true
			}
			continue
		}
		if strings.HasPrefix(pattern, "*.") {
			pattern = pattern[1:]
		}
		switch {
		case strings.ContainsAny(pattern, "*?"):
			if matched, _ := path.Match(pattern, host); matched {
				return true
			}
		case strings.HasPrefix(pattern, "."):
			if strings.HasSuffix(host, pattern) {
				return true
			}
		default:
			if host == pattern || strings.HasSuffix(host, "."+pattern) {
				return true
			}
		}
	}
	return false
}
