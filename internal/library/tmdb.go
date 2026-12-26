package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"golang.org/x/text/language"
)

const (
	TMDBID       = "tmdb"
	tmdbAPI      = "https://api.themoviedb.org/3"
	tmdbImageAPI = "https://image.tmdb.org/t/p"
)

var ErrTMDBUnauthorized = errors.New("TMDB authentication failed (HTTP 401)")

type TMDBTestResult struct {
	AuthKind string // "v3" (API Key) or "v4" (Bearer Read Access Token)
	Latency  time.Duration
}

type TMDBOptions struct {
	APIKey, BaseURL, ImageBaseURL, Language string
	Client                                  *http.Client
}

type TMDB struct {
	key, language string
	bearer        bool
	base, image   *url.URL
	client        *http.Client
}

func NewTMDB(options TMDBOptions) (*TMDB, error) {
	key := strings.TrimSpace(options.APIKey)
	prefix, token, hasSpace := strings.Cut(key, " ")
	bearer := hasSpace && strings.EqualFold(prefix, "Bearer")
	if bearer {
		key = strings.TrimSpace(token)
	}
	if key == "" || strings.EqualFold(key, "Bearer") {
		return nil, errors.New("TMDB API key required")
	}
	if strings.Count(key, ".") == 2 {
		bearer = bearer || len(key) > 40 || strings.HasPrefix(key, "eyJ")
	}
	base, err := metadataURL(firstText(options.BaseURL, tmdbAPI))
	if err != nil {
		return nil, err
	}
	image, err := metadataURL(firstText(options.ImageBaseURL, tmdbImageAPI))
	if err != nil {
		return nil, err
	}
	client := options.Client
	if client == nil {
		client = netutil.NewClient(20 * time.Second)
	}
	copy := *client
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.User != nil || req.URL.Scheme != base.Scheme || !strings.EqualFold(req.URL.Host, base.Host) {
			return errors.New("TMDB redirect leaves API origin")
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	return &TMDB{key: key, language: TMDBLanguage(options.Language), bearer: bearer, base: base, image: image, client: &copy}, nil
}

// TMDBLanguage converts a BeePlayer language preference to a TMDB locale.
func TMDBLanguage(appLocale string) string {
	locale := strings.TrimSpace(appLocale)
	switch strings.ToLower(locale) {
	case "", "system", "auto", "zh", "zh-hans", "zh-cn":
		return "zh-CN"
	case "zh-hant", "zh-tw":
		return "zh-TW"
	case "en":
		return "en-US"
	case "ja":
		return "ja-JP"
	case "ko":
		return "ko-KR"
	}
	tag, err := language.Raw.Parse(locale)
	if err != nil {
		return "en-US"
	}
	return tag.String()
}

func metadataURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("invalid metadata endpoint")
	}
	return u, nil
}

func (*TMDB) ID() string      { return TMDBID }
func (*TMDB) Name() string    { return "TMDB" }
func (*TMDB) Kinds() []string { return []string{"movie", "series"} }

func tmdbKind(kind string) (string, error) {
	switch kind {
	case "movie":
		return "movie", nil
	case "series", "tv":
		return "tv", nil
	default:
		return "", fs.ErrInvalid
	}
}

func tmdbExternalID(raw string) (string, error) {
	n, err := strconv.ParseUint(raw, 10, 63)
	if err != nil || n == 0 {
		return "", fs.ErrInvalid
	}
	return strconv.FormatUint(n, 10), nil
}

func (t *TMDB) get(ctx context.Context, route, language string, query url.Values, result any) error {
	if query == nil {
		query = make(url.Values)
	}
	if t.bearer {
		query.Del("api_key")
	} else {
		query.Set("api_key", t.key)
	}
	query.Set("language", firstText(language, t.language))
	u := t.base.JoinPath(route)
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fs.ErrInvalid
	}
	req.Header.Set("Accept", "application/json")
	if t.bearer {
		req.Header.Set("Authorization", "Bearer "+t.key)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("TMDB HTTP request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrTMDBUnauthorized
	}
	if resp.StatusCode == http.StatusNotFound {
		return fs.ErrNotExist
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TMDB HTTP status %d", resp.StatusCode)
	}
	const maxResult = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResult+1))
	if err != nil {
		return err
	}
	if len(data) > maxResult {
		return errors.New("TMDB response exceeds size limit")
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New("invalid TMDB response")
	}
	return nil
}

func (t *TMDB) TestConnection(ctx context.Context) (TMDBTestResult, error) {
	start := time.Now()
	var cfg struct {
		Images struct {
			BaseURL       string `json:"base_url"`
			SecureBaseURL string `json:"secure_base_url"`
		} `json:"images"`
	}
	if err := t.get(ctx, "/configuration", "", nil, &cfg); err != nil {
		return TMDBTestResult{}, err
	}
	if strings.TrimSpace(cfg.Images.SecureBaseURL) == "" && strings.TrimSpace(cfg.Images.BaseURL) == "" {
		return TMDBTestResult{}, errors.New("unexpected TMDB configuration response")
	}
	authKind := "v3"
	if t.bearer {
		authKind = "v4"
	}
	return TMDBTestResult{
		AuthKind: authKind,
		Latency:  time.Since(start),
	}, nil
}

type tmdbTitle struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	Overview      string  `json:"overview"`
	Rating        float64 `json:"vote_average"`
	Poster        string  `json:"poster_path"`
	Backdrop      string  `json:"backdrop_path"`
	IMDbID        string  `json:"imdb_id"`
	ExternalIDs   struct {
		IMDb string `json:"imdb_id"`
		TVDB int64  `json:"tvdb_id"`
	} `json:"external_ids"`
}

func (m tmdbTitle) candidate(posterURL string) ScrapeCandidate {
	year := 0
	if date := firstText(m.ReleaseDate, m.FirstAirDate); len(date) >= 4 {
		year, _ = strconv.Atoi(date[:4])
	}
	title := firstText(m.Title, m.Name)
	original := firstText(m.OriginalTitle, m.OriginalName)
	return ScrapeCandidate{ExternalID: strconv.FormatInt(m.ID, 10), Title: firstText(title, original),
		OriginalTitle: original, Year: year, Overview: m.Overview, PosterURL: posterURL}
}

func (t *TMDB) Search(ctx context.Context, q ScrapeQuery) ([]ScrapeCandidate, error) {
	kind, err := tmdbKind(q.Kind)
	if err != nil || strings.TrimSpace(q.Title) == "" {
		return nil, fs.ErrInvalid
	}
	params := url.Values{"query": {q.Title}, "include_adult": {"false"}}
	if q.Year > 0 {
		field := "year"
		if kind == "tv" {
			field = "first_air_date_year"
		}
		params.Set(field, strconv.Itoa(q.Year))
	}
	var result struct{ Results []tmdbTitle }
	if err := t.get(ctx, "search/"+kind, q.Language, params, &result); err != nil {
		return nil, err
	}
	out := make([]ScrapeCandidate, 0, len(result.Results))
	for _, title := range result.Results {
		if title.ID > 0 {
			out = append(out, title.candidate(t.imageURL("w342", title.Poster)))
		}
	}
	return out, nil
}

func (t *TMDB) imageURL(size, filename string) string {
	if !strings.HasPrefix(filename, "/") || path.Base(filename) != filename[1:] || strings.ContainsAny(filename, "\\?#%") ||
		filename == "/." || filename == "/.." {
		return ""
	}
	return t.image.JoinPath(size, filename).String()
}

func (t *TMDB) GetDetail(ctx context.Context, req DetailRequest) (ScrapeDetail, error) {
	kind, err := tmdbKind(req.Kind)
	if err != nil {
		return ScrapeDetail{}, err
	}
	id, err := tmdbExternalID(req.ExternalID)
	if err != nil {
		return ScrapeDetail{}, err
	}
	var detail tmdbTitle
	if err := t.get(ctx, kind+"/"+id, req.Language, url.Values{"append_to_response": {"external_ids"}}, &detail); err != nil {
		return ScrapeDetail{}, err
	}
	if strconv.FormatInt(detail.ID, 10) != id {
		return ScrapeDetail{}, errors.New("TMDB response returned an unexpected title ID")
	}
	ids := map[string]string{TMDBID: id}
	if imdb := firstText(detail.IMDbID, detail.ExternalIDs.IMDb); imdb != "" {
		ids["imdb"] = imdb
	}
	if detail.ExternalIDs.TVDB > 0 {
		ids["tvdb"] = strconv.FormatInt(detail.ExternalIDs.TVDB, 10)
	}
	return ScrapeDetail{ScrapeCandidate: detail.candidate(t.imageURL("w500", detail.Poster)), Rating: detail.Rating,
		BackdropURL: t.imageURL("w1280", detail.Backdrop), ExternalIDs: ids}, nil
}

type tmdbEpisode struct {
	Number  int    `json:"episode_number"`
	Name    string `json:"name"`
	Plot    string `json:"overview"`
	Still   string `json:"still_path"`
	Aired   string `json:"air_date"`
	Runtime int    `json:"runtime"`
}

func (t *TMDB) episode(ep tmdbEpisode) ScrapeEpisode {
	return ScrapeEpisode{Episode: ep.Number, Title: ep.Name, Overview: ep.Plot,
		StillURL: t.imageURL("w500", ep.Still), AirDate: ep.Aired, RuntimeSec: float64(ep.Runtime) * 60}
}

func (t *TMDB) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	kind, err := tmdbKind(req.Kind)
	if err != nil || kind != "tv" || req.Season < 0 {
		return nil, fs.ErrInvalid
	}
	id, err := tmdbExternalID(req.ExternalID)
	if err != nil {
		return nil, err
	}
	var result struct{ Episodes []tmdbEpisode }
	if err := t.get(ctx, fmt.Sprintf("tv/%s/season/%d", id, req.Season), req.Language, nil, &result); err != nil {
		return nil, err
	}
	out := make([]ScrapeEpisode, 0, len(result.Episodes))
	for _, ep := range result.Episodes {
		out = append(out, t.episode(ep))
	}
	return out, nil
}

func (t *TMDB) GetEpisode(ctx context.Context, req SeasonRequest, episode int) (ScrapeEpisode, error) {
	kind, err := tmdbKind(req.Kind)
	if err != nil || kind != "tv" || req.Season < 0 || episode < 0 {
		return ScrapeEpisode{}, fs.ErrInvalid
	}
	id, err := tmdbExternalID(req.ExternalID)
	if err != nil {
		return ScrapeEpisode{}, err
	}
	var result tmdbEpisode
	err = t.get(ctx, fmt.Sprintf("tv/%s/season/%d/episode/%d", id, req.Season, episode), req.Language, nil, &result)
	return t.episode(result), err
}
