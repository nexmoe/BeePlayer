//go:build ignore

// Run from the BeePlayer repository root on macOS.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/macho"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"text/template"
	"time"

	"github.com/nexmoe/BeePlayer/internal/buildversion"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/scripts/medialicense"
)

const (
	bundleID             = "io.beeplayer.app"
	minimumSystemVersion = "13.0"
	sqliteCoreDylib      = "libSqlitecore.dylib"
)

func main() {
	out := flag.String("out", "build/BeePlayer.app", "output app bundle")
	arch := flag.String("arch", runtime.GOARCH, "target architecture (arm64 or amd64)")
	version := flag.String("version", buildversion.Default, "BeePlayer version")
	requireLGPL := flag.Bool("require-lgpl", false, "require LGPL verification when packaging (enable for release and Store builds)")
	verifyLGPL := flag.Bool("verify-lgpl", false, "verify the target media libraries or the Frameworks of a supplied .app without building")
	stageMedia := flag.String("stage-media", "", "stage media in an existing MyGo .app before signing")
	flag.Parse()
	if flag.NArg() > 1 || (flag.NArg() == 1 && !*verifyLGPL) || (*stageMedia != "" && *verifyLGPL) {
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
	} else if *stageMedia != "" {
		contents := filepath.Join(*stageMedia, "Contents")
		if _, err = os.Stat(filepath.Join(contents, "MacOS", "BeePlayer")); err == nil {
			err = stageLibraries(filepath.Join("deps", "darwin-"+*arch), filepath.Join(contents, "Frameworks"), *arch, true)
		}
		if err == nil {
			err = compressLog(filepath.Join(contents, "Resources"))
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
	for _, dir := range []string{bin, resources} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}

	commit := "unknown"
	if rev, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		commit = strings.TrimSpace(string(rev))
	}
	date := time.Now().UTC().Format(time.RFC3339)
	flags := fmt.Sprintf("-s -w -X main.Version=%s -X main.Commit=%s -X main.BuildDate=%s", version, commit, date)
	executable := filepath.Join(bin, "BeePlayer")
	fmt.Println("Building BeePlayer")
	if err := runGo(arch, "build", "-mod=readonly", "-trimpath", "-ldflags", flags, "-o", executable, "./cmd/beeplayer"); err != nil {
		return fmt.Errorf("compile BeePlayer: %w", err)
	}
	for _, name := range []string{"beeplayer-cli", "beeplayer-plugin"} {
		if err := os.Symlink("BeePlayer", filepath.Join(bin, name)); err != nil {
			return err
		}
	}

	fmt.Println("Packaging media libraries, icon, and bundle metadata")
	if err := stageLibraries(mediaDir, frameworks, arch, requireLGPL); err != nil {
		return err
	}
	if err := stageSQLiteCore(frameworks, arch); err != nil {
		return fmt.Errorf("package SQLite: %w", err)
	}
	libs, err := filepath.Glob(filepath.Join(frameworks, "*.dylib"))
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if err := command(exec.Command("codesign", "--force", "--sign", "-", lib)); err != nil {
			return fmt.Errorf("sign %s: %w", filepath.Base(lib), err)
		}
	}
	if err := copyNotices(resources, mediaDir); err != nil {
		return err
	}
	if err := os.CopyFS(resources, os.DirFS("assets/apple")); err != nil {
		return fmt.Errorf("package localized permissions: %w", err)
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
	if err := command(exec.Command("codesign", "--force", "--sign", "-", executable)); err != nil {
		return fmt.Errorf("sign executable: %w", err)
	}
	if err := command(exec.Command("codesign", "--force", "--sign", "-", bundle)); err != nil {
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

// The standalone builder uses go build, so stage SQLite's published library
// from the same pinned manifest that mygo build uses for release bundles.
func stageSQLiteCore(frameworks, arch string) error {
	cmd := exec.Command("go", "list", "-mod=readonly", "-f", "{{.Dir}}", "github.com/egoist/mygo/plugins/sqlite/internal/sqlitecore")
	dir, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("locate MyGo SQLite manifest: %w", err)
	}
	manifest, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "mygo-plugin.json"))
	if err != nil {
		return err
	}
	var published struct {
		Libraries []struct {
			Name  string
			Files map[string]struct{ Name, URL, SHA256 string }
		}
	}
	if err := json.Unmarshal(manifest, &published); err != nil {
		return err
	}
	target := "darwin-" + arch
	for _, library := range published.Libraries {
		if library.Name != "Sqlitecore" {
			continue
		}
		file := library.Files[target]
		if file.Name == sqliteCoreDylib && file.URL != "" {
			data, err := readSQLiteCore(file.URL, file.SHA256)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(frameworks, file.Name), data, 0644)
		}
	}
	return fmt.Errorf("MyGo SQLite manifest has no %s for %s", sqliteCoreDylib, target)
}

func readSQLiteCore(url, digest string) ([]byte, error) {
	if matched, _ := regexp.MatchString(`^[a-f0-9]{64}$`, digest); !matched {
		return nil, errors.New("invalid MyGo SQLite SHA-256")
	}
	if cache, err := os.UserCacheDir(); err == nil {
		data, err := os.ReadFile(filepath.Join(cache, "mygo", "natives", digest, sqliteCoreDylib))
		if err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == digest {
			return data, nil
		}
	}
	client := &http.Client{Timeout: time.Minute}
	response, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", sqliteCoreDylib, response.Status)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, fmt.Errorf("SHA-256 mismatch for %s", sqliteCoreDylib)
	}
	return data, nil
}

func command(cmd *exec.Cmd) error {
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", filepath.Base(cmd.Path), err, bytes.TrimSpace(output))
	}
	return nil
}

// stageLibraries is shared by the local builder and the MyGo signing hook.
// libmpv is opened dynamically. The Vulkan loader and driver are additional
// dynamic roots only when a Vulkan ICD manifest is present.
func stageLibraries(dir, frameworks, arch string, requireLGPL bool) error {
	if requireLGPL {
		if err := medialicense.Verify(dir, "darwin"); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(frameworks, 0755); err != nil {
		return err
	}
	queue := []string{"libmpv.2.dylib"}
	const icd = "MoltenVK_icd.json"
	if data, err := os.ReadFile(filepath.Join(dir, icd)); err == nil {
		if err := os.WriteFile(filepath.Join(frameworks, icd), data, 0644); err != nil {
			return err
		}
		for _, pattern := range []string{"libMoltenVK*.dylib", "libvulkan*.dylib"} {
			paths, err := filepath.Glob(filepath.Join(dir, pattern))
			if err != nil {
				return err
			}
			for _, path := range paths {
				queue = append(queue, filepath.Base(path))
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	seen := make(map[string]bool)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		dst := filepath.Join(frameworks, name)
		imports, err := copyLibrary(filepath.Join(dir, name), dst, arch)
		if err != nil {
			return fmt.Errorf("package %s: %w", name, err)
		}
		for _, dep := range imports {
			if !strings.HasPrefix(dep, "@rpath/") && !strings.HasPrefix(dep, "@loader_path/") {
				continue
			}
			// The pinned media build is flat. Never follow an import outside it.
			_, sibling, _ := strings.Cut(dep, "/")
			if filepath.Base(sibling) != sibling || !strings.HasSuffix(sibling, ".dylib") {
				return fmt.Errorf("%s has unsupported sibling import %q", name, dep)
			}
			queue = append(queue, sibling)
		}
		if err := command(exec.Command("strip", "-x", dst)); err != nil {
			return fmt.Errorf("strip %s: %w", name, err)
		}
	}
	if requireLGPL {
		return medialicense.Verify(frameworks, "darwin")
	}
	return nil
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
	if err := os.CopyFS(filepath.Join(resources, folder), os.DirFS(source)); err != nil {
		return err
	}
	return compressLog(resources)
}

// Older media builds have a plain log. Newer builds already ship config.log.gz.
func compressLog(resources string) error {
	path := filepath.Join(resources, "MediaNotices", "ffmpeg", "config.log")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var compressed bytes.Buffer
	z := gzip.NewWriter(&compressed)
	if _, err := z.Write(data); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(path+".gz", compressed.Bytes(), 0644); err != nil {
		return err
	}
	return os.Remove(path)
}

func copyLibrary(src, dst, arch string) ([]string, error) {
	in, err := os.Open(src)
	if err != nil {
		return nil, err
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
			return nil, err
		}
	default:
		return nil, err
	}
	if file == nil || file.Cpu != cpu {
		return nil, fmt.Errorf("missing darwin/%s slice. Provide matching media libraries", arch)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(out, data)
	if err := errors.Join(err, out.Close()); err != nil {
		return nil, err
	}

	// Resolve sibling dependencies even when a library is opened via dlopen.
	var imports []string
	var hasLoaderPath, needsLoaderPath bool
	for _, load := range file.Loads {
		if rpath, ok := load.(*macho.Rpath); ok && rpath.Path == "@loader_path" {
			hasLoaderPath = true
		}
		// Include weak, re-exported, lazy and upward loads as in medialicense.
		// debug/macho.ImportedLibraries only returns LC_LOAD_DYLIB.
		raw := load.Raw()
		switch file.ByteOrder.Uint32(raw[:4]) {
		case uint32(macho.LoadCmdDylib), 0x80000018, 0x8000001f, 0x20, 0x80000023:
			if len(raw) < 24 {
				return nil, errors.New("truncated Mach-O dylib load command")
			}
			offset := file.ByteOrder.Uint32(raw[8:12])
			if offset < 24 || uint64(offset) >= uint64(len(raw)) {
				return nil, errors.New("invalid Mach-O dylib name offset")
			}
			name, _, _ := bytes.Cut(raw[offset:], []byte{0})
			imports = append(imports, string(name))
			needsLoaderPath = needsLoaderPath || bytes.HasPrefix(name, []byte("@rpath/"))
		}
	}
	if needsLoaderPath && !hasLoaderPath {
		if err := command(exec.Command("install_name_tool", "-add_rpath", "@loader_path", dst)); err != nil {
			return nil, err
		}
	}
	return imports, nil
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
  <key>NSLocalNetworkUsageDescription</key>
  <string>BeePlayer connects to media servers, finds nearby TVs for casting, and discovers devices for iCloud sync.</string>
  <key>NSBonjourServices</key>
  <array><string>_beeplayer-sync._udp</string><string>_googlecast._tcp</string><string>_airplay._tcp</string></array>
  <key>LSMinimumSystemVersion</key><string>` + minimumSystemVersion + `</string>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key><string>{{.Identifier}}.beeplayer</string>
      <key>CFBundleTypeRole</key><string>Viewer</string>
      <key>CFBundleURLSchemes</key><array><string>beeplayer</string></array>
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
