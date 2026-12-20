package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

const DefaultStoreURL = "https://raw.githubusercontent.com/iina/iina/refs/heads/develop/plugins.json"

var defaultStoreClient = netutil.NewClient(30 * time.Second)

var officialStoreEntries = []StoreEntry{
	{Name: "Online Media", ID: "io.iina.ytdl", URL: "https://github.com/iina/plugin-online-media", Description: "Play online media using yt-dlp."},
	{Name: "Online Subtitles", ID: "io.iina.opensub", URL: "https://github.com/iina/plugin-opensub", Description: "Search for subtitles on OpenSubtitles."},
	{Name: "Userscript", ID: "io.iina.user-script", URL: "https://github.com/iina/plugin-userscript", Description: "Run user scripts in IINA."},
}

type StoreEntry struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	ID          string `json:"id"`
	Description string `json:"desc"`
}

type StoreClient struct {
	URL    string
	Client *http.Client
}

func (s StoreClient) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return defaultStoreClient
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
