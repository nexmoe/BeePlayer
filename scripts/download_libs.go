//go:build ignore

// Download matching prebuilt media libraries without installing them globally.
// Windows archives use MSYS2 clang64/clangarm64. Linux uses Ubuntu 24.04's
// updated packages and targets glibc 2.39 or newer. Install zstd and xz on the
// build host to unpack those archives. Linux loaders can use the resulting
// directory in LD_LIBRARY_PATH; patchelf, when available, adds a local runpath.
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/scripts/medialicense"
)

var httpClient = &http.Client{Timeout: 3 * time.Minute}

var ipv4Client = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := net.Dialer{Timeout: 15 * time.Second}
	transport.DialContext = func(ctx context.Context, _, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", address)
	}
	return &http.Client{Timeout: httpClient.Timeout, Transport: transport}
}()

type options struct {
	targetOS, arch, out, msysMirror, ubuntuMirror string
	verifyLGPL                                    bool
}

func main() {
	var opts options
	flag.StringVar(&opts.targetOS, "os", "", "target OS: darwin, ios, windows, or linux")
	flag.StringVar(&opts.arch, "arch", "", "target architecture: arm64 or amd64")
	flag.StringVar(&opts.out, "out", "deps", "parent for the target library directory")
	flag.BoolVar(&opts.verifyLGPL, "verify-lgpl", false, "verify an existing bundle without downloading (Windows requires llvm-objdump)")
	flag.StringVar(&opts.msysMirror, "msys2-mirror", "https://repo.msys2.org/mingw/", "MSYS2 MinGW repository base URL")
	flag.StringVar(&opts.ubuntuMirror, "ubuntu-mirror", "", "override the Ubuntu archive or ports repository base URL")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	if err := run(ctx, opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, opts options) error {
	targetOS, arch, out := opts.targetOS, opts.arch, opts.out
	if targetOS != "darwin" && targetOS != "ios" && targetOS != "windows" && targetOS != "linux" {
		return errors.New("--os must be darwin, ios, windows, or linux")
	}
	if arch != "arm64" && arch != "amd64" {
		return errors.New("--arch must be arm64 or amd64")
	}
	target := targetOS + "-" + arch
	dest := filepath.Join(out, target)
	if opts.verifyLGPL {
		if err := medialicense.Verify(dest, targetOS); err != nil {
			return err
		}
		if err := verifyBundle(dest, targetOS, arch); err != nil {
			return err
		}
		fmt.Printf("LGPL verification passed for %s\n", dest)
		return nil
	}
	if _, err := os.Lstat(dest); err == nil {
		if err := verifyBundle(dest, targetOS, arch); err != nil {
			return fmt.Errorf("existing bundle at %s: %w", dest, err)
		}
		fmt.Printf("Media libraries are already available in %s\n", dest)
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if targetOS == "darwin" {
		return fmt.Errorf("missing %s: build Apple Silicon libraries with scripts/build_lgpl_macos.sh or supply a verified matching bundle", dest)
	}
	if targetOS == "ios" {
		return fmt.Errorf("missing %s: build iOS LGPL-2.1 libraries from source with scripts/build_ios_libmpv.sh", dest)
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}

	work, err := os.MkdirTemp(out, ".media-"+target+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	stage := filepath.Join(work, "libraries")
	if err := os.Mkdir(stage, 0755); err != nil {
		return err
	}
	fmt.Printf("Preparing media libraries for %s\n", target)
	switch targetOS {
	case "windows":
		err = downloadWindows(ctx, work, stage, arch, opts.msysMirror)
	case "linux":
		err = downloadLinux(ctx, work, stage, arch, opts.ubuntuMirror)
	}
	if err != nil {
		return err
	}
	if err := verifyBundle(stage, targetOS, arch); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		// A concurrent downloader may already have published a complete bundle.
		if verifyBundle(dest, targetOS, arch) != nil {
			return err
		}
	}
	fmt.Printf("Media libraries are available in %s\n", dest)
	return nil
}

func fetch(ctx context.Context, address string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "BeePlayer-dependency-downloader")
	resp, err := httpClient.Do(req)
	if err != nil && ctx.Err() == nil {
		resp, err = ipv4Client.Do(req)
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", address, resp.Status)
	}
	return resp.Body, nil
}

func writeFile(dst string, in io.Reader) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

type pkg struct {
	name, file, sha string
	deps            []string
}

func downloadWindows(ctx context.Context, work, stage, arch, mirror string) error {
	repo, prefix := "clang64", "mingw-w64-clang-x86_64-"
	if arch == "arm64" {
		repo, prefix = "clangarm64", "mingw-w64-clang-aarch64-"
	}
	base := strings.TrimRight(mirror, "/") + "/" + repo + "/"
	in, err := fetch(ctx, base+repo+".db")
	if err != nil {
		return err
	}
	defer in.Close()
	packages := map[string]pkg{}
	err = readTar(ctx, in, "zst", func(h *tar.Header, r io.Reader) error {
		if path.Base(h.Name) != "desc" {
			return nil
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		fields := msysFields(string(data))
		p := pkg{name: fields["%NAME%"], file: fields["%FILENAME%"], sha: fields["%SHA256SUM%"]}
		for _, dep := range strings.Fields(fields["%DEPENDS%"]) {
			// MSYS packages such as winpty service mpv's shell entry point.
			if strings.HasPrefix(dep, prefix) {
				p.deps = append(p.deps, dep)
			}
		}
		packages[p.name] = p
		for _, alias := range strings.Fields(fields["%PROVIDES%"]) {
			packages[depName(alias)] = p
		}
		return nil
	})
	if err != nil {
		return err
	}

	selected, err := resolve(packages, []string{prefix + "mpv"}, nil)
	if err != nil {
		return err
	}
	return parallel(ctx, selected, func(ctx context.Context, p pkg) error {
		if !plainName(p.file) {
			return fmt.Errorf("invalid MSYS2 package filename %q", p.file)
		}
		return withPackage(ctx, work, base+p.file, p, func(in *os.File) error {
			aliases := map[string]string{}
			err := readTar(ctx, in, "zst", func(h *tar.Header, r io.Reader) error {
				name, ok := windowsDLL(repo, h.Name)
				if !ok {
					return nil
				}
				switch h.Typeflag {
				case tar.TypeReg:
					return writeFile(filepath.Join(stage, name), r)
				case tar.TypeLink:
					// MSYS2 zlib-ng-compat ships zlib1.dll as a hard link to libz-1.dll.
					target, ok := windowsDLL(repo, h.Linkname)
					if !ok {
						return fmt.Errorf("unexpected DLL hard link %s -> %s", h.Name, h.Linkname)
					}
					aliases[name] = target
				}
				return nil
			})
			if err != nil {
				return err
			}
			return linkLibraryAliases(stage, aliases)
		})
	})
}

func windowsDLL(repo, filename string) (string, bool) {
	dir, name := path.Split(strings.TrimPrefix(filename, "./"))
	return name, dir == repo+"/bin/" && plainName(name) && strings.EqualFold(path.Ext(name), ".dll")
}

func msysFields(data string) map[string]string {
	fields := map[string]string{}
	for _, block := range strings.Split(data, "\n\n") {
		key, value, _ := strings.Cut(block, "\n")
		fields[key] = strings.TrimSpace(value)
	}
	return fields
}

func downloadLinux(ctx context.Context, work, stage, arch, mirror string) error {
	base := "https://archive.ubuntu.com/ubuntu/"
	pockets := []string{"noble", "noble-security", "noble-updates"}
	if arch == "arm64" {
		base = "https://ports.ubuntu.com/ubuntu-ports/"
	}
	if mirror != "" {
		base = strings.TrimRight(mirror, "/") + "/"
	}
	packages := map[string]pkg{}
	for _, pocket := range pockets {
		for _, component := range []string{"main", "universe"} {
			url := base + "dists/" + pocket + "/" + component + "/binary-" + arch + "/Packages.gz"
			if err := ubuntuIndex(ctx, url, packages); err != nil {
				return fmt.Errorf("read Ubuntu package index %s: %w", url, err)
			}
		}
	}
	seeds := []string{"libmpv2", "libavdevice60", "ocl-icd-libopencl1"}
	selected, err := resolve(packages, seeds, func(name string) bool {
		// The target system supplies glibc, drivers, and non-library support
		// packages. Follow shared-library dependencies from the same suite.
		switch name {
		case "zlib1g", "ocl-icd-libopencl1":
			return false
		case "libc6", "libc-bin":
			return true
		default:
			return !strings.HasPrefix(name, "lib")
		}
	})
	if err != nil {
		return err
	}

	var mu sync.Mutex
	aliases := map[string]string{}
	triplet := "x86_64-linux-gnu"
	if arch == "arm64" {
		triplet = "aarch64-linux-gnu"
	}
	libdir := "usr/lib/" + triplet + "/"
	err = parallel(ctx, selected, func(ctx context.Context, p pkg) error {
		if !strings.HasPrefix(p.file, "pool/") || path.Clean(p.file) != p.file {
			return fmt.Errorf("invalid Ubuntu package filename %q", p.file)
		}
		return withPackage(ctx, work, base+p.file, p, func(in *os.File) error {
			return readDeb(ctx, in, func(h *tar.Header, r io.Reader) error {
				dir, name := path.Split(strings.TrimPrefix(h.Name, "./"))
				so, version, hasSO := strings.Cut(name, ".so")
				subdir, underLib := strings.CutPrefix(dir, libdir)
				if !underLib || (subdir != "" && subdir != "pulseaudio/" && subdir != "blas/" && subdir != "lapack/") ||
					!plainName(name) || !hasSO || so == "" || (version != "" && !strings.HasPrefix(version, ".")) {
					return nil
				}
				switch h.Typeflag {
				case tar.TypeReg:
					return writeFile(filepath.Join(stage, name), r)
				case tar.TypeSymlink:
					if !plainName(h.Linkname) {
						return fmt.Errorf("unexpected library symlink %s -> %s", name, h.Linkname)
					}
					mu.Lock()
					aliases[name] = h.Linkname
					mu.Unlock()
				}
				return nil
			})
		})
	})
	if err != nil {
		return err
	}
	if err := patchRunpaths(ctx, stage); err != nil {
		return err
	}
	return linkLibraryAliases(stage, aliases)
}

func linkLibraryAliases(stage string, aliases map[string]string) error {
	for name, target := range aliases {
		for range len(aliases) + 1 {
			next, chained := aliases[target]
			if !chained {
				break
			}
			target = next
		}
		src, dst := filepath.Join(stage, target), filepath.Join(stage, name)
		// Hard links preserve aliases without requiring Windows symlink privileges.
		if err := os.Link(src, dst); err != nil {
			in, err := os.Open(src)
			if err != nil {
				return err
			}
			err = writeFile(dst, in)
			in.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func ubuntuIndex(ctx context.Context, address string, packages map[string]pkg) error {
	in, err := fetch(ctx, address)
	if err != nil {
		return err
	}
	defer in.Close()
	data, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer data.Close()
	var p pkg
	var provides []string
	scanner := bufio.NewScanner(data)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if p.name != "" && p.file != "" {
				packages[p.name] = p
				for _, alias := range provides {
					name := depName(alias)
					if existing, found := packages[name]; !found || existing.name != name {
						packages[name] = p
					}
				}
			}
			p, provides = pkg{}, nil
			continue
		}
		key, value, _ := strings.Cut(line, ": ")
		switch key {
		case "Package":
			p.name = value
		case "Filename":
			p.file = value
		case "SHA256":
			p.sha = value
		case "Depends", "Pre-Depends":
			p.deps = append(p.deps, strings.Split(value, ",")...)
		case "Provides":
			provides = strings.Split(value, ",")
		}
	}
	return scanner.Err()
}

func patchRunpaths(ctx context.Context, dir string) error {
	patchelf, err := exec.LookPath("patchelf")
	if err != nil {
		fmt.Fprintln(os.Stderr, "patchelf unavailable; set LD_LIBRARY_PATH to the Linux bundle directory when loading these libraries")
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		cmd := exec.CommandContext(ctx, patchelf, "--set-rpath", "$ORIGIN", filepath.Join(dir, entry.Name()))
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("set runpath for %s: %w: %s", entry.Name(), err, output)
		}
	}
	return nil
}

func depName(value string) string {
	name := strings.TrimSpace(value)
	if i := strings.IndexAny(name, " <>=(:"); i >= 0 {
		name = name[:i]
	}
	return name
}

func resolve(index map[string]pkg, seeds []string, skip func(string) bool) ([]pkg, error) {
	var result []pkg
	seen := map[string]bool{}
	pending := append([]string(nil), seeds...)
	for len(pending) > 0 {
		dep := pending[0]
		pending = pending[1:]
		var found bool
		for alternative := range strings.SplitSeq(dep, "|") {
			name := depName(alternative)
			if skip != nil && skip(name) {
				found = true
				break
			}
			p, ok := index[name]
			if !ok {
				continue
			}
			found = true
			if !seen[p.name] {
				seen[p.name] = true
				result = append(result, p)
				pending = append(pending, p.deps...)
			}
			break
		}
		if !found {
			return nil, fmt.Errorf("media package dependency unavailable: %s", dep)
		}
	}
	return result, nil
}

func withPackage(ctx context.Context, work, address string, p pkg, unpack func(*os.File) error) error {
	in, err := fetch(ctx, address)
	if err != nil {
		return fmt.Errorf("download %s: %w", p.name, err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(work, "package-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(hash, tmp), in); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != p.sha {
		return fmt.Errorf("SHA-256 mismatch for %s", p.file)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := unpack(tmp); err != nil {
		return fmt.Errorf("unpack %s: %w", p.name, err)
	}
	return nil
}

// Debian packages are ar archives with a compressed data.tar member.
func readDeb(ctx context.Context, in *os.File, visit func(*tar.Header, io.Reader) error) error {
	var magic [8]byte
	if _, err := io.ReadFull(in, magic[:]); err != nil {
		return err
	}
	if string(magic[:]) != "!<arch>\n" {
		return errors.New("invalid Debian archive")
	}
	for {
		var h [60]byte
		if _, err := io.ReadFull(in, h[:]); err != nil {
			return fmt.Errorf("read Debian archive header: %w", err)
		}
		name := strings.TrimRight(string(h[:16]), " /")
		size, err := strconv.ParseInt(strings.TrimSpace(string(h[48:58])), 10, 64)
		if err != nil || size < 0 || string(h[58:]) != "`\n" {
			return errors.New("invalid Debian archive member")
		}
		if codec, ok := strings.CutPrefix(name, "data.tar"); ok {
			return readTar(ctx, io.LimitReader(in, size), strings.TrimPrefix(codec, "."), visit)
		}
		if _, err := in.Seek(size+size%2, io.SeekCurrent); err != nil {
			return err
		}
	}
}

func readTar(ctx context.Context, in io.Reader, compression string, visit func(*tar.Header, io.Reader) error) error {
	var cmd *exec.Cmd
	switch compression {
	case "":
	case "gz":
		data, err := gzip.NewReader(in)
		if err != nil {
			return err
		}
		defer data.Close()
		in = data
	case "zst", "xz":
		tool := "zstd"
		if compression == "xz" {
			tool = "xz"
		}
		cmd = exec.CommandContext(ctx, tool, "-dc")
		cmd.Stdin, cmd.Stderr = in, os.Stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("start %s decompressor (install %s on the build host): %w", tool, tool, err)
		}
		in = out
	default:
		return fmt.Errorf("unsupported tar compression %q", compression)
	}

	r := tar.NewReader(in)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			err = visit(h, r)
		}
		if err != nil {
			if cmd != nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
			return err
		}
	}
	_, err := io.Copy(io.Discard, in)
	if cmd != nil {
		err = errors.Join(err, cmd.Wait())
	}
	return err
}

func plainName(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\:\x00")
}

func verifyBundle(dir, targetOS, arch string) error {
	if info, err := os.Stat(dir); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	mpv := map[string]string{"darwin": "libmpv.2.dylib", "ios": "libmpv.dylib", "windows": "libmpv-2.dll", "linux": "libmpv.so.2"}[targetOS]
	if err := verifyArchitecture(filepath.Join(dir, mpv), targetOS, arch); err != nil {
		return err
	}
	if targetOS == "ios" {
		return nil
	}
	roots := []string{filepath.Join(dir, mpv)}
	for _, library := range []string{"avcodec", "avdevice", "avfilter", "avformat", "avutil", "swscale", "swresample", "ass", "placebo"} {
		patterns := map[string][]string{
			"darwin":  {"lib" + library + ".*.dylib", "lib" + library + ".dylib"},
			"windows": {library + "-*.dll", "lib" + library + "-*.dll"},
			"linux":   {"lib" + library + ".so.*"},
		}
		var matches []string
		for _, pattern := range patterns[targetOS] {
			paths, err := filepath.Glob(filepath.Join(dir, pattern))
			if err != nil {
				return err
			}
			matches = append(matches, paths...)
		}
		if len(matches) == 0 {
			return fmt.Errorf("%s bundle is missing %s", targetOS, library)
		}
		if err := verifyArchitecture(matches[0], targetOS, arch); err != nil {
			return err
		}
		roots = append(roots, matches[0])
	}
	if targetOS == "linux" {
		return verifyLinuxDependencies(dir, roots)
	}
	if targetOS == "windows" {
		return verifyWindowsDependencies(dir, roots)
	}
	return nil
}

func verifyWindowsDependencies(dir string, roots []string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// The build host may have a case-sensitive filesystem, unlike Windows.
	files := make(map[string]string)
	for _, entry := range entries {
		if !entry.IsDir() {
			files[strings.ToLower(entry.Name())] = filepath.Join(dir, entry.Name())
		}
	}
	seen := make(map[string]bool)
	for _, root := range roots {
		seen[strings.ToLower(filepath.Base(root))] = true
	}
	for len(roots) > 0 {
		name := roots[0]
		roots = roots[1:]
		f, err := pe.Open(name)
		if err != nil {
			return err
		}
		// debug/pe's ImportedLibraries is a stub. ImportedSymbols returns symbol:DLL.
		symbols, err := f.ImportedSymbols()
		f.Close()
		if err != nil {
			return fmt.Errorf("inspect imports of %s: %w", name, err)
		}
		for _, symbol := range symbols {
			_, dep, ok := strings.Cut(symbol, ":")
			if !ok || dep == "" {
				continue
			}
			key := strings.ToLower(dep)
			if seen[key] {
				continue
			}
			seen[key] = true
			if file, found := files[key]; found {
				roots = append(roots, file)
			} else if !windowsSystemDLL(key) {
				return fmt.Errorf("%s requires missing %s", filepath.Base(name), dep)
			}
		}
	}
	return nil
}

func windowsSystemDLL(name string) bool {
	if strings.HasPrefix(name, "api-ms-") || strings.HasPrefix(name, "ext-ms-") {
		return true
	}
	switch name {
	case "advapi32.dll", "avicap32.dll", "avrt.dll", "bcrypt.dll", "bcryptprimitives.dll",
		"cfgmgr32.dll", "comctl32.dll", "comdlg32.dll", "crypt32.dll", "d3d9.dll", "d3d11.dll",
		"d3d12.dll", "dcomp.dll", "dnsapi.dll", "dsound.dll", "dwmapi.dll", "dwrite.dll", "dxgi.dll",
		"gdi32.dll", "gdiplus.dll", "imm32.dll", "iphlpapi.dll", "kernel32.dll", "msimg32.dll",
		"msvcrt.dll", "ncrypt.dll", "ntdll.dll", "ole32.dll", "oleaut32.dll", "opengl32.dll",
		"psapi.dll", "rpcrt4.dll", "secur32.dll", "setupapi.dll", "shcore.dll", "shell32.dll",
		"shlwapi.dll", "ucrtbase.dll", "user32.dll", "userenv.dll", "usp10.dll", "uxtheme.dll",
		"version.dll", "winhttp.dll", "wininet.dll", "winmm.dll", "wldap32.dll", "ws2_32.dll",
		"wsock32.dll", "xmllite.dll":
		return true
	}
	return false
}

func verifyLinuxDependencies(dir string, roots []string) error {
	checked := map[string]bool{}
	for len(roots) > 0 {
		name := roots[0]
		roots = roots[1:]
		if checked[name] {
			continue
		}
		checked[name] = true
		binary, err := elf.Open(name)
		if err != nil {
			return err
		}
		deps, err := binary.ImportedLibraries()
		binary.Close()
		if err != nil {
			return err
		}
		for _, dep := range deps {
			switch dep {
			case "ld-linux-aarch64.so.1", "ld-linux-x86-64.so.2", "libc.so.6", "libdl.so.2",
				"libm.so.6", "libmvec.so.1", "libpthread.so.0", "libresolv.so.2", "librt.so.1", "libutil.so.1":
				continue
			}
			filename := filepath.Join(dir, dep)
			if _, err := os.Stat(filename); err != nil {
				return fmt.Errorf("%s requires %s: %w", filepath.Base(name), dep, err)
			}
			roots = append(roots, filename)
		}
	}
	return nil
}

func verifyArchitecture(filename, targetOS, arch string) error {
	switch targetOS {
	case "darwin", "ios":
		cpu := macho.CpuAmd64
		if arch == "arm64" {
			cpu = macho.CpuArm64
		}
		if fat, err := macho.OpenFat(filename); err == nil {
			defer fat.Close()
			for _, binary := range fat.Arches {
				if binary.Cpu == cpu {
					return nil
				}
			}
		} else {
			f, err := macho.Open(filename)
			if err != nil {
				return err
			}
			defer f.Close()
			if f.Cpu == cpu {
				return nil
			}
		}
	case "windows":
		f, err := pe.Open(filename)
		if err != nil {
			return err
		}
		defer f.Close()
		want := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
		if arch == "arm64" {
			want = pe.IMAGE_FILE_MACHINE_ARM64
		}
		if f.Machine == want {
			return nil
		}
	case "linux":
		f, err := elf.Open(filename)
		if err != nil {
			return err
		}
		defer f.Close()
		want := elf.EM_X86_64
		if arch == "arm64" {
			want = elf.EM_AARCH64
		}
		if f.Machine == want {
			return nil
		}
	}
	return fmt.Errorf("%s does not contain a %s %s library", filename, targetOS, arch)
}

func parallel[T any](ctx context.Context, items []T, work func(context.Context, T) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	jobs := make(chan T)
	for range min(6, len(items)) {
		wg.Go(func() {
			for item := range jobs {
				if err := work(ctx, item); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	for _, item := range items {
		select {
		case jobs <- item:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return context.Cause(ctx)
		}
	}
	close(jobs)
	wg.Wait()
	return context.Cause(ctx)
}
