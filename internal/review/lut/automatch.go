package lut

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

type LogProfile string

const (
	SLog3       LogProfile = "S-Log3"
	SLog2       LogProfile = "S-Log2"
	CLog2       LogProfile = "C-Log2"
	CLog3       LogProfile = "C-Log3"
	VLog        LogProfile = "V-Log"
	FLog        LogProfile = "F-Log"
	FLog2       LogProfile = "F-Log2"
	NLog        LogProfile = "N-Log"
	DLog        LogProfile = "D-Log"
	DLogM       LogProfile = "D-Log M"
	AppleLog    LogProfile = "Apple Log"
	ARRI_LogC3  LogProfile = "ARRI LogC3"
	ARRI_LogC4  LogProfile = "ARRI LogC4"
	RED_Log3G10 LogProfile = "RED Log3G10"
)

// Clip contains raw probe fields. Tags may include XML sidecar text.
type Clip struct {
	Path, Camera, Transfer string
	Tags                   map[string]string
}

var profiles = []struct {
	profile LogProfile
	re      *regexp.Regexp
}{
	{SLog3, profilePattern("(sony~)?s~log~3")},
	{SLog2, profilePattern("(sony~)?s~log~2")},
	{CLog2, profilePattern("(canon~c?|c)~log~2")},
	{CLog3, profilePattern("(canon~c?|c)~log~3")},
	{VLog, profilePattern("(panasonic~)?v~log(~l)?")},
	{FLog2, profilePattern("(fuji(film)?~)?f~log~2")},
	{FLog, profilePattern("(fuji(film)?~)?f~log")},
	{NLog, profilePattern("(nikon~)?n~log")},
	{DLogM, profilePattern("(dji~)?d~log~m")},
	{DLog, profilePattern("(dji~)?d~log")},
	{AppleLog, profilePattern("apple~log")},
	{ARRI_LogC3, profilePattern("(arri~)?log~c~3")},
	{ARRI_LogC4, profilePattern("(arri~)?log~c~4")},
	{RED_Log3G10, profilePattern("(red~)?log~3g10")},
}

func profilePattern(pattern string) *regexp.Regexp {
	// Permit separators between the parts of a curve but avoid matches
	// inside arbitrary words such as "catalog" or "vlogger".
	pattern = strings.ReplaceAll(pattern, "~", "[-_ .]*")
	return regexp.MustCompile("(?i)(^|[^a-z0-9])" + pattern + "($|[^a-z0-9]|to|2rec|sgamut|cinegamut)")
}

func identify(s string) LogProfile {
	if !strings.Contains(strings.ToLower(s), "log") {
		return ""
	}
	for _, p := range profiles {
		if p.re.MatchString(s) {
			return p.profile
		}
	}
	return ""
}

// DetectLog favors explicit transfer and vendor metadata over path hints.
// A camera name alone cannot distinguish e.g. D-Log from D-Log M.
func DetectLog(c Clip) LogProfile {
	if p := identify(c.Transfer); p != "" {
		return p
	}
	keys := slices.Sorted(maps.Keys(c.Tags))
	for _, explicit := range []bool{true, false} {
		for _, k := range keys {
			key := strings.ToLower(k)
			isColor := strings.Contains(key, "transfer") || strings.Contains(key, "gamma") || strings.Contains(key, "colorimetry") || strings.HasSuffix(key, ".log")
			if isColor != explicit {
				continue
			}
			if p := identify(c.Tags[k]); p != "" {
				return p
			}
		}
	}
	if p := identify(c.Camera); p != "" {
		return p
	}
	return identify(c.Path)
}

// Rule criteria are ANDed. An empty LUTPath explicitly disables matching.
type Rule struct {
	Camera, PathContains string
	Profile              LogProfile
	LUTPath              string
}

type Matcher struct {
	Rules    []Rule
	Defaults map[LogProfile]string
}

// Match returns the first matching user rule, a configured binding, or the
// first suitable technical LUT in library order (favorites first).
func (m Matcher) Match(c Clip, entries []Entry) string {
	p := DetectLog(c)
	var cameras []string
	if c.Camera != "" {
		cameras = append(cameras, c.Camera)
	}
	for _, key := range slices.Sorted(maps.Keys(c.Tags)) {
		switch strings.ToLower(key) {
		case "make", "model", "camera", "com.apple.quicktime.make", "com.apple.quicktime.model":
			cameras = append(cameras, c.Tags[key])
		}
	}
	camera := strings.ToLower(strings.Join(cameras, " "))
	filename := strings.ToLower(c.Path)
	for _, rule := range m.Rules {
		if (rule.Profile == "" || rule.Profile == p) &&
			strings.Contains(camera, strings.ToLower(rule.Camera)) &&
			strings.Contains(filename, strings.ToLower(rule.PathContains)) {
			return rule.LUTPath
		}
	}
	if p == "" {
		return ""
	}
	if path, ok := m.Defaults[p]; ok {
		return path
	}
	for _, entry := range entries {
		file := strings.ToLower(strings.ReplaceAll(entry.Path, "\\", "/"))
		if strings.Contains("/"+file, "/creative/") {
			continue
		}
		name := path.Base(file)
		if identify(name) != p {
			continue
		}
		// Only auto-apply transforms toward a display space.
		if out := strings.LastIndex(name, "709"); out > strings.Index(name, "log") {
			return entry.Path
		}
	}
	return ""
}
