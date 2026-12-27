package bridge

import (
	"context"
	"encoding/json"
	"io/fs"
	"slices"
	"sync"
	"testing"
)

// A discovery-only provider has no transport. Registry clients may use
// ID and Name without opening a connection.
type localProvider string

func (p localProvider) ID() string   { return string(p) }
func (p localProvider) Name() string { return "local " + string(p) }
func (p localProvider) PullAnnotations(context.Context, string) ([]ReviewAnnotation, error) {
	return nil, fs.ErrInvalid
}
func (p localProvider) PushAnnotation(context.Context, string, ReviewAnnotation) error {
	return fs.ErrInvalid
}
func (p localProvider) WatchRoom(context.Context, string, func(SyncEvent)) error {
	return fs.ErrInvalid
}

func TestBridge(t *testing.T) {
	t.Run("user exchanges a frame annotation through the open JSON contract", func(t *testing.T) {
		// Given an external annotation without a drawing.
		const raw = `{"id":"n","frame_num":123,"time_sec":4.1,"duration_frames":6,"author":"Ada","category":"color","color":"blue","body":"check","resolved":true,"updated_at":456}`
		var note ReviewAnnotation
		if err := json.Unmarshal([]byte(raw), &note); err != nil {
			t.Fatal(err)
		}
		// When included in a sync event, then public names and optional drawing behavior survive.
		if note.FrameNum != 123 || note.DurationFrames != 6 || !note.Resolved {
			t.Fatal(note)
		}
		data, err := json.Marshal(note)
		if err != nil || string(data) != raw {
			t.Fatal(string(data), err)
		}
		note.DrawingJSON = `{"x":0.2}`
		event := SyncEvent{Kind: SyncAnnotationUpdated, AssetRef: "clip", Annotation: note}
		data, err = json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		var decoded SyncEvent
		if err = json.Unmarshal(data, &decoded); err != nil || decoded != event {
			t.Fatal(decoded, err)
		}
	})
	t.Run("user lists available providers and removes an extension safely", func(t *testing.T) {
		// Given a zero-value registry.
		var r Registry
		var nilProvider *localProvider
		for _, p := range []ReviewProvider{nil, nilProvider, localProvider(" "), localProvider(" a ")} {
			if r.Register(p) == nil {
				t.Fatal("invalid provider accepted")
			}
		}
		// When registering providers and attempting duplicate registration.
		for _, id := range []localProvider{"z", "a"} {
			if err := r.Register(id); err != nil {
				t.Fatal(err)
			}
		}
		if r.Register(localProvider("a")) == nil {
			t.Fatal("duplicate")
		}
		// Then the list is sorted, detached and remains independent of later changes.
		list := r.List()
		if !slices.Equal(list, []ReviewProvider{localProvider("a"), localProvider("z")}) {
			t.Fatal(list)
		}
		list[0] = nil
		if p, ok := r.Get("a"); !ok || p.Name() != "local a" {
			t.Fatal(p, ok)
		}
		if !r.Unregister("a") || r.Unregister("a") {
			t.Fatal("unexpected removal result")
		}
		if _, ok := r.Get("a"); ok {
			t.Fatal("provider still available")
		}
	})
	t.Run("user can load plugins during concurrent discovery", func(t *testing.T) {
		// Given competing registrations, when clients read the registry,
		// then only one plugin can claim a given ID.
		var r Registry
		var wg sync.WaitGroup
		results := make(chan error, 32)
		for range cap(results) {
			wg.Go(func() {
				results <- r.Register(localProvider("shared"))
				r.List()
				r.Get("shared")
			})
		}
		wg.Wait()
		close(results)
		wins := 0
		for err := range results {
			if err == nil {
				wins++
			}
		}
		if wins != 1 || len(r.List()) != 1 {
			t.Fatal(wins)
		}
	})
}
