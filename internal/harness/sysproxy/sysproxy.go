// Adapted from github.com/yetone/alma/server-go/internal/sysproxy.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Package sysproxy reads manual operating system proxy settings.
package sysproxy

import (
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Proxy is one proxy server: scheme http, https or socks5.
type Proxy struct {
	Scheme string
	Host   string
	Port   int
	user   *url.Userinfo
}

// URI is the proxy as Node's parseResolvedProxy writes it.
func (p Proxy) URI() string {
	host := p.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return (&url.URL{Scheme: p.Scheme, Host: host + ":" + strconv.Itoa(p.Port), User: p.user}).String()
}

// Config is the system's proxy rules (Chromium's ProxyConfig::ProxyRules).
type Config struct {
	Single   *Proxy // every scheme (a bare server list)
	HTTP     *Proxy
	HTTPS    *Proxy
	Fallback *Proxy // a scheme without its own (SOCKS)
	Bypass   []Rule
}

// Rule is one bypass rule (ProxyBypassRules).
type Rule struct {
	Scheme     string // "" any
	Host       string // glob, lowercase
	Port       int    // 0 any
	Subdomains bool   // an environment domain also matches its subdomains
	Local      bool   // <local>: a name without a dot
	Net        *net.IPNet
}

func defaultPort(scheme string) int {
	switch scheme {
	case "https", "wss":
		return 443
	case "socks4", "socks5", "socks":
		return 1080
	}
	return 80
}

// parseRules reads a bypass list (ProxyBypassRules::ParseFromString):
// entries split at commas, semicolons and spaces. suffix is Linux's
// no_proxy format, where "example.com" also matches "www.example.com".
func parseRules(list string, suffix bool) (rules []Rule) {
	for _, raw := range strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		r, ok := parseRule(raw, suffix)
		if ok {
			rules = append(rules, r)
		}
	}
	return rules
}

func parseRule(raw string, suffix bool) (r Rule, ok bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return r, false
	}
	switch raw {
	case "<local>":
		return Rule{Local: true}, true
	case "<-loopback>":
		return r, false
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		r.Scheme, raw = raw[:i], raw[i+3:]
	}
	if strings.Contains(raw, "/") {
		_, n, err := net.ParseCIDR(padCIDR(raw))
		if err != nil {
			return r, false
		}
		r.Net = n
		return r, true
	}
	if h, p, err := net.SplitHostPort(raw); err == nil && net.ParseIP(h) != nil {
		port, err := strconv.Atoi(p)
		if err != nil {
			return r, false
		}
		r.Host, r.Port = net.ParseIP(h).String(), port
		return r, true
	}
	if ip := net.ParseIP(strings.Trim(raw, "[]")); ip != nil {
		r.Host = ip.String()
		return r, true
	}
	if i := strings.LastIndex(raw, ":"); i >= 0 {
		port, err := strconv.Atoi(raw[i+1:])
		if err != nil {
			return r, false
		}
		r.Port, raw = port, raw[:i]
	}
	if suffix && !strings.ContainsAny(raw, "*?") && !strings.HasPrefix(raw, ".") {
		r.Subdomains = true
	}
	if strings.HasPrefix(raw, ".") {
		raw = "*" + raw
	}
	r.Host = raw
	return r, raw != ""
}

// padCIDR fills a short IPv4 prefix (macOS lists "169.254/16").
func padCIDR(s string) string {
	ip, bits, ok := strings.Cut(s, "/")
	if strings.Contains(ip, ":") || strings.Count(ip, ".") >= 3 || !ok {
		return s
	}
	for strings.Count(ip, ".") < 3 {
		ip += ".0"
	}
	return ip + "/" + bits
}

func (r Rule) matches(scheme, host string, port int) bool {
	if r.Scheme != "" && r.Scheme != scheme {
		return false
	}
	if r.Port != 0 && r.Port != port {
		return false
	}
	ip := net.ParseIP(host)
	switch {
	case r.Local:
		return ip == nil && !strings.Contains(host, ".")
	case r.Net != nil:
		return ip != nil && r.Net.Contains(ip)
	case ip != nil && net.ParseIP(r.Host) != nil:
		return ip.Equal(net.ParseIP(r.Host))
	}
	return glob(r.Host, host) || r.Subdomains && strings.HasSuffix(host, "."+r.Host)
}

// glob is MatchPattern: * any run, ? one character.
func glob(pattern, s string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			for len(pattern) > 0 && pattern[0] == '*' {
				pattern = pattern[1:]
			}
			if pattern == "" {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if glob(pattern, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if s == "" {
				return false
			}
			pattern, s = pattern[1:], s[1:]
		default:
			if s == "" || s[0] != pattern[0] {
				return false
			}
			pattern, s = pattern[1:], s[1:]
		}
	}
	return s == ""
}

// implicit is Chromium's own bypass: localhost names, loopback and
// link-local addresses.
func implicit(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, _ := netip.ParseAddr(host)
	return ip.IsValid() && (ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// For is the proxy for target, or "" to go direct.
func (c Config) For(target string) string {
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	host := strings.ToLower(u.Hostname())
	port := defaultPort(scheme)
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	if implicit(host) {
		return ""
	}
	for _, r := range c.Bypass {
		if r.matches(scheme, host, port) {
			return ""
		}
	}
	p := c.forScheme(scheme)
	if p == nil {
		return ""
	}
	return p.URI()
}

func (c Config) forScheme(scheme string) *Proxy {
	if c.Single != nil {
		return c.Single
	}
	switch scheme {
	case "http":
		if c.HTTP != nil {
			return c.HTTP
		}
	case "https":
		if c.HTTPS != nil {
			return c.HTTPS
		}
	}
	return c.Fallback
}

// ParseProxy reads one proxy server ("[scheme://]host[:port]") as
// ProxyUriToProxyServer does, def the scheme when none is given; a SOCKS
// one comes out socks5, as Node's parseResolvedProxy reads Chromium's.
func ParseProxy(s, def string) *Proxy {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	scheme := def
	if i := strings.Index(s, "://"); i >= 0 {
		scheme, s = strings.ToLower(s[:i]), s[i+3:]
	}
	s = strings.TrimSuffix(s, "/")
	switch scheme {
	case "http", "https":
	case "socks", "socks4", "socks4a", "socks5", "socks5h":
		scheme = "socks5"
	default:
		return nil
	}
	var user *url.Userinfo
	if i := strings.LastIndex(s, "@"); i >= 0 {
		u, err := url.Parse(scheme + "://" + s)
		if err != nil {
			return nil
		}
		user, s = u.User, u.Host
	}
	host, port := s, defaultPort(scheme)
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return nil
		}
		host, port = h, n
	} else if strings.Count(s, ":") == 1 {
		return nil
	}
	host = strings.Trim(host, "[]")
	if host == "" || strings.ContainsAny(host, "/?# \t") || strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return nil
	}
	return &Proxy{Scheme: scheme, Host: host, Port: port, user: user}
}
