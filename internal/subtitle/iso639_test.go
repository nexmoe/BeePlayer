package subtitle

import "testing"

func TestISO639CodeVariants(t *testing.T) {
	for _, variants := range [][3]string{
		{"sq", "alb", "sqi"}, {"hy", "arm", "hye"}, {"eu", "baq", "eus"}, {"my", "bur", "mya"},
		{"zh", "chi", "zho"}, {"cs", "cze", "ces"}, {"nl", "dut", "nld"}, {"fr", "fre", "fra"},
		{"ka", "geo", "kat"}, {"de", "ger", "deu"}, {"el", "gre", "ell"}, {"is", "ice", "isl"},
		{"mk", "mac", "mkd"}, {"mi", "mao", "mri"}, {"ms", "may", "msa"}, {"fa", "per", "fas"},
		{"ro", "rum", "ron"}, {"sk", "slo", "slk"}, {"bo", "tib", "bod"}, {"cy", "wel", "cym"},
	} {
		preferred := variants[0]
		name := LanguageName(preferred)
		if name == "" || LanguageCode(name) != preferred {
			t.Errorf("%s / %q did not round-trip", preferred, name)
		}
		for _, code := range variants[1:] {
			if LanguageCode(code) != preferred || LanguageName(code) != name {
				t.Errorf("%s did not resolve to %s / %s", code, preferred, name)
			}
		}
	}
	for _, code := range []string{"und", "zxx", "ace", "enm"} {
		if name := LanguageName(code); name == "" || LanguageCode(code) != code {
			t.Errorf("%s did not resolve: %q", code, name)
		}
	}
}
