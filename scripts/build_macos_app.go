//go:build ignore

// Run from the BeePlayer repository root on macOS.
package main

import (
	"bytes"
	"debug/macho"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"text/template"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

const bundleID = "io.beeplayer.app"

func main() {
	out := flag.String("out", "build/BeePlayer.app", "output app bundle")
	arch := flag.String("arch", runtime.GOARCH, "target architecture (arm64 or amd64)")
	version := flag.String("version", "0.1.0", "BeePlayer version")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	if err := buildBundle(*out, *arch, *version); err != nil {
		fmt.Fprintln(os.Stderr, "build BeePlayer:", err)
		os.Exit(1)
	}
}

func buildBundle(out, arch, version string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("run this builder on macOS for iconutil and codesign")
	}
	if arch != "arm64" && arch != "amd64" {
		return errors.New("-arch must be arm64 or amd64")
	}
	if version == "" || strings.ContainsAny(version, " \t\r\n\"'") {
		return errors.New("-version must be a nonempty version without whitespace or quotes")
	}
	out, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	if filepath.Ext(out) != ".app" || filepath.Base(out) == ".app" {
		return errors.New("-out must name a .app bundle")
	}
	documents, err := documentTypes()
	if err != nil {
		return err
	}
	deps, err := mediaLibraries(arch)
	if err != nil {
		return err
	}

	parent := filepath.Dir(out)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(parent, ".beeplayer-build-")
	if err != nil {
		return err
	}
	bundle := filepath.Join(work, "BeePlayer.app")
	backup := filepath.Join(work, "previous.app")
	published := false
	defer func() {
		// If a restore failed, retain the previous bundle for recovery.
		if _, err := os.Lstat(backup); published || errors.Is(err, os.ErrNotExist) {
			os.RemoveAll(work)
		}
	}()
	contents := filepath.Join(bundle, "Contents")
	bin := filepath.Join(contents, "MacOS")
	frameworks := filepath.Join(contents, "Frameworks")
	resources := filepath.Join(contents, "Resources")
	for _, dir := range []string{bin, frameworks, resources} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}

	commit := "unknown"
	if rev, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		commit = strings.TrimSpace(string(rev))
	}
	date := time.Now().UTC().Format(time.RFC3339)
	appFlags := func(pkg string) string {
		return fmt.Sprintf("-X %s.Version=%s -X %s.Commit=%s -X %s.BuildDate=%s",
			pkg, version, pkg, commit, pkg, date)
	}
	// The desktop entry point assigns its main package values to internal/app.
	targets := []struct{ name, pkg, flags string }{
		{"BeePlayer", "./cmd/beeplayer", appFlags("github.com/nexmoe/BeePlayer/internal/app") + " " + appFlags("main")},
		{"beeplayer-cli", "./cmd/beeplayer-cli", "-X main.version=" + version},
		{"beeplayer-plugin", "./cmd/beeplayer-plugin", ""},
	}
	for _, target := range targets {
		fmt.Println("Building", target.name)
		if err := runGo(arch, "build", "-mod=readonly", "-ldflags", target.flags, "-o", filepath.Join(bin, target.name), target.pkg); err != nil {
			return fmt.Errorf("compile %s: %w", target.name, err)
		}
	}

	fmt.Println("Packaging media libraries, icon, and bundle metadata")
	for _, src := range deps {
		dst := filepath.Join(frameworks, filepath.Base(src))
		if err := copyLibrary(src, dst, arch); err != nil {
			return fmt.Errorf("package %s: %w", filepath.Base(src), err)
		}
		if err := command(exec.Command("codesign", "--force", "--sign", "-", dst)); err != nil {
			return fmt.Errorf("sign %s: %w", filepath.Base(dst), err)
		}
	}
	if err := makeIcon(work, filepath.Join(resources, "AppIcon.icns")); err != nil {
		return fmt.Errorf("generate app icon: %w", err)
	}
	var plist bytes.Buffer
	if err := infoPlist.Execute(&plist, struct {
		Identifier, Version string
		Documents           []documentType
	}{bundleID, version, documents}); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), plist.Bytes(), 0644); err != nil {
		return err
	}
	if err := command(exec.Command("codesign", "--force", "--deep", "--sign", "-", bundle)); err != nil {
		return fmt.Errorf("sign app bundle: %w", err)
	}
	if err := command(exec.Command("codesign", "--verify", "--deep", "--strict", bundle)); err != nil {
		return fmt.Errorf("verify app signature: %w", err)
	}
	if err := publishBundle(bundle, out, backup); err != nil {
		return err
	}
	published = true
	fmt.Println("Built", out)
	return nil
}

func runGo(arch string, args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Env = append(cmd.Environ(), "GOPROXY=https://goproxy.cn,direct", "CGO_ENABLED=0", "GOOS=darwin", "GOARCH="+arch)
	return command(cmd)
}

func command(cmd *exec.Cmd) error {
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", filepath.Base(cmd.Path), err, bytes.TrimSpace(output))
	}
	return nil
}

func mediaLibraries(arch string) ([]string, error) {
	dir := filepath.Join("deps", "darwin-"+arch)
	mpv := filepath.Join(dir, "libmpv.2.dylib")
	if _, err := os.Stat(mpv); errors.Is(err, os.ErrNotExist) {
		if info, err := os.Stat("/Applications/IINA.app"); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("missing %s. Install IINA in /Applications or run GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 go run ./scripts/download_libs.go --os=darwin --arch=%s", mpv, arch)
		}
		fmt.Println("Copying media libraries from /Applications/IINA.app")
		if err := runGo(runtime.GOARCH, "run", "./scripts/download_libs.go", "--os=darwin", "--arch="+arch, "--from-iina"); err != nil {
			return nil, fmt.Errorf("prepare %s from IINA: %w", dir, err)
		}
	} else if err != nil {
		return nil, err
	}
	if _, err := os.Stat(mpv); err != nil {
		return nil, fmt.Errorf("required media library: %w", err)
	}
	return filepath.Glob(filepath.Join(dir, "*.dylib"))
}

func copyLibrary(src, dst, arch string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	cpu := macho.CpuArm64
	if arch == "amd64" {
		cpu = macho.CpuAmd64
	}
	var file *macho.File
	var data io.Reader = in
	fat, err := macho.NewFatFile(in)
	switch {
	case err == nil:
		for _, slice := range fat.Arches {
			if slice.Cpu == cpu {
				file = slice.File
				data = io.NewSectionReader(in, int64(slice.Offset), int64(slice.Size))
				break
			}
		}
	case errors.Is(err, macho.ErrNotFat):
		file, err = macho.NewFile(in)
		if err != nil {
			return err
		}
	default:
		return err
	}
	if file == nil || file.Cpu != cpu {
		return fmt.Errorf("missing darwin/%s slice. Provide matching media libraries", arch)
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, data)
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}

	// Resolve sibling dependencies even when a library is opened via dlopen.
	for _, load := range file.Loads {
		if rpath, ok := load.(*macho.Rpath); ok && rpath.Path == "@loader_path" {
			return nil
		}
	}
	imports, err := file.ImportedLibraries()
	if err != nil {
		return err
	}
	for _, name := range imports {
		if strings.HasPrefix(name, "@rpath/") {
			return command(exec.Command("install_name_tool", "-add_rpath", "@loader_path", dst))
		}
	}
	return nil
}

func publishBundle(bundle, out, backup string) error {
	if info, err := os.Lstat(out); err == nil {
		id, err := exec.Command("plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-",
			filepath.Join(out, "Contents", "Info.plist")).Output()
		if !info.IsDir() || err != nil || strings.TrimSpace(string(id)) != bundleID {
			return fmt.Errorf("output already exists and is not a BeePlayer bundle: %s", out)
		}
		if err := os.Rename(out, backup); err != nil {
			return err
		}
		if err := os.Rename(bundle, out); err != nil {
			if restoreErr := os.Rename(backup, out); restoreErr != nil {
				return errors.Join(err, fmt.Errorf("restore previous bundle from %s: %w", backup, restoreErr))
			}
			return err
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(bundle, out)
}

type documentType struct {
	Extensions []string
	Name       string
	MIME       string
}

// Read the declarative media() entries without requiring a JavaScript runtime.
func documentTypes() ([]documentType, error) {
	const config = "mygo.config.ts"
	data, err := os.ReadFile(config)
	if err != nil {
		return nil, fmt.Errorf("read %s (run from the BeePlayer repository root): %w", config, err)
	}
	_, section, found := strings.Cut(string(data), "fileAssociations: [")
	section, _, closed := strings.Cut(section, "\n  ],")
	if !found || !closed {
		return nil, fmt.Errorf("cannot find fileAssociations in %s", config)
	}
	entry := regexp.MustCompile(`^media\((\[[^\]]+\]),\s*("(?:[^"\\]|\\.)*"),\s*("(?:[^"\\]|\\.)*")\),?$`)
	var documents []documentType
	registered := make(map[string]bool)
	for line := range strings.SplitSeq(strings.TrimSpace(section), "\n") {
		match := entry.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			return nil, fmt.Errorf("unsupported file association in %s: %s", config, strings.TrimSpace(line))
		}
		var doc documentType
		if err := json.Unmarshal([]byte("["+strings.Join(match[1:], ",")+"]"),
			&[]any{&doc.Extensions, &doc.Name, &doc.MIME}); err != nil {
			return nil, fmt.Errorf("parse file association in %s: %w", config, err)
		}
		for _, ext := range doc.Extensions {
			ext = strings.ToLower(ext)
			if registered[ext] {
				return nil, fmt.Errorf("duplicate file association in %s: .%s", config, ext)
			}
			registered[ext] = true
		}
		documents = append(documents, doc)
	}
	// Every default-player extension and plugin type must be registered in the bundle.
	for _, category := range [][]string{
		model.VideoExtensions, model.AudioExtensions, model.PlaylistExtensions, model.PluginExtensions,
	} {
		for _, ext := range category {
			if !registered[ext] {
				return nil, fmt.Errorf("missing file association in %s: .%s", config, ext)
			}
		}
	}
	return documents, nil
}

var infoPlist = template.Must(template.New("Info.plist").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>{{.Identifier}}</string>
  <key>CFBundleName</key><string>BeePlayer</string>
  <key>CFBundleDisplayName</key><string>BeePlayer</string>
  <key>CFBundleExecutable</key><string>BeePlayer</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleShortVersionString</key><string>{{.Version | html}}</string>
  <key>CFBundleVersion</key><string>{{.Version | html}}</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key><string>{{.Identifier}}.beeplayer</string>
      <key>CFBundleTypeRole</key><string>Viewer</string>
      <key>CFBundleURLSchemes</key><array><string>beeplayer</string></array>
    </dict>
    <dict>
      <key>CFBundleURLName</key><string>{{.Identifier}}.iina</string>
      <key>CFBundleTypeRole</key><string>Viewer</string>
      <key>CFBundleURLSchemes</key><array><string>iina</string></array>
    </dict>
  </array>
  <key>CFBundleDocumentTypes</key>
  <array>{{range .Documents}}
    <dict>
      <key>CFBundleTypeName</key><string>{{.Name | html}}</string>
      <key>CFBundleTypeRole</key><string>Viewer</string>
      <key>LSHandlerRank</key><string>Alternate</string>
      <key>CFBundleTypeExtensions</key><array>{{range .Extensions}}<string>{{. | html}}</string>{{end}}</array>
      <key>CFBundleTypeMIMETypes</key><array><string>{{.MIME | html}}</string></array>
    </dict>{{end}}
  </array>
</dict>
</plist>
`))

func makeIcon(work, out string) error {
	iconset := filepath.Join(work, "AppIcon.iconset")
	if err := os.Mkdir(iconset, 0755); err != nil {
		return err
	}
	for _, size := range []int{16, 32, 128, 256, 512} {
		for _, scale := range []int{1, 2} {
			suffix := ""
			if scale == 2 {
				suffix = "@2x"
			}
			name := fmt.Sprintf("icon_%dx%d%s.png", size, size, suffix)
			file, err := os.Create(filepath.Join(iconset, name))
			if err != nil {
				return err
			}
			err = png.Encode(file, renderIcon(size*scale))
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
		}
	}
	return command(exec.Command("iconutil", "-c", "icns", "-o", out, iconset))
}

func renderIcon(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	// Box-filter subpixel samples to keep the transparent edges smooth.
	samples := 2
	if size <= 64 {
		samples = 4
	}
	for y := range size {
		for x := range size {
			var r, g, b, a int
			for sy := range samples {
				for sx := range samples {
					u := (float64(x)+(float64(sx)+0.5)/float64(samples))/float64(size) - 0.5
					v := (float64(y)+(float64(sy)+0.5)/float64(samples))/float64(size) - 0.5
					c := iconColor(u, v)
					r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+int(c.A)
				}
			}
			n := samples * samples
			img.SetRGBA(x, y, color.RGBA{R: uint8(r / n), G: uint8(g / n), B: uint8(b / n), A: uint8(a / n)})
		}
	}
	return img
}

func iconColor(x, y float64) color.RGBA {
	x2, y2 := x*x, y*y
	edge := x2*x2 + y2*y2
	if edge > 0.42*0.42*0.42*0.42 {
		return color.RGBA{}
	}
	if edge > 0.416*0.416*0.416*0.416 {
		return color.RGBA{R: 78, G: 88, B: 104, A: 255}
	}
	radius := hexRadius(x, y)
	if radius < 0.258 {
		if x > -0.066 && math.Abs(y) < (0.131-x)*0.58 {
			return color.RGBA{R: 25, G: 21, B: 25, A: 255}
		}
		if radius > 0.248 {
			return color.RGBA{R: 255, G: 202, B: 94, A: 255}
		}
		shade := (y + 0.258) / 0.516
		return color.RGBA{R: 255, G: uint8(223 - 88*shade), B: uint8(107 - 78*shade), A: 255}
	}
	if hexRadius(x, y-0.018) < 0.267 {
		return color.RGBA{R: 8, G: 10, B: 16, A: 255}
	}
	for _, cell := range [][2]float64{{-0.284, 0.178}, {-0.219, 0.288}, {0.284, -0.178}, {0.219, -0.288}} {
		if math.Abs(hexRadius(x-cell[0], y-cell[1])-0.075) < 0.0025 {
			return color.RGBA{R: 76, G: 70, B: 66, A: 255}
		}
	}
	glow := math.Max(0, 1-3*((x+0.15)*(x+0.15)+(y+0.2)*(y+0.2)))
	return color.RGBA{R: uint8(18 + 25*glow), G: uint8(23 + 28*glow), B: uint8(38 + 35*glow), A: 255}
}

// hexRadius is constant along the edges of a point-topped regular hexagon.
func hexRadius(x, y float64) float64 {
	x = 2 * math.Abs(x) / math.Sqrt(3)
	return math.Max(x, x/2+math.Abs(y))
}
