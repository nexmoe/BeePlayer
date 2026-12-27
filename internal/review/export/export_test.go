package export

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/review/store"
)

func sampleBundle() ExportBundle {
	return ExportBundle{
		Title: "Selects & Notes", FPSNum: 30000, FPSDen: 1001, DropFrame: true, StartTimecode: "01:00:00;00",
		PathRemap: []PathRemap{{SourceID: "nas", FromPrefix: "smb://nas/raid", ToPrefix: "/Volumes/Set A"}},
		Clips: []ClipBundle{{
			Clip: store.Clip{
				ID: "clip", SourceID: "nas", Path: "smb://nas/raid/A & B#1.mov", ReelName: "CAM-A 01",
				StartTC: "02:00:00;00", FPSNum: 30000, FPSDen: 1001, DropFrame: true, Rating: 4,
				ColorLabel: "green", TechMeta: store.TechMeta{Width: 3840, Height: 2160, AudioChannels: 2, DurationSec: 10.01},
			},
			Subclips: []store.Subclip{{ID: "select", ClipID: "clip", Name: "Hero <shot>", InFrame: 10, OutFrame: 50, Notes: "Keep the angle"}},
			Markers: []store.Marker{
				{ID: "outside", ClipID: "clip", FrameNum: 3, Body: "Outside the selection"},
				{ID: "mark", ClipID: "clip", FrameNum: 20, DurationFrames: 1, ColorLabel: "blue", Category: "vfx",
					Body: "Remove \"glare\", please\nKeep the <sign>", Author: "Lin, Q.", Resolved: true,
					DrawingJSON: `[{"shape":"rect","points":[{"x":0.1,"y":0.2},{"x":0.4,"y":0.5}],"color":"#33aaff","stroke_width":0.006}]`},
			},
		}},
	}
}

func produce(t *testing.T, fn func(io.Writer, ExportBundle) error, bundle ExportBundle) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := fn(&b, bundle); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func requireContains(t *testing.T, data []byte, expected ...string) {
	t.Helper()
	for _, s := range expected {
		if !bytes.Contains(data, []byte(s)) {
			t.Errorf("missing %q in:\n%s", s, data)
		}
	}
}

func TestSMPTETimecodeAndRationalFrames(t *testing.T) {
	cases := []struct {
		name         string
		num, den     int64
		drop         bool
		frame        int64
		tc, frameLen string
	}{
		{"23.976", 24000, 1001, false, 24, "00:00:01:00", "1001/24000s"},
		{"24", 24, 1, false, 23, "00:00:00:23", "1/24s"},
		{"25", 25, 1, false, 25, "00:00:01:00", "1/25s"},
		{"29.97 NDF", 30000, 1001, false, 1800, "00:01:00:00", "1001/30000s"},
		{"29.97 DF before drop", 30000, 1001, true, 1799, "00:00:59;29", "1001/30000s"},
		{"29.97 DF first drop", 30000, 1001, true, 1800, "00:01:00;02", "1001/30000s"},
		{"29.97 DF tenth minute", 30000, 1001, true, 17982, "00:10:00;00", "1001/30000s"},
		{"29.97 DF hour", 30000, 1001, true, 107892, "01:00:00;00", "1001/30000s"},
		{"30", 30, 1, false, 1800, "00:01:00:00", "1/30s"},
		{"50", 50, 1, false, 49, "00:00:00:49", "1/50s"},
		{"59.94 NDF", 60000, 1001, false, 3600, "00:01:00:00", "1001/60000s"},
		{"59.94 DF before drop", 60000, 1001, true, 3599, "00:00:59;59", "1001/60000s"},
		{"59.94 DF first drop", 60000, 1001, true, 3600, "00:01:00;04", "1001/60000s"},
		{"59.94 DF tenth minute", 60000, 1001, true, 35964, "00:10:00;00", "1001/60000s"},
		{"59.94 DF hour", 60000, 1001, true, 215784, "01:00:00;00", "1001/60000s"},
		{"60", 60, 1, false, 59, "00:00:00:59", "1/60s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FormatTimecode(tc.frame, tc.num, tc.den, tc.drop)
			if err != nil || got != tc.tc {
				t.Fatalf("FormatTimecode = %q, %v, want %q", got, err, tc.tc)
			}
			frame, err := ParseTimecode(got, tc.num, tc.den, tc.drop)
			if err != nil || frame != tc.frame {
				t.Fatalf("ParseTimecode = %d, %v, want %d", frame, err, tc.frame)
			}
			data := produce(t, ExportFCPXML, ExportBundle{FPSNum: tc.num, FPSDen: tc.den, DropFrame: tc.drop})
			requireContains(t, data, `frameDuration="`+tc.frameLen+`"`)
		})
	}
	for _, invalid := range []string{"00:01:00;00", "00:01:00;03", "24:00:00;00", "00:59:60;00", "00:00:00;60"} {
		if _, err := ParseTimecode(invalid, 60000, 1001, true); err == nil {
			t.Errorf("accepted invalid 59.94 DF timecode %s", invalid)
		}
	}
	if _, err := FormatTimecode(0, 25, 1, true); err == nil {
		t.Fatal("accepted 25 fps drop-frame")
	}
	if got, err := FormatTimecode(2589408, 60000, 2002, true); err != nil || got != "00:00:00;00" {
		t.Fatalf("24-hour wrap at normalized 29.97 DF = %q, %v", got, err)
	}
}

func TestFCPXMLAndPremiereXML(t *testing.T) {
	bundle := sampleBundle()
	data := produce(t, ExportFCPXML, bundle)
	requireContains(t, data, "<!DOCTYPE fcpxml>", `<fcpxml version="1.10">`)
	var f fcpDocument
	if err := xml.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	seq := f.Library.Event.Project.Sequence
	if f.Library.Event.Project.Name != bundle.Title || len(f.Assets) != 1 || len(f.Formats) != 1 ||
		len(seq.Spine.Clips) != 1 || seq.Duration != "1001/750s" || seq.TCStart != "8999991/2500s" || seq.TCFormat != "DF" {
		t.Fatalf("FCPXML document = %+v", f)
	}
	asset, clip := f.Assets[0], seq.Spine.Clips[0]
	if asset.Media.Src != "file:///Volumes/Set%20A/A%20&%20B%231.mov" || asset.Media.Kind != "original-media" ||
		asset.HasVideo != "1" || asset.HasAudio != "1" || asset.AudioChannels != 2 || clip.Name != "Hero <shot>" ||
		clip.Ref != asset.ID || clip.Start != "108004897/15000s" || clip.Offset != seq.TCStart || clip.Note != "Keep the angle" {
		t.Fatalf("asset=%+v clip=%+v", asset, clip)
	}
	if len(clip.Markers) != 1 || clip.Markers[0].Start != "54004951/7500s" ||
		clip.Markers[0].Duration != "1001/30000s" || clip.Markers[0].Completed != "1" ||
		!strings.Contains(clip.Markers[0].Note, bundle.Clips[0].Markers[1].Body+"\nColor: blue") {
		t.Fatalf("FCPXML markers = %+v", clip.Markers)
	}
	if len(clip.Keywords) != 2 || clip.Keywords[0].Value != "Rating 4/5" || clip.Keywords[1].Value != "Color green" {
		t.Fatalf("FCPXML keywords = %+v", clip.Keywords)
	}

	data = produce(t, ExportPremiereXML, bundle)
	requireContains(t, data, "<!DOCTYPE xmeml>", `<xmeml version="5">`)
	var p premiereDocument
	if err := xml.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	ps := p.Sequence
	if ps.Name != bundle.Title || ps.Duration != 40 || ps.Timecode.String != "01:00:00;00" ||
		ps.Timecode.Frame != 107892 || ps.Rate.Timebase != 30 || ps.Rate.NTSC != "TRUE" ||
		len(ps.Media.Video.Tracks) != 1 || len(ps.Media.Audio.Tracks) != 2 || len(ps.Markers) != 1 || ps.Markers[0].In != 10 {
		t.Fatalf("Premiere sequence = %+v", ps)
	}
	item := ps.Media.Video.Tracks[0].Items[0]
	if item.In != 10 || item.Out != 50 || item.Start != 0 || item.End != 40 ||
		item.File.PathURL != asset.Media.Src || item.File.Timecode.String != "02:00:00;00" ||
		item.File.Timecode.Reel.Name != "CAM-A 01" || len(item.Links) != 3 ||
		len(item.Markers) != 1 || item.Markers[0].Comment != bundle.Clips[0].Markers[1].Body {
		t.Fatalf("Premiere item = %+v", item)
	}
	for index, track := range ps.Media.Audio.Tracks {
		if len(track.Items) != 1 || track.Items[0].File.ID != item.File.ID || track.Items[0].Track.Index != index+1 {
			t.Fatalf("Premiere audio track %d = %+v", index, track)
		}
	}
}

func TestMixedRatesAndSelection(t *testing.T) {
	b := ExportBundle{FPSNum: 25, FPSDen: 1, Clips: []ClipBundle{
		{
			Clip:     store.Clip{Path: "/take.mov", FPSNum: 24000, FPSDen: 1001, TechMeta: store.TechMeta{DurationSec: 2.002}},
			Subclips: []store.Subclip{{InFrame: 1, OutFrame: 25}}, IncludeFullClip: true,
			Markers: []store.Marker{{FrameNum: 24, DurationFrames: 18}},
		},
		{Clip: store.Clip{Path: "/next.mov", TechMeta: store.TechMeta{DurationSec: 1}}},
	}}
	timeline, err := buildTimeline(b)
	if err != nil {
		t.Fatal(err)
	}
	if timeline.duration != 100 || len(timeline.segments) != 3 {
		t.Fatalf("timeline = %+v", timeline)
	}
	selectClip := timeline.segments[1]
	if selectClip.recordIn != 50 || selectClip.recordOut != 75 || len(selectClip.markers) != 1 ||
		selectClip.markers[0].recordIn != 74 || selectClip.markers[0].recordOut != 75 || selectClip.markers[0].out != 25 {
		t.Fatalf("selected clip = %+v", selectClip)
	}
	requireContains(t, produce(t, ExportFCPXML, b), `frameDuration="1001/24000s"`, `start="1001/24000s" offset="2s" duration="1s"`)
}

func TestAudioOnlyAndIntersectingMarker(t *testing.T) {
	b := ExportBundle{FPSNum: 25, FPSDen: 1, Clips: []ClipBundle{{
		Clip:     store.Clip{Path: "/voice.wav", TechMeta: store.TechMeta{DurationSec: 3}},
		Subclips: []store.Subclip{{InSec: 1, OutSec: 2}},
		Markers:  []store.Marker{{TimeSec: 0.8, DurationFrames: 10}},
	}}}
	timeline, err := buildTimeline(b)
	if err != nil {
		t.Fatal(err)
	}
	markers := timeline.segments[0].markers
	if len(markers) != 1 || markers[0].in != 25 || markers[0].out != 30 ||
		markers[0].recordIn != 0 || markers[0].recordOut != 5 {
		t.Fatalf("intersecting markers = %+v", markers)
	}
	requireContains(t, produce(t, ExportFCPXML, b), `hasVideo="0" hasAudio="1"`)
	requireContains(t, produce(t, ExportPremiereXML, b), "<channelcount>1</channelcount>", "<mediatype>audio</mediatype>")
	requireContains(t, produce(t, ExportOTIO, b), `"kind": "Audio"`, `"target_url": "file:///voice.wav"`)
}

func TestEDLAndResolveCSV(t *testing.T) {
	b := sampleBundle()
	edl := produce(t, ExportEDL, b)
	requireContains(t, edl, "TITLE: Selects & Notes\nFCM: DROP FRAME\n",
		"001  CAMA01   V     C        02:00:00;10 02:00:01;20 01:00:00;00 01:00:01;10",
		"* FROM CLIP NAME: A & B#1.mov", "* COMMENT: Keep the angle",
		`|C:ResolveColorBlue |M:Remove "glare", please Keep the <sign> |D:1`)
	markerEDL := produce(t, ExportResolveMarkersEDL, b)
	requireContains(t, markerEDL, "001  001      V     C        01:00:00;10 01:00:00;11 01:00:00;10 01:00:00;11", "|D:1")
	if bytes.Contains(edl, []byte("Outside the selection")) || bytes.Contains(markerEDL, []byte("Outside the selection")) {
		t.Fatal("an unselected marker made it into the EDL")
	}
	csvBytes := produce(t, ExportResolveCSV, b)
	requireContains(t, csvBytes, "Author\r\n", "\"Remove \"\"glare\"\", please\r\nKeep the <sign>\"", "\"Lin, Q.\"")
	rows, err := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"#", "Record In", "Record Out", "Color", "Name", "Notes", "Duration", "Status", "Author"},
		{"1", "01:00:00;10", "01:00:00;11", "Blue", "vfx", b.Clips[0].Markers[1].Body, "1", "Resolved", "Lin, Q."},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("CSV rows = %#v", rows)
	}
}

func TestOTIO(t *testing.T) {
	b := sampleBundle()
	data := produce(t, ExportOTIO, b)
	var doc otioDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != "Timeline.1" || doc.Start.Schema != "RationalTime.1" || doc.Start.Value != 107892 ||
		doc.Tracks.Schema != "Stack.1" || len(doc.Tracks.Children) != 2 || doc.Tracks.Children[0].Schema != "Track.1" {
		t.Fatalf("OTIO document = %+v", doc)
	}
	track := doc.Tracks.Children[0]
	if track.Kind != "Video" || len(track.Children) != 1 {
		t.Fatalf("OTIO video track = %+v", track)
	}
	raw, err := json.Marshal(track.Children[0])
	if err != nil {
		t.Fatal(err)
	}
	var clip otioClip
	if err := json.Unmarshal(raw, &clip); err != nil {
		t.Fatal(err)
	}
	ref := clip.References[clip.Active]
	if clip.Schema != "Clip.2" || clip.Source.Schema != "TimeRange.1" || clip.Source.Start.Value != 215794 ||
		ref.Schema != "ExternalReference.1" || ref.Available.Start.Value != 215784 || ref.Available.Duration.Value != 300 ||
		ref.URL != "file:///Volumes/Set%20A/A%20&%20B%231.mov" || len(clip.Markers) != 1 {
		t.Fatalf("OTIO clip = %+v, reference = %+v", clip, ref)
	}
	m := clip.Markers[0]
	values := m.Metadata["beereview"].(map[string]any)
	if m.Schema != "Marker.2" || m.Marked.Start.Value != 215804 || m.Marked.Duration.Value != 1 ||
		m.Color != "BLUE" || values["drawing_json"] != b.Clips[0].Markers[1].DrawingJSON || values["category"] != "vfx" ||
		clip.Metadata["beereview"].(map[string]any)["rating"] != float64(4) {
		t.Fatalf("OTIO review metadata = %+v, marker = %+v", clip.Metadata, m)
	}
}

func TestFilePathRemap(t *testing.T) {
	clip := store.Clip{SourceID: "nas", Path: "smb://server/share/A.mov"}
	mappings := []PathRemap{
		{FromPrefix: "smb://server", ToPrefix: "/mnt"},
		{FromPrefix: "smb://server/share", ToPrefix: "/wrong-mount"},
		{SourceID: "nas", FromPrefix: "smb://server/share/", ToPrefix: `D:\Mounted Share`},
		{FromPrefix: "smb://server/share/A", ToPrefix: "/not-a-component"},
	}
	uri, err := fileURL(remapPath(clip, mappings))
	if err != nil || uri != "file:///D:/Mounted%20Share/A.mov" {
		t.Fatalf("remapped URI = %s, %v", uri, err)
	}
	uri, err = fileURL(`\\server\share\hello #.mov`)
	if err != nil || uri != "file://server/share/hello%20%23.mov" {
		t.Fatalf("UNC URI = %s, %v", uri, err)
	}
	uri, err = fileURL(`/Volumes/footage/literal\name.mov`)
	if err != nil || uri != "file:///Volumes/footage/literal%5Cname.mov" {
		t.Fatalf("POSIX URI = %s, %v", uri, err)
	}

	if _, err := fileURL(clip.Path); err == nil {
		t.Fatal("unmapped URL appeared to be a local file")
	}
}

func TestReviewReportsAndSVG(t *testing.T) {
	b := sampleBundle()
	b.Title = "<script>alert(1)</script>"
	m := &b.Clips[0].Markers[1]
	m.DrawingJSON = `[
		{"shape":"pen","points":[{"x":0.1,"y":0.2},{"x":0.2,"y":0.3},{"x":0.3,"y":0.4}],"color":"#33aaff","stroke_width":0.004,"label":"<mark>"},
		{"shape":"arrow","points":[{"x":0.1,"y":0.1},{"x":0.6,"y":0.5}],"color":"red"},
		{"shape":"rect","points":[{"x":0.4,"y":0.5},{"x":0.1,"y":0.2}],"color":"url(https://external.invalid)"},
		{"shape":"ellipse","points":[{"x":0.2,"y":0.2},{"x":0.6,"y":0.8}],"color":"yellow"}
	]`
	frame := image.NewRGBA(image.Rect(0, 0, 8, 4))
	frame.Set(0, 0, color.White)
	var pngBytes, jpegBytes bytes.Buffer
	if err := png.Encode(&pngBytes, frame); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpegBytes, frame, nil); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	var calls []float64
	err := ExportHTMLReport(context.Background(), &output, b, func(_ context.Context, clip store.Clip, seconds float64) ([]byte, error) {
		if clip.ID != "clip" {
			t.Fatalf("capture clip = %q", clip.ID)
		}
		calls = append(calls, seconds)
		if len(calls) == 1 {
			return jpegBytes.Bytes(), nil
		}
		return pngBytes.Bytes(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []float64{3003.0 / 30000.0, 20020.0 / 30000.0}) {
		t.Fatalf("captured frames = %v", calls)
	}
	html := output.Bytes()
	requireContains(t, html, "data:image/png;base64,", "data:image/jpeg;base64,",
		`<svg viewBox="0 0 1000 1000"`, `<polyline points="100.000,200.000 200.000,300.000 300.000,400.000"`,
		`<line x1="100.000" y1="100.000" x2="600.000" y2="500.000"`, "<polygon",
		`<rect x="100.000" y="200.000" width="300.000" height="300.000"`,
		`<ellipse cx="400.000" cy="500.000" rx="200.000" ry="300.000"`,
		"&lt;mark&gt;", "#ffe04a", "Outside the selection", "02:00:00;20")
	if bytes.Contains(html, []byte("<script>")) || bytes.Contains(html, []byte("external.invalid")) || bytes.Contains(html, []byte("ZgotmplZ")) {
		t.Fatalf("unsafe or filtered HTML:\n%s", html)
	}

	md := produce(t, ExportMarkdownReport, b)
	requireContains(t, md, "### Subclips", "### Markers", `\<script\>`, "Outside the selection")
	if bytes.Contains(md, []byte("<script>")) {
		t.Fatal("active HTML in Markdown report")
	}
	j := produce(t, ExportJSONReport, b)
	var report reviewReport
	if err := json.Unmarshal(j, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Clips) != 1 || len(report.Clips[0].Markers) != 2 ||
		report.Clips[0].Markers[1].Marker.DrawingJSON != m.DrawingJSON || report.Clips[0].Subclips[0].OutTC != "02:00:01;20" {
		t.Fatalf("JSON report = %+v", report)
	}

	output.Reset()
	failure := errors.New("capture failed")
	err = ExportHTMLReport(context.Background(), &output, b, func(context.Context, store.Clip, float64) ([]byte, error) {
		return nil, failure
	})
	if !errors.Is(err, failure) || output.Len() != 0 {
		t.Fatalf("failed capture result = %v and %d bytes", err, output.Len())
	}
	if err := ExportHTMLReport(context.Background(), &output, b, nil); err != nil || strings.Contains(output.String(), "<img") {
		t.Fatalf("frame-free report error = %v", err)
	}
}
