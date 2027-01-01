package welcome

import (
	"errors"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
)

func (w *WelcomeWindow) openAgentHistoryOrigin(origin harness.ThreadOrigin, mediaKey string) error {
	if !agentpane.IsVideoHistoryOrigin(origin, mediaKey) {
		return w.OpenAgentOrigin(origin)
	}
	if open := w.deps.AppActions.OpenAgentOrigin; open != nil {
		if err := open(origin, mediaKey); err != nil {
			return err
		}
		w.homeAgent.dismissImmediate()
		return nil
	}
	return errors.New(i18n.T("sidebar.agent.history.originUnavailable"))
}

// OpenAgentOrigin navigates to the page saved when the conversation started.
func (w *WelcomeWindow) OpenAgentOrigin(origin harness.ThreadOrigin) error {
	nav := map[string]string{
		"home": NavHome, "library": NavAllMedia, "movies": NavMovies, "series": NavSeries, "videos": NavVideos,
		"me": NavMe, "recents": NavRecents, "favorites": NavFavorites, "downloads": NavDownloads,
		"sources": NavSources, "about": NavAbout,
	}[origin.Page]
	var navigate func()
	switch {
	case nav != "":
		navigate = func() { w.SelectNav(nav) }
	case origin.Page == "settings":
		navigate = func() { w.OpenSettings(origin.Target) }
	case origin.Page == "ai-settings":
		navigate = func() { w.OpenSettings("ai") }
	case origin.Page == "detail" && origin.Target != "":
		navigate = func() { w.OpenDetail(origin.Target) }
	case origin.Page == "source-browser" && origin.Target != "":
		navigate = func() { w.OpenSource(origin.Target) }
	case origin.Page == "plugin" && origin.Target != "":
		navigate = func() { w.NavigatePluginRoute(origin.Target) }
	case origin.Page == "studio" && w.currentReviewCullHost() != nil:
		navigate = func() { w.SetWorkspaceMode(review.ModeStudio) }
	default:
		return errors.New(i18n.T("sidebar.agent.history.originUnavailable"))
	}
	w.homeAgent.dismissImmediate()
	w.CloseAuxSheet()
	if w.IsPlayerFullScreen() {
		w.MinimizePlayer()
	}
	w.SetWorkspaceMode(review.ModeCinema)
	w.searchQuery.Set("")
	if isLibraryNav(nav) {
		w.selectCatalogSource("")
		w.libraryCategory.Set(CategoryAll)
	}
	navigate()
	return nil
}
