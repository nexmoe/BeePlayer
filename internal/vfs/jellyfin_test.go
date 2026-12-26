package vfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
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

func TestJellyfinMediaSegmentFallbacks(t *testing.T) {
	tests := []struct {
		name       string
		nativeCode int
		native     string
		plugin     string
		item       string
		want       []MediaSegment
	}{
		{
			name: "native", native: `{"Items":[
				{"Type":"Outro","StartTicks":900000000,"EndTicks":1000000000},
				{"Type":"Intro","StartTicks":12500000,"EndTicks":110000000},
				{"Type":"Preview","StartTicks":800000000,"EndTicks":900000000},
				{"Type":"Commercial","StartTicks":300000000,"EndTicks":350000000},
				{"Type":"Recap","StartTicks":0,"EndTicks":12000000},
				{"Type":"Intro","StartTicks":-100,"EndTicks":100},
				{"Type":"Intro","StartTicks":10,"EndTicks":10},
				{"Type":"Unknown","StartTicks":0,"EndTicks":1000}]}`,
			want: []MediaSegment{{SegmentRecap, 0, 1.2, ""}, {SegmentIntro, 1.25, 11, ""}, {SegmentCommercial, 30, 35, ""},
				{SegmentPreview, 80, 90, ""}, {SegmentOutro, 90, 100, ""}},
		},
		{
			name: "plugin after 405", nativeCode: http.StatusMethodNotAllowed,
			plugin: `{"Introduction":{"IntroStart":3.5,"IntroEnd":20},"Credits":{"IntroStart":90,"IntroEnd":100}}`,
			want:   []MediaSegment{{SegmentIntro, 3.5, 20, ""}, {SegmentOutro, 90, 100, ""}},
		},
		{
			name: "plugin after empty", native: `{"Items":[]}`,
			plugin: `{"Introduction":{"IntroStart":0,"IntroEnd":20}}`,
			want:   []MediaSegment{{SegmentIntro, 0, 20, ""}},
		},
		{
			name: "chapter markers after 404",
			item: `{"Id":"episode","RunTimeTicks":1000000000,"Chapters":[
				{"StartPositionTicks":910000000,"MarkerType":"CreditsStart"},
				{"StartPositionTicks":200000000,"MarkerType":"IntroEnd"},
				{"StartPositionTicks":0,"MarkerType":"IntroStart"}]}`,
			want: []MediaSegment{{SegmentIntro, 0, 20, ""}, {SegmentOutro, 91, 100, ""}},
		},
		{
			name: "named chapters", native: `{"Items":[]}`, plugin: `{}`,
			item: `{"Id":"episode","RunTimeTicks":1000000000,"Chapters":[
				{"StartPositionTicks":100000000,"Name":"片头"},{"StartPositionTicks":200000000,"Name":"Story"},
				{"StartPositionTicks":900000000,"Name":"Credits"}]}`,
			want: []MediaSegment{{SegmentIntro, 10, 20, "片头"}, {SegmentOutro, 90, 100, "Credits"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/MediaSegments/episode":
					if tc.nativeCode != 0 {
						w.WriteHeader(tc.nativeCode)
					} else if tc.native != "" {
						fmt.Fprint(w, tc.native)
					} else {
						http.NotFound(w, r)
					}
				case "/Episode/episode/IntroSkipperSegments":
					if tc.native != "" && tc.plugin == "" {
						t.Error("plugin requested after native markers")
					}
					if tc.plugin == "" {
						http.NotFound(w, r)
					} else {
						fmt.Fprint(w, tc.plugin)
					}
				case "/Users/user/Items/episode":
					if tc.item == "" || !strings.Contains(r.URL.Query().Get("Fields"), "Chapters") {
						t.Errorf("unexpected chapter request %s", r.URL)
					}
					fmt.Fprint(w, tc.item)
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			provider, err := NewEmby(JellyfinConfig{ID: "server", URL: server.URL, UserID: "user"})
			if err != nil {
				t.Fatal(err)
			}
			defer provider.Close()
			got, err := provider.GetMediaSegments(t.Context(), "episode/version/hd/Episode.mkv")
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("segments = %+v, %v, want %+v", got, err, tc.want)
			}
			if _, err := provider.GetMediaSegments(t.Context(), "../episode"); !errors.Is(err, fs.ErrInvalid) {
				t.Fatalf("invalid ID: %v", err)
			}
		})
	}
}

func TestJellyfinAuthenticateByName(t *testing.T) {
	escaped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("login followed a cross-origin redirect")
	}))
	defer escaped.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/base/Users/AuthenticateByName" ||
			r.URL.RawQuery != "" || r.Header.Get("X-Emby-Token") != "" ||
			!strings.Contains(r.Header.Get("X-Emby-Authorization"), `DeviceId="device"`) ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected login request %s %s", r.Method, r.URL.Path)
		}
		var body struct{ Username, Pw string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Pw != "test-password" {
			t.Error("incorrect login JSON")
		}
		switch body.Username {
		case "Alice":
			fmt.Fprint(w, `{"AccessToken":"test-token","User":{"Id":"user","Name":"Alice","ServerId":"server"}}`)
		case "redirect":
			http.Redirect(w, r, escaped.URL, http.StatusTemporaryRedirect)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer server.Close()
	for _, kind := range []SourceKind{SourceJellyfin, SourceEmby} {
		result, err := AuthenticateJellyfin(t.Context(), kind, server.URL+"/base", "Alice", "test-password", "device", server.Client())
		if err != nil || result != (JellyfinAuthResult{UserID: "user", UserName: "Alice", AccessToken: "test-token", ServerID: "server"}) {
			t.Fatalf("bad sign-in response for %s, %v", kind, err)
		}
	}
	for _, username := range []string{"invalid", "redirect"} {
		result, err := AuthenticateJellyfin(t.Context(), SourceJellyfin, server.URL+"/base", username, "test-password", "device", nil)
		if err == nil || result != (JellyfinAuthResult{}) || strings.Contains(err.Error(), "test-password") {
			t.Fatal("failed login returned no error or exposed credentials")
		}
	}
}

func TestJellyfinArtworkAndBitrateCap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "private" || strings.Contains(r.URL.RawQuery, "private") {
			t.Error("incorrect upstream authentication")
		}
		switch r.URL.Path {
		case "/Users/user/Views":
			fmt.Fprint(w, `{"Items":[{"Id":"shows","Name":"Shows","CollectionType":"tvshows","IsFolder":true}]}`)
		case "/Users/user/Items":
			if !strings.Contains(r.URL.Query().Get("Fields"), "Overview") {
				t.Error("overview field was not requested")
			}
			fmt.Fprint(w, `{"Items":[{"Id":"ep","Type":"Episode","MediaType":"Video","Overview":"Plot","CommunityRating":8.25,
				"ImageTags":{"Primary":"still"},"SeriesId":"show","SeriesPrimaryImageTag":"poster","ParentBackdropItemId":"show"}]}`)
		case "/Items/show/Images/Primary", "/Items/ep/Images/Primary", "/Items/show/Images/Backdrop/0", "/Items/ep/Images/Thumb":
			width := "960"
			if strings.Contains(r.URL.Path, "/Backdrop/") {
				width = "1280"
			}
			if q := r.URL.Query(); len(q) != 2 || q.Get("quality") != "90" || q.Get("maxWidth") != width {
				t.Errorf("unexpected image query %s", r.URL.RawQuery)
			}
			http.ServeContent(w, r, "art.jpg", time.Time{}, strings.NewReader("image"))
		case "/Items/ep/PlaybackInfo":
			fmt.Fprint(w, `{"MediaSources":[{"Id":"hd","Container":"mkv","Size":8000,"Path":"https://example.invalid/video.mkv"}]}`)
		case "/Videos/ep/stream.mkv":
			q := r.URL.Query()
			if len(q) != 5 || q.Get("Static") != "false" || q.Get("MediaSourceId") != "hd" ||
				q.Get("MaxStreamingBitrate") != "12000000" || q.Get("VideoCodec") != "h264,hevc" || q.Get("AudioCodec") != "aac,ac3,opus" {
				t.Errorf("unexpected transcode query %s", r.URL.RawQuery)
			}
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "transcoded stream")
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	j, err := NewJellyfin(JellyfinConfig{ID: "source", URL: server.URL, UserID: "user", Token: "private", MaxBitrateMbps: 12})
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	ctx := t.Context()
	libraries, err := j.List(ctx, "")
	if err != nil || len(libraries) != 1 || libraries[0].Meta["library_kind"] != "tvshows" || libraries[0].Meta["collection_type"] != "tvshows" {
		t.Fatalf("libraries %+v, %v", libraries, err)
	}
	entries, err := j.List(ctx, "shows")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %+v, %v", entries, err)
	}
	meta := entries[0].Meta
	if meta["overview"] != "Plot" || meta["rating"] != "8.2" || meta["poster_path"] != "show/image/primary" ||
		meta["still_path"] != "ep/image/primary" || meta["backdrop_path"] != "show/image/backdrop" {
		t.Fatalf("metadata %+v", meta)
	}
	for _, name := range []string{meta["poster_path"], meta["still_path"], meta["backdrop_path"], "ep/image/thumb"} {
		stat, err := j.Stat(ctx, name)
		if err != nil || stat.Size != 5 || stat.MediaKind != "image" {
			t.Fatalf("stat %+v, %v", stat, err)
		}
		assertMediaRange(t, j, name, 1, 3, "mag")
	}
	gateway, err := NewGateway()
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	stream, err := gateway.Open(ctx, j, "ep/version/hd/Episode.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || string(body) != "transcoded stream" {
		t.Fatalf("progressive stream: %d %q %v", res.StatusCode, body, err)
	}
}

func assertMediaRange(t *testing.T, provider Provider, name string, offset, count int64, want string) {
	t.Helper()
	stream, _, err := provider.OpenRange(t.Context(), name, offset, count)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil || string(data) != want {
		t.Fatalf("range of %s = %q, %v, want %q", name, data, err, want)
	}
}
