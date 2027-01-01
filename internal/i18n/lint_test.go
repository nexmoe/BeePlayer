package i18n

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	mygoi18n "github.com/egoist/mygo/i18n"
)

func TestTranslationLint(t *testing.T) {
	t.Run("user gets actionable errors for broken translations before shipping", func(t *testing.T) {
		// Given valid calls, a misspelled key, invalid substitutions and untranslated UI.
		src := `package view
import (
	tr "github.com/nexmoe/BeePlayer/internal/i18n"
	u "github.com/egoist/mygo/ui"
	terminal "github.com/nexmoe/BeePlayer/internal/i18n/cli"
)
func render() {
	tr.T("ok")
	tr.In(locale, "hello", map[string]any{"name": user})
	tr.Tf("hello", vars)
	tr.T("no" + "pe")
	tr.T("hello")
	tr.Tf("hello", map[string]any{"who": user})
	u.Text("Untranslated")
	u.Button("未翻訳")
	u.Text("LUT")
	u.Text(tr.T("ok")).Label("Stable Test ID")
	u.Text(func() string { return "Play " + movie })
	terminal.In(locale, "ok")
	localText("Save", "保存")
	// u.Button("Comment")
}`
		// When the developer checks the source against the English catalog.
		issues := lintGo(t, "internal/ui/view.go", src, map[string]string{"ok": "OK", "hello": "Hello {name}"})
		// Then diagnostics point to the broken calls and skip identifiers and code samples.
		expected := []string{
			`11: missing key "nope"`, `12: "hello" arguments`, `13: "hello" arguments`,
			"14: untranslated", "15: untranslated", "18: untranslated",
			"19: unavailable CLI key", "20: inline translations",
		}
		for _, want := range expected {
			if !strings.Contains(strings.Join(issues, "\n"), want) {
				t.Errorf("missing %s in %v", want, issues)
			}
		}
		if len(issues) != len(expected) {
			t.Errorf("unexpected issues: %v", issues)
		}
	})
}

func TestAllCodebaseI18nKeysExist(t *testing.T) {
	en := loadLocaleJSON(t, LangEnglish)
	for _, root := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join("..", "..", root), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			for _, issue := range lintGo(t, path, nil, en) {
				t.Errorf("%s:%s", path, issue)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func literal(x ast.Expr) (string, bool) {
	switch v := x.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			a, ok := literal(v.X)
			b, ok2 := literal(v.Y)
			return a + b, ok && ok2
		}
	case *ast.ParenExpr:
		return literal(v.X)
	}
	return "", false
}

// Only compare argument names when the whole map is known at the call site.
func argNames(args []ast.Expr) ([]string, bool) {
	if len(args) == 0 {
		return nil, true
	}
	if id, ok := args[0].(*ast.Ident); ok && id.Name == "nil" {
		return nil, true
	}
	m, ok := args[0].(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	var names []string
	for _, elem := range m.Elts {
		pair, ok := elem.(*ast.KeyValueExpr)
		if !ok {
			return nil, false
		}
		name, ok := literal(pair.Key)
		if !ok {
			return nil, false
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names, true
}

func lintGo(t *testing.T, path string, src any, en map[string]string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	const pkg = "github.com/nexmoe/BeePlayer/internal/i18n"
	const ui = "github.com/egoist/mygo/ui"
	rel := strings.TrimPrefix(filepath.ToSlash(path), "../../")
	hasUI := strings.HasPrefix(rel, "internal/ui/") || strings.HasPrefix(rel, "internal/app/")
	imports := map[string]string{}
	for _, spec := range file.Imports {
		p, _ := literal(spec.Path)
		name := filepath.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = p
	}
	var issues []string
	report := func(n ast.Node, format string, args ...any) {
		issues = append(issues, fmt.Sprintf("%d: %s", fset.Position(n.Pos()).Line, fmt.Sprintf(format, args...)))
	}
	check := func(keyExpr ast.Expr, prefix string, got []string, known bool) {
		key, ok := literal(keyExpr)
		if !ok {
			return
		}
		key = prefix + key
		value, ok := en[key]
		if !ok {
			report(keyExpr, "missing key %q", key)
			return
		}
		if !known {
			return
		}
		msg, err := mygoi18n.ParseMessage(value)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, a := range msg.Args() {
			want = append(want, a.Name)
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			report(keyExpr, "%q arguments %v, want %v", key, got, want)
		}
	}
	// UI text may be supplied directly or as a reactive getter.
	var visible func(ast.Expr)
	visible = func(expr ast.Expr) {
		switch x := expr.(type) {
		case *ast.FuncLit:
			ast.Inspect(x.Body, func(node ast.Node) bool {
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				if r, ok := node.(*ast.ReturnStmt); ok && len(r.Results) == 1 {
					visible(r.Results[0])
				}
				return true
			})
		case *ast.BinaryExpr:
			if x.Op == token.ADD {
				visible(x.X)
				visible(x.Y)
				return
			}
		case *ast.CallExpr:
			if f, ok := x.Fun.(*ast.SelectorExpr); ok && f.Sel.Name == "Sprintf" && len(x.Args) > 0 {
				if format, ok := literal(x.Args[0]); ok && needsTranslation(fmtVerb.ReplaceAllString(format, "")) {
					report(x, "untranslated UI format %q", format)
				}
			}
		}
		if label, ok := literal(expr); ok && needsTranslation(label) {
			report(expr, "untranslated UI text %q", label)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.BasicLit:
			// The native plugin manifests and store entries use the application catalog.
			if rel == "internal/plugin/builtin_source.go" || strings.HasPrefix(rel, "internal/sourceplugin/") {
				if value, ok := literal(v); ok {
					if key, ok := strings.CutPrefix(value, "$t:"); ok && key != "" && !strings.HasSuffix(key, ".") {
						if _, ok := en[key]; !ok {
							report(v, "missing key %q", key)
						}
					}
				}
			}
		case *ast.KeyValueExpr:
			if field, ok := v.Key.(*ast.Ident); ok {
				switch field.Name {
				case "i18nKey", "I18nKey", "labelKey", "LabelKey", "NameKey", "titleKey", "TitleKey", "SubtitleKey":
					if key, _ := literal(v.Value); key != "" {
						check(v.Value, "", nil, false)
					}
				case "Title", "Subtitle", "Description", "Placeholder", "Tooltip", "Message":
					if hasUI {
						visible(v.Value)
					}
				}
			}
		case *ast.CallExpr:
			if len(v.Args) == 0 {
				return true
			}
			first := v.Args[0]
			switch fn := v.Fun.(type) {
			case *ast.SelectorExpr:
				id, _ := fn.X.(*ast.Ident)
				p := ""
				if id != nil {
					p = imports[id.Name]
				}
				if p == pkg || p == pkg+"/cli" {
					idx := 0
					switch fn.Sel.Name {
					case "T", "Tf":
					case "In":
						idx = 1
					default:
						return true
					}
					if len(v.Args) > idx {
						if key, ok := literal(v.Args[idx]); p == pkg+"/cli" && ok && !strings.HasPrefix(key, "cli.") {
							report(v.Args[idx], "unavailable CLI key %q, use cli.*", key)
							return true
						}
						got, known := argNames(v.Args[idx+1:])
						check(v.Args[idx], "", got, known)
					}
				}
				if p == ui {
					switch fn.Sel.Name {
					case "Text", "Button", "Badge", "Heading":
						visible(first)
					}
				}
				if fn.Sel.Name == "Tooltip" || fn.Sel.Name == "Placeholder" {
					visible(first)
				}
			case *ast.Ident:
				// Inline English/Chinese switches silently bypass Japanese and Korean.
				if hasUI && len(v.Args) == 2 {
					isHan := func(r rune) bool { return unicode.Is(unicode.Han, r) }
					a, firstOK := literal(first)
					b, secondOK := literal(v.Args[1])
					if firstOK && secondOK && needsTranslation(a) && needsTranslation(b) &&
						(strings.ContainsFunc(a, isHan) != strings.ContainsFunc(b, isHan)) {
						report(v, "inline translations in %s, use a catalog key", fn.Name)
					}
				}
				switch fn.Name {
				case "revT", "reviewT":
					check(first, "", nil, true)
				case "pluginMessage":
					check(first, "settings.plugin.", nil, true)
				case "pluginValue":
					check(first, "settings.plugin.", []string{"value"}, true)
				case "pluginVersionText":
					check(first, "settings.plugin.", []string{"version"}, true)
				case "tr":
					if filepath.Base(path) == "plugin_collection_list.go" {
						got, known := argNames(v.Args[1:])
						check(first, "settings.collection.", got, known)
					}
				}
			}
		}
		return true
	})
	return issues
}

var fmtVerb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)

// Match words, not keycaps, units like +10s, or single-channel indicators.
var displayWord = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}]|[a-zA-Z]{2,}`)

func needsTranslation(s string) bool {
	s = strings.TrimSpace(s)
	switch s {
	case "BeePlayer", "STUDIO", "LUT", "NLE", "LUFS", "TC", "Rec.709", "Rec.709 2.4", "nits", "store.sqlite", "window.beeplayer.preferences":
		return false
	}
	if strings.HasPrefix(s, "{") && json.Valid([]byte(s)) || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, ".") {
		return false
	}
	return displayWord.MatchString(s)
}
