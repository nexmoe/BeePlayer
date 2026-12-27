package plugincmd

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// A ZIP can contain a ready plugin or IINA's .file-list and .template sources.
func extractTemplate(source, dst, pluginName string) error {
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
	var format string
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
		if (base == "Info.json" || base == ".file-list") && file.Mode().IsRegular() && strings.Count(dir, "/") <= 1 {
			if format != "" {
				return fmt.Errorf("template contains multiple plugin roots")
			}
			prefix, format = dir, base
		}
	}
	if format == "" {
		return fmt.Errorf("template must contain Info.json or .file-list at its plugin root")
	}

	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	if format == ".file-list" {
		return renderIINATemplate(root, entries, prefix, pluginName)
	}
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

func renderIINATemplate(root *os.Root, entries map[string]*zip.File, prefix, name string) error {
	const maxRendered = 32 << 20
	remaining := uint64(maxRendered)
	read := func(file string) (string, error) {
		entry := entries[prefix+file]
		if entry == nil || !entry.Mode().IsRegular() {
			return "", fmt.Errorf("missing template file %q", file)
		}
		if entry.UncompressedSize64 > remaining {
			return "", fmt.Errorf("IINA template sources exceed %d bytes", maxRendered)
		}
		remaining -= entry.UncompressedSize64
		in, err := entry.Open()
		if err != nil {
			return "", err
		}
		defer in.Close()
		data, err := io.ReadAll(in)
		return string(data), err
	}
	list, err := read(".file-list")
	if err != nil {
		return err
	}
	list, err = renderTemplateText(list, name)
	if err != nil {
		return err
	}
	remainingOutput := maxRendered
	for line := range strings.SplitSeq(list, "\n") {
		file := strings.TrimPrefix(strings.TrimSpace(line), "./")
		if file == "" {
			continue
		}
		if file == "." || !fs.ValidPath(file) || strings.ContainsAny(file, "\\:\x00") {
			return fmt.Errorf("invalid template output name %q", file)
		}
		data, err := read(file + ".template")
		if err != nil {
			return err
		}
		data, err = renderTemplateText(data, name)
		if err != nil {
			return fmt.Errorf("render %s: %w", file, err)
		}
		remainingOutput -= len(data)
		if remainingOutput < 0 {
			return fmt.Errorf("rendered IINA template exceeds %d bytes", maxRendered)
		}
		if err := root.MkdirAll(path.Dir(file), 0700); err != nil {
			return err
		}
		out, err := root.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.WriteString(out, data)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

var templateTags = regexp.MustCompile(`\{\{\{[^{}]+\}\}\}|\{\{[^{}]+\}\}`)

// IINA's scaffold uses name substitution and boolean sections. Choose the
// standalone JavaScript profile with both global and player entry points.
func renderTemplateText(src, name string) (string, error) {
	type section struct {
		name   string
		parent bool
	}
	var sections []section
	var out strings.Builder
	active, pos := true, 0
	for _, span := range templateTags.FindAllStringIndex(src, -1) {
		if active {
			out.WriteString(src[pos:span[0]])
		}
		raw := src[span[0]:span[1]]
		tag := strings.TrimSpace(raw[2 : len(raw)-2])
		pos = span[1]
		if tag == "" {
			continue
		}
		switch tag[0] {
		case '#', '^':
			key := strings.TrimSpace(tag[1:])
			sections = append(sections, section{key, active})
			enabled := key == "hasGlobal" || key == "name"
			active = active && (enabled == (tag[0] == '#'))
		case '/':
			if len(sections) == 0 || sections[len(sections)-1].name != strings.TrimSpace(tag[1:]) {
				return "", fmt.Errorf("unexpected template section end %q", tag)
			}
			active = sections[len(sections)-1].parent
			sections = sections[:len(sections)-1]
		case '!',
			// Comments render no text.
			'=':
			if tag[0] == '=' && active {
				return "", fmt.Errorf("custom Mustache delimiters are unsupported")
			}
		default:
			if active {
				switch tag {
				case "name":
					out.WriteString(html.EscapeString(name))
				case "{name}", "&name", "& name":
					out.WriteString(name)
				}
			}
		}
		if out.Len() > 32<<20 {
			return "", fmt.Errorf("rendered template file is too large")
		}
	}
	if len(sections) != 0 {
		return "", fmt.Errorf("unclosed template section %q", sections[len(sections)-1].name)
	}
	out.WriteString(src[pos:])
	return out.String(), nil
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
