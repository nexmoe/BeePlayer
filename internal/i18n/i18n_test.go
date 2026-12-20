package i18n

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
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
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parse locales/%s.json: %v", tag, err)
	}
	if got, _ := raw["@@locale"].(string); got != tag {
		t.Fatalf("locales/%s.json @@locale = %q, want %q", tag, got, tag)
	}
	msgs := make(map[string]string, len(raw))
	for k, v := range raw {
		if strings.HasPrefix(k, "@") {
			continue
		}
		str, ok := v.(string)
		if !ok {
			t.Fatalf("locales/%s.json key %q has non-string value %T", tag, k, v)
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

	for _, tag := range []string{LangChineseSimplified, LangJapanese, LangKorean} {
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

func TestAllCodebaseI18nKeysExist(t *testing.T) {
	enMsgs := loadLocaleJSON(t, LangEnglish)
	repoRoot := filepath.Clean(filepath.Join("..", ".."))

	fset := token.NewFileSet()
	referenced := make(map[string]string) // key -> first file:line

	record := func(key string, pos token.Pos) {
		if _, ok := referenced[key]; !ok {
			p := fset.Position(pos)
			referenced[key] = filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line)
		}
	}

	for _, rootDir := range []string{filepath.Join(repoRoot, "internal"), filepath.Join(repoRoot, "cmd")} {
		err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.CallExpr:
					sel, ok := node.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					if !ok || pkg.Name != "i18n" {
						return true
					}
					var keyIdx int
					switch sel.Sel.Name {
					case "T", "Tf":
						keyIdx = 0
					case "In":
						keyIdx = 1
					default:
						return true
					}
					if keyIdx < len(node.Args) {
						if lit, ok := node.Args[keyIdx].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if unq, err := strconv.Unquote(lit.Value); err == nil {
								record(unq, lit.Pos())
							}
						}
					}
				case *ast.KeyValueExpr:
					if ident, ok := node.Key.(*ast.Ident); ok && (ident.Name == "i18nKey" || ident.Name == "labelKey") {
						if lit, ok := node.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if unq, err := strconv.Unquote(lit.Value); err == nil && unq != "" {
								record(unq, lit.Pos())
							}
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", rootDir, err)
		}
	}

	if len(referenced) < 100 {
		t.Fatalf("expected >= 100 referenced i18n keys across codebase, found only %d", len(referenced))
	}

	var missing []string
	for k, loc := range referenced {
		if _, ok := enMsgs[k]; !ok {
			missing = append(missing, k+" ("+loc+")")
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("found %d i18n keys referenced in code but missing from en.json:\n  %s",
			len(missing), strings.Join(missing, "\n  "))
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

func TestBrowserExtensionLocalesParity(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	extensions := []string{"chrome", "firefox", "safari"}
	webLocales := []string{"en", "zh_CN", "ja", "ko"}

	for _, ext := range extensions {
		extDir := filepath.Join(repoRoot, "browser", ext)

		// Validate manifest.json
		manifestBytes, err := os.ReadFile(filepath.Join(extDir, "manifest.json"))
		if err != nil {
			t.Fatalf("read browser/%s/manifest.json: %v", ext, err)
		}
		var manifest map[string]any
		if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
			t.Fatalf("parse browser/%s/manifest.json: %v", ext, err)
		}
		if def, _ := manifest["default_locale"].(string); def != "en" {
			t.Errorf("browser/%s/manifest.json default_locale = %q, want \"en\"", ext, def)
		}

		// Load and validate _locales/{en,zh_CN,ja,ko}/messages.json
		byLocale := make(map[string]map[string]struct{ Message string `json:"message"` }, len(webLocales))
		for _, loc := range webLocales {
			p := filepath.Join(extDir, "_locales", loc, "messages.json")
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			var msgs map[string]struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal(raw, &msgs); err != nil {
				t.Fatalf("parse %s: %v", p, err)
			}
			for k, v := range msgs {
				if strings.TrimSpace(v.Message) == "" {
					t.Errorf("%s key %q has empty message", p, k)
				}
			}
			byLocale[loc] = msgs
		}

		enMsgs := byLocale["en"]
		for _, loc := range webLocales[1:] {
			cur := byLocale[loc]
			for k := range enMsgs {
				if _, ok := cur[k]; !ok {
					t.Errorf("browser/%s/_locales/%s/messages.json missing key %q", ext, loc, k)
				}
			}
			for k := range cur {
				if _, ok := enMsgs[k]; !ok {
					t.Errorf("browser/%s/_locales/%s/messages.json has extra key %q", ext, loc, k)
				}
			}
		}
	}
}
