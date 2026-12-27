package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

var _ uireview.CullHost = (*ReviewCullHost)(nil)

type ReviewCullHost struct {
	service          *ReviewService
	onOpenInStudio   func(sourceID, path string)
	ChooseExportPath ReviewExportPathFunc
	changes          mediaChanges
	mu               sync.Mutex
	cancel           context.CancelFunc
	cancelNext       context.CancelFunc
	listed           []reviewProbeKey
	generation       uint64
}

func NewReviewCullHost(s *ReviewService, onOpenInStudio func(string, string)) *ReviewCullHost {
	return &ReviewCullHost{service: s, onOpenInStudio: onOpenInStudio, ChooseExportPath: chooseReviewExportPath}
}

// OnChange notifies the workbench when a background pass finishes. The
// returned directory snapshot is never mutated from a worker goroutine.
func (h *ReviewCullHost) OnChange(fn func()) func() {
	return h.changes.subscribe(func() {
		if mygo.App.IsReady() {
			mygo.App.WhenReady(fn)
		} else {
			fn()
		}
	})
}

func (h *ReviewCullHost) ListSources(ctx context.Context) ([]uireview.CullSourceItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	root := filepath.VolumeName(home) + string(filepath.Separator)
	sources := []uireview.CullSourceItem{{ID: "local", Name: i18n.T("review.cull.local"), RootPath: root, Kind: vfs.SourceLocal, Badge: "LOCAL"}}
	if home != "" && home != root {
		sources = append(sources, uireview.CullSourceItem{ID: "local:home", Name: i18n.T("welcome.nav.home"), RootPath: home, Kind: vfs.SourceLocal, Badge: "LOCAL"})
	}
	for _, dir := range reviewVolumes(home) {
		if dir != root {
			sources = append(sources, uireview.CullSourceItem{ID: "local:volume:" + dir, Name: filepath.Base(dir), RootPath: dir, Kind: vfs.SourceLocal, Badge: "LOCAL"})
		}
	}
	if h.service.vfsReg == nil {
		return sources, nil
	}
	providers := h.service.vfsReg.List()
	slices.SortFunc(providers, func(a, b vfs.Provider) int { return strings.Compare(a.ID(), b.ID()) })
	for _, p := range providers {
		if _, server := p.(vfs.MediaServerProvider); server {
			continue
		}
		switch p.Kind() {
		case vfs.SourceJellyfin, vfs.SourceEmby, vfs.SourcePlex:
			continue
		}
		name := providerName(p)
		badge := strings.ToUpper(string(p.Kind()))
		// R2 exposes the S3 API and shares SourceS3 in the registry.
		if p.Kind() == vfs.SourceS3 && strings.Contains(strings.ToLower(name), "r2") {
			badge = "R2"
		}
		sources = append(sources, uireview.CullSourceItem{ID: p.ID(), Name: name, Kind: p.Kind(), RootPath: "/", Badge: badge})
	}
	return sources, ctx.Err()
}

func reviewVolumes(home string) []string {
	var volumes []string
	switch runtime.GOOS {
	case "windows":
		for drive := 'A'; drive <= 'Z'; drive++ {
			root := fmt.Sprintf("%c:\\", drive)
			if stat, err := os.Stat(root); err == nil && stat.IsDir() {
				volumes = append(volumes, root)
			}
		}
	case "linux":
		// Read the mount table so nested removable mounts and custom NAS
		// mount points are visible without walking them.
		data, _ := os.ReadFile("/proc/self/mountinfo")
		for line := range strings.SplitSeq(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 6 {
				continue
			}
			dir := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`).Replace(f[4])
			if strings.HasPrefix(dir, "/media/") || strings.HasPrefix(dir, "/mnt/") || strings.HasPrefix(dir, "/run/media/") || strings.HasPrefix(dir, home+"/") ||
				strings.Contains(line, " - nfs") || strings.Contains(line, " - cifs ") {
				volumes = append(volumes, dir)
			}
		}
	default:
		entries, _ := os.ReadDir("/Volumes")
		for _, e := range entries {
			if e.IsDir() {
				volumes = append(volumes, filepath.Join("/Volumes", e.Name()))
			}
		}
	}
	slices.Sort(volumes)
	return slices.Compact(volumes)
}

func reviewMedia(e vfs.Entry) bool {
	switch e.MediaKind {
	case "video", "audio", "image":
		return true
	}
	switch strings.ToLower(filepath.Ext(e.Name)) {
	case ".mov", ".mp4", ".m4v", ".mkv", ".avi", ".webm", ".mts", ".m2ts", ".ts", ".mpg", ".mpeg", ".wmv", ".mxf", ".r3d", ".braw", ".crm", ".ari", ".arx", ".cine", ".dng", ".dpx", ".exr", ".mjpg", ".mjpeg", ".insv", ".lrv", ".hevc", ".h264", ".h265",
		".wav", ".bwf", ".aif", ".aiff", ".flac", ".m4a", ".mp3", ".aac", ".ogg", ".opus",
		".jpeg", ".jpg", ".png", ".tif", ".tiff", ".heic", ".arw", ".nef", ".cr2", ".cr3", ".raf", ".rw2":
		return true
	}
	return false
}

// Local source shortcuts all share the same absolute clip identity. Real
// providers keep their own root-relative paths, even on a local mount.
func (h *ReviewCullHost) directory(ctx context.Context, id, dir string) ([]vfs.Entry, vfs.Provider, error) {
	if id == "" || id == "local" || id == "local:home" || strings.HasPrefix(id, "local:volume:") {
		if dir == "" || dir == "/" {
			home, _ := os.UserHomeDir()
			switch {
			case id == "local:home":
				dir = home
			case strings.HasPrefix(id, "local:volume:"):
				dir = strings.TrimPrefix(id, "local:volume:")
			default:
				dir = filepath.VolumeName(home) + string(filepath.Separator)
			}
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			return nil, nil, err
		}
		local, err := vfs.NewLocal("local", dir)
		if err != nil {
			return nil, nil, err
		}
		defer local.Close()
		rows, err := local.List(ctx, "")
		for i := range rows {
			rows[i].Path = filepath.Join(dir, rows[i].Name)
		}
		return rows, nil, err
	}
	p := h.service.provider(id)
	if p == nil {
		return nil, nil, fs.ErrNotExist
	}
	clean, err := vfs.CleanPath(dir)
	if err != nil {
		return nil, nil, err
	}
	rows, err := p.List(ctx, clean)
	for i := range rows {
		rows[i].SourceID = id
	}
	return rows, p, err
}

func (h *ReviewCullHost) ListDirectory(ctx context.Context, id, dir string) ([]uireview.CullEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, p, err := h.directory(ctx, id, dir)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(a, b vfs.Entry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	db, err := h.service.Store()
	if err != nil {
		return nil, err
	}
	var entries []uireview.CullEntry
	var pending []vfs.Entry
	var files []reviewProbeKey
	for _, e := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.IsDir {
			entries = append(entries, uireview.CullEntry{Entry: e})
			continue
		}
		if !reviewMedia(e) {
			continue
		}
		key := reviewKey(e)
		files = append(files, key)
		row, err := h.card(ctx, db, e)
		if err != nil {
			return nil, err
		}
		entries = append(entries, row)
		h.service.mu.Lock()
		_, cached := h.service.probes[key]
		h.service.mu.Unlock()
		if !cached {
			pending = append(pending, e)
		}
	}
	h.probeDirectory(ctx, p, files, pending)
	return entries, nil
}

func (h *ReviewCullHost) card(ctx context.Context, db *store.Store, e vfs.Entry) (uireview.CullEntry, error) {
	// Persist the ID before exposing a card to keyboard shortcuts. A probe
	// merges its result into this row even if the user edits it immediately.
	row := uireview.CullEntry{Entry: e}
	s := h.service
	s.edit.Lock()
	clip, err := db.GetClipByPath(ctx, e.SourceID, e.Path)
	newClip := errors.Is(err, fs.ErrNotExist)
	if newClip {
		key := reviewKey(e)
		err = db.UpsertClip(ctx, store.Clip{SourceID: e.SourceID, Path: e.Path, FileSize: e.Size, MTimeNS: key.mtime})
		if err == nil {
			clip, err = db.GetClipByPath(ctx, e.SourceID, e.Path)
		}
	}
	s.edit.Unlock()
	row.Clip = clip
	if err != nil || newClip {
		return row, err
	}
	subs, err := db.ListSubclips(ctx, clip.ID)
	if err != nil {
		return row, err
	}
	markers, err := db.ListMarkers(ctx, clip.ID)
	row.MarkerCount, row.SubclipCount = len(markers), len(subs)
	return row, err
}

func (h *ReviewCullHost) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	if h.cancelNext != nil {
		h.cancelNext()
		h.cancelNext = nil
	}
	h.listed = nil
}

// runBrowse owns the lifetime of background work. Slots are shared between
// windows and successive directories. Close cancels both active and queued jobs.
func (s *ReviewService) runBrowse(parent context.Context, work func(context.Context)) context.CancelFunc {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if s.browseCtx == nil {
		s.browseCtx, s.stop = context.WithCancel(context.Background())
		s.slots = make(chan struct{}, 3)
	}
	ctx, cancel := context.WithCancel(s.browseCtx)
	stop := context.AfterFunc(parent, cancel)
	s.workers.Go(func() {
		defer stop()
		defer cancel()
		work(ctx)
	})
	return cancel
}

func (h *ReviewCullHost) probeDirectory(parent context.Context, p vfs.Provider, files []reviewProbeKey, pending []vfs.Entry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A refresh after a completed pass must not queue the same directory
	// again, even when a large shoot exceeds the in-memory probe cache.
	if slices.Equal(h.listed, files) {
		return
	}
	if h.cancel != nil {
		h.cancel()
	}
	if h.cancelNext != nil {
		h.cancelNext()
		h.cancelNext = nil
	}
	h.listed = files
	h.generation++
	generation := h.generation
	if len(files) == 0 {
		return
	}
	s := h.service
	h.cancel = s.runBrowse(parent, func(ctx context.Context) {
		var group sync.WaitGroup
		// Acquire before launching so even huge folders use at most three
		// workers rather than one goroutine per file.
		submit := func(job func(context.Context)) bool {
			select {
			case <-ctx.Done():
				return false
			case s.slots <- struct{}{}:
			}
			group.Go(func() {
				defer func() { <-s.slots }()
				task, done := context.WithTimeout(ctx, 20*time.Second)
				defer done()
				job(task)
			})
			return true
		}
		if p != nil && p.Kind() != vfs.SourceLocal && len(files) > 1 {
			submit(func(ctx context.Context) { s.prefetch(ctx, p, files[1]) })
		}
		for _, file := range pending {
			if !submit(func(ctx context.Context) {
				if _, _, err := s.probeEntry(ctx, file); err != nil && ctx.Err() == nil {
					mediaWarning("probe review clip", err)
				}
			}) {
				break
			}
		}
		group.Wait()
		if ctx.Err() != nil {
			h.mu.Lock()
			if generation == h.generation {
				h.listed = nil
			}
			h.mu.Unlock()
		} else if len(pending) > 0 {
			h.changes.notify()
		}
	})
}

func (h *ReviewCullHost) UpdateClips(ctx context.Context, ids []string, changes store.ClipChanges) error {
	return h.service.updateClips(ctx, ids, changes)
}

func (h *ReviewCullHost) SetRating(ctx context.Context, id string, rating int) error {
	return h.UpdateClips(ctx, []string{id}, store.ClipChanges{Rating: &rating})
}

func (h *ReviewCullHost) SetColorLabel(ctx context.Context, id, label string) error {
	return h.UpdateClips(ctx, []string{id}, store.ClipChanges{ColorLabel: &label})
}

func (h *ReviewCullHost) ToggleRejected(ctx context.Context, id string) error {
	return h.service.toggleRejected(ctx, id)
}

func (h *ReviewCullHost) AssignLUT(ctx context.Context, ids []string, path string) error {
	return h.UpdateClips(ctx, ids, store.ClipChanges{AssignedLUT: &path})
}

func (h *ReviewCullHost) SyncSidecar(ctx context.Context, clipID string) error {
	return h.service.SyncSidecar(ctx, clipID)
}

func (h *ReviewCullHost) OpenInStudio(c store.Clip) {
	if h.onOpenInStudio == nil {
		return
	}
	h.onOpenInStudio(c.SourceID, c.Path)
	// On navigation the second take is warmed. As the user opens further
	// takes, move that single speculative stream forward too.
	s := h.service
	p := s.provider(c.SourceID)
	if p == nil || p.Kind() == vfs.SourceLocal {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.listed, func(k reviewProbeKey) bool { return k.sourceID == c.SourceID && k.remotePath == c.Path })
	if i < 0 || i+1 >= len(h.listed) {
		return
	}
	next := h.listed[i+1]
	if h.cancelNext != nil {
		h.cancelNext()
	}
	h.cancelNext = s.runBrowse(context.Background(), func(ctx context.Context) {
		select {
		case <-ctx.Done():
			return
		case s.slots <- struct{}{}:
		}
		defer func() { <-s.slots }()
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		s.prefetch(ctx, p, next)
	})
}

func (h *ReviewCullHost) ListLUTs() []lut.Entry { return h.service.catalog() }

func (h *ReviewCullHost) ExportClips(ctx context.Context, format uireview.ExportFormat, title string, clips []store.Clip, destPath string, remap map[string]string) error {
	return h.service.ExportBundle(ctx, format, title, clips, destPath, remap)
}

func (h *ReviewCullHost) ExportBundle(ctx context.Context, format uireview.ExportFormat, b export.ExportBundle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dest, err := h.ChooseExportPath(format, b.Title)
	if err != nil || dest == "" {
		return err
	}
	return h.service.writeBundle(ctx, format, b, dest)
}
