package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func displayProfileName(name string) string {
	if strings.EqualFold(name, keybind.IINADefault) {
		return i18n.T("settings.keybind.beeplayerDefault")
	}
	return name
}

// splitKeyChord splits an mpv key chord (such as "Meta+Shift+o", "Meta++", or "+")
// into its individual raw tokens while preserving literal "+" keys safely.
func splitKeyChord(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if raw == "+" {
		return []string{"+"}
	}
	trailingPlus := false
	if strings.HasSuffix(raw, "++") {
		raw = strings.TrimSuffix(raw, "+")
		trailingPlus = true
	}
	parts := strings.Split(raw, "+")
	tokens := make([]string, 0, len(parts)+1)
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			if trailingPlus && i == len(parts)-1 {
				tokens = append(tokens, "+")
			}
			continue
		}
		tokens = append(tokens, part)
	}
	return tokens
}

// formatKeycapTokens converts a raw mpv keybinding string (e.g. "Meta+Shift+o",
// "SPACE", "Meta++", "MBTN_LEFT_DBL") into clean individual keycap labels.
// When isDarwin is true, macOS modifier symbols (⌘, ⇧, ⌃, ⌥) are used.
func formatKeycapTokens(rawKey string, isDarwin bool) []string {
	parts := splitKeyChord(rawKey)
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, 0, len(parts))
	for i, tok := range parts {
		isLast := i == len(parts)-1
		if !isLast {
			if mod, ok := formatModifierToken(tok, isDarwin); ok {
				out = append(out, mod)
				continue
			}
		}
		out = append(out, formatKeyToken(tok, isDarwin))
	}
	return out
}

func formatModifierToken(tok string, isDarwin bool) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(tok)) {
	case "META", "SUPER", "CMD", "COMMAND", "WIN":
		if isDarwin {
			return "⌘", true
		}
		return "Meta", true
	case "SHIFT":
		if isDarwin {
			return "⇧", true
		}
		return "Shift", true
	case "CTRL", "CONTROL":
		if isDarwin {
			return "⌃", true
		}
		return "Ctrl", true
	case "ALT", "OPT", "OPTION":
		if isDarwin {
			return "⌥", true
		}
		return "Alt", true
	default:
		return "", false
	}
}

func formatKeyToken(tok string, isDarwin bool) string {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return ""
	}
	upper := strings.ToUpper(tok)
	if mod, ok := formatModifierToken(upper, isDarwin); ok {
		return mod
	}
	switch upper {
	case "SPACE":
		return "Space"
	case "LEFT", "ARROWLEFT":
		return "←"
	case "RIGHT", "ARROWRIGHT":
		return "→"
	case "UP", "ARROWUP":
		return "↑"
	case "DOWN", "ARROWDOWN":
		return "↓"
	case "ENTER", "RETURN", "KP_ENTER", "NUMENTER":
		return "↵"
	case "ESC", "ESCAPE":
		return "Esc"
	case "BS", "BACKSPACE":
		return "⌫"
	case "DEL", "DELETE":
		return "⌦"
	case "INS", "INSERT":
		return "Ins"
	case "TAB":
		return "⇥"
	case "PGUP", "PAGEUP":
		return "PgUp"
	case "PGDWN", "PAGEDOWN", "PGDOWN":
		return "PgDn"
	case "HOME":
		return "Home"
	case "END":
		return "End"
	case "PLUS":
		return "+"
	case "SHARP":
		return "#"
	case "MBTN_LEFT", "MOUSE_BTN0":
		return "Left Click"
	case "MBTN_LEFT_DBL", "MOUSE_BTN0_DBL":
		return "Double Click"
	case "MBTN_MID", "MOUSE_BTN1":
		return "Middle Click"
	case "MBTN_MID_DBL", "MOUSE_BTN1_DBL":
		return "Middle Double"
	case "MBTN_RIGHT", "MOUSE_BTN2":
		return "Right Click"
	case "MBTN_RIGHT_DBL", "MOUSE_BTN2_DBL":
		return "Right Double"
	case "WHEEL_UP", "MOUSE_BTN3", "AXIS_UP":
		return "Scroll ↑"
	case "WHEEL_DOWN", "MOUSE_BTN4", "AXIS_DOWN":
		return "Scroll ↓"
	case "WHEEL_LEFT", "MOUSE_BTN5", "AXIS_LEFT":
		return "Scroll ←"
	case "WHEEL_RIGHT", "MOUSE_BTN6", "AXIS_RIGHT":
		return "Scroll →"
	}
	// Function keys F1..F24
	if len(upper) >= 2 && len(upper) <= 3 && upper[0] == 'F' {
		if n, err := strconv.Atoi(upper[1:]); err == nil && n >= 1 && n <= 24 {
			return upper
		}
	}
	// Single ASCII letter -> uppercase
	if len(tok) == 1 && tok[0] <= unicode.MaxASCII && unicode.IsLetter(rune(tok[0])) {
		return upper
	}
	return tok
}

// keyBindingsListHeight computes a tall, balanced shortcut list height snapped to
// whole 36-DIP rows so the bottom row never clips mid-line, filling tall Settings
// windows while keeping the raw-command toggle reachable on compact 660-680 DIP windows.
func keyBindingsListHeight(winH float32) float32 {
	const (
		rowH          float32 = 36
		chromeReserve float32 = 458
		minRows               = 6  // 216 DIP
		maxRows               = 11 // 396 DIP
		defaultRows           = 10 // 360 DIP
	)
	if winH <= 0 {
		return float32(defaultRows) * rowH
	}
	rows := int((winH - chromeReserve) / rowH)
	if rows < minRows {
		rows = minRows
	}
	if rows > maxRows {
		rows = maxRows
	}
	return float32(rows) * rowH
}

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
	kb.statusMsg.Set(i18n.Tf("settings.keybind.statusCreated", map[string]any{"name": newName}))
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
	kb.statusMsg.Set(i18n.Tf("settings.keybind.statusImported", map[string]any{"name": name}))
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
	kb.statusMsg.Set(i18n.Tf("settings.keybind.statusExported", map[string]any{"path": path}))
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
	kb.statusMsg.Set(i18n.Tf("settings.keybind.statusDeleted", map[string]any{"name": name}))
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
	if err := kb.saveMappings(name, next); err != nil {
		return err
	}
	kb.selectedRow.Set(-1)
	return nil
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
	isDarwin := runtime.GOOS == "darwin"
	rows := make([]BindingRow, 0, len(list))
	for i, m := range list {
		translated := keybind.TranslateAction(m)
		if q != "" {
			formatted := strings.Join(formatKeycapTokens(m.RawKey, isDarwin), " ")
			hay := strings.ToLower(m.RawKey + " " + m.NormalizedKey + " " + formatted + " " + m.RawAction + " " + translated + " " + m.Comment)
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

func (w *SettingsWindow) buildKeyBindingsSections() []*Section {
	cfg := w.deps.Config
	return []*Section{
		{
			ID:    sectionID(PageKeyBindings, "System Media Keys"),
			Title: i18n.T("settings.keybind.sec.mediaKeys"),
			Items: []*Item{
				SwitchRow(cfg, config.KeyUseMediaKeys,
					i18n.T("settings.keybind.useMediaKeys"),
					i18n.T("settings.keybind.useMediaKeysDesc"),
					"media keys", "now playing", "keyboard",
				).WithIcon("keybind"),
			},
		},
		{
			ID:    sectionID(PageKeyBindings, "Configuration"),
			Title: i18n.T("settings.keybind.sec.config"),
			Items: []*Item{
				CustomRow(i18n.T("settings.keybind.profilesShortcuts"),
					i18n.T("settings.keybind.profilesShortcutsDesc"),
					func(rc *renderCtx) { w.renderKeyBindingsEditor(rc) },
					"keybindings", "shortcuts", "input.conf", "beeplayer default", "default", "mpv default", "vlc default", "movist default", "conflict",
				).WithIcon("shortcut").WithFullWidth(),
				SwitchRow(cfg, config.KeyDisplayKeyBindingRawValues,
					i18n.T("settings.keybind.rawValues"),
					i18n.T("settings.keybind.rawValuesDesc"),
					"raw", "mpv", "syntax", "translate",
				).WithIcon("file-code"),
			},
		},
	}
}

func keybindToolbarBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(28),
		s.MinHeight(28),
		s.Padding(0, 10),
		s.Radius(8),
		s.BorderWidth(1),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(sc.raisedBg),
				s.BorderColor(sc.raisedBorder),
				s.TextColor(sc.textPrimary),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: sc.shadow}),
				s.Hover(s.Background(sc.raisedHover)),
				s.Pressed(s.Background(sc.raisedPressed)),
			)
		}),
	)
}

func keybindToolbarDangerBtnStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		keybindToolbarBtnStyle(colors),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.TextColor(sc.danger),
				s.BorderColor(sc.danger.Alpha(0.35)),
				s.Hover(s.Background(sc.danger.Alpha(0.08)), s.BorderColor(sc.danger.Alpha(0.55))),
				s.Pressed(s.Background(sc.danger.Alpha(0.14))),
			)
		}),
	)
}

func renderKeycapChip(rc *renderCtx, token string) {
	ui.Box().
		Role(ui.RoleNone).
		Style(
			s.MinWidth(22),
			s.Height(22),
			s.Padding(0, 6),
			s.Radius(6),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				bevel := s.RGBA(0, 0, 0, 0.08)
				if sc.dark {
					bevel = s.RGBA(0, 0, 0, 0.45)
				}
				return s.Of(
					s.Background(sc.raisedBg),
					s.BorderColor(sc.raisedBorder),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 0.5, Color: bevel}),
				)
			}),
		).Children(func() {
		ui.Text(token).
			Role(ui.RoleNone).
			Style(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textPrimary)
				}),
			)
	})
}

func renderKeycapSequence(rc *renderCtx, rawKey string, isDarwin bool) {
	tokens := formatKeycapTokens(rawKey, isDarwin)
	if len(tokens) == 0 {
		return
	}
	ui.Row().
		Role(ui.RoleNone).
		Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).
		Children(func() {
			for _, tok := range tokens {
				renderKeycapChip(rc, tok)
			}
		})
}

func (w *SettingsWindow) renderKeybindFilterField(rc *renderCtx, kb *KeyBindingsState) {
	inp := ui.TextInput(kb.filterQuery).
		Search().
		Placeholder(i18n.T("settings.keybind.filterPlaceholder")).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			return true
		})
	inp.Label(i18n.T("settings.keybind.filterLabel"))

	inp.Style(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(32),
		s.MinHeight(32),
		s.Padding(5, 28, 5, 30),
		s.Radius(9),
		s.BorderWidth(1),
		s.FontSize(12.5),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			return s.Of(
				s.Background(sc.wellBg),
				s.BorderColor(sc.wellBorder),
				s.TextColor(sc.textPrimary),
				s.Hover(s.Background(sc.wellHoverBg), s.BorderColor(sc.wellHoverBorder)),
				s.Focused(s.Background(sc.wellFocusBg), s.BorderColor(sc.ring)),
			)
		}),
	)

	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(8),
				s.Width(18),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			kubaiLineIconView("search", 14, 1.65, kubaiSubtleIconColor)
		})

		ui.Show(func() bool { return kb.filterQuery.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(6),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label(i18n.T("settings.clearSearch")).
					OnClick(func() {
						kb.filterQuery.Set("")
						inp.Focus()
					}).
					Style(
						s.Width(18),
						s.Height(18),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							return s.Hover(s.Background(rc.sc().hoverBg))
						}),
					).Children(func() {
					kubaiLineIconView("circle-x", 13, 1.75, kubaiSubtleIconColor)
				})
			})
		})
	})
}

func (w *SettingsWindow) renderKeyBindingsEditor(rc *renderCtx) {
	kb := w.keybindState
	cfg := w.deps.Config
	dispatch := uiDispatcher()
	winSize := ui.Current().Size()
	isDarwin := runtime.GOOS == "darwin"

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

	isBuiltin := func() bool {
		return kb.IsBuiltin(kb.activeProfile.Get())
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Row 1: Calm horizontal profile bar (Left: selector + subtle preset pill; Right: compact actions)
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
			s.Wrap(true),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				profMinW := float32(180)
				if rc.isCompact() {
					profMinW = 140
				}
				ui.SelectNamed(kb.activeProfile, kb.profiles, displayProfileName).
					Label(i18n.T("settings.keybind.profileLabel")).
					Style(s.MinWidth(profMinW), kubaiSelectStyle(rc.sc))
				ui.Show(isBuiltin, func() {
					ui.Badge(i18n.T("common.default")).Style(kubaiBadgeStyle(rc.sc, ""))
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Button(i18n.T("common.duplicateEllipsis")).Style(keybindToolbarBtnStyle(rc.sc)).OnClick(func() {
					kb.dupName.Set(i18n.Tf("settings.keybind.copySuffix", map[string]any{"name": displayProfileName(kb.activeProfile.Peek())}))
					kb.dupOpen.Set(true)
				})
				ui.Button(i18n.T("common.import")).Style(keybindToolbarBtnStyle(rc.sc)).OnClick(func() {
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Parent:  w.Window(),
							Title:   i18n.T("settings.keybind.importTitle"),
							Filters: []mygo.FileFilter{{Name: "mpv input.conf", Extensions: []string{"conf"}}},
						})
						if err != nil || len(paths) == 0 {
							return
						}
						base := strings.TrimSuffix(filepath.Base(paths[0]), filepath.Ext(paths[0]))
						dispatch(func() { _ = kb.ImportProfile(base, paths[0]) })
					}()
				})
				ui.Button(i18n.T("common.export")).Style(keybindToolbarBtnStyle(rc.sc)).OnClick(func() {
					go func() {
						p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
							Parent:      w.Window(),
							DefaultPath: displayProfileName(kb.activeProfile.Peek()) + ".conf",
						})
						if err != nil || p == "" {
							return
						}
						dispatch(func() { _ = kb.ExportProfile(p) })
					}()
				})
				ui.Show(func() bool { return !isBuiltin() }, func() {
					ui.Button(i18n.T("common.delete")).Style(keybindToolbarDangerBtnStyle(rc.sc)).OnClick(func() {
						_ = kb.DeleteProfile(kb.activeProfile.Peek())
					})
				})
			})
		})

		// Conflict summary banner (amber warning, shown only when conflicts exist)
		ui.Show(func() bool { return len(kb.conflicts.Get()) > 0 }, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(9, 12),
				s.Radius(10),
				s.BorderWidth(1),
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.warning.Alpha(0.10)), s.BorderColor(sc.warning.Alpha(0.32)))
				}),
			).Children(func() {
				ui.Badge(i18n.T("settings.keybind.conflictsBadge")).Style(
					s.Height(20),
					s.Padding(0, 7),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.warning.Alpha(0.16)), s.TextColor(sc.warning))
					}),
				)
				ui.Text(func() string {
					confs := kb.conflicts.Get()
					keys := make([]string, 0, min(len(confs), 4))
					for _, c := range confs[:min(len(confs), 4)] {
						keys = append(keys, strings.Join(formatKeycapTokens(c.Key, isDarwin), ""))
					}
					return i18n.Tf("settings.keybind.conflictsSummary", map[string]any{
						"count": len(confs),
						"keys":  strings.Join(keys, ", "),
					})
				}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textPrimary)
				}))
			})
		})

		// Row 2: Recessed search field + live count pill + contextual custom-profile CRUD buttons
		filterRowStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(8)}
		if rc.isCompact() {
			filterRowStyle = append(filterRowStyle, s.Wrap(true))
		}
		ui.Row().Style(filterRowStyle...).Children(func() {
			w.renderKeybindFilterField(rc, kb)

			ui.Badge(func() string {
				return strconv.Itoa(len(rowsMemo.Get()))
			}).
				Label("Filtered Shortcuts Count").
				Style(kubaiBadgeStyle(rc.sc, ""), s.MinWidth(28), s.NoShrink(true))

			ui.Show(func() bool { return !isBuiltin() }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					ui.Button(i18n.T("settings.keybind.addBtn")).
						Style(keybindToolbarBtnStyle(rc.sc)).
						OnClick(func() {
							kb.openEditor(-1)
						})
					ui.Button(i18n.T("common.edit")).
						Style(keybindToolbarBtnStyle(rc.sc)).
						Disabled(func() bool { return kb.selectedRow.Get() < 0 }).
						OnClick(func() {
							kb.openEditor(kb.selectedRow.Peek())
						})
					ui.Button(i18n.T("common.remove")).
						Style(keybindToolbarDangerBtnStyle(rc.sc)).
						Disabled(func() bool { return kb.selectedRow.Get() < 0 }).
						OnClick(func() {
							_ = kb.RemoveBinding(kb.selectedRow.Peek())
						})
				})
			})
		})

		// Sleek 2-column Apple/Raycast shortcut list inside a calm recessed rounded container
		ui.Column().
			Role(ui.RoleNone).
			Label("Key Bindings Container").
			Style(
				s.Width(s.Fill),
				s.Radius(10),
				s.BorderWidth(1),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
			// Quiet 2-column header strip (Action on left, Key on right — zero empty Status column!)
			ui.Row().
				Role(ui.RoleNone).
				Label("Key Bindings Header").
				Style(
					s.Width(s.Fill),
					s.Height(28),
					s.Padding(0, 14),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.NoShrink(true),
					s.BorderWidth(0, 0, 1, 0),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.wellBg), s.BorderColor(sc.hairline))
					}),
				).Children(func() {
				ui.Text(i18n.T("settings.keybind.col.action")).
					Role(ui.RoleNone).
					Style(
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.LetterSpacing(0.3),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				ui.Text(i18n.T("settings.keybind.col.key")).
					Role(ui.RoleNone).
					Style(
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.LetterSpacing(0.3),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
			})

			// Virtualized 2-column list body (or calm empty filter state)
			ui.Box().Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					h := keyBindingsListHeight(winSize.Get().Height)
					return s.Of(s.Height(h), s.MinHeight(252), s.MaxHeight(420))
				}),
			).Children(func() {
				ui.Show(func() bool { return len(rowsMemo.Get()) == 0 }, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(8),
					).Children(func() {
						kubaiLineIconView("search", 18, 1.65, kubaiSubtleIconColor)
						ui.Text(i18n.T("win.initial.noMatches")).Style(
							s.FontSize(12.5),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					})
				})

				ui.Show(func() bool { return len(rowsMemo.Get()) > 0 }, func() {
					ui.List(rowsMemo, func(r BindingRow) int { return r.Index }, func(r BindingRow, lr ui.ListRow) {
						row := r
						ui.Row().
							Style(
								s.Width(s.Fill),
								s.Height(36),
								s.Padding(0, 14),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Gap(12),
								s.BorderWidth(0, 0, 1, 0),
								s.Cursor(s.CursorPointer),
								ui.Animate(settingsRowTransition),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									bg := s.Transparent
									if lr.Selected() {
										bg = sc.brand.Alpha(0.12)
									}
									return s.Of(
										s.Background(bg),
										s.BorderColor(sc.hairline),
										s.Hover(s.Background(sc.hoverBg)),
									)
								}),
							).Children(func() {
							// Left: Readable action name (or crisp monospace raw command) + inline conflict pill ONLY on conflicting rows
							ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Text(func() string {
									if rawModeSig.Get() {
										if row.Mapping.IsIINACommand {
											return "#@iina " + row.Mapping.RawAction
										}
										return row.Mapping.RawAction
									}
									return row.Translated
								}).Style(
									s.MinWidth(0),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr {
										sc := rc.sc()
										if rawModeSig.Get() {
											return s.Of(
												s.Font("monospace"),
												s.FontSize(12),
												s.FontWeight(s.Regular),
												s.TextColor(sc.textPrimary),
											)
										}
										return s.Of(
											s.FontSize(13),
											s.FontWeight(s.Regular),
											s.TextColor(sc.textPrimary),
										)
									}),
								)

								if row.Conflict {
									ui.Badge(i18n.T("settings.keybind.conflictBadge")).Style(
										s.Height(19),
										s.Padding(0, 6),
										s.Radius(999),
										s.BorderWidth(1),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.FontSize(10.5),
										s.FontWeight(s.Medium),
										s.NoShrink(true),
										s.Dynamic(func() s.Attr {
											sc := rc.sc()
											return s.Of(
												s.Background(sc.warning.Alpha(0.14)),
												s.BorderColor(sc.warning.Alpha(0.32)),
												s.TextColor(sc.warning),
											)
										}),
									)
								}
							})

							// Right: Optional raw key token when raw mode is ON + crisp tactile keycap sequence
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
								ui.Show(rawModeSig.Get, func() {
									ui.Box().
										Role(ui.RoleNone).
										Style(
											s.Height(20),
											s.Padding(0, 6),
											s.Radius(5),
											s.BorderWidth(1),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.NoShrink(true),
											s.Dynamic(func() s.Attr {
												sc := rc.sc()
												return s.Of(
													s.Background(sc.wellBg),
													s.BorderColor(sc.hairline),
												)
											}),
										).Children(func() {
										ui.Text(row.Mapping.RawKey).
											Role(ui.RoleNone).
											Style(
												s.Font("monospace"),
												s.FontSize(10.5),
												s.SingleLine(true),
												s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
											)
									})
								})

								renderKeycapSequence(rc, row.Mapping.RawKey, isDarwin)
							})
						})
					}).
						RowHeight(36).
						SelectionColor(s.Transparent).
						Select(kb.selectedRow).
						RowLabel(func(r BindingRow) string {
							return r.Translated + " " + strings.Join(formatKeycapTokens(r.Mapping.RawKey, isDarwin), " ")
						}).
						OnActivate(func(r BindingRow) {
							if !kb.IsBuiltin(kb.activeProfile.Peek()) {
								kb.openEditor(r.Index)
							}
						}).
						Label("Key Bindings Table").
						Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			})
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
	studio.Dialog(kb.dupOpen, func() studio.Colors { return toStudioColors(rc.sc()) }, func(panel ui.Element) {
		panel.Label(i18n.T("settings.keybind.dupTitle")).Style(
			s.Padding(20),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				if sz := winSize.Get(); sz.Width > 0 && sz.Width < settingsCompactBreakpoint {
					return s.Of(s.Width(s.Fill), s.MaxWidth(380))
				}
				return s.Width(380)
			}),
		)
		ui.Text(i18n.T("settings.keybind.dupTitle")).Style(s.FontSize(15), s.FontWeight(s.Semibold))
		ui.TextInput(kb.dupName).Placeholder(i18n.T("settings.keybind.dupPlaceholder")).Label(i18n.T("settings.keybind.dupPlaceholder")).Style(s.Width(s.Fill), kubaiInputStyle(rc.sc)).Focus()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(i18n.T("common.cancel")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { kb.dupOpen.Set(false) })
			ui.PrimaryButton(i18n.T("common.duplicate")).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				if err := kb.DuplicateProfile(kb.dupName.Peek()); err == nil {
					kb.dupOpen.Set(false)
				}
			})
		})
	})

	// Modal: Add / Edit keybinding with native ui.ShortcutRecorder + live keycap preview
	studio.Dialog(kb.editorOpen, func() studio.Colors { return toStudioColors(rc.sc()) }, func(panel ui.Element) {
		panel.Label(i18n.T("settings.keybind.editTitle")).Style(
			s.Padding(20),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				if sz := winSize.Get(); sz.Width > 0 && sz.Width < settingsCompactBreakpoint {
					return s.Of(s.Width(s.Fill), s.MaxWidth(430))
				}
				return s.Width(430)
			}),
		)
		title := i18n.T("settings.keybind.addTitle")
		if kb.editingIndex >= 0 {
			title = i18n.T("settings.keybind.editTitle")
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold))
			ui.Dynamic(func() {
				if key := strings.TrimSpace(kb.editorKeyText.Get()); key != "" {
					renderKeycapSequence(rc, key, isDarwin)
				}
			})
		})

		rec := ui.ShortcutRecorder(kb.editorShortcut).Label(i18n.T("settings.keybind.recordShortcut"))
		rec.OnChange(func() {
			acc := kb.editorShortcut.Peek().Accelerator()
			if acc != "" {
				kb.editorKeyText.Set(acceleratorToMPVKey(acc))
			}
		})

		ui.TextInput(kb.editorKeyText).Placeholder(i18n.T("settings.keybind.mpvKeyPlaceholder")).Label(i18n.T("settings.keybind.col.key")).Style(s.Width(s.Fill), kubaiInputStyle(rc.sc))
		ui.TextInput(kb.editorAction).Placeholder(i18n.T("settings.keybind.mpvCmdPlaceholder")).Label(i18n.T("settings.keybind.col.action")).Style(s.Width(s.Fill), kubaiInputStyle(rc.sc))
		ui.Checkbox(kb.editorIINA, i18n.T("settings.keybind.iinaCommand"))

		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(i18n.T("common.cancel")).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { kb.editorOpen.Set(false) })
			ui.PrimaryButton(i18n.T("settings.keybind.saveBinding")).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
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
