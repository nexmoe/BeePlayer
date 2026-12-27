package welcome

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestWelcomeAboutViewLayoutAndActions(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}

	var (
		checkedUpdates int
		openedURLs     []string
	)
	w := New(WelcomeDeps{
		Config:  cfg,
		Version: "0.2.0",
		Actions: WelcomeActions{
			OnCheckForUpdates: func() { checkedUpdates++ },
			OpenExternalURL:   func(rawURL string) { openedURLs = append(openedURLs, rawURL) },
		},
	})
	w.SelectNav(NavAbout)

	const winW, winH float32 = 1160, 740
	tt := ui.NewTester(w.View(), winW, winH)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 22, ControlsLeft: 14})
	tt.Frame()
	tt.Frame()

	// 1. Full-width adaptation: hero, share, and support cards span the full Welcome content rail.
	wantContentW := winW - SidebarRailWidth - 2*studio.ContentPadX
	wantContentX := SidebarRailWidth + studio.ContentPadX
	for _, label := range []string{
		"Welcome About Hero Section",
		"Welcome About Share Section",
		"Welcome About Support Section",
	} {
		r := findUnclipped(t, tt, label)
		assertDIPNear(t, label+".X", r.X, wantContentX, 1.0)
		assertDIPNear(t, label+".W", r.W, wantContentW, 1.0)
	}

	// 2. Companion cards are equal-width, top-aligned, and span the full content rail together.
	vidCard := findUnclipped(t, tt, "About Companion VidBee")
	lmCard := findUnclipped(t, tt, "About Companion LMSpeed")
	assertDIPNear(t, "companions.WidthEqual", vidCard.W, lmCard.W, 1.0)
	assertDIPNear(t, "companions.TopAligned", vidCard.Y, lmCard.Y, 1.0)
	assertDIPNear(t, "companions.HeightEqual", vidCard.H, lmCard.H, 1.0)
	assertDIPNear(t, "companions.RightEdge", lmCard.X+lmCard.W, wantContentX+wantContentW, 1.0)

	// 3. All 4 support icon tiles render cleanly at 32x32, including mail icon.
	for _, iconName := range []string{"message-square", "mail", "globe", "book-open"} {
		r := findUnclipped(t, tt, "About Support Icon "+iconName)
		assertDIPNear(t, "supportIcon("+iconName+").W", r.W, 32, 0.5)
		assertDIPNear(t, "supportIcon("+iconName+").H", r.H, 32, 0.5)
	}

	// 4. Card 1 content + Automatic Updates defaults ON and toggles both config keys.
	for _, want := range []string{"BeePlayer", "v0.2.0", "Check for Updates", "Automatic Updates", "Open-Source License"} {
		if !tt.HasText(want) {
			t.Fatalf("Welcome About page missing %q, texts=%v", want, tt.Texts())
		}
	}
	if !cfg.Bool(config.KeyAutoCheckUpdates) || !cfg.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("expected Automatic Updates keys to default ON (check=%v, download=%v)",
			cfg.Bool(config.KeyAutoCheckUpdates), cfg.Bool(config.KeyAutoDownloadUpdates))
	}

	if err := tt.Click("Automatic Updates"); err != nil {
		t.Fatalf("click Automatic Updates (turn off): %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyAutoCheckUpdates) || cfg.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("expected Automatic Updates OFF to set both keys false (check=%v, download=%v)",
			cfg.Bool(config.KeyAutoCheckUpdates), cfg.Bool(config.KeyAutoDownloadUpdates))
	}
	if err := tt.Click("Automatic Updates"); err != nil {
		t.Fatalf("click Automatic Updates (turn back on): %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyAutoCheckUpdates) || !cfg.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("expected Automatic Updates ON to set both keys true (check=%v, download=%v)",
			cfg.Bool(config.KeyAutoCheckUpdates), cfg.Bool(config.KeyAutoDownloadUpdates))
	}

	// 5. Check for Updates invokes callback and displays Up to date status.
	if err := tt.Click("Check for Updates"); err != nil {
		t.Fatalf("click Check for Updates: %v", err)
	}
	tt.Frame()
	if checkedUpdates != 1 {
		t.Fatalf("checkedUpdates = %d, want 1", checkedUpdates)
	}
	if !tt.HasText("Up to date") {
		t.Fatalf("expected Up to date status after Check for Updates")
	}

	// 6. Copy Link copies beeplayer.org to clipboard and flips to Copied.
	if err := tt.Click("Copy Link"); err != nil {
		t.Fatalf("click Copy Link: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != welcomeAboutWebsiteURL {
		t.Fatalf("clipboard = %q, want %q", got, welcomeAboutWebsiteURL)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("expected Copy Link button to flip to Copied")
	}

	// 7. All external link buttons across all cards open the expected URLs.
	linkChecks := []struct {
		label string
		url   string
	}{
		{"BeePlayer GitHub", welcomeAboutGitHubURL},
		{"Visit VidBee", welcomeAboutVidBeeURL},
		{"Visit LMSpeed", welcomeAboutLMSpeedURL},
		{"Share on X", welcomeAboutShareXURL},
		{"Share on Facebook", welcomeAboutShareFBURL},
		{"Follow @nexmoe", welcomeAboutFollowXURL},
		{"GitHub", welcomeAboutIssuesURL},
		{"Email Feedback", welcomeAboutFeedbackMailTo},
		{"team@beeplayer.org", welcomeAboutSupportMailTo},
		{"Visit Official Website", welcomeAboutWebsiteURL},
		{"MPL-2.0", welcomeAboutLicenseURL},
	}
	for _, lc := range linkChecks {
		before := len(openedURLs)
		if err := tt.Click(lc.label); err != nil {
			t.Fatalf("click %q: %v", lc.label, err)
		}
		tt.Frame()
		if len(openedURLs) != before+1 || openedURLs[before] != lc.url {
			t.Fatalf("clicking %q opened %v, want %q", lc.label, openedURLs[before:], lc.url)
		}
	}

	assertReactiveClean(t, tt)
}
