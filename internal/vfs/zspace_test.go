// Surface: ZSpace media library HTTP contract.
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

func TestZSpaceMediaLibrary(t *testing.T) {
	t.Run("user opens a series, seeks in the original episode and reads its external subtitles", func(t *testing.T) {
		// Given a library with a numeric user ID and episodes listed directly under the series.
		const subtitle = "1\n00:00:01,000 --> 00:00:02,000\n你好\n"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Header.Get("X-Emby-Authorization"), "MediaBrowser ") {
				http.Error(w, "missing client identity", http.StatusBadRequest)
				return
			}
			if r.URL.Path != "/emby/Users/AuthenticateByName" && r.Header.Get("X-Emby-Token") != "media-token" {
				http.Error(w, "missing session", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			q := r.URL.Query()
			switch r.Method + " " + r.URL.Path {
			case "POST /emby/Users/AuthenticateByName":
				var credentials map[string]string
				if json.NewDecoder(r.Body).Decode(&credentials) != nil || credentials["Username"] != "viewer" || credentials["Pw"] != "library-password" {
					http.Error(w, "invalid library account", http.StatusUnauthorized)
					return
				}
				fmt.Fprint(w, `{"AccessToken":"media-token","User":{"Id":101,"Name":"viewer"}}`)
			case "GET /emby/Users/101/Views":
				fmt.Fprint(w, `{"Items":[{"Id":"library","Name":"电视剧","CollectionType":"tvshows"}]}`)
			case "GET /emby/Users/101/Items":
				if q.Get("ParentId") != "library" {
					t.Error("expected the selected library")
				}
				fmt.Fprint(w, `{"Items":[{"Id":"show","Name":"剧集","Type":"Series"}],"TotalRecordCount":1}`)
			case "GET /emby/Shows/show/Episodes":
				if q.Get("UserId") != "101" || q.Has("SeasonId") {
					t.Error("expected all seasons for the signed-in user")
				}
				fmt.Fprint(w, `{"Items":[
					{"Id":"ep1","Name":"第一季","Type":"Episode","MediaType":"Video","ParentIndexNumber":1,"IndexNumber":1},
					{"Id":"ep2","Name":"第二季","Type":"Episode","MediaType":"Video","ParentIndexNumber":2,"IndexNumber":1}
				],"TotalRecordCount":2}`)
			case "POST /emby/Items/ep2/PlaybackInfo":
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["UserId"] != "101" ||
					body["EnableDirectPlay"] != true || body["EnableTranscoding"] != false {
					t.Error("expected a direct-play request for the library user")
				}
				fmt.Fprint(w, `{"MediaSources":[{"Id":"original","Container":"mp4","Size":8,"SupportsDirectPlay":true,"MediaStreams":[
					{"Type":"Subtitle","Index":3,"IsExternal":true,"Codec":"srt","Language":"zh","DeliveryUrl":"/emby/subtitle.srt?track=3"}
				]}]}`)
			case "GET /emby/Videos/ep2/stream":
				if q.Get("Static") != "true" || q.Get("MediaSourceId") != "original" || q.Has("MaxStreamingBitrate") || r.Header.Get("Range") != "bytes=2-4" {
					t.Error("expected a byte range of the original file")
				}
				w.Header().Set("Content-Type", "video/mp4")
				http.ServeContent(w, r, "episode.mp4", time.Time{}, strings.NewReader("abcdefgh"))
			case "GET /emby/subtitle.srt":
				if q.Get("track") != "3" {
					t.Error("lost the subtitle delivery URL query")
				}
				w.Header().Set("Content-Type", "application/x-subrip")
				http.ServeContent(w, r, "subtitle.srt", time.Time{}, strings.NewReader(subtitle))
			default:
				t.Errorf("unexpected ZSpace request %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		// When the user enters only the HTTP service address and opens the show.
		ctx := t.Context()
		login, err := AuthenticateJellyfin(ctx, SourceZSpace, server.URL, "viewer", "library-password", "test-device", server.Client())
		if err != nil {
			t.Fatal(err)
		}
		provider, err := NewNASMedia(JellyfinConfig{
			ID: "zspace", URL: server.URL, UserID: login.UserID, Token: login.AccessToken,
			DeviceID: "test-device", Client: server.Client(), MaxBitrateMbps: 5,
		}, SourceZSpace)
		if err != nil {
			t.Fatal(err)
		}
		defer provider.Close()
		parent := ""
		for _, want := range []string{"library", "show"} {
			rows, err := provider.List(ctx, parent)
			if err != nil || len(rows) != 1 || rows[0].Path != want || !rows[0].IsDir {
				t.Fatalf("list %q: %+v, %v", parent, rows, err)
			}
			parent = rows[0].Path
		}

		// Then the user can distinguish episodes across seasons, seek and load the matching subtitle.
		episodes, err := provider.List(ctx, parent)
		if err != nil || len(episodes) != 2 || episodes[0].Meta["season"] != "1" || episodes[1].Meta["season"] != "2" ||
			episodes[1].Meta["episode"] != "1" || episodes[1].IsDir || episodes[1].Path != "ep2" {
			t.Fatalf("episodes: %+v, %v", episodes, err)
		}
		episode := episodes[1].Path
		stream, size, err := provider.OpenRange(ctx, episode, 2, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		data, err := io.ReadAll(stream)
		if err != nil || size != 8 || string(data) != "cde" {
			t.Fatalf("direct stream %q, size %d, %v", data, size, err)
		}
		subs, err := provider.GetRemoteSubtitles(ctx, episode, "")
		if err != nil || len(subs) != 1 || subs[0].Language != "zh" || subs[0].Codec != "srt" {
			t.Fatalf("subtitles: %+v, %v", subs, err)
		}
		track, _, err := provider.OpenRange(ctx, subs[0].Path, 0, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer track.Close()
		data, err = io.ReadAll(track)
		if err != nil || string(data) != subtitle {
			t.Fatalf("subtitle %q, %v", data, err)
		}
	})
}
