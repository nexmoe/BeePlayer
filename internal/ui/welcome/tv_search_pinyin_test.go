// Surface: TV search with Latin input for Chinese titles and settings.
package welcome

import (
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestTVSearchPinyin(t *testing.T) {
	for _, tc := range []struct{ route, name, title, query string }{
		{NavHome, "initials on Home", "流浪地球", "LLDQ"},
		{NavAllMedia, "full pinyin in Library", "哪吒之魔童降世", "nezhazhimotongjiangshi"},
	} {
		t.Run("user opens a Chinese title using "+tc.name, func(t *testing.T) {
			// Given a title from a provider with literal matching only.
			device := tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}
			w, tt, press := device.start(t, tc.route)
			lib := w.deps.Library.(*stubLibrary)
			card := MediaCard{ID: "chinese", Title: tc.title, Kind: MediaMovie}
			lib.mu.Lock()
			lib.cards = append(lib.cards, card)
			lib.details[card.ID] = &MediaDetail{MediaCard: card}
			lib.mu.Unlock()
			lib.notify()
			tt.Advance(time.Second)
			// When typing a partial query, then the rest without submitting.
			press(gamepad.ActionConfirm)
			tt.Type(tc.query[:2])
			tt.Advance(time.Second)
			findUnclipped(t, tt, "TV Search Result "+tc.title)
			tt.Type(tc.query[2:])
			tt.Advance(time.Second)
			tt.Key(0, ui.KeyDown)
			tt.Advance(time.Second)
			// Then the suggestion opens the matching detail and Back keeps the Latin draft.
			requireTVEpisodeFocus(t, tt, "TV Search Result "+tc.title)
			press(gamepad.ActionConfirm)
			if _, found := tt.Find("Detail Hero Title"); !found || !tt.HasExactText(tc.title) {
				t.Fatal("did not open the matching title")
			}
			press(gamepad.ActionBack)
			requireTVSearchValue(t, tt, "TV Keyboard Input", tc.query)
		})
	}
	t.Run("user finds a named source by pinyin initials", func(t *testing.T) {
		// Given a saved network source with a Chinese name.
		w, tt, press := (tvKeyboardDevice{width: 3840, kind: gamepad.DeviceSwitch}).start(t, NavSources)
		src := w.deps.Sources.(*stubSources)
		src.mu.Lock()
		src.sources[0].Name = "家庭影院"
		src.mu.Unlock()
		w.Refresh()
		tt.Advance(time.Second)
		// When typing the initials without a Chinese IME.
		press(gamepad.ActionConfirm)
		tt.Type("jtyy")
		tt.Advance(time.Second)
		// Then the named source is the first reachable match.
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		requireTVEpisodeFocus(t, tt, "TV Source 家庭影院")
	})
	t.Run("user finds the Chinese language setting by pinyin", func(t *testing.T) {
		// Given a Chinese-language app with a Latin keyboard.
		_, tt, press := (tvKeyboardDevice{width: 1920, kind: gamepad.DeviceXbox}).start(t, NavSettings)
		tt.SetLocale("zh-Hans")
		tt.Advance(time.Second)
		// When typing the full reading of the Language control.
		press(gamepad.ActionAudio, gamepad.ActionConfirm)
		requireTVSearchValue(t, tt, "TV Keyboard Input", "")
		tt.Type("yuyan")
		tt.Advance(time.Second)
		// Then the exact control ranks ahead of partial matches.
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		requireTVEpisodeFocus(t, tt, "TV Setting 语言 — 通用")
	})
	t.Run("user finds an episode by the initials of its title", func(t *testing.T) {
		// Given a season with a named episode outside the initial page.
		w, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, "episodes")
		lib := w.deps.Library.(*stubLibrary)
		detail := makeLargeSeriesFixture(120, true)
		detail.Seasons[0].Episodes[106].Title = "雪夜追凶"
		lib.mu.Lock()
		lib.details["s-conan"] = detail
		lib.mu.Unlock()
		w.Refresh()
		tt.Advance(time.Second)
		// When searching from the episode toolbar.
		press(gamepad.ActionConfirm)
		tt.Type("xyzx")
		tt.Advance(time.Second)
		// Then the matching episode can receive focus.
		tt.Key(0, ui.KeyDown)
		tt.Advance(time.Second)
		requireTVEpisodeFocus(t, tt, "TV Episode S01E107 雪夜追凶")
	})
	t.Run("user finds a recent Chinese video outside the library", func(t *testing.T) {
		// Given a recently played file that is absent from the poster wall.
		w, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, NavHome)
		if err := w.deps.History.Add(model.HistoryEntry{URL: "/Movies/無間道.mkv", Name: "無間道.mkv", Date: time.Now()}); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		// When entering the traditional Chinese title's initials.
		press(gamepad.ActionConfirm)
		tt.Type("wjd")
		tt.Advance(time.Second)
		// Then the recent playback entry is visible without committing the query.
		findUnclipped(t, tt, "TV Search Result 無間道.mkv")
	})
}

func TestTVSearchPinyinRefresh(t *testing.T) {
	t.Run("user edits and cancels a search while a large catalog changes", func(t *testing.T) {
		// Given a catalog large enough to build title suggestions in the background.
		w, tt, press := (tvKeyboardDevice{width: 1280, kind: gamepad.DeviceRemote}).start(t, NavHome)
		lib := w.deps.Library.(*stubLibrary)
		lib.mu.Lock()
		for i := range 5100 {
			lib.cards = append(lib.cards, MediaCard{ID: strconv.Itoa(i), Title: "流浪地球", Kind: MediaMovie})
		}
		lib.cards = append(lib.cards, MediaCard{ID: "film", Title: "无间道", Kind: MediaMovie})
		lib.mu.Unlock()
		lib.notify()
		tt.Advance(time.Second)
		// When cancelling the first draft and typing a different title.
		press(gamepad.ActionConfirm)
		tt.Type("ll")
		press(gamepad.ActionBack, gamepad.ActionConfirm)
		tt.Type("w")
		tt.Type("jd")
		waitUntilWelcome(t, tt, func() bool {
			_, ok := tt.Find("TV Search Result 无间道")
			return ok
		}, "current title after editing")
		if _, found := tt.Find("TV Search Result 流浪地球"); found {
			t.Fatal("the cancelled search replaced the current results")
		}
		// Then the current draft picks up a changed title and removes the old match.
		lib.mu.Lock()
		lib.cards[len(lib.cards)-1].Title = "无间道三"
		lib.mu.Unlock()
		lib.notify()
		waitUntilWelcome(t, tt, func() bool {
			_, current := tt.Find("TV Search Result 无间道三")
			_, old := tt.Find("TV Search Result 无间道")
			return current && !old
		}, "new title after catalog refresh")
		requireTVSearchValue(t, tt, "TV Keyboard Input", "wjd")
	})
}
