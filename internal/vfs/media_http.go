package vfs

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

type mediaHTTP struct {
	base    *url.URL
	client  *http.Client
	headers http.Header
}

func newMediaHTTP(base *url.URL, client *http.Client, headers http.Header) mediaHTTP {
	return mediaHTTP{base, httpClient(client, func(req *http.Request, via []*http.Request) error {
		first := via[0].URL
		if first.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("refusing media server TLS downgrade")
		}
		if !sameOrigin(req.URL, first) {
			safe := make(http.Header)
			for _, key := range []string{"Range", "Accept-Encoding", "If-Match"} {
				if value := req.Header.Get(key); value != "" {
					safe.Set(key, value)
				}
			}
			req.Header = safe
		}
		return nil
	}), headers}
}

func (m mediaHTTP) request(ctx context.Context, method string, u *url.URL, h http.Header) (*http.Response, error) {
	return m.send(ctx, method, u, h, nil)
}

func (m mediaHTTP) send(ctx context.Context, method string, u *url.URL, h http.Header, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, fs.ErrInvalid
	}
	if h != nil {
		req.Header = h.Clone()
	}
	if sameOrigin(u, m.base) {
		for key, values := range m.headers {
			req.Header[key] = values
		}
	}
	return doHTTP(m.client, req)
}

func (m mediaHTTP) json(ctx context.Context, method, route string, query url.Values, input, output any) error {
	u := appendURL(m.base, route)
	u.RawQuery = query.Encode()
	h := http.Header{"Accept": {"application/json"}}
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		h.Set("Content-Type", "application/json")
		body = bytes.NewReader(data)
	}
	resp, err := m.send(ctx, method, u, h, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError(resp)
	}
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(output)
}

// Media file and subtitle paths are opaque VFS addresses. The filename
// suffix guides consumers without exposing the upstream request URL.
func mediaFilename(title, extension string) string {
	title = strings.Map(func(r rune) rune {
		if r < 32 || r == '/' || r == '\\' || r == '?' || r == '#' {
			return '_'
		}
		return r
	}, title)
	title = strings.TrimSpace(title)
	if title == "" || title == "." || title == ".." {
		title = "media"
	}
	extension = strings.TrimPrefix(strings.ToLower(extension), ".")
	if !validServerID(extension) || strings.ContainsAny(extension, "._-") {
		extension = ""
	}
	if extension != "" {
		if strings.EqualFold(path.Ext(title), "."+extension) {
			return title
		}
		return title + "." + extension
	}
	return title
}

func validServerID(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func splitMediaPath(name string) ([]string, error) {
	clean, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	if clean == "" {
		return nil, nil
	}
	return strings.Split(clean, "/"), nil
}

func segmentItemID(name string) (string, error) {
	parts, err := splitMediaPath(name)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) ||
		len(parts) > 1 && parts[1] != "version" {
		return "", fs.ErrInvalid
	}
	return parts[0], nil
}

func normalizeSegments(segments []MediaSegment) []MediaSegment {
	segments = slices.DeleteFunc(segments, func(s MediaSegment) bool {
		return !(s.StartSec >= 0 && s.EndSec > s.StartSec) || math.IsInf(s.EndSec, 0)
	})
	slices.SortStableFunc(segments, func(a, b MediaSegment) int { return cmp.Compare(a.StartSec, b.StartSec) })
	return segments
}

func mediaTime(seconds float64, units int64) (int64, error) {
	if math.IsNaN(seconds) || seconds < 0 || seconds >= float64(math.MaxInt64)/float64(units) {
		return 0, fs.ErrInvalid
	}
	return int64(seconds * float64(units)), nil
}

func mediaStat(ctx context.Context, request requestFunc, u *url.URL, id, name string, knownSize int64) (Entry, error) {
	e, err := httpStat(ctx, request, u, id, name)
	if err == nil && e.Size >= 0 {
		return e, nil
	}
	resp, getErr := request(ctx, http.MethodGet, u, http.Header{"Range": {"bytes=0-0"}, "Accept-Encoding": {"identity"}})
	if getErr != nil {
		return Entry{}, getErr
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		a, b, total, ok := contentRange(resp.Header.Get("Content-Range"))
		if !ok || a != 0 || b != 0 {
			return Entry{}, errors.New("invalid media probe Content-Range")
		}
		knownSize = total
	case http.StatusOK:
		if resp.ContentLength >= 0 {
			knownSize = resp.ContentLength
		}
	case http.StatusRequestedRangeNotSatisfiable:
		if resp.Header.Get("Content-Range") != "bytes */0" {
			return Entry{}, statusError(resp)
		}
		knownSize = 0
	default:
		return Entry{}, statusError(resp)
	}
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return entry(id, name, false, knownSize, modified, resp.Header.Get("ETag")), nil
}

type mediaCache[T any] struct {
	mu     sync.Mutex
	values map[string]mediaCacheValue[T]
}
type mediaCacheValue[T any] struct {
	value  T
	expiry time.Time
}

func (m *mediaCache[T]) get(key string) (T, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	return v.value, ok && time.Now().Before(v.expiry)
}
func (m *mediaCache[T]) set(key string, value T) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil || len(m.values) >= 128 {
		m.values = make(map[string]mediaCacheValue[T])
	}
	m.values[key] = mediaCacheValue[T]{value, time.Now().Add(30 * time.Second)}
}
