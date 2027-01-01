// Surface: L2 settings, composer attachments, and run shutdown.
package harness

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

func TestMobileProviderSelection(t *testing.T) {
	svc := openRunner(t, Config{DataDir: t.TempDir(), Host: acpcli.Host{GOOS: "android"}})
	ctx := t.Context()
	check(t, svc.SaveProvider(ctx, ProviderConfig{ID: "cli-codex", Kind: ProviderACPCLI, Enabled: true}, ""))
	check(t, svc.SaveProvider(ctx, ProviderConfig{
		ID: "api", PresetID: "openai", ModelID: "gpt-5", Enabled: true, SortOrder: 1,
	}, ""))

	p, err := svc.resolveProvider(ctx, SendRequest{}, Thread{})
	if err != nil || p.ID != "api" {
		t.Fatalf("default provider = %q, err = %v", p.ID, err)
	}
	if _, err := svc.resolveProvider(ctx, SendRequest{}, Thread{ModelRef: "cli-codex/default"}); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("saved local model error = %v", err)
	}
}

func TestProviderSettings(t *testing.T) {
	for _, preset := range BuiltinPresets() {
		t.Run("user tests and rotates "+preset.ID+" credentials", func(t *testing.T) {
			// Given a provider that only accepts the current key
			url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				header, prefix := "Authorization", "Bearer "
				switch preset.ID {
				case "google":
					header, prefix = "x-goog-api-key", ""
				case "azure":
					header, prefix = "api-key", ""
				case "anthropic":
					header, prefix = "x-api-key", ""
				}
				if r.Header.Get(header) != prefix+fixtureSecret {
					http.Error(w, fixtureSecret, 401)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					switch {
					case strings.Contains(r.URL.Path, ":generateContent"):
						io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"Hi"}],"role":"model"},"finishReason":"STOP"}]}`)
					case strings.HasSuffix(r.URL.Path, "/messages"):
						io.WriteString(w, `{"id":"a","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
					case strings.HasSuffix(r.URL.Path, "/responses"):
						io.WriteString(w, `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[{"id":"msg_a","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hi","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
					case strings.HasSuffix(r.URL.Path, "/chat/completions"):
						io.WriteString(w, `{"id":"a","object":"chat.completion","model":"gpt-4o","created":1,"choices":[{"index":0,"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
					default:
						http.NotFound(w, r)
					}
					return
				}
				if r.URL.Path != "/models" {
					http.NotFound(w, r)
					return
				}
				if preset.ID == "google" {
					io.WriteString(w, `{"models":[{"name":"models/gemini-2.5-pro","displayName":"Pro"}]}`)
					return
				}
				io.WriteString(w, `{"data":[{"id":"gpt-5","display_name":"Pro"}]}`)
			})
			store := &MemorySecrets{}
			dir := t.TempDir()
			svc := openRunner(t, Config{DataDir: dir, Secrets: store})
			ctx := t.Context()
			preset.BaseURL = url
			preset.Enabled = true
			// When a user tests unsaved changes, saves them, and rotates the key
			check(t, svc.TestProvider(ctx, preset, fixtureSecret))
			check(t, svc.SaveProvider(ctx, preset, "wrong"))
			before, err := svc.ListProviders(ctx)
			check(t, err)
			if err = svc.TestProvider(ctx, preset, ""); err == nil || strings.Contains(err.Error(), fixtureSecret) {
				t.Fatal("unexpected test result")
			}
			check(t, svc.SaveProvider(ctx, preset, fixtureSecret))
			if _, err = store.Get(before[0].SecretRef); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("old key retained")
			}
			models, err := svc.FetchModels(ctx, preset.ID)
			check(t, err)
			if len(models) != 1 || models[0].Name != "Pro" || strings.HasPrefix(models[0].ID, "models/") {
				t.Fatal(models)
			}
			// Then settings contain only an opaque credential reference
			after, err := svc.ListProviders(ctx)
			check(t, err)
			if len(after) != 1 || after[0].SecretRef == "" || after[0].SecretRef == before[0].SecretRef {
				t.Fatal("invalid keychain reference")
			}
			check(t, svc.DeleteProvider(ctx, preset.ID))
			if _, err = store.Get(after[0].SecretRef); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("credential retained after deletion")
			}
			check(t, svc.Close())
			raw, err := os.ReadFile(filepath.Join(dir, "agent", "agent.sqlite"))
			check(t, err)
			if bytes.Contains(raw, []byte(fixtureSecret)) {
				t.Fatal("credential leaked to SQLite")
			}
		})
	}
}

func TestImageContext(t *testing.T) {
	t.Run("user reopens images on vision and text models", func(t *testing.T) {
		// Given a composer attachment that only belongs to one thread
		wire := make(chan string, 5)
		url := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			wire <- string(body)
			chatReply(w)
		})
		s := openRunner(t, Config{})
		ctx := t.Context()
		fixtureProvider(t, s, url, "openai-chat", "gpt-4o")
		th := freeChat(t, s.Store, "images")
		var buf bytes.Buffer
		check(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 5, 4))))
		img, err := s.SaveImageAttachment(ctx, th.ID, "picture.png", buf.Bytes())
		check(t, err)
		if img.Width != 5 || img.Height != 4 {
			t.Fatal(img)
		}
		other := freeChat(t, s.Store, "other")
		if _, err = s.Send(ctx, SendRequest{ThreadID: other.ID, ImageIDs: []string{img.ID}}); err == nil {
			t.Fatal("foreign attachment accepted")
		}
		// When the user changes model capabilities and later deletes a file
		for i, vision := range []bool{true, false, true} {
			if i == 2 {
				check(t, os.Remove(img.FilePath))
			}
			p, err := s.Store.GetProvider(ctx, "test")
			check(t, err)
			p.Caps.Vision = &vision
			check(t, s.SaveProvider(ctx, p, ""))
			req := SendRequest{ThreadID: th.ID, Text: "What is this?"}
			if i == 0 {
				req.ImageIDs = []string{img.ID}
			}
			result := sendTurn(t, s, req, nil)
			if result.Status != RunCompleted {
				t.Fatal(result)
			}
			body := <-wire
			// Then only a readable image on a vision model is uploaded
			if i == 0 && !strings.Contains(body, "data:image/png;base64,") || i != 0 && (!strings.Contains(body, "[Image attached: picture.png]") || strings.Contains(body, "base64,")) {
				t.Fatalf("incorrect image replay %.700s", body)
			}
		}
		check(t, s.DeleteThread(ctx, th.ID))
		if _, err = s.GetArtifact(ctx, img.ID); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("orphaned artifact")
		}
	})
}

func TestSettingsSkills(t *testing.T) {
	t.Run("user enables shared skills, overrides and resets a skill, and disables it", func(t *testing.T) {
		// Given a private and shared skill library
		s := openRunner(t, Config{})
		dir := t.TempDir()
		path := filepath.Join(dir, "SKILL.md")
		doc := "---\nname: lesson\ndescription: Lesson\n---\nHello {{uiLanguage}}"
		check(t, os.WriteFile(path, []byte(doc), 0600))
		// When a user imports instructions, edits them, and disables discovery
		name, err := s.ImportSkill(path)
		check(t, err)
		if name != "lesson" {
			t.Fatal(name)
		}
		check(t, s.SaveSkill(name, doc+"!"))
		text, err := s.ReadSkill(t.Context(), name, "", "English")
		check(t, err)
		if text != "Hello English!" {
			t.Fatal(text)
		}
		check(t, s.SetSkillPref(t.Context(), SkillPref{SkillName: name, Enabled: false}))
		if _, err = s.ReadSkill(t.Context(), name, "", "English"); err == nil {
			t.Fatal("disabled body exposed")
		}
		// Then the user can delete the personal copy and the catalog updates
		check(t, s.DeleteSkill(name))
		if len(s.ListSkills()) != 0 {
			t.Fatal(s.ListSkills())
		}
	})
}

func TestErrorCodes(t *testing.T) {
	for message, code := range map[string]string{"adapter unavailable": "cli_not_found", "MCP tool returned an error": "tool_error", "model not found": "model_not_found", "context window exceeded": "context_length", "too many tokens": "context_length", "rate limit": "rate_limit", "unauthorized": "auth_error"} {
		t.Run("user gets a stable error category for "+message, func(t *testing.T) {
			// Given a provider diagnostic, when displayed, then it has a machine-readable category.
			if got := ErrorCode(errors.New(message)); got != code {
				t.Fatal(got)
			}
		})
	}
}
