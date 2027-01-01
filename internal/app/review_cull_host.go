package app

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/vfs"
	"golang.org/x/image/draw"
)

var _ uireview.CullHost = (*ReviewCullHost)(nil)
var _ uireview.CullChangeNotifier = (*ReviewCullHost)(nil)

type reviewDirectory struct{ sourceID, dir string }

type reviewPoster struct {
	key reviewProbeKey
	bmp *ui.Bitmap
}

const (
	reviewPosterScale = 20 // 16:9 at 320x180
)

func reviewPosterLimit() int {
	if platform.IsMobile() {
		return 64
	}
	return 256
}

type ReviewCullHost struct {
	service          *ReviewService
	onOpenInStudio   func(sourceID, path string)
	ChooseExportPath ReviewExportPathFunc
	thumbCache       *ffmpeg.ThumbnailCache
	mu               sync.Mutex
	cancel           context.CancelFunc
	cancelNext       context.CancelFunc
	listed           []reviewProbeKey
	entries          []uireview.CullEntry // Private working copy for live Welcome refreshes.
	clipIndex        map[string]int
	location         reviewDirectory
	generation       uint64
	posters          map[reviewProbeKey]*list.Element
	recency          list.List
	listeners        map[uint64]func(string, string)
	nextListener     uint64
	refresh          *time.Timer
}

func NewReviewCullHost(s *ReviewService, onOpenInStudio func(string, string)) *ReviewCullHost {
	return &ReviewCullHost{
		service: s, onOpenInStudio: onOpenInStudio, ChooseExportPath: chooseReviewExportPath,
		posters: make(map[reviewProbeKey]*list.Element), listeners: make(map[uint64]func(string, string)),
	}
}

// OnChange retains the original location-independent subscription.
func (h *ReviewCullHost) OnChange(fn func()) func() {
	return h.SubscribeChanges(func(_, _ string) { fn() })
}

// SubscribeChanges reports the caller's navigation identity, including local
// shortcuts. Native listeners run on the UI thread and can safely re-list.
func (h *ReviewCullHost) SubscribeChanges(fn func(sourceID, dir string)) func() {
	if fn == nil {
		return func() {}
	}
	h.mu.Lock()
	h.nextListener++
	id := h.nextListener
	h.listeners[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

// Use a fixed window so a continuous stream of results cannot postpone the
// first refresh until the last file on a large card has been read.
func (h *ReviewCullHost) changedLocked() {
	if h.refresh != nil || len(h.listeners) == 0 {
		return
	}
	generation := h.generation
	h.refresh = time.AfterFunc(100*time.Millisecond, func() {
		if mygo.App.IsReady() {
			mygo.App.WhenReady(func() { h.notify(generation) })
		} else {
			h.notify(generation)
		}
	})
}

func (h *ReviewCullHost) notify(generation uint64) {
	h.mu.Lock()
	if generation != h.generation || h.service.browseCtx.Err() != nil {
		h.mu.Unlock()
		return
	}
	h.refresh = nil
	location := h.location
	listeners := slices.Collect(maps.Values(h.listeners))
	h.mu.Unlock()
	for _, fn := range listeners {
		fn(location.sourceID, location.dir)
	}
}

var reviewQuickDirs = [...]struct{ id, name string }{
	{"local:downloads", "Downloads"},
	{"local:desktop", "Desktop"},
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
	if home != "" {
		for _, shortcut := range reviewQuickDirs {
			dir := filepath.Join(home, shortcut.name)
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				sources = append(sources, uireview.CullSourceItem{ID: shortcut.id, Name: shortcut.name, RootPath: dir, Kind: vfs.SourceLocal, Badge: "LOCAL"})
			}
		}
	}
	for _, dir := range reviewVolumes(home) {
		if dir != root {
			sources = append(sources, uireview.CullSourceItem{ID: "local:volume:" + dir, Name: filepath.Base(dir), RootPath: dir, Kind: vfs.SourceLocal, Badge: "SD / VOL"})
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
		if p.Kind().IsMediaServer() {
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

func reviewVideo(e vfs.Entry) bool {
	if e.MediaKind == "video" {
		return true
	}
	switch strings.ToLower(filepath.Ext(e.Name)) {
	case ".mov", ".mp4", ".m4v", ".mkv", ".avi", ".webm", ".mts", ".m2ts", ".ts", ".mpg", ".mpeg", ".wmv", ".mxf", ".r3d", ".braw", ".crm", ".ari", ".arx", ".cine", ".mjpg", ".mjpeg", ".insv", ".lrv", ".hevc", ".h264", ".h265":
		return true
	}
	return false
}

func reviewMedia(e vfs.Entry) bool {
	if e.MediaKind == "audio" || e.MediaKind == "image" || reviewVideo(e) {
		return true
	}
	switch strings.ToLower(filepath.Ext(e.Name)) {
	case ".wav", ".bwf", ".aif", ".aiff", ".flac", ".m4a", ".mp3", ".aac", ".ogg", ".opus",
		".dng", ".dpx", ".exr", ".jpeg", ".jpg", ".png", ".tif", ".tiff", ".heic", ".arw", ".nef", ".cr2", ".cr3", ".raf", ".rw2":
		return true
	}
	return false
}

// Local source shortcuts all share the same absolute clip identity. Real
// providers keep their own root-relative paths, even on a local mount.
func (h *ReviewCullHost) directory(ctx context.Context, id, dir string) ([]vfs.Entry, vfs.Provider, error) {
	for _, shortcut := range reviewQuickDirs {
		if id == shortcut.id {
			if dir == "" || dir == "/" {
				home, err := os.UserHomeDir()
				if err != nil {
					return nil, nil, err
				}
				dir = filepath.Join(home, shortcut.name)
			}
			id = "local"
			break
		}
	}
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

type reviewCullJob struct {
	file          vfs.Entry
	index         int
	probe, poster bool
	duration      float64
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
	var pending []reviewCullJob
	var files []reviewProbeKey
	local := p == nil || p.Kind() == vfs.SourceLocal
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
		h.service.mu.Lock()
		probe, cached := h.service.probes[key]
		h.service.mu.Unlock()
		if cached && probe.codecLabel != "" {
			row.Clip.TechMeta.Codec = probe.codecLabel
		}
		job := reviewCullJob{file: e, index: len(entries), probe: !cached, duration: row.Clip.TechMeta.DurationSec}
		if local && reviewVideo(e) && (h.service.ff != nil || h.thumbCache != nil) {
			row.Thumbnail = h.cachedPoster(key)
			job.poster = row.Thumbnail == nil
		}
		if job.probe || job.poster {
			pending = append(pending, job)
		}
		entries = append(entries, row)
	}
	h.probeDirectory(ctx, reviewDirectory{id, dir}, p, files, entries, pending)
	return entries, nil
}

func (h *ReviewCullHost) directorySnapshot(id, dir string) ([]uireview.CullEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.location != (reviewDirectory{id, dir}) {
		return nil, context.Canceled
	}
	return slices.Clone(h.entries), nil
}

func (h *ReviewCullHost) cachedPoster(key reviewProbeKey) *ui.Bitmap {
	h.mu.Lock()
	defer h.mu.Unlock()
	if el := h.posters[key]; el != nil {
		h.recency.MoveToFront(el)
		return el.Value.(reviewPoster).bmp
	}
	return nil
}

func (h *ReviewCullHost) cachePosterLocked(key reviewProbeKey, bmp *ui.Bitmap) {
	if existing := h.posters[key]; existing != nil {
		h.recency.Remove(existing)
	} else if h.recency.Len() >= reviewPosterLimit() {
		last := h.recency.Back()
		delete(h.posters, h.recency.Remove(last).(reviewPoster).key)
	}
	h.posters[key] = h.recency.PushFront(reviewPoster{key, bmp})
}

// Match the 360px poster key used by Welcome and the playlist. Only workers
// resolve local roots, touch the disk cache, invoke FFmpeg or convert pixels.
func (h *ReviewCullHost) loadPoster(ctx context.Context, file vfs.Entry, duration float64, scale int) *ui.Bitmap {
	path, err := h.service.localFile(ctx, file.SourceID, file.Path)
	if err != nil {
		return nil
	}
	const width = 360
	key, err := ffmpeg.NewCacheKey(path, width)
	if err != nil {
		return nil
	}
	if cache := h.thumbCache; cache != nil {
		timeline := key
		timeline.Width = ffmpeg.TimelineThumbnailPixelWidth
		for _, candidate := range []ffmpeg.CacheKey{key, timeline} {
			if frame, hit, err := cache.LookupFrame(ctx, candidate, 0); err == nil && hit {
				return reviewPosterBitmap(frame, scale)
			}
		}
	}
	if h.service.ff == nil || ctx.Err() != nil {
		return nil
	}
	frame, batch, err := h.service.ff.ExtractPoster(ctx, path, width, min(duration*.2, 15))
	if err != nil || ctx.Err() != nil {
		return nil
	}
	if h.thumbCache != nil {
		_ = h.thumbCache.StoreBatch(key, batch)
	}
	return reviewPosterBitmap(frame, scale)
}

// Fit the entire picture, including anamorphic or portrait footage, into
// a 16:9 frame without cropping the edges a reviewer needs to inspect.
func reviewPosterBitmap(frame model.Thumbnail, scale int) *ui.Bitmap {
	width, height := 16*scale, 9*scale
	src := &image.RGBA{Pix: frame.RGBA, Stride: frame.Width * 4, Rect: image.Rect(0, 0, frame.Width, frame.Height)}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(dst, dst.Bounds(), image.Black, image.Point{}, draw.Src)
	w, h := width, height
	if frame.Width*height > frame.Height*width {
		h = max(1, width*frame.Height/frame.Width)
	} else {
		w = max(1, height*frame.Width/frame.Height)
	}
	rect := image.Rect(0, 0, w, h).Add(image.Pt((width-w)/2, (height-h)/2))
	draw.BiLinear.Scale(dst, rect, src, src.Bounds(), draw.Src, nil)
	return ui.NewBitmap(dst)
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
	h.cancelDirectoryLocked()
	clear(h.listeners)
	clear(h.posters)
	h.recency.Init()
}

func (h *ReviewCullHost) cancelDirectoryLocked() {
	h.generation++
	if h.refresh != nil {
		h.refresh.Stop()
		h.refresh = nil
	}
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	if h.cancelNext != nil {
		h.cancelNext()
		h.cancelNext = nil
	}
	h.listed = nil
	h.entries = nil
	h.clipIndex = nil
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

func (h *ReviewCullHost) probeDirectory(parent context.Context, location reviewDirectory, p vfs.Provider, files []reviewProbeKey, entries []uireview.CullEntry, pending []reviewCullJob) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A refresh after a completed pass must not queue the same directory
	// again, even when a large shoot exceeds the in-memory probe cache.
	if h.location == location && len(h.entries) == len(entries) && slices.Equal(h.listed, files) {
		// Keep active cards visible even when the directory exceeds the LRU.
		for i := range entries {
			entries[i].Thumbnail = h.entries[i].Thumbnail
			if !entries[i].Clip.UpdatedAt.Before(h.entries[i].Clip.UpdatedAt) {
				h.entries[i] = entries[i]
			}
		}
		return
	}
	h.cancelDirectoryLocked()
	h.location, h.listed = location, files
	h.entries = slices.Clone(entries)
	h.clipIndex = make(map[string]int, len(files))
	for i, row := range entries {
		if row.Clip.ID != "" {
			h.clipIndex[row.Clip.ID] = i
		}
	}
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
		// The visible snapshot retains even evicted bitmaps. On large shoots
		// size new frames to roughly the same pixel budget as the LRU.
		scale := reviewPosterScale
		budget := reviewPosterLimit() * reviewPosterScale * reviewPosterScale
		for scale > 1 && len(files) > budget/(scale*scale) {
			scale--
		}
		for _, job := range pending {
			if !submit(func(ctx context.Context) {
				h.enrichCard(ctx, generation, job, scale)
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
		}
	})
}

func (h *ReviewCullHost) enrichCard(ctx context.Context, generation uint64, job reviewCullJob, scale int) {
	if job.probe {
		clip, probe, err := h.service.probeEntry(ctx, job.file)
		if err != nil && ctx.Err() == nil {
			mediaWarning("probe review clip", err)
		}
		if clip != nil && ctx.Err() == nil {
			job.duration = clip.TechMeta.DurationSec
			if probe != nil {
				clip.TechMeta.Codec = reviewCodecLabel(probe.CodecName, probe.Profile)
			}
			h.mu.Lock()
			if generation == h.generation {
				// A rating or note may have changed since the probe committed.
				c := &h.entries[job.index].Clip
				c.TechMeta, c.StartTC, c.ReelName = clip.TechMeta, clip.StartTC, clip.ReelName
				c.FPSNum, c.FPSDen, c.DropFrame = clip.FPSNum, clip.FPSDen, clip.DropFrame
				c.FileSize, c.MTimeNS = clip.FileSize, clip.MTimeNS
				c.UpdatedAt = clip.UpdatedAt
				h.changedLocked()
			}
			h.mu.Unlock()
		}
	}
	if !job.poster || ctx.Err() != nil {
		return
	}
	bmp := h.loadPoster(ctx, job.file, job.duration, scale)
	if bmp == nil || ctx.Err() != nil {
		return
	}
	h.mu.Lock()
	if generation == h.generation {
		h.entries[job.index].Thumbnail = bmp
		h.cachePosterLocked(reviewKey(job.file), bmp)
		h.changedLocked()
	}
	h.mu.Unlock()
}

func (h *ReviewCullHost) UpdateClips(ctx context.Context, ids []string, changes store.ClipChanges) error {
	if err := h.service.updateClips(ctx, ids, changes); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		i, ok := h.clipIndex[id]
		if !ok {
			continue
		}
		c := &h.entries[i].Clip
		if changes.Rating != nil {
			c.Rating = *changes.Rating
		}
		if changes.ColorLabel != nil {
			c.ColorLabel = *changes.ColorLabel
		}
		if changes.Rejected != nil {
			c.Rejected = *changes.Rejected
		}
		if changes.AssignedLUT != nil {
			c.AssignedLUT = *changes.AssignedLUT
		}
		if changes.Notes != nil {
			c.Notes = *changes.Notes
		}
	}
	return nil
}

func (h *ReviewCullHost) SetRating(ctx context.Context, id string, rating int) error {
	return h.UpdateClips(ctx, []string{id}, store.ClipChanges{Rating: &rating})
}

func (h *ReviewCullHost) SetColorLabel(ctx context.Context, id, label string) error {
	return h.UpdateClips(ctx, []string{id}, store.ClipChanges{ColorLabel: &label})
}

func (h *ReviewCullHost) ToggleRejected(ctx context.Context, id string) error {
	if err := h.service.toggleRejected(ctx, id); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if i, ok := h.clipIndex[id]; ok {
		c := &h.entries[i].Clip
		c.Rejected = !c.Rejected
	}
	return nil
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
