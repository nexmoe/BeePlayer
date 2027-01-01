package library

import "testing"

func TestPluginMovieTitle(t *testing.T) {
	for _, tt := range []struct{ title, base, edition string }{
		{"无名火之歃血同盟粤语版", "无名火之歃血同盟", "粤语版"},
		{"City（国语版）", "City", "国语版"},
		{"Tears of Steel (750p HLS)", "Tears of Steel", "750p HLS"},
		{"City 2", "City 2", ""},
		{"City (Director's Cut)", "City (Director's Cut)", ""},
		{"City (2026)", "City (2026)", ""},
		{"(HLS)", "(HLS)", ""},
	} {
		if title, edition := PluginMovieTitle(tt.title); title != tt.base || edition != tt.edition {
			t.Errorf("%q became %q / %q", tt.title, title, edition)
		}
	}
}

func TestPluginMovieOriginalTitle(t *testing.T) {
	titles := []string{"Tears of Steel", "钢铁之泪"}
	if !samePluginMovieTitle("Tears-of-Steel", titles) {
		t.Error("punctuation should not prevent a match")
	}
	for _, original := range []string{"", " ", "Tears", "Tears of Steel 2", "Steel City"} {
		if samePluginMovieTitle(original, titles) {
			t.Errorf("incorrect match for %q", original)
		}
	}
}
