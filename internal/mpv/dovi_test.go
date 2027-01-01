package mpv

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type rpuWriter struct {
	data  []byte
	count int
}

func (w *rpuWriter) bits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.count%8 == 0 {
			w.data = append(w.data, 0)
		}
		w.data[len(w.data)-1] |= byte(v>>i&1) << uint(7-w.count%8)
		w.count++
	}
}
func (w *rpuWriter) ue(v uint64) {
	v++
	n := 0
	for x := v; x > 1; x >>= 1 {
		n++
	}
	w.bits(0, n)
	w.bits(v, n+1)
}
func (w *rpuWriter) coeff(v uint64) { w.ue(0); w.bits(v, 13) }

func syntheticRPU(profile int, fel bool) []byte {
	w := &rpuWriter{}
	w.bits(2, 6)
	w.bits(0, 11)
	if profile == 5 {
		w.bits(0, 4)
	} else {
		w.bits(1, 4)
	}
	w.bits(0, 4)
	w.bits(1, 1)
	w.bits(0, 1)
	w.bits(0, 2)
	w.ue(13)
	w.bits(0, 2)
	if profile == 5 {
		w.bits(1, 1)
	} else {
		w.bits(0, 1)
	}
	w.ue(2)
	w.ue(2)
	if profile == 7 {
		w.ue(4)
	} else {
		w.ue(2)
	}
	w.bits(0, 1)
	w.bits(0, 3)
	if profile == 4 || profile == 7 {
		w.bits(1, 1)
		w.bits(0, 1)
	} else {
		w.bits(0, 1)
		w.bits(1, 1)
	}
	w.bits(0, 1)
	w.bits(0, 1)
	if profile == 7 {
		w.ue(0)
		w.ue(0)
		w.ue(0)
		for i := 0; i < 3; i++ {
			w.ue(0)
			w.bits(0, 10)
			w.bits(1023, 10)
		}
		w.bits(0, 3)
		w.bits(0, 10)
		w.bits(1023, 10)
		w.ue(0)
		w.ue(0)
		for i := 0; i < 3; i++ {
			w.ue(0)
			w.ue(0)
			w.bits(0, 1)
			w.coeff(0)
			w.coeff(0)
		}
		for i := 0; i < 3; i++ {
			w.bits(0, 10)
			w.coeff(0)
			if fel && i == 0 {
				w.coeff(1)
			} else {
				w.coeff(0)
			}
			w.coeff(0)
		}
	}
	out := []byte{0, 0, 0, 1, 0x7c, 1, 0x19}
	zeros := 0
	for _, b := range w.data {
		if zeros >= 2 && b <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		out = append(out, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

func TestScanDoviProfiles(t *testing.T) {
	for _, tc := range []struct {
		profile int
		fel     bool
		el      string
	}{
		{4, false, ""}, {5, false, ""}, {7, true, "FEL"}, {7, false, "MEL"}, {8, false, ""},
	} {
		data := syntheticRPU(tc.profile, tc.fel)
		got, err := ScanDovi(bytes.NewReader(data), int64(len(data)))
		if err != nil || got.Profile != tc.profile || got.EL != tc.el {
			t.Errorf("profile %d %s: %+v %v", tc.profile, tc.el, got, err)
		}
	}
	got, err := ScanDovi(bytes.NewReader([]byte("ordinary video")), 14)
	if err != nil || got.Profile != 0 {
		t.Fatalf("non-DV = %+v %v", got, err)
	}
	data := syntheticRPU(5, false)
	got, err = ScanDovi(bytes.NewReader(data), 4)
	if err != nil || got.Profile != 0 {
		t.Fatalf("bounded scan = %+v %v", got, err)
	}
	if _, err = ScanDovi(bytes.NewReader(data), 0); err == nil {
		t.Fatal("accepted zero limit")
	}
	container := append([]byte("container header and length fields"), syntheticRPU(8, false)...)
	got, err = ScanDovi(bytes.NewReader(container), int64(len(container)))
	if err != nil || got.Profile != 8 {
		t.Fatalf("container byte stream = %+v %v", got, err)
	}
}

func TestScanDoviTransportPackets(t *testing.T) {
	for _, size := range []int{188, 192} {
		payload := syntheticRPU(7, true)
		var data []byte
		for i := 0; i < 3; i++ {
			p := bytes.Repeat([]byte{0xff}, 188)
			p[0], p[1], p[2], p[3] = 0x47, 0, 0x42, byte(0x30|i)
			var part []byte
			if i == 0 {
				part = payload[:len(payload)/2]
			} else if i == 1 {
				part = payload[len(payload)/2:]
			}
			p[4] = byte(183 - len(part))
			p[5] = 0
			copy(p[188-len(part):], part)
			if size == 192 {
				data = append(data, 0, 0, 0, 0)
			}
			data = append(data, p...)
		}
		got, err := ScanDovi(bytes.NewReader(data), int64(len(data)))
		if err != nil || got.Profile != 7 || got.EL != "FEL" {
			t.Errorf("%d-byte packets = %+v %v", size, got, err)
		}
	}
}

func TestTransportPESHeaderAcrossPackets(t *testing.T) {
	packet := func(payload []byte, first bool, counter byte) []byte {
		p := bytes.Repeat([]byte{0xff}, 188)
		p[0], p[1], p[2], p[3] = 0x47, 0, 0x42, 0x30|counter
		if first {
			p[1] |= 0x40
		}
		p[4] = byte(183 - len(payload))
		p[5] = 0
		copy(p[188-len(payload):], payload)
		return p
	}
	pes := []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0, 0}
	rpu := syntheticRPU(7, true)
	var data []byte
	data = append(data, packet(pes[:5], true, 0)...)
	data = append(data, packet(append(append([]byte{}, pes[5:]...), rpu[:len(rpu)/2]...), false, 1)...)
	data = append(data, packet(rpu[len(rpu)/2:], false, 2)...)
	got, err := ScanDovi(bytes.NewReader(data), int64(len(data)))
	if err != nil || got.Profile != 7 || got.EL != "FEL" {
		t.Fatalf("split PES header = %+v %v", got, err)
	}
	// A missing packet must not allow bytes from opposite sides of the gap to
	// form a synthetic RPU header.
	data = nil
	data = append(data, packet(rpu[:8], false, 0)...)
	data = append(data, packet(rpu[8:], false, 2)...)
	data = append(data, packet(nil, false, 3)...)
	got, err = ScanDovi(bytes.NewReader(data), int64(len(data)))
	if err != nil || got.Profile != 0 {
		t.Fatalf("discontinuous PES = %+v %v", got, err)
	}
}

type doviErrorReader struct{}

func (doviErrorReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func TestScanDoviReadError(t *testing.T) {
	if _, err := ScanDovi(doviErrorReader{}, 64); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("read error = %v", err)
	}
}

func TestScanDoviConfigurationAndLayer(t *testing.T) {
	// Given a P7 configuration record followed by a matching FEL RPU,
	box := make([]byte, 32)
	copy(box, []byte{0, 0, 0, 32, 'd', 'v', 'c', 'C', 1, 0, 14, 55, 96})
	// When a scan reads both sources,
	data := append(box, syntheticRPU(7, true)...)
	got, err := ScanDovi(bytes.NewReader(data), int64(len(data)))
	// Then the RPU supplies the layer and the configuration supplies level and base compatibility.
	if err != nil || got.Profile != 7 || got.EL != "FEL" || got.Level != 6 || got.Compatibility != 6 {
		t.Fatalf("configuration plus RPU = %+v %v", got, err)
	}
}
