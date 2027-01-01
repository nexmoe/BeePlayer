package vfs

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

type Local struct {
	id   string
	root *os.Root
}

func NewLocal(id, dir string) (*Local, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if id == "" {
		id = "local"
	}
	return &Local{id, root}, nil
}

func (l *Local) ID() string       { return l.id }
func (l *Local) Kind() SourceKind { return SourceLocal }
func (l *Local) Close() error     { return l.root.Close() }

func localName(name string) (string, string, error) {
	clean, err := CleanPath(name)
	if err != nil {
		return "", "", err
	}
	if clean == "" {
		return clean, ".", nil
	}
	native, err := filepath.Localize(clean)
	return clean, native, err
}

func (l *Local) List(ctx context.Context, name string) ([]Entry, error) {
	clean, native, err := localName(name)
	if err != nil {
		return nil, err
	}
	rows, err := fs.ReadDir(l.root.FS(), native)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if row.Type()&os.ModeSymlink != 0 {
			continue
		}
		var child string
		if clean == "" {
			child = row.Name()
		} else {
			child = clean + "/" + row.Name()
		}
		info, err := row.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.IsDir() || info.Mode().IsRegular() {
			out = append(out, fileEntry(l.id, child, info))
		}
	}
	return out, nil
}

func fileEntry(id, name string, info os.FileInfo) Entry {
	var buf [48]byte
	b := append(buf[:0], "stat:"...)
	b = strconv.AppendInt(b, info.Size(), 10)
	b = append(b, ':')
	b = strconv.AppendInt(b, info.ModTime().UnixNano(), 10)
	return entry(id, name, info.IsDir(), info.Size(), info.ModTime(), string(b))
}

func (l *Local) Stat(ctx context.Context, name string) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	clean, native, err := localName(name)
	if err != nil {
		return Entry{}, err
	}
	info, err := l.root.Stat(native)
	if err != nil {
		return Entry{}, err
	}
	return fileEntry(l.id, clean, info), nil
}

func (l *Local) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	_, native, err := localName(name)
	if err != nil {
		return nil, 0, err
	}
	info, err := l.root.Stat(native)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, os.ErrInvalid
	}
	f, err := l.root.Open(native)
	if err != nil {
		return nil, 0, err
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, 0, os.ErrInvalid
	}
	return fileRange(f, info.Size(), offset, length)
}

// PlaybackPath resolves a file inside the source for direct native playback.
func (l *Local) PlaybackPath(ctx context.Context, name string) (string, error) {
	info, err := l.Stat(ctx, name)
	if err != nil {
		return "", err
	}
	if info.IsDir {
		return "", fs.ErrInvalid
	}
	_, native, err := localName(name)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(l.root.Name())
	if err != nil {
		return "", err
	}
	filename, err := filepath.EvalSymlinks(filepath.Join(root, native))
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, filename)
	if err != nil || !filepath.IsLocal(relative) {
		return "", fs.ErrPermission
	}
	return filename, nil
}
