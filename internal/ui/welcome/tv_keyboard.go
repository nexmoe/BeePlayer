package welcome

import (
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/go-text/typesetting/segmenter"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// tvKeyboardEdit lives for one edit only. Keep the original form independent
// of the draft so cancelling never fires live search or credential validation.
type tvKeyboardEdit struct {
	media        tvMediaQuery
	scope        string
	resume       *tvSearchLocation
	source       ui.Element
	value        *ui.Signal[string]
	secret       bool
	submit       func()
	scroll       *ui.ScrollState
	handleAction func(gamepad.Event) gamepad.Action
}

func (w *WelcomeWindow) registerTVInput(scope, key string, inp *ui.TextInputElement, value *ui.Signal[string], secret bool, submit func()) {
	// Sources filters as the user types. Confirm after direct typing enters
	// the results. Confirm on an already committed draft edits it again.
	directQuery := false
	if scope == sourcesTVScope && key == "header:search" {
		inp.OnChange(func() { directQuery = strings.TrimSpace(value.Peek()) != "" })
	}
	w.registerFocusElement(scope, key, inp.Element, false, func() {
		if inp.Composing() {
			return
		}
		if directQuery {
			directQuery = false
			if strings.TrimSpace(value.Peek()) != "" {
				w.navigateTV(gamepad.ActionDown, false)
				return
			}
		}
		// Phones and Android TV already have a system input method.
		if !w.isBigScreenPeek() || platform.IsMobile() {
			inp.Focus()
			return
		}
		edit := &tvKeyboardEdit{source: inp.Element, value: value, secret: secret, submit: submit}
		if key == "header:search" || key == "episode-search" {
			edit.scope = scope
			if scope == homeTVScope || scope == "nav:"+NavAllMedia {
				edit.resume = w.tvSearchReturn
			}
		}
		w.tvKeyboard.Set(edit)
	})
}

func (w *WelcomeWindow) openTVTextKeyboard(source ui.Element, value *ui.Signal[string], submit func()) {
	if !source.Valid() || value == nil {
		return
	}
	if !w.isBigScreenPeek() || platform.IsMobile() {
		source.Focus()
		return
	}
	w.tvKeyboard.Set(&tvKeyboardEdit{source: source, value: value, submit: submit})
}

// OpenPlayerTextKeyboard presents the shared form keyboard over the embedded player.
func (w *WelcomeWindow) OpenPlayerTextKeyboard(source ui.Element, value *ui.Signal[string], submit func()) {
	w.openTVTextKeyboard(source, value, submit)
}

func (e *tvKeyboardEdit) handle(ev gamepad.Event) gamepad.Action {
	if e.handleAction == nil || ev.LongPress {
		return 0
	}
	return e.handleAction(ev)
}

func (e *tvKeyboardEdit) commit(value string) {
	if !e.source.Valid() {
		return
	}
	e.value.Set(value)
	if e.submit != nil {
		e.submit()
	}
}

// Both layouts navigate by physical column. A wide key remembers which
// column the user entered from when moving back up.
type tvKeyPosition struct{ row, col int }
type tvKeyMode struct{ symbols, upper bool }

const (
	tvPasteRow            = -1
	tvCompletionRow       = 7
	tvSearchPad           = 48
	tvSearchKeyboardWidth = 424
)

type tvKeyLayout struct {
	letters, symbols, extra [][]string
	bottom                  []string
	cols                    []int // Column boundaries of the wide keys in the last row.
}

var tvFormKeys = tvKeyLayout{
	letters: [][]string{
		{"q", "w", "e", "r", "t", "y", "u", "i", "o", "p"},
		{"a", "s", "d", "f", "g", "h", "j", "k", "l", "Delete"},
		{"Shift", "z", "x", "c", "v", "b", "n", "m", ".", "/"},
	},
	symbols: [][]string{
		{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0"},
		{"@", "#", "$", "%", "&", "-", "+", "(", ")", "Delete"},
		{"Shift", "/", ":", ";", "!", "?", "_", ".", ",", "="},
	},
	extra: [][]string{
		{"~", "^", "|", "[", "]", "{", "}", "*", "<", ">"},
		{"@", "#", "$", "%", "&", "-", "+", "(", ")", "Delete"},
		{"Shift", "\"", "'", "\\", "`", "!", "?", "_", "=", "*"},
	},
	bottom: []string{"123", "Clear", "Left", "Space", "Right", "Cancel", "Done"},
	cols:   []int{0, 1, 2, 3, 6, 7, 8, 10},
}

// Put episode numbers and years on the first page. Keep backspace and the
// bottom row in the same positions when switching to punctuation.
var tvSearchKeys = tvKeyLayout{
	letters: [][]string{
		{"a", "b", "c", "d", "e", "f"},
		{"g", "h", "i", "j", "k", "l"},
		{"m", "n", "o", "p", "q", "r"},
		{"s", "t", "u", "v", "w", "x"},
		{"y", "z", "1", "2", "3", "Delete"},
		{"4", "5", "6", "7", "8", "9"},
	},
	symbols: [][]string{
		{"-", ".", ",", ":", "/", "_"},
		{"!", "?", "'", "\"", "(", ")"},
		{"&", "+", "@", "#", "%", "="},
		{"[", "]", "~", "*", "Left", "Right"},
		{"$", ";", "1", "2", "3", "Delete"},
		{"4", "5", "6", "7", "8", "9"},
	},
	bottom: []string{"123", "0", "Space", "Clear", "Results"},
	cols:   []int{0, 1, 2, 4, 5, 6},
}

func (l *tvKeyLayout) index(p tvKeyPosition) int {
	if p.row == tvPasteRow || p.row == tvCompletionRow {
		return 0
	}
	if p.row == len(l.letters) {
		for i := range l.bottom {
			if p.col < l.cols[i+1] {
				return i
			}
		}
	}
	return p.col
}

func (l *tvKeyLayout) move(p tvKeyPosition, a gamepad.Action) tvKeyPosition {
	bottom := len(l.letters)
	if p.row == tvCompletionRow {
		if a == gamepad.ActionUp {
			p.row = bottom
		}
		return p
	}
	last := len(l.letters[0]) - 1
	switch a {
	case gamepad.ActionUp:
		p.row = max(p.row-1, tvPasteRow)
	case gamepad.ActionDown:
		p.row = min(p.row+1, bottom)
	case gamepad.ActionLeft:
		if p.row == bottom {
			p.col = max(0, l.cols[l.index(p)]-1)
		} else if p.row != tvPasteRow {
			p.col = max(0, p.col-1)
		}
	case gamepad.ActionRight:
		if p.row == bottom {
			p.col = min(last, l.cols[l.index(p)+1])
		} else if p.row != tvPasteRow {
			p.col = min(last, p.col+1)
		}
	}
	return p
}

func (l *tvKeyLayout) key(m tvKeyMode, row, index int) string {
	if row == tvCompletionRow {
		return "Complete"
	}
	if row == tvPasteRow {
		return "Paste"
	}
	if row == len(l.letters) {
		if index == 0 && m.symbols {
			return "ABC"
		}
		return l.bottom[index]
	}
	if m.symbols {
		if m.upper && l.extra != nil {
			return l.extra[row][index]
		}
		return l.symbols[row][index]
	}
	key := l.letters[row][index]
	if m.upper && len(key) == 1 {
		return strings.ToUpper(key)
	}
	return key
}

// Cursor positions in MyGo are rune offsets. Move by grapheme clusters so
// deleting one symbol doesn't leave an accent or half of an emoji behind.
func tvKeyboardBoundary(text string, pos int, right bool) int {
	var seg segmenter.Segmenter
	seg.Init([]rune(text))
	it := seg.GraphemeIterator()
	for it.Next() {
		g := it.Grapheme()
		end := g.Offset + len(g.Text)
		if right && end > pos {
			return end
		}
		if !right && end >= pos {
			return g.Offset
		}
	}
	return pos
}

func (w *WelcomeWindow) renderTVKeyboard(colors func() studio.Colors) {
	ui.DynamicOn(w.tvKeyboard.Get, func(edit *tvKeyboardEdit) {
		if edit == nil {
			return
		}
		if edit.scope == "" {
			ui.DialogFor(w.tvKeyboard, func(edit *tvKeyboardEdit, panel ui.Element) {
				panel.Label("TV Keyboard").Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Width(clampedModalWidth(940)), s.MaxWidth(940), s.Background(colors().CardBg), s.BorderColor(colors().CardBorder))
				}), s.Padding(26), s.Gap(12), s.Radius(24))
				w.renderTVKeys(edit, nil, colors)
			})
			return
		}
		ui.Overlay(func() {
			p := &tvSearchPane{
				edit: edit, active: ui.NewSignal("").OwnedWrite(), scroll: ui.NewScrollState(), restore: edit.resume,
				hasHits: ui.NewSignal(false).OwnedWrite(), completion: ui.NewSignal("").OwnedWrite(),
			}
			edit.scroll = p.scroll
			ui.Row().Modal().Label("TV Search").Style(
				s.Position(s.Absolute), s.Insets(0), s.Padding(tvSearchPad), s.Gap(36), s.Align(s.Start),
				ui.Animate(studio.BigScreenOverlayTransition),
				s.Enter(s.Opacity(0), s.Scale(0.98)),
				s.Exit(s.Opacity(0), s.Scale(0.98)),
				s.Dynamic(func() s.Attr { return s.Background(colors().Canvas) }),
			).Children(func() {
				ui.Column().Label("TV Keyboard").Style(s.Width(tvSearchKeyboardWidth), s.NoShrink(true), s.Gap(10)).Children(func() {
					ui.Row().Style(s.Height(52), s.Align(s.Center), s.Gap(14)).Children(func() {
						welcomeLineIcon("search", 28, 2, studio.PrimaryIconColor)
						ui.Text(i18n.T("tv.search")).Style(s.FontSize(32), s.FontWeight(s.Bold), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
					})
					w.renderTVKeys(edit, p, colors)
				})
				w.renderTVSearchResults(p, colors)
			})
		})
	})
}

func (w *WelcomeWindow) renderTVKeys(edit *tvKeyboardEdit, p *tvSearchPane, colors func() studio.Colors) {
	tk := studio.BigScreenLayoutTokens(0)
	layout := &tvFormKeys
	inputFont := tk.Type.SectionTitle
	gap, font, functionFont, keyHeight, pasteWidth := float32(10), tk.Type.SectionTitle, tk.Type.Control, float32(62), float32(128)
	if p != nil {
		layout = &tvSearchKeys
		inputFont = tk.Type.CardTitle
		gap, font, functionFont, keyHeight, pasteWidth = 8, 28, 20, 54, 94
	}
	start := tvSearchLocation{query: edit.value.Peek()}
	if edit.resume != nil {
		start = *edit.resume
	}
	draft := ui.NewSignal(start.query)
	position := ui.NewSignal(start.key).OwnedWrite()
	mode := ui.NewSignal(start.mode)
	if p != nil {
		p.draft, p.position, p.mode = draft, position, mode
	}
	ctx := ui.Current()
	var editor *ui.TextInputElement
	apply := func(key string) {
		if w.tvKeyboard.Peek() != edit || editor.Composing() {
			return
		}
		p.leave()
		start, end := editor.TextSelection()
		switch key {
		case "Cancel":
			w.tvKeyboard.Set(nil)
		case "Results":
			p.enter()
		case "Complete":
			if title := p.completion.Peek(); title != "" {
				editor.ReplaceText(0, utf8.RuneCountInString(draft.Peek()), title)
			}
		case "Done":
			w.tvKeyboard.Set(nil)
			edit.commit(draft.Peek())
		case "123", "ABC":
			mode.Set(tvKeyMode{symbols: key == "123"})
		case "Shift":
			m := mode.Peek()
			m.upper = !m.upper
			mode.Set(m)
		case "Left", "Right":
			pos := start
			if start == end {
				pos = tvKeyboardBoundary(draft.Peek(), start, key == "Right")
			} else if key == "Right" {
				pos = end
			}
			editor.SetTextSelection(pos, pos)
		case "Paste":
			// Read the clipboard only on the user's explicit paste action.
			if text := ctx.Clipboard().Text(); text != "" {
				editor.ReplaceText(start, end, text)
			}
		case "Clear":
			editor.ReplaceText(0, utf8.RuneCountInString(draft.Peek()), "")
		case "Delete":
			if start == end {
				start = tvKeyboardBoundary(draft.Peek(), start, false)
			}
			editor.ReplaceText(start, end, "")
		default:
			if key == "Space" {
				key = " "
			}
			editor.ReplaceText(start, end, key)
		}
	}
	edit.handleAction = func(ev gamepad.Event) gamepad.Action {
		if p != nil && p.active.Peek() != "" {
			return w.tvSearchAction(p, ev)
		}
		pos := position.Peek()
		switch ev.Action {
		case gamepad.ActionUp, gamepad.ActionDown, gamepad.ActionLeft, gamepad.ActionRight:
			next := layout.move(pos, ev.Action)
			if p != nil && ev.Action == gamepad.ActionDown && pos.row == len(layout.letters) && p.completion.Peek() != "" {
				next.row = tvCompletionRow
			}
			if next.row == pos.row && layout.index(next) == layout.index(pos) {
				if ev.Action == gamepad.ActionRight && !ev.Repeat && p.enter() {
					return ev.Action
				}
				return 0
			}
			position.Set(next)
		case gamepad.ActionConfirm:
			apply(layout.key(mode.Peek(), pos.row, layout.index(pos)))
		case gamepad.ActionBack:
			w.tvKeyboard.Set(nil)
		case gamepad.ActionNextTab:
			if !ev.Device.IsController() || !p.enter() {
				return 0
			}
		case gamepad.ActionSubtitle:
			apply("Delete")
		case gamepad.ActionAudio:
			apply("Space")
		default:
			return 0
		}
		return ev.Action
	}
	renderKey := func(row, i int) {
		name := func() string { return layout.key(mode.Get(), row, i) }
		selected := func() bool { pos := position.Get(); return !p.selected() && pos.row == row && layout.index(pos) == i }
		span := 1
		col := i
		if row == len(layout.letters) {
			col = layout.cols[i]
			span = layout.cols[i+1] - col
		}
		size := s.Of(s.Grow(float32(span)), s.Width(float32(span-1)*gap), s.Height(keyHeight))
		if row == tvPasteRow {
			size = s.Of(s.Width(pasteWidth), s.Height(tk.Chrome.SearchHeight))
		} else if row == tvCompletionRow {
			size = s.Of(s.Width(s.Fill), s.Height(52), s.Padding(0, 14), s.Gap(10), s.Direction(s.Horizontal))
		}
		btn := ui.ButtonBase().TabStop(false).Label(func() string { return "TV Key " + name() }).
			OnClick(func() {
				position.Set(tvKeyPosition{row, col})
				editor.Focus()
				apply(layout.key(mode.Peek(), row, i))
			}).Style(size, s.MinWidth(0), s.Radius(14),
			s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(tk.Focus.RingWidth), s.BorderColor(s.Transparent),
			ui.Animate(studio.BigScreenFocusTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if selected() {
					return studio.BigScreenFocusPillActiveAttrs(sc, tk)
				}
				bg, hover, _ := studio.PillSurfaceColors(sc)
				if name() == "Done" || name() == "Results" && p.hasHits.Get() {
					bg = sc.Brand.Alpha(0.28)
				}
				return s.Of(s.Background(bg), s.Hover(s.Background(hover)), s.TextColor(sc.TextPrimary))
			}))
		ui.Effect(func() {
			if selected() {
				editor.ActiveDescendant(btn)
			}
		})
		btn.Children(func() {
			if row == tvCompletionRow {
				welcomeLineIcon("search", 22, 2, studio.PrimaryIconColor)
				ui.Text(p.completion.Get).Role(ui.RoleNone).Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(tk.Type.Control))
				return
			}
			if p != nil && row == len(layout.letters) {
				switch layout.bottom[i] {
				case "Results":
					welcomeLineIcon("chevron-right", 30, 2, studio.PrimaryIconColor)
					return
				case "Clear":
					welcomeLineIcon("trash", 24, 2, studio.PrimaryIconColor)
					return
				}
			}
			ui.Text(func() string {
				if p != nil && name() == "123" {
					return "#+="
				}
				return tvKeyboardLabel(name(), mode.Get())
			}).Role(ui.RoleNone).Style(
				s.SingleLine(true), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
					switch name() {
					case "Left", "Right", "Delete", "Shift":
						return s.FontSize(24)
					}
					if len(name()) > 1 {
						return s.FontSize(functionFont)
					}
					return s.FontSize(font)
				}))
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		editor = ui.TextInput(draft).Password(edit.secret)
		editor.ObserveInput(func(ev ui.InputEvent) {
			switch ev.Kind {
			case ui.InputKeyDown, ui.InputText, ui.InputCompose:
				w.SetInputDevice(gamepad.DeviceKeyboard)
			}
		})
		if p != nil {
			p.editor = editor
			editor.Placeholder(func() string { return tvSearchPlaceholder(edit.scope) })
			editor.OnChange(func() { p.leave() })
		}
		editor.Label("TV Keyboard Input").AutoFocus().FocusRing(false).Style(
			s.Grow(1), s.MinWidth(0), s.Height(tk.Chrome.SearchHeight), s.FontSize(inputFont), s.Padding(0, 16), s.Radius(14), s.Dynamic(func() s.Attr { return s.Focused(s.BorderColor(colors().CardBorder)) }))
		// Retain the real text client for physical keyboards and IME. The
		// highlighted key is exposed as its active descendant.
		end := utf8.RuneCountInString(draft.Peek())
		editor.SetTextSelection(end, end)
		editor.OnSubmit(func() {
			if p != nil {
				p.enter()
				return
			}
			apply("Done")
		})
		editor.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			if p != nil {
				if p.active.Peek() != "" {
					// Printable keys (including Space) still edit the query.
					if a, ok := tvSearchNavigation[k.Key]; ok {
						return w.dispatchTVInput(gamepad.Event{Device: gamepad.DeviceKeyboard, Action: a, Pressed: true}, true)
					}
				}
				if k.Key == ui.KeyDown || k.Key == ui.KeyEnter {
					p.enter()
					return true
				}
			}
			if k.Key != ui.KeyEscape {
				return false
			}
			apply("Cancel")
			return true
		})
		renderKey(tvPasteRow, 0)
	})
	for row := range len(layout.letters) + 1 {
		ui.Row().Style(s.Width(s.Fill), s.Gap(gap)).Children(func() {
			count := len(layout.letters[0])
			if row == len(layout.letters) {
				count = len(layout.bottom)
			}
			for i := range count {
				renderKey(row, i)
			}
		})
	}
	if p != nil {
		ui.Show(func() bool { return p.completion.Get() != "" }, func() { renderKey(tvCompletionRow, 0) })
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(studio.TVPromptItemGap), s.Justify(s.Center), s.Padding(8, 0, 0, 0)).Children(func() {
		swapped := studio.TVButtonSwap(w.deps.Config)
		ui.Dynamic(func() {
			dev := w.inputDevice.Get()
			items := []studio.TVPrompt{
				{Action: gamepad.ActionConfirm, Label: i18n.T("tv.select")},
				{Action: gamepad.ActionBack, Label: i18n.T("common.cancel")},
			}
			if dev == gamepad.DeviceKeyboard {
				items[0].Label = i18n.T("tv.keyboard.done")
			}
			if p != nil && (dev == gamepad.DeviceKeyboard || layout.key(mode.Get(), position.Get().row, layout.index(position.Get())) == "Results") {
				items[0].Label = i18n.T("tv.search.browse")
			} else if position.Get().row == tvCompletionRow {
				items[0].Label = i18n.T("tv.search.complete")
			}
			if p.selected() {
				items[0].Label = i18n.T("tv.open")
				items[1].Label = i18n.T("tv.search.backToKeyboard")
			} else if dev.IsController() {
				items = append(items, studio.TVPrompt{Action: gamepad.ActionSubtitle, Label: i18n.T("tv.keyboard.delete")}, studio.TVPrompt{Action: gamepad.ActionAudio, Label: i18n.T("tv.keyboard.space")})
			}
			width := clampedModalWidth(940) - 60
			if p != nil {
				width = tvSearchKeyboardWidth
			}
			studio.RenderTVPromptsOn(colors().Dark, dev, swapped(), width, items...)
		})
	})
}

func tvKeyboardLabel(key string, m tvKeyMode) string {
	switch key {
	case "Paste":
		return i18n.T("tv.keyboard.paste")
	case "Shift":
		if m.symbols {
			if m.upper {
				return "123"
			}
			return "#+="
		}
		if m.upper {
			return "⇪"
		}
		return "⇧"
	case "Delete":
		return "⌫"
	case "Left":
		return "←"
	case "Right":
		return "→"
	case "Space":
		return i18n.T("tv.keyboard.space")
	case "Cancel":
		return i18n.T("common.cancel")
	case "Clear":
		return i18n.T("common.clear")
	case "Done":
		return i18n.T("tv.keyboard.done")
	}
	return key
}
