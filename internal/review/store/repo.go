package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

type Clip struct {
	ID          string    `json:"id"`
	SourceID    string    `json:"source_id"`
	Path        string    `json:"path"`
	FileSize    int64     `json:"file_size"`
	MTimeNS     int64     `json:"mtime_ns"`
	ReelName    string    `json:"reel_name"`
	StartTC     string    `json:"start_tc"`
	FPSNum      int64     `json:"fps_num"`
	FPSDen      int64     `json:"fps_den"`
	DropFrame   bool      `json:"drop_frame"`
	TechMeta    TechMeta  `json:"tech_meta"`
	Rating      int       `json:"rating"`
	ColorLabel  string    `json:"color_label"`
	Rejected    bool      `json:"rejected"`
	AssignedLUT string    `json:"assigned_lut"`
	Notes       string    `json:"notes"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type TechMeta struct {
	Codec             string  `json:"codec,omitempty"`
	Width             int     `json:"width,omitempty"`
	Height            int     `json:"height,omitempty"`
	BitDepth          int     `json:"bit_depth,omitempty"`
	ChromaSubsampling string  `json:"chroma_subsampling,omitempty"`
	ColorPrimaries    string  `json:"color_primaries,omitempty"`
	ColorTransfer     string  `json:"color_transfer,omitempty"`
	ColorRange        string  `json:"color_range,omitempty"`
	AudioChannels     int     `json:"audio_channels,omitempty"`
	AudioLayout       string  `json:"audio_layout,omitempty"`
	CameraVendor      string  `json:"camera_vendor,omitempty"`
	CameraModel       string  `json:"camera_model,omitempty"`
	DurationSec       float64 `json:"duration_sec,omitempty"`
}

// Subclip uses media-relative frames and seconds, with an exclusive out point.
// A zero OutFrame allows the seconds fields to specify the range.
type Subclip struct {
	ID         string    `json:"id"`
	ClipID     string    `json:"clip_id"`
	Name       string    `json:"name"`
	InSec      float64   `json:"in_sec"`
	OutSec     float64   `json:"out_sec"`
	InFrame    int64     `json:"in_frame"`
	OutFrame   int64     `json:"out_frame"`
	ColorLabel string    `json:"color_label"`
	Notes      string    `json:"notes"`
	CreatedAt  time.Time `json:"created_at"`
}

// Marker positions are media-relative. DrawingJSON encodes []VectorDrawing.
type Marker struct {
	ID             string    `json:"id"`
	ClipID         string    `json:"clip_id"`
	TimeSec        float64   `json:"time_sec"`
	FrameNum       int64     `json:"frame_num"`
	DurationFrames int64     `json:"duration_frames"`
	ColorLabel     string    `json:"color_label"`
	Category       string    `json:"category"`
	Author         string    `json:"author"`
	Body           string    `json:"body"`
	DrawingJSON    string    `json:"drawing_json,omitempty"`
	Resolved       bool      `json:"resolved"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Shape string

const (
	ShapePen     Shape = "pen"
	ShapeArrow   Shape = "arrow"
	ShapeRect    Shape = "rect"
	ShapeEllipse Shape = "ellipse"
)

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// VectorDrawing uses normalized image coordinates and a stroke width relative
// to the image. Pen uses a polyline. The other shapes use two points defining
// their endpoints or opposite corners.
type VectorDrawing struct {
	Shape       Shape   `json:"shape"`
	Points      []Point `json:"points"`
	Color       string  `json:"color"`
	StrokeWidth float64 `json:"stroke_width"`
	Label       string  `json:"label,omitempty"`
}

func (m Marker) Drawings() ([]VectorDrawing, error) {
	if m.DrawingJSON == "" {
		return nil, nil
	}
	var drawings []VectorDrawing
	if err := json.Unmarshal([]byte(m.DrawingJSON), &drawings); err != nil {
		return nil, fmt.Errorf("marker drawings: %w", err)
	}
	for _, d := range drawings {
		switch d.Shape {
		case ShapePen:
			if len(d.Points) < 2 {
				return nil, fmt.Errorf("pen requires at least two points: %w", fs.ErrInvalid)
			}
		case ShapeArrow, ShapeRect, ShapeEllipse:
			if len(d.Points) != 2 {
				return nil, fmt.Errorf("%s requires two points: %w", d.Shape, fs.ErrInvalid)
			}
		default:
			return nil, fmt.Errorf("unknown drawing shape %q: %w", d.Shape, fs.ErrInvalid)
		}
		if !normalized(d.StrokeWidth) {
			return nil, fmt.Errorf("invalid drawing stroke width: %w", fs.ErrInvalid)
		}
		for _, point := range d.Points {
			if !normalized(point.X) || !normalized(point.Y) {
				return nil, fmt.Errorf("drawing coordinates must be in [0,1]: %w", fs.ErrInvalid)
			}
		}
	}
	return drawings, nil
}

func normalized(v float64) bool { return v >= 0 && v <= 1 }

type ClipFilter struct {
	SourceID        string
	PathPrefix      string
	MinRating       int
	ColorLabels     []string
	IncludeRejected bool
	OnlyRejected    bool
	MinFPS          float64
	// Resolution accepts WxH, a height (1080 or 1080p), or HD, FHD, UHD, 4K or 8K.
	Resolution   string
	Codec        string
	CameraPrefix string
	Query        string
}

// ClipChanges applies only the supplied fields. Each value may also be cleared.
type ClipChanges struct {
	Rating      *int
	ColorLabel  *string
	Rejected    *bool
	AssignedLUT *string
	Notes       *string
}

const clipColumns = "id,source_id,path,file_size,mtime_ns,reel_name,start_tc,fps_num,fps_den,drop_frame,tech_meta_json,rating,color_label,rejected,assigned_lut,notes,updated_at"
const subclipColumns = "id,clip_id,name,in_sec,out_sec,in_frame,out_frame,color_label,notes,created_at"
const markerColumns = "id,clip_id,time_sec,frame_num,duration_frames,color_label,category,author,body,drawing_json,resolved,created_at,updated_at"

const clipInsert = "INSERT INTO review_clips(" + clipColumns + ") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
const clipUpdates = `file_size=excluded.file_size,mtime_ns=excluded.mtime_ns,reel_name=excluded.reel_name,
	start_tc=excluded.start_tc,fps_num=excluded.fps_num,fps_den=excluded.fps_den,drop_frame=excluded.drop_frame,
	tech_meta_json=excluded.tech_meta_json,rating=excluded.rating,color_label=excluded.color_label,
	rejected=excluded.rejected,assigned_lut=excluded.assigned_lut,notes=excluded.notes,updated_at=excluded.updated_at`

type executeFunc func(string, ...any) (sqlite.Result, error)
type queryFunc func(string, ...any) (sqlite.Rows, error)

func (s *Store) execute(ctx context.Context) executeFunc {
	return func(sql string, args ...any) (sqlite.Result, error) {
		return s.db.Execute(ctx, sql, args...)
	}
}

func (s *Store) query(ctx context.Context) queryFunc {
	return func(sql string, args ...any) (sqlite.Rows, error) {
		return s.db.Query(ctx, sql, args...)
	}
}

func stamped(v time.Time) time.Time {
	if v.IsZero() {
		return time.Now()
	}
	return v
}

func clipArgs(clip Clip) ([]any, error) {
	if clip.Path == "" || clip.Rating < 0 || clip.Rating > 5 || clip.FPSNum < 0 || clip.FPSDen < 0 ||
		clip.TechMeta.DurationSec < 0 {
		return nil, fmt.Errorf("invalid clip path, rating, frame rate or duration: %w", fs.ErrInvalid)
	}
	if clip.FPSDen == 0 {
		clip.FPSDen = 1
	}
	if clip.ID == "" {
		clip.ID = rand.Text()
	}
	var metaStr string
	if clip.TechMeta == (TechMeta{}) {
		metaStr = "{}"
	} else {
		meta, err := json.Marshal(clip.TechMeta)
		if err != nil {
			return nil, err
		}
		metaStr = string(meta)
	}
	return []any{clip.ID, clip.SourceID, clip.Path, clip.FileSize, clip.MTimeNS, clip.ReelName, clip.StartTC,
		clip.FPSNum, clip.FPSDen, clip.DropFrame, metaStr, clip.Rating, clip.ColorLabel,
		clip.Rejected, clip.AssignedLUT, clip.Notes, stamped(clip.UpdatedAt).UnixMicro()}, nil
}

// UpsertClip writes the complete clip. A matching source/path retains its ID.
// An explicit ID can also be used to move a clip to a new source/path.
func (s *Store) UpsertClip(ctx context.Context, clip Clip) error {
	args, err := clipArgs(clip)
	if err != nil {
		return err
	}
	_, err = s.db.Execute(ctx, clipInsert+" ON CONFLICT(id) DO UPDATE SET source_id=excluded.source_id,path=excluded.path,"+
		clipUpdates+" ON CONFLICT(source_id,path) DO UPDATE SET "+clipUpdates, args...)
	return err
}

func clipRow(r []any) (Clip, error) {
	c := Clip{
		ID: r[0].(string), SourceID: r[1].(string), Path: r[2].(string), FileSize: r[3].(int64),
		MTimeNS: r[4].(int64), ReelName: r[5].(string), StartTC: r[6].(string), FPSNum: r[7].(int64),
		FPSDen: r[8].(int64), DropFrame: r[9].(int64) != 0, Rating: int(r[11].(int64)),
		ColorLabel: r[12].(string), Rejected: r[13].(int64) != 0, AssignedLUT: r[14].(string),
		Notes: r[15].(string), UpdatedAt: time.UnixMicro(r[16].(int64)).UTC(),
	}
	err := json.Unmarshal([]byte(r[10].(string)), &c.TechMeta)
	if err != nil {
		return Clip{}, fmt.Errorf("clip %q technical metadata: %w", c.ID, err)
	}
	return c, nil
}

func getClip(query queryFunc, where string, args ...any) (Clip, error) {
	rows, err := query("SELECT "+clipColumns+" FROM review_clips WHERE "+where, args...)
	if err != nil {
		return Clip{}, err
	}
	if len(rows.Values) == 0 {
		return Clip{}, fs.ErrNotExist
	}
	return clipRow(rows.Values[0])
}

func (s *Store) GetClip(ctx context.Context, id string) (Clip, error) {
	return getClip(s.query(ctx), "id=?", id)
}

func (s *Store) GetClipByPath(ctx context.Context, sourceID, path string) (Clip, error) {
	return getClip(s.query(ctx), "source_id=? AND path=?", sourceID, path)
}

var escapeLike = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
var dimensions = regexp.MustCompile(`^([1-9][0-9]*)[x×]([1-9][0-9]*)$`)

func (s *Store) ListClips(ctx context.Context, filter ClipFilter) ([]Clip, error) {
	where := []string{"1=1"}
	var args []any
	add := func(condition string, values ...any) {
		where = append(where, condition)
		args = append(args, values...)
	}
	if filter.SourceID != "" {
		add("source_id=?", filter.SourceID)
	}
	if filter.PathPrefix != "" {
		add("substr(path,1,length(?))=?", filter.PathPrefix, filter.PathPrefix)
	}
	if filter.MinRating > 0 {
		add("rating>=?", filter.MinRating)
	}
	if len(filter.ColorLabels) > 0 {
		values := make([]any, len(filter.ColorLabels))
		for i, color := range filter.ColorLabels {
			values[i] = color
		}
		add("color_label IN ("+strings.TrimSuffix(strings.Repeat("?,", len(values)), ",")+")", values...)
	}
	switch {
	case filter.OnlyRejected:
		add("rejected=1")
	case !filter.IncludeRejected:
		add("rejected=0")
	}
	if filter.MinFPS > 0 {
		add("fps_num * 1.0 / fps_den >= ?", filter.MinFPS)
	}
	if filter.Codec != "" {
		add("json_extract(tech_meta_json,'$.codec') = ? COLLATE NOCASE", filter.Codec)
	}
	if filter.CameraPrefix != "" {
		prefix := escapeLike.Replace(filter.CameraPrefix) + "%"
		add(`(reel_name LIKE ? ESCAPE '\' OR json_extract(tech_meta_json,'$.camera_model') LIKE ? ESCAPE '\'
			OR ltrim(coalesce(json_extract(tech_meta_json,'$.camera_vendor'),'') || ' ' ||
				coalesce(json_extract(tech_meta_json,'$.camera_model'),'')) LIKE ? ESCAPE '\')`, prefix, prefix, prefix)
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		pattern := "%" + escapeLike.Replace(query) + "%"
		add(`(path LIKE ? ESCAPE '\' OR reel_name LIKE ? ESCAPE '\' OR notes LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM review_subclips WHERE clip_id=review_clips.id
				AND (name LIKE ? ESCAPE '\' OR notes LIKE ? ESCAPE '\'))
			OR EXISTS (SELECT 1 FROM review_markers WHERE clip_id=review_clips.id AND body LIKE ? ESCAPE '\'))`,
			pattern, pattern, pattern, pattern, pattern, pattern)
	}
	if resolution := strings.ToLower(strings.TrimSpace(filter.Resolution)); resolution != "" {
		const width = "json_extract(tech_meta_json,'$.width')"
		const height = "json_extract(tech_meta_json,'$.height')"
		switch resolution {
		case "hd":
			add(width + "=1280 AND " + height + "=720")
		case "fhd":
			add(width + "=1920 AND " + height + "=1080")
		case "uhd":
			add(width + "=3840 AND " + height + "=2160")
		case "4k":
			add(width + " IN (3840,4096)")
		case "8k":
			add(width + " IN (7680,8192)")
		default:
			if match := dimensions.FindStringSubmatch(resolution); match != nil {
				add("CAST("+width+" AS TEXT)=? AND CAST("+height+" AS TEXT)=?", match[1], match[2])
			} else if value, err := strconv.Atoi(strings.TrimSuffix(resolution, "p")); err == nil && value > 0 {
				add(height+"=?", value)
			} else {
				return nil, fmt.Errorf("invalid resolution %q: %w", filter.Resolution, fs.ErrInvalid)
			}
		}
	}
	rows, err := s.db.Query(ctx, "SELECT "+clipColumns+" FROM review_clips WHERE "+
		strings.Join(where, " AND ")+" ORDER BY path,source_id,id", args...)
	if err != nil {
		return nil, err
	}
	clips := make([]Clip, 0, len(rows.Values))
	for _, row := range rows.Values {
		clip, err := clipRow(row)
		if err != nil {
			return nil, err
		}
		clips = append(clips, clip)
	}
	return clips, nil
}

func changed(exec executeFunc, sql string, args ...any) error {
	result, err := exec(sql, args...)
	if err == nil && result.Changes == 0 {
		return fs.ErrNotExist
	}
	return err
}

func clipChanges(changes ClipChanges) (string, []any, error) {
	var sets []string
	var args []any
	add := func(column string, value any) {
		sets = append(sets, column+"=?")
		args = append(args, value)
	}
	if changes.Rating != nil {
		if *changes.Rating < 0 || *changes.Rating > 5 {
			return "", nil, fmt.Errorf("rating must be in [0,5]: %w", fs.ErrInvalid)
		}
		add("rating", *changes.Rating)
	}
	if changes.ColorLabel != nil {
		add("color_label", *changes.ColorLabel)
	}
	if changes.Rejected != nil {
		add("rejected", *changes.Rejected)
	}
	if changes.AssignedLUT != nil {
		add("assigned_lut", *changes.AssignedLUT)
	}
	if changes.Notes != nil {
		add("notes", *changes.Notes)
	}
	if len(sets) == 0 {
		return "", nil, nil
	}
	add("updated_at", time.Now().UnixMicro())
	return "UPDATE review_clips SET " + strings.Join(sets, ",") + " WHERE id=?", args, nil
}

// UpdateClips applies a batch atomically and rolls it back if an ID is missing.
func (s *Store) UpdateClips(ctx context.Context, ids []string, changes ClipChanges) error {
	stmt, args, err := clipChanges(changes)
	if err != nil || stmt == "" || len(ids) == 0 {
		return err
	}
	if len(ids) == 1 {
		return changed(s.execute(ctx), stmt, append(args, ids[0])...)
	}
	return s.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		for _, id := range ids {
			if err := changed(tx.Execute, stmt, append(args, id)...); err != nil {
				return fmt.Errorf("update clip %q: %w", id, err)
			}
		}
		return nil
	})
}

func (s *Store) SetRating(ctx context.Context, id string, rating int) error {
	return s.UpdateClips(ctx, []string{id}, ClipChanges{Rating: &rating})
}

func (s *Store) SetColorLabel(ctx context.Context, id, label string) error {
	return s.UpdateClips(ctx, []string{id}, ClipChanges{ColorLabel: &label})
}

func (s *Store) SetRejected(ctx context.Context, id string, rejected bool) error {
	return s.UpdateClips(ctx, []string{id}, ClipChanges{Rejected: &rejected})
}

func (s *Store) SetAssignedLUT(ctx context.Context, id, path string) error {
	return s.UpdateClips(ctx, []string{id}, ClipChanges{AssignedLUT: &path})
}

func (s *Store) UpdateNotes(ctx context.Context, id, notes string) error {
	return s.UpdateClips(ctx, []string{id}, ClipChanges{Notes: &notes})
}

func (s *Store) DeleteClip(ctx context.Context, id string) error {
	return changed(s.execute(ctx), "DELETE FROM review_clips WHERE id=?", id)
}

const subclipInsert = "INSERT INTO review_subclips(" + subclipColumns + ") VALUES (?,?,?,?,?,?,?,?,?,?)"
const subclipUpdates = "name=excluded.name,in_sec=excluded.in_sec,out_sec=excluded.out_sec,in_frame=excluded.in_frame,out_frame=excluded.out_frame,color_label=excluded.color_label,notes=excluded.notes"

func checkSubclip(v Subclip) error {
	if !nonnegative(v.InSec) || !nonnegative(v.OutSec) || v.InFrame < 0 || v.OutFrame < 0 ||
		(v.OutSec != 0 && v.OutSec <= v.InSec) || (v.OutFrame != 0 && v.OutFrame <= v.InFrame) ||
		(v.OutSec == 0 && v.OutFrame == 0) {
		return fmt.Errorf("invalid subclip range: %w", fs.ErrInvalid)
	}
	return nil
}

func nonnegative(value float64) bool { return value >= 0 && !math.IsInf(value, 0) }

func subclipArgs(v Subclip) []any {
	return []any{v.ID, v.ClipID, v.Name, v.InSec, v.OutSec, v.InFrame, v.OutFrame, v.ColorLabel, v.Notes, v.CreatedAt.UnixMicro()}
}

func (s *Store) CreateSubclip(ctx context.Context, v Subclip) (Subclip, error) {
	if err := checkSubclip(v); err != nil {
		return Subclip{}, err
	}
	if v.ID == "" {
		v.ID = rand.Text()
	}
	v.CreatedAt = stamped(v.CreatedAt).UTC().Truncate(time.Microsecond)
	if _, err := s.db.Execute(ctx, subclipInsert, subclipArgs(v)...); err != nil {
		return Subclip{}, err
	}
	return v, nil
}

func listSubclips(query queryFunc, clipID string) ([]Subclip, error) {
	rows, err := query("SELECT "+subclipColumns+" FROM review_subclips WHERE clip_id=? ORDER BY in_sec,in_frame,id", clipID)
	if err != nil {
		return nil, err
	}
	out := make([]Subclip, 0, len(rows.Values))
	for _, r := range rows.Values {
		out = append(out, Subclip{
			ID: r[0].(string), ClipID: r[1].(string), Name: r[2].(string),
			InSec: r[3].(float64), OutSec: r[4].(float64), InFrame: r[5].(int64),
			OutFrame: r[6].(int64), ColorLabel: r[7].(string), Notes: r[8].(string),
			CreatedAt: time.UnixMicro(r[9].(int64)).UTC(),
		})
	}
	return out, nil
}

func (s *Store) ListSubclips(ctx context.Context, clipID string) ([]Subclip, error) {
	return listSubclips(s.query(ctx), clipID)
}

func (s *Store) UpdateSubclip(ctx context.Context, v Subclip) error {
	if err := checkSubclip(v); err != nil {
		return err
	}
	return changed(s.execute(ctx), `UPDATE review_subclips SET name=?,in_sec=?,out_sec=?,in_frame=?,out_frame=?,
		color_label=?,notes=? WHERE id=?`, v.Name, v.InSec, v.OutSec, v.InFrame, v.OutFrame, v.ColorLabel, v.Notes, v.ID)
}

func (s *Store) DeleteSubclip(ctx context.Context, id string) error {
	return changed(s.execute(ctx), "DELETE FROM review_subclips WHERE id=?", id)
}

const markerInsert = "INSERT INTO review_markers(" + markerColumns + ") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)"
const markerUpdates = `time_sec=excluded.time_sec,frame_num=excluded.frame_num,duration_frames=excluded.duration_frames,
	color_label=excluded.color_label,category=excluded.category,author=excluded.author,body=excluded.body,
	drawing_json=excluded.drawing_json,resolved=excluded.resolved,updated_at=excluded.updated_at`

func prepareMarker(v Marker) (Marker, error) {
	if !nonnegative(v.TimeSec) || v.FrameNum < 0 || v.DurationFrames < 0 {
		return Marker{}, fmt.Errorf("invalid marker range: %w", fs.ErrInvalid)
	}
	if _, err := v.Drawings(); err != nil {
		return Marker{}, err
	}
	if v.DurationFrames == 0 {
		v.DurationFrames = 1
	}
	if v.ColorLabel == "" {
		v.ColorLabel = "blue"
	}
	if v.Category == "" {
		v.Category = "note"
	}
	return v, nil
}

func markerArgs(v Marker) []any {
	return []any{v.ID, v.ClipID, v.TimeSec, v.FrameNum, v.DurationFrames, v.ColorLabel, v.Category,
		v.Author, v.Body, v.DrawingJSON, v.Resolved, v.CreatedAt.UnixMicro(), v.UpdatedAt.UnixMicro()}
}

func (s *Store) CreateMarker(ctx context.Context, v Marker) (Marker, error) {
	v, err := prepareMarker(v)
	if err != nil {
		return Marker{}, err
	}
	if v.ID == "" {
		v.ID = rand.Text()
	}
	v.CreatedAt = stamped(v.CreatedAt).UTC().Truncate(time.Microsecond)
	v.UpdatedAt = v.CreatedAt
	if _, err := s.db.Execute(ctx, markerInsert, markerArgs(v)...); err != nil {
		return Marker{}, err
	}
	return v, nil
}

func listMarkers(query queryFunc, clipID string) ([]Marker, error) {
	rows, err := query("SELECT "+markerColumns+" FROM review_markers WHERE clip_id=? ORDER BY time_sec,frame_num,id", clipID)
	if err != nil {
		return nil, err
	}
	out := make([]Marker, 0, len(rows.Values))
	for _, r := range rows.Values {
		out = append(out, Marker{
			ID: r[0].(string), ClipID: r[1].(string), TimeSec: r[2].(float64),
			FrameNum: r[3].(int64), DurationFrames: r[4].(int64), ColorLabel: r[5].(string),
			Category: r[6].(string), Author: r[7].(string), Body: r[8].(string), DrawingJSON: r[9].(string),
			Resolved: r[10].(int64) != 0, CreatedAt: time.UnixMicro(r[11].(int64)).UTC(),
			UpdatedAt: time.UnixMicro(r[12].(int64)).UTC(),
		})
	}
	return out, nil
}

func (s *Store) ListMarkers(ctx context.Context, clipID string) ([]Marker, error) {
	return listMarkers(s.query(ctx), clipID)
}

func (s *Store) UpdateMarker(ctx context.Context, v Marker) error {
	v, err := prepareMarker(v)
	if err != nil {
		return err
	}
	return changed(s.execute(ctx), `UPDATE review_markers SET time_sec=?,frame_num=?,duration_frames=?,
		color_label=?,category=?,author=?,body=?,drawing_json=?,resolved=?,updated_at=? WHERE id=?`,
		v.TimeSec, v.FrameNum, v.DurationFrames, v.ColorLabel, v.Category, v.Author, v.Body,
		v.DrawingJSON, v.Resolved, time.Now().UnixMicro(), v.ID)
}

func (s *Store) SetMarkerResolved(ctx context.Context, id string, resolved bool) error {
	return changed(s.execute(ctx), "UPDATE review_markers SET resolved=?,updated_at=? WHERE id=?",
		resolved, time.Now().UnixMicro(), id)
}

func (s *Store) DeleteMarker(ctx context.Context, id string) error {
	return changed(s.execute(ctx), "DELETE FROM review_markers WHERE id=?", id)
}
