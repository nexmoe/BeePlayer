package hls

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// ManifestAllowed checks the original list, even a segment that will be
// dropped or an unsupported tag that will trigger native playback. Callers
// must never retry a denied URL through mpv without the provider policy.
func ManifestAllowed(text string, base *url.URL, allows func(string) bool) bool {
	allowed := func(raw string) bool {
		u, err := base.Parse(raw)
		return err == nil && validURL(u, base, allows)
	}
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
		case line[0] != '#':
			if !allowed(line) {
				return false
			}
		case strings.HasPrefix(line, "#EXT-X-"):
			for {
				_, tail, ok := strings.Cut(line, "URI=")
				if !ok {
					break
				}
				if !strings.HasPrefix(tail, `"`) {
					return false
				}
				tail = tail[1:]
				uri, rest, closed := strings.Cut(tail, `"`)
				if !closed || uri == "" || !allowed(uri) {
					return false
				}
				line = rest
			}
		}
	}
	return true
}

func validURL(u, parent *url.URL, allows func(string) bool) bool {
	return u != nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" &&
		(u.Scheme == "https" || u.Scheme == "http" && parent.Scheme != "https") &&
		(allows == nil || allows(u.String()))
}

// VariantMedia is a verified child playlist at the final URL of its fetch.
type VariantMedia struct {
	Base *url.URL
	FilterResult
}

// FilterVariants is shared by startup, route probes and recovery. Keep the
// native rendition group intact unless every candidate can be verified in
// the same bounded window. Only manifest bodies are read during this check.
func FilterVariants(ctx context.Context, master string, children []*url.URL, rules *AdFilter, fetch func(context.Context, *url.URL) (string, *url.URL, error)) ([]VariantMedia, error) {
	if len(children) == 0 || len(children) > 4 || strings.Count(master, "#EXT-X-STREAM-INF:") != len(children) ||
		strings.Contains(master, "#EXT-X-MEDIA:") || strings.Contains(master, "#EXT-X-SESSION-") ||
		strings.Contains(master, "URI=") || strings.Contains(master, "#EXT-X-DEFINE:") ||
		strings.Contains(master, "#EXT-X-START:") || strings.Contains(master, "#EXT-X-KEY:") {
		return nil, nil
	}
	if len(children) > 1 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
	}
	out := make([]VariantMedia, len(children))
	errs := make([]error, len(children))
	var wg sync.WaitGroup
	for i, child := range children {
		wg.Go(func() {
			text, base, err := fetch(ctx, child)
			if err != nil {
				errs[i] = err
				return
			}
			out[i] = VariantMedia{base, FilterPlaylist(text, base, rules)}
		})
	}
	wg.Wait()
	// An access denial outranks a timeout in another rendition.
	for _, err := range errs {
		if errors.Is(err, ErrDenied) {
			return nil, ErrDenied
		}
	}
	if len(out) == 1 {
		return out, errs[0]
	}
	if out[0].RemovedSegments == 0 {
		return nil, nil
	}
	ref := out[0].TimelineID()
	for _, item := range out[1:] {
		if !slices.Equal(item.removed, out[0].removed) || item.TimelineID() != ref {
			return nil, nil
		}
	}
	return out, nil
}
