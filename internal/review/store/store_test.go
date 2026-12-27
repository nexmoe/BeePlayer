package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	must(t, err)
	t.Cleanup(func() { must(t, s.Close()) })
	return s
}

func TestSchemaIsolationAndCascade(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "shared.sqlite"), sqlite.OpenOptions{})
	must(t, err)
	_, err = db.Execute(ctx, "CREATE TABLE media_items (id TEXT PRIMARY KEY)")
	must(t, err)
	_, err = db.Execute(ctx, "INSERT INTO media_items VALUES ('clip')")
	must(t, err)
	s, err := OpenDB(db)
	must(t, err)
	defer db.Close()
	_, err = OpenDB(db)
	must(t, err)
	tables, err := db.Query(ctx, "SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name")
	must(t, err)
	want := [][]any{{"media_items"}, {"review_clips"}, {"review_markers"}, {"review_schema_versions"}, {"review_subclips"}}
	if !reflect.DeepEqual(tables.Values, want) {
		t.Fatalf("tables = %#v", tables.Values)
	}
	for pragma, value := range map[string]any{"journal_mode": "wal", "foreign_keys": int64(1)} {
		rows, err := db.Query(ctx, "PRAGMA "+pragma)
		must(t, err)
		if rows.Values[0][0] != value {
			t.Fatalf("%s = %#v, want %v", pragma, rows.Values, value)
		}
	}
	if _, err := s.CreateMarker(ctx, Marker{ClipID: "clip"}); err == nil {
		t.Fatal("media library row satisfied review foreign key")
	}
	if _, err := s.CreateSubclip(ctx, Subclip{ClipID: "clip", OutFrame: 1}); err == nil {
		t.Fatal("orphan subclip inserted")
	}
	must(t, s.UpsertClip(ctx, Clip{ID: "clip", Path: "/clip.mov"}))
	_, err = s.CreateMarker(ctx, Marker{ClipID: "clip"})
	must(t, err)
	_, err = s.CreateSubclip(ctx, Subclip{ClipID: "clip", OutFrame: 1})
	must(t, err)
	must(t, s.DeleteClip(ctx, "clip"))
	markers, err := s.ListMarkers(ctx, "clip")
	must(t, err)
	subclips, err := s.ListSubclips(ctx, "clip")
	must(t, err)
	rows, err := db.Query(ctx, "SELECT id FROM media_items")
	must(t, err)
	if len(markers) != 0 || len(subclips) != 0 || !reflect.DeepEqual(rows.Values, [][]any{{"clip"}}) {
		t.Fatalf("cascade affected wrong records: markers=%v subclips=%v media=%v", markers, subclips, rows.Values)
	}
	_, err = db.Execute(ctx, "INSERT INTO review_schema_versions VALUES (100)")
	must(t, err)
	if _, err := OpenDB(db); err == nil {
		t.Fatal("accepted newer schema version")
	}
}

func TestClipCRUDAndFilters(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	meta := TechMeta{Codec: "prores", Width: 3840, Height: 2160, CameraVendor: "Sony", CameraModel: "FX3"}
	clips := []Clip{
		{ID: "a", SourceID: "nas", Path: "/day_1/a.mov", FPSNum: 60000, FPSDen: 1001, TechMeta: meta},
		{ID: "b", SourceID: "nas", Path: "/dayX1/b.mov", FPSNum: 30, ColorLabel: "purple"},
		{ID: "c", SourceID: "local", Path: "/day_1/a.mov", FPSNum: 24, TechMeta: meta},
		{ID: "d", SourceID: "nas", Path: "/day_1/d.mov", Rejected: true, Rating: 5},
	}
	for _, c := range clips {
		must(t, s.UpsertClip(ctx, c))
	}
	replacement := clips[0]
	replacement.ID = "different"
	replacement.ReelName = "A001"
	must(t, s.UpsertClip(ctx, replacement))
	must(t, s.SetRating(ctx, "a", 4))
	must(t, s.SetColorLabel(ctx, "a", "green"))
	must(t, s.SetAssignedLUT(ctx, "a", "/look.cube"))
	must(t, s.UpdateNotes(ctx, "a", "Grade 10% warmer"))
	must(t, s.SetRejected(ctx, "c", true))
	c, err := s.GetClipByPath(ctx, "nas", clips[0].Path)
	must(t, err)
	if c.ID != "a" || c.ReelName != "A001" || c.Rating != 4 || c.ColorLabel != "green" ||
		c.AssignedLUT != "/look.cube" || c.Notes != "Grade 10% warmer" || c.UpdatedAt.IsZero() || c.TechMeta != meta {
		t.Fatalf("unexpected clip: %+v", c)
	}
	marker, err := s.CreateMarker(ctx, Marker{ClipID: "a", Body: "Lamp reflection"})
	must(t, err)
	if marker.ID == "" {
		t.Fatal("marker missing generated ID")
	}
	cases := []struct {
		name string
		f    ClipFilter
		ids  []string
	}{
		{"default", ClipFilter{}, []string{"b", "a"}},
		{"source and prefix", ClipFilter{SourceID: "nas", PathPrefix: "/day_1"}, []string{"a"}},
		{"rating and colors", ClipFilter{MinRating: 4, ColorLabels: []string{"purple", "green"}}, []string{"a"}},
		{"only rejects", ClipFilter{OnlyRejected: true}, []string{"c", "d"}},
		{"inclusive", ClipFilter{IncludeRejected: true}, []string{"b", "c", "a", "d"}},
		{"rational FPS", ClipFilter{MinFPS: 50}, []string{"a"}},
		{"4K", ClipFilter{Resolution: "4K"}, []string{"a"}},
		{"exact dimensions", ClipFilter{Resolution: "3840×2160"}, []string{"a"}},
		{"height and codec", ClipFilter{Resolution: "2160p", Codec: "PRORES"}, []string{"a"}},
		{"camera", ClipFilter{CameraPrefix: "sony f"}, []string{"a"}},
		{"reel", ClipFilter{CameraPrefix: "A00"}, []string{"a"}},
		{"literal wildcard", ClipFilter{Query: "%"}, []string{"a"}},
		{"search marker", ClipFilter{Query: "reflection"}, []string{"a"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.ListClips(ctx, tt.f)
			must(t, err)
			ids := make([]string, 0, len(got))
			for _, clip := range got {
				ids = append(ids, clip.ID)
			}
			if !reflect.DeepEqual(ids, tt.ids) {
				t.Fatalf("got %v, want %v", ids, tt.ids)
			}
		})
	}
	rating := 2
	if err := s.UpdateClips(ctx, []string{"a", "missing"}, ClipChanges{Rating: &rating}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing ID batch error = %v", err)
	}
	still, err := s.GetClip(ctx, "a")
	must(t, err)
	if still.Rating != 4 {
		t.Fatal("failed batch committed its first update")
	}
	unset := ""
	must(t, s.UpdateClips(ctx, []string{"a", "b"}, ClipChanges{Rating: &rating, ColorLabel: &unset}))
	for _, id := range []string{"a", "b"} {
		clip, err := s.GetClip(ctx, id)
		must(t, err)
		if clip.Rating != rating || clip.ColorLabel != "" {
			t.Fatalf("batch failed for %s: %+v", id, clip)
		}
	}
	if err := s.SetRating(ctx, "a", 6); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("invalid rating error = %v", err)
	}
	must(t, s.DeleteClip(ctx, "a"))
	if _, err := s.GetClip(ctx, "a"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("deleted clip lookup = %v", err)
	}
}

func TestSubclipAndMarkerCRUD(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	must(t, s.UpsertClip(ctx, Clip{ID: "clip", Path: "/clip.mov"}))
	sub, err := s.CreateSubclip(ctx, Subclip{ClipID: "clip", Name: "Select", InFrame: 2, OutFrame: 5})
	must(t, err)
	sub.Name, sub.Notes, sub.OutFrame = "Revised", "Trim tail", 4
	must(t, s.UpdateSubclip(ctx, sub))
	subs, err := s.ListSubclips(ctx, "clip")
	must(t, err)
	if len(subs) != 1 || subs[0] != sub {
		t.Fatalf("updated subclip = %+v", subs)
	}
	sub.OutFrame = 1
	if err := s.UpdateSubclip(ctx, sub); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("invalid subclip error = %v", err)
	}
	must(t, s.DeleteSubclip(ctx, sub.ID))
	subs, err = s.ListSubclips(ctx, "clip")
	must(t, err)
	if len(subs) != 0 {
		t.Fatalf("deleted subclip present: %+v", subs)
	}

	drawing, err := json.Marshal([]VectorDrawing{{Shape: ShapeArrow, Points: []Point{{0, 0.2}, {1, 0.1}}, Color: "blue", StrokeWidth: 0.005}})
	must(t, err)
	m, err := s.CreateMarker(ctx, Marker{ClipID: "clip", FrameNum: 2, DrawingJSON: string(drawing)})
	must(t, err)
	if m.ColorLabel != "blue" || m.Category != "note" || m.DurationFrames != 1 || m.CreatedAt.IsZero() {
		t.Fatalf("unexpected marker defaults: %+v", m)
	}
	m.Body, m.Author, m.Category = "Remove glare", "Lin", "vfx"
	must(t, s.UpdateMarker(ctx, m))
	must(t, s.SetMarkerResolved(ctx, m.ID, true))
	markers, err := s.ListMarkers(ctx, "clip")
	must(t, err)
	if len(markers) != 1 || markers[0].DrawingJSON != m.DrawingJSON || !markers[0].Resolved ||
		markers[0].Body != m.Body || markers[0].Category != m.Category || markers[0].CreatedAt != m.CreatedAt {
		t.Fatalf("updated marker = %+v", markers)
	}
	m.DrawingJSON = `[{"shape":"rect","points":[{"x":0,"y":0},{"x":2,"y":1}]}]`
	if err := s.UpdateMarker(ctx, m); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("invalid drawing error = %v", err)
	}
	must(t, s.DeleteMarker(ctx, m.ID))
	markers, err = s.ListMarkers(ctx, "clip")
	must(t, err)
	if len(markers) != 0 {
		t.Fatalf("deleted marker present: %+v", markers)
	}
}

func TestSidecarRoundTripAndAtomicFailure(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	media := filepath.Join(t.TempDir(), "Take A.mov")
	original := []byte("camera media")
	must(t, os.WriteFile(media, original, 0600))
	must(t, s.UpsertClip(ctx, Clip{ID: "clip", SourceID: "local", Path: media, Rating: 5, TechMeta: TechMeta{DurationSec: 10}}))
	sub, err := s.CreateSubclip(ctx, Subclip{ID: "sub", ClipID: "clip", OutFrame: 5})
	must(t, err)
	mark, err := s.CreateMarker(ctx, Marker{ID: "marker", ClipID: "clip", Body: "Great take", Resolved: true})
	must(t, err)
	must(t, s.SyncClipToSidecar(ctx, "clip", ""))
	sidecarPath := SidecarPath(media)
	if sidecarPath != media+".beereview.json" {
		t.Fatalf("sidecar path = %q", sidecarPath)
	}
	before, err := os.ReadFile(sidecarPath)
	must(t, err)
	snapshot, err := ReadSidecar(media)
	must(t, err)
	if !reflect.DeepEqual(snapshot.Subclips, []Subclip{sub}) || !reflect.DeepEqual(snapshot.Markers, []Marker{mark}) {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	// The same file can be moved along with its media and read repeatedly.
	moved := filepath.Join(filepath.Dir(media), "Take B.mov")
	must(t, os.WriteFile(SidecarPath(moved), before, 0600))
	fresh := testStore(t)
	must(t, fresh.UpsertClip(ctx, Clip{ID: "destination", SourceID: "local", Path: moved}))
	for range 2 {
		clip, err := fresh.ImportSidecarIntoStore(ctx, moved)
		must(t, err)
		if clip.ID != "destination" || clip.Path != moved || clip.Rating != 5 {
			t.Fatalf("imported clip = %+v", clip)
		}
	}
	gotSubs, err := fresh.ListSubclips(ctx, "destination")
	must(t, err)
	gotMarkers, err := fresh.ListMarkers(ctx, "destination")
	must(t, err)
	sub.ClipID, mark.ClipID = "destination", "destination"
	if !reflect.DeepEqual(gotSubs, []Subclip{sub}) || !reflect.DeepEqual(gotMarkers, []Marker{mark}) {
		t.Fatalf("imported children = %+v, %+v", gotSubs, gotMarkers)
	}

	broken := snapshot
	broken.Clip.TechMeta.DurationSec = math.NaN()
	if err := WriteSidecar(media, broken); err == nil {
		t.Fatal("wrote invalid JSON")
	}
	after, err := os.ReadFile(sidecarPath)
	must(t, err)
	gotMedia, err := os.ReadFile(media)
	must(t, err)
	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(media), ".beereview-*.tmp"))
	must(t, err)
	if !bytes.Equal(before, after) || !bytes.Equal(gotMedia, original) || len(leftovers) != 0 {
		t.Fatalf("failed write touched source/sidecar or left temporary files: %v", leftovers)
	}
	// Renaming over a link replaces the sidecar link, preserving its target.
	must(t, os.Remove(sidecarPath))
	must(t, os.Symlink(media, sidecarPath))
	must(t, WriteSidecar(media, snapshot))
	gotMedia, err = os.ReadFile(media)
	must(t, err)
	if !bytes.Equal(gotMedia, original) {
		t.Fatal("sidecar writer followed a symlink to the media")
	}

	alias := filepath.Join(filepath.Dir(media), "Alias.mov")
	must(t, os.WriteFile(SidecarPath(alias), original, 0600))
	must(t, os.Symlink(SidecarPath(alias), alias))
	if err := WriteSidecar(alias, snapshot); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("source alias write error = %v", err)
	}
	gotMedia, err = os.ReadFile(alias)
	must(t, err)
	if !bytes.Equal(gotMedia, original) {
		t.Fatal("sidecar writer replaced the target of a source symlink")
	}

	// A bad child rolls back writes to the parent and any preceding children.
	broken = snapshot
	broken.Clip.Rating = 1
	broken.Subclips = []Subclip{{ID: "other", ClipID: "clip", OutFrame: 2}}
	broken.Markers = []Marker{{ID: "marker", ClipID: "unexpected"}}
	must(t, WriteSidecar(moved, broken))
	if _, err := fresh.ImportSidecarIntoStore(ctx, moved); err == nil {
		t.Fatal("accepted an invalid sidecar child")
	}
	clip, err := fresh.GetClip(ctx, "destination")
	must(t, err)
	gotSubs, err = fresh.ListSubclips(ctx, "destination")
	must(t, err)
	if clip.Rating != 5 || !reflect.DeepEqual(gotSubs, []Subclip{sub}) {
		t.Fatalf("failed import partially committed: %+v %+v", clip, gotSubs)
	}
}
