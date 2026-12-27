package color

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/review/lut"
)

type ColorInfo struct {
	Primaries, Transfer, Matrix string
	Range                       RangeOverride
	BitDepth                    int
	ChromaSubsampling           string
	IsHDR, IsLog                bool
	DetectedLog                 lut.LogProfile
}

// FFmpeg enum values are field-specific (e.g. 9 is BT.2020 primaries
// but log100 transfer). Keep text labels for unrecognized named values.
var (
	primariesCodes = map[string]string{"1": "bt709", "2": "", "9": "bt2020", "11": "smpte431", "12": "smpte432"}
	transferCodes  = map[string]string{"1": "bt709", "2": "", "8": "linear", "9": "log100", "10": "log316", "13": "srgb", "16": "pq", "18": "hlg"}
	matrixCodes    = map[string]string{"0": "rgb", "1": "bt709", "2": "", "9": "bt2020nc", "10": "bt2020c"}
)

func decodeTag(raw string, codes map[string]string) string {
	if value, ok := codes[raw]; ok {
		return value
	}
	return raw
}

// Probe accepts ffprobe fields, mpv video-params properties and camera tags.
// The reported transfer and the inferred camera curve remain independent.
func Probe(tags map[string]string) ColorInfo {
	values := make(map[string]string, len(tags))
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		k := strings.TrimPrefix(strings.ToLower(key), "video-params/")
		v := strings.ToLower(strings.TrimSpace(tags[key]))
		switch v {
		case "", "unknown", "unspecified", "auto", "n/a":
			continue
		}
		if values[k] == "" {
			values[k] = v
		}
	}
	get := func(keys ...string) string {
		for _, key := range keys {
			if values[key] != "" {
				return values[key]
			}
		}
		return ""
	}
	trc := decodeTag(get("color_transfer", "color_trc", "gamma", "transfer", "trc"), transferCodes)
	info := ColorInfo{
		Primaries:   normalize(decodeTag(get("color_primaries", "primaries"), primariesCodes)),
		Transfer:    normalize(trc),
		Matrix:      normalize(decodeTag(get("color_space", "colorspace", "colormatrix", "matrix"), matrixCodes)),
		Range:       RangeAuto,
		DetectedLog: lut.DetectLog(lut.Clip{Transfer: trc, Tags: tags}),
	}
	switch get("color_range", "colorlevels", "range") {
	case "pc", "jpeg", "full", "2":
		info.Range = RangeFull
	case "tv", "mpeg", "limited", "1":
		info.Range = RangeLimited
	}
	info.IsHDR = info.Transfer == "PQ" || info.Transfer == "HLG"
	info.IsLog = info.DetectedLog != "" || strings.Contains(trc, "log")
	info.BitDepth, info.ChromaSubsampling = pixelFormat(get("pix_fmt", "pixelformat", "pixel_format"))
	for _, key := range []string{"bits_per_raw_sample", "bit_depth", "bit-depth", "bits_per_component", "plane-depth"} {
		if n, err := strconv.Atoi(values[key]); err == nil && n > 0 && n <= 64 {
			info.BitDepth = n
			break
		}
	}
	if sub := get("chroma_subsampling", "chroma-subsampling"); sub != "" {
		info.ChromaSubsampling = chroma(strings.ReplaceAll(sub, ":", ""))
	}
	return info
}

func normalize(s string) string {
	switch s {
	case "bt709", "bt.709", "rec709", "rec.709":
		return "BT.709"
	case "bt2020", "bt.2020", "rec2020", "rec.2020":
		return "BT.2020"
	case "bt2020nc", "bt.2020-ncl":
		return "BT.2020 NCL"
	case "bt2020c", "bt.2020-cl":
		return "BT.2020 CL"
	case "smpte432", "display-p3":
		return "Display P3"
	case "smpte431", "dci-p3":
		return "DCI-P3"
	case "smpte2084", "smpte-st-2084", "st2084", "pq":
		return "PQ"
	case "arib-std-b67", "hlg":
		return "HLG"
	case "c-log", "clog", "canon log":
		return "C-Log"
	case "logc", "log-c":
		return "LogC"
	case "log", "log100":
		return "Log100"
	case "log316", "log_sqrt":
		return "Log316"
	case "iec61966-2-1", "srgb":
		return "sRGB"
	case "rgb", "gbr":
		return "RGB"
	}
	if p := lut.DetectLog(lut.Clip{Transfer: s}); p != "" {
		return string(p)
	}
	return s
}

var planar = regexp.MustCompile(`^(?:yuv[aj]?(420|422|444|440|411|410)|gbra?)p(?:f)?([0-9]+)?(?:le|be)?$`)
var semiPlanar = regexp.MustCompile(`^p([024])(10|12|16)(?:le|be)?$`)

func chroma(s string) string {
	switch s {
	case "420", "422", "444", "440", "411", "410", "400":
		return s[:1] + ":" + s[1:2] + ":" + s[2:]
	}
	return ""
}

func pixelFormat(format string) (int, string) {
	if m := planar.FindStringSubmatch(format); m != nil {
		depth := 8
		if m[2] != "" {
			depth, _ = strconv.Atoi(m[2])
			if depth < 1 || depth > 64 {
				depth = 0
			}
		}
		if m[1] == "" {
			m[1] = "444"
		}
		return depth, chroma(m[1])
	}
	if m := semiPlanar.FindStringSubmatch(format); m != nil {
		depth, _ := strconv.Atoi(m[2])
		sub := map[string]string{"0": "420", "2": "422", "4": "444"}
		return depth, chroma(sub[m[1]])
	}
	switch format {
	case "nv12", "nv21":
		return 8, "4:2:0"
	case "yuyv422", "uyvy422", "nv16":
		return 8, "4:2:2"
	case "rgb24", "bgr24", "rgba", "bgra":
		return 8, "4:4:4"
	case "rgb48le", "rgb48be", "rgba64le", "rgba64be":
		return 16, "4:4:4"
	}
	return 0, ""
}

// SummaryBadge omits unknown fields instead of guessing a default.
func (c ColorInfo) SummaryBadge() string {
	var parts []string
	format := c.ChromaSubsampling
	if c.BitDepth > 0 {
		format = strings.TrimSpace(fmt.Sprintf("%d-bit %s", c.BitDepth, format))
	}
	transfer := c.Transfer
	if c.DetectedLog != "" {
		transfer = string(c.DetectedLog)
	}
	for _, s := range []string{format, c.Primaries, transfer} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	switch c.Range {
	case RangeFull:
		parts = append(parts, "Full")
	case RangeLimited:
		parts = append(parts, "Limited")
	}
	return strings.Join(parts, " · ")
}
