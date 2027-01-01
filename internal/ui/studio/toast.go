package studio

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

// ToastTone selects the semantic icon and subtle accent treatment for a studio toast.
type ToastTone string

const (
	ToastInfo    ToastTone = "info"
	ToastSuccess ToastTone = "success"
	ToastWarning ToastTone = "warning"
	ToastError   ToastTone = "error"
)

// ToastPlacement controls where the floating toast stack is anchored in the window.
type ToastPlacement int

const (
	ToastTopCenter ToastPlacement = iota
	ToastTopRight
	ToastBottomCenter
	ToastBottomRight
)

// ToastViewportOptions configures placement, inset clearance, and accessible labels
// for a window's unified studio toast viewport.
type ToastViewportOptions struct {
	Placement    ToastPlacement
	BottomOffset func() float32 // Optional extra bottom clearance (e.g. mobile bottom tab bar)
	TopOffset    func() float32 // Optional extra top clearance (e.g. custom titlebar)
	DismissLabel func() string  // Accessible label for the close button (defaults to "Dismiss")
}

// ToastOptions describes a transient feedback toast shown via ShowToast.
type ToastOptions struct {
	// ID deduplicates/updates an active toast in place when non-empty.
	// When empty, identical (Tone, Title, Description) messages deduplicate automatically.
	ID string
	// Tone selects the semantic icon and accent tint (defaults to ToastInfo).
	Tone ToastTone
	// Title is the primary feedback message (required; whitespace-only messages are ignored).
	Title string
	// Description is an optional secondary line shown beneath Title.
	Description string
	// Duration controls how long the toast stays visible:
	//   0  => tone-aware default (3.5s info/success, 5s warning/error, 6s when ActionLabel is set)
	//  <0  => sticky until manually dismissed
	//  >0  => explicit duration
	Duration time.Duration
	// ActionLabel optionally renders an inline pill action button inside the toast.
	ActionLabel string
	// OnAction runs when the user clicks the inline action button (which also closes the toast).
	OnAction func()
	// OnClose runs when the toast is dismissed or expires.
	OnClose func()
}

// Default durations for unified studio feedback toasts.
const (
	ToastDefaultInfoDuration   = 3500 * time.Millisecond
	ToastDefaultErrorDuration  = 5000 * time.Millisecond
	ToastDefaultActionDuration = 6000 * time.Millisecond
)

// ToastTransition drives crisp enter and exit motion for floating studio toasts.
var ToastTransition = &ui.Transition{
	Animation: ui.Animation{
		Duration: 200 * time.Millisecond,
		Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		Oklab:    true,
	},
	ExitDuration: 140 * time.Millisecond,
	ExitEase:     ui.EaseIn,
	Opacity:      true,
	Pose:         true,
	Colors:       true,
}

var (
	mountedToastViewports sync.Map // map[*ui.Context]uint64
	toastViewportSeq      atomic.Uint64
)

// ToastViewport installs BeePlayer's unified Kubai Studio toast overlay on the
// current window (backed by MyGo's native ui.ToastViewportBase). Call once near
// the root of a top-level window view.
func ToastViewport(colors func() Colors, opts ...ToastViewportOptions) {
	colors = ensureStudioColors(colors)
	var cfg ToastViewportOptions
	if len(opts) > 0 {
		cfg = opts[0]
	}

	c := ui.Current()
	if c != nil {
		token := toastViewportSeq.Add(1)
		mountedToastViewports.Store(c, token)
		ui.OnCleanup(func() {
			if cur, ok := mountedToastViewports.Load(c); ok && cur == token {
				mountedToastViewports.Delete(c)
			}
		})
	}

	isTop := cfg.Placement == ToastTopCenter || cfg.Placement == ToastTopRight
	enterY := float32(10)
	exitY := float32(6)
	if isTop {
		enterY = -10
		exitY = -6
	}

	ui.ToastViewportBase(func(v ui.Element) {
		v.Label("Studio Toast Viewport").Style(
			s.Gap(8),
			s.Dynamic(func() s.Attr {
				var safeBottom, safeTop float32
				if ctx := ui.Current(); ctx != nil {
					insets := ctx.SafeArea().Get()
					safeBottom = insets.Bottom
					safeTop = insets.Top
				}
				bottomPad := float32(24) + safeBottom
				if cfg.BottomOffset != nil {
					if extra := cfg.BottomOffset(); extra > 0 {
						bottomPad += extra
					}
				}
				topPad := float32(16) + safeTop
				if cfg.TopOffset != nil {
					if extra := cfg.TopOffset(); extra > 0 {
						topPad += extra
					}
				}
				switch cfg.Placement {
				case ToastBottomCenter:
					return s.Of(
						s.AlignSelf(s.Center),
						s.Align(s.Center),
						s.Margin(s.AutoMargin, 16, bottomPad, 16),
					)
				case ToastBottomRight:
					return s.Of(
						s.AlignSelf(s.End),
						s.Align(s.End),
						s.Margin(s.AutoMargin, 20, bottomPad, 16),
					)
				case ToastTopRight:
					return s.Of(
						s.AlignSelf(s.End),
						s.Align(s.End),
						s.Margin(topPad, 20, 0, 16),
					)
				default: // ToastTopCenter
					return s.Of(
						s.AlignSelf(s.Center),
						s.Align(s.Center),
						s.Margin(topPad, 16, 0, 16),
					)
				}
			}),
		)
	}, func(t ui.ToastParts) {
		tone := normalizeToastTone(ToastTone(t.Type))
		dismissLabel := "Dismiss"
		if cfg.DismissLabel != nil {
			if lbl := strings.TrimSpace(cfg.DismissLabel()); lbl != "" {
				dismissLabel = lbl
			}
		}

		t.Root.Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(10),
			s.Padding(10, 10, 10, 12),
			s.Radius(14),
			s.BorderWidth(1),
			s.MinWidth(0),
			ui.Animate(ToastTransition),
			s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(enterY)),
			s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(exitY)),
			s.Dynamic(func() s.Attr {
				sc := colors()
				bg, border, shadow := toastSurfaceColors(sc, tone)
				maxW := float32(460)
				if ctx := ui.Current(); ctx != nil {
					if vw := ctx.Size().Get().Width; vw > 0 && vw-32 < maxW {
						maxW = max(vw-32, 200)
					}
				}
				return s.Of(
					s.MaxWidth(maxW),
					s.Background(bg),
					s.BorderColor(border),
					s.TextColor(sc.TextPrimary),
					s.Shadow(shadow),
				)
			}),
		)

		// Leading semantic icon badge
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Width(24),
				s.Height(24),
				s.Radius(12),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sc := colors()
					accent := toastAccentColor(sc, tone)
					alpha := float32(0.13)
					if sc.Dark {
						alpha = 0.18
					}
					return s.Background(accent.Alpha(alpha))
				}),
			).Children(func() {
			LineIconView(toastToneIcon(tone), 14, 1.9, func(bool) s.Color {
				return toastAccentColor(colors(), tone)
			})
		})

		// Message content
		ui.Column().
			Role(ui.RoleNone).
			Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).
			Children(func() {
				ui.Text(t.Title).Style(
					s.FontSize(13),
					s.FontWeight(s.Medium),
					s.LineHeight(1.38),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				if t.Description != "" {
					ui.Text(t.Description).Style(
						s.FontSize(12),
						s.FontWeight(s.Regular),
						s.LineHeight(1.38),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
					)
				}
			})

		// Optional inline action pill button
		if t.Action != "" {
			t.ActionButton().
				Style(
					s.Height(26),
					s.Padding(0, 10),
					s.Radius(13),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						return s.Of(
							s.Background(sc.MutedBg),
							s.TextColor(sc.TextPrimary),
							s.Hover(s.Background(sc.HoverBg)),
							s.Pressed(s.Background(sc.PressedBg)),
						)
					}),
				).Children(func() {
				ui.Text(t.Action).
					Role(ui.RoleNone).
					Style(
						s.FontSize(12),
						s.FontWeight(s.Semibold),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
			})
		}

		// Compact circular dismiss button
		t.CloseButton().
			Label(dismissLabel).
			Style(
				s.Width(24),
				s.Height(24),
				s.Radius(12),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				ui.Animate(RowTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(
						s.Hover(s.Background(sc.HoverBg)),
						s.Pressed(s.Background(sc.PressedBg)),
					)
				}),
			).Children(func() {
			LineIconView(line.X(), 13, 1.85, SubtleIconColor)
		})
	})
}

// EnsureToastViewport mounts ToastViewport only when the current window does not
// already have a studio toast viewport installed (e.g. standalone vs embedded views).
func EnsureToastViewport(colors func() Colors, opts ...ToastViewportOptions) {
	if c := ui.Current(); c != nil {
		if _, ok := mountedToastViewports.Load(c); ok {
			return
		}
	}
	ToastViewport(colors, opts...)
}

// ShowToast displays a unified feedback toast on c (falling back to the active
// window's UI context when c is nil). Returns the active toast ID, or "" if no
// UI context is active or Title is empty.
func ShowToast(c *ui.Context, opts ToastOptions) string {
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		return ""
	}
	if c == nil {
		c = tryCurrentContext()
	}
	if c == nil {
		return ""
	}
	tone := normalizeToastTone(opts.Tone)
	desc := strings.TrimSpace(opts.Description)
	id := strings.TrimSpace(opts.ID)
	if id == "" {
		id = string(tone) + ":" + title
		if desc != "" {
			id += "\n" + desc
		}
	}
	timeout := opts.Duration
	if timeout == 0 {
		switch {
		case opts.ActionLabel != "":
			timeout = ToastDefaultActionDuration
		case tone == ToastError || tone == ToastWarning:
			timeout = ToastDefaultErrorDuration
		default:
			timeout = ToastDefaultInfoDuration
		}
	}
	return c.AddToast(ui.Toast{
		ID:          id,
		Title:       title,
		Description: desc,
		Type:        string(tone),
		Timeout:     timeout,
		Action:      strings.TrimSpace(opts.ActionLabel),
		OnAction:    opts.OnAction,
		OnClose:     opts.OnClose,
	})
}

// ShowSuccessToast displays a success feedback toast.
func ShowSuccessToast(c *ui.Context, message string) string {
	return ShowToast(c, ToastOptions{Tone: ToastSuccess, Title: message})
}

// ShowErrorToast displays an error feedback toast.
func ShowErrorToast(c *ui.Context, message string) string {
	return ShowToast(c, ToastOptions{Tone: ToastError, Title: message})
}

// ShowWarningToast displays a warning feedback toast.
func ShowWarningToast(c *ui.Context, message string) string {
	return ShowToast(c, ToastOptions{Tone: ToastWarning, Title: message})
}

// ShowInfoToast displays an informational feedback toast.
func ShowInfoToast(c *ui.Context, message string) string {
	return ShowToast(c, ToastOptions{Tone: ToastInfo, Title: message})
}

// DismissToast closes the toast with the given ID, or all active toasts when id == "".
func DismissToast(c *ui.Context, id string) {
	if c == nil {
		c = tryCurrentContext()
	}
	if c == nil {
		return
	}
	c.CloseToast(id)
}

// tryCurrentContext returns ui.Current() when inside a window turn, or nil otherwise.
func tryCurrentContext() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

func normalizeToastTone(tone ToastTone) ToastTone {
	switch tone {
	case ToastSuccess, ToastWarning, ToastError, ToastInfo:
		return tone
	default:
		return ToastInfo
	}
}

func toastAccentColor(sc Colors, tone ToastTone) s.Color {
	switch tone {
	case ToastSuccess:
		return sc.Positive
	case ToastWarning:
		return sc.Warning
	case ToastError:
		return sc.Danger
	default:
		return sc.Brand
	}
}

func toastToneIcon(tone ToastTone) *line.Icon {
	switch tone {
	case ToastSuccess:
		return line.CircleCheck()
	case ToastError:
		return line.CircleX()
	default:
		return line.Info()
	}
}

func toastSurfaceColors(sc Colors, tone ToastTone) (bg, border s.Color, shadow s.BoxShadow) {
	if sc.Dark {
		bg = s.Hex("#202023")
		border = s.RGBA(255, 255, 255, 0.12)
		shadow = s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.48)}
		switch tone {
		case ToastError:
			border = sc.Danger.Alpha(0.38)
		case ToastWarning:
			border = sc.Warning.Alpha(0.36)
		}
		return bg, border, shadow
	}
	bg = s.Hex("#FFFFFF")
	border = s.RGBA(15, 23, 42, 0.10)
	shadow = s.BoxShadow{Y: 10, Blur: 28, Color: s.RGBA(15, 23, 42, 0.14)}
	switch tone {
	case ToastError:
		border = sc.Danger.Alpha(0.30)
	case ToastWarning:
		border = sc.Warning.Alpha(0.32)
	}
	return bg, border, shadow
}
