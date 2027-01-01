package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestSkillExtractionLibrary(t *testing.T) {
	// Given a user managing their skills from the same settings page as extraction.
	svc, _, _ := newTestAgentService(t, acpcli.Host{})
	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{Config: cfg, Agent: svc, Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()}})
	as := w.AI()
	t.Cleanup(as.Close)
	tt := ui.NewTester(func() { w.renderAISectionSkills(&renderCtx{}, as) }, 940, 1250)
	t.Cleanup(tt.Close)
	ctx := t.Context()
	tt.Frame()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	find := func(name string) skills.Skill {
		t.Helper()
		for _, sk := range as.skillsList.Peek() {
			if sk.Name == name {
				return sk
			}
		}
		t.Fatalf("no skill %q", name)
		return skills.Skill{}
	}
	// When entering a new workflow, a missing name should be recoverable.
	as.OpenNewSkillEditor()
	as.skillEditorContent.Set("no frontmatter")
	if err := as.SaveSkillEditor(ctx); err == nil || !as.skillEditorOpen.Peek() || as.skillEditorErr.Peek() == "" {
		t.Fatal("missing name accepted")
	}
	tt.Frame()
	body := "---\nname: video-notes\ndescription: Write timestamped notes\n---\nKeep timestamps."
	as.skillEditorContent.Set(body)
	must(as.SaveSkillEditor(ctx))
	sk := find("video-notes")
	as.OpenEditSkillEditor(sk)
	tt.Frame()
	if as.skillEditorContent.Peek() != body {
		t.Fatal("lost raw instructions")
	}
	as.skillEditorContent.Set(body + "\nPreserve speakers.")
	must(as.SaveSkillEditor(ctx))
	must(as.SetSkillPinned(ctx, sk.Name, true))
	// Then name and ID both respect the enabled flag without losing the pin.
	for _, enabled := range []bool{false, true} {
		must(as.SetSkillEnabled(ctx, sk.Name, enabled))
		tt.Frame()
		for _, token := range []string{"$video-notes", "<" + sk.ID + ">"} {
			selected, err := svc.SelectedSkills(ctx, token)
			must(err)
			if (len(selected) == 1) != enabled || !as.skillPrefFor(sk.Name).ShowInSidebar {
				t.Fatalf("enabled=%v token=%s skills=%+v", enabled, token, selected)
			}
		}
	}
	// Import cannot overwrite an edited personal copy with a stale one.
	dir := t.TempDir()
	must(os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0600))
	as.skillImportOpen.Set(true)
	if _, err := as.ImportSkillPath(ctx, dir); err == nil || as.skillImportErr.Peek() == "" {
		t.Fatal("overwrote edited skill")
	}
	tt.Frame()
	as.OpenEditSkillEditor(find("video-notes"))
	if !strings.Contains(as.skillEditorContent.Peek(), "Preserve speakers.") {
		t.Fatal("lost edits")
	}
	must(as.DeleteSkill(ctx, sk.Name))
	imported, err := as.ImportSkillPath(ctx, dir)
	must(err)
	if imported != sk.Name || as.skillImportOpen.Peek() {
		t.Fatal("failed to import")
	}
	// Built-in customizations can be undone without touching personal skills.
	as.OpenEditSkillEditor(find("translate"))
	original := as.skillEditorContent.Peek()
	as.skillEditorContent.Set(original + "\nKeep proper nouns.")
	must(as.SaveSkillEditor(ctx))
	tt.Frame()
	must(as.ResetSkill(ctx, "translate"))
	as.OpenEditSkillEditor(find("translate"))
	if as.skillEditorContent.Peek() != original || find("video-notes").Source != skills.Personal {
		t.Error("wrong skill reset")
	}
	tt.Frame()
	assertReactiveClean(t, tt)
}
