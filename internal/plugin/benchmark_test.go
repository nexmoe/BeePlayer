package plugin

import (
	"fmt"
	"testing"
)

func BenchmarkPluginLazyActivation(b *testing.B) {
	dir := b.TempDir()
	for n := range 10 {
		installV2(b, dir, fmt.Sprintf("bench.lazy%d", n), `,"activationEvents":["onWelcomeOpen"]`, `throw new Error("unexpected activation")`)
	}
	m := testManager(b, dir, InstanceOptions{})
	for _, p := range m.Plugins() {
		if err := m.PrepareInstalled(p.Manifest.Identifier); err != nil {
			b.Fatal(err)
		}
	}
	if e := m.Close(); e != nil {
		b.Fatal(e)
	}
	b.ReportAllocs()
	for b.Loop() {
		mgr, e := NewManager(dir, InstanceOptions{})
		if e != nil {
			b.Fatal(e)
		}
		if e = mgr.TriggerActivation("onPlayerOpen"); e != nil {
			b.Fatal(e)
		}
		if e = mgr.Close(); e != nil {
			b.Fatal(e)
		}
	}
}

func BenchmarkPluginDiagLog(b *testing.B) {
	d := NewDiagLog("")
	d.RegisterSecret("bench.log", "secret-value")
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		d.Record(DiagRecord{PluginID: "bench.log", Source: "js.console", Msg: fmt.Sprintf("request %d https://server/?token=secret-value", n)})
		n++
	}
}

func BenchmarkPluginStateStore(b *testing.B) {
	h := NewStateHub()
	if e := h.CreateStore("ui", nil, false); e != nil {
		b.Fatal(e)
	}
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		if e := h.Set("ui", "media.time", n); e != nil {
			b.Fatal(e)
		}
		_ = h.Get("ui", "media.time")
		n++
	}
}
