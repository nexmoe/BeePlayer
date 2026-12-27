package player

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// Surface: native playback (BeePlayer libmpv, software render API, no window).
func TestUserReadsMultilingualSubtitles(t *testing.T) {
	library := os.Getenv("BEEPLAYER_SUBTITLE_TEST_LIBMPV")
	if library == "" {
		library = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
		if _, err := os.Stat(library); os.IsNotExist(err) {
			t.Skip("BeePlayer libmpv unavailable")
		}
	}

	// Given a clean process, run the same test there so native stderr is captured
	// and Fontconfig cannot reuse a config loaded by a different playback test.
	const child = "BEEPLAYER_SUBTITLE_TEST_CHILD"
	if os.Getenv(child) != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUserReadsMultilingualSubtitles$", "-test.v")
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(env string) bool {
			return strings.HasPrefix(env, "FONTCONFIG_")
		}), child+"=1", "HOME="+t.TempDir(), "XDG_CACHE_HOME="+t.TempDir())
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("headless playback: %v", err)
		}
		for line := range strings.SplitSeq(string(output), "\n") {
			lower := strings.ToLower(line)
			for _, warning := range []string{"cannot load font", "fontconfig error", "failed to find any fallback", "glyph not found", "lastresort"} {
				if strings.Contains(lower, warning) {
					t.Error(line)
					break
				}
			}
		}
		for _, prefix := range []string{"[sub/ass]", "[osd/libass]"} {
			if !strings.Contains(string(output), prefix+" Using font provider fontconfig") {
				t.Errorf("%s did not report using Fontconfig", prefix)
			}
		}
		if t.Failed() {
			t.Logf("%s", output)
		}
		return
	}

	lib, err := mpv.LoadLibrary(library)
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	core, render := startSubtitlePlayback(t, lib, prefs)

	scripts := []struct{ language, text, characters string }{
		{"Simplified Chinese", "中文字幕渲染测试", "中文字幕"},
		{"Traditional Chinese", "繁體中文字幕測試", "繁體測試"},
		{"Japanese", "日本語の字幕テスト", "日本語の"},
		{"Korean", "한국어 자막 테스트", "한국어막"},
		{"Arabic", "اختبار الترجمة العربية", "مرعت"},
		{"Cyrillic", "Проверка русских субтитров", "Прчв"},
		{"Thai", "ทดสอบคำบรรยายภาษาไทย", "ทดสอ"},
		{"Latin and punctuation", "Hello World — 123 ☀ ☂", "HW—1☀☂"},
	}
	for _, script := range scripts {
		t.Run("user reads "+script.language+" SRT subtitles", func(t *testing.T) {
			// Given UTF-8 subtitles in this script over a black video.
			// When the user plays the full sentence and then individual characters.
			// Then the sentence is visible and distinct characters have distinct glyph shapes.
			renderSubtitle(t, core, render, script.text, nil, false)
			seen := make(map[[32]byte]rune)
			for _, character := range script.characters {
				hash := renderSubtitle(t, core, render, string(character), nil, false)
				if previous, ok := seen[hash]; ok {
					t.Errorf("%q and %q produced the same cropped glyph bitmap", previous, character)
				}
				seen[hash] = character
			}
		})
	}

	t.Run("user reads uniform Simplified Chinese glyphs without mixed Japanese/Chinese fallback", func(t *testing.T) {
		// JIS-shared kanji (那, 你) and Simplified-only hanzi (额, 费, 们, 办) must come
		// from the same CJK face rather than splitting across Japanese and Chinese fonts
		// with mismatched glyph heights across sans-serif, serif, monospace, and missing ASS fonts.
		chars := []string{"那", "额", "费", "你", "们", "办"}
		assertUniform := func(label string, ass bool) {
			t.Helper()
			minH, maxH := subtitleFrameHeight, 0
			for _, ch := range chars {
				box := renderSubtitleBox(t, core, render, ch, nil, ass)
				if box.Dy() < minH {
					minH = box.Dy()
				}
				if box.Dy() > maxH {
					maxH = box.Dy()
				}
			}
			if maxH-minH > 4 {
				t.Errorf("%s: mismatched Simplified Chinese glyph heights across %v: min=%dpx max=%dpx (mixed font fallback)", label, chars, minH, maxH)
			}
		}
		assertUniform("sans-serif", false)
		assertUniform("missing ASS font", true)
		for _, family := range []string{"serif", "monospace"} {
			if err := core.MPV.SetString("sub-font", family); err != nil {
				t.Fatal(err)
			}
			assertUniform(family, false)
		}
		if err := core.MPV.SetString("sub-font", "sans-serif"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("user reads styled ASS subtitles when the named font is missing", func(t *testing.T) {
		// Given an ASS style referencing a locally unavailable font in a multilingual file.
		// When the user selects that subtitle track.
		// Then every script uses a visible fallback and the ASS style retains its red text.
		for _, script := range scripts {
			renderSubtitle(t, core, render, script.text, nil, true)
		}
		if renderSubtitle(t, core, render, "中", nil, true) == renderSubtitle(t, core, render, "文", nil, true) {
			t.Error("the ASS fallback drew identical bitmaps for 中 and 文")
		}
	})

	t.Run("user reads multilingual on-screen messages", func(t *testing.T) {
		// Given the same black video with no subtitle track.
		// When mpv shows each language as an on-screen message.
		// Then each message has visible glyphs and distinct CJK characters have distinct shapes.
		show := func(value string) [32]byte {
			t.Helper()
			if err := core.MPV.Command("show-text", value, "30000"); err != nil {
				t.Fatal(err)
			}
			return subtitleGlyphHash(t, render(), false)
		}
		for _, script := range scripts {
			show(script.text)
		}
		if show("中") == show("文") {
			t.Error("OSD drew identical bitmaps for 中 and 文")
		}
	})

	simplified := "中文字幕渲染测试\n这是一个简体中文测试。我们正在观看电影，检查字幕是否能够正确显示。请仔细阅读这段文字，看看每个汉字的形状是否清晰。"
	traditional := "繁體中文字幕測試\n這是一個繁體中文測試。我們正在觀看電影，檢查字幕是否能夠正確顯示。請仔細閱讀這段文字，看看每個漢字的形狀是否清晰。"
	t.Run("user reads legacy subtitles with automatic encoding", func(t *testing.T) {
		// Given legacy SRT files and the default automatic codepage.
		// When the user loads each file.
		// Then mpv decodes the expected Unicode text and draws it exactly as the UTF-8 version.
		if err := core.MPV.Command("show-text", "", "0"); err != nil {
			t.Fatal(err)
		}
		for _, sample := range []struct {
			name, text string
			codec      encoding.Encoding
		}{
			{"GB18030", simplified + "电影里的雪人是☃。", simplifiedchinese.GB18030},
			{"GBK", simplified, simplifiedchinese.GBK},
			{"Big5", traditional, traditionalchinese.Big5},
			{"Shift-JIS", scripts[2].text, japanese.ShiftJIS},
			{"EUC-KR", scripts[3].text, korean.EUCKR},
			{"Windows-1251", scripts[5].text, charmap.Windows1251},
		} {
			t.Run("user reads "+sample.name, func(t *testing.T) {
				want := renderSubtitle(t, core, render, sample.text, nil, false)
				if got := renderSubtitle(t, core, render, sample.text, sample.codec, false); got != want {
					t.Error("legacy subtitle pixels differ from the UTF-8 subtitle")
				}
			})
		}
	})

	t.Run("user selects GBK for a short subtitle with an ambiguous encoding", func(t *testing.T) {
		// Given a saved GBK preference and a short, non-UTF-8 SRT file.
		if err := prefs.Set(config.KeyDefaultEncoding, "GBK"); err != nil {
			t.Fatal(err)
		}
		player, frame := startSubtitlePlayback(t, lib, prefs)
		// When the user loads the file in a new player.
		// Then the saved encoding decodes and renders the original text.
		renderSubtitle(t, player, frame, scripts[0].text, simplifiedchinese.GBK, false)
	})
}

const subtitleFrameWidth, subtitleFrameHeight = 960, 540

func startSubtitlePlayback(t *testing.T, lib *mpv.Library, prefs *config.Store) (*Core, func() []byte) {
	t.Helper()
	core := NewCore(1, CoreDeps{
		MPV: mpv.NewNativeController(lib), Config: prefs,
		PreInitOptions: map[string]string{
			"config": "no", "ao": "null", "hwdec": "no", "pause": "yes",
			"sub-auto": "no", "terminal": "yes",
			"msg-level": "all=warn,osd/libass=v,sub=v",
		},
	})
	t.Cleanup(core.Shutdown)
	started := make(chan struct{}, 1)
	t.Cleanup(core.Subscribe(func(name string, _ ...any) {
		if name == "mpv.playback-restart" {
			select {
			case started <- struct{}{}:
			default:
			}
		}
	}))
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	_, handle, err := core.MPV.NativeHandle()
	if err != nil {
		t.Fatal(err)
	}
	api := [...]byte{'s', 'w', 0}
	creation := [...]mpv.RenderParam{{Type: mpv.RenderParamAPIType, Data: unsafe.Pointer(&api[0])}, {}}
	var ctx uintptr
	if rc := lib.RenderContextCreate(&ctx, handle, &creation[0]); rc < 0 {
		t.Fatalf("create software render context: %d", rc)
	}
	t.Cleanup(func() { lib.RenderContextFree(ctx) })
	if err := core.MPV.LoadFile("av://lavfi:color=c=black:s=960x540:r=25"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("black video frame did not load")
	}
	pixels := make([]byte, subtitleFrameWidth*subtitleFrameHeight*4)
	return core, func() []byte {
		// mpv_render_param_type values for the software target in render.h.
		const swSize, swFormat, swStride, swPointer = 17, 18, 19, 20
		size := [...]int32{subtitleFrameWidth, subtitleFrameHeight}
		format := [...]byte{'r', 'g', 'b', '0', 0}
		stride := uintptr(subtitleFrameWidth * 4)
		params := [...]mpv.RenderParam{
			{Type: swSize, Data: unsafe.Pointer(&size[0])},
			{Type: swFormat, Data: unsafe.Pointer(&format[0])},
			{Type: swStride, Data: unsafe.Pointer(&stride)},
			{Type: swPointer, Data: unsafe.Pointer(&pixels[0])},
			{},
		}
		if rc := lib.RenderContextRender(ctx, &params[0]); rc < 0 {
			t.Fatalf("render software frame: %d", rc)
		}
		return pixels
	}
}

func renderSubtitle(t *testing.T, core *Core, render func() []byte, text string, codec encoding.Encoding, ass bool) [32]byte {
	t.Helper()
	hash, _ := renderSubtitleMetrics(t, core, render, text, codec, ass)
	return hash
}

func renderSubtitleBox(t *testing.T, core *Core, render func() []byte, text string, codec encoding.Encoding, ass bool) image.Rectangle {
	t.Helper()
	_, box := renderSubtitleMetrics(t, core, render, text, codec, ass)
	return box
}

func renderSubtitleMetrics(t *testing.T, core *Core, render func() []byte, text string, codec encoding.Encoding, ass bool) ([32]byte, image.Rectangle) {
	t.Helper()
	name, body := "example.srt", "1\n00:00:00,000 --> 00:00:08,000\n"+text+"\n"
	if ass {
		name, body = "example.ass", assStyle+strings.ReplaceAll(text, "\n", "\\N")+"\n"
	}
	data := []byte(body)
	if codec != nil {
		var err error
		data, err = codec.NewEncoder().Bytes(data)
		if err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := core.LoadExternalSubtitle(path); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := core.MPV.Command("sub-remove"); err != nil {
			t.Error(err)
		}
	}()
	if value, err := core.MPV.GetString("sub-text"); err != nil || value != text {
		t.Fatalf("decoded %q, want %q (%v)", value, text, err)
	}
	return subtitleGlyphMetrics(t, render(), ass)
}

const assStyle = `[Script Info]
ScriptType: v4.00+
PlayResX: 960
PlayResY: 540
[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,MissingBeePlayerFont,38,&H000000FF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,0,0,2,0,0,20,1
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:08.00,Default,,0,0,0,,`

func subtitleGlyphHash(t *testing.T, pixels []byte, red bool) [32]byte {
	t.Helper()
	hash, _ := subtitleGlyphMetrics(t, pixels, red)
	return hash
}

func subtitleGlyphMetrics(t *testing.T, pixels []byte, red bool) ([32]byte, image.Rectangle) {
	t.Helper()
	// Use a binary mask and crop away the background so subpixel antialiasing
	// and positioning cannot make repeated .notdef boxes count as different.
	mask := make([]byte, subtitleFrameWidth*subtitleFrameHeight)
	box := image.Rectangle{Min: image.Pt(subtitleFrameWidth, subtitleFrameHeight)}
	for i := range mask {
		r, g, b := pixels[4*i], pixels[4*i+1], pixels[4*i+2]
		if (red && r > 100 && g < 60 && b < 60) || (!red && r > 100 && g > 100 && b > 100) {
			mask[i] = 1
			x, y := i%subtitleFrameWidth, i/subtitleFrameWidth
			box.Min.X, box.Min.Y = min(box.Min.X, x), min(box.Min.Y, y)
			box.Max.X, box.Max.Y = max(box.Max.X, x+1), max(box.Max.Y, y+1)
		}
	}
	if box.Empty() {
		t.Fatal("no subtitle pixels in the expected color")
	}
	data := fmt.Appendf(nil, "%dx%d:", box.Dx(), box.Dy())
	for y := box.Min.Y; y < box.Max.Y; y++ {
		row := mask[y*subtitleFrameWidth:]
		data = append(data, row[box.Min.X:box.Max.X]...)
	}
	return sha256.Sum256(data), box
}
