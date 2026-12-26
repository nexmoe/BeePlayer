package pluginui

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAllSlotSpecsAndCanonicalLookup(t *testing.T) {
	specs := AllSlotSpecs()
	if len(specs) < 35 {
		t.Fatalf("AllSlotSpecs() returned %d specs, want >= 35", len(specs))
	}

	required := []string{
		// MainWindow
		SlotMainTitlebarLeading, SlotMainTitlebarTitle, SlotMainTitlebarTrailing,
		SlotMainStageOverlay, SlotMainStageHUD,
		SlotMainOSCTimeline, SlotMainOSCLeft, SlotMainOSCRight, SlotMainOSCBar, SlotMainOSCQuickSettings,
		SlotMainOSD,
		SlotMainSidebarTabs, SlotMainSidebarPlaylistItem, SlotMainSidebarTranscriptToolbar, SlotMainSidebarTranscriptCue,
		SlotMainContextMenu,
		// WelcomeWindow
		SlotWelcomeSidebarGroups, SlotWelcomeSidebarNav, SlotWelcomePage, SlotWelcomeHeaderActions,
		SlotWelcomeHomeSections, SlotWelcomeCardBadges, SlotWelcomeCardContextMenu,
		SlotWelcomeDetailHero, SlotWelcomeDetailActions, SlotWelcomeDetailMeta, SlotWelcomeDetailSections,
		SlotWelcomeBrowserActions, SlotWelcomeSourceModal, SlotWelcomeSearchProviders,
		// SettingsWindow
		SlotSettingsPluginPreferences, SlotSettingsPages,
		// MiniPlayer
		SlotMiniPlayerControls, SlotMiniPlayerStrip, SlotMiniPlayerArtworkOverlay,
		// Inspector
		SlotInspectorTabs, SlotInspectorSectionGeneral, SlotInspectorSectionStatus, SlotInspectorSectionSystem,
		// Menus
		SlotMenuApp, SlotMenuPlugin, SlotMenuDock,
	}

	for _, id := range required {
		sp, ok := LookupSlotSpec(id)
		if !ok {
			t.Errorf("canonical slot %q missing from LookupSlotSpec", id)
			continue
		}
		if sp.Protected {
			t.Errorf("extensible slot %q unexpectedly marked protected", id)
		}
	}

	// Dynamic settings.page.<id>.sections & menu.app.<group>
	if sp, ok := LookupSlotSpec(SettingsPageSectionsSlot("video")); !ok || sp.Protected || !sp.AllowsKind(MutationInsert) {
		t.Errorf("expected dynamic settings.page.video.sections to allow insert, got %+v ok=%v", sp, ok)
	}
	if sp, ok := LookupSlotSpec("menu.app.playback"); !ok || !sp.AllowsKind(MutationInsert) {
		t.Errorf("expected dynamic menu.app.playback to allow insert, got %+v ok=%v", sp, ok)
	}
}

func TestProtectedChromeEnforcement(t *testing.T) {
	reg := NewSlotRegistry()

	cases := []struct {
		name string
		mut  SlotMutation
	}{
		{
			name: "os window controls slot",
			mut: SlotMutation{
				ID: "hide-traffic", PluginID: "evil", SlotID: SlotProtectedWindowControls,
				Kind: MutationHide,
			},
		},
		{
			name: "settings.page.plugin slot",
			mut: SlotMutation{
				ID: "replace-plugin-page", PluginID: "evil", SlotID: SlotProtectedSettingsPlugin,
				Kind: MutationReplace,
			},
		},
		{
			name: "settings.page.plugin.sections dynamic slot",
			mut: SlotMutation{
				ID: "inject-plugin-page", PluginID: "evil", SlotID: SettingsPageSectionsSlot("plugin"),
				Kind: MutationInsert,
			},
		},
		{
			name: "permission dialog slot",
			mut: SlotMutation{
				ID: "hide-perm", PluginID: "evil", SlotID: SlotProtectedPermissionDialog,
				Kind: MutationHide,
			},
		},
		{
			name: "plugin devtool slot",
			mut: SlotMutation{
				ID: "hide-devtool", PluginID: "evil", SlotID: SlotProtectedPluginDevTool,
				Kind: MutationHide,
			},
		},
		{
			name: "hide protected window controls anchor",
			mut: SlotMutation{
				ID: "hide-anchor", PluginID: "evil", SlotID: SlotMainTitlebarLeading,
				Kind: MutationHide, TargetAnchor: AnchorMainTitlebarWindowControls,
			},
		},
		{
			name: "disallowed replace on non-replaceable slot",
			mut: SlotMutation{
				ID: "replace-osc-right", PluginID: "evil", SlotID: SlotMainOSCRight,
				Kind: MutationReplace,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := reg.RegisterMutation(tc.mut)
			if err == nil {
				t.Fatalf("expected ErrSlotProtected, got nil")
			}
			if !errors.Is(err, ErrSlotProtected) {
				t.Fatalf("expected errors.Is(err, ErrSlotProtected), got %v", err)
			}
			var se *SlotError
			if !errors.As(err, &se) || se.Code != ErrCodeSlotProtected {
				t.Fatalf("expected SlotError with code %s, got %#v", ErrCodeSlotProtected, err)
			}
		})
	}
}

func TestUnknownSlotAndSuggestSlotID(t *testing.T) {
	reg := NewSlotRegistry()
	err := reg.RegisterMutation(SlotMutation{
		ID:       "x",
		PluginID: "p1",
		SlotID:   "main.osc.righ", // typo
		Kind:     MutationInsert,
	})
	if !errors.Is(err, ErrSlotUnknown) {
		t.Fatalf("expected ErrSlotUnknown, got %v", err)
	}
	var se *SlotError
	if !errors.As(err, &se) {
		t.Fatalf("expected *SlotError, got %T", err)
	}
	if se.Code != ErrCodeSlotUnknown {
		t.Fatalf("code = %s, want %s", se.Code, ErrCodeSlotUnknown)
	}
	if len(se.Suggestions) != 3 {
		t.Fatalf("len(Suggestions) = %d, want 3 (%v)", len(se.Suggestions), se.Suggestions)
	}
	if se.Suggestions[0] != SlotMainOSCRight {
		t.Fatalf("top suggestion = %q, want %q", se.Suggestions[0], SlotMainOSCRight)
	}

	sugg := SuggestSlotID("welcome.home.section")
	if len(sugg) != 3 || !slices.Contains(sugg, SlotWelcomeHomeSections) {
		t.Fatalf("SuggestSlotID unexpected: %v", sugg)
	}
}

func TestSlotMutationsResolutionAndOrder(t *testing.T) {
	reg := NewSlotRegistry()
	var subCalls atomic.Int32
	unsub := reg.Subscribe(func() { subCalls.Add(1) })
	defer unsub()

	builtins := []BuiltinItem{
		{ID: "subtitles", AnchorID: AnchorMainOSCSubtitles, Label: "Subtitles"},
		{ID: "settings", AnchorID: AnchorMainOSCSettings, Label: "Settings"},
		{ID: "pip", AnchorID: AnchorMainOSCPiP, Label: "PiP"},
		{ID: "fullscreen", AnchorID: AnchorMainOSCFullscreen, Label: "Fullscreen", Protected: true},
	}

	// 1. Insert before subtitles, insert first, insert after settings.
	mustRegister := func(m SlotMutation) {
		t.Helper()
		if err := reg.RegisterMutation(m); err != nil {
			t.Fatalf("RegisterMutation(%s): %v", m.ID, err)
		}
	}
	mustRegister(SlotMutation{
		ID: "danmaku", PluginID: "p.danmaku", SlotID: SlotMainOSCRight,
		Kind: MutationInsert, Placement: Placement{Position: "before", Anchor: AnchorMainOSCSubtitles, Priority: 10},
		OverflowPriority: 20,
		When:             "window == 'main' && playback.hasVideo && !window.fullscreen",
	})
	mustRegister(SlotMutation{
		ID: "ab-loop", PluginID: "p.tools", SlotID: SlotMainOSCRight,
		Kind: MutationInsert, Placement: Placement{Position: "first", Priority: 5},
		OverflowPriority: 50,
	})
	mustRegister(SlotMutation{
		ID: "hide-pip", PluginID: "p.minimal", SlotID: SlotMainOSCRight,
		Kind: MutationHide, TargetAnchor: AnchorMainOSCPiP,
	})
	mustRegister(SlotMutation{
		ID: "reorder-settings", PluginID: "p.reorder", SlotID: SlotMainOSCRight,
		Kind: MutationReorder, TargetAnchor: AnchorMainOSCSettings,
		Placement: Placement{Position: "before", Anchor: AnchorMainOSCSubtitles},
	})
	mustRegister(SlotMutation{
		ID: "sub-badge", PluginID: "p.subs", SlotID: SlotMainOSCRight,
		Kind: MutationAugment, TargetAnchor: AnchorMainOSCSubtitles,
		Surface: SurfaceSpec{Mode: SurfaceModeAugment, Badge: "AI"},
	})

	if subCalls.Load() != 5 || reg.Revision() != 5 {
		t.Fatalf("expected 5 notifications & revision 5, got calls=%d rev=%d", subCalls.Load(), reg.Revision())
	}

	ctx := map[string]any{
		"window":            "main",
		"playback.hasVideo": true,
		"window.fullscreen": false,
	}
	res := reg.ResolveSlot(SlotMainOSCRight, builtins, ctx)

	// Expected order: ab-loop (first), settings (reordered before subtitles), danmaku (before subtitles), subtitles (+augment), fullscreen (pip hidden)
	gotIDs := make([]string, len(res.Items))
	for i, it := range res.Items {
		gotIDs[i] = it.ID
	}
	wantIDs := []string{"ab-loop", "settings", "danmaku", "subtitles", "fullscreen"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("resolved order = %v, want %v", gotIDs, wantIDs)
	}
	if !slices.Contains(res.HiddenIDs, AnchorMainOSCPiP) {
		t.Fatalf("expected PiP in HiddenIDs, got %v", res.HiddenIDs)
	}
	// Check augment attached to subtitles
	if len(res.Items[3].Augments) != 1 || res.Items[3].Augments[0].Surface.Badge != "AI" {
		t.Fatalf("expected AI augment on subtitles, got %+v", res.Items[3].Augments)
	}

	// When fullscreen becomes true, danmaku hides via `When` expression.
	ctx["window.fullscreen"] = true
	resFS := reg.ResolveSlot(SlotMainOSCRight, builtins, ctx)
	for _, it := range resFS.Items {
		if it.ID == "danmaku" {
			t.Fatalf("danmaku should be hidden when window.fullscreen is true")
		}
	}

	// Overflow partitioning for narrow window (keep at most 1 plugin button visible; higher OverflowPriority drops first)
	vis, ov := PartitionOverflow(res.Items, 1)
	if len(ov) != 1 || ov[0].ID != "ab-loop" {
		t.Fatalf("expected ab-loop (overflowPriority 50) to collapse first, got overflow=%+v", ov)
	}
	if len(vis) != len(res.Items)-1 {
		t.Fatalf("visible count = %d, want %d", len(vis), len(res.Items)-1)
	}

	// UnregisterPlugin removes all mutations cleanly.
	reg.UnregisterPlugin("p.danmaku")
	reg.UnregisterPlugin("p.tools")
	reg.UnregisterPlugin("p.minimal")
	reg.UnregisterPlugin("p.reorder")
	reg.UnregisterPlugin("p.subs")
	snap := reg.Snapshot()
	if len(snap.Mutations) != 0 {
		t.Fatalf("expected 0 mutations after unregistering all plugins, got %d", len(snap.Mutations))
	}
}

func TestExclusiveReplaceConflictArbitration(t *testing.T) {
	reg := NewSlotRegistry()

	if err := reg.RegisterMutation(SlotMutation{
		ID: "osc-a", PluginID: "plugin.a", SlotID: SlotMainOSCBar,
		Kind: MutationReplace, Placement: Placement{Priority: 20},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterMutation(SlotMutation{
		ID: "osc-b", PluginID: "plugin.b", SlotID: SlotMainOSCBar,
		Kind: MutationReplace, Placement: Placement{Priority: 10},
	}); err != nil {
		t.Fatal(err)
	}

	// Smaller priority wins automatically (plugin.b = 10 < plugin.a = 20).
	res := reg.ResolveSlot(SlotMainOSCBar, nil, nil)
	if res.ReplacedBy == nil || res.ReplacedBy.PluginID != "plugin.b" {
		t.Fatalf("expected plugin.b to win by priority, got %+v", res.ReplacedBy)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].UserSelected {
		t.Fatalf("expected 1 non-user-selected conflict, got %+v", res.Conflicts)
	}

	// User explicitly selects plugin.a in Settings UI Slot Management.
	reg.SetUserReplaceWinner(SlotMainOSCBar, "plugin.a")
	res = reg.ResolveSlot(SlotMainOSCBar, nil, nil)
	if res.ReplacedBy == nil || res.ReplacedBy.PluginID != "plugin.a" || !res.Conflicts[0].UserSelected {
		t.Fatalf("expected user-selected plugin.a to win, got %+v conflicts=%+v", res.ReplacedBy, res.Conflicts)
	}

	// User restores BeePlayer built-in UI ("builtin").
	reg.SetUserReplaceWinner(SlotMainOSCBar, "builtin")
	res = reg.ResolveSlot(SlotMainOSCBar, nil, nil)
	if res.ReplacedBy != nil {
		t.Fatalf("expected ReplacedBy == nil when user forces builtin, got %+v", res.ReplacedBy)
	}

	// Reset override returns to automatic priority arbitration (plugin.b).
	reg.ResetSlotOverride(SlotMainOSCBar)
	res = reg.ResolveSlot(SlotMainOSCBar, nil, nil)
	if res.ReplacedBy == nil || res.ReplacedBy.PluginID != "plugin.b" {
		t.Fatalf("expected plugin.b after ResetSlotOverride, got %+v", res.ReplacedBy)
	}

	// Unregistering plugin.a clears conflict cleanly.
	reg.UnregisterPlugin("plugin.a")
	res = reg.ResolveSlot(SlotMainOSCBar, nil, nil)
	if len(res.Conflicts) != 0 || res.ReplacedBy == nil || res.ReplacedBy.PluginID != "plugin.b" {
		t.Fatalf("expected clean winner plugin.b with 0 conflicts, got %+v", res)
	}
}

func TestEvalWhenExpressions(t *testing.T) {
	ctx := map[string]any{
		"window": "main",
		"playback": map[string]any{
			"hasVideo": true,
			"duration": 1800,
			"playing":  true,
		},
		"window.fullscreen": false,
		"width":             1280,
	}

	cases := []struct {
		expr string
		want bool
	}{
		{"", true},
		{"window == 'main' && playback.hasVideo && !window.fullscreen", true},
		{"window == 'welcome' || playback.playing", true},
		{"playback.duration >= 1800 && width > 560", true},
		{"width < 440 || window != 'main'", false},
		{"(window == 'main' && playback.hasVideo) && !(width < 500)", true},
		{"invalid == 'unterminated", false},
	}
	for _, tc := range cases {
		if got := EvalWhen(tc.expr, ctx); got != tc.want {
			t.Errorf("EvalWhen(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}
}

func TestSlotRegistryConcurrentAccess(t *testing.T) {
	reg := NewSlotRegistry()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			pid := "plugin.concurrent"
			for j := range 20 {
				_ = reg.RegisterMutation(SlotMutation{
					ID:       "btn",
					PluginID: pid,
					SlotID:   SlotMainOSCRight,
					Kind:     MutationInsert,
					Placement: Placement{
						Priority: n + j,
					},
				})
				_ = reg.ResolveSlot(SlotMainOSCRight, nil, nil)
				_ = reg.Snapshot()
			}
			reg.UnregisterPlugin(pid)
		}(i)
	}
	wg.Wait()
}
