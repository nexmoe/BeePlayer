package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const (
	DefaultStoreURL      = "https://raw.githubusercontent.com/iina/iina/refs/heads/develop/plugins.json"
	DefaultGitHubAPIBase = "https://api.github.com"
)

var defaultStoreClient = netutil.NewClient(30 * time.Second)

var officialStoreEntries = []StoreEntry{
	{Name: "Online Media", ID: "io.iina.ytdl", URL: "https://github.com/iina/plugin-online-media", Description: "Play online media using yt-dlp.", Official: true},
	{Name: "Online Subtitles", ID: "io.iina.opensub", URL: "https://github.com/iina/plugin-opensub", Description: "Search for subtitles on OpenSubtitles.", Official: true},
	{Name: "Userscript", ID: "io.iina.user-script", URL: "https://github.com/iina/plugin-userscript", Description: "Run user scripts in IINA.", Official: true},
}

// StoreEntry holds either catalog format. FetchCombined sets Source to
// the catalog owning the URL and Compatibility to iina, beeplayer or dual.
type StoreEntry struct {
	Compatibility string   `json:"compatibility,omitempty"`
	Capabilities  []string `json:"capabilities,omitempty"`
	Source        string   `json:"source,omitempty"`
	Name          string   `json:"name"`
	URL           string   `json:"url"`
	ID            string   `json:"id"`
	Description   string   `json:"desc"`
	Official      bool     `json:"-"`
}

// GitHubRepoSlug extracts a normalized "owner/repo" slug from a GitHub URL or
// bare "owner/repo" string. It returns false for non-GitHub URLs or deep links.
func GitHubRepoSlug(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	var candidate string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.User != nil {
			return "", false
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return "", false
		}
		host := strings.ToLower(u.Hostname())
		if host != "github.com" && host != "www.github.com" {
			return "", false
		}
		candidate = strings.Trim(u.Path, "/")
	} else {
		candidate = strings.Trim(s, "/")
	}
	candidate = strings.TrimSuffix(candidate, ".git")
	if !githubInstallRepo.MatchString(candidate) || path.Clean(candidate) != candidate {
		return "", false
	}
	return candidate, true
}

// RepoBrowseURL returns an HTTPS repository URL suitable for opening in a web
// browser from either a GitHub slug ("owner/repo") or an HTTP(S) URL.
func RepoBrowseURL(raw string) string {
	if slug, ok := GitHubRepoSlug(raw); ok {
		return "https://github.com/" + slug
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return u.String()
}

// RepoDisplayAddress returns a compact human-readable repository address such as
// "github.com/owner/repo" or "git.notfire.cc/notfire/iina-listenbrainz".
func RepoDisplayAddress(raw string) string {
	if slug, ok := GitHubRepoSlug(raw); ok {
		return "github.com/" + slug
	}
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return s
	}
	return strings.TrimRight(u.Host+u.Path, "/")
}

// IsOfficial reports whether the store entry is an official IINA plugin.
func (e StoreEntry) IsOfficial() bool {
	if e.Official {
		return true
	}
	if slug, ok := GitHubRepoSlug(e.URL); ok {
		return strings.HasPrefix(strings.ToLower(slug), "iina/")
	}
	return false
}

type StoreClient struct {
	URL           string
	GitHubAPIBase string
	Client        *http.Client
}

func (s StoreClient) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return defaultStoreClient
}

func (s StoreClient) githubAPIBase() string {
	if base := strings.TrimRight(strings.TrimSpace(s.GitHubAPIBase), "/"); base != "" {
		return base
	}
	return DefaultGitHubAPIBase
}

// CanFetchGitHubStars reports whether this client should query GitHub's API for
// star counts (always true for the default store or when GitHubAPIBase is set).
func (s StoreClient) CanFetchGitHubStars() bool {
	if strings.TrimSpace(s.GitHubAPIBase) != "" {
		return true
	}
	return s.URL == "" || s.URL == DefaultStoreURL
}

// FetchGitHubStars resolves stargazer counts for the given GitHub repo URLs or
// "owner/repo" slugs using batched GitHub Search API requests so large catalogs
// consume only a handful of API calls. Map keys are lowercased "owner/repo".
func (s StoreClient) FetchGitHubStars(ctx context.Context, reposOrURLs []string) (map[string]int, error) {
	seen := make(map[string]bool, len(reposOrURLs))
	slugs := make([]string, 0, len(reposOrURLs))
	for _, raw := range reposOrURLs {
		slug, ok := GitHubRepoSlug(raw)
		if !ok {
			continue
		}
		key := strings.ToLower(slug)
		if seen[key] {
			continue
		}
		seen[key] = true
		slugs = append(slugs, slug)
	}
	if len(slugs) == 0 {
		return map[string]int{}, nil
	}

	const (
		maxBatchRepos = 20
		maxQueryLen   = 760
	)
	var batches [][]string
	var cur []string
	curLen := len("fork:true")
	for _, slug := range slugs {
		termLen := len(" repo:") + len(slug)
		if len(cur) > 0 && (len(cur) >= maxBatchRepos || curLen+termLen > maxQueryLen) {
			batches = append(batches, cur)
			cur = nil
			curLen = len("fork:true")
		}
		cur = append(cur, slug)
		curLen += termLen
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}

	stars := make(map[string]int, len(slugs))
	base := s.githubAPIBase()
	for _, batch := range batches {
		if err := ctx.Err(); err != nil {
			return stars, err
		}
		var qb strings.Builder
		qb.WriteString("fork:true")
		for _, slug := range batch {
			qb.WriteString(" repo:")
			qb.WriteString(slug)
		}
		endpoint := base + "/search/repositories?per_page=100&q=" + url.QueryEscape(qb.String())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return stars, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "BeePlayer")
		resp, err := s.client().Do(req)
		if err != nil {
			return stars, err
		}
		const maxSize = 8 << 20
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return stars, readErr
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			return stars, fmt.Errorf("github stars: rate limited (HTTP %s)", resp.Status)
		}
		if resp.StatusCode != http.StatusOK {
			return stars, fmt.Errorf("github stars: HTTP %s", resp.Status)
		}
		if len(body) > maxSize {
			return stars, fmt.Errorf("github stars response too large")
		}
		var payload struct {
			Items []struct {
				FullName        string `json:"full_name"`
				StargazersCount int    `json:"stargazers_count"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return stars, err
		}
		for _, item := range payload.Items {
			if item.FullName != "" {
				stars[strings.ToLower(item.FullName)] = item.StargazersCount
			}
		}
	}
	return stars, nil
}

// FetchStoreCatalog fetches the default IINA store using the application's HTTP settings.
func FetchStoreCatalog(ctx context.Context) ([]StoreEntry, error) {
	return (StoreClient{}).Fetch(ctx)
}

// Fetch returns the official entries along with a warning if the default
// remote catalog is unavailable. Custom catalogs are returned as published.
func (s StoreClient) Fetch(ctx context.Context) ([]StoreEntry, error) {
	if s.URL != "" && s.URL != DefaultStoreURL {
		return s.fetch(ctx, s.URL)
	}
	remote, err := s.fetch(ctx, DefaultStoreURL)
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	entries := append([]StoreEntry(nil), officialStoreEntries...)
	if err != nil {
		return entries, fmt.Errorf("showing built-in IINA plugins because the online catalog could not be loaded: %w", err)
	}
	seen := make(map[string]bool, len(entries)+len(remote))
	for _, entry := range entries {
		seen[entry.ID] = true
	}
	for _, entry := range remote {
		if entry.ID != "" && entry.Name != "" && entry.URL != "" && !seen[entry.ID] {
			entries = append(entries, entry)
			seen[entry.ID] = true
		}
	}
	return entries, nil
}

func (s StoreClient) fetch(ctx context.Context, url string) ([]StoreEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("plugin store: HTTP %s", resp.Status)
	}
	const maxSize = 8 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSize {
		return nil, fmt.Errorf("plugin store catalog too large")
	}
	var entries []StoreEntry
	if err = json.Unmarshal(b, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// FetchCombined keeps IINA's download location when two catalogs list
// the same identifier. A partial catalog is usable alongside a warning.
func (s StoreClient) FetchCombined(ctx context.Context, beeplayerCatalogURL string) ([]StoreEntry, error) {
	legacy, err := s.Fetch(ctx)
	var native []StoreEntry
	if beeplayerCatalogURL != "" {
		var e error
		native, e = s.fetch(ctx, beeplayerCatalogURL)
		err = errors.Join(err, e)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	seen := map[string]int{}
	var result []StoreEntry
	add := func(entries []StoreEntry, source string) {
		for _, v := range entries {
			if v.ID == "" || v.Name == "" || v.URL == "" {
				continue
			}
			if n, exists := seen[v.ID]; exists {
				if result[n].Source != source {
					result[n].Compatibility = "dual"
					result[n].Capabilities = append(result[n].Capabilities, v.Capabilities...)
				}
				continue
			}
			v.Source = source
			switch v.Compatibility {
			case "iina", "beeplayer", "dual":
			default:
				v.Compatibility = source
			}
			seen[v.ID] = len(result)
			result = append(result, v)
		}
	}
	add(legacy, "iina")
	add(native, "beeplayer")
	return result, err
}
