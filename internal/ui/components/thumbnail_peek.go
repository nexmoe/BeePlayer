package components

import (
	"image"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var thumbnailPeekAnim = s.Of(
	ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
	}),
	s.Enter(s.Opacity(0), s.Y(6), s.Scale(0.96)),
	s.Exit(s.Opacity(0), s.Y(4), s.Scale(0.97)),
)

// ThumbnailPeekState holds the live hover preview state for PlaySlider.
type ThumbnailPeekState struct {
	Visible      bool
	TimeSec      float64
	AnchorX      float32 // Window-relative X of the hovered position
	AnchorY      float32 // Window-relative Y above which the card should float
	Thumbnail    *model.Thumbnail
	ChapterTitle string
}

// ThumbnailPeekProps configures ThumbnailPeekView.
type ThumbnailPeekProps struct {
	State          func() ThumbnailPeekState
	ContainerWidth func() float32
	ThumbWidth     func() float32 // configured thumbnail width (default 120)
	ShowThumbnail  func() bool
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
}

// TimePreviewProps configures the standalone TimePreviewView pill.
type TimePreviewProps struct {
	TimeSec        func() float64
	ChapterTitle   func() string
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
}

// ClampPeekX clamps a floating card of cardWidth centered on anchorX so it stays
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

// TimePreviewView renders the floating Liquid Glass timestamp + chapter capsule pill
// centered underneath the hovered video thumbnail (matching IINA 1.5+).
func TimePreviewView(props TimePreviewProps) ui.Element {
	pill := ui.Column().
		IgnoreInput(true).
		Style(s.Dynamic(func() s.Attr {
			pal := resolvePalette(props.Palette)
			dark := isDarkPalette(pal)
			rim := s.RGBA(255, 255, 255, 0.16)
			if !dark {
				rim = s.RGBA(0, 0, 0, 0.12)
			}
			return s.Of(
				s.Align(s.Center),
				s.Padding(2, 8),
				s.Radius(10),
				s.BorderWidth(1),
				s.BorderColor(rim),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, 0.32)}),
			)
		})).
		MaterialFunc(func() ui.Material {
			pal := resolvePalette(props.Palette)
			dark := isDarkPalette(pal)
			if resolveLiquidGlass(props.UseLiquidGlass) {
				tint := s.RGBA(24, 24, 28, 0.46)
				if !dark {
					tint = s.RGBA(245, 245, 248, 0.58)
				}
				return glass.Glass{
					Style:   glass.Regular,
					Tint:    tint,
					Clarity: 0.15,
				}
			}
			return glass.Blur{Radius: 16}
		})

	pill.Draw(func(p *ui.Painter, r ui.Rect) {
		if ui.Untrack(func() bool { return resolveLiquidGlass(props.UseLiquidGlass) }) {
			return
		}
		pal := ui.Untrack(func() theme.Palette { return resolvePalette(props.Palette) })
		bg := s.RGBA(24, 24, 28, 0.72)
		if !isDarkPalette(pal) {
			bg = s.RGBA(245, 245, 248, 0.80)
		}
		p.Fill(r, bg, 10)
	})

	return pill.Children(func() {
		ui.Text(func() string {
			if props.TimeSec != nil {
				return model.FormatVideoTime(props.TimeSec(), false)
			}
			return "00:00"
		}).Style(s.Dynamic(func() s.Attr {
			pal := resolvePalette(props.Palette)
			fg := s.RGBA(255, 255, 255, 0.96)
			if !isDarkPalette(pal) {
				fg = pal.TextPrimary
			}
			return s.Of(
				s.FontSize(11),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.TextColor(fg),
				s.NoWrap(true),
			)
		}))

		ui.Show(func() bool {
			return props.ChapterTitle != nil && props.ChapterTitle() != ""
		}, func() {
			ui.Text(func() string {
				if props.ChapterTitle != nil {
					return props.ChapterTitle()
				}
				return ""
			}).Style(s.Dynamic(func() s.Attr {
				pal := resolvePalette(props.Palette)
				return s.Of(
					s.FontSize(10),
					s.TextColor(pal.TextSecondary),
					s.MaxWidth(200),
					s.SingleLine(true),
				)
			}))
		})
	})
}

// ThumbnailPeekView renders IINA's floating thumbnail + timestamp + chapter preview
// clamped inside the window bounds above the hovered PlaySlider point.
func ThumbnailPeekView(props ThumbnailPeekProps) {
	getState := func() ThumbnailPeekState {
		if props.State != nil {
			return props.State()
		}
		return ThumbnailPeekState{}
	}
	getThumbW := func() float32 {
		if props.ThumbWidth != nil {
			if w := props.ThumbWidth(); w >= 60 {
				return min(360, w)
			}
		}
		return 140
	}
	showThumb := func() bool {
		if props.ShowThumbnail != nil && !props.ShowThumbnail() {
			return false
		}
		st := getState()
		return st.Thumbnail != nil && st.Thumbnail.Width > 0 && st.Thumbnail.Height > 0 && len(st.Thumbnail.RGBA) >= st.Thumbnail.Width*st.Thumbnail.Height*4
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

	ui.Show(func() bool { return getState().Visible }, func() {
		ui.Column().
			IgnoreInput(true).
			Style(thumbnailPeekAnim).
			Style(s.Dynamic(func() s.Attr {
				st := getState()
				hasThumb := showThumb()
				thumbW := getThumbW()
				pillH := float32(22)
				if st.ChapterTitle != "" {
					pillH = 36
				}
				cardW := thumbW + 4
				cardH := pillH
				if hasThumb && st.Thumbnail != nil && st.Thumbnail.Width > 0 {
					aspect := float32(st.Thumbnail.Height) / float32(st.Thumbnail.Width)
					thumbH := max(40, min(220, thumbW*aspect))
					cardH = thumbH + 6 + pillH
				} else {
					cardW = 72
					if st.ChapterTitle != "" {
						cardW = 160
					}
				}
				containerW := float32(0)
				if props.ContainerWidth != nil {
					containerW = props.ContainerWidth()
				}
				left := ClampPeekX(st.AnchorX, cardW, containerW, 10)
				top := max(8, st.AnchorY-cardH-8)
				return s.Of(
					s.Position(s.Absolute),
					s.Left(left),
					s.Top(top),
					s.Align(s.Center),
					s.Gap(6),
				)
			})).
			Children(func() {
				ui.Show(showThumb, func() {
					ui.Box().
						Style(s.Dynamic(func() s.Attr {
							st := getState()
							thumbW := getThumbW()
							thumbH := thumbW * 9 / 16
							if st.Thumbnail != nil && st.Thumbnail.Width > 0 && st.Thumbnail.Height > 0 {
								thumbH = max(40, min(220, thumbW*float32(st.Thumbnail.Height)/float32(st.Thumbnail.Width)))
							}
							return s.Of(
								s.Width(thumbW),
								s.Height(thumbH),
								s.Radius(6),
								s.Overflow(s.Clip),
								s.Background(s.RGB(0, 0, 0)),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.45)}),
							)
						})).
						Children(func() {
							ui.Image(thumbSource).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
						})
				})

				TimePreviewView(TimePreviewProps{
					TimeSec:        func() float64 { return getState().TimeSec },
					ChapterTitle:   func() string { return getState().ChapterTitle },
					UseLiquidGlass: props.UseLiquidGlass,
					Palette:        props.Palette,
				})
			})
	})
}
