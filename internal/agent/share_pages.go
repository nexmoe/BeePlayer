// Page sizing and numbered-folder export adapted from VidBee (MIT). See LICENSE-VidBee.
package agent

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// pageBreaks returns the content range of each page, excluding the footer.
// Explicit counts use the nearest safe break while reserving enough for the
// remaining pages. Automatic mode prefers whole blocks and a 1:2 aspect ratio.
func (c *ShareCard) pageBreaks(count int) []int {
	height := c.footerTop
	edges := []int{0}
	nearest := func(gaps []int, lo, hi int, target float64) int {
		start := sort.SearchInts(gaps, lo)
		end := sort.SearchInts(gaps, hi+1)
		if start >= end {
			return 0
		}
		best := gaps[start]
		for _, y := range gaps[start+1 : end] {
			if math.Abs(float64(y)-target) < math.Abs(float64(best)-target) {
				best = y
			}
		}
		return best
	}
	if count > 0 {
		count = min(count, len(c.safe)+1)
		for left := count; left > 1; left-- {
			offset := edges[len(edges)-1]
			target := float64(offset) + float64(height-offset)/float64(left)
			edges = append(edges, nearest(c.safe, offset+1, c.safe[len(c.safe)-left+1], target))
		}
		return append(edges, height)
	}
	maxPage := 2*c.Image.Bounds().Dx() - (c.Image.Bounds().Dy() - height)
	limit := max(1, maxPage-2*c.padding)
	for start := 0; ; {
		remaining := height - start
		if remaining <= maxPage && (start == 0 || remaining+c.padding <= maxPage) {
			break
		}
		target := float64(start) + float64(remaining)/math.Ceil(float64(remaining)/float64(limit))
		lo := start + limit*45/100
		hi := min(start+limit, height-c.padding)
		end := nearest(c.preferred, max(lo, int(target)-limit/5), min(hi, int(target)+limit/5), target)
		if end == 0 {
			end = nearest(c.preferred, lo, hi, target)
		}
		if end == 0 {
			end = nearest(c.safe, lo, hi, target)
		}
		if end == 0 {
			end = nearest(c.safe, start+1, hi, target)
		}
		if end == 0 {
			// An oversized figure or table row must stay intact.
			i := sort.SearchInts(c.safe, start+1)
			if i == len(c.safe) {
				break
			}
			end = c.safe[i]
		}
		edges = append(edges, end)
		start = end
	}
	return append(edges, height)
}

func (c *ShareCard) page(start, end int) *image.RGBA {
	if start == 0 && end == c.footerTop {
		return c.Image
	}
	top, bottom := c.padding, c.padding
	if start == 0 {
		top = 0
	}
	if end == c.footerTop {
		bottom = 0
	}
	b := c.Image.Bounds()
	footer := top + end - start + bottom
	page := image.NewRGBA(image.Rect(0, 0, b.Dx(), footer+b.Dy()-c.footerTop))
	draw.Draw(page, page.Bounds(), image.NewUniform(c.Image.RGBAAt(0, 0)), image.Point{}, draw.Src)
	draw.Draw(page, image.Rect(0, top, b.Dx(), top+end-start), c.Image, image.Pt(0, start), draw.Src)
	draw.Draw(page, image.Rect(0, footer, b.Dx(), page.Bounds().Dy()), c.Image, image.Pt(0, c.footerTop), draw.Src)
	return page
}

// SavePages writes one page at a time into a fresh folder. Never overwrite
// another export and only remove our own partial folder on failure.
func (c *ShareCard) SavePages(directory, stem string, count int) (string, error) {
	if count < 0 || directory == "" {
		return "", errors.New("invalid share image destination or count")
	}
	stem = filepath.Base(strings.TrimSpace(stem))
	if stem == "." || stem == ".." || stem == string(filepath.Separator) {
		stem = "BeePlayer"
	}
	folder, err := os.MkdirTemp(directory, stem+"-")
	if err != nil {
		return "", err
	}
	edges := c.pageBreaks(count)
	digits := len(strconv.Itoa(len(edges) - 1))
	for i, start := range edges[:len(edges)-1] {
		path := filepath.Join(folder, fmt.Sprintf("%s-%0*d.png", stem, digits, i+1))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			err = png.Encode(f, c.page(start, edges[i+1]))
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
		if err != nil {
			_ = os.RemoveAll(folder)
			return "", err
		}
	}
	return folder, nil
}
