// Package review provides opt-in Studio workspace detection.
package review

import (
	"maps"
	"path"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
)

type WorkspaceMode string

const (
	ModeCinema WorkspaceMode = "cinema"
	ModeStudio WorkspaceMode = "studio"
)

type AutoDetectInput struct {
	FromStudio                            bool
	Path, Codec, Container, ColorTransfer string
	Tags                                  map[string]string
}

var cameraName = regexp.MustCompile(
	`(?i)^([a-z][0-9]{3}_?c[0-9]{3}(_.*)?|c[0-9]{4}|gopr[0-9]{4}|g[hxp][0-9]{6}|` +
		`(dji|fx3|fx6|fx9|gopr|gh[56]|bmpcc)_.+)\.(mov|mp4|m4v|mts|m2ts|r3d|braw|crm|ari)$`)

// ShouldSuggestStudioMode returns a displayable reason, leaving the actual
// workspace choice to the caller. HDR or a MOV container alone is insufficient.
func ShouldSuggestStudioMode(in AutoDetectInput) (bool, string) {
	if in.FromStudio {
		return true, "Studio"
	}
	codec := strings.ToLower(strings.TrimSpace(in.Codec))
	switch {
	case strings.Contains(codec, "prores") && strings.Contains(codec, "raw"), codec == "aprn", codec == "aprh":
		return true, "ProRes RAW"
	case strings.Contains(codec, "prores"), codec == "apco", codec == "apcs", codec == "apcn", codec == "apch", codec == "ap4h", codec == "ap4x":
		return true, "ProRes"
	case strings.Contains(codec, "dnxhd"), strings.Contains(codec, "dnxhr"), codec == "avdn", codec == "avdh":
		return true, "DNxHD/HR"
	case codec == "exr", codec == "openexr", codec == "dpx":
		return true, "OpenEXR/DPX"
	}
	filename, _, _ := strings.Cut(in.Path, "?")
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	switch strings.ToLower(path.Ext(base)) {
	case ".exr", ".dpx":
		return true, "OpenEXR/DPX"
	case ".mxf":
		return true, "MXF"
	}
	if strings.HasPrefix(strings.ToLower(in.Container), "mxf") {
		return true, "MXF"
	}
	tags := in.Tags
	if in.ColorTransfer != "" {
		tags = make(map[string]string, len(in.Tags)+1)
		maps.Copy(tags, in.Tags)
		tags["color_transfer"] = in.ColorTransfer
	}
	info := color.Probe(tags)
	if info.IsLog {
		if info.DetectedLog != "" {
			return true, string(info.DetectedLog)
		}
		return true, "Log"
	}
	if profile := lut.DetectLog(lut.Clip{Path: base}); profile != "" {
		return true, string(profile)
	}
	if cameraName.MatchString(base) {
		return true, "Camera filename"
	}
	return false, ""
}
