// Surface: language settings, library and catalog metadata, and native detail shelves.
package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestScrapeLanguageOrder(t *testing.T) {
	t.Run("user sees active scrapers follow the system language and can keep a custom order", func(t *testing.T) {
		// Given all built-in scrapers and an app following the system.
		view := ui.NewTester(func() {}, 390, 850)
		defer view.Close()
		defer view.SetLocale("")
		a := newV2App(t, t.TempDir())
		checkPluginE2E(t, a.Secrets.Set(config.TMDBAPIKeySecret, []byte("test")))
		checkPluginE2E(t, a.Secrets.Set(config.OMDBAPIKeySecret, []byte("test")))
		checkPluginE2E(t, a.ensureMediaPlatform())
		check := func(want ...string) {
			t.Helper()
			if got := a.ActiveScraperNames(); !slices.Equal(got, want) {
				t.Errorf("active sources in %s = %v, want %v", a.scrapeLanguage(), got, want)
			}
		}
		// When the system changes languages and then the user selects an app language.
		view.SetLocale("zh-Hans-CN")
		check("Douban", "TMDB", "Bangumi", "OMDb", "TVmaze", "Apple TV", "哔哩哔哩番剧刮削器")
		view.SetLocale("ja-JP")
		check("Bangumi", "TMDB", "Apple TV", "TVmaze", "OMDb", "Douban", "bilibili アニメ・ドラマ スクレーパー")
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "ko"))
		check("TMDB", "Apple TV", "TVmaze", "OMDb", "Bangumi", "Douban", "빌리빌리 애니메이션·TV 스크래퍼")
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "en"))
		check("TMDB", "OMDb", "TVmaze", "Apple TV", "Douban", "Bangumi", "Bilibili Anime & TV Scraper")
		// Then custom priority persists across language changes, and resetting it restores automatic order.
		checkPluginE2E(t, a.Config.Set(config.KeyScraperPriority, " itunes , tvmaze "))
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "zh-CN"))
		check("TMDB", "Apple TV", "TVmaze", "Douban", "OMDb", "Bangumi", "哔哩哔哩番剧刮削器")
		checkPluginE2E(t, a.Config.Set(config.KeyScraperPriority, nil))
		checkPluginE2E(t, a.Config.Set(config.KeyScraperDoubanEnabled, false))
		check("TMDB", "Bangumi", "OMDb", "TVmaze", "Apple TV", "哔哩哔哩番剧刮削器")
	})
}

// Both adapters read the same movie, including a mixed-language review page.
func localizedMovie(t *testing.T) *Application {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/search/weixin":
			fmt.Fprint(w, `{"items":[{"target_type":"movie","target":{"id":"7","title":"Rain"}}]}`)
		case "/search/movie":
			fmt.Fprint(w, `{"results":[{"id":9,"title":"Rain"}]}`)
		case "/api/v2/movie/7":
			fmt.Fprint(w, `{"id":"7","title":"Rain","intro":"豆瓣简介","rating":{"value":8.5,"max":10}}`)
		case "/api/v2/movie/7/photos":
			fmt.Fprint(w, `{"photos":[]}`)
		case "/movie/9":
			overview := "A rainy evening"
			if r.URL.Query().Get("language") == "zh-CN" {
				overview = "另一份中文简介"
			}
			fmt.Fprintf(w, `{"id":9,"title":"Rain","overview":%q,"vote_average":7.5}`, overview)
		case "/api/v2/movie/7/interests":
			fmt.Fprint(w, `{"interests":[{"id":"1","user":{"name":"Leaf"},"comment":"雨后的街道"},{"id":"2","user":{"name":"Sky"},"comment":"After the rain"}]}`)
		case "/api/v2/movie/7/reviews":
			fmt.Fprint(w, `{"reviews":[{"id":"3","title":"D1","abstract":"雨中漫步"},{"id":"4","title":"D2","abstract":"A walk in the rain."}]}`)
		case "/movie/9/reviews":
			body := map[string]string{"zh-CN": "小城的雨", "en-US": "Rain in a small town", "ja-JP": "小さな町の雨", "ko-KR": "작은 마을의 비"}[r.URL.Query().Get("language")]
			fmt.Fprintf(w, `{"id":9,"results":[{"id":"a","author":"T1","content":"☔☔☔"},{"id":"b","author":"T2","content":%q}]}`, body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyTmdbMirrorURL, server.URL))
	checkPluginE2E(t, a.Secrets.Set(config.TMDBAPIKeySecret, []byte("test")))
	checkPluginE2E(t, a.ensureMediaPlatform())
	d, err := library.NewDouban(library.DoubanOptions{BaseURL: server.URL, MinInterval: time.Millisecond})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(d))
	return a
}

func TestScrapeLanguageMerge(t *testing.T) {
	t.Run("user gets matching source priority in rematch search, the library and an online catalog", func(t *testing.T) {
		// Given a film with equally reliable matches and distinct ratings and Chinese descriptions.
		a := localizedMovie(t)
		ctx := t.Context()
		film := library.MediaItem{ID: "rain", Kind: "movie", Title: "Rain", ExternalIDsJSON: `{"douban":"7","tmdb":"9"}`}
		checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "zh-Hans"))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, film))
		// When searching and scraping from the library in Chinese.
		candidates, err := a.SearchRematchCandidates(ctx, film.ID, "Rain")
		checkPluginE2E(t, err)
		if len(candidates) != 2 || candidates[0].ProviderID != "douban" || candidates[0].Score != candidates[1].Score {
			t.Errorf("rematch candidates = %+v", candidates)
		}
		q := a.Library.ScrapeQueue
		checkPluginE2E(t, q.Run(ctx, film.ID))
		saved, err := a.LibraryDB.GetMediaItem(ctx, film.ID)
		checkPluginE2E(t, err)
		if saved.Overview != "豆瓣简介" || saved.Rating != 8.5 || len(library.DecodeMediaMetadata(saved.MetadataJSON).Ratings) != 2 {
			t.Errorf("indexed overview and ratings = %q, %v, %s", saved.Overview, saved.Rating, saved.MetadataJSON)
		}
		// Then each catalog request uses its own language even if the app language has since changed.
		for _, tc := range []struct {
			language, overview string
			rating             float64
		}{
			{"en-US", "A rainy evening", 7.5}, {"zh-CN", "豆瓣简介", 8.5},
		} {
			item, _, err := q.ScrapeCatalog(ctx, library.CatalogScrape{Item: film, Language: tc.language, Primary: true})
			checkPluginE2E(t, err)
			if item.Overview != tc.overview || item.Rating != tc.rating {
				t.Errorf("catalog %s got %q, %v", tc.language, item.Overview, item.Rating)
			}
		}
	})
}

func TestDetailReviewLanguage(t *testing.T) {
	t.Run("user sees language-appropriate comments and reviews when switching locale", func(t *testing.T) {
		// Given reviews in multiple languages from both providers, including mixed results from one provider.
		a := localizedMovie(t)
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), library.MediaItem{ID: "rain", Kind: "movie", Title: "Rain", ScrapeLocked: true, ExternalIDsJSON: `{"douban":"7","tmdb":"9"}`}))
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1740, 1370)
		defer view.Close()
		defer view.SetLocale("")
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("rain")
		// When switching languages on the open detail, including a return to cached results.
		for _, tc := range []struct {
			locale, body, comment string
			order                 []string
		}{
			{"zh-Hans", "小城的雨", "Leaf", []string{"D1", "T2", "D2", "T1"}},
			{"en", "Rain in a small town", "Sky", []string{"T2", "D2", "T1"}},
			{"ja", "小さな町の雨", "Leaf", []string{"T2", "T1", "D1", "D2"}},
			{"ko", "작은 마을의 비", "Leaf", []string{"T2", "T1", "D1", "D2"}},
			{"zh-Hans", "小城的雨", "Leaf", []string{"D1", "T2", "D2", "T1"}},
		} {
			view.SetLocale(tc.locale)
			waitForPlugin(t, "both review sources in "+tc.locale, func() bool {
				view.Advance(100 * time.Millisecond)
				return view.HasText(tc.body) && view.HasText("D2") && view.HasText("Sky") &&
					(tc.locale == "en" || view.HasText("D1") && view.HasText("Leaf"))
			})
			// Then English omits Chinese comments and reviews, which reappear
			// when the user leaves English. Visible reviews retain their order.
			left := func(label string) float32 {
				t.Helper()
				r, ok := view.Find(label)
				if !ok {
					t.Fatalf("missing %s in %s", label, tc.locale)
				}
				return r.X
			}
			for i, name := range tc.order[1:] {
				if left(tc.order[i]) >= left(name) {
					t.Errorf("%s expected %s before %s", tc.locale, tc.order[i], name)
				}
			}
			if tc.locale == "en" {
				if view.HasText("Leaf") || view.HasText("D1") {
					t.Error("Chinese reviews or comments remained visible in English")
				}
			} else if (left("Leaf") < left("Sky")) != (tc.comment == "Leaf") {
				t.Errorf("%s wrong short comment order", tc.locale)
			}
		}
	})
}
