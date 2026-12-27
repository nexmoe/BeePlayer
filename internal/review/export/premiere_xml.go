package export

import (
	"encoding/xml"
	"fmt"
	"io"

	"github.com/nexmoe/BeePlayer/internal/review/store"
)

// ExportPremiereXML writes the XMEML v5 interchange format.
func ExportPremiereXML(w io.Writer, bundle ExportBundle) error {
	t, err := buildTimeline(bundle)
	if err != nil {
		return err
	}
	seq := premiereSequence{ID: "sequence-1", Name: t.title, Duration: t.duration,
		Rate: xmemlRate(t.rate), Timecode: xmemlTC(t.rate, t.start, "")}
	seq.Media.Video = &premiereTrackGroup{
		Format: &premiereFormat{Samples: premiereSamples{Width: t.width, Height: t.height, Rate: &seq.Rate, PixelAspect: "square"}},
		Tracks: []premiereTrack{{Enabled: "TRUE", Locked: "FALSE"}},
	}
	seq.Media.Audio = &premiereTrackGroup{}
	audio := seq.Media.Audio
	video := &seq.Media.Video.Tracks[0]
	files := make([]premiereFile, len(t.assets))
	for i, a := range t.assets {
		locator, err := fileURL(a.path)
		if err != nil {
			return err
		}
		file := premiereFile{ID: fmt.Sprintf("file-%d", i+1), Name: a.name, PathURL: locator,
			Duration: a.duration, Rate: new(xmemlRate(a.rate)), Timecode: new(xmemlTC(a.rate, a.start, a.clip.ReelName)),
			Media: &premiereFileMedia{}}
		if a.hasVideo {
			file.Media.Video = &premiereFileStream{Duration: a.duration, Samples: &premiereSamples{
				Width: a.clip.TechMeta.Width, Height: a.clip.TechMeta.Height, Rate: file.Rate, PixelAspect: "square",
			}}
		}
		if channels := a.audioChannels(); channels > 0 {
			file.Media.Audio = &premiereFileStream{ChannelCount: channels}
			for len(audio.Tracks) < channels {
				audio.Tracks = append(audio.Tracks, premiereTrack{Enabled: "TRUE", Locked: "FALSE"})
			}
		}
		files[i] = file
	}
	seenFile := make([]bool, len(files))
	for n, s := range t.segments {
		a := t.assets[s.asset]
		videoID := fmt.Sprintf("clipitem-%d-v", n+1)
		channels := a.audioChannels()
		item := premiereItem{
			Name: s.name, Duration: a.duration, Rate: xmemlRate(a.rate),
			In: s.in, Out: s.out, Start: s.recordIn, End: s.recordOut,
			Comments: &premiereComments{Notes: s.notes, Rating: fmt.Sprintf("Rating %d/5", a.clip.Rating), Color: s.color},
		}
		for _, m := range s.markers {
			hasRange := m.marker.DurationFrames > 1
			item.Markers = append(item.Markers, newPremiereMarker(m.marker, m.in, m.out, hasRange))
			seq.Markers = append(seq.Markers, newPremiereMarker(m.marker, m.recordIn, m.recordOut, hasRange))
		}
		if a.hasVideo && channels > 0 {
			item.Links = append(item.Links, premiereLink{Ref: videoID, Type: "video", Track: 1, Clip: len(video.Items) + 1})
		}
		if a.hasVideo || channels > 1 {
			for ch := 1; ch <= channels; ch++ {
				item.Links = append(item.Links, premiereLink{Ref: fmt.Sprintf("clipitem-%d-a%d", n+1, ch),
					Type: "audio", Track: ch, Clip: len(audio.Tracks[ch-1].Items) + 1})
			}
		}
		file := func() premiereFile {
			if seenFile[s.asset] {
				return premiereFile{ID: files[s.asset].ID}
			}
			seenFile[s.asset] = true
			return files[s.asset]
		}
		if a.hasVideo {
			v := item
			v.ID, v.Track, v.File = videoID, premiereSourceTrack{Type: "video", Index: 1}, file()
			video.Items = append(video.Items, v)
		}
		for ch := 1; ch <= channels; ch++ {
			audioItem := item
			audioItem.ID = fmt.Sprintf("clipitem-%d-a%d", n+1, ch)
			audioItem.Track = premiereSourceTrack{Type: "audio", Index: ch}
			audioItem.File = file()
			if a.hasVideo || ch > 1 {
				audioItem.Markers = nil
			}
			audio.Tracks[ch-1].Items = append(audio.Tracks[ch-1].Items, audioItem)
		}
	}
	return writeXML(w, "xmeml", premiereDocument{Version: "5", Sequence: seq})
}

type premiereDocument struct {
	XMLName  xml.Name         `xml:"xmeml"`
	Version  string           `xml:"version,attr"`
	Sequence premiereSequence `xml:"sequence"`
}

type premiereSequence struct {
	ID       string         `xml:"id,attr"`
	Name     string         `xml:"name"`
	Duration int64          `xml:"duration"`
	Rate     premiereRate   `xml:"rate"`
	Timecode premiereTC     `xml:"timecode"`
	Media    premiereMedia  `xml:"media"`
	Markers  []premiereMark `xml:"marker"`
}

type premiereRate struct {
	Timebase int64  `xml:"timebase"`
	NTSC     string `xml:"ntsc"`
}

func xmemlRate(rate frameRate) premiereRate {
	out := premiereRate{Timebase: rate.nominal, NTSC: "FALSE"}
	if rate.den == 1001 {
		out.NTSC = "TRUE"
	}
	return out
}

type premiereTC struct {
	Rate    premiereRate `xml:"rate"`
	String  string       `xml:"string"`
	Frame   int64        `xml:"frame"`
	Display string       `xml:"displayformat"`
	Reel    *struct {
		Name string `xml:"name"`
	} `xml:"reel,omitempty"`
}

func xmemlTC(rate frameRate, frame int64, reel string) premiereTC {
	tc := premiereTC{Rate: xmemlRate(rate), String: rate.tc(frame), Frame: frame, Display: rate.tcFormat()}
	if reel != "" {
		tc.Reel = new(struct {
			Name string `xml:"name"`
		}{Name: reel})
	}
	return tc
}

type premiereMedia struct {
	Video *premiereTrackGroup `xml:"video,omitempty"`
	Audio *premiereTrackGroup `xml:"audio,omitempty"`
}

type premiereTrackGroup struct {
	Format *premiereFormat `xml:"format,omitempty"`
	Tracks []premiereTrack `xml:"track"`
}

type premiereFormat struct {
	Samples premiereSamples `xml:"samplecharacteristics"`
}

type premiereSamples struct {
	Rate        *premiereRate `xml:"rate,omitempty"`
	Width       int           `xml:"width,omitempty"`
	Height      int           `xml:"height,omitempty"`
	PixelAspect string        `xml:"pixelaspectratio,omitempty"`
}

type premiereTrack struct {
	Items   []premiereItem `xml:"clipitem"`
	Enabled string         `xml:"enabled"`
	Locked  string         `xml:"locked"`
}

type premiereItem struct {
	ID       string              `xml:"id,attr"`
	Name     string              `xml:"name"`
	Duration int64               `xml:"duration"`
	Rate     premiereRate        `xml:"rate"`
	In       int64               `xml:"in"`
	Out      int64               `xml:"out"`
	Start    int64               `xml:"start"`
	End      int64               `xml:"end"`
	File     premiereFile        `xml:"file"`
	Track    premiereSourceTrack `xml:"sourcetrack"`
	Links    []premiereLink      `xml:"link"`
	Comments *premiereComments   `xml:"comments,omitempty"`
	Markers  []premiereMark      `xml:"marker"`
}

type premiereFile struct {
	ID       string             `xml:"id,attr"`
	Name     string             `xml:"name,omitempty"`
	PathURL  string             `xml:"pathurl,omitempty"`
	Rate     *premiereRate      `xml:"rate,omitempty"`
	Duration int64              `xml:"duration,omitempty"`
	Timecode *premiereTC        `xml:"timecode,omitempty"`
	Media    *premiereFileMedia `xml:"media,omitempty"`
}

type premiereFileMedia struct {
	Video *premiereFileStream `xml:"video,omitempty"`
	Audio *premiereFileStream `xml:"audio,omitempty"`
}

type premiereFileStream struct {
	Duration     int64            `xml:"duration,omitempty"`
	Samples      *premiereSamples `xml:"samplecharacteristics,omitempty"`
	ChannelCount int              `xml:"channelcount,omitempty"`
}

type premiereSourceTrack struct {
	Type  string `xml:"mediatype"`
	Index int    `xml:"trackindex"`
}

type premiereLink struct {
	Ref   string `xml:"linkclipref"`
	Type  string `xml:"mediatype"`
	Track int    `xml:"trackindex"`
	Clip  int    `xml:"clipindex"`
}

type premiereComments struct {
	Notes  string `xml:"mastercomment1,omitempty"`
	Rating string `xml:"mastercomment2"`
	Color  string `xml:"mastercomment3,omitempty"`
}

type premiereMark struct {
	Name    string `xml:"name"`
	Comment string `xml:"comment"`
	In      int64  `xml:"in"`
	Out     int64  `xml:"out"`
}

func newPremiereMarker(m store.Marker, in, out int64, hasRange bool) premiereMark {
	if !hasRange {
		out = -1
	}
	return premiereMark{Name: markerName(m), Comment: m.Body, In: in, Out: out}
}
