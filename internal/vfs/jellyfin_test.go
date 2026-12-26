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

func TestJellyfinAndEmbyLibrariesVersionsSubtitlesAndProgress(t *testing.T) {
	for _, kind := range []SourceKind{SourceJellyfin, SourceEmby} {
		t.Run(string(kind), func(t *testing.T) {
			ctx := t.Context()
			const token = "only-upstream"
			external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Emby-Token") != "" || r.Header.Get("X-Emby-Authorization") != "" || r.URL.Query().Get("signed") != "external" {
					t.Errorf("external headers %v %s", r.Header, r.URL)
				}
				http.ServeContent(w, r, "remote.mp4", time.Time{}, strings.NewReader("external-stream"))
			}))
			defer external.Close()
			f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Emby-Token") != token || !strings.Contains(r.Header.Get("X-Emby-Authorization"), "BeePlayer") {
					t.Errorf("authentication missing for %s", r.URL.Path)
				}
				switch r.URL.Path {
				case "/base/Users/user/Views":
					fmt.Fprint(w, `{"Items":[{"Id":"lib","Name":"Films","CollectionType":"movies","IsFolder":true}]}`)
				case "/base/Users/user/Items":
					if r.URL.Query().Get("ParentId") != "lib" {
						t.Errorf("parent %s", r.URL)
					}
					if r.URL.Query().Get("StartIndex") == "0" {
						fmt.Fprint(w, `{"Items":[{"Id":"movie","Name":"A Movie","Type":"Movie","MediaType":"Video"}],"TotalRecordCount":2}`)
					} else {
						fmt.Fprint(w, `{"Items":[{"Id":"remote","Name":"Remote","Path":"/path/file.strm","Type":"Movie","MediaType":"Video"}],"TotalRecordCount":2}`)
					}
				case "/base/Items/movie/PlaybackInfo":
					fmt.Fprint(w, `{"MediaSources":[{"Id":"hd","Name":"HD","Container":"mkv","Size":8,"RunTimeTicks":65000000,"MediaStreams":[
						{"Type":"Subtitle","Index":3,"Codec":"subrip","DisplayTitle":"English","Language":"en","IsExternal":true,"IsForced":true},
						{"Type":"Subtitle","Index":4,"Codec":"ass","IsExternal":false}]},
						{"Id":"sd","Name":"SD","Container":"mp4","Size":5}]}`)
				case "/base/Items/remote/PlaybackInfo":
					fmt.Fprintf(w, `{"MediaSources":[{"Id":"stream","Name":"Remote","Container":"strm","Path":%q,"IsRemote":true}]}`, external.URL+"/remote.mp4?signed=external")
				case "/base/Videos/movie/stream.mkv":
					if r.URL.Query().Get("MediaSourceId") != "hd" || r.URL.Query().Get("Static") != "true" || r.URL.Query().Get("api_key") != "" {
						t.Errorf("stream URL %v", r.URL)
					}
					w.Header().Set("ETag", `"original"`)
					http.ServeContent(w, r, "hd.mkv", time.Time{}, strings.NewReader("abcdefgh"))
				case "/base/Videos/movie/hd/Subtitles/3/Stream.srt":
					http.ServeContent(w, r, "English.srt", time.Time{}, strings.NewReader("captions"))
				case "/base/Sessions/Playing/Progress":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != http.MethodPost || body["ItemId"] != "movie" ||
						body["MediaSourceId"] != "hd" || body["PositionTicks"] != float64(12500000) || body["IsPaused"] != true {
						t.Errorf("progress %v %v", body, err)
					}
					w.WriteHeader(204)
				case "/base/Users/user/PlayedItems/movie":
					if r.Method != http.MethodPost && r.Method != http.MethodDelete {
						t.Errorf("watched method %s", r.Method)
					}
					w.WriteHeader(204)
				default:
					http.NotFound(w, r)
				}
			}))
			defer f.Close()
			cfg := JellyfinConfig{ID: "media", URL: f.URL + "/base", Token: token, UserID: "user", DeviceID: "device"}
			newProvider := NewJellyfin
			if kind == SourceEmby {
				newProvider = NewEmby
			}
			j, err := newProvider(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			if j.Kind() != kind {
				t.Fatal(j.Kind())
			}
			libs, err := j.ListLibraries(ctx)
			if err != nil || len(libs) != 1 || libs[0].Kind != "movies" {
				t.Fatalf("libraries %+v %v", libs, err)
			}
			rows, err := j.List(ctx, libs[0].ID)
			if err != nil || len(rows) != 2 || rows[1].Path != "remote" {
				t.Fatalf("items %+v %v", rows, err)
			}
			versions, err := j.GetVersions(ctx, "movie")
			if err != nil || len(versions) != 2 || !strings.HasSuffix(versions[0].Path, ".mkv") || versions[0].Duration != 6500*time.Millisecond {
				t.Fatalf("versions %+v %v", versions, err)
			}
			subtitles, err := j.GetRemoteSubtitles(ctx, "movie", "hd")
			if err != nil || len(subtitles) != 1 || !subtitles[0].Forced || !strings.HasSuffix(subtitles[0].Path, ".srt") {
				t.Fatalf("subtitles %+v %v", subtitles, err)
			}
			for _, test := range []struct {
				location, body string
				offset, count  int64
			}{
				{versions[0].Path, "bcd", 1, 3}, {subtitles[0].Path, "caption", 0, 7}, {"remote", "tern", 2, 4},
			} {
				stream, _, err := j.OpenRange(ctx, test.location, test.offset, test.count)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(stream)
				stream.Close()
				if err != nil || string(b) != test.body {
					t.Errorf("%s served %q %v", test.location, b, err)
				}
			}
			stat, err := j.Stat(ctx, "movie")
			if err != nil || stat.Size != 8 || stat.ETag != `"original"` || stat.Name != "A Movie.mkv" {
				t.Fatalf("stat %+v %v", stat, err)
			}
			if err := j.ReportProgress(ctx, versions[0].Path, 1.25, 6.5, true); err != nil {
				t.Fatal(err)
			}
			for _, watched := range []bool{true, false} {
				if err := j.MarkWatched(ctx, "movie", watched); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
