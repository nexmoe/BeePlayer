package app

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Decode the portable catalog handle once per changed download snapshot.
// A download never creates a favorite, play record or indexed episode.
func (idx *welcomeLibraryIndex) indexDownloads(rows []library.Download) {
	idx.downloads = rows
	idx.activeDownloads = 0
	if len(rows) > 0 {
		idx.completedByFile = make(map[string]library.Download, len(rows))
		idx.completedBySourcePath = make(map[sourcePathKey]library.Download, len(rows))
		idx.activeByFile = make(map[string]bool)
		idx.activeBySourcePath = make(map[sourcePathKey]bool)
	} else {
		idx.completedByFile, idx.completedBySourcePath = nil, nil
		idx.activeByFile, idx.activeBySourcePath = nil, nil
	}
	idx.catalogDownloads = nil
	idx.downloadRoutes = nil
	for i := range idx.downloads {
		dl := &idx.downloads[i]
		if dl.ParentID != "" {
			continue
		}
		sp := sourcePathKey{sourceID: dl.SourceID, remotePath: dl.RemotePath}
		switch dl.State {
		case download.StateCompleted:
			if dl.OriginFileID != "" {
				if _, exists := idx.completedByFile[dl.OriginFileID]; !exists {
					idx.completedByFile[dl.OriginFileID] = *dl
				}
			}
			if dl.SourceID != "" && dl.RemotePath != "" {
				if _, exists := idx.completedBySourcePath[sp]; !exists {
					idx.completedBySourcePath[sp] = *dl
				}
			}
		case download.StateRunning, download.StateQueued:
			idx.activeDownloads++
			if dl.OriginFileID != "" {
				idx.activeByFile[dl.OriginFileID] = true
			}
			if dl.SourceID != "" && dl.RemotePath != "" {
				idx.activeBySourcePath[sp] = true
			}
		}
		if dl.Route != "" {
			if idx.downloadRoutes == nil {
				idx.downloadRoutes = make(map[downloadRouteKey]downloadRouteState)
			}
			key := downloadRouteKey{dl.SourceID, dl.RemotePath, dl.Route}
			state := idx.downloadRoutes[key]
			switch dl.State {
			case download.StateCompleted:
				state.task = dl.ID
			case download.StateQueued, download.StateRunning:
				state.active = true
			}
			idx.downloadRoutes[key] = state
		}
		if dl.CatalogJSON == "" {
			continue
		}
		play, ok := dl.CatalogPlayback()
		if !ok {
			continue
		}
		id := library.CatalogItemID(dl.SourceID, play.Record.Card.ID)
		if idx.catalogDownloads == nil {
			idx.catalogDownloads = make(map[string][]*library.Download)
		}
		idx.catalogDownloads[id] = append(idx.catalogDownloads[id], dl)
	}
}

func (idx *welcomeLibraryIndex) catalogOfflineCard(c *welcome.MediaCard) {
	c.OfflineCount, c.OfflineBytes = 0, 0
	c.IsOffline, c.IsDownloading = false, false
	var seen map[string]bool
	for _, dl := range idx.catalogDownloads[c.ID] {
		switch dl.State {
		case download.StateCompleted:
			c.IsOffline = true
			c.OfflineBytes += dl.TotalBytes
			if seen == nil {
				seen = map[string]bool{}
			}
			seen[dl.RemotePath] = true
		case download.StateRunning, download.StateQueued:
			c.IsDownloading = true
		}
	}
	c.OfflineCount = len(seen)
}

func (idx *welcomeLibraryIndex) catalogOfflineDetail(d *welcome.MediaDetail) {
	idx.catalogOfflineCard(&d.MediaCard)
	d.IsOffline, d.IsDownloading, d.OfflineTaskID = d.MediaCard.IsOffline, d.MediaCard.IsDownloading, ""
	idx.applyDetailDownloads(d)
}

type downloadRouteKey struct{ source, path, route string }
type downloadRouteState struct {
	task   string
	active bool
}

// Automatic playback accepts any verified copy of the same file. Explicit
// routes only match downloads made with exactly that selection.
func (idx *welcomeLibraryIndex) versionDownloads(versions []welcome.MediaVersion) []welcome.MediaVersion {
	cloned := false
	for i, v := range versions {
		path := sourcePathKey{v.SourceID, v.Path}
		state := downloadRouteState{idx.completedBySourcePath[path].ID, idx.activeBySourcePath[path]}
		if (state.task != "" || state.active) && strings.Contains(v.PlayURL, "?") {
			if u, err := url.Parse(v.PlayURL); err == nil {
				q := u.Query()
				if route := firstNonempty(q.Get("route"), q.Get("playbackSource")); route != "" {
					state = idx.downloadRoutes[downloadRouteKey{v.SourceID, v.Path, route}]
				}
			}
		}
		if v.OfflineTaskID == state.task && v.IsDownloading == state.active {
			continue
		}
		// Retained page snapshots may still be on screen in another window.
		if !cloned {
			versions = slices.Clone(versions)
			cloned = true
		}
		v.IsLocalCopy = state.task != "" || v.IsLocalCopy && v.OfflineTaskID == ""
		v.OfflineTaskID, v.IsDownloading = state.task, state.active
		versions[i] = v
	}
	return versions
}

func (idx *welcomeLibraryIndex) applyDetailDownloads(d *welcome.MediaDetail) {
	if d.Kind != welcome.MediaSeries {
		d.Versions = idx.versionDownloads(d.Versions)
		if dl, ok := idx.completedBySourcePath[sourcePathKey{d.SourceID, d.RemotePath}]; ok {
			d.OfflineTaskID = dl.ID
		}
		for _, v := range d.Versions {
			d.IsOffline = d.IsOffline || v.IsLocalCopy
			d.IsDownloading = d.IsDownloading || v.IsDownloading
		}
	} else {
		offline := 0
		for _, s := range d.Seasons {
			for i := range s.Episodes {
				ep := &s.Episodes[i]
				f := library.MediaFile{ID: ep.ID, SourceID: ep.SourceID, Path: ep.RemotePath}
				_, ep.IsOffline = idx.completedDownload(f)
				ep.IsDownloading = idx.isDownloading(f)
				ep.Versions = idx.versionDownloads(ep.Versions)
				for _, v := range ep.Versions {
					ep.IsOffline = ep.IsOffline || v.IsLocalCopy
					ep.IsDownloading = ep.IsDownloading || v.IsDownloading
				}
				if ep.IsOffline {
					offline++
				}
				d.IsDownloading = d.IsDownloading || ep.IsDownloading
			}
		}
		d.OfflineCount = max(offline, d.OfflineCount)
		d.IsOffline = d.IsOffline || offline > 0
	}
	d.MediaCard.IsOffline, d.MediaCard.IsDownloading = d.IsOffline, d.IsDownloading
}
