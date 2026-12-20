package config

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
)

type FilterKind string

const (
	VideoFilters FilterKind = "video"
	AudioFilters FilterKind = "audio"
)

// FilterStore saves user presets in the preference store, under IINA's saved
// video and audio filter keys.
type FilterStore struct{ preferences *Store }

func NewFilterStore(preferences *Store) *FilterStore {
	return &FilterStore{preferences: preferences}
}

func OpenFilterStore(path string) (*FilterStore, error) {
	store, err := OpenStore(path)
	if err != nil {
		return nil, err
	}
	return NewFilterStore(store), nil
}

func (s *FilterStore) List(kind FilterKind) ([]model.SavedFilter, error) {
	key, err := filterKey(kind)
	if err != nil {
		return nil, err
	}
	var saved []model.SavedFilter
	err = s.preferences.JSON(key, &saved)
	return saved, err
}

func (s *FilterStore) Set(kind FilterKind, saved []model.SavedFilter) error {
	key, err := filterKey(kind)
	if err != nil {
		return err
	}
	if saved == nil {
		saved = []model.SavedFilter{}
	}
	return s.preferences.Set(key, saved)
}

func filterKey(kind FilterKind) (Key, error) {
	switch kind {
	case VideoFilters:
		return KeySavedVideoFilters, nil
	case AudioFilters:
		return KeySavedAudioFilters, nil
	default:
		return "", fmt.Errorf("unknown filter kind %q", kind)
	}
}

type FilterParameter struct {
	Name    string
	Default string
	Choices []string
	// Numeric parameters have a range. A positive Step also requires discrete values.
	Numeric        bool
	Min, Max, Step float64
}

type FilterPreset struct {
	ID         string
	Label      string
	Parameters []FilterParameter
}

var customPresets = []FilterPreset{
	{ID: "custom_mpv", Label: "Custom mpv", Parameters: []FilterParameter{{Name: "name"}, {Name: "string"}}},
	{ID: "custom_ffmpeg", Label: "Custom FFmpeg", Parameters: []FilterParameter{{Name: "name"}, {Name: "string"}}},
}

func FilterPresets(kind FilterKind) []FilterPreset {
	switch kind {
	case VideoFilters:
		unsharp := func() []FilterParameter {
			return []FilterParameter{
				{Name: "msize", Default: "5", Numeric: true, Min: 3, Max: 13, Step: 2},
				{Name: "amount", Default: "0", Numeric: true, Min: 0, Max: 1.5},
			}
		}
		return append([]FilterPreset{
			{ID: "crop", Label: i18n.T("filter.preset.crop"), Parameters: []FilterParameter{{Name: "w"}, {Name: "h"}, {Name: "x"}, {Name: "y"}}},
			{ID: "expand", Label: i18n.T("filter.preset.expand"), Parameters: []FilterParameter{{Name: "w"}, {Name: "h"}, {Name: "x"}, {Name: "y"}, {Name: "aspect", Default: "0"}, {Name: "round", Default: "1"}}},
			{ID: "sharpen", Label: i18n.T("filter.preset.sharpen"), Parameters: unsharp()},
			{ID: "blur", Label: i18n.T("filter.preset.blur"), Parameters: unsharp()},
			{ID: "delogo", Label: i18n.T("filter.preset.delogo"), Parameters: []FilterParameter{{Name: "x", Default: "1"}, {Name: "y", Default: "1"}, {Name: "w", Default: "1"}, {Name: "h", Default: "1"}}},
			{ID: "negative", Label: i18n.T("filter.preset.negative")},
			{ID: "vflip", Label: i18n.T("filter.preset.vflip")},
			{ID: "hflip", Label: i18n.T("filter.preset.hflip")},
			{ID: "lut3d", Label: i18n.T("filter.preset.lut3d"), Parameters: []FilterParameter{{Name: "file"}, {Name: "interp", Default: "nearest", Choices: []string{"nearest", "trilinear", "tetrahedral"}}}},
		}, cloneCustomPresets()...)
	case AudioFilters:
		bands := make([]FilterParameter, 0, len(model.AudioEQFreqs))
		for _, frequency := range model.AudioEQFreqs {
			bands = append(bands, FilterParameter{
				Name: strconv.FormatFloat(frequency, 'f', -1, 64), Default: "0", Numeric: true, Min: -12, Max: 12,
			})
		}
		return append([]FilterPreset{
			{ID: "equalizer", Label: i18n.T("filter.preset.equalizer"), Parameters: bands},
			{ID: "dynaudnorm", Label: i18n.T("filter.preset.dynaudnorm")},
		}, cloneCustomPresets()...)
	default:
		return nil
	}
}

func cloneCustomPresets() []FilterPreset {
	result := slices.Clone(customPresets)
	for i := range result {
		result[i].Parameters = slices.Clone(result[i].Parameters)
		switch result[i].ID {
		case "custom_mpv":
			result[i].Label = i18n.T("filter.preset.custom_mpv")
		case "custom_ffmpeg":
			result[i].Label = i18n.T("filter.preset.custom_ffmpeg")
		}
	}
	return result
}

// Build applies overrides to the preset and constructs an enabled mpv filter.
func (p FilterPreset) Build(values map[string]string) (model.Filter, error) {
	params := make(map[string]string, len(p.Parameters))
	for _, spec := range p.Parameters {
		value, ok := values[spec.Name]
		if !ok {
			value = spec.Default
		}
		if spec.Numeric {
			number, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(number) || number < spec.Min || number > spec.Max ||
				(spec.Step > 0 && math.Mod(number-spec.Min, spec.Step) != 0) {
				return model.Filter{}, fmt.Errorf("invalid %s value %q", spec.Name, value)
			}
		}
		if len(spec.Choices) > 0 && !slices.Contains(spec.Choices, value) {
			return model.Filter{}, fmt.Errorf("invalid %s choice %q", spec.Name, value)
		}
		params[spec.Name] = value
	}
	for key := range values {
		if _, ok := params[key]; !ok {
			return model.Filter{}, fmt.Errorf("unknown %s parameter %q", p.ID, key)
		}
	}

	switch p.ID {
	case "crop", "expand":
		args := make([]string, 0, len(p.Parameters))
		for _, param := range p.Parameters {
			args = append(args, params[param.Name])
		}
		return newFilter(p.ID, strings.TrimRight(strings.Join(args, ":"), ":")), nil
	case "sharpen", "blur":
		size := params["msize"]
		amount, _ := strconv.ParseFloat(params["amount"], 64)
		if p.ID == "blur" && amount != 0 {
			amount = -amount
		}
		gain := strconv.FormatFloat(amount, 'f', -1, 64)
		return lavfi("unsharp=" + strings.Join([]string{size, size, gain, size, size, gain}, ":")), nil
	case "delogo":
		return lavfi(fmt.Sprintf("delogo=x=%s:y=%s:w=%s:h=%s", params["x"], params["y"], params["w"], params["h"])), nil
	case "negative":
		return lavfi("lutrgb=r=negval:g=negval:b=negval"), nil
	case "vflip", "hflip":
		return newFilter(p.ID, ""), nil
	case "lut3d":
		if params["file"] == "" {
			return model.Filter{}, fmt.Errorf("LUT file is required")
		}
		// FFmpeg parses the filter graph first and then the filter options.
		// Quote the filename at both levels to preserve drive letters and
		// characters reserved by the graph syntax.
		filename := quoteFilterValue(quoteFilterValue(params["file"]))
		return lavfi("lut3d=file=" + filename + ":interp=" + params["interp"]), nil
	case "custom_mpv", "custom_ffmpeg":
		name := strings.TrimSpace(params["name"])
		if name == "" {
			return model.Filter{}, fmt.Errorf("filter name is required")
		}
		if p.ID == "custom_mpv" {
			return newFilter(name, params["string"]), nil
		}
		if params["string"] != "" {
			name += "=" + params["string"]
		}
		return lavfi(name), nil
	case "equalizer":
		bands := make([]string, 0, len(p.Parameters))
		for _, param := range p.Parameters {
			bands = append(bands, "equalizer=f="+param.Name+":t=o:w=1:g="+params[param.Name])
		}
		return lavfi(strings.Join(bands, ",")), nil
	case "dynaudnorm":
		return lavfi("dynaudnorm"), nil
	default:
		return model.Filter{}, fmt.Errorf("unknown filter preset %q", p.ID)
	}
}

func newFilter(name, params string) model.Filter {
	return model.Filter{Name: name, RawParamStr: params, Enabled: true}
}

func lavfi(graph string) model.Filter {
	if strings.ContainsAny(graph, "[]") {
		// Graph labels and brackets in filenames can terminate mpv's bracket
		// quoting. Its length-prefixed form uses the count of UTF-8 bytes.
		return newFilter("lavfi", fmt.Sprintf("%%%d%%%s", len(graph), graph))
	}
	return newFilter("lavfi", "["+graph+"]")
}

func quoteFilterValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
