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
	"slices"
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

type tmdbLogo struct {
	Path     string  `json:"file_path"`
	Language string  `json:"iso_639_1"`
	Rating   float64 `json:"vote_average"`
	Votes    int     `json:"vote_count"`
	Width    int     `json:"width"`
}

// Image tags use ISO 639-1 even when the detail request uses a regional locale.
func tmdbLogoLanguages(locale string) []string {
	lang, _, _ := strings.Cut(strings.ToLower(locale), "-")
	return slices.Compact([]string{lang, "en", "null"})
}

func (t *TMDB) titleLogo(logos []tmdbLogo, languages []string) string {
	var best tmdbLogo
	var result string
	rank := len(languages)
	for _, logo := range logos {
		i := slices.Index(languages, firstText(logo.Language, "null"))
		if i < 0 || i > rank || strings.ToLower(path.Ext(logo.Path)) != ".png" {
			continue
		}
		u := t.imageURL("w500", logo.Path)
		if u == "" {
			continue
		}
		if i < rank || logo.Rating > best.Rating ||
			logo.Rating == best.Rating && (logo.Votes > best.Votes || logo.Votes == best.Votes && logo.Width > best.Width) {
			best, result, rank = logo, u, i
		}
	}
	return result
}

type tmdbTitle struct {
	ID             int64    `json:"id"`
	Title          string   `json:"title"`
	Name           string   `json:"name"`
	OriginalTitle  string   `json:"original_title"`
	OriginalName   string   `json:"original_name"`
	ReleaseDate    string   `json:"release_date"`
	FirstAirDate   string   `json:"first_air_date"`
	Overview       string   `json:"overview"`
	Tagline        string   `json:"tagline"`
	Status         string   `json:"status"`
	Runtime        int      `json:"runtime"`
	EpisodeRunTime []int    `json:"episode_run_time"`
	OriginCountry  []string `json:"origin_country"`
	Genres         []struct {
		Name string `json:"name"`
	} `json:"genres"`
	ProductionCountries []struct {
		ISO  string `json:"iso_3166_1"`
		Name string `json:"name"`
	} `json:"production_countries"`
	CreatedBy []struct {
		Name        string `json:"name"`
		ProfilePath string `json:"profile_path"`
	} `json:"created_by"`
	LastEpisodeToAir struct {
		Runtime int `json:"runtime"`
	} `json:"last_episode_to_air"`
	Credits struct {
		Cast []struct {
			Name        string `json:"name"`
			Character   string `json:"character"`
			ProfilePath string `json:"profile_path"`
		} `json:"cast"`
		Crew []struct {
			Name        string `json:"name"`
			Job         string `json:"job"`
			ProfilePath string `json:"profile_path"`
		} `json:"crew"`
	} `json:"credits"`
	Rating   float64 `json:"vote_average"`
	Poster   string  `json:"poster_path"`
	Backdrop string  `json:"backdrop_path"`
	Images   struct {
		Logos     []tmdbLogo `json:"logos"`
		Backdrops []struct {
			Path string `json:"file_path"`
		} `json:"backdrops"`
	} `json:"images"`
	IMDbID      string `json:"imdb_id"`
	ExternalIDs struct {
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

func (t *TMDB) LookupExternalID(ctx context.Context, kind string, externalIDs map[string]string, language string) (string, error) {
	tmdbType, err := tmdbKind(kind)
	if err != nil || len(externalIDs) == 0 {
		return "", nil
	}
	type lookupSpec struct {
		key, source string
		tvOnly      bool
	}
	specs := []lookupSpec{
		{"imdb", "imdb_id", false},
		{"tvdb", "tvdb_id", true},
	}
	for _, spec := range specs {
		if spec.tvOnly && tmdbType != "tv" {
			continue
		}
		val := strings.TrimSpace(externalIDs[spec.key])
		if val == "" || strings.ContainsAny(val, "/\\?#%") {
			continue
		}
		var result struct {
			MovieResults []tmdbTitle `json:"movie_results"`
			TVResults    []tmdbTitle `json:"tv_results"`
		}
		err := t.get(ctx, "find/"+url.PathEscape(val), language, url.Values{"external_source": {spec.source}}, &result)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		results := result.MovieResults
		if tmdbType == "tv" {
			results = result.TVResults
		}
		for _, item := range results {
			if item.ID > 0 {
				return strconv.FormatInt(item.ID, 10), nil
			}
		}
	}
	return "", nil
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
	languages := tmdbLogoLanguages(firstText(req.Language, t.language))
	params := url.Values{
		"append_to_response":     {"external_ids,credits,images"},
		"include_image_language": {strings.Join(languages, ",")},
	}
	if err := t.get(ctx, kind+"/"+id, req.Language, params, &detail); err != nil {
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
	var genres []string
	for _, g := range detail.Genres {
		if name := strings.TrimSpace(g.Name); name != "" {
			genres = append(genres, name)
		}
	}
	var countries []string
	seenCountry := make(map[string]bool)
	for _, c := range detail.OriginCountry {
		if c = strings.TrimSpace(c); c != "" && !seenCountry[c] {
			seenCountry[c] = true
			countries = append(countries, c)
		}
	}
	if len(countries) == 0 {
		for _, c := range detail.ProductionCountries {
			code := firstText(c.ISO, c.Name)
			if code != "" && !seenCountry[code] {
				seenCountry[code] = true
				countries = append(countries, code)
			}
		}
	}
	var runtimeSec float64
	if detail.Runtime > 0 {
		runtimeSec = float64(detail.Runtime) * 60
	} else if len(detail.EpisodeRunTime) > 0 && detail.EpisodeRunTime[0] > 0 {
		runtimeSec = float64(detail.EpisodeRunTime[0]) * 60
	} else if detail.LastEpisodeToAir.Runtime > 0 {
		runtimeSec = float64(detail.LastEpisodeToAir.Runtime) * 60
	}
	var directors []string
	var castMembers []CastMember
	seenDir := make(map[string]bool)
	for _, cr := range detail.Credits.Crew {
		if strings.EqualFold(cr.Job, "Director") {
			if name := strings.TrimSpace(cr.Name); name != "" && !seenDir[name] {
				seenDir[name] = true
				directors = append(directors, name)
			}
		}
	}
	if len(directors) == 0 {
		for _, cr := range detail.CreatedBy {
			if name := strings.TrimSpace(cr.Name); name != "" && !seenDir[name] {
				seenDir[name] = true
				directors = append(directors, name)
			}
		}
	}
	var cast []string
	for _, ac := range detail.Credits.Cast {
		if name := strings.TrimSpace(ac.Name); name != "" {
			cast = append(cast, name)
			castMembers = append(castMembers, CastMember{
				Name:       name,
				Character:  strings.TrimSpace(ac.Character),
				Role:       "cast",
				ProfileURL: t.imageURL("w342", ac.ProfilePath),
			})
			if len(cast) >= 16 {
				break
			}
		}
	}
	var stills []string
	if kind == "movie" {
		for _, photo := range detail.Images.Backdrops {
			if u := t.imageURL("original", photo.Path); u != "" && !slices.Contains(stills, u) {
				stills = append(stills, u)
				if len(stills) == 20 {
					break
				}
			}
		}
	}
	return ScrapeDetail{
		StillURLs:       stills,
		ScrapeCandidate: detail.candidate(t.imageURL("w780", detail.Poster)),
		Rating:          detail.Rating,
		BackdropURL:     t.imageURL("original", detail.Backdrop),
		LogoURL:         t.titleLogo(detail.Images.Logos, languages),
		ExternalIDs:     ids,
		Genres:          genres,
		Status:          strings.TrimSpace(detail.Status),
		Countries:       countries,
		RuntimeSec:      runtimeSec,
		Directors:       directors,
		Cast:            cast,
		CastMembers:     castMembers,
		Tagline:         strings.TrimSpace(detail.Tagline),
	}, nil
}

type tmdbEpisode struct {
	Number  int              `json:"episode_number"`
	Name    string           `json:"name"`
	Plot    string           `json:"overview"`
	Still   string           `json:"still_path"`
	Aired   string           `json:"air_date"`
	Runtime int              `json:"runtime"`
	Crew    []tmdbCrewCredit `json:"crew"`
}

type tmdbCrewCredit struct {
	Name string `json:"name"`
	Job  string `json:"job"`
}

func (t *TMDB) episode(ep tmdbEpisode) ScrapeEpisode {
	return ScrapeEpisode{Episode: ep.Number, Title: ep.Name, Overview: ep.Plot,
		StillURL: t.imageURL("w780", ep.Still), AirDate: ep.Aired, RuntimeSec: float64(ep.Runtime) * 60}
}

func (t *TMDB) GetSeason(ctx context.Context, req SeasonRequest) ([]ScrapeEpisode, error) {
	season, err := t.GetSeasonDetail(ctx, req)
	if err != nil {
		return nil, err
	}
	return season.Episodes, nil
}

func (t *TMDB) GetSeasonDetail(ctx context.Context, req SeasonRequest) (ScrapeSeason, error) {
	kind, err := tmdbKind(req.Kind)
	if err != nil || kind != "tv" || req.Season < 0 {
		return ScrapeSeason{}, fs.ErrInvalid
	}
	id, err := tmdbExternalID(req.ExternalID)
	if err != nil {
		return ScrapeSeason{}, err
	}
	var result struct {
		ID          int64         `json:"id"`
		Name        string        `json:"name"`
		Overview    string        `json:"overview"`
		AirDate     string        `json:"air_date"`
		PosterPath  string        `json:"poster_path"`
		VoteAverage float64       `json:"vote_average"`
		Episodes    []tmdbEpisode `json:"episodes"`
		Credits     struct {
			Cast []struct {
				Name        string `json:"name"`
				Character   string `json:"character"`
				ProfilePath string `json:"profile_path"`
			} `json:"cast"`
			Crew []tmdbCrewCredit `json:"crew"`
		} `json:"credits"`
	}
	if err := t.get(ctx, fmt.Sprintf("tv/%s/season/%d", id, req.Season), req.Language, url.Values{"append_to_response": {"credits"}}, &result); err != nil {
		return ScrapeSeason{}, err
	}
	out := make([]ScrapeEpisode, 0, len(result.Episodes))
	var runtimeSum float64
	var runtimeCount int
	for _, ep := range result.Episodes {
		converted := t.episode(ep)
		out = append(out, converted)
		if converted.RuntimeSec > 0 {
			runtimeSum += converted.RuntimeSec
			runtimeCount++
		}
	}
	var directors []string
	var cast []string
	var castMembers []CastMember
	seenDir := make(map[string]bool)
	addDirectors := func(crew []tmdbCrewCredit) {
		for _, cr := range crew {
			name := strings.TrimSpace(cr.Name)
			if strings.EqualFold(cr.Job, "Director") && name != "" && !seenDir[name] {
				seenDir[name] = true
				directors = append(directors, name)
			}
		}
	}
	addDirectors(result.Credits.Crew)
	if len(directors) == 0 {
		for _, ep := range result.Episodes {
			addDirectors(ep.Crew)
		}
	}
	seenCast := make(map[string]bool)
	for _, ac := range result.Credits.Cast {
		name := strings.TrimSpace(ac.Name)
		if name == "" || seenCast[name] {
			continue
		}
		seenCast[name] = true
		cast = append(cast, name)
		castMembers = append(castMembers, CastMember{
			Name:       name,
			Character:  strings.TrimSpace(ac.Character),
			Role:       "cast",
			ProfileURL: t.imageURL("w342", ac.ProfilePath),
		})
		if len(cast) >= 16 {
			break
		}
	}
	var runtimeSec float64
	if runtimeCount > 0 {
		runtimeSec = runtimeSum / float64(runtimeCount)
	}
	airDate := strings.TrimSpace(result.AirDate)
	detail := ScrapeDetail{
		ScrapeCandidate: ScrapeCandidate{
			ExternalID: id,
			Title:      strings.TrimSpace(result.Name),
			Year:       metadataYear(airDate),
			Overview:   strings.TrimSpace(result.Overview),
			PosterURL:  t.imageURL("w780", result.PosterPath),
		},
		Rating:      result.VoteAverage,
		RuntimeSec:  runtimeSec,
		Directors:   directors,
		Cast:        cast,
		CastMembers: castMembers,
	}
	if result.VoteAverage > 0 && result.VoteAverage <= 10 {
		detail.Ratings = []MediaRating{{Source: TMDBID, Value: result.VoteAverage, Scale: 10}}
	}
	return ScrapeSeason{Detail: detail, AirDate: airDate, Episodes: out}, nil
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
