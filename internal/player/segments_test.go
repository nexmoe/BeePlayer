package player

import (
	"slices"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestParseChapterSegments(t *testing.T) {
	tests := []struct {
		name     string
		chapters []model.Chapter
		duration float64
		want     []model.MediaSegment
	}{
		{
			name: "English titles and unsorted chapters", duration: 100,
			chapters: []model.Chapter{{Title: "Credits", Time: 92}, {Title: "Story", Time: 20}, {Title: " Opening ", Time: 3}},
			want: []model.MediaSegment{{Kind: model.SegmentIntro, Start: 3, End: 20, Label: "Opening"},
				{Kind: model.SegmentOutro, Start: 92, End: 100, Label: "Credits"}},
		},
		{
			name: "Chinese titles", duration: 100,
			chapters: []model.Chapter{{Title: "前情提要", Time: 0}, {Title: "片头", Time: 4}, {Title: "故事", Time: 12},
				{Title: "片尾", Time: 90}, {Title: "下集预告", Time: 97}},
			want: []model.MediaSegment{{Kind: model.SegmentRecap, Start: 0, End: 4, Label: "前情提要"},
				{Kind: model.SegmentIntro, Start: 4, End: 12, Label: "片头"},
				{Kind: model.SegmentOutro, Start: 90, End: 97, Label: "片尾"},
				{Kind: model.SegmentPreview, Start: 97, End: 100, Label: "下集预告"}},
		},
		{
			name: "OP and ED", duration: 1200,
			chapters: []model.Chapter{{Title: "OP", Time: 0}, {Title: "Part A", Time: 90}, {Title: "ed", Time: 1110}},
			want: []model.MediaSegment{{Kind: model.SegmentIntro, Start: 0, End: 90, Label: "OP"},
				{Kind: model.SegmentOutro, Start: 1110, End: 1200, Label: "ed"}},
		},
		{
			name: "long story", duration: 100,
			chapters: []model.Chapter{{Title: "Intro", Time: 0}, {Title: "The Opening Act", Time: 60}},
		},
		{
			name: "intro over ten minutes", duration: 2000,
			chapters: []model.Chapter{{Title: "Intro", Time: 0}, {Title: "Story", Time: 601}},
		},
		{
			name:     "unknown duration",
			chapters: []model.Chapter{{Title: "Intro", Time: 10}, {Title: "Story", Time: 20}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := model.ParseChapterSegments(tc.chapters, tc.duration); !slices.Equal(got, tc.want) {
				t.Fatalf("segments %+v, want %+v", got, tc.want)
			}
		})
	}
}

type segmentTestBackend struct {
	captureTestBackend
	seeks     chan []string
	cmds      chan []string
	eofFlag   bool
	plPos     int64
	plCount   int64
	plLoop    string
	hasPLProp bool
}

func (b *segmentTestBackend) Get(name string, f mpv.Format) (any, error) {
	switch name {
	case "eof-reached":
		return b.eofFlag, nil
	case "playlist-pos":
		if b.hasPLProp {
			return b.plPos, nil
		}
	case "playlist-count":
		if b.hasPLProp {
			return b.plCount, nil
		}
	case "loop-playlist":
		if b.hasPLProp {
			return b.plLoop, nil
		}
	}
	return b.captureTestBackend.Get(name, f)
}

func (b *segmentTestBackend) Set(name string, f mpv.Format, v any) error {
	if name == "pause" {
		return nil
	}
	return b.captureTestBackend.Set(name, f, v)
}

func (b *segmentTestBackend) Command(args []string, _ uint64, _ bool) error {
	if args[0] == "seek" && b.seeks != nil {
		b.seeks <- slices.Clone(args)
	}
	if b.cmds != nil {
		b.cmds <- slices.Clone(args)
	}
	return nil
}

func newSegmentTestCore(t *testing.T) (*Core, *segmentTestBackend) {
	t.Helper()
	b := &segmentTestBackend{
		seeks: make(chan []string, 8),
		cmds:  make(chan []string, 16),
	}
	controller := mpv.NewController(b)
	if err := controller.Start(); err != nil {
		t.Fatal(err)
	}
	core := NewCore(1, CoreDeps{MPV: controller, Config: preferenceTestStore(t)})
	core.Info.Update(func(s *Snapshot) {
		s.CurrentURL, s.State, s.PlaybackGeneration = "episode.mkv", model.StatePlaying, 1
	})
	t.Cleanup(core.Shutdown)
	return core, b
}

func expectSegmentSeek(t *testing.T, b *segmentTestBackend, target string) {
	t.Helper()
	select {
	case args := <-b.seeks:
		if !slices.Equal(args, []string{"seek", target, "absolute+exact"}) {
			t.Fatalf("seek args = %v", args)
		}
	case <-time.After(time.Second):
		t.Fatal("no seek issued")
	}
}

func TestActiveSegmentTrackingSkipAndDismiss(t *testing.T) {
	core, backend := newSegmentTestCore(t)
	core.propertyChanged("chapter-list", []any{
		map[string]any{"time": 5.0, "title": "Intro"},
		map[string]any{"time": 20.0, "title": "Story"},
		map[string]any{"time": 90.0, "title": "Credits"},
	})
	core.propertyChanged("duration", 100.0)
	if s := core.Info.Snapshot(); len(s.Segments) != 2 || s.ActiveSegment != nil {
		t.Fatalf("unexpected initial segments: %+v, active %+v", s.Segments, s.ActiveSegment)
	}
	core.propertyChanged("time-pos", 5.0)
	s := core.Info.Snapshot()
	if s.ActiveSegment == nil || s.ActiveSegment.Kind != model.SegmentIntro {
		t.Fatalf("missing intro at the start: %+v", s.ActiveSegment)
	}
	s.Segments[0].End, s.ActiveSegment.End = 99, 98
	if s := core.Info.Snapshot(); s.Segments[0].End != 20 || s.ActiveSegment.End != 20 {
		t.Fatal("mutating the snapshot modified Core")
	}
	core.propertyChanged("time-pos", 19.7)
	core.propertyChanged("time-pos", 19.75)
	if core.Info.Snapshot().ActiveSegment != nil {
		t.Fatal("intro was active inside its end threshold")
	}
	core.propertyChanged("time-pos", 6.0)
	if !core.SkipActiveSegment() || core.Info.Snapshot().ActiveSegment != nil {
		t.Fatal("manual skip did not clear active intro")
	}
	expectSegmentSeek(t, backend, "20")
	core.propertyChanged("time-pos", 20.0)
	core.propertyChanged("time-pos", 5.0)
	if core.Info.Snapshot().ActiveSegment != nil || core.SkipActiveSegment() {
		t.Fatal("skipped intro returned on revisit")
	}
	core.propertyChanged("time-pos", 92.0)
	if active := core.Info.Snapshot().ActiveSegment; active == nil || active.Kind != model.SegmentOutro {
		t.Fatal("missing outro")
	}
	core.DismissActiveSegment()
	core.propertyChanged("time-pos", 72.0)
	core.propertyChanged("time-pos", 93.0)
	if s := core.Info.Snapshot(); s.ActiveSegment != nil || s.Position != 93 {
		t.Fatalf("dismissal remained active or sought: %+v, position %v", s.ActiveSegment, s.Position)
	}
	select {
	case seek := <-backend.seeks:
		t.Fatalf("unexpected seek %v", seek)
	default:
	}
	if err := core.Stop(); err != nil {
		t.Fatal(err)
	}
	if s := core.Info.Snapshot(); len(s.Segments) != 0 || s.ActiveSegment != nil {
		t.Fatal("stop retained segments")
	}
}

func TestAutomaticSegmentSkipIsSingleShot(t *testing.T) {
	core, backend := newSegmentTestCore(t)
	setTestPreference(t, core.deps.Config, config.KeySkipIntroMode, "auto")
	setTestPreference(t, core.deps.Config, config.KeySkipOutroMode, "off")
	messages := make(chan model.OSDMessage, 2)
	defer core.Info.OnOSD(func(m model.OSDMessage) { messages <- m })()
	core.SetMediaSegments([]model.MediaSegment{
		{Kind: model.SegmentOutro, Start: 90, End: 100},
		{Kind: model.SegmentIntro, Start: 5, End: 15},
		{Kind: model.SegmentIntro, Start: -1, End: 10},
	})
	core.propertyChanged("time-pos", 6.0)
	expectSegmentSeek(t, backend, "15")
	select {
	case message := <-messages:
		if message.Text != "Skipped Intro" {
			t.Fatalf("unexpected OSD %q", message.Text)
		}
	case <-time.After(time.Second):
		t.Fatal("missing automatic-skip OSD")
	}
	core.propertyChanged("time-pos", 15.0)
	core.propertyChanged("time-pos", 6.0)
	if s := core.Info.Snapshot(); s.Position != 6 || s.ActiveSegment != nil {
		t.Fatalf("revisiting an auto-skipped intro: position %v, active %+v", s.Position, s.ActiveSegment)
	}
	core.propertyChanged("time-pos", 95.0)
	if s := core.Info.Snapshot(); s.Position != 95 || s.ActiveSegment != nil {
		t.Fatalf("outro mode off: position %v, active %+v", s.Position, s.ActiveSegment)
	}
	select {
	case seek := <-backend.seeks:
		t.Fatalf("unexpected repeat seek %v", seek)
	default:
	}

	core.handleEvent(mpv.Event{Type: mpv.EventStartFile})
	core.Info.Update(func(s *Snapshot) {
		s.State = model.StatePlaying
		s.PlaybackGeneration++
	})
	core.SetMediaSegments([]model.MediaSegment{{Kind: model.SegmentIntro, Start: 5, End: 15}})
	core.propertyChanged("time-pos", 6.0)
	expectSegmentSeek(t, backend, "15")
}

func TestExplicitSegmentsWinAndLateSegmentsAreDiscarded(t *testing.T) {
	core, _ := newSegmentTestCore(t)
	playback := segmentPlayback{generation: 1, url: "episode.mkv"}
	core.propertyChanged("chapter-list", []any{map[string]any{"time": 90.0, "title": "Credits"}})
	core.propertyChanged("duration", 100.0)
	core.propertyChanged("time-pos", 92.0)
	if active := core.Info.Snapshot().ActiveSegment; active == nil || active.Kind != model.SegmentOutro {
		t.Fatalf("no chapter fallback: %+v", active)
	}
	server := []model.MediaSegment{{Kind: model.SegmentIntro, Start: 5, End: 20}}
	core.setMediaSegments(server, &playback)
	core.propertyChanged("chapter-list", []any{map[string]any{"time": 85.0, "title": "Credits"}})
	if s := core.Info.Snapshot(); s.ActiveSegment != nil || !slices.Equal(s.Segments, server) {
		t.Fatalf("chapter data replaced server segments: %+v, active %+v", s.Segments, s.ActiveSegment)
	}

	core.handleEvent(mpv.Event{Type: mpv.EventStartFile})
	core.Info.Update(func(s *Snapshot) { s.State, s.PlaybackGeneration = model.StatePlaying, 2 })
	core.setMediaSegments(server, &playback)
	if len(core.Info.Snapshot().Segments) != 0 {
		t.Fatal("late segments attached to a newer generation of the same URL")
	}
	core.setMediaSegments(server, &segmentPlayback{generation: 2, url: "other.mkv"})
	if len(core.Info.Snapshot().Segments) != 0 {
		t.Fatal("segments attached to a different URL")
	}
}

func TestSkipOutroAtEndAdvancesToNextEpisode(t *testing.T) {
	core, backend := newSegmentTestCore(t)
	setTestPreference(t, core.deps.Config, config.KeyPlaylistAutoPlayNext, true)
	core.Info.Update(func(s *Snapshot) {
		s.State = model.StatePaused
		s.Playlist = []model.PlaylistItem{
			{Filename: "ep04.mkv", Title: "S02E04", IsCurrent: true},
			{Filename: "ep05.mkv", Title: "S02E05"},
		}
		s.CurrentPlaylistIndex = 0
	})
	core.propertyChanged("chapter-list", []any{
		map[string]any{"time": 0.0, "title": "Main"},
		map[string]any{"time": 90.0, "title": "Credits"},
	})
	core.propertyChanged("duration", 100.0)
	core.propertyChanged("time-pos", 92.0)

	if !core.SkipActiveSegment() {
		t.Fatal("expected SkipActiveSegment to succeed on ending credits")
	}
	select {
	case args := <-backend.cmds:
		if !slices.Equal(args, []string{"playlist-next"}) {
			t.Fatalf("expected playlist-next command, got %v", args)
		}
	case <-time.After(time.Second):
		t.Fatal("expected playlist-next when skipping ending credits")
	}
}

func TestEOFReachedAndResumeAutoAdvanceOrRestart(t *testing.T) {
	t.Run("active playback paused at eof-reached advances when autoplay-next is enabled", func(t *testing.T) {
		core, backend := newSegmentTestCore(t)
		backend.hasPLProp, backend.plPos, backend.plCount = true, 3, 10
		setTestPreference(t, core.deps.Config, config.KeyPlaylistAutoPlayNext, true)

		// Natural EOF without pause does not preempt mpv's EventEndFile handling.
		core.handleEvent(mpv.Event{Type: mpv.EventPropertyChange, Name: "eof-reached", Value: true})
		select {
		case args := <-backend.cmds:
			t.Fatalf("unexpected early command before pause at EOF: %v", args)
		default:
		}

		// When keep-open pauses playback at EOF despite a next item, Core advances.
		core.handleEvent(mpv.Event{Type: mpv.EventPropertyChange, Name: "pause", Value: true})
		select {
		case args := <-backend.cmds:
			if !slices.Equal(args, []string{"playlist-next"}) {
				t.Fatalf("expected playlist-next, got %v", args)
			}
		case <-time.After(time.Second):
			t.Fatal("expected playlist-next when paused at eof-reached")
		}
	})

	t.Run("active playback paused at eof-reached does not advance when autoplay-next is disabled", func(t *testing.T) {
		core, backend := newSegmentTestCore(t)
		backend.hasPLProp, backend.plPos, backend.plCount = true, 3, 10
		setTestPreference(t, core.deps.Config, config.KeyPlaylistAutoPlayNext, false)

		core.handleEvent(mpv.Event{Type: mpv.EventPropertyChange, Name: "eof-reached", Value: true})
		core.handleEvent(mpv.Event{Type: mpv.EventPropertyChange, Name: "pause", Value: true})
		select {
		case args := <-backend.cmds:
			t.Fatalf("unexpected command when autoplay-next disabled: %v", args)
		default:
		}
	})

	t.Run("Resume at eof-reached advances if next exists or restarts on last item", func(t *testing.T) {
		core, backend := newSegmentTestCore(t)
		backend.eofFlag = true
		backend.hasPLProp, backend.plPos, backend.plCount = true, 3, 10
		setTestPreference(t, core.deps.Config, config.KeyPlaylistAutoPlayNext, true)
		core.Info.SetState(model.StatePaused)

		if err := core.Resume(); err != nil {
			t.Fatal(err)
		}
		select {
		case args := <-backend.cmds:
			if !slices.Equal(args, []string{"playlist-next"}) {
				t.Fatalf("expected playlist-next, got %v", args)
			}
		default:
			t.Fatal("expected playlist-next on Resume at EOF with next item")
		}

		// Last item: Resume restarts from 0:00 instead of staying stuck at EOF.
		backend.plPos = 9
		if err := core.Resume(); err != nil {
			t.Fatal(err)
		}
		select {
		case args := <-backend.cmds:
			if !slices.Equal(args, []string{"seek", "0", "absolute"}) {
				t.Fatalf("expected seek 0 absolute, got %v", args)
			}
		default:
			t.Fatal("expected seek 0 absolute on Resume at EOF of last item")
		}
	})
}
