package keybind

import (
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
)

var commandPrefixes = map[string]bool{
	"no-osd": true, "osd-auto": true, "osd-bar": true, "osd-msg": true, "osd-msg-bar": true,
	"raw": true, "repeatable": true, "nonrepeatable": true, "expand-properties": true,
	"async": true, "sync": true,
}

// TranslateAction produces the localized description used in a shortcut editor.
func TranslateAction(m KeyMapping) string {
	var tokens []actionToken
	if m.RawAction != "" {
		tokens, _, _ = tokenizeAction(m.RawAction)
	} else {
		for _, arg := range m.Action {
			tokens = append(tokens, actionToken{text: arg, separator: arg == ";"})
		}
	}
	if len(tokens) > 0 && strings.HasPrefix(tokens[0].text, "{") && strings.HasSuffix(tokens[0].text, "}") {
		tokens = tokens[1:]
	}
	var descriptions, command []string
	for _, token := range tokens {
		if token.separator {
			if len(command) != 0 {
				descriptions = append(descriptions, translateCommand(command, m.IsAppCommand))
				command = nil
			}
			continue
		}
		command = append(command, token.text)
	}
	if len(command) != 0 {
		descriptions = append(descriptions, translateCommand(command, m.IsAppCommand))
	}
	return strings.Join(descriptions, "; ")
}

func translateCommand(args []string, appCommand bool) string {
	for len(args) > 0 && commandPrefixes[args[0]] {
		args = args[1:]
	}
	if len(args) == 0 {
		return ""
	}
	name := args[0]
	if appCommand {
		if key, ok := appCommandLabelKeys[name]; ok {
			return i18n.T(key)
		}
		return strings.Join(args, " ")
	}

	if len(args) > 1 {
		property := labelForKey(propertyLabelKeys, args[1])
		value := ""
		if len(args) > 2 {
			value = args[2]
		}
		switch name {
		case "set":
			if len(args) > 2 {
				val := value
				switch value {
				case "yes":
					val = i18n.T("common.yes")
				case "no":
					val = i18n.T("common.no")
				}
				return i18n.Tf("keybind.fmt.set", map[string]any{"property": property, "value": val})
			}
		case "add":
			if value == "" {
				value = "1"
			}
			if !strings.HasPrefix(value, "-") && !strings.HasPrefix(value, "+") {
				value = "+" + value
			}
			return property + " " + value
		case "multiply":
			if value != "" {
				return i18n.Tf("keybind.fmt.multiply", map[string]any{"property": property, "value": value})
			}
		case "cycle":
			if value == "down" {
				return i18n.Tf("keybind.fmt.cycleDown", map[string]any{"property": property})
			}
			return i18n.Tf("keybind.fmt.cycle", map[string]any{"property": property})
		case "cycle-values":
			if len(args) > 2 {
				return i18n.Tf("keybind.fmt.cycleValues", map[string]any{
					"property": property,
					"values":   strings.Join(args[2:], " "),
				})
			}
		case "seek":
			return translateSeek(args[1], args[2:])
		case "sub-seek":
			switch args[1] {
			case "1":
				return i18n.T("keybind.fmt.subSeekNext")
			case "-1":
				return i18n.T("keybind.fmt.subSeekPrev")
			}
		}
	}
	label := labelForKey(commandLabelKeys, name)
	return strings.Join(append([]string{label}, args[1:]...), " ")
}

func labelForKey(keys map[string]string, name string) string {
	if key, ok := keys[name]; ok {
		return i18n.T(key)
	}
	return name
}

func translateSeek(value string, flags []string) string {
	direction, units, suffixKey := "forward", "s", ""
	if strings.HasPrefix(value, "-") {
		direction = "backward"
	}
	for flag := range strings.SplitSeq(strings.Join(flags, "+"), "+") {
		switch flag {
		case "absolute":
			direction = "to"
		case "absolute-percent":
			direction, units = "to", "%"
		case "relative-percent":
			units = "%"
		case "exact":
			suffixKey = "keybind.fmt.seekExact"
		case "keyframe", "keyframes":
			suffixKey = "keybind.fmt.seekKeyframe"
		}
	}
	if direction == "backward" {
		value = strings.TrimPrefix(value, "-")
	}
	suffix := ""
	if suffixKey != "" {
		suffix = i18n.T(suffixKey)
	}
	fmtKey := "keybind.fmt.seekForward"
	switch direction {
	case "backward":
		fmtKey = "keybind.fmt.seekBackward"
	case "to":
		fmtKey = "keybind.fmt.seekTo"
	}
	return i18n.Tf(fmtKey, map[string]any{
		"value":  value,
		"units":  units,
		"suffix": suffix,
	})
}
