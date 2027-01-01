package plugin

import (
	"compress/flate"
	"compress/zlib"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDanmakuHTTP(t *testing.T) {
	// Given feeds served as raw DEFLATE (Bilibili) or standard zlib.
	const body = "<i><d p=\"2.5,1,25,16777215\">你好</d></i>"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		var stream io.WriteCloser
		if r.URL.Path == "/zlib" {
			stream = zlib.NewWriter(w)
		} else {
			stream, _ = flate.NewWriter(w, flate.BestSpeed)
		}
		defer stream.Close()
		if r.URL.Path == "/large" {
			_, _ = io.WriteString(stream, strings.Repeat("a", (16<<20)+1))
			return
		}
		_, _ = io.WriteString(stream, body)
	}))
	defer s.Close()
	i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{BeePlayerAPIVersion: 2, Permissions: []string{PermissionNetwork}, AllowedDomains: []string{"127.0.0.1"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	for _, path := range []string{"/raw", "/zlib"} {
		t.Run("user reads XML from "+path, func(t *testing.T) {
			// When a plugin reads the feed, then its response contains the original text.
			got, err := i.httpRequest(http.MethodGet, s.URL+path, nil)
			if err != nil || got["text"] != body {
				t.Fatalf("feed did not decode: %v", err)
			}
		})
	}
	t.Run("user is protected against oversized compressed responses", func(t *testing.T) {
		// When decompressed data exceeds the HTTP limit, then the plugin receives an error.
		if _, err := i.httpRequest(http.MethodGet, s.URL+"/large", nil); !errors.Is(err, errHTTPResponseTooLarge) {
			t.Fatalf("response limit: %v", err)
		}
	})
}
