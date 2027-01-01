// Package cli formats BeePlayer's terminal messages without linking MyGo.
package cli

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/text/language"
)

//go:generate go run generate.go

// Preferences returns the shell's preferred languages, in priority order.
func Preferences() []string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(name); value != "" {
			if value == "C" || value == "POSIX" {
				return []string{"en"}
			}
			if preference := os.Getenv("LANGUAGE"); preference != "" {
				return append(strings.Split(preference, ":"), value)
			}
			return []string{value}
		}
	}
	return strings.Split(os.Getenv("LANGUAGE"), ":")
}

// TerminalLocale uses the same CLDR confidence threshold as the desktop.
// Match one preference at a time so a later exact tag cannot take priority.
func TerminalLocale() string {
	tags := []language.Tag{language.English, language.SimplifiedChinese, language.Japanese, language.Korean}
	matcher := language.NewMatcher(tags)
	for _, pref := range Preferences() {
		value, _, _ := strings.Cut(strings.TrimSpace(pref), "@")
		value, _, _ = strings.Cut(value, ".")
		tag, err := language.Parse(strings.ReplaceAll(value, "_", "-"))
		if err != nil || tag == language.Und {
			continue
		}
		if _, i, confidence := matcher.Match(tag); confidence >= language.High {
			return tags[i].String()
		}
	}
	return "en"
}

// In handles the simple named placeholders used by CLI messages. Replace
// in one pass so braces in filenames and arguments stay literal.
func In(locale, key string, args ...map[string]any) string {
	message := messages[locale][key]
	if message == "" {
		message = messages["en"][key]
	}
	if message == "" {
		return key
	}
	if len(args) == 0 {
		return message
	}
	var pairs []string
	for name, value := range args[0] {
		pairs = append(pairs, "{"+name+"}", fmt.Sprint(value))
	}
	return strings.NewReplacer(pairs...).Replace(message)
}
