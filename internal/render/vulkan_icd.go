package render

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// moltenVKICD identifies a usable MoltenVK driver manifest. Environment
// overrides are honored before bundled paths, matching Vulkan loader policy.
// The caller must arrange environment setup before starting any Vulkan user;
// modifying process-wide driver variables during rendering would race them.
func moltenVKICD(driverFiles, legacyFiles string, bundled []string) string {
	files := driverFiles
	if files == "" {
		files = legacyFiles
	}
	var paths []string
	if files != "" {
		paths = filepath.SplitList(files)
	} else {
		paths = bundled
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.IsDir() {
			entries, err := os.ReadDir(path)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
					candidate := filepath.Join(path, entry.Name())
					if validMoltenVKICD(candidate) {
						return candidate
					}
				}
			}
		} else if validMoltenVKICD(path) {
			return path
		}
	}
	return ""
}

func validMoltenVKICD(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return false
	}
	var manifest struct {
		ICD struct {
			LibraryPath string `json:"library_path"`
		} `json:"ICD"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return false
	}
	library := manifest.ICD.LibraryPath
	if !strings.Contains(strings.ToLower(filepath.Base(library)), "moltenvk") {
		return false
	}
	if !filepath.IsAbs(library) {
		library = filepath.Join(filepath.Dir(path), library)
	}
	info, err := os.Stat(library)
	return err == nil && info.Mode().IsRegular()
}
