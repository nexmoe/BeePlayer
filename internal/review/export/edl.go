package export

import (
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/review/store"
)

// ExportEDL writes a CMX 3600 cut list with review markers in event comments.
func ExportEDL(w io.Writer, bundle ExportBundle) error {
	t, err := buildTimeline(bundle)
	if err != nil {
		return err
	}
	if len(t.segments) > 999 {
		return fmt.Errorf("CMX 3600 supports up to 999 events per EDL")
	}
	var out strings.Builder
	edlHeader(&out, t)
	for i, s := range t.segments {
		a := t.assets[s.asset]
		track := "V"
		if !a.hasVideo {
			track = "A"
		}
		edlEvent(&out, i+1, reelName(a), track, a.rate.tc(a.start+s.in), a.rate.tc(a.start+s.out),
			t.rate.tc(t.start+s.recordIn), t.rate.tc(t.start+s.recordOut))
		fmt.Fprintf(&out, "* FROM CLIP NAME: %s\n", edlText(a.name))
		if s.notes != "" {
			fmt.Fprintf(&out, "* COMMENT: %s\n", edlText(s.notes))
		}
		for _, mark := range s.markers {
			fmt.Fprintf(&out, "* COMMENT: %s %s\n", t.rate.tc(t.start+mark.recordIn), edlText(firstText(mark.marker.Body, markerName(mark.marker))))
			edlMarker(&out, mark)
		}
		out.WriteByte('\n')
	}
	_, err = io.WriteString(w, out.String())
	return err
}

// ExportResolveMarkersEDL writes a separate EDL for Resolve's timeline marker
// import. Each event's record in point is the exact marker position.
func ExportResolveMarkersEDL(w io.Writer, bundle ExportBundle) error {
	t, err := buildTimeline(bundle)
	if err != nil {
		return err
	}
	var out strings.Builder
	edlHeader(&out, t)
	n := 0
	for _, s := range t.segments {
		for _, mark := range s.markers {
			n++
			if n > 999 {
				return fmt.Errorf("CMX 3600 supports up to 999 events per EDL")
			}
			in, end := t.rate.tc(t.start+mark.recordIn), t.rate.tc(t.start+mark.recordOut)
			edlEvent(&out, n, "001", "V", in, end, in, end)
			edlMarker(&out, mark)
			out.WriteByte('\n')
		}
	}
	_, err = io.WriteString(w, out.String())
	return err
}

func edlHeader(out io.Writer, t timeline) {
	mode := "NON-DROP FRAME"
	if t.rate.drop != 0 {
		mode = "DROP FRAME"
	}
	fmt.Fprintf(out, "TITLE: %s\nFCM: %s\n\n", edlText(t.title), mode)
}

func edlEvent(out io.Writer, n int, reel, track, srcIn, srcOut, recIn, recOut string) {
	fmt.Fprintf(out, "%03d  %-8s %-5s C        %s %s %s %s\n", n, reel, track, srcIn, srcOut, recIn, recOut)
}

func edlMarker(out io.Writer, mark placedMarker) {
	text := strings.ReplaceAll(edlText(firstText(mark.marker.Body, markerName(mark.marker))), "|", "/")
	fmt.Fprintf(out, " |C:ResolveColor%s |M:%s |D:%d\n", resolveColor(mark.marker), text, mark.recordOut-mark.recordIn)
}

func edlText(value string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\x00", "").Replace(value)
}

func reelName(a asset) string {
	value := firstText(a.clip.ReelName, strings.TrimSuffix(a.name, path.Ext(a.name)))
	var reel strings.Builder
	for _, c := range strings.ToUpper(value) {
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			reel.WriteRune(c)
		}
		if reel.Len() == 8 {
			break
		}
	}
	return firstText(reel.String(), "AX")
}

func resolveColor(m store.Marker) string {
	switch strings.ToLower(m.ColorLabel) {
	case "red":
		return "Red"
	case "yellow":
		return "Yellow"
	case "green":
		return "Green"
	case "purple":
		return "Purple"
	case "pink":
		return "Pink"
	case "cyan":
		return "Cyan"
	case "orange":
		return "Orange"
	default:
		return "Blue"
	}
}
