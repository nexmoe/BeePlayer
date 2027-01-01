package welcome

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: native series detail, including the loading and spring animation frames.
func TestSeasonSwitchLayout(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float32
		scroll        bool
	}{
		{"user switches seasons on desktop", 1280, 760, false},
		{"user switches seasons in a narrow window", 402, 874, false},
		{"user switches seasons after scrolling to the bottom", 1280, 760, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given one season with specials, one still loading its count and a shorter third season.
			src := catalogFixtureSource("os", "anime")
			w, f, tt := catalogFixture(t, tc.width, []CatalogSource{src}, nil)
			nextCatalogCall(t, f.requests)
			tt.Resize(tc.width, tc.height)
			tt.Frame()
			card := MediaCard{ID: "catalog:os:show", SourceID: src.ID, Kind: MediaSeries, Title: "无职转生到了异世界就拿出真本事", Year: 2021}
			f.details[card.ID] = &MediaDetail{MediaCard: card}
			season := func(n, count, special int, overview string) Season {
				s := Season{Number: n, DisplayTitle: fmt.Sprintf("%s 第%d季", card.Title, n), Overview: overview, CombinedParts: special > 0}
				for i := 1; i <= count+special; i++ {
					id := fmt.Sprintf("s%de%d", n, i)
					s.Episodes = append(s.Episodes, Episode{ID: id, SeasonNum: n, EpisodeNum: i, Special: i > count, Title: id, PlayURL: "beeplayer-vfs:" + id})
				}
				return s
			}
			first := season(1, 23, 1, "旅程开始。")
			second := season(2, 24, 2, strings.Repeat("在前往北方的旅途中遇到了新同伴。", 9))
			third := season(3, 14, 0, "新的目的地。")
			page := func(middle Season) CatalogDetailPage {
				return CatalogDetailPage{DefaultSeason: 1, Detail: MediaDetail{MediaCard: card, Seasons: []Season{first, middle, third}}}
			}
			w.OpenDetail(card.ID)
			tt.Frame()
			nextCatalogCall(t, f.detailsRequested).reply <- page(Season{Number: 2, CatalogUnloaded: true})
			waitUntilWelcome(t, tt, func() bool { return tt.HasText("23 + 1 SP") }, "first season")
			tt.Advance(time.Second)
			label := func(n int) string { return i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": n}) }
			tabs := func() []ui.Rect {
				return []ui.Rect{findButtonUnclipped(t, tt, label(1)), findButtonUnclipped(t, tt, label(2)), findButtonUnclipped(t, tt, label(3))}
			}
			if tc.scroll {
				top := tabs()[0].Y
				tt.Scroll(ui.Point{X: 215, Y: 162}, 0, tc.height)
				tt.Advance(time.Second)
				if tabs()[0].Y >= top {
					t.Fatal("did not scroll down to the episodes")
				}
			}
			initial := tabs()
			shelf := findUnclipped(t, tt, "Episode Thumb S01E01")
			actions := findUnclipped(t, tt, "Detail Hero Actions")
			check := func(stage, thumb string) {
				t.Helper()
				got := tabs()
				ep := findUnclipped(t, tt, thumb)
				assertDIPNear(t, stage+" actions", findUnclipped(t, tt, "Detail Hero Actions").Y, actions.Y, .5)
				for i, r := range got {
					name := stage + " " + label(i+1)
					assertDIPNear(t, name+" left", r.X, initial[i].X, .5)
					assertDIPNear(t, name+" top", r.Y, initial[i].Y, .5)
					assertDIPNear(t, name+" width", r.W, initial[i].W, .5)
					assertDIPNear(t, name+" height", r.H, initial[i].H, .5)
				}
				assertDIPNear(t, stage+" left", ep.X, shelf.X, .5)
				assertDIPNear(t, stage+" top", ep.Y, shelf.Y, .5)
				assertDIPNear(t, stage+" width", ep.W, shelf.W, .5)
				assertDIPNear(t, stage+" height", ep.H, shelf.H, .5)
			}
			// When switching from a short synopsis to a longer one and back through cached seasons.
			click := func(n int) {
				t.Helper()
				if err := tt.Click(label(n)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			click(2)
			reply := nextCatalogCall(t, f.detailsRequested)
			// Then only the selection indicator travels, even as episode counts arrive.
			check("loading", "Detail Episode Thumbnail Skeleton")
			reply.reply <- page(second)
			waitUntilWelcome(t, tt, func() bool { return tt.HasText("24 + 2 SP") && tt.HasText("Episode Title S02E01") }, "second season")
			check("loaded", "Episode Thumb S02E01")
			tt.Advance(time.Second)
			check("settled", "Episode Thumb S02E01")
			for _, n := range []int{3, 1, 2} {
				click(n)
				tt.Advance(60 * time.Millisecond)
				check("switch", fmt.Sprintf("Episode Thumb S%02dE01", n))
				tt.Advance(time.Second)
				check("cached", fmt.Sprintf("Episode Thumb S%02dE01", n))
				if !tt.HasText(fmt.Sprintf("Episode Title S%02dE01", n)) {
					t.Fatalf("season %d did not open", n)
				}
			}
			assertReactiveClean(t, tt)
		})
	}
}

// Surface: native catalog season strip and its animated selection indicator.
func TestSeasonTabContentWidth(t *testing.T) {
	t.Run("user sees short episode counts and specials fit their own tabs", func(t *testing.T) {
		// Given a series with single-digit counts, a split season and a short last tab.
		src := catalogFixtureSource("os", "series")
		w, f, tt := catalogFixture(t, 1280, []CatalogSource{src}, nil)
		nextCatalogCall(t, f.requests)
		card := MediaCard{ID: "catalog:os:width", SourceID: src.ID, Kind: MediaSeries, Title: "North"}
		f.details[card.ID] = &MediaDetail{MediaCard: card}
		var seasons []Season
		for i, count := range []int{8, 9, 24, 14, 8} {
			n := i + 1
			sn := Season{Number: n}
			for j := 1; j <= count; j++ {
				id := fmt.Sprintf("s%de%d", n, j)
				sn.Episodes = append(sn.Episodes, Episode{ID: id, SeasonNum: n, EpisodeNum: j, Title: id, PlayURL: "beeplayer-vfs:" + id})
			}
			if n == 3 {
				sn.UnavailableSpecials = []vfs.CatalogSpecial{{Name: "Recap"}, {Name: "Bonus"}}
			}
			seasons = append(seasons, sn)
		}
		w.OpenDetail(card.ID)
		tt.Frame()
		nextCatalogCall(t, f.detailsRequested).reply <- CatalogDetailPage{DefaultSeason: 1, Detail: MediaDetail{MediaCard: card, Seasons: seasons}}
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("24 + 2 SP") }, "season counts")
		tt.Advance(time.Second)
		label := func(n int) string { return i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": n}) }
		// When switching from a single digit to a long SP label and back.
		for _, n := range []int{2, 3, 5} {
			if err := tt.Click(label(n)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(time.Second)
			// Then the underline ends with the actual count, including on the final tab.
			tab := findButtonUnclipped(t, tt, label(n))
			bar := findUnclipped(t, tt, "Detail Season Tabs Active Bar")
			title := ui.ShapeText(label(n), s.Of(s.FontSize(14.5), s.FontWeight(s.Semibold)), 0)
			count := ui.ShapeText(seasons[n-1].tabCount(), s.Of(s.FontSize(11.5), s.FontWeight(s.Medium), s.FontFeatures("tnum")), 0)
			want := title.Width + 6 + count.Width
			assertDIPNear(t, label(n)+" content", tab.W, want, .5)
			assertDIPNear(t, label(n)+" underline", bar.X+bar.W, tab.X+tab.W, .5)
		}
		assertReactiveClean(t, tt)
	})
}
