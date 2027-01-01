package welcome

import (
	"context"
	"errors"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type sourceSetupState struct {
	open       *ui.Signal[bool]
	busy       *ui.Signal[bool]
	name       *ui.Signal[string]
	err        *ui.Signal[string]
	cancel     context.CancelFunc
	retry      func()
	generation uint64
}

func newSourceSetupState() *sourceSetupState {
	return &sourceSetupState{
		open: ui.NewSignal(false),
		busy: ui.NewSignal(false),
		name: ui.NewSignal(""),
		err:  ui.NewSignal(""),
	}
}

func (w *WelcomeWindow) closeSourceSetup() {
	setup := w.sourceSetup
	setup.generation++
	if setup.cancel != nil {
		setup.cancel()
		setup.cancel = nil
	}
	setup.retry = nil
	setup.open.Set(false)
}

func (w *WelcomeWindow) startSourceSetup(name string, prepare func(context.Context) (func(), error)) {
	setup := w.sourceSetup
	if setup.open.Peek() {
		return
	}
	var run func()
	run = func() {
		setup.generation++
		generation := setup.generation
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		setup.cancel = cancel
		setup.busy.Set(true)
		setup.err.Set("")
		go func() {
			next, err := prepare(ctx)
			w.poster.post(func() {
				if generation != setup.generation || !setup.open.Peek() {
					return
				}
				if ctx.Err() == context.DeadlineExceeded {
					err = ctx.Err()
				}
				cancel()
				setup.cancel = nil
				setup.busy.Set(false)
				if err != nil {
					setup.err.Set(err.Error())
					return
				}
				w.closeSourceSetup()
				w.RefreshPluginLayout()
				w.Refresh()
				if next != nil {
					next()
				}
			})
		}()
	}
	setup.name.Set(name)
	setup.retry = run
	setup.open.Set(true)
	run()
}

func (w *WelcomeWindow) renderSourceSetup(colors func() studio.Colors) {
	setup := w.sourceSetup
	studio.ModalDialog(setup.open, colors, studio.DialogOptions{
		Label:      "Source Plugin Setup",
		TitleFn:    func() string { return setup.name.Get() },
		ShowClose:  true,
		CloseLabel: i18n.T("common.close"),
		OnClose:    w.closeSourceSetup,
		Width:      420,
		Body: func() {
			ui.Show(setup.busy.Get, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Spinner().Style(s.Width(16), s.Height(16))
					ui.Text(i18n.T("welcome.sources.pluginPreparing"))
				})
			})
			studio.DialogErrorBanner(setup.err.Get, colors, "Source Plugin Setup Error")
			ui.Show(func() bool { return !setup.busy.Get() && setup.err.Get() != "" }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.Button(i18n.T("welcome.sources.managePluginsBtn")).OnClick(func() {
						w.closeSourceSetup()
						w.openPluginsSettings()
					})
					ui.PrimaryButton(i18n.T("common.retry")).OnClick(func() {
						if setup.retry != nil {
							setup.retry()
						}
					})
				})
			})
		},
	})
}

func (w *WelcomeWindow) prepareSourceChoice(schema PluginSourceSchema, take func(PluginSourceSchema)) {
	if !schema.NeedsSetup || w.deps.PrepareSourcePlugin == nil {
		take(schema)
		return
	}
	w.startSourceSetup(schema.Label, func(ctx context.Context) (func(), error) {
		schemas, err := w.deps.PrepareSourcePlugin(ctx, schema.PluginID)
		if err != nil {
			return nil, err
		}
		if len(schemas) == 0 {
			return nil, errors.New(i18n.T("welcome.sources.pluginNoProvider"))
		}
		return func() { take(schemas[0]) }, nil
	})
}

func (w *WelcomeWindow) prepareSavedSource(src SourceItem, next func()) bool {
	if (src.Status != SourceNeedsPlugin && src.Status != SourceMissingPlugin) || w.deps.PrepareExistingSource == nil {
		return false
	}
	w.startSourceSetup(src.Name, func(ctx context.Context) (func(), error) {
		return next, w.deps.PrepareExistingSource(ctx, src.ID)
	})
	return true
}
