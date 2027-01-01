package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

func endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid HTTP endpoint")
	}
	return u, nil
}

func appendURL(base *url.URL, name string) *url.URL {
	u := *base
	u.Path = strings.TrimRight(u.Path, "/") + "/" + name
	u.RawPath = ""
	return &u
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

func httpClient(input *http.Client, redirect func(*http.Request, []*http.Request) error) *http.Client {
	if input == nil {
		input = netutil.NewClient(0)
	}
	client := *input
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errors.New("invalid redirect URL")
		}
		if redirect != nil {
			if err := redirect(req, via); err != nil {
				return err
			}
		}
		if input.CheckRedirect != nil {
			return input.CheckRedirect(req, via)
		}
		return nil
	}
	return &client
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func doHTTP(client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req)
	// url.Error includes URL queries, which may contain remote credentials.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return resp, err
}

type remoteHTTPStatus int

func (code remoteHTTPStatus) Error() string       { return fmt.Sprintf("remote HTTP status %d", code) }
func (code remoteHTTPStatus) HTTPStatusCode() int { return int(code) }

func statusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		return fs.ErrNotExist
	case http.StatusForbidden, http.StatusUnauthorized:
		return fs.ErrPermission
	default:
		return remoteHTTPStatus(resp.StatusCode)
	}
}

type requestFunc func(context.Context, string, *url.URL, http.Header) (*http.Response, error)

func httpStat(ctx context.Context, request requestFunc, u *url.URL, id, name string) (Entry, error) {
	resp, err := request(ctx, http.MethodHead, u, nil)
	if err != nil {
		return Entry{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Entry{}, statusError(resp)
	}
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	e := entry(id, name, false, resp.ContentLength, modified, resp.Header.Get("ETag"))
	return e, nil
}

type rangeStream struct {
	body                       io.ReadCloser
	open                       func(offset, length int64) (io.ReadCloser, int64, int64, error)
	start, pos, end, remaining int64
}

func (r *rangeStream) Read(p []byte) (int, error) {
	if r.body == nil {
		return 0, fs.ErrClosed
	}
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if r.remaining > 0 && int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.body.Read(p)
	r.pos += int64(n)
	if r.remaining >= 0 {
		r.remaining -= int64(n)
		if err == io.EOF && r.remaining > 0 {
			err = io.ErrUnexpectedEOF
		}
	}
	return n, err
}

func (r *rangeStream) Close() error {
	if r.body == nil {
		return nil
	}
	err := r.body.Close()
	r.body = nil
	return err
}

func (r *rangeStream) Seek(offset int64, whence int) (int64, error) {
	if r.body == nil {
		return 0, fs.ErrClosed
	}
	base := int64(0)
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = r.pos
	case io.SeekEnd:
		if r.end < 0 {
			return 0, errors.New("unknown stream length")
		}
		base = r.end
	default:
		return 0, fs.ErrInvalid
	}
	if offset < -base || offset > math.MaxInt64-base {
		return 0, fs.ErrInvalid
	}
	pos := base + offset
	if pos < r.start || (r.end >= 0 && pos > r.end) {
		return 0, fs.ErrInvalid
	}
	if pos == r.pos {
		return pos, nil
	}
	n := int64(-1)
	if r.end >= 0 {
		n = r.end - pos
	}
	if n == 0 {
		r.body.Close()
		r.body, r.pos, r.remaining = io.NopCloser(strings.NewReader("")), pos, 0
		return pos, nil
	}
	b, _, remaining, err := r.open(pos, n)
	if err != nil {
		return 0, err
	}
	r.body.Close()
	r.body, r.pos, r.remaining = b, pos, remaining
	return pos, nil
}

func newRangeStream(offset, length int64, open func(int64, int64) (io.ReadCloser, int64, int64, error)) (ReadSeekCloser, int64, error) {
	if offset < 0 || length < -1 || length > math.MaxInt64-offset {
		return nil, 0, fs.ErrInvalid
	}
	body, size, remaining, err := open(offset, length)
	if err != nil {
		return nil, size, err
	}
	end := int64(-1)
	if remaining >= 0 {
		end = offset + remaining
	}
	return &rangeStream{body: body, open: open, start: offset, pos: offset, end: end, remaining: remaining}, size, nil
}

type expectedETagKey struct{}

// WithExpectedETag asks HTTP providers for a conditional read when the
// caller already knows a strong HTTP ETag. Other providers may ignore it.
func WithExpectedETag(ctx context.Context, tag string) context.Context {
	if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
		return context.WithValue(ctx, expectedETagKey{}, tag)
	}
	return ctx
}

func httpRange(ctx context.Context, request requestFunc, u *url.URL, offset, length int64) (ReadSeekCloser, int64, error) {
	return newRangeStream(offset, length, func(start, count int64) (io.ReadCloser, int64, int64, error) {
		if count == 0 {
			e, err := httpStat(ctx, request, u, "", "")
			if err == nil && e.Size >= 0 && start > e.Size {
				err = fs.ErrInvalid
			}
			return io.NopCloser(strings.NewReader("")), e.Size, 0, err
		}
		header := make(http.Header)
		header.Set("Accept-Encoding", "identity")
		if tag, ok := ctx.Value(expectedETagKey{}).(string); ok {
			header.Set("If-Match", tag)
		}
		spec := fmt.Sprintf("bytes=%d-", start)
		if count > 0 {
			spec += strconv.FormatInt(start+count-1, 10)
		}
		header.Set("Range", spec)
		resp, err := request(ctx, http.MethodGet, u, header)
		if err != nil {
			return nil, 0, 0, err
		}
		switch resp.StatusCode {
		case http.StatusPartialContent:
			a, b, size, ok := contentRange(resp.Header.Get("Content-Range"))
			if ok && a == start && (count < 0 || b-a < count) &&
				(resp.ContentLength < 0 || resp.ContentLength == b-a+1) {
				return resp.Body, size, b - a + 1, nil
			}
			err = errors.New("invalid remote Content-Range")
		case http.StatusOK:
			if start == 0 {
				n := resp.ContentLength
				if count >= 0 && (n < 0 || count < n) {
					n = count
				}
				return resp.Body, resp.ContentLength, n, nil
			}
			err = errors.New("remote server ignored Range")
		case http.StatusRequestedRangeNotSatisfiable:
			if total, parseErr := strconv.ParseInt(strings.TrimPrefix(resp.Header.Get("Content-Range"), "bytes */"), 10, 64); parseErr == nil && total == start {
				resp.Body.Close()
				return io.NopCloser(strings.NewReader("")), total, 0, nil
			}
			err = statusError(resp)
		default:
			err = statusError(resp)
		}
		resp.Body.Close()
		return nil, 0, 0, err
	})
}

func contentRange(value string) (a, b, size int64, ok bool) {
	unit, rest, found := strings.Cut(value, " ")
	span, total, slash := strings.Cut(rest, "/")
	from, to, dash := strings.Cut(span, "-")
	if !found || !slash || !dash || unit != "bytes" {
		return
	}
	var e1, e2, e3 error
	a, e1 = strconv.ParseInt(from, 10, 64)
	b, e2 = strconv.ParseInt(to, 10, 64)
	size, e3 = strconv.ParseInt(total, 10, 64)
	ok = e1 == nil && e2 == nil && e3 == nil && a >= 0 && a <= b && b < size
	return
}
