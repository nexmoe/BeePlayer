package wlbridge

import (
	"encoding/binary"
	"testing"
)

func TestWireHeader(t *testing.T) {
	original := Message{ObjectID: 8, Opcode: 3, Payload: []byte{1, 2, 3, 4}}
	data, err := original.marshal()
	if err != nil {
		t.Fatal(err)
	}
	id, opcode, size, err := parseHeader(data[:HeaderSize])
	if err != nil || id != 8 || opcode != 3 || size != 12 {
		t.Fatalf("header %d %d %d %v", id, opcode, size, err)
	}
	for _, size := range []uint32{0, 7, 9, 65535} {
		binary.NativeEndian.PutUint32(data[4:], size<<16)
		if _, _, _, err := parseHeader(data[:8]); err == nil {
			t.Errorf("accepted size %d", size)
		}
	}
	if _, err := (Message{ObjectID: 1, Payload: []byte{1}}).marshal(); err == nil {
		t.Fatal("accepted unaligned payload")
	}
	if _, err := (Message{ObjectID: 0}).marshal(); err == nil {
		t.Fatal("accepted object zero")
	}
}

func TestObjectMapLifetime(t *testing.T) {
	var m ObjectMap
	if err := m.Bind(1, 10); err != nil {
		t.Fatal(err)
	}
	if err := m.Bind(1, 11); err == nil {
		t.Fatal("accepted duplicate client ID")
	}
	if err := m.Bind(2, 10); err == nil {
		t.Fatal("accepted duplicate upstream ID")
	}
	if got, ok := m.Upstream(1); !ok || got != 10 {
		t.Fatalf("upstream %d %v", got, ok)
	}
	if got, ok := m.Client(10); !ok || got != 1 {
		t.Fatalf("client %d %v", got, ok)
	}
	if !m.Remove(1) || m.Remove(1) {
		t.Fatal("incorrect removal")
	}
	if _, ok := m.Client(10); ok {
		t.Fatal("reverse mapping survived removal")
	}
	if err := m.Bind(1, 10); err != nil {
		t.Fatalf("ID reuse after delete: %v", err)
	}
}

func TestCapabilityGating(t *testing.T) {
	full := Capabilities{CompositorVersion: 4, SubcompositorVersion: 1, DMABufVersion: 4, ColorManagerVersion: 1, ParentSurfaceAvailable: true, PQ: true, BT2020: true, MasteringLuminance: true}
	if err := full.SDR(); err != nil {
		t.Fatal(err)
	}
	if err := full.HDR(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Capabilities){
		func(c *Capabilities) { c.CompositorVersion = 0 },
		func(c *Capabilities) { c.SubcompositorVersion = 0 },
		func(c *Capabilities) { c.DMABufVersion = 2 },
		func(c *Capabilities) { c.ParentSurfaceAvailable = false },
	} {
		v := full
		mutate(&v)
		if v.SDR() == nil || v.HDR() == nil {
			t.Fatalf("accepted insufficient subsurface capabilities: %+v", v)
		}
	}
	for _, mutate := range []func(*Capabilities){
		func(c *Capabilities) { c.ColorManagerVersion = 0 },
		func(c *Capabilities) { c.PQ = false },
		func(c *Capabilities) { c.BT2020 = false },
		func(c *Capabilities) { c.MasteringLuminance = false },
	} {
		v := full
		mutate(&v)
		if v.SDR() != nil || v.HDR() == nil {
			t.Fatalf("incorrect SDR/HDR gating: %+v", v)
		}
	}
}
