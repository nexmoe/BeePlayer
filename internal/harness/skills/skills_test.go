// Adapted from github.com/yetone/alma/server-go/internal/skills and skillspath.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

// Surface: L2 offline skills library.
package skills_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
)

func document(name, desc, body string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func library(t *testing.T, c skills.Config) *skills.Manager {
	t.Helper()
	m, err := skills.NewManager(c)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSkillPrecedence(t *testing.T) {
	// user edits a built-in skill and later restores the shared or bundled version
	// Given the same skill in two shared locations and the bundled collection
	home, data := t.TempDir(), t.TempDir()
	for _, root := range []string{".agents", ".claude"} {
		write(t, filepath.Join(home, root, "skills", "overview", "SKILL.md"), document("overview", "Summary", root))
	}
	cfg := skills.Config{Home: home, DataDir: data, Shared: true, Embedded: agent.EmbeddedSkillsFS()}
	m := library(t, cfg)
	check := func(want skills.Source, body string) {
		t.Helper()
		got, e := m.ReadSkill("overview")
		if e != nil || !strings.HasPrefix(got, body) {
			t.Fatalf("overview = %q, %v", got, e)
		}
		list := m.List()
		if len(list) != 10 {
			t.Fatalf("expected 10 distinct video skills, got %v", list)
		}
		for _, s := range list {
			if s.Name == "overview" && s.Source == want {
				return
			}
		}
		t.Fatalf("missing %s overview", want)
	}
	check(skills.Shared, ".agents")
	// When the user saves a personal copy and resets it
	if err := m.Save("overview", document("overview", "Personal", "Edited")); err != nil {
		t.Fatal(err)
	}
	check(skills.Personal, "Edited")
	if err := m.Reset("overview"); err != nil {
		t.Fatal(err)
	}
	// Then the highest priority remaining source wins
	check(skills.Shared, ".agents")
	cfg.Shared = false
	m = library(t, cfg)
	check(skills.Embedded, "Write a navigable")
}

func TestDisclosure(t *testing.T) {
	// user sees only valid summaries and loads localized instructions on demand
	// Given mixed frontmatter, including a quoted scalar and folded description
	files := fstest.MapFS{
		"a/SKILL.md":        {Data: []byte(document("a", ">-\n  First &\n  second <line>", "Secret {{uiLanguage}}"))},
		"a/references/x.md": {Data: []byte("Guide {{uiLanguage}}")},
		"b/SKILL.md":        {Data: []byte(document("'b'", `"quoted: #1" # ignore`, "Hidden"))},
		"bad/SKILL.md":      {Data: []byte(document("bad", "[unclosed", "broken"))},
		"missing/SKILL.md":  {Data: []byte("---\nname: missing")},
		"dup/SKILL.md":      {Data: []byte(document("dup", "one\ndescription: two", "broken"))},
	}
	lang := "zh-CN"
	m := library(t, skills.Config{DataDir: t.TempDir(), Embedded: files, ResolvePrompt: func(s string) string { return agent.ResolvePromptUILanguage(s, lang) }})
	// When a turn starts
	prompt := m.AvailableSkills()
	// Then broken skills stay visible for repair but never enter the prompt
	var broken int
	for _, s := range m.List() {
		if s.Error != "" {
			broken++
		}
	}
	if broken != 3 || !strings.Contains(prompt, "<available_skills>") || !strings.Contains(prompt, "First &amp; second &lt;line&gt;") || !strings.Contains(prompt, "quoted: #1") || strings.Contains(prompt, "Secret") || strings.Contains(prompt, "bad") {
		t.Fatalf("%s %#v", prompt, m.List())
	}
	if _, err := m.ReadSkill("bad"); err == nil {
		t.Fatal("disclosed invalid skill")
	}
	if body, e := m.ReadSkill("a"); e != nil || body != "Secret 中文" {
		t.Fatal(body, e)
	}
	lang = "ja"
	if ref, e := m.ReadResource("a", "references/x.md"); e != nil || string(ref) != "Guide 日本語" {
		t.Fatal(string(ref), e)
	}
}

func TestSkillImport(t *testing.T) {
	// user imports a skill folder with assets, updates its instructions and deletes it
	// Given a folder and an independent Markdown file
	d := t.TempDir()
	write(t, filepath.Join(d, "SKILL.md"), document("notes", "A summary", "Read me"))
	write(t, filepath.Join(d, "assets", "content.txt"), "Notes")
	m := library(t, skills.Config{DataDir: t.TempDir()})
	// When the folder is imported then edited
	if n, e := m.Import(d); e != nil || n != "notes" {
		t.Fatal(n, e)
	}
	if _, e := m.Import(d); e == nil {
		t.Fatal("overwrote existing skill")
	}
	if e := m.Save("notes", document("notes", "New", "Changed")); e != nil {
		t.Fatal(e)
	}
	// Then resources survive until explicit deletion
	if b, e := m.ReadResource("notes", "assets/content.txt"); e != nil || string(b) != "Notes" {
		t.Fatal(b, e)
	}
	if e := m.Delete("notes"); e != nil {
		t.Fatal(e)
	}
	if _, e := m.ReadSkill("notes"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if n, e := m.Import(filepath.Join(d, "SKILL.md")); e != nil || n != "notes" {
		t.Fatal(n, e)
	}
	if _, e := m.ReadResource("notes", "assets/content.txt"); e == nil {
		t.Fatal("unexpected assets")
	}
}

func TestSkillBoundaries(t *testing.T) {
	// user cannot read another skill or overwrite files outside a skill
	// Given a library with an adjacent private file
	base := t.TempDir()
	m := library(t, skills.Config{DataDir: base})
	doc := document("safe", "Public", "body")
	if err := m.Save("safe", doc); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "skills", "private.txt")
	write(t, other, "private")
	// When a resource name escapes the folder, even through a symlink
	for _, rel := range []string{"../private.txt", "a/../../private.txt", `..\private.txt`, "/etc/hosts", "C:/file", "a//b", "a/./b", "."} {
		if _, err := m.ReadResource("safe", rel); err == nil {
			t.Errorf("read %s", rel)
		}
	}
	if e := os.Symlink(other, filepath.Join(base, "skills", "safe", "leak")); e == nil {
		if _, err := m.ReadResource("safe", "leak"); err == nil {
			t.Fatal("escaped via symlink")
		}
	}
	// Then no traversal is accepted for mutations either
	for _, name := range []string{"", "..", "../safe", "x/y", `..\win`, "."} {
		if m.Save(name, doc) == nil || m.Delete(name) == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if b, e := fs.ReadFile(os.DirFS(base), "skills/private.txt"); e != nil || string(b) != "private" {
		t.Fatal(e, string(b))
	}
}

func TestSkillRefreshAndRepair(t *testing.T) {
	// user repairs a broken personal override and refreshes the skill catalog
	// Given a malformed personal file and a working embedded fallback
	d := t.TempDir()
	p := filepath.Join(d, "skills", "write", "SKILL.md")
	write(t, p, document("write", "'oops", "private"))
	m := library(t, skills.Config{DataDir: d, Embedded: fstest.MapFS{"write/SKILL.md": {Data: []byte(document("write", "Bundled", "Original"))}}})
	list := m.List()
	if len(list) != 1 || list[0].Source != skills.Personal || list[0].Error == "" || m.AvailableSkills() != "" {
		t.Fatal(list)
	}
	// When correcting frontmatter in an external editor
	write(t, p, "\ufeff---\r\nname: write\r\nmetadata:\r\n  license: MIT\r\nallowed-tools: [Read, Write]\r\ndescription: 'It''s a guide'\r\n---\r\nUse {{uiLanguage}}")
	if e := m.Refresh(); e != nil {
		t.Fatal(e)
	}
	// Then future turns see the fixed version, even if another invalid edit is rejected
	if m.List()[0].Description != "It's a guide" {
		t.Fatal(m.List())
	}
	if m.Save("write", document("wrong", "bad", "oops")) == nil {
		t.Fatal("mismatched name")
	}
	if body, e := m.ReadSkill("write"); e != nil || body != "Use English" {
		t.Fatal(body, e)
	}
	if e := m.Reset("write"); e != nil {
		t.Fatal(e)
	}
	if body, e := m.ReadSkill("write"); e != nil || body != "Original" {
		t.Fatal(body, e)
	}
}

func TestImportRollback(t *testing.T) {
	// user imports a folder with an unsafe reference without leaving partial skill files
	// Given a folder containing a resource link outside the import tree
	d := t.TempDir()
	m := library(t, skills.Config{DataDir: t.TempDir()})
	write(t, filepath.Join(d, "SKILL.md"), document("external", "import", "body"))
	private := filepath.Join(t.TempDir(), "asset")
	write(t, private, "original")
	if err := os.Symlink(private, filepath.Join(d, "link")); err != nil {
		// A destination inside its own source is also an invalid import on
		// Windows machines without symlink creation rights.
		m = library(t, skills.Config{DataDir: d})
	}
	// When importing the folder
	_, err := m.Import(d)
	// Then the incomplete skill cannot be used or disclosed
	if err == nil || len(m.List()) != 0 {
		t.Fatal(err, m.List())
	}
	if e := m.Refresh(); e != nil || len(m.List()) != 0 {
		t.Fatal(e, m.List())
	}
}

func TestFrontmatterErrors(t *testing.T) {
	// user can see and repair invalid files without exposing their contents
	// Given malformed entries and unrelated directories in a personal skill library
	data := t.TempDir()
	docs := map[string]string{
		"plain":    "Unmarked instructions",
		"empty":    document("empty", "", "hidden"),
		"indent":   document("indent", "|\n    first\n  second", "hidden"),
		"mapping":  "---\nname: mapping\nbroken line\n---\nhidden",
		"trailing": document("trailing", "'description' trailing text", "hidden"),
		"renamed":  document("another", "conflicting name", "hidden"),
		"nested":   document("nested", "key: nested", "hidden"),
	}
	for name, doc := range docs {
		write(t, filepath.Join(data, "skills", name, "SKILL.md"), doc)
	}
	write(t, filepath.Join(data, "skills", "ignore", "README.md"), "not a skill")
	write(t, filepath.Join(data, "skills", ".hidden", "SKILL.md"), "hidden")
	// When listing and updating the library
	m := library(t, skills.Config{DataDir: data})
	if len(m.List()) != len(docs) || m.AvailableSkills() != "" {
		t.Fatal(m.List())
	}
	for _, s := range m.List() {
		if s.Error == "" {
			t.Fatal(s)
		}
	}
	if m.Save("plain", docs["plain"]) == nil {
		t.Fatal("saved invalid file")
	}
	if _, e := m.Import(filepath.Join(data, "skills", "plain")); e == nil {
		t.Fatal("imported invalid file")
	}
	// Then a valid quoted or multiline document can still be created
	if e := m.Save("valid", "---\n# info\nname: valid\ndescription: |\n  first\n  second\n---\nbody"); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(m.AvailableSkills(), "first\nsecond") {
		t.Fatal(m.AvailableSkills())
	}
	if e := m.Reset("missing"); e != nil {
		t.Fatal(e)
	}
}
