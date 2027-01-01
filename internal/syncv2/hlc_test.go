package syncv2

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHLC(t *testing.T) {
	t.Run("user merges concurrent edits from devices two hours apart", func(t *testing.T) {
		// Given two distinct wall clocks and edits to the same entity
		now := time.UnixMilli(1700000000000)
		slow, err := NewClockWithTime("slow", func() time.Time { return now.Add(-time.Hour) })
		if err != nil {
			t.Fatal(err)
		}
		fast, err := NewClockWithTime("fast", func() time.Time { return now.Add(time.Hour) })
		if err != nil {
			t.Fatal(err)
		}
		a, b := SyncOp{HLC: slow.Now()}, SyncOp{HLC: fast.Now()}
		// When each device sees the other's edit
		before := a.HLC.PhysicalMS
		got, warn := slow.Receive(b.HLC)
		_, otherWarn := fast.Receive(a.HLC)
		// Then only the forward jump is clamped and both agree on the winner
		if !warn || otherWarn || got.PhysicalMS != before+300000 || !slow.DriftWarning() {
			t.Fatalf("drift: %v %v %v", got, warn, otherWarn)
		}
		if CompareRecord(a, b) >= 0 || CompareRecord(b, a) <= 0 || CompareHLC(slow.Now(), got) <= 0 {
			t.Fatal("non-monotonic merge")
		}
	})
	t.Run("user keeps a deletion when two timestamps match", func(t *testing.T) {
		// Given two conflicting values at an identical timestamp
		a := SyncOp{HLC: HLC{42, 1, "tv-a"}, Payload: json.RawMessage("1")}
		b := a
		b.Payload = json.RawMessage("2")
		// When a tombstone arrives
		del := a
		del.Deleted = true
		// Then all clients order the values and tombstone identically
		if CompareRecord(a, b) >= 0 || CompareRecord(del, b) <= 0 || CompareRecord(b, del) >= 0 {
			t.Fatal("tie ordering")
		}
	})
	t.Run("user rejects malformed remote timestamps", func(t *testing.T) {
		// Given the canonical encoding
		good := "00000000000000af-0001-x_y-z"
		// When parsing a remote value
		v, err := ParseHLC(good)
		// Then only exact lowercase encodings with a valid node survive
		if err != nil || v.String() != good {
			t.Fatal(v, err)
		}
		for _, s := range []string{"", good[1:], strings.ToUpper(good), good[:22], good[:22] + "_x", good[:22] + strings.Repeat("x", 33), good + "\n", "00000000000000fg-0001-x"} {
			if _, err := ParseHLC(s); err == nil {
				t.Errorf("accepted %q", s)
			}
		}
	})
}

func TestLogicalClock(t *testing.T) {
	t.Run("user keeps ordering when the wall clock rolls back or a logical counter fills", func(t *testing.T) {
		// Given a wall clock and the exact allowed drift boundary
		now := time.UnixMilli(20)
		c, err := NewClockWithTime("a", func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		// When the last event at a millisecond uses the largest logical value
		got, warn := c.Receive(HLC{300020, 65535, "b"})
		now = time.UnixMilli(10)
		// Then the clock carries into the next millisecond without wrapping
		if warn || got != (HLC{300021, 0, "a"}) || CompareHLC(got, c.Now()) >= 0 {
			t.Fatal(got, warn)
		}
		if _, err := NewClock("Not-A-Node"); err == nil {
			t.Fatal("invalid node accepted")
		}
		if _, err := json.Marshal(HLC{}); err == nil {
			t.Fatal("invalid HLC serialized")
		}
	})
}
