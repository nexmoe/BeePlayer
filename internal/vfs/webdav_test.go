package vfs

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestWebDAVListingsHeadRangeAndRedirect(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "reader" || password != "password" {
			http.Error(w, "auth", 401)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/dav/") {
			http.Redirect(w, r, strings.Replace(r.URL.Path, "/dav/", "/actual/", 1), http.StatusMovedPermanently)
			return
		}
		switch r.Method {
		case "PROPFIND":
			if !strings.Contains(r.Header.Get("Content-Type"), "application/xml") {
				t.Error("missing PROPFIND body type")
			}
			w.WriteHeader(207)
			switch r.Header.Get("Depth") {
			case "1":
				io.WriteString(w, `<d:multistatus xmlns:d="DAV:">
				  <d:response><d:href>/actual/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
				  <d:response><d:href>/actual/Movie%20%E5%BD%B1.mkv</d:href>
				    <d:propstat><d:prop><d:getcontentlength>11</d:getcontentlength><d:getlastmodified>Wed, 21 Oct 2015 07:28:00 GMT</d:getlastmodified><d:getetag>&quot;dav&quot;</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>
				    <d:propstat><d:prop><d:getcontentlength>99</d:getcontentlength></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat>
				  </d:response>
				  <d:response><d:href>Folder/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
				  <d:response><d:href>/actual/Folder/nested.mkv</d:href><d:propstat><d:prop/><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
				</d:multistatus>`)
			case "0":
				collection := ""
				if r.URL.Path == "/actual/Folder" {
					collection = "<d:resourcetype><d:collection/></d:resourcetype>"
				}
				fmt.Fprintf(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>%s</d:href><d:propstat><d:prop>%s</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`, r.URL.EscapedPath(), collection)
			default:
				t.Errorf("unexpected depth %s", r.Header.Get("Depth"))
			}
		case http.MethodHead, http.MethodGet:
			w.Header().Set("ETag", `"dav"`)
			http.ServeContent(w, r, "Movie 影.mkv", time.Time{}, strings.NewReader("hello world"))
		default:
			t.Errorf("method %s", r.Method)
		}
	})
	server := httptest.NewServer(h)
	defer server.Close()
	provider, err := NewWebDAV(WebDAVConfig{ID: "dav", URL: server.URL + "/dav", Auth: "basic", Username: "reader", Password: "password"})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	rows, err := provider.List(t.Context(), "")
	if err != nil || len(rows) != 2 || rows[0].Name != "Movie 影.mkv" || rows[0].Size != 11 || rows[0].ETag != `"dav"` || rows[0].ModTime.IsZero() || !rows[1].IsDir {
		t.Fatalf("rows %+v %v", rows, err)
	}
	if e, err := provider.Stat(t.Context(), "Folder"); err != nil || !e.IsDir {
		t.Fatalf("folder %+v %v", e, err)
	}
	info, err := provider.Stat(t.Context(), rows[0].Path)
	if err != nil || info.Size != 11 || info.ETag != `"dav"` {
		t.Fatalf("stat %+v %v", info, err)
	}
	reader, size, err := provider.OpenRange(t.Context(), rows[0].Path, 6, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	b, err := io.ReadAll(reader)
	if err != nil || size != 11 || string(b) != "wor" {
		t.Fatalf("read %q, %d, %v", b, size, err)
	}
}

func TestWebDAVDigestAndBearerCredentials(t *testing.T) {
	t.Run("digest challenge signs the requested range's URI", func(t *testing.T) {
		match := regexp.MustCompile(`([a-z]+)=(?:"([^"]*)"|([^ ,]+))`)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if auth == "" {
				w.Header().Set("WWW-Authenticate", `Digest realm="NAS", nonce="nonce-1", qop="auth,auth-int", algorithm=MD5, opaque="a,b"`)
				w.WriteHeader(401)
				return
			}
			kv := make(map[string]string)
			for _, m := range match.FindAllStringSubmatch(auth, -1) {
				kv[m[1]] = m[2] + m[3]
			}
			digest := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
			want := digest(digest("alice:NAS:secret") + ":nonce-1:00000001:" + kv["cnonce"] + ":auth:" + digest(r.Method+":"+r.URL.RequestURI()))
			if kv["username"] != "alice" || kv["uri"] != "/Movie%20A.mp4" || kv["opaque"] != "a,b" || kv["response"] != want {
				t.Errorf("Digest %q does not match %q", auth, want)
			}
			http.ServeContent(w, r, "Movie A.mp4", time.Time{}, strings.NewReader("123456"))
		}))
		defer server.Close()
		d, err := NewWebDAV(WebDAVConfig{ID: "digest", URL: server.URL, Username: "alice", Password: "secret", Auth: "digest"})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		r, _, err := d.OpenRange(t.Context(), "Movie A.mp4", 3, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil || string(b) != "456" {
			t.Fatalf("%q %v", b, err)
		}
	})
	t.Run("cross origin redirect drops bearer credentials but keeps Range", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" || r.Header.Get("Range") != "bytes=1-2" {
				t.Errorf("redirect headers %v", r.Header)
			}
			http.ServeContent(w, r, "movie.mp4", time.Time{}, strings.NewReader("abcdef"))
		}))
		defer target.Close()
		redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer private-token" {
				t.Error("missing bearer header")
			}
			http.Redirect(w, r, target.URL+"/movie.mp4", http.StatusTemporaryRedirect)
		}))
		defer redirect.Close()
		d, err := NewWebDAV(WebDAVConfig{ID: "bearer", URL: redirect.URL, BearerToken: "private-token"})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		r, _, err := d.OpenRange(t.Context(), "movie.mp4", 1, 2)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil || string(b) != "bc" {
			t.Fatalf("%q %v", b, err)
		}
	})
}
