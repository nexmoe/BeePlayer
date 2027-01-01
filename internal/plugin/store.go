package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const (
	DefaultGitHubAPIBase = "https://api.github.com"
	DefaultUnghAPIBase   = "https://ungh.cc"
)

var defaultStoreClient = netutil.NewClient(30 * time.Second)

// StoreEntry describes a plugin available for installation.
type StoreEntry struct {
	Releases           []StoreRelease `json:"releases,omitempty"`
	Manifest           *Manifest      `json:"manifest,omitempty"`
	SHA256             string         `json:"sha256,omitempty"`
	selected           bool
	catalogDescription string
	withdrawn          bool
	catalog            string
	Compatibility      string   `json:"compatibility,omitempty"`
	Category           string   `json:"category,omitempty"`
	Capabilities       []string `json:"capabilities,omitempty"`
	Source             string   `json:"source,omitempty"`
	Name               string   `json:"name"`
	URL                string   `json:"url"`
	ID                 string   `json:"id"`
	Description        string   `json:"desc"`
	Screenshots        []string `json:"screenshots,omitempty"`
	Notes              string   `json:"notes,omitempty"`
	PublishedAt        string   `json:"publishedAt,omitempty"`
	bundleFiles        fs.FS
	bundleText         *Localizer
	Author             string `json:"author,omitempty"`
	Version            string `json:"version,omitempty"`
	Stars              *int   `json:"stars,omitempty"`
	Downloads          *int   `json:"downloads,omitempty"`
	Forks              *int   `json:"forks,omitempty"`
	License            string `json:"license,omitempty"`
	UpdatedAt          string `json:"updatedAt,omitempty"`
	Official           bool   `json:"official,omitempty"`
	Bundle             string `json:"-"`
	IconData           string `json:"icon,omitempty"`
	icon               func() image.Image
}

// GitHubRepoStats holds repository and release statistics for a GitHub plugin.
type GitHubRepoStats struct {
	Stars         int
	HasStars      bool
	Downloads     int
	HasDownloads  bool
	Forks         int
	HasForks      bool
	LatestVersion string
	UpdatedAt     time.Time
	License       string
	Author        string
}

// Merge overlays populated fields from other onto s and returns the result.
func (s GitHubRepoStats) Merge(other GitHubRepoStats) GitHubRepoStats {
	if other.HasStars {
		s.Stars = other.Stars
		s.HasStars = true
	}
	if other.HasDownloads {
		s.Downloads = other.Downloads
		s.HasDownloads = true
	}
	if other.HasForks {
		s.Forks = other.Forks
		s.HasForks = true
	}
	if other.LatestVersion != "" {
		s.LatestVersion = other.LatestVersion
	}
	if !other.UpdatedAt.IsZero() && (s.UpdatedAt.IsZero() || other.UpdatedAt.After(s.UpdatedAt)) {
		s.UpdatedAt = other.UpdatedAt
	}
	if other.License != "" {
		s.License = other.License
	}
	if other.Author != "" {
		s.Author = other.Author
	}
	return s
}

// MergeGitHubRepoStats merges src entries into a new map seeded from base.
func MergeGitHubRepoStats(base, src map[string]GitHubRepoStats) map[string]GitHubRepoStats {
	out := make(map[string]GitHubRepoStats, len(base)+len(src))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range src {
		if existing, ok := out[k]; ok {
			out[k] = existing.Merge(v)
		} else {
			out[k] = v
		}
	}
	return out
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
// "github.com/owner/repo" or "git.example.org/owner/repo".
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

// FallbackStats builds a GitHubRepoStats snapshot from optional metadata fields
// published directly inside the store catalog entry.
func (e StoreEntry) FallbackStats() GitHubRepoStats {
	var st GitHubRepoStats
	if e.Stars != nil {
		st.Stars = *e.Stars
		st.HasStars = true
	}
	if e.Downloads != nil {
		st.Downloads = *e.Downloads
		st.HasDownloads = true
	}
	if e.Forks != nil {
		st.Forks = *e.Forks
		st.HasForks = true
	}
	st.LatestVersion = strings.TrimSpace(e.Version)
	st.License = strings.TrimSpace(e.License)
	st.Author = strings.TrimSpace(e.Author)
	st.UpdatedAt = parseGitHubTime(e.UpdatedAt)
	return st
}

// IsOfficial reports whether the BeePlayer catalog marks the entry as official.
func (e StoreEntry) IsOfficial() bool {
	return e.Official
}

type StoreClient struct {
	BundledEntries  []StoreEntry
	BundledPackages fs.FS
	// CatalogCache optionally caches StoreCatalog() for immutable embedded stores.
	CatalogCache  func() []StoreEntry
	URL           string
	GitHubAPIBase string
	UnghAPIBase   string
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

// unghAPIBase returns the edge-cached GitHub proxy fallback base URL used when
// anonymous api.github.com calls hit IP rate limits. When GitHubAPIBase is
// overridden (e.g. in unit tests), fallback is disabled unless UnghAPIBase is
// also explicitly set.
func (s StoreClient) unghAPIBase() string {
	if base := strings.TrimRight(strings.TrimSpace(s.UnghAPIBase), "/"); base != "" {
		return base
	}
	if strings.TrimSpace(s.GitHubAPIBase) != "" {
		return ""
	}
	return DefaultUnghAPIBase
}

// CanFetchGitHubStars reports whether this client should query GitHub's API for
// star counts (always true for the default store or when GitHubAPIBase is set).
func (s StoreClient) CanFetchGitHubStars() bool {
	if strings.TrimSpace(s.GitHubAPIBase) != "" {
		return true
	}
	return s.URL == ""
}

func (s StoreClient) applyGitHubHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "BeePlayer")
	// Only attach ambient GitHub tokens when talking to GitHub's official API
	// host so custom test servers or third-party endpoints never receive them.
	if s.githubAPIBase() == DefaultGitHubAPIBase {
		token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		if token == "" {
			token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
}

func uniqueGitHubSlugs(reposOrURLs []string) []string {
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
	return slugs
}

// FetchGitHubStars resolves stargazer counts for the given GitHub repo URLs or
// "owner/repo" slugs using batched GitHub Search API requests so large catalogs
// consume only a handful of API calls. Map keys are lowercased "owner/repo".
func (s StoreClient) FetchGitHubStars(ctx context.Context, reposOrURLs []string) (map[string]int, error) {
	meta, err := s.FetchGitHubRepoMetadata(ctx, reposOrURLs)
	stars := make(map[string]int, len(meta))
	for k, v := range meta {
		if v.HasStars {
			stars[k] = v.Stars
		}
	}
	return stars, err
}

// FetchGitHubRepoMetadata resolves repository metadata (stars, forks, last
// push date, license, owner) via batched GitHub Search API requests.
// Map keys are lowercased "owner/repo".
func (s StoreClient) FetchGitHubRepoMetadata(ctx context.Context, reposOrURLs []string) (map[string]GitHubRepoStats, error) {
	slugs := uniqueGitHubSlugs(reposOrURLs)
	if len(slugs) == 0 {
		return map[string]GitHubRepoStats{}, nil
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

	stats := make(map[string]GitHubRepoStats, len(slugs))
	base := s.githubAPIBase()
	for _, batch := range batches {
		if err := ctx.Err(); err != nil {
			return stats, err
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
			return stats, err
		}
		s.applyGitHubHeaders(req)
		resp, err := s.client().Do(req)
		if err != nil {
			return stats, err
		}
		const maxSize = 8 << 20
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return stats, readErr
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			if unghBase := s.unghAPIBase(); unghBase != "" {
				var missing []string
				for _, slug := range slugs {
					if _, exists := stats[strings.ToLower(slug)]; !exists {
						missing = append(missing, slug)
					}
				}
				fbStats, fbErr := s.fetchUnghRepoMetadata(ctx, unghBase, missing)
				stats = MergeGitHubRepoStats(stats, fbStats)
				if len(fbStats) > 0 && fbErr == nil {
					return stats, nil
				}
				if fbErr != nil {
					return stats, fbErr
				}
			}
			return stats, fmt.Errorf("github stars: rate limited (HTTP %s)", resp.Status)
		}
		if resp.StatusCode != http.StatusOK {
			return stats, fmt.Errorf("github stars: HTTP %s", resp.Status)
		}
		if len(body) > maxSize {
			return stats, fmt.Errorf("github stars response too large")
		}
		var payload struct {
			Items []struct {
				FullName        string `json:"full_name"`
				StargazersCount int    `json:"stargazers_count"`
				ForksCount      *int   `json:"forks_count"`
				PushedAt        string `json:"pushed_at"`
				UpdatedAt       string `json:"updated_at"`
				Owner           *struct {
					Login string `json:"login"`
				} `json:"owner"`
				License *struct {
					SPDXID string `json:"spdx_id"`
					Name   string `json:"name"`
				} `json:"license"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return stats, err
		}
		for _, item := range payload.Items {
			if item.FullName == "" {
				continue
			}
			st := GitHubRepoStats{
				Stars:    item.StargazersCount,
				HasStars: true,
			}
			if item.ForksCount != nil {
				st.Forks = *item.ForksCount
				st.HasForks = true
			}
			if item.Owner != nil {
				st.Author = strings.TrimSpace(item.Owner.Login)
			}
			if item.License != nil {
				lic := strings.TrimSpace(item.License.SPDXID)
				if lic == "" || strings.EqualFold(lic, "NOASSERTION") {
					lic = strings.TrimSpace(item.License.Name)
				}
				if !strings.EqualFold(lic, "NOASSERTION") && !strings.EqualFold(lic, "Other") {
					st.License = lic
				}
			}
			if ts := parseGitHubTime(item.PushedAt); !ts.IsZero() {
				st.UpdatedAt = ts
			} else if ts := parseGitHubTime(item.UpdatedAt); !ts.IsZero() {
				st.UpdatedAt = ts
			}
			stats[strings.ToLower(item.FullName)] = st
		}
	}
	return stats, nil
}

// FetchGitHubReleaseStats fetches release asset download counts and latest
// release tags for the given GitHub repositories with bounded concurrency,
// automatic edge-cache fallback when api.github.com is rate-limited, and
// graceful partial preservation. Map keys are lowercased "owner/repo".
func (s StoreClient) FetchGitHubReleaseStats(ctx context.Context, reposOrURLs []string) (map[string]GitHubRepoStats, error) {
	return s.FetchGitHubReleaseStatsStream(ctx, reposOrURLs, nil)
}

// FetchGitHubReleaseStatsStream behaves like FetchGitHubReleaseStats and
// invokes onBatch periodically with incremental batches as repositories finish.
func (s StoreClient) FetchGitHubReleaseStatsStream(ctx context.Context, reposOrURLs []string, onBatch func(map[string]GitHubRepoStats)) (map[string]GitHubRepoStats, error) {
	slugs := uniqueGitHubSlugs(reposOrURLs)
	if len(slugs) == 0 {
		return map[string]GitHubRepoStats{}, nil
	}

	const maxWorkers = 6
	workers := min(maxWorkers, len(slugs))
	jobs := make(chan string, len(slugs))
	for _, slug := range slugs {
		jobs <- slug
	}
	close(jobs)

	var (
		mu          sync.Mutex
		results     = make(map[string]GitHubRepoStats, len(slugs))
		pending     = make(map[string]GitHubRepoStats, 8)
		lastFlush   = time.Now()
		firstErr    error
		rateLimited atomic.Bool
		useUngh     atomic.Bool
		wg          sync.WaitGroup
	)
	base := s.githubAPIBase()
	unghBase := s.unghAPIBase()

	flushPending := func(force bool) {
		if onBatch == nil {
			return
		}
		mu.Lock()
		if len(pending) == 0 || (!force && len(pending) < 6 && time.Since(lastFlush) < 250*time.Millisecond) {
			mu.Unlock()
			return
		}
		batch := pending
		pending = make(map[string]GitHubRepoStats, 8)
		lastFlush = time.Now()
		mu.Unlock()
		onBatch(batch)
	}

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for slug := range jobs {
				if ctx.Err() != nil || rateLimited.Load() {
					return
				}
				var (
					st            GitHubRepoStats
					ok            bool
					isRateLimited bool
					err           error
				)
				if useUngh.Load() && unghBase != "" {
					st, ok, isRateLimited, err = s.fetchUnghRepoReleases(ctx, unghBase, slug)
				} else {
					st, ok, isRateLimited, err = s.fetchRepoReleases(ctx, base, slug)
					if isRateLimited && unghBase != "" {
						useUngh.Store(true)
						st, ok, isRateLimited, err = s.fetchUnghRepoReleases(ctx, unghBase, slug)
					}
				}
				if isRateLimited {
					rateLimited.Store(true)
				}
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					if isRateLimited {
						return
					}
					continue
				}
				if ok {
					key := strings.ToLower(slug)
					mu.Lock()
					results[key] = st
					if onBatch != nil {
						pending[key] = st
					}
					mu.Unlock()
					flushPending(false)
				}
			}
		}()
	}
	wg.Wait()
	flushPending(true)

	if firstErr == nil && ctx.Err() != nil {
		firstErr = ctx.Err()
	}
	return results, firstErr
}

func (s StoreClient) fetchUnghRepoMetadata(ctx context.Context, unghBase string, slugs []string) (map[string]GitHubRepoStats, error) {
	if len(slugs) == 0 {
		return map[string]GitHubRepoStats{}, nil
	}
	const maxWorkers = 6
	workers := min(maxWorkers, len(slugs))
	jobs := make(chan string, len(slugs))
	for _, slug := range slugs {
		jobs <- slug
	}
	close(jobs)

	var (
		mu       sync.Mutex
		results  = make(map[string]GitHubRepoStats, len(slugs))
		firstErr error
		wg       sync.WaitGroup
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for slug := range jobs {
				if ctx.Err() != nil {
					return
				}
				endpoint := unghBase + "/repos/" + slug
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
				if err != nil {
					continue
				}
				req.Header.Set("Accept", "application/json")
				req.Header.Set("User-Agent", "BeePlayer")
				resp, err := s.client().Do(req)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					continue
				}
				const maxSize = 2 << 20
				body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
				_ = resp.Body.Close()
				if readErr != nil || resp.StatusCode != http.StatusOK || len(body) > maxSize {
					continue
				}
				var payload struct {
					Repo struct {
						Repo      string `json:"repo"`
						Stars     int    `json:"stars"`
						Forks     *int   `json:"forks"`
						PushedAt  string `json:"pushedAt"`
						UpdatedAt string `json:"updatedAt"`
					} `json:"repo"`
				}
				if err := json.Unmarshal(body, &payload); err != nil {
					continue
				}
				st := GitHubRepoStats{
					Stars:    payload.Repo.Stars,
					HasStars: true,
				}
				if payload.Repo.Forks != nil {
					st.Forks = *payload.Repo.Forks
					st.HasForks = true
				}
				if ts := parseGitHubTime(payload.Repo.PushedAt); !ts.IsZero() {
					st.UpdatedAt = ts
				} else if ts := parseGitHubTime(payload.Repo.UpdatedAt); !ts.IsZero() {
					st.UpdatedAt = ts
				}
				if owner, _, ok := strings.Cut(slug, "/"); ok {
					st.Author = owner
				}
				mu.Lock()
				results[strings.ToLower(slug)] = st
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firstErr == nil && ctx.Err() != nil {
		firstErr = ctx.Err()
	}
	return results, firstErr
}

func (s StoreClient) fetchUnghRepoReleases(ctx context.Context, unghBase, slug string) (GitHubRepoStats, bool, bool, error) {
	endpoint := unghBase + "/repos/" + slug + "/releases"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GitHubRepoStats{}, false, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "BeePlayer")
	resp, err := s.client().Do(req)
	if err != nil {
		return GitHubRepoStats{}, false, false, err
	}
	const maxSize = 4 << 20
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	_ = resp.Body.Close()
	if readErr != nil {
		return GitHubRepoStats{}, false, false, readErr
	}
	if resp.StatusCode == http.StatusNotFound {
		return GitHubRepoStats{}, false, false, nil
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return GitHubRepoStats{}, false, true, fmt.Errorf("ungh releases: rate limited (HTTP %s)", resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return GitHubRepoStats{}, false, false, fmt.Errorf("ungh releases %s: HTTP %s", slug, resp.Status)
	}
	if len(body) > maxSize {
		return GitHubRepoStats{}, false, false, fmt.Errorf("ungh releases %s response too large", slug)
	}

	var payload struct {
		Releases []struct {
			Tag         string `json:"tag"`
			Draft       bool   `json:"draft"`
			Prerelease  bool   `json:"prerelease"`
			PublishedAt string `json:"publishedAt"`
			Assets      []struct {
				DownloadCount int `json:"downloadCount"`
			} `json:"assets"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return GitHubRepoStats{}, false, false, err
	}
	if len(payload.Releases) == 0 {
		return GitHubRepoStats{}, false, false, nil
	}

	var (
		st            GitHubRepoStats
		assetCount    int
		totalDL       int
		fallbackTag   string
		hasAnyRelease bool
	)
	for _, rel := range payload.Releases {
		if rel.Draft {
			continue
		}
		hasAnyRelease = true
		tag := strings.TrimSpace(rel.Tag)
		if tag != "" {
			if !rel.Prerelease && st.LatestVersion == "" {
				st.LatestVersion = tag
			} else if fallbackTag == "" {
				fallbackTag = tag
			}
		}
		if ts := parseGitHubTime(rel.PublishedAt); !ts.IsZero() && (st.UpdatedAt.IsZero() || ts.After(st.UpdatedAt)) {
			st.UpdatedAt = ts
		}
		for _, a := range rel.Assets {
			assetCount++
			if a.DownloadCount > 0 {
				totalDL += a.DownloadCount
			}
		}
	}
	if !hasAnyRelease {
		return GitHubRepoStats{}, false, false, nil
	}
	if st.LatestVersion == "" {
		st.LatestVersion = fallbackTag
	}
	if assetCount > 0 {
		st.Downloads = totalDL
		st.HasDownloads = true
	}
	return st, st.HasDownloads || st.LatestVersion != "" || !st.UpdatedAt.IsZero(), false, nil
}

// FetchGitHubRepoStats resolves both repository search metadata (stars, forks,
// license, updated time) and release statistics (total asset downloads, latest
// release version), returning partial data if either phase hits a rate limit.
func (s StoreClient) FetchGitHubRepoStats(ctx context.Context, reposOrURLs []string) (map[string]GitHubRepoStats, error) {
	meta, metaErr := s.FetchGitHubRepoMetadata(ctx, reposOrURLs)
	if ctx.Err() != nil {
		return meta, ctx.Err()
	}
	rel, relErr := s.FetchGitHubReleaseStats(ctx, reposOrURLs)
	merged := MergeGitHubRepoStats(meta, rel)
	return merged, errors.Join(metaErr, relErr)
}

func (s StoreClient) fetchRepoReleases(ctx context.Context, base, slug string) (GitHubRepoStats, bool, bool, error) {
	endpoint := base + "/repos/" + slug + "/releases?per_page=30"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GitHubRepoStats{}, false, false, err
	}
	s.applyGitHubHeaders(req)
	resp, err := s.client().Do(req)
	if err != nil {
		return GitHubRepoStats{}, false, false, err
	}
	const maxSize = 4 << 20
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	_ = resp.Body.Close()
	if readErr != nil {
		return GitHubRepoStats{}, false, false, readErr
	}
	if resp.StatusCode == http.StatusNotFound {
		return GitHubRepoStats{}, false, false, nil
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return GitHubRepoStats{}, false, true, fmt.Errorf("github releases: rate limited (HTTP %s)", resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return GitHubRepoStats{}, false, false, fmt.Errorf("github releases %s: HTTP %s", slug, resp.Status)
	}
	if len(body) > maxSize {
		return GitHubRepoStats{}, false, false, fmt.Errorf("github releases %s response too large", slug)
	}

	var releases []struct {
		TagName     string `json:"tag_name"`
		Draft       bool   `json:"draft"`
		Prerelease  bool   `json:"prerelease"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			DownloadCount int `json:"download_count"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &releases); err != nil {
		return GitHubRepoStats{}, false, false, err
	}
	if len(releases) == 0 {
		return GitHubRepoStats{}, false, false, nil
	}

	var (
		st            GitHubRepoStats
		assetCount    int
		totalDL       int
		fallbackTag   string
		hasAnyRelease bool
	)
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		hasAnyRelease = true
		tag := strings.TrimSpace(rel.TagName)
		if tag != "" {
			if !rel.Prerelease && st.LatestVersion == "" {
				st.LatestVersion = tag
			} else if fallbackTag == "" {
				fallbackTag = tag
			}
		}
		if ts := parseGitHubTime(rel.PublishedAt); !ts.IsZero() && (st.UpdatedAt.IsZero() || ts.After(st.UpdatedAt)) {
			st.UpdatedAt = ts
		}
		for _, a := range rel.Assets {
			assetCount++
			if a.DownloadCount > 0 {
				totalDL += a.DownloadCount
			}
		}
	}
	if !hasAnyRelease {
		return GitHubRepoStats{}, false, false, nil
	}
	if st.LatestVersion == "" {
		st.LatestVersion = fallbackTag
	}
	if assetCount > 0 {
		st.Downloads = totalDL
		st.HasDownloads = true
	}
	return st, st.HasDownloads || st.LatestVersion != "" || !st.UpdatedAt.IsZero(), false, nil
}

func parseGitHubTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Fetch returns the configured BeePlayer catalog. The default store has no remote catalog.
func (s StoreClient) Fetch(ctx context.Context) ([]StoreEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := s.StoreCatalog()
	if s.URL == "" {
		return result, nil
	}
	entries, err := s.fetch(ctx, s.URL)
	if err != nil {
		return result, err
	}
	seen := make(map[string]bool, len(result)+len(entries))
	for _, entry := range result {
		seen[entry.ID] = true
	}
	for _, entry := range entries {
		if entry.ID == "" || entry.Name == "" || (entry.URL == "" && len(entry.Releases) == 0) || entry.Compatibility == compat.LegacyNamespace || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		entry.catalog = s.URL
		if data := entry.IconData; data != "" {
			entry.icon = sync.OnceValue(func() image.Image { return entryDataIcon(data) })
		}
		result = append(result, entry)
	}
	return result, nil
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
		return nil, &storeHTTPError{resp.StatusCode, "plugin store: HTTP " + resp.Status}
	}
	const maxSize = 8 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSize {
		return nil, fmt.Errorf("plugin store catalog too large")
	}
	var rows []json.RawMessage
	if err = json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	entries := make([]StoreEntry, 0, len(rows))
	for _, row := range rows {
		var entry StoreEntry
		if json.Unmarshal(row, &entry) == nil {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}
