package keybind

import "strings"

var commandPrefixes = map[string]bool{
	"no-osd": true, "osd-auto": true, "osd-bar": true, "osd-msg": true, "osd-msg-bar": true,
	"raw": true, "repeatable": true, "nonrepeatable": true, "expand-properties": true,
	"async": true, "sync": true,
}

// TranslateAction produces the English description used in a shortcut editor.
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
				descriptions = append(descriptions, translateCommand(command, m.IsIINACommand))
				command = nil
			}
			continue
		}
		command = append(command, token.text)
	}
	if len(command) != 0 {
		descriptions = append(descriptions, translateCommand(command, m.IsIINACommand))
	}
	return strings.Join(descriptions, "; ")
}

func translateCommand(args []string, iina bool) string {
	for len(args) > 0 && commandPrefixes[args[0]] {
		args = args[1:]
	}
	if len(args) == 0 {
		return ""
	}
	name := args[0]
	if iina {
		if label, ok := iinaLabels[name]; ok {
			return label
		}
		return strings.Join(args, " ")
	}

	if len(args) > 1 {
		property := labelFor(propertyLabels, args[1])
		value := ""
		if len(args) > 2 {
			value = args[2]
		}
		switch name {
		case "set":
			if len(args) > 2 {
				return "Set " + property + " to " + labelFor(map[string]string{"yes": "Yes", "no": "No"}, value)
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
				return "Multiply " + property + " by " + value + "x"
			}
		case "cycle":
			if value == "down" {
				return "Cycle " + property + " Downwards"
			}
			return "Cycle " + property
		case "cycle-values":
			if len(args) > 2 {
				return "Cycle " + property + " in (" + strings.Join(args[2:], " ") + ")"
			}
		case "seek":
			return translateSeek(args[1], args[2:])
		case "sub-seek":
			switch args[1] {
			case "1":
				return "Seek to next subtitle"
			case "-1":
				return "Seek to previous subtitle"
			}
		}
	}
	label := labelFor(commandLabels, name)
	return strings.Join(append([]string{label}, args[1:]...), " ")
}

func labelFor(labels map[string]string, key string) string {
	if label, ok := labels[key]; ok {
		return label
	}
	return key
}

func translateSeek(value string, flags []string) string {
	direction, units, suffix := "forward", "s", ""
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
			suffix = " (exact)"
		case "keyframe", "keyframes":
			suffix = " (keyframe)"
		}
	}
	if direction == "backward" {
		value = strings.TrimPrefix(value, "-")
	}
	return "Seek " + direction + " " + value + units + suffix
}
