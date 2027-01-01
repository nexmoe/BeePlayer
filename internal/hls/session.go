// Package hls provides a per-playback loopback endpoint for finite HLS video.
package hls

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const (
	maxConcurrent = 6
	maxManifest   = 2 << 20
	maxSegment    = 12 << 20
)

var ErrUnsupported = errors.New("use native stream playback")
var ErrDenied = errors.New("HLS manifest violates the source access policy")

type Options struct {
	Headers         http.Header
	AllowsURL       func(string) bool
	PreserveReferer bool
	DisableABR      bool
	DisablePrefetch bool
	AdFilter        *AdFilter
	Cache           *DiskCache
}

type Session struct {
	URL           string
	TimelineID    [32]byte
	opts          Options
	origin        *url.URL
	host, prefix  string
	client        *http.Client
	server        *http.Server
	ctx           context.Context
	cancel        context.CancelFunc
	manifest      []byte
	variants      []*variant
	mu            sync.Mutex
	next          map[*url.URL]*download
	input         atomic.Int64
	cacheDisabled atomic.Bool
	throttle      throttle
	flow          schedule
	current       *playlist
	cursor        int
}

type variant struct {
	url   *url.URL
	mu    sync.Mutex
	media *playlist
}

type playlist struct {
	body          []byte
	segments      []*url.URL
	durations     []float64
	init          *url.URL
	keys          []*url.URL
	cacheIdentity string
	ladder        []*rendition
	served        map[int]*playlist // Pin representation for follow-up byte ranges under Session.mu.
}

// Open validates the manifest before replacing the playback URL. The caller
// can keep playing the original URL if the source is live or unsupported.
func Open(ctx context.Context, raw string, opts Options) (*Session, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, ErrUnsupported
	}
	if opts.DisablePrefetch {
		opts.Cache, opts.DisableABR = nil, true
	}
	s := &Session{opts: opts, origin: u, client: netutil.NewClient(15 * time.Second), next: make(map[*url.URL]*download)}
	s.wrapNetwork()
	s.flow.target = 4
	if opts.DisablePrefetch {
		s.flow.target = 1
	}
	s.flow.speed = 1
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !s.allowed(req.URL, via[len(via)-1].URL) {
			return ErrDenied
		}
		if len(via) >= 6 {
			return ErrUnsupported
		}
		s.applyHeaders(req)
		return nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		s.cancel()
		return nil, err
	}
	var token [18]byte
	rand.Read(token[:])
	s.host = listener.Addr().String()
	s.prefix = "/" + hex.EncodeToString(token[:]) + "/"
	s.URL = "http://" + s.host + s.prefix + "index.m3u8"
	data, base, err := s.fetchList(ctx, u)
	if err == nil {
		err = s.prepare(ctx, data, base)
	}
	if err != nil || ctx.Err() != nil {
		listener.Close()
		s.cancel()
		s.client.CloseIdleConnections()
		if opts.AdFilter != nil && errors.Is(err, ErrDenied) {
			logFilter(FilterStats{Reason: "access-denied"})
			return nil, ErrDenied
		}
		return nil, ErrUnsupported
	}
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return s.ctx }}
	go func() { _ = s.server.Serve(listener) }()
	return s, nil
}

func (s *Session) Close() {
	s.cancel()
	_ = s.server.Close()
	s.mu.Lock()
	s.cancelPendingLocked()
	s.mu.Unlock()
	s.client.CloseIdleConnections()
}

func (s *Session) BytesRead() int64 { return s.input.Load() }

// PreviewURL exposes the playback timeline through an independent read path.
func (s *Session) PreviewURL() string { return "http://" + s.host + s.prefix + "preview/index.m3u8" }

func (s *Session) allowed(u, parent *url.URL) bool {
	return validURL(u, parent, s.opts.AllowsURL)
}

// Only the origin receives private headers. Never forward local player
// headers or cookies to a different CDN named by a manifest or redirect.
func (s *Session) applyHeaders(req *http.Request) {
	header := make(http.Header)
	own := req.URL.Scheme == s.origin.Scheme && strings.EqualFold(req.URL.Host, s.origin.Host)
	for key, values := range s.opts.Headers {
		switch strings.ToLower(key) {
		case "connection", "content-length", "transfer-encoding", "host", "range", "proxy-authorization", "upgrade", "accept-encoding":
			continue
		case "user-agent":
		case "referer":
			if !own && !s.opts.PreserveReferer {
				continue
			}
		default:
			if !own {
				continue
			}
		}
		header[key] = values
	}
	if r := req.Header.Get("Range"); r != "" {
		header.Set("Range", r)
	}
	header.Set("Accept-Encoding", "identity")
	req.Header = header
}

func (s *Session) fetch(ctx context.Context, u *url.URL, method, span string) (*http.Response, error) {
	if !s.allowed(u, s.origin) {
		return nil, ErrDenied
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if span != "" {
		req.Header.Set("Range", span)
	}
	s.applyHeaders(req)
	return s.client.Do(req)
}

func (s *Session) fetchList(ctx context.Context, u *url.URL) (string, *url.URL, error) {
	resp, err := s.fetch(ctx, u, http.MethodGet, "")
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", nil, ErrDenied
	}
	if resp.StatusCode != http.StatusOK {
		return "", nil, ErrUnsupported
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	text := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if err != nil || len(body) > maxManifest || !strings.HasPrefix(text, "#EXTM3U") {
		return "", nil, ErrUnsupported
	}
	if s.opts.AdFilter != nil && !ManifestAllowed(text, resp.Request.URL, s.opts.AllowsURL) {
		return "", nil, ErrDenied
	}
	s.checkManifestCache(u, resp)
	return text, resp.Request.URL, nil
}

func (s *Session) prepare(ctx context.Context, text string, base *url.URL) error {
	if !strings.Contains(text, "#EXT-X-STREAM-INF:") {
		p, err := s.filteredMediaList(text, base)
		if err != nil {
			return err
		}
		s.manifest = p.body
		s.variants = []*variant{{media: p}}
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			// Preserve native rendition selection for alternate audio, keys
			// and subtitles whose URIs are embedded in tag attributes.
			if strings.Contains(line, "URI=") || strings.Contains(line, "#EXT-X-DEFINE:") {
				if s.opts.AdFilter != nil {
					logFilter(FilterStats{Reason: "synchronized-or-unsupported-master"})
				}
				return ErrUnsupported
			}
			continue
		}
		if line == "" {
			continue
		}
		u, err := base.Parse(line)
		if err != nil || !s.allowed(u, base) || len(s.variants) >= 64 {
			return ErrUnsupported
		}
		lines[i] = s.prefix + strconv.Itoa(len(s.variants)) + "/index.m3u8"
		s.variants = append(s.variants, &variant{url: u})
	}
	if len(s.variants) == 0 {
		return ErrUnsupported
	}
	s.manifest = []byte(strings.Join(lines, "\n") + "\n")
	if s.opts.AdFilter != nil {
		children := make([]*url.URL, len(s.variants))
		for i, v := range s.variants {
			children[i] = v.url
		}
		filtered, err := FilterVariants(ctx, text, children, s.opts.AdFilter, s.fetchList)
		if err != nil {
			return err
		}
		if len(filtered) > 0 {
			for i, item := range filtered {
				s.variants[i].media, err = s.mediaList(item.Text, item.Base, i)
				if err != nil {
					return err
				}
			}
			logFilter(filtered[0].FilterStats)
			s.TimelineID = filtered[0].TimelineID()
			return nil
		}
		logFilter(FilterStats{Reason: "synchronized-or-unverified-variants"})
	}
	s.prepareABR(ctx, text)
	return nil
}

func logFilter(stats FilterStats) {
	logger.Logf(logger.General, logger.LevelDebug, "HLS adFilter reason=%s removedSegments=%d removedSeconds=%.3f evidence=%v", stats.Reason, stats.RemovedSegments, stats.RemovedSeconds, stats.Evidence)
}

func (s *Session) filteredMediaList(text string, base *url.URL) (*playlist, error) {
	if s.opts.AdFilter != nil {
		result := FilterPlaylist(text, base, s.opts.AdFilter)
		logFilter(result.FilterStats)
		text, s.TimelineID = result.Text, result.TimelineID()
	}
	return s.mediaList(text, base, 0)
}

func (s *Session) mediaList(text string, base *url.URL, id int) (*playlist, error) {
	p := &playlist{cacheIdentity: cacheIdentity(text, base)}
	lines := strings.Split(text, "\n")
	root := s.prefix + strconv.Itoa(id) + "/"
	end := false
	var duration float64
	for i, line := range lines {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			raw, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			duration, _ = strconv.ParseFloat(raw, 64)
			if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
				duration = 0
			}
		case line == "#EXT-X-ENDLIST":
			end = true
		case strings.HasPrefix(line, "#EXT-X-KEY:") && strings.Contains(line, "URI="):
			// Preserve native HLS handling, including key rotation and IVs.
			// These URIs are only relayed on demand, never queued or cached.
			before, rest, quoted := strings.Cut(line, `URI="`)
			raw, after, closed := strings.Cut(rest, `"`)
			u, err := base.Parse(raw)
			if !quoted || !closed || raw == "" || err != nil || !s.allowed(u, base) || strings.Contains(after, "URI=") {
				return nil, ErrUnsupported
			}
			lines[i] = before + `URI="` + root + strconv.Itoa(len(p.keys)) + `.key"` + after
			p.keys = append(p.keys, u)
		case strings.HasPrefix(line, "#EXT-X-MAP:URI=\"") && !strings.Contains(line, "BYTERANGE") && p.init == nil:
			raw, _, ok := strings.Cut(strings.TrimPrefix(line, "#EXT-X-MAP:URI=\""), "\"")
			u, err := base.Parse(raw)
			if err != nil || !ok || !s.allowed(u, base) {
				return nil, ErrUnsupported
			}
			p.init = u
			lines[i] = "#EXT-X-MAP:URI=\"" + root + "init.mp4\""
		case strings.HasPrefix(line, "#"):
			if strings.Contains(line, "URI=") || strings.HasPrefix(line, "#EXT-X-BYTERANGE:") || strings.HasPrefix(line, "#EXT-X-STREAM-INF:") || strings.HasPrefix(line, "#EXT-X-DEFINE:") {
				return nil, ErrUnsupported
			}
		case line != "":
			u, err := base.Parse(line)
			if err != nil || !s.allowed(u, base) {
				return nil, ErrUnsupported
			}
			lines[i] = root + strconv.Itoa(len(p.segments)) + segmentExtension(u)
			p.segments = append(p.segments, u)
			p.durations = append(p.durations, duration)
			duration = 0
		}
	}
	if !end || len(p.segments) == 0 {
		return nil, ErrUnsupported
	}
	p.body = []byte(strings.Join(lines, "\n") + "\n")
	return p, nil
}

func segmentExtension(u *url.URL) string {
	switch ext := strings.ToLower(path.Ext(u.Path)); ext {
	case ".aac", ".mp4", ".m4s", ".m4a", ".mp3", ".vtt":
		return ext
	default:
		return ".ts"
	}
}

func (s *Session) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, ok := strings.CutPrefix(r.URL.Path, s.prefix)
	if !ok || r.Host != s.host || r.Method != "GET" && r.Method != "HEAD" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	previewRoute, preview := strings.CutPrefix(route, "preview/")
	if preview {
		route = previewRoute
	}
	if preview && route == "segment.m3u8" {
		s.servePreviewPlaylist(w, r)
		return
	}
	list := func(body []byte) {
		if preview {
			body = bytes.ReplaceAll(body, []byte(s.prefix), []byte(s.prefix+"preview/"))
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		http.ServeContent(w, r, "index.m3u8", time.Time{}, bytes.NewReader(body))
	}
	if route == "index.m3u8" {
		list(s.manifest)
		return
	}
	id, name, ok := strings.Cut(route, "/")
	n, err := strconv.Atoi(id)
	if !ok || err != nil || n < 0 || n >= len(s.variants) {
		http.NotFound(w, r)
		return
	}
	v := s.variants[n]
	v.mu.Lock()
	if v.media == nil && name == "index.m3u8" {
		text, base, err := s.fetchList(r.Context(), v.url)
		if errors.Is(err, ErrDenied) && s.opts.AdFilter != nil {
			v.mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if err == nil {
			v.media, _ = s.mediaList(text, base, n)
		}
	}
	p := v.media
	v.mu.Unlock()
	switch {
	case p == nil:
		if !preview && name == "index.m3u8" && v.url != nil {
			http.Redirect(w, r, v.url.String(), http.StatusTemporaryRedirect)
		} else {
			http.NotFound(w, r)
		}
	case name == "index.m3u8":
		list(p.body)
	case name == "init.mp4" && p.init != nil:
		s.relay(w, r, p.init)
	case strings.HasSuffix(name, ".key"):
		k, err := strconv.Atoi(strings.TrimSuffix(name, ".key"))
		if err != nil || k < 0 || k >= len(p.keys) {
			http.NotFound(w, r)
			return
		}
		s.relay(w, r, p.keys[k])
	default:
		num, _, _ := strings.Cut(name, ".")
		i, err := strconv.Atoi(num)
		if err != nil || i < 0 || i >= len(p.segments) {
			http.NotFound(w, r)
			return
		}
		if preview {
			s.servePreviewSegment(w, r, p, i)
		} else {
			s.serveSegment(w, r, p, i)
		}
	}
}
