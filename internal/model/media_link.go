package model

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MediaLink navigates to a search or a detail page without starting playback.
type MediaLink struct {
	Query     string
	ItemID    string
	SourceID  string
	EpisodeID string
}

func (l MediaLink) URL() string {
	if !l.valid() {
		return ""
	}
	if l.ItemID == "" {
		return "beeplayer://search?q=" + url.QueryEscape(l.Query)
	}
	q := url.Values{"itemId": {l.ItemID}}
	if l.SourceID != "" {
		q.Set("sourceId", l.SourceID)
	}
	if l.Query != "" {
		q.Set("q", l.Query)
	}
	if l.EpisodeID != "" {
		q.Set("episodeId", l.EpisodeID)
	}
	return "beeplayer://detail?" + q.Encode()
}

func (l MediaLink) valid() bool {
	if l.ItemID == "" {
		return l.SourceID == "" && l.EpisodeID == "" && validMediaLinkValue(l.Query, 256)
	}
	return validMediaLinkValue(l.ItemID, 1024) &&
		(l.SourceID == "" || validMediaLinkValue(l.SourceID, 1024)) &&
		(l.EpisodeID == "" || l.SourceID == "" && validMediaLinkValue(l.EpisodeID, 1024)) &&
		(l.Query == "" || l.SourceID != "" && validMediaLinkValue(l.Query, 256))
}

func validMediaLinkValue(value string, maxRunes int) bool {
	return value != "" && strings.TrimSpace(value) == value && utf8.ValidString(value) &&
		utf8.RuneCountInString(value) <= maxRunes && strings.IndexFunc(value, unicode.IsControl) == -1
}

func ParseMediaLink(u *url.URL) (MediaLink, bool) {
	if u.Scheme != "beeplayer" || u.User != nil || u.Path != "" || u.Fragment != "" {
		return MediaLink{}, false
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return MediaLink{}, false
	}
	var link MediaLink
	switch u.Host {
	case "search":
		link.Query = params.Get("q")
		if len(params) != 1 || len(params["q"]) != 1 {
			return MediaLink{}, false
		}
	case "detail":
		link.ItemID = params.Get("itemId")
		if link.ItemID == "" {
			return MediaLink{}, false
		}
		for key, values := range params {
			if len(values) != 1 || values[0] == "" {
				return MediaLink{}, false
			}
			switch key {
			case "itemId":
			case "sourceId":
				link.SourceID = values[0]
			case "episodeId":
				link.EpisodeID = values[0]
			case "q":
				link.Query = values[0]
			default:
				return MediaLink{}, false
			}
		}
	default:
		return MediaLink{}, false
	}
	return link, link.valid()
}
