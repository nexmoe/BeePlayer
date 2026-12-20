package settings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// PluginPageState manages installed plugins and the built-in Plugin Store catalog.
type PluginPageState struct {
	w            *SettingsWindow
	installed    *ui.Signal[[]*plugin.ManagedPlugin]
	storeEntries *ui.Signal[[]plugin.StoreEntry]
	storeOpen    *ui.Signal[bool]
	storeLoading *ui.Signal[bool]
	storeQuery   *ui.Signal[string]
	githubOpen   *ui.Signal[bool]
	githubURL    *ui.Signal[string]
	statusMsg    *ui.Signal[string]
	errorMsg     *ui.Signal[string]
}

func newPluginPageState(w *SettingsWindow) *PluginPageState {
	ps := &PluginPageState{
		w:            w,
		installed:    ui.NewSignalFunc([]*plugin.ManagedPlugin{}, nil),
		storeEntries: ui.NewSignalFunc([]plugin.StoreEntry{}, nil),
		storeOpen:    ui.NewSignal(false),
		storeLoading: ui.NewSignal(false),
		storeQuery:   ui.NewSignal(""),
		githubOpen:   ui.NewSignal(false),
		githubURL:    ui.NewSignal(""),
		statusMsg:    ui.NewSignal(""),
		errorMsg:     ui.NewSignal(""),
	}
	ps.RefreshInstalled()
	return ps
}

// RefreshInstalled snapshots installed plugins from plugin.Manager sorted by name.
func (ps *PluginPageState) RefreshInstalled() {
	if ps.w.deps.Plugins == nil {
		ps.installed.Set(nil)
		return
	}
	list := ps.w.deps.Plugins.Plugins()
	slices.SortFunc(list, func(a, b *plugin.ManagedPlugin) int {
		return strings.Compare(strings.ToLower(a.Manifest.Name), strings.ToLower(b.Manifest.Name))
	})
	ps.installed.Set(list)
}

// FetchStore loads the remote IINA plugin catalog using plugin.StoreClient.
func (ps *PluginPageState) FetchStore(ctx context.Context) ([]plugin.StoreEntry, error) {
	if ps.w.deps.PluginStore == nil {
		return nil, errors.New("plugin store client unavailable")
	}
	entries, err := ps.w.deps.PluginStore.Fetch(ctx)
	if err != nil {
		return nil, err
	}
	ps.storeEntries.Set(entries)
	return entries, nil
}

// InstallLocal installs a local .iinaplgz archive into PluginsDir.
func (ps *PluginPageState) InstallLocal(archivePath string) error {
	if ps.w.deps.PluginsDir == "" {
		return errors.New("plugins directory is not configured")
	}
	dest, err := plugin.InstallPlugin(archivePath, ps.w.deps.PluginsDir)
	if err != nil {
		return err
	}
	ps.statusMsg.Set("Installed plugin to " + dest)
	ps.errorMsg.Set("")
	if ps.w.deps.OnPluginsChanged != nil {
		ps.w.deps.OnPluginsChanged()
	}
	ps.RefreshInstalled()
	return nil
}

// InstallFromURL downloads a .iinaplgz archive from a GitHub/HTTPS URL and installs it.
func (ps *PluginPageState) InstallFromURL(ctx context.Context, rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("plugin URL or GitHub repository is required")
	}
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		rawURL = "https://github.com/" + strings.TrimPrefix(rawURL, "/") + "/releases/latest/download/plugin.iinaplgz"
	}
	client := http.DefaultClient
	if ps.w.deps.PluginStore != nil && ps.w.deps.PluginStore.Client != nil {
		client = ps.w.deps.PluginStore.Client
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download plugin: HTTP %s", resp.Status)
	}
	tmp, err := os.CreateTemp("", "beeplayer-plugin-*.iinaplgz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, io.LimitReader(resp.Body, 128<<20)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return ps.InstallLocal(tmp.Name())
}

// Uninstall disables a plugin and removes its installed bundle directory.
func (ps *PluginPageState) Uninstall(p *plugin.ManagedPlugin) error {
	if err := ps.uninstall(p); err != nil {
		return err
	}
	if ps.w.deps.OnPluginsChanged != nil {
		ps.w.deps.OnPluginsChanged()
	}
	ps.RefreshInstalled()
	ps.statusMsg.Set("Uninstalled " + p.Manifest.Name)
	return nil
}

func (ps *PluginPageState) uninstall(p *plugin.ManagedPlugin) error {
	if p == nil {
		return errors.New("plugin is nil")
	}
	if ps.w.deps.Plugins != nil && p.Enabled {
		if err := ps.w.deps.Plugins.Disable(p.Manifest.Identifier); err != nil {
			return err
		}
	}
	if !p.IsExternal && p.Root != "" {
		if err := os.RemoveAll(p.Root); err != nil {
			return err
		}
	}
	return nil
}

func (w *SettingsWindow) buildPagePlugin() *Page {
	return &Page{
		ID:              PagePlugin,
		Title:           "Plugins",
		Icon:            "plugins",
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:    sectionID(PagePlugin, "Installed Plugins"),
				Title: "Installed Plugins & Store",
				Items: []*Item{
					CustomRow("Manage Plugins",
						"Install from local .iinaplgz packages, GitHub repositories, or the built-in Plugin Store.",
						func(rc *renderCtx) { w.renderPluginManager(rc) },
						"plugin store", "iinaplgz", "github", "permissions", "devtool", "reload", "uninstall",
					).WithIcon("plugins"),
				},
			},
		},
	}
}

func (w *SettingsWindow) renderPluginManager(rc *renderCtx) {
	ps := w.pluginState
	dispatch := uiDispatcher()
	post := func(fn func()) {
		if mygo.App.IsReady() {
			mygo.RunOnMain(func() { dispatch(fn) })
		} else {
			dispatch(fn)
		}
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		// Install / Store toolbar
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.PrimaryButton(func() string {
				if ps.storeOpen.Get() {
					return "Hide Plugin Store"
				}
				return "Browse Plugin Store…"
			}).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				next := !ps.storeOpen.Peek()
				ps.storeOpen.Set(next)
				if next && len(ps.storeEntries.Peek()) == 0 {
					ps.storeLoading.Set(true)
					ps.errorMsg.Set("")
					go func() {
						entries, err := ps.w.deps.PluginStore.Fetch(context.Background())
						dispatch(func() {
							ps.storeLoading.Set(false)
							if err != nil {
								ps.errorMsg.Set(err.Error())
								return
							}
							ps.storeEntries.Set(entries)
						})
					}()
				}
			})

			ui.Button("Install from local .iinaplgz…").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Parent:  w.Window(),
						Title:   "Install IINA Plugin Package",
						Filters: []mygo.FileFilter{{Name: "IINA Plugin Package", Extensions: []string{"iinaplgz"}}},
					})
					if err != nil || len(paths) == 0 {
						return
					}
					err = ps.InstallLocal(paths[0])
					if err != nil {
						dispatch(func() { ps.errorMsg.Set(err.Error()) })
					}
				}()
			})

			ui.Button("Install from GitHub…").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				ps.githubURL.Set("")
				ps.githubOpen.Set(true)
			})
		})

		// Built-in Plugin Store Panel
		ui.Show(ps.storeOpen, func() {
			w.renderPluginStorePanel(rc)
		})

		// Installed Plugins List
		ui.Dynamic(func() {
			list := ps.installed.Get()
			if len(list) == 0 {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(24, 16),
					s.Radius(10),
					s.BorderWidth(1),
					s.Align(s.Center),
					s.Gap(6),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					kubaiPageIconView("plugins", 24, nil)
					ui.Text("No plugins installed yet. Open the Plugin Store or install a .iinaplgz package.").Style(
						s.FontSize(12.5),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})
				return
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for _, item := range list {
					plug := item
					enSig := ui.NewSignal(plug.Enabled)
					busy := ui.NewSignal(false)
					ui.Watch(enSig.Get, func(on, prev bool) {
						if on == prev || w.deps.Plugins == nil || busy.Peek() {
							return
						}
						busy.Set(true)
						go func() {
							var err error
							if on {
								err = w.deps.Plugins.Enable(plug.Manifest.Identifier)
							} else {
								err = w.deps.Plugins.Disable(plug.Manifest.Identifier)
							}
							post(func() {
								if err != nil {
									ps.errorMsg.Set(err.Error())
								} else if w.deps.OnPluginsChanged != nil {
									w.deps.OnPluginsChanged()
								}
								ps.RefreshInstalled()
								busy.Set(false)
							})
						}()
					})

					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(14, 16),
						s.Radius(10),
						s.BorderWidth(1),
						s.Gap(10),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
						}),
					).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
									ui.Text(plug.Manifest.Name).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
										return s.TextColor(rc.sc().textPrimary)
									}))
									ui.Badge("v" + plug.Manifest.Version).Style(kubaiBadgeStyle(rc.sc, ""))
									if plug.IsExternal {
										ui.Badge("Dev").Style(kubaiBadgeStyle(rc.sc, "brand"))
									}
								})
								ui.Text(plug.Manifest.Identifier+" · "+plug.Manifest.Author.Name).Style(s.FontSize(11), s.Dynamic(func() s.Attr {
									return s.TextColor(rc.sc().textMuted)
								}))
								if plug.Manifest.Description != "" {
									ui.Text(plug.Manifest.Description).Style(s.FontSize(12), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
										return s.TextColor(rc.sc().textSecondary)
									}))
								}
							})
							ui.Switch(enSig, "").Label("Enable " + plug.Manifest.Name).Disabled(busy)
						})

						// Permission badges + action buttons
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Wrap(true)).Children(func() {
							ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
								if len(plug.Manifest.Permissions) == 0 {
									ui.Badge("sandboxed").Style(kubaiBadgeStyle(rc.sc, ""))
								}
								for _, perm := range plug.Manifest.Permissions {
									ui.Badge(perm).Style(kubaiBadgeStyle(rc.sc, "brand"))
								}
							})
							ui.Row().Style(s.Gap(6)).Children(func() {
								ui.Button("Reload").Style(kubaiSecondaryBtnStyle(rc.sc)).Disabled(func() bool { return !enSig.Get() || busy.Get() }).OnClick(func() {
									if w.deps.Plugins != nil {
										busy.Set(true)
										go func() {
											err := w.deps.Plugins.Reload(plug.Manifest.Identifier)
											post(func() {
												busy.Set(false)
												if err != nil {
													ps.errorMsg.Set(err.Error())
												} else {
													ps.statusMsg.Set("Reloaded " + plug.Manifest.Name)
													if w.deps.OnPluginsChanged != nil {
														w.deps.OnPluginsChanged()
													}
												}
												ps.RefreshInstalled()
											})
										}()
									}
								})
								ui.Button("DevTool").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
									if w.deps.Actions.OpenPluginDevTool != nil {
										w.deps.Actions.OpenPluginDevTool(plug.Manifest.Identifier)
									}
								})
								ui.Button("Uninstall").Disabled(busy).Style(kubaiDangerBtnStyle(rc.sc)).OnClick(func() {
									busy.Set(true)
									go func() {
										err := ps.uninstall(plug)
										post(func() {
											busy.Set(false)
											if err != nil {
												ps.errorMsg.Set(err.Error())
												return
											}
											if w.deps.OnPluginsChanged != nil {
												w.deps.OnPluginsChanged()
											}
											ps.RefreshInstalled()
											ps.statusMsg.Set("Uninstalled " + plug.Manifest.Name)
										})
									}()
								})
							})
						})
					})
				}
			})
		})

		ui.Show(func() bool { return ps.statusMsg.Get() != "" }, func() {
			ui.Text(ps.statusMsg).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().positive)
			}))
		})
		ui.Show(func() bool { return ps.errorMsg.Get() != "" }, func() {
			ui.Text(ps.errorMsg).Style(s.FontSize(11.5), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().danger)
			}))
		})
	})

	// Modal: Install from GitHub URL / repo
	ui.Dialog(ps.githubOpen, func(panel ui.Element) {
		panel.Label("Install Plugin from GitHub").Style(s.Width(430), s.Padding(20), s.Radius(14), s.Gap(12))
		ui.Text("Install from GitHub").Style(s.FontSize(15), s.FontWeight(s.Semibold))
		ui.Text("Enter a GitHub repository (owner/repo) or direct .iinaplgz package URL.").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
			return s.TextColor(rc.sc().textSecondary)
		}))
		ui.TextInput(ps.githubURL).Placeholder("iina/plugin-online-media or https://.../plugin.iinaplgz").Label("GitHub Repository or URL").Style(s.Width(s.Fill), kubaiInputStyle(rc.sc)).Focus()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() { ps.githubOpen.Set(false) })
			ui.PrimaryButton("Install").Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
				raw := ps.githubURL.Peek()
				ps.githubOpen.Set(false)
				go func() {
					err := ps.InstallFromURL(context.Background(), raw)
					dispatch(func() {
						if err != nil {
							ps.errorMsg.Set(err.Error())
						}
					})
				}()
			})
		})
	})
}

func (w *SettingsWindow) renderPluginStorePanel(rc *renderCtx) {
	ps := w.pluginState
	dispatch := uiDispatcher()

	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(14),
		s.Radius(12),
		s.BorderWidth(1),
		s.Gap(12),
		s.Dynamic(func() s.Attr {
			sc := rc.sc()
			return s.Of(s.Background(sc.tileSurface), s.BorderColor(sc.cardBorder))
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Plugin Store").Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textPrimary)
			}))
			ui.SearchField(ps.storeQuery).Placeholder("Search store catalog…").Label("Search Plugin Store").Style(s.Grow(1), kubaiSearchStyle(rc.sc))
			ui.Button("Refresh").Style(kubaiSecondaryBtnStyle(rc.sc)).Disabled(ps.storeLoading).OnClick(func() {
				ps.storeLoading.Set(true)
				go func() {
					entries, err := ps.w.deps.PluginStore.Fetch(context.Background())
					dispatch(func() {
						ps.storeLoading.Set(false)
						if err != nil {
							ps.errorMsg.Set(err.Error())
							return
						}
						ps.storeEntries.Set(entries)
					})
				}()
			})
		})

		ui.Dynamic(func() {
			if ps.storeLoading.Get() {
				ui.Text("Loading plugin catalog…").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textMuted)
				}))
				return
			}
			q := strings.ToLower(strings.TrimSpace(ps.storeQuery.Get()))
			installedIDs := make(map[string]bool)
			for _, p := range ps.installed.Get() {
				installedIDs[p.Manifest.Identifier] = true
			}
			var shown []plugin.StoreEntry
			for _, e := range ps.storeEntries.Get() {
				if q != "" && !strings.Contains(strings.ToLower(e.Name+" "+e.ID+" "+e.Description), q) {
					continue
				}
				shown = append(shown, e)
			}
			if len(shown) == 0 {
				ui.Text("No plugins found in store catalog.").Style(s.FontSize(12), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textMuted)
				}))
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, item := range shown {
					entry := item
					already := installedIDs[entry.ID]
					ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(10, 12),
						s.Radius(10),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Gap(10),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(s.Background(sc.cardBg), s.BorderColor(sc.cardBorder))
						}),
					).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(entry.Name).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
								return s.TextColor(rc.sc().textPrimary)
							}))
							if entry.Description != "" {
								ui.Text(entry.Description).Style(s.FontSize(11.5), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
									return s.TextColor(rc.sc().textSecondary)
								}))
							}
						})
						if already {
							ui.Badge("Installed").Style(kubaiBadgeStyle(rc.sc, "positive"))
						} else {
							ui.PrimaryButton("Install").Label("Install " + entry.Name).Style(kubaiPrimaryBtnStyle(rc.sc)).OnClick(func() {
								go func() {
									err := ps.InstallFromURL(context.Background(), entry.URL)
									dispatch(func() {
										if err != nil {
											ps.errorMsg.Set(err.Error())
										}
									})
								}()
							})
						}
					})
				}
			})
		})
	})
}
