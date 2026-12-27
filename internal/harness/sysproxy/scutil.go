// Adapted from github.com/yetone/alma/server-go/internal/sysproxy.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package sysproxy

import (
	"strconv"
	"strings"
)

// ParseScutil reads `scutil --proxy` (the SystemConfiguration proxies) as
// Chromium's ProxyConfigServiceMac does: HTTP and HTTPS proxies per
// scheme (both HTTP proxies), SOCKS (v5) for the rest, ExceptionsList and
// ExcludeSimpleHostnames as bypass rules.
func ParseScutil(out string) Config {
	vals := map[string]string{}
	var exceptions []string
	depth := 0
	inExceptions := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "}" {
			depth--
			if depth == 1 {
				inExceptions = false
			}
			continue
		}
		if strings.HasSuffix(line, "{") {
			inExceptions = depth == 1 && strings.HasPrefix(line, "ExceptionsList : <array>")
			depth++
			continue
		}
		if inExceptions && depth == 2 {
			if _, v, ok := strings.Cut(line, " : "); ok {
				exceptions = append(exceptions, strings.TrimSpace(v))
			}
			continue
		}
		if depth > 1 {
			continue
		}
		k, v, ok := strings.Cut(line, " : ")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		vals[k] = v
	}
	on := func(k string) bool {
		n, err := strconv.Atoi(vals[k])
		return err == nil && n != 0
	}
	server := func(prefix, scheme string) *Proxy {
		if !on(prefix+"Enable") || vals[prefix+"Proxy"] == "" {
			return nil
		}
		port := defaultPort(scheme)
		if p, err := strconv.Atoi(vals[prefix+"Port"]); err == nil && p > 0 && p <= 65535 {
			port = p
		}
		host := strings.Trim(vals[prefix+"Proxy"], "[]")
		if strings.Contains(host, "://") { // a host typed with its scheme
			if p := ParseProxy(host, scheme); p != nil {
				host = p.Host
			}
		}
		return &Proxy{Scheme: scheme, Host: host, Port: port}
	}
	var c Config
	c.HTTP = server("HTTP", "http")
	c.HTTPS = server("HTTPS", "http")
	c.Fallback = server("SOCKS", "socks5")
	for _, e := range exceptions {
		c.Bypass = append(c.Bypass, parseRules(e, false)...)
	}
	if on("ExcludeSimpleHostnames") {
		c.Bypass = append(c.Bypass, Rule{Local: true})
	}
	return c
}
