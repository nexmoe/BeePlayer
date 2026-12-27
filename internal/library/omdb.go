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
	OMDbID             = "omdb"
	defaultOMDbBaseURL = "https://www.omdbapi.com"
)

var ErrOMDbUnauthorized = errors.New("OMDb authentication failed (HTTP 401)")

type OMDbTestResult struct {
	Latency time.Duration
}

type OMDbOptions struct {
	APIKey  string
	BaseURL string
	Client  *http.Client
}

type OMDb struct {
	apiKey string
	base   *url.URL
	client *http.Client
}

func NewOMDb(opts OMDbOptions) (*OMDb, error) {
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return nil, errors.New("OMDb API key required")
	}
	api, err := newBuiltinScraperAPI(opts.BaseURL, defaultOMDbBaseURL, opts.Client)
	if err != nil {
		return nil, err
	}
	return &OMDb{
		apiKey: key,
		base:   api.base,
		client: api.client,
	}, nil
}

func (*OMDb) ID() string      { return OMDbID }
func (*OMDb) Name() string    { return "OMDb" }
func (*OMDb) Kinds() []string { return []string{"movie", "series"} }

func (o *OMDb) get(ctx context.Context, query url.Values, result any) error {
	if query == nil {
		query = make(url.Values)
	}
	query.Set("apikey", o.apiKey)
	u := *o.base
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fs.ErrInvalid
	}
	req.Header.Set("User-Agent", builtinScraperUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return errors.New("OMDb HTTP request failed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ErrOMDbUnauthorized
	case http.StatusNotFound:
		return fs.ErrNotExist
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
		return errors.New("OMDb response could not be read")
	}
	if len(data) > maxResult {
		return errors.New("OMDb response exceeds size limit")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return errEmptyMetadataResponse
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New("invalid OMDb API response")
	}
	return nil
}

func (o *OMDb) TestConnection(ctx context.Context) (OMDbTestResult, error) {
	start := time.Now()
	var resp struct {
		Response string `json:"Response"`
		Error    string `json:"Error"`
		IMDbID   string `json:"imdbID"`
	}
	if err := o.get(ctx, url.Values{"i": {"tt0111161"}}, &resp); err != nil {
		return OMDbTestResult{}, err
	}
	if strings.EqualFold(resp.Response, "False") {
		if strings.Contains(strings.ToLower(resp.Error), "invalid api key") {
			return OMDbTestResult{}, ErrOMDbUnauthorized
		}
		return OMDbTestResult{}, errors.New(firstText(strings.TrimSpace(resp.Error), "OMDb test failed"))
	}
	return OMDbTestResult{Latency: time.Since(start)}, nil
}

func omdbCleanField(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "N/A") {
		return ""
	}
	return s
}

func omdbSplitList(raw string) []string {
	cleaned := omdbCleanField(raw)
	if cleaned == "" {
		return nil
	}
	parts := strings.Split(cleaned, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(p, "N/A") || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func omdbTypeParam(kind string) string {
	switch kind {
	case "movie":
		return "movie"
	case "series":
		return "series"
	default:
		return ""
	}
}

type omdbSearchItem struct {
	Title  string `json:"Title"`
	Year   string `json:"Year"`
	IMDbID string `json:"imdbID"`
	Type   string `json:"Type"`
	Poster string `json:"Poster"`
}

type omdbSearchResponse struct {
	Response string           `json:"Response"`
	Error    string           `json:"Error"`
	Search   []omdbSearchItem `json:"Search"`
}

func (o *OMDb) Search(ctx context.Context, query ScrapeQuery) ([]ScrapeCandidate, error) {
	title := strings.TrimSpace(query.Title)
	if title == "" {
		return nil, fs.ErrInvalid
	}
	doSearch := func(year int) ([]ScrapeCandidate, error) {
		params := url.Values{"s": {title}}
		if t := omdbTypeParam(query.Kind); t != "" {
			params.Set("type", t)
		}
		if year > 0 {
			params.Set("y", strconv.Itoa(year))
		}
		var resp omdbSearchResponse
		if err := o.get(ctx, params, &resp); err != nil {
			return nil, err
		}
		if strings.EqualFold(resp.Response, "False") {
			lowerErr := strings.ToLower(resp.Error)
			if strings.Contains(lowerErr, "invalid api key") {
				return nil, ErrOMDbUnauthorized
			}
			if strings.Contains(lowerErr, "not found") || strings.Contains(lowerErr, "too many results") {
				return nil, nil
			}
			return nil, errors.New(firstText(strings.TrimSpace(resp.Error), "OMDb search failed"))
		}
		out := make([]ScrapeCandidate, 0, len(resp.Search))
		for _, item := range resp.Search {
			id := strings.TrimSpace(item.IMDbID)
			if !omdbIMDbIDPattern.MatchString(id) {
				continue
			}
			out = append(out, ScrapeCandidate{
				ExternalID: id,
				Title:      omdbCleanField(item.Title),
				Year:       metadataYear(strings.TrimSpace(item.Year)),
				PosterURL:  omdbCleanField(item.Poster),
			})
		}
		return out, nil
	}

	candidates, err := doSearch(query.Year)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 && query.Year > 0 {
		return doSearch(0)
	}
	return candidates, nil
}

var (
	omdbIMDbIDPattern  = regexp.MustCompile(`(?i)^tt\d+$`)
	omdbRuntimePattern = regexp.MustCompile(`(\d+)\s*min`)
)

func (o *OMDb) LookupExternalID(_ context.Context, _ string, externalIDs map[string]string, _ string) (string, error) {
	if len(externalIDs) == 0 {
		return "", nil
	}
	if imdb := strings.TrimSpace(externalIDs["imdb"]); omdbIMDbIDPattern.MatchString(imdb) {
		return imdb, nil
	}
	if id := strings.TrimSpace(externalIDs[OMDbID]); omdbIMDbIDPattern.MatchString(id) {
		return id, nil
	}
	return "", nil
}

type omdbRatingEntry struct {
	Source string `json:"Source"`
	Value  string `json:"Value"`
}

type omdbDetailResponse struct {
	Response   string            `json:"Response"`
	Error      string            `json:"Error"`
	Title      string            `json:"Title"`
	Year       string            `json:"Year"`
	Runtime    string            `json:"Runtime"`
	Genre      string            `json:"Genre"`
	Director   string            `json:"Director"`
	Actors     string            `json:"Actors"`
	Plot       string            `json:"Plot"`
	Country    string            `json:"Country"`
	Poster     string            `json:"Poster"`
	Ratings    []omdbRatingEntry `json:"Ratings"`
	Metascore  string            `json:"Metascore"`
	IMDbRating string            `json:"imdbRating"`
	IMDbVotes  string            `json:"imdbVotes"`
	IMDbID     string            `json:"imdbID"`
	Type       string            `json:"Type"`
}

func (o *OMDb) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	id := strings.TrimSpace(req.ExternalID)
	if !omdbIMDbIDPattern.MatchString(id) {
		return ScrapeDetail{}, fs.ErrInvalid
	}
	var resp omdbDetailResponse
	if err := o.get(ctx, url.Values{"i": {id}, "plot": {"full"}}, &resp); err != nil {
		return ScrapeDetail{}, err
	}
	if strings.EqualFold(resp.Response, "False") {
		lowerErr := strings.ToLower(resp.Error)
		if strings.Contains(lowerErr, "invalid api key") {
			return ScrapeDetail{}, ErrOMDbUnauthorized
		}
		if strings.Contains(lowerErr, "incorrect imdb id") || strings.Contains(lowerErr, "not found") {
			return ScrapeDetail{}, fs.ErrNotExist
		}
		return ScrapeDetail{}, errors.New(firstText(strings.TrimSpace(resp.Error), "OMDb detail failed"))
	}
	resolvedID := firstText(strings.TrimSpace(resp.IMDbID), id)
	ratings, imdbScore := parseOMDbRatings(resp)
	cast := omdbSplitList(resp.Actors)
	castMembers := make([]CastMember, 0, len(cast))
	for _, name := range cast {
		castMembers = append(castMembers, CastMember{Name: name, Role: "Actor"})
	}
	return ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{
			ExternalID: resolvedID,
			Title:      omdbCleanField(resp.Title),
			Year:       metadataYear(strings.TrimSpace(resp.Year)),
			Overview:   omdbCleanField(resp.Plot),
			PosterURL:  omdbCleanField(resp.Poster),
		},
		Rating:  imdbScore,
		Ratings: ratings,
		ExternalIDs: map[string]string{
			OMDbID: resolvedID,
			"imdb": resolvedID,
		},
		Genres:      omdbSplitList(resp.Genre),
		Countries:   omdbSplitList(resp.Country),
		RuntimeSec:  parseOMDbRuntimeSec(resp.Runtime),
		Directors:   omdbSplitList(resp.Director),
		Cast:        cast,
		CastMembers: castMembers,
	}, nil
}

func (o *OMDb) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	id := strings.TrimSpace(req.ExternalID)
	if !omdbIMDbIDPattern.MatchString(id) || req.Season <= 0 {
		return nil, fs.ErrInvalid
	}
	var resp struct {
		Response string `json:"Response"`
		Error    string `json:"Error"`
		Episodes []struct {
			Title    string `json:"Title"`
			Released string `json:"Released"`
			Episode  string `json:"Episode"`
		} `json:"Episodes"`
	}
	if err := o.get(ctx, url.Values{"i": {id}, "Season": {strconv.Itoa(req.Season)}}, &resp); err != nil {
		return nil, err
	}
	if strings.EqualFold(resp.Response, "False") {
		if strings.Contains(strings.ToLower(resp.Error), "not found") {
			return nil, fs.ErrNotExist
		}
		return nil, nil
	}
	out := make([]ScrapeEpisode, 0, len(resp.Episodes))
	for _, ep := range resp.Episodes {
		num, err := strconv.Atoi(strings.TrimSpace(ep.Episode))
		if err != nil || num <= 0 {
			continue
		}
		out = append(out, ScrapeEpisode{
			Episode: num,
			Title:   omdbCleanField(ep.Title),
			AirDate: omdbCleanField(ep.Released),
		})
	}
	return out, nil
}

func parseOMDbRatings(resp omdbDetailResponse) ([]MediaRating, float64) {
	var ratings []MediaRating
	var imdbScore float64

	votes := parseOMDbVotes(resp.IMDbVotes)
	if raw := omdbCleanField(resp.IMDbRating); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 10 {
			imdbScore = v
			ratings = append(ratings, MediaRating{
				Source: "imdb",
				Value:  v,
				Scale:  10,
				Votes:  votes,
			})
		}
	}

	hasSource := func(src string) bool {
		for _, r := range ratings {
			if r.Source == src {
				return true
			}
		}
		return false
	}

	for _, entry := range resp.Ratings {
		val := omdbCleanField(entry.Value)
		if val == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(entry.Source)) {
		case "internet movie database":
			if !hasSource("imdb") {
				if num, _, ok := strings.Cut(val, "/"); ok {
					if v, err := strconv.ParseFloat(strings.TrimSpace(num), 64); err == nil && v > 0 && v <= 10 {
						imdbScore = v
						ratings = append(ratings, MediaRating{
							Source: "imdb",
							Value:  v,
							Scale:  10,
							Votes:  votes,
						})
					}
				}
			}
		case "rotten tomatoes":
			if !hasSource("rotten_tomatoes") && strings.HasSuffix(val, "%") {
				pctStr := strings.TrimSuffix(val, "%")
				if v, err := strconv.ParseFloat(strings.TrimSpace(pctStr), 64); err == nil && v > 0 && v <= 100 {
					ratings = append(ratings, MediaRating{
						Source: "rotten_tomatoes",
						Value:  v,
						Scale:  100,
						Label:  fmt.Sprintf("%.0f%%", v),
					})
				}
			}
		case "metacritic":
			if !hasSource("metacritic") {
				if num, _, ok := strings.Cut(val, "/"); ok {
					if v, err := strconv.ParseFloat(strings.TrimSpace(num), 64); err == nil && v > 0 && v <= 100 {
						ratings = append(ratings, MediaRating{
							Source: "metacritic",
							Value:  v,
							Scale:  100,
							Label:  fmt.Sprintf("%.0f", v),
						})
					}
				}
			}
		}
	}

	if !hasSource("metacritic") {
		if raw := omdbCleanField(resp.Metascore); raw != "" {
			if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 100 {
				ratings = append(ratings, MediaRating{
					Source: "metacritic",
					Value:  v,
					Scale:  100,
					Label:  fmt.Sprintf("%.0f", v),
				})
			}
		}
	}

	return ratings, imdbScore
}

func parseOMDbVotes(raw string) int {
	cleaned := strings.ReplaceAll(omdbCleanField(raw), ",", "")
	if cleaned == "" {
		return 0
	}
	v, err := strconv.Atoi(cleaned)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func parseOMDbRuntimeSec(raw string) float64 {
	cleaned := omdbCleanField(raw)
	if cleaned == "" {
		return 0
	}
	if m := omdbRuntimePattern.FindStringSubmatch(cleaned); len(m) == 2 {
		if mins, err := strconv.Atoi(m[1]); err == nil && mins > 0 {
			return float64(mins * 60)
		}
	}
	return 0
}
