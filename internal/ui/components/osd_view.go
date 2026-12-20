package components

import (
	"fmt"
	"image"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// OSDPosition controls which corner of the player window displays OSDView.
type OSDPosition uint8

const (
	OSDTopLeft OSDPosition = iota
	OSDTopRight
	OSDBottomLeft
	OSDBottomRight
)

// OSDProps configures the IINA-faithful OSDView overlay.
type OSDProps struct {
	Message        func() model.OSDMessage
	Visible        func() bool
	Position       func() OSDPosition
	TextSize       func() float32
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	TopInset       func() float32
	OnRevealFile   func(path string)
	OnDeleteFile   func(path string)
	OnDismiss      func()
}

// ScreenshotOSDProps configures the ScreenshotOSDView accessory card.
type ScreenshotOSDProps struct {
	Path         string
	RGBA         []byte
	Width        int
	Height       int
	Palette      func() theme.Palette
	OnRevealFile func(path string)
	OnDeleteFile func(path string)
	OnDismiss    func()
}

var osdCardAnim = s.Of(
	ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.08}},
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
	}),
	s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(-4)),
	s.Exit(s.Opacity(0), s.Scale(0.96)),
)

// OSDIconName maps an OSDType to a named theme icon.
func OSDIconName(t model.OSDType) string {
	switch t {
	case model.OSDPause:
		return "pause"
	case model.OSDResume:
		return "play"
	case model.OSDVolume, model.OSDUnmute:
		return "volume"
	case model.OSDMute:
		return "volume-mute"
	case model.OSDSpeed:
		return "forward"
	case model.OSDCrop:
		return "crop"
	case model.OSDScreenshot:
		return "screenshot"
	case model.OSDABLoop, model.OSDFileLoop, model.OSDPlaylistLoop:
		return "loop"
	case model.OSDChapter:
		return "chapters"
	case model.OSDSubDelay, model.OSDSubScale, model.OSDSubPos, model.OSDSubVisible,
		model.OSDFindOnlineSub, model.OSDDownloadedSub, model.OSDNoSubFound:
		return "subtitles"
	case model.OSDAudioDelay:
		return "audio"
	case model.OSDAspect, model.OSDRotate, model.OSDDeinterlace, model.OSDHwdec,
		model.OSDContrast, model.OSDBrightness, model.OSDGamma, model.OSDHue, model.OSDSaturation:
		return "video"
	case model.OSDAddToPlaylist, model.OSDClearPlaylist:
		return "playlist"
	case model.OSDNetworkError:
		return "network"
	default:
		return "info"
	}
}

// OSDDisplayTitle returns a concise, human-readable title matching IINA's OSD messages.
func OSDDisplayTitle(msg model.OSDMessage) string {
	if msg.Text != "" {
		switch msg.Type {
		case model.OSDVolume:
			return fmt.Sprintf("Volume: %s%%", msg.Text)
		case model.OSDSpeed:
			return fmt.Sprintf("Speed: %sx", msg.Text)
		case model.OSDAspect:
			return fmt.Sprintf("Aspect Ratio: %s", msg.Text)
		case model.OSDCrop:
			return fmt.Sprintf("Crop: %s", msg.Text)
		case model.OSDRotate:
			return fmt.Sprintf("Rotate: %s°", msg.Text)
		case model.OSDAudioDelay:
			return fmt.Sprintf("Audio Delay: %ss", msg.Text)
		case model.OSDSubDelay:
			return fmt.Sprintf("Subtitle Delay: %ss", msg.Text)
		case model.OSDSubScale:
			return fmt.Sprintf("Subtitle Scale: %sx", msg.Text)
		case model.OSDSubPos:
			return fmt.Sprintf("Subtitle Position: %s", msg.Text)
		case model.OSDSeek:
			return msg.Text
		default:
			return msg.Text
		}
	}
	switch msg.Type {
	case model.OSDPause:
		return "Pause"
	case model.OSDResume:
		return "Resume"
	case model.OSDMute:
		return "Muted"
	case model.OSDUnmute:
		return "Unmuted"
	case model.OSDScreenshot:
		return "Screenshot Captured"
	case model.OSDABLoop:
		return "A–B Loop"
	case model.OSDFileLoop:
		return "File Loop"
	case model.OSDPlaylistLoop:
		return "Playlist Loop"
	case model.OSDClearPlaylist:
		return "Playlist Cleared"
	case model.OSDNoSubFound:
		return "No Subtitles Found"
	default:
		return string(msg.Type)
	}
}

func rgbaToBitmap(rgba []byte, w, h int) *ui.Bitmap {
	if w <= 0 || h <= 0 {
		return nil
	}
	expected := w * h * 4
	if len(rgba) < expected {
		return nil
	}
	pix := make([]byte, expected)
	copy(pix, rgba[:expected])
	return ui.NewBitmap(&image.RGBA{
		Pix:    pix,
		Stride: w * 4,
		Rect:   image.Rect(0, 0, w, h),
	})
}

// ScreenshotOSDView renders IINA's screenshot thumbnail preview card with click-to-reveal
// and Reveal / Delete action buttons.
func ScreenshotOSDView(props ScreenshotOSDProps) ui.Element {
	bmp := rgbaToBitmap(props.RGBA, props.Width, props.Height)
	previewW := float32(220)
	previewH := float32(124)
	if props.Width > 0 && props.Height > 0 {
		aspect := float32(props.Height) / float32(props.Width)
		previewH = max(72, min(160, previewW*aspect))
	}

	return ui.Column().
		Style(s.Of(s.Gap(8), s.MarginTop(6))).
		Children(func() {
			if bmp != nil {
				thumb := ui.Box().
					Label("Reveal Screenshot").
					Style(s.Dynamic(func() s.Attr {
						pal := resolvePalette(props.Palette)
						return s.Of(
							s.Width(previewW),
							s.Height(previewH),
							s.Radius(6),
							s.Overflow(s.Clip),
							s.BorderWidth(1),
							s.BorderColor(pal.BorderStrong),
							s.Cursor(s.CursorPointer),
						)
					})).
					OnClick(func() {
						if props.Path != "" && props.OnRevealFile != nil {
							props.OnRevealFile(props.Path)
						}
						if props.OnDismiss != nil {
							props.OnDismiss()
						}
					})
				thumb.Children(func() {
					ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}

			if props.Path != "" {
				ui.Text(filepath.Base(props.Path)).Style(s.Dynamic(func() s.Attr {
					pal := resolvePalette(props.Palette)
					return s.Of(
						s.FontSize(11),
						s.TextColor(pal.TextSecondary),
						s.MaxWidth(previewW),
						s.SingleLine(true),
					)
				}))

				ui.Row().Style(s.Of(s.Gap(10), s.Align(s.Center))).Children(func() {
					ui.ButtonBase().
						Label("Reveal in File Manager").
						Style(s.Dynamic(func() s.Attr {
							pal := resolvePalette(props.Palette)
							return s.Of(
								s.Padding(3, 8),
								s.Radius(5),
								s.Background(pal.ControlBg),
								s.Hover(s.Background(pal.ControlHoverBg)),
								s.TextColor(pal.TextPrimary),
								s.FontSize(11.5),
								s.FontWeight(s.Medium),
								s.Cursor(s.CursorPointer),
							)
						})).
						OnClick(func() {
							if props.OnRevealFile != nil {
								props.OnRevealFile(props.Path)
							}
							if props.OnDismiss != nil {
								props.OnDismiss()
							}
						}).
						Children(func() {
							ui.Text("Reveal")
						})

					if props.OnDeleteFile != nil {
						ui.ButtonBase().
							Label("Delete Screenshot").
							Style(s.Dynamic(func() s.Attr {
								pal := resolvePalette(props.Palette)
								return s.Of(
									s.Padding(3, 8),
									s.Radius(5),
									s.Background(pal.ControlBg),
									s.Hover(s.Background(pal.Danger.Alpha(0.25))),
									s.TextColor(pal.Danger),
									s.FontSize(11.5),
									s.FontWeight(s.Medium),
									s.Cursor(s.CursorPointer),
								)
							})).
							OnClick(func() {
								props.OnDeleteFile(props.Path)
								if props.OnDismiss != nil {
									props.OnDismiss()
								}
							}).
							Children(func() {
								ui.Text("Delete")
							})
					}
				})
			}
		})
}

// OSDView renders the floating Liquid Glass / Blur notification card supporting
// icons, text, progress bars, and interactive screenshot previews.
func OSDView(props OSDProps) {
	getMsg := func() model.OSDMessage {
		if props.Message != nil {
			return props.Message()
		}
		return model.OSDMessage{}
	}
	getVisible := func() bool {
		if props.Visible != nil {
			return props.Visible()
		}
		return false
	}
	getPos := func() OSDPosition {
		if props.Position != nil {
			return props.Position()
		}
		return OSDTopLeft
	}
	getTextSize := func() float32 {
		if props.TextSize != nil {
			sz := props.TextSize()
			if sz >= 11 && sz <= 48 {
				return sz
			}
		}
		return 20
	}
	getTopInset := func() float32 {
		if props.TopInset != nil {
			return max(12, props.TopInset())
		}
		return 52
	}

	ui.Show(getVisible, func() {
		isInteractive := func() bool {
			msg := getMsg()
			return msg.Type == model.OSDScreenshot && msg.ScreenshotPath != ""
		}

		card := ui.Column().
			IgnoreInput(func() bool { return !isInteractive() }).
			Style(osdCardAnim).
			Style(s.Dynamic(func() s.Attr {
				pal := resolvePalette(props.Palette)
				dark := isDarkPalette(pal)
				pos := getPos()
				topInset := getTopInset()
				const radius = float32(10)
				rim := s.RGBA(255, 255, 255, 0.14)
				if !dark {
					rim = s.RGBA(0, 0, 0, 0.12)
				}

				attrs := []s.Attr{
					s.Position(s.Absolute),
					s.Padding(8, 14),
					s.Radius(radius),
					s.MinWidth(100),
					s.MaxWidth(340),
					s.BorderWidth(1),
					s.BorderColor(rim),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.40)}),
					s.Gap(4),
				}
				switch pos {
				case OSDTopRight:
					attrs = append(attrs, s.Top(topInset), s.Right(16))
				case OSDBottomLeft:
					attrs = append(attrs, s.Bottom(24), s.Left(16))
				case OSDBottomRight:
					attrs = append(attrs, s.Bottom(24), s.Right(16))
				default:
					attrs = append(attrs, s.Top(topInset), s.Left(16))
				}
				return s.Of(attrs...)
			})).
			MaterialFunc(func() ui.Material {
				pal := resolvePalette(props.Palette)
				dark := isDarkPalette(pal)
				if resolveLiquidGlass(props.UseLiquidGlass) {
					tint := s.RGBA(20, 20, 24, 0.55)
					if !dark {
						tint = s.RGBA(242, 242, 247, 0.68)
					}
					return glass.Glass{
						Style:   glass.Regular,
						Tint:    tint,
						Clarity: 0.12,
					}
				}
				return glass.Blur{Radius: 20}
			})

		card.Draw(func(p *ui.Painter, r ui.Rect) {
			pal := ui.Untrack(func() theme.Palette { return resolvePalette(props.Palette) })
			dark := isDarkPalette(pal)
			if ui.Untrack(func() bool { return resolveLiquidGlass(props.UseLiquidGlass) }) {
				// Reinforce crisp dark HUD contrast over vivid video frames.
				if dark {
					p.Fill(r, s.RGBA(22, 22, 26, 0.34), 10)
				}
				return
			}
			bg := s.RGBA(22, 22, 26, 0.72)
			if !dark {
				bg = s.RGBA(242, 242, 247, 0.82)
			}
			p.Fill(r, bg, 10)
		})

		card.Children(func() {
			// Icon + Primary Title
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
				ui.Icon(func() *ui.SVG {
					return theme.Icon(OSDIconName(getMsg().Type))
				}).Style(s.Dynamic(func() s.Attr {
					pal := resolvePalette(props.Palette)
					fg := s.RGBA(255, 255, 255, 0.96)
					if !isDarkPalette(pal) {
						fg = pal.TextPrimary
					}
					isz := max(14, getTextSize()*0.80)
					return s.Of(s.Width(isz), s.Height(isz), s.TextColor(fg))
				}))

				ui.Text(func() string {
					return OSDDisplayTitle(getMsg())
				}).Style(s.Dynamic(func() s.Attr {
					pal := resolvePalette(props.Palette)
					fg := s.RGBA(255, 255, 255, 0.96)
					if !isDarkPalette(pal) {
						fg = pal.TextPrimary
					}
					return s.Of(
						s.FontSize(getTextSize()),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.TextColor(fg),
						s.SingleLine(true),
					)
				}))
			})

			// Secondary detail text
			ui.Show(func() bool { return getMsg().Detail != "" }, func() {
				ui.Text(func() string { return getMsg().Detail }).Style(s.Dynamic(func() s.Attr {
					pal := resolvePalette(props.Palette)
					sz := max(11, min(18, getTextSize()*0.62))
					return s.Of(
						s.FontSize(sz),
						s.FontFeatures("tnum"),
						s.TextColor(pal.TextSecondary),
						s.SingleLine(true),
					)
				}))
			})

			// Progress bar when HasProgress is true
			ui.Show(func() bool { return getMsg().HasProgress }, func() {
				var bar ui.Element
				bar = ui.Box().
					Style(s.Of(s.Width(s.Fill), s.MinWidth(160), s.Height(6), s.MarginTop(4))).
					Draw(func(p *ui.Painter, r ui.Rect) {
						pal := ui.Untrack(func() theme.Palette { return resolvePalette(props.Palette) })
						prog := ui.Untrack(func() float64 { return getMsg().Progress })
						prog = max(0, min(1, prog))
						rad := r.H / 2
						p.Fill(r, pal.SliderTrack, rad)
						if prog > 0 {
							p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * float32(prog), H: r.H}, pal.SliderFill, rad)
						}
					})
				ui.Effect(func() {
					_ = getMsg().Progress
					if props.Palette != nil {
						_ = props.Palette()
					}
					bar.Repaint()
				})
			})

			// Screenshot preview accessory
			ui.Show(func() bool {
				msg := getMsg()
				return msg.Type == model.OSDScreenshot && (len(msg.ScreenshotRGBA) > 0 || msg.ScreenshotPath != "")
			}, func() {
				ui.Dynamic(func() {
					msg := getMsg()
					ScreenshotOSDView(ScreenshotOSDProps{
						Path:         msg.ScreenshotPath,
						RGBA:         msg.ScreenshotRGBA,
						Width:        msg.ScreenshotW,
						Height:       msg.ScreenshotH,
						Palette:      props.Palette,
						OnRevealFile: props.OnRevealFile,
						OnDeleteFile: props.OnDeleteFile,
						OnDismiss:    props.OnDismiss,
					})
				})
			})
		})
	})
}
