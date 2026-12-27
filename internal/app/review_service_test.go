package app

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func reviewOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func reviewFixture(t *testing.T, ff *ffmpeg.Controller) (*ReviewService, string) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
	reviewOK(t, err)
	reg := &vfs.Registry{}
	s := NewReviewService(dir, cfg, reg, ff)
	t.Cleanup(func() {
		reviewOK(t, s.Close())
		reviewOK(t, reg.Close())
	})
	return s, dir
}

func reviewFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	reviewOK(t, os.WriteFile(p, []byte(content), 0600))
	return p
}

func TestReviewService(t *testing.T) {
	t.Run("user can start Cinema and browse LUTs without creating a review or media database", func(t *testing.T) {
		// Given a custom transform and no databases.
		s, dir := reviewFixture(t, nil)
		table := reviewFile(t, dir, "Sony_SLog3_Rec709.cube", "")
		reviewOK(t, s.cfg.Set(config.KeyReviewLUTDirs, []string{dir}))
		reviewOK(t, s.cfg.Set(config.KeyReviewFavoriteLUTs, []string{table}))
		reviewOK(t, s.cfg.Set(config.KeyReviewAutoMatchRules, map[lut.LogProfile]string{lut.SLog3: table}))
		// When choosing a favorite and opening the empty provider registry.
		entries := NewReviewCullHost(s, nil).ListLUTs()
		if !slices.Contains(entries, lut.Entry{Path: table, Name: filepath.Base(table), Favorite: true}) ||
			s.Matcher().Match(lut.Clip{Transfer: "slog3"}, nil) != table || len(s.Bridge().List()) != 0 {
			t.Fatal(entries)
		}
		// Then only an explicit request to save review data opens review.db.
		for _, name := range []string{"review.db", "library.db", "library.sqlite"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(name, err)
			}
		}
		db, err := s.Store()
		reviewOK(t, err)
		_, err = os.Stat(filepath.Join(dir, "review.db"))
		reviewOK(t, err)
		again, err := s.Store()
		reviewOK(t, err)
		if again != db {
			t.Fatal("opened a second database")
		}
		reviewOK(t, s.Close())
		if _, err := s.Store(); !errors.Is(err, fs.ErrClosed) {
			t.Fatal(err)
		}
	})

	t.Run("user can review files without ffprobe and restore notes without touching media_items", func(t *testing.T) {
		// Given a separate movie library and a camera original.
		ctx := t.Context()
		s, dir := reviewFixture(t, &ffmpeg.Controller{FFprobe: filepath.Join(t.TempDir(), "missing")})
		lib, err := library.Open(ctx, filepath.Join(dir, "library.db"))
		reviewOK(t, err)
		defer lib.Close()
		reviewOK(t, lib.PutMediaItem(ctx, library.MediaItem{ID: "movie", Kind: "movie", Title: "Keep", Rating: 9}))
		path := reviewFile(t, dir, "take.mov", "original")
		reviewOK(t, s.cfg.Set(config.KeyReviewSidecarAutoSave, true))
		// When saving a review, then restoring its sidecar over another edit.
		clip, probe, err := s.ProbeClip(ctx, "local", path)
		reviewOK(t, err)
		if probe != nil || clip.FileSize != 8 || clip.ID == "" {
			t.Fatal(clip, probe)
		}
		reviewOK(t, NewReviewCullHost(s, nil).SetRating(ctx, clip.ID, 5))
		db, err := s.Store()
		reviewOK(t, err)
		reviewOK(t, db.SetRating(ctx, clip.ID, 1))
		_, err = db.CreateMarker(ctx, store.Marker{ClipID: clip.ID, Body: "Keep this too"})
		reviewOK(t, err)
		got, err := s.ImportSidecar(ctx, path)
		reviewOK(t, err)
		// Then both the rating and newer marker survive and the movie library stays independent.
		markers, err := db.ListMarkers(ctx, clip.ID)
		reviewOK(t, err)
		items, err := lib.ListMediaItems(ctx)
		reviewOK(t, err)
		data, err := os.ReadFile(path)
		reviewOK(t, err)
		if got.ID != clip.ID || got.Rating != 5 || len(markers) != 1 || markers[0].Body != "Keep this too" ||
			len(items) != 1 || items[0].Title != "Keep" || items[0].Rating != 9 || string(data) != "original" {
			t.Fatal(got, markers, items, string(data))
		}
	})
}

// A mock NAS backed by real, rooted files exercises the same Range contract
// as local media while forcing reads through the loopback gateway.
type reviewNAS struct {
	vfs.Provider
	kind       vfs.SourceKind
	firstBlock chan string
}

func (n *reviewNAS) Kind() vfs.SourceKind { return n.kind }
func (n *reviewNAS) OpenRange(ctx context.Context, name string, off, size int64) (vfs.ReadSeekCloser, int64, error) {
	r, total, err := n.Provider.OpenRange(ctx, name, off, size)
	if err == nil && off == 0 && size > 0 {
		select {
		case n.firstBlock <- name:
		default:
		}
	}
	return r, total, err
}

func reviewRemote(t *testing.T, s *ReviewService, dir, id string, kind vfs.SourceKind) *reviewNAS {
	t.Helper()
	p, err := vfs.NewLocal(id, dir)
	reviewOK(t, err)
	n := &reviewNAS{Provider: p, kind: kind, firstBlock: make(chan string, 8)}
	reviewOK(t, s.vfsReg.Register(n))
	return n
}

func TestReviewCullHost(t *testing.T) {
	t.Run("user opens Downloads and Desktop directly and keeps notes across local shortcuts", func(t *testing.T) {
		// Given a home folder with only one of the two quick-access directories.
		ctx := t.Context()
		s, _ := reviewFixture(t, nil)
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		h := NewReviewCullHost(s, nil)
		defer h.Close()
		downloads, desktop := filepath.Join(home, "Downloads"), filepath.Join(home, "Desktop")
		reviewOK(t, os.Mkdir(downloads, 0700))
		sources, err := h.ListSources(ctx)
		reviewOK(t, err)
		if slices.ContainsFunc(sources, func(src uireview.CullSourceItem) bool { return src.RootPath == desktop }) {
			t.Fatal("offered a missing Desktop")
		}
		// When the user opens each shortcut and saves a note on its take.
		reviewOK(t, os.Mkdir(desktop, 0700))
		sources, err = h.ListSources(ctx)
		reviewOK(t, err)
		for _, dir := range []string{downloads, desktop} {
			path := reviewFile(t, dir, "shot.mov", "camera")
			i := slices.IndexFunc(sources, func(src uireview.CullSourceItem) bool { return src.RootPath == dir })
			if i < 0 || sources[i].Kind != vfs.SourceLocal || sources[i].Badge != "LOCAL" || sources[i].Name != filepath.Base(dir) {
				t.Fatalf("missing local shortcut for %q in %v", dir, sources)
			}
			rows, err := h.ListDirectory(ctx, sources[i].ID, "/")
			reviewOK(t, err)
			if len(rows) != 1 || rows[0].Clip.Path != path || rows[0].Clip.SourceID != "local" {
				t.Fatal(rows)
			}
			notes := "Select from " + sources[i].Name
			reviewOK(t, h.UpdateClips(ctx, []string{rows[0].Clip.ID}, store.ClipChanges{Notes: &notes}))
			// Then opening the same directory from the drive shows the original annotated clip.
			again, err := h.ListDirectory(ctx, "local", dir)
			reviewOK(t, err)
			if len(again) != 1 || again[0].Clip.ID != rows[0].Clip.ID || again[0].Clip.Notes != notes {
				t.Fatal(again)
			}
		}
	})

	t.Run("user browses footage, edits a selection and opens the next NAS take in Studio", func(t *testing.T) {
		// Given two camera takes, unrelated files and a server library.
		ctx := t.Context()
		s, _ := reviewFixture(t, nil)
		dir := t.TempDir()
		a := reviewFile(t, dir, "a.mxf", "one")
		reviewFile(t, dir, "b.BRAW", "two")
		reviewFile(t, dir, "notes.txt", "skip")
		reviewOK(t, os.Mkdir(filepath.Join(dir, "bin"), 0700))
		nas := reviewRemote(t, s, dir, "nas", vfs.SourceSMB)
		reviewRemote(t, s, dir, "movies", vfs.SourcePlex)
		var opened string
		h := NewReviewCullHost(s, func(source, name string) { opened = source + "/" + name })
		sources, err := h.ListSources(ctx)
		reviewOK(t, err)
		var ids []string
		for _, item := range sources {
			ids = append(ids, item.ID)
		}
		if !slices.Contains(ids, "local") || !slices.Contains(ids, "nas") || slices.Contains(ids, "movies") {
			t.Fatal(ids)
		}
		local, err := h.ListDirectory(ctx, "local", dir)
		reviewOK(t, err)
		if len(local) != 3 || !local[0].Entry.IsDir || local[1].Clip.Path != a {
			t.Fatal(local)
		}
		// When changing review fields immediately, before background enrichment completes.
		rows, err := h.ListDirectory(ctx, "nas", "/")
		reviewOK(t, err)
		if len(rows) != 3 || rows[1].Clip.ID == "" || rows[1].Clip.ID == local[1].Clip.ID {
			t.Fatal(rows)
		}
		x, y := rows[1].Clip, rows[2].Clip
		reviewOK(t, h.SetRating(ctx, x.ID, 4))
		reviewOK(t, h.SetColorLabel(ctx, x.ID, "red"))
		reviewOK(t, h.ToggleRejected(ctx, x.ID))
		reviewOK(t, h.AssignLUT(ctx, []string{x.ID, y.ID}, "film.cube"))
		db, err := s.Store()
		reviewOK(t, err)
		_, err = db.CreateMarker(ctx, store.Marker{ClipID: x.ID, Body: "check"})
		reviewOK(t, err)
		_, err = db.CreateSubclip(ctx, store.Subclip{ClipID: x.ID, OutSec: 2})
		reviewOK(t, err)
		select {
		case name := <-nas.firstBlock:
			if name != "b.BRAW" {
				t.Fatal(name)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("next file was not prefetched")
		}
		// Then reopening shows the saved annotations, and Studio receives the original VFS path.
		rows, err = h.ListDirectory(ctx, "nas", "/")
		reviewOK(t, err)
		h.OpenInStudio(rows[2].Clip)
		first := rows[1]
		if first.Clip.Rating != 4 || !first.Clip.Rejected || first.Clip.ColorLabel != "red" || first.MarkerCount != 1 || first.SubclipCount != 1 ||
			first.Clip.AssignedLUT != "film.cube" || rows[2].Clip.AssignedLUT != "film.cube" || opened != "nas/b.BRAW" {
			t.Fatal(rows, opened)
		}
		if err := h.AssignLUT(ctx, []string{x.ID, "missing"}, "bad.cube"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		unchanged, err := db.GetClip(ctx, x.ID)
		reviewOK(t, err)
		if unchanged.AssignedLUT != "film.cube" {
			t.Fatal(unchanged)
		}
		if err := h.SyncSidecar(ctx, x.ID); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
	})

	t.Run("user exports a batch with its saved markers and selections and keeps the previous export on failure", func(t *testing.T) {
		// Given two clips and a selected range with one note.
		ctx := t.Context()
		s, dir := reviewFixture(t, nil)
		db, err := s.Store()
		reviewOK(t, err)
		var clips []store.Clip
		for _, name := range []string{"a.mov", "b.mov"} {
			clip := store.Clip{ID: name, SourceID: "local", Path: filepath.Join(dir, name), FPSNum: 25, FPSDen: 1, TechMeta: store.TechMeta{DurationSec: 10}}
			reviewOK(t, db.UpsertClip(ctx, clip))
			clips = append(clips, clip)
		}
		_, err = db.CreateSubclip(ctx, store.Subclip{ClipID: "a.mov", Name: "Select", InSec: 1, OutSec: 4})
		reviewOK(t, err)
		_, err = db.CreateMarker(ctx, store.Marker{ClipID: "a.mov", TimeSec: 2, Body: "Focus"})
		reviewOK(t, err)
		// When exporting each supported interchange or report format.
		host := NewReviewCullHost(s, nil)
		dst := filepath.Join(dir, "output")
		for format, want := range map[uireview.ExportFormat][]string{
			uireview.ExportFCPXML:         {"<fcpxml", "/mounted/a.mov", "Select", "b.mov"},
			uireview.ExportPremiereXML:    {"<xmeml", "/mounted/a.mov", "Select", "b.mov"},
			uireview.ExportEDL:            {"TITLE: Takes", "00:00:01:00", "Focus", "b.mov"},
			uireview.ExportResolveCSV:     {"Record In", "00:00:01:00", "Focus"},
			uireview.ExportOTIO:           {"Timeline.1", "Select", "b.mov"},
			uireview.ExportHTMLReport:     {"<html", "Focus", "Select"},
			uireview.ExportMarkdownReport: {"# Takes", "Focus", "Select"},
			ExportJSONReport:              {"in_timecode", "Focus", "Select"},
		} {
			reviewOK(t, host.ExportClips(ctx, format, "Takes", clips, dst, map[string]string{dir: "/mounted"}))
			data, err := os.ReadFile(dst)
			reviewOK(t, err)
			for _, token := range want {
				if !bytes.Contains(data, []byte(token)) {
					t.Errorf("%s lacks %q: %s", format, token, data)
				}
			}
		}
		// Then a failed write cannot replace an existing export.
		reviewFile(t, dir, "output", "previous")
		if err := host.ExportClips(ctx, "unsupported", "", clips, dst, nil); err == nil {
			t.Fatal("accepted unknown format")
		}
		data, err := os.ReadFile(dst)
		reviewOK(t, err)
		if string(data) != "previous" {
			t.Fatal(string(data))
		}
		host.ChooseExportPath = func(uireview.ExportFormat, string) (string, error) { return dst, nil }
		reviewOK(t, host.ExportBundle(ctx, uireview.ExportResolveCSV, export.ExportBundle{Clips: []export.ClipBundle{{Clip: clips[0]}}}))
		data, err = os.ReadFile(dst)
		reviewOK(t, err)
		if !bytes.Contains(data, []byte("Focus")) {
			t.Fatal(string(data))
		}
	})
}

func TestReviewCullRefresh(t *testing.T) {
	t.Run("user sees one refresh for cached frames and only for the folder still open", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given portrait and wide frames cached by the playlist and timeline, with FFmpeg offline.
			ctx := t.Context()
			s, _ := reviewFixture(t, nil)
			h := NewReviewCullHost(s, nil)
			defer h.Close()
			cache, err := ffmpeg.NewThumbnailCache(t.TempDir(), 10)
			reviewOK(t, err)
			h.thumbCache = cache
			dir := t.TempDir()
			for _, frame := range []struct {
				name string
				w, h int
			}{{"a.mov", 360, 640}, {"b.mxf", ffmpeg.TimelineThumbnailPixelWidth, 240}} {
				path := reviewFile(t, dir, frame.name, "camera")
				key, err := ffmpeg.NewCacheKey(path, frame.w)
				reviewOK(t, err)
				reviewOK(t, cache.Store(key, []model.Thumbnail{{Width: frame.w, Height: frame.h, RGBA: make([]byte, frame.w*frame.h*4)}}))
			}
			events := make(chan [2]string, 8)
			off := h.SubscribeChanges(func(id, folder string) { events <- [2]string{id, folder} })
			// When a reviewer switches folders before the first batch is delivered and rates a clip.
			other := t.TempDir()
			reviewFile(t, other, "old.mov", "old")
			_, err = h.ListDirectory(ctx, "local", other)
			reviewOK(t, err)
			synctest.Wait()
			first, err := h.ListDirectory(ctx, "local:home", dir)
			reviewOK(t, err)
			notes, rating := "Keep", 4
			reviewOK(t, h.UpdateClips(ctx, []string{first[0].Clip.ID}, store.ClipChanges{Notes: &notes, Rating: &rating}))
			synctest.Wait()
			// Then one change for the current navigation identity delivers both framed posters and the edit.
			<-time.After(125 * time.Millisecond)
			synctest.Wait()
			if len(events) != 1 || <-events != [2]string{"local:home", dir} {
				t.Fatal("expected one coalesced refresh for the visible folder")
			}
			welcome := &welcomeReviewHost{ReviewCullHost: h, refreshing: true}
			fresh, err := welcome.ListDirectory(ctx, "local:home", dir)
			reviewOK(t, err)
			if len(fresh) != 2 || fresh[0].Clip.Rating != 4 || fresh[0].Clip.Notes != "Keep" || fresh[0].Clip.ReelName != "a" {
				t.Fatal(fresh)
			}
			for i, row := range fresh {
				if row.Thumbnail == nil || first[i].Thumbnail != nil {
					t.Fatal("lost a cached frame or mutated the old listing", row.Entry.Name)
				}
				if w, height := row.Thumbnail.Size(); w*9 != height*16 {
					t.Fatal(w, height)
				}
			}
			_, err = h.ListDirectory(ctx, "local", other)
			reviewOK(t, err)
			synctest.Wait()
			off()
			<-time.After(125 * time.Millisecond)
			synctest.Wait()
			if len(events) != 0 {
				t.Fatal("unsubscribed workbench received a pending refresh")
			}
		})
	})
}

func TestReviewProbe(t *testing.T) {
	t.Run("user gets a source clock and an offline frame report for local and remote media", func(t *testing.T) {
		// Given real, timecoded camera media in two locations.
		ctx := t.Context()
		for _, bin := range []string{"ffmpeg", "ffprobe"} {
			if _, err := exec.LookPath(bin); err != nil {
				t.Skipf("real media fixture requires %s", bin)
			}
		}
		ff := ffmpeg.NewController()
		s, dir := reviewFixture(t, ff)
		path := filepath.Join(dir, "take.mov")
		out, err := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=red:s=160x90:r=30000/1001:d=1", "-c:v", "mpeg4", "-vf", "setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=limited", "-metadata", "make=Sony", "-metadata", "model=FX3", "-movflags", "use_metadata_tags+write_colr", "-timecode", "01:00:00;00", path).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		reviewRemote(t, s, dir, "nas", vfs.SourceS3)
		// When probing local paths and a remote object via the gateway.
		for _, loc := range []struct{ source, path string }{{"local", path}, {"nas", "take.mov"}} {
			clip, p, err := s.ProbeClip(ctx, loc.source, loc.path)
			reviewOK(t, err)
			if p == nil || clip.Path != loc.path || clip.StartTC != "01:00:00;00" || !clip.DropFrame || clip.FPSNum != 30000 || clip.FPSDen != 1001 ||
				clip.TechMeta.Width != 160 || clip.TechMeta.Height != 90 || clip.TechMeta.DurationSec < 1 || clip.TechMeta.CameraModel != "FX3" ||
				clip.TechMeta.CameraVendor != "Sony" || clip.TechMeta.ColorPrimaries != "bt709" {
				t.Fatal(clip, p)
			}
			db, err := s.Store()
			reviewOK(t, err)
			reviewOK(t, db.SetRating(ctx, clip.ID, 3))
			_, err = db.CreateMarker(ctx, store.Marker{ClipID: clip.ID, FrameNum: 4, Body: "Lighting"})
			reviewOK(t, err)
			// Then cached tags stay isolated from edits and the report embeds an actual JPEG.
			p.CameraMetadata["model"] = "tampered"
			ff.FFprobe = filepath.Join(dir, "unavailable")
			fresh, again, err := s.ProbeClip(ctx, loc.source, loc.path)
			reviewOK(t, err)
			ff.FFprobe = ""
			if again == nil || again.CameraMetadata["model"] != "FX3" || fresh.Rating != 3 {
				t.Fatal(fresh, again)
			}
			if loc.source == "local" {
				reviewOK(t, s.cfg.Set(config.KeyReviewMode, review.ModeStudio))
				core := player.NewCore(1, player.CoreDeps{Config: s.cfg})
				defer core.Shutdown()
				session := NewPlayerReviewSession(core, s)
				defer session.Close()
				core.Info.Update(func(info *player.Snapshot) {
					info.PlaybackGeneration++
					info.CurrentURL, info.State = path, model.StatePaused
				})
				core.Info.Update(func(info *player.Snapshot) { info.Position = 4 * 1001.0 / 30000 })
				session.HUDActions().OnMarkIn()
				session.HUDActions().OnMarkOut()
				if h := session.HUD.Peek(); h.Timecode != "01:00:00;04" || h.FrameNum != 4 || h.SourceColor.Primaries != "BT.709" || h.MarkerCount != 1 ||
					h.InSec != 4*1001.0/30000 || h.OutSec != 5*1001.0/30000 || len(h.TimelineMarkers) != 1 || h.TimelineMarkers[0].TimeSec != h.InSec ||
					h.ClipWidth != 160 || h.ClipHeight != 90 || h.ClipTitle != "take.mov" || h.ClipCodec != "mpeg4" {
					t.Fatal(h, session.LastError.Peek())
				}
			}
			dst := filepath.Join(dir, "report.html")
			reviewOK(t, s.ExportBundle(ctx, uireview.ExportHTMLReport, "Daily", []store.Clip{*fresh}, dst, nil))
			data, err := os.ReadFile(dst)
			reviewOK(t, err)
			if !bytes.Contains(data, []byte("data:image/jpeg;base64,")) || !bytes.Contains(data, []byte("01:00:00;04")) {
				t.Fatal("missing marker image or SMPTE label")
			}
		}
	})
}

// The headless property backend is used on builders without libmpv. The
// controller, seek queue, review engine, database and signals all run normally.
type reviewPlayback struct {
	mpv.Backend
	sync.Map
	wake chan struct{}
}

func (b *reviewPlayback) Start() error { return nil }
func (b *reviewPlayback) Poll(time.Duration) (mpv.Event, error) {
	<-b.wake
	return mpv.Event{}, fs.ErrClosed
}
func (b *reviewPlayback) Wake()                  { close(b.wake) }
func (b *reviewPlayback) Close()                 {}
func (b *reviewPlayback) Unobserve(uint64) error { return nil }
func (b *reviewPlayback) Command(args []string, _ uint64, _ bool) error {
	if args[0] == "seek" {
		b.Store("time-pos", args[1])
	}
	return nil
}
func (b *reviewPlayback) Set(key string, _ mpv.Format, value any) error {
	b.Store(key, value)
	return nil
}
func (b *reviewPlayback) Get(key string, format mpv.Format) (any, error) {
	if v, ok := b.Load(key); ok {
		return v, nil
	}
	if key == "options/glsl-shaders" {
		return []any{}, nil
	}
	if format == mpv.FormatString {
		return "", nil
	}
	return nil, fs.ErrNotExist
}

func TestReviewPlayerSession(t *testing.T) {
	t.Run("user switches workspaces, grades a shot, shuttles and saves frame-accurate notes", func(t *testing.T) {
		// Given a paused professional take and a user-bound technical LUT.
		ctx := t.Context()
		s, dir := reviewFixture(t, nil)
		path := reviewFile(t, dir, "A001_SLog3.mxf", "original")
		table := reviewFile(t, dir, "transform.cube", "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n")
		reviewOK(t, s.cfg.Set(config.KeyReviewLUTDirs, []string{dir}))
		reviewOK(t, s.cfg.Set(config.KeyReviewAutoMatchRules, map[lut.LogProfile]string{lut.SLog3: table}))
		reviewOK(t, s.cfg.Set(config.KeyReviewSidecarAutoSave, true))
		m := mpv.NewController(&reviewPlayback{wake: make(chan struct{})})
		// When libmpv is available, feed the same controller a real 25 fps
		// stream. No native window or audio device is created.
		lib, nativeErr := mpv.LoadLibrary()
		if nativeErr == nil {
			m = mpv.NewNativeController(lib)
			reviewOK(t, m.SetPreInitOptions(map[string]string{"vo": "null", "ao": "null", "pause": "yes"}))
		}
		reviewOK(t, m.Start())
		t.Cleanup(m.Shutdown)
		if nativeErr == nil {
			loaded := make(chan struct{}, 1)
			m.SetEventCallback(func(e mpv.Event) {
				if e.Type == mpv.EventFileLoaded {
					loaded <- struct{}{}
				}
			})
			reviewOK(t, m.Command("loadfile", "av://lavfi:color=red:s=160x90:r=25:d=10"))
			select {
			case <-loaded:
				t.Log("using native libmpv with null audio and video outputs")
			case <-time.After(5 * time.Second):
				t.Fatal("native player did not open the test source")
			}
		}
		core := player.NewCore(1, player.CoreDeps{MPV: m, Config: s.cfg})
		t.Cleanup(core.Shutdown)
		session := NewPlayerReviewSession(core, s)
		defer session.Close()
		core.Info.Update(func(p *player.Snapshot) {
			p.CurrentURL, p.State, p.Duration, p.FPS = path, model.StatePaused, 10, 25
			p.PlaybackGeneration++
		})
		if session.StudioSuggestion.Peek() != "MXF" || session.HUD.Peek().WorkspaceMode != review.ModeCinema {
			t.Fatal(session.HUD.Peek())
		}
		// When entering Studio, grading and jogging the playhead.
		a, pane := session.HUDActions(), session.MarkersPaneActions()
		a.OnSwitchMode(review.ModeStudio)
		h := session.HUD.Peek()
		if h.WorkspaceMode != review.ModeStudio || h.TechLUTPath != table || h.Rate.Num != 25 || session.Clip.Peek() == nil {
			t.Fatal(h, session.LastError.Peek())
		}
		a.OnSelectTechLUT(table)
		a.OnToggleLUTBypass()
		a.OnSelectColorPreset(color.PresetDisplayP3)
		a.OnToggleLUTFavorite(table, true)
		a.OnSetZoom(1)
		if session.HUD.Peek().ZoomLevel != 1 {
			t.Fatal("100% did not select the pixel zoom preset")
		}
		a.OnResetZoom()
		if session.HUD.Peek().ZoomLevel != 0 {
			t.Fatal("fit was not restored")
		}
		a.OnSetZoom(2)
		a.OnSetPan(.1, -.1)
		a.OnSelectRangeOverride(color.RangeFull)
		a.OnSetExposureEV(.25)
		a.OnSetTemperature(.3)
		a.OnSetTint(-.2)
		a.OnSetLUTStrength(.75)
		a.OnSetChannelSolo(compare.R)
		a.OnUpdateGuides(uireview.GuideConfig{Aspect: uireview.GuideAspect239, DimOpacity: .75, Thirds: true})
		a.OnUpdateScopes(extman.HDRScopesOptions{Layout: extman.ScopeLayoutFullCanvas}, []extman.HDRScopeMode{extman.HDRScopeWaveform, extman.HDRScopeParade})
		a.OnToggleScopes()
		a.OnToggleAudioMeter()
		a.OnToggleLoupe()
		session.SetLoupeSample(uireview.LoupeSample{Visible: true, G8: 93})
		compareState := compare.NewSession()
		compareState.SplitPos = .37
		a.OnUpdateCompare(compareState)
		h = session.HUD.Peek()
		if h.RangeOverride != color.RangeFull || h.ExposureEV != .25 || h.Temperature != .3 || h.Tint != -.2 || h.LUTStrength != .75 || h.ChannelSolo != compare.R || h.PanY != -.1 {
			t.Fatal(h, session.LastError.Peek())
		}
		if !h.LUTBypass || h.ColorPreset != color.PresetDisplayP3 || h.ZoomLevel != 2 || !h.Guides.Thirds || h.CompareSession.SplitPos != .37 ||
			!h.ScopesActive || h.ScopesOptions.Layout != extman.ScopeLayoutFullCanvas || len(h.ScopesModes) != 2 || !h.AudioMeterEnabled ||
			!slices.Contains(s.cfg.ReviewFavoriteLUTs(), table) || h.Loupe.G8 != 93 {
			t.Fatal(h, session.LastError.Peek())
		}
		for _, step := range []struct {
			fn    func()
			speed float64
		}{{a.OnShuttleReverse, -1}, {a.OnShuttleStop, 0}, {a.OnShuttleForward, 1}, {a.OnShuttleForward, 2}, {a.OnShuttleStop, 0}} {
			step.fn()
			if step.speed != 0 {
				speed, err := m.GetDouble("speed")
				reviewOK(t, err)
				direction, err := m.GetString("play-direction")
				reviewOK(t, err)
				if (direction == "backward") != (step.speed < 0) || speed != max(step.speed, -step.speed) {
					t.Fatal(speed, direction)
				}
			}
			if session.HUD.Peek().ShuttleSpeed != step.speed {
				t.Fatal(session.HUD.Peek(), session.LastError.Peek())
			}
		}
		jump, err := timecode.ParseJump("00:00:01:00", h.Rate)
		reviewOK(t, err)
		a.OnJumpTimecode(jump)
		a.OnMarkIn()
		a.OnJumpTimecode(timecode.Jump{Relative: true, Offset: 24})
		a.OnMarkOut()
		a.OnSaveSubclip()
		reviewOK(t, session.CreateSubclipFromTranscript(3, 4.5, "dialogue"))
		if err := session.CreateSubclipFromTranscript(4, 2, "bad"); err == nil {
			t.Fatal("inverted selection")
		}
		reviewOK(t, session.SetRating(5))
		reviewOK(t, session.SetColorLabel("green"))
		reviewOK(t, session.ToggleRejected())
		a.OnToggleDraw()
		session.Draw.State.Update(func(st uireview.DrawState) uireview.DrawState {
			st.Commit(store.VectorDrawing{Shape: store.ShapeArrow, Color: "#ff0000", StrokeWidth: .004, Points: []store.Point{{X: .1, Y: .2}, {X: .5, Y: .9}}})
			return st
		})
		a.OnQuickMarker()
		// Then the UI, store, sidecar and export agree about time and normalized drawings.
		markers, subs := session.Markers.Peek(), session.Subclips.Peek()
		if len(markers) != 1 || markers[0].FrameNum != 49 || len(subs) != 2 || subs[0].InFrame != 25 || subs[0].OutFrame != 50 || subs[1].Notes != "dialogue" ||
			session.HUD.Peek().Timecode != "00:00:01:24" {
			t.Fatal(markers, subs, session.HUD.Peek(), session.LastError.Peek())
		}
		pane.OnToggleResolved(markers[0].ID, true)
		saved, err := store.ReadSidecar(path)
		reviewOK(t, err)
		if saved.Clip.Rating != 5 || !saved.Clip.Rejected || saved.Clip.ColorLabel != "green" || len(saved.Markers) != 1 || !saved.Markers[0].Resolved {
			t.Fatal(saved)
		}
		drawings, err := saved.Markers[0].Drawings()
		reviewOK(t, err)
		if len(drawings) != 1 || drawings[0].Points[1].Y != .9 {
			t.Fatal(drawings)
		}
		dst := filepath.Join(dir, "timeline.fcpxml")
		reviewOK(t, session.ExportClip(ctx, uireview.ExportFCPXML, dst, nil))
		raw, err := os.ReadFile(dst)
		reviewOK(t, err)
		if !strings.Contains(string(raw), "dialogue") {
			t.Fatal(string(raw))
		}
		pane.OnDeleteMarker(markers[0].ID)
		pane.OnDeleteSubclip(subs[0].ID)
		if session.HUD.Peek().MarkerCount != 0 || len(session.Subclips.Peek()) != 1 || session.LastError.Peek() != "" {
			t.Fatal(session.LastError.Peek())
		}
		session.Close()
		reviewOK(t, core.Review().SetColorPreset(color.PresetRec709Gamma24))
		core.Info.Update(func(p *player.Snapshot) { p.Position = 6 })
		reviewOK(t, s.cfg.Set(config.KeyHdrScopesEnabled, false))
		if h := session.HUD.Peek(); h.ColorPreset != color.PresetDisplayP3 || h.FrameNum != 49 || !h.ScopesActive {
			t.Fatal(h)
		}
	})
}

func TestReviewSafety(t *testing.T) {
	t.Run("user keeps an existing sidecar until import and cannot overwrite originals with an export", func(t *testing.T) {
		// Given portable annotations that have not been imported yet.
		s, dir := reviewFixture(t, nil)
		ctx := t.Context()
		path := reviewFile(t, dir, "shot.mxf", "camera")
		reviewOK(t, store.WriteSidecar(path, store.Sidecar{
			Clip:    store.Clip{ID: "portable", Path: "old.mxf", SourceID: "local", Rating: 4},
			Markers: []store.Marker{{ID: "portable-1", ClipID: "portable", Body: "Keeper"}},
		}))
		reviewOK(t, s.cfg.Set(config.KeyReviewSidecarAutoSave, true))
		// When reviewing the file, merging the portable notes, and choosing an unsafe export destination.
		clip, _, err := s.ProbeClip(ctx, "local", path)
		reviewOK(t, err)
		got, err := s.ImportSidecar(ctx, path)
		reviewOK(t, err)
		if got.ID != clip.ID || got.Rating != 4 {
			t.Fatal(got)
		}
		reviewOK(t, s.SyncSidecar(ctx, got.ID))
		for _, dest := range []string{path, filepath.Join(dir, "review.db")} {
			if err := s.ExportBundle(ctx, ExportJSONReport, "", []store.Clip{*got}, dest, nil); !errors.Is(err, fs.ErrInvalid) {
				t.Fatal(dest, err)
			}
		}
		// Then the original bytes, migrated clip identity and marker survive reopening.
		reviewOK(t, s.Close())
		again := NewReviewService(dir, s.cfg, s.vfsReg, nil)
		defer again.Close()
		db, err := again.Store()
		reviewOK(t, err)
		notes, err := db.ListMarkers(ctx, clip.ID)
		reviewOK(t, err)
		data, err := os.ReadFile(path)
		reviewOK(t, err)
		if string(data) != "camera" || len(notes) != 1 || notes[0].Body != "Keeper" {
			t.Fatal(string(data), notes)
		}
	})

	t.Run("user cancels browsing and export without changing the destination", func(t *testing.T) {
		// Given an existing export and a cancelled request.
		s, dir := reviewFixture(t, nil)
		dst := reviewFile(t, dir, "selects.xml", "saved")
		h := NewReviewCullHost(s, nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		// When opening a source, selecting a directory or requesting an export.
		_, err1 := h.ListSources(ctx)
		_, err2 := h.ListDirectory(ctx, "local", dir)
		_, _, err3 := s.ProbeClip(ctx, "local", dst)
		err4 := h.ExportClips(ctx, uireview.ExportFCPXML, "", nil, dst, nil)
		err5 := h.ExportBundle(ctx, uireview.ExportFCPXML, export.ExportBundle{})
		// Then every operation reports cancellation before starting a database or a dialog.
		for _, err := range []error{err1, err2, err3, err4, err5} {
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "review.db")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		data, err := os.ReadFile(dst)
		reviewOK(t, err)
		if string(data) != "saved" {
			t.Fatal(string(data))
		}
	})
}

func TestReviewSourceChange(t *testing.T) {
	t.Run("user opens a prefetched NAS take without losing its identity or carrying notes into the next clip", func(t *testing.T) {
		// Given a remote directory with two takes and persisted markers.
		s, dir := reviewFixture(t, nil)
		ctx := t.Context()
		reviewFile(t, dir, "first.mov", "first")
		reviewFile(t, dir, "second.mov", "second")
		reviewRemote(t, s, dir, "camera", vfs.SourceWebDAV)
		h := NewReviewCullHost(s, nil)
		defer h.Close()
		done := make(chan struct{}, 1)
		off := h.OnChange(func() { done <- struct{}{} })
		defer off()
		rows, err := h.ListDirectory(ctx, "camera", "/")
		reviewOK(t, err)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("directory probes did not finish")
		}
		second := rows[1].Clip
		reviewOK(t, h.SetRating(ctx, second.ID, 5))
		db, err := s.Store()
		reviewOK(t, err)
		_, err = db.CreateMarker(ctx, store.Marker{ClipID: second.ID, Body: "Director"})
		reviewOK(t, err)
		// When playback uses ephemeral URLs, the adapter resolves each to its persistent source.
		remote, release, err := s.PlaybackURL(ctx, "camera", second.Path)
		reviewOK(t, err)
		defer release()
		fresh, _, err := s.ProbeClip(ctx, "camera", remote)
		reviewOK(t, err)
		if fresh.ID != second.ID {
			t.Fatal(fresh)
		}
		core := player.NewCore(1, player.CoreDeps{Config: s.cfg})
		defer core.Shutdown()
		reviewOK(t, core.Review().SetWorkspaceMode(review.ModeStudio))
		sess := NewPlayerReviewSession(core, s)
		defer sess.Close()
		load := func(url string) {
			core.Info.Update(func(p *player.Snapshot) {
				p.CurrentURL, p.State, p.FPS, p.Duration = url, model.StatePlaying, 24, 4
				p.PlaybackGeneration++
			})
		}
		load(remote)
		if sess.Clip.Peek() == nil || sess.Clip.Peek().Rating != 5 || sess.HUD.Peek().MarkerCount != 1 {
			t.Fatal(sess.Clip.Peek(), sess.LastError.Peek())
		}
		a, pane := sess.HUDActions(), sess.MarkersPaneActions()
		a.OnMarkIn()
		a.OnToggleMarkersPane()
		a.OnCycleTimecodeDisplay()
		a.OnCycleTimecodeDisplay()
		pane.OnCreateMarker(store.Marker{Body: "Remote"})
		if sess.HUD.Peek().DisplayMode != uireview.TCDisplayFrames || !sess.HUD.Peek().MarkersPaneOpen || len(sess.Markers.Peek()) != 2 {
			t.Fatal(sess.HUD.Peek())
		}
		sess.ChooseExportPath = func(uireview.ExportFormat, string) (string, error) { return filepath.Join(dir, "notes.md"), nil }
		pane.OnExport(uireview.ExportMarkdownReport)
		report, err := os.ReadFile(filepath.Join(dir, "notes.md"))
		reviewOK(t, err)
		if !bytes.Contains(report, []byte("Remote")) || bytes.Contains(report, []byte(remote)) {
			t.Fatal(string(report))
		}
		// Then the new clip has independent marks, metadata, and review actions.
		first, releaseFirst, err := s.PlaybackURL(ctx, "camera", rows[0].Clip.Path)
		reviewOK(t, err)
		defer releaseFirst()
		load(first)
		if sess.Clip.Peek().ID != rows[0].Clip.ID || sess.HUD.Peek().HasIn || sess.HUD.Peek().MarkerCount != 0 || sess.Clip.Peek().Rating != 0 ||
			len(sess.HUD.Peek().TimelineMarkers) != 0 || sess.HUD.Peek().ClipTitle != "first.mov" {
			t.Fatal(sess.HUD.Peek(), sess.Clip.Peek())
		}
		if err := sess.SetRating(6); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
		if err := sess.CreateSubclip(); err == nil {
			t.Fatal("saved an unmarked range")
		}
		sess.Close()
		if err := sess.SetRating(1); !errors.Is(err, fs.ErrClosed) {
			t.Fatal(err)
		}
	})
}

// Gate the provider's metadata reads to model a busy file server. Listing
// stays available while playback and probe requests wait on the server.
type delayedReviewSource struct {
	*reviewNAS
	started chan string
	resume  chan struct{}
}

func (n *delayedReviewSource) Stat(ctx context.Context, name string) (vfs.Entry, error) {
	select {
	case n.started <- name:
	case <-ctx.Done():
		return vfs.Entry{}, ctx.Err()
	}
	select {
	case <-n.resume:
		return n.Provider.Stat(ctx, name)
	case <-ctx.Done():
		return vfs.Entry{}, ctx.Err()
	}
}

func TestReviewDelayedProbe(t *testing.T) {
	t.Run("user can rate busy remote media and retain the edit after background reads finish", func(t *testing.T) {
		// Given a remote card whose directory responds faster than its files.
		s, dir := reviewFixture(t, &ffmpeg.Controller{FFprobe: filepath.Join(t.TempDir(), "missing")})
		ctx := t.Context()
		for _, name := range []string{"a.mov", "b.mov", "c.mov", "d.mov", "e.mov"} {
			reviewFile(t, dir, name, "movie")
		}
		local, err := vfs.NewLocal("slow", dir)
		reviewOK(t, err)
		source := &delayedReviewSource{reviewNAS: &reviewNAS{Provider: local, kind: vfs.SourceNFS}, started: make(chan string, 10), resume: make(chan struct{})}
		reviewOK(t, s.vfsReg.Register(source))
		host := NewReviewCullHost(s, nil)
		defer host.Close()
		done := make(chan struct{}, 1)
		off := host.OnChange(func() { done <- struct{}{} })
		defer off()
		rows, err := host.ListDirectory(ctx, "slow", "/")
		reviewOK(t, err)
		if len(rows) != 5 {
			t.Fatal(rows)
		}
		// When a take is rated before its probe can finish.
		for range 3 {
			select {
			case <-source.started:
			case <-time.After(5 * time.Second):
				t.Fatal("remote work did not start")
			}
		}
		if len(source.started) > 0 {
			t.Fatal("directory exceeded its remote concurrency limit")
		}
		clip := rows[0].Clip
		reviewOK(t, host.SetRating(ctx, clip.ID, 5))
		// Release only three reads (including at most one prefetch). Waiting
		// for the whole directory would leave the first results invisible.
		for range 3 {
			source.resume <- struct{}{}
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("no partial refresh while other takes were still busy")
		}
		partial, err := host.ListDirectory(ctx, "slow", "/")
		reviewOK(t, err)
		ready := 0
		for _, row := range partial {
			if row.Clip.ReelName != "" {
				ready++
			}
		}
		if ready == 0 || ready == len(rows) {
			t.Fatal("expected a partially populated directory", partial)
		}
		close(source.resume)
		// Then fresh metadata and the concurrent decision are both visible, and
		// a previously returned snapshot remains safe for the UI to retain.
		deadline := time.After(5 * time.Second)
		fresh := partial
		for slices.ContainsFunc(fresh, func(row uireview.CullEntry) bool { return row.Clip.ReelName == "" }) {
			select {
			case <-done:
				fresh, err = host.ListDirectory(ctx, "slow", "/")
				reviewOK(t, err)
			case <-deadline:
				t.Fatal("directory refresh did not finish")
			}
		}
		if fresh[0].Clip.Rating != 5 || fresh[0].Clip.ID != clip.ID || fresh[0].Clip.ReelName != "a" || rows[0].Clip.Rating != 0 {
			t.Fatal(clip, fresh[0].Clip)
		}
	})
}
