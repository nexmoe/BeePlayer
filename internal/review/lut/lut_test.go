package lut

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const cube = "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"
const mesh = "0 1023\n0 0 0\n0 0 4095\n0 4095 0\n0 4095 4095\n4095 0 0\n4095 0 4095\n4095 4095 0\n4095 4095 4095\n"

func TestImport(t *testing.T) {
	t.Run("user imports 1D curves with comments, a title and extended values", func(t *testing.T) {
		// Given a BOM, CRLF, scientific notation and a literal hash in a title.
		input := "\ufeff# LUT\r\n TITLE \"Film #1\" # comment\r\nDOMAIN_MIN -1 -2 -3\nDOMAIN_MAX 1 1 2\nLUT_1D_SIZE 2\n-1e-1 0 0\n1.2 1 1 # white"
		// When opening the file, then the input domain and highlights are preserved.
		info, e := ParseCube(strings.NewReader(input))
		if e != nil || info.Title != "Film #1" ||
			info.Dimension != 1 || info.Size != 2 ||
			info.DomainMin != [3]float32{-1, -2, -3} || info.DomainMax[2] != 2 ||
			info.Samples[1][0] != 1.2 {
			t.Fatalf("%+v: %v", info, e)
		}
	})
	t.Run("user loads Resolve input ranges without overriding explicit domains", func(t *testing.T) {
		// Given a Resolve export with a shared range.
		text := strings.Replace(cube, "SIZE 2", "SIZE 2\nLUT_3D_INPUT_RANGE -0.5 2", 1)
		// When loading, then all channels get the same range and ambiguous declarations fail.
		info, e := ParseCube(strings.NewReader(text))
		if e != nil || info.DomainMin != [3]float32{-.5, -.5, -.5} || info.DomainMax != [3]float32{2, 2, 2} {
			t.Fatal(info, e)
		}
		for _, bad := range []string{
			"DOMAIN_MAX 3 3 3\n" + text,
			strings.Replace(text, "3D_INPUT", "1D_INPUT", 1),
			strings.Replace(text, "-0.5 2", "1 1", 1),
			strings.Replace(text, "-0.5 2", "-Inf 2", 1),
			strings.Replace(text, "-0.5 2", "0 NaN", 1),
		} {
			if _, e := ParseCube(strings.NewReader(bad)); e == nil {
				t.Error(bad)
			}
		}
	})
	t.Run("user gets identical RGB ordering for equivalent cube and 3dl files", func(t *testing.T) {
		// Given red-fastest cube and blue-fastest 12-bit 3dl data.
		ref, e := ParseCube(strings.NewReader(cube))
		if e != nil || ref.Dimension != 3 || len(ref.Samples) != 8 || ref.DomainMax != [3]float32{1, 1, 1} {
			t.Fatal(ref, e)
		}
		// When importing either variant, then the normalized tables agree.
		for _, input := range []string{mesh, "3DMESH\nMesh 0 12\n" + mesh + "LUT8\ngamma 1.0\n"} {
			info, err := Parse3DL(strings.NewReader(input))
			if err != nil || info.Size != 2 || info.Dimension != 3 || !slices.Equal(info.Samples, ref.Samples) {
				t.Fatal(info, err)
			}
		}
	})
	t.Run("user gets actionable errors for damaged or unsafe color tables", func(t *testing.T) {
		// Given broken headers, impossible sizes, bad domains and incomplete data.
		for _, input := range []string{
			"", "# comment", "LUT_3D_SIZE -1",
			"LUT_1D_SIZE 999999999", "LUT_3D_SIZE 2000000", "LUT_1D_SIZE 1\n0 0 0",
			"LUT_3D_SIZE 2\n" + cube, "LUT_1D_SIZE 2\n" + cube, "DOMAIN_MIN 1 0 0\n" + cube,
			"DOMAIN_MAX 1 2\n" + cube, "DOMAIN_MAX 1 1 1\nDOMAIN_MAX 1 1 1\n" + cube, "TITLE \"unterminated\n" + cube,
			"UNKNOWN 2\n" + cube, "0 1 2\n" + cube, cube + "0 0 0",
			cube + "TITLE \"x\"", cube[:len(cube)-6], strings.Repeat("#", 70000) + "\n" + cube,
		} {
			// When imported, then partial or ambiguous tables cannot be applied.
			if _, e := ParseCube(strings.NewReader(input)); e == nil {
				t.Errorf("accepted %.60q", input)
			}
		}
		for _, row := range []string{"1 2", "0 0 0 0", "NaN 1 1", "1 -Inf 1", "0 1 1e999", "0x1p0 0 0", "1_0 2 3"} {
			if _, e := ParseCube(strings.NewReader("LUT_1D_SIZE 2\n0 0 0\n" + row)); e == nil {
				t.Error(row)
			}
		}
		for _, input := range []string{
			"3DMESH", "0 1 1\n" + mesh, "0 1023\n1 2 3",
			"Mesh 3 12\n" + mesh, mesh + "1 2 3", "Mesh 0 10\n" + mesh,
			"3DMESH\n3DMESH\n" + mesh, "Mesh 4\n" + mesh, "Mesh 12 32\n" + mesh,
			strings.Replace(mesh, "4095", "-1", 1),
			strings.Replace(mesh, "4095", "3.5", 1),
			strings.Replace(mesh, "4095", "0 1", 1),
		} {
			if _, e := Parse3DL(strings.NewReader(input)); e == nil {
				t.Error(input)
			}
		}
	})
}

func TestLibrary(t *testing.T) {
	t.Run("user finds only installed editor libraries without creating missing directories", func(t *testing.T) {
		// Given sandboxed installations of all supported editors.
		for platform, dirs := range map[string][]string{
			"darwin": {
				"Library/Application Support/Blackmagic Design/DaVinci Resolve/LUT",
				"home/Library/Application Support/ProApps/Camera LUTs",
				"home/Library/Application Support/ProApps/Custom LUTs",
				"Library/Application Support/Adobe/Common/LUTs/Technical",
				"Applications/Adobe Premiere Pro 2025/Adobe Premiere Pro 2025.app/Contents/Lumetri/LUTs/Technical",
			},
			"windows": {
				"ProgramData/Blackmagic Design/DaVinci Resolve/Support/LUT",
				"Program Files/Adobe/Common/LUTs/Creative",
				"Program Files/Adobe/Adobe Premiere Pro 2026/Lumetri/LUTs/Creative",
				"home/AppData/Roaming/Adobe/Common/LUTs/Technical",
			},
			"linux": {"opt/resolve/LUT", "home/.local/share/DaVinciResolve/LUT"},
		} {
			root := t.TempDir()
			roots := Roots{OS: platform, System: root, Home: filepath.Join(root, "home")}
			if got := Discover(roots); len(got) != 0 {
				t.Fatal(got)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
			var want []string
			for _, dir := range dirs {
				p := filepath.Join(root, dir)
				if err := os.MkdirAll(p, 0755); err != nil {
					t.Fatal(err)
				}
				want = append(want, p)
			}
			// When discovering on this platform, then every installed directory is returned once.
			slices.Sort(want)
			if got := Discover(roots); !slices.Equal(got, want) {
				t.Errorf("%s: %q want %q", platform, got, want)
			}
		}
	})
	t.Run("user keeps valid libraries when files go missing or are damaged", func(t *testing.T) {
		// Given a user directory with a broken LUT and a missing sibling.
		root := t.TempDir()
		bad := filepath.Join(root, "bad.cube")
		if err := os.WriteFile(bad, []byte("bad"), 0600); err != nil {
			t.Fatal(err)
		}
		missing := filepath.Join(root, "gone.cube")
		var lib Library
		// When loading a missing or broken file, then the error identifies the selection.
		for _, p := range []string{bad, missing} {
			if _, err := ParseFile(p); err == nil || !strings.Contains(err.Error(), p) {
				t.Fatal(p, err)
			}
		}
		if lib.AddDirectory("") == nil || lib.AddDirectory(missing) == nil || len(lib.Directories) != 0 {
			t.Fatal(lib)
		}
		lib.SetFavorite("", true)
		lib.RecordRecent("", 5)
		if len(lib.Favorites) != 0 || len(lib.Recent) != 0 {
			t.Fatal(lib)
		}
		lib.RecordRecent(bad, 5)
		lib.RecordRecent(bad, 0)
		if len(lib.Recent) != 0 {
			t.Fatal(lib)
		}
	})
	t.Run("user scans overlapping folders and searches pinned LUTs deterministically", func(t *testing.T) {
		// Given nested user files and a registered editor directory.
		root := t.TempDir()
		sub := filepath.Join(root, "NLE")
		if err := os.Mkdir(sub, 0755); err != nil {
			t.Fatal(err)
		}
		a, b, c := filepath.Join(root, "alpha.CuBe"), filepath.Join(sub, "beta.3DL"), filepath.Join(sub, "Gamma.cube")
		for name, data := range map[string]string{a: cube, b: mesh, c: cube, c + ".txt": "ignore"} {
			if err := os.WriteFile(name, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var lib Library
		if err := lib.AddDirectory(root); err != nil {
			t.Fatal(err)
		}
		if err := lib.AddDirectory(root); err != nil {
			t.Fatal(err)
		}
		if err := lib.AddDirectory(a); err == nil {
			t.Fatal("file accepted as directory")
		}
		lib.SetFavorite(c, true)
		// When searching, then favorites lead, duplicates are removed and extensions are case insensitive.
		entries, err := lib.Scan([]string{sub}, "")
		if err != nil || len(entries) != 3 || entries[0].Path != c || entries[1].Path != a || entries[2].Path != b || !entries[0].Favorite {
			t.Fatal(entries, err)
		}
		for _, e := range entries {
			if info, err := ParseFile(e.Path); err != nil || info.Size != 2 {
				t.Fatal(info, err)
			}
		}
		if _, err := ParseFile(c + ".txt"); err == nil {
			t.Fatal("unsupported extension")
		}
		lib.SetFavorite(c, false)
		entries, err = lib.Scan(nil, "gAM")
		if err != nil || len(entries) != 1 || entries[0].Favorite || entries[0].Path != c {
			t.Fatal(entries, err)
		}
		for _, p := range []string{a, b, a, c} {
			lib.RecordRecent(p, 2)
		}
		if !slices.Equal(lib.Recent, []string{c, a}) {
			t.Fatal(lib.Recent)
		}
		lib.RemoveDirectory(root)
		entries, err = lib.Scan([]string{sub, filepath.Join(root, "missing")}, "")
		if err == nil || len(entries) != 2 {
			t.Fatal(entries, err)
		}
	})
}

func TestMatch(t *testing.T) {
	t.Run("user identifies log curves across vendor tags, sidecar text and filenames", func(t *testing.T) {
		// Given variant spellings, when a clip opens, then the specific curve wins.
		for name, want := range map[string]LogProfile{
			"S-Gamut3.Cine/S-Log3": SLog3, "SonySLog2": SLog2, "Canon Log 2": CLog2,
			"CLog3": CLog3, "Panasonic V-Log": VLog, "Fuji_FLog": FLog,
			"F-Log2": FLog2, "N-Log": NLog, "DLog": DLog,
			"DJI_D-Log M": DLogM, "Apple Log": AppleLog, "ARRI LogC3": ARRI_LogC3,
			"Log C 4": ARRI_LogC4, "REDLog3G10": RED_Log3G10, "vlogger.mov": "",
			"catalog.mov": "", "C0042.MP4": "", "DJI_0001.MOV": "",
		} {
			if got := DetectLog(Clip{Path: "card/" + name + ".mov"}); got != want {
				t.Errorf("%q = %q want %q", name, got, want)
			}
		}
		if got := DetectLog(Clip{Tags: map[string]string{"com.sony.professional.metadata": `<Gamma value="S-Log3"/>`}, Path: "DLog.mp4"}); got != SLog3 {
			t.Fatal(got)
		}
	})
	t.Run("user can bind a camera even without an explicit log tag", func(t *testing.T) {
		// Given camera metadata in separate fields and mixed-case paths.
		c := Clip{Tags: map[string]string{"make": "Sony", "model": "FX3"}, Path: "Cam A/Take.mov"}
		m := Matcher{Rules: []Rule{{Camera: "Sony FX3", PathContains: "CAM A", LUTPath: "override.cube"}}}
		// When evaluating the rule, then order of metadata keys cannot affect selection.
		for range 32 {
			if got := m.Match(c, nil); got != "override.cube" {
				t.Fatal(got)
			}
		}
		c = Clip{Transfer: "SLog3"}
		e := []Entry{{Path: "Creative/SLog3_to_709_Look.cube"}, {Path: "Technical/SLog3SGamut3.CineToLC-709.cube"}}
		if got := m.Match(c, e); got != e[1].Path {
			t.Fatal(got)
		}
	})
	t.Run("user overrides technical matches by camera and path", func(t *testing.T) {
		// Given an explicit Apple tag and several candidate transforms.
		clip := Clip{Camera: "iPhone 16 Pro", Tags: map[string]string{"com.apple.proapps.image.log": "Apple Log"}, Path: "Card/A001.mov"}
		entries := []Entry{{Path: "Creative/AppleLog_Film.cube"}, {Path: "Technical/AppleLog_to_Rec709.cube"}, {Path: "Rec709_to_AppleLog.cube"}}
		var m Matcher
		// When selecting a LUT, then user rules precede bindings, which precede discovery.
		if got := m.Match(clip, entries); got != entries[1].Path {
			t.Fatal(got)
		}
		m.Defaults = map[LogProfile]string{AppleLog: "default.cube"}
		if got := m.Match(clip, entries); got != "default.cube" {
			t.Fatal(got)
		}
		m.Rules = []Rule{{Camera: "Sony", LUTPath: "wrong"}, {Camera: "iphone", PathContains: "card/", LUTPath: "set.cube"}}
		if got := m.Match(clip, entries); got != "set.cube" {
			t.Fatal(got)
		}
		if got := m.Match(Clip{}, entries); got != "" {
			t.Fatal(got)
		}
		if got := (Matcher{}).Match(Clip{Camera: "Sony S-Log3"}, []Entry{{Path: "Rec709_to_Slog3.cube"}}); got != "" {
			t.Fatal(got)
		}
		if got := m.Match(Clip{Transfer: "D-Log M"}, []Entry{{Path: "DLog_to_709.cube"}}); got != "" {
			t.Fatal(got)
		}
	})
}
