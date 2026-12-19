package keybind

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var modifierOrder = [...]string{"Ctrl", "Alt", "Shift", "Meta"}

var modifiers = map[string]string{
	"CTRL": "Ctrl", "CONTROL": "Ctrl", "ALT": "Alt", "OPTION": "Alt", "SHIFT": "Shift",
	"META": "Meta", "COMMAND": "Meta", "CMD": "Meta", "SUPER": "Meta", "WIN": "Meta",
}

var keyAliases = map[string]string{
	"ESCAPE": "ESC", "RETURN": "ENTER", "BACKSPACE": "BS", "DELETE": "DEL",
	"INSERT": "INS", "PAGEUP": "PGUP", "PAGEDOWN": "PGDWN", "PGDOWN": "PGDWN",
	"ARROWUP": "UP", "ARROWDOWN": "DOWN", "ARROWLEFT": "LEFT", "ARROWRIGHT": "RIGHT",
	"NUMENTER": "KP_ENTER", "MOUSE_BTN0": "MBTN_LEFT", "MOUSE_BTN1": "MBTN_MID",
	"MOUSE_BTN2": "MBTN_RIGHT", "MOUSE_BTN3": "WHEEL_UP", "MOUSE_BTN4": "WHEEL_DOWN",
	"MOUSE_BTN5": "WHEEL_LEFT", "MOUSE_BTN6": "WHEEL_RIGHT",
	"AXIS_UP": "WHEEL_UP", "AXIS_DOWN": "WHEEL_DOWN", "AXIS_LEFT": "WHEEL_LEFT", "AXIS_RIGHT": "WHEEL_RIGHT",
	"MOUSE_BTN0_DBL": "MBTN_LEFT_DBL", "MOUSE_BTN1_DBL": "MBTN_MID_DBL", "MOUSE_BTN2_DBL": "MBTN_RIGHT_DBL",
}

const unshifted = "`1234567890-=[]\\;',./"
const shifted = "~!@#$%^&*()_+{}|:\"<>?"

// NormalizeKey canonicalizes mpv modifier order, named keys, and key sequences.
func NormalizeKey(key string) string {
	return mapKeyStrokes(key, "", "")
}

// MapKeyPlatform maps the primary shortcut modifier between macOS and other
// platforms. Bindings authored for the current OS retain their modifiers.
func MapKeyPlatform(key, fromGOOS, toGOOS string) string {
	switch {
	case fromGOOS == "darwin" && toGOOS != "darwin":
		return mapKeyStrokes(key, "Meta", "Ctrl")
	case fromGOOS != "darwin" && toGOOS == "darwin":
		return mapKeyStrokes(key, "Ctrl", "Meta")
	default:
		return NormalizeKey(key)
	}
}

func mapKeyStrokes(key, from, to string) string {
	key = strings.TrimSpace(key)
	if strings.EqualFold(key, "default-bindings") {
		return "default-bindings"
	}
	var strokes []string
	for start, i := 0, 0; i < len(key); i++ {
		// A minus at the start of a stroke or immediately after a modifier
		// is itself the key. A subsequent minus separates two strokes.
		if key[i] == '-' && i > start && (key[i-1] != '+' || i-start == 1 || key[i-2] == '+') {
			strokes = append(strokes, normalizeStroke(key[start:i], from, to))
			start = i + 1
		} else if i == len(key)-1 {
			strokes = append(strokes, normalizeStroke(key[start:], from, to))
		}
	}
	return strings.Join(strokes, "-")
}

func normalizeStroke(stroke, from, to string) string {
	if stroke == "+" {
		return "PLUS"
	}
	if strings.HasSuffix(stroke, "++") {
		stroke = strings.TrimSuffix(stroke, "+") + "PLUS"
	}
	parts := strings.Split(stroke, "+")
	key := parts[len(parts)-1]
	flags := make(map[string]bool, 4)
	for _, raw := range parts[:len(parts)-1] {
		mod, ok := modifiers[strings.ToUpper(strings.TrimSpace(raw))]
		if !ok {
			// Preserve an unfamiliar spelling so normalization cannot create a
			// conflict with a different binding.
			return stroke
		}
		flags[mod] = true
	}
	if flags[from] && !flags[to] {
		delete(flags, from)
		flags[to] = true
	}
	if utf8.RuneCountInString(key) > 1 {
		key = strings.ToUpper(key)
		if alias, ok := keyAliases[key]; ok {
			key = alias
		}
	}
	if flags["Shift"] {
		r, size := utf8.DecodeRuneInString(key)
		switch {
		case size > 0 && size == len(key) && unicode.IsLetter(r):
			key = string(unicode.ToUpper(r))
			delete(flags, "Shift")
		case len(key) == 1 && strings.Contains(unshifted, key):
			key = shifted[strings.Index(unshifted, key):][:1]
			delete(flags, "Shift")
		case (len(key) == 1 && strings.Contains(shifted, key)) || key == "PLUS" || key == "SHARP":
			delete(flags, "Shift")
		}
	}
	switch key {
	case "#":
		key = "SHARP"
	case "+":
		key = "PLUS"
	}
	var normalized []string
	for _, mod := range modifierOrder {
		if flags[mod] {
			normalized = append(normalized, mod)
		}
	}
	return strings.Join(append(normalized, key), "+")
}
