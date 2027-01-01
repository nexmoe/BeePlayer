package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	itemOrder        []string
	next             uint64
}

var _ plugin.SubtitleHost = (*SubtitlePluginHost)(nil)

func (h *SubtitlePluginHost) RegisterProvider(p plugin.SubtitleProvider) error {
	if h.Registry == nil || h.PluginID == "" || p.ID == "" ||
		(p.Search == nil && p.SearchContext == nil) || (p.Download == nil && p.DownloadContext == nil) {
		return errors.New("invalid subtitle provider")
	}
	adapter := subtitle.PluginProvider{PluginID: h.PluginID, ProviderID: p.ID, DisplayName: p.Name, Fingerprint: p.Fingerprint}
	adapter.OnSearch = func(ctx context.Context, r subtitle.SearchRequest) ([]subtitle.Candidate, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		params, err := subtitlePluginParams(r, p)
		if err != nil {
			return nil, err
		}
		var value any
		if p.SearchContext != nil {
			value, err = p.SearchContext(ctx, params)
		} else {
			value, err = p.Search(params)
		}
		if err != nil {
			return nil, err
		}
		arr, ok := value.([]any)
		if !ok {
			return nil, errors.New("plugin subtitle search did not return an array")
		}
		arr = arr[:min(len(arr), 100)]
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
			var candidate subtitle.Candidate
			var stableID string
			if desc, ok := item["desc"].(map[string]any); ok {
				candidate.Name, _ = desc["name"].(string)
				if p.Structured {
					if data, err := json.Marshal(desc); err == nil {
						_ = json.Unmarshal(data, &candidate)
					}
					candidate.HearingImpaired, candidate.HearingImpairedKnown = desc["hearingImpaired"].(bool)
					stableID, _ = desc["id"].(string)
					if len(stableID) > 256 || strings.ContainsRune(stableID, 0) {
						stableID = ""
					}
				}
			}
			if stableID == "" {
				h.next++
				stableID = fmt.Sprintf("legacy:%d", h.next)
			} else {
				stableID = "id:" + stableID
			}
			candidate.ID = stableID
			itemKey := p.ID + "\x00" + stableID
			if _, exists := h.items[itemKey]; !exists {
				h.itemOrder = append(h.itemOrder, itemKey)
			}
			h.items[itemKey] = item
			out = append(out, candidate)
		}
		if excess := len(h.itemOrder) - 512; excess > 0 {
			for _, key := range h.itemOrder[:excess] {
				delete(h.items, key)
			}
			h.itemOrder = append(h.itemOrder[:0], h.itemOrder[excess:]...)
		}
		return out, nil
	}
	adapter.OnDownload = func(ctx context.Context, c subtitle.Candidate) ([]subtitle.DownloadedFile, error) {
		h.mu.Lock()
		item, ok := h.items[p.ID+"\x00"+c.ID]
		h.mu.Unlock()
		if !ok {
			return nil, errors.New("unknown plugin subtitle candidate")
		}
		var paths []string
		var err error
		if p.DownloadContext != nil {
			paths, err = p.DownloadContext(ctx, item)
		} else {
			paths, err = p.Download(item)
		}
		if err != nil {
			return nil, err
		}
		const limit = 32 << 20
		if len(paths) > 256 {
			return nil, errors.New("plugin returned too many subtitle files")
		}
		out := make([]subtitle.DownloadedFile, 0, len(paths))
		total := 0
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
			file, err := dir.Open(relative)
			dir.Close()
			if err != nil {
				return nil, err
			}
			stat, err := file.Stat()
			if err != nil || !stat.Mode().IsRegular() || stat.Size() > int64(limit-total) {
				_ = file.Close()
				return nil, errors.New("invalid or oversized plugin subtitle file")
			}
			data, err := io.ReadAll(io.LimitReader(file, int64(limit-total)+1))
			_ = file.Close()
			if err != nil {
				return nil, err
			}
			total += len(data)
			if total > limit {
				return nil, errors.New("plugin subtitle files exceed size limit")
			}
			out = append(out, subtitle.DownloadedFile{Name: filepath.Base(relative), Data: data})
		}
		return out, nil
	}
	return h.Registry.RegisterPluginProvider(adapter)
}

func subtitlePluginParams(r subtitle.SearchRequest, provider plugin.SubtitleProvider) (map[string]any, error) {
	if !provider.Structured {
		return map[string]any{"path": r.MediaPath, "query": r.Query, "languages": r.Languages}, nil
	}
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	params := map[string]any{}
	if err := json.Unmarshal(data, &params); err != nil {
		return nil, err
	}
	params["requestVersion"] = 2
	if media := localPath(r.MediaPath); media != "" && provider.Fingerprint != "" {
		var fingerprint string
		switch provider.Fingerprint {
		case "opensubtitles":
			fingerprint, _ = subtitle.OpenSubHash(media)
		case "shooter":
			fingerprint, _ = subtitle.ShooterHash(media)
		}
		if fingerprint != "" {
			params["fingerprint"] = map[string]any{"type": provider.Fingerprint, "value": fingerprint}
		}
	}
	return params, nil
}
func (h *SubtitlePluginHost) UnregisterProvider(id string) error {
	if h.Registry == nil {
		return errors.New("subtitle registry unavailable")
	}
	h.Registry.UnregisterPluginProvider("plugin:" + h.PluginID + ":" + id)
	return nil
}
