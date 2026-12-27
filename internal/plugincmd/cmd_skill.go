package plugincmd

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/nexmoe/BeePlayer/skills"
)

type skillStatus struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Path   string `json:"path"`
	Status string `json:"status"`
}

func skillsCommand(pos []string, f flags) ([]skillStatus, error) {
	if len(pos) != 1 || !slices.Contains([]string{"install", "status", "update"}, pos[0]) {
		return nil, fmt.Errorf("expected skill install, status or update")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	targets := []string{"agents", "claude", "codex"}
	if target := f.get("target", "agents"); target != "all" {
		if !slices.Contains(targets, target) {
			return nil, fmt.Errorf("invalid skill target %q", target)
		}
		targets = []string{target}
	}
	entries, err := skills.Files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var result []skillStatus
	for _, target := range targets {
		parent := filepath.Join(home, "."+target, "skills")
		if target == "codex" && os.Getenv("CODEX_HOME") != "" {
			parent = filepath.Join(os.Getenv("CODEX_HOME"), "skills")
		}
		for _, entry := range entries {
			name := entry.Name()
			dir := filepath.Join(parent, name)
			status, e := syncSkill(name, dir, pos[0] != "status")
			if e != nil {
				return result, e
			}
			result = append(result, skillStatus{name, target, dir, status})
		}
	}
	return result, nil
}

// Replace individual owned files atomically, retaining unrelated local files.
// No links inside the skill may redirect an update to another project.
func syncSkill(name, dir string, write bool) (string, error) {
	src, err := fs.Sub(skills.Files, name)
	if err != nil {
		return "", err
	}
	status := "current"
	err = fs.WalkDir(src, ".", func(file string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		dst := filepath.Join(dir, file)
		st, e := os.Lstat(dst)
		if e == nil && st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink %s", dst)
		}
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if d.IsDir() {
			if write {
				return os.MkdirAll(dst, 0755)
			}
			return nil
		}
		expected, e := fs.ReadFile(src, file)
		if e != nil {
			return e
		}
		if st != nil && !st.Mode().IsRegular() {
			return fmt.Errorf("expected regular file %s", dst)
		}
		actual, e := os.ReadFile(dst)
		if e == nil && bytes.Equal(actual, expected) {
			return nil
		}
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if !write {
			if os.IsNotExist(e) {
				status = "missing"
			} else if status == "current" {
				status = "outdated"
			}
			return nil
		}
		tmp, e := os.CreateTemp(filepath.Dir(dst), ".beeplayer-*")
		if e != nil {
			return e
		}
		defer os.Remove(tmp.Name())
		if _, e = tmp.Write(expected); e != nil {
			tmp.Close()
			return e
		}
		if e = tmp.Close(); e != nil {
			return e
		}
		status = "installed"
		return os.Rename(tmp.Name(), dst)
	})
	return status, err
}
