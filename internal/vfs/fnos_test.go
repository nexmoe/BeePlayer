package vfs

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFnOSCompatibilityConnectionAndDirectPlay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("X-Emby-Authorization"), `DeviceId="test-device"`) {
			t.Error("missing playback device identity")
		}
		if r.URL.Path != "/prefix/Users/AuthenticateByName" && r.Header.Get("X-Emby-Token") != "session-token" {
			t.Error("missing authenticated compatibility request")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/prefix/Users/AuthenticateByName":
			var credentials map[string]string
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&credentials) != nil ||
				credentials["username"] != "tester" || credentials["pw"] != "test-password" {
				t.Error("incorrect fnOS login request")
			}
			fmt.Fprint(w, `{"AccessToken":"session-token","User":{"Id":"user-1","Name":"tester"}}`)
		case "/prefix/UserViews":
			fmt.Fprint(w, `{"Items":[{"Id":"lib","Name":"电视剧","CollectionType":"tvshows"}]}`)
		case "/prefix/Items":
			if r.URL.Query().Get("ParentId") != "lib" {
				t.Error("missing library ID")
			}
			fmt.Fprint(w, `{"Items":[{"Id":"show","Name":"剧集","Type":"Series"}],"TotalRecordCount":1}`)
		case "/prefix/Shows/show/Seasons":
			fmt.Fprint(w, `{"Items":[{"Id":"season","Name":"第一季","Type":"Season"}]}`)
		case "/prefix/Shows/show/Episodes":
			if r.URL.Query().Get("seasonId") != "season" {
				t.Error("missing season ID")
			}
			fmt.Fprint(w, `{"Items":[{"Id":"file-1","Name":"第一集","Type":"Episode","MediaType":"Video"}]}`)
		case "/prefix/Items/file-1":
			fmt.Fprint(w, `{"Id":"file-1","Name":"第一集","Type":"Episode","MediaType":"Video","MediaSources":[{"Id":"media-1","Container":"mp4","Size":4}]}`)
		case "/prefix/Videos/file-1/stream":
			q := r.URL.Query()
			if q.Get("Static") != "true" || q.Get("MediaSourceId") != "media-1" || q.Get("DeviceId") != "test-device" {
				t.Error("incorrect direct play URL")
			}
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "video.mp4", time.Time{}, strings.NewReader("data"))
		default:
			t.Errorf("unexpected compatibility path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := t.Context()
	login, err := AuthenticateJellyfin(ctx, SourceFnOS, server.URL+"/prefix", "tester", "test-password", "test-device", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewFnOS(JellyfinConfig{ID: "fnos", URL: server.URL + "/prefix", UserID: login.UserID, Token: login.AccessToken, DeviceID: "test-device", Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, level := range []struct{ parent, want string }{{"", "lib"}, {"lib", "show"}, {"show", "season"}, {"season", "file-1"}} {
		rows, err := provider.List(ctx, level.parent)
		if err != nil || len(rows) != 1 || rows[0].Path != level.want {
			t.Fatalf("list %q: %+v, %v", level.parent, rows, err)
		}
	}
	r, _, err := provider.OpenRange(ctx, "file-1", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "at" {
		t.Fatalf("direct stream: %q, %v", data, err)
	}
}
