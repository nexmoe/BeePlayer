package app

import (
	"fmt"
	"net/url"
	"strings"
)

// DeepLinkRequest describes a request from an application URL or a media URL.
type DeepLinkRequest struct {
	URL                                 string
	NewWindow, Enqueue, FullScreen, PIP bool
	MPVOptions                          map[string]string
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
	case "beeplayer", "iina":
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
