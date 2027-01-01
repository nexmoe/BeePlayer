package plugincmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/profile"
)

var Version = "0.5.0"

func Main(args []string) {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(Run(args, cwd, "", os.Stdout, os.Stderr))
}

func Run(args []string, cwd, pluginsDir string, stdout, stderr io.Writer) int {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			loc := i18n.TerminalLocale()
			fmt.Fprint(stdout, i18n.In(loc, "cli.plugin.usage"), extraUsage, "  ", i18n.In(loc, "cli.plugin.jsonHint"), "\n")
			return 0
		}
	}
	if len(args) > 0 && isTool(args[0]) {
		return runTool(args, cwd, pluginsDir, stdout, stderr)
	}
	if len(args) < 2 {
		fmt.Fprint(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.usage"))
		return 64
	}

	var paths []string
	var err error
	switch args[0] {
	case "new":
		var name, template, profile string
		for _, arg := range args[1:] {
			switch {
			case strings.HasPrefix(arg, "--template=") && profile == "" && len(arg) > len("--template="):
				profile = strings.TrimPrefix(arg, "--template=")
			case strings.HasPrefix(arg, "--url=") && template == "" && len(arg) > len("--url="):
				template = strings.TrimPrefix(arg, "--url=")
			case !strings.HasPrefix(arg, "-") && name == "":
				name = arg
			default:
				fmt.Fprintln(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.unexpectedNewArgument", map[string]any{"arg": strconv.Quote(arg)}))
				return 64
			}
		}
		if !localComponent(name) {
			fmt.Fprintln(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.invalidName"))
			return 64
		}
		dst := filepath.Join(cwd, name)
		err = newPlugin(dst, name, template, profile)
		paths = []string{dst}
	case "pack":
		var out string
		if len(args) == 4 && args[2] == "-o" {
			out = localPath(cwd, args[3])
		} else if len(args) != 2 {
			fmt.Fprint(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.usage"))
			return 64
		}
		var result string
		result, err = pack(localPath(cwd, args[1]), cwd, out)
		paths = []string{result}
	case "link", "unlink":
		if len(args) != 2 {
			fmt.Fprint(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.usage"))
			return 64
		}
		if pluginsDir == "" {
			var dir string
			dir, err = profile.DataDir()
			if err != nil {
				break
			}
			pluginsDir = filepath.Join(dir, "plugins")
		}
		src := localPath(cwd, args[1])
		if args[0] == "link" {
			var result string
			result, err = link(src, pluginsDir)
			paths = []string{result}
		} else {
			paths, err = unlink(src, pluginsDir)
		}
	default:
		fmt.Fprintln(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.unknownCommand", map[string]any{"command": strconv.Quote(args[0])}))
		fmt.Fprint(stderr, i18n.In(i18n.TerminalLocale(), "cli.plugin.usage"))
		return 64
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", args[0], err)
		return 1
	}
	for _, path := range paths {
		fmt.Fprintln(stdout, path)
	}
	return 0
}

func localPath(cwd, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(cwd, name)
}

func localComponent(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\:\x00")
}

var slugSeparators = regexp.MustCompile(`[^a-z0-9]+`)

// ScaffoldPlugin creates a new BeePlayer v2 plugin project at dst using a
// built-in template profile (v2-basic, v2-welcome-page, v2-osc-stage, v2-skin,
// or v2-scraper-source) and validates the resulting manifest.
func ScaffoldPlugin(dst, name, profile string) (plugin.Manifest, error) {
	if !filepath.IsAbs(dst) {
		return plugin.Manifest{}, errors.New("absolute destination directory required")
	}
	if strings.TrimSpace(name) == "" {
		return plugin.Manifest{}, errors.New("plugin name is required")
	}
	if err := newPlugin(dst, name, "", profile); err != nil {
		return plugin.Manifest{}, err
	}
	return readManifest(dst)
}

func newPlugin(dst, name, template, profile string) (err error) {
	if err = os.Mkdir(dst, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dst)
		}
	}()
	if template != "" && profile != "" {
		return errors.New("--url supplies a complete project, choose either --url or a built-in template")
	}
	if template != "" {
		if err := extractTemplate(template, dst); err != nil {
			return err
		}
	} else if err := scaffold(dst, name, profile); err != nil {
		return err
	}
	_, err = readManifest(dst)
	return err
}

func scaffold(dst, name, profile string) error {
	slug := strings.Trim(slugSeparators.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if slug == "" {
		slug = "plugin"
	}
	manifest := plugin.Manifest{
		Name: name, Identifier: "dev.beeplayer." + slug, Version: "0.1.0",
		Author: plugin.Author{Name: "Plugin Author"},
		Entry:  "src/index.js", GlobalEntry: "src/global.js",
	}
	files, err := templateFiles(&manifest, profile)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	files["Info.json"] = string(data) + "\n"
	files["README.md"] = fmt.Sprintf("# %s\n\nSet your identity and author in Info.json. Run `beeplayer-plugin check .` and `beeplayer-plugin test .`. Link with `beeplayer-plugin link .` to load the plugin in BeePlayer. Package with `beeplayer-plugin pack . -o ../plugin.beeplugin`.\n", name)
	for path, content := range files {
		target := filepath.Join(dst, path)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0600); err != nil {
			return err
		}
	}
	return nil
}

func readManifest(dir string) (plugin.Manifest, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return plugin.Manifest{}, err
	}
	defer root.Close()
	f, err := root.Open("Info.json")
	if err != nil {
		return plugin.Manifest{}, err
	}
	defer f.Close()
	manifest, err := plugin.ParseManifest(f)
	if err != nil {
		return manifest, fmt.Errorf("Info.json: %w", err)
	}
	for _, entry := range []string{manifest.Entry, manifest.GlobalEntry} {
		if entry == "" {
			continue
		}
		info, err := root.Stat(entry)
		if err != nil {
			return manifest, fmt.Errorf("plugin entry %q: %w", entry, err)
		}
		if !info.Mode().IsRegular() {
			return manifest, fmt.Errorf("plugin entry %q must be a regular file", entry)
		}
	}
	return manifest, nil
}

func pack(dir, cwd, out string) (string, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	manifest, err := readManifest(dir)
	if err != nil {
		return "", err
	}
	if out == "" {
		if !localComponent(manifest.Version) {
			return "", errors.New("plugin version cannot be used in a package filename")
		}
		out = filepath.Join(cwd, filepath.Base(dir)+"-"+manifest.Version+plugin.PackageExtension)
	}
	if !strings.EqualFold(filepath.Ext(out), plugin.PackageExtension) {
		return "", errors.New("package filename must end in .beeplugin")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(out))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(dir, parent)
	if err == nil && !filepath.IsLocal(rel) {
		return out, plugin.PackPlugin(dir, filepath.Join(parent, filepath.Base(out)))
	}
	// Pack outside the project even when the requested output is inside it.
	// This also handles output on another Windows volume.
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = fmt.Errorf("%s already exists", out)
		}
		return "", err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".beeplayer-pack-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	archive := filepath.Join(stage, "plugin.beeplugin")
	if err := plugin.PackPlugin(dir, archive); err != nil {
		return "", err
	}
	return out, copyPackage(archive, out)
}

func copyPackage(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}

const devSuffix = plugin.DevelopmentLinkSuffix

func link(src, pluginsDir string) (string, error) {
	target, err := filepath.EvalSymlinks(src)
	if err != nil {
		return "", err
	}
	if _, err := readManifest(target); err != nil {
		return "", err
	}
	if err := os.MkdirAll(pluginsDir, 0700); err != nil {
		return "", err
	}
	dest := filepath.Join(pluginsDir, filepath.Base(src)+devSuffix)
	return dest, os.Symlink(target, dest)
}

func unlink(src, pluginsDir string) ([]string, error) {
	entries, err := os.ReadDir(pluginsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	resolved, _ := filepath.EvalSymlinks(src)
	var removed []string
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 || !strings.HasSuffix(entry.Name(), devSuffix) {
			continue
		}
		name := filepath.Join(pluginsDir, entry.Name())
		target, err := os.Readlink(name)
		if err != nil {
			return removed, err
		}
		target = localPath(pluginsDir, target)
		if samePath(target, src) || resolved != "" && samePath(target, resolved) {
			if err := os.Remove(name); err != nil {
				return removed, err
			}
			removed = append(removed, name)
		}
	}
	return removed, nil
}

func samePath(a, b string) bool {
	relative, err := filepath.Rel(a, b)
	if err == nil && relative == "." {
		return true
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right)
}
