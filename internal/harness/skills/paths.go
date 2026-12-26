// Adapted from github.com/yetone/alma/server-go/internal/skills and skillspath.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package skills

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func SharedPaths(home string) []string {
	if home == "" {
		return nil
	}
	var dirs []string
	for _, d := range []string{".agents", ".claude", ".codex", ".config/alma"} {
		dirs = append(dirs, filepath.Join(home, d, "skills"))
	}
	return dirs
}

func validName(s string) bool {
	return fs.ValidPath(s) && !strings.HasPrefix(s, ".") && !strings.ContainsAny(s, "/\\:\x00\r\n") && strings.TrimSpace(s) == s && filepath.IsLocal(s)
}

// Root also checks symlinks at open time. A lexical prefix check alone cannot
// protect references/ from a link swapped after discovery.
func readDisk(base, dir, rel string) ([]byte, error) {
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	info, err := parent.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fs.ErrInvalid
	}
	root, err := parent.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	p, err := filepath.Localize(rel)
	if err != nil {
		return nil, err
	}
	st, err := root.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return root.ReadFile(p)
}
