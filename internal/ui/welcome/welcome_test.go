package welcome

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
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
	mu             sync.Mutex
	cont           []ContinueItem
	cards          []MediaCard
	details        map[string]*MediaDetail
	watched        []string
	rematch        map[string]string
	searchQueries  []string
	searchResult   []RematchCandidate
	searchErr      error
	appliedRematch []appliedRematchCall
	applyErr       error
	scrapeProgress *ScanProgressView
	scraperStatus  *ScraperStatusView
	subs           []func()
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

func (l *stubLibrary) ScraperStatus() ScraperStatusView {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.scraperStatus != nil {
		return *l.scraperStatus
	}
	return ScraperStatusView{HasMovieSeriesScraper: true}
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

func TestOpenMediaLink(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
	tt := ui.NewTester(w.View(), 1080, 960)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	t.Cleanup(func() { tt.SetLocale("") })
	w.SelectNav(NavSeries)
	w.selectCatalogSource(indexScope)
	w.OpenDetail("s-severance")
	tt.Frame()

	w.OpenMediaLink(model.MediaLink{Query: "Dune"})
	tt.Advance(time.Second)
	if w.CurrentNav() != NavAllMedia || w.detailID.Peek() != "" || w.libraryCategory.Peek() != CategoryAll {
		t.Fatal("search link did not open the unfiltered library")
	}
	findButtonUnclipped(t, tt, "Dune: Part Two")
	if input, ok := tt.AccessNamed("Search Welcome"); !ok || input.Value != "Dune" {
		t.Fatalf("search link did not fill the search field: %+v", input)
	}

	w.OpenMediaLink(model.MediaLink{ItemID: "m-dune"})
	tt.Advance(time.Second)
	if w.detailID.Peek() != "m-dune" {
		t.Fatal("detail link did not open the selected work")
	}
	findUnclipped(t, tt, "Detail Hero Title")
	w.OpenMediaLink(model.MediaLink{ItemID: "s-severance", EpisodeID: "ep-201"})
	tt.Advance(time.Second)
	if w.detailSeason.Peek() != 2 || w.detailEpisodeQuery.Peek() != "S02E01" {
		t.Fatal("episode link did not select the linked season and episode")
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
			wRail, ok := wt.Find("Welcome Sidebar Rail")
			if !ok {
				t.Fatal("Welcome Sidebar Rail not found")
			}
			assertDIPNear(t, "welcome rail.Width", wRail.W, SidebarRailWidth, tol)

			if _, exists := wt.Find("BeePlayer Brand Logo"); exists {
				t.Fatal("did not expect BeePlayer Brand Logo in sidebar rail")
			}
			railCenterX := (SidebarRailWidth - SidebarRailBorderW) / 2

			for _, navID := range []string{NavHome, NavAllMedia, NavSources, NavMe} {
				iconRect, ok := wt.Find("Sidebar Icon " + navID)
				if !ok {
					t.Fatalf("Welcome Sidebar Icon %q not found", navID)
				}
				assertDIPNear(t, navID+" icon.CenterX", iconRect.X+iconRect.W/2, railCenterX, tol)
				assertDIPNear(t, navID+" icon.Width", iconRect.W, SidebarItemIconSize, tol)
			}

			// Settings keeps its Kubai Studio 236 DIP sidebar search alignment untouched.
			sIcon, ok := st.Find("Settings Search Icon")
			if !ok {
				t.Fatal("Settings Search Icon not found")
			}
			assertDIPNear(t, "settings searchIcon.Left", sIcon.X, sSearch.X+studio.SidebarInnerPadX, tol)

			sHeader, ok := st.Find("Settings Header")
			if !ok {
				t.Fatal("Settings Header not found")
			}
			wHeader, ok := wt.Find("Welcome Header")
			if !ok {
				t.Fatal("Welcome Header not found")
			}
			_ = sHeader
			topPad := sidebarRailTopSpacer(tc.titleBar, false)
			wantHeaderH := topPad + SidebarItemTileSize + topPad
			assertDIPNear(t, "welcome header.Height", wHeader.H, wantHeaderH, tol)
			wHome := findButtonUnclipped(t, wt, "Home")
			wLetter, ok := wt.Find("BeePlayer Brand Lettering")
			if !ok {
				t.Fatal("BeePlayer Brand Lettering not found")
			}
			assertDIPNear(t, "welcome lettering.CenterY == home.CenterY", wLetter.Y+wLetter.H/2, wHome.Y+wHome.H/2, tol)

			sTitle, ok := st.Find("Settings Page Title")
			if !ok {
				t.Fatal("Settings Page Title not found")
			}
			// Settings header aligns to the centered reading column's CardInnerRailX
			// (matching the first settings card beneath it at any window width);
			// Welcome minimalist top-level header omits redundant page title labels.
			sCard, ok := st.Find("Settings Card general:appearance-&-language 0")
			if !ok {
				t.Fatal("Settings first card not found")
			}
			assertDIPNear(t, "settings pageTitle.Left", sTitle.X, sCard.X+studio.CardInnerRailX, tol)
			if _, exists := wt.Find("Welcome Page Title"); exists {
				t.Fatal("did not expect redundant Welcome Page Title on Welcome Home")
			}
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

		// Pure-local mode MUST show Quick Open Card and Continue Watching,
		// omit the duplicate Recent Local & Streams shelf on Home, and hide empty library rows.
		if _, ok := tt.Find("Quick Open Card"); !ok {
			t.Fatal("expected Quick Open Card in pure-local mode")
		}
		if !tt.HasText("Continue Watching") || !tt.HasText("LocalClip.mp4") {
			t.Fatalf("expected Continue Watching with LocalClip.mp4, texts=%v", tt.Texts())
		}
		if tt.HasText("Recent Local & Streams") {
			t.Fatal("did not expect Recent Local & Streams section on Home")
		}
		if _, ok := tt.Find("Home Recents Row"); ok {
			t.Fatal("did not expect Home Recents Row on Home")
		}
		if tt.HasText("Recently Added") {
			t.Fatal("did not expect Recently Added row in pure-local mode")
		}

		// Dismissing Quick Open Card hides it cleanly.
		w.scrollFor(NavHome).ScrollTo(0, 180)
		tt.Frame()
		if err := tt.Click("Dismiss"); err != nil {
			t.Fatalf("click Dismiss: %v", err)
		}
		tt.Frame()
		if _, ok := tt.Find("Quick Open Card"); ok {
			t.Fatal("Quick Open Card should hide after clicking Dismiss")
		}

		// Dedicated Recents sidebar page still renders all recent entries cleanly.
		w.SelectNav(NavRecents)
		tt.Frame()
		for _, entry := range hist.Entries() {
			if !tt.HasText(entry.Name) {
				t.Fatalf("dedicated Recents page missing %q, texts=%v", entry.Name, tt.Texts())
			}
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

		// Full-library mode MUST hide Quick Open Card automatically and omit Home Recents Row.
		if _, ok := tt.Find("Quick Open Card"); ok {
			t.Fatal("Quick Open Card should be hidden when >= 1 source is configured")
		}
		if tt.HasText("Recent Local & Streams") {
			t.Fatal("did not expect Recent Local & Streams section on full-library Home")
		}
		if _, ok := tt.Find("Home Recents Row"); ok {
			t.Fatal("did not expect Home Recents Row on full-library Home")
		}
		for _, want := range []string{"Continue Watching", "Recently Added", "Dune: Part Two", "Severance"} {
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
		BuiltinSourceKinds: testBuiltinSourceKinds,
		Config:             cfg,
		History:            hist,
		Library:            lib,
		Sources:            srcs,
		Downloads:          dls,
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

	// Switch in-page category tabs: Movies -> TV Shows -> All Media (Favorites & Recents live in Me)
	if _, hasFav := tt.Find("Favorites"); hasFav {
		t.Fatal("did not expect Favorites tab inside Media Library")
	}
	if _, hasRec := tt.Find("Recents"); hasRec {
		t.Fatal("did not expect Recents tab inside Media Library")
	}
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
	if err := tt.Click("All Media"); err != nil {
		t.Fatalf("click All Media category tab: %v", err)
	}
	tt.Frame()
	if got := w.libraryCategory.Peek(); got != CategoryAll {
		t.Fatalf("libraryCategory after All Media tab = %q, want %q", got, CategoryAll)
	}

	// Backwards-compatible SelectNav(NavMovies / NavSeries) routes into unified Library;
	// SelectNav(NavFavorites) routes into Me -> Favorites.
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
	if w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabFavorites {
		t.Fatalf("SelectNav(NavFavorites) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.meTab.Peek(), NavMe, MeTabFavorites)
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

	// Filter to 2024 directly via expanded Library Filter Panel
	if err := tt.Click("2024"); err != nil {
		t.Fatalf("select 2024 year filter chip: %v", err)
	}
	tt.Frame()
	if got := w.libraryYear.Peek(); got != 2024 {
		t.Fatalf("libraryYear = %d, want 2024", got)
	}
	if !tt.HasText("Dune: Part Two") {
		t.Fatal("2024 year filter should retain Dune: Part Two")
	}
	w.resetLibraryFilters()
	tt.Frame()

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
	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions: %v", err)
	}
	tt.Frame()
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
	w.openAddSourceModalForKind(SourceS3)
	tt.Frame()
	if _, ok := tt.Find("Add Source Sheet"); !ok {
		t.Fatal("Add Source Sheet not rendered")
	}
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
	w.openAddSourceModalForKind(SourceSMB)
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
	if err := tt.Click("Recents Filter"); err != nil {
		t.Fatalf("open Recents Filter dropdown: %v", err)
	}
	tt.Frame()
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

	w.openAddSourceModalForKind(SourceLocal)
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

	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions: %v", err)
	}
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

	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions: %v", err)
	}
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

	// 1. Home view displays compact scan progress pill in the top-right header controls (no inline body banner).
	headerBox, ok := tt.Find("Welcome Header")
	if !ok {
		t.Fatal("expected Welcome Header")
	}
	pill, ok := tt.Find("Header Scan Progress Pill")
	if !ok {
		t.Fatal("expected Header Scan Progress Pill in top-right controls while source is scanning")
	}
	if _, ok := tt.Find("Home Scan Progress Banner"); ok {
		t.Fatal("did not expect inline Home Scan Progress Banner")
	}
	assertDIPNear(t, "headerScanPill.H", pill.H, 36, tol)
	if pill.X < headerBox.X+headerBox.W/2 {
		t.Fatalf("expected Header Scan Progress Pill in top-right header controls, got X=%.1f (header %.1f..%.1f)", pill.X, headerBox.X, headerBox.X+headerBox.W)
	}
	if !tt.HasText("Scanning · 42") {
		t.Fatalf("expected compact scanning progress text in header pill, texts=%v", tt.Texts())
	}

	// Clicking the header pill opens the popover with full scanning details & source name.
	if err := tt.Click("Header Scan Progress Pill"); err != nil {
		t.Fatalf("click Header Scan Progress Pill: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Header Scan Progress Popover"); !ok {
		t.Fatal("expected Header Scan Progress Popover after clicking pill")
	}
	if !tt.HasText("Scanning · 42 files (12 updated)") {
		t.Fatalf("expected full scanning progress text in popover, texts=%v", tt.Texts())
	}
	if !tt.HasText("Home NAS") {
		t.Fatalf("expected source name in popover, texts=%v", tt.Texts())
	}
	// Close popover before switching views.
	if err := tt.Click("Header Scan Progress Pill"); err != nil {
		t.Fatalf("close Header Scan Progress Pill popover: %v", err)
	}
	tt.Frame()

	// 2. Source Browser view keeps the unified top-right scan progress pill (no inline body banner).
	w.OpenSource("src-nas")
	tt.Frame()
	if _, ok := tt.Find("Header Scan Progress Pill"); !ok {
		t.Fatal("expected Header Scan Progress Pill when viewing scanning source")
	}
	if _, ok := tt.Find("Browser Scan Progress Banner"); ok {
		t.Fatal("did not expect inline Browser Scan Progress Banner")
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

	if _, ok := tt.Find("Header Scan Progress Pill"); !ok {
		t.Fatal("expected Header Scan Progress Pill during global scraping")
	}
	if _, ok := tt.Find("Library Scan Progress Banner"); ok {
		t.Fatal("did not expect inline Library Scan Progress Banner")
	}
	if _, ok := tt.Find("Header Scan Progress Pill Bar"); !ok {
		t.Fatal("expected progress bar inside Header Scan Progress Pill when ScrapeTotal > 0")
	}
	if !tt.HasText("Scraping 3/18") {
		t.Fatalf("expected compact scraping progress text in header pill, texts=%v", tt.Texts())
	}
	if err := tt.Click("Header Scan Progress Pill"); err != nil {
		t.Fatalf("click Header Scan Progress Pill for scraping details: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Header Scan Progress Popover Bar"); !ok {
		t.Fatal("expected progress bar inside Header Scan Progress Popover")
	}
	if !tt.HasText("Scraping 3/18 · Dune: Part Two") {
		t.Fatalf("expected full scraping progress text in popover, texts=%v", tt.Texts())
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

	// Apply an unmatched filter -> filtered empty state with Reset Filter button (not Add Source).
	w.libraryFilter.Set(FilterHDR)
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

func TestWelcomePerSourceSidebarAndHomeStatusUX(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := SidebarRailWidth + studio.ContentPadX
	wantCardInnerX := wantContentX + studio.CardInnerRailX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	srcs.sources[0].LastScanAt = time.Now().Add(-5 * time.Minute)
	srcs.sources = append(srcs.sources, SourceItem{
		ID:        "src-err",
		Name:      "Broken WebDAV",
		Kind:      SourceWebDAV,
		Endpoint:  "https://dav.example.com/media",
		Status:    SourceError,
		LastError: "401 Unauthorized",
	})

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 1200)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// 1. Sidebar rail: Sources icon shows live scanning indicator dot.
	if _, ok := tt.Find("Sidebar Indicator " + NavSources); !ok {
		t.Fatal("expected Sidebar Indicator sources while a source is scanning")
	}

	// 2. Home "My Sources" cards display live scanning progress, error hint, and idle relative scan time.
	if _, ok := tt.Find("Source Overview Progress src-nas"); !ok {
		t.Fatal("expected bottom progress bar on scanning Home source card")
	}
	if !tt.HasText("Scanning…") {
		t.Fatalf("expected scanning fallback subtitle on Home source card, texts=%v", tt.Texts())
	}
	if !tt.HasText("Scan failed · 401 Unauthorized") {
		t.Fatalf("expected danger error hint on Home source card, texts=%v", tt.Texts())
	}
	if !tt.HasText("R2 / S3 · 24 items · Scanned 5m ago") {
		t.Fatalf("expected idle Home source card metadata with relative last scan time, texts=%v", tt.Texts())
	}

	// Alignment check: Home source cards remain strictly aligned to the 28 DIP rail.
	r2Tile := findButtonUnclipped(t, tt, "Source Overview Cloudflare R2")
	r2Title := findUnclipped(t, tt, "Source Overview Title Cloudflare R2")
	assertDIPNear(t, "sourceCard.X", r2Tile.X, wantContentX, tol)
	assertDIPNear(t, "sourceCardTitle.X", r2Title.X, wantCardInnerX+24+12, tol)

	// 3. Sources Hub: scanning source with ScanProgress == nil displays Scanning micro-pill badge; error shows status dot.
	w.SelectNav(NavSources)
	tt.Frame()
	if _, ok := tt.Find("Source Scanning Badge src-nas"); !ok {
		t.Fatal("expected Source Scanning Badge src-nas when Status == SourceScanning and ScanProgress == nil")
	}
	if !tt.HasText("Scanning") {
		t.Fatalf("expected short scanning label on Sources Hub badge, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Source Status src-err"); !ok {
		t.Fatal("expected Source Status src-err dot for SourceError")
	}
	if _, ok := tt.Find("Source Scanning Badge src-err"); ok {
		t.Fatal("did not expect scanning badge for SourceError")
	}

	// 4. Badge transitions to visited count during directory scan, then "3/18" during scraping.
	srcs.mu.Lock()
	srcs.sources[1].ScanProgress = &ScanProgressView{
		Phase:   "scanning",
		Visited: 42,
		Updated: 9,
	}
	srcs.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if !tt.HasText("42") {
		t.Fatalf("expected Sources Hub badge to show visited count 42, texts=%v", tt.Texts())
	}

	srcs.mu.Lock()
	srcs.sources[1].ScanProgress = &ScanProgressView{
		Phase:        "scraping",
		ScrapeDone:   3,
		ScrapeTotal:  18,
		CurrentTitle: "Dune: Part Two",
	}
	srcs.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Source Scanning Badge src-nas"); !ok {
		t.Fatal("expected Source Scanning Badge src-nas during scraping")
	}
	if !tt.HasText("3/18") {
		t.Fatalf("expected Sources Hub scraping badge to display 3/18, texts=%v", tt.Texts())
	}
	if !tt.HasText("Scraping 3/18 · Dune: Part Two") {
		t.Fatalf("expected Sources Hub and banner to display scraping progress, texts=%v", tt.Texts())
	}

	// Verify tooltips contain live progress and error details.
	if got := sourceRowTooltip(srcs.sources[1]); !strings.Contains(got, "Scraping 3/18 · Dune: Part Two") {
		t.Errorf("scanning tooltip = %q, want live scraping progress", got)
	}
	if got := sourceRowTooltip(srcs.sources[2]); !strings.Contains(got, "401 Unauthorized") {
		t.Errorf("error tooltip = %q, want LastError", got)
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeBrowserScanHeaderErrorAndDoneFeedback(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := SidebarRailWidth + studio.ContentPadX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	srcs.sources = append(srcs.sources, SourceItem{
		ID:        "src-err",
		Name:      "Broken NAS",
		Kind:      SourceSMB,
		Endpoint:  "192.168.1.99/Share",
		Status:    SourceError,
		LastError: "connection refused",
	})

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})
	w.scanDoneDuration = 80 * time.Millisecond

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	// 1. Open scanning source with ScanProgress == nil -> Header Scan Progress Pill (no duplicate rescan button).
	w.OpenSource("src-nas")
	tt.Frame()

	if _, ok := tt.Find("Header Scan Progress Pill"); !ok {
		t.Fatal("expected Header Scan Progress Pill even when ScanProgress == nil")
	}
	if _, ok := tt.Find("Header Scan Progress Pill Bar"); !ok {
		t.Fatal("expected indeterminate Header Scan Progress Pill Bar while scanning")
	}
	if !tt.HasText("Scanning…") {
		t.Fatalf("expected Header Scan Progress Pill to show Scanning…, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Refresh Scan"); ok {
		t.Fatal("did not expect Refresh Scan button while source is scanning")
	}

	// Clicking the Header Scan Progress Pill opens details instead of triggering duplicate RescanSource.
	if err := tt.Click("Header Scan Progress Pill"); err != nil {
		t.Fatalf("click Header Scan Progress Pill: %v", err)
	}
	tt.Frame()
	srcs.mu.Lock()
	rescanCount := len(srcs.rescans)
	srcs.mu.Unlock()
	if rescanCount != 0 {
		t.Fatalf("expected clicking Header Scan Progress Pill not to trigger rescan, got %d rescans", rescanCount)
	}

	// Switching phase to scraping updates Header Scan Progress Pill to Scraping 4/10.
	srcs.mu.Lock()
	srcs.sources[1].ScanProgress = &ScanProgressView{
		Phase:        "scraping",
		ScrapeDone:   4,
		ScrapeTotal:  10,
		CurrentTitle: "Severance",
	}
	srcs.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if !tt.HasText("Scraping 4/10") {
		t.Fatalf("expected Header Scan Progress Pill to show Scraping 4/10, texts=%v", tt.Texts())
	}

	// 2. Watched source transitions SourceScanning -> SourceOnline -> Browser Scan Done Banner appears & aligns to 28 DIP.
	srcs.mu.Lock()
	srcs.sources[1].Status = SourceOnline
	srcs.sources[1].ScanProgress = nil
	srcs.sources[1].ItemCount = 86
	srcs.mu.Unlock()
	w.Refresh()
	tt.Frame()

	doneBanner, ok := tt.Find("Browser Scan Done Banner")
	if !ok {
		t.Fatal("expected Browser Scan Done Banner after watched source completes scanning")
	}
	assertDIPNear(t, "browserDoneBanner.X", doneBanner.X, wantContentX, tol)
	if !tt.HasText("Scan complete · 86 items") {
		t.Fatalf("expected scan completion summary text, texts=%v", tt.Texts())
	}
	// HeaderBar button returns to Refresh Scan once online.
	if _, ok := tt.Find("Refresh Scan"); !ok {
		t.Fatalf("expected Refresh Scan button after scan completes, texts=%v", tt.Texts())
	}

	// Auto-dismisses cleanly after scanDoneDuration.
	waitUntilCondition(t, tt, func() bool {
		_, stillThere := w.scanDoneFor("src-nas")
		return !stillThere
	})
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Browser Scan Done Banner"); ok {
		t.Fatal("expected Browser Scan Done Banner to auto-hide after timer")
	}

	// 3. Error source displays Browser Source Error Banner with Retry Scan button.
	w.OpenSource("src-err")
	tt.Frame()

	errBanner, ok := tt.Find("Browser Source Error Banner")
	if !ok {
		t.Fatal("expected Browser Source Error Banner for SourceError with LastError")
	}
	assertDIPNear(t, "browserErrorBanner.X", errBanner.X, wantContentX, tol)
	if !tt.HasText("Source scan failed") || !tt.HasText("connection refused") {
		t.Fatalf("expected error title and LastError in Browser Source Error Banner, texts=%v", tt.Texts())
	}

	if err := tt.Click("Retry Scan"); err != nil {
		t.Fatalf("click Retry Scan: %v", err)
	}
	tt.Frame()
	srcs.mu.Lock()
	gotRescans := append([]string(nil), srcs.rescans...)
	srcs.mu.Unlock()
	if len(gotRescans) != 1 || gotRescans[0] != "src-err" {
		t.Fatalf("Retry Scan rescans = %v, want [src-err]", gotRescans)
	}

	// 4. Fast scan completion: clicking Refresh Scan on an idle source whose LastScanAt updates immediately shows Done banner.
	w.scanDoneDuration = 5 * time.Second
	w.OpenSource("src-r2")
	tt.Frame()
	if err := tt.Click("Refresh Scan"); err != nil {
		t.Fatalf("click Refresh Scan: %v", err)
	}
	srcs.mu.Lock()
	srcs.sources[0].LastScanAt = time.Now().Add(time.Second)
	srcs.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Browser Scan Done Banner"); !ok {
		t.Fatal("expected Browser Scan Done Banner after fast local scan updates LastScanAt")
	}
	if !tt.HasText("Scan complete · 24 items") {
		t.Fatalf("expected Scan complete · 24 items, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeWebVideosTabSmartGridAndDetailView(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	now := time.Now()

	ytCard := MediaCard{
		ID:          "v-yt-1",
		Kind:        MediaVideo,
		Title:       "How Modern GPU Shaders Work",
		Creator:     "Alex Morgan",
		Platform:    "youtube",
		SourceURL:   "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		Duration:    13*time.Minute + 45*time.Second,
		Year:        2026,
		BackdropKey: "yt-thumb-1",
		PosterKey:   "yt-thumb-1",
		SourceID:    "src-r2",
		SourceName:  "Cloudflare R2",
		Tags:        []string{"4K", "HDR"},
		Unwatched:   true,
		AddedAt:     now.Add(-5 * time.Minute),
		PlayURL:     "http://127.0.0.1:9999/yt-1.mp4",
	}
	biliCard := MediaCard{
		ID:          "v-bili-1",
		Kind:        MediaVideo,
		Title:       "深度解析色彩管理与HDR映射",
		Creator:     "光影学院",
		Platform:    "bilibili",
		SourceURL:   "https://www.bilibili.com/video/BV1xx411c7mD",
		Duration:    8*time.Minute + 12*time.Second,
		Year:        2026,
		BackdropKey: "bili-thumb-1",
		PosterKey:   "bili-thumb-1",
		SourceID:    "src-r2",
		SourceName:  "Cloudflare R2",
		Unwatched:   false,
		AddedAt:     now.Add(-15 * time.Minute),
		PlayURL:     "http://127.0.0.1:9999/bili-1.mp4",
	}

	lib.cards = append(lib.cards, ytCard, biliCard)
	lib.details[ytCard.ID] = &MediaDetail{
		MediaCard: ytCard,
		Overview:  "A practical deep dive into &quot;tone mapping&quot; and GPU shader pipelines.",
		Runtime:   ytCard.Duration,
	}
	lib.details[biliCard.ID] = &MediaDetail{
		MediaCard: biliCard,
		Overview:  "Bilibili 4K HDR 色彩科学解析。",
		Runtime:   biliCard.Duration,
	}

	var openedExternal []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			OpenExternalURL: func(rawURL string) {
				openedExternal = append(openedExternal, rawURL)
			},
		},
	})

	tt := ui.NewTester(w.View(), 1080, 2000)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Home renders dedicated Videos horizontal strip with 16:9 cards.
	if _, ok := tt.Find("Videos Featured Row"); !ok {
		t.Fatal("expected Videos Featured Row on Home when MediaVideo items exist")
	}
	if !tt.HasText("How Modern GPU Shaders Work") || !tt.HasText("Alex Morgan · 2026") || !tt.HasText("YouTube") || !tt.HasText("13:45") {
		t.Fatalf("Home Videos strip missing expected video metadata, texts=%v", tt.Texts())
	}

	// Clicking "View All Videos" navigates into Library -> CategoryVideos.
	if err := tt.Click("View All Videos"); err != nil {
		t.Fatalf("click View All Videos on Home: %v", err)
	}
	tt.Frame()
	if w.selectedNav.Peek() != NavAllMedia || w.libraryCategory.Peek() != CategoryVideos {
		t.Fatalf("Home View All Videos = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.libraryCategory.Peek(), NavAllMedia, CategoryVideos)
	}

	// 2. CategoryVideos renders Video Wall Grid (16:9) without Poster Wall Grid, showing Creator, Platform, Duration.
	if _, ok := tt.Find("Video Wall Grid"); !ok {
		t.Fatal("expected Video Wall Grid on CategoryVideos")
	}
	if _, ok := tt.Find("Poster Wall Grid"); ok {
		t.Fatal("did not expect Poster Wall Grid on CategoryVideos")
	}
	for _, want := range []string{"How Modern GPU Shaders Work", "Alex Morgan · 2026", "YouTube", "4K", "13:45", "光影学院 · 2026", "Bilibili", "08:12"} {
		if !tt.HasText(want) {
			t.Errorf("CategoryVideos missing %q, texts=%v", want, tt.Texts())
		}
	}

	// 3. Mixed CategoryAll renders BOTH Movies & TV (Poster Wall Grid) and Videos (Video Wall Grid).
	if err := tt.Click("All Media"); err != nil {
		t.Fatalf("click All Media tab: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Poster Wall Grid"); !ok {
		t.Fatal("expected Poster Wall Grid in mixed CategoryAll")
	}
	if _, ok := tt.Find("Video Wall Grid"); !ok {
		t.Fatal("expected Video Wall Grid in mixed CategoryAll")
	}
	if !tt.HasText("Movies & TV") {
		t.Fatalf("expected Movies & TV section header in mixed CategoryAll, texts=%v", tt.Texts())
	}

	// 4. Inline Search renders Search Video Grid for matched web videos.
	w.searchQuery.Set("GPU Shaders")
	tt.Frame()
	if _, ok := tt.Find("Search Video Grid"); !ok {
		t.Fatal("expected Search Video Grid for web video search results")
	}
	w.searchQuery.Set("")
	tt.Frame()

	// 5. Detail View for MediaVideo shares the unified full-window backdrop + Detail Hero Stage (no duplicate Detail Video Preview),
	// decodes HTML entities in Overview, and shows Creator, Platform, Runtime, and Open Source Page inside More Actions menu.
	w.OpenDetail(ytCard.ID)
	tt.Frame()
	if _, ok := tt.Find("Welcome Ambient Backdrop"); !ok {
		t.Fatal("expected unified Welcome Ambient Backdrop for MediaVideo detail")
	}
	if _, ok := tt.Find("Detail Hero Stage"); !ok {
		t.Fatal("expected Detail Hero Stage for MediaVideo detail")
	}
	if _, ok := tt.Find("Detail Video Preview"); ok {
		t.Fatal("unexpected duplicate Detail Video Preview box for MediaVideo detail")
	}
	for _, want := range []string{
		"How Modern GPU Shaders Work",
		"YouTube",
		"Alex Morgan  ·  2026  ·  13:45",
		`A practical deep dive into "tone mapping" and GPU shader pipelines.`,
	} {
		if !tt.HasText(want) {
			t.Errorf("MediaVideo Detail missing %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Open Source Page") {
		t.Errorf("More Actions menu missing Open Source Page, texts=%v", tt.Texts())
	}
	if err := tt.Click("Open Source Page"); err != nil {
		t.Fatalf("click Open Source Page: %v", err)
	}
	tt.Frame()
	if len(openedExternal) != 1 || openedExternal[0] != ytCard.SourceURL {
		t.Fatalf("OpenExternalURL calls = %v, want [%q]", openedExternal, ytCard.SourceURL)
	}
	w.PopDetail()
	tt.Frame()

	// 6. Video-only library (e.g. VidBee folder): CategoryAll renders 16:9 Video Wall Grid directly without Poster Wall Grid!
	lib.mu.Lock()
	lib.cards = []MediaCard{ytCard, biliCard}
	lib.mu.Unlock()
	w.libraryCategory.Set(CategoryAll)
	w.SelectNav(NavAllMedia)
	w.Refresh()
	tt.Frame()

	if _, ok := tt.Find("Video Wall Grid"); !ok {
		t.Fatal("expected Video Wall Grid in video-only CategoryAll")
	}
	if _, ok := tt.Find("Poster Wall Grid"); ok {
		t.Fatal("did not expect Poster Wall Grid in video-only CategoryAll")
	}
	if tt.HasText("Movies & TV") {
		t.Fatal("did not expect Movies & TV split header when library only has web videos")
	}

	assertReactiveClean(t, tt)
}

func TestHorizontalShelfNavButtons(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	// Populate Movies Featured Row with 10 movies so it overflows horizontally,
	// while keeping Videos Featured Row at 1 item so it fits without overflowing.
	lib.mu.Lock()
	for i := 1; i <= 9; i++ {
		id := fmt.Sprintf("m-shelf-%d", i)
		card := MediaCard{
			ID:     id,
			Kind:   MediaMovie,
			Title:  fmt.Sprintf("Shelf Movie %02d", i),
			Year:   2020 + (i % 6),
			Rating: 8.1,
		}
		lib.cards = append(lib.cards, card)
		lib.details[id] = &MediaDetail{MediaCard: card}
	}
	lib.cards = append(lib.cards, MediaCard{
		ID:       "v-shelf-short-1",
		Kind:     MediaVideo,
		Title:    "Short Shelf Video 1",
		Creator:  "Studio",
		Platform: "youtube",
		Duration: 5 * time.Minute,
		Year:     2026,
	})
	// Add 8 stills to Dune detail so Detail Stills Row also overflows horizontally.
	if det, ok := lib.details["m-dune"]; ok {
		det.Stills = []string{"st-1", "st-2", "st-3", "st-4", "st-5", "st-6", "st-7", "st-8"}
	}
	lib.mu.Unlock()

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
	})

	tt := ui.NewTester(w.View(), 1080, 2200)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// 1. Overflowing shelf ("Movies Featured Row"): Right button shown, Left button hidden at X == 0.
	moviesScroll := w.scrollFor("shelf:home:movies")
	if moviesScroll.MaxX() <= 2 {
		t.Fatalf("expected Movies Featured Row to overflow horizontally, got MaxX=%v", moviesScroll.MaxX())
	}
	if moviesScroll.X() != 0 {
		t.Fatalf("expected initial Movies Featured Row X=0, got %v", moviesScroll.X())
	}
	if _, ok := tt.Find("Scroll Right Movies Featured Row"); !ok {
		t.Fatal("expected Scroll Right Movies Featured Row button when shelf overflows")
	}
	if _, ok := tt.Find("Scroll Left Movies Featured Row"); ok {
		t.Fatal("did not expect Scroll Left Movies Featured Row button at X == 0")
	}

	// 2. Non-overflowing shelf ("Videos Featured Row" with 1 item): NEITHER Left nor Right button shown.
	videosScroll := w.scrollFor("shelf:home:videos")
	if videosScroll.MaxX() > 2 {
		t.Fatalf("expected single-item Videos Featured Row to fit without overflow, got MaxX=%v", videosScroll.MaxX())
	}
	if _, ok := tt.Find("Scroll Left Videos Featured Row"); ok {
		t.Fatal("did not expect Scroll Left Videos Featured Row on non-overflowing shelf")
	}
	if _, ok := tt.Find("Scroll Right Videos Featured Row"); ok {
		t.Fatal("did not expect Scroll Right Videos Featured Row on non-overflowing shelf")
	}

	// 3. Clicking Scroll Right smoothly advances scroll.X() > 0 and reveals Scroll Left button.
	if err := tt.Click("Scroll Right Movies Featured Row"); err != nil {
		t.Fatalf("click Scroll Right Movies Featured Row: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if moviesScroll.X() <= 2 {
		t.Fatalf("expected Movies Featured Row X > 2 after clicking Scroll Right, got %v", moviesScroll.X())
	}
	if _, ok := tt.Find("Scroll Left Movies Featured Row"); !ok {
		t.Fatal("expected Scroll Left Movies Featured Row button after scrolling right")
	}

	// 4. Clicking Scroll Right repeatedly reaches the end and hides Scroll Right button.
	for i := 0; i < 6; i++ {
		if _, ok := tt.Find("Scroll Right Movies Featured Row"); !ok {
			break
		}
		if err := tt.Click("Scroll Right Movies Featured Row"); err != nil {
			t.Fatalf("click Scroll Right Movies Featured Row (%d): %v", i, err)
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}
	if moviesScroll.X() < moviesScroll.MaxX()-2 {
		t.Fatalf("expected Movies Featured Row to reach end (MaxX=%v), got X=%v", moviesScroll.MaxX(), moviesScroll.X())
	}
	if _, ok := tt.Find("Scroll Right Movies Featured Row"); ok {
		t.Fatal("did not expect Scroll Right Movies Featured Row button when scrolled to end")
	}
	if _, ok := tt.Find("Scroll Left Movies Featured Row"); !ok {
		t.Fatal("expected Scroll Left Movies Featured Row button when scrolled to end")
	}

	// 5. Clicking Scroll Left returns scroll.X() back to 0, hides Scroll Left, and shows Scroll Right.
	for i := 0; i < 6; i++ {
		if _, ok := tt.Find("Scroll Left Movies Featured Row"); !ok {
			break
		}
		if err := tt.Click("Scroll Left Movies Featured Row"); err != nil {
			t.Fatalf("click Scroll Left Movies Featured Row (%d): %v", i, err)
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}
	if moviesScroll.X() != 0 {
		t.Fatalf("expected Movies Featured Row X=0 after scrolling back left, got %v", moviesScroll.X())
	}
	if _, ok := tt.Find("Scroll Left Movies Featured Row"); ok {
		t.Fatal("did not expect Scroll Left Movies Featured Row button after returning to X == 0")
	}
	if _, ok := tt.Find("Scroll Right Movies Featured Row"); !ok {
		t.Fatal("expected Scroll Right Movies Featured Row button after returning to X == 0")
	}

	// 6. Detail Stills Row also uses the reusable shelf with left/right buttons.
	w.OpenDetail("m-dune")
	tt.Frame()
	tt.Frame()
	stillsScroll := w.scrollFor("shelf:detail:stills:m-dune")
	if stillsScroll.MaxX() <= 2 {
		t.Fatalf("expected Detail Stills Row to overflow horizontally, got MaxX=%v", stillsScroll.MaxX())
	}
	if _, ok := tt.Find("Scroll Right Detail Stills Row"); !ok {
		t.Fatal("expected Scroll Right Detail Stills Row button when stills overflow")
	}
	if _, ok := tt.Find("Scroll Left Detail Stills Row"); ok {
		t.Fatal("did not expect Scroll Left Detail Stills Row button at X == 0")
	}
	if err := tt.Click("Scroll Right Detail Stills Row"); err != nil {
		t.Fatalf("click Scroll Right Detail Stills Row: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if stillsScroll.X() <= 2 {
		t.Fatalf("expected Detail Stills Row X > 2 after clicking Scroll Right, got %v", stillsScroll.X())
	}
	if _, ok := tt.Find("Scroll Left Detail Stills Row"); !ok {
		t.Fatal("expected Scroll Left Detail Stills Row button after scrolling right")
	}

	assertReactiveClean(t, tt)
}

func TestTMDBSetupHintBanner(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := SidebarRailWidth + studio.ContentPadX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	// Add a matched movie (has ExternalIDs) and a web video so we can verify
	// Detail View only hints for unmatched movies/series.
	matchedCard := MediaCard{
		ID:     "m-matched",
		Kind:   MediaMovie,
		Title:  "Paprika (Matched)",
		Year:   2006,
		Rating: 7.7,
	}
	ytCard := MediaCard{
		ID:       "v-vidbee",
		Kind:     MediaVideo,
		Title:    "VidBee Clip",
		Creator:  "Creator",
		Platform: "youtube",
		Duration: 8 * time.Minute,
	}
	lib.mu.Lock()
	lib.cards = append(lib.cards, matchedCard, ytCard)
	lib.details[matchedCard.ID] = &MediaDetail{
		MediaCard:   matchedCard,
		ExternalIDs: map[string]string{"tmdb": "4977"},
	}
	lib.details[ytCard.ID] = &MediaDetail{
		MediaCard: ytCard,
	}
	lib.mu.Unlock()

	var openedSettings []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			OpenSettingsWindow: func(pageID string) {
				openedSettings = append(openedSettings, pageID)
			},
		},
	})

	tt := ui.NewTester(w.View(), 1080, 960)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	// 1. Hidden when PendingMovieSeries == 0 (e.g. VidBee web-video-only library) even without TMDB.
	lib.mu.Lock()
	lib.scraperStatus = &ScraperStatusView{HasMovieSeriesScraper: false, PendingMovieSeries: 0}
	lib.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Home TMDB Setup Hint"); ok {
		t.Fatal("did not expect Home TMDB Setup Hint when PendingMovieSeries == 0")
	}
	w.SelectNav(NavAllMedia)
	tt.Frame()
	if _, ok := tt.Find("Library TMDB Setup Hint"); ok {
		t.Fatal("did not expect Library TMDB Setup Hint when PendingMovieSeries == 0")
	}
	w.OpenSource("src-r2")
	tt.Frame()
	if _, ok := tt.Find("Browser TMDB Setup Hint"); ok {
		t.Fatal("did not expect Browser TMDB Setup Hint when PendingMovieSeries == 0")
	}

	// 2. Hidden when HasMovieSeriesScraper == true even if PendingMovieSeries > 0.
	lib.mu.Lock()
	lib.scraperStatus = &ScraperStatusView{HasMovieSeriesScraper: true, PendingMovieSeries: 2}
	lib.mu.Unlock()
	w.SelectNav(NavHome)
	w.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Home TMDB Setup Hint"); ok {
		t.Fatal("did not expect Home TMDB Setup Hint when HasMovieSeriesScraper == true")
	}
	w.OpenDetail("m-dune")
	tt.Frame()
	if _, ok := tt.Find("Detail TMDB Setup Hint"); ok {
		t.Fatal("did not expect Detail TMDB Setup Hint when HasMovieSeriesScraper == true")
	}
	w.PopDetail()

	// 3. Shown flush-left on 28 DIP rail when !HasMovieSeriesScraper && PendingMovieSeries == 2.
	lib.mu.Lock()
	lib.scraperStatus = &ScraperStatusView{HasMovieSeriesScraper: false, PendingMovieSeries: 2}
	lib.mu.Unlock()
	w.SelectNav(NavHome)
	w.Refresh()
	tt.Frame()

	homeHint := findUnclipped(t, tt, "Home TMDB Setup Hint")
	assertDIPNear(t, "home.tmdbHint.X", homeHint.X, wantContentX, tol)
	if !tt.HasText("2 movies & TV shows are waiting for posters & metadata") {
		t.Fatalf("expected pending count title on Home, texts=%v", tt.Texts())
	}

	// 4. Media Library: shown on All / Movies / Series, HIDDEN on Videos.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	libHint := findUnclipped(t, tt, "Library TMDB Setup Hint")
	assertDIPNear(t, "library.all.tmdbHint.X", libHint.X, wantContentX, tol)

	w.libraryCategory.Set(CategoryMovies)
	tt.Frame()
	moviesHint := findUnclipped(t, tt, "Library TMDB Setup Hint")
	assertDIPNear(t, "library.movies.tmdbHint.X", moviesHint.X, wantContentX, tol)

	w.libraryCategory.Set(CategorySeries)
	tt.Frame()
	seriesHint := findUnclipped(t, tt, "Library TMDB Setup Hint")
	assertDIPNear(t, "library.series.tmdbHint.X", seriesHint.X, wantContentX, tol)

	w.libraryCategory.Set(CategoryVideos)
	tt.Frame()
	if _, ok := tt.Find("Library TMDB Setup Hint"); ok {
		t.Fatal("did not expect Library TMDB Setup Hint on CategoryVideos")
	}

	// 5. Source Browser: hidden while scanning, shown once scan finishes.
	srcs.mu.Lock()
	srcs.sources[0].Status = SourceScanning
	srcs.mu.Unlock()
	w.OpenSource("src-r2")
	w.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Browser TMDB Setup Hint"); ok {
		t.Fatal("did not expect Browser TMDB Setup Hint while source is actively scanning")
	}

	srcs.mu.Lock()
	srcs.sources[0].Status = SourceOnline
	srcs.mu.Unlock()
	w.Refresh()
	tt.Frame()
	browserHint := findUnclipped(t, tt, "Browser TMDB Setup Hint")
	assertDIPNear(t, "browser.tmdbHint.X", browserHint.X, wantContentX, tol)

	// 6. Clicking "Configure TMDB…" opens Settings -> "library".
	if err := tt.Click("Configure TMDB…"); err != nil {
		t.Fatalf("click Configure TMDB…: %v", err)
	}
	if len(openedSettings) != 1 || openedSettings[0] != "library" {
		t.Fatalf("OpenSettingsWindow calls = %v, want [\"library\"]", openedSettings)
	}

	// 7. Clicking dismiss hides list banners cleanly across Browser, Home, and Library.
	if err := tt.Click("Dismiss TMDB Setup Hint"); err != nil {
		t.Fatalf("click Dismiss TMDB Setup Hint: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Browser TMDB Setup Hint"); ok {
		t.Fatal("expected Browser TMDB Setup Hint to hide after dismiss")
	}
	w.SelectNav(NavHome)
	tt.Frame()
	if _, ok := tt.Find("Home TMDB Setup Hint"); ok {
		t.Fatal("expected Home TMDB Setup Hint to stay hidden after dismiss")
	}
	w.libraryCategory.Set(CategoryAll)
	w.SelectNav(NavAllMedia)
	tt.Frame()
	if _, ok := tt.Find("Library TMDB Setup Hint"); ok {
		t.Fatal("expected Library TMDB Setup Hint to stay hidden after dismiss")
	}

	// 8. Detail View: shown for unmatched Movie even after list banner was dismissed (no dismiss button),
	//    hidden for matched Movie (has ExternalIDs) and MediaVideo.
	w.OpenDetail("m-dune")
	tt.Frame()
	detailHint := findUnclipped(t, tt, "Detail TMDB Setup Hint")
	assertDIPNear(t, "detail.tmdbHint.X", detailHint.X, SidebarRailWidth+studio.ContentPadX, tol)
	if _, ok := tt.Find("Dismiss TMDB Setup Hint"); ok {
		t.Fatal("did not expect dismiss button on Detail TMDB Setup Hint")
	}
	if err := tt.Click("Configure TMDB…"); err != nil {
		t.Fatalf("click Configure TMDB… in Detail: %v", err)
	}
	if len(openedSettings) != 2 || openedSettings[1] != "library" {
		t.Fatalf("OpenSettingsWindow calls = %v, want two \"library\" calls", openedSettings)
	}

	w.OpenDetail(matchedCard.ID)
	tt.Frame()
	if _, ok := tt.Find("Detail TMDB Setup Hint"); ok {
		t.Fatal("did not expect Detail TMDB Setup Hint for movie with ExternalIDs")
	}

	w.OpenDetail(ytCard.ID)
	tt.Frame()
	if _, ok := tt.Find("Detail TMDB Setup Hint"); ok {
		t.Fatal("did not expect Detail TMDB Setup Hint for MediaVideo")
	}

	// 9. Toggling HasMovieSeriesScraper = true + Refresh() immediately clears all hints.
	w.OpenDetail("m-dune")
	tt.Frame()
	if _, ok := tt.Find("Detail TMDB Setup Hint"); !ok {
		t.Fatal("expected Detail TMDB Setup Hint before enabling scraper")
	}
	w.tmdbHintDismissed.Set(false)
	lib.mu.Lock()
	lib.scraperStatus = &ScraperStatusView{HasMovieSeriesScraper: true, PendingMovieSeries: 0}
	lib.mu.Unlock()
	w.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Detail TMDB Setup Hint"); ok {
		t.Fatal("expected Detail TMDB Setup Hint to clear once HasMovieSeriesScraper == true")
	}
	w.PopDetail()
	w.SelectNav(NavHome)
	tt.Frame()
	if _, ok := tt.Find("Home TMDB Setup Hint"); ok {
		t.Fatal("expected Home TMDB Setup Hint to clear once HasMovieSeriesScraper == true")
	}

	assertReactiveClean(t, tt)
}

func TestDetailFavoriteAndLockActiveButtons(t *testing.T) {
	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			_ = cfg.Set(config.KeyThemeMaterial, tc.theme)

			w := New(WelcomeDeps{
				Config:    cfg,
				History:   hist,
				Library:   lib,
				Sources:   srcs,
				Downloads: dls,
			})
			tt := ui.NewTester(w.View(), 1080, 900)
			t.Cleanup(tt.Close)

			w.OpenDetail("m-dune")
			tt.Frame()

			if _, ok := tt.Find("Favorite"); !ok {
				t.Fatal("expected inactive Favorite button initially")
			}
			if _, ok := tt.Find("More Actions"); !ok {
				t.Fatal("expected More Actions button beside Favorite")
			}
			if _, ok := tt.Find("Lock Match"); ok {
				t.Fatal("expected Lock Match to be tucked inside More Actions menu, not directly on row")
			}

			// Toggle Favorite -> Favorited (filled golden star + warm-amber active state)
			if err := tt.Click("Favorite"); err != nil {
				t.Fatalf("click Favorite: %v", err)
			}
			tt.Frame()
			if _, ok := tt.Find("Favorited"); !ok {
				t.Fatal("expected Favorited button after clicking Favorite")
			}

			// Toggle back -> Favorite
			if err := tt.Click("Favorited"); err != nil {
				t.Fatalf("click Favorited: %v", err)
			}
			tt.Frame()
			if _, ok := tt.Find("Favorite"); !ok {
				t.Fatal("expected Favorite button after unfavoriting")
			}

			// Open More Actions popover and toggle Lock Match -> Unlock Match (brand-blue active state)
			if err := tt.Click("More Actions"); err != nil {
				t.Fatalf("click More Actions: %v", err)
			}
			tt.Frame()
			if _, ok := tt.Find("Lock Match"); !ok {
				t.Fatal("expected inactive Lock Match menu item inside More Actions")
			}
			if err := tt.Click("Lock Match"); err != nil {
				t.Fatalf("click Lock Match: %v", err)
			}
			tt.Frame()
			if !tt.HasText("Match Locked") {
				t.Fatal("expected Match Locked badge when locked")
			}

			// Re-open More Actions popover -> Unlock Match is shown and toggles back to Lock Match
			if err := tt.Click("More Actions"); err != nil {
				t.Fatalf("click More Actions (locked): %v", err)
			}
			tt.Frame()
			if _, ok := tt.Find("Unlock Match"); !ok {
				t.Fatal("expected Unlock Match item inside More Actions after locking")
			}
			if err := tt.Click("Unlock Match"); err != nil {
				t.Fatalf("click Unlock Match: %v", err)
			}
			tt.Frame()
			if tt.HasText("Match Locked") {
				t.Fatal("expected Match Locked badge removed after unlocking")
			}
			if err := tt.Click("More Actions"); err != nil {
				t.Fatalf("click More Actions (unlocked): %v", err)
			}
			tt.Frame()
			if _, ok := tt.Find("Lock Match"); !ok {
				t.Fatal("expected Lock Match item inside More Actions after unlocking")
			}

			assertReactiveClean(t, tt)
		})
	}
}

func TestDetailCinematicLayout(t *testing.T) {
	const tol float32 = 0.5
	wantContentX := SidebarRailWidth + studio.ContentPadX

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	longOverview := "Following a sudden separation from his closest companion, the protagonist sets off across distant continents in search of his missing family, forging new bonds and confronting quiet grief along the way."
	lib.mu.Lock()
	sev := lib.details["s-severance"]
	sev.Overview = longOverview
	sev.Directors = []string{"Ben Stiller"}
	sev.Cast = []string{"Adam Scott", "Britt Lower", "Zach Cherry"}
	sev.RemotePath = "TV/Severance/Severance.S01E02.2160p.WEB-DL.mkv"
	sev.CodecSummary = "HEVC 10-bit · EAC3 Atmos"
	sev.Seasons[0].Episodes[1].Progress = 15 * time.Minute
	lib.mu.Unlock()

	var playedURLs []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayURL: func(raw string) { playedURLs = append(playedURLs, raw) },
		},
	})
	tt := ui.NewTester(w.View(), 1080, 1100)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	w.OpenDetail("s-severance")
	tt.Frame()

	// 1. Full-window ambient backdrop + Hero Stage & Title Lockup aligned cleanly on 108 DIP rail.
	heroStage := findUnclipped(t, tt, "Detail Hero Stage")
	heroTitle := findUnclipped(t, tt, "Detail Hero Title")
	assertDIPNear(t, "heroStage.X", heroStage.X, 0, tol)
	assertDIPNear(t, "heroStage.W", heroStage.W, 1080, 1.0)
	assertDIPNear(t, "heroTitle.X", heroTitle.X, wantContentX, tol)

	// 2. Smart Resume Episode CTA button ("S1 E2 · 15:00") plays episode 2 directly.
	if err := tt.Click("S1 E2 · 15:00"); err != nil {
		t.Fatalf("click smart episode resume CTA: %v (texts=%v)", err, tt.Texts())
	}
	if len(playedURLs) != 1 || playedURLs[0] != "http://127.0.0.1:9999/sev-102.mkv" {
		t.Fatalf("playedURLs = %v, want S01E02 play URL", playedURLs)
	}

	// 3. Expandable Overview ("More" -> "Less" -> "More").
	if _, ok := tt.Find("More"); !ok {
		t.Fatalf("expected More toggle button for long overview, texts=%v", tt.Texts())
	}
	if err := tt.Click("More"); err != nil {
		t.Fatalf("click More: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Less"); !ok {
		t.Fatal("expected Less toggle button after expanding overview")
	}
	if err := tt.Click("Less"); err != nil {
		t.Fatalf("click Less: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("More"); !ok {
		t.Fatal("expected More toggle button after collapsing overview")
	}

	// 4. Horizontal 16:9 Episode cards & Season 2 underline tab switching.
	epThumb := findUnclipped(t, tt, "Episode Thumb S01E01")
	assertDIPNear(t, "epThumb.X", epThumb.X, wantContentX, tol)
	assertDIPNear(t, "epThumb.Aspect16x9", epThumb.W/epThumb.H, 16.0/9.0, 0.05)
	if !tt.HasText("1. Good News About Hell") {
		t.Fatalf("expected numbered episode title, texts=%v", tt.Texts())
	}
	if err := tt.Click("Season 2"); err != nil {
		t.Fatalf("click Season 2: %v", err)
	}
	tt.Frame()
	if !tt.HasText("1. Hello, Ms. Cobel") {
		t.Fatalf("expected Season 2 horizontal episode card, texts=%v", tt.Texts())
	}

	// 5. Cast & Crew horizontal strip flush-left on 28 DIP rail.
	castHdr := findUnclipped(t, tt, "Section Title Cast & Crew")
	assertDIPNear(t, "castHdr.X", castHdr.X, wantContentX, tol)
	for _, person := range []string{"Ben Stiller", "Adam Scott", "Britt Lower"} {
		if !tt.HasText(person) {
			t.Errorf("expected cast/crew member %q, texts=%v", person, tt.Texts())
		}
	}

	// 6. Subtle multi-line file path / technical info footer at bottom.
	footer := findUnclipped(t, tt, "Detail File Footer")
	assertDIPNear(t, "fileFooter.X", footer.X, wantContentX, tol)
	if !tt.HasText("Severance.S01E02.2160p.WEB-DL.mkv") {
		t.Fatalf("expected file footer filename, texts=%v", tt.Texts())
	}
	if !tt.HasText("HEVC 10-bit · EAC3 Atmos") {
		t.Fatalf("expected file footer codec specs, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestOfflineVisibilityAndDownloadsRedesign(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	now := time.Now()

	// Enrich fixture with offline & downloading status across movie, partial series, and web video.
	lib.mu.Lock()
	// Dune: Part Two -> fully offline movie with OfflineTaskID
	lib.cards[0].IsOffline = true
	lib.cards[0].OfflineBytes = 6 * 1024 * 1024 * 1024
	lib.details["m-dune"].MediaCard = lib.cards[0]
	lib.details["m-dune"].IsOffline = true
	lib.details["m-dune"].OfflineTaskID = "dl-dune-done"

	// Severance -> partial series (1/3 offline, 1 episode downloading)
	lib.cards[1].IsOffline = true
	lib.cards[1].IsDownloading = true
	lib.cards[1].OfflineCount = 1
	lib.cards[1].EpisodeCount = 3
	lib.details["s-severance"].MediaCard = lib.cards[1]
	lib.details["s-severance"].IsOffline = true
	lib.details["s-severance"].IsDownloading = true
	lib.details["s-severance"].Seasons[0].Episodes[0].IsOffline = true
	lib.details["s-severance"].Seasons[0].Episodes[1].IsDownloading = true

	// Add an active-downloading movie and an offline 16:9 web video + non-offline movie.
	dlMovie := MediaCard{
		ID:            "m-blade",
		Kind:          MediaMovie,
		Title:         "Blade Runner 2049",
		Year:          2017,
		Rating:        8.0,
		SourceID:      "src-r2",
		SourceName:    "Cloudflare R2",
		IsDownloading: true,
		AddedAt:       now.Add(-2 * time.Hour),
	}
	onlineOnlyMovie := MediaCard{
		ID:         "m-interstellar",
		Kind:       MediaMovie,
		Title:      "Interstellar",
		Year:       2014,
		Rating:     8.7,
		SourceID:   "src-r2",
		SourceName: "Cloudflare R2",
		AddedAt:    now.Add(-4 * time.Hour),
	}
	offlineVideo := MediaCard{
		ID:         "v-cinema-color",
		Kind:       MediaVideo,
		Title:      "HDR Mastering Deep Dive",
		Creator:    "Color Lab",
		Platform:   "youtube",
		Duration:   18 * time.Minute,
		Year:       2025,
		IsOffline:  true,
		SourceID:   "src-r2",
		SourceName: "Cloudflare R2",
		AddedAt:    now.Add(-30 * time.Minute),
	}
	lib.cards = append(lib.cards, dlMovie, onlineOnlyMovie, offlineVideo)
	lib.details[dlMovie.ID] = &MediaDetail{
		MediaCard:     dlMovie,
		IsDownloading: true,
		Overview:      "Officer K unearths a long-buried secret.",
		RemotePath:    "Movies/BladeRunner2049.mkv",
	}
	lib.details[onlineOnlyMovie.ID] = &MediaDetail{
		MediaCard:  onlineOnlyMovie,
		Overview:   "Explorers travel through a wormhole in space.",
		RemotePath: "Movies/Interstellar.mkv",
	}
	lib.details[offlineVideo.ID] = &MediaDetail{
		MediaCard:     offlineVideo,
		IsOffline:     true,
		OfflineTaskID: "dl-yt-done",
		Overview:      "Practical HDR grading pipeline.",
	}
	lib.mu.Unlock()

	// Source browser entries: one offline, one downloading, one remote-only.
	srcs.mu.Lock()
	srcs.dirs["src-r2"][""] = []BrowserEntry{
		{SourceID: "src-r2", Path: "Dune.mkv", Name: "Dune.mkv", Size: 6 * 1024 * 1024 * 1024, MediaKind: MediaVideo, IsOffline: true, ModTime: now},
		{SourceID: "src-r2", Path: "Blade.mkv", Name: "Blade.mkv", Size: 8 * 1024 * 1024 * 1024, MediaKind: MediaVideo, IsDownloading: true, ModTime: now},
		{SourceID: "src-r2", Path: "Trailer.mkv", Name: "Trailer.mkv", Size: 85 * 1024 * 1024, MediaKind: MediaVideo, ModTime: now},
	}
	srcs.mu.Unlock()

	// Rich downloads list: 1 active, 2 completed (with MediaID & Subtitle), 1 failed.
	dls.mu.Lock()
	dls.tasks = []DownloadTaskView{
		{
			ID:               "dl-blade-active",
			Title:            "Blade Runner 2049",
			Subtitle:         "2017",
			MediaID:          "m-blade",
			MediaKind:        MediaMovie,
			SourceID:         "src-r2",
			SourceName:       "Cloudflare R2",
			TotalBytes:       10 * 1024 * 1024 * 1024,
			DoneBytes:        4 * 1024 * 1024 * 1024,
			SpeedBytesPerSec: 25 * 1024 * 1024,
			ETA:              4 * time.Minute,
			State:            DownloadActive,
		},
		{
			ID:         "dl-dune-done",
			Title:      "Dune: Part Two",
			Subtitle:   "2024",
			MediaID:    "m-dune",
			MediaKind:  MediaMovie,
			SourceID:   "src-r2",
			SourceName: "Cloudflare R2",
			LocalPath:  "/Users/demo/Downloads/Dune.Part.Two.mkv",
			TotalBytes: 6 * 1024 * 1024 * 1024,
			DoneBytes:  6 * 1024 * 1024 * 1024,
			State:      DownloadCompleted,
		},
		{
			ID:         "dl-sev-done",
			Title:      "Severance",
			Subtitle:   "S1 E1 · Good News About Hell",
			MediaID:    "s-severance",
			MediaKind:  MediaSeries,
			SourceID:   "src-nas",
			SourceName: "Home NAS",
			LocalPath:  "/Users/demo/Downloads/Severance.S01E01.mkv",
			TotalBytes: 2 * 1024 * 1024 * 1024,
			DoneBytes:  2 * 1024 * 1024 * 1024,
			State:      DownloadCompleted,
		},
		{
			ID:         "dl-failed",
			Title:      "Broken Stream",
			SourceID:   "src-r2",
			SourceName: "Cloudflare R2",
			TotalBytes: 500 * 1024 * 1024,
			DoneBytes:  100 * 1024 * 1024,
			State:      DownloadFailed,
			Error:      "connection reset",
		},
	}
	dls.mu.Unlock()

	var playedFiles []string
	var revealed []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayFiles:  func(ps []string) { playedFiles = append(playedFiles, ps...) },
			RevealFile: func(p string) { revealed = append(revealed, p) },
		},
	})
	tt := ui.NewTester(w.View(), 1080, 1100)
	t.Cleanup(tt.Close)

	// 1. Library: verify Offline / Partial (1/3) / Downloading badges on 2:3 posters & 16:9 web videos.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	for _, wantLabel := range []string{
		"Offline Badge Dune: Part Two",
		"Offline Badge Severance",
		"Downloading Badge Blade Runner 2049",
		"Offline Badge HDR Mastering Deep Dive",
	} {
		if _, ok := tt.Find(wantLabel); !ok {
			t.Errorf("expected badge %q on Media Library cards", wantLabel)
		}
	}
	if !tt.HasText("1/3") {
		t.Errorf("expected partial series offline count 1/3 on Severance poster, texts=%v", tt.Texts())
	}

	// 2. Library Offline filter isolates offline titles cleanly.
	w.libraryFilter.Set(FilterOffline)
	tt.Frame()
	if w.libraryFilter.Peek() != FilterOffline {
		t.Fatalf("libraryFilter = %q, want %q", w.libraryFilter.Peek(), FilterOffline)
	}
	if !tt.HasText("Dune: Part Two") || !tt.HasText("Severance") || !tt.HasText("HDR Mastering Deep Dive") {
		t.Fatalf("Offline filter missing expected offline items, texts=%v", tt.Texts())
	}
	if tt.HasText("Interstellar") || tt.HasText("Blade Runner 2049") {
		t.Fatalf("Offline filter should exclude non-offline items, texts=%v", tt.Texts())
	}
	w.libraryFilter.Set(FilterAll)
	tt.Frame()

	// 3. Detail page: offline badge + More menu switches to View Offline Copy & Remove Offline Copy.
	w.OpenDetail("m-dune")
	tt.Frame()
	if _, ok := tt.Find("Detail Offline Badge"); !ok {
		t.Fatal("expected Detail Offline Badge on offline movie detail")
	}
	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions on offline movie: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("View Offline Copy"); !ok {
		t.Fatal("expected View Offline Copy in More menu for offline movie")
	}
	if _, ok := tt.Find("Remove Offline Copy"); !ok {
		t.Fatal("expected Remove Offline Copy in More menu when OfflineTaskID is set")
	}
	if _, ok := tt.Find("Download"); ok {
		t.Fatal("did not expect duplicate Download action when movie is already offline")
	}
	// Clicking View Offline Copy navigates straight to Me -> Downloads.
	if err := tt.Click("View Offline Copy"); err != nil {
		t.Fatalf("click View Offline Copy: %v", err)
	}
	tt.Frame()
	if w.detailID.Peek() != "" || w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabDownloads {
		t.Fatalf("View Offline Copy navigated to detail=%q nav=%q meTab=%q, want empty + me + downloads", w.detailID.Peek(), w.selectedNav.Peek(), w.meTab.Peek())
	}

	// Downloading movie detail shows Downloading badge + "Downloading… View Progress".
	w.OpenDetail("m-blade")
	tt.Frame()
	if _, ok := tt.Find("Detail Downloading Badge"); !ok {
		t.Fatal("expected Detail Downloading Badge on downloading movie")
	}
	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions on downloading movie: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Downloading… View Progress"); !ok {
		t.Fatal("expected Downloading… View Progress menu item for downloading movie")
	}
	if err := tt.Click("Downloading… View Progress"); err != nil {
		t.Fatalf("click Downloading… View Progress: %v", err)
	}
	tt.Frame()
	if w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabDownloads {
		t.Fatalf("expected navigation to Me -> Downloads, got nav=%q meTab=%q", w.selectedNav.Peek(), w.meTab.Peek())
	}

	// Series detail shows partial offline count (1/3) + episode offline & downloading micro-badges.
	w.OpenDetail("s-severance")
	tt.Frame()
	if _, ok := tt.Find("Detail Offline Badge"); !ok {
		t.Fatal("expected Detail Offline Badge on partial offline series")
	}
	if !tt.HasText("✓ 1/3 Offline") {
		t.Errorf("expected '✓ 1/3 Offline' badge on partial series detail, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Episode Offline Badge S01E01"); !ok {
		t.Error("expected Episode Offline Badge S01E01")
	}
	if _, ok := tt.Find("Episode Downloading Badge S01E02"); !ok {
		t.Error("expected Episode Downloading Badge S01E02")
	}
	w.PopDetail()

	// 4. Source Browser trailing icon reflects offline & downloading states cleanly.
	w.OpenSource("src-r2")
	tt.Frame()
	if _, ok := tt.Find("Ready Offline Dune.mkv"); !ok {
		t.Error("expected emerald Ready Offline indicator button for offline file in Source Browser")
	}
	if _, ok := tt.Find("Download Dune.mkv"); ok {
		t.Error("did not expect active Download button for already-offline file in Source Browser")
	}
	if _, ok := tt.Find("Downloading Blade.mkv"); !ok {
		t.Error("expected Downloading indicator button for active download in Source Browser")
	}
	if _, ok := tt.Find("Download for Offline Trailer.mkv"); !ok {
		t.Error("expected Download for Offline button for remote-only file in Source Browser")
	}
	if err := tt.Click("Ready Offline Dune.mkv"); err != nil {
		t.Fatalf("click Ready Offline indicator in Source Browser: %v", err)
	}
	tt.Frame()
	if w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabDownloads {
		t.Fatalf("clicking Ready Offline indicator should navigate to Me -> Downloads, got nav=%q meTab=%q", w.selectedNav.Peek(), w.meTab.Peek())
	}

	// 5. Me -> Downloads tab: Storage summary, unified 16:9 Active/Completed/Failed grids, Pause/Resume, Clear Failed.
	if _, ok := tt.Find("Downloads Storage Summary"); !ok {
		t.Fatal("expected Downloads Storage Summary pill in toolbar")
	}
	if !tt.HasText("2 offline · 8.0 GiB") {
		t.Errorf("expected storage summary '2 offline · 8.0 GiB', texts=%v", tt.Texts())
	}
	if err := tt.Click("Downloads Storage Summary"); err != nil {
		t.Fatalf("click Downloads Storage Summary: %v", err)
	}
	if len(revealed) != 1 || revealed[0] != "/Users/demo/Downloads/Dune.Part.Two.mkv" {
		t.Fatalf("expected storage summary click to reveal first offline file, got %v", revealed)
	}

	if _, ok := tt.Find("Downloads Active Grid"); !ok {
		t.Fatal("expected Downloads Active Grid")
	}
	if _, ok := tt.Find("Downloads Completed Grid"); !ok {
		t.Fatal("expected Downloads Completed Grid")
	}
	if _, ok := tt.Find("Downloads Failed Grid"); !ok {
		t.Fatal("expected Downloads Failed Grid")
	}

	// Click completed 16:9 card plays local file immediately.
	if err := tt.Click("Play Dune: Part Two"); err != nil {
		t.Fatalf("click Play Dune: Part Two card: %v", err)
	}
	if len(playedFiles) != 1 || playedFiles[0] != "/Users/demo/Downloads/Dune.Part.Two.mkv" {
		t.Fatalf("playedFiles = %v, want Dune local file", playedFiles)
	}

	// Pause -> Resume on Active task.
	if err := tt.Click("Pause Blade Runner 2049"); err != nil {
		t.Fatalf("click Pause: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Resume Blade Runner 2049"); !ok {
		t.Fatal("expected Resume button after pausing active task")
	}
	if err := tt.Click("Resume Blade Runner 2049"); err != nil {
		t.Fatalf("click Resume: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Pause Blade Runner 2049"); !ok {
		t.Fatal("expected Pause button after resuming task")
	}

	// Clear Failed deletes all failed tasks cleanly.
	if err := tt.Click("Clear Failed"); err != nil {
		t.Fatalf("click Clear Failed: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Downloads Failed Grid"); ok {
		t.Fatal("expected Downloads Failed Grid removed after Clear Failed")
	}

	// Remove Offline Copy from Detail page deletes the download task cleanly.
	w.OpenDetail("m-dune")
	tt.Frame()
	if err := tt.Click("More Actions"); err != nil {
		t.Fatalf("click More Actions for Remove Offline Copy: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Remove Offline Copy"); err != nil {
		t.Fatalf("click Remove Offline Copy: %v", err)
	}
	tt.Frame()
	for _, tk := range dls.ListTasks() {
		if tk.ID == "dl-dune-done" {
			t.Fatal("expected dl-dune-done to be deleted after clicking Remove Offline Copy")
		}
	}

	// Empty state shows Downloads Empty Card centered in Welcome Me View.
	dls.mu.Lock()
	dls.tasks = nil
	dls.mu.Unlock()
	w.SelectNav(NavDownloads)
	w.Refresh()
	tt.Frame()
	empty := findUnclipped(t, tt, "Downloads Empty Card")
	viewport := findUnclipped(t, tt, "Welcome Me View")
	assertDIPNear(t, "downloads.empty.height", empty.H, viewport.H-PagePadTop-PagePadBottom, 1)
	assertDIPNear(t, "downloads.empty.centerY", empty.Y+empty.H/2, viewport.Y+(viewport.H+PagePadTop-PagePadBottom)/2, 1)

	assertReactiveClean(t, tt)
}

func makeGradientArtwork(w, h int, c0, c1 color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(h-1, 1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(w-1, 1))
			t := 0.55*tx + 0.45*ty
			r := uint8(float64(c0.R)*(1-t) + float64(c1.R)*t)
			g := uint8(float64(c0.G)*(1-t) + float64(c1.G)*t)
			b := uint8(float64(c0.B)*(1-t) + float64(c1.B)*t)
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func TestWelcomeDownloadsVisualSnapshotDump(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_WELCOME_DOWNLOADS_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_WELCOME_DOWNLOADS_DIR to export Downloads & Library Offline PNG previews")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	savePNG := func(name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	artworks := map[string]*ui.Bitmap{
		"art-dune":     makeGradientArtwork(320, 180, color.RGBA{196, 122, 52, 255}, color.RGBA{48, 30, 18, 255}),
		"art-dune-p":   makeGradientArtwork(200, 300, color.RGBA{204, 134, 60, 255}, color.RGBA{40, 24, 14, 255}),
		"art-sev":      makeGradientArtwork(320, 180, color.RGBA{28, 108, 126, 255}, color.RGBA{14, 34, 48, 255}),
		"art-sev-p":    makeGradientArtwork(200, 300, color.RGBA{34, 118, 138, 255}, color.RGBA{16, 36, 52, 255}),
		"art-blade":    makeGradientArtwork(320, 180, color.RGBA{214, 96, 46, 255}, color.RGBA{28, 42, 68, 255}),
		"art-blade-p":  makeGradientArtwork(200, 300, color.RGBA{214, 96, 46, 255}, color.RGBA{28, 42, 68, 255}),
		"art-inter-p":  makeGradientArtwork(200, 300, color.RGBA{38, 62, 114, 255}, color.RGBA{10, 14, 28, 255}),
		"art-yt-hdr":   makeGradientArtwork(320, 180, color.RGBA{86, 54, 168, 255}, color.RGBA{20, 118, 152, 255}),
		"art-bili-doc": makeGradientArtwork(320, 180, color.RGBA{216, 78, 128, 255}, color.RGBA{46, 28, 72, 255}),
	}

	buildWindow := func(theme config.Theme) (*WelcomeWindow, *ui.Tester) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		_ = cfg.Set(config.KeyThemeMaterial, theme)
		now := time.Now()

		lib.cards = []MediaCard{
			{
				ID: "m-dune", Kind: MediaMovie, Title: "Dune: Part Two", Year: 2024, Rating: 8.6,
				PosterKey: "art-dune-p", BackdropKey: "art-dune", SourceID: "src-r2", SourceName: "Cloudflare R2",
				Tags: []string{"4K", "DV"}, Unwatched: true, IsOffline: true, AddedAt: now.Add(-1 * time.Hour),
			},
			{
				ID: "s-severance", Kind: MediaSeries, Title: "Severance", Year: 2022, Rating: 8.7,
				PosterKey: "art-sev-p", BackdropKey: "art-sev", SourceID: "src-nas", SourceName: "Home NAS",
				Tags: []string{"4K", "HDR10+"}, UnwatchedCount: 3, IsOffline: true, OfflineCount: 2, EpisodeCount: 9,
				AddedAt: now.Add(-2 * time.Hour),
			},
			{
				ID: "m-blade", Kind: MediaMovie, Title: "Blade Runner 2049", Year: 2017, Rating: 8.0,
				PosterKey: "art-blade-p", BackdropKey: "art-blade", SourceID: "src-r2", SourceName: "Cloudflare R2",
				Tags: []string{"4K", "HDR"}, IsDownloading: true, AddedAt: now.Add(-3 * time.Hour),
			},
			{
				ID: "m-inter", Kind: MediaMovie, Title: "Interstellar", Year: 2014, Rating: 8.7,
				PosterKey: "art-inter-p", SourceID: "src-r2", SourceName: "Cloudflare R2",
				Tags: []string{"4K"}, AddedAt: now.Add(-4 * time.Hour),
			},
			{
				ID: "v-hdr", Kind: MediaVideo, Title: "Mastering Dolby Vision Color Science", Creator: "Cinema Lab",
				Platform: "youtube", Duration: 18*time.Minute + 42*time.Second, Year: 2025,
				BackdropKey: "art-yt-hdr", PosterKey: "art-yt-hdr", Tags: []string{"4K"}, IsOffline: true,
				AddedAt: now.Add(-30 * time.Minute),
			},
			{
				ID: "v-bili", Kind: MediaVideo, Title: "Cinematography Breakdown: Desert Lighting", Creator: "FilmCraft",
				Platform: "bilibili", Duration: 12*time.Minute + 15*time.Second, Year: 2025,
				BackdropKey: "art-bili-doc", PosterKey: "art-bili-doc", IsDownloading: true,
				AddedAt: now.Add(-45 * time.Minute),
			},
		}

		dls.tasks = []DownloadTaskView{
			{
				ID: "dl-1", Title: "Blade Runner 2049", Subtitle: "2017", MediaID: "m-blade", MediaKind: MediaMovie,
				SourceID: "src-r2", SourceName: "Cloudflare R2", BackdropKey: "art-blade", PosterKey: "art-blade-p",
				TotalBytes: 14 * 1024 * 1024 * 1024, DoneBytes: 5800 * 1024 * 1024,
				SpeedBytesPerSec: 32 * 1024 * 1024, ETA: 4*time.Minute + 20*time.Second, State: DownloadActive,
			},
			{
				ID: "dl-2", Title: "Cinematography Breakdown", Subtitle: "FilmCraft", MediaID: "v-bili", MediaKind: MediaVideo,
				SourceID: "src-nas", SourceName: "Home NAS", BackdropKey: "art-bili-doc",
				TotalBytes: 620 * 1024 * 1024, DoneBytes: 210 * 1024 * 1024, State: DownloadPaused,
			},
			{
				ID: "dl-3", Title: "Dune: Part Two", Subtitle: "2024", MediaID: "m-dune", MediaKind: MediaMovie,
				SourceID: "src-r2", SourceName: "Cloudflare R2", BackdropKey: "art-dune", PosterKey: "art-dune-p",
				LocalPath:  "/Users/demo/Downloads/Dune.Part.Two.mkv",
				TotalBytes: 8200 * 1024 * 1024, DoneBytes: 8200 * 1024 * 1024, State: DownloadCompleted,
			},
			{
				ID: "dl-4", Title: "Severance", Subtitle: "S1 E1 · Good News About Hell", MediaID: "s-severance", MediaKind: MediaSeries,
				SourceID: "src-nas", SourceName: "Home NAS", BackdropKey: "art-sev", PosterKey: "art-sev-p",
				LocalPath:  "/Users/demo/Downloads/Severance.S01E01.mkv",
				TotalBytes: 2400 * 1024 * 1024, DoneBytes: 2400 * 1024 * 1024, State: DownloadCompleted,
			},
			{
				ID: "dl-5", Title: "Mastering Dolby Vision Color Science", Subtitle: "Cinema Lab", MediaID: "v-hdr", MediaKind: MediaVideo,
				SourceID: "src-r2", SourceName: "Cloudflare R2", BackdropKey: "art-yt-hdr",
				LocalPath:  "/Users/demo/Downloads/HDR.Mastering.mp4",
				TotalBytes: 940 * 1024 * 1024, DoneBytes: 940 * 1024 * 1024, State: DownloadCompleted,
			},
			{
				ID: "dl-6", Title: "Interstellar.2014.IMAX.Remux.mkv",
				SourceID: "src-r2", SourceName: "Cloudflare R2",
				TotalBytes: 42 * 1024 * 1024 * 1024, DoneBytes: 1200 * 1024 * 1024,
				State: DownloadFailed, Error: "connection reset by peer",
			},
		}

		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
			ArtworkLoader: func(_ context.Context, key string) (*ui.Bitmap, bool) {
				b, ok := artworks[key]
				return b, ok
			},
		})
		w.thumbMu.Lock()
		for k, b := range artworks {
			w.posters["art:"+k] = posterCacheEntry{bmp: b}
		}
		w.thumbMu.Unlock()

		tt := ui.NewTester(w.View(), 1120, 820)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		return w, tt
	}

	prevLoc := i18n.Locale()
	t.Cleanup(func() { i18n.ApplyLocale(prevLoc) })

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		w, tt := buildWindow(tc.theme)
		tt.SetLocale(i18n.LangEnglish)
		w.SelectNav(NavDownloads)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		savePNG("downloads-"+tc.name+".png", tt)

		w.SelectNav(NavAllMedia)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		savePNG("library-offline-"+tc.name+".png", tt)
	}

	wZH, ttZH := buildWindow(config.ThemeDark)
	ttZH.SetLocale(i18n.LangChineseSimplified)
	wZH.SelectNav(NavDownloads)
	ttZH.Frame()
	ttZH.Advance(250 * time.Millisecond)
	ttZH.Frame()
	savePNG("downloads-zh-dark.png", ttZH)
}

type stubMediaAuth struct {
	mu sync.Mutex

	jfCalls []struct {
		kind      SourceKind
		serverURL string
		username  string
		password  string
	}
	jfUserID string
	jfToken  string
	jfErr    error

	plexPinID    int64
	plexCode     string
	plexAuthURL  string
	plexStartErr error

	plexPollCalls     int
	plexReadyAfter    int
	plexToken         string
	plexServers       []PlexDiscoveredServer
	plexPollErr       error
	plexPollCtxDoneCh chan struct{}
}

func (s *stubMediaAuth) AuthenticateJellyfin(_ context.Context, kind SourceKind, serverURL, username, password string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jfCalls = append(s.jfCalls, struct {
		kind      SourceKind
		serverURL string
		username  string
		password  string
	}{kind: kind, serverURL: serverURL, username: username, password: password})
	if s.jfErr != nil {
		return "", "", s.jfErr
	}
	return s.jfUserID, s.jfToken, nil
}

func (s *stubMediaAuth) StartPlexPIN(_ context.Context) (int64, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plexStartErr != nil {
		return 0, "", "", s.plexStartErr
	}
	return s.plexPinID, s.plexCode, s.plexAuthURL, nil
}

func (s *stubMediaAuth) PollPlexPIN(ctx context.Context, _ int64) (string, []PlexDiscoveredServer, bool, error) {
	s.mu.Lock()
	s.plexPollCalls++
	calls := s.plexPollCalls
	readyAfter := s.plexReadyAfter
	tok := s.plexToken
	srvs := append([]PlexDiscoveredServer(nil), s.plexServers...)
	err := s.plexPollErr
	doneCh := s.plexPollCtxDoneCh
	s.mu.Unlock()

	if doneCh != nil {
		go func() {
			<-ctx.Done()
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}()
	}

	if err != nil {
		return "", nil, false, err
	}
	if readyAfter > 0 && calls < readyAfter {
		return "", nil, false, nil
	}
	if readyAfter < 0 {
		return "", nil, false, nil
	}
	return tok, srvs, true, nil
}

func waitUntilWelcome(t *testing.T, tt *ui.Tester, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s (texts=%v)", msg, tt.Texts())
}

func TestWelcomeMediaServerAuthJellyfinAndPlex(t *testing.T) {
	prevLoc := i18n.Locale()
	i18n.ApplyLocale(i18n.LangEnglish)
	t.Cleanup(func() { i18n.ApplyLocale(prevLoc) })

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	auth := &stubMediaAuth{
		jfUserID:    "jf-user-42",
		jfToken:     "jf-secret-token-xyz",
		plexPinID:   9001,
		plexCode:    "K7Q9",
		plexAuthURL: "https://app.plex.tv/auth#?code=K7Q9",
		plexToken:   "plex-account-token",
		plexServers: []PlexDiscoveredServer{
			{Name: "Home NAS", URL: "https://192-168-1-20.plex.direct:32400", Token: "srv-token-nas", Owned: true},
			{Name: "Friend Box", URL: "https://friend.example:32400", Token: "srv-token-friend", Owned: false},
		},
		plexReadyAfter: 2,
	}

	var openedURLs []string
	var urlMu sync.Mutex
	w := New(WelcomeDeps{
		BuiltinSourceKinds: testBuiltinSourceKinds,
		Config:             cfg,
		History:            hist,
		Library:            lib,
		Sources:            srcs,
		Downloads:          dls,
		MediaAuth:          auth,
		Actions: WelcomeActions{
			OpenExternalURL: func(raw string) {
				urlMu.Lock()
				openedURLs = append(openedURLs, raw)
				urlMu.Unlock()
			},
		},
	})
	w.sourceForm.plexPollInterval = 15 * time.Millisecond

	tt := ui.NewTester(w.View(), 1100, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Jellyfin Account Sign-In flow: defaults to Account mode, signs in, auto-fills userID + token, saves cleanly.
	w.openAddSourceModalForKind(SourceJellyfin)
	tt.Frame()
	if _, ok := tt.Find("Jellyfin Auth Mode"); !ok {
		t.Fatal("expected Jellyfin Auth Mode segmented toggle")
	}
	if got := w.sourceForm.jfAuthMode.Peek(); got != jfAuthModeAccount {
		t.Fatalf("default Jellyfin auth mode = %q, want %q", got, jfAuthModeAccount)
	}

	w.sourceForm.name.Set("Living Room Jellyfin")
	w.sourceForm.url.Set("https://jf.local:8096")
	w.sourceForm.username.Set("alice")
	w.sourceForm.password.Set("hunter2")
	tt.Frame()

	if err := tt.Click("Sign In"); err != nil {
		t.Fatalf("click Jellyfin Sign In: %v", err)
	}
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Signed in successfully — ready to save")
	}, "Jellyfin sign-in confirmation")

	if got := w.sourceForm.userID.Peek(); got != "jf-user-42" {
		t.Fatalf("auto-filled userID = %q, want jf-user-42", got)
	}
	if got := w.sourceForm.apiKey.Peek(); got != "jf-secret-token-xyz" {
		t.Fatalf("auto-filled apiKey = %q, want jf-secret-token-xyz", got)
	}
	// Never display access token in plaintext in the UI.
	if tt.HasText("jf-secret-token-xyz") {
		t.Fatal("Jellyfin access token must not be rendered in plaintext")
	}

	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source for Jellyfin: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatalf("expected Add Source modal to close after saving Jellyfin, err=%q", w.sourceForm.errMsg.Peek())
	}

	srcs.mu.Lock()
	lastSrc := srcs.sources[len(srcs.sources)-1]
	srcs.mu.Unlock()
	if lastSrc.Kind != SourceJellyfin || lastSrc.Config.UserID != "jf-user-42" || lastSrc.Config.APIKey != "jf-secret-token-xyz" {
		t.Fatalf("saved Jellyfin source config = %+v", lastSrc.Config)
	}
	if lastSrc.Config.Password != "" {
		t.Fatalf("expected raw password cleared after token auth, got %q", lastSrc.Config.Password)
	}

	// Editing an existing Jellyfin source defaults to API Key mode.
	w.openEditSourceModal(lastSrc)
	tt.Frame()
	if got := w.sourceForm.jfAuthMode.Peek(); got != jfAuthModeAPIKey {
		t.Fatalf("editing Jellyfin auth mode = %q, want %q", got, jfAuthModeAPIKey)
	}
	w.closeSourceModal()
	tt.Frame()

	// 2. Direct Save in Jellyfin Account mode auto-authenticates before saving.
	w.openAddSourceModalForKind(SourceEmby)
	tt.Frame()
	w.sourceForm.name.Set("Studio Emby")
	w.sourceForm.url.Set("https://emby.local:8096")
	w.sourceForm.username.Set("bob")
	w.sourceForm.password.Set("pw123")
	tt.Frame()
	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source for auto-sign-in Emby: %v", err)
	}
	waitUntilWelcome(t, tt, func() bool {
		return !w.sourceModalOpen.Peek()
	}, "auto-sign-in Emby save completion")

	srcs.mu.Lock()
	embySrc := srcs.sources[len(srcs.sources)-1]
	srcs.mu.Unlock()
	if embySrc.Kind != SourceEmby || embySrc.Config.APIKey != "jf-secret-token-xyz" {
		t.Fatalf("auto-signed-in Emby source = %+v", embySrc.Config)
	}

	// 3. Plex OAuth PIN flow: generates PIN, opens auth URL, polls & discovers servers, clicking populates fields.
	w.openAddSourceModalForKind(SourcePlex)
	tt.Frame()
	if err := tt.Click("Sign in with Plex"); err != nil {
		t.Fatalf("click Sign in with Plex: %v", err)
	}

	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Home NAS") && tt.HasText("Friend Box")
	}, "Plex discovered servers")

	urlMu.Lock()
	openedCount := len(openedURLs)
	firstURL := ""
	if openedCount > 0 {
		firstURL = openedURLs[0]
	}
	urlMu.Unlock()
	if openedCount < 1 || firstURL != "https://app.plex.tv/auth#?code=K7Q9" {
		t.Fatalf("OpenExternalURL calls = %v, want https://app.plex.tv/auth#?code=K7Q9", openedURLs)
	}

	if err := tt.Click("Plex Server Home NAS"); err != nil {
		t.Fatalf("click Plex Server Home NAS: %v", err)
	}
	tt.Frame()
	if w.sourceForm.name.Peek() != "Home NAS" ||
		w.sourceForm.url.Peek() != "https://192-168-1-20.plex.direct:32400" ||
		w.sourceForm.token.Peek() != "srv-token-nas" {
		t.Fatalf("clicking Plex server populated name=%q url=%q token=%q",
			w.sourceForm.name.Peek(), w.sourceForm.url.Peek(), w.sourceForm.token.Peek())
	}
	if !tt.HasText("Selected") {
		t.Fatal("expected Selected badge on chosen Plex server")
	}

	if err := tt.Click("Save Source"); err != nil {
		t.Fatalf("click Save Source for Plex: %v", err)
	}
	tt.Frame()
	if w.sourceModalOpen.Peek() {
		t.Fatalf("expected Add Source modal to close after saving Plex, err=%q", w.sourceForm.errMsg.Peek())
	}

	// 4. Single-server auto-select + modal close cancels active background polling cleanly.
	auth.mu.Lock()
	auth.plexPollCalls = 0
	auth.plexReadyAfter = -1 // stay pending forever until cancelled
	doneCh := make(chan struct{}, 1)
	auth.plexPollCtxDoneCh = doneCh
	auth.mu.Unlock()

	w.openAddSourceModalForKind(SourcePlex)
	tt.Frame()
	if err := tt.Click("Sign in with Plex"); err != nil {
		t.Fatalf("click Sign in with Plex (cancel check): %v", err)
	}
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("K7Q9") && tt.HasText("Waiting for authorization…")
	}, "Plex waiting PIN display")

	// Wait for at least one poll tick to register the context.
	waitUntilWelcome(t, tt, func() bool {
		auth.mu.Lock()
		defer auth.mu.Unlock()
		return auth.plexPollCalls >= 1
	}, "at least one Plex poll tick")

	// Closing the modal must cancel the background polling context immediately.
	w.sourceModalOpen.Set(false)
	tt.Frame()
	select {
	case <-doneCh:
	case <-time.After(time.Second):
		t.Fatal("expected Plex PIN polling context to be cancelled on modal close")
	}

	assertReactiveClean(t, tt)
}

func TestWelcomeWave2MediaAuthPreviewPNG(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_DUMP_WAVE2_PREVIEW_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_DUMP_WAVE2_PREVIEW_DIR to render Welcome media auth modal PNG previews")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	_ = cfg.Set(config.KeyThemeMaterial, config.ThemeDark)
	auth := &stubMediaAuth{
		jfUserID:    "jf-user-1",
		jfToken:     "jf-token-1",
		plexPinID:   42,
		plexCode:    "K7Q9",
		plexAuthURL: "https://app.plex.tv/auth#?code=K7Q9",
		plexToken:   "plex-token",
		plexServers: []PlexDiscoveredServer{
			{Name: "Home NAS", URL: "https://192-168-1-20.plex.direct:32400", Token: "srv-1", Owned: true},
			{Name: "Living Room Plex", URL: "https://plex.home.arpa:32400", Token: "srv-2", Owned: false},
		},
		plexReadyAfter: -1,
	}

	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		MediaAuth: auth,
		Actions: WelcomeActions{
			OpenExternalURL: func(string) {},
		},
	})
	w.sourceForm.plexPollInterval = 20 * time.Millisecond

	tt := ui.NewTester(w.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale(i18n.LangEnglish)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

	savePNG := func(name string) {
		t.Helper()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Jellyfin Account Sign-In modal (signed in confirmation visible)
	w.openAddSourceModalForKind(SourceJellyfin)
	tt.Frame()
	w.sourceForm.name.Set("Home Jellyfin")
	w.sourceForm.url.Set("https://jellyfin.home.arpa:8096")
	w.sourceForm.username.Set("alex")
	w.sourceForm.password.Set("secret")
	tt.Frame()
	_ = tt.Click("Sign In")
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Signed in successfully — ready to save")
	}, "Jellyfin preview sign-in")
	savePNG("welcome-jellyfin-account.png")

	// 2. Plex OAuth PIN waiting state
	w.closeSourceModal()
	w.openAddSourceModalForKind(SourcePlex)
	tt.Frame()
	_ = tt.Click("Sign in with Plex")
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("K7Q9")
	}, "Plex preview PIN")
	savePNG("welcome-plex-pin.png")

	// 3. Plex discovered servers state (with Home NAS selected)
	auth.mu.Lock()
	auth.plexReadyAfter = 1
	auth.mu.Unlock()
	waitUntilWelcome(t, tt, func() bool {
		return tt.HasText("Home NAS") && tt.HasText("Living Room Plex")
	}, "Plex preview servers")
	_ = tt.Click("Plex Server Home NAS")
	tt.Frame()
	savePNG("welcome-plex-servers.png")

	w.closeSourceModal()
	tt.Frame()
}

func TestMePageRecentsFavoritesAndDownloads(t *testing.T) {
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

	// Sidebar rail should have Me, and NOT standalone Recents or Downloads items.
	if _, ok := tt.Find("Sidebar Icon " + NavMe); !ok {
		t.Fatal("expected Me icon in sidebar rail")
	}
	if _, ok := tt.Find("Sidebar Icon " + NavRecents); ok {
		t.Fatal("did not expect standalone Recents icon in sidebar rail")
	}
	if _, ok := tt.Find("Sidebar Icon " + NavDownloads); ok {
		t.Fatal("did not expect standalone Downloads icon in sidebar rail")
	}

	// Media Library must NOT show Recents or Favorites tabs.
	w.SelectNav(NavAllMedia)
	tt.Frame()
	if _, ok := tt.Find("Recents"); ok {
		t.Fatal("did not expect Recents tab inside Media Library")
	}
	if _, ok := tt.Find("Favorites"); ok {
		t.Fatal("did not expect Favorites tab inside Media Library")
	}

	// Click Me in sidebar rail -> defaults to Recents tab.
	if err := tt.Click("Me"); err != nil {
		t.Fatalf("click Me rail item: %v", err)
	}
	tt.Frame()
	if got := w.selectedNav.Peek(); got != NavMe {
		t.Fatalf("selectedNav = %q, want %q", got, NavMe)
	}
	if got := w.meTab.Peek(); got != MeTabRecents {
		t.Fatalf("meTab = %q, want %q", got, MeTabRecents)
	}
	if !w.isRailNavActive(NavMe) {
		t.Fatal("expected Me rail item to stay active on Recents tab")
	}
	if _, ok := tt.Find("Clear History"); !ok {
		t.Fatal("expected Clear History button in header right on Recents tab")
	}
	if !tt.HasText("LocalClip.mp4") || !tt.HasText("Demo Live Stream") {
		t.Fatalf("expected recent history items on Recents tab, texts=%v", tt.Texts())
	}

	// Filter to Network entries.
	if err := tt.Click("Recents Filter"); err != nil {
		t.Fatalf("open Recents Filter dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Network"); err != nil {
		t.Fatalf("click Network filter: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Demo Live Stream") || tt.HasText("LocalClip.mp4") {
		t.Fatalf("Network filter did not isolate network history entries")
	}

	// Switch to Favorites tab inside Me.
	if err := tt.Click("Favorites"); err != nil {
		t.Fatalf("click Me Favorites tab: %v", err)
	}
	tt.Frame()
	if got := w.meTab.Peek(); got != MeTabFavorites {
		t.Fatalf("meTab after Favorites click = %q, want %q", got, MeTabFavorites)
	}
	if _, ok := tt.Find("Me Favorites Grid"); !ok {
		t.Fatal("expected Me Favorites Grid on Favorites tab")
	}
	favThumb := findUnclipped(t, tt, "Favorite Thumb Severance")
	assertDIPNear(t, "favorite.thumb.Aspect16x9", favThumb.W/favThumb.H, 16.0/9.0, 0.05)
	if _, ok := tt.Find("Sort Library"); !ok {
		t.Fatal("expected Sort control in header right on Favorites tab")
	}

	// Unfavorite removes item cleanly and renders empty state when none remain.
	if err := tt.Click("Remove from favorites Severance"); err != nil {
		t.Fatalf("click Remove from favorites Severance: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Me Favorites Empty Card"); !ok {
		t.Fatal("expected Me Favorites Empty Card after removing last favorite")
	}

	// Switch to Downloads tab inside Me.
	if err := tt.Click("Downloads"); err != nil {
		t.Fatalf("click Me Downloads tab: %v", err)
	}
	tt.Frame()
	if got := w.meTab.Peek(); got != MeTabDownloads {
		t.Fatalf("meTab after Downloads click = %q, want %q", got, MeTabDownloads)
	}
	if _, ok := tt.Find("Downloads Active Grid"); !ok {
		t.Fatal("expected Downloads Active Grid on Me Downloads tab")
	}
	if _, ok := tt.Find("Downloads Completed Grid"); !ok {
		t.Fatal("expected Downloads Completed Grid on Me Downloads tab")
	}

	// Live progress updates (RefreshProgress) refresh the Downloads tab immediately.
	dls.mu.Lock()
	dls.tasks[0].DoneBytes = 750 * 1024 * 1024
	dls.tasks[0].TotalBytes = 1000 * 1024 * 1024
	dls.mu.Unlock()
	w.RefreshProgress()
	tt.Frame()
	if !tt.HasText("75%") {
		t.Fatalf("expected live progress 75%% after RefreshProgress, texts=%v", tt.Texts())
	}

	// Legacy SelectNav(NavRecents / NavFavorites / NavDownloads) route directly to Me with matching tab.
	w.SelectNav(NavRecents)
	tt.Frame()
	if w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabRecents {
		t.Fatalf("SelectNav(NavRecents) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.meTab.Peek(), NavMe, MeTabRecents)
	}
	w.SelectNav(NavFavorites)
	tt.Frame()
	if w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabFavorites {
		t.Fatalf("SelectNav(NavFavorites) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.meTab.Peek(), NavMe, MeTabFavorites)
	}
	w.SelectNav(NavDownloads)
	tt.Frame()
	if w.selectedNav.Peek() != NavMe || w.meTab.Peek() != MeTabDownloads {
		t.Fatalf("SelectNav(NavDownloads) = (%q, %q), want (%q, %q)", w.selectedNav.Peek(), w.meTab.Peek(), NavMe, MeTabDownloads)
	}

	assertReactiveClean(t, tt)
}

func TestDetailPlayPrefersSmartTargetEpisodeOverCardPlayURL(t *testing.T) {
	t.Parallel()

	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	now := time.Now()
	lib.mu.Lock()
	sev := lib.details["s-severance"]
	// Mirror welcomeLibrary.GetDetail, where MediaCard.PlayURL is populated (e.g. from episode 1).
	sev.PlayURL = "http://127.0.0.1:9999/sev-101.mkv"
	sev.Seasons = []Season{
		{
			Number: 2,
			Title:  "Season 2",
			Episodes: []Episode{
				{ID: "ep-201", SeasonNum: 2, EpisodeNum: 1, Title: "Ep 1", Watched: true, LastPlayedAt: now.Add(-2 * time.Hour), PlayURL: "http://127.0.0.1:9999/s02e01.mkv"},
				{ID: "ep-202", SeasonNum: 2, EpisodeNum: 2, Title: "Ep 2", Progress: 5 * time.Minute, LastPlayedAt: now.Add(-1 * time.Hour), PlayURL: "http://127.0.0.1:9999/s02e02.mkv"},
				{ID: "ep-203", SeasonNum: 2, EpisodeNum: 3, Title: "Ep 3", Progress: 25*time.Minute + 20*time.Second, LastPlayedAt: now, PlayURL: "http://127.0.0.1:9999/s02e03.mkv"},
			},
		},
	}
	lib.mu.Unlock()

	var playedURLs []string
	w := New(WelcomeDeps{
		Config:    cfg,
		History:   hist,
		Library:   lib,
		Sources:   srcs,
		Downloads: dls,
		Actions: WelcomeActions{
			PlayURL: func(raw string) { playedURLs = append(playedURLs, raw) },
		},
	})
	tt := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(tt.Close)

	w.OpenDetail("s-severance")
	tt.Frame()

	// The CTA must target the most recently played in-progress episode (S2 E3) and clicking it must play S2 E3, not det.PlayURL.
	wantCTA := detailPlayCTALabel(sev)
	if err := tt.Click(wantCTA); err != nil {
		t.Fatalf("click smart episode CTA %q: %v (texts=%v)", wantCTA, err, tt.Texts())
	}
	if len(playedURLs) != 1 || playedURLs[0] != "http://127.0.0.1:9999/s02e03.mkv" {
		t.Fatalf("playedURLs = %v, want [http://127.0.0.1:9999/s02e03.mkv]", playedURLs)
	}
}
