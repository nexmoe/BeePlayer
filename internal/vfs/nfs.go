package vfs

import (
	"context"
	"fmt"
	"path"

	"github.com/nexmoe/BeePlayer/internal/vfs/nfs3"
)

type NFS struct {
	id     string
	client *nfs3.Client
}

func NewNFS(ctx context.Context, id string, cfg nfs3.Config) (*NFS, error) {
	client, err := nfs3.Dial(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &NFS{id, client}, nil
}

func (n *NFS) ID() string       { return n.id }
func (n *NFS) Kind() SourceKind { return SourceNFS }
func (n *NFS) Close() error     { return n.client.Close() }

func (n *NFS) entry(name string, info nfs3.Info) Entry {
	return entry(n.ID(), name, info.IsDir, info.Size, info.ModTime, fmt.Sprintf("stat:%d:%d:%d", info.Size, info.ModTime.UnixNano(), info.ChangeTime.UnixNano()))
}

func (n *NFS) List(ctx context.Context, name string) ([]Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	rows, err := n.client.List(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, r := range rows {
		out = append(out, n.entry(path.Join(name, r.Name), r))
	}
	return out, nil
}

func (n *NFS) Stat(ctx context.Context, name string) (Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return Entry{}, err
	}
	info, err := n.client.Stat(ctx, name)
	if err != nil {
		return Entry{}, err
	}
	return n.entry(name, info), nil
}

func (n *NFS) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, 0, err
	}
	f, info, err := n.client.Open(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	return fileRange(f, info.Size, offset, length)
}
