package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
)

// BindingRow is one displayed row in the keybinding table.
type BindingRow struct {
	Index      int
	Mapping    keybind.KeyMapping
	Translated string
	Conflict   bool
}

// KeyBindingsState manages keybinding profiles, filtering, conflict detection, and CRUD.
type KeyBindingsState struct {
	w             *SettingsWindow
	profiles      *ui.Signal[[]string]
	activeProfile *ui.Signal[string]
	mappings      *ui.Signal[[]keybind.KeyMapping]
	conflicts     *ui.Signal[[]keybind.Conflict]
	filterQuery   *ui.Signal[string]
	selectedRow   *ui.Signal[int]
	statusMsg     *ui.Signal[string]
	errorMsg      *ui.Signal[string]

	// Editor modal state
	editorOpen     *ui.Signal[bool]
	editingIndex   int // -1 for adding a new mapping
	editorShortcut *ui.Signal[ui.KeyShortcut]
	editorKeyText  *ui.Signal[string]
	editorAction   *ui.Signal[string]
	editorIINA     *ui.Signal[bool]

	// Duplicate profile modal state
	dupOpen *ui.Signal[bool]
	dupName *ui.Signal[string]
}

func newKeyBindingsState(w *SettingsWindow) *KeyBindingsState {
	profile := w.deps.Config.String(config.KeyCurrentInputConfigName)
	if profile == "" {
		profile = keybind.IINADefault
	}
	st := &KeyBindingsState{
		w:              w,
		profiles:       ui.NewSignalFunc(keybind.PresetNames(), slices.Equal[[]string]),
		activeProfile:  ui.NewSignal(profile),
		mappings:       ui.NewSignalFunc([]keybind.KeyMapping{}, nil),
		conflicts:      ui.NewSignalFunc([]keybind.Conflict{}, nil),
		filterQuery:    ui.NewSignal(""),
		selectedRow:    ui.NewSignal(-1),
		statusMsg:      ui.NewSignal(""),
		errorMsg:       ui.NewSignal(""),
		editorOpen:     ui.NewSignal(false),
		editingIndex:   -1,
		editorShortcut: ui.NewSignal(ui.KeyShortcut{}),
		editorKeyText:  ui.NewSignal(""),
		editorAction:   ui.NewSignal(""),
		editorIINA:     ui.NewSignal(false),
		dupOpen:        ui.NewSignal(false),
		dupName:        ui.NewSignal(""),
	}
	st.RefreshProfiles()
	st.LoadProfile(profile)
	return st
}

// IsBuiltin reports whether name is one of the 4 bundled read-only profiles.
func (kb *KeyBindingsState) IsBuiltin(name string) bool {
	return slices.ContainsFunc(keybind.PresetNames(), func(p string) bool {
		return strings.EqualFold(p, name)
	})
}

// Profiles returns the current list of built-in and custom profile names.
func (kb *KeyBindingsState) Profiles() []string {
	return slices.Clone(kb.profiles.Peek())
}

// ActiveProfile returns the currently active profile name.
func (kb *KeyBindingsState) ActiveProfile() string {
	return kb.activeProfile.Peek()
}

// Mappings returns the loaded mappings for the active profile.
func (kb *KeyBindingsState) Mappings() []keybind.KeyMapping {
	return slices.Clone(kb.mappings.Peek())
}

// Conflicts returns all detected conflicts in the active profile.
func (kb *KeyBindingsState) Conflicts() []keybind.Conflict {
	return slices.Clone(kb.conflicts.Peek())
}

// RefreshProfiles reloads profile names from keybind.Manager.
func (kb *KeyBindingsState) RefreshProfiles() {
	if kb.w.deps.Keybinds == nil {
		kb.profiles.Set(keybind.PresetNames())
		return
	}
	names, err := kb.w.deps.Keybinds.Names()
	if err != nil {
		kb.errorMsg.Set(err.Error())
		return
	}
	kb.profiles.Set(names)
}

// LoadProfile switches to and loads mappings for the named profile.
func (kb *KeyBindingsState) LoadProfile(name string) error {
	if name == "" {
		name = keybind.IINADefault
	}
	var (
		list []keybind.KeyMapping
		err  error
	)
	if kb.w.deps.Keybinds != nil {
		list, err = kb.w.deps.Keybinds.LoadForPlatform(name, runtime.GOOS)
	} else if preset, ok := keybind.BuiltinPreset(name); ok {
		list = preset
	} else {
		err = fmt.Errorf("unknown profile %q", name)
	}
	if err != nil {
		kb.errorMsg.Set(err.Error())
		return err
	}
	kb.activeProfile.Set(name)
	_ = kb.w.deps.Config.Set(config.KeyCurrentInputConfigName, name)
	kb.mappings.Set(list)
	kb.conflicts.Set(keybind.FindConflicts(list))
	kb.selectedRow.Set(-1)
	kb.errorMsg.Set("")
	if kb.w.deps.OnKeybindsChanged != nil {
		kb.w.deps.OnKeybindsChanged(name)
	}
	return nil
}

// DuplicateProfile copies the active profile into a new editable custom profile.
func (kb *KeyBindingsState) DuplicateProfile(newName string) error {
	newName = strings.TrimSpace(newName)
	if kb.w.deps.Keybinds == nil {
		return errors.New("keybind manager unavailable")
	}
	if newName == "" {
		return errors.New("profile name is required")
	}
	if err := kb.w.deps.Keybinds.Duplicate(kb.activeProfile.Peek(), newName); err != nil {
		kb.errorMsg.Set(err.Error())
		return err
	}
	kb.RefreshProfiles()
	kb.statusMsg.Set("Created profile " + newName)
	return kb.LoadProfile(newName)
}

// ImportProfile imports an input.conf file as a custom profile.
func (kb *KeyBindingsState) ImportProfile(name, path string) error {
	if kb.w.deps.Keybinds == nil {
		return errors.New("keybind manager unavailable")
	}
	if err := kb.w.deps.Keybinds.Import(name, path); err != nil {
		kb.errorMsg.Set(err.Error())
		return err
	}
	kb.RefreshProfiles()
	kb.statusMsg.Set("Imported profile " + name)
	return kb.LoadProfile(name)
}

// ExportProfile writes the active profile to path.
func (kb *KeyBindingsState) ExportProfile(path string) error {
	if kb.w.deps.Keybinds == nil {
		return errors.New("keybind manager unavailable")
	}
	if err := kb.w.deps.Keybinds.Export(kb.activeProfile.Peek(), path); err != nil {
		kb.errorMsg.Set(err.Error())
		return err
	}
	kb.statusMsg.Set("Exported to " + path)
	return nil
}

// DeleteProfile deletes a custom profile from KeybindsDir and switches back to IINA Default.
func (kb *KeyBindingsState) DeleteProfile(name string) error {
	if kb.IsBuiltin(name) {
		err := fmt.Errorf("built-in profile %q cannot be deleted", name)
		kb.errorMsg.Set(err.Error())
		return err
	}
	if kb.w.deps.KeybindsDir == "" {
		err := errors.New("keybindings directory is not configured")
		kb.errorMsg.Set(err.Error())
		return err
	}
	clean := filepath.Base(name)
	if clean != name || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	target := filepath.Join(kb.w.deps.KeybindsDir, name+".conf")
	if err := os.Remove(target); err != nil {
		kb.errorMsg.Set(err.Error())
		return err
	}
	kb.RefreshProfiles()
	kb.statusMsg.Set("Deleted profile " + name)
	return kb.LoadProfile(keybind.IINADefault)
}

// AddBinding appends a keybinding to a custom profile and persists it.
func (kb *KeyBindingsState) AddBinding(rawKey, rawAction string, isIINA bool) error {
	name := kb.activeProfile.Peek()
	if kb.IsBuiltin(name) {
		return fmt.Errorf("duplicate %q before editing bindings", name)
	}
	if kb.w.deps.Keybinds == nil {
		return errors.New("keybind manager unavailable")
	}
	rawKey = strings.TrimSpace(rawKey)
	rawAction = strings.TrimSpace(rawAction)
	if rawKey == "" || rawAction == "" {
		return errors.New("key and action are required")
	}
	next := slices.Clone(kb.mappings.Peek())
	next = append(next, keybind.KeyMapping{
		RawKey:        rawKey,
		NormalizedKey: keybind.NormalizeKey(rawKey),
		RawAction:     rawAction,
		Action:        strings.Fields(rawAction),
		IsIINACommand: isIINA,
	})
	return kb.saveMappings(name, next)
}

// UpdateBinding replaces a keybinding at idx in the active custom profile.
func (kb *KeyBindingsState) UpdateBinding(idx int, rawKey, rawAction string, isIINA bool) error {
	name := kb.activeProfile.Peek()
	if kb.IsBuiltin(name) {
		return fmt.Errorf("duplicate %q before editing bindings", name)
	}
	next := slices.Clone(kb.mappings.Peek())
	if idx < 0 || idx >= len(next) {
		return errors.New("binding index out of range")
	}
	rawKey = strings.TrimSpace(rawKey)
	rawAction = strings.TrimSpace(rawAction)
	if rawKey == "" || rawAction == "" {
		return errors.New("key and action are required")
	}
	next[idx].RawKey = rawKey
	next[idx].NormalizedKey = keybind.NormalizeKey(rawKey)
	next[idx].RawAction = rawAction
	next[idx].Action = strings.Fields(rawAction)
	next[idx].IsIINACommand = isIINA
	return kb.saveMappings(name, next)
}

// RemoveBinding removes a keybinding at idx from the active custom profile.
func (kb *KeyBindingsState) RemoveBinding(idx int) error {
	name := kb.activeProfile.Peek()
	if kb.IsBuiltin(name) {
		return fmt.Errorf("duplicate %q before editing bindings", name)
	}
	next := slices.Clone(kb.mappings.Peek())
	if idx < 0 || idx >= len(next) {
		return errors.New("binding index out of range")
	}
	next = append(next[:idx], next[idx+1:]...)
	return kb.saveMappings(name, next)
}

func (kb *KeyBindingsState) saveMappings(name string, next []keybind.KeyMapping) error {
	if kb.w.deps.Keybinds == nil {
		return errors.New("keybind manager unavailable")
	}
	if err := kb.w.deps.Keybinds.Save(name, next); err != nil {
		kb.errorMsg.Set(err.Error())
		return err
	}
	kb.mappings.Set(next)
	kb.conflicts.Set(keybind.FindConflicts(next))
	kb.errorMsg.Set("")
	if kb.w.deps.OnKeybindsChanged != nil {
		kb.w.deps.OnKeybindsChanged(name)
	}
	return nil
}

// FilteredRows returns keybinding rows filtered by query with conflict annotations.
func (kb *KeyBindingsState) FilteredRows(query string) []BindingRow {
	list := kb.mappings.Get()
	confs := kb.conflicts.Get()
	conflictIdx := make(map[int]bool)
	for _, c := range confs {
		for _, idx := range c.Indices {
			conflictIdx[idx] = true
		}
	}
	q := strings.ToLower(strings.TrimSpace(query))
	rows := make([]BindingRow, 0, len(list))
	for i, m := range list {
		translated := keybind.TranslateAction(m)
		if q != "" {
			hay := strings.ToLower(m.RawKey + " " + m.NormalizedKey + " " + m.RawAction + " " + translated + " " + m.Comment)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		rows = append(rows, BindingRow{
			Index:      i,
			Mapping:    m,
			Translated: translated,
			Conflict:   conflictIdx[i],
		})
	}
	return rows
}

func (kb *KeyBindingsState) openEditor(idx int) {
	kb.editingIndex = idx
	if idx >= 0 {
		list := kb.mappings.Peek()
		if idx < len(list) {
			m := list[idx]
			kb.editorKeyText.Set(m.RawKey)
			kb.editorAction.Set(m.RawAction)
			kb.editorIINA.Set(m.IsIINACommand)
			if sc, err := ui.ParseKeyShortcut(mpvKeyToAccelerator(m.RawKey)); err == nil {
				kb.editorShortcut.Set(sc)
			} else {
				kb.editorShortcut.Set(ui.KeyShortcut{})
			}
		}
	} else {
		kb.editorKeyText.Set("")
		kb.editorAction.Set("")
		kb.editorIINA.Set(false)
		kb.editorShortcut.Set(ui.KeyShortcut{})
	}
	kb.editorOpen.Set(true)
}

func mpvKeyToAccelerator(raw string) string {
	str := keybind.NormalizeKey(raw)
	str = strings.ReplaceAll(str, "Meta+", "Super+")
	return str
}

func acceleratorToMPVKey(acc string) string {
	if acc == "" {
		return ""
	}
	acc = strings.ReplaceAll(acc, "Super+", "Meta+")
	return keybind.NormalizeKey(acc)
}

func (w *SettingsWindow) buildPageKeyBindings() *Page {
	cfg := w.deps.Config
	return &Page{
		ID:              PageKeyBindings,
		Title:           "Key Bindings",
		Icon:            "keybind",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PageKeyBindings, "System Media Keys"),
				Title: "System Media Keys",
				Items: []*Item{
					SwitchRow(cfg, config.KeyUseMediaKeys,
						"Use system media keys",
						"Respond to hardware Play/Pause, Next, and Previous media keys.",
						"media keys", "now playing", "keyboard",
					).WithIcon("keybind"),
				},
			},
			{
				ID:    sectionID(PageKeyBindings, "Configuration"),
				Title: "Key Binding Configuration",
				Items: []*Item{
					CustomRow("Profiles & Shortcuts",
						"Select a preset or duplicate to customize keyboard shortcuts.",
						func(rc *renderCtx) { w.renderKeyBindingsEditor(rc) },
						"keybindings", "shortcuts", "input.conf", "iina default", "mpv default", "vlc default", "movist default", "conflict",
					).WithIcon("shortcut"),
					SwitchRow(cfg, config.KeyDisplayKeyBindingRawValues,
						"Display raw mpv values",
						"Show raw input.conf command syntax instead of human-readable descriptions.",
						"raw", "mpv", "syntax", "translate",
					).WithIcon("file-code"),
				},
			},
		},
	}
}

func (w *SettingsWindow) renderKeyBindingsEditor(rc *renderCtx) {
	kb := w.keybindState
	cfg := w.deps.Config
	dispatch := uiDispatcher()

	rawModeSig := bindPref(cfg, config.KeyDisplayKeyBindingRawValues,
		func() bool { return cfg.Bool(config.KeyDisplayKeyBindingRawValues) },
		func(v bool) { _ = cfg.Set(config.KeyDisplayKeyBindingRawValues, v) },
	)

	ui.Watch(kb.activeProfile.Get, func(cur, prev string) {
		if cur != "" && cur != prev {
			_ = kb.LoadProfile(cur)
		}
	})

	rowsMemo := ui.NewMemoFunc(func() []BindingRow {
		return kb.FilteredRows(kb.filterQuery.Get())
	}, nil)

	cols := []ui.TableColumn{
		{Title: "Key", Width: 156, MinWidth: 90},
		{Title: "Action", MinWidth: 220},
		{Title: "Status", Width: 96, Fixed: true},
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Profile selector + CRUD actions
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Select(kb.activeProfile, kb.profiles).
				Label("Key Binding Profile").
				Style(s.MinWidth(186), kubaiSelectStyle(rc.sc))
			ui.Button("Duplicate…").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				kb.dupName.Set(kb.activeProfile.Peek() + " Copy")
				kb.dupOpen.Set(true)
			})
			ui.Button("Import…").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Parent:  w.Window(),
						Title:   "Import Key Binding Configuration",
						Filters: []mygo.FileFilter{{Name: "mpv input.conf", Extensions: []string{"conf"}}},
					})
					if err != nil || len(paths) == 0 {
						return
					}
					base := strings.TrimSuffix(filepath.Base(paths[0]), filepath.Ext(paths[0]))
					dispatch(func() { _ = kb.ImportProfile(base, paths[0]) })
				}()
			})
			ui.Button("Export…").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				go func() {
					p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
						Parent:      w.Window(),
						DefaultPath: kb.activeProfile.Peek() + ".conf",
					})
					if err != nil || p == "" {
						return
					}
					dispatch(func() { _ = kb.ExportProfile(p) })
				}()
			})
			ui.Button("Delete").Style(kubaiDangerBtnStyle(rc.sc)).Disabled(func() bool {
				return kb.IsBuiltin(kb.activeProfile.Get())
			}).OnClick(func() {
				_ = kb.DeleteProfile(kb.activeProfile.Peek())
			})
		})

		// Conflict summary banner
		ui.Show(func() bool { return len(kb.conflicts.Get()) > 0 }, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(10, 12),
				s.Radius(10),
				s.BorderWidth(1),
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.danger.Alpha(0.10)), s.BorderColor(sc.danger.Alpha(0.32)))
				}),
			).Children(func() {
				ui.Badge("Conflicts").Style(kubaiBadgeStyle(rc.sc, "danger"))
				ui.Text(func() string {
					confs := kb.conflicts.Get()
					keys := make([]string, 0, min(len(confs), 4))
					for _, c := range confs[:min(len(confs), 4)] {
						keys = append(keys, c.Key)
					}
					return fmt.Sprintf("%d conflicting shortcut(s): %s", len(confs), strings.Join(keys, ", "))
				}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textPrimary)
				}))
			})
		})

		// Search + Add/Edit/Remove toolbar
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.SearchField(kb.filterQuery).
				Placeholder("Filter shortcuts or actions…").
				Label("Filter Key Bindings").
				Style(s.Grow(1), kubaiSearchStyle(rc.sc))
			ui.Button("+ Add").Style(kubaiSecondaryBtnStyle(rc.sc)).Disabled(func() bool {
				return kb.IsBuiltin(kb.activeProfile.Get())
			}).OnClick(func() {
				kb.openEditor(-1)
			})
			ui.Button("Edit").Style(kubaiSecondaryBtnStyle(rc.sc)).Disabled(func() bool {
				return kb.IsBuiltin(kb.activeProfile.Get()) || kb.selectedRow.Get() < 0
			}).OnClick(func() {
				kb.openEditor(kb.selectedRow.Peek())
			})
			ui.Button("Remove").Style(kubaiDangerBtnStyle(rc.sc)).Disabled(func() bool {
				return kb.IsBuiltin(kb.activeProfile.Get()) || kb.selectedRow.Get() < 0
			}).OnClick(func() {
				_ = kb.RemoveBinding(kb.selectedRow.Peek())
			})
		})

		// Bordered Kubai container around native virtualized ui.Table
		ui.Box().Style(
			s.Width(s.Fill),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
			}),
		).Children(func() {
			ui.Table(rowsMemo, func(r BindingRow) int { return r.Index }, cols, func(r BindingRow, col int) {
				switch col {
				case 0:
					ui.Badge(r.Mapping.RawKey).Style(
						s.Height(22),
						s.Padding(0, 7),
						s.Radius(6),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(
								s.Background(sc.raisedBg),
								s.BorderColor(sc.raisedBorder),
								s.TextColor(sc.textPrimary),
							)
						}),
					)
				case 1:
					ui.Text(func() string {
						if rawModeSig.Get() {
							if r.Mapping.IsIINACommand {
								return "#@iina " + r.Mapping.RawAction
							}
							return r.Mapping.RawAction
						}
						return r.Translated
					}).Style(s.FontSize(12), s.SingleLine(true), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textPrimary)
					}))
				case 2:
					if r.Conflict {
						ui.Badge("Conflict").Style(kubaiBadgeStyle(rc.sc, "danger"))
					}
				}
			}).Select(kb.selectedRow).
				RowLabel(func(r BindingRow) string { return r.Mapping.RawKey + " " + r.Translated }).
				OnActivate(func(r BindingRow) {
					if !kb.IsBuiltin(kb.activeProfile.Peek()) {
						kb.openEditor(r.Index)
					}
				}).
				Label("Key Bindings Table").
				Style(s.Width(s.Fill), s.Height(248))
		})

		ui.Show(func() bool { return kb.statusMsg.Get() != "" }, func() {
			ui.Text(kb.statusMsg).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().positive)
			}))
		})
		ui.Show(func() bool { return kb.errorMsg.Get() != "" }, func() {
			ui.Text(kb.errorMsg).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().danger)
			}))
		})
	})

	// Modal: Duplicate profile
	ui.Dialog(kb.dupOpen, func(panel ui.Element) {
		panel.Label("Duplicate Key Binding Profile").Style(s.Width(380), s.Padding(20), s.Radius(14), s.Gap(12))
		ui.Text("Duplicate Key Binding Profile").Style(s.FontSize(15), s.FontWeight(s.Semibold))
		ui.TextInput(kb.dupName).Placeholder("New profile name").Label("New Profile Name").Style(s.Width(s.Fill), kubaiInputStyle(rc.sc)).Focus()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { kb.dupOpen.Set(false) })
			ui.PrimaryButton("Duplicate").Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				if err := kb.DuplicateProfile(kb.dupName.Peek()); err == nil {
					kb.dupOpen.Set(false)
				}
			})
		})
	})

	// Modal: Add / Edit keybinding with native ui.ShortcutRecorder
	ui.Dialog(kb.editorOpen, func(panel ui.Element) {
		panel.Label("Edit Key Binding").Style(s.Width(430), s.Padding(20), s.Radius(14), s.Gap(12))
		title := "Add Key Binding"
		if kb.editingIndex >= 0 {
			title = "Edit Key Binding"
		}
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold))

		rec := ui.ShortcutRecorder(kb.editorShortcut).Label("Record Shortcut")
		rec.OnChange(func() {
			acc := kb.editorShortcut.Peek().Accelerator()
			if acc != "" {
				kb.editorKeyText.Set(acceleratorToMPVKey(acc))
			}
		})

		ui.TextInput(kb.editorKeyText).Placeholder("mpv key (e.g. SPACE, Meta+f, Ctrl+LEFT)").Label("mpv Key").Style(s.Width(s.Fill), kubaiInputStyle(rc.sc))
		ui.TextInput(kb.editorAction).Placeholder("mpv command (e.g. cycle pause, seek 5)").Label("mpv Command").Style(s.Width(s.Fill), kubaiInputStyle(rc.sc))
		ui.Checkbox(kb.editorIINA, "IINA / BeePlayer command (#@iina)")

		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { kb.editorOpen.Set(false) })
			ui.PrimaryButton("Save Binding").Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				var err error
				if kb.editingIndex >= 0 {
					err = kb.UpdateBinding(kb.editingIndex, kb.editorKeyText.Peek(), kb.editorAction.Peek(), kb.editorIINA.Peek())
				} else {
					err = kb.AddBinding(kb.editorKeyText.Peek(), kb.editorAction.Peek(), kb.editorIINA.Peek())
				}
				if err == nil {
					kb.editorOpen.Set(false)
				}
			})
		})
	})
}
