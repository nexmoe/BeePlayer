package subtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

const assrtBase = "https://api.assrt.net/v1"

type AssrtProvider struct {
	base   string
	client *http.Client
	mu     sync.RWMutex
	token  string
}

func NewAssrtProvider(baseURL, token string, client *http.Client) *AssrtProvider {
	if baseURL == "" {
		baseURL = assrtBase
	}
	return &AssrtProvider{base: strings.TrimRight(baseURL, "/"), token: strings.TrimSpace(token), client: client}
}

func (*AssrtProvider) ID() string     { return AssrtID }
func (*AssrtProvider) Name() string   { return "assrt.net" }
func (*AssrtProvider) Origin() Origin { return BuiltinOrigin }

func (p *AssrtProvider) SetToken(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.token = strings.TrimSpace(token)
}

func (p *AssrtProvider) ValidateToken(ctx context.Context, token string) error {
	probe := NewAssrtProvider(p.base, token, p.client)
	_, err := probe.Search(ctx, SearchRequest{Query: "Elephants Dream"})
	return err
}

func (p *AssrtProvider) credential() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.token
}

func (p *AssrtProvider) LoggedIn() bool { return p.credential() != "" }
func (p *AssrtProvider) Logout(context.Context) error {
	p.SetToken("")
	return nil
}

type assrtResult struct {
	ID         int    `json:"id"`
	Title      string `json:"native_name"`
	UploadDate string `json:"upload_time"`
	Type       string `json:"subtype"`
	Language   struct {
		Description string `json:"desc"`
	} `json:"lang"`
	Name  string `json:"filename"`
	URL   string `json:"url"`
	Files []struct {
		Name string `json:"f"`
		URL  string `json:"url"`
	} `json:"filelist"`
}

type AssrtError struct {
	Status int
	cause  error
}

func (e *AssrtError) Unwrap() error { return e.cause }

func (e *AssrtError) Error() string {
	switch e.Status {
	case 20001:
		return "Assrt rejected the API token (status 20001)"
	case 30900:
		return "Assrt request quota exceeded (status 30900)"
	case 30300:
		return "Assrt is temporarily unavailable (status 30300)"
	default:
		return fmt.Sprintf("Assrt returned status %d", e.Status)
	}
}

func (p *AssrtProvider) call(ctx context.Context, endpoint string, form url.Values) ([]assrtResult, error) {
	token := p.credential()
	if token == "" {
		return nil, errors.New("Assrt API token is required")
	}
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	headers.Set("Content-Type", "application/x-www-form-urlencoded")
	headers.Set("Authorization", "Bearer "+token)
	var response struct {
		Status *int `json:"status"`
		Sub    struct {
			Results json.RawMessage `json:"subs"`
		} `json:"sub"`
	}
	if err := requestJSON(ctx, p.client, http.MethodPost, p.base+endpoint, formBody(form), headers, &response); err != nil {
		var upstream *HTTPError
		if errors.As(err, &upstream) && upstream.ServiceStatus != 0 {
			return nil, &AssrtError{Status: upstream.ServiceStatus, cause: err}
		}
		return nil, err
	}
	if response.Status == nil {
		return nil, errors.New("Assrt response has no status")
	}
	if *response.Status != 0 {
		return nil, &AssrtError{Status: *response.Status}
	}
	payload := bytes.TrimSpace(response.Sub.Results)
	if len(payload) == 0 {
		return nil, nil
	}
	if payload[0] == '{' {
		var empty map[string]json.RawMessage
		if err := json.Unmarshal(payload, &empty); err == nil && len(empty) == 0 {
			return nil, nil
		}
	}
	var results []assrtResult
	if err := json.Unmarshal(payload, &results); err != nil {
		return nil, fmt.Errorf("decode Assrt results: %w", err)
	}
	return results, nil
}

func (p *AssrtProvider) Search(ctx context.Context, r SearchRequest) ([]Candidate, error) {
	query := r.query()
	if query == "" {
		return nil, errors.New("Assrt requires a title")
	}
	params := url.Values{"q": {query}, "is_file": {"1"}, "no_muxer": {"1"}}
	if year := strconv.Itoa(r.Year); r.Year > 0 && !strings.Contains(query, year) {
		params.Set("q", query+" "+year)
	}
	items, err := p.call(ctx, "/sub/search", params)
	if err == nil && len(items) == 0 && params.Get("q") != query && ctx.Err() == nil {
		params.Set("q", query)
		items, err = p.call(ctx, "/sub/search", params)
	}
	if err != nil {
		return nil, err
	}
	var results []Candidate
	for _, item := range items {
		if item.ID > 0 {
			results = append(results, Candidate{ProviderID: p.ID(), ID: strconv.Itoa(item.ID), Name: item.Title,
				Language: item.Language.Description, Description: item.Type, UploadDate: item.UploadDate})
		}
	}
	return results, nil
}

func (p *AssrtProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	id, err := strconv.Atoi(c.ID)
	if err != nil || id <= 0 {
		return nil, errors.New("invalid Assrt subtitle ID")
	}
	items, err := p.call(ctx, "/sub/detail", url.Values{"id": {strconv.Itoa(id)}})
	if err != nil {
		return nil, err
	}
	if len(items) != 1 || (items[0].ID != 0 && items[0].ID != id) {
		return nil, errors.New("Assrt did not return the selected subtitle")
	}
	item := items[0]
	files := make([]RemoteFile, 0, len(item.Files))
	for _, file := range item.Files {
		files = append(files, RemoteFile{Name: file.Name, URL: file.URL})
	}
	if len(files) == 0 && item.URL != "" {
		files = append(files, RemoteFile{Name: item.Name, URL: item.URL})
	}
	return downloadFiles(ctx, p.client, p.base+"/sub/detail", files, c.Delay)
}
