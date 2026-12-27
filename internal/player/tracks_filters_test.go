package player

import "testing"

func TestDecodeTrackID(t *testing.T) {
	for _, tc := range []struct {
		value any
		id    int
		ok    bool
	}{
		{int64(4), 4, true},
		{nil, 0, true},
		{false, 0, true},
		{"no", 0, true},
		{true, 0, false},
		{"auto", 0, false},
	} {
		if id, ok := decodeTrackID(tc.value); id != tc.id || ok != tc.ok {
			t.Errorf("decodeTrackID(%#v) = %d, %v, want %d, %v", tc.value, id, ok, tc.id, tc.ok)
		}
	}
}

func TestInferSubtitleLangAndTitle(t *testing.T) {
	for _, tc := range []struct{ sub, title, lang string }{
		{"Film.zh-Hans.vtt", "zh-Hans.vtt", "zh-Hans"},
		{"Film.zh-CN.srt", "zh-CN.srt", "zh-CN"},
		{"Film.ai-zh.srt", "ai-zh.srt", "zh"},
		{"Film.ai-en.srt", "ai-en.srt", "en"},
		{"Film.asr-zh.vtt", "asr-zh.vtt", "zh"},
		{"Film.asr-zh-Hant.vtt", "asr-zh-Hant.vtt", "zh-Hant"},
		{"Film.asr.vtt", "asr.vtt", ""},
		{"Film.en.vtt", "en.vtt", "en"},
		{"Film.ja.srt", "ja.srt", "ja"},
		{"Film.ko.srt", "ko.srt", "ko"},
		{"Film.commentary.srt", "commentary.srt", ""},
		{"Film.srt", "Film.srt", ""},
		{"Other.en_US.vtt", "Other.en_US.vtt", "en-US"},
	} {
		if title, lang := inferSubtitleLangAndTitle("Film.mkv", tc.sub); title != tc.title || lang != tc.lang {
			t.Errorf("%s: title=%q lang=%q, want %q and %q", tc.sub, title, lang, tc.title, tc.lang)
		}
	}
	if title, lang := inferSubtitleLangAndTitle("Clip via VidBee.f100027.mp4", "Clip via VidBee.ai-zh.srt"); title != "ai-zh.srt" || lang != "zh" {
		t.Errorf("format suffix video: title=%q lang=%q, want %q and %q", title, lang, "ai-zh.srt", "zh")
	}
}
