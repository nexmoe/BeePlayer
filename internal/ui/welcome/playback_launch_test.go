package welcome

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestWelcomePlaybackLaunchFeedback(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	const resumeURL = "http://127.0.0.1:9999/sev-s01e04.mkv"
	const episodeURL = "http://127.0.0.1:9999/sev-101.mkv"
	opening := i18n.In(i18n.LangEnglish, "welcome.playback.opening")
	failed := i18n.In(i18n.LangEnglish, "welcome.playback.openFailed")
	var calls []string
	var complete func(error)
	var tt *ui.Tester
	w := New(WelcomeDeps{
		Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls,
		Actions: WelcomeActions{
			LaunchPlayback: func(raw string, done func(error)) {
				if !tt.HasExactText(opening) {
					t.Error("the opening indicator must render before playback starts")
				}
				calls = append(calls, raw)
				complete = done
			},
		},
	})
	tt = ui.NewTester(w.View(), 1200, 1100)
	t.Cleanup(tt.Close)
	tt.SetLocale(i18n.LangEnglish)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}

	click("Continue Severance")
	click("Continue Severance")
	w.OpenDetail("s-severance")
	tt.Advance(400 * time.Millisecond)
	click("S1 E2")
	click("S01E01 Good News About Hell")
	if !slices.Equal(calls, []string{resumeURL}) || !tt.HasExactText(opening) {
		t.Fatalf("opening should survive repeated clicks and navigation, got calls %v", calls)
	}

	complete(errors.New("source unavailable"))
	tt.Frame()
	if !tt.HasExactText(failed) || tt.HasExactText(opening) {
		t.Fatal("failure should replace the opening indicator")
	}
	click(i18n.In(i18n.LangEnglish, "common.retry"))
	if !slices.Equal(calls, []string{resumeURL, resumeURL}) {
		t.Fatalf("retry should launch the original URL, got calls %v", calls)
	}

	complete(nil)
	tt.Frame()
	if tt.HasExactText(opening) || tt.HasExactText(failed) {
		t.Fatal("a successful launch should clear the status")
	}
	click("S01E01 Good News About Hell")
	if !slices.Equal(calls, []string{resumeURL, resumeURL, episodeURL}) {
		t.Fatalf("another episode should open after completion, got calls %v", calls)
	}
	complete(errors.New("source unavailable"))
	tt.Resize(360, 720)
	click(i18n.In(i18n.LangEnglish, "common.close"))
	if tt.HasExactText(failed) {
		t.Fatal("close should dismiss the failure")
	}
}
