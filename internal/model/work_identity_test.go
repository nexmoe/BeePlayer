package model

import "testing"

func TestWorkIdentity(t *testing.T) {
	base := NewWorkIdentity("series", "怪奇物语", "Stranger Things", 2016, map[string]string{"tmdb": "1", "douban": "9"})
	for _, tc := range []struct {
		title string
		year  int
		ids   map[string]string
		want  bool
	}{
		{"怪奇物语 第一季", 2016, nil, true}, {"怪奇物语第１季", 2016, nil, true},
		{"  STRANGER THINGS Season 01", 2016, nil, true}, {"Stranger Things S01", 2016, nil, true},
		{"怪奇物语 第一季", 2025, nil, false}, {"怪奇物语第一季", 0, nil, false},
		{"怪奇物语第二季", 2016, base.ExternalIDs, false}, {"怪奇物语 S02", 2016, nil, false},
		{"怪奇物语第1季（中配）", 2016, base.ExternalIDs, false}, {"怪奇物语粤语版第一季", 2016, nil, false},
		{"怪奇物语第一季", 2016, map[string]string{"tmdb": "2", "douban": "9"}, false},
		{"Unknown", 2016, map[string]string{"TMDB": " 1 "}, true},
	} {
		b := NewWorkIdentity("series", tc.title, "", tc.year, tc.ids)
		left, _ := base.Match(b)
		right, _ := b.Match(base)
		if left != tc.want || right != tc.want {
			t.Errorf("matching %+v against %+v = %t/%t, want %t", base, b, left, right, tc.want)
		}
	}
}
