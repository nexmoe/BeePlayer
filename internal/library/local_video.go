package library

import (
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const shortPersonalVideoLimitSec = 20 * 60 // 20 minutes

var (
	// Full calendar dates and timestamps in filenames identify screen recordings,
	// camera dumps, messenger exports, and meeting captures rather than movies.
	personalDateYMD     = regexp.MustCompile(`(?:^|[^0-9])(?:19|20|21)\d{2}[-._](?:0[1-9]|1[0-2])[-._](?:0[1-9]|[12]\d|3[01])(?:$|[^0-9])`)
	personalDateMDY     = regexp.MustCompile(`(?:^|[^0-9])(?:0[1-9]|1[0-2])[-._](?:0[1-9]|[12]\d|3[01])[-._](?:19|20|21)\d{2}(?:$|[^0-9])`)
	personalDateCompact = regexp.MustCompile(`(?:^|[^0-9])(?:19|20|21)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])[-._ ]?(?:[01]\d|2[0-3])[0-5]\d[0-5]\d(?:$|[^0-9])`)

	personalRecordingPrefix = regexp.MustCompile(`(?i)^(?:screen[ ._-]?recording|rpreplay|cleanshot|录屏|屏幕录制|截屏|weixin[ ._-]?video|wechat[ ._-]|wx_camera_|mmexport\d+)`)
	personalCameraPrefix    = regexp.MustCompile(`(?i)^(?:(?:img|mov|vid|mvi|dscn?|pxl|cimg|gopr|dji|rec)[_-]?\d{3,}|(?:gx|gh)\d{6}(?:$|[^0-9]))`)
	personalClipPrefix      = regexp.MustCompile(`(?i)^(?:clip[ ._-]+\d+[ ._-]|export[-_]\d{6,}|render[-_]\d{4,}|trimmed[-_])`)

	// Strong cinema/scene release tokens distinguish real feature films from
	// generic local captures even when metadata scrapers have no match yet.
	cinemaReleaseTag = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(?:bluray|blu[ ._-]*ray|bdrip|brrip|web[ ._-]*dl|webrip|remux|hdr10\+?|dolby[ ._-]*vision|x26[45]|h\.?26[45]|hevc|dvdrip|hdtv|uhd|10bit|truehd|atmos|dts[ ._-]*hd)(?:$|[ ._\])\-])`)
)

func isPersonalVideoFilename(name string) bool {
	stem := mediaStem(name)
	if stem == "" {
		return false
	}
	return personalDateYMD.MatchString(stem) ||
		personalDateMDY.MatchString(stem) ||
		personalDateCompact.MatchString(stem) ||
		personalRecordingPrefix.MatchString(stem) ||
		personalCameraPrefix.MatchString(stem) ||
		personalClipPrefix.MatchString(stem)
}

func isCinemaReleaseName(name string) bool {
	return cinemaReleaseTag.MatchString(mediaStem(name))
}

func isShortUntaggedVideo(name string, parsed ParsedFilename, durationSec float64) bool {
	if durationSec <= 0 || durationSec >= shortPersonalVideoLimitSec {
		return false
	}
	if parsed.Year > 0 || parsed.TMDBID != "" {
		return false
	}
	return !releaseSuffix.MatchString(mediaStem(name))
}

func isPersonalProbedVideo(name string, parsed ParsedFilename, probed ProbedMedia) bool {
	// Require actual probed video dimensions so audio-only fixtures or failed
	// probes do not trigger geometry or short-clip heuristics.
	if probed.Width <= 0 || probed.Height <= 0 {
		return false
	}
	if probed.Height > probed.Width {
		return true
	}
	return isShortUntaggedVideo(name, parsed, probed.DurationSec)
}

func isStorageSourceKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "plugin", "plex", "jellyfin", "emby", "fnos":
		return false
	default:
		return true
	}
}

func isUnenrichedMovieRow(item MediaItem) bool {
	if item.Kind != "movie" || item.ScrapeLocked || item.Overview != "" || item.Rating != 0 {
		return false
	}
	if len(decodeExternalIDs(item.ExternalIDsJSON)) > 0 {
		return false
	}
	if item.PosterKey != "" && !strings.HasPrefix(item.PosterKey, "frame:") && !strings.HasPrefix(item.PosterKey, "embedded:") {
		return false
	}
	meta := DecodeMediaMetadata(item.MetadataJSON)
	if meta.PluginLibrary != nil || meta.ScrapeDisabled || meta.Live || meta.LocalLogoKey != "" || meta.LogoURL != "" {
		return false
	}
	return len(meta.Genres) == 0 && len(meta.Countries) == 0 && len(meta.Directors) == 0 &&
		len(meta.Cast) == 0 && len(meta.CastMembers) == 0 && len(meta.Ratings) == 0 &&
		meta.Tagline == "" && meta.Status == ""
}

func personalVideoTitleFromPath(filePath string) string {
	base := path.Base(strings.ReplaceAll(filePath, "\\", "/"))
	return firstText(mediaStem(base), base)
}

type movieFileSource struct {
	file       MediaFile
	sourceKind string
}

func listMovieSourceFilesTx(tx *sqlite.Tx, itemID string) ([]movieFileSource, error) {
	rows, err := tx.Query(
		"SELECT f."+strings.Join(files.selectCols, ",f.")+",s.kind FROM media_files f JOIN sources s ON s.id=f.source_id WHERE f.item_id=? AND f.is_local_copy=0 ORDER BY f.id",
		itemID,
	)
	if err != nil {
		return nil, err
	}
	kindCol := len(files.selectCols)
	out := make([]movieFileSource, 0, len(rows.Values))
	for _, row := range rows.Values {
		out = append(out, movieFileSource{
			file:       files.decode(row[:kindCol]),
			sourceKind: readText(row[kindCol]),
		})
	}
	return out, nil
}

func clearWorkAliasTx(tx *sqlite.Tx, alias string) error {
	if _, err := tx.Execute(`DELETE FROM works WHERE id IN (SELECT work_id FROM work_aliases WHERE alias=?)
		AND manual=0 AND NOT EXISTS(SELECT 1 FROM work_aliases a WHERE a.work_id=works.id AND a.alias<>?)`, alias, alias); err != nil {
		return err
	}
	if _, err := tx.Execute("DELETE FROM work_aliases WHERE alias=?", alias); err != nil {
		return err
	}
	_, err := tx.Execute("DELETE FROM work_pending WHERE kind='index' AND alias=?", alias)
	return err
}

func demoteMovieFilesToVideoTx(tx *sqlite.Tx, item MediaItem, totalFiles int, toDemote []movieFileSource, resetScanAssets bool) (CatalogMask, error) {
	if len(toDemote) == 0 {
		return 0, nil
	}
	now := time.Now()
	if totalFiles == 1 && len(toDemote) == 1 {
		f := toDemote[0]
		item.Kind = "video"
		if !item.LocalTitle || strings.TrimSpace(item.Title) == "" {
			item.Title = personalVideoTitleFromPath(f.file.Path)
		}
		item.SortTitle = item.Title
		item.Year = 0
		if item.PosterKey == "" && f.sourceKind == string(vfs.SourceLocal) {
			item.PosterKey = mediaArtworkReference("frame", f.file.SourceID, vfs.Entry{Path: f.file.Path, ModTime: f.file.ModTime, Size: f.file.Size})
		}
		item.BackdropKey = firstText(item.BackdropKey, item.PosterKey)
		item.scrapePending = false
		item.UpdatedAt = now
		if _, err := tx.Execute(items.upsert(), items.values(item)...); err != nil {
			return 0, err
		}
		if resetScanAssets {
			if _, err := tx.Execute("UPDATE media_files SET scan_assets='' WHERE id=?", f.file.ID); err != nil {
				return 0, err
			}
		}
		if err := clearWorkAliasTx(tx, item.ID); err != nil {
			return 0, err
		}
		return CatalogItems | CatalogWorks, nil
	}

	for _, f := range toDemote {
		newID := libraryID("video", f.file.SourceID, f.file.Path)
		title := personalVideoTitleFromPath(f.file.Path)
		videoItem := MediaItem{
			ID:              newID,
			Kind:            "video",
			Title:           title,
			SortTitle:       title,
			ExternalIDsJSON: "{}",
			AddedAt:         item.AddedAt,
			UpdatedAt:       now,
		}
		if videoItem.AddedAt.IsZero() {
			videoItem.AddedAt = now
		}
		if f.sourceKind == string(vfs.SourceLocal) {
			poster := mediaArtworkReference("frame", f.file.SourceID, vfs.Entry{Path: f.file.Path, ModTime: f.file.ModTime, Size: f.file.Size})
			videoItem.PosterKey, videoItem.BackdropKey = poster, poster
		}
		if _, err := tx.Execute(items.upsert(), items.values(videoItem)...); err != nil {
			return 0, err
		}
		if resetScanAssets {
			if _, err := tx.Execute("UPDATE media_files SET item_id=?,scan_assets='' WHERE id=?", newID, f.file.ID); err != nil {
				return 0, err
			}
		} else {
			if _, err := tx.Execute("UPDATE media_files SET item_id=? WHERE id=?", newID, f.file.ID); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Execute("UPDATE media_files SET item_id=? WHERE origin_file_id=?", newID, f.file.ID); err != nil {
			return 0, err
		}
	}
	if len(toDemote) == totalFiles {
		if err := clearWorkAliasTx(tx, item.ID); err != nil {
			return 0, err
		}
		if _, err := tx.Execute(`DELETE FROM media_items WHERE id=? AND
			NOT EXISTS (SELECT 1 FROM media_files WHERE item_id=media_items.id) AND
			NOT EXISTS (SELECT 1 FROM episodes WHERE series_id=media_items.id)`, item.ID); err != nil {
			return 0, err
		}
	}
	return CatalogItems | CatalogFiles | CatalogWorks, nil
}
