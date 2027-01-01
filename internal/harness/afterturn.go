// Adapted from Alma server-go/internal/afterturn/{skill,skillextract}.go
// and threadshttp/title.go. Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness/skills"
)

type SkillExtraction struct {
	Enabled      bool `json:"enabled"`
	MinToolCalls int  `json:"minToolCalls"`
	AutoSave     bool `json:"autoSave"`
}
type SkillSuggestion struct {
	Name, Description, Content, Previous string
}

func (s *Service) SkillExtraction() SkillExtraction {
	opt, _, _ := s.SkillExtractionState(context.Background())
	return opt
}
func (s *Service) SkillExtractionState(ctx context.Context) (SkillExtraction, bool, error) {
	opt := SkillExtraction{Enabled: true, MinToolCalls: 5}
	rows, err := s.Store.db.Query(ctx, "SELECT value FROM agent_options WHERE name='skillExtraction'")
	if err != nil {
		return opt, false, err
	}
	if len(rows.Values) == 0 {
		return opt, false, nil
	}
	if err := json.Unmarshal([]byte(readString(rows.Values[0][0])), &opt); err != nil {
		return opt, false, err
	}
	return opt, true, nil
}
func (s *Service) SetSkillExtraction(opt SkillExtraction) error {
	return s.setSkillExtraction(context.Background(), opt, nil)
}
func (s *Service) SetSyncedSkillExtraction(ctx context.Context, opt SkillExtraction) error {
	return s.setSkillExtraction(ctx, opt, "sync")
}
func (s *Service) setSkillExtraction(ctx context.Context, opt SkillExtraction, eventData any) error {
	if opt.MinToolCalls < 3 || opt.MinToolCalls > 15 {
		return fs.ErrInvalid
	}
	_, err := s.Store.db.Execute(ctx, "INSERT INTO agent_options(name,value) VALUES('skillExtraction',?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", jsonText(opt))
	if err == nil {
		s.Events.publish(Event{Type: "skills.updated", Data: eventData})
	}
	return err
}

// Called under the runner lock only after committing a completed turn.
func (t *turn) scheduleAfterTurn() {
	if t.thread.FreeChat && t.thread.Title == "" && t.user != nil && !t.titleEdited && strings.TrimSpace(t.user.Text) != "" {
		t.s.wg.Go(t.generateTitle)
	}

	opt := t.s.SkillExtraction()
	if !opt.Enabled {
		return
	}
	path := append(ContextBranchMessages(&t.thread), withoutMemoryTools(t.msg))
	count := 0
	for _, m := range path {
		for _, p := range m.Parts {
			if p.Type == PartToolCall {
				count++
			}
		}
	}
	if count < opt.MinToolCalls {
		return
	}
	ctx := t.s.background
	rows, err := t.s.Store.db.Query(ctx, `WITH RECURSIVE branch(id,parent_id) AS (
 SELECT id,parent_id FROM agent_messages WHERE id=? UNION ALL SELECT m.id,m.parent_id FROM agent_messages m JOIN branch b ON m.id=b.parent_id
 ) SELECT coalesce(max(calls),0) FROM agent_extractions JOIN branch ON message_id=branch.id`, t.msg.ID)
	if err != nil || len(rows.Values) == 0 {
		return
	}
	last := int(rows.Values[0][0].(int64))
	if count-last < max(opt.MinToolCalls, last) {
		return
	}
	if _, err = t.s.Store.db.Execute(ctx, "INSERT INTO agent_extractions(message_id,calls) VALUES(?,?)", t.msg.ID, count); err != nil {
		return
	}
	t.s.wg.Go(func() { t.extractSkill(ctx, path, count) })
}

func (t *turn) generateTitle() {
	ctx := t.s.background
	text, err := t.auxiliary(ctx, titleInstructions, "Generate a concise title for this conversation:\n\n"+shorten(t.user.Text, 2000)+"\n\n"+shorten(t.msg.Text, 1000))
	title := strings.Trim(text, " \n\t\"'“”「」")
	if err != nil || title == "" || strings.ContainsAny(title, "\n\r") || len([]rune(title)) > 80 {
		return
	}
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	// Compare-and-set protects both a later edit and a user saving exactly the
	// provisional title. Updating a title never changes the selected branch.
	rows, err := t.s.Store.db.Query(ctx, `UPDATE agent_threads SET title=?, `+bumpThread+`
 WHERE id=? AND title=? AND NOT EXISTS(SELECT 1 FROM agent_chat_state WHERE thread_id=? AND title_locked=1)
 RETURNING id`, stripImageURLs(title), time.Now().UnixMicro(), t.thread.ID, chatTitleFromMessage(t.user.Text), t.thread.ID)
	if err == nil && len(rows.Values) > 0 {
		t.s.Events.publish(Event{Type: "thread.updated", ThreadID: t.thread.ID, Data: title})
	}
}

func buildConversationSummary(messages []Message) string {
	const recentCount = 8
	splitAt := max(0, len(messages)-recentCount)
	earlier, recent := messages[:splitAt], messages[splitAt:]
	var sections, lines []string
	for _, m := range earlier {
		if m.Text != "" {
			lines = append(lines, m.Role+": "+shorten(m.Text, 300))
		}
		for _, p := range m.Parts {
			if p.Type == PartToolCall {
				lines = append(lines, "[Tool: "+p.ToolName+"]")
			}
		}
	}
	if len(lines) > 0 {
		sections = append(sections, fmt.Sprintf("## Earlier Context (%d messages, condensed)\n\n%s", len(earlier), shorten(strings.Join(lines, "\n"), 3000)))
	}
	lines = nil
	for _, m := range recent {
		if m.Text != "" {
			lines = append(lines, "**"+m.Role+":** "+shorten(m.Text, 3000))
		}
		for _, p := range m.Parts {
			if p.Type == PartToolCall {
				lines = append(lines, "**Tool:** "+p.ToolName)
			}
		}
	}
	sections = append(sections, fmt.Sprintf("## Recent Conversation (%d messages)\n\n%s", len(recent), strings.Join(lines, "\n\n")))
	return shorten(strings.Join(sections, "\n\n---\n\n"), 18000)
}

func (t *turn) extractSkill(ctx context.Context, path []Message, count int) {
	s := t.s
	var catalog []string
	for _, sk := range s.ListSkills() {
		catalog = append(catalog, sk.Name+": "+sk.Description)
	}
	summary := buildConversationSummary(path)
	analysis, err := t.auxiliary(ctx, strings.Replace(skillAnalysisPrompt, "{existingSkills}", strings.Join(catalog, "\n"), 1), fmt.Sprintf("Tool calls: %d\n\n%s", count, summary))
	raw, ok := braceSpan(analysis)
	var result struct {
		Worthy                                             bool
		SkillName, SkillDescription, ExistingSkillToUpdate string
	}
	if err != nil || !ok || json.Unmarshal([]byte(raw), &result) != nil || !result.Worthy {
		return
	}
	name := result.SkillName
	update := result.ExistingSkillToUpdate != "" && result.ExistingSkillToUpdate != "null"
	if update {
		name = result.ExistingSkillToUpdate
	}
	base, err := s.skillManager().GeneratedBase(name)
	if err != nil || update != (base != "") || name == "" {
		return
	}
	instructions := strings.NewReplacer("{skillName}", name, "{skillDescription}", result.SkillDescription).Replace(skillGenerationPrompt)
	if update {
		summary += "\n\nExisting SKILL.md to update:\n" + base
	}
	content, err := t.auxiliary(ctx, instructions, summary)
	content = strings.TrimSpace(fenceClose.ReplaceAllString(fenceOpen.ReplaceAllString(content, ""), ""))
	if err != nil || !skills.ValidateGenerated(name, content) {
		return
	}
	opt := s.SkillExtraction()
	if !opt.Enabled {
		return
	}
	suggestion := SkillSuggestion{Name: name, Description: result.SkillDescription, Content: content, Previous: base}
	if err = affected(s.Store.db.Execute(ctx, "UPDATE agent_extractions SET suggestion=? WHERE message_id=?", jsonText(suggestion), t.msg.ID)); err != nil {
		return
	}
	if opt.AutoSave && s.ResolveSkillSuggestion(t.msg.ID, true) == nil {
		return
	}
	s.Events.publish(Event{Type: "skill.suggestion", ThreadID: t.thread.ID, Data: t.msg.ID})
}
func (s *Service) SkillSuggestion(id string) *SkillSuggestion {
	rows, err := s.Store.db.Query(context.Background(), "SELECT suggestion FROM agent_extractions WHERE message_id=?", id)
	var suggestion SkillSuggestion
	if err != nil || len(rows.Values) == 0 || json.Unmarshal([]byte(readString(rows.Values[0][0])), &suggestion) != nil {
		return nil
	}
	return &suggestion
}
func (s *Service) ResolveSkillSuggestion(id string, save bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.SkillSuggestion(id)
	if p == nil {
		return fs.ErrNotExist
	}
	if save {
		if err := s.skillManager().SaveGenerated(p.Name, p.Content, p.Previous); err != nil {
			return err
		}
		s.Events.publish(Event{Type: "skills.updated"})
	}
	if err := affected(s.Store.db.Execute(context.Background(), "UPDATE agent_extractions SET suggestion='' WHERE message_id=?", id)); err != nil {
		return err
	}
	s.Events.publish(Event{Type: "skill.suggestion", Data: id})
	return nil
}

func braceSpan(text string) (string, bool) {
	i := strings.IndexByte(text, '{')
	if i < 0 {
		return "", false
	}
	j := strings.LastIndexByte(text, '}')
	if j < i {
		return "", false
	}
	return text[i : j+1], true
}

var (
	fenceOpen  = regexp.MustCompile("^```(?:markdown|md)?\n?")
	fenceClose = regexp.MustCompile("\n?```$")
)
