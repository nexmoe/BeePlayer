// Adapted from Alma desktop-native/internal/app/settings_memory.go (memListCard,
// memItem and memSearchBlock). Copyright (c) 2025-2026 yetone, MIT.
package settings

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

type aiMemoryState struct {
	enabled, open *ui.Signal[bool]
	rows          *ui.Signal[[]harness.Memory]
	err           *ui.Signal[string]
}

func newAIMemoryState() aiMemoryState {
	return aiMemoryState{enabled: ui.NewSignal(false), open: ui.NewSignal(false), rows: ui.NewSignalFunc([]harness.Memory(nil), slices.Equal), err: ui.NewSignal("")}
}

func memoryLabel(key string) string { return i18n.T("settings.ai.memory." + key) }

var memoryCategories = []string{"viewing", "subtitle", "recommendation", "interaction", "personal", "other"}

func categoryLabel(category string) string {
	if slices.Contains(memoryCategories, category) {
		return memoryLabel(category)
	}
	return category
}

// Keep the preferences themselves out of the settings tree until requested.
func (as *AIPageState) refreshMemory() {
	m, svc := &as.memory, as.svc()
	if svc == nil {
		m.enabled.Set(false)
		m.open.Set(false)
		m.rows.Set(nil)
		m.err.Set("")
		return
	}
	ctx := context.Background()
	on, err := svc.MemoryEnabled(ctx)
	m.enabled.Set(on)
	if err == nil && m.open.Peek() {
		var rows []harness.Memory
		rows, err = svc.ListMemories(ctx)
		if err == nil {
			m.rows.Set(rows)
		}
	}
	if err != nil {
		m.err.Set(memoryLabel("error"))
	} else {
		m.err.Set("")
	}
}

func (as *AIPageState) renderMemory(rc *renderCtx) {
	m := &as.memory
	disabled := func() bool { return !as.agentReady.Get() }
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		label := memoryLabel("enabled")
		renderCompactInlineRowShell(rc, "", label, memoryLabel("about"), "", func() {
			settingsSwitch(rc, m.enabled, "").Label(label).Disabled(disabled).OnChange(func() {
				if svc := as.svc(); svc != nil {
					if err := svc.SetMemoryEnabled(context.Background(), m.enabled.Peek()); err != nil {
						m.enabled.Set(!m.enabled.Peek())
						m.err.Set(memoryLabel("error"))
						return
					}
					m.err.Set("")
				}
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(0, rc.cardPadX(), 12)).Children(func() {
			ui.Button(func() string {
				if m.open.Get() {
					return i18n.T("common.close")
				}
				return memoryLabel("manage")
			}).Style(kubaiSecondaryBtnStyle(rc.sc), s.AlignSelf(s.Start)).Disabled(disabled).OnClick(func() {
				m.open.Set(!m.open.Peek())
				if m.open.Peek() {
					as.refreshMemory()
				} else {
					m.rows.Set(nil)
					m.err.Set("")
				}
			})
			ui.Show(func() bool { return m.err.Get() != "" }, func() {
				ui.Text(m.err).Style(s.FontSize(12), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }))
			})
			ui.Show(m.open, func() { as.renderMemoryList(rc) })
		})
	})
}

const memoryPageSize = 10

func (as *AIPageState) renderMemoryList(rc *renderCtx) {
	m := &as.memory
	search, confirm := ui.NewSignal(""), ui.NewSignal("")
	limit := ui.NewSignal(memoryPageSize)
	editor := ui.NewSignal[*harness.Memory](nil)
	edit := func(row harness.Memory) {
		m.err.Set("")
		confirm.Set("")
		editor.Set(&row)
	}
	secondary := kubaiSecondaryBtnStyle(rc.sc)
	muted := s.Of(s.FontSize(12), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }))
	ui.Show(func() bool { return editor.Get() != nil }, func() {
		as.renderMemoryEditor(rc, *editor.Peek(), func(saved bool) {
			editor.Set(nil)
			m.err.Set("")
			if saved {
				search.Set("")
				limit.Set(memoryPageSize)
				as.refreshMemory()
			}
		})
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			ui.TextInput(search).Label(memoryLabel("search")).Placeholder(memoryLabel("search")).Style(s.MinWidth(125), s.Grow(1), kubaiInputStyle(rc.sc))
			ui.Show(func() bool { return search.Get() != "" }, func() {
				ui.Button(i18n.T("common.clear")).Style(secondary).OnClick(func() { search.Set("") })
			})
			ui.Button(memoryLabel("add")).Style(secondary).OnClick(func() { edit(harness.Memory{Category: "viewing"}) })
		})
		ui.Watch(search.Get, func(_, _ string) { limit.Set(memoryPageSize); confirm.Set("") })
		ui.Dynamic(func() {
			query := strings.ToLower(strings.TrimSpace(search.Get()))
			rows := m.rows.Get()
			shown := 0
			for _, row := range rows {
				if query != "" && !strings.Contains(strings.ToLower(strings.Join([]string{row.Key, row.Content, categoryLabel(row.Category)}, " ")), query) {
					continue
				}
				if shown == limit.Get() {
					ui.Button(memoryLabel("more")).Style(secondary, s.AlignSelf(s.Center)).OnClick(func() { limit.Set(limit.Peek() + memoryPageSize) })
					return
				}
				shown++
				ui.Column().Style(s.Width(s.Fill), s.Gap(5), s.Padding(9, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.Dynamic(func() s.Attr { return s.BorderColor(rc.sc().cardBorder) })).Children(func() {
					ui.Text(row.Content).Style(s.Width(s.Fill), s.FontSize(13), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }))
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text(categoryLabel(row.Category)+" · "+row.Key).Style(muted, s.Grow(1), s.MinWidth(88))
						ui.Show(func() bool { return confirm.Get() == row.ID }, func() {
							ui.Button(i18n.T("common.cancel")).Style(secondary).OnClick(func() { confirm.Set("") })
							ui.Button(memoryLabel("confirm")).Style(secondary, s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) })).OnClick(func() {
								if svc := as.svc(); svc != nil {
									if err := svc.DeleteMemory(context.Background(), row.ID); err != nil {
										m.err.Set(memoryLabel("error"))
										return
									}
									confirm.Set("")
									as.refreshMemory()
								}
							})
						}, func() {
							ui.Button(i18n.T("common.edit")).Style(secondary).OnClick(func() { edit(row) })
							ui.Button(i18n.T("common.delete")).Style(secondary).OnClick(func() { confirm.Set(row.ID) })
						})
					})
				})
			}
			if shown == 0 {
				label := "noMatch"
				if len(rows) == 0 {
					label = "empty"
				}
				ui.Text(memoryLabel(label)).Style(muted, s.Padding(4, 0))
			}
		})
	})
}

func (as *AIPageState) renderMemoryEditor(rc *renderCtx, row harness.Memory, done func(bool)) {
	categories := memoryCategories
	if !slices.Contains(categories, row.Category) {
		categories = append(slices.Clone(categories), row.Category)
	}
	category, key, content := ui.NewSignal(row.Category), ui.NewSignal(row.Key), ui.NewSignal(row.Content)
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		settingsSelectNamed(rc, category, categories, categoryLabel).Label(memoryLabel("category")).Style(s.AlignSelf(s.Start))
		renderFormInputRow(rc, memoryLabel("key"), memoryLabel("keyHint"), key, false)
		renderFormTextAreaRow(rc, memoryLabel("content"), memoryLabel("hint"), content)
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(i18n.T("common.cancel")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { done(false) })
			ui.PrimaryButton(i18n.T("common.save")).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				svc := as.svc()
				if svc == nil {
					return
				}
				row.Category, row.Key, row.Content = category.Peek(), key.Peek(), content.Peek()
				_, err := svc.SaveMemory(context.Background(), row)
				switch {
				case err == nil:
					done(true)
				case errors.Is(err, fs.ErrExist):
					as.memory.err.Set(memoryLabel("duplicate"))
				case errors.Is(err, fs.ErrInvalid):
					as.memory.err.Set(memoryLabel("invalid"))
				default:
					as.memory.err.Set(memoryLabel("error"))
				}
			})
		})
	})
}
