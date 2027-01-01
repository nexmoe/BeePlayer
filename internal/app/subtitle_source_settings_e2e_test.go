// Surface: offscreen Settings, application credential host, and SubDL HTTP.
package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
)

func TestSubtitleEnglishTitleLookupUsesLocalizedTitleAndYear(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			if r.URL.Query().Get("query") != "Le Signal" || r.URL.Query().Get("language") != "fr-FR" || r.URL.Query().Get("year") != "2024" {
				t.Errorf("incorrect localized metadata search: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"results":[{"id":11,"title":"Le Signal","release_date":"1996-01-01"},{"id":42,"title":"Le Signal","release_date":"2024-10-10"}]}`)
		case "/movie/42":
			if r.URL.Query().Get("language") != "en-US" {
				t.Errorf("English detail language was not requested: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"id":42,"title":"The Signal","release_date":"2024-10-10"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	provider, err := library.NewTMDB(library.TMDBOptions{BaseURL: server.URL, APIKey: "fixture", Client: server.Client()})
	checkPluginE2E(t, err)
	var registry library.ScraperRegistry
	checkPluginE2E(t, registry.RegisterProvider(provider))
	if title, year := lookupSubtitleEnglishTitle(t.Context(), &registry, "fr-FR", subtitle.SearchRequest{Title: "Le Signal", Year: 2024}); title != "The Signal" || year != 2024 {
		t.Fatalf("English title lookup = %q, %d", title, year)
	}
}

func TestUserUpdatesSubtitleSourceCredentialsInSettings(t *testing.T) {
	t.Run("user keeps a working subtitle source after a failed save and can replace and clear its key", func(t *testing.T) {
		// Given a configured subtitle source that returns the catalog for the
		// account represented by the request key.
		const priorKey, rejectedKey, replacementKey = "fixture-prior-key", "fixture-rejected-key", "fixture-replacement-key"
		mux := http.NewServeMux()
		serve := func(w http.ResponseWriter, r *http.Request) {
			key := r.URL.Query().Get("api_key")
			catalog, ok := map[string]string{priorKey: "Lesson.Prior.zh-CN.srt", replacementKey: "Lesson.Replacement.zh-CN.srt"}[key]
			if !ok {
				http.Error(w, key, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/me" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
				return
			}
			if r.URL.Query().Get("film_name") != "Lesson" {
				http.Error(w, "expected a title search", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true, "results": []map[string]any{{"name": "Lesson"}},
				"subtitles": []map[string]string{{"name": catalog, "language": "ZH", "url": "/subtitle/" + catalog + ".zip"}},
			})
		}
		mux.HandleFunc("GET /me", serve)
		mux.HandleFunc("GET /subtitles", serve)
		server := httptest.NewServer(mux)
		t.Cleanup(server.Close)
		a := v2App(t, t.TempDir())
		a.Subtitles = subtitle.NewRegistry(subtitle.NewSubDLProvider(server.URL, server.URL, server.Client()))
		a.Players.Deps.Subtitles = a.Subtitles
		ctx := t.Context()
		checkPluginE2E(t, a.configureOnlineSubtitleProvider(ctx, subtitle.SubDLID, settings.SubtitleSourceDraft{Key: priorKey}))
		checkPluginE2E(t, a.Config.Set(config.KeyOnlineSubProviders, []string{subtitle.SubDLID}))
		search := func(ids []string) subtitle.SearchResult {
			t.Helper()
			result, err := a.Subtitles.SearchOnline(ctx, subtitle.SearchRequest{Query: "Lesson"}, ids, a.prepareOnlineSubtitleProvider, nil)
			checkPluginE2E(t, err)
			return result
		}
		expectCatalog := func(want string) {
			t.Helper()
			result := search(config.OnlineSubtitleProviderIDs(a.Config))
			if len(result.Sources) != 1 || result.Sources[0].State != subtitle.SourceAvailable || len(result.Candidates) != 1 || result.Candidates[0].Name != want {
				t.Fatalf("search after settings change: sources=%+v candidates=%+v", result.Sources, result.Candidates)
			}
		}
		expectCatalog("Lesson.Prior.zh-CN.srt")
		window := a.newSettingsWindow("subtitle settings test", "test", &UpdateController{config: a.Config})
		window.OpenOnlineSubtitleSettings(subtitle.SubDLID, nil)
		view := ui.NewTester(window.View(), 1320, 1160)
		t.Cleanup(view.Close)
		hasText := func(label string) bool {
			view.Frame()
			return view.HasText(label)
		}
		enterKey := func(value string) {
			t.Helper()
			checkPluginE2E(t, view.Focus(i18n.T("settings.subtitles.apiKey")))
			view.Key(ui.Cmd, ui.KeyA)
			view.Type(value)
			checkPluginE2E(t, view.Click(i18n.T("settings.subtitles.sourceVerify")))
		}

		// When the user enters a rejected key, Settings shows the error and
		// the next search continues using the previously saved key.
		enterKey(rejectedKey)
		waitForPlugin(t, "subtitle credentials rejected", func() bool { return hasText(i18n.T("settings.subtitles.sourceUnauthorized")) })
		expectCatalog("Lesson.Prior.zh-CN.srt")

		// When they save the valid replacement, the next search uses its
		// catalog without restarting the application or re-opening Settings.
		enterKey(replacementKey)
		waitForPlugin(t, "subtitle credentials saved", func() bool { return hasText(i18n.T("settings.subtitles.sourceSaved")) })
		expectCatalog("Lesson.Replacement.zh-CN.srt")

		// Then clearing credentials disables automatic participation and a
		// subsequent query to that source reports that it needs configuration.
		checkPluginE2E(t, view.Click(i18n.T("settings.subtitles.sourceRemoveKey")))
		waitForPlugin(t, "subtitle source needs setup", func() bool { return hasText(i18n.T("settings.subtitles.sourceNeedsSetup")) })
		if active := config.OnlineSubtitleProviderIDs(a.Config); slices.Contains(active, subtitle.SubDLID) {
			t.Fatalf("source is still enabled after clearing credentials: %v", active)
		}
		result := search([]string{subtitle.SubDLID})
		if len(result.Sources) != 1 || result.Sources[0].State != subtitle.SourceNotConfigured || len(result.Candidates) != 0 {
			t.Fatalf("removed credentials still exposed the subtitle catalog: sources=%+v candidates=%+v", result.Sources, result.Candidates)
		}
	})
}
