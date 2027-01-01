// Package medialicense inspects shared libraries without loading native code.
package medialicense

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

var forbiddenFlags = []string{
	"--enable-gpl", "--enable-version3", "--enable-nonfree", "--enable-librubberband",
	"--enable-libx264", "--enable-libx265", "--enable-libxvid", "--enable-libvidstab",
	"--enable-libcdio", "--enable-libdvdcss", "--enable-postproc",
}

var forbiddenLibraries = []string{
	"librubberband", "libx264", "libx265", "libxvid", "libvidstab", "libpostproc", "libcdio", "libdvdcss",
}

// knownLibraryLicense records the expected upstream license for these library
// families. A filename is not proof of provenance: every binary and all its
// imports are still inspected, including libraries in this list.
func knownLibraryLicense(name string) string {
	name = strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	name = name[strings.LastIndexByte(name, '/')+1:]
	name = strings.TrimPrefix(name, "lib")
	for _, family := range []string{"vulkan", "moltenvk", "shaderc", "shaderc_shared"} {
		if strings.HasPrefix(name, family+".") || strings.HasPrefix(name, family+"-") {
			return "Apache-2.0"
		}
	}
	if libraryNamed(name, "placebo") {
		return "LGPL-2.1-or-later"
	}
	return ""
}

// Verify checks every native library in a flat bundle, including transitive
// libraries that are shipped alongside FFmpeg and mpv.
func Verify(dir, targetOS string) error {
	var isLibrary func(string) bool
	switch targetOS {
	case "darwin", "ios":
		isLibrary = func(name string) bool { return strings.HasSuffix(name, ".dylib") }
	case "windows":
		isLibrary = func(name string) bool { return strings.HasSuffix(name, ".dll") }
	case "linux":
		isLibrary = func(name string) bool { return strings.HasSuffix(name, ".so") || strings.Contains(name, ".so.") }
	default:
		return fmt.Errorf("unsupported library format %q", targetOS)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var findings []string
	var haveAVUtil, haveMPV bool
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if entry.IsDir() || !isLibrary(name) {
			continue
		}
		isMPV := libraryNamed(name, "mpv")
		// iOS embeds FFmpeg statically into a single self-contained libmpv.dylib.
		isAVUtil := libraryNamed(name, "avutil") || (targetOS == "ios" && isMPV)
		haveAVUtil = haveAVUtil || isAVUtil
		haveMPV = haveMPV || isMPV
		if forbiddenLibrary(name) {
			findings = append(findings, entry.Name()+": prohibited bundled library")
		}
		license := knownLibraryLicense(name)
		report := func(label, finding string) {
			if license != "" {
				label += " (expected upstream license " + license + ")"
			}
			findings = append(findings, entry.Name()+label+": "+finding)
		}
		path := filepath.Join(dir, entry.Name())
		if err := inspect(path, targetOS, isAVUtil || isMPV, func(label string, binary []byte, imports []string) {
			for _, finding := range scan(binary, imports, isAVUtil, isMPV) {
				report(label, finding)
			}
		}); err != nil {
			report("", err.Error())
		}
	}
	if !haveAVUtil {
		findings = append(findings, "FFmpeg libavutil is missing")
	}
	if !haveMPV {
		findings = append(findings, "libmpv is missing")
	}
	if len(findings) != 0 {
		return fmt.Errorf("LGPL verification failed for %s:\n  %s", dir, strings.Join(findings, "\n  "))
	}
	return nil
}

func scan(binary []byte, imports []string, avutil, mpv bool) []string {
	var findings []string
	if avutil {
		if !bytes.Contains(binary, []byte("LGPL version 2.1 or later\x00")) {
			findings = append(findings, "missing FFmpeg LGPL-2.1-or-later license marker")
		}
		for _, flag := range forbiddenFlags {
			if containsOption(binary, flag) {
				findings = append(findings, "FFmpeg configured with "+flag)
			}
		}
	}
	if mpv && (!containsOption(binary, "-Dgpl=false") || containsOption(binary, "-Dgpl=true")) {
		findings = append(findings, "libmpv build configuration must include -Dgpl=false")
	}
	for _, name := range imports {
		if forbiddenLibrary(name) {
			finding := "imports prohibited library " + name
			if !slices.Contains(findings, finding) {
				findings = append(findings, finding)
			}
		}
	}
	return findings
}

func containsOption(data []byte, option string) bool {
	token := []byte(option)
	const delimiters = "\x00 \t\r\n'\""
	for offset := 0; offset < len(data); {
		i := bytes.Index(data[offset:], token)
		if i < 0 {
			break
		}
		start := offset + i
		end := start + len(token)
		if (start == 0 || strings.ContainsRune(delimiters, rune(data[start-1]))) &&
			(end == len(data) || strings.ContainsRune(delimiters, rune(data[end]))) {
			return true
		}
		offset = end
	}
	return false
}

func libraryNamed(name, stem string) bool {
	name = strings.TrimPrefix(name, "lib")
	return strings.HasPrefix(name, stem+".") || strings.HasPrefix(name, stem+"-")
}

func forbiddenLibrary(name string) bool {
	name = strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	name = name[strings.LastIndexByte(name, '/')+1:]
	if strings.HasPrefix(name, "libxvidcore") || strings.HasPrefix(name, "libcdio_") {
		return true
	}
	for _, library := range forbiddenLibraries {
		if libraryNamed(name, strings.TrimPrefix(library, "lib")) {
			return true
		}
	}
	return false
}

func inspect(path, targetOS string, readConfig bool, report func(string, []byte, []string)) error {
	var contents []byte
	if readConfig || targetOS == "darwin" || targetOS == "ios" {
		var err error
		contents, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	}
	switch targetOS {
	case "darwin", "ios":
		reader := bytes.NewReader(contents)
		if fat, err := macho.NewFatFile(reader); err == nil {
			for _, arch := range fat.Arches {
				start, end := uint64(arch.Offset), uint64(arch.Offset)+uint64(arch.Size)
				if end > uint64(len(contents)) {
					return fmt.Errorf("truncated Mach-O slice for %s", arch.Cpu)
				}
				imports, err := machoImports(arch.File)
				if err != nil {
					return err
				}
				report(" ("+arch.Cpu.String()+")", contents[start:end], imports)
			}
			return nil
		} else if err != macho.ErrNotFat {
			return err
		}
		image, err := macho.NewFile(reader)
		if err != nil {
			return err
		}
		imports, err := machoImports(image)
		if err != nil {
			return err
		}
		report("", contents, imports)
	case "windows":
		output, err := exec.Command("llvm-objdump", "-p", path).CombinedOutput()
		if err != nil {
			return fmt.Errorf("inspect PE imports with llvm-objdump: %w %s", err, output)
		}
		var imports []string
		for line := range strings.SplitSeq(string(output), "\n") {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "DLL Name:"); ok {
				imports = append(imports, strings.TrimSpace(name))
			}
		}
		report("", contents, imports)
	case "linux":
		image, err := elf.Open(path)
		if err != nil {
			return err
		}
		defer image.Close()
		imports, err := image.ImportedLibraries()
		if err != nil {
			return err
		}
		report("", contents, imports)
	}
	return nil
}

func machoImports(image *macho.File) ([]string, error) {
	var imports []string
	for _, load := range image.Loads {
		if library, ok := load.(*macho.Dylib); ok {
			imports = append(imports, library.Name)
			continue
		}
		raw := load.Raw()
		// debug/macho decodes regular imports. Check weak, re-exported,
		// lazy and upward imports from their load commands as well.
		switch image.ByteOrder.Uint32(raw[:4]) {
		case 0x80000018, 0x8000001f, 0x20, 0x80000023:
			if len(raw) < 24 {
				return nil, fmt.Errorf("truncated Mach-O dylib load command")
			}
			offset := image.ByteOrder.Uint32(raw[8:12])
			if offset < 24 || uint64(offset) >= uint64(len(raw)) {
				return nil, fmt.Errorf("invalid Mach-O dylib load command name offset")
			}
			name, _, _ := bytes.Cut(raw[offset:], []byte{0})
			imports = append(imports, string(name))
		}
	}
	return imports, nil
}
