package player

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/hls"
)

// The playlist, history and UI retain the original resource. Only mpv's
// per-load network target is replaced, and only for the lifetime of this file.
type hlsPlayback struct {
	mu          sync.Mutex
	closed      bool
	cancel      context.CancelFunc
	session     *hls.Session
	source      string
	last        time.Time
	bytes, rate int64
}

func (h *hlsPlayback) close(shutdown bool) {
	h.mu.Lock()
	h.closed = h.closed || shutdown
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	old := h.session
	h.session = nil
	h.source = ""
	h.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (h *hlsPlayback) matches(source, target string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session != nil && h.session.URL == target && h.source == source
}

// Count bytes arriving from the CDN, not bursts from the loopback cache.
func (h *hlsPlayback) speed(fallback int64) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.session == nil {
		return fallback
	}
	now := time.Now()
	if elapsed := now.Sub(h.last).Seconds(); elapsed >= 0.75 {
		total := h.session.BytesRead()
		h.rate = int64(float64(total-h.bytes) / elapsed)
		h.bytes, h.last = total, now
	}
	return h.rate
}

func (c *Core) prepareHLS(raw string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return
	}
	// A single direct open publishes pendingMedia after loadfile returns.
	// A curated playlist has already resolved it in this on_load hook.
	direct := !c.hasTrackedPlaylist()
	if direct {
		c.behavior.openMu.Lock()
	}
	c.pendingMediaMu.Lock()
	media := c.pendingMedia
	c.pendingMediaMu.Unlock()
	if direct {
		c.behavior.openMu.Unlock()
	}
	if media != nil && media.URL != raw {
		return
	}
	if !strings.HasSuffix(strings.ToLower(u.Path), ".m3u8") && (media == nil || !media.HLS) {
		return
	}
	h := &c.hls
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	h.cancel = cancel
	h.mu.Unlock()
	defer cancel()
	var session *hls.Session
	if media != nil {
		session = media.preparedHLS
	}
	if session == nil {
		opts, ok := c.hlsOptions(media)
		if !ok {
			return
		}
		session, err = hls.Open(ctx, raw, opts)
		if err != nil {
			if err == hls.ErrDenied {
				// Never retry a rejected playlist through native networking.
				_ = c.MPV.SetString("stream-open-filename", "memory://")
			}
			return
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil || h.closed || c.MPV.SetString("stream-open-filename", session.URL) != nil {
		session.Close()
		return
	}
	h.session = session
	h.source = raw
	h.bytes, h.rate, h.last = 0, 0, time.Now()
	_ = c.MPV.SetString("file-local-options/http-proxy", "")
	_ = c.MPV.SetString("file-local-options/ytdl", "no")
}

func (c *Core) hlsOptions(media *TrackedMedia) (hls.Options, bool) {
	return c.hlsOptionsFor(media, false)
}

func (c *Core) hlsOptionsFor(media *TrackedMedia, preview bool) (hls.Options, bool) {
	cfg := c.deps.Config
	preload := !preview && cfg != nil && cfg.Bool(config.KeyEnableCache) && cfg.Bool(config.KeyHLSPreload)
	opts := hls.Options{DisablePrefetch: !preload}
	if media != nil {
		if media.Live || media.Loopback || media.OfflineCopy {
			return hls.Options{}, false
		}
		opts.Headers = media.HTTPHeaders.Clone()
		opts.AllowsURL = media.AllowsStreamURL
		opts.PreserveReferer = media.PreserveReferer
		if len(media.Subtitles) == 0 {
			opts.AdFilter = media.AdFilter
		}
	}
	if !preview && !preload && opts.AdFilter == nil {
		return hls.Options{}, false
	}
	if preview {
		// Native playback uses the original timeline when there is no session.
		opts.AdFilter = nil
	}
	if preload {
		opts.DisableABR = !c.canTune("hls-bitrate")
		opts.Cache = streamCacheForPlayback(cfg)
	}
	if opts.Headers == nil {
		opts.Headers = make(http.Header)
	}
	if opts.Headers.Get("User-Agent") == "" {
		if agent, _ := c.MPV.GetString("options/user-agent"); agent != "" {
			opts.Headers.Set("User-Agent", agent)
		}
	}
	// Custom mpv authentication or proxy policies must continue through its
	// native network stack when the request cannot be faithfully reproduced.
	for _, name := range []string{"http-header-fields", "cookies", "cookies-file", "referrer", "http-proxy"} {
		if !c.canTune(name) {
			return hls.Options{}, false
		}
	}
	return opts, true
}
