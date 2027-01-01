package agent

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestShareCardCoverAndArtwork(t *testing.T) {
	cover := image.NewRGBA(image.Rect(0, 0, 160, 90))
	if shareFill(cover) != s.Hex("#d09468") {
		t.Fatal("transparent cover did not use fallback wash")
	}
	draw.Draw(cover, cover.Bounds(), image.White, image.Point{}, draw.Src)
	if got := shareFill(cover); got != s.RGB(97, 97, 97) {
		t.Fatalf("white cover fill %v", got)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, cover); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "frame.png")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	req := ShareCardRequest{Width: 540, Dark: true, Title: "The city", SourceByline: "Film studio", Cover: buf.Bytes(),
		MarkdownBody: "## 故事\n\n![Night](artifact://frame)", Artifacts: []ArtifactRef{{ID: "frame", Kind: "video", PosterPath: path, RunID: "previous"}}}
	card, err := RenderShareCard(req)
	if err != nil {
		t.Fatal(err)
	}
	if c := card.Image.RGBAAt(0, 0); c != (color.RGBA{97, 97, 97, 255}) {
		t.Fatalf("fill=%v", c)
	}
	// 16:9 cover keeps its 128x72 display size. A cited video prints its
	// poster below the heading even when it was generated in a prior run.
	for _, at := range []image.Point{{40, 40}, {155, 104}, {260, 300}} {
		if c := card.Image.RGBAAt(at.X, at.Y); c.R < 245 {
			t.Fatalf("missing artwork at %v: %v", at, c)
		}
	}
	if len(card.safe) != 1 || card.safe[0] <= 108 || card.safe[0] >= 140 {
		t.Fatalf("unexpected cut through header, heading or image: %v", card.safe)
	}
	req.Cover = nil
	req.Artifacts = nil
	card, err = RenderShareCard(req)
	if err != nil {
		t.Fatal(err)
	}
	if c := card.Image.RGBAAt(0, 0); c != (color.RGBA{208, 148, 104, 255}) {
		t.Fatalf("fallback=%v", c)
	}
}

func TestShareCardLongReply(t *testing.T) {
	// 300 short paragraphs exceed the 2x budget. All paragraphs, gaps and
	// the complete footer must still fit in the 1x automatic export.
	req := ShareCardRequest{Dark: true, MarkdownBody: strings.Repeat("A short paragraph.\n\n", 300)}
	card, err := RenderShareCard(req)
	if err != nil {
		t.Fatal(err)
	}
	b := card.Image.Bounds()
	if b.Dx() != ShareCardWidth || len(card.preferred) != 299 || b.Dy()-card.footerTop < 116 {
		t.Fatalf("incomplete long card: %v, gaps %d, footer %d", b, len(card.preferred), card.footerTop)
	}
	edges := card.pageBreaks(0)
	if len(edges) < 3 || edges[len(edges)-1] != card.footerTop {
		t.Fatalf("incomplete pages: %v", edges)
	}
	req.Width = 2 * ShareCardWidth
	if _, err := RenderShareCard(req); err == nil {
		t.Fatal("explicit output width must be respected")
	}
}

func TestShareCardPages(t *testing.T) {
	const paragraph = "## 城市也是主角\n\n**空间决定视角。** 导演用街口的长镜头串起几条人物线，让同一段时间有了不同的节奏。\n\n"
	card, err := RenderShareCard(ShareCardRequest{Dark: true, MarkdownBody: strings.Repeat(paragraph, 18), Width: 540})
	if err != nil {
		t.Fatal(err)
	}
	if len(card.safe) <= len(card.preferred) || len(card.preferred) != 17 {
		t.Fatalf("missing line or block breaks: %v, %v", card.safe, card.preferred)
	}
	edges := card.pageBreaks(0)
	if len(edges) < 4 {
		t.Fatalf("expected several pages %v", edges)
	}
	for i, start := range edges[:len(edges)-1] {
		end := edges[i+1]
		page := card.page(start, end)
		if page.Bounds().Dy() > 2*540 || end <= start || (end != card.footerTop && !slices.Contains(card.safe, end)) {
			t.Fatalf("unexpected page %d: %v with breaks %v", i, page.Bounds(), edges)
		}
		padding := 0
		if start > 0 {
			padding = card.padding
		}
		src := card.Image
		if !bytes.Equal(src.Pix[start*src.Stride:end*src.Stride], page.Pix[padding*page.Stride:(padding+end-start)*page.Stride]) {
			t.Fatal("lost content at page break")
		}
		footer := src.Pix[card.footerTop*src.Stride:]
		if !bytes.Equal(footer, page.Pix[len(page.Pix)-len(footer):]) {
			t.Fatal("missing repeated footer")
		}
	}
	if got := card.pageBreaks(10000); len(got) != len(card.safe)+2 {
		t.Fatalf("excessive page count did not clamp %v", got)
	}
	base := t.TempDir()
	dir, err := card.SavePages(base, "Demo", 3)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 || entries[0].Name() != "Demo-1.png" || entries[2].Name() != "Demo-3.png" {
		t.Fatalf("numbered pages: %v %v", entries, err)
	}
	other, err := card.SavePages(base, "Demo", 1)
	if err != nil || other == dir {
		t.Fatalf("did not create unique output %s %v", other, err)
	}
	raw, err := os.ReadFile(filepath.Join(other, "Demo-1.png"))
	if err != nil {
		t.Fatal(err)
	}
	full, err := card.PNG()
	if err != nil || !bytes.Equal(raw, full) {
		t.Fatal("single page changed the image")
	}
}
