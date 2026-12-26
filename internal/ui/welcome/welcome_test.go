package welcome

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// --- In-memory test doubles for LibraryProvider, SourceBrowserProvider, DownloadProvider ---

type appliedRematchCall struct {
	mediaID    string
	providerID string
	externalID string
	lock       bool
}

type stubLibrary struct {
	mu              sync.Mutex
	cont            []ContinueItem
	cards           []MediaCard
	details         map[string]*MediaDetail
	watched         []string
	rematch         map[string]string
	searchQueries   []string
	searchResult    []RematchCandidate
	searchErr       error
	appliedRematch  []appliedRematchCall
	applyErr        error
	scrapeProgress  *ScanProgressView
	subs            []func()
}

func (l *stubLibrary) notify() {
	l.mu.Lock()
	subs := append([]func(){}, l.subs...)
	l.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

func (l *stubLibrary) ContinueWatching() []ContinueItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ContinueItem(nil), l.cont...)
}

func (l *stubLibrary) RecentlyAdded(limit int) []MediaCard {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit <= 0 || limit > len(l.cards) {
		limit = len(l.cards)
	}
	return append([]MediaCard(nil), l.cards[:limit]...)
}

func (l *stubLibrary) ListMedia(kind MediaKind, favoritesOnly bool) []MediaCard {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []MediaCard
	for _, c := range l.cards {
		if kind != MediaAll && c.Kind != kind {
			continue
		}
		if favoritesOnly && !c.Favorite {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (l *stubLibrary) GetDetail(id string) (*MediaDetail, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	d, ok := l.details[id]
	if !ok || d == nil {
		return nil, false
	}
	cp := *d
	return &cp, true
}

func (l *stubLibrary) ToggleFavorite(id string) (bool, error) {
	l.mu.Lock()
	var fav bool
	for i := range l.cards {
		if l.cards[i].ID == id {
			l.cards[i].Favorite = !l.cards[i].Favorite
			fav = l.cards[i].Favorite
		}
	}
	if d, ok := l.details[id]; ok {
		d.Favorite = fav
	}
	l.mu.Unlock()
	l.notify()
	return fav, nil
}

func (l *stubLibrary) MarkWatched(mediaID, episodeID string, watched bool) error {
	l.mu.Lock()
	l.watched = append(l.watched, mediaID+":"+episodeID)
	l.mu.Unlock()
	l.notify()
	return nil
}

func (l *stubLibrary) RemoveContinue(id string) error {
	l.mu.Lock()
	out := l.cont[:0]
	for _, c := range l.cont {
		if c.ID != id {
			out = append(out, c)
		}
	}
	l.cont = out
	l.mu.Unlock()
	l.notify()
	return nil
}

func (l *stubLibrary) Rematch(id, query string) error {
	l.mu.Lock()
	if l.rematch == nil {
		l.rematch = make(map[string]string)
	}
	l.rematch[id] = query
	if d, ok := l.details[id]; ok {
		d.Title = query
	}
	l.mu.Unlock()
	l.notify()
	return nil
}

func (l *stubLibrary) SearchRematch(_ context.Context, _ string, query string) ([]RematchCandidate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.searchQueries = append(l.searchQueries, query)
	if l.searchErr != nil {
		return nil, l.searchErr
	}
	return append([]RematchCandidate(nil), l.searchResult...), nil
}

func (l *stubLibrary) ApplyRematch(_ context.Context, mediaID, providerID, externalID string, lock bool) error {
	l.mu.Lock()
	if l.applyErr != nil {
		err := l.applyErr
		l.mu.Unlock()
		return err
	}
	l.appliedRematch = append(l.appliedRematch, appliedRematchCall{
		mediaID:    mediaID,
		providerID: providerID,
		externalID: externalID,
		lock:       lock,
	})
	if d, ok := l.details[mediaID]; ok {
		d.ScrapeLocked = lock
		for _, c := range l.searchResult {
			if c.ProviderID == providerID && c.ExternalID == externalID {
				d.Title = c.Title
				break
			}
		}
	}
	l.mu.Unlock()
	l.notify()
	return nil
}

func (l *stubLibrary) ScrapeProgress() (ScanProgressView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.scrapeProgress == nil {
		return ScanProgressView{}, false
	}
	return *l.scrapeProgress, true
}

func (l *stubLibrary) SetScrapeLocked(id string, locked bool) error {
	l.mu.Lock()
	if d, ok := l.details[id]; ok {
		d.ScrapeLocked = locked
	}
	l.mu.Unlock()
	l.notify()
	return nil
}

func (l *stubLibrary) Search(query string) []MediaCard {
	l.mu.Lock()
	defer l.mu.Unlock()
	ql := strings.ToLower(strings.TrimSpace(query))
	var out []MediaCard
	for _, c := range l.cards {
		if strings.Contains(strings.ToLower(c.Title), ql) ||
			strings.Contains(strings.ToLower(c.OriginalTitle), ql) {
			out = append(out, c)
		}
	}
	return out
}

func (l *stubLibrary) Subscribe(fn func()) func() {
	l.mu.Lock()
	l.subs = append(l.subs, fn)
	l.mu.Unlock()
	return func() {}
}

type stubSources struct {
	mu      sync.Mutex
	sources []SourceItem
	dirs    map[string]map[string][]BrowserEntry // sourceID -> dirPath -> entries
	files   []BrowserEntry
	rescans []string
	added   []SourceConfig
	subs    []func()
}

func (s *stubSources) ListSources() []SourceItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SourceItem(nil), s.sources...)
}

func (s *stubSources) ListDir(_ context.Context, sourceID, dirPath string) ([]BrowserEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if byDir, ok := s.dirs[sourceID]; ok {
		return append([]BrowserEntry(nil), byDir[dirPath]...), nil
	}
	return nil, nil
}

func (s *stubSources) AddSource(cfg SourceConfig) (SourceItem, error) {
	s.mu.Lock()
	s.added = append(s.added, cfg)
	id := "src-" + strings.ToLower(strings.ReplaceAll(cfg.Name, " ", "-"))
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = cfg.Host
	}
	if endpoint == "" {
		endpoint = cfg.URL
	}
	if endpoint == "" {
		endpoint = cfg.LocalPath
	}
	item := SourceItem{
		ID:       id,
		Name:     cfg.Name,
		Kind:     cfg.Kind,
		Endpoint: endpoint,
		Status:   SourceOnline,
		Config:   cfg,
	}
	s.sources = append(s.sources, item)
	s.mu.Unlock()
	return item, nil
}

func (s *stubSources) UpdateSource(id string, cfg SourceConfig) (SourceItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sources {
		if s.sources[i].ID == id {
			s.sources[i].Name = cfg.Name
			s.sources[i].Kind = cfg.Kind
			s.sources[i].Config = cfg
			return s.sources[i], nil
		}
	}
	return SourceItem{}, nil
}

func (s *stubSources) RemoveSource(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.sources[:0]
	for _, src := range s.sources {
		if src.ID != id {
			out = append(out, src)
		}
	}
	s.sources = out
	return nil
}

func (s *stubSources) RescanSource(id string) error {
	s.mu.Lock()
	s.rescans = append(s.rescans, id)
	s.mu.Unlock()
	return nil
}

func (s *stubSources) SearchFiles(query string) []BrowserEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	ql := strings.ToLower(strings.TrimSpace(query))
	var out []BrowserEntry
	for _, f := range s.files {
		if strings.Contains(strings.ToLower(f.Name), ql) || strings.Contains(strings.ToLower(f.Path), ql) {
			out = append(out, f)
		}
	}
	return out
}

func (s *stubSources) Subscribe(fn func()) func() {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
	return func() {}
}

type stubDownloads struct {
	mu       sync.Mutex
	tasks    []DownloadTaskView
	enqueued []string
}

func (d *stubDownloads) ListTasks() []DownloadTaskView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]DownloadTaskView(nil), d.tasks...)
}

func (d *stubDownloads) ActiveCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, t := range d.tasks {
		if t.State == DownloadActive || t.State == DownloadQueued {
			n++
		}
	}
	return n
}

func (d *stubDownloads) Enqueue(sourceID, remotePath, title string) error {
	d.mu.Lock()
	d.enqueued = append(d.enqueued, sourceID+":"+remotePath)
	d.tasks = append(d.tasks, DownloadTaskView{
		ID:         "dl-new",
		Title:      title,
		SourceID:   sourceID,
		RemotePath: remotePath,
		TotalBytes: 1024 * 1024 * 500,
		DoneBytes:  1024 * 1024 * 50,
		State:      DownloadActive,
	})
	d.mu.Unlock()
	return nil
}

func (d *stubDownloads) Pause(id string) error {
	d.mu.Lock()
	for i := range d.tasks {
		if d.tasks[i].ID == id {
			d.tasks[i].State = DownloadPaused
		}
	}
	d.mu.Unlock()
	return nil
}

func (d *stubDownloads) Resume(id string) error {
	d.mu.Lock()
	for i := range d.tasks {
		if d.tasks[i].ID == id {
			d.tasks[i].State = DownloadActive
		}
	}
	d.mu.Unlock()
	return nil
}

func (d *stubDownloads) Cancel(id string) error {
	d.mu.Lock()
	for i := range d.tasks {
		if d.tasks[i].ID == id {
			d.tasks[i].State = DownloadCancelled
		}
	}
	d.mu.Unlock()
	return nil
}

func (d *stubDownloads) Delete(id string) error {
	d.mu.Lock()
	out := d.tasks[:0]
	for _, t := range d.tasks {
		if t.ID != id {
			out = append(out, t)
		}
	}
	d.tasks = out
	d.mu.Unlock()
	return nil
}

func (d *stubDownloads) Subscribe(func()) func() { return func() {} }

func assertDIPNear(t *testing.T, name string, got, want, tol float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(tol) {
		t.Errorf("%s = %.2f DIP, want %.2f DIP (±%.2f)", name, got, want, tol)
	}
}

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

func makeFullFixture(t *testing.T) (*config.Store, *config.HistoryStore, *stubLibrary, *stubSources, *stubDownloads) {
	t.Helper()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeLight)

	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = hist.Add(model.HistoryEntry{
		URL:      "/Users/demo/Movies/LocalClip.mp4",
		Name:     "LocalClip.mp4",
		Date:     now.Add(-2 * time.Hour),
		Progress: 12 * time.Minute,
		Duration: 45 * time.Minute,
	})
	_ = hist.Add(model.HistoryEntry{
		URL:       "https://stream.example.com/live/demo.m3u8",
		Name:      "Demo Live Stream",
		Date:      now.AddDate(0, 0, -3),
		IsNetwork: true,
		Progress:  5 * time.Minute,
		Duration:  30 * time.Minute,
	})
	_ = hist.Add(model.HistoryEntry{
		URL:      "/Users/demo/Archive/OldDoc.mkv",
		Name:     "OldDoc.mkv",
		Date:     now.AddDate(0, 0, -20),
		Progress: 20 * time.Minute,
		Duration: 20 * time.Minute,
	})

	duneCard := MediaCard{
		ID:            "m-dune",
		Kind:          MediaMovie,
		Title:         "Dune: Part Two",
		OriginalTitle: "Dune: Part Two",
		Year:          2024,
		Rating:        8.6,
		SourceID:      "src-r2",
		SourceName:    "Cloudflare R2",
		Tags:          []string{"4K", "DV"},
		Unwatched:     true,
		AddedAt:       now.Add(-1 * time.Hour),
		PlayURL:       "http://127.0.0.1:9999/dune.mkv",
	}
	severanceCard := MediaCard{
		ID:             "s-severance",
		Kind:           MediaSeries,
		Title:          "Severance",
		Year:           2022,
		Rating:         8.7,
		SourceID:       "src-nas",
		SourceName:     "Home NAS",
		Tags:           []string{"4K", "HDR10+"},
		UnwatchedCount: 3,
		Favorite:       true,
		AddedAt:        now.Add(-3 * time.Hour),
	}

	lib := &stubLibrary{
		cont: []ContinueItem{
			{
				ID:           "c-1",
				MediaID:      "s-severance",
				EpisodeID:    "ep-104",
				Title:        "Severance",
				Subtitle:     "The You You Are",
				EpisodeCode:  "S01E04",
				URL:          "http://127.0.0.1:9999/sev-s01e04.mkv",
				SourceID:     "src-nas",
				SourceName:   "Home NAS",
				SourceKind:   SourceSMB,
				SourceBadge:  "SMB",
				Position:     15 * time.Minute,
				Duration:     48 * time.Minute,
				Remaining:    33 * time.Minute,
				LastPlayedAt: now.Add(-10 * time.Minute),
				IsNextUp:     true,
				IsOffline:    true,
			},
		},
		cards: []MediaCard{duneCard, severanceCard},
		details: map[string]*MediaDetail{
			"m-dune": {
				MediaCard:    duneCard,
				Overview:     "Paul Atreides unites with Chani and the Fremen on Arrakis.",
				Genres:       []string{"Sci-Fi", "Adventure"},
				Runtime:      166 * time.Minute,
				Position:     42 * time.Minute,
				CodecSummary: "HEVC 10-bit · TrueHD Atmos",
				RemotePath:   "Movies/Dune.Part.Two.2024.2160p.DV.mkv",
				Versions: []MediaVersion{
					{ID: "v-dv", Label: "4K Dolby Vision REMUX", Resolution: "2160p", VideoCodec: "HEVC", PlayURL: "http://127.0.0.1:9999/dune-dv.mkv"},
					{ID: "v-1080", Label: "1080p SDR Offline", Resolution: "1080p", VideoCodec: "H.264", IsLocalCopy: true, PlayURL: "/offline/dune-1080.mp4"},
				},
				Stills: []string{"still-1", "still-2"},
			},
			"s-severance": {
				MediaCard: severanceCard,
				Overview:  "Mark leads a team of office workers whose memories have been surgically divided.",
				Genres:    []string{"Drama", "Sci-Fi"},
				Seasons: []Season{
					{
						Number: 1,
						Title:  "Season 1",
						Episodes: []Episode{
							{ID: "ep-101", SeasonNum: 1, EpisodeNum: 1, Title: "Good News About Hell", Runtime: 57 * time.Minute, Watched: true, PlayURL: "http://127.0.0.1:9999/sev-101.mkv"},
							{ID: "ep-102", SeasonNum: 1, EpisodeNum: 2, Title: "Half Loop", Runtime: 55 * time.Minute, SourceID: "src-nas", RemotePath: "TV/Severance/S01E02.mkv", PlayURL: "http://127.0.0.1:9999/sev-102.mkv"},
						},
					},
					{
						Number: 2,
						Title:  "Season 2",
						Episodes: []Episode{
							{ID: "ep-201", SeasonNum: 2, EpisodeNum: 1, Title: "Hello, Ms. Cobel", Runtime: 52 * time.Minute, PlayURL: "http://127.0.0.1:9999/sev-201.mkv"},
						},
					},
				},
			},
		},
	}

	srcs := &stubSources{
		sources: []SourceItem{
			{
				ID:        "src-r2",
				Name:      "Cloudflare R2",
				Kind:      SourceS3,
				Endpoint:  "https://acct.r2.cloudflarestorage.com",
				Status:    SourceOnline,
				ItemCount: 24,
				Config: SourceConfig{
					Name:           "Cloudflare R2",
					Kind:           SourceS3,
					Endpoint:       "https://acct.r2.cloudflarestorage.com",
					Region:         "auto",
					Bucket:         "cinema",
					ForcePathStyle: true,
				},
			},
			{
				ID:        "src-nas",
				Name:      "Home NAS",
				Kind:      SourceSMB,
				Endpoint:  "192.168.1.10/Media",
				Status:    SourceScanning,
				ItemCount: 86,
			},
		},
		dirs: map[string]map[string][]BrowserEntry{
			"src-r2": {
				"": {
					{SourceID: "src-r2", Path: "Cinema", Name: "Cinema", IsDir: true, ModTime: now},
					{SourceID: "src-r2", Path: "Trailer.mkv", Name: "Trailer.mkv", Size: 85 * 1024 * 1024, MediaKind: MediaVideo, PlayURL: "http://127.0.0.1:9999/trailer.mkv", ModTime: now},
				},
				"Cinema": {
					{SourceID: "src-r2", Path: "Cinema/4K HDR", Name: "4K HDR", IsDir: true, ModTime: now},
				},
				"Cinema/4K HDR": {
					{SourceID: "src-r2", Path: "Cinema/4K HDR/Dune.mkv", Name: "Dune.mkv", Size: 42 * 1024 * 1024 * 1024, MediaKind: MediaVideo, PlayURL: "http://127.0.0.1:9999/dune.mkv", ModTime: now},
				},
			},
		},
		files: []BrowserEntry{
			{SourceID: "src-r2", Path: "Cinema/4K HDR/Dune.mkv", Name: "Dune.mkv", Size: 42 * 1024 * 1024 * 1024, MediaKind: MediaVideo, PlayURL: "http://127.0.0.1:9999/dune.mkv"},
		},
	}

	dls := &stubDownloads{
		tasks: []DownloadTaskView{
			{
				ID:               "dl-1",
				Title:            "Dune: Part Two",
				SourceID:         "src-r2",
				SourceName:       "Cloudflare R2",
				TotalBytes:       10 * 1024 * 1024 * 1024,
				DoneBytes:        4 * 1024 * 1024 * 1024,
				SpeedBytesPerSec: 25 * 1024 * 1024,
				ETA:              4 * time.Minute,
				State:            DownloadActive,
			},
			{
				ID:         "dl-2",
				Title:      "Severance S01E01",
				SourceID:   "src-nas",
				SourceName: "Home NAS",
				LocalPath:  "/Users/demo/Downloads/Severance.S01E01.mkv",
				TotalBytes: 2 * 1024 * 1024 * 1024,
				DoneBytes:  2 * 1024 * 1024 * 1024,
				State:      DownloadCompleted,
			},
			{
				ID:         "dl-3",
				Title:      "Broken Stream",
				SourceID:   "src-r2",
				SourceName: "Cloudflare R2",
				TotalBytes: 500 * 1024 * 1024,
				DoneBytes:  100 * 1024 * 1024,
				State:      DownloadFailed,
				Error:      "connection reset",
			},
		},
	}

	return cfg, hist, lib, srcs, dls
}

func TestWelcomeAndSettingsSidebarPixelParity(t *testing.T) {
	const tol float32 = 0.5
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	sw := settings.New(settings.SettingsDeps{Config: cfg})
	ww := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	st := ui.NewTester(sw.View(), 1080, 720)
	t.Cleanup(st.Close)
	wt := ui.NewTester(ww.View(), 1080, 720)
	t.Cleanup(wt.Close)

	for _, tc := range []struct {
		name     string
		titleBar ui.TitleBar
	}{
		{"macos_inset_20", ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20}},
		{"macos_inset_22", ui.TitleBar{Height: 52, Left: 80, Bottom: 30, ControlsLeft: 22}},
		{"fallback_0", ui.TitleBar{Height: 48, Left: 0, Bottom: 0, ControlsLeft: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st.SetTitleBar(tc.titleBar)
			st.Frame()
			wt.SetTitleBar(tc.titleBar)
			wt.Frame()

			sSearch, ok := st.Find("Search Settings")
			if !ok {
				t.Fatal("Search Settings not found")
			}
			wSearch, ok := wt.Find("Search Welcome")
			if !ok {
				t.Fatal("Search Welcome not found")
			}
			wLogo, ok := wt.Find("BeePlayer Brand Logo")
			if !ok {
				t.Fatal("BeePlayer Brand Logo not found")
			}
			assertDIPNear(t, "logo.Left parity", wLogo.X, sSearch.X, tol)
			assertDIPNear(t, "search.Left parity", wSearch.X, sSearch.X, tol)
			assertDIPNear(t, "search.Right parity", wSearch.X+wSearch.W, sSearch.X+sSearch.W, tol)
			if wSearch.Y <= wLogo.Y+wLogo.H {
				t.Errorf("expected Welcome search (Y=%.1f) below brand logo (Bottom=%.1f)", wSearch.Y, wLogo.Y+wLogo.H)
			}

			sIcon, ok := st.Find("Settings Search Icon")
			if !ok {
				t.Fatal("Settings Search Icon not found")
			}
			wIcon, ok := wt.Find("Welcome Search Icon")
			if !ok {
				t.Fatal("Welcome Search Icon not found")
			}
			assertDIPNear(t, "searchIcon.Left parity", wIcon.X, sIcon.X, tol)
			assertDIPNear(t, "searchIcon.Width parity", wIcon.W, sIcon.W, tol)

			wantLabelX := studio.SidebarOuterPadLeft(tc.titleBar) + studio.SidebarInnerPadX + studio.SidebarIconBoxSize + studio.SidebarIconGap
			for _, navID := range []string{NavHome, NavRecents, NavAllMedia, NavDownloads} {
				iconRect, ok := wt.Find("Sidebar Icon " + navID)
				if !ok {
					t.Fatalf("Welcome Sidebar Icon %q not found", navID)
				}
				assertDIPNear(t, navID+" icon.Left", iconRect.X, wIcon.X, tol)
				assertDIPNear(t, navID+" icon.Width", iconRect.W, studio.SidebarIconBoxSize, tol)

				lblRect, ok := wt.Find("Sidebar Label " + navID)
				if !ok {
					t.Fatalf("Welcome Sidebar Label %q not found", navID)
				}
				assertDIPNear(t, navID+" label.Left", lblRect.X, wantLabelX, tol)
			}

			sHeader, ok := st.Find("Settings Header")
			if !ok {
				t.Fatal("Settings Header not found")
			}
			wHeader, ok := wt.Find("Welcome Header")
			if !ok {
				t.Fatal("Welcome Header not found")
			}
			assertDIPNear(t, "header.Height parity", wHeader.H, sHeader.H, tol)

			sTitle, ok := st.Find("Settings Page Title")
			if !ok {
				t.Fatal("Settings Page Title not found")
			}
			wTitle, ok := wt.Find("Welcome Page Title")
			if !ok {
				t.Fatal("Welcome Page Title not found")
			}
			// Settings header aligns to CardInnerRailX (28 + 17 = 45 DIP);
			// Welcome header uses FlushLeft so it aligns flush with ContentPadX (28 DIP).
			assertDIPNear(t, "settings pageTitle.Left", sTitle.X, studio.SidebarWidth+studio.ContentPadX+studio.CardInnerRailX, tol)
			assertDIPNear(t, "welcome pageTitle.Left", wTitle.X, studio.SidebarWidth+studio.ContentPadX, tol)
		})
	}

	assertReactiveClean(t, wt)
}

func TestWelcomeAdaptiveHomePureLocalVsFullLibrary(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	t.Run("pure_local_mode", func(t *testing.T) {
		w := New(WelcomeDeps{
			Config:  cfg,
			History: hist,
		})
		tt := ui.NewTester(w.View(), 1080, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		// Pure-local mode MUST show Quick Open Card and Recent Local & Streams,
		// and hide empty library rows.
		if _, ok := tt.Find("Quick Open Card"); !ok {
			t.Fatal("expected Quick Open Card in pure-local mode")
		}
		if !tt.HasText("Recent Local & Streams") || !tt.HasText("LocalClip.mp4") {
			t.Fatalf("expected Recent Local & Streams with LocalClip.mp4, texts=%v", tt.Texts())
		}
		if tt.HasText("Recently Added") {
			t.Fatal("did not expect Recently Added row in pure-local mode")
		}

		// Dismissing Quick Open Card hides it cleanly.
		if err := tt.Click("Dismiss"); err != nil {
			t.Fatalf("click Dismiss: %v", err)
		}
		tt.Frame()
		if _, ok := tt.Find("Quick Open Card"); ok {
			t.Fatal("Quick Open Card should hide after clicking Dismiss")
		}

		// Toggle Recent Local & Streams density to List View.
		if err := tt.Click("Home List View"); err != nil {
			t.Fatalf("click Home List View: %v", err)
		}
		tt.Frame()
		if _, ok := tt.Find("Home Recents List Card"); !ok {
			t.Fatal("expected Home Recents List Card after switching density to list")
		}

		assertReactiveClean(t, tt)
	})

	t.Run("full_library_mode", func(t *testing.T) {
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
		})
		tt := ui.NewTester(w.View(), 1080, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		// Full-library mode MUST hide Quick Open Card automatically.
		if _, ok := tt.Find("Quick Open Card"); ok {
			t.Fatal("Quick Open Card should be hidden when >= 1 source is configured")
		}
		for _, want := range []string{"Continue Watching", "Recent Local & Streams", "Recently Added", "Dune: Part Two", "Severance"} {
			if !tt.HasText(want) {
				t.Errorf("full-library home missing %q", want)
			}
		}
		// Active downloads badge in sidebar should display "1".
		if _, ok := tt.Find("Active Downloads Badge"); !ok {
			t.Error("expected Active Downloads Badge in sidebar when active download > 0")
		}

		assertReactiveClean(t, tt)
	})
}

func TestWelcomeNavigationSearchDetailBrowserAndSourceForm(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	var played []string

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayURL:   func(u string) { played = append(played, u) },
			PlayFiles: func(ps []string) { played = append(played, ps...) },
		},
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Sidebar navigation: single unified Library entry + in-page category tabs
	if err := tt.Click("Library"); err != nil {
		t.Fatalf("click Library: %v", err)
	}
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav = %q, want %q", got, NavAllMedia)
	}
	if got := w.libraryCategory.Peek(); got != CategoryAll {
		t.Fatalf("libraryCategory = %q, want %q", got, CategoryAll)
	}
	if !tt.HasText("Dune: Part Two") || !tt.HasText("Severance") {
		t.Fatalf("Library All Media poster grid missing expected titles")
	}

	// Switch in-page category tabs: Movies -> TV Shows -> Favorites -> All Media
	if err := tt.Click("Movies"); err != nil {
		t.Fatalf("click Movies category tab: %v", err)
	}
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategoryMovies {
		t.Fatalf("libraryCategory after Movies tab = %q, want %q", got, CategoryMovies)
	}
	if !tt.HasText("Dune: Part Two") || tt.HasText("Severance") {
		t.Fatalf("Movies category tab should isolate movie titles")
	}
	if err := tt.Click("TV Shows"); err != nil {
		t.Fatalf("click TV Shows category tab: %v", err)
	}
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategorySeries {
		t.Fatalf("libraryCategory after TV Shows tab = %q, want %q", got, CategorySeries)
	}
	if !tt.HasText("Severance") || tt.HasText("Dune: Part Two") {
		t.Fatalf("TV Shows category tab should isolate series titles")
	}
	if err := tt.Click("Favorites"); err != nil {
		t.Fatalf("click Favorites category tab: %v", err)
	}
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategoryFavorites {
		t.Fatalf("libraryCategory after Favorites tab = %q, want %q", got, CategoryFavorites)
	}
	if err := tt.Click("All Media"); err != nil {
		t.Fatalf("click All Media category tab: %v", err)
	}
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategoryAll {
		t.Fatalf("libraryCategory after All Media tab = %q, want %q", got, CategoryAll)
	}

	// Backwards-compatible SelectNav(NavMovies / NavSeries / NavFavorites) routes into unified Library
	w.SelectNav(NavMovies)
	tt.Frame()
	if w.selectedNav.Peek() != NavAllMedia || w.libraryCategory.Peek() != CategoryMovies {
		t.Fatalf("SelectNav(NavMovies) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.libraryCategory.Peek(), NavAllMedia, CategoryMovies)
	}
	w.SelectNav(NavSeries)
	tt.Frame()
	if w.selectedNav.Peek() != NavAllMedia || w.libraryCategory.Peek() != CategorySeries {
		t.Fatalf("SelectNav(NavSeries) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.libraryCategory.Peek(), NavAllMedia, CategorySeries)
	}
	w.SelectNav(NavFavorites)
	tt.Frame()
	if w.selectedNav.Peek() != NavAllMedia || w.libraryCategory.Peek() != CategoryFavorites {
		t.Fatalf("SelectNav(NavFavorites) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.libraryCategory.Peek(), NavAllMedia, CategoryFavorites)
	}

	// Home's "View All" links route cleanly to unified Library with the matching category selected
	w.SelectNav(NavHome)
	tt.Resize(1080, 1400)
	tt.Frame()
	if err := tt.Click("View All Movies"); err != nil {
		t.Fatalf("click Home View All Movies: %v", err)
	}
	tt.Frame()
	if w.selectedNav.Peek() != NavAllMedia || w.libraryCategory.Peek() != CategoryMovies {
		t.Fatalf("Home View All Movies = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.libraryCategory.Peek(), NavAllMedia, CategoryMovies)
	}
	w.SelectNav(NavHome)
	tt.Frame()
	if err := tt.Click("View All Recently Added"); err != nil {
		t.Fatalf("click Home View All Recently Added: %v", err)
	}
	tt.Frame()
	if w.selectedNav.Peek() != NavAllMedia || w.libraryCategory.Peek() != CategoryAll {
		t.Fatalf("Home View All Recently Added = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.libraryCategory.Peek(), NavAllMedia, CategoryAll)
	}
	tt.Resize(1080, 720)
	tt.Frame()

	// Filter to HDR · DV via unified Library Filter dropdown
	if err := tt.Click("Library Filter"); err != nil {
		t.Fatalf("open Library Filter dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("HDR · DV"); err != nil {
		t.Fatalf("select HDR · DV filter option: %v", err)
	}
	tt.Frame()
	if got := w.libraryFilter.Peek(); got != FilterHDR {
		t.Fatalf("libraryFilter = %q, want %q", got, FilterHDR)
	}
	if !tt.HasText("Dune: Part Two") {
		t.Fatal("HDR filter should retain Dune: Part Two")
	}

	// 2. Detail view push, interact (favorite, lock match, rematch), and pop back via Back / Esc
	w.OpenDetail("m-dune")
	tt.Frame()
	if !tt.HasText("Paul Atreides unites with Chani") {
		t.Fatal("Detail view did not render movie overview")
	}
	if err := tt.Click("Favorite"); err != nil {
		t.Fatalf("click Favorite: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Favorited") {
		t.Fatal("expected Favorited after toggling Favorite")
	}
	if err := tt.Click("Lock Match"); err != nil {
		t.Fatalf("click Lock Match: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Match Locked") {
		t.Fatal("expected Match Locked badge")
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back: %v", err)
	}
	tt.Frame()
	if got := w.detailID.Peek(); got != "" {
		t.Fatalf("detailID after Back = %q, want empty", got)
	}
	if got := w.selectedNav.Peek(); got != NavAllMedia {
		t.Fatalf("selectedNav after Back = %q, want %q", got, NavAllMedia)
	}

	// TV Series detail with seasons & episodes
	w.OpenDetail("s-severance")
	tt.Frame()
	if !tt.HasText("Good News About Hell") {
		t.Fatal("expected Season 1 episode to render")
	}
	if err := tt.Click("Season 2"); err != nil {
		t.Fatalf("click Season 2 tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Hello, Ms. Cobel") {
		t.Fatal("expected Season 2 episode after switching season tab")
	}
	tt.KeyPress(0, ui.KeyEscape)
	tt.Frame()
	if got := w.detailID.Peek(); got != "" {
		t.Fatalf("Escape should pop detail view, got %q", got)
	}

	// 3. Instant inline search + Esc clear
	w.searchQuery.Set("Dune")
	tt.Frame()
	if !tt.HasText("Media Library") || !tt.HasText("Source Files") {
		t.Fatalf("expected grouped search results for Dune, texts=%v", tt.Texts())
	}
	tt.KeyPress(0, ui.KeyEscape)
	tt.Frame()
	if got := w.searchQuery.Peek(); got != "" {
		t.Fatalf("searchQuery after Escape = %q, want empty", got)
	}

	// 4. Source Browser breadcrumb navigation & play/download
	w.OpenSource("src-r2")
	tt.Frame()
	if !tt.HasText("Cinema") || !tt.HasText("Trailer.mkv") {
		t.Fatalf("R2 root listing missing expected entries, texts=%v", tt.Texts())
	}
	if err := tt.Click("Cinema"); err != nil {
		t.Fatalf("click Cinema folder: %v", err)
	}
	tt.Frame()
	if got := w.browserPath.Peek(); got != "Cinema" {
		t.Fatalf("browserPath = %q, want Cinema", got)
	}
	if err := tt.Click("4K HDR"); err != nil {
		t.Fatalf("click 4K HDR folder: %v", err)
	}
	tt.Frame()
	if got := w.browserPath.Peek(); got != "Cinema/4K HDR" {
		t.Fatalf("browserPath = %q, want Cinema/4K HDR", got)
	}
	if err := tt.Click("Dune.mkv"); err != nil {
		t.Fatalf("click Dune.mkv to play: %v", err)
	}
	if len(played) == 0 || played[len(played)-1] != "http://127.0.0.1:9999/dune.mkv" {
		t.Fatalf("expected Dune.mkv playback callback, got %v", played)
	}
	// Click root breadcrumb to navigate back to root.
	if err := tt.Click("Breadcrumb Root Cloudflare R2"); err != nil {
		t.Fatalf("click root breadcrumb: %v", err)
	}
	tt.Frame()
	if got := w.browserPath.Peek(); got != "" {
		t.Fatalf("browserPath after root breadcrumb = %q, want empty", got)
	}

	// 5. Add Source Modal: Cloudflare R2 / S3 (with region default "auto" & path-style) AND SMB
	w.openAddSourceModal()
	tt.Frame()
	if _, ok := tt.Find("Add Source Sheet"); !ok {
		t.Fatal("Add Source Sheet not rendered")
	}
	if err := tt.Click("Source Type R2 / S3"); err != nil {
		t.Fatalf("select R2 / S3 source type: %v", err)
	}
	tt.Frame()
	if got := w.sourceForm.region.Peek(); got != "auto" {
		t.Fatalf("default S3/R2 region = %q, want auto", got)
	}
	if !w.sourceForm.forcePathStyle.Peek() {
		t.Fatal("expected ForcePathStyle default true for R2/S3")
	}
	w.sourceForm.name.Set("My R2 Vault")
	w.sourceForm.endpoint.Set("https://demo.r2.cloudflarestorage.com")
	w.sourceForm.bucket.Set("media-vault")
	w.sourceForm.prefix.Set("films/")
	w.sourceForm.accessKeyID.Set("AKIA_TEST")
	w.sourceForm.secretAccessKey.Set("SECRET_TEST")
	w.sourceForm.publicBaseURL.Set("https://cdn.demo.dev")
	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatal("source modal should close after valid save")
	}
	if len(srcs.added) != 1 || srcs.added[0].Kind != SourceS3 || srcs.added[0].Region != "auto" || srcs.added[0].Bucket != "media-vault" {
		t.Fatalf("unexpected added S3 source: %+v", srcs.added)
	}

	// Add an SMB source as well
	w.openAddSourceModal()
	tt.Frame()
	if err := tt.Click("Source Type SMB"); err != nil {
		t.Fatalf("select SMB source type: %v", err)
	}
	tt.Frame()
	w.sourceForm.name.Set("Studio NAS")
	w.sourceForm.host.Set("10.0.0.5")
	w.sourceForm.share.Set("Videos")
	w.sourceForm.guest.Set(true)
	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source (SMB): %v", err)
	}
	tt.Frame()
	if len(srcs.added) != 2 || srcs.added[1].Kind != SourceSMB || srcs.added[1].Share != "Videos" || !srcs.added[1].Guest {
		t.Fatalf("unexpected added SMB source: %+v", srcs.added)
	}

	// 6. Recents page: time groups (Today / This Week / Earlier) + filter pills
	w.SelectNav(NavRecents)
	tt.Frame()
	for _, grp := range []string{"Today", "This Week", "Earlier"} {
		if !tt.HasText(grp) {
			t.Errorf("Recents page missing time group %q", grp)
		}
	}
	if err := tt.Click("Network"); err != nil {
		t.Fatalf("click Network filter: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Demo Live Stream") || tt.HasText("LocalClip.mp4") {
		t.Fatalf("Network filter did not isolate network history entries")
	}

	// 7. Downloads page: Active / Completed / Failed + Pause/Play actions
	w.SelectNav(NavDownloads)
	tt.Frame()
	for _, sec := range []string{"Active", "Completed", "Failed & Cancelled"} {
		if !tt.HasText(sec) {
			t.Errorf("Downloads page missing section %q", sec)
		}
	}
	if err := tt.Click("Pause Dune: Part Two"); err != nil {
		t.Fatalf("click Pause: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Paused") {
		t.Error("expected Paused state after clicking Pause")
	}
	if err := tt.Click("Play Severance S01E01"); err != nil {
		t.Fatalf("click Play completed download: %v", err)
	}
	if played[len(played)-1] != "/Users/demo/Downloads/Severance.S01E01.mkv" {
		t.Fatalf("expected completed download local file playback, got %v", played)
	}

	// 8. Live locale switching across zh-Hans, ja, ko, en
	t.Cleanup(func() { tt.SetLocale("") })
	for _, tc := range []struct {
		loc  string
		home string
	}{
		{i18n.LangChineseSimplified, "首页"},
		{i18n.LangJapanese, "ホーム"},
		{i18n.LangKorean, "홈"},
		{i18n.LangEnglish, "Home"},
	} {
		tt.SetLocale(tc.loc)
		tt.Frame()
		if !tt.HasText(tc.home) {
			t.Errorf("locale %s: expected sidebar nav %q", tc.loc, tc.home)
		}
	}

	assertReactiveClean(t, tt)
}

func TestGroupRecentsByTime(t *testing.T) {
	now := time.Date(2026, 6, 15, 14, 0, 0, 0, time.Local)
	entries := []model.HistoryEntry{
		{URL: "a.mp4", Name: "Today File", Date: now.Add(-1 * time.Hour)},
		{URL: "b.mp4", Name: "Week File", Date: now.AddDate(0, 0, -2)},
		{URL: "c.mp4", Name: "Older File", Date: now.AddDate(0, 0, -14)},
	}
	groups := GroupRecentsByTime(entries, now)
	if len(groups) != 3 {
		t.Fatalf("got %d time groups, want 3", len(groups))
	}
	if groups[0].Key != "today" || len(groups[0].Entries) != 1 {
		t.Errorf("group[0] = %+v, want today with 1 entry", groups[0])
	}
	if groups[1].Key != "week" || len(groups[1].Entries) != 1 {
		t.Errorf("group[1] = %+v, want week with 1 entry", groups[1])
	}
	if groups[2].Key != "earlier" || len(groups[2].Entries) != 1 {
		t.Errorf("group[2] = %+v, want earlier with 1 entry", groups[2])
	}
}

func TestWelcomeSourceModalEscapeAndMotion(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Navigate into a detail view, then open the Add Source modal over it.
	w.OpenDetail("m-dune")
	tt.Frame()
	if got := w.detailID.Peek(); got != "m-dune" {
		t.Fatalf("detailID = %q, want m-dune", got)
	}

	w.openAddSourceModal()
	tt.Frame()
	if _, ok := tt.Find("Add Source Sheet"); !ok {
		t.Fatal("Add Source Sheet not rendered")
	}
	tt.Advance(40 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected Add Source Sheet enter transition to be animating")
	}
	tt.Advance(260 * time.Millisecond)

	// Pressing Escape must close ONLY the source modal without popping detail view.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatal("Escape should close Add Source Sheet")
	}
	if got := w.detailID.Peek(); got != "m-dune" {
		t.Fatalf("Escape while modal open should not pop detail view; detailID = %q", got)
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected Add Source Sheet exit transition to be animating")
	}
	tt.Advance(260 * time.Millisecond)

	// Inline rematch strip animates cleanly on open and close.
	w.rematchOpen.Set(true)
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected rematch strip enter transition to be animating")
	}
	tt.Advance(260 * time.Millisecond)
	w.rematchOpen.Set(false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected rematch strip exit transition to be animating")
	}
	tt.Advance(260 * time.Millisecond)

	// Drag overlay animates cleanly on enter and exit.
	w.dragOver.Set(true)
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected drag overlay enter transition to be animating")
	}
	tt.Advance(260 * time.Millisecond)
	w.dragOver.Set(false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if !tt.Animating() {
		t.Error("expected drag overlay exit transition to be animating")
	}
	tt.Advance(260 * time.Millisecond)

	// Second Escape (with modal closed) now pops detail view.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := w.detailID.Peek(); got != "" {
		t.Fatalf("second Escape should pop detail view; detailID = %q", got)
	}

	assertReactiveClean(t, tt)
}

func waitUntilCondition(t *testing.T, tt *ui.Tester, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for async UI update")
}

func TestWelcomeRematchDialogSearchAndApply(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	lib.searchResult = []RematchCandidate{
		{
			ProviderID:    "tmdb",
			ProviderName:  "TMDB",
			ExternalID:    "693134",
			Title:         "Dune: Part Two",
			OriginalTitle: "Dune: Part Two (2024)",
			Year:          2024,
			Overview:      "Follow the mythic journey of Paul Atreides as he unites with Chani and the Fremen.",
		},
		{
			ProviderID:   "bangumi",
			ProviderName: "Bangumi",
			ExternalID:   "bgm-42",
			Title:        "Dune Messiah",
			Year:         2026,
			Overview:     "Alternate candidate for verifying exact providerID and externalID selection.",
		},
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	w.OpenDetail("m-dune")
	tt.Frame()

	if err := tt.Click("Rematch"); err != nil {
		t.Fatalf("click Rematch: %v", err)
	}
	waitUntilCondition(t, tt, func() bool {
		return tt.HasText("Dune Messiah") && tt.HasText("Bangumi")
	})

	if _, ok := tt.Find("Rematch Dialog"); !ok {
		t.Fatal("Rematch Dialog not found")
	}
	if got := w.rematchQuery.Peek(); got != "Dune: Part Two" {
		t.Fatalf("rematchQuery = %q, want prefilled title Dune: Part Two", got)
	}
	if !w.rematchLock.Peek() {
		t.Fatal("expected Lock match after applying to default to true")
	}

	// Apply the second candidate and verify exact providerID, externalID, lock=true.
	if err := tt.Click("Apply Dune Messiah"); err != nil {
		t.Fatalf("click Apply Dune Messiah: %v", err)
	}
	waitUntilCondition(t, tt, func() bool {
		return !w.rematchOpen.Peek()
	})
	tt.Advance(260 * time.Millisecond)
	tt.Frame()

	lib.mu.Lock()
	applied := append([]appliedRematchCall(nil), lib.appliedRematch...)
	lib.mu.Unlock()
	if len(applied) != 1 {
		t.Fatalf("appliedRematch calls = %d, want 1", len(applied))
	}
	if applied[0].mediaID != "m-dune" || applied[0].providerID != "bangumi" || applied[0].externalID != "bgm-42" || !applied[0].lock {
		t.Fatalf("unexpected ApplyRematch call: %+v", applied[0])
	}
	if !tt.HasText("Dune Messiah") || !tt.HasText("Match Locked") {
		t.Fatalf("expected refreshed detail view with new title and Match Locked badge, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeRematchDialogNoScrapersCTA(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	lib.searchErr = ErrNoScrapers

	var settingsPages []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			OpenSettingsWindow: func(pageID string) {
				settingsPages = append(settingsPages, pageID)
			},
		},
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	w.OpenDetail("m-dune")
	tt.Frame()

	if err := tt.Click("Rematch"); err != nil {
		t.Fatalf("click Rematch: %v", err)
	}
	waitUntilCondition(t, tt, func() bool {
		_, ok := tt.Find("Rematch No Scrapers Card")
		return ok
	})

	if !tt.HasText("No metadata scrapers configured") {
		t.Fatalf("expected no-scrapers message, texts=%v", tt.Texts())
	}
	if err := tt.Click("Open Library Settings…"); err != nil {
		t.Fatalf("click Open Library Settings…: %v", err)
	}
	tt.Frame()

	if w.rematchOpen.Peek() {
		t.Fatal("expected Rematch Dialog to close after clicking Open Library Settings…")
	}
	if len(settingsPages) != 1 || settingsPages[0] != "library" {
		t.Fatalf("OpenSettingsWindow calls = %v, want [library]", settingsPages)
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeLiveScanAndScrapeProgressBanners(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := studio.SidebarWidth + studio.ContentPadX
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	// Attach live scanning progress to Home NAS (src-nas, Status == SourceScanning).
	srcs.sources[1].ScanProgress = &ScanProgressView{
		Phase:   "scanning",
		Visited: 42,
		Updated: 12,
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// 1. Home view displays live scanning banner flush-left on the 28 DIP rail.
	homeBanner, ok := tt.Find("Home Scan Progress Banner")
	if !ok {
		t.Fatal("expected Home Scan Progress Banner while source is scanning")
	}
	assertDIPNear(t, "homeScanBanner.X", homeBanner.X, wantContentX, tol)
	if !tt.HasText("Scanning · 42 files (12 updated)") {
		t.Fatalf("expected scanning progress text on Home, texts=%v", tt.Texts())
	}

	// 2. Source Browser view displays live scanning banner for the viewed source.
	w.OpenSource("src-nas")
	tt.Frame()
	browserBanner, ok := tt.Find("Browser Scan Progress Banner")
	if !ok {
		t.Fatal("expected Browser Scan Progress Banner when viewing scanning source")
	}
	assertDIPNear(t, "browserScanBanner.X", browserBanner.X, wantContentX, tol)
	if !tt.HasText("Scanning · 42 files (12 updated)") {
		t.Fatalf("expected scanning progress text on Browser, texts=%v", tt.Texts())
	}

	// 3. Switch to global scraping progress (no active source scan) on Library view.
	srcs.sources[1].Status = SourceOnline
	srcs.sources[1].ScanProgress = nil
	lib.mu.Lock()
	lib.scrapeProgress = &ScanProgressView{
		Phase:        "scraping",
		ScrapeDone:   3,
		ScrapeTotal:  18,
		CurrentTitle: "Dune: Part Two",
	}
	lib.mu.Unlock()
	w.SelectNav(NavAllMedia)
	w.Refresh()
	tt.Frame()

	libBanner, ok := tt.Find("Library Scan Progress Banner")
	if !ok {
		t.Fatal("expected Library Scan Progress Banner during global scraping")
	}
	assertDIPNear(t, "libraryScanBanner.X", libBanner.X, wantContentX, tol)
	if _, ok := tt.Find("Library Scan Progress Banner Bar"); !ok {
		t.Fatal("expected progress bar when ScrapeTotal > 0")
	}
	if !tt.HasText("Scraping 3/18 · Dune: Part Two") {
		t.Fatalf("expected scraping progress text on Library, texts=%v", tt.Texts())
	}

	// Empty CurrentTitle omits the separator cleanly.
	lib.mu.Lock()
	lib.scrapeProgress.CurrentTitle = ""
	lib.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if !tt.HasText("Scraping 3/18") {
		t.Fatalf("expected scraping progress without title separator, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeLibraryFilteredEmptyResetFilter(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	// Replace library items with a single watched 1080p SDR movie so HDR filter returns 0 items.
	lib.cards = []MediaCard{
		{
			ID:        "m-sdr",
			Kind:      MediaMovie,
			Title:     "Classic Drama",
			Year:      1999,
			Unwatched: false,
			Tags:      []string{"1080p"},
		},
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	w.SelectNav(NavAllMedia)
	tt.Frame()

	if !tt.HasText("Classic Drama") {
		t.Fatal("expected Classic Drama in unfiltered library")
	}

	// Select HDR · DV filter -> filtered empty state with Reset Filter button (not Add Source).
	if err := tt.Click("Library Filter"); err != nil {
		t.Fatalf("open Library Filter dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("HDR · DV"); err != nil {
		t.Fatalf("select HDR · DV: %v", err)
	}
	tt.Frame()

	if !tt.HasText("No titles match this filter") {
		t.Fatalf("expected filtered empty state message, texts=%v", tt.Texts())
	}
	if tt.HasText("Your media library is empty") {
		t.Fatal("filtered empty state should not show empty-library onboarding message")
	}

	// Clicking Reset Filter restores FilterAll and brings Classic Drama back.
	if err := tt.Click("Reset Filter"); err != nil {
		t.Fatalf("click Reset Filter: %v", err)
	}
	tt.Frame()

	if got := w.libraryFilter.Peek(); got != FilterAll {
		t.Fatalf("libraryFilter after Reset Filter = %q, want %q", got, FilterAll)
	}
	if !tt.HasText("Classic Drama") {
		t.Fatalf("expected Classic Drama after Reset Filter, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}
