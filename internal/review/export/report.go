package export

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"html/template"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/review/store"
)

// FrameCaptureFunc returns a PNG or JPEG for a media-relative position in seconds.
type FrameCaptureFunc func(ctx context.Context, clip store.Clip, timeSec float64) ([]byte, error)

// ExportHTMLReport writes a self-contained review report. Passing nil for
// capture omits frame images. Capture errors include the clip and timecode.
func ExportHTMLReport(ctx context.Context, w io.Writer, bundle ExportBundle, capture FrameCaptureFunc) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	report, err := prepareReport(bundle)
	if err != nil {
		return err
	}
	if capture != nil {
		for i := range report.Clips {
			c := &report.Clips[i]
			for j := range c.Markers {
				if err := ctx.Err(); err != nil {
					return err
				}
				m := &c.Markers[j]
				frame, err := capture(ctx, c.Clip, m.Seconds)
				if err != nil {
					return fmt.Errorf("capture %q at %s: %w", c.Name, m.Timecode, err)
				}
				drawings, err := m.Marker.Drawings()
				if err != nil {
					return fmt.Errorf("drawings for %q at %s: %w", c.Name, m.Timecode, err)
				}
				if err := m.setFrame(frame, drawings); err != nil {
					return fmt.Errorf("capture %q at %s: %w", c.Name, m.Timecode, err)
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return reportTemplate.Execute(w, report)
}

func ExportMarkdownReport(w io.Writer, bundle ExportBundle) error {
	report, err := prepareReport(bundle)
	if err != nil {
		return err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n", markdown(report.Title))
	for _, c := range report.Clips {
		fmt.Fprintf(&out, "\n## %s\n\n%s\n\nRating %d/5", markdown(c.Name), markdown(c.Clip.Path), c.Clip.Rating)
		if c.Clip.ColorLabel != "" {
			fmt.Fprintf(&out, " · %s", markdown(c.Clip.ColorLabel))
		}
		if c.Clip.Rejected {
			out.WriteString(" · Rejected")
		}
		out.WriteString("\n")
		if c.Clip.AssignedLUT != "" {
			fmt.Fprintf(&out, "\nAssigned LUT — %s\n", markdown(c.Clip.AssignedLUT))
		}
		if c.Clip.Notes != "" {
			fmt.Fprintf(&out, "\n%s\n", markdown(c.Clip.Notes))
		}
		if len(c.Subclips) > 0 {
			out.WriteString("\n### Subclips\n\n")
		}
		for _, sub := range c.Subclips {
			fmt.Fprintf(&out, "- **%s** (%s–%s)", markdown(sub.Name), markdown(sub.InTC), markdown(sub.OutTC))
			if sub.Subclip.ColorLabel != "" {
				fmt.Fprintf(&out, " · %s", markdown(sub.Subclip.ColorLabel))
			}
			if sub.Subclip.Notes != "" {
				fmt.Fprintf(&out, " — %s", markdown(sub.Subclip.Notes))
			}
			out.WriteByte('\n')
		}
		if len(c.Markers) > 0 {
			out.WriteString("\n### Markers\n\n")
		}
		for _, m := range c.Markers {
			fmt.Fprintf(&out, "- **%s** · %s · %s · %s", markdown(m.Timecode), markdown(markerName(m.Marker)),
				markdown(firstText(m.Marker.ColorLabel, "blue")), m.Status)
			if m.Marker.Author != "" {
				fmt.Fprintf(&out, " · %s", markdown(m.Marker.Author))
			}
			if m.Marker.Body != "" {
				fmt.Fprintf(&out, " — %s", markdown(m.Marker.Body))
			}
			out.WriteByte('\n')
		}
	}
	_, err = io.WriteString(w, out.String())
	return err
}

func markdown(value string) string {
	var escaped strings.Builder
	value = strings.Join(strings.Fields(value), " ")
	for _, r := range value {
		if r >= '!' && r <= '~' && !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}

func ExportJSONReport(w io.Writer, bundle ExportBundle) error {
	report, err := prepareReport(bundle)
	if err != nil {
		return err
	}
	return writeJSON(w, report)
}

type reviewReport struct {
	Version int          `json:"version"`
	Title   string       `json:"title"`
	Clips   []reportClip `json:"clips"`
}

type reportClip struct {
	Name     string          `json:"name"`
	Clip     store.Clip      `json:"clip"`
	Subclips []reportSubclip `json:"subclips"`
	Markers  []reportMarker  `json:"markers"`
}

type reportSubclip struct {
	Name    string        `json:"name"`
	InTC    string        `json:"in_timecode"`
	OutTC   string        `json:"out_timecode"`
	Subclip store.Subclip `json:"subclip"`
}

type reportMarker struct {
	Timecode string       `json:"timecode"`
	Seconds  float64      `json:"seconds"`
	Status   string       `json:"status"`
	Marker   store.Marker `json:"marker"`
	FrameURL template.URL `json:"-"`
	Overlay  []svgDrawing `json:"-"`
}

func prepareReport(bundle ExportBundle) (reviewReport, error) {
	rate, err := bundleRate(bundle)
	if err != nil {
		return reviewReport{}, err
	}
	report := reviewReport{Version: 1, Title: bundleTitle(bundle), Clips: make([]reportClip, 0, len(bundle.Clips))}
	for _, entry := range bundle.Clips {
		clipRate, err := mediaRate(entry.Clip, rate)
		if err != nil {
			return reviewReport{}, err
		}
		start, err := clipRate.parseTC(entry.Clip.StartTC)
		if err != nil {
			return reviewReport{}, err
		}
		c := reportClip{
			Name: mediaName(entry.Clip.Path), Clip: entry.Clip,
			Subclips: make([]reportSubclip, 0, len(entry.Subclips)), Markers: make([]reportMarker, 0, len(entry.Markers)),
		}
		for _, sub := range entry.Subclips {
			in, out, err := subclipRange(sub, clipRate)
			if err != nil {
				return reviewReport{}, err
			}
			c.Subclips = append(c.Subclips, reportSubclip{
				Name: firstText(sub.Name, c.Name), InTC: clipRate.tc(start + in), OutTC: clipRate.tc(start + out), Subclip: sub,
			})
		}
		markers, err := sourceMarkers(entry, clipRate)
		if err != nil {
			return reviewReport{}, err
		}
		for _, m := range markers {
			status := "Open"
			if m.marker.Resolved {
				status = "Resolved"
			}
			c.Markers = append(c.Markers, reportMarker{
				Timecode: clipRate.tc(start + m.in), Marker: m.marker, Status: status,
				Seconds: float64(m.in*clipRate.den) / float64(clipRate.num),
			})
		}
		report.Clips = append(report.Clips, c)
	}
	return report, nil
}

type svgDrawing struct {
	Kind, Points, Head, Color, Stroke, Label, LabelX, LabelY, Anchor string
	X, Y, Width, Height, CX, CY, RX, RY, X2, Y2                      string
}

var svgColor = regexp.MustCompile(`^(?:#[a-fA-F0-9]{3,4}|#[a-fA-F0-9]{6}|#[a-fA-F0-9]{8}|[a-zA-Z]{1,32})$`)

func (m *reportMarker) setFrame(data []byte, drawings []store.VectorDrawing) error {
	_, typ, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if typ != "png" && typ != "jpeg" {
		return fmt.Errorf("frame must be PNG or JPEG")
	}
	// The media type comes from the image decoder and the bytes are base64.
	m.FrameURL = template.URL("data:image/" + typ + ";base64," + base64.StdEncoding.EncodeToString(data))
	for _, drawing := range drawings {
		m.Overlay = append(m.Overlay, svgShape(drawing))
	}
	return nil
}

func svgShape(d store.VectorDrawing) svgDrawing {
	scaled := func(n float64) string { return strconv.FormatFloat(n*1000, 'f', 3, 64) }
	point := func(p store.Point) string { return scaled(p.X) + "," + scaled(p.Y) }
	a, b := d.Points[0], d.Points[len(d.Points)-1]
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	width, height := math.Abs(a.X-b.X), math.Abs(a.Y-b.Y)
	color := d.Color
	if !svgColor.MatchString(color) {
		color = "#ffe04a"
	}
	stroke := d.StrokeWidth
	if stroke == 0 {
		stroke = 0.004
	}
	item := svgDrawing{Kind: string(d.Shape), Color: color, Stroke: scaled(stroke), Label: d.Label,
		LabelX: scaled(min(0.992, max(0.008, a.X))), LabelY: scaled(max(0.034, a.Y-0.012)),
		Anchor: "start"}
	if a.X > 0.7 {
		item.Anchor = "end"
	}
	switch d.Shape {
	case store.ShapePen:
		points := make([]string, 0, len(d.Points))
		for _, p := range d.Points {
			points = append(points, point(p))
		}
		item.Points = strings.Join(points, " ")
	case store.ShapeArrow:
		item.X, item.Y, item.X2, item.Y2 = scaled(a.X), scaled(a.Y), scaled(b.X), scaled(b.Y)
		distance := math.Hypot(b.X-a.X, b.Y-a.Y)
		if distance > 0 {
			dx, dy := (b.X-a.X)/distance, (b.Y-a.Y)/distance
			size := min(distance, max(0.016, stroke*4))
			baseX, baseY := b.X-dx*size, b.Y-dy*size
			wing := size / 2
			item.Head = strings.Join([]string{point(b),
				point(store.Point{X: baseX - dy*wing, Y: baseY + dx*wing}),
				point(store.Point{X: baseX + dy*wing, Y: baseY - dx*wing})}, " ")
		}
	case store.ShapeRect:
		item.X, item.Y, item.Width, item.Height = scaled(x), scaled(y), scaled(width), scaled(height)
	case store.ShapeEllipse:
		item.CX, item.CY, item.RX, item.RY = scaled(x+width/2), scaled(y+height/2), scaled(width/2), scaled(height/2)
	}
	return item
}

var reportTemplate = template.Must(template.New("review").Funcs(template.FuncMap{"markerName": markerName}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<style>
:root{color-scheme:light dark;font:16px/1.5 system-ui,sans-serif}
body{max-width:62rem;margin:0 auto;padding:1rem}
section{border-top:1px solid GrayText;margin-top:2rem}
h1,h2,p,li{overflow-wrap:anywhere}
.note{white-space:pre-wrap}
.frame{position:relative;max-width:100%;margin:.75rem 0 1.5rem}
.frame img{display:block;width:100%;height:auto}
.frame svg{position:absolute;inset:0;width:100%;height:100%;pointer-events:none}
.frame text{font:24px system-ui,sans-serif;paint-order:stroke;stroke:#000;stroke-width:3px}
</style>
</head>
<body>
<main>
<h1>{{.Title}}</h1>
{{range .Clips}}
<section>
<h2>{{.Name}}</h2>
<p>{{.Clip.Path}}</p>
<p>Rating {{.Clip.Rating}}/5{{with .Clip.ColorLabel}} · {{.}}{{end}}{{if .Clip.Rejected}} · Rejected{{end}}</p>
{{with .Clip.AssignedLUT}}<p>Assigned LUT — {{.}}</p>{{end}}
{{with .Clip.Notes}}<p class="note">{{.}}</p>{{end}}
{{if .Subclips}}<h3>Subclips</h3><ul>
{{range .Subclips}}<li><strong>{{.Name}}</strong> · {{.InTC}}–{{.OutTC}}{{with .Subclip.ColorLabel}} · {{.}}{{end}}{{with .Subclip.Notes}}<br>{{.}}{{end}}</li>{{end}}
</ul>{{end}}
{{if .Markers}}<h3>Markers</h3><ol>
{{range .Markers}}
<li>
<strong>{{.Timecode}}</strong> · {{markerName .Marker}} · {{.Status}}{{with .Marker.ColorLabel}} · {{.}}{{end}}{{with .Marker.Author}} · {{.}}{{end}}
{{with .Marker.Body}}<p class="note">{{.}}</p>{{end}}
{{if .FrameURL}}<figure class="frame">
<img src="{{.FrameURL}}" alt="Captured frame at {{.Timecode}}">
{{if .Overlay}}<svg viewBox="0 0 1000 1000" preserveAspectRatio="none" aria-label="Review drawings" role="img" xmlns="http://www.w3.org/2000/svg">
{{range .Overlay}}
<g fill="none" stroke="{{.Color}}" stroke-width="{{.Stroke}}" stroke-linecap="round" stroke-linejoin="round">
{{if eq .Kind "pen"}}<polyline points="{{.Points}}"/>
{{else if eq .Kind "arrow"}}<line x1="{{.X}}" y1="{{.Y}}" x2="{{.X2}}" y2="{{.Y2}}"/>{{if .Head}}<polygon points="{{.Head}}" fill="{{.Color}}" stroke="none"/>{{end}}
{{else if eq .Kind "rect"}}<rect x="{{.X}}" y="{{.Y}}" width="{{.Width}}" height="{{.Height}}"/>
{{else if eq .Kind "ellipse"}}<ellipse cx="{{.CX}}" cy="{{.CY}}" rx="{{.RX}}" ry="{{.RY}}"/>{{end}}
</g>
{{if .Label}}<text x="{{.LabelX}}" y="{{.LabelY}}" text-anchor="{{.Anchor}}" fill="{{.Color}}">{{.Label}}</text>{{end}}
{{end}}
</svg>{{end}}
</figure>{{end}}
</li>
{{end}}
</ol>{{end}}
</section>
{{end}}
</main>
</body>
</html>
`))
