package vfs

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

type GatewayOptions struct{ CacheBytes int }

type Gateway struct {
	base    *url.URL
	server  *http.Server
	cache   *blockCache
	mu      sync.RWMutex
	streams map[string]*gatewayStream
	closed  bool
}

type gatewayStream struct {
	blockSource
	filename, contentType string
	cancel                context.CancelFunc
}

type StreamSession struct {
	URL string
	// FileVersion identifies the underlying object when the source exposes
	// version metadata. The loopback URL itself changes with each session.
	FileVersion string
	gateway     *Gateway
	token       string
}

func (s *StreamSession) Close() error {
	s.gateway.remove(s.token)
	return nil
}

// NewGateway starts a private, ephemeral IPv4 loopback listener.
func NewGateway(options ...GatewayOptions) (*Gateway, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var size int
	if len(options) > 0 {
		size = options[0].CacheBytes
	}
	g := &Gateway{base: &url.URL{Scheme: "http", Host: listener.Addr().String()}, cache: newBlockCache(size), streams: make(map[string]*gatewayStream)}
	g.server = &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() { _ = g.server.Serve(listener) }()
	return g, nil
}

func (g *Gateway) Close() error {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return nil
	}
	g.closed = true
	streams := g.streams
	g.streams = nil
	g.mu.Unlock()
	for token, s := range streams {
		s.cancel()
		g.cache.forget(token)
	}
	return g.server.Close()
}

func (g *Gateway) remove(token string) {
	g.mu.Lock()
	s := g.streams[token]
	delete(g.streams, token)
	g.mu.Unlock()
	if s != nil {
		s.cancel()
		g.cache.forget(token)
	}
}

// Open registers a resource and returns its loopback URL and lifetime handle.
// The caller's context bounds registration. The session stays usable until closed.
func (g *Gateway) Open(ctx context.Context, p Provider, name string) (*StreamSession, error) {
	info, err := p.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	return g.register(p, name, info)
}

func (g *Gateway) register(p Provider, name string, info Entry) (*StreamSession, error) {
	if info.IsDir {
		return nil, fs.ErrInvalid
	}
	var fileVersion string
	etag := strings.TrimSpace(info.ETag)
	if etag != "" && !strings.HasPrefix(etag, "W/") {
		fileVersion = fmt.Sprintf("etag:%s:%d", etag, info.Size)
	} else if info.Size > 0 && !info.ModTime.IsZero() {
		fileVersion = fmt.Sprintf("stat:%d:%d", info.Size, info.ModTime.UnixNano())
	}
	filename := info.Name
	if filename == "" || filename == "." {
		filename = path.Base(name)
	}
	filename = strings.Map(func(r rune) rune {
		if r < 32 || r == '/' || r == '\\' || r == '?' || r == '#' {
			return '_'
		}
		return r
	}, filename)
	if filename == "" || filename == "." || filename == ".." {
		filename = "media"
	}
	typ := mime.TypeByExtension(path.Ext(filename))
	if typ == "" {
		typ = "application/octet-stream"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, fs.ErrClosed
	}
	for {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		token := base64.RawURLEncoding.EncodeToString(raw[:])
		if g.streams[token] != nil {
			continue
		}
		lifetime, cancel := context.WithCancel(context.Background())
		g.streams[token] = &gatewayStream{
			blockSource: blockSource{ctx: lifetime, token: token, provider: p, entry: info, path: name, blockSize: blockSize(p.Kind()), cache: g.cache},
			filename:    filename, contentType: typ, cancel: cancel,
		}
		u := *g.base
		u.Path = "/stream/" + token + "/" + filename
		return &StreamSession{URL: u.String(), FileVersion: fileVersion, gateway: g, token: token}, nil
	}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Reject cross-origin DNS rebinding and never expose upstream errors.
	if r.Host != g.base.Host {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/stream/")
	token, filename, slash := strings.Cut(rest, "/")
	if !ok || !slash || len(token) != 22 {
		http.NotFound(w, r)
		return
	}
	g.mu.RLock()
	s := g.streams[token]
	g.mu.RUnlock()
	if s == nil || filename != s.filename {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", s.contentType)
	if s.entry.Size < 0 {
		g.serveUnknown(w, r, s)
		return
	}
	h.Set("Accept-Ranges", "bytes")
	reader := io.NewSectionReader(blockReader{r.Context(), &s.blockSource}, 0, s.entry.Size)
	// Preserve net/http's optimized ReaderFrom when available. Middleware
	// without it would otherwise allocate a fresh buffer per range.
	if _, ok := w.(io.ReaderFrom); !ok {
		w = bufferedResponse{w}
	}
	http.ServeContent(w, r, filename, s.entry.ModTime, reader)
}

var gatewayBuffers = sync.Pool{New: func() any { return new([256 << 10]byte) }}

type bufferedResponse struct{ http.ResponseWriter }

func (w bufferedResponse) ReadFrom(src io.Reader) (int64, error) {
	buf := gatewayBuffers.Get().(*[256 << 10]byte)
	defer gatewayBuffers.Put(buf)
	// Hide ReaderFrom so io.CopyBuffer uses the supplied streaming buffer.
	return io.CopyBuffer(struct{ io.Writer }{w.ResponseWriter}, src, buf[:])
}

func (g *Gateway) serveUnknown(w http.ResponseWriter, r *http.Request, s *gatewayStream) {
	if requested := r.Header.Get("Range"); requested != "" && requested != "bytes=0-" {
		http.Error(w, "remote media length unavailable", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	stream, _, err := s.provider.OpenRange(ctx, s.path, 0, -1)
	if err != nil {
		http.Error(w, "remote media unavailable", http.StatusBadGateway)
		return
	}
	defer stream.Close()
	_, err = (bufferedResponse{w}).ReadFrom(stream)
	if err != nil && !errors.Is(err, context.Canceled) {
		panic(http.ErrAbortHandler)
	}
}
