package plugincmd

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// The archive contains a BeePlayer project at the root or in a single directory.
func extractTemplate(source, dst string) error {
	u, err := url.Parse(source)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("template URL must use HTTP or HTTPS")
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(u.String())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download template: %s", resp.Status)
	}
	const maxDownload = 32 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return err
	}
	if len(payload) > maxDownload {
		return fmt.Errorf("template download exceeds %d bytes", maxDownload)
	}
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}

	var prefix string
	var foundRoot bool
	entries := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		name := strings.TrimSuffix(file.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") ||
			(!file.Mode().IsRegular() && !file.Mode().IsDir()) {
			return fmt.Errorf("invalid template entry %q", file.Name)
		}
		if _, found := entries[name]; found {
			return fmt.Errorf("duplicate template entry %q", file.Name)
		}
		entries[name] = file
		dir, base := path.Split(name)
		if base == "Info.json" && file.Mode().IsRegular() && strings.Count(dir, "/") <= 1 {
			if foundRoot {
				return fmt.Errorf("template contains multiple plugin roots")
			}
			prefix, foundRoot = dir, true
		}
	}
	if !foundRoot {
		return fmt.Errorf("template must contain Info.json at its plugin root")
	}

	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	var total uint64
	const maxSize = 128 << 20
	for _, file := range archive.File {
		name, inside := strings.CutPrefix(file.Name, prefix)
		if !inside || name == "" {
			continue
		}
		name = strings.TrimSuffix(name, "/")
		if file.FileInfo().IsDir() {
			if err := root.MkdirAll(name, 0700); err != nil {
				return err
			}
			continue
		}
		if file.UncompressedSize64 > maxSize-total {
			return fmt.Errorf("unpacked template exceeds %d bytes", maxSize)
		}
		total += file.UncompressedSize64
		if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
			return err
		}
		if err := extractTemplateFile(root, file, name); err != nil {
			return err
		}
	}
	return nil
}

func extractTemplateFile(root *os.Root, file *zip.File, name string) error {
	in, err := file.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
