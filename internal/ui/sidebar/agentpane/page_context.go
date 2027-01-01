package agentpane

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// PageContext contains display data only. Never put raw view models, routes,
// configuration, form fields or media URLs in Details.
type PageContext struct {
	Page       string         `json:"page"`
	Target     string         `json:"-"`
	Activity   string         `json:"activity"`
	Details    map[string]any `json:"details,omitempty"`
	MiniPlayer map[string]any `json:"miniPlayer,omitempty"`
}

// Titles and descriptions from a provider may themselves contain signed
// links. Remove links and paths before limiting the display text.
var contextLocation = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://\S+|(?:^|[[:space:](])(?:[a-z]:[\\/]|/|\\\\|~/)\S+`)

func ContextText(value string, limit int) string {
	value = strings.TrimSpace(contextLocation.ReplaceAllString(value, " "))
	for i := range value {
		if limit == 0 {
			return value[:i] + "…"
		}
		limit--
	}
	return value
}

func (a *Workspace) conversationOrigin(snapshot player.Snapshot) harness.ThreadOrigin {
	if a.host.PageContext != nil {
		page := ui.Untrack(a.host.PageContext)
		origin := harness.ThreadOrigin{Page: page.Page, Target: page.Target}
		switch origin.Page {
		case "library":
			if category, _ := page.Details["category"].(string); category == "movies" || category == "series" || category == "videos" {
				origin.Page = category
			}
		case "me":
			if tab, _ := page.Details["tab"].(string); tab != "" {
				origin.Page = tab
			}
		case "detail", "plugin":
			title, _ := page.Details["title"].(string)
			origin.Title = ContextText(title, 120)
		case "source-browser":
			name, _ := page.Details["source"].(string)
			origin.Title = ContextText(name, 120)
		case "settings":
			if page.Details["section"] == "ai" {
				origin.Page = "ai-settings"
			}
		}
		return origin
	}
	if a.host.ChatScope == "" {
		return harness.ThreadOrigin{Page: "player", Title: ContextText(snapshot.DisplayTitle(true), 120)}
	}
	return harness.ThreadOrigin{}
}

func (a *Workspace) pageContext(threadID string) string {
	var page PageContext
	if a.host.PageContext != nil {
		page = a.host.PageContext()
	} else if a.host.ChatScope == "" && a.threadMatchesMedia(threadID) {
		page = a.playerContext()
	}
	if page.Page == "" {
		return ""
	}
	data, err := json.Marshal(page)
	if err != nil || len(data) > 8192 {
		// Keep the route even if a provider supplied malformed metadata.
		data, _ = json.Marshal(PageContext{Page: page.Page, Activity: page.Activity})
	}
	return string(data)
}

func (a *Workspace) playerContext() PageContext {
	sn := a.host.Snapshot().Peek()
	pos, duration := sn.Position, sn.Duration
	if override := a.playbackOverride.Peek(); override.active {
		pos, duration = override.currentSec, override.durationSec
	}
	state := sn.State.String()
	if sn.Seeking {
		state = "seeking"
	} else if sn.Buffering || sn.PausedForCache {
		state = "buffering"
	}
	details := map[string]any{
		"title": ContextText(sn.DisplayTitle(sn.Title == ""), 160),
		"live":  sn.Live, "audioOnly": sn.IsAudioOnly == model.MediaIsAudio,
		"speed": sn.Speed, "muted": sn.Muted, "fullScreen": sn.IsFullScreen,
		"subtitlesVisible": sn.SubVisible, "subtitleTrack": sn.SID, "audioTrack": sn.AID,
	}
	if pos >= 0 && !math.IsInf(pos, 0) {
		details["positionSec"] = pos
	}
	if duration > 0 && !math.IsInf(duration, 0) {
		details["durationSec"] = duration
	}
	if i := sn.CurrentChapterIndex; i >= 0 && i < len(sn.Chapters) {
		details["chapter"] = ContextText(sn.Chapters[i].Title, 96)
	}
	switch key := a.selectedTab().Peek(); {
	case key == overviewTabKey:
		details["skill"] = "overview"
	case strings.HasPrefix(key, "agent:skill:"):
		details["skill"] = ContextText(strings.TrimPrefix(key, "agent:skill:"), 80)
	}
	return PageContext{Page: "player", Activity: state, Details: details}
}
