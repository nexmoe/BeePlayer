package vfs

import (
	"io/fs"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const (
	SourceUGREEN      SourceKind = "ugreen"
	SourceZSpace      SourceKind = "zspace"
	SourceXiaomi      SourceKind = "xiaomi"
	SourceHuawei      SourceKind = "huawei"
	SourceHikvision   SourceKind = "hikvision"
	SourceLenovo      SourceKind = "lenovo"
	SourceTerraMaster SourceKind = "terramaster"
	SourceSynology    SourceKind = "synology"
	SourceQNAP        SourceKind = "qnap"
)

func (k SourceKind) IsNASShare() bool {
	switch k {
	case SourceXiaomi, SourceHuawei, SourceHikvision, SourceLenovo, SourceTerraMaster, SourceSynology, SourceQNAP:
		return true
	}
	return false
}

// ValidNASShare checks a literal SMB share name, not a URL or a path.
func ValidNASShare(name string) bool {
	return strings.TrimSpace(name) != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00\r\n")
}

func (k SourceKind) IsNASMedia() bool { return k == SourceUGREEN || k == SourceZSpace }

func (k SourceKind) IsMediaServer() bool {
	return k == SourceJellyfin || k == SourceEmby || k == SourcePlex || k == SourceFnOS || k.IsNASMedia()
}

// The NAS compatibility services expose a read-only subset of the media API.
func (k SourceKind) LocalProgressOnly() bool { return k == SourceFnOS || k.IsNASMedia() }

func (k SourceKind) LocalCredentialsOnly() bool {
	return k.IsWebDAVDrive() || k.IsNASShare() || k.IsNASMedia()
}

// NASMediaURL accepts a bare NAS host with the vendor's service defaults, or
// an explicit server URL (including a reverse proxy path and custom port).
func NASMediaURL(kind SourceKind, raw string) (string, error) {
	if !kind.IsNASMedia() {
		return "", fs.ErrInvalid
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "?#\\\r\n\t") {
		return "", fs.ErrInvalid
	}
	bare := !strings.Contains(raw, "://")
	port := "9443"
	if bare {
		if ip, err := netip.ParseAddr(raw); err == nil && ip.Is6() {
			raw = "[" + raw + "]"
		}
		scheme := "https"
		if kind == SourceZSpace {
			scheme, port = "http", "8021"
		}
		raw = scheme + "://" + raw
	}
	u, err := endpoint(raw)
	if err != nil || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(u.Path, "\\\x00\r\n") {
		return "", fs.ErrInvalid
	}
	if _, err := CleanPath(u.Path); err != nil {
		return "", fs.ErrInvalid
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return "", fs.ErrInvalid
		}
	} else if bare {
		u.Host = net.JoinHostPort(u.Hostname(), port)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if kind == SourceZSpace && !strings.HasSuffix(strings.ToLower(u.Path), "/emby") {
		u.Path += "/emby"
	}
	return u.String(), nil
}

func NewNASMedia(cfg JellyfinConfig, kind SourceKind) (*Jellyfin, error) {
	server, err := NASMediaURL(kind, cfg.URL)
	if err != nil || cfg.Token == "" {
		return nil, fs.ErrInvalid
	}
	cfg.URL = server
	cfg.MaxBitrateMbps = 0
	return newJellyfin(cfg, kind)
}
