package subtitle

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestUserFindsOnlineSubtitlesForTheCurrentRelease(t *testing.T) {
	t.Run("user gets a fast subtitle match while the other source is still searching", func(t *testing.T) {
		// Given an unindexed episode and two enabled, authenticated services.
		allowSlow := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/subtitles":
				if req.URL.Query().Get("query") != "Sample" || req.Header.Get("Api-Key") != "test-key" {
					http.Error(w, "invalid query", http.StatusBadRequest)
					return
				}
				fmt.Fprint(w, `{"data":[{"attributes":{"language":"zh-cn","files":[{"file_id":11,"file_name":"Sample.S02E03.WEB-DL-TEAM.ass"},{"file_id":12,"file_name":"Sample.S02E04.WEB-DL-TEAM.ass"}]}}]}`)
			case "/sub/search":
				select {
				case <-allowSlow:
					w.Header().Set("Retry-After", "20")
					w.WriteHeader(http.StatusTooManyRequests)
				case <-req.Context().Done():
				}
			default:
				http.NotFound(w, req)
			}
		}))
		defer server.Close()
		registry := NewRegistry(NewOpenSubProvider(server.URL, "test-key", "", server.Client()), NewAssrtProvider(server.URL, "test-token", server.Client()))
		query := DescribeOnlineMedia("Sample.S02E03.1080p.WEB-DL-TEAM.mkv")
		query.Languages = []string{"zh-Hans"}

		// When the user searches, the slow source is withheld until the fast
		// source's candidate is visible.
		var progressive bool
		result, err := registry.SearchOnline(t.Context(), query, []string{AssrtID, OpenSubID}, nil, func(update SearchResult) {
			if !update.Complete && len(update.Candidates) == 1 && !progressive {
				progressive = true
				close(allowSlow)
			}
		})

		// Then the correct season, episode and release are offered, with the
		// conflicting episode omitted and the other source's limit reported.
		if err != nil || !progressive || !result.Complete {
			t.Fatalf("progressive result = %t, complete = %t, err = %v", progressive, result.Complete, err)
		}
		if len(result.Candidates) != 1 || result.Candidates[0].ID != "11" ||
			!result.Candidates[0].AutoEligible || !slices.Contains(result.Candidates[0].Evidence, "release_group") {
			t.Fatalf("online candidates = %+v", result.Candidates)
		}
		if len(result.Sources) != 2 || result.Sources[0].State != SourceLimited || result.Sources[1].State != SourceAvailable {
			t.Fatalf("online sources = %+v", result.Sources)
		}
	})

	t.Run("user searches a numbered NAS file and only matching edits qualify automatically", func(t *testing.T) {
		// Given a numbered chapter stored under a season folder.
		query := DescribeOnlineMedia("剧名/Season 02/03.mkv")
		if query.Title != "剧名" || !query.HasSeason || query.Season != 2 || query.Episode != 3 {
			t.Fatalf("parsed media = %+v", query)
		}
		query.Edition = "director s cut"
		// When the source returns the same episode for a different cut.
		ranked := RankOnlineCandidates(query, []Candidate{{ProviderID: AssrtID, ID: "1", Name: "剧名.S02E03.Theatrical.ass", HashMatch: true}}, true)
		// Then it remains visible with a conflict, without automatic selection.
		if len(ranked) != 1 || ranked[0].Confidence != ConfidenceConflict || ranked[0].AutoEligible {
			t.Fatalf("conflicting cut = %+v", ranked)
		}
	})

	t.Run("user reviewing a season gets a pack without automatic episode selection", func(t *testing.T) {
		query := SearchRequest{Title: "Sample", IMDbID: "tt12", Season: 2, HasSeason: true, Source: "web-dl", ReleaseGroup: "TEAM"}
		pack := Candidate{ProviderID: SubF2MID, ID: "pack", Title: "Sample", IMDbID: "tt12", Season: 2, SeasonPack: true, Source: "web-dl", ReleaseGroup: "TEAM"}
		ranked := RankOnlineCandidates(query, []Candidate{pack}, true)
		if len(ranked) != 1 || ranked[0].Confidence != ConfidencePossible || ranked[0].AutoEligible {
			t.Fatalf("season pack = %+v", ranked)
		}
	})
}

func TestUserDownloadsAnOnlineSubtitlePack(t *testing.T) {
	const words = "1\n00:00:01,000 --> 00:00:03,000\n我们正在讨论这件事，请听我说。\nYou are here with the team.\n"

	t.Run("user receives the requested episode and verified simplified bilingual dialogue", func(t *testing.T) {
		// Given a whole-season archive with different episode filenames.
		data := onlineZIP(t, map[string]string{"S02E02.en.srt": words, "Subs/S02E03.zh.srt": words})
		query := SearchRequest{Season: 2, Episode: 3, Languages: []string{"zh-Hans"}}
		// When the user downloads the pack for episode three.
		found, err := ValidateOnlineDownload(t.Context(), query, []DownloadedFile{{Name: "pack.zip", Data: data, Delay: time.Second}}, "auto")
		// Then only the correct episode is picked and the text confirms the language.
		if err != nil || found.Name != "S02E03.zh.srt" || found.Language != "zh-Hans" || !found.Bilingual || found.Delay != time.Second {
			t.Fatalf("validated subtitle = {%q %q %t %v}, %v", found.Name, found.Language, found.Bilingual, found.Delay, err)
		}
	})

	t.Run("user gets an explicit error for another episode or a malformed package", func(t *testing.T) {
		// Given an archive with only episode two, or with an invalid member path.
		other := onlineZIP(t, map[string]string{"S02E02.srt": words})
		invalid := onlineZIP(t, map[string]string{"../S02E03.srt": words})
		query := SearchRequest{Season: 2, Episode: 3}
		// When the user tries to load the results for episode three.
		_, otherErr := ValidateOnlineDownload(t.Context(), query, []DownloadedFile{{Name: "wrong.zip", Data: other}}, "auto")
		_, invalidErr := ValidateOnlineDownload(t.Context(), query, []DownloadedFile{{Name: "invalid.zip", Data: invalid}}, "auto")
		// Then neither is reported as a usable current-episode subtitle.
		if !errors.Is(otherErr, ErrSubtitleEpisodeMismatch) || !errors.Is(invalidErr, ErrSubtitleArchive) {
			t.Fatalf("download errors = %v, %v", otherErr, invalidErr)
		}
	})
}

func onlineZIP(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, data := range entries {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
