package vfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUGREENMediaLibraryDirectPlay(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("X-Emby-Authorization"), `DeviceId="test-device"`) {
			t.Error("missing playback device identity")
		}
		if r.URL.Path != "/Users/AuthenticateByName" && r.Header.Get("X-Emby-Token") != "media-token" {
			t.Errorf("missing token on %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /Users/AuthenticateByName":
			var credentials map[string]string
			if json.NewDecoder(r.Body).Decode(&credentials) != nil || credentials["Username"] != "viewer" || credentials["Pw"] != "library-password" {
				t.Error("incorrect media library credentials")
			}
			fmt.Fprint(w, `{"AccessToken":"media-token","User":{"Id":"user","Name":"viewer"}}`)
		case "GET /Users/user/Views":
			fmt.Fprint(w, `{"Items":[{"Id":"library","Name":"电视剧","CollectionType":"tvshows"}]}`)
		case "GET /Users/user/Items":
			q := r.URL.Query()
			if q.Get("ParentId") != "library" || !strings.Contains(q.Get("Fields"), "ImageTags") {
				t.Error("missing library or artwork request")
			}
			fmt.Fprint(w, `{"Items":[{"Id":"show","Name":"剧集","Type":"Series"}]}`)
		case "GET /Shows/show/Seasons":
			fmt.Fprint(w, `{"Items":[{"Id":"season","Name":"第一季","Type":"Season"}]}`)
		case "GET /Shows/show/Episodes":
			if r.URL.Query().Get("SeasonId") != "season" {
				t.Error("missing season ID")
			}
			fmt.Fprint(w, `{"Items":[{"Id":"episode","Name":"第二集","Type":"Episode","MediaType":"Video","ParentIndexNumber":1,"IndexNumber":2}]}`)
		case "GET /Users/user/Items/episode":
			fmt.Fprint(w, `{"MediaSources":[{"Id":"original","Container":"mkv","Size":8}]}`)
		case "GET /Videos/episode/stream":
			q := r.URL.Query()
			if q.Get("Static") != "true" || q.Get("MediaSourceId") != "original" || q.Has("MaxStreamingBitrate") {
				t.Error("expected direct play")
			}
			if r.Header.Get("Range") != "bytes=2-4" {
				t.Errorf("unexpected request range %q", r.Header.Get("Range"))
			}
			w.Header().Set("Content-Type", "video/x-matroska")
			http.ServeContent(w, r, "episode.mkv", time.Time{}, strings.NewReader("abcdefgh"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ctx := t.Context()
	login, err := AuthenticateJellyfin(ctx, SourceUGREEN, server.URL, "viewer", "library-password", "test-device", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewNASMedia(JellyfinConfig{
		ID: "nas", URL: server.URL, Client: server.Client(), DeviceID: "test-device",
		UserID: login.UserID, Token: login.AccessToken, MaxBitrateMbps: 5,
	}, SourceUGREEN)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if provider.Kind() != SourceUGREEN {
		t.Fatalf("unexpected source kind %q", provider.Kind())
	}
	parent := ""
	for _, want := range []string{"library", "show", "season", "episode"} {
		rows, err := provider.List(ctx, parent)
		if err != nil || len(rows) != 1 || rows[0].Path != want || rows[0].IsDir != (want != "episode") {
			t.Fatalf("list %q: %+v, %v", parent, rows, err)
		}
		parent = rows[0].Path
	}
	stream, size, err := provider.OpenRange(ctx, "episode", 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil || size != 8 || string(data) != "cde" {
		t.Fatalf("direct stream %q, size %d, %v", data, size, err)
	}
	if err := provider.ReportProgress(ctx, "episode", 5, 50, false); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("reporting progress: %v", err)
	}
	if err := provider.MarkWatched(ctx, "episode", true); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("marking watched: %v", err)
	}
}

func TestUGREENMediaSourceURLs(t *testing.T) {
	const token = "private-media-token"
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "" || r.Header.Get("X-Emby-Authorization") != "" || r.URL.RawQuery != "sig=cdn" {
			t.Error("unexpected credentials on external stream")
		}
		http.ServeContent(w, r, "cdn.mp4", time.Time{}, strings.NewReader("remote"))
	}))
	defer cdn.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != token {
			t.Error("missing token on NAS request")
		}
		switch r.URL.Path {
		case "/proxy/emby/Users/user/Items/local":
			fmt.Fprint(w, `{"MediaSources":[{"Id":"src","DirectStreamUrl":"/stream/part%2F1?sig=a%2Bb","Url":"/unused"}]}`)
		case "/proxy/emby/Users/user/Items/remote":
			fmt.Fprintf(w, `{"MediaSources":[{"Id":"src","Url":%q}]}`, cdn.URL+"/stream?sig=cdn")
		case "/proxy/stream/part/1":
			if r.URL.EscapedPath() != "/proxy/stream/part%2F1" || r.URL.RawQuery != "sig=a%2Bb" {
				t.Error("signed stream URL changed")
			}
			http.ServeContent(w, r, "local.mp4", time.Time{}, strings.NewReader("local"))
		default:
			t.Errorf("unexpected NAS request %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider, err := NewNASMedia(JellyfinConfig{
		URL: server.URL + "/proxy/emby", UserID: "user", Token: token, Client: server.Client(),
	}, SourceUGREEN)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, id := range []string{"local", "remote"} {
		stream, _, err := provider.OpenRange(t.Context(), id, 0, -1)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(stream)
		stream.Close()
		if err != nil || string(data) != id {
			t.Errorf("stream %q: %q, %v", id, data, err)
		}
	}
}

func TestUGREENRejectInvalidStreams(t *testing.T) {
	provider, err := NewNASMedia(JellyfinConfig{URL: "nas.local", UserID: "user", Token: "media-token"}, SourceUGREEN)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, raw := range []string{
		"file:///movie.mp4", "//cdn.test/file", "https:opaque", "http://NAS.local:8080/file",
		"http://nas.local./file", "https://user:password@cdn.test/file", "https://host:65536/file",
		"%2e%2e/file", "/a/../b", "https://cdn.test/movie?api_key=media%2Dtoken",
	} {
		if target, err := provider.nasDirectStream(jellySource{DirectStreamUrl: raw}); err == nil || target != nil {
			t.Errorf("accepted invalid stream %q", raw)
		}
	}
}
