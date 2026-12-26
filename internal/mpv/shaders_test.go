package mpv

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

type failingColorBackend struct{ contractBackend }

func (b *failingColorBackend) Set(name string, format Format, value any) error {
	if name == "options/target-peak" && value == "203" {
		return errors.New("unsupported peak")
	}
	return b.contractBackend.Set(name, format, value)
}

func TestShaderStackPreservesPaths(t *testing.T) {
	b := &contractBackend{}
	c := NewController(b)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	paths := []string{"C:\\My shaders\\scope.glsl", "/tmp/custom:color,scope.glsl"}
	if err := c.SetGLSLShaders(paths); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetNode("options/glsl-shaders")
	if err != nil || !reflect.DeepEqual(got, []any{paths[0], paths[1]}) {
		t.Fatalf("stack = %#v, %v", got, err)
	}
	if err := c.SetGLSLShaders([]string{"bad\x00path"}); err == nil {
		t.Fatal("accepted NUL path")
	}
	got, _ = c.GetNode("options/glsl-shaders")
	if !reflect.DeepEqual(got, []any{paths[0], paths[1]}) {
		t.Fatalf("invalid path changed stack: %#v", got)
	}
	if err := c.SetGLSLShaders(nil); err != nil {
		t.Fatal(err)
	}
	got, _ = c.GetNode("options/glsl-shaders")
	if !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("clear = %#v", got)
	}
}

func TestShaderStackNativeMPV(t *testing.T) {
	lib, err := LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	c := NewNativeController(lib)
	if err := c.SetPreInitOptions(map[string]string{"vo": "null", "ao": "null"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	paths := []string{"/tmp/shader:one.glsl", "/tmp/shader,two.glsl"}
	if err := c.SetGLSLShaders(paths); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetNode("options/glsl-shaders")
	if err != nil || !reflect.DeepEqual(got, []any{paths[0], paths[1]}) {
		t.Fatalf("native shader stack = %#v, %v", got, err)
	}
}

func TestColorPipelineRestoresOptions(t *testing.T) {
	b := &contractBackend{}
	c := NewController(b)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	for k, v := range map[string]string{"tone-mapping": "auto", "target-peak": "auto"} {
		if err := c.SetString("options/"+k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.ConfigureColorPipeline(ColorPipeline{TargetPeak: math.NaN()}); err == nil {
		t.Fatal("accepted NaN")
	}
	restore, err := c.ConfigureColorPipeline(ColorPipeline{ToneMapping: "mobius", TargetPeak: 203})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := c.GetString("options/target-peak"); got != "203" {
		t.Fatalf("peak = %s", got)
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.GetString("options/target-peak"); got != "auto" {
		t.Fatalf("restored peak = %s", got)
	}
}

func TestColorPipelineRollsBackOnFailure(t *testing.T) {
	b := &failingColorBackend{}
	c := NewController(b)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	for k, v := range map[string]string{"tone-mapping": "auto", "target-peak": "auto"} {
		if err := c.SetString("options/"+k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.ConfigureColorPipeline(ColorPipeline{ToneMapping: "mobius", TargetPeak: 203}); err == nil {
		t.Fatal("expected peak setting to fail")
	}
	if got, _ := c.GetString("options/tone-mapping"); got != "auto" {
		t.Fatalf("tone mapping was not restored: %s", got)
	}
}
