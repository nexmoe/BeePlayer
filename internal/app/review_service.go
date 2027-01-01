package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review/bridge"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// JSON is supported by the report writer but has no menu item in AllExportFormats.
const ExportJSONReport uireview.ExportFormat = "json_report"

// ReviewService borrows the app's preferences, providers and FFmpeg controller.
// Constructing it starts no workers, opens no files and registers no listeners.
type ReviewService struct {
	onSyncChange func()
	dataDir      string
	cfg          *config.Store
	vfsReg       *vfs.Registry
	ff           *ffmpeg.Controller

	mu        sync.Mutex
	closed    bool
	db        *store.Store
	gateway   *vfs.Gateway
	origins   map[string]sourcePathKey
	warmKey   reviewProbeKey
	warm      *vfs.StreamSession
	probes    map[reviewProbeKey]reviewCachedProbe
	pending   map[reviewProbeKey]chan struct{}
	stop      context.CancelFunc
	workers   sync.WaitGroup
	browseCtx context.Context
	slots     chan struct{}

	// UpsertClip replaces the whole row. Serialize its read/merge/write with
	// user edits, without holding a lock during ffprobe or network reads.
	edit     sync.Mutex
	discover sync.Once
	dirs     []string
	plugins  bridge.Registry
}

func NewReviewService(dataDir string, cfg *config.Store, reg *vfs.Registry, ff *ffmpeg.Controller) *ReviewService {
	return &ReviewService{dataDir: dataDir, cfg: cfg, vfsReg: reg, ff: ff}
}

func (s *ReviewService) Store() (*store.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fs.ErrClosed
	}
	if s.db == nil {
		if s.dataDir == "" {
			return nil, fs.ErrInvalid
		}
		db, err := store.Open(filepath.Join(s.dataDir, "review.db"))
		if err != nil {
			return nil, err
		}
		s.db = db
	}
	return s.db, nil
}

func (s *ReviewService) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	if s.stop != nil {
		s.stop()
	}
	db, gw := s.db, s.gateway
	s.probes = nil
	s.mu.Unlock()
	s.workers.Wait()
	var err error
	if gw != nil {
		err = gw.Close()
	}
	if db != nil {
		err = errors.Join(err, db.Close())
	}
	return err
}

// LUTLibrary is a detached snapshot. Discovery is read-only and system
// directories are never written back into the user's preferences.
func (s *ReviewService) LUTLibrary() *lut.Library {
	s.discover.Do(func() { s.dirs = lut.Discover(lut.SystemRoots()) })
	return &lut.Library{Directories: append(s.cfg.ReviewLUTDirs(), s.dirs...), Favorites: s.cfg.ReviewFavoriteLUTs()}
}

func (s *ReviewService) Matcher() *lut.Matcher {
	return &lut.Matcher{Defaults: s.cfg.ReviewAutoMatchRules()}
}
func (s *ReviewService) Bridge() *bridge.Registry { return &s.plugins }

func (s *ReviewService) catalog() []lut.Entry {
	entries, err := s.LUTLibrary().Scan(nil, "")
	mediaWarning("scan review LUTs", err)
	return entries
}

func (s *ReviewService) provider(id string) vfs.Provider {
	if s.vfsReg == nil {
		return nil
	}
	p, _ := s.vfsReg.Get(id)
	return p
}

// Keep source-relative paths in SQLite. Only the decoder sees a short-lived
// loopback URL. Registered local roots must resolve through PlaybackPath.
func (s *ReviewService) localFile(ctx context.Context, sourceID, name string) (string, error) {
	if strings.Contains(name, "://") {
		return "", fs.ErrInvalid
	}
	if p := s.provider(sourceID); p != nil && !(sourceID == "local" && filepath.IsAbs(name)) {
		if local, ok := p.(*vfs.Local); ok {
			return local.PlaybackPath(ctx, name)
		}
		return "", fs.ErrInvalid
	}
	if !filepath.IsAbs(name) && sourceID != "" && sourceID != "local" {
		return "", fs.ErrInvalid
	}
	return name, nil
}

func (s *ReviewService) openStream(ctx context.Context, p vfs.Provider, name string, playback bool) (*vfs.StreamSession, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, fs.ErrClosed
	}
	if playback && s.warm != nil && s.warmKey.sourcePathKey == (sourcePathKey{p.ID(), name}) {
		stream, key := s.warm, s.warmKey
		s.warm = nil
		s.mu.Unlock()
		info, err := p.Stat(ctx, name)
		if err == nil && key == reviewKey(info) {
			return stream, nil
		}
		_ = stream.Close()
		if err != nil {
			return nil, err
		}
		return s.openStream(ctx, p, name, false)
	}
	if s.gateway == nil {
		gw, err := vfs.NewGateway()
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		s.gateway = gw
	}
	gw := s.gateway
	s.mu.Unlock()
	return gw.Open(ctx, p, name)
}

// PlaybackURL also lets the Studio opener consume the prefetched gateway
// stream. Release it when the player finishes with this file.
func (s *ReviewService) PlaybackURL(ctx context.Context, sourceID, name string) (string, func(), error) {
	input, release, err := s.mediaInput(ctx, sourceID, name, true)
	if err != nil {
		return "", nil, err
	}
	if input == name {
		return input, release, nil
	}
	s.mu.Lock()
	if s.origins == nil {
		s.origins = make(map[string]sourcePathKey)
	}
	s.origins[input] = sourcePathKey{sourceID, name}
	s.mu.Unlock()
	return input, func() {
		s.mu.Lock()
		delete(s.origins, input)
		s.mu.Unlock()
		release()
	}, nil
}

func (s *ReviewService) mediaInput(ctx context.Context, sourceID, name string, playback bool) (string, func(), error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if strings.Contains(name, "://") {
		u, err := url.Parse(name)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return "", nil, fs.ErrInvalid
		}
		return name, func() {}, nil
	}
	p := s.provider(sourceID)
	_, local := p.(*vfs.Local)
	if path, err := s.localFile(ctx, sourceID, name); err == nil {
		return path, func() {}, nil
	} else if p == nil || local {
		return "", nil, err
	}
	stream, err := s.openStream(ctx, p, name, playback)
	if err != nil {
		return "", nil, err
	}
	return stream.URL, func() { _ = stream.Close() }, nil
}

// Prime the gateway's own block cache, not a separate throwaway read. There
// is at most one speculative stream retained between directory selections.
func (s *ReviewService) prefetch(ctx context.Context, p vfs.Provider, key reviewProbeKey) {
	s.mu.Lock()
	ready := s.warm != nil && s.warmKey == key
	s.mu.Unlock()
	if ready {
		return
	}
	stream, err := s.openStream(ctx, p, key.remotePath, false)
	if err != nil {
		return
	}
	defer func() {
		if stream != nil {
			_ = stream.Close()
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Range", "bytes=0-0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusPartialContent {
		return
	}
	if _, err = io.CopyN(io.Discard, res.Body, 1); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return
	}
	if s.warm != nil {
		_ = s.warm.Close()
	}
	s.warmKey, s.warm = key, stream
	stream = nil
}

type reviewProbeKey struct {
	sourcePathKey
	size, mtime int64
	etag        string
}

type reviewCachedProbe struct {
	raw        []byte
	codecLabel string // Avoid decoding a full probe for every card on refresh.
}

func reviewKey(e vfs.Entry) reviewProbeKey {
	key := reviewProbeKey{sourcePathKey: sourcePathKey{e.SourceID, e.Path}, size: e.Size, etag: e.ETag}
	// Direct local stat and vfs.Local.List describe the same file.
	if e.SourceID == "local" && filepath.IsAbs(e.Path) {
		key.etag = ""
	}
	if !e.ModTime.IsZero() {
		key.mtime = e.ModTime.UnixNano()
	}
	return key
}

func (s *ReviewService) ProbeClip(ctx context.Context, sourceID, mediaPath string) (*store.Clip, *ffmpeg.ReviewProbeResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if strings.Contains(mediaPath, "://") {
		s.mu.Lock()
		origin, known := s.origins[mediaPath]
		s.mu.Unlock()
		if known {
			sourceID, mediaPath = origin.sourceID, origin.remotePath
		}
	}
	if mediaPath == "" {
		return nil, nil, fs.ErrInvalid
	}
	e := vfs.Entry{SourceID: sourceID, Path: mediaPath}
	if !strings.Contains(mediaPath, "://") {
		if p := s.provider(sourceID); p != nil && !(sourceID == "local" && filepath.IsAbs(mediaPath)) {
			info, err := p.Stat(ctx, mediaPath)
			if err != nil {
				return nil, nil, err
			}
			if info.IsDir {
				return nil, nil, fs.ErrInvalid
			}
			e.Size, e.ModTime, e.ETag = info.Size, info.ModTime, info.ETag
		} else {
			info, err := os.Stat(mediaPath)
			if err != nil {
				return nil, nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, nil, fs.ErrInvalid
			}
			e.Size, e.ModTime = info.Size(), info.ModTime()
		}
	}
	return s.probeEntry(ctx, e)
}

func (s *ReviewService) probeEntry(ctx context.Context, e vfs.Entry) (*store.Clip, *ffmpeg.ReviewProbeResult, error) {
	db, err := s.Store()
	if err != nil {
		return nil, nil, err
	}
	key := reviewKey(e)
	// Share simultaneous foreground and background probes. A fresh database
	// read on cache hits always includes ratings made since the probe.
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, nil, fs.ErrClosed
		}
		if cached, ok := s.probes[key]; ok {
			s.mu.Unlock()
			clip, err := db.GetClipByPath(ctx, e.SourceID, e.Path)
			if errors.Is(err, fs.ErrNotExist) {
				s.mu.Lock()
				delete(s.probes, key)
				s.mu.Unlock()
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			var probe *ffmpeg.ReviewProbeResult
			if err = json.Unmarshal(cached.raw, &probe); err != nil {
				return nil, nil, err
			}
			return &clip, probe, nil
		}
		if done := s.pending[key]; done != nil {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-done:
				continue
			}
		}
		if s.pending == nil {
			s.pending = make(map[reviewProbeKey]chan struct{})
		}
		done := make(chan struct{})
		s.pending[key] = done
		s.mu.Unlock()
		defer func() { s.mu.Lock(); delete(s.pending, key); close(done); s.mu.Unlock() }()
		break
	}

	var probe *ffmpeg.ReviewProbeResult
	var meta store.TechMeta
	if s.ff != nil {
		input, release, err := s.mediaInput(ctx, e.SourceID, e.Path, false)
		if err != nil {
			return nil, nil, err
		}
		defer release()
		// Unsupported camera formats and absent tools must still be rateable.
		probe, _ = s.ff.ProbeReviewMetadata(ctx, input)
		if probe != nil {
			meta = s.technicalMetadata(ctx, input, probe)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.edit.Lock()
	defer s.edit.Unlock()
	clip, err := db.GetClipByPath(ctx, e.SourceID, e.Path)
	if errors.Is(err, fs.ErrNotExist) {
		clip = store.Clip{SourceID: e.SourceID, Path: e.Path}
	} else if err != nil {
		return nil, nil, err
	}
	clip.FileSize, clip.MTimeNS = key.size, key.mtime
	if probe != nil {
		clip.TechMeta = meta
		clip.FPSNum, clip.FPSDen = int64(probe.FPSNum), int64(probe.FPSDen)
		rate, err := timecode.RateFromFPS(float64(probe.FPSNum)/float64(probe.FPSDen), probe.DropFrame)
		if err == nil {
			clip.FPSNum, clip.FPSDen = int64(rate.Num), int64(rate.Den)
		}
		src := timecode.Extract(rate, e.Path, map[string]string{"timecode": probe.Timecode, "reel_name": probe.ReelName}, probe.CameraMetadata)
		clip.ReelName, clip.StartTC, clip.DropFrame = src.ReelName, "", src.Timecode.Rate.DropFrame
		if src.HasTimecode {
			clip.StartTC = src.Timecode.String()
		}
	} else if clip.ReelName == "" {
		clip.ReelName = timecode.Extract(timecode.Rate{}, e.Path, nil).ReelName
	}
	clip.UpdatedAt = time.Now()
	if err = db.UpsertClip(ctx, clip); err != nil {
		return nil, nil, err
	}
	clip, err = db.GetClipByPath(ctx, e.SourceID, e.Path)
	if err != nil {
		return nil, nil, err
	}
	s.cacheProbe(key, probe)
	return &clip, probe, s.autoSave(ctx, db, clip)
}

// Store encoded probe data so caller-owned maps (including nested side
// data from ffprobe) can never mutate the next caller's result.
func (s *ReviewService) cacheProbe(key reviewProbeKey, probe *ffmpeg.ReviewProbeResult) {
	if probe == nil {
		return
	} // transient tool or network failures may be retried
	raw, err := json.Marshal(probe)
	if err != nil || len(raw) > 256<<10 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.probes == nil {
		s.probes = make(map[reviewProbeKey]reviewCachedProbe)
	}
	if len(s.probes) >= 512 {
		for k := range s.probes {
			delete(s.probes, k)
			break
		}
	}
	s.probes[key] = reviewCachedProbe{raw: raw, codecLabel: reviewCodecLabel(probe.CodecName, probe.Profile)}
}

func (s *ReviewService) technicalMetadata(ctx context.Context, input string, p *ffmpeg.ReviewProbeResult) store.TechMeta {
	m := store.TechMeta{Codec: p.CodecName, BitDepth: p.BitDepth, ChromaSubsampling: p.ChromaSubsampling,
		ColorPrimaries: p.ColorPrimaries, ColorTransfer: p.ColorTransfer, ColorRange: p.ColorRange,
		CameraVendor: p.CameraMake, CameraModel: p.CameraModel}
	if len(p.AudioStreams) > 0 {
		m.AudioChannels, m.AudioLayout = p.AudioStreams[0].Channels, p.AudioStreams[0].ChannelLayout
	}
	// ReviewProbeResult lacks dimensions and duration. ProbeMediaMetadata
	// accepts filesystem paths only, so ask for just these fields on VFS.
	if !strings.Contains(input, "://") {
		if basic, err := s.ff.ProbeMediaMetadata(ctx, input); err == nil {
			m.Width, m.Height, m.DurationSec = basic.Width, basic.Height, basic.DurationSec
		}
	} else {
		raw, err := reviewRemoteTool(ctx, firstNonempty(s.ff.FFprobe, "ffprobe"), "-select_streams", "V:0", "-show_entries", "stream=width,height:format=duration", "-of", "json", "-i", input)
		var info struct {
			Streams []struct{ Width, Height int }
			Format  struct{ Duration string }
		}
		if err == nil && json.Unmarshal(raw, &info) == nil {
			if len(info.Streams) > 0 {
				m.Width, m.Height = info.Streams[0].Width, info.Streams[0].Height
			}
			m.DurationSec, _ = strconv.ParseFloat(info.Format.Duration, 64)
		}
	}
	return m
}

// The controller's poster and basic media helpers only accept local files.
// Keep remote inputs network-only, including nested playlists.
func reviewRemoteTool(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, append([]string{"-v", "error", "-protocol_whitelist", "http,https,tcp,tls,crypto"}, args...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	const limit = 16 << 20
	data, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	if len(data) > limit || readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.Join(readErr, errors.New("invalid FFmpeg output"))
	}
	return data, cmd.Wait()
}

func (s *ReviewService) SyncSidecar(ctx context.Context, clipID string) error {
	db, err := s.Store()
	if err != nil {
		return err
	}
	s.edit.Lock()
	defer s.edit.Unlock()
	clip, err := db.GetClip(ctx, clipID)
	if err != nil {
		return err
	}
	name, err := s.localFile(ctx, clip.SourceID, clip.Path)
	if err != nil {
		return err
	}
	return db.SyncClipToSidecar(ctx, clip.ID, name)
}

// Called under edit. Never replace a portable review from another machine
// just because a directory was browsed. ImportSidecar merges it explicitly.
func (s *ReviewService) autoSave(ctx context.Context, db *store.Store, clip store.Clip) error {
	if !s.cfg.Bool(config.KeyReviewSidecarAutoSave) {
		return nil
	}
	name, err := s.localFile(ctx, clip.SourceID, clip.Path)
	if errors.Is(err, fs.ErrInvalid) {
		return nil
	}
	if err != nil {
		return err
	}
	old, err := store.ReadSidecar(name)
	if err == nil && old.Clip.ID != clip.ID {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return db.SyncClipToSidecar(ctx, clip.ID, name)
}

func (s *ReviewService) ImportSidecar(ctx context.Context, mediaPath string) (*store.Clip, error) {
	db, err := s.Store()
	if err != nil {
		return nil, err
	}
	s.edit.Lock()
	defer s.edit.Unlock()
	clip, err := db.ImportSidecarIntoStore(ctx, mediaPath)
	if err != nil {
		return nil, err
	}
	return &clip, nil
}

func (s *ReviewService) update(ctx context.Context, ids []string, fn func(*store.Store) error) error {
	db, err := s.Store()
	if err != nil {
		return err
	}
	s.edit.Lock()
	defer s.edit.Unlock()
	if err = fn(db); err != nil {
		return err
	}
	if s.onSyncChange != nil {
		s.onSyncChange()
	}
	if !s.cfg.Bool(config.KeyReviewSidecarAutoSave) {
		return nil
	}
	var issues []error
	for _, id := range ids {
		clip, err := db.GetClip(ctx, id)
		if err == nil {
			err = s.autoSave(ctx, db, clip)
		}
		if err != nil {
			issues = append(issues, err)
		}
	}
	return errors.Join(issues...)
}

func (s *ReviewService) updateClips(ctx context.Context, ids []string, changes store.ClipChanges) error {
	return s.update(ctx, ids, func(db *store.Store) error { return db.UpdateClips(ctx, ids, changes) })
}

func (s *ReviewService) toggleRejected(ctx context.Context, id string) error {
	return s.update(ctx, []string{id}, func(db *store.Store) error {
		c, err := db.GetClip(ctx, id)
		if err != nil {
			return err
		}
		return db.SetRejected(ctx, id, !c.Rejected)
	})
}

func (s *ReviewService) ExportBundle(ctx context.Context, format uireview.ExportFormat, title string, clips []store.Clip, destPath string, pathRemap map[string]string) error {
	b := export.ExportBundle{Title: title}
	for _, from := range slices.Sorted(maps.Keys(pathRemap)) {
		b.PathRemap = append(b.PathRemap, export.PathRemap{FromPrefix: from, ToPrefix: pathRemap[from]})
	}
	for _, clip := range clips {
		b.Clips = append(b.Clips, export.ClipBundle{Clip: clip})
	}
	return s.writeBundle(ctx, format, b, destPath)
}

// Public commands use hyphens, while the existing HUD uses underscores.
func reviewFormat(format uireview.ExportFormat) uireview.ExportFormat {
	return uireview.ExportFormat(strings.ReplaceAll(string(format), "-", "_"))
}

func (s *ReviewService) writeBundle(ctx context.Context, format uireview.ExportFormat, b export.ExportBundle, dest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	format = reviewFormat(format)
	if dest == "" || len(b.Clips) == 0 {
		return fs.ErrInvalid
	}
	db, err := s.Store()
	if err != nil {
		return err
	}
	for _, name := range []string{"review.db", "library.db", "library.sqlite"} {
		if sameReviewPath(filepath.Join(s.dataDir, name), dest) {
			return fmt.Errorf("export would replace a database: %w", fs.ErrInvalid)
		}
	}
	b.PathRemap = slices.Clone(b.PathRemap)
	b.Clips = slices.Clone(b.Clips)
	for i := range b.Clips {
		row := &b.Clips[i]
		if row.Clip.ID != "" {
			row.Clip, err = db.GetClip(ctx, row.Clip.ID)
			if err != nil {
				return err
			}
			if row.Subclips == nil {
				row.Subclips, err = db.ListSubclips(ctx, row.Clip.ID)
				if err != nil {
					return err
				}
			}
			if row.Markers == nil {
				row.Markers, err = db.ListMarkers(ctx, row.Clip.ID)
				if err != nil {
					return err
				}
			}
		}
		if row.Clip.TechMeta.DurationSec == 0 && len(row.Subclips) == 0 && s.ff != nil && format != uireview.ExportHTMLReport && format != uireview.ExportMarkdownReport && format != ExportJSONReport {
			clip, _, err := s.ProbeClip(ctx, row.Clip.SourceID, row.Clip.Path)
			if err != nil {
				return err
			}
			row.Clip = *clip
		}
		if b.FPSNum == 0 && row.Clip.FPSNum > 0 {
			b.FPSNum, b.FPSDen, b.DropFrame = row.Clip.FPSNum, row.Clip.FPSDen, row.Clip.DropFrame
		}
		if name, err := s.localFile(ctx, row.Clip.SourceID, row.Clip.Path); err == nil {
			if sameReviewPath(name, dest) {
				return fmt.Errorf("export would replace source media: %w", fs.ErrInvalid)
			}
			if name != row.Clip.Path {
				b.PathRemap = append(b.PathRemap, export.PathRemap{SourceID: row.Clip.SourceID, FromPrefix: row.Clip.Path, ToPrefix: name})
			}
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".bee-export-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	switch format {
	case uireview.ExportFCPXML:
		err = export.ExportFCPXML(tmp, b)
	case uireview.ExportPremiereXML:
		err = export.ExportPremiereXML(tmp, b)
	case uireview.ExportEDL:
		err = export.ExportEDL(tmp, b)
	case uireview.ExportResolveCSV:
		err = export.ExportResolveCSV(tmp, b)
	case uireview.ExportOTIO:
		err = export.ExportOTIO(tmp, b)
	case uireview.ExportHTMLReport:
		var capture export.FrameCaptureFunc
		if s.ff != nil {
			capture = s.capture
		}
		err = export.ExportHTMLReport(ctx, tmp, b, capture)
	case uireview.ExportMarkdownReport:
		err = export.ExportMarkdownReport(tmp, b)
	case ExportJSONReport:
		err = export.ExportJSONReport(tmp, b)
	default:
		return fmt.Errorf("unsupported review export %q: %w", format, fs.ErrInvalid)
	}
	if err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func sameReviewPath(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

func (s *ReviewService) capture(ctx context.Context, c store.Clip, sec float64) ([]byte, error) {
	input, release, err := s.mediaInput(ctx, c.SourceID, c.Path, false)
	if err != nil {
		return nil, err
	}
	defer release()
	if !strings.Contains(input, "://") {
		return s.ff.ExtractPosterJPEG(ctx, input, 1280, sec)
	}
	return reviewRemoteTool(ctx, firstNonempty(s.ff.FFmpeg, "ffmpeg"), "-nostdin", "-ss", strconv.FormatFloat(sec, 'f', 9, 64), "-i", input,
		"-map", "0:V:0", "-frames:v", "1", "-vf", "scale=1280:-2", "-c:v", "mjpeg", "-f", "image2pipe", "pipe:1")
}

type ReviewExportPathFunc func(uireview.ExportFormat, string) (string, error)

func chooseReviewExportPath(format uireview.ExportFormat, title string) (string, error) {
	if !mygo.App.IsReady() {
		return "", errors.New("review export requires a destination")
	}
	ext := ".json"
	for _, meta := range uireview.AllExportFormats {
		if meta.Format == reviewFormat(format) {
			ext = meta.Ext
			break
		}
	}
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Title: i18n.T("review.export.title"), DefaultPath: filepath.Base(firstNonempty(title, "Review")) + ext})
}
