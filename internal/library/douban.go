package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DoubanID             = "douban"
	defaultDoubanBaseURL = "https://m.douban.com/rexxar"
	doubanUserAgent      = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148"
	doubanReferer        = "https://m.douban.com/movie/"
)

type DoubanOptions struct {
	BaseURL     string
	APIKey      string
	Client      *http.Client
	MinInterval time.Duration
}

type Douban struct {
	base        *url.URL
	apiKey      string
	client      *http.Client
	minInterval time.Duration
}

func NewDouban(opts DoubanOptions) (*Douban, error) {
	api, err := newBuiltinScraperAPI(opts.BaseURL, defaultDoubanBaseURL, opts.Client)
	if err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(opts.APIKey)
	minInterval := opts.MinInterval
	if minInterval <= 0 {
		minInterval = time.Second
	}
	return &Douban{
		base:        api.base,
		apiKey:      apiKey,
		client:      api.client,
		minInterval: minInterval,
	}, nil
}

func (*Douban) ID() string                          { return DoubanID }
func (*Douban) Name() string                        { return "Douban" }
func (*Douban) Kinds() []string                     { return []string{"movie", "series"} }
func (d *Douban) rateLimitInterval() time.Duration  { return d.minInterval }

func (d *Douban) get(ctx context.Context, route string, query url.Values, result any) error {
	if query == nil {
		query = make(url.Values)
	}
	if d.apiKey != "" && query.Get("apiKey") == "" && query.Get("apikey") == "" {
		query.Set("apiKey", d.apiKey)
	}
	u := d.base.JoinPath(route)
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fs.ErrInvalid
	}
	req.Header.Set("User-Agent", doubanUserAgent)
	req.Header.Set("Referer", doubanReferer)
	req.Header.Set("Accept", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return errors.New("Douban HTTP request failed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fs.ErrNotExist
	case http.StatusNoContent:
		return errEmptyMetadataResponse
	case http.StatusOK:
	default:
		return scraperHTTPStatus(resp.StatusCode)
	}
	const maxResult = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResult+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Douban response could not be read")
	}
	if len(data) > maxResult {
		return errors.New("Douban response exceeds size limit")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return errEmptyMetadataResponse
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New("invalid Douban API response")
	}
	return nil
}

type doubanPic struct {
	Large  string `json:"large"`
	Normal string `json:"normal"`
}

func (p doubanPic) bestURL() string {
	return firstText(strings.TrimSpace(p.Large), strings.TrimSpace(p.Normal))
}

type doubanRating struct {
	Value float64 `json:"value"`
	Count int     `json:"count"`
	Max   float64 `json:"max"`
}

type doubanPerson struct {
	Name   string    `json:"name"`
	Avatar doubanPic `json:"avatar"`
	Roles  []string  `json:"roles"`
}

type doubanSubject struct {
	ID            string         `json:"id"`
	Type          string         `json:"type"`
	Title         string         `json:"title"`
	OriginalTitle string         `json:"original_title"`
	Year          string         `json:"year"`
	PubDate       []string       `json:"pubdate"`
	Intro         string         `json:"intro"`
	CardSubtitle  string         `json:"card_subtitle"`
	CoverURL      string         `json:"cover_url"`
	Pic           doubanPic      `json:"pic"`
	Rating        doubanRating   `json:"rating"`
	Genres        []string       `json:"genres"`
	Countries     []string       `json:"countries"`
	Durations     []string       `json:"durations"`
	Directors     []doubanPerson `json:"directors"`
	Actors        []doubanPerson `json:"actors"`
	IMDb          string         `json:"imdb"`
	IMDbID        string         `json:"imdb_id"`
}

func (s doubanSubject) posterURL() string {
	return firstText(s.Pic.bestURL(), strings.TrimSpace(s.CoverURL))
}

func (s doubanSubject) parsedYear() int {
	if y := metadataYear(strings.TrimSpace(s.Year)); y > 0 {
		return y
	}
	for _, pub := range s.PubDate {
		if y := metadataYear(strings.TrimSpace(pub)); y > 0 {
			return y
		}
	}
	if m := doubanYearPattern.FindString(s.CardSubtitle); m != "" {
		if y, err := strconv.Atoi(m); err == nil {
			return y
		}
	}
	return 0
}

func (s doubanSubject) candidate() ScrapeCandidate {
	return ScrapeCandidate{
		ExternalID:    strings.TrimSpace(s.ID),
		Title:         strings.TrimSpace(s.Title),
		OriginalTitle: strings.TrimSpace(s.OriginalTitle),
		Year:          s.parsedYear(),
		Overview:      firstText(strings.TrimSpace(s.Intro), strings.TrimSpace(s.CardSubtitle)),
		PosterURL:     s.posterURL(),
	}
}

type doubanSearchItem struct {
	Layout     string          `json:"layout"`
	TargetType string          `json:"target_type"`
	TypeName   string          `json:"type_name"`
	Target     json.RawMessage `json:"target"`
}

type doubanSearchResponse struct {
	Items    []doubanSearchItem `json:"items"`
	Subjects json.RawMessage    `json:"subjects"`
}

func doubanMatchesKind(kind, targetType string) bool {
	tt := strings.ToLower(strings.TrimSpace(targetType))
	if tt == "" {
		return true
	}
	switch kind {
	case "movie":
		return tt == "movie" || tt == "film"
	case "series":
		return tt == "tv" || tt == "series" || tt == "movie"
	default:
		return tt == "movie" || tt == "tv" || tt == "series"
	}
}

func (d *Douban) Search(ctx context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	title := strings.TrimSpace(query.Title)
	if title == "" {
		return nil, fs.ErrInvalid
	}
	params := url.Values{
		"q":     {title},
		"start": {"0"},
		"count": {"15"},
	}
	var resp doubanSearchResponse
	err := d.get(ctx, "api/v2/search/weixin", params, &resp)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmptyMetadataResponse) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return extractDoubanCandidates(resp, query.Kind), nil
}

func extractDoubanCandidates(resp doubanSearchResponse, kind string) []ScrapeCandidate {
	var matched, fallback []ScrapeCandidate
	seen := make(map[string]bool)
	appendCandidate := func(sub doubanSubject, targetType string) {
		id, err := metadataID(strings.TrimSpace(sub.ID))
		if err != nil || seen[id] {
			return
		}
		seen[id] = true
		sub.ID = id
		cand := sub.candidate()
		if cand.Title == "" {
			return
		}
		tt := firstText(targetType, sub.Type)
		// Skip non-video items like books or music.
		switch strings.ToLower(strings.TrimSpace(tt)) {
		case "", "movie", "tv", "series", "film":
		default:
			return
		}
		if doubanMatchesKind(kind, tt) {
			matched = append(matched, cand)
		} else {
			fallback = append(fallback, cand)
		}
	}
	appendItem := func(item doubanSearchItem) {
		if layout := strings.ToLower(strings.TrimSpace(item.Layout)); layout != "" && layout != "subject" {
			return
		}
		if tt := strings.ToLower(strings.TrimSpace(item.TargetType)); tt != "" {
			switch tt {
			case "movie", "tv", "series", "film":
			default:
				return
			}
		}
		if len(bytes.TrimSpace(item.Target)) == 0 {
			return
		}
		var sub doubanSubject
		if err := json.Unmarshal(item.Target, &sub); err != nil {
			return
		}
		appendCandidate(sub, item.TargetType)
	}
	for _, item := range resp.Items {
		appendItem(item)
	}
	if raw := bytes.TrimSpace(resp.Subjects); len(raw) > 0 {
		switch raw[0] {
		case '[':
			var subs []doubanSubject
			if err := json.Unmarshal(raw, &subs); err == nil {
				for _, sub := range subs {
					appendCandidate(sub, sub.Type)
				}
			}
		case '{':
			var wrapper struct {
				Items []doubanSearchItem `json:"items"`
			}
			if err := json.Unmarshal(raw, &wrapper); err == nil {
				for _, item := range wrapper.Items {
					appendItem(item)
				}
			}
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return fallback
}

var (
	doubanIMDbPattern     = regexp.MustCompile(`(?i)^tt\d+$`)
	doubanDurationPattern = regexp.MustCompile(`(\d+)\s*(?:分钟|分|min|m)`)
	doubanYearPattern     = regexp.MustCompile(`\b(19|20)\d{2}\b`)
)

func (d *Douban) LookupExternalID(ctx context.Context, kind string, externalIDs map[string]string, _ string) (string, error) {
	if len(externalIDs) == 0 {
		return "", nil
	}
	if raw := strings.TrimSpace(externalIDs[DoubanID]); raw != "" {
		if id, err := metadataID(raw); err == nil {
			return id, nil
		}
	}
	imdbID := strings.TrimSpace(externalIDs["imdb"])
	if !doubanIMDbPattern.MatchString(imdbID) {
		return "", nil
	}
	// Try direct IMDb lookup endpoint on custom mirrors (m.douban.com/rexxar
	// does not serve /api/v2/movie/imdb/{id} and resolves IMDb IDs via Search).
	if !strings.EqualFold(d.base.Hostname(), "m.douban.com") {
		var direct struct {
			ID      string `json:"id"`
			Subject struct {
				ID string `json:"id"`
			} `json:"subject"`
		}
		if err := d.get(ctx, "api/v2/movie/imdb/"+imdbID, nil, &direct); err == nil {
			if id, err := metadataID(firstText(strings.TrimSpace(direct.ID), strings.TrimSpace(direct.Subject.ID))); err == nil {
				return id, nil
			}
		} else if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}

	// Search resolves IMDb IDs directly on both Rexxar and Frodo mirrors.
	candidates, err := d.Search(ctx, ScrapeQuery{Kind: kind, Title: imdbID})
	if err != nil {
		return "", err
	}
	if len(candidates) > 0 {
		return candidates[0].ExternalID, nil
	}
	return "", nil
}

func (d *Douban) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id, err := metadataID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	routes := []string{"api/v2/movie/" + id, "api/v2/tv/" + id}
	if req.Kind == "series" {
		routes = []string{"api/v2/tv/" + id, "api/v2/movie/" + id}
	}
	var subject doubanSubject
	var lastErr error
	for _, route := range routes {
		err = d.get(ctx, route, nil, &subject)
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = err
		if !errors.Is(err, fs.ErrNotExist) {
			return ScrapeDetail{}, err
		}
	}
	if lastErr != nil {
		return ScrapeDetail{}, lastErr
	}
	if strings.TrimSpace(subject.ID) == "" {
		subject.ID = id
	}
	cand := subject.candidate()
	if cand.ExternalID != id {
		return ScrapeDetail{}, fmt.Errorf("Douban returned an unexpected subject ID %q", cand.ExternalID)
	}

	ids := map[string]string{DoubanID: id}
	if imdb := firstText(strings.TrimSpace(subject.IMDb), strings.TrimSpace(subject.IMDbID)); doubanIMDbPattern.MatchString(imdb) {
		ids["imdb"] = imdb
	}

	var directors []string
	seenDir := make(map[string]bool)
	for _, dir := range subject.Directors {
		name := strings.TrimSpace(dir.Name)
		if name == "" || seenDir[name] {
			continue
		}
		seenDir[name] = true
		directors = append(directors, name)
	}

	var cast []string
	var castMembers []CastMember
	seenCast := make(map[string]bool)
	for _, actor := range subject.Actors {
		name := strings.TrimSpace(actor.Name)
		if name == "" || seenCast[name] {
			continue
		}
		seenCast[name] = true
		cast = append(cast, name)
		castMembers = append(castMembers, CastMember{
			Name:       name,
			Role:       "Actor",
			ProfileURL: actor.Avatar.bestURL(),
		})
		if len(castMembers) >= 12 {
			break
		}
	}

	var rating float64
	var ratings []MediaRating
	if subject.Rating.Value > 0 {
		scale := subject.Rating.Max
		if scale <= 0 {
			scale = 10
		}
		val := subject.Rating.Value
		if scale != 10 && scale > 0 {
			val = (val / scale) * 10
		}
		if val > 0 && val <= 10 {
			rating = val
			ratings = append(ratings, MediaRating{
				Source: DoubanID,
				Value:  val,
				Scale:  10,
				Votes:  max(0, subject.Rating.Count),
			})
		}
	}

	return ScrapeDetail{
		ScrapeCandidate: cand,
		Rating:          rating,
		Ratings:         ratings,
		ExternalIDs:     ids,
		Genres:          compactStrings(subject.Genres),
		Countries:       compactStrings(subject.Countries),
		RuntimeSec:      parseDoubanRuntimeSec(subject.Durations),
		Directors:       directors,
		Cast:            cast,
		CastMembers:     castMembers,
	}, nil
}

func (*Douban) GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error) {
	return nil, nil
}

func parseDoubanRuntimeSec(durations []string) float64 {
	for _, raw := range durations {
		if m := doubanDurationPattern.FindStringSubmatch(raw); len(m) == 2 {
			if mins, err := strconv.Atoi(m[1]); err == nil && mins > 0 {
				return float64(mins * 60)
			}
		}
	}
	return 0
}

func compactStrings(values []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
