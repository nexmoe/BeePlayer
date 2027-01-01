// Package keybind reads and writes mpv input.conf with application command support.
package keybind

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

const AppCommandPrefix = "#@beeplayer"

type KeyMapping struct {
	RawKey        string
	NormalizedKey string
	RawAction     string
	Action        []string
	Comment       string
	IsAppCommand  bool
	// Section mirrors the optional leading {section}, also retained in Action.
	Section string
}

func ParseInputConf(text string) []KeyMapping {
	var mappings []KeyMapping
	for line := range strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		appCommand := false
		rest, marked := strings.CutPrefix(line, AppCommandPrefix)
		if !marked {
			rest, marked = strings.CutPrefix(line, compat.LegacyBindingPrefix)
		}
		if marked && len(rest) > 0 && isSpace(rest[0]) {
			line, appCommand = strings.TrimSpace(rest), true
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		index := strings.IndexAny(line, " \t")
		if index < 0 {
			continue
		}
		key, raw := line[:index], strings.TrimSpace(line[index:])
		tokens, end, section := tokenizeAction(raw)
		if len(tokens) == 0 || (section != "" && len(tokens) == 1) {
			continue
		}
		args := make([]string, 0, len(tokens))
		for _, token := range tokens {
			args = append(args, token.text)
		}
		comment := ""
		if end < len(raw) {
			comment = strings.TrimSpace(raw[end+1:])
		}
		mappings = append(mappings, KeyMapping{
			RawKey: key, NormalizedKey: NormalizeKey(key), RawAction: strings.TrimSpace(raw[:end]),
			Action: args, Comment: comment, IsAppCommand: appCommand, Section: section,
		})
	}
	return mappings
}

type actionToken struct {
	text      string
	separator bool
}

func isSpace(ch byte) bool { return ch == ' ' || ch == '\t' }

// tokenizeAction records separators independently from a quoted literal ";".
// RawAction remains the source for formatting, including original quoting.
func tokenizeAction(raw string) (tokens []actionToken, end int, section string) {
	if strings.HasPrefix(raw, "{") {
		if close := strings.IndexByte(raw, '}'); close > 1 {
			section = strings.TrimSpace(raw[1:close])
			if section != "" {
				tokens = append(tokens, actionToken{text: raw[:close+1]})
			}
		}
	}
	i := 0
	if len(tokens) > 0 {
		i = len(tokens[0].text)
	}
	for i < len(raw) {
		switch raw[i] {
		case ' ', '\t':
			i++
			continue
		case '#':
			return tokens, i, section
		case ';':
			tokens = append(tokens, actionToken{text: ";", separator: true})
			i++
			continue
		}
		var token strings.Builder
		var quote byte
		for i < len(raw) {
			ch := raw[i]
			if quote == 0 && (isSpace(ch) || ch == '#' || ch == ';') {
				break
			}
			if quote == 0 && ch == '`' && i+1 < len(raw) && raw[i+1] < 128 {
				end := strings.Index(raw[i+2:], string([]byte{raw[i+1], '`'}))
				if end >= 0 {
					token.WriteString(raw[i+2 : i+2+end])
					i += end + 4
					continue
				}
			}
			if quote == '"' && ch == '\\' {
				if r, _, rest, err := strconv.UnquoteChar(raw[i:], '"'); err == nil {
					token.WriteRune(r)
					i = len(raw) - len(rest)
					continue
				}
				if strings.HasPrefix(raw[i:], "\\/") {
					token.WriteByte('/')
					i += 2
					continue
				}
			}
			if ch == '\\' && quote != '\'' && i+1 < len(raw) &&
				(strings.ContainsRune("\\\"'#;", rune(raw[i+1])) || isSpace(raw[i+1])) {
				i++
				token.WriteByte(raw[i])
			} else if ch == quote && quote != 0 {
				quote = 0
			} else if quote == 0 && (ch == '"' || ch == '\'') {
				quote = ch
			} else {
				token.WriteByte(ch)
			}
			i++
		}
		tokens = append(tokens, actionToken{text: token.String()})
	}
	return tokens, len(raw), section
}

func FormatInputConf(mappings []KeyMapping) string {
	var b strings.Builder
	for _, m := range mappings {
		key := m.RawKey
		if key == "" {
			key = m.NormalizedKey
		}
		if key == "#" {
			key = "SHARP"
		}
		action := m.RawAction
		if action == "" {
			args := make([]string, 0, len(m.Action))
			for _, arg := range m.Action {
				if arg == "" || strings.ContainsAny(arg, " \t\r\n#\"'\\`") {
					encoded, _ := json.Marshal(arg)
					arg = string(encoded)
				}
				args = append(args, arg)
			}
			if m.Section != "" && (len(args) == 0 || !strings.HasPrefix(args[0], "{")) {
				args = append([]string{"{" + m.Section + "}"}, args...)
			}
			action = strings.Join(args, " ")
		}
		if key == "" || action == "" {
			continue
		}
		if m.IsAppCommand {
			b.WriteString(AppCommandPrefix + " ")
		}
		b.WriteString(key + " " + action)
		if m.Comment != "" {
			b.WriteString(" # " + m.Comment)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
