package welcome

import (
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const sourceDialogScope = "source-dialog"

func (w *WelcomeWindow) tvSourceDialogOpen() bool {
	return w.sourceSetup.open.Peek() || w.sourceModalOpen.Peek() || w.deleteSourceOpen.Peek()
}

func (w *WelcomeWindow) focusFirstSourceChoice() {
	var first gamepadTarget
	w.focusElMu.Lock()
	for _, item := range w.focusEls {
		if item.scope != sourcesTVScope || !strings.HasPrefix(item.key, "choice:") || !item.Valid() {
			continue
		}
		r := item.LayoutBounds()
		if r.Empty() {
			continue
		}
		if !first.Valid() || r.Y < first.LayoutBounds().Y || r.Y == first.LayoutBounds().Y && r.X < first.LayoutBounds().X {
			first = item
		}
	}
	w.focusElMu.Unlock()
	if first.Valid() {
		first.focusTV(false)
		w.rememberFocus(first.scope, first.key)
	}
}

func (w *WelcomeWindow) bindSourceAction(key string, el ui.Element, action func(), initial bool, colors func() studio.Colors) {
	if !w.isBigScreenPeek() {
		return
	}
	w.registerFocusElement(sourceDialogScope, key, el, false, action)
	el.OnKey(w.tvKey).Style(s.Dynamic(func() s.Attr {
		return studio.BigScreenFocusPillAttr(colors(), w.layoutTokens())
	}))
	if initial {
		el.AutoFocus(ui.FocusOptions{FocusVisible: true})
	}
}

func (w *WelcomeWindow) bindSourceInput(inp *ui.TextInputElement, label string, value *ui.Signal[string], secret bool, colors func() studio.Colors) {
	if !w.isBigScreenPeek() {
		return
	}
	key := "field:" + label
	if value == w.sourceForm.name {
		key = "form:name"
		inp.Element.AutoFocus(ui.FocusOptions{FocusVisible: true})
	}
	w.registerTVInput(sourceDialogScope, key, inp, value, secret, nil)
	inp.Style(s.Dynamic(func() s.Attr {
		tk := w.layoutTokens()
		if !tk.BigScreen {
			return s.Attr{}
		}
		return s.Of(s.MinHeight(tk.Chrome.TabPillHeight), s.FontSize(tk.Type.Body),
			s.Focused(s.BorderWidth(tk.Focus.RingWidth), s.BorderColor(bigScreenFocusRingColor(colors()))))
	}))
	w.bindTVFormKeys(inp)
}

func (w *WelcomeWindow) bindTVFormKeys(inp *ui.TextInputElement) {
	w.bindTVControlArrows(inp.Element)
	inp.OnTextKey(func(k ui.TextKey) bool {
		if k.Mods != 0 || !w.isBigScreenPeek() {
			return false
		}
		var action gamepad.Action
		switch k.Key {
		case ui.KeyEscape:
			w.keyboardBack()
			return true
		case ui.KeyUp:
			action = gamepad.ActionUp
		case ui.KeyDown, ui.KeyEnter:
			action = gamepad.ActionDown
		case ui.KeyLeft, ui.KeyRight:
			if k.Text() != "" {
				return false
			}
			action = gamepad.ActionLeft
			if k.Key == ui.KeyRight {
				action = gamepad.ActionRight
			}
		default:
			return false
		}
		return w.dispatchTVInput(gamepad.Event{Device: w.InputDevice(), Action: action, Pressed: true}, true)
	})
}

type sourceSetupState struct {
	open       *ui.Signal[bool]
	busy       *ui.Signal[bool]
	name       *ui.Signal[string]
	err        *ui.Signal[string]
	choices    *ui.Signal[[]PluginSourceSchema]
	cancel     context.CancelFunc
	retry      func()
	generation uint64
}

func newSourceSetupState() *sourceSetupState {
	return &sourceSetupState{
		open:    ui.NewSignal(false),
		busy:    ui.NewSignal(false),
		name:    ui.NewSignal(""),
		err:     ui.NewSignal(""),
		choices: ui.NewSignalFunc([]PluginSourceSchema(nil), nil),
	}
}

// OpenInstalledSource preserves the current page if the user cancels setup.
// The regular add form owns validation, authentication and saving.
func (w *WelcomeWindow) OpenInstalledSource(kind SourceKind, providers []PluginSourceSchema) bool {
	if w.deps.Sources == nil || w.tvSourceDialogOpen() || kind == "" {
		return false
	}
	if kind != SourcePlugin {
		w.openAddSourceModalForKind(kind)
		return true
	}
	switch len(providers) {
	case 0:
		return false
	case 1:
		w.openAddPluginSourceModal(providers[0])
	default:
		setup := w.sourceSetup
		setup.name.Set(i18n.T("welcome.sources.chooseProvider"))
		setup.err.Set("")
		setup.busy.Set(false)
		setup.choices.Set(providers)
		setup.open.Set(true)
	}
	return true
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
	setup.choices.Set(nil)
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
	ui.Watch(func() bool {
		return setup.open.Get() || w.sourceModalOpen.Get() || w.deleteSourceOpen.Get()
	}, func(open, wasOpen bool) {
		if wasOpen && !open && w.isBigScreenPeek() {
			w.restoreRememberedFocus()
		}
	})
	studio.ModalDialog(setup.open, colors, studio.DialogOptions{
		Label:      "Source Plugin Setup",
		TitleFn:    func() string { return setup.name.Get() },
		ShowClose:  true,
		CloseLabel: i18n.T("common.close"),
		OnClose:    w.closeSourceSetup,
		BindClose: func(el ui.Element) {
			w.bindSourceAction("setup:close", el, w.closeSourceSetup, len(setup.choices.Peek()) == 0, colors)
		},
		Width:      420,
		MaxHeight:  520,
		ScrollBody: true,
		Body: func() {
			ui.Dynamic(func() {
				for i, schema := range setup.choices.Get() {
					choose := func() {
						w.closeSourceSetup()
						w.openAddPluginSourceModal(schema)
					}
					label := firstNonEmptyStr(schema.Label, schema.ProviderKey, schema.PluginID)
					btn := ui.Button(label).Style(s.Width(s.Fill)).OnClick(choose)
					w.bindSourceAction("setup:provider:"+schema.ProviderKey, btn, choose, i == 0, colors)
				}
			})
			ui.Show(setup.busy.Get, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Spinner().Style(s.Width(16), s.Height(16))
					ui.Text(i18n.T("welcome.sources.pluginPreparing"))
				})
			})
			studio.DialogErrorBanner(setup.err.Get, colors, "Source Plugin Setup Error")
			ui.Show(func() bool { return !setup.busy.Get() && setup.err.Get() != "" }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(func() {
					manage := func() {
						w.closeSourceSetup()
						w.openPluginsSettings()
					}
					retry := func() {
						if setup.retry != nil {
							setup.retry()
						}
					}
					w.bindSourceAction("setup:manage", ui.Button(i18n.T("welcome.sources.managePluginsBtn")).OnClick(manage), manage, false, colors)
					w.bindSourceAction("setup:retry", ui.PrimaryButton(i18n.T("common.retry")).OnClick(retry), retry, true, colors)
				})
			})
		},
	})
}

func (w *WelcomeWindow) prepareSavedSource(src SourceItem, next func()) bool {
	if (src.Status != SourceNeedsPlugin && src.Status != SourceMissingPlugin) || w.deps.PrepareExistingSource == nil {
		return false
	}
	resume := func() {
		w.startSourceSetup(src.Name, func(ctx context.Context) (func(), error) {
			return next, w.deps.PrepareExistingSource(ctx, src.ID)
		})
	}
	// Restoring a saved connection must not launch the new-account form or
	// silently reinstall a plugin the user chose to remove.
	if src.Status == SourceMissingPlugin && slices.Contains(w.storeSourceKinds(), src.Kind) && !slices.Contains(w.builtinSourceKinds(), src.Kind) {
		if host, ok := w.settingsHost().(sourcePluginDialogHost); ok {
			host.OpenPluginDialogWithCompletion("io.beeplayer.source."+string(src.Kind), resume)
			return true
		}
	}
	resume()
	return true
}

func (w *WelcomeWindow) sourceActionButton(label string, colors func() studio.Colors, action func()) ui.Element {
	btn := ui.ButtonBase().Label(label).OnClick(action)
	w.bindSourceAction("button:"+label, btn, action, false, colors)
	return btn
}

func (w *WelcomeWindow) sourceTextSize(normal float32, secondary bool) s.Attr {
	return s.Dynamic(func() s.Attr {
		tk := w.layoutTokens()
		if !tk.BigScreen {
			return s.FontSize(normal)
		}
		if secondary {
			return s.FontSize(tk.Type.Badge)
		}
		return s.FontSize(tk.Type.Body)
	})
}
