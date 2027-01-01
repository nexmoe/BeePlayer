package i18n

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"

	mygoi18n "github.com/egoist/mygo/i18n"
)

func loadLocaleJSON(t *testing.T, tag string) map[string]string {
	t.Helper()
	data, err := localeFiles.ReadFile("locales/" + tag + ".json")
	if err != nil {
		t.Fatalf("read locales/%s.json: %v", tag, err)
	}
	raw, err := catalogObject(data)
	if err != nil {
		t.Fatalf("parse locales/%s.json: %v", tag, err)
	}
	var got string
	if json.Unmarshal(raw["@@locale"], &got) != nil || got != tag {
		t.Fatalf("locales/%s.json @@locale = %q, want %q", tag, got, tag)
	}
	msgs := make(map[string]string, len(raw))
	for k, v := range raw {
		if strings.HasPrefix(k, "@") {
			continue
		}
		var str string
		if err := json.Unmarshal(v, &str); err != nil {
			t.Fatalf("locales/%s.json key %q has non-string value %s", tag, k, v)
		}
		if strings.TrimSpace(str) == "" {
			t.Errorf("locales/%s.json key %q is empty", tag, k)
		}
		msgs[k] = str
	}
	return msgs
}

func sortedArgs(m *mygoi18n.Message) []mygoi18n.Arg {
	args := slices.Clone(m.Args())
	sort.Slice(args, func(i, j int) bool {
		if args[i].Name != args[j].Name {
			return args[i].Name < args[j].Name
		}
		return args[i].Kind < args[j].Kind
	})
	return args
}

func TestCatalogValidityAndParity(t *testing.T) {
	if Catalog == nil {
		t.Fatal("Catalog is nil")
	}
	langs := Catalog.Languages()
	if len(langs) != len(SupportedLanguages) {
		t.Errorf("catalog languages %v, expected %v", langs, SupportedLanguages)
	}
	for _, want := range SupportedLanguages {
		if !slices.Contains(langs, want) {
			t.Errorf("Catalog.Languages() = %v, missing %q", langs, want)
		}
	}

	enMsgs := loadLocaleJSON(t, LangEnglish)
	enParsed := make(map[string]*mygoi18n.Message, len(enMsgs))
	for k, v := range enMsgs {
		if strings.HasPrefix(k, "mygo.") {
			t.Errorf("en.json should not contain library key %q", k)
		}
		msg, err := mygoi18n.ParseMessage(v)
		if err != nil {
			t.Errorf("en.json[%q]: invalid ICU MessageFormat: %v", k, err)
			continue
		}
		enParsed[k] = msg
	}

	for _, tag := range SupportedLanguages {
		if tag == LangEnglish {
			continue
		}
		msgs := loadLocaleJSON(t, tag)
		mygoCount := 0

		for k, v := range msgs {
			parsed, err := mygoi18n.ParseMessage(v)
			if err != nil {
				t.Errorf("%s.json[%q]: invalid ICU MessageFormat: %v", tag, k, err)
				continue
			}
			if strings.HasPrefix(k, "mygo.") {
				if tag != LangKorean {
					t.Errorf("%s.json contains unexpected library key %q", tag, k)
				}
				mygoCount++
				continue
			}
			enMsg, ok := enParsed[k]
			if !ok {
				t.Errorf("%s.json has extra key %q not present in en.json", tag, k)
				continue
			}
			wantArgs := sortedArgs(enMsg)
			gotArgs := sortedArgs(parsed)
			if !slices.Equal(wantArgs, gotArgs) {
				t.Errorf("%s.json[%q] placeholders = %+v, want %+v", tag, k, gotArgs, wantArgs)
			}
		}

		for k := range enMsgs {
			if _, ok := msgs[k]; !ok {
				t.Errorf("%s.json missing key %q from en.json", tag, k)
			}
		}

		if tag == LangKorean && mygoCount < 100 {
			t.Errorf("ko.json expected >= 100 mygo.* built-in override keys, got %d", mygoCount)
		}
	}
}

func TestLocaleHelpersAndFormatting(t *testing.T) {
	normCases := []struct {
		in   string
		want string
	}{
		{"", LangSystem},
		{"   ", LangSystem},
		{"system", LangSystem},
		{"AUTO", LangSystem},
		{"en", LangEnglish},
		{"en-US", LangEnglish},
		{"en_GB.UTF-8", LangEnglish},
		{"zh", LangChineseSimplified},
		{"zh-CN", LangChineseSimplified},
		{"zh_CN.UTF-8", LangChineseSimplified},
		{"zh-Hans", LangChineseSimplified},
		{"ja", LangJapanese},
		{"ja-JP", LangJapanese},
		{"ko", LangKorean},
		{"ko_KR.UTF-8", LangKorean},
		{"fr-FR", LangSystem},
	}
	for _, tc := range normCases {
		if got := NormalizeChoice(tc.in); got != tc.want {
			t.Errorf("NormalizeChoice(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := Match("ja-JP", "en-US"); got != LangJapanese {
		t.Errorf("Match(ja-JP, en-US) = %q, want %q", got, LangJapanese)
	}
	if got := Match("zh-CN"); got != LangChineseSimplified {
		t.Errorf("Match(zh-CN) = %q, want %q", got, LangChineseSimplified)
	}
	if got := Match("ko-KR"); got != LangKorean {
		t.Errorf("Match(ko-KR) = %q, want %q", got, LangKorean)
	}
	if got := Match("de-DE"); got != LangEnglish {
		t.Errorf("Match(de-DE) = %q, want fallback %q", got, LangEnglish)
	}

	if got := Autonym(LangEnglish); got != "English" {
		t.Errorf("Autonym(en) = %q", got)
	}
	if got := Autonym(LangChineseSimplified); got != "简体中文" {
		t.Errorf("Autonym(zh-Hans) = %q", got)
	}
	if got := Autonym(LangJapanese); got != "日本語" {
		t.Errorf("Autonym(ja) = %q", got)
	}
	if got := Autonym(LangKorean); got != "한국어" {
		t.Errorf("Autonym(ko) = %q", got)
	}

	// Verify explicit locale formatting & ICU pluralization across all 4 languages.
	if got := In(LangEnglish, "settings.matchingCount", map[string]any{"count": 1}); got != "1 matching setting" {
		t.Errorf("en singular matchingCount = %q", got)
	}
	if got := In(LangEnglish, "settings.matchingCount", map[string]any{"count": 3}); got != "3 matching settings" {
		t.Errorf("en plural matchingCount = %q", got)
	}
	if got := In(LangChineseSimplified, "settings.matchingCount", map[string]any{"count": 3}); !strings.Contains(got, "3") {
		t.Errorf("zh-Hans matchingCount = %q", got)
	}
	if got := In(LangJapanese, "settings.matchingCount", map[string]any{"count": 3}); !strings.Contains(got, "3") {
		t.Errorf("ja matchingCount = %q", got)
	}
	if got := In(LangKorean, "settings.matchingCount", map[string]any{"count": 3}); !strings.Contains(got, "3") {
		t.Errorf("ko matchingCount = %q", got)
	}

	// Verify Korean MyGo built-in catalog overrides are served from ko.json.
	if got := In(LangKorean, "mygo.undo"); got != "실행 취소" {
		t.Errorf("In(ko, mygo.undo) = %q, want 실행 취소", got)
	}
	if got := In(LangKorean, "mygo.search"); got != "검색" {
		t.Errorf("In(ko, mygo.search) = %q, want 검색", got)
	}
}
