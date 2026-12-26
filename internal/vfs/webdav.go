package vfs

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type WebDAVConfig struct {
	ID, URL, Username, Password, BearerToken string
	// Auth is "basic", "digest", "bearer", or empty for automatic selection.
	Auth   string
	Client *http.Client
}

type WebDAV struct {
	cfg    WebDAVConfig
	base   *url.URL
	client *http.Client
}

func NewWebDAV(cfg WebDAVConfig) (*WebDAV, error) {
	base, err := endpoint(cfg.URL)
	if err != nil {
		return nil, err
	}
	switch cfg.Auth {
	case "", "basic", "digest", "bearer":
	default:
		return nil, fs.ErrInvalid
	}
	if cfg.Auth == "" && cfg.BearerToken != "" {
		cfg.Auth = "bearer"
	}
	return &WebDAV{cfg, base, httpClient(cfg.Client, noRedirect)}, nil
}

func (d *WebDAV) ID() string       { return d.cfg.ID }
func (d *WebDAV) Kind() SourceKind { return SourceWebDAV }
func (d *WebDAV) Close() error     { d.client.CloseIdleConnections(); return nil }

const davProperties = `<?xml version="1.0"?><propfind xmlns="DAV:"><prop><displayname/><resourcetype/><getcontentlength/><getlastmodified/><getetag/></prop></propfind>`

func (d *WebDAV) request(ctx context.Context, method string, u *url.URL, headers http.Header) (*http.Response, error) {
	return d.send(ctx, method, u, headers, nil, 0)
}

func (d *WebDAV) send(ctx context.Context, method string, u *url.URL, headers http.Header, payload io.ReaderAt, size int64) (*http.Response, error) {
	for redirects := 0; redirects < 10; redirects++ {
		send := func(auth string) (*http.Response, error) {
			var body io.Reader
			if method == "PROPFIND" {
				body = strings.NewReader(davProperties)
			} else if payload != nil && size > 0 {
				body = io.NewSectionReader(payload, 0, size)
			}
			req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
			if err != nil {
				return nil, fs.ErrInvalid
			}
			if headers != nil {
				req.Header = headers.Clone()
			}
			if method == "PROPFIND" {
				req.Header.Set("Content-Type", "application/xml; charset=utf-8")
			}
			if payload != nil {
				req.ContentLength = size
			}
			if sameOrigin(u, d.base) {
				switch {
				case auth != "":
					req.Header.Set("Authorization", auth)
				case d.cfg.Auth == "bearer":
					req.Header.Set("Authorization", "Bearer "+d.cfg.BearerToken)
				case d.cfg.Auth != "digest" && d.cfg.Username != "":
					req.SetBasicAuth(d.cfg.Username, d.cfg.Password)
				}
			}
			return doHTTP(d.client, req)
		}
		resp, err := send("")
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized && sameOrigin(u, d.base) &&
			(d.cfg.Auth == "" || d.cfg.Auth == "digest") && d.cfg.Username != "" {
			for _, challenge := range resp.Header.Values("WWW-Authenticate") {
				auth, ok := digestAuth(challenge, method, u.RequestURI(), d.cfg.Username, d.cfg.Password)
				if !ok {
					continue
				}
				resp.Body.Close()
				resp, err = send(auth)
				if err != nil {
					return nil, err
				}
				break
			}
		}
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
			next, err := resp.Location()
			resp.Body.Close()
			if err != nil || next.User != nil || (next.Scheme != "http" && next.Scheme != "https") ||
				(u.Scheme == "https" && next.Scheme != "https") ||
				(payload != nil && (!sameOrigin(next, d.base) || next.RawQuery != "" || resp.StatusCode == 303)) {
				return nil, errors.New("invalid WebDAV redirect")
			}
			u = next
		default:
			return resp, nil
		}
	}
	return nil, errors.New("too many WebDAV redirects")
}

func digestAuth(challenge, method, uri, user, password string) (string, bool) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(challenge), " ")
	if !strings.EqualFold(scheme, "Digest") {
		return "", false
	}
	params := make(map[string]string)
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimLeft(rest, ", \t") {
		key, value, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		value = strings.TrimSpace(value)
		var param string
		if strings.HasPrefix(value, `"`) {
			var quoted strings.Builder
			i := 1
			for ; i < len(value) && value[i] != '"'; i++ {
				if value[i] == '\\' && i+1 < len(value) {
					i++
				}
				quoted.WriteByte(value[i])
			}
			if i == len(value) {
				return "", false
			}
			param, rest = quoted.String(), value[i+1:]
		} else {
			param, rest, _ = strings.Cut(value, ",")
		}
		params[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(param)
	}
	realm, nonce, algorithm := params["realm"], params["nonce"], params["algorithm"]
	if nonce == "" {
		return "", false
	}
	if algorithm == "" {
		algorithm = "MD5"
	}
	hash := func(value string) string {
		data := []byte(value)
		switch strings.TrimSuffix(strings.ToUpper(algorithm), "-SESS") {
		case "MD5":
			result := md5.Sum(data)
			return hex.EncodeToString(result[:])
		case "SHA-256":
			result := sha256.Sum256(data)
			return hex.EncodeToString(result[:])
		case "SHA-512-256":
			result := sha512.Sum512_256(data)
			return hex.EncodeToString(result[:])
		default:
			return ""
		}
	}
	ha1 := hash(user + ":" + realm + ":" + password)
	if ha1 == "" {
		return "", false
	}
	qop := ""
	for q := range strings.SplitSeq(params["qop"], ",") {
		if strings.TrimSpace(q) == "auth" {
			qop = "auth"
			break
		}
	}
	if params["qop"] != "" && qop == "" {
		return "", false
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", false
	}
	cnonce := hex.EncodeToString(random[:])
	session := strings.HasSuffix(strings.ToUpper(algorithm), "-SESS")
	if session {
		ha1 = hash(ha1 + ":" + nonce + ":" + cnonce)
	}
	ha2 := hash(method + ":" + uri)
	input := ha1 + ":" + nonce + ":"
	if qop != "" {
		input += "00000001:" + cnonce + ":" + qop + ":"
	}
	quote := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	auth := "Digest username=" + quote(user) + ", realm=" + quote(realm) + ", nonce=" + quote(nonce) + ", uri=" + quote(uri) + ", algorithm=" + algorithm + ", response=" + quote(hash(input+ha2))
	if opaque := params["opaque"]; opaque != "" {
		auth += ", opaque=" + quote(opaque)
	}
	if qop != "" {
		auth += ", qop=auth, nc=00000001"
	}
	if session || qop != "" {
		auth += ", cnonce=" + quote(cnonce)
	}
	return auth, true
}

type davResponse struct {
	Href  string `xml:"href"`
	Props []struct {
		Status string `xml:"status"`
		Prop   struct {
			DisplayName string    `xml:"displayname"`
			Collection  *struct{} `xml:"resourcetype>collection"`
			Length      string    `xml:"getcontentlength"`
			Modified    string    `xml:"getlastmodified"`
			ETag        string    `xml:"getetag"`
		} `xml:"prop"`
	} `xml:"propstat"`
}

func (d *WebDAV) propfind(ctx context.Context, name, depth string) ([]Entry, error) {
	target := appendURL(d.base, name)
	resp, err := d.request(ctx, "PROPFIND", target, http.Header{"Depth": {depth}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, statusError(resp)
	}
	var document struct {
		Responses []davResponse `xml:"response"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("WebDAV directory response too large")
	}
	if err := xml.NewDecoder(bytes.NewReader(data)).Decode(&document); err != nil {
		return nil, err
	}
	actual := resp.Request.URL
	prefix := strings.TrimRight(actual.Path, "/")
	resolver := *actual
	resolver.Path, resolver.RawPath = prefix+"/", ""
	out := make([]Entry, 0, len(document.Responses))
	seen := make(map[string]bool)
	for _, row := range document.Responses {
		href, err := resolver.Parse(strings.TrimSpace(row.Href))
		if err != nil || !sameOrigin(actual, href) {
			continue
		}
		hrefPath := strings.TrimRight(href.Path, "/")
		entryPath := name
		switch depth {
		case "0":
			if hrefPath != prefix {
				continue
			}
		case "1":
			child, ok := strings.CutPrefix(hrefPath, prefix+"/")
			clean, err := CleanPath(child)
			if !ok || err != nil || clean == "" || clean != child || strings.Contains(child, "/") {
				continue
			}
			entryPath = path.Join(name, child)
		}
		if seen[entryPath] {
			continue
		}
		e := entry(d.ID(), entryPath, false, -1, time.Time{}, "")
		var success bool
		for _, props := range row.Props {
			if !strings.Contains(props.Status, " 200 ") {
				continue
			}
			success = true
			p := props.Prop
			e.IsDir = e.IsDir || p.Collection != nil
			if n, err := strconv.ParseInt(p.Length, 10, 64); err == nil {
				e.Size = n
			}
			if modified, err := http.ParseTime(p.Modified); err == nil {
				e.ModTime = modified
			}
			if p.ETag != "" {
				e.ETag = p.ETag
			}
		}
		if success {
			seen[entryPath] = true
			if e.IsDir {
				e.MediaKind = ""
			}
			out = append(out, e)
		}
	}
	return out, nil
}

func (d *WebDAV) List(ctx context.Context, name string) ([]Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	return d.propfind(ctx, name, "1")
}

func (d *WebDAV) Stat(ctx context.Context, name string) (Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return Entry{}, err
	}
	e, headErr := httpStat(ctx, d.request, appendURL(d.base, name), d.ID(), name)
	rows, propErr := d.propfind(ctx, name, "0")
	if propErr == nil && len(rows) > 0 {
		prop := rows[0]
		if prop.IsDir || headErr != nil {
			return prop, nil
		}
		if e.Size < 0 {
			e.Size = prop.Size
		}
		if e.ETag == "" {
			e.ETag = prop.ETag
		}
		if e.ModTime.IsZero() {
			e.ModTime = prop.ModTime
		}
		return e, nil
	}
	if headErr == nil {
		return e, nil
	}
	if propErr != nil && !errors.Is(propErr, fs.ErrNotExist) {
		return Entry{}, propErr
	}
	return Entry{}, headErr
}

func (d *WebDAV) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, 0, err
	}
	return httpRange(ctx, d.request, appendURL(d.base, name), offset, length)
}
