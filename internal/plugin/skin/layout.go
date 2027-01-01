// Package skin defines the portable part of the BeePlayer UI extension contract.
package skin

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Layout is a partial preference in device-independent pixels. Zero fields
// inherit lower layers. Explicit auto asks the host to choose a side.
type Layout struct {
	Navigation    string  `json:"navigation,omitempty"`
	RailWidth     float32 `json:"railWidth,omitempty"`
	PagePadding   float32 `json:"pagePadding,omitempty"`
	ShelfGap      float32 `json:"shelfGap,omitempty"`
	PlayerSidebar string  `json:"playerSidebar,omitempty"`
}

func (l *Layout) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("layout requires an object")
	}
	type plain Layout
	var v plain
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return fmt.Errorf("layout: %w", err)
	}
	next := Layout(v)
	if err := next.Validate(); err != nil {
		return err
	}
	*l = next
	return nil
}

func (l Layout) Validate() error {
	switch l.Navigation {
	case "", "auto", "left", "right", "bottom":
	default:
		return fmt.Errorf("invalid navigation %q", l.Navigation)
	}
	switch l.PlayerSidebar {
	case "", "auto", "left", "right":
	default:
		return fmt.Errorf("invalid playerSidebar %q", l.PlayerSidebar)
	}
	for _, d := range []struct {
		name      string
		v, lo, hi float32
	}{{"railWidth", l.RailWidth, 64, 112}, {"pagePadding", l.PagePadding, 12, 48}, {"shelfGap", l.ShelfGap, 8, 48}} {
		if d.v != 0 && !(d.lo <= d.v && d.v <= d.hi) {
			return fmt.Errorf("%s must be between %g and %g DIP", d.name, d.lo, d.hi)
		}
	}
	return nil
}

func (l *Layout) Apply(v Layout) {
	if v.Navigation != "" {
		l.Navigation = v.Navigation
	}
	if v.RailWidth != 0 {
		l.RailWidth = v.RailWidth
	}
	if v.PagePadding != 0 {
		l.PagePadding = v.PagePadding
	}
	if v.ShelfGap != 0 {
		l.ShelfGap = v.ShelfGap
	}
	if v.PlayerSidebar != "" {
		l.PlayerSidebar = v.PlayerSidebar
	}
}
