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

type PluginStream struct {
	URL     string      `json:"url"`
	Headers http.Header `json:"headers"`
}

type PluginSourceOptions struct {
	ID, Name      string
	List          func(context.Context, string) ([]Entry, error)
	Stat          func(context.Context, string) (Entry, error)
	ResolveStream func(context.Context, string) (PluginStream, error)
	GetSubtitles  func(context.Context, string) ([]RemoteSubtitle, error)
	AllowsURL     func(string) bool
}

type PluginSource struct {
	opts   PluginSourceOptions
	client *http.Client
}

func NewPluginSource(opts PluginSourceOptions) (*PluginSource, error) {
	if opts.ID == "" || opts.List == nil || opts.Stat == nil || opts.ResolveStream == nil || opts.AllowsURL == nil {
		return nil, fs.ErrInvalid
	}
	// The resolver provides a URL and headers. Redirects to another allowed
	// origin may stream public media but may not carry the resolver's headers.
	client := httpClient(nil, func(req *http.Request, via []*http.Request) error {
		if !opts.AllowsURL(req.URL.String()) || via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fs.ErrPermission
		}
		if !sameOrigin(req.URL, via[0].URL) {
			for k := range req.Header {
				switch k {
				case "Range", "If-Match", "Accept-Encoding":
				default:
					req.Header.Del(k)
				}
			}
		}
		req.Header.Del("Referer")
		return nil
	})
	return &PluginSource{opts, client}, nil
}

func (s *PluginSource) ID() string       { return s.opts.ID }
func (s *PluginSource) Name() string     { return s.opts.Name }
func (s *PluginSource) Kind() SourceKind { return SourcePlugin }
func (s *PluginSource) Close() error     { s.client.CloseIdleConnections(); return nil }

func (s *PluginSource) normalize(e Entry, name string) Entry {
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

func (s *PluginSource) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	name, err := CleanPath(name)
	if err != nil || name == "" {
		return nil, 0, fs.ErrInvalid
	}
	stream, err := s.opts.ResolveStream(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	u, err := url.Parse(stream.URL)
	if err != nil || u.User != nil || u.Fragment != "" || !s.opts.AllowsURL(stream.URL) {
		return nil, 0, fs.ErrPermission
	}
	return httpRange(ctx, func(ctx context.Context, method string, u *url.URL, headers http.Header) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return nil, fs.ErrInvalid
		}
		for k, values := range stream.Headers {
			switch strings.ToLower(k) {
			case "host", "range", "connection", "content-length", "transfer-encoding", "proxy-authorization", "upgrade", "if-match", "accept-encoding":
				continue
			}
			for _, value := range values {
				req.Header.Add(k, value)
			}
		}
		for k, values := range headers {
			req.Header[k] = values
		}
		return doHTTP(s.client, req)
	}, u, offset, length)
}
