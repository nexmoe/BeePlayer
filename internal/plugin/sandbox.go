package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Sandbox uses directory handles so symlinks cannot escape the allowed roots,
// including if filesystem entries change while an operation is in progress.
type Sandbox struct{ roots map[string]*os.Root }

func NewSandbox(manifest Manifest, data, tmp, plugin string) (*Sandbox, error) {
	if !manifest.HasPermission(PermissionFileSystem) {
		return nil, errors.New("file-system permission required")
	}
	roots := make(map[string]*os.Root)
	for prefix, dir := range map[string]string{"@data/": data, "@tmp/": tmp, "@plugin/": plugin} {
		if dir == "" {
			for _, r := range roots {
				_ = r.Close()
			}
			return nil, fmt.Errorf("missing root %s", prefix)
		}
		r, err := os.OpenRoot(dir)
		if err != nil {
			for _, r := range roots {
				_ = r.Close()
			}
			return nil, err
		}
		roots[prefix] = r
	}
	return &Sandbox{roots: roots}, nil
}
func (s *Sandbox) path(name string) (*os.Root, string, error) {
	for prefix, r := range s.roots {
		if strings.HasPrefix(name, prefix) {
			rel := strings.TrimPrefix(name, prefix)
			if rel == "" {
				rel = "."
			}
			if strings.Contains(rel, `\`) || !fs.ValidPath(rel) {
				return nil, "", fmt.Errorf("invalid sandbox path")
			}
			return r, rel, nil
		}
	}
	return nil, "", fmt.Errorf("invalid sandbox path")
}
func (s *Sandbox) Open(name string) (*os.File, error) {
	r, p, e := s.path(name)
	if e != nil {
		return nil, e
	}
	return r.Open(p)
}
func (s *Sandbox) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	r, p, e := s.path(name)
	if e != nil {
		return nil, e
	}
	return r.OpenFile(p, flag, perm)
}
func (s *Sandbox) ReadFile(name string) ([]byte, error) {
	r, p, e := s.path(name)
	if e != nil {
		return nil, e
	}
	return r.ReadFile(p)
}
func (s *Sandbox) WriteFile(name string, b []byte, perm os.FileMode) error {
	r, p, e := s.path(name)
	if e != nil {
		return e
	}
	return r.WriteFile(p, b, perm)
}
func (s *Sandbox) Stat(name string) (os.FileInfo, error) {
	r, p, e := s.path(name)
	if e != nil {
		return nil, e
	}
	return r.Stat(p)
}
func (s *Sandbox) Remove(name string) error {
	r, p, e := s.path(name)
	if e != nil {
		return e
	}
	if p == "." {
		return errors.New("cannot remove sandbox root")
	}
	return r.Remove(p)
}
func (s *Sandbox) Close() error {
	var err error
	for _, r := range s.roots {
		err = errors.Join(err, r.Close())
	}
	return err
}
