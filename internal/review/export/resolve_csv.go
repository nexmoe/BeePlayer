package export

import (
	"encoding/csv"
	"io"
	"strconv"
)

// ExportResolveCSV writes the Resolve marker Edit Index columns as RFC 4180 CSV.
func ExportResolveCSV(w io.Writer, bundle ExportBundle) error {
	t, err := buildTimeline(bundle)
	if err != nil {
		return err
	}
	out := csv.NewWriter(w)
	out.UseCRLF = true
	if err := out.Write([]string{"#", "Record In", "Record Out", "Color", "Name", "Notes", "Duration", "Status", "Author"}); err != nil {
		return err
	}
	n := 0
	for _, s := range t.segments {
		for _, mark := range s.markers {
			n++
			m := mark.marker
			status := "Open"
			if m.Resolved {
				status = "Resolved"
			}
			if err := out.Write([]string{
				strconv.Itoa(n), t.rate.tc(t.start + mark.recordIn), t.rate.tc(t.start + mark.recordOut),
				resolveColor(m), markerName(m), m.Body, strconv.FormatInt(mark.recordOut-mark.recordIn, 10), status, m.Author,
			}); err != nil {
				return err
			}
		}
	}
	out.Flush()
	return out.Error()
}
