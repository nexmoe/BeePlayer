package player

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// Produce a real dual-HEVC file with a controlled configuration record on
// angle 1 only. This tests demux and selection, not Dolby Vision rendering.
func dualAngleClip(t *testing.T) string {
	t.Helper()
	path := behaviorTestClip(t, filepath.Join(t.TempDir(), "angles.mp4"),
		"-f", "lavfi", "-i", "color=c=black:r=24:s=128x128:d=0.5,format=yuv420p10le",
		"-map", "0:v", "-map", "0:v", "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "pools=none:frame-threads=1:log-level=error", "-tag:v", "hvc1",
		"-color_primaries:v:0", "bt2020", "-color_trc:v:0", "smpte2084", "-colorspace:v:0", "bt2020nc",
		"-color_primaries:v:1", "bt709", "-color_trc:v:1", "bt709", "-colorspace:v:1", "bt709",
		"-disposition:v:0", "0", "-disposition:v:1", "default")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Index(data, []byte("mdat")) >= bytes.Index(data, []byte("moov")) {
		t.Fatal("fixture needs mdat before moov")
	}
	// Grow each ancestor of the first sample entry without shifting mdat.
	box := make([]byte, 32)
	copy(box, []byte{0, 0, 0, 32, 'd', 'v', 'v', 'C', 1, 0, 16, 53, 16})
	off, end := 0, 0
	for _, key := range []string{"moov", "trak", "mdia", "minf", "stbl", "stsd", "hvc1"} {
		i := bytes.Index(data[off:], []byte(key))
		if i < 4 {
			t.Fatalf("missing %s in MP4", key)
		}
		start := off + i - 4
		size := binary.BigEndian.Uint32(data[start:])
		end = start + int(size)
		binary.BigEndian.PutUint32(data[start:], size+uint32(len(box)))
		off = start + 8
	}
	if err := os.WriteFile(path, slices.Insert(data, end, box...), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUserSwitchesVideoAngles(t *testing.T) {
	// Given a real HEVC film with a DV-tagged first angle and default SDR second angle.
	path := dualAngleClip(t)
	m := behaviorTestManager(t)
	m.Deps.FFmpeg = ffmpeg.NewController()
	setBehaviorPref(t, m, config.KeyPauseWhenOpen, true)
	c := m.NewPlayerCoreWithOptions(map[string]string{"config": "no", "ao": "null", "vo": "null", "hwdec": "no", "force-window": "no"})
	if c.OpenURLs([]string{path}) != 1 {
		t.Fatal("open dual-angle clip")
	}
	// Dimensions can arrive before the first decoded frame's color data.
	waitBehavior(t, c, func(s Snapshot) bool {
		return s.State == model.StatePaused && s.VID == 2 && s.VideoWidth > 0 && s.VideoSignal.BitDepth > 0 && s.VideoSignal.Transfer != "" && s.VideoSignal.Profile != ""
	})
	c.workers.mu.Lock()
	ticket := c.workers.generation
	c.workers.mu.Unlock()
	// When both workers finish after the first video parameters,
	c.loadMediaMetadata(t.Context(), ticket, path)
	c.scanDovi(t.Context(), ticket, path)
	// Then only the selected video should control the HDR badge.
	s := c.Info.Snapshot()
	if s.DoviProfile != 0 || s.VideoHDR || s.VideoSignal.TrackID != 2 || s.VideoSignal.Transfer != "bt.1886" || s.VideoSignal.BitDepth != 10 || s.VideoSignal.FPS != 24 || s.VideoSignal.Codec != "hevc" {
		t.Fatalf("default SDR angle = %+v", s.VideoSignal)
	}
	revision := s.VideoSignal.Revision
	for _, id := range []int{1, 2} {
		if err := c.SetTrack(model.TrackVideo, id); err != nil {
			t.Fatal(err)
		}
		waitBehavior(t, c, func(s Snapshot) bool {
			return s.VID == id && s.VideoSignal.TrackID == id && s.VideoSignal.BitDepth == 10 && s.VideoSignal.Transfer != "" && s.VideoSignal.Profile != "" && (id != 1 || s.VideoSignal.DVCompat == 1)
		})
		// A delayed notification for the previous track may arrive after the switch.
		c.propertyChanged("video-params", map[string]any{"gamma": "hlg", "max-cll": float64(999)})
		s := c.Info.Snapshot()
		v := s.VideoSignal
		if v.Revision <= revision || s.VideoHDR != (id == 1) || v.MaxCLL != 0 || v.Transfer == "hlg" {
			t.Fatalf("angle %d at revision %d = %+v", id, revision, v)
		}
		if id == 1 && (v.DVProfile != 8 || v.DVLevel != 6 || v.DVCompat != 1 || s.HDRFormat != "Dolby Vision") {
			t.Fatalf("missing selected configuration = %+v", v)
		}
		if id == 2 && (v.DVProfile != 0 || v.DVLevel != 0 || v.DVCompat != 0 || v.Primaries != "bt.709") {
			t.Fatalf("retained previous configuration = %+v", v)
		}
		revision = v.Revision
	}
}

func TestUserReturnsToVideoBeforeOldScanFinishes(t *testing.T) {
	// Given a film and a previous request from the first selection,
	c := NewCore(1, CoreDeps{})
	selectSingleHEVC(c, filepath.Join(t.TempDir(), "angle.hevc"))
	c.propertyChanged("video-params", map[string]any{"gamma": "pq", "max-cll": float64(900), "min-luma": 0.002})
	before := c.Info.Snapshot()
	target := before.videoTarget()
	c.Info.Update(func(s *Snapshot) { s.VideoOutput.ConfirmedRange = "pq"; s.EstimatedFPS = 23.976 })
	// When the user disables video and returns before the old scan finishes,
	c.propertyChanged("vid", "no")
	none := c.Info.Snapshot()
	if none.VideoSignal.TrackID != 0 || none.VideoHDR || none.VideoSignal.MaxCLL != 0 || none.FPS != 0 || none.EstimatedFPS != 0 || none.VideoOutput.ConfirmedRange != "" {
		t.Fatalf("disabled video retained metadata: %+v", none.VideoSignal)
	}
	c.propertyChanged("vid", int64(1))
	c.propertyChanged("video-params", map[string]any{"gamma": "bt.1886", "primaries": "bt.2020", "pixelformat": "yuv420p10"})
	c.publishVideoEvidence(t.Context(), 0, target, nil, mpv.DoviInfo{Profile: 7, EL: "FEL"})
	c.publishVideoEvidence(t.Context(), 0, target, []ffmpeg.VideoStreamInfo{{Codec: "hevc", DVProfile: 8}}, mpv.DoviInfo{})
	// Then neither previous evidence nor a wide gamut alone can mark it HDR.
	now := c.Info.Snapshot()
	if now.VideoSignal.Revision != before.VideoSignal.Revision+2 || now.VideoHDR || now.DoviProfile != 0 || now.DoviEL != "" || now.VideoSignal.MinLuma != 0 || now.VideoSignal.TrackID != 1 {
		t.Fatalf("A→off→A: %+v", now.VideoSignal)
	}
}

func TestUserSelectsFilmAfterCover(t *testing.T) {
	for _, order := range []string{"scan first", "parameters first"} {
		t.Run(order, func(t *testing.T) {
			// Given one real movie and an unrelated cover image preceding it,
			c := NewCore(1, CoreDeps{})
			c.Info.Update(func(s *Snapshot) { s.playingPath = filepath.Join(t.TempDir(), "film.mkv") })
			c.propertyChanged("track-list", []any{
				map[string]any{"type": "video", "id": int64(1), "albumart": true, "codec": "mjpeg", "dolby-vision-profile": int64(5)},
				map[string]any{"type": "video", "id": int64(2), "selected": true, "codec": "hevc", "dolby-vision-profile": int64(7), "dolby-vision-level": int64(9)},
				map[string]any{"type": "video", "id": int64(3), "image": true, "codec": "mjpeg"},
			})
			s := c.Info.Snapshot()
			target := s.videoTarget()
			params := func() {
				c.propertyChanged("video-params", map[string]any{"gamma": "pq", "max-fall": int64(300), "max-luma": float64(1000)})
			}
			// When the matching layer scan and decoded parameters arrive in either order,
			if order == "parameters first" {
				params()
			}
			c.publishVideoEvidence(t.Context(), 0, target, nil, mpv.DoviInfo{Profile: 7, EL: "FEL", Level: 4, Compatibility: 6})
			c.publishVideoEvidence(t.Context(), 0, target, []ffmpeg.VideoStreamInfo{{Codec: "hevc", DVProfile: 5}}, mpv.DoviInfo{})
			if order == "scan first" {
				params()
			}
			// Then the selected stream's level wins and the matching RPU supplies the layer.
			got := c.Info.Snapshot()
			v := got.VideoSignal
			if v.DVProfile != 7 || v.DVLevel != 9 || v.DVCompat != 6 || v.EL != "FEL" || got.DoviEL != "FEL" || v.MaxFALL != 300 || v.MaxLuma != 1000 {
				t.Fatalf("%+v", v)
			}
			c.propertyChanged("vid", int64(1))
			if got := c.Info.Snapshot(); got.VideoSignal.TrackID != 0 || got.VideoHDR {
				t.Fatalf("cover: %+v", got.VideoSignal)
			}
			c.propertyChanged("vid", int64(3))
			if got := c.Info.Snapshot(); got.VideoSignal.TrackID != 0 || got.VideoHDR {
				t.Fatalf("thumbnail: %+v", got.VideoSignal)
			}
		})
	}
}

func TestUserOpensFilmWithAmbiguousVideoSelection(t *testing.T) {
	// Given one cover and two video angles before the decoder is available,
	tracks := videoTracksFromNode([]any{
		map[string]any{"type": "video", "id": int64(1), "albumart": true},
		map[string]any{"type": "video", "id": int64(2), "codec": "hevc", "dolby-vision-profile": int64(5)},
		map[string]any{"type": "video", "id": int64(3), "codec": "av1"},
	})
	// When the backend advertises a pending track, only its codec is eligible.
	if v := pendingVideoSignal(tracks, "3"); v.Codec != "av1" || v.DVProfile != 0 {
		t.Fatalf("%+v", v)
	}
	// Then neither an unknown selection nor disabled video assumes the first angle.
	for _, vid := range []string{"", "auto", "no", "1", "99"} {
		if v := pendingVideoSignal(tracks, vid); v.TrackID != 0 {
			t.Errorf("%s: %+v", vid, v)
		}
	}
	if v := pendingVideoSignal(tracks[:1], "auto"); v.TrackID != 2 || v.DVProfile != 5 {
		t.Fatalf("unambiguous: %+v", v)
	}
}

func TestUserSeesOnlyCurrentTransferAndDynamicMetadata(t *testing.T) {
	// Given an explicitly SDR decoder and an unrelated RPU-like byte sequence,
	c := NewCore(1, CoreDeps{})
	selectSingleHEVC(c, filepath.Join(t.TempDir(), "movie.hevc"))
	c.propertyChanged("video-params", map[string]any{"gamma": "bt.1886", "primaries": "bt.2020"})
	target := c.Info.published().videoTarget()
	c.publishVideoEvidence(t.Context(), 0, target, nil, mpv.DoviInfo{Profile: 8})
	if s := c.Info.Snapshot(); s.VideoHDR || s.DoviProfile != 0 {
		t.Fatalf("SDR conflict: %+v", s.VideoSignal)
	}
	// When the stream is replaced by a PQ track carrying explicit HDR10+ data,
	c.propertyChanged("track-list", []any{map[string]any{"type": "video", "id": int64(1), "codec": "hevc", "ff-index": int64(2), "selected": true}})
	c.propertyChanged("video-params", map[string]any{"gamma": "pq", "max-cll": float64(1000)})
	if got := c.Info.Snapshot(); got.HDRFormat != "PQ" || got.VideoSignal.HDR10Plus {
		t.Fatalf("static PQ: %+v", got.VideoSignal)
	}
	c.publishVideoEvidence(t.Context(), 0, c.Info.published().videoTarget(), []ffmpeg.VideoStreamInfo{
		{Index: 0, Codec: "hevc", DVProfile: 5}, {Index: 2, Codec: "hevc", HDR10Plus: true},
	}, mpv.DoviInfo{})
	// Then neither stream order nor peak brightness establishes the format.
	if s := c.Info.Snapshot(); s.HDRFormat != "HDR10+" || !s.VideoSignal.HDR10Plus || s.DoviProfile != 0 {
		t.Fatalf("dynamic PQ: %+v", s.VideoSignal)
	}
}

func TestUserReadsSelectedStreamThroughEachProbe(t *testing.T) {
	// Given the same two-angle movie in a desktop and an embedded installation,
	path := dualAngleClip(t)
	for _, backend := range []string{"native", "libav", "ffprobe"} {
		t.Run(backend, func(t *testing.T) {
			c := ffmpeg.NewController()
			switch backend {
			case "libav":
				if _, err := ffmpeg.ProbeLibraryVersions(); err != nil {
					t.Skipf("libav unavailable: %v", err)
				}
				c.InProcess = true
			case "ffprobe":
				bin, err := exec.LookPath("ffprobe")
				if err != nil {
					t.Skip("ffprobe unavailable")
				}
				c.FFprobe = bin
			}
			// When probing the file before the user chooses an angle,
			_, streams, err := c.ProbePlaybackInfo(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			// Then both configurations keep their own demux index and compatibility ID.
			if len(streams) != 2 || streams[0].Index != 0 || streams[0].DVProfile != 8 || streams[0].DVLevel != 6 || streams[0].DVCompat != 1 || streams[1].Index != 1 || streams[1].DVProfile != 0 || streams[1].DVCompat != 0 {
				t.Fatalf("%+v", streams)
			}
		})
	}
}
