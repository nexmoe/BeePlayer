package components

import (
	"image"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	thumbnailPeekRadius      = float32(11)
	thumbnailPeekBorderW     = float32(1.75)
	thumbnailPeekStackGap    = float32(8)
	thumbnailPeekPillRadius  = float32(999)
	thumbnailPeekPillHeight  = float32(28)
	thumbnailPeekChapterMaxW = float32(210)
	thumbnailPeekEdgeMargin  = float32(12)
	thumbnailPeekDefaultW    = float32(280)
	thumbnailPeekMaxW        = float32(360)
	thumbnailPeekMinH        = float32(48)
	thumbnailPeekMaxH        = float32(210)
)

var (
	thumbnailPeekBorderColor = s.RGBA(255, 255, 255, 0.92)
	thumbnailPeekMatteBg     = s.RGBA(18, 18, 22, 0.90)
	thumbnailPeekPillBg      = s.RGBA(18, 18, 20, 0.72)
	thumbnailPeekPillTint    = s.RGBA(18, 18, 20, 0.58)
	thumbnailPeekPillBorder  = s.RGBA(255, 255, 255, 0.10)

	thumbnailPeekAnim = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 110 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
			Pose:         true,
		}),
		s.Enter(s.Opacity(0), s.Y(6), s.Scale(0.95)),
		s.Exit(s.Opacity(0), s.Y(4), s.Scale(0.97)),
	)
)

// ThumbnailPeekState holds the live hover preview state for PlaySlider.
type ThumbnailPeekState struct {
	Visible       bool
	TimeSec       float64
	AnchorX       float32 // Window-relative X of the hovered position
	AnchorY       float32 // Window-relative Y above which the floating stack appears
	Thumbnail     *model.Thumbnail
	ChapterTitle  string
	SegmentLabel  string
	SegmentColor  string
	MarkerTooltip string
}

// ThumbnailPeekProps configures ThumbnailPeekView.
type ThumbnailPeekProps struct {
	State            func() ThumbnailPeekState
	ContainerWidth   func() float32
	ThumbWidth       func() float32 // configured thumbnail width (floored at 280px for crisp desktop preview)
	ShowThumbnail    func() bool
	ShowChapterTitle func() bool
	ShowTimestamp    func() bool
	ShowHoverTime    func() bool
	ShowMilliseconds func() bool
	UseLiquidGlass   func() bool
	Palette          func() theme.Palette
}

// ThumbnailPeekSize computes the display (width, height) of the floating thumbnail frame.
// It uses a generous minimum display width of 280px (respecting larger configured widths
// up to 360px), clamps width cleanly to containerWidth - 24 on narrow/portrait stages,
// and caps height at 210px while preserving the thumbnail's aspect ratio.
func ThumbnailPeekSize(configuredW, containerW float32, thumb *model.Thumbnail) (float32, float32) {
	targetW := configuredW
	if targetW < thumbnailPeekDefaultW {
		targetW = thumbnailPeekDefaultW
	}
	if targetW > thumbnailPeekMaxW {
		targetW = thumbnailPeekMaxW
	}
	maxStageW := float32(0)
	if containerW > 2*thumbnailPeekEdgeMargin {
		maxStageW = containerW - 2*thumbnailPeekEdgeMargin
		if targetW > maxStageW {
			targetW = maxStageW
		}
	}

	aspect := float32(9) / float32(16)
	if hasValidThumbnail(thumb) {
		aspect = float32(thumb.Height) / float32(thumb.Width)
	}
	w := targetW
	h := w * aspect
	if h > thumbnailPeekMaxH {
		h = thumbnailPeekMaxH
		if aspect > 0 {
			w = h / aspect
		}
	}
	if h < thumbnailPeekMinH {
		h = thumbnailPeekMinH
	}
	if maxStageW > 0 && w > maxStageW {
		w = maxStageW
		h = max(thumbnailPeekMinH, min(thumbnailPeekMaxH, w*aspect))
	}
	return w, h
}

// TimePreviewProps configures the standalone TimePreviewView floating pill.
type TimePreviewProps struct {
	TimeSec          func() float64
	ShowMilliseconds func() bool
	ChapterTitle     func() string
	UseLiquidGlass   func() bool
	Palette          func() theme.Palette
}

// ClampPeekX clamps a floating preview of cardWidth centered on anchorX so it stays
// within [margin, containerWidth - cardWidth - margin].
func ClampPeekX(anchorX, cardWidth, containerWidth, margin float32) float32 {
	if containerWidth <= 0 {
		return max(margin, anchorX-cardWidth/2)
	}
	if cardWidth+2*margin >= containerWidth {
		return max(0, (containerWidth-cardWidth)/2)
	}
	x := anchorX - cardWidth/2
	minX := margin
	maxX := containerWidth - cardWidth - margin
	if x < minX {
		return minX
	}
	if x > maxX {
		return maxX
	}
	return x
}

// ThumbnailToBitmap converts a decoded *model.Thumbnail RGBA buffer into a *ui.Bitmap.
// Returns nil if thumb is nil or dimensions/buffer are invalid.
func ThumbnailToBitmap(thumb *model.Thumbnail) *ui.Bitmap {
	if thumb == nil || thumb.Width <= 0 || thumb.Height <= 0 {
		return nil
	}
	expected := thumb.Width * thumb.Height * 4
	if len(thumb.RGBA) < expected {
		return nil
	}
	pix := make([]byte, expected)
	copy(pix, thumb.RGBA[:expected])
	img := &image.RGBA{
		Pix:    pix,
		Stride: thumb.Width * 4,
		Rect:   image.Rect(0, 0, thumb.Width, thumb.Height),
	}
	return ui.NewBitmap(img)
}

func hasValidThumbnail(thumb *model.Thumbnail) bool {
	return thumb != nil && thumb.Width > 0 && thumb.Height > 0 && len(thumb.RGBA) >= thumb.Width*thumb.Height*4
}

func estimatePreviewPillWidth(timeText, chapterTitle string) float32 {
	w := float32(len(timeText))*7.6 + 28 // 14px horizontal padding on each side
	ch := strings.TrimSpace(chapterTitle)
	if ch != "" {
		var chW float32
		for _, r := range ch {
			if r > 0x7F {
				chW += 12.5
			} else {
				chW += 7.2
			}
		}
		w += 9 + min(thumbnailPeekChapterMaxW, chW)
	}
	return max(56, w)
}

// TimePreviewView renders the detached floating dark frosted stadium pill showing the
// hovered timestamp and optional single-line chapter title on one horizontal row.
func TimePreviewView(props TimePreviewProps) ui.Element {
	getChapter := func() string {
		if props.ChapterTitle != nil {
			return strings.TrimSpace(props.ChapterTitle())
		}
		return ""
	}

	pill := ui.Row().
		Label("Time Preview Pill").
		IgnoreInput(true).
		Style(s.Of(
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(9),
			s.Padding(5, 13),
			s.Radius(thumbnailPeekPillRadius),
			s.BorderWidth(1),
			s.BorderColor(thumbnailPeekPillBorder),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.42)}),
		)).
		MaterialFunc(func() ui.Material {
			return theme.SurfaceMaterial(resolveLiquidGlass(props.UseLiquidGlass), false, thumbnailPeekPillTint)
		})

	pill.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		radius := r.H / 2
		p.Fill(r, thumbnailPeekPillBg, radius)
	})

	return pill.Children(func() {
		if props.TimeSec != nil {
			ui.Text(func() string {
				sec := props.TimeSec()
				text := model.FormatVideoTime(sec, false)
				if props.ShowMilliseconds != nil && props.ShowMilliseconds() {
					// Preserve the padded minute field used in hover previews.
					formatted := FormatPlaybackTime(sec, false, true)
					if len(formatted) == len("0:00.000") {
						return "0" + formatted
					}
					return formatted
				}
				return text
			}).Style(s.Of(
				s.FontSize(12.5),
				s.FontWeight(s.Semibold),
				s.FontFeatures("tnum"),
				s.TextColor(s.RGB(255, 255, 255)),
				s.NoWrap(true),
				s.NoShrink(true),
			))
		}

		ui.Show(func() bool { return getChapter() != "" }, func() {
			ui.Text(getChapter).Style(s.Of(
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.TextColor(s.RGBA(255, 255, 255, 0.92)),
				s.MaxWidth(thumbnailPeekChapterMaxW),
				s.SingleLine(true),
			))
		})
	})
}

// ThumbnailPeekView renders BeePlayer's borderless floating timeline hover preview:
// a framed image with the chapter above it and the time below it.
// With previews disabled, the time can appear on its own.
func ThumbnailPeekView(props ThumbnailPeekProps) {
	getState := func() ThumbnailPeekState {
		if props.State != nil {
			return props.State()
		}
		return ThumbnailPeekState{}
	}
	getConfiguredThumbW := func() float32 {
		if props.ThumbWidth != nil {
			return props.ThumbWidth()
		}
		return thumbnailPeekDefaultW
	}
	getContainerW := func() float32 {
		if props.ContainerWidth != nil {
			return props.ContainerWidth()
		}
		return 0
	}
	showThumbFrame := func() bool {
		if props.ShowThumbnail != nil && !props.ShowThumbnail() {
			return false
		}
		return true
	}
	hasThumbImage := func() bool {
		return showThumbFrame() && hasValidThumbnail(getState().Thumbnail)
	}
	showChapter := func() bool {
		return showThumbFrame() && (props.ShowChapterTitle == nil || props.ShowChapterTitle()) &&
			strings.TrimSpace(getState().ChapterTitle) != ""
	}
	segmentHintText := func(st ThumbnailPeekState) string {
		seg := strings.TrimSpace(st.SegmentLabel)
		mk := strings.TrimSpace(st.MarkerTooltip)
		if seg != "" && mk != "" && seg != mk {
			return seg + " · " + mk
		}
		if seg != "" {
			return seg
		}
		return mk
	}
	showSegmentHint := func() bool {
		return segmentHintText(getState()) != ""
	}
	showTimestamp := func() bool {
		if showThumbFrame() {
			return props.ShowTimestamp == nil || props.ShowTimestamp()
		}
		return props.ShowHoverTime == nil || props.ShowHoverTime()
	}
	labelHeight := func() float32 {
		var height float32
		if showChapter() {
			height += thumbnailPeekPillHeight + thumbnailPeekStackGap
		}
		if showSegmentHint() {
			height += thumbnailPeekPillHeight + thumbnailPeekStackGap
		}
		if showTimestamp() {
			height += thumbnailPeekPillHeight + thumbnailPeekStackGap
		}
		return height
	}
	computeThumbSize := func(st ThumbnailPeekState) (float32, float32) {
		w, h := ThumbnailPeekSize(getConfiguredThumbW(), getContainerW(), st.Thumbnail)
		// Prevent clipping off the top of very short windows while preserving aspect ratio.
		if st.AnchorY > 0 {
			availH := st.AnchorY - labelHeight() - 18
			if availH >= thumbnailPeekMinH && h > availH {
				scale := availH / h
				h = availH
				w *= scale
			}
		}
		return w, h
	}

	var cachedThumb *model.Thumbnail
	var cachedBmp *ui.Bitmap
	thumbSource := func() ui.ImageSource {
		st := getState()
		if st.Thumbnail == nil {
			return nil
		}
		if st.Thumbnail != cachedThumb {
			cachedThumb = st.Thumbnail
			cachedBmp = ThumbnailToBitmap(st.Thumbnail)
		}
		if cachedBmp == nil {
			return nil
		}
		return cachedBmp
	}

	ui.Show(func() bool { return getState().Visible && (showThumbFrame() || showTimestamp()) }, func() {
		ui.Column().
			Label("Thumbnail Peek Stack").
			IgnoreInput(true).
			Style(thumbnailPeekAnim).
			Style(s.Dynamic(func() s.Attr {
				st := getState()
				var stackW, stackH float32
				if showThumbFrame() {
					stackW, stackH = computeThumbSize(st)
					stackH += labelHeight()
				}
				if showChapter() {
					stackW = max(stackW, estimatePreviewPillWidth("", st.ChapterTitle))
				}
				if hint := segmentHintText(st); hint != "" {
					stackW = max(stackW, estimatePreviewPillWidth("", hint)+14)
				}
				if showTimestamp() {
					timeStr := FormatPlaybackTime(st.TimeSec, false, props.ShowMilliseconds != nil && props.ShowMilliseconds())
					stackW = max(stackW, estimatePreviewPillWidth(timeStr, ""))
					if !showThumbFrame() {
						stackH = thumbnailPeekPillHeight
					}
				}
				containerW := getContainerW()
				var maxStackW float32
				if containerW > 2*thumbnailPeekEdgeMargin {
					maxStackW = containerW - 2*thumbnailPeekEdgeMargin
					if stackW > maxStackW {
						stackW = maxStackW
					}
				}
				left := ClampPeekX(st.AnchorX, stackW, containerW, thumbnailPeekEdgeMargin)
				top := max(8, st.AnchorY-stackH-10)
				attrs := []s.Attr{
					s.Position(s.Absolute),
					s.Left(left),
					s.Top(top),
					s.MinWidth(stackW),
					s.Align(s.Center),
					s.Gap(thumbnailPeekStackGap),
				}
				if maxStackW > 0 {
					attrs = append(attrs, s.MaxWidth(maxStackW))
				}
				return s.Of(attrs...)
			})).
			Children(func() {
				ui.Show(showChapter, func() {
					TimePreviewView(TimePreviewProps{
						ChapterTitle:   func() string { return getState().ChapterTitle },
						UseLiquidGlass: props.UseLiquidGlass,
						Palette:        props.Palette,
					}).Label("Chapter Preview Pill")
				})

				// 1. Crisp white-bordered full-bleed thumbnail frame (no outer card wrapper)
				ui.Show(showThumbFrame, func() {
					ui.Box().
						Label("Thumbnail Preview Frame").
						Style(s.Dynamic(func() s.Attr {
							thumbW, thumbH := computeThumbSize(getState())
							return s.Of(
								s.Width(thumbW),
								s.Height(thumbH),
								s.Radius(thumbnailPeekRadius),
								s.Overflow(s.Clip),
								s.Background(thumbnailPeekMatteBg),
								s.Shadow(s.BoxShadow{Y: 6, Blur: 22, Color: s.RGBA(0, 0, 0, 0.52)}),
							)
						})).
						Children(func() {
							ui.Show(hasThumbImage, func() {
								ui.Image(thumbSource).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
							})

							// Subtle dark matte placeholder while thumbnail frame is decoding
							ui.Show(func() bool { return !hasThumbImage() }, func() {
								ui.Box().
									Label("Thumbnail Placeholder").
									Style(s.Of(
										s.Width(s.Fill),
										s.Height(s.Fill),
										s.Align(s.Center),
										s.Justify(s.Center),
									)).
									Children(func() {
										ui.Icon(theme.Icon("video")).Style(s.Of(
											s.Width(22),
											s.Height(22),
											s.TextColor(s.RGBA(255, 255, 255, 0.30)),
										))
									})
							})

							// Crisp white border drawn cleanly over the clipped full-bleed thumbnail edge
							ui.Box().
								PassThrough(true).
								Style(s.Of(
									s.Position(s.Absolute),
									s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
								)).
								Draw(func(p *ui.Painter, r ui.Rect) {
									if r.W <= 0 || r.H <= 0 {
										return
									}
									p.Border(r, thumbnailPeekBorderColor, thumbnailPeekBorderW, thumbnailPeekRadius)
								})
						})
				})

				ui.Show(showSegmentHint, func() {
					segPill := ui.Row().
						Label("Timeline Segment Preview Pill").
						IgnoreInput(true).
						Style(s.Of(
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(7),
							s.Padding(4, 11),
							s.Radius(thumbnailPeekPillRadius),
							s.BorderWidth(1),
							s.BorderColor(thumbnailPeekPillBorder),
							s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.42)}),
						)).
						MaterialFunc(func() ui.Material {
							return theme.SurfaceMaterial(resolveLiquidGlass(props.UseLiquidGlass), false, thumbnailPeekPillTint)
						})
					segPill.Draw(func(p *ui.Painter, r ui.Rect) {
						if r.W <= 0 || r.H <= 0 {
							return
						}
						p.Fill(r, thumbnailPeekPillBg, r.H/2)
					})
					segPill.Children(func() {
						ui.Box().Style(
							s.Width(7),
							s.Height(7),
							s.Radius(3.5),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								col := theme.BrandBlue
								if raw := strings.TrimSpace(getState().SegmentColor); raw != "" {
									if parsed, err := s.ParseHex(raw); err == nil {
										col = parsed
									}
								}
								return s.Background(col)
							}),
						)
						ui.Text(func() string { return segmentHintText(getState()) }).Style(s.Of(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
							s.MaxWidth(thumbnailPeekChapterMaxW),
							s.SingleLine(true),
						))
					})
				})

				ui.Show(showTimestamp, func() {
					TimePreviewView(TimePreviewProps{
						TimeSec:          func() float64 { return getState().TimeSec },
						ShowMilliseconds: props.ShowMilliseconds,
						UseLiquidGlass:   props.UseLiquidGlass,
						Palette:          props.Palette,
					})
				})
			})
	})
}
