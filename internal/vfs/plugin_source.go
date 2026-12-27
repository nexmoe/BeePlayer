package vfs

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// PluginStreamVariant describes an alternate quality/bitrate stream returned by a plugin source.
type PluginStreamVariant struct {
	Label      string      `json:"label"`
	URL        string      `json:"url"`
	Headers    http.Header `json:"headers,omitempty"`
	Bandwidth  int64       `json:"bandwidth,omitempty"`
	Resolution string      `json:"resolution,omitempty"`
}

// PluginStream describes the resolved playback stream returned by a plugin source.
type PluginStream struct {
	URL             string                `json:"url"`
	Headers         http.Header           `json:"headers,omitempty"`
	Direct          bool                  `json:"direct,omitempty"`
	Format          string                `json:"format,omitempty"`
	PreserveReferer bool                  `json:"preserveReferer,omitempty"`
	ExpiresAt       int64                 `json:"expiresAt,omitempty"`
	Variants        []PluginStreamVariant `json:"variants,omitempty"`
}

// IsAdaptiveManifest reports whether the stream is an HLS/DASH manifest that
// should be handed directly to mpv rather than proxied as a single Range file.
func (ps PluginStream) IsAdaptiveManifest() bool {
	if ps.Direct {
		return true
	}
	f := strings.ToLower(strings.TrimSpace(ps.Format))
	if f == "hls" || f == "m3u8" || f == "dash" || f == "mpd" {
		return true
	}
	if u, err := url.Parse(ps.URL); err == nil {
		ext := strings.ToLower(path.Ext(u.Path))
		if ext == ".m3u8" || ext == ".mpd" {
			return true
		}
	}
	return false
}

// PluginMetadata supplements a catalog entry on explicit library scans.
type PluginMetadata struct {
	Title      string `json:"title,omitempty"`
	Year       int    `json:"year,omitempty"`
	Overview   string `json:"overview,omitempty"`
	Creator    string `json:"creator,omitempty"`
	ArtworkURL string `json:"artworkUrl,omitempty"`
}

type PluginSourceOptions struct {
	HasMetadata   func() bool
	GetMetadata   func(context.Context, string) (PluginMetadata, error)
	ID, Name      string
	List          func(context.Context, string) ([]Entry, error)
	Stat          func(context.Context, string) (Entry, error)
	ResolveStream func(context.Context, string) (PluginStream, error)
	GetSubtitles  func(context.Context, string) ([]RemoteSubtitle, error)
	Search        func(context.Context, string) ([]Entry, error)
	AllowsURL     func(string) bool
}

type PluginSource struct {
	opts          PluginSourceOptions
	client        *http.Client
	refererClient *http.Client
}

func newPluginHTTPClient(allowsURL func(string) bool, preserveReferer bool) *http.Client {
	return httpClient(nil, func(req *http.Request, via []*http.Request) error {
		if !allowsURL(req.URL.String()) || via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fs.ErrPermission
		}
		if !sameOrigin(req.URL, via[0].URL) {
			for k := range req.Header {
				switch k {
				case "Range", "If-Match", "Accept-Encoding":
				case "Referer":
					if !preserveReferer {
						req.Header.Del(k)
					}
				default:
					req.Header.Del(k)
				}
			}
		}
		if !preserveReferer {
			req.Header.Del("Referer")
		}
		return nil
	})
}

func NewPluginSource(opts PluginSourceOptions) (*PluginSource, error) {
	if opts.ID == "" || opts.List == nil || opts.Stat == nil || opts.ResolveStream == nil || opts.AllowsURL == nil {
		return nil, fs.ErrInvalid
	}
	return &PluginSource{
		opts:          opts,
		client:        newPluginHTTPClient(opts.AllowsURL, false),
		refererClient: newPluginHTTPClient(opts.AllowsURL, true),
	}, nil
}

func (s *PluginSource) ID() string       { return s.opts.ID }
func (s *PluginSource) Name() string     { return s.opts.Name }
func (s *PluginSource) Kind() SourceKind { return SourcePlugin }
func (s *PluginSource) Close() error {
	s.client.CloseIdleConnections()
	s.refererClient.CloseIdleConnections()
	return nil
}

func (s *PluginSource) artwork(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Fragment != "" || !s.opts.AllowsURL(raw) {
		return ""
	}
	return raw
}

func (s *PluginSource) HasMetadata() bool {
	return s.opts.GetMetadata != nil && (s.opts.HasMetadata == nil || s.opts.HasMetadata())
}

func (s *PluginSource) Metadata(ctx context.Context, name string) (PluginMetadata, error) {
	if s.opts.GetMetadata == nil {
		return PluginMetadata{}, nil
	}
	clean, err := CleanPath(name)
	if err != nil || clean == "" {
		return PluginMetadata{}, fs.ErrInvalid
	}
	meta, err := s.opts.GetMetadata(ctx, clean)
	meta.ArtworkURL = s.artwork(meta.ArtworkURL)
	return meta, err
}

func (s *PluginSource) normalize(e Entry, name string) Entry {
	if e.ArtworkURL == "" {
		for _, key := range []string{"artworkUrl", "poster", "logo"} {
			if e.Meta[key] != "" {
				e.ArtworkURL = e.Meta[key]
				break
			}
		}
	}
	e.ArtworkURL = s.artwork(e.ArtworkURL)
	e.Path, e.SourceID = name, s.ID()
	if e.Name == "" {
		e.Name = path.Base(name)
	}
	return e
}

func (s *PluginSource) List(ctx context.Context, name string) ([]Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	entries, err := s.opts.List(ctx, name)
	if err != nil {
		return nil, err
	}
	for n, e := range entries {
		clean, err := CleanPath(e.Path)
		if err != nil || clean == "" || clean != e.Path || clean == name || path.Dir(clean) != path.Join(".", name) {
			return nil, errors.New("plugin source returned an invalid child path")
		}
		entries[n] = s.normalize(e, clean)
	}
	return entries, nil
}

func (s *PluginSource) Stat(ctx context.Context, name string) (Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return Entry{}, err
	}
	e, err := s.opts.Stat(ctx, name)
	return s.normalize(e, name), err
}

// Search queries the plugin source directly when the plugin provides a search callback.
func (s *PluginSource) Search(ctx context.Context, query string) ([]Entry, error) {
	if s.opts.Search == nil {
		return nil, nil
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	entries, err := s.opts.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		clean, err := CleanPath(e.Path)
		if err != nil || clean == "" || clean != e.Path {
			continue
		}
		out = append(out, s.normalize(e, clean))
	}
	return out, nil
}

func (s *PluginSource) GetSubtitles(ctx context.Context, name string) ([]RemoteSubtitle, error) {
	name, err := CleanPath(name)
	if err != nil || s.opts.GetSubtitles == nil {
		return nil, err
	}
	rows, err := s.opts.GetSubtitles(ctx, name)
	for _, row := range rows {
		clean, pathErr := CleanPath(row.Path)
		if pathErr != nil || clean == "" || clean != row.Path || strings.Contains(clean, "://") {
			return nil, fs.ErrInvalid
		}
	}
	return rows, err
}

func filterSafeStreamHeaders(in http.Header) http.Header {
	if len(in) == 0 {
		return nil
	}
	out := make(http.Header, len(in))
	for k, values := range in {
		switch strings.ToLower(k) {
		case "host", "range", "connection", "content-length", "transfer-encoding", "proxy-authorization", "upgrade", "if-match", "accept-encoding":
			continue
		}
		for _, value := range values {
			if strings.ContainsAny(value, "\r\n") || strings.ContainsAny(k, "\r\n:") {
				continue
			}
			out.Add(k, value)
		}
	}
	return out
}

// ResolvePlaybackStream resolves and validates a plugin stream (URL allowlist + safe headers)
// so the caller can decide between direct mpv playback (HLS/DASH/direct) and Range gateway proxy.
func (s *PluginSource) ResolvePlaybackStream(ctx context.Context, name string) (PluginStream, error) {
	name, err := CleanPath(name)
	if err != nil || name == "" {
		return PluginStream{}, fs.ErrInvalid
	}
	stream, err := s.opts.ResolveStream(ctx, name)
	if err != nil {
		return PluginStream{}, err
	}
	u, err := url.Parse(stream.URL)
	if err != nil || u.User != nil || u.Fragment != "" || !s.opts.AllowsURL(stream.URL) {
		return PluginStream{}, fs.ErrPermission
	}
	stream.Headers = filterSafeStreamHeaders(stream.Headers)
	if stream.IsAdaptiveManifest() {
		stream.Direct = true
	}
	if len(stream.Variants) > 0 {
		valid := make([]PluginStreamVariant, 0, len(stream.Variants))
		for _, v := range stream.Variants {
			vu, verr := url.Parse(v.URL)
			if verr != nil || vu.User != nil || vu.Fragment != "" || !s.opts.AllowsURL(v.URL) {
				continue
			}
			v.Headers = filterSafeStreamHeaders(v.Headers)
			valid = append(valid, v)
		}
		stream.Variants = valid
	}
	return stream, nil
}

func (s *PluginSource) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	stream, err := s.ResolvePlaybackStream(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	u, err := url.Parse(stream.URL)
	if err != nil {
		return nil, 0, fs.ErrPermission
	}
	client := s.client
	if stream.PreserveReferer {
		client = s.refererClient
	}
	return httpRange(ctx, func(ctx context.Context, method string, u *url.URL, headers http.Header) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return nil, fs.ErrInvalid
		}
		for k, values := range stream.Headers {
			for _, value := range values {
				req.Header.Add(k, value)
			}
		}
		for k, values := range headers {
			req.Header[k] = values
		}
		return doHTTP(client, req)
	}, u, offset, length)
}
