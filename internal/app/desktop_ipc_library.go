package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func catalogMediaLink(card welcome.MediaCard) string {
	if card.SourceID == "" || card.CatalogItemID == "" {
		return ""
	}
	link := model.MediaLink{ItemID: card.CatalogItemID, SourceID: card.SourceID, Query: strings.TrimSpace(card.Title)}
	if link.URL() == "" {
		link.Query = ""
	}
	return link.URL()
}

func desktopCardRow(card welcome.MediaCard) desktopRow {
	link := catalogMediaLink(card)
	if link == "" {
		link = (model.MediaLink{ItemID: card.ID}).URL()
	}
	return desktopRow{
		"itemId": card.ID, "title": card.Title, "originalTitle": card.OriginalTitle, "kind": card.Kind,
		"year": card.Year, "genres": card.Genres, "runtimeSec": card.Duration.Seconds(), "rating": card.Rating,
		"favorite": card.Favorite, "watched": card.Watched, "positionSec": card.Position.Seconds(),
		"sourceId": card.SourceID, "sourceName": card.SourceName, "externalOnly": len(card.ExternalTargets) > 0,
		"offline": card.IsOffline, "addedAt": card.AddedAt, "detailUrl": link,
	}
}

func (a *Application) desktopLibraryList(raw json.RawMessage, page ipc.DesktopParams) (any, error) {
	var filter struct {
		Kind                           welcome.MediaKind
		Genre, Query, Sort, WatchState string
		Year, MaxRuntimeMin            int
		Favorite, Watched              *bool
	}
	if err := json.Unmarshal(raw, &filter); err != nil || filter.Year < 0 || filter.MaxRuntimeMin < 0 {
		return nil, fs.ErrInvalid
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	var cards []welcome.MediaCard
	favoritesOnly := filter.Favorite != nil && *filter.Favorite
	if strings.TrimSpace(filter.Query) != "" {
		cards = lib.Search(filter.Query)
	} else {
		cards = lib.ListMedia(filter.Kind, favoritesOnly)
	}
	cards = slices.DeleteFunc(cards, func(c welcome.MediaCard) bool {
		watchState := "unstarted"
		if c.Watched {
			watchState = "completed"
		} else if c.Position > 0 || c.WatchedCount > 0 {
			watchState = "in_progress"
		}
		return filter.Kind != "" && filter.Kind != c.Kind ||
			filter.Year != 0 && filter.Year != c.Year ||
			filter.Favorite != nil && c.Favorite != *filter.Favorite ||
			filter.Watched != nil && c.Watched != *filter.Watched ||
			filter.WatchState != "" && watchState != filter.WatchState ||
			filter.MaxRuntimeMin != 0 && (c.Duration <= 0 || c.Duration.Minutes() > float64(filter.MaxRuntimeMin)) ||
			filter.Genre != "" && !slices.ContainsFunc(c.Genres, func(g string) bool { return strings.EqualFold(g, strings.TrimSpace(filter.Genre)) })
	})
	slices.SortStableFunc(cards, func(a, b welcome.MediaCard) int {
		switch filter.Sort {
		case "played":
			return b.LastPlayedAt.Compare(a.LastPlayedAt)
		case "rating":
			return cmp.Compare(b.Rating, a.Rating)
		case "year":
			return cmp.Compare(b.Year, a.Year)
		case "title":
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		}
		return b.AddedAt.Compare(a.AddedAt)
	})
	return desktopPage(cards, page, "items", desktopCardRow), nil
}

func desktopEpisodeRow(itemID string, ep welcome.Episode) desktopRow {
	row := desktopRow{
		"episodeId": ep.ID, "episode": ep.EpisodeNum, "season": ep.SeasonNum, "title": ep.Title,
		"runtimeSec": ep.Runtime.Seconds(), "positionSec": ep.Progress.Seconds(), "watched": ep.Watched,
		"playable": ep.PlayURL != "" || len(ep.Versions) > 0, "offline": ep.IsOffline,
		"detailUrl": (model.MediaLink{ItemID: itemID, EpisodeID: ep.ID}).URL(),
	}
	if len(ep.Versions) != 0 {
		versions := make([]desktopRow, 0, len(ep.Versions))
		for _, v := range ep.Versions {
			versions = append(versions, desktopRow{"versionId": v.ID, "label": v.Label, "offline": v.IsLocalCopy})
		}
		row["versions"] = versions
	}
	return row
}

func desktopLibraryEpisodes(detail *welcome.MediaDetail, page ipc.DesktopParams, row desktopRow) {
	seasons := make([]desktopRow, 0, len(detail.Seasons))
	var episodes []welcome.Episode
	for _, season := range detail.Seasons {
		seasons = append(seasons, desktopRow{"season": season.Number, "title": season.Title, "episodeCount": max(season.EpisodeCount, len(season.Episodes))})
		if page.Season == nil || *page.Season == season.Number {
			episodes = append(episodes, season.Episodes...)
		}
	}
	row["seasons"] = seasons
	for key, val := range desktopPage(episodes, page, "episodes", func(ep welcome.Episode) desktopRow {
		return desktopEpisodeRow(detail.ID, ep)
	}) {
		row[key] = val
	}
}

func (a *Application) desktopLibraryContinue(page ipc.DesktopParams) desktopRow {
	lib := welcomeLibrary{welcomeBridge{app: a}}
	return desktopPage(lib.ContinueWatching(), page, "items", func(c welcome.ContinueItem) desktopRow {
		return desktopRow{
			"resumeId": c.ID, "itemId": c.MediaID, "episodeId": c.EpisodeID, "title": c.Title, "subtitle": c.Subtitle,
			"season": c.SeasonNum, "episode": c.EpisodeNum, "positionSec": c.Position.Seconds(),
			"durationSec": c.Duration.Seconds(), "nextUp": c.IsNextUp, "lastPlayedAt": c.LastPlayedAt,
			"sourceName": c.SourceName, "offline": c.IsOffline, "playing": c.IsPlaying,
		}
	})
}

func (a *Application) desktopLibraryResume(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct{ ResumeID string }
	if err := json.Unmarshal(raw, &p); err != nil || p.ResumeID == "" {
		return nil, fs.ErrInvalid
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	for _, c := range lib.ContinueWatching() {
		if c.ID != p.ResumeID {
			continue
		}
		u, err := url.Parse(c.URL)
		if err == nil && (u.Scheme == "beeplayer-file" || u.Scheme == "beeplayer-vfs") {
			return actionResult(a.playWelcomeMedia(ctx, u))
		}
		if c.URL == "" {
			return nil, fs.ErrNotExist
		}
		return actionResult(a.commitPlayback(ctx, func() error {
			_, err := a.openRequest(ipc.OpenRequest{Files: []string{c.URL}})
			return err
		}))
	}
	return nil, fmt.Errorf("ERR_NOT_FOUND: continue watching entry is no longer available")
}

func (a *Application) desktopLibraryState(ctx context.Context, raw json.RawMessage, p ipc.DesktopParams) (any, error) {
	var states struct{ Favorite, Watched *bool }
	if err := json.Unmarshal(raw, &states); err != nil || p.ItemID == "" || states.Favorite == nil && states.Watched == nil {
		return nil, fs.ErrInvalid
	}
	if p.EpisodeID != "" && p.Season != nil {
		return nil, errors.New("ERR_INVALID_REQUEST: choose episodeId or season")
	}
	lib := welcomeLibrary{welcomeBridge{app: a}}
	detail, ok := lib.GetDetail(p.ItemID)
	if !ok {
		return nil, fs.ErrNotExist
	}
	var ids []string
	if states.Watched != nil {
		if detail.Kind == welcome.MediaSeries {
			if p.EpisodeID == "" && p.Season == nil {
				return nil, errors.New("ERR_INVALID_REQUEST: a series requires episodeId or season to set watched")
			}
			for _, season := range detail.Seasons {
				for _, ep := range season.Episodes {
					if p.EpisodeID == ep.ID || p.Season != nil && *p.Season == season.Number {
						ids = append(ids, ep.ID)
					}
				}
			}
			if len(ids) == 0 {
				return nil, fmt.Errorf("ERR_NOT_FOUND: no matching episodes for this series")
			}
		} else if p.EpisodeID != "" || p.Season != nil {
			return nil, fs.ErrInvalid
		} else {
			ids = []string{""}
		}
	}
	row := desktopRow{"itemId": p.ItemID}
	if states.Favorite != nil {
		favorite, err := lib.setFavorite(p.ItemID, states.Favorite)
		if err != nil {
			return nil, err
		}
		row["favorite"] = favorite
	}
	if states.Watched != nil {
		changed := make([]string, 0, len(ids))
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := lib.MarkWatched(p.ItemID, id, *states.Watched); err != nil {
				if len(changed) == 0 && states.Favorite == nil {
					return nil, err
				}
				row["episodeIds"], row["status"] = changed, "partial"
				row["hint"] = "Reload the work's watch state before retrying. Local progress can be saved even when a media server update fails."
				return row, nil
			}
			changed = append(changed, id)
		}
		row["watched"] = *states.Watched
		if detail.Kind == welcome.MediaSeries {
			row["episodeIds"] = changed
		}
	}
	return row, nil
}
