package export

import (
	"encoding/xml"
	"fmt"
	"io"
)

// ExportFCPXML writes a Final Cut Pro XML 1.10 project.
func ExportFCPXML(w io.Writer, bundle ExportBundle) error {
	t, err := buildTimeline(bundle)
	if err != nil {
		return err
	}
	type formatKey struct {
		num, den      int64
		width, height int
	}
	formats := []fcpFormat{{ID: "r1", FrameDuration: t.rate.xmlTime(1), Width: t.width, Height: t.height}}
	formatIDs := map[formatKey]string{{t.rate.num, t.rate.den, t.width, t.height}: "r1"}
	assets := make([]fcpAsset, 0, len(t.assets))
	for _, a := range t.assets {
		locator, err := fileURL(a.path)
		if err != nil {
			return err
		}
		resource := fcpAsset{
			ID: fmt.Sprintf("a%d", len(assets)+1), Name: a.name, Start: a.rate.xmlTime(a.start),
			Duration: a.rate.xmlTime(a.duration), HasVideo: "0", HasAudio: "0",
			Media: fcpMediaRep{Kind: "original-media", Src: locator},
		}
		if a.hasVideo {
			resource.HasVideo = "1"
			width, height := a.clip.TechMeta.Width, a.clip.TechMeta.Height
			if width <= 0 || height <= 0 {
				width, height = t.width, t.height
			}
			key := formatKey{a.rate.num, a.rate.den, width, height}
			id := formatIDs[key]
			if id == "" {
				id = fmt.Sprintf("r%d", len(formats)+1)
				formatIDs[key] = id
				formats = append(formats, fcpFormat{ID: id, FrameDuration: a.rate.xmlTime(1), Width: width, Height: height})
			}
			resource.Format = id
		}
		if channels := a.audioChannels(); channels > 0 {
			resource.HasAudio, resource.AudioSources, resource.AudioChannels = "1", 1, channels
		}
		assets = append(assets, resource)
	}
	sequence := fcpSequence{Format: "r1", Duration: t.rate.xmlTime(t.duration), TCStart: t.rate.xmlTime(t.start), TCFormat: t.rate.tcFormat()}
	for _, seg := range t.segments {
		a := t.assets[seg.asset]
		clip := fcpClip{
			Ref: assets[seg.asset].ID, Name: seg.name, Start: a.rate.xmlTime(a.start + seg.in),
			Offset: t.rate.xmlTime(t.start + seg.recordIn), Duration: t.rate.xmlTime(seg.recordOut - seg.recordIn),
			TCFormat: a.rate.tcFormat(), Note: seg.notes,
		}
		for _, mark := range seg.markers {
			m := mark.marker
			item := fcpMarker{
				Start: a.rate.xmlTime(a.start + mark.in), Duration: a.rate.xmlTime(mark.out - mark.in),
				Value: markerName(m), Note: "Color: " + firstText(m.ColorLabel, "blue"),
			}
			if m.Body != "" {
				item.Note = m.Body + "\n" + item.Note
			}
			if m.Resolved {
				item.Completed = "1"
			}
			clip.Markers = append(clip.Markers, item)
		}
		keyword := func(value string) {
			clip.Keywords = append(clip.Keywords, fcpKeyword{Start: clip.Start, Duration: clip.Duration, Value: value})
		}
		keyword(fmt.Sprintf("Rating %d/5", a.clip.Rating))
		if seg.color != "" {
			keyword("Color " + seg.color)
		}
		if a.clip.Rejected {
			keyword("Rejected")
		}
		sequence.Spine.Clips = append(sequence.Spine.Clips, clip)
	}
	doc := fcpDocument{Version: "1.10", Formats: formats, Assets: assets}
	doc.Library.Event.Name = t.title
	doc.Library.Event.Project.Name = t.title
	doc.Library.Event.Project.Sequence = sequence
	return writeXML(w, "fcpxml", doc)
}

type fcpDocument struct {
	XMLName xml.Name    `xml:"fcpxml"`
	Version string      `xml:"version,attr"`
	Formats []fcpFormat `xml:"resources>format"`
	Assets  []fcpAsset  `xml:"resources>asset"`
	Library struct {
		Event struct {
			Name    string `xml:"name,attr"`
			Project struct {
				Name     string      `xml:"name,attr"`
				Sequence fcpSequence `xml:"sequence"`
			} `xml:"project"`
		} `xml:"event"`
	} `xml:"library"`
}

type fcpFormat struct {
	ID            string `xml:"id,attr"`
	FrameDuration string `xml:"frameDuration,attr"`
	Width         int    `xml:"width,attr"`
	Height        int    `xml:"height,attr"`
}

type fcpAsset struct {
	ID            string      `xml:"id,attr"`
	Name          string      `xml:"name,attr"`
	Start         string      `xml:"start,attr"`
	Duration      string      `xml:"duration,attr"`
	HasVideo      string      `xml:"hasVideo,attr"`
	HasAudio      string      `xml:"hasAudio,attr"`
	Format        string      `xml:"format,attr,omitempty"`
	AudioSources  int         `xml:"audioSources,attr,omitempty"`
	AudioChannels int         `xml:"audioChannels,attr,omitempty"`
	Media         fcpMediaRep `xml:"media-rep"`
}

type fcpMediaRep struct {
	Kind string `xml:"kind,attr"`
	Src  string `xml:"src,attr"`
}

type fcpSequence struct {
	Format   string `xml:"format,attr"`
	Duration string `xml:"duration,attr"`
	TCStart  string `xml:"tcStart,attr"`
	TCFormat string `xml:"tcFormat,attr"`
	Spine    struct {
		Clips []fcpClip `xml:"asset-clip"`
	} `xml:"spine"`
}

type fcpClip struct {
	Ref      string       `xml:"ref,attr"`
	Name     string       `xml:"name,attr"`
	Start    string       `xml:"start,attr"`
	Offset   string       `xml:"offset,attr"`
	Duration string       `xml:"duration,attr"`
	TCFormat string       `xml:"tcFormat,attr"`
	Note     string       `xml:"note,omitempty"`
	Markers  []fcpMarker  `xml:"marker"`
	Keywords []fcpKeyword `xml:"keyword"`
}

type fcpMarker struct {
	Start     string `xml:"start,attr"`
	Duration  string `xml:"duration,attr"`
	Value     string `xml:"value,attr"`
	Note      string `xml:"note,attr"`
	Completed string `xml:"completed,attr,omitempty"`
}

type fcpKeyword struct {
	Start    string `xml:"start,attr"`
	Duration string `xml:"duration,attr"`
	Value    string `xml:"value,attr"`
}
