package extman

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestOptionalDecoderRouting(t *testing.T) {
	r := NewDecoderRegistry()
	if _, ok := r.Probe("shot.braw"); ok {
		t.Fatal("selected an uninstalled helper")
	}
	dir := t.TempDir()
	braw := DecoderDescriptor{ID: DecoderBRAW, ABI: DecoderABI, Executable: filepath.Join(dir, "braw"),
		Capabilities: DecoderCapabilities{Extensions: []string{".braw"}, Audio: true, Seek: true}}
	seq := DecoderDescriptor{ID: DecoderSeq, ABI: DecoderABI, Executable: filepath.Join(dir, "sequence"),
		Capabilities: DecoderCapabilities{Extensions: []string{".exr", ".dpx"}, Sequence: true, Seek: true}}
	for _, d := range []DecoderDescriptor{braw, seq} {
		if err := r.Register(d); err != nil {
			t.Fatal(err)
		}
		if err := r.Register(d); !errors.Is(err, fs.ErrExist) {
			t.Fatal("duplicate descriptor", err)
		}
		runner, err := d.NewRunner()
		if err != nil {
			t.Fatal(err)
		}
		if !runner.opts.Loopback || runner.opts.Executable != d.Executable || runner.current != nil {
			t.Fatal("invalid or eager decoder runner")
		}
		if err := runner.Close(); err != nil {
			t.Fatal(err)
		}
	}
	seq.Capabilities.Extensions[0] = ".mov"
	for path, want := range map[string]string{
		"Reel 1/Take.BRAW": DecoderBRAW, "shot.%04d.exr": DecoderSeq, "shot.####.DPX": DecoderSeq,
		"shot.%d.exr": DecoderSeq, "shot.exr": "", "shot.001.dpx": "", "shot.%04d.mov": "",
		"shot.braw.bak": "", "https://example.org/a.braw": "", "bad\x00.braw": "", "": ""} {
		got, ok := r.Probe(path)
		if ok != (want != "") || got.ID != want {
			t.Errorf("%s = %+v, %v", path, got, ok)
		}
		if ok {
			got.Capabilities.Extensions[0] = ".other"
			again, _ := r.Probe(path)
			if again.Capabilities.Extensions[0] == ".other" {
				t.Fatal("probe returned mutable registry state")
			}
		}
	}
	conflict := seq
	conflict.ID = "beeplayer.ext.decoder-other"
	if err := r.Register(conflict); !errors.Is(err, fs.ErrExist) {
		t.Fatal("accepted conflict", err)
	}
	if _, ok := r.Probe("file.%d.mov"); ok {
		t.Fatal("partial registration")
	}
}

func TestDecoderValidation(t *testing.T) {
	d := DecoderDescriptor{ID: DecoderBRAW, ABI: DecoderABI, Executable: filepath.Join(t.TempDir(), "braw"),
		Capabilities: DecoderCapabilities{Extensions: []string{".braw"}}}
	for _, change := range []func(*DecoderDescriptor){
		func(v *DecoderDescriptor) { v.ID = YTDLP },
		func(v *DecoderDescriptor) { v.ID = DecoderSeq },
		func(v *DecoderDescriptor) { v.ABI++ },
		func(v *DecoderDescriptor) { v.Executable = "relative" },
		func(v *DecoderDescriptor) { v.Executable += "\x00" },
		func(v *DecoderDescriptor) { v.Capabilities.Sequence = true },
		func(v *DecoderDescriptor) { v.Capabilities.Extensions = nil },
		func(v *DecoderDescriptor) { v.Capabilities.Extensions = []string{".mp4"} },
		func(v *DecoderDescriptor) {
			v.ID = "beeplayer.ext.decoder-raw"
			v.Capabilities.Extensions = []string{".raw", ".raw"}
		},
		func(v *DecoderDescriptor) {
			v.ID = "beeplayer.ext.decoder-raw"
			v.Capabilities.Extensions = []string{"../raw"}
		},
	} {
		bad := d
		change(&bad)
		if _, err := bad.NewRunner(); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("invalid descriptor %+v: %v", bad, err)
		}
	}
}
