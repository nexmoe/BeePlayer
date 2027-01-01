package hls

import (
	"context"
	"io"
	"net/http"
	"net/url"
)

// WarmFirst populates at most one small public media segment. It does not
// open a playback session in the host, read any keys or queue follow-ups.
func WarmFirst(ctx context.Context, raw string, opts Options) {
	u, err := url.Parse(raw)
	if err != nil || opts.DisablePrefetch || opts.Cache == nil || !publicURL(u) || !anonymousHeaders(opts.Headers) {
		return
	}
	s, err := Open(ctx, raw, opts)
	if err != nil {
		return
	}
	defer s.Close()
	if len(s.variants) != 1 {
		return
	}
	v := s.variants[0]
	p := v.media
	if p == nil {
		text, base, err := s.fetchList(ctx, v.url)
		if err != nil {
			return
		}
		p, err = s.mediaList(text, base, 0)
		if err != nil {
			return
		}
	}
	segment := p.segments[0]
	if s.cacheKey(p, segment) == "" {
		return
	}
	if body := s.cached(p, segment); body != nil {
		body.close()
		return
	}
	resp, err := s.fetch(ctx, segment, http.MethodGet, "")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	const limit = 4 << 20
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit || resp.Request.Response != nil || freshness(resp) == 0 {
		return
	}
	var buffer segmentBuffer
	defer buffer.close()
	n, err := io.Copy(&buffer, io.LimitReader(resp.Body, limit+1))
	if err == nil && n <= limit && ctx.Err() == nil {
		s.storeCached(p, segment, resp, &buffer.segmentBody)
	}
}
