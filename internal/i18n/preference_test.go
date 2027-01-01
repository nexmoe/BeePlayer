package i18n

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDisplayAndShellLanguages(t *testing.T) {
	t.Run("user changes the player language independently of the shell", func(t *testing.T) {
		// Given Korean terminal preferences and a settings search with two matches.
		t.Setenv("LC_ALL", "ko_KR.UTF-8")
		t.Setenv("LANGUAGE", "")
		view := ui.NewTester(func() {
			ui.Text(T("settings.ai.title"))
			ui.Text(Tf("settings.matchingCount", map[string]any{"count": 2}))
		}, 640, 300)
		defer view.Close()
		defer view.SetLocale("")
		for _, tc := range []struct{ locale, title, summary string }{
			{"ja", "AI アシスタント", "2 件の設定が一致"},
			{"zh-Hans", "AI 助手", "共 2 项匹配设置"},
			{"ko", "AI 어시스턴트", "일치하는 설정 2개"},
			{"en", "AI Assistant", "2 matching settings"},
		} {
			// When the user changes the app's display language.
			view.SetLocale(tc.locale)
			// Then both messages follow the app and the CLI still uses the shell.
			if Locale() != tc.locale || !view.HasExactText(tc.title) || !view.HasExactText(tc.summary) {
				t.Errorf("%s: active %s, texts %v", tc.locale, Locale(), view.Texts())
			}
			if got := TerminalLocale(); got != LangKorean {
				t.Errorf("terminal locale = %q, want ko", got)
			}
		}
	})
}
