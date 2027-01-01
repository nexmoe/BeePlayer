// Package vfs exposes media from local and remote sources through a common read interface.
package vfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"
)

type SourceKind string

const (
	SourceLocal    SourceKind = "local"
	SourceS3       SourceKind = "s3"
	SourceSMB      SourceKind = "smb"
	SourceWebDAV   SourceKind = "webdav"
	SourceNFS      SourceKind = "nfs"
	SourceSFTP     SourceKind = "sftp"
	SourceFTP      SourceKind = "ftp"
	SourceJellyfin SourceKind = "jellyfin"
	SourceEmby     SourceKind = "emby"
	SourcePlex     SourceKind = "plex"
	SourceFnOS     SourceKind = "fnos"
	SourcePlugin   SourceKind = "plugin"
)

type Entry struct {
	CatalogID            string `json:"catalogId,omitempty"`
	SourceID, Path, Name string
	IsDir                bool
	Size                 int64
	ModTime              time.Time
	ETag, MediaKind      string
	Live                 bool                  `json:"live,omitempty"`
	Scrape               *bool                 `json:"scrape,omitempty"`
	ArtworkURL           string                `json:"artworkUrl,omitempty"`
	Subtitle             string                `json:"subtitle,omitempty"`
	Categories           []string              `json:"categories,omitempty"`
	Filters              map[string][]string   `json:"filters,omitempty"`
	Classification       *PluginClassification `json:"-"`
	Meta                 map[string]string
}

type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

type Provider interface {
	ID() string
	Kind() SourceKind
	List(context.Context, string) ([]Entry, error)
	Stat(context.Context, string) (Entry, error)
	// OpenRange returns a stream starting at offset and the full object size
	// (or -1 if unknown). A length of -1 reads to EOF. Seek uses absolute
	// object offsets and is bounded to the opened interval.
	OpenRange(ctx context.Context, path string, offset, length int64) (ReadSeekCloser, int64, error)
	Close() error
}

type MediaServerProvider interface {
	Provider
	ListLibraries(context.Context) ([]RemoteLibrary, error)
	GetVersions(ctx context.Context, itemID string) ([]MediaVersion, error)
	GetRemoteSubtitles(ctx context.Context, itemID, versionID string) ([]RemoteSubtitle, error)
	ReportProgress(ctx context.Context, itemID string, posSec, durSec float64, paused bool) error
	MarkWatched(ctx context.Context, itemID string, watched bool) error
}

type SegmentKind string

const (
	SegmentIntro      SegmentKind = "intro"
	SegmentOutro      SegmentKind = "outro"
	SegmentRecap      SegmentKind = "recap"
	SegmentPreview    SegmentKind = "preview"
	SegmentCommercial SegmentKind = "commercial"
)

type MediaSegment struct {
	Kind             SegmentKind
	StartSec, EndSec float64
	Label            string
}

type SegmentProvider interface {
	GetMediaSegments(ctx context.Context, itemID string) ([]MediaSegment, error)
}

type RemoteLibrary struct {
	ID, Name, Kind string
}

type MediaVersion struct {
	ID, Name, Path, Container string
	Size                      int64
	Duration                  time.Duration
}

type RemoteSubtitle struct {
	ID, Name, Path, Language, Codec string
	Forced, Default                 bool
}

type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

func (r *Registry) Register(p Provider) error {
	if p == nil || p.ID() == "" {
		return fs.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers[p.ID()] != nil {
		return fs.ErrExist
	}
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	r.providers[p.ID()] = p
	return nil
}

// Replace atomically swaps a configured source and returns its previous provider.
func (r *Registry) Replace(p Provider) Provider {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	old := r.providers[p.ID()]
	r.providers[p.ID()] = p
	return old
}

func (r *Registry) List() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p)
	}
	return out
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

// Remove detaches a provider and transfers responsibility for closing it.
func (r *Registry) Remove(id string) Provider {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.providers[id]
	delete(r.providers, id)
	return p
}

func (r *Registry) Close() error {
	r.mu.Lock()
	providers := r.providers
	r.providers = nil
	r.mu.Unlock()
	var err error
	for _, p := range providers {
		err = errors.Join(err, p.Close())
	}
	return err
}

// CleanPath normalizes paths relative to the source root. Reject traversal
// components before cleaning so they can never be interpreted by a server.
func CleanPath(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	clean := name[0] != '/' && name[len(name)-1] != '/'
	segStart := 0
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '\\' || c == 0 {
			return "", fs.ErrInvalid
		}
		if c == '/' {
			seg := name[segStart:i]
			if seg == ".." {
				return "", fs.ErrPermission
			}
			if seg == "" || seg == "." {
				clean = false
			}
			segStart = i + 1
		}
	}
	last := name[segStart:]
	if last == ".." {
		return "", fs.ErrPermission
	}
	if last == "." {
		clean = false
	}
	if clean {
		return name, nil
	}
	return strings.TrimPrefix(path.Clean("/"+name), "/"), nil
}

func lowerExtASCII(name string) string {
	ext := path.Ext(name)
	if len(ext) == 0 || len(ext) > 12 {
		return strings.ToLower(ext)
	}
	var buf [12]byte
	changed := false
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
			changed = true
		} else if c >= 0x80 {
			return strings.ToLower(ext)
		}
		buf[i] = c
	}
	if !changed {
		return ext
	}
	return string(buf[:len(ext)])
}

func entry(id, name string, dir bool, size int64, modified time.Time, etag string) Entry {
	e := Entry{SourceID: id, Path: name, Name: path.Base(name), IsDir: dir, Size: size, ModTime: modified, ETag: etag}
	if !dir {
		switch lowerExtASCII(name) {
		case ".ass", ".srt", ".vtt", ".ssa", ".sup", ".sub":
			e.MediaKind = "subtitle"
		case ".mkv", ".mp4", ".mov", ".avi", ".m2ts", ".ts", ".webm", ".m4v", ".strm", ".mpg", ".mpeg", ".wmv":
			e.MediaKind = "video"
		case ".mp3", ".flac", ".m4a", ".wav", ".ogg", ".opus", ".aac":
			e.MediaKind = "audio"
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
			e.MediaKind = "image"
		}
	}
	return e
}

type section struct {
	*io.SectionReader
	io.Closer
	start, length int64
}

func (r *section) Seek(offset int64, whence int) (int64, error) {
	return seekRange(r.start, r.length, r.SectionReader, offset, whence)
}

func seekRange(start, length int64, seeker io.Seeker, offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		if offset < start {
			return 0, fs.ErrInvalid
		}
		offset -= start
	case io.SeekCurrent:
		current, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return 0, err
		}
		if offset < -current || offset > length-current {
			return 0, fs.ErrInvalid
		}
		offset += current
	case io.SeekEnd:
		if offset > 0 || offset < -length {
			return 0, fs.ErrInvalid
		}
		offset += length
	default:
		return 0, fs.ErrInvalid
	}
	if offset > length {
		return 0, fs.ErrInvalid
	}
	pos, err := seeker.Seek(offset, io.SeekStart)
	return start + pos, err
}

func rangeLength(size, offset, length int64) (int64, error) {
	if offset < 0 || length < -1 || offset > size {
		return 0, fs.ErrInvalid
	}
	if length < 0 || length > size-offset {
		return size - offset, nil
	}
	return length, nil
}

func fileRange(f interface {
	io.ReaderAt
	io.Closer
}, size, offset, length int64) (ReadSeekCloser, int64, error) {
	n, err := rangeLength(size, offset, length)
	if err != nil {
		f.Close()
		return nil, size, err
	}
	return &section{io.NewSectionReader(f, offset, n), f, offset, n}, size, nil
}

type closeFunc func() error

func (f closeFunc) Close() error { return f() }
