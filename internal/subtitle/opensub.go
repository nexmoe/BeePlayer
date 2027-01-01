package subtitle

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const openSubBase = "https://api.opensubtitles.com/api/v1"

var ErrMediaTooSmall = errors.New("media file is too small to fingerprint")

type OpenSubProvider struct {
	base, key, userAgent string
	client               *http.Client
	sessionMu            sync.Mutex
	mu                   sync.RWMutex
	session              openSubSession
}

type openSubSession struct {
	token, base string
	expires     time.Time
}

func NewOpenSubProvider(baseURL, apiKey, userAgent string, client *http.Client) *OpenSubProvider {
	if baseURL == "" {
		baseURL = openSubBase
	}
	if userAgent = strings.TrimSpace(userAgent); userAgent == "" || userAgent == "BeePlayer" {
		userAgent = "BeePlayer v1"
	}
	return &OpenSubProvider{base: strings.TrimRight(baseURL, "/"), key: strings.TrimSpace(apiKey), userAgent: userAgent, client: client}
}

func (*OpenSubProvider) ID() string     { return OpenSubID }
func (*OpenSubProvider) Name() string   { return "opensubtitles.com" }
func (*OpenSubProvider) Origin() Origin { return BuiltinOrigin }

func (p *OpenSubProvider) SetAPIKey(key string) {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if key = strings.TrimSpace(key); key != p.key {
		p.key = key
		p.session = openSubSession{}
	}
}

func (p *OpenSubProvider) ClearSession() {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.session = openSubSession{}
}

func (p *OpenSubProvider) ValidateCredentials(ctx context.Context, key, username, password string) error {
	probe := NewOpenSubProvider(p.base, key, p.userAgent, p.client)
	if username != "" {
		if password == "" {
			return ErrSourceNotConfigured
		}
		return probe.Login(ctx, username, password)
	}
	_, err := probe.Search(ctx, SearchRequest{Query: "Elephants Dream", AnyLanguage: true})
	return err
}

func (p *OpenSubProvider) activeSession() openSubSession {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.session.token == "" || !time.Now().Before(p.session.expires) {
		return openSubSession{base: p.base}
	}
	return p.session
}

func (p *OpenSubProvider) LoggedIn() bool { return p.activeSession().token != "" }

// Login starts an OpenSubtitles REST v1 user session. Search can also be used
// anonymously with the application's own API key.
func (p *OpenSubProvider) Login(ctx context.Context, username, password string) error {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	var response struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	body := jsonBody(map[string]string{"username": username, "password": password})
	if err := p.call(ctx, openSubSession{base: p.base}, http.MethodPost, "/login", body, &response); err != nil {
		return err
	}
	if response.Token == "" {
		return errors.New("OpenSubtitles login returned no token")
	}
	session := openSubSession{token: response.Token, base: p.base, expires: time.Now().Add(23 * time.Hour)}
	if p.base == openSubBase && response.BaseURL != "" {
		host := strings.ToLower(response.BaseURL)
		u := &url.URL{Scheme: "https", Host: host, Path: "/api/v1"}
		if !strings.ContainsAny(host, "/@:?#\\") && strings.HasSuffix(u.Hostname(), ".opensubtitles.com") {
			session.base = u.String()
		}
	}
	p.mu.Lock()
	p.session = session
	p.mu.Unlock()
	return nil
}

func (p *OpenSubProvider) Logout(ctx context.Context) error {
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	session := p.activeSession()
	p.mu.Lock()
	p.session = openSubSession{}
	p.mu.Unlock()
	if session.token == "" {
		return nil
	}
	return p.call(ctx, session, http.MethodDelete, "/logout", nil, nil)
}

func (p *OpenSubProvider) call(ctx context.Context, session openSubSession, method, endpoint string, body io.Reader, output any) error {
	p.mu.RLock()
	key := p.key
	p.mu.RUnlock()
	if key == "" {
		return errors.New("OpenSubtitles API key is required")
	}
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	headers.Set("User-Agent", p.userAgent)
	headers.Set("Api-Key", key)
	if body != nil {
		headers.Set("Content-Type", "application/json")
	}
	if session.token != "" {
		headers.Set("Authorization", "Bearer "+session.token)
	}
	err := requestJSON(ctx, p.client, method, session.base+endpoint, body, headers, output)
	var responseError *HTTPError
	if session.token != "" && errors.As(err, &responseError) &&
		(responseError.Status == http.StatusUnauthorized || responseError.Status == http.StatusNotAcceptable) {
		p.mu.Lock()
		if p.session == session {
			p.session = openSubSession{}
		}
		p.mu.Unlock()
	}
	return err
}

// SupportedLanguages returns the service's own language codes, including
// provider-specific variants such as zh-cn.
func (p *OpenSubProvider) SupportedLanguages(ctx context.Context) ([]string, error) {
	var response struct {
		Data []struct {
			Code string `json:"language_code"`
		} `json:"data"`
	}
	if err := p.call(ctx, p.activeSession(), http.MethodGet, "/infos/languages", nil, &response); err != nil {
		return nil, err
	}
	languages := make([]string, 0, len(response.Data))
	for _, entry := range response.Data {
		if entry.Code != "" {
			languages = append(languages, entry.Code)
		}
	}
	slices.Sort(languages)
	return slices.Compact(languages), nil
}

func (p *OpenSubProvider) Search(ctx context.Context, request SearchRequest) ([]Candidate, error) {
	params := url.Values{}
	var languages []string
	for _, lang := range request.Languages {
		for code := range strings.SplitSeq(lang, ",") {
			code = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "_", "-"))
			if code != "" {
				switch code {
				case "zh-hans", "zh-sg":
					code = "zh-cn"
				case "zh-hant", "zh-hk", "zh-mo":
					code = "zh-tw"
				}
				if canonical := LanguageCode(code); canonical != "" && !strings.Contains(code, "-") {
					code = canonical
				}
				languages = append(languages, code)
			}
		}
	}
	if len(languages) == 0 {
		languages = []string{"en"}
	}
	if !request.AnyLanguage {
		slices.Sort(languages)
		params.Set("languages", strings.Join(slices.Compact(languages), ","))
	}
	if query := request.query(); query != "" {
		params.Set("query", query)
	}
	if request.HasSeason {
		params.Set("season_number", strconv.Itoa(request.Season))
	}
	if request.HasEpisode {
		params.Set("episode_number", strconv.Itoa(request.Episode))
	}
	if request.Year > 0 && !request.HasEpisode {
		params.Set("year", strconv.Itoa(request.Year))
	}
	if media := localMediaPath(request.MediaPath); media != "" {
		hash, err := OpenSubHash(media)
		if err == nil {
			params.Set("moviehash", hash)
		} else if !errors.Is(err, ErrMediaTooSmall) {
			return nil, err
		}
	}
	if params.Get("query") == "" && params.Get("moviehash") == "" {
		return nil, errors.New("OpenSubtitles requires a title or media file")
	}

	var response struct {
		Data []struct {
			Attributes struct {
				Language      string  `json:"language"`
				MatchedBy     string  `json:"matched_by"`
				Release       string  `json:"release"`
				DownloadCount int     `json:"download_count"`
				UploadDate    string  `json:"upload_date"`
				FPS           float64 `json:"fps"`
				Feature       struct {
					Title   string `json:"title"`
					Year    int    `json:"year"`
					Season  *int   `json:"season_number"`
					Episode *int   `json:"episode_number"`
				} `json:"feature_details"`
				Files []struct {
					ID   int    `json:"file_id"`
					Name string `json:"file_name"`
				} `json:"files"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := p.call(ctx, p.activeSession(), http.MethodGet, "/subtitles?"+params.Encode(), nil, &response); err != nil {
		return nil, err
	}
	var results []Candidate
	for _, item := range response.Data {
		a := item.Attributes
		for _, file := range a.Files {
			if file.ID <= 0 {
				continue
			}
			candidate := Candidate{
				ProviderID: p.ID(), ID: strconv.Itoa(file.ID), Name: file.Name, Language: a.Language,
				Downloads: a.DownloadCount, UploadDate: a.UploadDate, FPS: a.FPS, Year: a.Feature.Year,
				Title: a.Feature.Title, Release: a.Release,
				HashMatch: params.Has("moviehash") && a.MatchedBy == "moviehash",
			}
			if a.Feature.Season != nil {
				candidate.Season, candidate.HasSeason = *a.Feature.Season, true
			}
			if a.Feature.Episode != nil {
				candidate.Episode, candidate.HasEpisode = *a.Feature.Episode, true
			}
			results = append(results, candidate)
		}
	}
	return results, nil
}

func (p *OpenSubProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	id, err := strconv.Atoi(c.ID)
	if err != nil || id <= 0 {
		return nil, errors.New("invalid OpenSubtitles file ID")
	}
	var response struct {
		Link string `json:"link"`
		Name string `json:"file_name"`
	}
	session := p.activeSession()
	if err := p.call(ctx, session, http.MethodPost, "/download", jsonBody(map[string]int{"file_id": id}), &response); err != nil {
		return nil, err
	}
	if response.Name == "" {
		response.Name = c.Name
	}
	return downloadFiles(ctx, p.client, session.base+"/download", []RemoteFile{{Name: response.Name, URL: response.Link}}, c.Delay)
}

// OpenSubHash implements the OpenSubtitles movie fingerprint used for lookup.
func OpenSubHash(path string) (string, error) {
	const chunk = 65536
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() <= 2*chunk {
		return "", ErrMediaTooSmall
	}
	sum := uint64(info.Size())
	buffer := make([]byte, chunk)
	for _, offset := range []int64{0, info.Size() - chunk} {
		if _, err := file.ReadAt(buffer, offset); err != nil {
			return "", err
		}
		for i := 0; i < chunk; i += 8 {
			sum += binary.LittleEndian.Uint64(buffer[i : i+8])
		}
	}
	return fmt.Sprintf("%016x", sum), nil
}
