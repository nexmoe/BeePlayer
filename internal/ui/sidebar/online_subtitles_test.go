package sidebar

import (
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

type stubOnlineSubMPVBackend struct {
	mu           sync.Mutex
	mediaPath    string
	sid          int64
	secondSID    int64
	subVisible   bool
	secondSubVis bool
	tracks       []map[string]any
	nextID       int64
	closed       chan struct{}
}

func (b *stubOnlineSubMPVBackend) Start() error { return nil }
func (b *stubOnlineSubMPVBackend) Get(name string, _ mpv.Format) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch name {
	case "path":
		return b.mediaPath, nil
	case "stream-open-filename":
		return b.mediaPath, nil
	case "sid":
		return b.sid, nil
	case "secondary-sid":
		return b.secondSID, nil
	case "sub-visibility":
		return b.subVisible, nil
	case "secondary-sub-visibility":
		return b.secondSubVis, nil
	case "track-list":
		out := make([]any, 0, len(b.tracks))
		for _, tr := range b.tracks {
			copied := make(map[string]any, len(tr))
			for k, v := range tr {
				copied[k] = v
			}
			out = append(out, copied)
		}
		return out, nil
	default:
		return nil, nil
	}
}
func (b *stubOnlineSubMPVBackend) Set(name string, _ mpv.Format, val any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	parseID := func(v any) int64 {
		switch x := v.(type) {
		case string:
			if x == "no" {
				return 0
			}
			n, _ := strconv.ParseInt(x, 10, 64)
			return n
		case int64:
			return x
		case int:
			return int64(x)
		default:
			return 0
		}
	}
	switch name {
	case "sid":
		b.sid = parseID(val)
	case "secondary-sid":
		b.secondSID = parseID(val)
	case "sub-visibility":
		if on, ok := val.(bool); ok {
			b.subVisible = on
		}
	case "secondary-sub-visibility":
		if on, ok := val.(bool); ok {
			b.secondSubVis = on
		}
	}
	return nil
}
func (b *stubOnlineSubMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *stubOnlineSubMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *stubOnlineSubMPVBackend) Command(args []string, _ uint64, _ bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(args) >= 2 && args[0] == "sub-add" {
		b.nextID++
		id := b.nextID
		title := ""
		lang := ""
		if len(args) >= 4 {
			title = args[3]
		}
		if len(args) >= 5 {
			lang = args[4]
		}
		b.tracks = append(b.tracks, map[string]any{
			"id":                id,
			"type":              "sub",
			"external":          true,
			"external-filename": args[1],
			"title":             title,
			"lang":              lang,
		})
	} else if len(args) >= 2 && args[0] == "sub-remove" {
		targetID, _ := strconv.ParseInt(args[1], 10, 64)
		filtered := b.tracks[:0]
		for _, tr := range b.tracks {
			if tr["id"] != targetID {
				filtered = append(filtered, tr)
			}
		}
		b.tracks = filtered
	}
	return nil
}
func (b *stubOnlineSubMPVBackend) CommandString(string) error { return nil }
func (b *stubOnlineSubMPVBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}
func (b *stubOnlineSubMPVBackend) Wake()                             {}
func (b *stubOnlineSubMPVBackend) AddHook(uint64, string, int) error { return nil }
func (b *stubOnlineSubMPVBackend) ContinueHook(uint64) error         { return nil }
func (b *stubOnlineSubMPVBackend) Close() {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
}

func saveTestScreenshot(t *testing.T, tt *ui.Tester, filename string) {
	t.Helper()
	dir := os.Getenv("BEEPLAYER_SUBTITLE_SHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	img := tt.Image()
	if img == nil {
		t.Fatalf("tester image was nil for %s", filename)
	}
	path := filepath.Join(dir, filename)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

// surface: playback sidebar
func TestOnlineSubtitleSidebar(t *testing.T) {
	t.Run("user opens online search from an empty transcript and returns", func(t *testing.T) {
		// Given a stream whose URL and file name do not identify the video.
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.CurrentURL = "https://example.test/master.m3u8"
			snapshot.State = model.StatePlaying
		})
		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarTranscript)
		tt := ui.NewTester(ctrl.RenderTrailing, 500, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		// When the user selects online search.
		if err := tt.Click(i18n.T("osc.quick.searchOnlineSub")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()

		// Then the search page is in the same sidebar and prompts for a title.
		if _, ok := tt.Find(i18n.T("sidebar.onlineSubtitles.titleInput")); !ok {
			t.Fatalf("missing title input: %v", tt.Texts())
		}
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.back")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.Find(i18n.T("osc.quick.searchOnlineSub")); !ok {
			t.Fatalf("missing transcript after Back: %v", tt.Texts())
		}
	})

	t.Run("user previews fast results while another source is pending and keeps focus", func(t *testing.T) {
		// Given two sources that implement the existing Assrt and OpenSubtitles
		// search contracts, with the OpenSubtitles response still in flight.
		release := make(chan struct{})
		var renewed atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/sub/search":
				token := "token"
				if renewed.Load() {
					token = "renewed"
				}
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+token || r.PostFormValue("q") == "" {
					http.Error(w, "invalid Assrt search", http.StatusBadRequest)
					return
				}
				if token == "renewed" {
					fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":45,"native_name":"Sample Show S02E03 renewed","lang":{"desc":"English"}}]}}`)
					return
				}
				fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"native_name":"Sample Show S02E03 fast","lang":{"desc":"English"}}]}}`)
			case "/subtitles":
				if r.Method != http.MethodGet || r.Header.Get("Api-Key") != "app-key" || r.URL.Query().Get("query") == "" {
					http.Error(w, "invalid OpenSubtitles search", http.StatusBadRequest)
					return
				}
				if renewed.Load() {
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				select {
				case <-release:
					fmt.Fprint(w, `{"data":[{"attributes":{"language":"en","files":[{"file_id":51,"file_name":"Sample Show S02E03 slow.srt"}]}}]}`)
				case <-r.Context().Done():
				}
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		cfg := openTestConfig(t)
		if err := cfg.Set(config.KeyOnlineSubProviders, []string{subtitle.AssrtID, subtitle.OpenSubID}); err != nil {
			t.Fatal(err)
		}
		assrt := subtitle.NewAssrtProvider(server.URL, "token", server.Client())
		manager := player.NewManager(player.ManagerDeps{
			Config: cfg,
			Subtitles: subtitle.NewRegistry(
				assrt,
				subtitle.NewOpenSubProvider(server.URL, "app-key", "BeePlayer test", server.Client()),
			),
		})
		core := manager.NewPlayerCore()
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.CurrentURL = "https://example.test/Sample.Show.S02E03.WEB-DL.mkv"
			snapshot.PlaybackGeneration = 7
			snapshot.State = model.StatePlaying
		})
		ctrl := New(core, cfg, nil, beeui.AppActions{
			ConfigureSubtitleSource: func(c *player.Core, _ string, onReturn func([]string)) {
				assrt.SetToken("renewed")
				renewed.Store(true)
				c.ResetOnlineSubtitleSources(subtitle.AssrtID)
				onReturn([]string{subtitle.AssrtID})
			},
		})
		defer ctrl.Close()
		ctrl.Show(beeui.SidebarTranscript)
		tt := ui.NewTester(ctrl.RenderTrailing, 500, 720)
		defer tt.Close()
		tt.Frame()
		waitForResult := func(name string) {
			t.Helper()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				tt.Frame()
				if tt.HasExactText(name) {
					return
				}
				runtime.Gosched()
			}
			t.Fatalf("missing %q among %v", name, tt.Texts())
		}
		fastName, slowName := "Sample Show S02E03 fast", "Sample Show S02E03 slow.srt"

		// When the user starts search and focuses the first candidate.
		if err := tt.Click(i18n.T("osc.quick.searchOnlineSub")); err != nil {
			t.Fatal(err)
		}
		waitForResult(fastName)
		if tt.HasExactText(slowName) {
			t.Fatal("slow source appeared before its response")
		}
		if err := tt.Focus(fastName); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		close(release)

		// Then the second candidate appears and the first keeps its focus.
		waitForResult(slowName)
		if !tt.Focused(fastName) {
			t.Fatalf("focus moved after the second result: %v", tt.Texts())
		}

		// When the user renews Assrt credentials in Settings, OpenSubtitles
		// currently rejects any new searches because its quota is exhausted.
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.sources")); err != nil {
			t.Fatal(err)
		}
		waitForResult("Sample Show S02E03 renewed")

		// Then the changed source is refreshed while the other result still works.
		if tt.HasExactText(fastName) || !tt.HasExactText(slowName) {
			t.Fatalf("settings discarded an unchanged result or kept a stale one: %v", tt.Texts())
		}
	})

	t.Run("distinguishes same-release standard vs SDH pairs, identical rows, and layout bounds at desktop and narrow widths", func(t *testing.T) {
		cfg := openTestConfig(t)
		_ = cfg.Set(config.KeyDisableAnimations, true)
		core := player.NewCore(1, player.CoreDeps{Config: cfg})
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.CurrentURL = "https://example.test/Stranger.Things.S01E01.720p.WEBRip.x264.mkv"
			snapshot.PlaybackGeneration = 3
			snapshot.SourceRevision = 2
			snapshot.State = model.StatePlaying
		})

		fixture := subtitle.SearchResult{
			Query: subtitle.SearchRequest{
				Title:      "Stranger Things",
				Season:     1,
				HasSeason:  true,
				Episode:    1,
				HasEpisode: true,
				Languages:  []string{"en"},
			},
			PlaybackGeneration: 3,
			SourceRevision:     2,
			Complete:           true,
			Sources: []subtitle.SourceStatus{
				{ID: subtitle.SubVaultID, Name: "SubVault", State: subtitle.SourceAvailable, Count: 5},
				{ID: subtitle.SubF2MID, Name: "SubF2M", State: subtitle.SourceAvailable, Count: 1},
				{ID: subtitle.AssrtID, Name: "assrt.net", State: subtitle.SourceNotConfigured},
			},
			Candidates: []subtitle.Candidate{
				{
					ProviderID: subtitle.SubVaultID, ProviderName: "SubVault", ID: "sv-btw-std", Handle: "h-btw-std",
					Name: "BTW", Release: "BTW", Language: "en",
					Season: 1, HasSeason: true, Episode: 1, HasEpisode: true,
					HearingImpaired: false, HearingImpairedKnown: true,
					Downloads: 1420, Confidence: subtitle.ConfidencePossible, Evidence: []string{"title", "episode"},
				},
				{
					ProviderID: subtitle.SubVaultID, ProviderName: "SubVault", ID: "sv-btw-sdh", Handle: "h-btw-sdh",
					Name: "BTW", Release: "BTW", Language: "en",
					Season: 1, HasSeason: true, Episode: 1, HasEpisode: true,
					HearingImpaired: true, HearingImpairedKnown: true,
					Downloads: 310, Confidence: subtitle.ConfidencePossible, Evidence: []string{"title", "episode"},
				},
				{
					ProviderID: subtitle.SubVaultID, ProviderName: "SubVault", ID: "sv-turbo", Handle: "h-turbo",
					Name: "TURBO", Release: "TURBO", Language: "en",
					Season: 1, HasSeason: true, Episode: 1, HasEpisode: true,
					Downloads: 890, Confidence: subtitle.ConfidencePossible, Evidence: []string{"title", "episode"},
				},
				{
					ProviderID: subtitle.SubVaultID, ProviderName: "SubVault", ID: "sv-skgtv-1", Handle: "h-skg-1",
					Name: "SKGTV", Release: "SKGTV", Language: "en",
					Season: 1, HasSeason: true, Episode: 1, HasEpisode: true,
					Confidence: subtitle.ConfidencePossible, Evidence: []string{"title", "episode"},
				},
				{
					ProviderID: subtitle.SubVaultID, ProviderName: "SubVault", ID: "sv-skgtv-2", Handle: "h-skg-2",
					Name: "SKGTV", Release: "SKGTV", Language: "en",
					Season: 1, HasSeason: true, Episode: 1, HasEpisode: true,
					Confidence: subtitle.ConfidencePossible, Evidence: []string{"title", "episode"},
				},
				{
					ProviderID: subtitle.SubF2MID, ProviderName: "SubF2M", ID: "/subtitles/stranger-things/english/101", Handle: "h-f2m",
					Name: "Stranger.Things.S01E01.720p.WEBRip.x264-SKGTV", Language: "en", Format: "srt",
					Season: 1, HasSeason: true, Episode: 1, HasEpisode: true,
					Confidence: subtitle.ConfidencePossible, Evidence: []string{"title", "episode", "release"},
				},
			},
		}

		for _, tc := range []struct {
			name string
			w, h float32
			shot string
		}{
			{"desktop_420", 420, 720, "online_subtitles_desktop_420.png"},
			{"narrow_320", 320, 640, "online_subtitles_narrow_320.png"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctrl := New(core, cfg, nil, beeui.AppActions{
					OpenSettingsWindow:    func(string) {},
					LoadExternalSubDialog: func(*player.Core) {},
				})
				t.Cleanup(ctrl.Close)
				// Mark TURBO as applied Primary to inspect active badge and row styling in screenshots.
				ctrl.Show(beeui.SidebarTranscript)
				tt := ui.NewTester(func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#0A0A0A"))).Children(ctrl.RenderTrailing)
				}, tc.w, tc.h)
				t.Cleanup(tt.Close)
				ctrl.ShowOnlineSubtitleResults(fixture)
				tt.Frame()
				tt.Advance(250 * time.Millisecond)

				// Standard vs SDH distinction + plain-language explanation + idle Apply affordance.
				if !tt.HasExactText(i18n.T("sidebar.onlineSubtitles.standard")) || !tt.HasExactText(i18n.T("sidebar.onlineSubtitles.sdh")) {
					t.Fatalf("%s: expected Standard and SDH pills in %v", tc.name, tt.Texts())
				}
				if !tt.HasText(i18n.T("sidebar.onlineSubtitles.sdhDetail")) {
					t.Fatalf("%s: expected %q in metadata: %v", tc.name, i18n.T("sidebar.onlineSubtitles.sdhDetail"), tt.Texts())
				}
				if !tt.HasExactText(i18n.T("sidebar.onlineSubtitles.apply")) {
					t.Fatalf("%s: expected idle Apply affordance in %v", tc.name, tt.Texts())
				}
				if tt.HasText(i18n.T("sidebar.onlineSubtitles.useSecondary")) {
					t.Fatalf("%s: unexpected legacy full-width Use as Secondary button", tc.name)
				}

				// Duplicate SKGTV candidates are both kept and disambiguated with #1 / #2.
				if !tt.HasText("#1") || !tt.HasText("#2") {
					t.Fatalf("%s: expected #1 and #2 disambiguators for identical SKGTV rows: %v", tc.name, tt.Texts())
				}

				// Accessible button names distinguish the duplicated BTW standard vs SDH candidates.
				var stdFound, sdhFound bool
				for _, info := range tt.AccessAll() {
					if strings.Contains(info.Name, "BTW") && strings.Contains(info.Name, i18n.T("sidebar.onlineSubtitles.standard")) {
						stdFound = true
					}
					if strings.Contains(info.Name, "BTW") && strings.Contains(info.Name, i18n.T("sidebar.onlineSubtitles.sdh")) {
						sdhFound = true
					}
				}
				if !stdFound || !sdhFound {
					t.Fatalf("%s: expected distinct accessible names for BTW standard (%v) and SDH (%v)", tc.name, stdFound, sdhFound)
				}

				// Verify essential actions and candidate row items stay within viewport bounds and do not overlap.
				for _, label := range []string{
					i18n.T("sidebar.onlineSubtitles.back"),
					i18n.T("sidebar.onlineSubtitles.sources"),
					i18n.T("sidebar.onlineSubtitles.edit"),
					i18n.T("sidebar.onlineSubtitles.targetPrimary"),
					i18n.T("sidebar.onlineSubtitles.targetSecondary"),
					i18n.T("sidebar.onlineSubtitles.sameEpisode"),
					i18n.T("sidebar.onlineSubtitles.apply"),
					i18n.T("sidebar.onlineSubtitles.standard"),
					"BTW",
				} {
					rect, ok := tt.Find(label)
					if !ok {
						t.Fatalf("%s: missing control %q", tc.name, label)
					}
					assertSidebarRectInBounds(t, tc.name, label, rect, tc.w, tc.h)
				}
				fitRect, _ := tt.Find(i18n.T("sidebar.onlineSubtitles.sameEpisode"))
				applyRect, _ := tt.Find(i18n.T("sidebar.onlineSubtitles.apply"))
				btwRect, _ := tt.Find("BTW")
				rectsOverlap := func(a, b ui.Rect) bool {
					return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
				}
				if rectsOverlap(fitRect, applyRect) {
					t.Fatalf("%s: fit badge %+v overlaps Apply affordance %+v", tc.name, fitRect, applyRect)
				}
				if btwRect.Y <= fitRect.Y {
					t.Fatalf("%s: expected Tier 2 release %+v below Tier 1 badge %+v", tc.name, btwRect, fitRect)
				}

				saveTestScreenshot(t, tt, tc.shot)
			})
		}
	})

	t.Run("applies primary by default, supports secondary slot, and syncs badges with live player tracks", func(t *testing.T) {
		cfg := openTestConfig(t)
		_ = cfg.Set(config.KeyDisableAnimations, true)
		if err := cfg.Set(config.KeyOnlineSubProviders, []string{subtitle.SubVaultID}); err != nil {
			t.Fatal(err)
		}
		var pathMu sync.Mutex
		var requestedPaths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pathMu.Lock()
			requestedPaths = append(requestedPaths, r.URL.Path)
			pathMu.Unlock()
			switch r.URL.Path {
			case "/shows/search/Stranger Things":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"shows":[{"id":"show-1","name":"Stranger Things"}]}`)
			case "/subtitles/get/show-1/1/1/English":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"episode":{"show":"Stranger Things","season":1,"number":1},"matchingSubtitles":[{"subtitleId":"sub-1","version":"BTW","language":"English","downloadCount":500,"completed":true,"hearingImpaired":false},{"subtitleId":"sub-2","version":"TURBO","language":"English","downloadCount":200,"completed":true,"hearingImpaired":true}]}`)
			case "/subtitles/download/sub-1":
				fmt.Fprint(w, "1\n00:00:01,000 --> 00:00:03,000\nStandard line\n")
			case "/subtitles/download/sub-2":
				fmt.Fprint(w, "1\n00:00:01,000 --> 00:00:03,000\n[door creaks] SDH line\n")
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		backend := &stubOnlineSubMPVBackend{
			mediaPath:    "https://example.test/Stranger.Things.S01E01.WEB-DL.mkv",
			subVisible:   true,
			secondSubVis: true,
			closed:       make(chan struct{}),
		}
		mockMPV := mpv.NewController(backend)
		if err := mockMPV.Start(); err != nil {
			t.Fatalf("mockMPV.Start: %v", err)
		}
		t.Cleanup(mockMPV.Shutdown)

		manager := player.NewManager(player.ManagerDeps{
			Config: cfg,
			Subtitles: subtitle.NewRegistry(
				subtitle.NewSubVaultProvider(server.URL, server.Client()),
			),
			OnlineSubtitleCacheDir: t.TempDir,
		})
		core := manager.NewPlayerCore()
		core.MPV = mockMPV
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.CurrentURL = "https://example.test/Stranger.Things.S01E01.WEB-DL.mkv"
			snapshot.PlaybackGeneration = 1
			snapshot.State = model.StatePlaying
		})

		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarTranscript)
		tt := ui.NewTester(ctrl.RenderTrailing, 420, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		if err := tt.Click(i18n.T("osc.quick.searchOnlineSub")); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasExactText("BTW") && tt.HasExactText("TURBO") {
				break
			}
			runtime.Gosched()
		}
		if !tt.HasExactText("BTW") || !tt.HasExactText("TURBO") {
			pathMu.Lock()
			paths := append([]string(nil), requestedPaths...)
			pathMu.Unlock()
			t.Fatalf("missing candidates (requested paths=%v): %v", paths, tt.Texts())
		}

		// Default target is Primary: clicking BTW applies it to TrackSub.
		if err := tt.Click("BTW"); err != nil {
			t.Fatal(err)
		}
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if core.Info.Snapshot().SID > 0 {
				break
			}
			runtime.Gosched()
		}
		if core.Info.Snapshot().SID == 0 {
			t.Fatalf("expected Primary track applied, snap=%+v", core.Info.Snapshot())
		}

		// Switch target to Secondary and apply TURBO.
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.targetSecondary")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("TURBO"); err != nil {
			t.Fatal(err)
		}
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if core.Info.Snapshot().SecondSID > 0 {
				break
			}
			runtime.Gosched()
		}
		if core.Info.Snapshot().SecondSID == 0 {
			t.Fatalf("expected Secondary track applied, snap=%+v", core.Info.Snapshot())
		}

		// If Quick Settings clears SID on the player, the stale Primary badge disappears.
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.SID = 0
		})
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		if ctrl.onlineSubtitles.appliedPrimary.Peek().TrackID == core.Info.Snapshot().SID {
			t.Fatal("expected player SID to differ from appliedPrimary TrackID")
		}
		// Count Primary badge occurrences: only the target switcher tab ("Primary") remains, not the candidate badge.
		primaryTexts := 0
		for _, txt := range tt.Texts() {
			if txt == i18n.T("sidebar.onlineSubtitles.targetPrimary") {
				primaryTexts++
			}
		}
		if primaryTexts != 1 {
			t.Fatalf("expected only target tab %q after SID cleared, got %d in %v", i18n.T("sidebar.onlineSubtitles.targetPrimary"), primaryTexts, tt.Texts())
		}
	})

	t.Run("search editor provides human language presets while retaining custom language preferences", func(t *testing.T) {
		cfg := openTestConfig(t)
		_ = cfg.Set(config.KeyDisableAnimations, true)
		_ = cfg.Set(config.KeySubLang, "fr")
		core := player.NewCore(1, player.CoreDeps{Config: cfg})
		core.Info.Update(func(snapshot *player.Snapshot) {
			snapshot.CurrentURL = "https://example.test/Stranger.Things.S01E01.mkv"
			snapshot.State = model.StatePlaying
		})

		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarTranscript)
		tt := ui.NewTester(ctrl.RenderTrailing, 420, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		ctrl.ShowOnlineSubtitleResults(subtitle.SearchResult{
			Query:              core.OnlineSubtitleQuery(subtitle.SearchRequest{}),
			Complete:           true,
			PlaybackGeneration: 0,
		})
		tt.Frame()

		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.edit")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()

		if !tt.HasExactText(i18n.T("sidebar.onlineSubtitles.languagesLabel")) {
			t.Fatalf("missing human languagesLabel in editor: %v", tt.Texts())
		}
		// Custom "fr" pre-expands the raw code input alongside human presets.
		if _, ok := tt.Find(i18n.T("sidebar.onlineSubtitles.languages")); !ok {
			t.Fatalf("expected custom language input pre-expanded for fr: %v", tt.Texts())
		}

		// Human language presets are visible, and toggling Simplified Chinese retains existing custom "fr".
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.langSimplified")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.search")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		gotLangs := ctrl.onlineSubtitles.request.Languages
		if len(gotLangs) != 2 || gotLangs[0] != "fr" || gotLangs[1] != "zh-Hans" || ctrl.onlineSubtitles.request.AnyLanguage {
			t.Fatalf("expected custom fr retained alongside zh-Hans, got %+v (any=%v)", gotLangs, ctrl.onlineSubtitles.request.AnyLanguage)
		}

		// Selecting Any sets AnyLanguage = true, and reopening editor hides raw code input behind "Other languages".
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.edit")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.langAny")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.search")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !ctrl.onlineSubtitles.request.AnyLanguage || len(ctrl.onlineSubtitles.request.Languages) != 0 {
			t.Fatalf("expected AnyLanguage=true, got %+v", ctrl.onlineSubtitles.request)
		}
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.edit")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.Find(i18n.T("sidebar.onlineSubtitles.languages")); ok {
			t.Fatalf("raw language code input should stay hidden behind Other languages when Any/preset is active")
		}
		if err := tt.Click(i18n.T("sidebar.onlineSubtitles.otherLanguages")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.Find(i18n.T("sidebar.onlineSubtitles.languages")); !ok {
			t.Fatalf("clicking Other languages did not reveal raw language input: %v", tt.Texts())
		}
	})
}
