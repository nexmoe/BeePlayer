package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

// SubtitlePluginHost scopes a plugin's providers and downloaded file roots.
type SubtitlePluginHost struct {
	Registry         *subtitle.Registry
	PluginID         string
	DataDir, TempDir string
	mu               sync.Mutex
	items            map[string]any
	next             uint64
}

var _ plugin.SubtitleHost = (*SubtitlePluginHost)(nil)

func (h *SubtitlePluginHost) RegisterProvider(p plugin.SubtitleProvider) error {
	if h.Registry == nil || h.PluginID == "" || p.ID == "" || p.Search == nil || p.Download == nil {
		return errors.New("invalid subtitle provider")
	}
	adapter := subtitle.PluginProvider{PluginID: h.PluginID, ProviderID: p.ID, DisplayName: p.Name}
	adapter.OnSearch = func(ctx context.Context, r subtitle.SearchRequest) ([]subtitle.Candidate, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		value, err := p.Search(map[string]any{"path": r.MediaPath, "query": r.Query, "languages": r.Languages})
		if err != nil {
			return nil, err
		}
		arr, ok := value.([]any)
		if !ok {
			return nil, errors.New("plugin subtitle search did not return an array")
		}
		out := make([]subtitle.Candidate, 0, len(arr))
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.items == nil {
			h.items = map[string]any{}
		}
		for _, v := range arr {
			item, ok := v.(map[string]any)
			if !ok {
				continue
			}
			h.next++
			id := fmt.Sprint(h.next)
			h.items[id] = item
			name := ""
			if desc, ok := item["desc"].(map[string]any); ok {
				name, _ = desc["name"].(string)
			}
			out = append(out, subtitle.Candidate{ID: id, Name: name})
		}
		return out, nil
	}
	adapter.OnDownload = func(ctx context.Context, c subtitle.Candidate) ([]subtitle.DownloadedFile, error) {
		h.mu.Lock()
		item, ok := h.items[c.ID]
		h.mu.Unlock()
		if !ok {
			return nil, errors.New("unknown plugin subtitle candidate")
		}
		paths, err := p.Download(item)
		if err != nil {
			return nil, err
		}
		out := make([]subtitle.DownloadedFile, 0, len(paths))
		for _, path := range paths {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			root, relative := "", ""
			if strings.HasPrefix(path, "@tmp/") {
				root, relative = h.TempDir, strings.TrimPrefix(path, "@tmp/")
			} else if strings.HasPrefix(path, "@data/") {
				root, relative = h.DataDir, strings.TrimPrefix(path, "@data/")
			} else {
				return nil, errors.New("plugin subtitle path must be in @tmp or @data")
			}
			if root == "" || !filepath.IsLocal(relative) {
				return nil, errors.New("invalid plugin subtitle path")
			}
			dir, err := os.OpenRoot(root)
			if err != nil {
				return nil, err
			}
			data, err := dir.ReadFile(relative)
			dir.Close()
			if err != nil {
				return nil, err
			}
			out = append(out, subtitle.DownloadedFile{Name: filepath.Base(relative), Data: data})
		}
		return out, nil
	}
	return h.Registry.RegisterPluginProvider(adapter)
}
func (h *SubtitlePluginHost) UnregisterProvider(id string) error {
	if h.Registry == nil {
		return errors.New("subtitle registry unavailable")
	}
	h.Registry.UnregisterPluginProvider("plugin:" + h.PluginID + ":" + id)
	return nil
}
