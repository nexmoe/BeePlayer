package plugin

import (
	"net/url"
	"strings"
)

const (
	PermissionNetwork          = "network-request"
	PermissionFileSystem       = "file-system"
	PermissionVideoOverlay     = "video-overlay"
	PermissionShowOSD          = "show-osd"
	PermissionShowAlert        = "show-alert"
	PermissionBeePlayerScraper = "beeplayer-scraper"
	PermissionBeePlayerSource  = "beeplayer-source"
	PermissionBeePlayerDanmaku = "beeplayer-danmaku"
	PermissionBeePlayerLibrary = "beeplayer-library"

	BeePlayerAPIVersion = 1
)

func (m Manifest) HasPermission(permission string) bool {
	for _, p := range m.Permissions {
		if p == permission {
			return true
		}
	}
	return false
}

// AllowsNetwork must also be checked on each HTTP redirect.
func (m Manifest) AllowsNetwork(rawURL string) bool {
	if !m.HasPermission(PermissionNetwork) {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, domain := range m.AllowedDomains {
		domain = strings.ToLower(strings.TrimSuffix(domain, "."))
		if domain == "*" || domain == host {
			return true
		}
		if strings.HasPrefix(domain, "*.") && len(domain) > 2 && strings.HasSuffix(host, domain[1:]) && len(host) > len(domain)-1 {
			return true
		}
	}
	return false
}
