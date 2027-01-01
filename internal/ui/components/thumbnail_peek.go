package components

import (
	"image"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	thumbnailPeekRadius      = float32(11)
	thumbnailPeekBorderW     = float32(1)
	thumbnailPeekStackGap    = float32(8)
	thumbnailPeekPillRadius  = float32(999)
	thumbnailPeekPillHeight  = float32(28)
	thumbnailPeekChapterMaxW = float32(210)
	thumbnailPeekEdgeMargin  = float32(12)
	thumbnailPeekDefaultW    = float32(280)
	thumbnailPeekMaxW        = float32(360)
	thumbnailPeekMaxH        = float32(210)
)

var (
	thumbnailPeekBorderColor = s.RGBA(255, 255, 255, 0.16)
	thumbnailPeekMatteBg     = s.RGBA(18, 18, 22, 0.90)
	thumbnailPeekPillBg      = s.RGBA(18, 18, 20, 0.78)
	thumbnailPeekPillTint    = s.RGBA(18, 18, 20, 0.62)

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

type ThumbnailPreviewStatus uint8

const (
	ThumbnailPreviewUnavailable ThumbnailPreviewStatus = iota
	ThumbnailPreviewLoading
	ThumbnailPreviewReady
	ThumbnailPreviewFailed
	ThumbnailPreviewHidden
)

// ThumbnailPeekState holds the live hover preview state for PlaySlider.
type ThumbnailPeekState struct {
	Visible       bool
	TimeSec       float64
	AnchorX       float32 // Window-relative X of the hovered position
	AnchorY       float32 // Window-relative Y above which the floating stack appears
	Thumbnail     *model.Thumbnail
	Status        ThumbnailPreviewStatus
	VideoWidth    int
	VideoHeight   int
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

// ThumbnailPeekSize fits the video's display aspect ratio within the card and stage limits.
func ThumbnailPeekSize(configuredW, containerW float32, videoW, videoH int) (float32, float32) {
	width := min(thumbnailPeekMaxW, max(thumbnailPeekDefaultW, configuredW))
	if containerW > 0 {
		width = min(width, max(1, containerW-2*thumbnailPeekEdgeMargin))
	}
	aspect := float32(9) / float32(16)
	if videoW > 0 && videoH > 0 {
		aspect = float32(videoH) / float32(videoW)
	}
	width = min(width, thumbnailPeekMaxH/aspect)
	return width, width * aspect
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
		))
	pillShadow := s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.42)}
	ApplyCinemaGlassSurface(pill, CinemaSurfaceOptions{
		Kind:           CinemaSurfaceHUD,
		Radius:         thumbnailPeekPillRadius,
		UseLiquidGlass: props.UseLiquidGlass,
		Tint:           thumbnailPeekPillTint,
		FallbackBg:     thumbnailPeekPillBg,
		Shadow:         &pillShadow,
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
		return getState().Status != ThumbnailPreviewHidden && (props.ShowThumbnail == nil || props.ShowThumbnail())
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
		videoW, videoH := st.VideoWidth, st.VideoHeight
		if (videoW <= 0 || videoH <= 0) && hasValidThumbnail(st.Thumbnail) {
			videoW, videoH = st.Thumbnail.Width, st.Thumbnail.Height
		}
		w, h := ThumbnailPeekSize(getConfiguredThumbW(), getContainerW(), videoW, videoH)
		// Prevent clipping off the top of very short windows while preserving aspect ratio.
		if st.AnchorY > 0 {
			availH := max(1, st.AnchorY-labelHeight()-18)
			if h > availH {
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
				var stackW float32
				stackH := labelHeight()
				if showThumbFrame() {
					frameW, frameH := computeThumbSize(st)
					stackW, stackH = frameW, stackH+frameH
				} else {
					stackH = max(0, stackH-thumbnailPeekStackGap)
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
				}
				containerW := getContainerW()
				var maxStackW float32
				if containerW > 0 {
					maxStackW = max(1, containerW-2*thumbnailPeekEdgeMargin)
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
								s.NoShrink(true),
								s.Background(thumbnailPeekMatteBg),
								s.Shadow(s.BoxShadow{Y: 6, Blur: 22, Color: s.RGBA(0, 0, 0, 0.52)}),
							)
						})).
						Children(func() {
							ui.Show(hasThumbImage, func() {
								ui.Image(thumbSource).Fit(ui.Contain).Style(s.Position(s.Absolute), s.Insets(0))
							})

							ui.Show(func() bool { return !hasThumbImage() }, func() {
								ui.Column().
									Label("Thumbnail Placeholder").
									Style(s.Of(
										s.Width(s.Fill),
										s.Height(s.Fill),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Gap(7),
										s.Padding(4, 6),
									)).
									Children(func() {
										ui.Show(func() bool {
											_, height := computeThumbSize(getState())
											return height >= 54 && getState().Status == ThumbnailPreviewLoading
										}, func() {
											ui.Spinner().Style(s.Width(16), s.Height(16))
										})
										ui.Text(func() string {
											switch getState().Status {
											case ThumbnailPreviewLoading:
												return i18n.T("osc.preview.loading")
											case ThumbnailPreviewFailed:
												return i18n.T("osc.preview.failed")
											default:
												return i18n.T("osc.preview.unavailable")
											}
										}).Style(s.FontSize(12), s.FontWeight(s.Medium),
											s.Width(s.Fill), s.TextAlign(s.Center), s.MaxLines(2), s.TextColor(s.RGBA(255, 255, 255, 0.84)))
									})
							})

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
						))
					segShadow := s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.42)}
					ApplyCinemaGlassSurface(segPill, CinemaSurfaceOptions{
						Kind:           CinemaSurfaceHUD,
						Radius:         thumbnailPeekPillRadius,
						UseLiquidGlass: props.UseLiquidGlass,
						Tint:           thumbnailPeekPillTint,
						FallbackBg:     thumbnailPeekPillBg,
						Shadow:         &segShadow,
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
