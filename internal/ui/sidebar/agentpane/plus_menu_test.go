package agentpane_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestComposerPlusMenuSkillsImagesAndFiles(t *testing.T) {
	cfg := sidebartest.OpenConfig(t)
	core := sidebartest.NewPlayer("/movies/plusmenu.mp4")
	svc := sidebartest.NewService(t, false)
	if err := svc.SaveProvider(context.Background(), harness.ProviderConfig{
		ID: "test-openai", BaseURL: "http://127.0.0.1:1/v1",
		Kind:     harness.ProviderBYOK,
		PresetID: "openai",
		Name:     "OpenAI",
		ModelID:  "gpt-5",
		Enabled:  true,
	}, "sk-test-token"); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	ctrl := sidebar.New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "clip.png")
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	img.Set(0, 0, color.RGBA{R: 80, G: 180, B: 240, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notePath, []byte("Scene 1: Hawkins Lab"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctrl.Agent().SetImagePicker(func() ([]string, error) { return []string{imgPath}, nil })
	ctrl.Agent().SetFilePicker(func() ([]string, error) { return []string{notePath}, nil })

	tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 960, 640)
	t.Cleanup(tt.Close)
	tt.Advance(300 * time.Millisecond)

	// 1. Click "+" to open the Liquid Glass menu with Skills, Images, Files,
	//    aligned flush with the composer capsule's left edge.
	capRect, ok := tt.Find("Agent Composer Capsule")
	if !ok {
		t.Fatal("Agent Composer Capsule not found")
	}
	if err := tt.Click("Add to message"); err != nil {
		t.Fatalf("Click Add to message (+): %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	menuRect, ok := tt.Find("Agent Composer Plus Menu")
	if !ok {
		t.Fatalf("expected Agent Composer Plus Menu popover, texts=%v", tt.Texts())
	}
	if math.Abs(float64(menuRect.X-capRect.X)) > 1.5 {
		t.Fatalf("expected + menu left edge aligned with composer capsule: menu=%+v capsule=%+v", menuRect, capRect)
	}
	for _, label := range []string{"Skills", "Images", "Files"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("expected %q row in + menu, texts=%v", label, tt.Texts())
		}
	}

	// 2. Open Skills submenu and select a skill -> inserts $skill token into draft.
	if err := tt.Click("Skills"); err != nil {
		t.Fatalf("Click Skills: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("Skill FAQ"); err != nil {
		t.Fatalf("Click Skill FAQ: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !strings.Contains(ctrl.Agent().Draft(), "$generate-faq ") {
		t.Fatalf("expected $generate-faq token inserted in draft, got %q", ctrl.Agent().Draft())
	}

	// 3. Re-open "+" menu and click Images -> attaches image thumbnail.
	if err := tt.Click("Add to message"); err != nil {
		t.Fatalf("Click Add to message (+): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Images"); err != nil {
		t.Fatalf("Click Images: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find("Attachment clip.png"); !ok {
		t.Fatalf("expected attached image thumbnail clip.png, texts=%v", tt.Texts())
	}

	// 4. Re-open "+" menu and click Files -> attaches file chip.
	if err := tt.Click("Add to message"); err != nil {
		t.Fatalf("Click Add to message (+): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Files"); err != nil {
		t.Fatalf("Click Files: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find("File attachment notes.txt"); !ok {
		t.Fatalf("expected file attachment chip notes.txt, texts=%v", tt.Texts())
	}

	// 5. Submit text + file + image and verify the persisted user message carries
	//    the prompt, attached file reference, and attached image.
	ctrl.Agent().SetDraft("Check this note")
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("Click Send: %v", err)
	}
	tt.Advance(300 * time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	var sent *harness.Message
	for time.Now().Before(deadline) {
		th, err := svc.GetThread(context.Background(), ctrl.Agent().ThreadID())
		if err == nil {
			for i := range th.Messages {
				if th.Messages[i].Role == "user" {
					sent = &th.Messages[i]
					break
				}
			}
		}
		if sent != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if sent == nil {
		t.Fatal("expected user message to be persisted")
	}
	if sent.Text != "Check this note" || len(sent.Parts) != 3 || sent.Parts[2].FilePath != notePath || sent.Parts[2].Type != harness.PartFile ||
		len(sent.ImageIDs) != 1 {
		t.Fatalf("unexpected persisted user message: text=%q imageIDs=%v", sent.Text, sent.ImageIDs)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
}
