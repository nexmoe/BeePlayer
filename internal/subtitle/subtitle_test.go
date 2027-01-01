package subtitle

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestProviders(t *testing.T) {
	t.Run("user searches OpenSubtitles by movie hash and downloads a selected file", func(t *testing.T) {
		// Given a media file and an OpenSubtitles REST v1 service.
		media := filepath.Join(t.TempDir(), "Movie.mkv")
		if err := os.WriteFile(media, make([]byte, 131073), 0600); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/login":
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				if r.Method != "POST" || r.Header.Get("Api-Key") != "app-key" || body["username"] != "viewer" {
					http.Error(w, "invalid login", 400)
					return
				}
				fmt.Fprint(w, `{"token":"login-token"}`)
			case "/infos/languages":
				fmt.Fprint(w, `{"data":[{"language_code":"zh-cn"},{"language_code":"en"}]}`)
			case "/subtitles":
				if r.Method != "GET" || r.URL.Query().Get("moviehash") != "0000000000020001" || r.URL.Query().Get("languages") != "en,zh-cn" || r.Header.Get("Authorization") != "Bearer login-token" {
					http.Error(w, "invalid search", 400)
					return
				}
				fmt.Fprint(w, `{"data":[{"attributes":{"language":"en","files":[{"file_id":42,"file_name":"Movie.srt"}]}}]}`)
			case "/download":
				var body map[string]int
				_ = json.NewDecoder(r.Body).Decode(&body)
				if r.Method != "POST" || body["file_id"] != 42 {
					http.Error(w, "invalid download", 400)
					return
				}
				fmt.Fprint(w, `{"link":"/file","file_name":"Movie.srt"}`)
			case "/file":
				if r.Header.Get("Authorization") != "" || r.Header.Get("Api-Key") != "" {
					http.Error(w, "unexpected credentials", 400)
					return
				}
				fmt.Fprint(w, "subtitle contents")
			case "/logout":
				if r.Method != "DELETE" || r.Header.Get("Authorization") != "Bearer login-token" {
					http.Error(w, "invalid logout", 400)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		p := NewOpenSubProvider(server.URL, "app-key", "BeePlayer test", server.Client())
		ctx := context.Background()
		if err := p.Login(ctx, "viewer", "password"); err != nil || !p.LoggedIn() {
			t.Fatalf("login: %v", err)
		}
		languages, err := p.SupportedLanguages(ctx)
		if err != nil || !reflect.DeepEqual(languages, []string{"en", "zh-cn"}) {
			t.Fatalf("languages: %v, %v", languages, err)
		}
		// When the user searches and selects a result.
		results, err := p.Search(ctx, SearchRequest{MediaPath: media, Languages: []string{"zh_CN", "eng"}})
		if err != nil || len(results) != 1 || results[0].ID != "42" || results[0].Language != "en" {
			t.Fatalf("search: %+v, %v", results, err)
		}
		files, err := p.Download(ctx, results[0])
		// Then the content arrives and the session can be closed.
		if err != nil || len(files) != 1 || files[0].Name != "Movie.srt" || string(files[0].Data) != "subtitle contents" {
			t.Fatalf("download: %+v, %v", files, err)
		}
		if err := p.Logout(ctx); err != nil || p.LoggedIn() {
			t.Fatalf("logout: %v", err)
		}
	})
	t.Run("user downloads all files in one Shooter or Assrt result", func(t *testing.T) {
		// Given both services and a local movie.
		media := filepath.Join(t.TempDir(), "Film.mkv")
		if err := os.WriteFile(media, make([]byte, 12288), 0600); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/shooter":
				_ = r.ParseForm()
				want := strings.Repeat("620f0b67a91f7f74151bc5be745b7110;", 4)
				if r.Method != "POST" || r.Form.Get("filehash")+";" != want || r.Form.Get("pathinfo") != filepath.Base(media) || r.Form.Get("format") != "json" {
					http.Error(w, "invalid shooter request", 400)
					return
				}
				fmt.Fprint(w, `[{"Delay":150,"Files":[{"Ext":"srt","Link":"/a"},{"Ext":"ass","Link":"/b"}]}]`)
			case "/sub/search":
				_ = r.ParseForm()
				if r.Method != "POST" || r.Form.Get("q") != "Film" || r.Header.Get("Authorization") != "Bearer token" {
					http.Error(w, "invalid assrt request", 400)
					return
				}
				fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":7,"native_name":"Film","lang":{"desc":"English"}}]}}`)
			case "/sub/detail":
				_ = r.ParseForm()
				if r.Method != "POST" || r.Form.Get("id") != "7" || r.Header.Get("Authorization") != "Bearer token" {
					http.Error(w, "invalid assrt request", 400)
					return
				}
				fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":7,"filelist":[{"f":"Film.srt","url":"/a"},{"f":"Film.ass","url":"/b"}]}]}}`)
			case "/a", "/b":
				fmt.Fprint(w, r.URL.Path)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		// When they search and download from both services.
		ctx := context.Background()
		for _, p := range []Provider{NewShooterProvider(server.URL+"/shooter", server.Client()), NewAssrtProvider(server.URL, "token", server.Client())} {
			results, err := p.Search(ctx, SearchRequest{MediaPath: media})
			if err != nil || len(results) != 1 {
				t.Fatalf("%s: %+v, %v", p.ID(), results, err)
			}
			files, err := p.Download(ctx, results[0])
			// Then the returned files retain their distinct names and contents.
			if err != nil || len(files) != 2 || files[0].Name != "Film.srt" || files[1].Name != "Film.ass" ||
				string(files[0].Data) != "/a" || string(files[1].Data) != "/b" {
				t.Fatalf("%s: %+v, %v", p.ID(), files, err)
			}
		}
	})
}

func TestLocalSubtitles(t *testing.T) {
	t.Run("user opens an episode and receives ordered siblings and preferred subtitles", func(t *testing.T) {
		// Given one series, one unrelated movie and multilingual subtitles.
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "Subs"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Show.S02E10.mkv", "Show.S02E2.mkv", "Other.02.mkv", "Subs/Show.S02E02.jpn.ass", "Show.S02E2.eng.srt", "Show.S01E02.eng.srt"} {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		// When the user opens episode 2 with Japanese as the preferred language.
		current := filepath.Join(root, "Show.S02E2.mkv")
		result, err := (AutoFileMatcher{SearchPaths: []string{"./*"}, PreferredLanguages: []string{"ja", "en"}}).Match(current)
		// Then episodes are natural-sorted and only the correct season's subtitles are suggested.
		if err != nil || !reflect.DeepEqual(result.Queue, []string{current, filepath.Join(root, "Show.S02E10.mkv")}) {
			t.Fatalf("queue: %+v, %v", result, err)
		}
		want := []string{filepath.Join(root, "Subs", "Show.S02E02.jpn.ass"), filepath.Join(root, "Show.S02E2.eng.srt")}
		if !reflect.DeepEqual(result.Subtitles[current], want) {
			t.Fatalf("subtitles: %v", result.Subtitles[current])
		}
	})
	t.Run("user decodes Chinese subtitles and finds a language by its common name", func(t *testing.T) {
		// Given GBK text and a UTF-16LE subtitle with a BOM.
		data := []byte{0xd6, 0xd0, 0xce, 0xc4}
		bom := []byte{0xff, 0xfe, 'O', 0, 'K', 0}
		// When the selected code page and auto detection are used.
		decoded, err := Decode(data, "GBK")
		if err != nil || string(decoded) != "中文" {
			t.Fatalf("decode: %q, %v", decoded, err)
		}
		decoded, err = Decode(bom, "auto")
		// Then text is UTF-8 and the language catalog resolves names and aliases.
		if err != nil || string(decoded) != "OK" || LanguageName("jpn") != "Japanese" || LanguageCode("Japanese") != "ja" {
			t.Fatalf("UTF-16 or ISO639 lookup failed: %q, %v", decoded, err)
		}
	})

}

func TestSubtitleFailuresAndPlugins(t *testing.T) {
	t.Run("user receives meaningful errors when an online service rejects a request", func(t *testing.T) {
		// Given services reporting an expired OpenSubtitles token, a rate limit and an Assrt quota error.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/login":
				fmt.Fprint(w, `{"token":"expired"}`)
			case "/subtitles":
				if r.Header.Get("Authorization") == "Bearer expired" {
					http.Error(w, "expired", http.StatusNotAcceptable)
					return
				}
				w.Header().Set("Retry-After", "12")
				http.Error(w, "quota", http.StatusTooManyRequests)
			case "/sub/search":
				switch r.FormValue("q") {
				case "none":
					fmt.Fprint(w, `{"status":0,"sub":{"subs":{}}}`)
				case "unauthorized":
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"status":20001}`)
				default:
					fmt.Fprint(w, `{"status":30900}`)
				}
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		ctx := context.Background()
		open := NewOpenSubProvider(server.URL, "key", "", server.Client())
		if err := open.Login(ctx, "viewer", "password"); err != nil {
			t.Fatal(err)
		}
		// When they search and retry after their session expires.
		var response *HTTPError
		_, err := open.Search(ctx, SearchRequest{Query: "Example"})
		if !errors.As(err, &response) || response.Status != 406 || open.LoggedIn() {
			t.Fatalf("expired search: %v", err)
		}
		_, err = open.Search(ctx, SearchRequest{Query: "Example"})
		// Then the error includes the status and retry delay, and a logged-out provider has cleared its credentials.
		if !errors.As(err, &response) || response.Status != 429 || response.RetryAfter != 12*time.Second {
			t.Fatalf("quota error: %#v", err)
		}
		assrt := NewAssrtProvider(server.URL, "token", server.Client())
		subtitles, err := assrt.Search(ctx, SearchRequest{Query: "none"})
		if err != nil || len(subtitles) != 0 {
			t.Fatalf("empty results: %v, %v", subtitles, err)
		}
		var assrtError *AssrtError
		if _, err := assrt.Search(ctx, SearchRequest{Query: "Example"}); !errors.As(err, &assrtError) || assrtError.Status != 30900 {
			t.Fatalf("assrt quota error: %v", err)
		}
		if _, err := assrt.Search(ctx, SearchRequest{Query: "unauthorized"}); !errors.As(err, &assrtError) ||
			assrtError.Status != 20001 || !errors.As(err, &response) || response.Status != http.StatusBadRequest {
			t.Fatalf("Assrt rejected token: %v", err)
		}
		if err := assrt.Logout(ctx); err != nil || assrt.LoggedIn() {
			t.Fatalf("logout: %v", err)
		}
		if _, err := assrt.Search(ctx, SearchRequest{Query: "Example"}); err == nil {
			t.Fatal("search accepted a missing token")
		}
	})
	t.Run("user adds a plugin source and removes it without losing the built-ins", func(t *testing.T) {
		// Given a plugin offering subtitles for a media title.
		plugin := PluginProvider{
			PluginID: "example.subs", ProviderID: "catalog", DisplayName: "Example Catalog",
			OnSearch: func(ctx context.Context, r SearchRequest) ([]Candidate, error) {
				if r.Query == "Example" {
					return []Candidate{{ID: "1", Name: "Example Subtitle"}}, ctx.Err()
				}
				return nil, ctx.Err()
			},
			OnDownload: func(_ context.Context, c Candidate) ([]DownloadedFile, error) {
				if c.ID != "1" {
					return nil, errors.New("unknown subtitle")
				}
				return []DownloadedFile{{Name: "../Example.srt", Data: []byte("first")}, {Name: "EXAMPLE.SRT", Data: []byte("second")}}, nil
			},
		}
		registry := NewRegistry(NewShooterProvider("", nil), NewOpenSubProvider("", "key", "", nil), NewAssrtProvider("", "", nil))
		// When the runtime registers its callbacks and the user searches and downloads a result.
		if err := registry.RegisterPluginProvider(plugin); err != nil {
			t.Fatal(err)
		}
		if err := registry.RegisterPluginProvider(plugin); err == nil {
			t.Fatal("duplicate provider accepted")
		}
		provider, ok := registry.Get("plugin:example.subs:catalog")
		if !ok || provider.Name() != "Example Catalog" {
			t.Fatal("plugin provider is unavailable")
		}
		ctx := context.Background()
		results, err := provider.Search(ctx, SearchRequest{Query: "Example"})
		if err != nil || len(results) != 1 || results[0].ProviderID != plugin.ID() {
			t.Fatalf("plugin search: %+v, %v", results, err)
		}
		dir := t.TempDir()
		files, err := DownloadTo(ctx, provider, results[0], dir)
		// Then both subtitle files exist under the download folder and unloading removes the source.
		if err != nil || len(files) != 2 || filepath.Base(files[0]) != "Example.srt" ||
			filepath.Base(files[1]) != "EXAMPLE-2.SRT" || filepath.Dir(filepath.Dir(files[0])) != dir {
			t.Fatalf("plugin downloads: %v, %v", files, err)
		}
		if data, err := os.ReadFile(files[1]); err != nil || string(data) != "second" {
			t.Fatalf("saved subtitle: %q, %v", data, err)
		}
		registry.UnregisterPlugin("example.subs")
		if len(registry.Providers()) != 3 || registry.UnregisterPluginProvider(ShooterID) {
			t.Fatalf("built-in providers changed: %v", registry.Providers())
		}
		if _, ok := registry.Get(plugin.ID()); ok {
			t.Fatal("unloaded provider remained visible")
		}
	})
	t.Run("user keeps the downloaded file link separate from API credentials", func(t *testing.T) {
		// Given a signed download link on another server.
		content := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" || r.Header.Get("Api-Key") != "" {
				http.Error(w, "credentials leaked", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, "subtitle")
		}))
		defer content.Close()
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/download":
				fmt.Fprintf(w, `{"link":%q}`, content.URL)
			case "/subtitles":
				http.Redirect(w, r, content.URL, http.StatusTemporaryRedirect)
			default:
				http.NotFound(w, r)
			}
		}))
		defer api.Close()
		// When the user downloads a subtitle or the service requests an API redirect.
		p := NewOpenSubProvider(api.URL, "test-api-key", "", api.Client())
		ctx := context.Background()
		files, err := p.Download(ctx, Candidate{ID: "42", Name: "subtitle.srt"})
		// Then the separate file request succeeds and an authenticated redirect is rejected.
		if err != nil || len(files) != 1 || string(files[0].Data) != "subtitle" {
			t.Fatalf("%+v, %v", files, err)
		}
		if _, err := p.Search(ctx, SearchRequest{Query: "Example"}); err == nil || !strings.Contains(err.Error(), "different origin") {
			t.Fatalf("API redirect: %v", err)
		}
	})
}

func TestMatchingAndEncodingEdges(t *testing.T) {
	t.Run("user matches anime episodes and avoids a nearby series with a similar title", func(t *testing.T) {
		// Given numbered anime files, a multi-season series and its similarly named neighbor.
		root := t.TempDir()
		for _, name := range []string{
			"[Group] 86 - 10 [1080p].mkv", "[Group] 86 - 02 [1080p].mkv", "86 - 2.ja.srt",
			"剧集第十集.mkv", "剧集第二集.mkv", "剧集第2集.zh.srt",
			"West Show.S1E2.mkv", "West Show.S2E2.mkv", "Best Show.S2E2.mkv",
			"Best Show.S2E2.en.srt", "West Show.02.en.srt", "West Sho.S2E2.en.srt",
		} {
			if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		// When different series and naming conventions are opened.
		for first, next := range map[string][2]string{
			"[Group] 86 - 02 [1080p].mkv": {"[Group] 86 - 10 [1080p].mkv", "86 - 2.ja.srt"},
			"剧集第二集.mkv":                   {"剧集第十集.mkv", "剧集第2集.zh.srt"},
			"West Show.S1E2.mkv":          {"West Show.S2E2.mkv", ""},
		} {
			sub := next[1]
			current := filepath.Join(root, first)
			result, err := (AutoFileMatcher{}).Match(current)
			// Then each queue is naturally ordered and each match stays in its series and season.
			if err != nil || !reflect.DeepEqual(result.Queue, []string{current, filepath.Join(root, next[0])}) {
				t.Fatalf("%s: %+v, %v", first, result, err)
			}
			if sub == "" && len(result.Subtitles[current]) != 0 {
				t.Fatalf("ambiguous seasonless subtitle: %v", result.Subtitles)
			}
			if sub != "" && !reflect.DeepEqual(result.Subtitles[current], []string{filepath.Join(root, sub)}) {
				t.Fatalf("%s: %v", first, result.Subtitles)
			}
			if first == "West Show.S1E2.mkv" && !reflect.DeepEqual(result.Subtitles[filepath.Join(root, next[0])], []string{filepath.Join(root, "West Sho.S2E2.en.srt")}) {
				t.Fatalf("fuzzy match: %v", result.Subtitles)
			}
		}
	})
	t.Run("user matches downloader format-suffix videos and ASR sidecars", func(t *testing.T) {
		root := t.TempDir()
		video := filepath.Join(root, "Topic Title - Author (1080p, BiliBili) via VidBee.f100027.mp4")
		aiSub := filepath.Join(root, "Topic Title - Author (1080p, BiliBili) via VidBee.ai-zh.srt")
		asrSub := filepath.Join(root, "Topic Title - Author (1080p, BiliBili) via VidBee.f100027.asr-zh.vtt")
		otherSub := filepath.Join(root, "Other Video via VidBee.ai-zh.srt")
		for _, p := range []string{video, aiSub, asrSub, otherSub} {
			if err := os.WriteFile(p, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		result, err := (AutoFileMatcher{PreferredLanguages: []string{"zh"}}).Match(video)
		if err != nil {
			t.Fatalf("Match: %v", err)
		}
		got := result.Subtitles[filepath.Clean(video)]
		if len(got) != 2 || got[0] != aiSub || got[1] != asrSub {
			t.Fatalf("matched subtitles = %v, want [%s %s]", got, aiSub, asrSub)
		}
		if CaptionLanguageFamily("asr-zh") != "zh" || CaptionLanguageFamily("asr-en_US") != "en" {
			t.Fatalf("CaptionLanguageFamily failed for asr-* tags: zh=%q en=%q",
				CaptionLanguageFamily("asr-zh"), CaptionLanguageFamily("asr-en_US"))
		}
	})
	t.Run("user selects Japanese or Western encodings and sees their available language codes", func(t *testing.T) {
		// Given the bytes for Japanese Shift-JIS text and Western smart quotes.
		japanese := []byte{0x82, 0xb1, 0x82, 0xf1, 0x82, 0xc9, 0x82, 0xbf, 0x82, 0xcd}
		western := []byte{0x93, 'H', 'i', 0x94}
		// When they use language hints or explicitly enter a code-page alias.
		a, err := Decode(japanese, "auto", "ja")
		if err != nil || string(a) != "こんにちは" {
			t.Fatalf("Japanese: %q, %v", a, err)
		}
		b, err := Decode(western, "cp1252")
		// Then the conversion is UTF-8 and unsupported choices report an error.
		if err != nil || string(b) != "“Hi”" {
			t.Fatalf("Western: %q, %v", b, err)
		}
		if _, err := Decode(western, "utf-8"); err == nil {
			t.Fatal("invalid UTF-8 accepted")
		}
		if _, err := Decode(western, "EUC-TW"); err == nil {
			t.Fatal("unsupported encoding accepted")
		}
		if len(Encodings()) < 40 || len(ISO639()) < 650 || LanguageCode("ger") != "de" || LanguageName("pt-BR") != "Portuguese" {
			t.Fatal("encoding or language catalog is incomplete")
		}
	})
}

func TestUserReadsRealWorldSubtitleResponseFormats(t *testing.T) {
	t.Run("user receives no results for Shooter's binary sentinel and can read a compressed download", func(t *testing.T) {
		// Given the binary no-match response observed in the live Shooter probe
		// and a previously returned subtitle link serving a gzip file.
		const contents = "1\n00:00:01,000 --> 00:00:03,000\nHello\n"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/search":
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte{0xff})
			case "/subtitle":
				w.Header().Set("Content-Encoding", "gzip")
				outer := gzip.NewWriter(w)
				inner := gzip.NewWriter(outer)
				_, _ = io.WriteString(inner, contents)
				_ = inner.Close()
				_ = outer.Close()
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		path := filepath.Join(t.TempDir(), "movie.mkv")
		if err := os.WriteFile(path, make([]byte, 12288), 0600); err != nil {
			t.Fatal(err)
		}
		provider := NewShooterProvider(server.URL+"/search", server.Client())
		// When the user searches and downloads a separate known result.
		results, err := provider.Search(t.Context(), SearchRequest{MediaPath: path})
		if err != nil || len(results) != 0 {
			t.Fatalf("no-match response returned %v, %v", results, err)
		}
		files, err := provider.Download(t.Context(), Candidate{ProviderID: ShooterID, Files: []RemoteFile{{Name: "movie.srt.gz", URL: "/subtitle"}}})
		// Then the plain subtitle file is returned with its playback extension.
		if err != nil || len(files) != 1 || files[0].Name != "movie.srt" || string(files[0].Data) != contents {
			t.Fatalf("download = %+v, %v", files, err)
		}
	})
}
