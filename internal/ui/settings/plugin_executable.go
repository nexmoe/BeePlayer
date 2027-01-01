package settings

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Only the native companion registered by the host can implement this action.
// Labels and the position of the control come from the plugin's schema.
func (w *SettingsWindow) renderPluginExecutable(rc *renderCtx, plug *plugin.ManagedPlugin, tool plugin.ExecutableTool, loc string, item plugin.SettingsItem) {
	text := func(key string) string { return plug.Text(loc, "$t:"+key) }
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	status := ui.NewSignal(tool.Status(ctx, false))
	busy := ui.NewSignal(false)
	progress := ui.NewSignal("")
	failure := ui.NewSignal("")
	post := func(fn func()) {
		w.postMainAsync(func() {
			if ctx.Err() == nil {
				fn()
			}
		})
	}
	run := func(update bool) {
		if busy.Peek() {
			return
		}
		busy.Set(true)
		failure.Set("")
		progress.Set("")
		if update {
			progress.Set(text("starting"))
		}
		go func() {
			if update {
				var last time.Time
				err := tool.Update(ctx, func(done, total int64) {
					if time.Since(last) < 100*time.Millisecond && done != total {
						return
					}
					last = time.Now()
					msg := fmt.Sprintf("%.1f MB", float64(done)/(1<<20))
					if total > 0 {
						msg = fmt.Sprintf("%.0f%% · %s / %.1f MB", float64(done)*100/float64(total), msg, float64(total)/(1<<20))
					}
					post(func() { progress.Set(msg) })
				})
				if err != nil {
					post(func() { busy.Set(false); progress.Set(""); failure.Set(err.Error()) })
					return
				}
				if onUpdate := w.deps.OnPluginToolUpdated; onUpdate != nil {
					onUpdate()
				}
			}
			st := tool.Status(ctx, true)
			post(func() { status.Set(st); busy.Set(false); progress.Set("") })
		}()
	}
	unsub := w.pluginPrefs.Subscribe(plug.Manifest.Identifier, "", func() { post(func() { status.Set(tool.Status(ctx, false)) }) })
	ui.OnCleanup(unsub)
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(14, rc.cardPadX()), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(item.Title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }))
			ui.Badge(func() string {
				st := status.Get()
				if st.Version != "" {
					return st.Version
				}
				if st.Path != "" {
					return i18n.T("common.installed")
				}
				return i18n.T("common.notInstalled")
			}).Style(kubaiBadgeStyle(rc.sc, ""))
			ui.Button(i18n.T("common.check")).Style(kubaiSecondaryBtnStyle(rc.sc)).Disabled(busy).OnClick(func() { run(false) })
			ui.PrimaryButton(func() string {
				if status.Get().Path != "" {
					return text("update")
				}
				return item.Placeholder
			}).
				Style(kubaiPrimaryBtnStyle(rc.sc)).Disabled(func() bool { return busy.Get() || status.Get().Conflict }).OnClick(func() { run(true) })
		})
		ui.Text(func() string {
			st := status.Get()
			switch {
			case failure.Get() != "":
				return failure.Get()
			case progress.Get() != "":
				return progress.Get()
			case st.Conflict:
				return text("conflict")
			case st.Path != "":
				return st.Path
			default:
				return item.Description
			}
		}).Style(s.Width(s.Fill), s.FontSize(12), s.Dynamic(func() s.Attr {
			if failure.Get() != "" {
				return s.TextColor(rc.sc().danger)
			}
			return s.TextColor(rc.sc().textSecondary)
		}))
	})
}
