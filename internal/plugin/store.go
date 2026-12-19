package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const DefaultStoreURL = "https://raw.githubusercontent.com/iina/iina/refs/heads/develop/plugins.json"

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

func (s StoreClient) Fetch(ctx context.Context) ([]StoreEntry, error) {
	url := s.URL
	if url == "" {
		url = DefaultStoreURL
	}
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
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
