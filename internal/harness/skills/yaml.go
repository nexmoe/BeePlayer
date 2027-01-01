// Adapted from github.com/yetone/alma/server-go/internal/skills and skillspath.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package skills

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// parseMarkdown reads the string fields used by the skill catalog. It accepts
// the SKILL.md subset of YAML, including quoted and block scalars. Other
// metadata (e.g. nested maps and lists of tools) is left in the source file.
// No tag resolution, alias expansion or implicit type coercion is performed.
func parseMarkdown(raw string) (name, desc, body string, err error) {
	return parseSkill(raw, nil)
}

func parseSkill(raw string, manualOnly *bool) (name, desc, body string, err error) {
	text := strings.TrimPrefix(strings.ReplaceAll(raw, "\r\n", "\n"), "\ufeff")
	first, rest, ok := strings.Cut(text, "\n")
	if !ok || strings.TrimSpace(first) != "---" || !utf8.ValidString(text) {
		return "", "", "", errors.New("missing or invalid YAML frontmatter")
	}
	var lines []string
	for {
		line, tail, more := strings.Cut(rest, "\n")
		if strings.TrimRight(line, " \t") == "---" {
			body = strings.TrimSpace(tail)
			break
		}
		if !more {
			return "", "", "", errors.New("unterminated YAML frontmatter")
		}
		lines = append(lines, line)
		rest = tail
	}
	fields := map[string]string{}
	for i := 0; i < len(lines); {
		line := lines[i]
		i++
		if blank(line) {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(key, " ") || strings.TrimSpace(key) == "" || strings.ContainsAny(key, "\t[]{}") || (value != "" && value[0] != ' ' && value[0] != '\t') {
			return "", "", "", fmt.Errorf("invalid mapping on line %d", i+1)
		}
		key = strings.TrimSpace(key)
		if _, dup := fields[key]; dup {
			return "", "", "", fmt.Errorf("duplicate key %q", key)
		}
		start := i
		for i < len(lines) && (strings.HasPrefix(lines[i], " ") || blank(lines[i])) {
			i++
		}
		v, e := scalar(strings.TrimSpace(value), lines[start:i], key == "name" || key == "description")
		if e != nil {
			return "", "", "", fmt.Errorf("%s: %w", key, e)
		}
		fields[key] = strings.TrimSpace(v)
	}
	if manualOnly != nil {
		*manualOnly = strings.EqualFold(fields["disable-model-invocation"], "true")
	}
	name, desc = fields["name"], fields["description"]
	if !validName(name) || desc == "" {
		return "", "", "", errors.New("skill needs a valid name and description")
	}
	return name, desc, body, nil
}

func blank(s string) bool { s = strings.TrimSpace(s); return s == "" || strings.HasPrefix(s, "#") }

func scalar(value string, more []string, required bool) (string, error) {
	if !required && blank(value) {
		return "", nil
	}
	if !strings.HasPrefix(value, `"`) && !strings.HasPrefix(value, "'") {
		if blank(value) {
			value = ""
		} else {
			value, _, _ = strings.Cut(value, " #")
			value = strings.TrimSpace(value)
		}
	}
	switch value {
	case "|", "|-", "|+", ">", ">-", ">+":
		var out strings.Builder
		indent := -1
		for _, s := range more {
			if strings.TrimSpace(s) == "" {
				out.WriteByte('\n')
				continue
			}
			n := len(s) - len(strings.TrimLeft(s, " "))
			if indent < 0 {
				indent = n
			}
			if n < indent {
				return "", errors.New("inconsistent block indentation")
			}
			if out.Len() > 0 && out.String()[out.Len()-1] != '\n' {
				if value[0] == '>' {
					out.WriteByte(' ')
				} else {
					out.WriteByte('\n')
				}
			}
			out.WriteString(s[indent:])
		}
		return out.String(), nil
	}
	for _, s := range more {
		if !blank(s) {
			value += " " + strings.TrimSpace(s)
		}
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	bad := errors.New("invalid YAML scalar")
	switch value[0] {
	case '"', '\'':
		for i := 1; i < len(value); i++ {
			if value[0] == '"' && value[i] == '\\' {
				i++
				continue
			}
			if value[i] != value[0] {
				continue
			}
			if value[0] == '\'' && i+1 < len(value) && value[i+1] == '\'' {
				i++
				continue
			}
			if !blank(value[i+1:]) {
				return "", bad
			}
			if value[0] == '\'' {
				return strings.ReplaceAll(value[1:i], "''", "'"), nil
			}
			return strconv.Unquote(value[:i+1])
		}
		return "", bad
	case '[', '{':
		if required || value[0] == '[' && !strings.HasSuffix(value, "]") || value[0] == '{' && !strings.HasSuffix(value, "}") {
			return "", bad
		}
	case '&', '*', '!', '|', '>':
		return "", bad
	default:
		if strings.Contains(value, ": ") || strings.HasSuffix(value, ":") || strings.HasPrefix(value, "- ") {
			return "", bad
		}
	}
	return value, nil
}
