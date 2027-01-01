package pluginui

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func TestAllSDUIComponentsCompleteness(t *testing.T) {
	required := []string{
		// Layout
		"row", "column", "grid", "card", "section", "scroll", "split", "tabs", "accordion", "spacer", "divider", "empty",
		// Typography & Media
		"text", "heading", "badge", "tag", "icon", "image", "avatar", "markdown", "code", "kv", "stat",
		// Controls & Forms
		"button", "iconButton", "toggle", "checkbox", "radioGroup", "select", "segmented",
		"input", "textarea", "slider", "numberInput", "searchInput", "colorPicker", "filePicker", "form",
		// Media-Specific
		"posterCard", "wideCard", "episodeRow", "mediaSpecs", "timePill", "progressBar", "trackPicker",
		// Data & Feedback
		"list", "table", "banner", "progress", "skeleton", "popoverTrigger", "contextMenu",
	}

	catalog := AllSDUIComponents()
	index := make(map[string]SDUIComponentSpec, len(catalog))
	for _, c := range catalog {
		index[c.Type] = c
	}
	for _, req := range required {
		if _, ok := index[req]; !ok {
			t.Errorf("required SDUI component %q missing from AllSDUIComponents()", req)
		}
	}
}

func TestSDUIValidationAndLimits(t *testing.T) {
	// Reject unknown component type with structured error & hint.
	err := ValidateSDUITree(&SDUINode{Type: "buton"}, MaxSDUINodes)
	var ve *SDUIValidationError
	if !errors.As(err, &ve) || ve.Code != ErrCodeSDUISchema || !strings.Contains(ve.Hint, "button") {
		t.Fatalf("expected structured ERR_SDUI_SCHEMA with 'button' hint, got %#v", err)
	}

	// Reject unknown prop.
	err = ValidateSDUITree(&SDUINode{
		Type:  "button",
		Key:   "b1",
		Props: map[string]any{"notAProp": 123},
	}, MaxSDUINodes)
	if !errors.As(err, &ve) || ve.Code != ErrCodeSDUISchema || ve.NodeKey != "b1" {
		t.Fatalf("expected ERR_SDUI_SCHEMA on unknown prop, got %#v", err)
	}

	// Reject invalid enum prop.
	err = ValidateSDUITree(&SDUINode{
		Type:  "button",
		Props: map[string]any{"variant": "neon-rainbow"},
	}, MaxSDUINodes)
	if !errors.As(err, &ve) || ve.Code != ErrCodeSDUISchema {
		t.Fatalf("expected ERR_SDUI_SCHEMA on invalid enum, got %#v", err)
	}

	// Reject children on leaf component.
	err = ValidateSDUITree(&SDUINode{
		Type:     "text",
		Props:    map[string]any{"text": "hi"},
		Children: []*SDUINode{{Type: "spacer"}},
	}, MaxSDUINodes)
	if !errors.As(err, &ve) || ve.Code != ErrCodeSDUISchema {
		t.Fatalf("expected ERR_SDUI_SCHEMA on children of leaf node, got %#v", err)
	}

	// Enforce 2,000 active node limit.
	children := make([]*SDUINode, MaxSDUINodes)
	for i := range children {
		children[i] = &SDUINode{Type: "text", Props: map[string]any{"text": "x"}}
	}
	// Root + 2000 children = 2001 > 2000.
	err = ValidateSDUITree(&SDUINode{Type: "column", Children: children}, MaxSDUINodes)
	if !errors.As(err, &ve) || ve.Code != ErrCodeSDUISchema || !strings.Contains(ve.Hint, "list") {
		t.Fatalf("expected ERR_SDUI_SCHEMA for >2000 nodes with virtual list hint, got %#v", err)
	}
}

func TestSDUISurfaceStorePatchAnd60HzBatching(t *testing.T) {
	store := NewSDUISurfaceStore()
	store.SetBatchInterval(20 * time.Millisecond)

	var commits int
	var mu sync.Mutex
	unsub := store.Subscribe(func(pluginID, surfaceID string) {
		mu.Lock()
		commits++
		mu.Unlock()
	})
	defer unsub()

	root := &SDUINode{
		Type: "column",
		Key:  "root",
		Children: []*SDUINode{
			{Type: "heading", Key: "title", Props: map[string]any{"text": "Initial", "level": 2}},
			{Type: "text", Key: "sub", Props: map[string]any{"text": "Sub"}},
		},
	}
	if err := store.Render("io.test.app", "welcome.page:main", root); err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	// Rapidly fire 10 incremental patches inside one batching window.
	for i := range 10 {
		err := store.Patch("io.test.app", "welcome.page:main", []SDUIPatchOp{
			{Op: PatchSetProps, TargetKey: "title", Props: map[string]any{"text": fmt.Sprintf("Step %d", i)}},
		})
		if err != nil {
			t.Fatalf("Patch %d failed: %v", i, err)
		}
	}

	// Also exercise insertChild, replaceNode, removeChild.
	if err := store.Patch("io.test.app", "welcome.page:main", []SDUIPatchOp{
		{Op: PatchInsertChild, ParentKey: "root", Index: -1, Node: &SDUINode{Type: "badge", Key: "b1", Props: map[string]any{"text": "New", "tone": "brand"}}},
		{Op: PatchReplaceNode, TargetKey: "sub", Node: &SDUINode{Type: "text", Key: "sub2", Props: map[string]any{"text": "Replaced"}}},
		{Op: PatchRemoveChild, ParentKey: "root", TargetKey: "b1"},
	}); err != nil {
		t.Fatalf("structural patch failed: %v", err)
	}

	// Wait for the single 20ms batch flush.
	time.Sleep(45 * time.Millisecond)
	mu.Lock()
	gotCommits := commits
	mu.Unlock()
	if gotCommits == 0 || gotCommits > 3 {
		t.Fatalf("expected 60Hz batching to coalesce 12 rapid updates into 1-3 commits, got %d", gotCommits)
	}

	snap, ok := store.SurfaceSnapshot("io.test.app", "welcome.page:main")
	if !ok {
		t.Fatal("SurfaceSnapshot not found")
	}
	if snap.NodeCount != 3 || snap.Tree.Children[0].Props["text"] != "Step 9" || snap.Tree.Children[1].Key != "sub2" {
		t.Fatalf("unexpected surface snapshot: %+v", snap)
	}

	store.UnregisterPlugin("io.test.app")
	if len(store.Snapshot()) != 0 {
		t.Fatalf("expected 0 surfaces after UnregisterPlugin, got %d", len(store.Snapshot()))
	}
}

func TestSDUIRendererStudioCinemaInteractiveAndErrorBoundary(t *testing.T) {
	store := NewSDUISurfaceStore()
	store.SetBatchInterval(0) // immediate commit for deterministic ui.NewTester frames

	tree := &SDUINode{
		Type:  "column",
		Key:   "root-col",
		Props: map[string]any{"gap": 12, "padding": 16},
		Children: []*SDUINode{
			{
				Type:  "row",
				Key:   "header-row",
				Props: map[string]any{"justify": "between", "align": "center"},
				Children: []*SDUINode{
					{Type: "heading", Key: "hdr", Props: map[string]any{"text": "Anime Hub", "level": 2}},
					{Type: "button", Key: "refresh-btn", Props: map[string]any{
						"label":   "Refresh",
						"variant": "primary",
						"icon":    "refresh",
						"onClick": map[string]any{"action": "refresh", "page": 1},
					}},
				},
			},
			{
				Type:  "card",
				Key:   "metrics-card",
				Props: map[string]any{"title": "Overview"},
				Children: []*SDUINode{
					{Type: "row", Props: map[string]any{"gap": 16}, Children: []*SDUINode{
						{Type: "stat", Props: map[string]any{"label": "Airing", "value": "42", "delta": "+3", "tone": "positive"}},
						{Type: "kv", Props: map[string]any{"label": "Source", "value": "Bangumi", "tone": "brand"}},
						{Type: "badge", Props: map[string]any{"text": "LIVE", "tone": "brand"}},
						{Type: "tag", Props: map[string]any{"text": "HDR10"}},
						{Type: "timePill", Props: map[string]any{"time": 95, "onClick": "seek"}},
					}},
					{Type: "progressBar", Props: map[string]any{"value": 0.65, "tone": "brand"}},
					{Type: "mediaSpecs", Props: map[string]any{"specs": []string{"4K", "HDR", "EAC3"}}},
					{Type: "episodeRow", Props: map[string]any{"number": 1, "title": "Episode 1", "duration": "24:00", "active": true}},
					{Type: "posterCard", Props: map[string]any{"title": "Frieren", "subtitle": "2023", "badges": []string{"★ 9.2"}, "progress": 0.5}},
					{Type: "wideCard", Props: map[string]any{"title": "Continue Watching", "durationText": "12:34", "progress": 0.3}},
				},
			},
			{
				Type: "form",
				Children: []*SDUINode{
					{Type: "input", Key: "in1", Props: map[string]any{"placeholder": "API Key", "value": ""}},
					{Type: "searchInput", Key: "s1", Props: map[string]any{"placeholder": "Filter"}},
					{Type: "toggle", Key: "t1", Props: map[string]any{"label": "Auto Skip", "checked": true}},
					{Type: "checkbox", Key: "c1", Props: map[string]any{"label": "Sync Progress", "checked": false}},
					{Type: "select", Key: "sel1", Props: map[string]any{"options": []string{"Fast", "Balanced"}, "value": "Fast"}},
					{Type: "segmented", Key: "seg1", Props: map[string]any{"options": []string{"Day", "Week"}, "value": 0}},
					{Type: "slider", Key: "sl1", Props: map[string]any{"min": 0, "max": 1, "step": 0.1, "value": 0.8}},
					{Type: "numberInput", Key: "ni1", Props: map[string]any{"min": 1, "max": 100, "step": 1, "value": 24}},
					{Type: "table", Key: "tbl1", Props: map[string]any{
						"columns": []string{"Title", "Score"},
						"rows":    [][]string{{"Frieren", "9.2"}},
					}},
					{Type: "banner", Props: map[string]any{"title": "Connected", "message": "Sync ready", "tone": "positive"}},
					{Type: "skeleton", Props: map[string]any{"width": 140, "height": 16}},
					{Type: "divider"},
					{Type: "empty", Props: map[string]any{"icon": "sparkles", "title": "All Caught Up"}},
				},
			},
		},
	}

	if err := store.Render("io.test.anime", "welcome.page:discover", tree); err != nil {
		t.Fatalf("Render full component tree failed: %v", err)
	}
	surf, _ := store.Get("io.test.anime", "welcome.page:discover")

	var actions []ActionEvent
	var boundaryErr error

	for _, styleMode := range []SurfaceVisualStyle{SurfaceStyleStudio, SurfaceStyleCinema} {
		t.Run(string(styleMode), func(t *testing.T) {
			actions = nil
			rctx := RenderContext{
				VisualStyle:   styleMode,
				StudioColors:  func() studio.Colors { return studio.DarkColors },
				CinemaPalette: func() theme.Palette { return theme.Dark },
				Dark:          func() bool { return true },
				OnAction: func(ev ActionEvent) {
					actions = append(actions, ev)
				},
				OnError: func(err error, pluginID, surfaceID string) {
					boundaryErr = err
				},
			}

			view := func() {
				ui.Themed(studio.DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
						RenderSDUI(surf, rctx)
					})
				})
			}

			tt := ui.NewTester(view, 900, 720)
			defer tt.Close()
			tt.Frame()

			// Verify Refresh button is laid out and fires ActionEvent on click.
			if _, ok := tt.Find("Refresh"); !ok {
				t.Fatal("Refresh button not found in SDUI tree")
			}
			tt.Click("Refresh")
			tt.Frame()

			if len(actions) != 1 || actions[0].Action != "refresh" || actions[0].PluginID != "io.test.anime" || actions[0].TraceID == "" {
				t.Fatalf("expected refresh ActionEvent with traceId, got %+v", actions)
			}
			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("unexpected untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("unexpected owned writes: %v", ow)
			}
		})
	}

	// Test Go defer recover() Error Boundary: inject a panicking node alongside a healthy node.
	boundaryErr = nil
	panicTree := &SDUINode{
		Type: "column",
		Key:  "boundary-root",
		Children: []*SDUINode{
			{Type: "text", Key: "healthy-node", Props: map[string]any{"text": "Still Alive"}},
			{Type: "text", Key: "bad-node", Props: map[string]any{"text": "boom", "__panic": "simulated plugin panic"}},
		},
	}
	if err := store.Render("io.test.anime", "welcome.page:panic", panicTree); err != nil {
		t.Fatalf("Render panicTree failed: %v", err)
	}
	panicSurf, _ := store.Get("io.test.anime", "welcome.page:panic")
	rctx := RenderContext{
		VisualStyle: SurfaceStyleStudio,
		OnError: func(err error, pluginID, surfaceID string) {
			boundaryErr = err
		},
	}
	tt := ui.NewTester(func() {
		ui.Themed(studio.LightUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderSDUI(panicSurf, rctx)
		})
	}, 600, 400)
	defer tt.Close()
	tt.Frame()

	if boundaryErr == nil || !strings.Contains(boundaryErr.Error(), "simulated plugin panic") {
		t.Fatalf("expected Error Boundary to catch panic and invoke OnError, got %v", boundaryErr)
	}
	if _, ok := tt.Find("SDUI Error Boundary"); !ok {
		t.Fatal("expected compact SDUI Error Boundary fallback badge to render")
	}
	if _, ok := tt.Find("healthy-node"); !ok {
		t.Fatal("healthy sibling node should remain rendered despite sibling panic")
	}
	if snap := panicSurf.Snapshot(); !strings.Contains(snap.LastError, "simulated plugin panic") {
		t.Fatalf("expected surface Snapshot().LastError to record panic, got %q", snap.LastError)
	}
}

func makeBenchmarkSDUITree(items int) *SDUINode {
	children := make([]*SDUINode, items)
	for i := range items {
		children[i] = &SDUINode{
			Type: "posterCard",
			Key:  fmt.Sprintf("item-%d", i),
			Props: map[string]any{
				"title":    fmt.Sprintf("Anime Title %d", i),
				"subtitle": "2026",
				"progress": 0.4,
				"onClick":  "open",
			},
		}
	}
	return &SDUINode{
		Type:     "grid",
		Key:      "root",
		Props:    map[string]any{"minColWidth": 156, "gap": 12},
		Children: children,
	}
}

func BenchmarkSDUIValidate200Nodes(b *testing.B) {
	tree := makeBenchmarkSDUITree(199)
	b.ResetTimer()
	for range b.N {
		if err := ValidateSDUITree(tree, MaxSDUINodes); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSDUIPatch10Nodes(b *testing.B) {
	store := NewSDUISurfaceStore()
	store.SetBatchInterval(0)
	tree := makeBenchmarkSDUITree(199)
	if err := store.Render("bench.plugin", "bench.surf", tree); err != nil {
		b.Fatal(err)
	}
	ops := make([]SDUIPatchOp, 10)
	for i := range 10 {
		ops[i] = SDUIPatchOp{
			Op:        PatchSetProps,
			TargetKey: fmt.Sprintf("item-%d", i),
			Props:     map[string]any{"subtitle": "Updated"},
		}
	}
	b.ResetTimer()
	for range b.N {
		if err := store.Patch("bench.plugin", "bench.surf", ops); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSDUIRender200Nodes(b *testing.B) {
	store := NewSDUISurfaceStore()
	store.SetBatchInterval(0)
	tree := makeBenchmarkSDUITree(199)
	if err := store.Render("bench.plugin", "bench.render", tree); err != nil {
		b.Fatal(err)
	}
	surf, _ := store.Get("bench.plugin", "bench.render")
	rctx := RenderContext{
		VisualStyle:  SurfaceStyleStudio,
		StudioColors: func() studio.Colors { return studio.DarkColors },
	}
	b.ResetTimer()
	for range b.N {
		tt := ui.NewTester(func() {
			ui.Themed(studio.DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				RenderSDUI(surf, rctx)
			})
		}, 1080, 720)
		tt.Frame()
		tt.Close()
	}
}

func TestSDUIPropertyPatchIsolationAndDiagnostics(t *testing.T) {
	store := NewSDUISurfaceStore()
	store.SetBatchInterval(0)
	const key = "part\"one"
	tree := &SDUINode{Type: "column", Key: "root", Children: []*SDUINode{
		{Type: "column", Children: []*SDUINode{
			{Type: "heading", Key: key, Props: map[string]any{"text": "First", "level": 1}, Style: map[string]any{"padding": 2}},
			{Type: "heading", Key: key, Props: map[string]any{"text": "Second"}},
		}},
	}}
	if err := store.Render("p", "s", tree); err != nil {
		t.Fatal(err)
	}
	surface, _ := store.Get("p", "s")
	before := surface.renderTree()
	ops := []SDUIPatchOp{
		{Op: PatchSetProps, TargetKey: "root", Props: map[string]any{"gap": 11}},
		{Op: PatchSetProps, TargetKey: key, Props: map[string]any{"level": 5}},
		{Op: PatchSetProps, TargetKey: key, Props: map[string]any{"level": 2, "text": "Edited"}, Style: map[string]any{"padding": nil}},
	}
	if err := store.Patch("p", "s", ops); err != nil {
		t.Fatal(err)
	}
	after := surface.renderTree()
	if before.Props != nil || before.Children[0].Children[0].Props["text"] != "First" || before.Children[0].Children[0].Style["padding"] != 2 {
		t.Fatal("published snapshot mutated")
	}
	first, second := after.Children[0].Children[0], after.Children[0].Children[1]
	if first.Props["text"] != "Edited" || first.Props["level"] != 2 || len(first.Style) != 0 || second.Props["text"] != "Second" || after.Props["gap"] != 11 {
		t.Fatal("incorrect batch result")
	}
	surface.Tree().Children[0].Children[1].Props["text"] = "detached"
	cloned, err := ApplySDUIPatches(after, ops, MaxSDUINodes)
	if err != nil {
		t.Fatal(err)
	}
	cloned.Children[0].Children[1].Props["text"] = "changed"
	if second.Props["text"] != "Second" {
		t.Fatal("public copy aliases a published tree")
	}
	var ve *SDUIValidationError
	err = store.Patch("p", "s", ops[:2])
	if !errors.As(err, &ve) || ve.Path != "$.children[0].children[\"part\\\"one\"].props.level" || surface.renderTree() != after {
		t.Fatalf("invalid batch committed or wrong diagnostic: %v", err)
	}
	store.SetMaxNodes(2)
	err = store.Patch("p", "s", ops[:1])
	if !errors.As(err, &ve) || ve.Path != "$.children[0].children[\"part\\\"one\"]" || surface.renderTree() != after {
		t.Fatalf("ignored reduced node budget: %v", err)
	}
}

func TestSDUIMediaCardPaletteAndActionIsolation(t *testing.T) {
	store := NewSDUISurfaceStore()
	store.SetBatchInterval(0)
	tree := makeBenchmarkSDUITree(2)
	tree.Children[1].Type = "wideCard"
	metadata := map[string]any{"name": "original"}
	tree.Children[0].Props["onClick"] = map[string]any{"action": "open", "metadata": metadata}
	if err := store.Render("p", "s", tree); err != nil {
		t.Fatal(err)
	}
	metadata["name"] = "outside"
	surface, _ := store.Get("p", "s")
	dark := ui.NewSignal(true)
	var clicked bool
	ctx := RenderContext{VisualStyle: SurfaceStyleStudio, Dark: dark.Get, OnAction: func(event ActionEvent) {
		data := event.Payload["metadata"].(map[string]any)
		if data["name"] != "original" {
			t.Fatalf("shared action metadata: %v", data)
		}
		data["name"] = "mutated"
		clicked = true
	}}
	tt := ui.NewTester(func() { RenderSDUI(surface, ctx) }, 540, 360)
	defer tt.Close()
	tt.Frame()
	initial := tt.Image()
	dark.Set(false)
	tt.Frame()
	light := tt.Image()
	for _, title := range []string{"Anime Title 0", "Anime Title 1"} {
		r, ok := tt.Find(title)
		if !ok {
			t.Fatalf("missing %q", title)
		}
		x, y := int(r.X+r.W/2), int(r.Y+40)
		if initial.At(x, y) == light.At(x, y) {
			t.Fatalf("%s did not update on theme change", title)
		}
	}
	dark.Set(true)
	tt.Frame()
	if !bytes.Equal(initial.Pix, tt.Image().Pix) {
		t.Fatal("theme round trip changed image")
	}
	tt.Click("Anime Title 0")
	tt.Click("Anime Title 0")
	if !clicked || surface.Tree().Children[0].Props["onClick"].(map[string]any)["metadata"].(map[string]any)["name"] != "original" {
		t.Fatal("click missing or mutated stored payload")
	}
}
