package vfs

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

type S3Config struct {
	ID                                         string
	Endpoint                                   string
	Region                                     string
	Bucket                                     string
	Prefix                                     string
	ForcePathStyle                             bool
	PublicBaseURL                              string
	AccessKeyID, SecretAccessKey, SessionToken string
	Client                                     *http.Client
	DirectoryTTL                               time.Duration
}

type S3 struct {
	cfg          S3Config
	base, public *url.URL
	client       *http.Client
	mu           sync.Mutex
	dirs         map[string]s3Directory
}

type s3Directory struct {
	entries []Entry
	expires time.Time
}

func NewS3(cfg S3Config) (*S3, error) {
	if cfg.ID == "" || cfg.Bucket == "" || strings.ContainsAny(cfg.Bucket, "/\\:@?#% ") ||
		(cfg.AccessKeyID == "") != (cfg.SecretAccessKey == "") {
		return nil, fs.ErrInvalid
	}
	var err error
	cfg.Prefix, err = CleanPath(cfg.Prefix)
	if err != nil {
		return nil, err
	}
	regionUnspecified := cfg.Region == ""
	if regionUnspecified {
		cfg.Region = "us-east-1"
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = "https://s3." + cfg.Region + ".amazonaws.com"
	}
	base, err := endpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(base.Hostname()), ".r2.cloudflarestorage.com") {
		if regionUnspecified {
			cfg.Region = "auto"
		}
		cfg.ForcePathStyle = true
	}
	if cfg.ForcePathStyle {
		base = appendURL(base, cfg.Bucket)
	} else {
		host := cfg.Bucket + "." + base.Hostname()
		if port := base.Port(); port != "" {
			host = net.JoinHostPort(host, port)
		}
		base.Host = host
	}
	var public *url.URL
	if cfg.PublicBaseURL != "" {
		public, err = endpoint(cfg.PublicBaseURL)
		if err != nil {
			return nil, err
		}
	}
	if cfg.DirectoryTTL == 0 {
		cfg.DirectoryTTL = 5 * time.Second
	}
	return &S3{cfg: cfg, base: base, public: public, client: httpClient(cfg.Client, noRedirect), dirs: make(map[string]s3Directory)}, nil
}

func (s *S3) ID() string       { return s.cfg.ID }
func (s *S3) Kind() SourceKind { return SourceS3 }
func (s *S3) Close() error     { s.client.CloseIdleConnections(); return nil }

func (s *S3) request(signed bool) requestFunc {
	return func(ctx context.Context, method string, u *url.URL, headers http.Header) (*http.Response, error) {
		target := *u
		target.RawPath = awsEscape(target.Path, true)
		req, err := http.NewRequestWithContext(ctx, method, target.String(), nil)
		if err != nil {
			return nil, fs.ErrInvalid
		}
		if headers != nil {
			req.Header = headers.Clone()
		}
		if signed && s.cfg.AccessKeyID != "" {
			signS3(req, s.cfg.Region, s.cfg.AccessKeyID, s.cfg.SecretAccessKey, s.cfg.SessionToken, time.Now())
		}
		return doHTTP(s.client, req)
	}
}

func (s *S3) key(name string) string {
	if s.cfg.Prefix == "" {
		return name
	}
	if name == "" {
		return s.cfg.Prefix
	}
	return s.cfg.Prefix + "/" + name
}

func (s *S3) object(name string) (*url.URL, bool) {
	if s.public != nil {
		return appendURL(s.public, s.key(name)), false
	}
	return appendURL(s.base, s.key(name)), true
}

func (s *S3) List(ctx context.Context, name string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	cached, ok := s.dirs[name]
	s.mu.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return append([]Entry(nil), cached.entries...), nil
	}
	entries, err := s.list(ctx, name)
	if err != nil {
		return nil, err
	}
	if s.cfg.DirectoryTTL > 0 {
		s.mu.Lock()
		if len(s.dirs) >= 128 {
			var oldest string
			var expiry time.Time
			for k, d := range s.dirs {
				if expiry.IsZero() || d.expires.Before(expiry) {
					oldest, expiry = k, d.expires
				}
			}
			delete(s.dirs, oldest)
		}
		s.dirs[name] = s3Directory{append([]Entry(nil), entries...), time.Now().Add(s.cfg.DirectoryTTL)}
		s.mu.Unlock()
	}
	return entries, nil
}

type s3ListPage struct {
	Truncated bool     `xml:"IsTruncated"`
	Next      string   `xml:"NextContinuationToken"`
	Prefixes  []string `xml:"CommonPrefixes>Prefix"`
	Contents  []struct {
		Key          string
		ETag         string
		Size         int64
		LastModified time.Time
	}
}

func (s *S3) list(ctx context.Context, name string) ([]Entry, error) {
	prefix := s.key(name)
	if prefix != "" {
		prefix += "/"
	}
	var out []Entry
	seen := make(map[string]bool)
	tokens := make(map[string]bool)
	query := url.Values{"list-type": {"2"}, "delimiter": {"/"}, "prefix": {prefix}}
	for {
		u := *s.base
		u.RawQuery = awsQuery(query)
		resp, err := s.request(true)(ctx, http.MethodGet, &u, nil)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, statusError(resp)
		}
		var page s3ListPage
		err = xml.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, dir := range page.Prefixes {
			child := strings.TrimSuffix(strings.TrimPrefix(dir, prefix), "/")
			if !strings.HasPrefix(dir, prefix) || !validS3Child(child) || seen["d:"+child] {
				continue
			}
			seen["d:"+child] = true
			out = append(out, entry(s.ID(), path.Join(name, child), true, 0, time.Time{}, ""))
		}
		for _, object := range page.Contents {
			child := strings.TrimPrefix(object.Key, prefix)
			if !strings.HasPrefix(object.Key, prefix) || !validS3Child(child) || seen["f:"+child] {
				continue
			}
			seen["f:"+child] = true
			out = append(out, entry(s.ID(), path.Join(name, child), false, object.Size, object.LastModified, object.ETag))
		}
		if !page.Truncated {
			return out, nil
		}
		if page.Next == "" || tokens[page.Next] {
			return nil, errors.New("invalid S3 continuation token")
		}
		tokens[page.Next] = true
		query.Set("continuation-token", page.Next)
	}
}

func validS3Child(child string) bool {
	clean, err := CleanPath(child)
	return err == nil && clean != "" && clean == child && !strings.Contains(child, "/")
}

func (s *S3) Stat(ctx context.Context, name string) (Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return Entry{}, err
	}
	if name == "" {
		return entry(s.ID(), name, true, 0, time.Time{}, ""), nil
	}
	u, signed := s.object(name)
	e, err := httpStat(ctx, s.request(signed), u, s.ID(), name)
	if !errors.Is(err, fs.ErrNotExist) {
		return e, err
	}
	rows, listErr := s.List(ctx, path.Dir(name))
	if listErr != nil {
		return Entry{}, listErr
	}
	for _, row := range rows {
		if row.IsDir && row.Path == name {
			return row, nil
		}
	}
	return Entry{}, err
}

func (s *S3) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	name, err := CleanPath(name)
	if err != nil || name == "" {
		return nil, 0, fs.ErrInvalid
	}
	u, signed := s.object(name)
	return httpRange(ctx, s.request(signed), u, offset, length)
}

// ListFresh bypasses the browsing cache when a consumer needs to observe
// objects created by other clients, such as device sync snapshots.
func (s *S3) ListFresh(ctx context.Context, name string) ([]Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	return s.list(ctx, name)
}

// OpenPrivateRange reads through the bucket API rather than a configured public
// media endpoint.
func (s *S3) OpenPrivateRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	name, err := CleanPath(name)
	if err != nil || name == "" {
		return nil, 0, fs.ErrInvalid
	}
	return httpRange(ctx, s.request(true), appendURL(s.base, s.key(name)), offset, length)
}
