//go:build ios

package vfs

import (
	"context"
	"errors"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

// BookmarkLocal keeps a security-scoped URL live for the lifetime of the
// rooted provider, including any direct playback via Local.PlaybackPath.
type BookmarkLocal struct {
	*Local
	access mobilebridge.BookmarkAccess
	close  func() error
}

var _ Provider = (*BookmarkLocal)(nil)

func NewBookmarkLocal(ctx context.Context, id, bookmark string) (*BookmarkLocal, error) {
	access, err := mobilebridge.StartAccessing(ctx, bookmark)
	if err != nil {
		return nil, err
	}
	local, err := NewLocal(id, access.Path)
	if err != nil {
		return nil, errors.Join(err, access.Close())
	}
	return &BookmarkLocal{local, access, sync.OnceValue(func() error {
		return errors.Join(local.Close(), access.Close())
	})}, nil
}

// Bookmark is the value to persist, including any refresh of a stale bookmark.
func (l *BookmarkLocal) Bookmark() string { return l.access.Bookmark }
func (l *BookmarkLocal) Close() error     { return l.close() }
