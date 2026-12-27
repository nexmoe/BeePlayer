package welcome

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type stubReviewCullHost struct {
	sources  []uireview.CullSourceItem
	entries  map[string][]uireview.CullEntry
	updated  []store.ClipChanges
	opened   []store.Clip
	exported []uireview.ExportFormat
	luts     []lut.Entry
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
	if _, found := tt.Find("Workspace Mode Switcher"); !found {
		t.Fatalf("expected Workspace Mode Switcher pill in Cinema header")
	}

	// Click Studio segment pill -> switches to ModeStudio and hides ALL Cinema/TMDB sections.
	if err := tt.Click("Switch to Studio Mode"); err != nil {
		t.Fatalf("click Switch to Studio Mode: %v", err)
	}
	tt.Frame()

	if got := w.WorkspaceMode(); got != review.ModeStudio {
		t.Fatalf("expected ModeStudio after click, got %q", got)
	}
	if _, found := tt.Find("Studio Culling Workbench"); !found {
		t.Fatalf("expected Studio Culling Workbench in Studio mode")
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

	// Switch back to Cinema via programmatic SetWorkspaceMode.
	w.SetWorkspaceMode(review.ModeCinema)
	tt.Frame()

	if got := w.WorkspaceMode(); got != review.ModeCinema {
		t.Fatalf("expected ModeCinema after SetWorkspaceMode, got %q", got)
	}
	if _, found := tt.Find("Welcome Navigation"); !found {
		t.Fatalf("expected Welcome Navigation restored in Cinema mode")
	}
	if _, found := tt.Find("Studio Culling Workbench"); found {
		t.Fatalf("Studio Culling Workbench must unmount after switching back to Cinema")
	}
}
