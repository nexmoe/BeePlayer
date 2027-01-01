package app

import (
	"fmt"
	"io/fs"
	"net/url"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// DeepLinkRequest describes a request from an application URL or a media URL.
type DeepLinkRequest struct {
	PluginID, Subpath                   string
	Params                              map[string]string
	URL                                 string
	NewWindow, Enqueue, FullScreen, PIP bool
	MPVOptions                          map[string]string
	MediaLink                           model.MediaLink
}

// ParseDeepLink parses an application URL or an ordinary media URL.
func ParseDeepLink(rawURL string) (DeepLinkRequest, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return DeepLinkRequest{}, fmt.Errorf("invalid URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "rtsp":
		if u.Host == "" {
			return DeepLinkRequest{}, fmt.Errorf("media URL has no host")
		}
		return DeepLinkRequest{URL: rawURL}, nil
	case "file":
		if u.Path == "" {
			return DeepLinkRequest{}, fmt.Errorf("file URL has no path")
		}
		return DeepLinkRequest{URL: rawURL}, nil
	case "beeplayer":
		if u.Host == "search" || u.Host == "detail" {
			link, ok := model.ParseMediaLink(u)
			if !ok {
				return DeepLinkRequest{}, fmt.Errorf("invalid media navigation link")
			}
			return DeepLinkRequest{MediaLink: link}, nil
		}
		if u.Host == "plugin" && u.User == nil {
			id, sub, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
			if !ok || id == "" || id == "." || id == ".." || sub == "." || !fs.ValidPath(sub) || strings.ContainsAny(u.Path, "\\\x00") || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
				return DeepLinkRequest{}, fmt.Errorf("invalid plugin route")
			}
			q, e := url.ParseQuery(u.RawQuery)
			if e != nil {
				return DeepLinkRequest{}, fmt.Errorf("invalid plugin query")
			}
			r := DeepLinkRequest{PluginID: id, Subpath: sub, Params: map[string]string{}}
			for k, values := range q {
				if len(values) != 1 {
					return DeepLinkRequest{}, fmt.Errorf("duplicate plugin parameter")
				}
				r.Params[k] = values[0]
			}
			return r, nil
		}
		if (u.Host != "open" && u.Host != "weblink") || u.Path != "" || u.User != nil {
			return DeepLinkRequest{}, fmt.Errorf("unsupported application URL")
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return DeepLinkRequest{}, fmt.Errorf("invalid query: %w", err)
		}
		for key, values := range q {
			if len(values) != 1 {
				return DeepLinkRequest{}, fmt.Errorf("duplicate parameter %q", key)
			}
		}
		if q.Get("url") == "" {
			return DeepLinkRequest{}, fmt.Errorf("missing url parameter")
		}
		result := DeepLinkRequest{URL: q.Get("url"), NewWindow: q.Get("new_window") == "1", Enqueue: q.Get("enqueue") == "1", FullScreen: q.Get("full_screen") == "1", PIP: q.Get("pip") == "1"}
		for key, values := range q {
			if strings.HasPrefix(key, "mpv_") && len(key) > 4 {
				if result.MPVOptions == nil {
					result.MPVOptions = make(map[string]string)
				}
				result.MPVOptions[strings.TrimPrefix(key, "mpv_")] = values[0]
			}
		}
		return result, nil
	default:
		return DeepLinkRequest{}, fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

func (a *Application) handlePluginLink(r DeepLinkRequest) error {
	h := a.pluginHosts
	if h == nil || a.Plugins.StateHub(r.PluginID) == nil {
		return fmt.Errorf("plugin unavailable")
	}
	p := h.managed(r.PluginID)
	if p == nil || !p.Manifest.HasPermission(plugin.PermissionOAuthCallback) {
		return fmt.Errorf("%s: OAuth callback", plugin.ERR_PERMISSION_MISSING)
	}
	if p.State == plugin.StateReadyLazy {
		_ = a.Plugins.TriggerActivation("onDeepLink:" + r.Subpath)
	}
	b := h.find(r.PluginID, "route", r.Subpath, "global")
	if b == nil {
		b = h.find(r.PluginID, "route", "*", "global")
	}
	if b == nil {
		return fmt.Errorf("plugin route unavailable")
	}
	_, err := b.invoke(h.ctx, map[string]any{"path": r.Subpath, "subpath": r.Subpath, "params": r.Params, "query": r.Params, "traceId": plugin.NewTraceID()})
	return err
}
