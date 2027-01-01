package settings

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Use the same target as the version in the header. Never show the previous
// package's screenshot or release notes for an update, downgrade or local file.
func (sel *pluginDialogTarget) presentation(installed *plugin.ManagedPlugin, entry *plugin.StoreEntry) plugin.Presentation {
	locale := i18n.Locale()
	switch {
	case sel.plan != nil:
		return sel.plan.Presentation(locale)
	case sel.localPackage != nil:
		return sel.localPackage.Presentation(locale)
	case entry != nil && (installed == nil || sel.explicit != nil || plugin.IsNewerVersion(entry.Version, installed.Manifest.Version)):
		return entry.Presentation(locale)
	case installed != nil:
		view := installed.Presentation(locale)
		if entry != nil && entry.Version == view.Version && installed.EffectiveOrigin() == plugin.OriginStore {
			listing := entry.Presentation(locale)
			if view.Description == "" {
				view.Description = listing.Description
			}
			if view.Changelog == "" {
				view.Changelog = listing.Changelog
			}
			if view.ScreenshotCount == 0 && listing.ScreenshotCount > 0 {
				listing.Description, listing.Changelog = view.Description, view.Changelog
				return listing
			}
			view.PublishedAt = listing.PublishedAt
		}
		return view
	}
	return plugin.Presentation{}
}

func renderPluginIntro(rc *renderCtx, view plugin.Presentation) {
	if view.Description != "" {
		ui.Text(view.Description).Style(
			s.Width(s.Fill),
			s.FontSize(13.5),
			s.LineHeight(1.58),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.88)) }),
		)
	}
}

func renderPluginChangelog(rc *renderCtx, view plugin.Presentation) {
	if view.Changelog == "" {
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		appStoreSectionHeading(rc, pluginMessage("changelog"), nil)
		if view.Version != "" || view.PublishedAt != "" {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
			).Children(func() {
				if view.Version != "" {
					ui.Text(pluginMessage("infoVersion")+" "+formatVersionTag(view.Version)).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				}
				if view.PublishedAt != "" {
					ui.Text(view.PublishedAt).Style(
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				}
			})
		}
		ui.Text(view.Changelog).Style(
			s.Width(s.Fill),
			s.FontSize(13),
			s.LineHeight(1.55),
			s.TextAlign(s.Start),
			s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary.Alpha(0.86)) }),
		)
	})
}

func renderPluginMedia(rc *renderCtx, view plugin.Presentation) {
	renderPluginChangelog(rc, view)
	if view.ScreenshotCount > 0 {
		renderScreenshotGallery(rc, view)
	}
}

func renderScreenshotGallery(rc *renderCtx, view plugin.Presentation) {
	type frame struct {
		index  int
		ready  bool
		bitmap *ui.Bitmap
	}
	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	current := ui.NewSignal(frame{})
	expanded := ui.NewSignal(false)
	// A single worker coalesces quick paging and holds at most one pending
	// request. Image decoding never blocks the native UI thread.
	requests := make(chan int, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case index := <-requests:
				if ctx.Err() != nil {
					return
				}
				var bitmap *ui.Bitmap
				if img := view.Screenshot(index); img != nil {
					bitmap = ui.NewBitmap(img)
				}
				c.Post(func() {
					if ctx.Err() == nil && current.Peek().index == index {
						current.Set(frame{index: index, ready: true, bitmap: bitmap})
					}
				})
			}
		}
	}()
	requests <- 0
	move := func(delta int) {
		index := (current.Peek().index + delta + view.ScreenshotCount) % view.ScreenshotCount
		current.Set(frame{index: index})
		select {
		case <-requests:
		default:
		}
		requests <- index
	}
	position := func() string {
		return i18n.Tf("settings.plugin.screenshotPosition", map[string]any{"index": current.Get().index + 1, "count": view.ScreenshotCount})
	}
	controls := func() {
		if view.ScreenshotCount <= 1 {
			return
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			arrow := func(iconName, key string, delta int) {
				ui.ButtonBase().
					FocusRing(false).
					Label(pluginMessage(key)).
					Tooltip(pluginMessage(key)).
					OnClick(func() { move(delta) }).
					Material(glass.Glass{
						Style:       glass.Regular,
						Interactive: true,
					}).
					Style(
						s.Width(32), s.Height(32), s.Radius(16),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							if !rc.sc().dark {
								return s.Of(
									s.Background(s.Transparent),
									s.BorderWidth(0),
									s.Shadow(
										s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.10)},
										s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.08)},
									),
								)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.BorderWidth(0),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.32)}),
							)
						}),
					).
					Children(func() {
						kubaiLineIconView(iconName, 16, 2.0, studio.PrimaryIconColor)
					})
			}
			arrow("chevron-left", "previousScreenshot", -1)
			ui.Dynamic(func() {
				ui.Text(fmt.Sprintf("%d / %d", current.Get().index+1, view.ScreenshotCount)).Style(
					s.FontSize(11.5),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})
			arrow("chevron-right", "nextScreenshot", 1)
		})
	}
	picture := func(large bool) {
		ui.Dynamic(func() {
			shot := current.Get()
			if !shot.ready {
				ui.Text(pluginMessage("loadingScreenshot")).Style(s.FontSize(12), s.TextColor(rc.sc().textSecondary))
				return
			}
			if shot.bitmap == nil {
				ui.Text(pluginMessage("screenshotUnavailable")).Style(s.FontSize(12), s.TextColor(rc.sc().textSecondary))
				return
			}
			label := position()
			if !large {
				label = pluginMessage("screenshots")
			}
			ui.Image(shot.bitmap).Fit(ui.Contain).Label(label).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(10))
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		enlarge := func() { expanded.Set(true) }
		appStoreSectionHeading(rc, pluginMessage("screenshots"), func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				controls()
				pluginCardIconButton(rc, pluginMessage("enlargeScreenshot"), "maximize", enlarge)
			})
		})
		ui.Box().Role(ui.RoleNone).Tooltip(pluginMessage("enlargeScreenshot")).
			OnClick(enlarge).
			Style(
				s.Width(s.Fill),
				s.Height(202),
				s.Radius(14),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr { return s.Background(pluginDialogSurfaceBg(rc.sc())) }),
			).
			Children(func() { picture(false) })
	})
	studio.ModalDialog(expanded, func() studio.Colors { return toStudioColors(rc.sc()) }, studio.DialogOptions{
		Label: "Plugin screenshot preview", Title: pluginMessage("screenshots"), ShowClose: true, CloseLabel: pluginMessage("closePreview"), Width: 1120, MaxHeight: 900,
		Body: func() {
			ui.Box().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr { return s.Height(min(690, max(100, c.Size().Get().Height-208))) })).Children(func() { picture(true) })
		}, Footer: controls,
	})
}
