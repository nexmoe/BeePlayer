// Package export writes review selections and annotations as NLE interchange files.
package export

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/review/store"
)

// ExportBundle lists clips in timeline order. The timeline starts at zero
// unless StartTimecode is supplied. A zero numerator and denominator use 24 fps.
type ExportBundle struct {
	Title         string       `json:"title"`
	FPSNum        int64        `json:"fps_num"`
	FPSDen        int64        `json:"fps_den"`
	DropFrame     bool         `json:"drop_frame"`
	StartTimecode string       `json:"start_timecode,omitempty"`
	PathRemap     []PathRemap  `json:"path_remap,omitempty"`
	Clips         []ClipBundle `json:"clips"`
}

// PathRemap maps a path subtree to a local mount. An empty SourceID matches all
// sources. The longest matching prefix wins, with source-specific ties first.
type PathRemap struct {
	SourceID   string `json:"source_id,omitempty"`
	FromPrefix string `json:"from_prefix"`
	ToPrefix   string `json:"to_prefix"`
}

// ClipBundle exports either the whole clip or its listed subclips. Set
// IncludeFullClip to place the whole clip ahead of its subclips as well.
type ClipBundle struct {
	Clip            store.Clip      `json:"clip"`
	Subclips        []store.Subclip `json:"subclips"`
	Markers         []store.Marker  `json:"markers"`
	IncludeFullClip bool            `json:"include_full_clip,omitempty"`
}

type frameRate struct {
	num, den, nominal, drop int64
}

// Keep arithmetic for rational frame conversions in range even at 60 fps.
const maxFrames int64 = 1 << 36

func rateFor(num, den int64, drop bool) (frameRate, error) {
	if num <= 0 || den <= 0 {
		return frameRate{}, fmt.Errorf("invalid frame rate %d/%d", num, den)
	}
	d := gcd(num, den)
	num, den = num/d, den/d
	nominal := num
	switch {
	case den == 1 && (num == 24 || num == 25 || num == 30 || num == 50 || num == 60):
	case den == 1001 && (num == 24000 || num == 30000 || num == 60000):
		nominal = num / 1000
	default:
		return frameRate{}, fmt.Errorf("unsupported frame rate %d/%d", num, den)
	}
	r := frameRate{num: num, den: den, nominal: nominal}
	if drop {
		if den != 1001 || (nominal != 30 && nominal != 60) {
			return frameRate{}, fmt.Errorf("drop frame requires 30000/1001 or 60000/1001")
		}
		r.drop = nominal / 15
	}
	return r, nil
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func (r frameRate) xmlTime(frames int64) string {
	n, d := frames*r.den, r.num
	g := gcd(n, d)
	n, d = n/g, d/g
	if d == 1 {
		return strconv.FormatInt(n, 10) + "s"
	}
	return fmt.Sprintf("%d/%ds", n, d)
}

func (r frameRate) tcFormat() string {
	if r.drop != 0 {
		return "DF"
	}
	return "NDF"
}

func (r frameRate) tc(frame int64) string {
	sep := ":"
	if r.drop != 0 {
		sep = ";"
		perMinute := r.nominal*60 - r.drop
		perTen := r.nominal*600 - 9*r.drop
		blocks, remaining := frame/perTen, frame%perTen
		frame += blocks * 9 * r.drop
		if remaining >= r.drop {
			frame += r.drop * ((remaining - r.drop) / perMinute)
		}
	}
	return fmt.Sprintf("%02d:%02d:%02d%s%02d", frame/(3600*r.nominal)%24,
		frame/(60*r.nominal)%60, frame/r.nominal%60, sep, frame%r.nominal)
}

var timecodePattern = regexp.MustCompile(`^([0-9]{2}):([0-9]{2}):([0-9]{2})([:;])([0-9]{2})$`)

func (r frameRate) parseTC(value string) (int64, error) {
	if value == "" {
		return 0, nil
	}
	m := timecodePattern.FindStringSubmatch(strings.TrimSpace(value))
	if m != nil {
		h, _ := strconv.ParseInt(m[1], 10, 64)
		min, _ := strconv.ParseInt(m[2], 10, 64)
		s, _ := strconv.ParseInt(m[3], 10, 64)
		f, _ := strconv.ParseInt(m[5], 10, 64)
		skipped := r.drop != 0 && min%10 != 0 && s == 0 && f < r.drop
		if h < 24 && min < 60 && s < 60 && f < r.nominal && !skipped && (m[4] != ";" || r.drop != 0) {
			minutes := h*60 + min
			return (minutes*60+s)*r.nominal + f - r.drop*(minutes-minutes/10), nil
		}
	}
	return 0, fmt.Errorf("invalid %s timecode %q at %d/%d fps", r.tcFormat(), value, r.num, r.den)
}

// FormatTimecode formats a nonnegative frame number on the SMPTE 24-hour clock.
func FormatTimecode(frames, num, den int64, dropFrame bool) (string, error) {
	r, err := rateFor(num, den, dropFrame)
	if err != nil {
		return "", err
	}
	if frames < 0 {
		return "", fmt.Errorf("negative timecode frame %d", frames)
	}
	perDay := r.nominal*86400 - r.drop*1296
	return r.tc(frames % perDay), nil
}

// ParseTimecode returns a frame index using the specified SMPTE timebase.
func ParseTimecode(value string, num, den int64, dropFrame bool) (int64, error) {
	r, err := rateFor(num, den, dropFrame)
	if err != nil {
		return 0, err
	}
	return r.parseTC(value)
}

func secondsToFrames(seconds float64, rate frameRate) (int64, error) {
	frames := math.Round(seconds * float64(rate.num) / float64(rate.den))
	if !(seconds >= 0 && frames <= float64(maxFrames)) {
		return 0, fmt.Errorf("invalid time in seconds %v", seconds)
	}
	return int64(frames), nil
}

func rescale(frames int64, from, to frameRate) int64 {
	n := frames * from.den * to.num
	d := from.num * to.den
	return (n + d/2) / d
}

type timeline struct {
	title    string
	rate     frameRate
	start    int64
	duration int64
	width    int
	height   int
	assets   []asset
	segments []segment
}

type asset struct {
	clip     store.Clip
	name     string
	path     string
	rate     frameRate
	start    int64
	duration int64
	hasVideo bool
}

// An audio-only file has at least one channel even when probing has not
// supplied its channel count. Unknown camera audio is omitted.
func (a asset) audioChannels() int {
	if a.hasVideo {
		return max(0, a.clip.TechMeta.AudioChannels)
	}
	return max(1, a.clip.TechMeta.AudioChannels)
}

type segment struct {
	asset               int
	name, notes         string
	color               string
	subclipID           string
	in, out             int64
	recordIn, recordOut int64
	markers             []placedMarker
}

type placedMarker struct {
	marker    store.Marker
	in, out   int64
	recordIn  int64
	recordOut int64
}

func bundleRate(b ExportBundle) (frameRate, error) {
	num, den := b.FPSNum, b.FPSDen
	if num == 0 && den == 0 {
		num, den = 24, 1
	} else if den == 0 && num > 0 {
		den = 1
	}
	return rateFor(num, den, b.DropFrame)
}

func mediaRate(clip store.Clip, fallback frameRate) (frameRate, error) {
	num, den := clip.FPSNum, clip.FPSDen
	if num == 0 {
		num, den = fallback.num, fallback.den
	} else if den == 0 {
		den = 1
	}
	return rateFor(num, den, clip.DropFrame || strings.Contains(clip.StartTC, ";"))
}

func bundleTitle(bundle ExportBundle) string {
	if strings.TrimSpace(bundle.Title) == "" {
		return "BeePlayer Review"
	}
	return bundle.Title
}

func buildTimeline(bundle ExportBundle) (timeline, error) {
	rate, err := bundleRate(bundle)
	if err != nil {
		return timeline{}, err
	}
	start, err := rate.parseTC(bundle.StartTimecode)
	if err != nil {
		return timeline{}, err
	}
	t := timeline{title: bundleTitle(bundle), rate: rate, start: start}
	for _, entry := range bundle.Clips {
		if err := t.appendClip(entry, bundle.PathRemap); err != nil {
			return timeline{}, fmt.Errorf("clip %q: %w", entry.Clip.Path, err)
		}
	}
	if t.width == 0 {
		t.width, t.height = 1920, 1080
	}
	return t, nil
}

func (t *timeline) appendClip(entry ClipBundle, remaps []PathRemap) error {
	clip := entry.Clip
	if clip.Path == "" {
		return fmt.Errorf("missing media path")
	}
	rate, err := mediaRate(clip, t.rate)
	if err != nil {
		return err
	}
	start, err := rate.parseTC(clip.StartTC)
	if err != nil {
		return err
	}
	total, err := secondsToFrames(clip.TechMeta.DurationSec, rate)
	if err != nil {
		return err
	}
	a := asset{clip: clip, name: mediaName(clip.Path), path: remapPath(clip, remaps),
		rate: rate, start: start, duration: total, hasVideo: hasVideo(clip)}
	if t.width == 0 && clip.TechMeta.Width > 0 && clip.TechMeta.Height > 0 {
		t.width, t.height = clip.TechMeta.Width, clip.TechMeta.Height
	}
	assetIndex := len(t.assets)
	var selections []segment
	if len(entry.Subclips) == 0 || entry.IncludeFullClip {
		selections = append(selections, segment{asset: assetIndex, name: a.name, notes: clip.Notes, color: clip.ColorLabel, out: total})
	}
	for _, sub := range entry.Subclips {
		if sub.ClipID != "" && clip.ID != "" && sub.ClipID != clip.ID {
			return fmt.Errorf("subclip %q belongs to clip %q", sub.ID, sub.ClipID)
		}
		in, out, err := subclipRange(sub, rate)
		if err != nil {
			return err
		}
		if total > 0 && out > total {
			return fmt.Errorf("subclip %q extends beyond source duration", sub.ID)
		}
		a.duration = max(a.duration, out)
		selections = append(selections, segment{asset: assetIndex, name: firstText(sub.Name, a.name),
			notes: firstText(sub.Notes, clip.Notes), color: firstText(sub.ColorLabel, clip.ColorLabel), subclipID: sub.ID, in: in, out: out})
	}
	if len(selections) > 0 && selections[0].out == 0 {
		selections[0].out = a.duration
	}
	markers, err := sourceMarkers(entry, rate)
	if err != nil {
		return err
	}
	for _, selected := range selections {
		length := selected.out - selected.in
		if length == 0 {
			return fmt.Errorf("missing clip duration")
		}
		selected.recordIn = t.duration
		selected.recordOut = t.duration + max(1, rescale(length, rate, t.rate))
		if selected.recordOut > maxFrames {
			return fmt.Errorf("timeline duration exceeds frame limit")
		}
		for _, marker := range markers {
			if marker.out <= selected.in || marker.in >= selected.out {
				continue
			}
			marker.in = max(marker.in, selected.in)
			marker.out = min(marker.out, selected.out)
			marker.recordIn = min(selected.recordOut-1, selected.recordIn+rescale(marker.in-selected.in, rate, t.rate))
			marker.recordOut = max(marker.recordIn+1, selected.recordIn+rescale(marker.out-selected.in, rate, t.rate))
			selected.markers = append(selected.markers, marker)
		}
		t.segments = append(t.segments, selected)
		t.duration = selected.recordOut
	}
	t.assets = append(t.assets, a)
	return nil
}

func subclipRange(sub store.Subclip, rate frameRate) (int64, int64, error) {
	in, out := sub.InFrame, sub.OutFrame
	if out == 0 {
		var err error
		in, err = secondsToFrames(sub.InSec, rate)
		if err != nil {
			return 0, 0, err
		}
		out, err = secondsToFrames(sub.OutSec, rate)
		if err != nil {
			return 0, 0, err
		}
	}
	if in < 0 || out <= in || out > maxFrames {
		return 0, 0, fmt.Errorf("invalid frame range for subclip %q", sub.ID)
	}
	return in, out, nil
}

func markerFrame(m store.Marker, rate frameRate) (int64, error) {
	if m.FrameNum == 0 {
		return secondsToFrames(m.TimeSec, rate)
	}
	if m.FrameNum < 0 || m.FrameNum > maxFrames {
		return 0, fmt.Errorf("invalid frame for marker %q", m.ID)
	}
	return m.FrameNum, nil
}

func sourceMarkers(entry ClipBundle, rate frameRate) ([]placedMarker, error) {
	markers := make([]placedMarker, 0, len(entry.Markers))
	for _, m := range entry.Markers {
		if m.ClipID != "" && entry.Clip.ID != "" && m.ClipID != entry.Clip.ID {
			return nil, fmt.Errorf("marker %q belongs to clip %q", m.ID, m.ClipID)
		}
		in, err := markerFrame(m, rate)
		if err != nil {
			return nil, err
		}
		if m.DurationFrames < 0 || m.DurationFrames > maxFrames {
			return nil, fmt.Errorf("invalid duration for marker %q", m.ID)
		}
		markers = append(markers, placedMarker{marker: m, in: in, out: in + max(1, m.DurationFrames)})
	}
	sort.SliceStable(markers, func(i, j int) bool { return markers[i].in < markers[j].in })
	return markers, nil
}

func remapPath(clip store.Clip, remaps []PathRemap) string {
	name := slashPath(clip.Path)
	bestLen, bestSpecific := -1, false
	result := clip.Path
	for _, mapping := range remaps {
		specific := mapping.SourceID != ""
		if specific && mapping.SourceID != clip.SourceID {
			continue
		}
		from := strings.TrimRight(slashPath(mapping.FromPrefix), "/")
		if mapping.ToPrefix == "" || len(from) < bestLen || (len(from) == bestLen && (bestSpecific || !specific)) {
			continue
		}
		remainder, match := strings.CutPrefix(name, from)
		if !match || (remainder != "" && !strings.HasPrefix(remainder, "/")) {
			continue
		}
		result = strings.TrimRight(slashPath(mapping.ToPrefix), "/") + remainder
		if remainder == "" && result == "" {
			result = "/"
		}
		bestLen, bestSpecific = len(from), specific
	}
	return result
}

var windowsDrive = regexp.MustCompile(`^[A-Za-z]:[/\\]`)

func slashPath(name string) string {
	switch {
	case windowsDrive.MatchString(name), strings.HasPrefix(name, `\\`), strings.HasPrefix(name, "//"):
		return strings.ReplaceAll(name, `\`, "/")
	case strings.HasPrefix(name, "/"), strings.Contains(name, "://"):
		return name
	default:
		return filepath.ToSlash(name)
	}
}

func fileURL(name string) (string, error) {
	name = slashPath(name)
	u := url.URL{Scheme: "file"}
	switch {
	case windowsDrive.MatchString(name):
		u.Path = "/" + name
	case strings.HasPrefix(name, "//"):
		host, suffix, _ := strings.Cut(strings.TrimPrefix(name, "//"), "/")
		if host == "" || suffix == "" {
			return "", fmt.Errorf("invalid UNC media path %q", name)
		}
		u.Host, u.Path = host, "/"+suffix
	case strings.HasPrefix(name, "/"):
		u.Path = name
	case strings.Contains(name, "://"):
		input, err := url.Parse(name)
		if err != nil || input.Scheme != "file" || !strings.HasPrefix(input.Path, "/") ||
			input.User != nil || input.RawQuery != "" || input.Fragment != "" {
			return "", fmt.Errorf("media path %q requires a local path mapping", name)
		}
		return input.String(), nil
	default:
		absolute, err := filepath.Abs(name)
		if err != nil {
			return "", err
		}
		return fileURL(absolute)
	}
	return u.String(), nil
}

func mediaName(name string) string {
	if strings.HasPrefix(name, "file://") {
		if u, err := url.Parse(name); err == nil && u.Path != "" {
			return path.Base(u.Path)
		}
	}
	return path.Base(slashPath(name))
}

func hasVideo(clip store.Clip) bool {
	if clip.TechMeta.Width > 0 && clip.TechMeta.Height > 0 {
		return true
	}
	switch strings.ToLower(path.Ext(mediaName(clip.Path))) {
	case ".wav", ".wave", ".aif", ".aiff", ".flac", ".m4a", ".mp3", ".aac", ".bwf", ".opus":
		return false
	default:
		return true
	}
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func markerName(m store.Marker) string {
	return firstText(m.Category, "note")
}

func writeXML(w io.Writer, doctype string, value any) error {
	if _, err := io.WriteString(w, xml.Header+"<!DOCTYPE "+doctype+">\n"); err != nil {
		return err
	}
	encoder := xml.NewEncoder(w)
	encoder.Indent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}
