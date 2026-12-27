package library

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const ITunesID = "itunes"

type ITunesOptions struct {
	BaseURL string
	Client  *http.Client
}

type ITunes struct{ api builtinScraperAPI }

func NewITunes(opts ITunesOptions) (*ITunes, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, "https://itunes.apple.com", opts.Client)
	if err != nil {
		return nil, err
	}
	return &ITunes{api}, nil
}

func (*ITunes) ID() string      { return ITunesID }
func (*ITunes) Name() string    { return "Apple TV" }
func (*ITunes) Kinds() []string { return []string{"movie", "series"} }

func iTunesCountries(language string) []string {
	locale := strings.Split(strings.ToLower(strings.TrimSpace(language)), "-")
	country := "us"
	switch locale[0] {
	case "zh":
		if len(locale) > 1 {
			switch locale[1] {
			case "cn", "hans":
				country = "cn"
			case "tw", "hant":
				country = "tw"
			}
		}
	case "ja":
		country = "jp"
	case "ko":
		country = "kr"
	}
	if country == "us" {
		return []string{"us"}
	}
	return []string{country, "us"}
}

var iTunesArtworkSize = regexp.MustCompile(`/100x100(?:bb)?(\.[a-zA-Z0-9]+)?$`)

func upscaleITunesArtwork(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	artwork := iTunesArtworkSize.ReplaceAllString(u.EscapedPath(), "/1200x1200bb${1}")
	if artwork == u.EscapedPath() {
		return raw
	}
	u.RawPath = artwork
	u.Path, _ = url.PathUnescape(artwork)
	return u.String()
}

var iTunesSeasonSuffix = regexp.MustCompile(`(?i)[\s,:(\-–—]+(?:season|series)\s*([0-9]+)\s*\)?\s*$|[\s,:(（\-–—]*(?:第\s*([0-9]+)\s*[季期]|(?:シーズン|시즌)\s*([0-9]+))\s*[）)]?\s*$`)

func splitITunesSeason(title string) (string, int) {
	match := iTunesSeasonSuffix.FindStringSubmatchIndex(title)
	if match == nil {
		return title, 0
	}
	start, end := match[2], match[3]
	if start < 0 {
		start, end = match[4], match[5]
	}
	if start < 0 {
		start, end = match[6], match[7]
	}
	season, _ := strconv.Atoi(title[start:end])
	return strings.TrimSpace(title[:match[0]]), season
}

type iTunesResult struct {
	WrapperType      string `json:"wrapperType"`
	Kind             string `json:"kind"`
	TrackID          int64  `json:"trackId"`
	TrackName        string `json:"trackName"`
	TrackNumber      int    `json:"trackNumber"`
	TrackTimeMillis  int64  `json:"trackTimeMillis"`
	CollectionID     int64  `json:"collectionId"`
	CollectionName   string `json:"collectionName"`
	ArtistName       string `json:"artistName"`
	PrimaryGenreName string `json:"primaryGenreName"`
	Country          string `json:"country"`
	ReleaseDate      string `json:"releaseDate"`
	LongDescription  string `json:"longDescription"`
	ShortDescription string `json:"shortDescription"`
	ArtworkURL       string `json:"artworkUrl100"`
}

func (r iTunesResult) candidate(kind string) (ScrapeCandidate, bool) {
	id, title := r.TrackID, r.TrackName
	if kind == "series" || kind == "" && r.WrapperType == "collection" {
		if r.WrapperType != "" && r.WrapperType != "collection" {
			return ScrapeCandidate{}, false
		}
		id = r.CollectionID
		name, season := splitITunesSeason(r.CollectionName)
		title = firstText(r.ArtistName, r.CollectionName)
		if season > 0 {
			title = firstText(name, title)
		}
	} else if r.WrapperType != "" && r.WrapperType != "track" || r.Kind == "tv-episode" {
		return ScrapeCandidate{}, false
	}
	if id <= 0 || strings.TrimSpace(title) == "" {
		return ScrapeCandidate{}, false
	}
	return ScrapeCandidate{
		ExternalID: strconv.FormatInt(id, 10), Title: title, Year: metadataYear(r.ReleaseDate),
		Overview: firstText(r.LongDescription, r.ShortDescription), PosterURL: upscaleITunesArtwork(r.ArtworkURL),
	}, true
}

func (i *ITunes) results(ctx context.Context, route string, params url.Values) ([]iTunesResult, error) {
	var response struct {
		Results []iTunesResult `json:"results"`
	}
	err := i.api.get(ctx, route, params, &response)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return response.Results, err
}

func (i *ITunes) Search(ctx context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	title := strings.TrimSpace(query.Title)
	if title == "" {
		return nil, fs.ErrInvalid
	}
	params := url.Values{"term": {title}, "limit": {"10"}}
	switch query.Kind {
	case "movie":
		params.Set("media", "movie")
		params.Set("entity", "movie")
	case "series":
		params.Set("media", "tvShow")
		params.Set("entity", "tvSeason")
	default:
		return nil, fs.ErrInvalid
	}
	for _, country := range iTunesCountries(query.Language) {
		params.Set("country", country)
		results, err := i.results(ctx, "search", params)
		if err != nil {
			return nil, err
		}
		var candidates []ScrapeCandidate
		for _, entry := range results {
			if candidate, ok := entry.candidate(query.Kind); ok {
				candidates = append(candidates, candidate)
			}
		}
		if len(candidates) > 0 {
			return candidates, nil
		}
	}
	return nil, nil
}

func (i *ITunes) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	params := url.Values{"id": {id}}
	for _, country := range iTunesCountries(req.Language) {
		params.Set("country", country)
		results, err := i.results(ctx, "lookup", params)
		if err != nil {
			return ScrapeDetail{}, err
		}
		for _, entry := range results {
			if candidate, ok := entry.candidate(req.Kind); ok && candidate.ExternalID == id {
				var genres, countries, directors []string
				if g := strings.TrimSpace(entry.PrimaryGenreName); g != "" {
					genres = []string{g}
				}
				if c := strings.TrimSpace(entry.Country); c != "" {
					countries = []string{c}
				}
				if req.Kind == "movie" {
					if d := strings.TrimSpace(entry.ArtistName); d != "" {
						directors = []string{d}
					}
				}
				return ScrapeDetail{
					ScrapeCandidate: candidate,
					ExternalIDs:     map[string]string{ITunesID: id},
					Genres:          genres,
					Countries:       countries,
					RuntimeSec:      float64(max(0, entry.TrackTimeMillis)) / 1000,
					Directors:       directors,
				}, nil
			}
		}
	}
	return ScrapeDetail{}, fs.ErrNotExist
}

func (i *ITunes) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return nil, err
	}
	params := url.Values{"id": {id}, "entity": {"tvEpisode"}}
	for _, country := range iTunesCountries(req.Language) {
		params.Set("country", country)
		results, err := i.results(ctx, "lookup", params)
		if err != nil {
			return nil, err
		}
		// Lookup can return a season collection before its episode tracks.
		for _, entry := range results {
			if entry.WrapperType == "collection" && strconv.FormatInt(entry.CollectionID, 10) == id {
				if _, season := splitITunesSeason(entry.CollectionName); season > 0 && season != req.Season {
					return nil, nil
				}
				break
			}
		}
		var episodes []ScrapeEpisode
		for _, ep := range results {
			if ep.WrapperType != "track" || ep.Kind != "tv-episode" || ep.TrackNumber < 1 ||
				ep.CollectionID > 0 && strconv.FormatInt(ep.CollectionID, 10) != id {
				continue
			}
			if _, season := splitITunesSeason(ep.CollectionName); season > 0 && season != req.Season {
				continue
			}
			episodes = append(episodes, ScrapeEpisode{
				Episode: ep.TrackNumber, Title: ep.TrackName, Overview: firstText(ep.LongDescription, ep.ShortDescription),
				AirDate: ep.ReleaseDate, RuntimeSec: float64(max(0, ep.TrackTimeMillis)) / 1000,
			})
		}
		if len(episodes) > 0 {
			return episodes, nil
		}
	}
	return nil, nil
}
