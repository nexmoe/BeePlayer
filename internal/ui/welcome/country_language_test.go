package welcome

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDetailCountryUILanguage(t *testing.T) {
	tt := ui.NewTester(func() {}, 402, 874)
	defer tt.Close()
	defer tt.SetLocale("")
	for _, tc := range []struct{ lang, want string }{{"zh-Hans", "美国 / 英国"}, {"en", "United States / United Kingdom"}, {"ja", "アメリカ合衆国 / イギリス"}, {"ko", "미국 / 영국"}} {
		tt.SetLocale(tc.lang)
		if got := detailLocalizeCountries([]string{"United States of America", "USA", "United Kingdom"}); got != tc.want {
			t.Errorf("%s got %q want %q", tc.lang, got, tc.want)
		}
	}
}
