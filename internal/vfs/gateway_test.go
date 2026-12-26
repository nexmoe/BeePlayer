package vfs

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGatewayEndToEndRangeReconnectAndSubtitles(t *testing.T) {
	const name = "Movie #1.mkv"
	const auth = "secret-bearer"
	media := bytes.Repeat([]byte("abcdefghij"), 400000)
	var mu sync.Mutex
	var opens []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+auth {
			t.Error("upstream authentication lost")
		}
		if r.Method == "PROPFIND" {
			w.WriteHeader(207)
			if r.Header.Get("Depth") == "1" {
				fmt.Fprint(w, `<multistatus xmlns="DAV:"><response><href>/Movie%20%231.en.srt</href><propstat><status>HTTP/1.1 200 OK</status><prop><getcontentlength>4</getcontentlength></prop></propstat></response></multistatus>`)
			} else {
				fmt.Fprintf(w, `<multistatus xmlns="DAV:"><response><href>%s</href><propstat><status>HTTP/1.1 200 OK</status><prop/></propstat></response></multistatus>`, r.URL.EscapedPath())
			}
			return
		}
		w.Header().Set("ETag", `"track"`)
		if r.URL.Path == "/Movie #1.en.srt" {
			http.ServeContent(w, r, "track.srt", time.Time{}, strings.NewReader("text"))
			return
		}
		if r.URL.Path != "/"+name {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			spec := r.Header.Get("Range")
			mu.Lock()
			first := len(opens) == 0
			opens = append(opens, spec)
			mu.Unlock()
			if first {
				if spec != "bytes=0-1048575" {
					t.Errorf("unexpected first block %q", spec)
				}
				w.Header().Set("Content-Length", "1048576")
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-1048575/%d", len(media)))
				w.WriteHeader(206)
				w.Write(media[:17])
				return // truncated upstream response
			}
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(media))
	}))
	defer server.Close()
	provider, err := NewWebDAV(WebDAVConfig{ID: "dav", URL: server.URL, BearerToken: auth})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	g, err := NewGateway()
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	stream, err := g.Open(t.Context(), provider, name)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	u, _ := url.Parse(stream.URL)
	if u.Hostname() != "127.0.0.1" || u.RawQuery != "" || !strings.HasSuffix(u.Path, ".mkv") || strings.Contains(stream.URL, auth) ||
		len(strings.Split(u.Path, "/")[2]) != 22 {
		t.Fatalf("unsafe stream URL %s", stream.URL)
	}
	request := func(method, rangeValue string) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, stream.URL, nil)
		req.Header.Set("Range", rangeValue)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	r := request(http.MethodHead, "")
	r.Body.Close()
	if r.StatusCode != 200 || r.ContentLength != int64(len(media)) || r.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("HEAD %v", r)
	}
	r = request(http.MethodGet, "bytes=4-31")
	b, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil || r.StatusCode != 206 || r.Header.Get("Content-Range") != fmt.Sprintf("bytes 4-31/%d", len(media)) || !bytes.Equal(b, media[4:32]) {
		t.Fatalf("partial request status=%d range=%s body=%q err=%v", r.StatusCode, r.Header.Get("Content-Range"), b, err)
	}
	mu.Lock()
	reopened := slices.Contains(opens, "bytes=17-1048575")
	mu.Unlock()
	if !reopened {
		t.Fatal("gateway did not reconnect at the missing byte")
	}
	r = request(http.MethodGet, "bytes=0-2,-3")
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/byteranges" || r.StatusCode != 206 {
		t.Fatalf("multipart %s %d %v", typ, r.StatusCode, err)
	}
	multi := multipart.NewReader(r.Body, params["boundary"])
	for _, want := range []string{"abc", "hij"} {
		part, err := multi.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(part)
		if err != nil || string(b) != want {
			t.Fatalf("multipart body %q %v", b, err)
		}
	}
	r.Body.Close()
	r = request(http.MethodGet, "bytes="+strconv.Itoa(len(media)+1)+"-")
	r.Body.Close()
	if r.StatusCode != 416 || r.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", len(media)) {
		t.Fatalf("invalid range %v", r)
	}
	sidecars, err := g.OpenSidecars(t.Context(), provider, name)
	if err != nil || len(sidecars) != 1 {
		t.Fatalf("sidecars %v %v", sidecars, err)
	}
	defer sidecars[0].Close()
	if !strings.HasSuffix(sidecars[0].URL, ".srt") {
		t.Fatal(sidecars[0].URL)
	}
	r, err = http.Get(sidecars[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	b, err = io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil || string(b) != "text" {
		t.Fatalf("subtitle read %q %v", b, err)
	}
	stream.Close()
	r = request(http.MethodGet, "")
	r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatalf("closed session status %d", r.StatusCode)
	}
}

func TestLocalPathsAndRootEscape(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "a"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "movie.mkv"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal("", root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	e, err := l.Stat(t.Context(), "/a//./movie.mkv")
	if err != nil || e.Path != "a/movie.mkv" || e.Size != 5 || l.ID() != "local" {
		t.Fatalf("stat %+v %v", e, err)
	}
	for _, p := range []string{"../escape", "a/../movie", "a\\movie", "a/\x00movie"} {
		if _, err := l.Stat(t.Context(), p); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err == nil {
		if _, _, err := l.OpenRange(t.Context(), "link", 0, -1); err == nil {
			t.Error("escaped root through symlink")
		}
	}
	stream, total, err := l.OpenRange(t.Context(), e.Path, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	b, err := io.ReadAll(stream)
	if err != nil || total != 5 || string(b) != "ell" {
		t.Fatalf("%q %d %v", b, total, err)
	}
}
