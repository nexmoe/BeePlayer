package app

import (
	"cmp"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

type detailIdentity model.WorkIdentity

func detailTitle(title string) string   { return model.NormalizeWorkTitle(title) }
func canonicalDetailID(key string) bool { return model.CanonicalWorkID(key) }

func (a detailIdentity) match(b detailIdentity) (bool, bool) {
	return model.WorkIdentity(a).Match(model.WorkIdentity(b))
}

func parseExternalIDsJSON(raw string) map[string]string {
	if len(raw) < 2 || raw == "{}" || raw == "null" {
		return nil
	}
	if strings.IndexByte(raw, '\\') < 0 {
		if out, ok := parseSimpleStringMapJSON(raw); ok {
			return out
		}
	}
	var ids map[string]string
	_ = json.Unmarshal([]byte(raw), &ids)
	return ids
}

func parseSimpleStringMapJSON(s string) (map[string]string, bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	if i >= len(s) || s[i] != '{' {
		return nil, false
	}
	i++
	var out map[string]string
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == ',') {
			i++
		}
		if i >= len(s) {
			return nil, false
		}
		if s[i] == '}' {
			return out, true
		}
		if s[i] != '"' {
			return nil, false
		}
		i++
		ks := i
		for i < len(s) && s[i] != '"' {
			i++
		}
		if i >= len(s) {
			return nil, false
		}
		key := s[ks:i]
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) || s[i] != ':' {
			return nil, false
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) || s[i] != '"' {
			return nil, false
		}
		i++
		vs := i
		for i < len(s) && s[i] != '"' {
			i++
		}
		if i >= len(s) {
			return nil, false
		}
		val := s[vs:i]
		i++
		if out == nil {
			out = make(map[string]string, 4)
		}
		out[key] = val
	}
}

func itemDetailIdentity(row library.MediaItem) detailIdentity {
	var ids map[string]string
	if row.ExternalIDsJSON != "" && row.ExternalIDsJSON != "{}" {
		ids = parseExternalIDsJSON(row.ExternalIDsJSON)
	}
	return detailIdentity(model.NewWorkIdentity(row.Kind, row.Title, row.OriginalTitle, row.Year, ids))
}

func (idx *welcomeLibraryIndex) decodedItemMeta(row library.MediaItem) library.MediaMetadata {
	if i, ok := idx.itemIndexByID[row.ID]; ok && i < len(idx.itemMeta) && idx.items[i].MetadataJSON == row.MetadataJSON {
		return idx.itemMeta[i]
	}
	return library.DecodeMediaMetadata(row.MetadataJSON)
}

type detailMatchItemEntry struct {
	itemIdx  int
	identity detailIdentity
}

type detailMatchCache struct {
	once            sync.Once
	itemsByKey      map[model.WorkKey][]detailMatchItemEntry
	worksByKey      map[model.WorkKey][]*library.Work
	aliasesByWorkID map[string][]string
	savedByKey      map[model.WorkKey][]string
}

func (idx *welcomeLibraryIndex) ensureDetailMatchCache() *detailMatchCache {
	c := idx.detailMatchCache
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		if len(idx.items) > 0 {
			c.itemsByKey = make(map[model.WorkKey][]detailMatchItemEntry, len(idx.items)*2)
			hasPredecoded := len(idx.itemMeta) == len(idx.items)
			for i := range idx.items {
				row := idx.items[i]
				if row.Kind != "movie" && row.Kind != "series" {
					continue
				}
				var isLive bool
				if hasPredecoded {
					isLive = idx.itemMeta[i].Live
				} else {
					isLive = library.DecodeMediaMetadata(row.MetadataJSON).Live
				}
				if isLive {
					continue
				}
				identity := idx.workIdentity(row.ID, itemDetailIdentity(row))
				entry := detailMatchItemEntry{itemIdx: i, identity: identity}
				for key := range model.WorkIdentity(identity).Keys {
					c.itemsByKey[key] = append(c.itemsByKey[key], entry)
				}
			}
		}
		if len(idx.works) > 0 {
			c.worksByKey = make(map[model.WorkKey][]*library.Work, len(idx.works))
			seenWorks := make(map[*library.Work]struct{}, len(idx.works))
			for _, w := range idx.works {
				if w == nil {
					continue
				}
				if _, ok := seenWorks[w]; ok {
					continue
				}
				seenWorks[w] = struct{}{}
				identity := itemDetailIdentity(w.Item)
				identity.WorkID = w.ID
				for key := range model.WorkIdentity(identity).Keys {
					c.worksByKey[key] = append(c.worksByKey[key], w)
				}
			}
		}
		if len(idx.workIDs) > 0 {
			c.aliasesByWorkID = make(map[string][]string, len(idx.workIDs))
			for alias, workID := range idx.workIDs {
				if workID != "" {
					c.aliasesByWorkID[workID] = append(c.aliasesByWorkID[workID], alias)
				}
			}
		}
		if len(idx.personal.Items) > 0 || len(idx.opened) > 0 {
			c.savedByKey = make(map[model.WorkKey][]string, len(idx.personal.Items)+len(idx.opened))
			indexSaved := func(id string, r library.CatalogRecord) {
				if r.Card.Live {
					return
				}
				identity := idx.workIdentity(id, catalogDetailIdentity(catalogView{record: r}))
				for key := range model.WorkIdentity(identity).Keys {
					c.savedByKey[key] = append(c.savedByKey[key], id)
				}
			}
			for id, r := range idx.personal.Items {
				indexSaved(id, r)
			}
			for id, r := range idx.opened {
				if _, inPersonal := idx.personal.Items[id]; !inPersonal {
					indexSaved(id, r)
				}
			}
		}
	})
	return c
}

func catalogDetailIdentity(v catalogView) detailIdentity {
	c := v.record.Card
	return detailIdentity(model.NewWorkIdentity(c.MediaKind, c.Title, c.OriginalTitle, c.Year, c.ExternalIDs))
}

func cardDetailIdentity(c welcome.MediaCard) detailIdentity {
	identity := detailIdentity(model.NewWorkIdentity(string(c.Kind), c.Title, c.OriginalTitle, c.Year, c.ExternalIDs))
	identity.WorkID = c.WorkID
	return identity
}

type detailMatch struct {
	row  library.MediaItem
	meta library.MediaMetadata
	ids  map[string]string
}

func (idx *welcomeLibraryIndex) itemHasOtherSource(row library.MediaItem, excludeSource string) bool {
	hasFiles := false
	other := func(file library.MediaFile) bool {
		hasFiles = true
		return file.SourceID != excludeSource
	}
	if slices.ContainsFunc(idx.files[row.ID], other) || slices.ContainsFunc(idx.offlineFiles[row.ID], other) {
		return true
	}
	for _, ep := range idx.episodes[row.ID] {
		if slices.ContainsFunc(idx.files[ep.ID], other) || slices.ContainsFunc(idx.offlineFiles[ep.ID], other) {
			return true
		}
	}
	// A metadata-only row can still supply a prior scrape.
	return !hasFiles
}

func (idx *welcomeLibraryIndex) matchingDetailItems(target detailIdentity, currentID, excludeSource string) []detailMatch {
	if target.Kind != "movie" && target.Kind != "series" {
		return nil
	}
	target = idx.workIdentity(currentID, target)
	var direct, title []detailMatch
	if cache := idx.ensureDetailMatchCache(); cache != nil {
		if len(cache.itemsByKey) == 0 {
			return nil
		}
		var candidates []detailMatchItemEntry
		for key := range model.WorkIdentity(target).Keys {
			entries := cache.itemsByKey[key]
			for _, e := range entries {
				if idx.items[e.itemIdx].ID == currentID {
					continue
				}
				dup := false
				for _, prev := range candidates {
					if prev.itemIdx == e.itemIdx {
						dup = true
						break
					}
				}
				if !dup {
					candidates = append(candidates, e)
				}
			}
		}
		if len(candidates) == 0 {
			return nil
		}
		if len(candidates) > 1 {
			slices.SortFunc(candidates, func(a, b detailMatchItemEntry) int {
				return cmp.Compare(a.itemIdx, b.itemIdx)
			})
		}
		for _, cand := range candidates {
			row := idx.items[cand.itemIdx]
			ok, shared := target.match(cand.identity)
			if !ok || excludeSource != "" && !idx.itemHasOtherSource(row, excludeSource) {
				continue
			}
			var meta library.MediaMetadata
			if cand.itemIdx < len(idx.itemMeta) {
				meta = idx.itemMeta[cand.itemIdx]
			} else {
				meta = library.DecodeMediaMetadata(row.MetadataJSON)
			}
			match := detailMatch{row, meta, cand.identity.ExternalIDs}
			if shared {
				direct = append(direct, match)
			} else {
				title = append(title, match)
			}
		}
	} else {
		for i, row := range idx.items {
			if row.ID == currentID || row.Kind != target.Kind {
				continue
			}
			if idx.works[row.ID] == nil && (len(target.ExternalIDs) == 0 || row.ExternalIDsJSON == "") && (target.Year <= 0 || row.Year != target.Year) {
				continue
			}
			candidate := idx.workIdentity(row.ID, itemDetailIdentity(row))
			ok, shared := target.match(candidate)
			if !ok || excludeSource != "" && !idx.itemHasOtherSource(row, excludeSource) {
				continue
			}
			meta := library.MediaMetadata{}
			if i < len(idx.itemMeta) {
				meta = idx.itemMeta[i]
			} else {
				meta = library.DecodeMediaMetadata(row.MetadataJSON)
			}
			if meta.Live {
				continue
			}
			match := detailMatch{row, meta, candidate.ExternalIDs}
			if shared {
				direct = append(direct, match)
			} else {
				title = append(title, match)
			}
		}
	}
	if len(direct) == 0 && len(title) == 0 {
		return nil
	}
	// Prefer ID matches when building a single metadata projection. Reject
	// disagreements between candidates even when the original card had no IDs.
	ids := make(map[string]string, len(target.ExternalIDs))
	maps.Copy(ids, target.ExternalIDs)
	var matches []detailMatch
	for _, match := range append(direct, title...) {
		conflict := false
		for key, id := range match.ids {
			if ids[key] != "" && ids[key] != id {
				conflict = true
				break
			}
		}
		if !conflict {
			matches = append(matches, match)
			maps.Copy(ids, match.ids)
		}
	}
	return matches
}

func (idx *welcomeLibraryIndex) indexedVersion(file library.MediaFile) welcome.MediaVersion {
	src := idx.sources[file.SourceID]
	codec := fileCodecs(file)
	dl, downloaded := idx.completedDownload(file)
	size := file.Size
	if downloaded {
		size = downloadSizeBytes(dl, file)
	}
	return welcome.MediaVersion{
		ID: file.ID, Label: cmp.Or(file.DisplayName, path.Base(file.Path)), Path: file.Path,
		SourceID: file.SourceID, SourceName: cmp.Or(src.Name, src.Kind, file.SourceID), SourceKind: welcome.SourceKind(src.Kind),
		Size: size, Duration: mediaDuration(file.DurationSec), IsLocalCopy: file.IsLocalCopy || downloaded, PlayURL: filePlayURL(file),
		VideoCodec: codec.VideoCodec, AudioCodec: codec.AudioCodec, Resolution: codec.Resolution, HDRFormat: codec.HDRFormat,
	}
}

func (idx *welcomeLibraryIndex) detailFiles(groups [][]library.MediaFile, excludeSource string) []library.MediaFile {
	var files []library.MediaFile
	for _, group := range groups {
		for _, file := range group {
			if file.SourceID == excludeSource && excludeSource != "" {
				continue
			}
			files = append(files, file)
		}
	}
	return files
}

func (idx *welcomeLibraryIndex) detailFileVersions(files []library.MediaFile, movie bool) []welcome.MediaVersion {
	if len(files) == 0 {
		return nil
	}
	base := make([]welcome.MediaVersion, len(files))
	for i, file := range files {
		base[i] = idx.indexedVersion(file)
	}
	if movie {
		return idx.movieVersions(files, base)
	}
	return base
}

func dedupDetailVersions(versions []welcome.MediaVersion) []welcome.MediaVersion {
	ids, urls := map[string]bool{}, map[string]bool{}
	return slices.DeleteFunc(versions, func(v welcome.MediaVersion) bool {
		if v.PlayURL == "" || urls[v.PlayURL] || v.ID != "" && ids[v.ID] {
			return true
		}
		ids[v.ID], urls[v.PlayURL] = true, true
		return false
	})
}

func labelIndexedVersions(versions []welcome.MediaVersion, movie bool) {
	counts := map[string]int{}
	for _, v := range versions {
		counts[v.SourceID]++
	}
	for i := range versions {
		v := &versions[i]
		if !strings.HasPrefix(v.PlayURL, "beeplayer-file:") {
			continue
		}
		quality := strings.TrimSpace(v.Resolution + " " + v.HDRFormat)
		prefix := v.SourceName + " · "
		switch {
		case counts[v.SourceID] > 1:
			if quality != "" && !strings.Contains(strings.ToLower(v.Label), strings.ToLower(quality)) {
				v.Label += " · " + quality
			}
			if !strings.HasPrefix(v.Label, prefix) {
				v.Label = prefix + v.Label
			}
		case movie && quality != "":
			v.Label = prefix + quality
		default:
			v.Label = v.SourceName
		}
	}
}

type detailEpisodeNumber struct{ season, episode int }

func detailSeason(d *welcome.MediaDetail, number int) *welcome.Season {
	for i := range d.Seasons {
		if d.Seasons[i].Number == number {
			return &d.Seasons[i]
		}
	}
	d.Seasons = append(d.Seasons, welcome.Season{Number: number})
	return &d.Seasons[len(d.Seasons)-1]
}

// Store positions, not pointers into episode slices that may grow during a merge.
// A nil index is cheap when the work has no additional sources.
type detailEpisodeIndex map[detailEpisodeNumber]int

func (positions *detailEpisodeIndex) get(d *welcome.MediaDetail, seasonNum, episodeNum int) *welcome.Episode {
	if *positions == nil {
		*positions = make(detailEpisodeIndex)
		for _, s := range d.Seasons {
			for j, ep := range s.Episodes {
				(*positions)[detailEpisodeNumber{s.Number, ep.EpisodeNum}] = j
			}
		}
	}
	s := detailSeason(d, seasonNum)
	key := detailEpisodeNumber{seasonNum, episodeNum}
	if j, ok := (*positions)[key]; ok {
		return &s.Episodes[j]
	}
	(*positions)[key] = len(s.Episodes)
	s.Episodes = append(s.Episodes, welcome.Episode{SeasonNum: seasonNum, EpisodeNum: episodeNum})
	return &s.Episodes[len(s.Episodes)-1]
}

func sortDetailSeasons(d *welcome.MediaDetail) {
	slices.SortStableFunc(d.Seasons, func(a, b welcome.Season) int { return cmp.Compare(a.Number, b.Number) })
	d.EpisodeCount = 0
	for i := range d.Seasons {
		s := &d.Seasons[i]
		if !sortBroadcasts(s.Episodes, detailBroadcast) {
			slices.SortStableFunc(s.Episodes, func(a, b welcome.Episode) int { return cmp.Compare(a.EpisodeNum, b.EpisodeNum) })
		}
		d.EpisodeCount += len(s.Episodes)
	}
}

func (idx *welcomeLibraryIndex) addIndexedDetailVersions(d *welcome.MediaDetail, items []detailMatch, ownMovieFiles []library.MediaFile, excludeSource string) {
	if d.Kind == welcome.MediaMovie {
		// Expand indexed plugin routes per item/group before combining them
		// with physical files from other providers.
		versions := idx.detailFileVersions(ownMovieFiles, true)
		for _, match := range items {
			files := idx.detailFiles([][]library.MediaFile{idx.files[match.row.ID], idx.offlineFiles[match.row.ID]}, excludeSource)
			versions = append(versions, idx.detailFileVersions(files, true)...)
		}
		versions = dedupDetailVersions(append(versions, d.Versions...))
		if excludeSource != "" || len(items) > 0 {
			labelIndexedVersions(versions, true)
		}
		d.Versions = versions
		if d.PlayURL == "" && len(versions) > 0 {
			d.PlayURL = versions[0].PlayURL
		}
		return
	}
	if d.Kind != welcome.MediaSeries {
		return
	}
	var positions detailEpisodeIndex
	for _, match := range items {
		for _, row := range idx.episodes[match.row.ID] {
			if row.EpisodeNum <= 0 {
				continue
			}
			files := idx.detailFiles([][]library.MediaFile{idx.files[row.ID], idx.offlineFiles[row.ID]}, excludeSource)
			if len(files) == 0 {
				continue
			}
			ep := positions.get(d, row.SeasonNum, row.EpisodeNum)
			if ep.ID == "" {
				ep.ID, ep.Title = row.ID, row.Title
			}
			// Online choices follow all indexed choices in the dropdown.
			ep.Versions = append(ep.Versions, idx.detailFileVersions(files, false)...)
		}
	}
	d.EpisodeCount = 0
	d.UnwatchedCount = 0
	for i := range d.Seasons {
		s := &d.Seasons[i]
		for j := range s.Episodes {
			ep := &s.Episodes[j]
			if excludeSource != "" {
				slices.SortStableFunc(ep.Versions, func(a, b welcome.MediaVersion) int {
					if aIndexed, bIndexed := strings.HasPrefix(a.PlayURL, "beeplayer-file:"), strings.HasPrefix(b.PlayURL, "beeplayer-file:"); aIndexed != bIndexed {
						if aIndexed {
							return -1
						}
						return 1
					}
					return 0
				})
			}
			ep.Versions = dedupDetailVersions(ep.Versions)
			labelIndexedVersions(ep.Versions, false)
			if ep.PlayURL == "" && len(ep.Versions) > 0 {
				v := ep.Versions[0]
				ep.PlayURL, ep.RemotePath, ep.FileSize = v.PlayURL, v.Path, v.Size
				ep.SourceID, ep.SourceName, ep.SourceKind = v.SourceID, v.SourceName, v.SourceKind
				ep.Runtime = cmp.Or(ep.Runtime, v.Duration)
				p := mergeWatchProgress(idx.progress[ep.ID], idx.progress[v.ID])
				ep.Progress, ep.Watched, ep.LastPlayedAt = mediaDuration(p.PositionSec), p.Watched, p.LastPlayedAt
			}
			for _, v := range ep.Versions {
				ep.IsOffline = ep.IsOffline || v.IsLocalCopy
			}
			if !ep.Watched {
				d.UnwatchedCount++
			}
		}
		d.EpisodeCount += len(s.Episodes)
	}
	if positions != nil {
		sortDetailSeasons(d)
	}
}

func (idx *welcomeLibraryIndex) indexOfflineFile(file library.MediaFile) {
	key := cmp.Or(file.EpisodeID, file.ItemID)
	if key != "" {
		if idx.offlineFiles == nil {
			idx.offlineFiles = make(map[string][]library.MediaFile)
		}
		idx.offlineFiles[key] = append(idx.offlineFiles[key], file)
	}
}
