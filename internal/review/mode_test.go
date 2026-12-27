package review

import "testing"

func TestWorkspace(t *testing.T) {
	t.Run("user opening camera originals receives a Studio suggestion and a reason", func(t *testing.T) {
		// Given professional media identified by codec, path, tags or entry point.
		for _, in := range []AutoDetectInput{
			{Path: "GOPR0042.MP4"},
			{Path: "GX010042.MP4"},
			{FromStudio: true},
			{Codec: "Apple ProRes 422 HQ"},
			{Codec: "prores_raw"},
			{Codec: "aprh"},
			{Codec: "dnxhd"},
			{Codec: "DNxHR HQX"},
			{Container: "mxf"},
			{Codec: "OpenEXR"},
			{Path: "one.DPX"},
			{Path: "one.EXR"},
			{Path: "one.MXF"},
			{Path: "take_SLog3.mov"},
			{ColorTransfer: "log316"},
			{Tags: map[string]string{"com.apple.proapps.image.log": "Apple Log"}},
			{Path: "A001C001_230101.mov"},
			{Path: "C0042.MP4"},
			{Path: "DJI_0032.mov"},
			{Path: `D:\SD\FX3_test.MP4`},
			{Path: "smb://card/A001_C002_foo.mov?token=1"},
		} {
			// When opening, then a reason is available for the prompt.
			if yes, why := ShouldSuggestStudioMode(in); !yes || why == "" {
				t.Errorf("%+v: %t %q", in, yes, why)
			}
		}
	})
	t.Run("user watching ordinary cinema and HDR titles stays in cinema", func(t *testing.T) {
		// Given regular releases, when opened, then camera-like substrings do not trigger a prompt.
		for _, path := range []string{
			"", "film.mov", "DJI_folder/movie.mkv",
			"my_C0042.mp4", "C0042.mp4.txt", "A001C001ation.mp4",
			"The.Catalog.2025.mkv",
		} {
			if ok, why := ShouldSuggestStudioMode(AutoDetectInput{Path: path, Codec: "hevc", ColorTransfer: "smpte2084"}); ok || why != "" {
				t.Errorf("%s: %s", path, why)
			}
		}
	})
}
