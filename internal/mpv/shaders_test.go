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

type reviewBackend struct {
	contractBackend
	commands [][]string
	fail     string
}

func (b *reviewBackend) Command(args []string, id uint64, async bool) error {
	b.commands = append(b.commands, args)
	return b.contractBackend.Command(args, id, async)
}

func (b *reviewBackend) Set(name string, f Format, value any) error {
	if name == b.fail {
		return errors.New("failed to set " + name)
	}
	return b.contractBackend.Set(name, f, value)
}

func reviewController(t *testing.T) (*Controller, *reviewBackend) {
	t.Helper()
	b := &reviewBackend{}
	c := NewController(b)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Shutdown)
	return c, b
}

func TestReviewVideoOptions(t *testing.T) {
	c, b := reviewController(t)
	const lut = "C:\\LUTs\\studio,709.cube"
	if err := c.SetImageLUT(lut); err != nil {
		t.Fatal(err)
	}
	if err := c.SetImageLUT("bad\x00lut"); err == nil {
		t.Fatal("accepted NUL")
	}
	if got, err := c.GetString("options/image-lut"); err != nil || got != lut {
		t.Fatalf("LUT = %q, %v", got, err)
	}
	if err := c.ClearImageLUT(); err != nil {
		t.Fatal(err)
	}
	if got, err := c.GetString("options/image-lut"); err != nil || got != "" {
		t.Fatalf("clear = %q, %v", got, err)
	}
	for _, mode := range []string{"auto", "full", "limited"} {
		if err := c.SetVideoRange(mode); err != nil {
			t.Fatal(err)
		}
		if got, err := c.GetString("options/video-output-levels"); err != nil || got != mode {
			t.Errorf("range = %q, %v", got, err)
		}
	}
	if err := c.SetVideoRange("tv"); err == nil {
		t.Fatal("accepted invalid range")
	}
	check := func(zoom, x, y float64) {
		t.Helper()
		for name, want := range map[string]float64{"video-zoom": zoom, "video-pan-x": x, "video-pan-y": y} {
			if got, err := c.GetDouble(name); err != nil || got != want {
				t.Errorf("%s = %v, %v, want %v", name, got, err, want)
			}
		}
	}
	if err := c.SetPixelZoom(4, 0.1, -0.2); err != nil {
		t.Fatal(err)
	}
	for _, v := range [][3]float64{{0, 0, 0}, {-1, 0, 0}, {math.NaN(), 0, 0}, {1, math.Inf(1), 0}, {1, 0, math.NaN()}} {
		if err := c.SetPixelZoom(v[0], v[1], v[2]); err == nil {
			t.Error("accepted invalid zoom", v)
		}
	}
	check(2, 0.1, -0.2)
	if err := c.SetPixelZoom(1e20, 10, -10); err != nil {
		t.Fatal(err)
	}
	check(5, 0.5, -0.5)
	if err := c.ResetPixelZoom(); err != nil {
		t.Fatal(err)
	}
	check(0, 0, 0)
	b.fail = "video-pan-x"
	if c.SetPixelZoom(1, 0, 0) == nil {
		t.Fatal("ignored pan error")
	}
}

func TestReviewStepFrame(t *testing.T) {
	c, b := reviewController(t)
	for _, delta := range []int{0, 1, -1, 6, -3} {
		if err := c.StepFrame(delta); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.StepFrame(math.MinInt); err == nil {
		t.Fatal("accepted overflowing frame count")
	}
	want := [][]string{{"frame-step"}, {"frame-back-step"}, {"frame-step", "6"}, {"frame-step", "-3", "seek"}}
	if !reflect.DeepEqual(b.commands, want) {
		t.Fatalf("frame commands = %v", b.commands)
	}
}

func TestReviewSoloRouting(t *testing.T) {
	c, b := reviewController(t)
	for _, tc := range []struct {
		n          int
		solo, mute uint32
		want       string
	}{
		{8, 4, 0, "c0=c2|c1=c2"},
		{8, 12, 0, "c0=c2|c1=c3"},
		{4, 6, 2, "c0=c2|c1=c2"},
		{4, 0, 1, "c0=c2|c1<c1+c3"},
		{4, 3, 3, "c0=0*c0|c1=0*c0"},
		{32, 1 << 31, 0, "c0=c31|c1=c31"},
	} {
		if err := c.SetChannelSolo(tc.n, tc.solo, tc.mute); err != nil {
			t.Fatal(err)
		}
		want := []string{"af", "add", "@bee-chsolo:lavfi=[pan=stereo|" + tc.want + "]"}
		if got := b.commands[len(b.commands)-1]; !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	for _, n := range []int{0, 33, 1} {
		if c.SetChannelSolo(n, 2, 0) == nil || c.SetChannelSolo(n, 0, 2) == nil {
			t.Fatalf("invalid channels/masks accepted for %d", n)
		}
	}
	if err := c.SetChannelSolo(2, 0, 0); err != nil {
		t.Fatal(err)
	}
	if got := b.commands[len(b.commands)-1]; !reflect.DeepEqual(got, []string{"af", "remove", "@bee-chsolo"}) {
		t.Fatal(got)
	}
}

func TestReviewExternalCompare(t *testing.T) {
	c, b := reviewController(t)
	const files, graph = "options/external-files", "options/lavfi-complex"
	const clip, filter = "C:\\shots,A:B.mov", "[vid1][vid2]hstack[vo]"
	if err := c.SetString(graph, "[aid1]anull[ao]"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetNode(files, []any{"music.wav"}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetExternalCompareFile(clip, filter); err != nil {
		t.Fatal(err)
	}
	for _, input := range [][2]string{{"", filter}, {clip, ""}, {"oops\x00", filter}, {clip, "bad\x00graph"}} {
		if c.SetExternalCompareFile(input[0], input[1]) == nil {
			t.Fatal("accepted invalid compare options")
		}
	}
	b.fail = graph
	if err := c.SetExternalCompareFile("other.mov", filter); err == nil {
		t.Fatal("missed graph failure")
	}
	b.fail = ""
	check := func(paths []any, expr string) {
		t.Helper()
		if got, err := c.GetNode(files); err != nil || !reflect.DeepEqual(got, paths) {
			t.Fatalf("external files = %#v, %v", got, err)
		}
		if got, err := c.GetString(graph); err != nil || got != expr {
			t.Fatalf("graph = %q, %v", got, err)
		}
	}
	check([]any{clip}, filter)
	if err := c.SetExternalCompareFile("second.mov", filter); err != nil {
		t.Fatal(err)
	}
	check([]any{"second.mov"}, filter)
	for range 2 {
		if err := c.ClearExternalCompareFile(); err != nil {
			t.Fatal(err)
		}
		check([]any{"music.wav"}, "[aid1]anull[ao]")
	}
	b.fail = "user-data/bee-compare"
	if c.SetExternalCompareFile(clip, filter) == nil {
		t.Fatal("missed snapshot failure")
	}
	check([]any{"music.wav"}, "[aid1]anull[ao]")
}

func TestReviewNativeMPV(t *testing.T) {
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
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(c.SetImageLUT("/tmp/test.cube"))
	must(c.ClearImageLUT())
	for _, mode := range []string{"limited", "full", "auto"} {
		must(c.SetVideoRange(mode))
	}
	must(c.SetPixelZoom(4, 0.2, 0))
	must(c.ResetPixelZoom())
	must(c.Command("af", "add", "@user:lavfi=[volume=0.5]"))
	must(c.Command("af", "add", BuildAudioMeterFilter(8)))
	must(c.SetChannelSolo(8, 4, 0))
	must(c.SetChannelSolo(8, 0, 1))
	must(c.ClearChannelSolo())
	node, err := c.GetNode("af")
	must(err)
	filters, err := DecodeFilters(node)
	must(err)
	if len(filters) != 2 || filters[0].Label != "user" || filters[1].Label != "bee-ameter" {
		t.Fatal(filters)
	}
	must(c.SetExternalCompareFile("/tmp/compare:1,2.mov", "[vid1][vid2]hstack[vo]"))
	must(c.ClearExternalCompareFile())
	files, err := c.GetNode("options/external-files")
	must(err)
	if !reflect.DeepEqual(files, []any{}) {
		t.Fatalf("external file cleanup: %#v", files)
	}
}
