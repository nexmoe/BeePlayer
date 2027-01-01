package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/harness/skills"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func newTestAgentService(t *testing.T, host acpcli.Host) (*agent.Service, *harness.MemorySecrets, string) {
	t.Helper()
	dir := t.TempDir()
	if host.LookPath == nil && host.ExecProbe == nil && host.Getenv == nil && host.GOOS == "" {
		home := host.Home
		if home == "" {
			home = t.TempDir()
		}
		host = acpcli.Host{
			GOOS:     "linux",
			Home:     home,
			Getenv:   func(string) string { return "" },
			Environ:  func() []string { return nil },
			LookPath: func(string, string) (string, error) { return "", os.ErrNotExist },
			ExecProbe: func(context.Context, string, []string, []string) ([]byte, error) {
				return nil, os.ErrNotExist
			},
		}
	}
	secrets := &harness.MemorySecrets{}
	svc, err := agent.NewService(agent.Config{
		DataDir: dir,
		Secrets: secrets,
		Host:    host,
	})
	if err != nil {
		t.Fatalf("agent.NewService: %v", err)
	}
	t.Cleanup(func() {
		if err := svc.Close(); err != nil {
			t.Errorf("svc.Close: %v", err)
		}
	})
	return svc, secrets, dir
}

func TestPageAIRegistrationSearchAndLazyInjection(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
		MCPHTTPConnection: func() (string, string) {
			return "http://127.0.0.1:32123/mcp", "Bearer test-token"
		},
	})

	// 1. PageAI is registered and searchable before Agent service is injected.
	pages := w.Pages()
	var aiIdx, pluginIdx int
	for i, p := range pages {
		switch p.ID {
		case PageAI:
			aiIdx = i
		case PagePlugin:
			pluginIdx = i
		}
	}
	if aiIdx == 0 || aiIdx+1 != pluginIdx {
		t.Fatalf("expected PageAI immediately before PagePlugin, got aiIdx=%d pluginIdx=%d", aiIdx, pluginIdx)
	}
	if pages[aiIdx].Group != i18n.T("settings.group.extensionsTools") {
		t.Fatalf("PageAI.Group = %q, want %q", pages[aiIdx].Group, i18n.T("settings.group.extensionsTools"))
	}

	for _, q := range []string{"MCP", "Codex", "Skills"} {
		results := w.Search(q)
		found := false
		for _, r := range results {
			if r.PageID == PageAI {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("Search(%q) did not match PageAI: %+v", q, results)
		}
	}

	// 2. Nil Agent service renders cleanly without panic.
	w.SelectPage(PageAI)
	tt := ui.NewTester(w.View(), 920, 680)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText(i18n.T("settings.ai.serviceUnavailable")) {
		t.Fatalf("expected placeholder text when Agent is nil")
	}
	if !platform.IsMobile() {
		title := i18n.T("settings.ai.mcp.localServer")
		configTitle := i18n.T("settings.ai.mcp.clientConfig")
		configDesc := i18n.T("settings.ai.mcp.clientConfigDesc")
		copyLabel := i18n.T("settings.ai.mcp.copyClientConfig")
		checkConfigRow := func(width float32) {
			t.Helper()
			texts := tt.Texts()
			for _, expected := range []string{configTitle, configDesc} {
				count := 0
				for _, text := range texts {
					if text == expected {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("at %.0fpx, expected one %q, got %d", width, expected, count)
				}
			}
			if box, ok := tt.Find(copyLabel); !ok || box.W <= 0 || box.X < 0 || box.X+box.W > width {
				t.Fatalf("at %.0fpx, copy button should fit in the settings pane: %+v", width, box)
			}
		}
		checkConfigRow(920)
		tt.Resize(390, 940)
		w.SelectPage(PageAI)
		tt.Frame()
		checkConfigRow(390)
		tt.Resize(920, 680)
		tt.Frame()
		if !cfg.Bool(config.KeyMCPServerEnabled) {
			t.Fatal("BeePlayer MCP should be enabled by default")
		}
		if err := tt.Click(copyLabel); err != nil {
			t.Fatal(err)
		}
		var client struct {
			MCPServers map[string]struct {
				Type    string
				URL     string
				Headers map[string]string
			}
		}
		if err := json.Unmarshal([]byte(tt.Clipboard()), &client); err != nil {
			t.Fatal(err)
		}
		entry := client.MCPServers["beeplayer"]
		if entry.Type != "http" || entry.URL != "http://127.0.0.1:32123/mcp" || entry.Headers["Authorization"] != "Bearer test-token" {
			t.Fatalf("unexpected client configuration: %+v", entry)
		}
		if err := tt.Click(title); err != nil || cfg.Bool(config.KeyMCPServerEnabled) {
			t.Fatalf("disable BeePlayer MCP from settings: %v", err)
		}
	}
	assertReactiveClean(t, tt)

	// 3. SetAgentService populates providers, MCP servers, and embedded skills.
	svc, _, _ := newTestAgentService(t, acpcli.Host{})
	ctx := context.Background()
	if err := svc.SaveProvider(ctx, harness.ProviderConfig{
		ID:       "openai-main",
		Kind:     harness.ProviderBYOK,
		PresetID: "openai",
		Name:     "OpenAI Main",
		BaseURL:  "https://api.openai.com/v1",
		ModelID:  "gpt-5",
		Enabled:  true,
	}, "sk-test-secret"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveMCPServer(ctx, harness.MCPServerConfig{
		ID:        "notes",
		Name:      "Notes MCP",
		Transport: "stdio",
		Config:    map[string]any{"command": "echo"},
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}

	w.SetAgentService(svc)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("OpenAI Main") {
		t.Fatalf("expected populated BYOK provider 'OpenAI Main' after SetAgentService")
	}
	if !tt.HasText("Notes MCP") {
		t.Fatalf("expected populated MCP server 'Notes MCP' after SetAgentService")
	}
	if !tt.HasText("overview") || !tt.HasText("translate") {
		t.Fatalf("expected embedded skills 'overview' and 'translate' after SetAgentService")
	}
	assertReactiveClean(t, tt)
}

func TestPageAIBYOKSecretsAndTestProvider(t *testing.T) {
	const testSecret = "sk-super-secret-value-987654"
	var sawAuth string
	var rejectNext bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" && r.URL.Path != "/responses" {
			http.NotFound(w, r)
			return
		}
		sawAuth = r.Header.Get("Authorization")
		if rejectNext || sawAuth != "Bearer "+testSecret {
			http.Error(w, "unauthorized: "+testSecret, http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/responses" && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[{"id":"msg_a","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hi","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5","display_name":"GPT-5"},{"id":"gpt-4o","display_name":"GPT-4o"}]}`)
	}))
	defer srv.Close()

	prefPath := filepath.Join(t.TempDir(), "preferences.json")
	cfg, err := config.OpenStore(prefPath)
	if err != nil {
		t.Fatal(err)
	}
	svc, secrets, dataDir := newTestAgentService(t, acpcli.Host{})

	w := New(SettingsDeps{
		Config: cfg,
		Agent:  svc,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	as := w.AI()

	as.OpenNewProviderForm()
	as.SelectPreset("openai")
	as.providerName.Set("Work OpenAI")
	as.providerBaseURL.Set(srv.URL)
	as.providerAPIKey.Set(testSecret)
	as.providerModelID.Set("gpt-5")

	// Test unsaved form first.
	if err := as.TestProviderForm(context.Background()); err != nil {
		t.Fatalf("TestProviderForm: %v", err)
	}
	if sawAuth != "Bearer "+testSecret {
		t.Fatalf("Authorization header = %q, want Bearer %s", sawAuth, testSecret)
	}
	if as.providerFormIsErr.Peek() || as.providerFormStatus.Peek() != i18n.T("settings.ai.providers.testOK") {
		t.Fatalf("unexpected form test status: err=%v status=%q", as.providerFormIsErr.Peek(), as.providerFormStatus.Peek())
	}

	// Save form and confirm secret lives ONLY in SecretStore (not SQLite or preferences.json).
	if err := as.SaveProviderForm(context.Background()); err != nil {
		t.Fatalf("SaveProviderForm: %v", err)
	}
	if as.providerAPIKey.Peek() != "" {
		t.Fatalf("expected plain API key signal cleared after save")
	}
	providers, err := svc.ListProviders(context.Background())
	if err != nil || len(providers) != 1 {
		t.Fatalf("ListProviders = %+v, err=%v", providers, err)
	}
	saved := providers[0]
	if saved.SecretRef == "" {
		t.Fatal("expected non-empty SecretRef on saved provider")
	}
	gotKey, err := secrets.Get(saved.SecretRef)
	if err != nil || string(gotKey) != testSecret {
		t.Fatalf("secrets.Get(%q) = %q, err=%v", saved.SecretRef, string(gotKey), err)
	}
	if prefBytes, err := os.ReadFile(prefPath); err == nil && bytes.Contains(prefBytes, []byte(testSecret)) {
		t.Fatal("API key leaked to preferences.json")
	}
	sqliteBytes, err := os.ReadFile(filepath.Join(dataDir, "agent", "agent.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sqliteBytes, []byte(testSecret)) {
		t.Fatal("API key leaked to agent.sqlite")
	}

	// Editing with blank API key preserves existing Keychain secret.
	as.OpenEditProviderForm(saved)
	as.providerName.Set("Work OpenAI Renamed")
	if err := as.SaveProviderForm(context.Background()); err != nil {
		t.Fatalf("SaveProviderForm edit: %v", err)
	}
	providers, _ = svc.ListProviders(context.Background())
	if providers[0].Name != "Work OpenAI Renamed" || providers[0].SecretRef != saved.SecretRef {
		t.Fatalf("edit did not preserve SecretRef: %+v", providers[0])
	}

	// FetchModels populates model chips and SetProviderModel updates ModelID.
	models, err := as.FetchProviderModels(context.Background(), saved.ID)
	if err != nil || len(models) != 2 {
		t.Fatalf("FetchProviderModels = %+v, err=%v", models, err)
	}
	if err := as.SetProviderModel(context.Background(), providers[0], "gpt-4o"); err != nil {
		t.Fatalf("SetProviderModel: %v", err)
	}
	providers, _ = svc.ListProviders(context.Background())
	if providers[0].ModelID != "gpt-4o" {
		t.Fatalf("ModelID = %q, want gpt-4o", providers[0].ModelID)
	}

	// TestSavedProvider failure updates feedback with redacted error.
	rejectNext = true
	if err := as.TestSavedProvider(context.Background(), providers[0]); err == nil {
		t.Fatal("expected TestSavedProvider error on 401")
	}
	fb := as.providerFeedback.Peek()[saved.ID]
	if !fb.isErr || fb.msg == "" || strings.Contains(fb.msg, testSecret) {
		t.Fatalf("unexpected provider feedback after 401: %+v", fb)
	}

	// DeleteProvider removes provider and Keychain secret.
	if err := as.DeleteProvider(context.Background(), saved.ID); err != nil {
		t.Fatalf("DeleteProvider: %v", err)
	}
	if _, err := secrets.Get(saved.SecretRef); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected secret deleted, got err=%v", err)
	}
}

func TestPageAIMCPImportExportRoundTrip(t *testing.T) {
	cfg, _ := config.OpenStore("")
	svc, _, _ := newTestAgentService(t, acpcli.Host{})
	w := New(SettingsDeps{
		Config: cfg,
		Agent:  svc,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	as := w.AI()

	inputJSON := []byte(`{
  "mcpServers": {
    "filesystem": {
      "type": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/tmp"],
      "approvalMode": "auto"
    },
    "docs": {
      "type": "http",
      "url": "https://mcp.example.com/mcp",
      "approvalMode": "ask"
    }
  }
}`)
	if err := as.ImportMCPJSON(context.Background(), inputJSON); err != nil {
		t.Fatalf("ImportMCPJSON: %v", err)
	}
	srvs := as.mcpServers.Peek()
	if len(srvs) != 2 {
		t.Fatalf("expected 2 MCP servers after import, got %d", len(srvs))
	}

	exported, err := as.ExportMCPJSON(context.Background())
	if err != nil {
		t.Fatalf("ExportMCPJSON: %v", err)
	}
	var parsed struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(exported, &parsed); err != nil {
		t.Fatalf("unmarshal exported mcp.json: %v", err)
	}
	if len(parsed.MCPServers) != 2 || parsed.MCPServers["filesystem"] == nil || parsed.MCPServers["docs"] == nil {
		t.Fatalf("unexpected exported mcpServers: %s", string(exported))
	}

	// Delete one server and confirm removal.
	if err := as.DeleteMCP(context.Background(), "docs"); err != nil {
		t.Fatalf("DeleteMCP: %v", err)
	}
	if len(as.mcpServers.Peek()) != 1 {
		t.Fatalf("expected 1 MCP server after delete, got %d", len(as.mcpServers.Peek()))
	}
}

func TestPageAISkillsManagement(t *testing.T) {
	sharedHome := t.TempDir()
	sharedSkillDir := filepath.Join(sharedHome, ".agents", "skills", "shared-notes")
	if err := os.MkdirAll(sharedSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedSkillDir, "SKILL.md"), []byte("---\nname: shared-notes\ndescription: Shared notes helper\n---\nHelp with notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, _ := config.OpenStore("")
	svc, _, _ := newTestAgentService(t, acpcli.Host{Home: sharedHome})
	w := New(SettingsDeps{
		Config: cfg,
		Agent:  svc,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	as := w.AI()

	// 1. Toggle SharedSkillsEnabled off -> on.
	if as.sharedSkills.Peek() {
		t.Fatal("expected SharedSkillsEnabled off by default")
	}
	if err := as.SetSharedSkills(true); err != nil {
		t.Fatalf("SetSharedSkills(true): %v", err)
	}
	if !svc.SharedSkillsEnabled() || !as.sharedSkills.Peek() {
		t.Fatal("expected SharedSkillsEnabled true")
	}
	hasShared := false
	for _, sk := range as.skillsList.Peek() {
		if sk.Name == "shared-notes" && sk.Source == skills.Shared {
			hasShared = true
		}
	}
	if !hasShared {
		t.Fatalf("expected shared-notes skill discovered when SharedSkillsEnabled=true, got %+v", as.skillsList.Peek())
	}

	// 2. Pin & unpin a skill to Sidebar.
	if err := as.SetSkillPinned(context.Background(), "translate", true); err != nil {
		t.Fatalf("SetSkillPinned(true): %v", err)
	}
	if !as.skillPrefs.Peek()["translate"].ShowInSidebar {
		t.Fatal("expected translate ShowInSidebar=true")
	}
	if err := as.SetSkillPinned(context.Background(), "translate", false); err != nil {
		t.Fatalf("SetSkillPinned(false): %v", err)
	}
	if as.skillPrefs.Peek()["translate"].ShowInSidebar {
		t.Fatal("expected translate ShowInSidebar=false")
	}

	// 3. Create & delete a personal skill via editor.
	as.OpenNewSkillEditor()
	as.skillEditorName.Set("custom-summary")
	as.skillEditorContent.Set("---\nname: custom-summary\ndescription: Custom video summary\n---\nSummarize cleanly.\n")
	if err := as.SaveSkillEditor(context.Background()); err != nil {
		t.Fatalf("SaveSkillEditor: %v", err)
	}
	foundCustom := false
	for _, sk := range as.skillsList.Peek() {
		if sk.Name == "custom-summary" && sk.Source == skills.Personal {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("expected custom-summary personal skill after save")
	}
	if err := as.DeleteSkill(context.Background(), "custom-summary"); err != nil {
		t.Fatalf("DeleteSkill: %v", err)
	}
	for _, sk := range as.skillsList.Peek() {
		if sk.Name == "custom-summary" {
			t.Fatalf("expected custom-summary deleted, still present: %+v", sk)
		}
	}
}

func TestPageAILocalCLIsAndCodexCatalog(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	codexBin := filepath.Join(binDir, "codex")
	if err := os.WriteFile(codexBin, []byte("#!/bin/sh\necho codex 0.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	catalogJSON := `{"models":[{"slug":"gpt-5.4","display_name":"GPT-5.4","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}],"service_tiers":[{"id":"fast"}]}]}`
	if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), []byte(catalogJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	host := acpcli.Host{
		GOOS: "linux",
		Home: home,
		Getenv: func(k string) string {
			if k == "CODEX_HOME" {
				return codexHome
			}
			if k == "PATH" {
				return binDir
			}
			return ""
		},
		Environ: func() []string { return []string{"CODEX_HOME=" + codexHome} },
		LookPath: func(name, _ string) (string, error) {
			if name == "codex" {
				return codexBin, nil
			}
			return "", os.ErrNotExist
		},
		ExecProbe: func(_ context.Context, command string, args, _ []string) ([]byte, error) {
			if command == codexBin && len(args) > 0 {
				if args[0] == "--version" {
					return []byte("codex 0.1.2"), nil
				}
				if args[0] == "login" {
					return []byte("Logged in using ChatGPT"), nil
				}
			}
			return nil, os.ErrNotExist
		},
	}

	cfg, _ := config.OpenStore("")
	svc, _, _ := newTestAgentService(t, host)
	w := New(SettingsDeps{
		Config: cfg,
		Agent:  svc,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	as := w.AI()

	as.EnsureCLIsSynced()
	found := as.clis.Peek()
	var codexCLI acpcli.CLI
	for _, c := range found {
		if c.ID == "cli-codex" {
			codexCLI = c
			break
		}
	}
	if codexCLI.Path != codexBin || codexCLI.Version != "0.1.2" || codexCLI.Login != "authenticated" {
		t.Fatalf("unexpected codex CLI discovery: %+v", codexCLI)
	}

	models, err := as.ProbeCLIModels(context.Background(), codexCLI)
	if err != nil {
		t.Fatalf("ProbeCLIModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gpt-5.4" || !models[0].Fast {
		t.Fatalf("expected Codex catalog models, got %+v", models)
	}
	if err := as.ToggleCLI(context.Background(), codexCLI, true); err != nil {
		t.Fatalf("ToggleCLI: %v", err)
	}
	providers, _ := svc.ListProviders(context.Background())
	if len(providers) != 1 || !providers[0].Enabled || providers[0].Kind != harness.ProviderACPCLI || providers[0].ModelID != "gpt-5.4" {
		t.Fatalf("unexpected saved CLI provider: %+v", providers)
	}
}

func TestPageAILightDarkRender(t *testing.T) {
	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.Set(config.KeyThemeMaterial, tc.theme); err != nil {
				t.Fatal(err)
			}
			svc, _, _ := newTestAgentService(t, acpcli.Host{})
			ctx := context.Background()
			_ = svc.SaveProvider(ctx, harness.ProviderConfig{
				ID:       "anthropic-1",
				Kind:     harness.ProviderBYOK,
				PresetID: "anthropic",
				Name:     "Anthropic Claude",
				BaseURL:  "https://api.anthropic.com/v1",
				ModelID:  "claude-sonnet-4-6",
				Enabled:  true,
			}, "sk-ant-test")
			_ = svc.SaveMCPServer(ctx, harness.MCPServerConfig{
				ID:           "local-mcp",
				Name:         "Local MCP",
				Transport:    "stdio",
				Config:       map[string]any{"command": "echo"},
				ApprovalMode: "ask",
				Enabled:      true,
			})

			w := New(SettingsDeps{
				Config: cfg,
				Agent:  svc,
				Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
			})
			w.SelectPage(PageAI)

			tt := ui.NewTester(w.View(), 920, 680)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()

			for _, want := range []string{
				i18n.T("settings.ai.title"),
				i18n.T("settings.ai.sec.localCLIs"),
				i18n.T("settings.ai.sec.providers"),
				i18n.T("settings.ai.sec.mcp"),
				i18n.T("settings.ai.sec.skills"),
				"Anthropic Claude",
				"Local MCP",
				"overview",
			} {
				if !tt.HasText(want) {
					t.Errorf("[%s] PageAI missing text %q", tc.name, want)
				}
			}

			img := tt.Image()
			if img == nil || img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
				t.Fatalf("[%s] PageAI rendered empty image", tc.name)
			}
			assertReactiveClean(t, tt)
		})
	}
}

func TestPageAIMobileUsesProviderSetup(t *testing.T) {
	t.Cleanup(setMobileSettingsForTest(true))
	cfg, _ := config.OpenStore("")
	svc, _, _ := newTestAgentService(t, acpcli.Host{GOOS: "android"})
	w := New(SettingsDeps{Config: cfg, Agent: svc, Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()}})
	t.Cleanup(w.Close)
	w.SelectPage(PageAI)
	tt := ui.NewTester(w.View(), 360, 780)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	if w.AI().cliScannedOnce.Peek() || w.AI().cliScanning.Peek() {
		t.Fatal("mobile AI settings started local CLI detection")
	}
	if tt.HasText(i18n.T("settings.ai.sec.localCLIs")) {
		t.Fatal("local CLI section appears in mobile settings")
	}
	add := i18n.T("settings.ai.providers.addBtn")
	if err := tt.Click(add); err != nil {
		t.Fatalf("click %q: %v", add, err)
	}
	tt.Frame()
	if field, ok := tt.AccessByRole(ui.RoleTextField, i18n.T("settings.ai.providers.apiKeyLabel")); !ok || field.Bounds.H < 44 {
		t.Fatalf("expected a touch-sized API key input, got %+v", field.Bounds)
	}
	assertReactiveClean(t, tt)
}

func TestPageAISimplifiedCLIsAutoSyncAndProvidersUpdated(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	codexBin := filepath.Join(binDir, "codex")
	claudeBin := filepath.Join(binDir, "claude")
	for _, bin := range []string{codexBin, claudeBin} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	catalogJSON := `{"models":[
		{"slug":"gpt-5.4","display_name":"GPT-5.4"},
		{"slug":"gpt-5.4-mini","display_name":"GPT-5.4 Mini"}
	]}`
	if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), []byte(catalogJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	host := acpcli.Host{
		GOOS: "linux",
		Home: home,
		Getenv: func(k string) string {
			if k == "CODEX_HOME" {
				return codexHome
			}
			if k == "PATH" {
				return binDir
			}
			return ""
		},
		Environ: func() []string { return []string{"CODEX_HOME=" + codexHome} },
		LookPath: func(name, _ string) (string, error) {
			switch name {
			case "codex":
				return codexBin, nil
			case "claude":
				return claudeBin, nil
			default:
				return "", os.ErrNotExist
			}
		},
		ExecProbe: func(_ context.Context, command string, args, _ []string) ([]byte, error) {
			if len(args) > 0 && args[0] == "--version" {
				return []byte("0.9.1"), nil
			}
			if command == codexBin && len(args) > 0 && args[0] == "login" {
				return []byte("Logged in using ChatGPT"), nil
			}
			if command == claudeBin && len(args) > 0 && args[0] == "auth" {
				return []byte(`{"loggedIn":true}`), nil
			}
			return nil, os.ErrNotExist
		},
	}

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	svc, _, _ := newTestAgentService(t, host)

	w := New(SettingsDeps{
		Config: cfg,
		Agent:  svc,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	t.Cleanup(w.Close)
	w.SelectPage(PageAI)

	tt := ui.NewTester(w.View(), 920, 740)
	defer tt.Close()
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	// Section 1 shows the automatic discovery description,
	// detected CLIs with model count pill & switch, and quiet muted rows for missing CLIs.
	for _, want := range []string{
		i18n.T("settings.ai.cli.autoDesc"),
		"Codex CLI",
		"Claude Code",
		i18n.Tf("settings.ai.cli.modelsPill", map[string]any{"count": 2}),
		i18n.T("settings.ai.cli.statusDetected"),
		i18n.T("settings.ai.cli.statusNotFound"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("PageAI Local Coding CLIs missing %q, texts=%v", want, tt.Texts())
		}
	}
	for _, forbidden := range []string{
		"Scan Local CLIs",
		"Refresh CLIs",
		i18n.T("settings.ai.cli.probeModels"),
		i18n.T("settings.ai.cli.activeModel"),
	} {
		if _, ok := tt.Find(forbidden); ok || tt.HasText(forbidden) {
			t.Fatalf("expected PageAI to omit %q, texts=%v", forbidden, tt.Texts())
		}
	}

	// Toggle Codex CLI switch off -> persists Enabled=false cleanly!
	codexSwitchLabel := i18n.Tf("settings.ai.cli.enableLabel", map[string]any{"name": "Codex CLI"})
	if err := tt.Click(codexSwitchLabel); err != nil {
		t.Fatalf("Click Codex CLI switch: %v", err)
	}
	tt.Frame()
	providers, err := svc.ListProviders(context.Background())
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	foundCodex := false
	for _, p := range providers {
		if p.ID == "cli-codex" {
			foundCodex = true
			if p.Enabled {
				t.Fatal("expected Codex CLI switch toggle to persist Enabled=false")
			}
		}
	}
	if !foundCodex {
		t.Fatalf("expected cli-codex registered automatically, got %+v", providers)
	}

	assertReactiveClean(t, tt)
}

func TestSkillExtractionControls(t *testing.T) {
	// Given the settings card backed by an isolated service.
	svc, _, _ := newTestAgentService(t, acpcli.Host{})
	cfg, _ := config.OpenStore("")
	w := New(SettingsDeps{Config: cfg, Agent: svc, Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()}})
	as := w.AI()
	t.Cleanup(as.Close)
	tt := ui.NewTester(func() { as.renderSkillExtraction(&renderCtx{}) }, 720, 420)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	label := func(key string) string { return "AI · " + i18n.T("settings.ai.skills."+key) }
	// When the user raises the minimum and chooses automatic saving.
	if err := tt.Focus(label("minCalls")); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if err := tt.Click(label("autoSave")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := svc.SkillExtraction(); !got.Enabled || !got.AutoSave || got.MinToolCalls != 6 {
		t.Fatalf("saved settings %+v", got)
	}
	// Then disabling extraction hides both subordinate controls and preserves the preferences.
	if err := tt.Click(label("extract")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	as.Refresh()
	if _, ok := tt.Find(label("minCalls")); ok || as.extractSkills.Peek() || as.extractMin.Peek() != 6 || !as.autoSaveSkill.Peek() {
		t.Fatalf("settings not restored: %v", tt.Texts())
	}
}

// Surface: custom BYOK provider form, credential store and HTTP requests.
func TestPageAIBYOKGatewayOptions(t *testing.T) {
	// Given a custom endpoint using the Anthropic protocol.
	const key = "sk-ant-test-value-666"
	const secret = "private-gateway-header"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/messages" || r.Header.Get("x-api-key") != key || r.Header.Get("x-private") != secret || r.Header.Get("anthropic-beta") != "" {
			t.Error("incorrect custom Anthropic request")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"a","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc, _, _ := newTestAgentService(t, acpcli.Host{})
	w := New(SettingsDeps{Config: cfg, Agent: svc, Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()}})
	as := w.AI()
	as.OpenNewProviderForm()
	as.SelectPreset("custom")
	as.providerBaseURL.Set(srv.URL)
	as.providerModelID.Set("claude")
	as.providerAPIKey.Set(key)
	// When the user enters invalid settings, then tests and saves a valid configuration.
	for _, bad := range []string{`{"customHeaders":{"X":"private-gateway-header\nbad"}}`, `{"apiFormat":"invalid"}`, `{"customHeaders":{"Host":"untrusted"}}`, `{"unknown":"private-gateway-header"}`, `{"keyRoutes":[{"apiKey":"private-gateway-header"}]}`} {
		as.providerOptions.Set(bad)
		if err := as.TestProviderForm(t.Context()); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("invalid or unredacted input accepted")
		}
	}
	as.providerOptions.Set(`{"apiFormat":"anthropic","customHeaders":{"X-Private":"private-gateway-header"}}`)
	if err := as.TestProviderForm(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := as.SaveProviderForm(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Then blank edits preserve the bundle and a new endpoint cannot reuse it.
	list, err := svc.ListProviders(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatal("missing provider")
	}
	as.OpenEditProviderForm(list[0])
	if as.providerOptions.Peek() != "" || as.providerAPIKey.Peek() != "" {
		t.Fatal("form echoed credentials")
	}
	if err := as.TestProviderForm(t.Context()); err != nil {
		t.Fatal(err)
	}
	as.providerBaseURL.Set(srv.URL + "/other")
	if err := as.TestProviderForm(t.Context()); err == nil {
		t.Fatal("reused credentials for a different endpoint")
	}
	if err := as.SaveProviderForm(t.Context()); err == nil {
		t.Fatal("saved credentials for a different endpoint")
	}
}
