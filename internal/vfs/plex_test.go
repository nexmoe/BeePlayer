package vfs

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPlexPINServersSectionsVersionsAndPlayback(t *testing.T) {
	ctx := t.Context()
	const token = "plex-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Client-Identifier") != "installation" {
			t.Error("missing Plex client identifier")
		}
		if !strings.HasPrefix(r.URL.Path, "/api/v2/pins") && r.Header.Get("X-Plex-Token") != token {
			t.Errorf("missing token for %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v2/pins":
			if r.Method != http.MethodPost || r.URL.Query().Get("strong") != "true" {
				t.Errorf("invalid create PIN %s %s", r.Method, r.URL)
			}
			fmt.Fprint(w, `{"id":123,"code":"a+b","expiresIn":120}`)
		case "/api/v2/pins/123":
			fmt.Fprintf(w, `{"id":123,"code":"a+b","authToken":%q}`, token)
		case "/api/v2/resources":
			fmt.Fprint(w, `[{"name":"NAS","clientIdentifier":"server","provides":"server","owned":true,"accessToken":"server-token","connections":[{"uri":"https://nas.local:32400","local":true}]},{"name":"Player","provides":"player"}]`)
		case "/library/sections":
			fmt.Fprint(w, `{"MediaContainer":{"Directory":[{"key":"2","title":"Movies","type":"movie"}]}}`)
		case "/library/sections/2/all":
			fmt.Fprint(w, `{"MediaContainer":{"Metadata":[{"ratingKey":"7","title":"Test Movie","type":"movie"}],"totalSize":1}}`)
		case "/library/metadata/7":
			fmt.Fprint(w, `{"MediaContainer":{"Metadata":[{"ratingKey":"7","title":"Test Movie","type":"movie",
			  "Media":[{"id":12,"container":"mkv","Part":[{"id":101,"key":"/library/parts/101/file.mkv","file":"/mnt/File.mkv","size":10,"duration":20000,
			    "Stream":[{"id":30,"streamType":3,"codec":"srt","key":"/library/streams/30","languageCode":"eng","displayTitle":"English","default":true},
			      {"id":31,"streamType":3,"codec":"srt"}]},{"id":102,"key":"/library/parts/102/file.mkv","file":"/mnt/part2.mkv","size":4}]},
			    {"id":13,"container":"mp4","Part":[{"id":200,"key":"/library/parts/200/file.mp4","size":3}]}]}]}}`)
		case "/library/parts/101/file.mkv":
			if r.URL.RawQuery != "" {
				t.Errorf("token in path: %s", r.URL)
			}
			http.ServeContent(w, r, "file.mkv", time.Time{}, strings.NewReader("0123456789"))
		case "/library/streams/30":
			http.ServeContent(w, r, "English.srt", time.Time{}, strings.NewReader("subtitle"))
		case "/:/timeline":
			q := r.URL.Query()
			if q.Get("time") != "1350" || q.Get("state") != "paused" || q.Get("duration") != "20000" || q.Get("ratingKey") != "7" {
				t.Errorf("bad Plex timeline %s", r.URL)
			}
			w.WriteHeader(200)
		case "/:/scrobble", "/:/unscrobble":
			if r.URL.Query().Get("key") != "7" {
				t.Errorf("bad Plex view state %s", r.URL)
			}
			w.WriteHeader(200)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	auth, err := NewPlexAuth("installation", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := auth.CreatePIN(ctx)
	if err != nil || pin.ID != 123 {
		t.Fatalf("PIN %+v %v", pin, err)
	}
	login, err := auth.AuthorizationURL(pin, "")
	if err != nil || !strings.HasPrefix(login, "https://app.plex.tv/auth#?") || !strings.Contains(login, "code=a%2Bb") ||
		!strings.Contains(login, "clientID=installation") {
		t.Fatalf("login %s %v", login, err)
	}
	pin, err = auth.PollPIN(ctx, pin.ID)
	if err != nil || pin.AuthToken != token {
		t.Fatalf("PIN %+v %v", pin, err)
	}
	servers, err := auth.ListServers(ctx, pin.AuthToken)
	if err != nil || len(servers) != 1 || len(servers[0].Connections) != 1 || servers[0].AccessToken != "server-token" || !servers[0].Connections[0].Local {
		t.Fatalf("discovery %+v %v", servers, err)
	}
	p, err := NewPlex(PlexConfig{ID: "plex", URL: server.URL, Token: token, ClientID: "installation"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	root, err := p.List(ctx, "")
	if err != nil || len(root) != 1 || root[0].Path != "section/2" {
		t.Fatalf("sections %+v %v", root, err)
	}
	rows, err := p.List(ctx, root[0].Path)
	if err != nil || len(rows) != 1 || rows[0].Path != "7" {
		t.Fatalf("list %+v %v", rows, err)
	}
	versions, err := p.GetVersions(ctx, rows[0].Path)
	if err != nil || len(versions) != 3 || versions[0].ID != "12-101" || versions[1].ID != "12-102" || versions[2].ID != "13" || versions[0].Duration != 20*time.Second {
		t.Fatalf("versions %+v %v", versions, err)
	}
	subs, err := p.GetRemoteSubtitles(ctx, "7", versions[0].ID)
	if err != nil || len(subs) != 1 || !subs[0].Default || !strings.HasSuffix(subs[0].Path, ".srt") {
		t.Fatalf("subtitles %+v %v", subs, err)
	}
	for _, test := range []struct{ location, body string }{{versions[0].Path, "234"}, {subs[0].Path, "bti"}} {
		s, _, err := p.OpenRange(ctx, test.location, 2, 3)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(s)
		s.Close()
		if err != nil || string(b) != test.body {
			t.Fatalf("%q %v", b, err)
		}
	}
	stat, err := p.Stat(ctx, "7")
	if err != nil || stat.Size != 10 || stat.Name != "File.mkv" {
		t.Fatalf("stat %+v %v", stat, err)
	}
	if err := p.ReportProgress(ctx, versions[0].Path, 1.35, 20, true); err != nil {
		t.Fatal(err)
	}
	if err := p.MarkWatched(ctx, "7", true); err != nil {
		t.Fatal(err)
	}
	if err := p.MarkWatched(ctx, "7", false); err != nil {
		t.Fatal(err)
	}
}
