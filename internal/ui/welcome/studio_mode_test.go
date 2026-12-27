package welcome

import (
	"context"
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type stubReviewCullHost struct {
	sources    []uireview.CullSourceItem
	entries    map[string][]uireview.CullEntry
	updated    []store.ClipChanges
	opened     []store.Clip
	exported   []uireview.ExportFormat
	luts       []lut.Entry
	listeners  []func(sourceID, dir string)
	unsubCount int
}

func (h *stubReviewCullHost) SubscribeChanges(fn func(sourceID, dir string)) func() {
	idx := len(h.listeners)
	h.listeners = append(h.listeners, fn)
	return func() {
		h.unsubCount++
		h.listeners[idx] = nil
	}
}

func (h *stubReviewCullHost) notify(sourceID, dir string) {
	for _, fn := range h.listeners {
		if fn != nil {
			fn(sourceID, dir)
		}
	}
}

func (h *stubReviewCullHost) ListSources(context.Context) ([]uireview.CullSourceItem, error) {
	return h.sources, nil
}

func (h *stubReviewCullHost) ListDirectory(_ context.Context, sourceID, _ string) ([]uireview.CullEntry, error) {
	return h.entries[sourceID], nil
}

func (h *stubReviewCullHost) UpdateClips(_ context.Context, _ []string, ch store.ClipChanges) error {
	h.updated = append(h.updated, ch)
	return nil
}

func (h *stubReviewCullHost) OpenInStudio(c store.Clip) {
	h.opened = append(h.opened, c)
}

func (h *stubReviewCullHost) ListLUTs() []lut.Entry {
	return h.luts
}

func (h *stubReviewCullHost) ExportBundle(_ context.Context, format uireview.ExportFormat, _ export.ExportBundle) error {
	h.exported = append(h.exported, format)
	return nil
}

func TestWelcomeDualModeSwitcherAndStudioWorkbenchIsolation(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	host := &stubReviewCullHost{
		sources: []uireview.CullSourceItem{
			{ID: "sd-1", Name: "FX3 Card A", Kind: vfs.SourceLocal, RootPath: "/Volumes/FX3", Badge: "SD"},
			{ID: "r2-1", Name: "Dailies R2", Kind: vfs.SourceS3, RootPath: "/", Badge: "R2"},
		},
		entries: map[string][]uireview.CullEntry{
			"sd-1": {
				{
					Entry: vfs.Entry{Name: "A001_C001.MOV", Path: "/Volumes/FX3/A001_C001.MOV"},
					Clip: store.Clip{
						ID:     "clip-a1",
						Path:   "/Volumes/FX3/A001_C001.MOV",
						FPSNum: 50, FPSDen: 1,
						TechMeta: store.TechMeta{
							Codec: "ProRes 422 HQ", Width: 3840, Height: 2160,
							BitDepth: 10, ChromaSubsampling: "4:2:2", ColorTransfer: "S-Log3",
						},
					},
				},
			},
		},
	}
	w.SetReviewCullHost(host)

	if got := w.WorkspaceMode(); got != review.ModeCinema {
		t.Fatalf("expected initial WorkspaceMode ModeCinema, got %q", got)
	}

	tt := ui.NewTester(w.View(), 1180, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Cinema mode displays poster-wall / Continue Watching / sidebar navigation, and NO Studio Culling Workbench.
	if _, found := tt.Find("Welcome Navigation"); !found {
		t.Fatalf("expected Welcome Navigation in Cinema mode")
	}
	if _, found := tt.Find("Studio Culling Workbench"); found {
		t.Fatalf("Studio Culling Workbench must not mount in Cinema mode")
	}
	// Cinema header must have ZERO prominent Workspace Mode Switcher pill.
	if _, found := tt.Find("Workspace Mode Switcher"); found {
		t.Fatalf("Cinema header must not render Workspace Mode Switcher pill")
	}

	// Render the understated sidebar footer Studio entry in isolation and click it to enter Studio mode.
	footerTT := ui.NewTester(func() {
		w.renderSidebarStudioFooterEntry(func() studio.Colors { return studio.DarkColors })
	}, 260, 60)
	t.Cleanup(footerTT.Close)
	footerTT.Frame()

	if studioEntryLabel() == "" || studioEntryTooltip() == "" {
		t.Fatalf("expected non-empty studioEntryLabel and studioEntryTooltip")
	}
	if err := footerTT.Click("Switch to Studio Mode"); err != nil {
		t.Fatalf("click sidebar footer Switch to Studio Mode: %v", err)
	}
	tt.Frame()

	if got := w.WorkspaceMode(); got != review.ModeStudio {
		t.Fatalf("expected ModeStudio after clicking footer entry, got %q", got)
	}
	if _, found := tt.Find("Studio Culling Workbench"); !found {
		t.Fatalf("expected Studio Culling Workbench in Studio mode")
	}
	if _, found := tt.Find("Workspace Mode Switcher"); found {
		t.Fatalf("Studio Workbench header must not render dual-mode Workspace Mode Switcher pill")
	}
	for _, hiddenCinema := range []string{
		"Welcome Navigation",
		"Section Title Continue Watching",
		"Welcome Page Title",
	} {
		if _, found := tt.Find(hiddenCinema); found {
			t.Errorf("Cinema section %q must be hidden in Studio mode", hiddenCinema)
		}
	}

	// Click the single subtle "← Back to Library" button in Studio Workbench header to return to Cinema.
	if err := tt.Click("Switch to Cinema Mode"); err != nil {
		t.Fatalf("click Switch to Cinema Mode: %v", err)
	}
	tt.Frame()

	if got := w.WorkspaceMode(); got != review.ModeCinema {
		t.Fatalf("expected ModeCinema after clicking Switch to Cinema Mode, got %q", got)
	}
	if _, found := tt.Find("Welcome Navigation"); !found {
		t.Fatalf("expected Welcome Navigation restored in Cinema mode")
	}
	if _, found := tt.Find("Studio Culling Workbench"); found {
		t.Fatalf("Studio Culling Workbench must unmount after switching back to Cinema")
	}
	if _, found := tt.Find("Workspace Mode Switcher"); found {
		t.Fatalf("Cinema header must still have zero Workspace Mode Switcher pill after returning")
	}
}

func TestWelcomeStudioWorkbenchUnifiedHeaderAndLiveRefresh(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	host := &stubReviewCullHost{
		sources: []uireview.CullSourceItem{
			{ID: "sd-1", Name: "FX3 Card A", Kind: vfs.SourceLocal, RootPath: "/Volumes/FX3", Badge: "SD"},
		},
		entries: map[string][]uireview.CullEntry{
			"sd-1": {
				{
					Entry: vfs.Entry{Name: "A001_C001.MOV", Path: "/Volumes/FX3/A001_C001.MOV"},
					Clip: store.Clip{
						ID:     "clip-a1",
						Path:   "/Volumes/FX3/A001_C001.MOV",
						FPSNum: 24, FPSDen: 1,
					},
				},
			},
		},
	}
	w.SetReviewCullHost(host)
	w.SetWorkspaceMode(review.ModeStudio)

	tt := ui.NewTester(w.View(), 1280, 780)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, want := range []string{
		"Studio Workbench Header",
		"Switch to Cinema Mode",
		"Cull Sources Sidebar",
		"Cull Clips Scroll",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("expected Studio workbench element %q", want)
		}
	}

	// Simulate async thumbnail decode & metadata probe completion via CullChangeNotifier
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 16, 9)))
	host.entries["sd-1"] = []uireview.CullEntry{
		{
			Entry: vfs.Entry{Name: "A001_C001.MOV", Path: "/Volumes/FX3/A001_C001.MOV"},
			Clip: store.Clip{
				ID:     "clip-a1",
				Path:   "/Volumes/FX3/A001_C001.MOV",
				FPSNum: 24, FPSDen: 1,
				TechMeta: store.TechMeta{Codec: "ProRes 422 HQ", Width: 3840, Height: 2160},
			},
			Thumbnail: bmp,
		},
	}
	host.notify("sd-1", "/Volumes/FX3")
	tt.Frame()

	if got := w.studio.cullState.Entries.Peek(); len(got) != 1 || got[0].Thumbnail != bmp {
		t.Fatalf("expected live CullChangeNotifier refresh to attach decoded thumbnail")
	}

	// Switching back to Cinema mode unmounts the workbench and cleans up subscription
	w.SetWorkspaceMode(review.ModeCinema)
	tt.Frame()
	if host.unsubCount == 0 {
		t.Fatalf("expected CullChangeNotifier unsubscribe when leaving Studio mode")
	}
}
