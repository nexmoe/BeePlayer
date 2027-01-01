package subtitle

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestUserDownloadsChineseSubtitlesFromSubF2M(t *testing.T) {
	t.Run("user searches by title and chooses the right episode from a public pack", func(t *testing.T) {
		// Given a season search and a public Chinese subtitle listing.
		const subtitleText = "1\n00:00:00,100 --> 00:00:02,000\n我们已经找到这段简体中文字幕。\n"
		archive := onlineZIP(t, map[string]string{
			"Example.S01E01.srt": subtitleText,
			"Example.S01E03.srt": subtitleText,
		})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method != http.MethodGet || req.Header.Get("Authorization") != "" || req.Header.Get("Api-Key") != "" {
				http.Error(w, "public GET required", http.StatusBadRequest)
				return
			}
			switch req.URL.Path {
			case "/subtitles/searchbytitle":
				if req.URL.Query().Get("query") != "Example" {
					http.Error(w, "encoded title is required", http.StatusBadRequest)
					return
				}
				fmt.Fprint(w, `<ul><li><div class="title"><a href="/subtitles/example-first-season">Example - First Season (2023)</a></div></li>
					<li><div class="title"><a href="/subtitles/example-second-season">Example - Second Season (2023)</a></div></li></ul>`)
			case "/subtitles/example-first-season/chinese-bg-code":
				fmt.Fprint(w, `<ul class="sublist larglist">
					<li class="item"><div class="col-info"><ul class="scrolllist"><li>Example.S01E01-06.WEB-DL</li></ul></div>
						<a class="download icon-download" href="/subtitles/example-first-season/chinese-bg-code/300"></a></li>
					<li class="item"><div class="col-info"><ul class="scrolllist"><li>Example.S01E02.WEB-DL</li></ul></div>
						<a class="download icon-download" href="/subtitles/example-first-season/chinese-bg-code/301"></a></li>
					</ul>`)
			case "/subtitles/example-first-season/chinese-bg-code/300":
				fmt.Fprint(w, `<a id="downloadButton" href="/subtitles/example-first-season/chinese-bg-code/300/download">Download</a>`)
			case "/subtitles/example-first-season/chinese-bg-code/300/download":
				http.Redirect(w, req, "/subtitles/chinese-bg-code/2023/example-300.zip", http.StatusFound)
			case "/subtitles/chinese-bg-code/2023/example-300.zip":
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write(archive)
			default:
				http.NotFound(w, req)
			}
		}))
		defer server.Close()
		provider := NewSubF2MProvider(server.URL, server.Client())
		query := SearchRequest{Title: "Example", Year: 2023, Season: 1, Episode: 3, Languages: []string{"zh-Hans"}}
		// When the user searches and downloads the available pack.
		candidates, err := provider.Search(t.Context(), query)
		if err != nil || len(candidates) != 1 {
			t.Fatalf("search returned %d results, err=%v", len(candidates), err)
		}
		ranked := RankOnlineCandidates(query, candidates, true)
		if len(ranked) != 1 || !ranked[0].SeasonPack || ranked[0].Language != "zh-Hans" || ranked[0].AutoEligible {
			t.Fatalf("public pack ranking = %+v", ranked)
		}
		files, err := provider.Download(t.Context(), ranked[0])
		if err != nil {
			t.Fatal(err)
		}
		// Then the validator selects episode three and confirms the script.
		validated, err := ValidateOnlineDownload(t.Context(), query, files, "auto")
		if err != nil || validated.Name != "Example.S01E03.srt" || validated.Language != "zh-Hans" {
			t.Fatalf("validated file %q (%s), err=%v", validated.Name, validated.Language, err)
		}
	})

	t.Run("user cannot download an advertised file from an untrusted origin", func(t *testing.T) {
		// Given a listing page whose download button unexpectedly changes origin.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `<a id="downloadButton" href="https://example.invalid/subtitles/redirect.zip">Download</a>`)
		}))
		defer server.Close()
		provider := NewSubF2MProvider(server.URL, server.Client())
		// When a valid same-site candidate points to that button.
		files, err := provider.Download(t.Context(), Candidate{ProviderID: SubF2MID, ID: "/subtitles/example/chinese-bg-code/300"})
		// Then the user receives a source error without fetching the other site.
		if len(files) != 0 || err == nil || !strings.Contains(err.Error(), "outside its configured origin") {
			t.Fatalf("download from untrusted origin: %d files, err=%v", len(files), err)
		}
	})

	t.Run("user does not follow a download redirected to a different host", func(t *testing.T) {
		// Given a public detail page and its same-site download endpoint.
		const id = "/subtitles/example/chinese-bg-code/300"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case id:
				fmt.Fprintf(w, `<a id="downloadButton" href="%s/download">Download</a>`, id)
			case id + "/download":
				http.Redirect(w, req, "https://example.invalid/subtitles/other.zip", http.StatusFound)
			default:
				http.NotFound(w, req)
			}
		}))
		defer server.Close()
		provider := NewSubF2MProvider(server.URL, server.Client())
		// When the visible download leads to an arbitrary off-site redirect.
		files, err := provider.Download(t.Context(), Candidate{ProviderID: SubF2MID, ID: id})
		// Then the source rejects the redirect before visiting that host.
		if len(files) != 0 || err == nil || err.Error() != "invalid SubF2M redirect" {
			t.Fatalf("untrusted redirect: %d files, err=%v", len(files), err)
		}
	})
}

func TestUserFindsChineseSubtitleOnLiveSubF2M(t *testing.T) {
	if os.Getenv("BEEPLAYER_LIVE_SUBTITLE_TEST") != "1" {
		t.Skip("set BEEPLAYER_LIVE_SUBTITLE_TEST=1 to verify the public service")
	}
	t.Run("user downloads a Chinese episode from the public site without credentials", func(t *testing.T) {
		// Given a recognizable first-season title and episode three.
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		query := SearchRequest{Title: "The Last of Us", Season: 1, Episode: 3, Languages: []string{"zh-Hans"}}
		provider := NewSubF2MProvider("", nil)
		// When they search and download the offered Chinese pack.
		found, err := provider.Search(ctx, query)
		ranked := RankOnlineCandidates(query, found, true)
		if err != nil || len(ranked) == 0 {
			t.Fatalf("public search returned %d usable candidates, err=%v", len(ranked), err)
		}
		selected := ranked[0]
		for _, candidate := range ranked {
			if strings.HasSuffix(candidate.ID, "/3064050") {
				selected = candidate
				break
			}
		}
		files, err := provider.Download(ctx, selected)
		if err != nil {
			t.Fatal(err)
		}
		// Then the download contains a readable Simplified Chinese episode.
		// Report metadata only; do not print the caption text.
		validated, err := ValidateOnlineDownload(ctx, query, files, "auto")
		if err != nil || validated.Language != "zh-Hans" || !strings.Contains(strings.ToUpper(validated.Name), "S01E03") {
			t.Fatalf("download validation = %q (%s), err=%v", validated.Name, validated.Language, err)
		}
		t.Logf("%d ranked candidates, %s, %s, bilingual=%t", len(ranked), validated.Name, validated.Language, validated.Bilingual)
	})
}
