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
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"text/template"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/scripts/medialicense"
)

const (
	bundleID             = "io.beeplayer.app"
	minimumSystemVersion = "13.0"
)

func main() {
	out := flag.String("out", "build/BeePlayer.app", "output app bundle")
	arch := flag.String("arch", runtime.GOARCH, "target architecture (arm64 or amd64)")
	version := flag.String("version", "0.1.0", "BeePlayer version")
	requireLGPL := flag.Bool("require-lgpl", false, "require LGPL verification when packaging (enable for release and Store builds)")
	verifyLGPL := flag.Bool("verify-lgpl", false, "verify the target media libraries or the Frameworks of a supplied .app without building")
	flag.Parse()
	if flag.NArg() > 1 || (flag.NArg() == 1 && !*verifyLGPL) {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	if *arch != "arm64" && *arch != "amd64" {
		fmt.Fprintln(os.Stderr, "-arch must be arm64 or amd64")
		os.Exit(2)
	}
	var err error
	if *verifyLGPL {
		dir := filepath.Join("deps", "darwin-"+*arch)
		if flag.NArg() == 1 {
			dir = filepath.Join(flag.Arg(0), "Contents", "Frameworks")
		}
		err = medialicense.Verify(dir, "darwin")
		if err == nil {
			fmt.Printf("LGPL verification passed for %s\n", dir)
		}
	} else {
		err = buildBundle(*out, *arch, *version, *requireLGPL)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "BeePlayer bundle:", err)
		os.Exit(1)
	}
}

func buildBundle(out, arch, version string, requireLGPL bool) error {
	if runtime.GOOS != "darwin" {
		return errors.New("run this builder on macOS for iconutil and codesign")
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
	imported, err := importedUTITypes()
	if err != nil {
		return err
	}
	mediaDir := filepath.Join("deps", "darwin-"+arch)
	deps, err := mediaLibraries(mediaDir)
	if err != nil {
		return err
	}

	if requireLGPL {
		if err := medialicense.Verify(mediaDir, "darwin"); err != nil {
			return err
		}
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
	if requireLGPL {
		if err := medialicense.Verify(frameworks, "darwin"); err != nil {
			return err
		}
	}
	icd := "MoltenVK_icd.json"
	if data, err := os.ReadFile(filepath.Join(mediaDir, icd)); err == nil {
		if err := os.WriteFile(filepath.Join(frameworks, icd), data, 0644); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := copyNotices(resources, mediaDir); err != nil {
		return err
	}
	hasCatalog, err := makeIcon(work, resources)
	if err != nil {
		return fmt.Errorf("generate app icon: %w", err)
	}
	var plist bytes.Buffer
	if err := infoPlist.Execute(&plist, plistData{
		Identifier: bundleID, Version: version, HasCatalog: hasCatalog,
		Documents: documents, ImportedTypes: imported,
	}); err != nil {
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

func mediaLibraries(dir string) ([]string, error) {
	mpv := filepath.Join(dir, "libmpv.2.dylib")
	if _, err := os.Stat(mpv); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("missing %s: run scripts/build_lgpl_macos.sh on Apple Silicon or supply matching libraries", mpv)
	} else if err != nil {
		return nil, err
	}
	return filepath.Glob(filepath.Join(dir, "*.dylib"))
}

func copyNotices(resources, mediaDir string) error {
	for _, name := range []string{"LICENSE", "THIRD_PARTY_LICENSES.md"} {
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(resources, name), data, 0644); err != nil {
			return err
		}
	}
	const folder = "MediaNotices"
	source := filepath.Join(mediaDir, folder)
	if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return os.CopyFS(filepath.Join(resources, folder), os.DirFS(source))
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

type importedUTIType struct {
	Identifier  string
	Description string
	ConformsTo  []string
	Extensions  []string
}

// Read the declarative importedType() entries from mygo.config.ts.
func importedUTITypes() ([]importedUTIType, error) {
	const config = "mygo.config.ts"
	data, err := os.ReadFile(config)
	if err != nil {
		return nil, fmt.Errorf("read %s (run from the BeePlayer repository root): %w", config, err)
	}
	_, section, found := strings.Cut(string(data), "const importedTypes = [")
	section, _, closed := strings.Cut(section, "\n];")
	if !found || !closed {
		return nil, fmt.Errorf("cannot find importedTypes in %s", config)
	}
	entry := regexp.MustCompile(`^importedType\(("(?:[^"\\]|\\.)*"),\s*("(?:[^"\\]|\\.)*"),\s*(\[[^\]]+\]),\s*(\[[^\]]+\])\),?$`)
	var types []importedUTIType
	for line := range strings.SplitSeq(strings.TrimSpace(section), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		match := entry.FindStringSubmatch(trimmed)
		if match == nil {
			return nil, fmt.Errorf("unsupported importedType in %s: %s", config, trimmed)
		}
		var item importedUTIType
		if err := json.Unmarshal([]byte("["+strings.Join(match[1:], ",")+"]"),
			&[]any{&item.Identifier, &item.Description, &item.ConformsTo, &item.Extensions}); err != nil {
			return nil, fmt.Errorf("parse importedType in %s: %w", config, err)
		}
		types = append(types, item)
	}
	return types, nil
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

type plistData struct {
	Identifier, Version string
	Documents           []documentType
	ImportedTypes       []importedUTIType
	HasCatalog          bool
}

var infoPlist = template.Must(template.New("Info.plist").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>{{.Identifier}}</string>
  <key>CFBundleDevelopmentRegion</key><string>en</string>
  <key>CFBundleLocalizations</key>
  <array>
    <string>en</string>
    <string>zh-Hans</string>
    <string>ja</string>
    <string>ko</string>
  </array>
  <key>CFBundleName</key><string>BeePlayer</string>
  <key>CFBundleDisplayName</key><string>BeePlayer</string>
  <key>CFBundleExecutable</key><string>BeePlayer</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  {{- if .HasCatalog}}
  <key>CFBundleIconName</key><string>AppIcon</string>
  {{- end}}
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleShortVersionString</key><string>{{.Version | html}}</string>
  <key>CFBundleVersion</key><string>{{.Version | html}}</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>LSMinimumSystemVersion</key><string>` + minimumSystemVersion + `</string>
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
  <key>UTImportedTypeDeclarations</key>
  <array>{{range .ImportedTypes}}
    <dict>
      <key>UTTypeIdentifier</key><string>{{.Identifier | html}}</string>
      <key>UTTypeDescription</key><string>{{.Description | html}}</string>
      <key>UTTypeConformsTo</key><array>{{range .ConformsTo}}<string>{{. | html}}</string>{{end}}</array>
      <key>UTTypeTagSpecification</key>
      <dict>
        <key>public.filename-extension</key><array>{{range .Extensions}}<string>{{. | html}}</string>{{end}}</array>
      </dict>
    </dict>{{end}}
  </array>
</dict>
</plist>
`))

func makeIcon(work, resources string) (bool, error) {
	// actool's icon exporter can resolve relative paths from a different directory.
	source, err := filepath.Abs("assets/brand/AppIcon.icon")
	if err != nil {
		return false, err
	}
	_, err = os.Stat(source)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if errors.Is(err, os.ErrNotExist) || exec.Command("xcrun", "--find", "actool").Run() != nil {
		return false, makePNGIcon(work, filepath.Join(resources, "AppIcon.icns"))
	}

	// Match MyGo's compileIcon. Keep the partial plist outside the signed bundle.
	if err := command(exec.Command("xcrun", "actool", source, "--compile", resources,
		"--output-format", "human-readable-text", "--platform", "macosx", "--target-device", "mac",
		"--minimum-deployment-target", minimumSystemVersion, "--app-icon", "AppIcon",
		"--output-partial-info-plist", filepath.Join(work, "partial.plist"))); err != nil {
		return false, err
	}
	for _, name := range []string{"Assets.car", "AppIcon.icns"} {
		file, err := os.Stat(filepath.Join(resources, name))
		if err != nil {
			return false, err
		}
		if !file.Mode().IsRegular() || file.Size() == 0 {
			return false, fmt.Errorf("actool produced an invalid %s", name)
		}
	}
	return true, nil
}

func makePNGIcon(work, out string) error {
	const sourceIcon = "internal/app/assets/beeplayer.png"
	if _, err := os.Stat(sourceIcon); err != nil {
		return fmt.Errorf("missing app icon source %s: %w", sourceIcon, err)
	}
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
			px := size * scale
			name := fmt.Sprintf("icon_%dx%d%s.png", size, size, suffix)
			dst := filepath.Join(iconset, name)
			if err := command(exec.Command("sips", "-z", fmt.Sprint(px), fmt.Sprint(px), sourceIcon, "--out", dst)); err != nil {
				return fmt.Errorf("resize %s: %w", name, err)
			}
		}
	}
	return command(exec.Command("iconutil", "-c", "icns", "-o", out, iconset))
}
