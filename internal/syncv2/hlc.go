package syncv2

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MaxClockDriftMS uint64 = 300_000

var nodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
var ErrInvalidHLC = errors.New("syncv2: invalid HLC")

type HLC struct {
	PhysicalMS uint64 `json:"physical_ms"`
	Logical    uint16 `json:"logical"`
	NodeID     string `json:"node_id"`
}

func (h HLC) Validate() error {
	if !nodePattern.MatchString(h.NodeID) {
		return ErrInvalidHLC
	}
	return nil
}

func (h HLC) String() string { return fmt.Sprintf("%016x-%04x-%s", h.PhysicalMS, h.Logical, h.NodeID) }
func (h HLC) MarshalText() ([]byte, error) {
	if err := h.Validate(); err != nil {
		return nil, err
	}
	return []byte(h.String()), nil
}

func (h *HLC) UnmarshalText(b []byte) error {
	v, err := ParseHLC(string(b))
	if err == nil {
		*h = v
	}
	return err
}

func ParseHLC(s string) (HLC, error) {
	if len(s) < 23 || len(s) > 54 || s[16] != '-' || s[21] != '-' {
		return HLC{}, ErrInvalidHLC
	}
	p, e := strconv.ParseUint(s[:16], 16, 64)
	l, e2 := strconv.ParseUint(s[17:21], 16, 16)
	h := HLC{p, uint16(l), s[22:]}
	if e != nil || e2 != nil || h.Validate() != nil || h.String() != s {
		return HLC{}, ErrInvalidHLC
	}
	return h, nil
}

func CompareHLC(a, b HLC) int {
	if n := cmp.Compare(a.PhysicalMS, b.PhysicalMS); n != 0 {
		return n
	}
	if n := cmp.Compare(a.Logical, b.Logical); n != 0 {
		return n
	}
	return strings.Compare(a.NodeID, b.NodeID)
}

func CompareRecord(a, b SyncOp) int {
	if n := CompareHLC(a.HLC, b.HLC); n != 0 {
		return n
	}
	if a.Deleted != b.Deleted {
		if a.Deleted {
			return 1
		}
		return -1
	}
	return bytes.Compare(a.Payload, b.Payload)
}

// Clock advances local time without changing remote timestamps used for LWW.
type Clock struct {
	mu     sync.Mutex
	now    func() time.Time
	last   HLC
	warned bool
}

func NewClock(nodeID string) (*Clock, error) { return NewClockWithTime(nodeID, time.Now) }
func NewClockWithTime(nodeID string, now func() time.Time) (*Clock, error) {
	if !nodePattern.MatchString(nodeID) || now == nil {
		return nil, ErrInvalidHLC
	}
	return &Clock{now: now, last: HLC{NodeID: nodeID}}, nil
}

func (c *Clock) DriftWarning() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.warned }
func (c *Clock) Now() HLC           { h, _ := c.advance(HLC{}); return h }

// Receive returns the local receive timestamp and whether this event was
// clamped. The sticky warning is also available through DriftWarning.
func (c *Clock) Receive(remote HLC) (HLC, bool) { return c.advance(remote) }
func (c *Clock) advance(r HLC) (HLC, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	wall := uint64(max(c.now().UnixMilli(), 0))
	drift := r.PhysicalMS > wall+MaxClockDriftMS
	if drift {
		r.PhysicalMS = wall + MaxClockDriftMS
		r.Logical = 0 // the remote counter belongs to a different millisecond
		c.warned = true
	}
	p := max(wall, c.last.PhysicalMS, r.PhysicalMS)
	var logical uint32
	if p == c.last.PhysicalMS {
		logical = uint32(c.last.Logical) + 1
	}
	if p == r.PhysicalMS && r.NodeID != "" {
		logical = max(logical, uint32(r.Logical)+1)
	}
	if logical > math.MaxUint16 {
		p++
		logical = 0
	}
	c.last = HLC{p, uint16(logical), c.last.NodeID}
	return c.last, drift
}
