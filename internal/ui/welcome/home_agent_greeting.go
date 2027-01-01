package welcome

import (
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
)

type homeAgentGreeting struct {
	Bubble      string
	Title       string
	Description string
	Starters    []string
}

func truncateGreetingToken(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	if text == "" || maxRunes <= 0 {
		return ""
	}
	r := []rune(text)
	if len(r) <= maxRunes {
		return text
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

func homeAgentTimeGreetingKey(now time.Time) string {
	hour := now.Hour()
	switch {
	case hour >= 5 && hour < 12:
		return "sidebar.agent.greeting.morning"
	case hour >= 12 && hour < 18:
		return "sidebar.agent.greeting.afternoon"
	case hour >= 18 && hour < 23:
		return "sidebar.agent.greeting.evening"
	default:
		return "sidebar.agent.greeting.night"
	}
}

func (w *WelcomeWindow) detailTitleForGreeting(id string) string {
	if title := strings.TrimSpace(w.detailCardTitle); title != "" {
		return title
	}
	if w.deps.Library != nil && id != "" {
		if det, ok := w.deps.Library.GetDetail(id); ok && det != nil {
			return strings.TrimSpace(det.Title)
		}
	}
	return ""
}

func (w *WelcomeWindow) sourceNameForGreeting(id string) string {
	for _, src := range w.sourceItems {
		if src.ID == id {
			return strings.TrimSpace(src.Name)
		}
	}
	return ""
}

// homeAgentGreeting resolves a reactive, page- and time-aware greeting for
// both the floating launcher bubble and the empty chat state.
func (w *WelcomeWindow) homeAgentGreeting() homeAgentGreeting {
	detailID := ""
	if w.detailID != nil {
		detailID = w.detailID.Get()
	}
	if detailID != "" {
		title := w.detailTitleForGreeting(detailID)
		bubble := i18n.T("sidebar.agent.greeting.detail")
		heading := bubble
		if title != "" {
			bubble = i18n.Tf("sidebar.agent.greeting.detailNamed", map[string]any{"title": truncateGreetingToken(title, 18)})
			heading = i18n.Tf("sidebar.agent.greeting.detailNamed", map[string]any{"title": truncateGreetingToken(title, 28)})
		}
		return homeAgentGreeting{
			Bubble:      bubble,
			Title:       heading,
			Description: i18n.T("sidebar.agent.greeting.detailDesc"),
			Starters: []string{
				i18n.T("sidebar.agent.starter.detailOverview"),
				i18n.T("sidebar.agent.starter.detailWorth"),
				i18n.T("sidebar.agent.starter.detailSimilar"),
			},
		}
	}

	nav := w.effectiveBrowseNav()
	switch {
	case isLibraryNav(nav):
		q := ""
		if w.searchQuery != nil {
			q = strings.TrimSpace(w.searchQuery.Get())
		}
		var bubble, heading string
		if q != "" {
			bubble = i18n.Tf("sidebar.agent.greeting.librarySearch", map[string]any{"query": truncateGreetingToken(q, 16)})
			heading = i18n.Tf("sidebar.agent.greeting.librarySearch", map[string]any{"query": truncateGreetingToken(q, 24)})
		} else {
			key := "sidebar.agent.greeting.library"
			if w.libraryCategory != nil {
				switch w.libraryCategory.Get() {
				case CategoryMovies:
					key = "sidebar.agent.greeting.libraryMovies"
				case CategorySeries:
					key = "sidebar.agent.greeting.librarySeries"
				}
			}
			bubble = i18n.T(key)
			heading = bubble
		}
		return homeAgentGreeting{
			Bubble:      bubble,
			Title:       heading,
			Description: i18n.T("sidebar.agent.greeting.libraryDesc"),
			Starters: []string{
				i18n.T("sidebar.agent.starter.libraryCompare"),
				i18n.T("sidebar.agent.starter.libraryPick"),
			},
		}

	case isMeNav(nav):
		key := "sidebar.agent.greeting.meRecents"
		if w.meTab != nil {
			switch w.meTab.Get() {
			case MeTabFavorites:
				key = "sidebar.agent.greeting.meFavorites"
			case MeTabDownloads:
				key = "sidebar.agent.greeting.meDownloads"
			}
		}
		msg := i18n.T(key)
		return homeAgentGreeting{
			Bubble:      msg,
			Title:       msg,
			Description: i18n.T("sidebar.agent.greeting.meDesc"),
			Starters: []string{
				i18n.T("sidebar.agent.starter.meResume"),
				i18n.T("sidebar.agent.starter.meFavoritePick"),
			},
		}

	case nav == NavSources:
		msg := i18n.T("sidebar.agent.greeting.sources")
		return homeAgentGreeting{
			Bubble:      msg,
			Title:       msg,
			Description: i18n.T("sidebar.agent.greeting.sourcesDesc"),
			Starters: []string{
				i18n.T("sidebar.agent.starter.sourcesCheck"),
				i18n.T("sidebar.agent.starter.sourcesTips"),
			},
		}

	case nav == NavSettings:
		msg := i18n.T("sidebar.agent.greeting.settings")
		return homeAgentGreeting{
			Bubble:      msg,
			Title:       msg,
			Description: i18n.T("sidebar.agent.greeting.settingsDesc"),
			Starters: []string{
				i18n.T("sidebar.agent.starter.settingsExplain"),
				i18n.T("sidebar.agent.starter.settingsOptimize"),
			},
		}
	}

	if srcID, ok := ParseSourceNavID(nav); ok {
		bubble := i18n.T("sidebar.agent.greeting.sources")
		heading := bubble
		if name := w.sourceNameForGreeting(srcID); name != "" {
			bubble = i18n.Tf("sidebar.agent.greeting.sourceBrowser", map[string]any{"source": truncateGreetingToken(name, 18)})
			heading = i18n.Tf("sidebar.agent.greeting.sourceBrowser", map[string]any{"source": truncateGreetingToken(name, 24)})
		}
		return homeAgentGreeting{
			Bubble:      bubble,
			Title:       heading,
			Description: i18n.T("sidebar.agent.greeting.sourcesDesc"),
			Starters: []string{
				i18n.T("sidebar.agent.starter.sourcesCheck"),
				i18n.T("sidebar.agent.starter.sourcesTips"),
			},
		}
	}

	if w.playerOpen != nil && w.playerMinimized != nil && w.playerOpen.Get() && w.playerMinimized.Get() {
		if host := w.ActivePlayerRoute(); host != nil {
			if title := strings.TrimSpace(host.PlayerSnapshot().Title); title != "" {
				return homeAgentGreeting{
					Bubble:      i18n.Tf("sidebar.agent.greeting.miniPlayer", map[string]any{"title": truncateGreetingToken(title, 18)}),
					Title:       i18n.Tf("sidebar.agent.greeting.miniPlayer", map[string]any{"title": truncateGreetingToken(title, 28)}),
					Description: i18n.T("sidebar.agent.generalChatDesc"),
					Starters: []string{
						i18n.T("sidebar.agent.starter.homePick"),
						i18n.T("sidebar.agent.starter.homeCharts"),
						i18n.T("sidebar.agent.starter.homeShort"),
					},
				}
			}
		}
	}

	now := time.Now()
	if w.homeAgent.now != nil {
		now = w.homeAgent.now()
	}
	msg := i18n.T(homeAgentTimeGreetingKey(now))
	return homeAgentGreeting{
		Bubble:      msg,
		Title:       msg,
		Description: i18n.T("sidebar.agent.generalChatDesc"),
		Starters: []string{
			i18n.T("sidebar.agent.starter.homePick"),
			i18n.T("sidebar.agent.starter.homeCharts"),
			i18n.T("sidebar.agent.starter.homeShort"),
		},
	}
}

func (w *WelcomeWindow) agentEmptyGreeting() agentpane.EmptyGreeting {
	g := w.homeAgentGreeting()
	return agentpane.EmptyGreeting{
		Title:       g.Title,
		Description: g.Description,
		Starters:    g.Starters,
	}
}
