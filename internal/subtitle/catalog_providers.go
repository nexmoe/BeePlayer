package subtitle

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
)

const (
	SubDLID     = ":subdl"
	SubSourceID = ":subsource"
)

// APIKeyProvider is a native subtitle service configured through the host's
// credential store. Validation uses an authenticated service endpoint.
type APIKeyProvider interface {
	Provider
	SetAPIKey(string)
	ValidateAPIKey(context.Context, string) error
}

type subtitleAPI struct {
	id, name, base string
	client         *http.Client
	mu             sync.RWMutex
	key            string
}

func (p *subtitleAPI) ID() string     { return p.id }
func (p *subtitleAPI) Name() string   { return p.name }
func (*subtitleAPI) Origin() Origin   { return BuiltinOrigin }
func (p *subtitleAPI) LoggedIn() bool { return p.apiKey() != "" }
func (p *subtitleAPI) Logout(context.Context) error {
	p.SetAPIKey("")
	return nil
}
func (p *subtitleAPI) SetAPIKey(key string) {
	p.mu.Lock()
	p.key = strings.TrimSpace(key)
	p.mu.Unlock()
}
func (p *subtitleAPI) apiKey() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.key
}

type SubDLProvider struct {
	subtitleAPI
	downloadBase string
}

func NewSubDLProvider(base, downloadBase string, client *http.Client) *SubDLProvider {
	if base == "" {
		base = "https://api.subdl.com/api/v1"
	}
	if downloadBase == "" {
		downloadBase = "https://dl.subdl.com"
	}
	return &SubDLProvider{
		subtitleAPI:  subtitleAPI{id: SubDLID, name: "SubDL", base: strings.TrimRight(base, "/"), client: client},
		downloadBase: strings.TrimRight(downloadBase, "/"),
	}
}

func (p *SubDLProvider) request(ctx context.Context, endpoint string, params url.Values, out any) error {
	key := p.apiKey()
	if key == "" {
		return ErrSourceNotConfigured
	}
	if params == nil {
		params = make(url.Values)
	}
	params.Set("api_key", key)
	return requestJSON(ctx, p.client, http.MethodGet, p.base+endpoint+"?"+params.Encode(), nil, nil, out)
}

func (p *SubDLProvider) ValidateAPIKey(ctx context.Context, key string) error {
	probe := NewSubDLProvider(p.base, p.downloadBase, p.client)
	probe.SetAPIKey(key)
	var result struct {
		Status *bool `json:"status"`
	}
	if err := probe.request(ctx, "/me", nil, &result); err != nil {
		return err
	}
	if result.Status != nil && !*result.Status {
		return &HTTPError{Status: http.StatusUnauthorized}
	}
	return nil
}

type subDLItem struct {
	Name        string `json:"name"`
	Release     string `json:"release_name"`
	Language    string `json:"language"`
	URL         string `json:"url"`
	Season      *int   `json:"season"`
	Episode     *int   `json:"episode"`
	FullSeason  bool   `json:"full_season"`
	EpisodeFrom *int   `json:"episode_from"`
	EpisodeEnd  *int   `json:"episode_end"`
	Files       []struct {
		Name, Language, Format, URL string
		Release                     string `json:"release_name"`
		Season, Episode             *int
	} `json:"unpack_files"`
}

func (p *SubDLProvider) Search(ctx context.Context, r SearchRequest) ([]Candidate, error) {
	query := r.query()
	if query == "" && r.IMDbID == "" && r.TMDBID == "" {
		return nil, nil
	}
	params := url.Values{"unpack": {"1"}, "subs_per_page": {"30"}}
	switch {
	case r.IMDbID != "":
		params.Set("imdb_id", r.IMDbID)
	case r.TMDBID != "":
		params.Set("tmdb_id", r.TMDBID)
	default:
		params.Set("film_name", query)
	}
	if r.HasSeason || r.HasEpisode {
		params.Set("type", "tv")
	}
	if r.HasSeason {
		params.Set("season_number", strconv.Itoa(r.Season))
	}
	if r.HasEpisode {
		params.Set("episode_number", strconv.Itoa(r.Episode))
	}
	if r.Year > 0 && !r.HasEpisode {
		params.Set("year", strconv.Itoa(r.Year))
	}
	if languages := providerLanguages(r, subDLLanguage); languages != "" {
		params.Set("languages", languages)
	}
	var result struct {
		Status    *bool       `json:"status"`
		Error     string      `json:"error"`
		Subtitles []subDLItem `json:"subtitles"`
		Results   []struct {
			Name   string     `json:"name"`
			Year   int        `json:"year"`
			IMDbID string     `json:"imdb_id"`
			TMDBID jsonNumber `json:"tmdb_id"`
		} `json:"results"`
	}
	if err := p.request(ctx, "/subtitles", params, &result); err != nil {
		return nil, err
	}
	if result.Status == nil {
		return nil, errors.New("SubDL response has no status")
	}
	if !*result.Status {
		message := strings.ToLower(result.Error)
		if strings.Contains(message, "not found") || strings.Contains(message, "no subtitle") || strings.Contains(message, "no result") {
			return nil, nil
		}
		if strings.Contains(message, "key") || strings.Contains(message, "unauthorized") {
			return nil, &HTTPError{Status: http.StatusUnauthorized}
		}
		return nil, errors.New("SubDL search was rejected")
	}

	var results []Candidate
	for _, item := range result.Subtitles {
		c := Candidate{ProviderID: p.ID(), ID: item.URL, Name: item.Name, Release: item.Release, Language: subDLLanguageTag(item.Language)}
		if title := result.Results; len(title) > 0 {
			c.Title, c.Year, c.IMDbID, c.TMDBID = title[0].Name, title[0].Year, title[0].IMDbID, string(title[0].TMDBID)
		}
		setSubtitleEpisode(&c, item.Season, nil)
		c.SeasonPack = item.FullSeason || (item.EpisodeFrom != nil && item.EpisodeEnd != nil && *item.EpisodeFrom < *item.EpisodeEnd)
		if !c.SeasonPack {
			setSubtitleEpisode(&c, nil, item.Episode)
		}
		for _, f := range item.Files {
			if r.HasSeason && f.Season != nil && r.Season != *f.Season ||
				r.HasEpisode && f.Episode != nil && r.Episode != *f.Episode {
				continue
			}
			if f.URL == "" || f.Name == "" {
				continue
			}
			file := c
			file.ID, file.Name, file.Format = f.URL, f.Name, f.Format
			file.SeasonPack = false
			if f.Release != "" {
				file.Release = f.Release
			}
			if f.Language != "" {
				file.Language = subDLLanguageTag(f.Language)
			}
			setSubtitleEpisode(&file, f.Season, f.Episode)
			file.Files = []RemoteFile{{Name: f.Name, URL: f.URL}}
			results = append(results, file)
		}
		if len(item.Files) == 0 && item.URL != "" {
			c.Files = []RemoteFile{{Name: c.Name, URL: item.URL}}
			results = append(results, c)
		}
	}
	return results, nil
}

func (p *SubDLProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	client := *clientOrDefault(p.client)
	base, err := url.Parse(p.downloadBase)
	if err != nil {
		return nil, err
	}
	redirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != base.Scheme || !strings.EqualFold(req.URL.Host, base.Host) {
			return errors.New("unexpected SubDL download origin")
		}
		if redirect != nil {
			return redirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("too many subtitle service redirects")
		}
		return nil
	}
	for _, file := range c.Files {
		u, err := base.Parse(file.URL)
		if err != nil || u.User != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) || !strings.HasPrefix(u.Path, "/subtitle/") {
			return nil, errors.New("unexpected SubDL download URL")
		}
	}
	return downloadFiles(ctx, &client, p.downloadBase, c.Files, 0)
}

type SubSourceProvider struct{ subtitleAPI }

func NewSubSourceProvider(base string, client *http.Client) *SubSourceProvider {
	if base == "" {
		base = "https://api.subsource.net/api/v1"
	}
	return &SubSourceProvider{subtitleAPI{id: SubSourceID, name: "SubSource", base: strings.TrimRight(base, "/"), client: client}}
}

func (p *SubSourceProvider) header() (http.Header, error) {
	key := p.apiKey()
	if key == "" {
		return nil, ErrSourceNotConfigured
	}
	return http.Header{"X-Api-Key": {key}}, nil
}

func (p *SubSourceProvider) request(ctx context.Context, endpoint string, params url.Values, out any) error {
	headers, err := p.header()
	if err != nil {
		return err
	}
	headers.Set("Accept", "application/json")
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	return requestJSON(ctx, p.client, http.MethodGet, p.base+endpoint, nil, headers, out)
}

func (p *SubSourceProvider) ValidateAPIKey(ctx context.Context, key string) error {
	probe := NewSubSourceProvider(p.base, p.client)
	probe.SetAPIKey(key)
	var result struct {
		Success *bool `json:"success"`
	}
	err := probe.request(ctx, "/subtitles/recent", nil, &result)
	if err == nil && result.Success != nil && !*result.Success {
		return &HTTPError{Status: http.StatusUnauthorized}
	}
	return err
}

func (p *SubSourceProvider) Search(ctx context.Context, r SearchRequest) ([]Candidate, error) {
	query := r.query()
	if query == "" && r.IMDbID == "" {
		return nil, nil
	}
	params := url.Values{"searchType": {"text"}, "q": {query}}
	if r.IMDbID != "" {
		params = url.Values{"searchType": {"imdb"}, "imdb": {r.IMDbID}}
	}
	if r.HasSeason {
		params.Set("season", strconv.Itoa(r.Season))
	}
	var titles struct {
		Success *bool `json:"success"`
		Data    []struct {
			ID        jsonNumber `json:"movieId"`
			Title     string     `json:"title"`
			Alternate string     `json:"alternateTitle"`
			Year      jsonNumber `json:"releaseYear"`
			IMDbID    string     `json:"imdbId"`
		} `json:"data"`
	}
	if err := p.request(ctx, "/movies/search", params, &titles); err != nil {
		return nil, err
	}
	if titles.Success != nil && !*titles.Success {
		return nil, errors.New("SubSource title search was rejected")
	}
	var results []Candidate
	for i, title := range titles.Data {
		if i == 3 {
			break
		}
		year, _ := strconv.Atoi(string(title.Year))
		_, idErr := strconv.ParseUint(string(title.ID), 10, 64)
		if idErr != nil || (r.Year > 0 && year > 0 && !r.HasEpisode && year != r.Year) {
			continue
		}
		query := url.Values{"movieId": {string(title.ID)}, "limit": {"30"}, "page": {"1"}}
		if r.HasSeason {
			query.Set("seasonNumber", strconv.Itoa(r.Season))
		}
		if r.HasEpisode {
			query.Set("episodeNumber", strconv.Itoa(r.Episode))
		}
		if languages := providerLanguages(r, subSourceLanguage); languages != "" {
			query.Set("language", languages)
		}
		var subs struct {
			Success *bool `json:"success"`
			Data    []struct {
				ID       jsonNumber `json:"subtitleId"`
				Language string     `json:"language"`
				Releases []string   `json:"releaseInfo"`
				Season   *int       `json:"seasonNumber"`
				Episode  *int       `json:"episodeNumber"`
			} `json:"data"`
		}
		if err := p.request(ctx, "/subtitles", query, &subs); err != nil {
			return results, err
		}
		if subs.Success != nil && !*subs.Success {
			return results, errors.New("SubSource subtitle search was rejected")
		}
		for _, item := range subs.Data {
			id, err := strconv.ParseUint(string(item.ID), 10, 64)
			if err != nil || id == 0 {
				continue
			}
			name := title.Title
			if len(item.Releases) > 0 && item.Releases[0] != "" {
				name = item.Releases[0]
			}
			c := Candidate{ProviderID: p.ID(), ID: string(item.ID), Title: title.Title, Year: year, IMDbID: title.IMDbID, Name: name, Release: name, Language: subSourceLanguageTag(item.Language)}
			setSubtitleEpisode(&c, item.Season, item.Episode)
			results = append(results, c)
		}
	}
	return results, nil
}

func (p *SubSourceProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	id, err := strconv.ParseUint(c.ID, 10, 64)
	if err != nil || id == 0 {
		return nil, errors.New("invalid SubSource subtitle ID")
	}
	headers, err := p.header()
	if err != nil {
		return nil, err
	}
	endpoint := p.base + "/subtitles/" + strconv.FormatUint(id, 10) + "/download"
	data, err := requestBytes(ctx, p.client, http.MethodGet, endpoint, nil, headers)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(data, []byte("Rar!\x1a\x07")) {
		return nil, errors.New("SubSource returned a RAR subtitle archive")
	}
	return []DownloadedFile{{Name: safeFileName(path.Base(c.Name)) + ".zip", Data: data}}, nil
}

type jsonNumber string

func (n *jsonNumber) UnmarshalJSON(raw []byte) error {
	value := strings.Trim(string(raw), "\"")
	if value == "null" {
		value = ""
	}
	*n = jsonNumber(value)
	return nil
}

func setSubtitleEpisode(c *Candidate, season, episode *int) {
	if season != nil {
		c.Season, c.HasSeason = *season, true
	}
	if episode != nil {
		c.Episode, c.HasEpisode = *episode, true
	}
}

func providerLanguages(r SearchRequest, convert func(string) string) string {
	if r.AnyLanguage {
		return ""
	}
	var chosen []string
	seen := make(map[string]bool)
	for _, language := range r.Languages {
		if code := convert(language); code != "" && !seen[code] {
			seen[code] = true
			chosen = append(chosen, code)
		}
	}
	return strings.Join(chosen, ",")
}

func subDLLanguage(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	switch code {
	case "zh", "zh-cn", "zh-hk", "zh-hans", "zh-hant", "zh-tw", "chi", "zho":
		return "ZH"
	case "ja", "jpn":
		return "JA"
	case "ko", "kor":
		return "KO"
	}
	core := LanguageCode(code)
	if len(core) == 2 {
		return strings.ToUpper(core)
	}
	return ""
}

func subDLLanguageTag(code string) string {
	if strings.EqualFold(code, "ZH") {
		return "zh"
	}
	return strings.ToLower(code)
}

func subSourceLanguage(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "zh", "zh-cn", "zh-hans", "chi", "zho", "zh-hant", "zh-tw", "zh-hk":
		return "chinese_bg_code"
	}
	return strings.ToLower(LanguageName(code))
}

func subSourceLanguageTag(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "chinese", "chinese_bg_code", "chinese bilingual":
		return "zh"
	case "chinese simplified":
		return "zh-Hans"
	case "chinese traditional":
		return "zh-Hant"
	}
	if code := LanguageCode(name); code != "" {
		return code
	}
	return name
}
