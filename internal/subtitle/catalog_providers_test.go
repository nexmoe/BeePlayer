package subtitle

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testCatalogSubtitle = "1\n00:00:00,000 --> 00:00:02,000\n街道上的风停了。\n"

// surface: subtitle provider HTTP contracts
func TestOnlineSubtitleCatalogProviders(t *testing.T) {
	t.Run("user signs in to SubDL and downloads only the requested episode", func(t *testing.T) {
		// Given a SubDL-compatible catalogue with a pack for adjacent episodes.
		mux := http.NewServeMux()
		mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("api_key") != "catalog-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"status":true}`)
		})
		mux.HandleFunc("GET /subtitles", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("api_key") != "catalog-key" || q.Get("film_name") != "Harbour" ||
				q.Get("season_number") != "2" || q.Get("episode_number") != "3" ||
				q.Get("languages") != "ZH" || q.Get("unpack") != "1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"status":true,"results":[{"name":"Harbour","year":2026,"tmdb_id":42}],"subtitles":[{"release_name":"Harbour S02","url":"/subtitle/pack.zip","full_season":true,"unpack_files":[{"name":"Harbour.S02E02.srt","season":2,"episode":2,"language":"ZH","format":"srt","url":"/subtitle/pack/episode2"},{"name":"Harbour.S02E03.srt","season":2,"episode":3,"language":"ZH","format":"srt","url":"/subtitle/pack/episode3"}]}]}`)
		})
		mux.HandleFunc("GET /subtitle/pack/episode3", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("api_key") || r.Header.Get("X-Api-Key") != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, testCatalogSubtitle)
		})
		server := httptest.NewServer(mux)
		defer server.Close()
		p := NewSubDLProvider(server.URL, server.URL, server.Client())

		// When the user validates their key and searches for the third episode.
		if err := p.ValidateAPIKey(t.Context(), "catalog-key"); err != nil {
			t.Fatal(err)
		}
		p.SetAPIKey("catalog-key")
		candidates, err := p.Search(t.Context(), SearchRequest{Title: "Harbour", Season: 2, Episode: 3, HasSeason: true, HasEpisode: true, Languages: []string{"zh-Hans"}})
		// Then only the standalone subtitle for that episode can be downloaded.
		if err != nil || len(candidates) != 1 || candidates[0].Name != "Harbour.S02E03.srt" || candidates[0].TMDBID != "42" {
			t.Fatalf("candidates = %+v, error = %v", candidates, err)
		}
		files, err := p.Download(t.Context(), candidates[0])
		if err != nil || len(files) != 1 || string(files[0].Data) != testCatalogSubtitle {
			t.Fatalf("download count = %d, error = %v", len(files), err)
		}
	})

	t.Run("user finds a movie by title on SubSource and downloads a result", func(t *testing.T) {
		// Given the authenticated SubSource title lookup and download endpoints.
		var archive bytes.Buffer
		pack := zip.NewWriter(&archive)
		file, err := pack.Create("Harbour.2026.WEB-DL.zh.srt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(file, testCatalogSubtitle); err != nil {
			t.Fatal(err)
		}
		if err = pack.Close(); err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /subtitles/recent", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"success":true,"data":[]}`)
		})
		mux.HandleFunc("GET /movies/search", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("q") != "Harbour" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"success":true,"data":[{"movieId":10,"title":"Harbour","releaseYear":"1990"},{"movieId":42,"title":"Harbour","releaseYear":"2026"}]}`)
		})
		mux.HandleFunc("GET /subtitles", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("movieId") != "42" || r.URL.Query().Get("language") != "chinese_bg_code" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"success":true,"data":[{"subtitleId":314,"language":"chinese_bg_code","releaseInfo":["Harbour.2026.WEB-DL"]}]}`)
		})
		mux.HandleFunc("GET /subtitles/314/download", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(archive.Bytes())
		})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != "catalog-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			mux.ServeHTTP(w, r)
		}))
		defer server.Close()
		p := NewSubSourceProvider(server.URL, server.Client())

		// When the user validates a wrong key before saving the correct one.
		var status *HTTPError
		if err := p.ValidateAPIKey(t.Context(), "rejected"); !errors.As(err, &status) || status.Status != http.StatusUnauthorized {
			t.Fatalf("invalid key: %v", err)
		}
		if err := p.ValidateAPIKey(t.Context(), "catalog-key"); err != nil {
			t.Fatal(err)
		}
		p.SetAPIKey("catalog-key")
		candidates, err := p.Search(t.Context(), SearchRequest{Title: "Harbour", Year: 2026, Languages: []string{"zh"}})

		// Then the same-name older movie is excluded, and the chosen release is downloadable.
		if err != nil || len(candidates) != 1 || candidates[0].Year != 2026 || candidates[0].Release != "Harbour.2026.WEB-DL" {
			t.Fatalf("candidates = %+v, error = %v", candidates, err)
		}
		files, err := p.Download(t.Context(), candidates[0])
		if err != nil || len(files) != 1 {
			t.Fatalf("download count = %d, error = %v", len(files), err)
		}
		validated, err := ValidateOnlineDownload(t.Context(), SearchRequest{Title: "Harbour", Languages: []string{"zh"}}, files, "auto")
		if err != nil || validated.Name != "Harbour.2026.WEB-DL.zh.srt" {
			t.Fatalf("subtitle name = %q, error = %v", validated.Name, err)
		}
	})

	t.Run("user searches a named episode without entering credentials", func(t *testing.T) {
		// Given a SubVault episode with standard and SDH tracks of the same release.
		mux := http.NewServeMux()
		mux.HandleFunc("GET /shows/search/Harbour", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"shows":[{"id":"Harbour42","name":"Harbour"}]}`)
		})
		mux.HandleFunc("GET /subtitles/get/Harbour42/1/2/English", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"matchingSubtitles":[
				{"subtitleId":"sub42","version":"Harbour.S01E02.WEB-DL","language":"English","completed":true,"hearingImpaired":false},
				{"subtitleId":"sub43","version":"Harbour.S01E02.WEB-DL","language":"English","completed":true,"hearingImpaired":true}
			],"episode":{"show":"Harbour","season":1,"number":2}}`)
		})
		mux.HandleFunc("GET /subtitles/download/sub42", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "1\n00:00:00,000 --> 00:00:02,000\nThe wind stopped.\n")
		})
		server := httptest.NewServer(mux)
		defer server.Close()
		p := NewSubVaultProvider(server.URL, server.Client())

		// When the user searches for S01E02 and downloads the matching release.
		candidates, err := p.Search(t.Context(), SearchRequest{Title: "Harbour", Season: 1, Episode: 2, HasSeason: true, HasEpisode: true, Languages: []string{"en"}})
		if err != nil || len(candidates) != 2 || candidates[0].Episode != 2 || !candidates[0].HasEpisode {
			t.Fatalf("candidates = %+v, error = %v", candidates, err)
		}
		if !candidates[0].HearingImpairedKnown || candidates[0].HearingImpaired || !candidates[1].HearingImpairedKnown || !candidates[1].HearingImpaired {
			t.Fatal("the two tracks for the same release lost their standard and SDH labels")
		}
		files, err := p.Download(t.Context(), candidates[0])

		// Then the selected episode has a playable subtitle without a login.
		if err != nil || len(files) != 1 || files[0].Name != "Harbour.S01E02.WEB-DL.srt" ||
			!strings.Contains(string(files[0].Data), "The wind stopped.") {
			t.Fatalf("download count = %d, error = %v", len(files), err)
		}
	})
}
