package timecode

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// Source distinguishes a genuine midnight timecode from the elapsed fallback.
type Source struct {
	Timecode    Timecode
	HasTimecode bool
	ReelName    string
}

var tagSeparators = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")

// Extract searches container and stream tags, including tmcd tracks, in
// caller order. Within one set prefer explicit timecode, then MXF material,
// then source tags. A missing reel falls back to the filename stem.
func Extract(r Rate, filename string, container map[string]string, streams ...map[string]string) Source {
	src := Source{Timecode: Timecode{Rate: r}}
	sets := append([]map[string]string{container}, streams...)
	for i, tags := range sets {
		values := make(map[string]string, len(tags))
		for _, key := range slices.Sorted(maps.Keys(tags)) {
			k := tagSeparators.Replace(strings.ToLower(strings.TrimSpace(key)))
			if values[k] == "" {
				values[k] = strings.TrimSpace(tags[key])
			}
		}
		sets[i] = values
	}
	// Explicit reel tags beat generic MXF package names even on later streams.
	for _, keys := range [][]string{
		{"reelname", "comapplequicktimereel", "reel", "tapename"},
		{"sourcepackagename", "mxfsourcepackagename", "materialpackagename", "mxfmaterialpackagename"},
	} {
		for _, tags := range sets {
			for _, key := range keys {
				if src.ReelName == "" {
					src.ReelName = tags[key]
				}
			}
		}
	}
	if src.ReelName == "" && filename != "" {
		base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
		src.ReelName = strings.TrimSuffix(base, path.Ext(base))
	}
	for _, tags := range sets {
		for _, key := range []string{
			"timecode", "tmcd", "starttimecode", "comapplequicktimetimecode",
			"materialpackagetimecode", "materialtimecode", "mxfmaterialpackagetimecode", "mxfmaterialtimecode",
			"sourcepackagetimecode", "sourcetimecode", "mxfsourcepackagetimecode", "mxfsourcetimecode",
		} {
			if tags[key] == "" {
				continue
			}
			if tc, err := Parse(tags[key], r); err == nil {
				src.Timecode, src.HasTimecode = tc, true
				return src
			}
		}
	}
	return src
}
