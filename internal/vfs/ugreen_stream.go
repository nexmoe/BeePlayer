package vfs

import (
	"cmp"
	"io/fs"
	"net/url"
	"strconv"
	"strings"
)

// UGREEN serves resources at the root even when the API is under /emby.
func (j *Jellyfin) resourceBase() *url.URL {
	base := j.http.base
	if j.kind != SourceUGREEN || !strings.HasSuffix(strings.ToLower(base.Path), "/emby") {
		return base
	}
	root := *base
	root.Path = base.Path[:len(base.Path)-len("/emby")]
	root.RawPath = ""
	return &root
}

// Some NAS media servers provide a signed stream URL instead of implementing
// Emby's standard video route. Keep the query intact and let mediaHTTP attach
// the session headers only when the resolved URL is on the original server.
func (j *Jellyfin) nasDirectStream(source jellySource) (*url.URL, error) {
	raw := cmp.Or(strings.TrimSpace(source.DirectStreamUrl), strings.TrimSpace(source.URL))
	if raw == "" {
		// A resolved STRM may expose the URL as Path. Local filesystem paths
		// must never become HTTP requests.
		scheme, _, ok := strings.Cut(source.Path, "://")
		if !ok || (!strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http")) {
			return nil, nil
		}
		raw = source.Path
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" ||
		strings.HasPrefix(raw, "//") || strings.ContainsAny(u.Path, "\\\x00\r\n") {
		return nil, fs.ErrInvalid
	}
	base := j.http.base
	if u.IsAbs() {
		if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
			return nil, fs.ErrInvalid
		}
		if p := u.Port(); p != "" {
			if port, err := strconv.ParseUint(p, 10, 16); err != nil || port == 0 {
				return nil, fs.ErrInvalid
			}
		}
		if base.Scheme == "https" && u.Scheme == "http" &&
			strings.EqualFold(strings.TrimSuffix(base.Hostname(), "."), strings.TrimSuffix(u.Hostname(), ".")) {
			return nil, fs.ErrPermission
		}
		if !sameOrigin(u, base) && j.token != "" {
			query, err := url.QueryUnescape(u.RawQuery)
			if err != nil || strings.Contains(query, j.token) || strings.Contains(u.Path, j.token) {
				return nil, fs.ErrPermission
			}
		}
		return u, nil
	}
	name, err := CleanPath(u.Path)
	if err != nil || name == "" {
		return nil, fs.ErrInvalid
	}
	root := j.resourceBase()
	if strings.HasSuffix(strings.ToLower(root.Path), "/emby") && strings.HasPrefix(strings.ToLower(name), "emby/") {
		name = name[len("emby/"):]
	}
	target := appendURL(root, name)
	if u.RawPath != "" {
		target.RawPath = strings.TrimRight(root.EscapedPath(), "/") + "/" + strings.TrimLeft(u.RawPath, "/")
	}
	target.RawQuery = u.RawQuery
	return target, nil
}
