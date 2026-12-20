package plugin

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// PackPlugin writes the contents of srcDir as an IINA package. Symlinks and
// special files are rejected so the package cannot capture outside files.
func PackPlugin(srcDir, outPath string) (err error) {
	src, err := filepath.Abs(srcDir)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(outPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(src, out)
	if err != nil {
		return err
	}
	if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return fmt.Errorf("package output must be outside source")
	}
	info, err := os.Open(filepath.Join(src, "Info.json"))
	if err != nil {
		return err
	}
	_, err = ParseManifest(info)
	_ = info.Close()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(out)
		}
	}()
	z := zip.NewWriter(f)
	err = filepath.WalkDir(src, func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == src {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink in plugin: %s", name)
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("unsupported file: %s", name)
		}
		rel, e := filepath.Rel(src, name)
		if e != nil {
			return e
		}
		if info.IsDir() {
			return nil
		}
		w, e := z.Create(filepath.ToSlash(rel))
		if e != nil {
			return e
		}
		in, e := os.Open(name)
		if e != nil {
			return e
		}
		_, e = io.Copy(w, in)
		closeErr := in.Close()
		if e != nil {
			return e
		}
		return closeErr
	})
	zerr := z.Close()
	ferr := f.Close()
	if err != nil {
		return err
	}
	if zerr != nil {
		return zerr
	}
	return ferr
}

// InstallPlugin installs a package to a new directory under pluginsDir.
func InstallPlugin(archive, pluginsDir string) (string, error) {
	return installPlugin(archive, pluginsDir, nil)
}

func installPlugin(archive, pluginsDir string, register func(Manifest) error) (string, error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return "", err
	}
	defer z.Close()
	if err = os.MkdirAll(pluginsDir, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(pluginsDir, ".install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return "", err
	}
	defer root.Close()
	const maxSize = 256 << 20
	var total uint64
	for _, f := range z.File {
		n := f.Name
		if n == "" || strings.Contains(n, "\\") || strings.HasPrefix(n, "/") || path.Clean(n) != strings.TrimSuffix(n, "/") || !fs.ValidPath(strings.TrimSuffix(n, "/")) {
			return "", fmt.Errorf("invalid package path %q", n)
		}
		if f.Mode()&os.ModeSymlink != 0 || (!f.FileInfo().IsDir() && !f.Mode().IsRegular()) {
			return "", fmt.Errorf("unsupported package entry %q", n)
		}
		total += f.UncompressedSize64
		if total > maxSize || f.UncompressedSize64 > maxSize {
			return "", fmt.Errorf("package too large")
		}
		if f.FileInfo().IsDir() {
			if err = root.MkdirAll(n, 0700); err != nil {
				return "", err
			}
			continue
		}
		if err = root.MkdirAll(path.Dir(n), 0700); err != nil {
			return "", err
		}
		in, e := f.Open()
		if e != nil {
			return "", e
		}
		out, e := root.OpenFile(n, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			in.Close()
			return "", e
		}
		_, e = io.Copy(out, io.LimitReader(in, int64(f.UncompressedSize64)+1))
		ce := out.Close()
		ie := in.Close()
		if e != nil {
			return "", e
		}
		if ce != nil {
			return "", ce
		}
		if ie != nil {
			return "", ie
		}
	}
	manifestFile, err := root.Open("Info.json")
	if err != nil {
		return "", err
	}
	m, err := ParseManifest(manifestFile)
	_ = manifestFile.Close()
	if err != nil {
		return "", err
	}
	entry, err := root.Stat(m.Entry)
	if err != nil {
		return "", fmt.Errorf("plugin entry: %w", err)
	}
	if !entry.Mode().IsRegular() {
		return "", fmt.Errorf("plugin entry is not a regular file")
	}
	if register != nil {
		if err = register(m); err != nil {
			return "", err
		}
	}
	dest := filepath.Join(pluginsDir, m.Identifier+".iinaplugin")
	// Reserve the destination before moving files; never replace an existing plugin.
	if err = os.Mkdir(dest, 0700); err != nil {
		return "", err
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.RemoveAll(dest)
		}
	}()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if err = os.Rename(filepath.Join(tmp, entry.Name()), filepath.Join(dest, entry.Name())); err != nil {
			return "", err
		}
	}
	installed = true
	return dest, nil
}
