package export

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/review/store"
)

// ExportOTIO writes an OpenTimelineIO timeline with BeePlayer review metadata.
func ExportOTIO(w io.Writer, bundle ExportBundle) error {
	t, err := buildTimeline(bundle)
	if err != nil {
		return err
	}
	video := otioTrack{otioItem: newOTIOItem("Track.1", "Video", nil), Kind: "Video", Children: []any{}}
	audio := otioTrack{otioItem: newOTIOItem("Track.1", "Audio", nil), Kind: "Audio", Children: []any{}}
	hasVideo, hasAudio := false, false
	const mediaKey = "DEFAULT_MEDIA"
	locators := make([]string, len(t.assets))
	for i, a := range t.assets {
		locators[i], err = fileURL(a.path)
		if err != nil {
			return err
		}
	}
	for _, seg := range t.segments {
		a := t.assets[seg.asset]
		recordDuration := otioClock(seg.recordOut-seg.recordIn, t.rate)
		source := otioRange(a.start+seg.in, a.rate, seg.out-seg.in, a.rate)
		// Place a source-rate clip on the timeline's frame grid. Keep its
		// exact original selection range in metadata when a cut is conformed.
		placed := source
		placed.Duration = recordDuration
		item := newOTIOItem("Clip.2", seg.name, &placed)
		item.Metadata["beereview"] = map[string]any{
			"clip_id": a.clip.ID, "subclip_id": seg.subclipID, "rating": a.clip.Rating,
			"color_label": seg.color, "notes": seg.notes, "rejected": a.clip.Rejected,
			"assigned_lut": a.clip.AssignedLUT, "source_range": source,
		}
		for _, mark := range seg.markers {
			item.Markers = append(item.Markers, newOTIOMarker(mark, a))
		}
		clip := otioClip{
			otioItem: item, Active: mediaKey,
			References: map[string]otioReference{mediaKey: {
				Schema: "ExternalReference.1", Name: a.name, Metadata: map[string]any{},
				URL: locators[seg.asset], Available: otioRange(a.start, a.rate, a.duration, a.rate),
			}},
		}
		gapRange := otioRange(0, t.rate, seg.recordOut-seg.recordIn, t.rate)
		if a.hasVideo {
			hasVideo = true
			video.Children = append(video.Children, clip)
		} else {
			video.Children = append(video.Children, newOTIOItem("Gap.1", "", &gapRange))
		}
		if a.audioChannels() > 0 {
			hasAudio = true
			if a.hasVideo {
				clip.Markers = []otioMarker{}
			}
			audio.Children = append(audio.Children, clip)
		} else {
			audio.Children = append(audio.Children, newOTIOItem("Gap.1", "", &gapRange))
		}
	}
	stack := otioStack{otioItem: newOTIOItem("Stack.1", "tracks", nil), Children: []otioTrack{}}
	if hasVideo {
		stack.Children = append(stack.Children, video)
	}
	if hasAudio {
		stack.Children = append(stack.Children, audio)
	}
	doc := otioDocument{
		Schema: "Timeline.1", Name: t.title, Tracks: stack, Start: otioClock(t.start, t.rate),
		Metadata: map[string]any{"beereview": map[string]any{
			"fps_num": t.rate.num, "fps_den": t.rate.den, "drop_frame": t.rate.drop != 0,
		}},
	}
	return writeJSON(w, doc)
}

func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

type otioDocument struct {
	Schema   string         `json:"OTIO_SCHEMA"`
	Name     string         `json:"name"`
	Metadata map[string]any `json:"metadata"`
	Start    otioTime       `json:"global_start_time"`
	Tracks   otioStack      `json:"tracks"`
}

type otioTime struct {
	Schema string  `json:"OTIO_SCHEMA"`
	Rate   float64 `json:"rate"`
	Value  int64   `json:"value"`
}

func otioClock(value int64, rate frameRate) otioTime {
	return otioTime{Schema: "RationalTime.1", Value: value, Rate: float64(rate.num) / float64(rate.den)}
}

type otioTimeRange struct {
	Schema   string   `json:"OTIO_SCHEMA"`
	Start    otioTime `json:"start_time"`
	Duration otioTime `json:"duration"`
}

func otioRange(start int64, startRate frameRate, duration int64, durationRate frameRate) otioTimeRange {
	return otioTimeRange{Schema: "TimeRange.1", Start: otioClock(start, startRate), Duration: otioClock(duration, durationRate)}
}

type otioItem struct {
	Schema   string         `json:"OTIO_SCHEMA"`
	Name     string         `json:"name"`
	Metadata map[string]any `json:"metadata"`
	Source   *otioTimeRange `json:"source_range"`
	Effects  []any          `json:"effects"`
	Markers  []otioMarker   `json:"markers"`
}

func newOTIOItem(schema, name string, source *otioTimeRange) otioItem {
	return otioItem{Schema: schema, Name: name, Source: source, Metadata: map[string]any{}, Effects: []any{}, Markers: []otioMarker{}}
}

type otioStack struct {
	otioItem
	Children []otioTrack `json:"children"`
}

type otioTrack struct {
	otioItem
	Kind     string `json:"kind"`
	Children []any  `json:"children"`
}

type otioClip struct {
	otioItem
	Active     string                   `json:"active_media_reference_key"`
	References map[string]otioReference `json:"media_references"`
}

type otioReference struct {
	Schema    string         `json:"OTIO_SCHEMA"`
	Name      string         `json:"name"`
	Metadata  map[string]any `json:"metadata"`
	URL       string         `json:"target_url"`
	Available otioTimeRange  `json:"available_range"`
}

type otioMarker struct {
	Schema   string         `json:"OTIO_SCHEMA"`
	Name     string         `json:"name"`
	Metadata map[string]any `json:"metadata"`
	Color    string         `json:"color"`
	Marked   otioTimeRange  `json:"marked_range"`
	// Some OTIO readers run the Marker.1 upgrader on Marker.2 objects.
	LegacyRange otioTimeRange `json:"range"`
}

func newOTIOMarker(mark placedMarker, a asset) otioMarker {
	m := mark.marker
	marked := otioRange(a.start+mark.in, a.rate, mark.out-mark.in, a.rate)
	return otioMarker{
		Schema: "Marker.2", Name: markerName(m),
		Metadata: map[string]any{"beereview": map[string]any{
			"id": m.ID, "category": m.Category, "author": m.Author, "body": m.Body, "resolved": m.Resolved,
			"color_label": m.ColorLabel, "drawing_json": m.DrawingJSON,
		}},
		Color: otioColor(m), Marked: marked, LegacyRange: marked,
	}
}

func otioColor(m store.Marker) string {
	switch value := strings.ToUpper(m.ColorLabel); value {
	case "PINK", "RED", "ORANGE", "YELLOW", "GREEN", "CYAN", "BLUE", "PURPLE", "MAGENTA", "BLACK", "WHITE":
		return value
	default:
		return "BLUE"
	}
}
