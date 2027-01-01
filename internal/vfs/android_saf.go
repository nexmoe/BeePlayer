//go:build android

package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

// SAF keeps the tree URI, never a cache copy. The persisted grant belongs to
// the source, not to the lifetime of an individual provider or open file.
type SAF struct {
	id, tree string
	closed   atomic.Bool
}

var _ Provider = (*SAF)(nil)

func NewSAF(id, tree string) (*SAF, error) {
	u, err := url.Parse(tree)
	if err != nil || u.Scheme != "content" || u.Host == "" || !strings.HasPrefix(u.Path, "/tree/") {
		return nil, fs.ErrInvalid
	}
	if id == "" {
		id = "local"
	}
	return &SAF{id: id, tree: tree}, nil
}

func (s *SAF) ID() string       { return s.id }
func (s *SAF) Kind() SourceKind { return SourceLocal }
func (s *SAF) Close() error     { s.closed.Store(true); return nil }

func (s *SAF) clean(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.closed.Load() {
		return "", fs.ErrClosed
	}
	return CleanPath(name)
}

func (s *SAF) entry(name string, doc mobilebridge.Document) Entry {
	var modified time.Time
	if doc.ModifiedMS > 0 {
		modified = time.UnixMilli(doc.ModifiedMS)
	}
	e := entry(s.id, name, doc.IsDir, doc.Size, modified, fmt.Sprintf("saf:%d:%d", doc.Size, doc.ModifiedMS))
	if name == "" {
		e.Name = doc.Name
	}
	return e
}

func (s *SAF) List(ctx context.Context, name string) ([]Entry, error) {
	name, err := s.clean(ctx, name)
	if err != nil {
		return nil, err
	}
	docs, err := mobilebridge.ListDocuments(ctx, s.tree, name)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(docs))
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Display names come from an external DocumentsProvider.
		if !fs.ValidPath(doc.Name) || doc.Name == "." || strings.ContainsAny(doc.Name, "/\\\x00") {
			continue
		}
		out = append(out, s.entry(path.Join(name, doc.Name), doc))
	}
	return out, nil
}

func (s *SAF) Stat(ctx context.Context, name string) (Entry, error) {
	name, err := s.clean(ctx, name)
	if err != nil {
		return Entry{}, err
	}
	doc, err := mobilebridge.StatDocument(ctx, s.tree, name)
	if err != nil {
		return Entry{}, err
	}
	return s.entry(name, doc), nil
}

func (s *SAF) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	name, err := s.clean(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	if name == "" || offset < 0 || length < -1 {
		return nil, 0, fs.ErrInvalid
	}
	f, err := mobilebridge.OpenDocument(ctx, s.tree, name)
	if err != nil {
		return nil, 0, err
	}
	// Some cloud providers return pipes. Reject those explicitly instead
	// of silently downloading a file. SectionReader uses pread on this fd.
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		f.Close()
		return nil, -1, errors.Join(errors.ErrUnsupported, err)
	}
	return fileRange(f, size, offset, length)
}
