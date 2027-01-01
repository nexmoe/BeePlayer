package app

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Retire legacy pre-scans from the library projection, never by deleting a
// file, favorite, or episode. Old paths remain addressable in the browser and
// reinstalling the older provider restores its index. When in doubt keep the
// entire title, including episodes without their own progress.
func (idx *welcomeLibraryIndex) retiredCatalogItems(providers libraryProviders) map[string]bool {
	if len(idx.allFiles) == 0 {
		return nil
	}
	retired := map[string]bool{}
	for key, schema := range providers {
		m := schema.Migrations
		if m == nil || schema.Catalog == nil || len(m.RetiredScan) == 0 {
			continue
		}
		for _, row := range idx.sourceRows {
			cfg, err := sourceSettings(row)
			if err != nil || cfg.Kind != welcome.SourcePlugin || cfg.PluginID == "" || !slices.Contains(m.RetiredScan, cfg.PluginFields[m.Field]) {
				continue
			}
			prefix := url.PathEscape(cfg.PluginID) + "/"
			if cfg.ProviderKey != "" {
				if key != prefix+url.PathEscape(cfg.ProviderKey) {
					continue
				}
			} else {
				if !strings.HasPrefix(key, prefix) {
					continue
				}
				ambiguous := false
				for other := range providers {
					if other != key && strings.HasPrefix(other, prefix) {
						ambiguous = true
						break
					}
				}
				if ambiguous {
					continue
				}
			}
			retired[row.ID] = true
		}
	}
	if len(retired) == 0 {
		return nil
	}
	keep := map[string]bool{}
	downloads := map[sourcePathKey]bool{}
	for _, d := range idx.downloads {
		downloads[sourcePathKey{d.SourceID, d.RemotePath}] = true
		if d.OriginFileID != "" {
			keep[d.OriginFileID] = true
		}
	}
	for _, file := range idx.allFiles {
		if file.OriginFileID != "" {
			keep[file.OriginFileID] = true
		}
	}
	hidden := map[string]bool{}
	referenced := func(id string) bool { _, ok := idx.progress[id]; return ok || idx.favorites[id] || keep[id] }
	for _, file := range idx.allFiles {
		id := file.ItemID
		if ep := idx.lookupEpisode(file.EpisodeID); ep != nil {
			id = ep.SeriesID
		}
		if id == "" || keep[id] {
			continue
		}
		row := idx.itemByID[id]
		if !retired[file.SourceID] || file.IsLocalCopy || row == nil || row.LocalTitle || row.ScrapeLocked ||
			referenced(file.ID) || referenced(id) || referenced(file.EpisodeID) || downloads[sourcePathKey{file.SourceID, file.Path}] {
			keep[id] = true
			delete(hidden, id)
		} else {
			hidden[id] = true
		}
	}
	for _, group := range idx.movies {
		if group.favorite || slices.ContainsFunc(group.members, func(id string) bool { return !hidden[id] }) {
			delete(hidden, group.item.ID)
		}
	}
	return hidden
}
func (idx *welcomeLibraryIndex) retiredCatalogFile(file *library.MediaFile, hidden map[string]bool) bool {
	if hidden == nil {
		return false
	}
	if ep := idx.lookupEpisode(file.EpisodeID); ep != nil {
		return hidden[ep.SeriesID]
	}
	return hidden[file.ItemID]
}
