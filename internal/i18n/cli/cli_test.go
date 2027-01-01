package cli_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/i18n/cli"
)

func TestTerminalMessages(t *testing.T) {
	t.Run("user sees the same help and errors in standalone and bundled commands", func(t *testing.T) {
		// Given the desktop catalogs, including placeholder-like input.
		args := map[string]any{"path": "/dir/{arg}", "arg": "a {path}", "command": "new"}
		for _, tag := range i18n.SupportedLanguages {
			data, err := os.ReadFile("../locales/" + tag + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var messages map[string]json.RawMessage
			if err := json.Unmarshal(data, &messages); err != nil {
				t.Fatal(err)
			}
			// When the CLI displays any translated message.
			for key := range messages {
				if !strings.HasPrefix(key, "cli.") {
					continue
				}
				got := cli.In(tag, key, args)
				// Then the text matches the desktop, including whitespace and substitutions.
				if want := i18n.In(tag, key, args); got != want {
					t.Errorf("%s/%s = %q, want %q (run go generate ./internal/i18n/cli)", tag, key, got, want)
				}
			}
		}
	})
	t.Run("user selects a terminal language with POSIX environment variables", func(t *testing.T) {
		// Given shell preferences in priority order.
		for _, tc := range []struct{ all, messages, lang, language string }{
			{"C", "", "ja", "ko"}, {"POSIX", "ja", "", "zh"},
			{"", "ja_JP.UTF-8", "ko", ""}, {"", "", "zh_CN.UTF-8", ""},
			{"", "", "zh_TW", ""}, {"", "", "fr_FR", "fr:ko-KR:en"},
			{"", "", "", "de:zh-Hans"}, {"", "", "", ""},
		} {
			t.Setenv("LC_ALL", tc.all)
			t.Setenv("LC_MESSAGES", tc.messages)
			t.Setenv("LANG", tc.lang)
			t.Setenv("LANGUAGE", tc.language)
			// When the command starts, then it follows the desktop language rules.
			if got, want := cli.TerminalLocale(), i18n.TerminalLocale(); got != want {
				t.Errorf("%+v: locale %q, want %q", tc, got, want)
			}
		}
	})
}
